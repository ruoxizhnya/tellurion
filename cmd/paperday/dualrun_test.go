package main

// dualrun_test.go —— 双跑在 paperday 服务里的接线腿（替身依赖，零 DB / 零 DSN）。
//
// 这条用例证明的是**复用**：候选链与权威链的一天都走 `runDay`（与
// `POST /api/paper/run-day` 同一条代码路径），不是第二套执行器。覆盖：
//   - 同口径两链 ⇒ 每日 `consistent`，证据经 sink 上报（kind=dual_run_diff）；
//   - 候选链读不到权益 ⇒ 只停候选（`stopped(candidate_failed)`），权威链当日
//     权益仍可读（旧链日账不受影响）；
//   - 口径不一致（shadow_spec_hash 不同）⇒ 一天都不跑、不写任何状态。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
	"github.com/ruoxizhnya/tellurion-contracts/forwardpaper"

	"tellurion/pkg/backtest/dualrun"
	"tellurion/pkg/storage"
)

// ── 夹具 ────────────────────────────────────────────────────────────

const (
	dualCandidatePaper = "paper-candidate"
	dualAuthorityPaper = "paper-authority"
	dualShadowSpecHash = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
)

// makeChainSpec 造一条链的 ForwardPaper spec（base = makeSpec 的字段，身份换成链自己的）。
func makeChainSpec(t *testing.T, paperID, definitionHash string) forwardpaper.Spec {
	t.Helper()
	spec := makeSpec(t, paperID)
	spec.DefinitionHash = definitionHash
	hash, err := spec.ComputeSpecHash()
	require.NoError(t, err)
	spec.SpecHash = hash
	require.NoError(t, spec.Validate())
	return spec
}

// dualTolerance 是 v1 日循环能诚实回答的五维指标（与 dualrun.go 的映射逐项对应）。
func dualTolerance(t *testing.T) cdualrun.Tolerance {
	t.Helper()
	tolerance := cdualrun.Tolerance{
		ToleranceID: "paperday-v1",
		Version:     cdualrun.ToleranceVersion,
		Items: []cdualrun.ToleranceItem{
			{Dimension: cdualrun.DimensionReturns, Metric: "equity", AbsTolerance: 1, RelTolerance: 0.001, MinSamples: 1},
			{Dimension: cdualrun.DimensionExposure, Metric: "position_count", RelTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionFills, Metric: "fill_count", AbsTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionRisk, Metric: "max_drawdown", AbsTolerance: 0.0001, MinSamples: 1},
			{Dimension: cdualrun.DimensionStability, Metric: "data_gap_days", AbsTolerance: 0.5, MinSamples: 1},
		},
	}
	hash, err := tolerance.ComputeContentHash()
	require.NoError(t, err)
	tolerance.ContentHash = hash
	return tolerance
}

// dualSpecFor 用两条链共有的口径造一份双跑 spec（两链同窗口/成本/风险/基线）。
func dualSpecFor(t *testing.T, tolerance cdualrun.Tolerance, shadowSpecHash string) cdualrun.Spec {
	t.Helper()
	spec := cdualrun.Spec{
		DualRunID:               "11111111111111111111111111111111",
		CandidateDefinitionHash: strings.Repeat("a", 64),
		CandidatePaperID:        dualCandidatePaper,
		AuthorityDefinitionHash: strings.Repeat("b", 64),
		AuthorityFreezeID:       "22222222222222222222222222222222",
		WindowStart:             "2026-06-01",
		WindowEnd:               "2026-06-02",
		CalendarRef:             "calendar://xSHE-xsSZE",
		UniverseRef:             "csi300",
		CostModelRef:            "cost://default",
		RiskPolicyRef:           "risk://default",
		BaselineRef:             "core://runs/run-1",
		ToleranceRef:            "tolerance://" + tolerance.ToleranceID + "/" + tolerance.ContentHash,
		ShadowSpecHash:          shadowSpecHash,
		RegisteredBy:            "director",
		RegisteredAt:            "2026-06-01T00:00:00Z",
	}
	hash, err := spec.ComputeSpecHash()
	require.NoError(t, err)
	spec.SpecHash = hash
	require.NoError(t, spec.Validate())
	return spec
}

// captureSink 记录证据。
type captureSink struct{ evidence []dualrun.Evidence }

func (s *captureSink) ReportDualRunDiff(_ context.Context, ev dualrun.Evidence) error {
	s.evidence = append(s.evidence, ev)
	return nil
}

