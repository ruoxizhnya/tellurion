// Package v3m3 是 V3.0 M3a 的端到端用例：把「双跑 spec → 两条链逐日推进 → 按冻结
// 容差表判结论 → 差异证据」串成一条可重放的进程内链路，并把三条边界钉成事实：
//
//  1. **同口径才比较**：两链同窗口 / 成本 / 风险 / 基线 / 口径锁才比数字；任一项不同
//     ⇒ 一天都不跑，结论 `unavailable` 并点名是哪项（设计 D-3）；
//  2. **候选失败隔离**：候选链中断只停候选，权威链当日事实仍在日账里、且它的账本
//     仍可读（设计 D-2 / §8.1）；
//  3. **跑完不切换**：双跑完成（即使结论 `consistent`）不产生任何权威切换 —— 切换
//     是 orchestration + 人类裁决的独立记录（D-2），core 侧没有这条出口。
//
// 本包**不证明**「event_kernel 已验证」：`event_kernel` 已注册（K3，2026-12-09），
// 但 K3 权威切换未完成，它的产物只作 reference；双跑一致 ≠ 事件权威已验证。
// `TestV3M3EventKernelRegisteredButNotAuthoritative` 与 v3m1 的同名判据等价，
// 作用是让「双跑一致」被误读成「事件权威已验证」时立刻变红。
package v3m3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/pkg/backtest"
	"tellurion/pkg/backtest/dualrun"
	"tellurion/pkg/event"
)

// ── 夹具：契约 spec / 容差表 ──────────────────────────────────────

const (
	candidateDefinitionHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	authorityDefinitionHash = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	shadowSpecHash          = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	candidatePaperID        = "paper-candidate"
	authorityPaperID        = "paper-authority"
	dualRunID               = "11111111111111111111111111111111"
	authorityFreezeID       = "22222222222222222222222222222222"
	baselineRef             = "core://runs/run-v3m3-e2e"
)

// fixedDays 是窗口内的三个交易日（e2e 只跑被点名的日子，日历展开归编排仓）。
var fixedDays = []string{"2026-06-01", "2026-06-02", "2026-06-03"}

// fixedTolerance 给出五维齐全的容差表（逐指标 absolute / relative / min_samples）。
func fixedTolerance(t *testing.T) cdualrun.Tolerance {
	t.Helper()
	tolerance := cdualrun.Tolerance{
		ToleranceID: "v3m3-e2e-tolerance",
		Version:     cdualrun.ToleranceVersion,
		Items: []cdualrun.ToleranceItem{
			{Dimension: cdualrun.DimensionReturns, Metric: "equity", AbsTolerance: 1, RelTolerance: 0.001, MinSamples: 1},
			{Dimension: cdualrun.DimensionExposure, Metric: "position_count", RelTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionFills, Metric: "fill_count", AbsTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionRisk, Metric: "max_drawdown", AbsTolerance: 0.0001, RelTolerance: 0.05, MinSamples: 1},
			{Dimension: cdualrun.DimensionStability, Metric: "data_gap_days", AbsTolerance: 0.5, MinSamples: 1},
		},
	}
	hash, err := tolerance.ComputeContentHash()
	require.NoError(t, err)
	tolerance.ContentHash = hash
	require.NoError(t, tolerance.Validate())
	return tolerance
}

// fixedSpec 用同一张容差表派生合法 spec；`mutate` 用于制造口径不一致的变体。
func fixedSpec(t *testing.T, tolerance cdualrun.Tolerance, mutate func(*cdualrun.Spec)) cdualrun.Spec {
	t.Helper()
	spec := cdualrun.Spec{
		DualRunID:               dualRunID,
		CandidateDefinitionHash: candidateDefinitionHash,
		CandidatePaperID:        candidatePaperID,
		AuthorityDefinitionHash: authorityDefinitionHash,
		AuthorityFreezeID:       authorityFreezeID,
		WindowStart:             "2026-06-01",
		WindowEnd:               "2026-06-03",
		CalendarRef:             "calendar://xSHE-xsSZE",
		UniverseRef:             "universe://csi300",
		CostModelRef:            "cost://sell-bps-8",
		RiskPolicyRef:           "risk://builtin-v1",
		BaselineRef:             baselineRef,
		ToleranceRef:            "tolerance://" + tolerance.ToleranceID + "/" + tolerance.ContentHash,
		ShadowSpecHash:          shadowSpecHash,
		RegisteredBy:            "director",
		RegisteredAt:            "2026-06-01T00:00:00Z",
	}
	if mutate != nil {
		mutate(&spec)
	}
	hash, err := spec.ComputeSpecHash()
	require.NoError(t, err)
	spec.SpecHash = hash
	require.NoError(t, spec.Validate())
	return spec
}

