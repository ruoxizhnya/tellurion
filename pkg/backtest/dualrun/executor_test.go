package dualrun

// executor_test.go —— V3 M3a T3 的执行器单测（零 DB / 零时钟 / 零网络）。
//
// 覆盖：容差内 / 超差已归因 / 超差未归因 / 缺指标与样本不足 / 口径拒比 /
// 候选失败隔离 / 旧链不可用即止轮 / 证据载荷 / 同输入确定性 / 入参拒入。

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
)

// ── 夹具：契约 spec / 容差表 ──────────────────────────────────────

const (
	candidateDefinitionHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	authorityDefinitionHash = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	shadowSpecHash          = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	candidatePaperID        = "paper-candidate"
	authorityPaperID        = "paper-authority"
)

// testTolerance 给出一张五维齐全的容差表（每维一条，样本门槛 1）。
func testTolerance(t *testing.T) cdualrun.Tolerance {
	t.Helper()
	tolerance := cdualrun.Tolerance{
		ToleranceID: "v3m3-tolerance-v1",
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

// testSpec 用同一张容差表派生一份合法的双跑 spec（`tolerance_ref` 点名 id + hash）。
func testSpec(t *testing.T, tolerance cdualrun.Tolerance) cdualrun.Spec {
	t.Helper()
	spec := cdualrun.Spec{
		DualRunID:               "11111111111111111111111111111111",
		CandidateDefinitionHash: candidateDefinitionHash,
		CandidatePaperID:        candidatePaperID,
		AuthorityDefinitionHash: authorityDefinitionHash,
		AuthorityFreezeID:       "22222222222222222222222222222222",
		WindowStart:             "2026-06-01",
		WindowEnd:               "2026-06-05",
		CalendarRef:             "calendar://xSHE-xsSZE",
		UniverseRef:             "universe://csi300",
		CostModelRef:            "cost://sell-bps-8",
		RiskPolicyRef:           "risk://builtin-v1",
		BaselineRef:             "core://runs/run-v3m3-baseline",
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

// chainInputs 返回与 spec 同口径的两条链输入。
func chainInputs(spec cdualrun.Spec) (ChainInput, ChainInput) {
	caliber := Caliber{
		CalendarRef:    spec.CalendarRef,
		UniverseRef:    spec.UniverseRef,
		CostModelRef:   spec.CostModelRef,
		RiskPolicyRef:  spec.RiskPolicyRef,
		BaselineRef:    spec.BaselineRef,
		ShadowSpecHash: spec.ShadowSpecHash,
	}
	return ChainInput{
			Chain:          ChainCandidate,
			PaperID:        spec.CandidatePaperID,
			DefinitionHash: spec.CandidateDefinitionHash,
			Caliber:        caliber,
		}, ChainInput{
			Chain:          ChainAuthority,
			PaperID:        authorityPaperID,
			DefinitionHash: spec.AuthorityDefinitionHash,
			Caliber:        caliber,
		}
}

// testInput 组装一轮完整输入（日序 = 窗口内三个交易日）。
func testInput(t *testing.T) Input {
	t.Helper()
	tolerance := testTolerance(t)
	spec := testSpec(t, tolerance)
	candidate, authority := chainInputs(spec)
	return Input{
		Spec:      spec,
		Tolerance: tolerance,
		Days:      []string{"2026-06-01", "2026-06-02", "2026-06-03"},
		Candidate: candidate,
		Authority: authority,
		DiffRef:   "analytics://dualrun/diff/1111",
	}
}

// ── 替身 runner / sink / attributor ──────────────────────────────

// scriptedRunner 按（链, 交易日）回报预置结果，并记录调用序列。
type scriptedRunner struct {
	outcomes map[Chain]map[string]DayOutcome
	errs     map[Chain]map[string]error
	missing  map[Chain]map[string]bool // 未预置的日子按「ok + 空指标」回报
	calls    []ChainRequest
}

func newScriptedRunner() *scriptedRunner {
	return &scriptedRunner{
		outcomes: map[Chain]map[string]DayOutcome{ChainCandidate: {}, ChainAuthority: {}},
		errs:     map[Chain]map[string]error{ChainCandidate: {}, ChainAuthority: {}},
	}
}

func (r *scriptedRunner) set(chain Chain, day string, outcome DayOutcome) *scriptedRunner {
	r.outcomes[chain][day] = outcome
	return r
}

func (r *scriptedRunner) fail(chain Chain, day string, err error) *scriptedRunner {
	r.errs[chain][day] = err
	return r
}

func (r *scriptedRunner) days(chain Chain) []string {
	var out []string
	for _, call := range r.calls {
		if call.Chain == chain {
			out = append(out, call.TradingDay)
		}
	}
	return out
}

func (r *scriptedRunner) RunDay(_ context.Context, req ChainRequest) (DayOutcome, error) {
	r.calls = append(r.calls, req)
	if err, ok := r.errs[req.Chain][req.TradingDay]; ok {
		return DayOutcome{}, err
	}
	outcome, ok := r.outcomes[req.Chain][req.TradingDay]
	if !ok {
		return DayOutcome{}, errors.New("scriptedRunner: 没有预置 " + string(req.Chain) + " " + req.TradingDay)
	}
	return outcome, nil
}

// recordingSink 记录交给它的证据。
type recordingSink struct {
	evidence []Evidence
	err      error
}

func (s *recordingSink) ReportDualRunDiff(_ context.Context, ev Evidence) error {
	if s.err != nil {
		return s.err
	}
	s.evidence = append(s.evidence, ev)
	return nil
}

// fixedAttributor 返回预置归因（nil = 无法归因）。
type fixedAttributor struct {
	attributions []cdualrun.Attribution
	err          error
	calls        []AttributeRequest
}

func (a *fixedAttributor) Attribute(_ context.Context, req AttributeRequest) ([]cdualrun.Attribution, error) {
	a.calls = append(a.calls, req)
	return a.attributions, a.err
}

// okOutcome 造一条「ok 且有五维指标」的当日事实。
func okOutcome(runID string, equity, fillCount, drawdown, gapDays, positions float64) DayOutcome {
	return DayOutcome{
		RunID:     runID,
		Equity:    &equity,
		FillCount: int(fillCount),
		Status:    cdualrun.ChainStatusOK,
		Metrics: []MetricSample{
			{Dimension: cdualrun.DimensionReturns, Metric: "equity", Value: equity, Samples: 1},
			{Dimension: cdualrun.DimensionExposure, Metric: "position_count", Value: positions, Samples: 1},
			{Dimension: cdualrun.DimensionFills, Metric: "fill_count", Value: fillCount, Samples: 1},
			{Dimension: cdualrun.DimensionRisk, Metric: "max_drawdown", Value: drawdown, Samples: 1},
			{Dimension: cdualrun.DimensionStability, Metric: "data_gap_days", Value: gapDays, Samples: 1},
		},
	}
}

// balancedRunner 让两条链在三个交易日的指标完全相同（默认全一致）。
func balancedRunner() *scriptedRunner {
	runner := newScriptedRunner()
	for _, day := range []string{"2026-06-01", "2026-06-02", "2026-06-03"} {
		runner.set(ChainCandidate, day, okOutcome("run-candidate-"+day, 1_000_000, 0, 0, 0, 3))
		runner.set(ChainAuthority, day, okOutcome("run-authority-"+day, 1_000_000, 0, 0, 0, 3))
	}
	return runner
}

// ── 用例 1：容差内一致 / 超差已归因 ────────────────────────────────

// TestDualRunDiffWithinToleranceOrAttributed 是出口证据「差异在声明容差内，或有归因」
// 的两条腿：同口径同日指标相同 ⇒ consistent；超差但归因到闭集 ⇒ inconsistent_attributed。
func TestDualRunDiffWithinToleranceOrAttributed(t *testing.T) {
	in := testInput(t)

	t.Run("容差内 ⇒ consistent", func(t *testing.T) {
		runner := balancedRunner()
		// 当日权益差 100（abs_tolerance=1、rel_tolerance=0.001 ⇒ 相对容差 1000）
		runner.set(ChainCandidate, "2026-06-02", okOutcome("run-candidate-0602", 1_000_100, 0, 0, 0, 3))
		sink := &recordingSink{}
		executor := &Executor{Runner: runner, Sink: sink}

		result, err := executor.Execute(context.Background(), in)
		require.NoError(t, err)

		assert.Equal(t, RunCompleted, result.Status)
		assert.Equal(t, cdualrun.ConclusionConsistent, result.Conclusion.Conclusion)
		assert.Empty(t, result.Conclusion.ExceedItems, "consistent 不得带 exceed_items")
		require.Len(t, result.Days, 3)
		for _, day := range result.Days {
			assert.Equal(t, cdualrun.ConclusionConsistent, day.Diff.Conclusion, "%s 应在容差内", day.TradingDay)
			assert.Empty(t, day.Diff.ExceedItems)
		}
		require.Len(t, sink.evidence, 1, "一轮双跑只上报一份 dual_run_diff 证据")
		assert.Equal(t, cdualrun.ConclusionConsistent, sink.evidence[0].Conclusion.Conclusion)
	})

	t.Run("超差且已归因 ⇒ inconsistent_attributed", func(t *testing.T) {
		runner := balancedRunner()
		// 权益差 50,000：abs 1 / rel 1e-3 都挡不住 ⇒ 超差。
		runner.set(ChainCandidate, "2026-06-02", okOutcome("run-candidate-0602", 1_050_000, 0, 0, 0, 3))
		attributor := &fixedAttributor{attributions: []cdualrun.Attribution{
			cdualrun.AttributionCost, cdualrun.AttributionCost, // 重复也要去重
		}}
		sink := &recordingSink{}
		executor := &Executor{Runner: runner, Sink: sink, Attributor: attributor}

		result, err := executor.Execute(context.Background(), in)
		require.NoError(t, err)

		assert.Equal(t, RunCompleted, result.Status)
		require.Len(t, attributor.calls, 1, "只在超差的那一天问归因")
		assert.Equal(t, "2026-06-02", attributor.calls[0].TradingDay)
		require.Len(t, attributor.calls[0].ExceedItems, 1)
		assert.Equal(t, "equity", attributor.calls[0].ExceedItems[0].Metric)

		day := result.Days[1]
		require.Equal(t, cdualrun.ConclusionInconsistentAttributed, day.Diff.Conclusion)
		assert.Equal(t, []cdualrun.Attribution{cdualrun.AttributionCost}, day.Diff.AttributedTo)
		require.Len(t, day.Diff.ExceedItems, 1)
		assert.InDelta(t, 50_000, day.Diff.ExceedItems[0].Delta, 1e-9)

		assert.Equal(t, cdualrun.ConclusionInconsistentAttributed, result.Conclusion.Conclusion)
		require.NotEmpty(t, result.Conclusion.AttributedTo, "inconsistent_attributed 必须带归因")
		require.NotEmpty(t, result.Conclusion.ExceedItems)
		assert.Equal(t, cdualrun.ConclusionInconsistentAttributed, sink.evidence[0].Conclusion.Conclusion)
	})
}

// ── 用例 2：超差未归因 ⇒ inconclusive ────────────────────────────

// TestDualRunUnattributedIsInconclusive 钉住「未归因不得宣称一致」。
func TestDualRunUnattributedIsInconclusive(t *testing.T) {
	in := testInput(t)

	cases := []struct {
		name       string
		attributor Attributor
		reason     string
	}{
		{name: "未接归因端口", attributor: nil, reason: "未接归因端口"},
		{name: "归因端口返回空", attributor: &fixedAttributor{}, reason: "无法归因"},
		{name: "归因端口读不到", attributor: &fixedAttributor{err: errors.New("analytics 503")}, reason: "归因端口读不到"},
		{name: "归因端口返回闭集外的值", attributor: &fixedAttributor{
			attributions: []cdualrun.Attribution{"oops"},
		}, reason: "闭集外"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := balancedRunner()
			runner.set(ChainAuthority, "2026-06-03", okOutcome("run-authority-0603", 900_000, 0, 0, 0, 3))
			sink := &recordingSink{}
			executor := &Executor{Runner: runner, Sink: sink, Attributor: tc.attributor}

			result, err := executor.Execute(context.Background(), in)
			require.NoError(t, err)

			day := result.Days[2]
			require.Equal(t, cdualrun.ConclusionInconclusive, day.Diff.Conclusion)
			require.NotEmpty(t, day.Diff.Reason, "inconclusive 必须写 reason")
			assert.Contains(t, day.Diff.Reason, tc.reason)
			assert.Empty(t, day.Diff.AttributedTo, "inconclusive 不得带归因")
			require.NotEmpty(t, day.Diff.ExceedItems, "超差条目必须留给复核")

			assert.Equal(t, cdualrun.ConclusionInconclusive, result.Conclusion.Conclusion)
			assert.NotEmpty(t, result.Conclusion.Reason)
			assert.Empty(t, result.Conclusion.AttributedTo)
		})
	}
}

// ── 用例 3：缺指标 / 样本不足 ⇒ unavailable（不折 0、不判一致）──────

// TestDualRunMissingMetricsIsUnavailable 钉住「没查 ≠ 查了没超差」。
func TestDualRunMissingMetricsIsUnavailable(t *testing.T) {
	in := testInput(t)

	t.Run("缺一项指标", func(t *testing.T) {
		runner := balancedRunner()
		authority := okOutcome("run-authority-0602", 1_000_000, 0, 0, 0, 3)
		authority.Metrics = authority.Metrics[:len(authority.Metrics)-1] // 缺 stability
		runner.set(ChainAuthority, "2026-06-02", authority)
		sink := &recordingSink{}

		result, err := (&Executor{Runner: runner, Sink: sink}).Execute(context.Background(), in)
		require.NoError(t, err)

		day := result.Days[1]
		require.Equal(t, cdualrun.ConclusionUnavailable, day.Diff.Conclusion)
		assert.Contains(t, day.Diff.Reason, "stability/data_gap_days")
		assert.Equal(t, cdualrun.ConclusionUnavailable, result.Conclusion.Conclusion)
	})

	t.Run("样本不足 min_samples", func(t *testing.T) {
		tolerance := testTolerance(t)
		for i := range tolerance.Items {
			if tolerance.Items[i].Metric == "equity" {
				tolerance.Items[i].MinSamples = 2
			}
		}
		hash, err := tolerance.ComputeContentHash()
		require.NoError(t, err)
		tolerance.ContentHash = hash
		spec := testSpec(t, tolerance)
		candidate, authority := chainInputs(spec)

		runner := balancedRunner()
		sink := &recordingSink{}
		result, err := (&Executor{Runner: runner, Sink: sink}).Execute(context.Background(), Input{
			Spec:      spec,
			Tolerance: tolerance,
			Days:      []string{"2026-06-01"},
			Candidate: candidate,
			Authority: authority,
		})
		require.NoError(t, err)

		require.Len(t, result.Days, 1)
		require.Equal(t, cdualrun.ConclusionUnavailable, result.Days[0].Diff.Conclusion)
		assert.Contains(t, result.Days[0].Diff.Reason, "min_samples=2")
	})
}

// ── 用例 4：口径先拒（任一引用不一致都不比较）────────────────────

// TestDualRunRejectsCaliberMismatch 逐项钉住 D-3 的「先比口径，再比数字」。
func TestDualRunRejectsCaliberMismatch(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Input)
		field  string
	}{
		{"shadow_spec_hash", func(in *Input) { in.Candidate.Caliber.ShadowSpecHash = "d" + shadowSpecHash[1:] }, "shadow_spec_hash"},
		{"cost_model_ref", func(in *Input) { in.Authority.Caliber.CostModelRef = "cost://other" }, "cost_model_ref"},
		{"risk_policy_ref", func(in *Input) { in.Candidate.Caliber.RiskPolicyRef = "risk://other" }, "risk_policy_ref"},
		{"baseline_ref", func(in *Input) { in.Authority.Caliber.BaselineRef = "core://runs/other" }, "baseline_ref"},
		{"universe_ref", func(in *Input) { in.Candidate.Caliber.UniverseRef = "universe://csi500" }, "universe_ref"},
		{"calendar_ref", func(in *Input) { in.Authority.Caliber.CalendarRef = "calendar://xSHG" }, "calendar_ref"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := testInput(t)
			tc.mutate(&in)
			runner := balancedRunner()
			sink := &recordingSink{}

			result, err := (&Executor{Runner: runner, Sink: sink}).Execute(context.Background(), in)
			require.NoError(t, err, "口径不一致是结论，不是调用错误")

			assert.Equal(t, RunAborted, result.Status)
			assert.Empty(t, result.Days, "口径不一致时一天都不跑")
			assert.Equal(t, cdualrun.ConclusionUnavailable, result.Conclusion.Conclusion)
			assert.Contains(t, result.Conclusion.Reason, tc.field)
			assert.Empty(t, runner.calls, "拒比必须在调用 runner 之前")
			assert.Empty(t, sink.evidence, "没跑就没有差异报告")
		})
	}

	t.Run("候选定义身份不符", func(t *testing.T) {
		in := testInput(t)
		in.Candidate.DefinitionHash = authorityDefinitionHash
		result, err := (&Executor{Runner: balancedRunner(), Sink: &recordingSink{}}).Execute(context.Background(), in)
		require.NoError(t, err)
		assert.Equal(t, RunAborted, result.Status)
		assert.Contains(t, result.Conclusion.Reason, "candidate_definition_hash")
	})
}