// failingEquity 让指定 paper 的读失败（模拟「这一条链的存储读不到」）。
type failingEquity struct {
	*fakeEquity
	paperID string
	err     error
}

func (f *failingEquity) LoadPaperEquity(ctx context.Context, paperID string) (*storage.PaperEquityState, error) {
	if paperID == f.paperID {
		return nil, f.err
	}
	return f.fakeEquity.LoadPaperEquity(ctx, paperID)
}

// newDualRunDeps 装配两条链共用的日循环依赖（同 baseline、同行情）。
func newDualRunDeps(t *testing.T) *RunnerDeps {
	t.Helper()
	return &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   newFakeEquity(),
		Bars: &fakeBars{closes: map[string]map[string]float64{
			"600519.SH": {"2026-06-01": 10.0, "2026-06-02": 11.0},
			"000858.SZ": {"2026-06-01": 5.0, "2026-06-02": 5.5},
		}},
		Logger: zerolog.Nop(),
	}
}

// ── 用例 ────────────────────────────────────────────────────────────

// TestPaperdayDualRunReusesRunnerAndStaysConsistent 证明两条链都走同一条日循环：
// 同 baseline / 同行情 ⇒ 每日净值逐字相同 ⇒ 结论 consistent，且证据被上报。
func TestPaperdayDualRunReusesRunnerAndStaysConsistent(t *testing.T) {
	tolerance := dualTolerance(t)
	spec := dualSpecFor(t, tolerance, dualShadowSpecHash)
	chains := []DualRunChain{
		{Chain: dualrun.ChainCandidate, Spec: makeChainSpec(t, dualCandidatePaper, spec.CandidateDefinitionHash), ShadowSpecHash: spec.ShadowSpecHash},
		{Chain: dualrun.ChainAuthority, Spec: makeChainSpec(t, dualAuthorityPaper, spec.AuthorityDefinitionHash), ShadowSpecHash: spec.ShadowSpecHash},
	}
	deps := newDualRunDeps(t)
	sink := &captureSink{}
	executor, inputs, err := NewDualRunExecutor(deps, chains, sink)
	require.NoError(t, err)

	result, err := executor.Execute(context.Background(), dualrun.Input{
		Spec:      spec,
		Tolerance: tolerance,
		Days:      []string{"2026-06-01", "2026-06-02"},
		Candidate: inputs[dualrun.ChainCandidate],
		Authority: inputs[dualrun.ChainAuthority],
		DiffRef:   "analytics://dualrun/diff/1111",
	})
	require.NoError(t, err)

	assert.Equal(t, dualrun.RunCompleted, result.Status)
	require.Len(t, result.Days, 2)
	for _, day := range result.Days {
		assert.Equal(t, cdualrun.ConclusionConsistent, day.Diff.Conclusion, "%s 两链同口径应一致", day.TradingDay)
		require.NotNil(t, day.Candidate.Equity)
		require.NotNil(t, day.Authority.Equity)
		assert.InDelta(t, *day.Authority.Equity, *day.Candidate.Equity, 1e-9)
		assert.Equal(t, "paperday:"+dualCandidatePaper+":"+day.TradingDay, day.Candidate.RunID,
			"候选链当日运行标识是内容派生的坐标（不是回测 run_id）")
	}

	// 两条链各自有独立权益状态（各写各的 paper_id），且都推进到窗口末日。
	candidateState, err := deps.Equity.LoadPaperEquity(context.Background(), dualCandidatePaper)
	require.NoError(t, err)
	authorityState, err := deps.Equity.LoadPaperEquity(context.Background(), dualAuthorityPaper)
	require.NoError(t, err)
	assert.Equal(t, "2026-06-02", candidateState.LastDay)
	assert.Equal(t, "2026-06-02", authorityState.LastDay)
	assert.Equal(t, candidateState.Equity, authorityState.Equity, "同 baseline / 同行情 ⇒ 同净值")

	require.Len(t, sink.evidence, 1)
	assert.Equal(t, "dual_run_diff", sink.evidence[0].Kind)
	assert.Equal(t, cdualrun.ConclusionConsistent, sink.evidence[0].Conclusion.Conclusion)
	assert.Len(t, sink.evidence[0].DailyHashes, 2)
}