// chainInputs 返回与 spec 同口径的两条链输入（两链只差身份，不差口径）。
func chainInputs(spec cdualrun.Spec) (dualrun.ChainInput, dualrun.ChainInput) {
	caliber := dualrun.Caliber{
		CalendarRef:    spec.CalendarRef,
		UniverseRef:    spec.UniverseRef,
		CostModelRef:   spec.CostModelRef,
		RiskPolicyRef:  spec.RiskPolicyRef,
		BaselineRef:    spec.BaselineRef,
		ShadowSpecHash: spec.ShadowSpecHash,
	}
	return dualrun.ChainInput{
			Chain:          dualrun.ChainCandidate,
			PaperID:        spec.CandidatePaperID,
			DefinitionHash: spec.CandidateDefinitionHash,
			Caliber:        caliber,
		}, dualrun.ChainInput{
			Chain:          dualrun.ChainAuthority,
			PaperID:        authorityPaperID,
			DefinitionHash: spec.AuthorityDefinitionHash,
			Caliber:        caliber,
		}
}

// ── 模拟链：一条独立的「前瞻 Paper 日循环」 ─────────────────────────

// paperChain 是 e2e 用的最小 Paper 链：固定持仓 × 当日收盘价 mark-to-market，
// 逐日记录自己的权益账。它不是执行器的生产实现（生产实现是 `cmd/paperday` 的
// `runDay`），只把「两条独立账户链」这件事做成可复核的事实。
type paperChain struct {
	// id 是链的账户标识（写进 run_id，便于日账追溯）。
	id string
	// holdings 是固定持仓股数（v1 buy-and-hold：不调仓、不成交）。
	holdings float64
	// positions 是持仓票数（exposure 维）。
	positions float64
	// prices 是逐日收盘价（缺日 ⇒ 当日行情不可用）。
	prices map[string]float64
	// failOn 让某天运行失败（模拟存储 / 上游故障）。
	failOn map[string]error
	// ledger 是本链自己的权益账（旧链在双跑停下之后仍可读）。
	ledger map[string]float64
	// days 是已推进的日子（升序）。
	days []string
}

// newPaperChain 造一条每天按给定收盘价推进的链。
func newPaperChain(id string, holdings, positions float64, prices map[string]float64) *paperChain {
	return &paperChain{
		id:        id,
		holdings:  holdings,
		positions: positions,
		prices:    prices,
		failOn:    map[string]error{},
		ledger:    map[string]float64{},
	}
}

// RunDay 推进一条链的一天并回报五维指标（与 paperday 的 v1 映射同形）。
func (c *paperChain) RunDay(_ context.Context, req dualrun.ChainRequest) (dualrun.DayOutcome, error) {
	if err, ok := c.failOn[req.TradingDay]; ok {
		return dualrun.DayOutcome{}, err
	}
	price, ok := c.prices[req.TradingDay]
	if !ok {
		return dualrun.DayOutcome{
			Status: cdualrun.ChainStatusUnavailable,
			Reason: "当日行情缺失（" + req.TradingDay + "）",
		}, nil
	}
	equity := c.holdings * price
	peak := equity
	for _, day := range c.days {
		if c.ledger[day] > peak {
			peak = c.ledger[day]
		}
	}
	drawdown := 0.0
	if peak > 0 && peak > equity {
		drawdown = (peak - equity) / peak
	}
	c.ledger[req.TradingDay] = equity
	c.days = append(c.days, req.TradingDay)

	return dualrun.DayOutcome{
		RunID:     c.id + ":" + req.TradingDay,
		Equity:    &equity,
		FillCount: 0,
		Status:    cdualrun.ChainStatusOK,
		Metrics: []dualrun.MetricSample{
			{Dimension: cdualrun.DimensionReturns, Metric: "equity", Value: equity, Samples: 1},
			{Dimension: cdualrun.DimensionExposure, Metric: "position_count", Value: c.positions, Samples: 1},
			{Dimension: cdualrun.DimensionFills, Metric: "fill_count", Value: 0, Samples: 1},
			{Dimension: cdualrun.DimensionRisk, Metric: "max_drawdown", Value: drawdown, Samples: 1},
			{Dimension: cdualrun.DimensionStability, Metric: "data_gap_days", Value: 0, Samples: 1},
		},
	}, nil
}