// ── 用例 5：候选失败隔离 / 旧链不可用即止轮 ───────────────────────

// TestCandidateFailureDoesNotAffectAuthority 钉住「候选失败只停候选」。
func TestCandidateFailureDoesNotAffectAuthority(t *testing.T) {
	in := testInput(t)
	runner := balancedRunner()
	runner.fail(ChainCandidate, "2026-06-02", errors.New("candidate store down"))
	sink := &recordingSink{}

	result, err := (&Executor{Runner: runner, Sink: sink}).Execute(context.Background(), in)
	require.NoError(t, err)

	assert.Equal(t, RunStopped, result.Status)
	assert.Equal(t, StopCandidateFailed, result.StopKind)
	assert.Contains(t, result.Reason, "2026-06-02")

	require.Len(t, result.Days, 2, "失败当日仍要落一行（旧链的事实不能丢）")
	failedDay := result.Days[1]
	assert.Equal(t, cdualrun.ChainStatusFailed, failedDay.Candidate.Status)
	assert.Contains(t, failedDay.Candidate.Reason, "candidate store down")
	require.Equal(t, cdualrun.ChainStatusOK, failedDay.Authority.Status, "候选失败不得污染旧链当日事实")
	require.NotNil(t, failedDay.Authority.Equity)
	assert.Equal(t, "run-authority-2026-06-02", failedDay.Authority.RunID)
	assert.Equal(t, cdualrun.ConclusionUnavailable, failedDay.Diff.Conclusion)
	assert.NotEmpty(t, failedDay.Diff.Reason)

	assert.Equal(t, []string{"2026-06-01", "2026-06-02"}, runner.days(ChainAuthority),
		"候选失败当日旧链仍已跑过（隔离：停的是候选，不是整轮旧链）")
	assert.Equal(t, cdualrun.ConclusionUnavailable, result.Conclusion.Conclusion)
	require.Len(t, sink.evidence, 1, "中止的一轮同样要留证据（结论 unavailable + 原因）")
	assert.NotEmpty(t, sink.evidence[0].Conclusion.Reason)
}