// TestPaperdayDualRunCandidateFailureKeepsAuthorityReadable 证明候选链读不到权益时
// 只停候选：权威链当日权益仍可读、日账仍成行。
func TestPaperdayDualRunCandidateFailureKeepsAuthorityReadable(t *testing.T) {
	tolerance := dualTolerance(t)
	spec := dualSpecFor(t, tolerance, dualShadowSpecHash)
	chains := []DualRunChain{
		{Chain: dualrun.ChainCandidate, Spec: makeChainSpec(t, dualCandidatePaper, spec.CandidateDefinitionHash), ShadowSpecHash: spec.ShadowSpecHash},
		{Chain: dualrun.ChainAuthority, Spec: makeChainSpec(t, dualAuthorityPaper, spec.AuthorityDefinitionHash), ShadowSpecHash: spec.ShadowSpecHash},
	}
	base := newDualRunDeps(t)
	deps := &RunnerDeps{
		Baseline: base.Baseline,
		Bars:     base.Bars,
		Logger:   base.Logger,
		Equity: &failingEquity{
			fakeEquity: base.Equity.(*fakeEquity),
			paperID:    dualCandidatePaper,
			err:        errors.New("candidate equity store down"),
		},
	}
	sink := &captureSink{}
	executor, inputs, err := NewDualRunExecutor(deps, chains, sink)
	require.NoError(t, err)

	result, err := executor.Execute(context.Background(), dualrun.Input{
		Spec:      spec,
		Tolerance: tolerance,
		Days:      []string{"2026-06-01"},
		Candidate: inputs[dualrun.ChainCandidate],
		Authority: inputs[dualrun.ChainAuthority],
	})
	require.NoError(t, err)

	assert.Equal(t, dualrun.RunStopped, result.Status)
	assert.Equal(t, dualrun.StopCandidateFailed, result.StopKind)
	require.Len(t, result.Days, 1)
	day := result.Days[0]
	assert.Equal(t, cdualrun.ChainStatusUnavailable, day.Candidate.Status,
		"存储读不到是 unavailable（不是 failed，也不是 ok）")
	require.Equal(t, cdualrun.ChainStatusOK, day.Authority.Status)
	require.NotNil(t, day.Authority.Equity)
	assert.Equal(t, cdualrun.ConclusionUnavailable, day.Diff.Conclusion)

	// 切换前旧链始终可读：权威链的权益状态仍在，且停在当日。
	authorityState, err := deps.Equity.LoadPaperEquity(context.Background(), dualAuthorityPaper)
	require.NoError(t, err)
	assert.Equal(t, "2026-06-01", authorityState.LastDay)
	assert.Greater(t, authorityState.Equity, 0.0)

	// 候选链一天都没落状态（失败在读，不在写）。
	_, err = base.Equity.LoadPaperEquity(context.Background(), dualCandidatePaper)
	require.ErrorIs(t, err, storage.ErrPaperEquityNotFound)
}

// TestPaperdayDualRunCaliberMismatchRunsNothing 证明口径不一致时一天都不跑、不写状态。
func TestPaperdayDualRunCaliberMismatchRunsNothing(t *testing.T) {
	tolerance := dualTolerance(t)
	spec := dualSpecFor(t, tolerance, dualShadowSpecHash)
	// 候选链实际口径锁与 spec 不同（模拟「候选链跑在另一份口径上」）。
	chains := []DualRunChain{
		{Chain: dualrun.ChainCandidate, Spec: makeChainSpec(t, dualCandidatePaper, spec.CandidateDefinitionHash), ShadowSpecHash: strings.Repeat("d", 64)},
		{Chain: dualrun.ChainAuthority, Spec: makeChainSpec(t, dualAuthorityPaper, spec.AuthorityDefinitionHash), ShadowSpecHash: spec.ShadowSpecHash},
	}
	deps := newDualRunDeps(t)
	sink := &captureSink{}
	executor, inputs, err := NewDualRunExecutor(deps, chains, sink)
	require.NoError(t, err)

	result, err := executor.Execute(context.Background(), dualrun.Input{
		Spec:      spec,
		Tolerance: tolerance,
		Days:      []string{"2026-06-01", "2026-06-02"},
		Candidate: inputs[dualrun.ChainCandidate],
		Authority: inputs[dualrun.ChainAuthority],
	})
	require.NoError(t, err)

	assert.Equal(t, dualrun.RunAborted, result.Status)
	assert.Empty(t, result.Days)
	assert.Equal(t, cdualrun.ConclusionUnavailable, result.Conclusion.Conclusion)
	assert.Contains(t, result.Conclusion.Reason, "shadow_spec_hash")
	assert.Empty(t, sink.evidence, "拒比没有差异报告")

	state := deps.Equity.(*fakeEquity)
	assert.Empty(t, state.states, "拒比不得推进任何一条链的状态")
	assert.Equal(t, 0, state.saves)
}