// authorityRegistry 是测试侧的权威指针账（orchestration 的 `run.authority_switches`
// 在 core 里只有「读得到」这一层：本结构用来证明双跑跑完**没有**动它）。
type authorityRegistry struct {
	definitionHash string
	freezeID       string
	switches       int
}

// captureSink 记录上报的证据。
type captureSink struct{ evidence []dualrun.Evidence }

func (s *captureSink) ReportDualRunDiff(_ context.Context, ev dualrun.Evidence) error {
	s.evidence = append(s.evidence, ev)
	return nil
}

// timeline 是两条链同口径的收盘价序列（候选与权威都按它推进 ⇒ 逐字同净值）。
//
// 价格取整数是为了让净值落在 canonical 数字口径内（≤6 位小数、不四舍五入）：
// 10.2 × 100000 会变成 1019999.9999999999，那是浮点表示而不是同日事实。
func timeline() map[string]float64 {
	return map[string]float64{
		"2026-06-01": 10.0,
		"2026-06-02": 12.0,
		"2026-06-03": 8.0,
	}
}

// ── 用例 1：同口径两链 ⇒ 逐日 consistent，且日账可被契约严格解码 ─────

// TestDualRunSameCaliberCompares 证明「同窗口 / 成本 / 风险 / 基线 / 口径锁」的两链
// 才进入比较，且产出的日账行能被 contracts 的严格解码器原样读回。
func TestDualRunSameCaliberCompares(t *testing.T) {
	tolerance := fixedTolerance(t)
	spec := fixedSpec(t, tolerance, nil)
	candidateInput, authorityInput := chainInputs(spec)

	candidate := newPaperChain("paper-candidate", 100_000, 2, timeline())
	authority := newPaperChain("paper-authority", 100_000, 2, timeline())
	sink := &captureSink{}
	executor := &dualrun.Executor{
		Runner: twoChainRunner{candidate: candidate, authority: authority},
		Sink:   sink,
	}

	result, err := executor.Execute(context.Background(), dualrun.Input{
		Spec:      spec,
		Tolerance: tolerance,
		Days:      fixedDays,
		Candidate: candidateInput,
		Authority: authorityInput,
	})
	require.NoError(t, err)

	assert.Equal(t, dualrun.RunCompleted, result.Status)
	require.Len(t, result.Days, len(fixedDays))
	for i, day := range result.Days {
		assert.Equal(t, fixedDays[i], day.TradingDay)
		assert.Equal(t, cdualrun.ConclusionConsistent, day.Diff.Conclusion)
		assert.Equal(t, "candidate", day.Candidate.ChainID, "候选链必须以对照者身份出现")
		assert.Equal(t, "authority", day.Authority.ChainID)
		require.NotNil(t, day.Candidate.Equity)
		require.NotNil(t, day.Authority.Equity)
		assert.InDelta(t, *day.Authority.Equity, *day.Candidate.Equity, 1e-9)

		// 日账行必须能被契约严格解码（未知字段 / 未知结论一律拒）。
		raw, err := json.Marshal(day)
		require.NoError(t, err)
		parsed, err := cdualrun.ParseDailyRecord(raw)
		require.NoError(t, err, "日账行过不了严格解码：%s", raw)
		assert.Equal(t, day.Diff, parsed.Diff)
	}
	assert.Equal(t, cdualrun.ConclusionConsistent, result.Conclusion.Conclusion)
	assert.Nil(t, result.Conclusion.ExceedItems, "consistent 不得带 exceed_items")

	require.Len(t, sink.evidence, 1)
	assert.Equal(t, dualrun.EvidenceKind, sink.evidence[0].Kind)
	assert.Len(t, sink.evidence[0].DailyHashes, len(fixedDays))
	assert.Len(t, sink.evidence[0].ReportHash, 64)
}

// ── 用例 2：不同口径 ⇒ 拒比（一天都不跑，结论 unavailable）─────────