// TestAuthorityUnavailableAbortsWithoutComparison 钉住「旧链不可用 ⇒ aborted 且不产对照」。
func TestAuthorityUnavailableAbortsWithoutComparison(t *testing.T) {
	in := testInput(t)
	runner := balancedRunner()
	runner.set(ChainAuthority, "2026-06-02", DayOutcome{
		Status: cdualrun.ChainStatusUnavailable,
		Reason: "行情表 503",
	})
	sink := &recordingSink{}

	result, err := (&Executor{Runner: runner, Sink: sink}).Execute(context.Background(), in)
	require.NoError(t, err)

	assert.Equal(t, RunAborted, result.Status)
	assert.Equal(t, StopAuthorityLost, result.StopKind)
	require.Len(t, result.Days, 2)
	failedDay := result.Days[1]
	assert.Equal(t, cdualrun.ChainStatusUnavailable, failedDay.Candidate.Status,
		"旧链不可用时候选链当日不得开跑")
	assert.Contains(t, failedDay.Candidate.Reason, "不产出对照")
	assert.Equal(t, cdualrun.ConclusionUnavailable, failedDay.Diff.Conclusion)

	// 候选链只跑过第一天：第二天在旧链失败时就没有再跑。
	assert.Equal(t, []string{"2026-06-01"}, runner.days(ChainCandidate))
	assert.Equal(t, cdualrun.ConclusionUnavailable, result.Conclusion.Conclusion)
}