// TestNewDualRunExecutorRejectsBadWiring 钉住装配期的 fail-closed。
func TestNewDualRunExecutorRejectsBadWiring(t *testing.T) {
	deps := newDualRunDeps(t)
	candidate := makeChainSpec(t, dualCandidatePaper, strings.Repeat("a", 64))
	authority := makeChainSpec(t, dualAuthorityPaper, strings.Repeat("b", 64))

	_, _, err := NewDualRunExecutor(deps, []DualRunChain{
		{Chain: dualrun.ChainCandidate, Spec: candidate, ShadowSpecHash: dualShadowSpecHash},
	}, &captureSink{})
	require.Error(t, err, "缺权威链必须拒绝装配")
	assert.Contains(t, err.Error(), "authority")

	_, _, err = NewDualRunExecutor(deps, []DualRunChain{
		{Chain: dualrun.ChainCandidate, Spec: candidate, ShadowSpecHash: dualShadowSpecHash},
		{Chain: dualrun.ChainAuthority, Spec: authority, ShadowSpecHash: dualShadowSpecHash},
	}, nil)
	require.Error(t, err, "没有证据 sink 必须拒绝装配")
	assert.Contains(t, err.Error(), "sink")

	_, _, err = NewDualRunExecutor(deps, []DualRunChain{
		{Chain: dualrun.ChainCandidate, Spec: candidate, ShadowSpecHash: dualShadowSpecHash},
		{Chain: dualrun.ChainAuthority, Spec: makeChainSpec(t, dualCandidatePaper, strings.Repeat("b", 64)), ShadowSpecHash: dualShadowSpecHash},
	}, &captureSink{})
	require.Error(t, err, "两条链共用一个 paper_id 必须拒绝")
	assert.Contains(t, err.Error(), "paper_id")
}

// TestPaperdayChainRunnerMapsFiveDimensions 钉住 v1 的指标映射（容差表点名的就是这五项）。
func TestPaperdayChainRunnerMapsFiveDimensions(t *testing.T) {
	deps := newDualRunDeps(t)
	candidate := makeChainSpec(t, dualCandidatePaper, strings.Repeat("a", 64))
	executor, inputs, err := NewDualRunExecutor(deps, []DualRunChain{
		{Chain: dualrun.ChainCandidate, Spec: candidate, ShadowSpecHash: dualShadowSpecHash},
		{Chain: dualrun.ChainAuthority, Spec: makeChainSpec(t, dualAuthorityPaper, strings.Repeat("b", 64)), ShadowSpecHash: dualShadowSpecHash},
	}, &captureSink{})
	require.NoError(t, err)

	outcome, err := executor.Runner.RunDay(context.Background(), dualrun.ChainRequest{
		Chain:      dualrun.ChainCandidate,
		PaperID:    inputs[dualrun.ChainCandidate].PaperID,
		TradingDay: "2026-06-01",
	})
	require.NoError(t, err)
	require.Equal(t, cdualrun.ChainStatusOK, outcome.Status)
	require.NotNil(t, outcome.Equity)

	byKey := map[string]float64{}
	for _, sample := range outcome.Metrics {
		byKey[string(sample.Dimension)+"/"+sample.Metric] = sample.Value
		assert.Equal(t, 1, sample.Samples, "%s 的样本数是当日一条观测", sample.Metric)
	}
	for _, key := range []string{
		"returns/equity", "exposure/position_count", "fills/fill_count",
		"risk/max_drawdown", "stability/data_gap_days",
	} {
		_, ok := byKey[key]
		assert.True(t, ok, "v1 五维映射缺 %s", key)
	}
	// 权益 = 100×10 + 200×5 = 2000（baseline 期末持仓 × 当日收盘）。
	assert.InDelta(t, 2000, byKey["returns/equity"], 1e-9)
	assert.InDelta(t, 2, byKey["exposure/position_count"], 1e-9)

	// 同输入两次 → 同一当日事实（不写第二本账：RunDay 内部用 runDay，同日读回幂等）。
	again, err := executor.Runner.RunDay(context.Background(), dualrun.ChainRequest{
		Chain:      dualrun.ChainCandidate,
		PaperID:    inputs[dualrun.ChainCandidate].PaperID,
		TradingDay: "2026-06-01",
	})
	require.NoError(t, err)
	firstJSON, err := json.Marshal(outcome)
	require.NoError(t, err)
	secondJSON, err := json.Marshal(again)
	require.NoError(t, err)
	assert.JSONEq(t, string(firstJSON), string(secondJSON), "同日重推必须逐字相等（幂等读回）")
}