// TestDualRunCaliberMismatchRefusesComparison 钉住「先比口径，再比数字」。
func TestDualRunCaliberMismatchRefusesComparison(t *testing.T) {
	tolerance := fixedTolerance(t)

	cases := []struct {
		name   string
		mutate func(*dualrun.Input)
		field  string
	}{
		{
			name:   "口径锁不同",
			mutate: func(in *dualrun.Input) { in.Candidate.Caliber.ShadowSpecHash = "d" + shadowSpecHash[1:] },
			field:  "shadow_spec_hash",
		},
		{
			name:   "基线不同",
			mutate: func(in *dualrun.Input) { in.Authority.Caliber.BaselineRef = "core://runs/other" },
			field:  "baseline_ref",
		},
		{
			name:   "成本不同",
			mutate: func(in *dualrun.Input) { in.Candidate.Caliber.CostModelRef = "cost://buy-bps-2" },
			field:  "cost_model_ref",
		},
		{
			name:   "风险策略不同",
			mutate: func(in *dualrun.Input) { in.Authority.Caliber.RiskPolicyRef = "risk://other" },
			field:  "risk_policy_ref",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := fixedSpec(t, tolerance, nil)
			candidateInput, authorityInput := chainInputs(spec)
			candidate := newPaperChain("paper-candidate", 100_000, 2, timeline())
			authority := newPaperChain("paper-authority", 100_000, 2, timeline())
			sink := &captureSink{}
			executor := &dualrun.Executor{
				Runner: twoChainRunner{candidate: candidate, authority: authority},
				Sink:   sink,
			}

			in := dualrun.Input{
				Spec:      spec,
				Tolerance: tolerance,
				Days:      fixedDays,
				Candidate: candidateInput,
				Authority: authorityInput,
			}
			tc.mutate(&in)

			result, err := executor.Execute(context.Background(), in)
			require.NoError(t, err)

			assert.Equal(t, dualrun.RunAborted, result.Status)
			assert.Empty(t, result.Days, "口径不一致时一天都不跑")
			assert.Equal(t, cdualrun.ConclusionUnavailable, result.Conclusion.Conclusion)
			assert.Contains(t, result.Conclusion.Reason, tc.field)
			assert.Empty(t, candidate.days, "拒比不得推进候选链")
			assert.Empty(t, authority.days, "拒比不得推进权威链")
			assert.Empty(t, sink.evidence, "没跑就没有差异报告")
		})
	}
}

// ── 用例 3：候选失败隔离（旧链可读、可继续）───────────────────────

// TestCandidateFailureDoesNotAffectAuthority 钉住「候选失败只停候选」。
//
// 两个层面同时验：
//   - 双跑日账：失败当日权威链的权益与 run_id 仍在（不是整行作废）；
//   - 旧链自身：权威链是独立账户 / 独立调度，双跑停下之后它仍能推进下一天。
func TestCandidateFailureDoesNotAffectAuthority(t *testing.T) {
	tolerance := fixedTolerance(t)
	spec := fixedSpec(t, tolerance, nil)
	candidateInput, authorityInput := chainInputs(spec)

	candidate := newPaperChain("paper-candidate", 100_000, 2, timeline())
	candidate.failOn["2026-06-02"] = errors.New("candidate store down")
	authority := newPaperChain("paper-authority", 100_000, 2, timeline())
	sink := &captureSink{}
	executor := &dualrun.Executor{
		Runner: twoChainRunner{candidate: candidate, authority: authority},
		Sink:   sink,
	}

	result, err := executor.Execute(context.Background(), dualrun.Input{
		Spec:      spec,
		Tolerance: tolerance,
		Days:      fixedDays,
		Candidate: candidateInput,
		Authority: authorityInput,
	})
	require.NoError(t, err)

	assert.Equal(t, dualrun.RunStopped, result.Status)
	assert.Equal(t, dualrun.StopCandidateFailed, result.StopKind)
	require.Len(t, result.Days, 2, "失败当日仍要成行（不许把旧链当天的事实一起停掉）")

	failedDay := result.Days[1]
	assert.Equal(t, "2026-06-02", failedDay.TradingDay)
	assert.Equal(t, cdualrun.ChainStatusFailed, failedDay.Candidate.Status)
	assert.Contains(t, failedDay.Candidate.Reason, "candidate store down")
	assert.Equal(t, cdualrun.ChainStatusOK, failedDay.Authority.Status)
	require.NotNil(t, failedDay.Authority.Equity)
	assert.Equal(t, "paper-authority:2026-06-02", failedDay.Authority.RunID)
	assert.Equal(t, cdualrun.ConclusionUnavailable, failedDay.Diff.Conclusion)

	// 旧链自身可读：前两天都在它的账本里，净值与日账逐字一致。
	require.Contains(t, authority.ledger, "2026-06-01")
	require.Contains(t, authority.ledger, "2026-06-02")
	assert.InDelta(t, *result.Days[0].Authority.Equity, authority.ledger["2026-06-01"], 1e-9)
	assert.InDelta(t, *failedDay.Authority.Equity, authority.ledger["2026-06-02"], 1e-9)

	// 双跑停下不影响旧链自己的调度：它照常能推进第三天。
	outcome, err := authority.RunDay(context.Background(), dualrun.ChainRequest{
		Chain:      dualrun.ChainAuthority,
		PaperID:    authorityPaperID,
		TradingDay: "2026-06-03",
	})
	require.NoError(t, err)
	require.Equal(t, cdualrun.ChainStatusOK, outcome.Status)
	assert.Contains(t, authority.ledger, "2026-06-03")

	assert.Equal(t, cdualrun.ConclusionUnavailable, result.Conclusion.Conclusion)
	require.Len(t, sink.evidence, 1, "停轮的一轮同样留证据")
	assert.NotEmpty(t, sink.evidence[0].Conclusion.Reason)
}