// ── 用例 6：证据载荷 ────────────────────────────────────────────

// TestDualRunEvidencePayload 钉住 `run_evidence(kind=dual_run_diff)` 的载荷形状。
func TestDualRunEvidencePayload(t *testing.T) {
	in := testInput(t)
	sink := &recordingSink{}

	result, err := (&Executor{Runner: balancedRunner(), Sink: sink}).Execute(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, result.Evidence)
	require.Len(t, sink.evidence, 1)

	evidence := sink.evidence[0]
	assert.Equal(t, EvidenceKind, evidence.Kind)
	assert.Equal(t, "dual_run_diff", evidence.Kind)
	assert.Equal(t, in.Spec.DualRunID, evidence.DualRunID)
	assert.Equal(t, in.DiffRef, evidence.DiffRef)
	assert.Equal(t, result.Conclusion, evidence.Conclusion)
	assert.Len(t, evidence.DailyHashes, len(result.Days))
	assert.Len(t, evidence.ReportHash, 64)
	assert.Regexp(t, "^[0-9a-f]{64}$", evidence.ReportHash)

	// 逐日指纹必须能被外部复算（编排侧落账后对账用）。
	for i, day := range result.Days {
		want, err := day.ComputeHash()
		require.NoError(t, err)
		assert.Equal(t, want, evidence.DailyHashes[i])
	}
}