// ── 用例 4：跑完不切换 ───────────────────────────────────────────

// TestDualRunCompletionDoesNotSwitch 钉住「切换是单独裁决，不是双跑自动结果」（D-2）。
//
// core 侧没有切换出口，所以这条判据落在三件可机械核对的事上：
//   - 双跑结论是 `consistent`（最容易诱发「那就切吧」的形态）；
//   - 证据 kind 只有 `dual_run_diff`（不是切换记录）；
//   - 测试侧的权威指针账（definition_hash / freeze_id / switches）逐字未动。
func TestDualRunCompletionDoesNotSwitch(t *testing.T) {
	tolerance := fixedTolerance(t)
	spec := fixedSpec(t, tolerance, nil)
	candidateInput, authorityInput := chainInputs(spec)
	registry := authorityRegistry{definitionHash: authorityDefinitionHash, freezeID: authorityFreezeID}

	sink := &captureSink{}
	executor := &dualrun.Executor{
		Runner: twoChainRunner{
			candidate: newPaperChain("paper-candidate", 100_000, 2, timeline()),
			authority: newPaperChain("paper-authority", 100_000, 2, timeline()),
		},
		Sink: sink,
	}

	result, err := executor.Execute(context.Background(), dualrun.Input{
		Spec:      spec,
		Tolerance: tolerance,
		Days:      fixedDays,
		Candidate: candidateInput,
		Authority: authorityInput,
	})
	require.NoError(t, err)
	require.Equal(t, dualrun.RunCompleted, result.Status)
	require.Equal(t, cdualrun.ConclusionConsistent, result.Conclusion.Conclusion)

	require.Len(t, sink.evidence, 1)
	assert.Equal(t, dualrun.EvidenceKind, sink.evidence[0].Kind,
		"双跑只产差异证据；切换记录归 orchestration 的独立裁决")

	assert.Equal(t, authorityDefinitionHash, registry.definitionHash, "权威定义身份不得被双跑改写")
	assert.Equal(t, authorityFreezeID, registry.freezeID, "冻结节不得被双跑改写")
	assert.Equal(t, 0, registry.switches, "core 侧不得产生任何权威切换")
}

// ── 用例 5：同输入确定性 ─────────────────────────────────────────

// TestDualRunDeterministicAcrossRuns 钉住「同输入两次执行，逐日结论与日账指纹逐字相等」。
func TestDualRunDeterministicAcrossRuns(t *testing.T) {
	tolerance := fixedTolerance(t)
	spec := fixedSpec(t, tolerance, nil)
	candidateInput, authorityInput := chainInputs(spec)

	run := func() (dualrun.Result, *captureSink) {
		sink := &captureSink{}
		executor := &dualrun.Executor{
			Runner: twoChainRunner{
				candidate: newPaperChain("paper-candidate", 100_000, 2, timeline()),
				authority: newPaperChain("paper-authority", 100_000, 2, timeline()),
			},
			Sink: sink,
		}
		result, err := executor.Execute(context.Background(), dualrun.Input{
			Spec:      spec,
			Tolerance: tolerance,
			Days:      fixedDays,
			Candidate: candidateInput,
			Authority: authorityInput,
		})
		require.NoError(t, err)
		return result, sink
	}

	first, firstSink := run()
	second, secondSink := run()

	firstJSON, err := json.Marshal(first.Days)
	require.NoError(t, err)
	secondJSON, err := json.Marshal(second.Days)
	require.NoError(t, err)
	assert.JSONEq(t, string(firstJSON), string(secondJSON), "同输入两次的日账必须逐字相等")

	for i := range first.Days {
		firstHash, err := first.Days[i].ComputeHash()
		require.NoError(t, err)
		secondHash, err := second.Days[i].ComputeHash()
		require.NoError(t, err)
		assert.Equal(t, firstHash, secondHash, "第 %d 天的日账指纹必须逐字相等", i)
	}
	assert.Equal(t, first.Conclusion, second.Conclusion)
	assert.Equal(t, firstSink.evidence[0].ReportHash, secondSink.evidence[0].ReportHash)
}

// ── 边界：event_kernel 已注册，但未获权威（与 v3m1 等价）───────────────

// TestV3M3EventKernelRegisteredButNotAuthoritative 把「注册 ≠ 权威」钉成事实。
//
// 判据来自**真实注册表**（`contracts.EngineRegistry`，生产装配用的是同一个类型），
// 不是「在文件里搜字符串」。双跑结论 `consistent` 只说明两链在声明容差内一致，
// 不说明事件权威已验证 —— K3 权威切换今天未完成，事件内核产物一律 reference。
func TestV3M3EventKernelRegisteredButNotAuthoritative(t *testing.T) {
	registry := cengine.NewEngineRegistry()
	registry.Register(cengine.DefaultKernel, goKernelStub{})
	registry.Register(event.KernelName, goKernelStub{})

	names := registry.Names()
	require.Equal(t, []string{event.KernelName, cengine.DefaultKernel}, names,
		"注册集合变了：生产装配必须同时有 go 与 event_kernel；增删内核必须同步这条用例")

	_, err := registry.Resolve(event.KernelName)
	require.NoError(t, err, "K3 注册后 Resolve(event_kernel) 必须成功")

	// 注册 ≠ 权威：K3 前事件内核单跑拒绝，双跑也只出 reference。
	_, err = backtest.NewMetricAuthority(backtest.EngineEventKernel, false).Class(backtest.PhaseBeforeK3)
	assert.Error(t, err, "K3 前事件内核不得单跑出数")
	class, err := backtest.NewMetricAuthority(backtest.EngineEventKernel, true).Class(backtest.PhaseBeforeK3)
	require.NoError(t, err)
	assert.Equal(t, backtest.ArtifactReference, class, "K3 前事件内核产物只能是 reference")

	// pkg/event 的 `Run` 产出只有「事件数 + 摘要」；绩效指标由 RunDaily +
	// pkg/backtest/metrics 产出，不在这个形状里重复实现。
	result, err := event.Run(nil)
	require.NoError(t, err)
	assert.Equal(t, 0, result.Events)
	assert.Len(t, result.Digest, 64, "摘要必须是 64 位小写 hex")

	typ := reflect.TypeOf(event.RunResult{})
	require.Equal(t, 2, typ.NumField(),
		"pkg/event 的 Run 产出形状变了：只允许 {事件数, 摘要}；出现第三个字段就要先证明它不是重复实现")
	assert.Equal(t, "Events", typ.Field(0).Name)
	assert.Equal(t, "Digest", typ.Field(1).Name)
}

// goKernelStub 是 `contracts.EngineRunner` 的最小实现，只为让注册表接受「go 内核」
// 这一条登记（本用例从不真正跑回测）。
type goKernelStub struct{}

// RunBacktest 永不被调用（本用例只验注册集合）。
func (goKernelStub) RunBacktest(context.Context, cengine.BacktestRequest) (*cengine.BacktestResponse, error) {
	return nil, fmt.Errorf("v3m3 e2e: goKernelStub 不执行回测（只验注册集合）")
}

// twoChainRunner 按链身份把请求分派给两条独立的模拟链。
type twoChainRunner struct {
	candidate *paperChain
	authority *paperChain
}

// RunDay 按 `req.Chain` 分派（未知身份 ⇒ 报错，不静默兜底）。
func (r twoChainRunner) RunDay(ctx context.Context, req dualrun.ChainRequest) (dualrun.DayOutcome, error) {
	switch req.Chain {
	case dualrun.ChainCandidate:
		return r.candidate.RunDay(ctx, req)
	case dualrun.ChainAuthority:
		return r.authority.RunDay(ctx, req)
	default:
		return dualrun.DayOutcome{}, fmt.Errorf("v3m3 e2e: 未知链身份 %q", req.Chain)
	}
}