// TestDualRunSinkFailureIsLoud 钉住「证据上报失败必须响亮」，不得当作跑完了。
func TestDualRunSinkFailureIsLoud(t *testing.T) {
	in := testInput(t)
	sink := &recordingSink{err: errors.New("orchestration 503")}

	result, err := (&Executor{Runner: balancedRunner(), Sink: sink}).Execute(context.Background(), in)
	require.Error(t, err, "证据没有上报成功就不是 completed")
	assert.Contains(t, err.Error(), "orchestration 503")
	assert.Empty(t, result.Days, "上报失败时结果不返回（调用方不得据此落账）")
}

// ── 用例 7：同输入确定性 ─────────────────────────────────────────

// TestDualRunDeterministic 钉住 `-count=2` 与跨进程重放：同输入两次逐字相等。
func TestDualRunDeterministic(t *testing.T) {
	in := testInput(t)
	in.Candidate, in.Authority = chainInputs(in.Spec)
	// 造一天超差（并归因），让结论里同时有 exceed_items 与 attributed_to。
	build := func() (*scriptedRunner, *recordingSink) {
		runner := balancedRunner()
		runner.set(ChainCandidate, "2026-06-02", okOutcome("run-candidate-0602", 1_050_000, 0, 0, 0, 3))
		return runner, &recordingSink{}
	}

	run := func() (Result, *recordingSink) {
		runner, sink := build()
		executor := &Executor{
			Runner:     runner,
			Sink:       sink,
			Attributor: &fixedAttributor{attributions: []cdualrun.Attribution{cdualrun.AttributionTiming}},
		}
		result, err := executor.Execute(context.Background(), in)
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
	assert.Equal(t, firstSink.evidence[0].ReportHash, secondSink.evidence[0].ReportHash,
		"同输入两次的窗口汇总指纹必须相等")
}

// ── 用例 8：入参拒入（调用方 / 装配错误，一条日账都不落）──────────

// TestDualRunRejectsInvalidInput 钉住 fail-closed 的入参面。
func TestDualRunRejectsInvalidInput(t *testing.T) {
	t.Run("没有 runner", func(t *testing.T) {
		_, err := (&Executor{Sink: &recordingSink{}}).Execute(context.Background(), testInput(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "runner")
	})

	t.Run("没有证据 sink", func(t *testing.T) {
		_, err := (&Executor{Runner: balancedRunner()}).Execute(context.Background(), testInput(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sink")
	})

	t.Run("tolerance_ref 不点名容差表", func(t *testing.T) {
		in := testInput(t)
		in.Spec.ToleranceRef = "tolerance://someone-else"
		hash, err := in.Spec.ComputeSpecHash()
		require.NoError(t, err)
		in.Spec.SpecHash = hash
		_, err = (&Executor{Runner: balancedRunner(), Sink: &recordingSink{}}).Execute(context.Background(), in)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "tolerance_ref")
	})

	t.Run("日序落在窗口外", func(t *testing.T) {
		in := testInput(t)
		in.Days = []string{"2026-06-01", "2026-06-09"}
		_, err := (&Executor{Runner: balancedRunner(), Sink: &recordingSink{}}).Execute(context.Background(), in)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "窗口")
	})

	t.Run("日序乱序", func(t *testing.T) {
		in := testInput(t)
		in.Days = []string{"2026-06-02", "2026-06-01"}
		_, err := (&Executor{Runner: balancedRunner(), Sink: &recordingSink{}}).Execute(context.Background(), in)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "升序")
	})

	t.Run("两链身份互换", func(t *testing.T) {
		in := testInput(t)
		in.Candidate, in.Authority = in.Authority, in.Candidate
		_, err := (&Executor{Runner: balancedRunner(), Sink: &recordingSink{}}).Execute(context.Background(), in)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "身份不得互换")
	})
}

// TestDualRunRunnerOkWithoutIdentityIsFailed 钉住 runner 违反「ok ⇒ 有 run_id / 净值」时
// 不被当作可比较的一天。
func TestDualRunRunnerOkWithoutIdentityIsFailed(t *testing.T) {
	in := testInput(t)
	runner := balancedRunner()
	noEquity := okOutcome("run-candidate-0602", 1_000_000, 0, 0, 0, 3)
	noEquity.Equity = nil
	runner.set(ChainCandidate, "2026-06-02", noEquity)

	result, err := (&Executor{Runner: runner, Sink: &recordingSink{}}).Execute(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, RunStopped, result.Status)
	require.Len(t, result.Days, 2)
	assert.Equal(t, cdualrun.ChainStatusFailed, result.Days[1].Candidate.Status)
	assert.Contains(t, result.Days[1].Candidate.Reason, "净值")
}
