package backtest

// actual_vs_expected_test.go —— 五维成对计算的单测（CORE-V3-M3B-ACTUAL-EXPECTED）。
//
// 四条用例对应工单验收：恰好五维且升序、缺一侧落 unavailable 且不带数值、
// 容差状态与 `dualrun.WithinTolerance` 一致、同输入两次派生指纹逐字相等。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
	cmonitor "github.com/ruoxizhnya/tellurion-contracts/monitor"

	btdualrun "tellurion/pkg/backtest/dualrun"
)

const (
	testActualRef    = "core://paper/paper-1/equity@2026-06-01"
	testActualHash   = "1111111111111111111111111111111111111111111111111111111111111111"
	testExpectedRef  = "core://runs/run-1/result@2026-06-01T00:00:00Z"
	testExpectedHash = "2222222222222222222222222222222222222222222222222222222222222222"
)

// fiveDimensionTolerance 造一张五维齐全的容差表（v1 日循环能诚实回答的五个指标）。
func fiveDimensionTolerance(t *testing.T) cdualrun.Tolerance {
	t.Helper()
	tolerance := cdualrun.Tolerance{
		ToleranceID: "actual-vs-expected-test",
		Version:     cdualrun.ToleranceVersion,
		Items: []cdualrun.ToleranceItem{
			{Dimension: cdualrun.DimensionReturns, Metric: "equity_ratio", AbsTolerance: 0.01, MinSamples: 1},
			{Dimension: cdualrun.DimensionExposure, Metric: "position_count", RelTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionFills, Metric: "fill_count", AbsTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionRisk, Metric: "max_drawdown", RelTolerance: 0.1, MinSamples: 1},
			{Dimension: cdualrun.DimensionStability, Metric: "data_gap_days", AbsTolerance: 1, MinSamples: 1},
		},
	}
	hash, err := tolerance.ComputeContentHash()
	require.NoError(t, err)
	tolerance.ContentHash = hash
	require.NoError(t, tolerance.Validate())
	return tolerance
}

func floatPtr(v float64) *float64 { return &v }

// presentSide 造一个「读到了」的侧坐标。
func presentSide(ref, hash string) ObservedSide {
	return ObservedSide{Ref: ref, Hash: hash}
}

// sampleDimension 造一条两侧齐全、指标齐全的维度输入。
func sampleDimension(name cdualrun.Dimension, metric string, actual, expected float64) ObservedDimension {
	return ObservedDimension{
		Name:     name,
		Actual:   presentSide(testActualRef, testActualHash),
		Expected: presentSide(testExpectedRef, testExpectedHash),
		Metrics: []ObservedMetric{{
			Name:     metric,
			Actual:   floatPtr(actual),
			Expected: floatPtr(expected),
		}},
	}
}

// sampleInput 是五维俱全的正例输入：returns / exposure / stability 在容差内，
// fills / risk 超差（容差状态另有用例逐项断言）。
func sampleInput(t *testing.T) ActualVsExpectedInput {
	t.Helper()
	return ActualVsExpectedInput{
		DefinitionHash: strings.Repeat("a", 64),
		PeriodStart:    "2026-06-01",
		PeriodEnd:      "2026-06-02",
		Tolerance:      fiveDimensionTolerance(t),
		Dimensions: []ObservedDimension{
			sampleDimension(cdualrun.DimensionReturns, "equity_ratio", 1.05, 1.04),
			sampleDimension(cdualrun.DimensionExposure, "position_count", 2, 2),
			sampleDimension(cdualrun.DimensionFills, "fill_count", 0, 2),
			sampleDimension(cdualrun.DimensionRisk, "max_drawdown", 0.12, 0.10),
			sampleDimension(cdualrun.DimensionStability, "data_gap_days", 0, 0),
		},
	}
}

func dimensionByName(t *testing.T, snapshot cmonitor.ActualVsExpected, name cdualrun.Dimension) cmonitor.Dimension {
	t.Helper()
	for _, dimension := range snapshot.Dimensions {
		if dimension.Name == string(name) {
			return dimension
		}
	}
	t.Fatalf("快照里没有维度 %s", name)
	return cmonitor.Dimension{}
}

// TestActualVsExpectedFiveDimensions：恰好五维、按名字升序、契约 Validate 通过、
// 每维都带两侧坐标与指纹（present 的形状判据）。
func TestActualVsExpectedFiveDimensions(t *testing.T) {
	snapshot, err := BuildActualVsExpected(sampleInput(t))
	require.NoError(t, err)

	require.Len(t, snapshot.Dimensions, 5, "五维必须恰好 5 条（缺维是组装腿 bug，不是 absent）")
	want := []string{"exposure", "fills", "returns", "risk", "stability"}
	for i, dimension := range snapshot.Dimensions {
		assert.Equal(t, want[i], dimension.Name, "五维必须按 name 升序书写")
		assert.Equal(t, cmonitor.DimensionPresent, dimension.Status)
		assert.Equal(t, testActualRef, dimension.ActualRef)
		assert.Equal(t, testActualHash, dimension.ActualHash)
		assert.Equal(t, testExpectedRef, dimension.ExpectedRef)
		assert.Equal(t, testExpectedHash, dimension.ExpectedHash)
		require.NotEmpty(t, dimension.Metrics, "%s 是 present，必须至少一对指标", dimension.Name)
	}
	assert.Equal(t, cmonitor.CoverageComplete, snapshot.Coverage)
	assert.Empty(t, snapshot.Unresolved)
	assert.NotEmpty(t, snapshot.SnapshotID)
	assert.NotEmpty(t, snapshot.ContentHash, "派生指纹必须由内容算出")

	// Validate 已在 Build 里跑过一遍；这里显式再证一次契约自洽（含两个派生字段复算）。
	require.NoError(t, snapshot.Validate())

	// delta 必须等于两侧之差（契约要求，不得自报）。
	returns := dimensionByName(t, snapshot, cdualrun.DimensionReturns)
	require.Len(t, returns.Metrics, 1)
	assert.InDelta(t, 1.05, *returns.Metrics[0].Actual, 1e-12)
	assert.InDelta(t, 1.04, *returns.Metrics[0].Expected, 1e-12)
	assert.InDelta(t, 0.01, *returns.Metrics[0].Delta, 1e-12)
}

// TestActualVsExpectedMissingSideIsUnavailable：缺 actual / 缺 expected 都落
// `unavailable` + 具体 reason，且**不带任何数值**（不得用 0 / 上一日 / 基线值顶替）。
func TestActualVsExpectedMissingSideIsUnavailable(t *testing.T) {
	cases := []struct {
		name       string
		drop       cdualrun.Dimension
		mutate     func(*ObservedDimension)
		wantReason string
	}{
		{
			name: "缺 actual",
			drop: cdualrun.DimensionFills,
			mutate: func(dimension *ObservedDimension) {
				dimension.Actual = ObservedSide{Reason: "quant.paper_equity 里没有这张 paper 的权益状态"}
				dimension.Metrics[0].Actual = nil
			},
			wantReason: "实际侧读不到",
		},
		{
			name: "缺 expected",
			drop: cdualrun.DimensionRisk,
			mutate: func(dimension *ObservedDimension) {
				dimension.Expected = ObservedSide{Reason: "基线 run 的 result_status=failed（要求 completed）"}
				dimension.Metrics[0].Expected = nil
			},
			wantReason: "预期侧读不到",
		},
		{
			name: "两侧都在但该指标缺一侧取值",
			drop: cdualrun.DimensionStability,
			mutate: func(dimension *ObservedDimension) {
				dimension.Metrics[0].Actual = nil // 该指标实际侧没有产出
			},
			wantReason: "缺取值",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := sampleInput(t)
			for i := range in.Dimensions {
				if in.Dimensions[i].Name == tc.drop {
					tc.mutate(&in.Dimensions[i])
				}
			}
			snapshot, err := BuildActualVsExpected(in)
			require.NoError(t, err)
			require.NoError(t, snapshot.Validate())

			dimension := dimensionByName(t, snapshot, tc.drop)
			assert.Equal(t, cmonitor.DimensionUnavailable, dimension.Status)
			assert.Contains(t, dimension.Reason, tc.wantReason)
			assert.Empty(t, dimension.Metrics, "unavailable 不得带任何数值（形状上就不给）")
			assert.Empty(t, dimension.ActualRef)
			assert.Empty(t, dimension.ActualHash)
			assert.Empty(t, dimension.ExpectedRef)
			assert.Empty(t, dimension.ExpectedHash)

			// 相关指标必须登记进 unresolved：否则缺输入会被 coverage 读成完整。
			require.NotEmpty(t, snapshot.Unresolved)
			found := false
			for _, entry := range snapshot.Unresolved {
				if strings.HasPrefix(entry, string(tc.drop)+".") {
					found = true
				}
			}
			assert.True(t, found, "%s 的指标必须进 unresolved，得到 %v", tc.drop, snapshot.Unresolved)
			assert.Equal(t, cmonitor.CoverageUnavailable, snapshot.Coverage,
				"任一维 unavailable ⇒ 顶层 coverage 必须是 unavailable")
		})
	}
}

// TestActualVsExpectedToleranceStatus：within / exceeded 必须与
// `dualrun.WithinTolerance` 判出同一个结论（容差只有一份实现）。
func TestActualVsExpectedToleranceStatus(t *testing.T) {
	in := sampleInput(t)
	snapshot, err := BuildActualVsExpected(in)
	require.NoError(t, err)

	want := map[cdualrun.Dimension]cmonitor.ToleranceStatus{
		cdualrun.DimensionReturns:   cmonitor.ToleranceWithin,   // 0.01 ≤ abs 0.01
		cdualrun.DimensionExposure:  cmonitor.ToleranceWithin,   // 2 − 2 = 0
		cdualrun.DimensionFills:     cmonitor.ToleranceExceeded, // |0 − 2| > abs 0.5
		cdualrun.DimensionRisk:      cmonitor.ToleranceExceeded, // 0.02 > 0.1 × 0.10
		cdualrun.DimensionStability: cmonitor.ToleranceWithin,   // 0
	}
	items := make(map[cdualrun.Dimension]cdualrun.ToleranceItem)
	for _, item := range in.Tolerance.Items {
		items[item.Dimension] = item
	}

	for name, status := range want {
		dimension := dimensionByName(t, snapshot, name)
		require.Len(t, dimension.Metrics, 1)
		pair := dimension.Metrics[0]
		assert.Equal(t, status, pair.ToleranceStatus, "%s 的容差状态", name)
		require.NotNil(t, pair.Delta)
		require.NotNil(t, pair.Expected)
		within := btdualrun.WithinTolerance(items[name], *pair.Delta, *pair.Expected)
		assert.Equal(t, status == cmonitor.ToleranceWithin, within,
			"%s：容差状态必须与 dualrun.WithinTolerance 同一判定", name)
	}
}

// TestActualVsExpectedDeterministicSnapshot：同输入两次（维度 / 指标书写顺序不同）
// 派生指纹逐字相等。
func TestActualVsExpectedDeterministicSnapshot(t *testing.T) {
	first, err := BuildActualVsExpected(sampleInput(t))
	require.NoError(t, err)

	secondIn := sampleInput(t)
	// 打乱维度与指标书写顺序：集合语义，不得因为顺序不同产生第二个 hash。
	secondIn.Dimensions[0], secondIn.Dimensions[4] = secondIn.Dimensions[4], secondIn.Dimensions[0]
	secondIn.Dimensions[1], secondIn.Dimensions[2] = secondIn.Dimensions[2], secondIn.Dimensions[1]
	second, err := BuildActualVsExpected(secondIn)
	require.NoError(t, err)

	assert.Equal(t, first.SnapshotID, second.SnapshotID)
	assert.Equal(t, first.ContentHash, second.ContentHash)

	firstJSON, err := json.Marshal(first)
	require.NoError(t, err)
	secondJSON, err := json.Marshal(second)
	require.NoError(t, err)
	assert.JSONEq(t, string(firstJSON), string(secondJSON), "同输入两次必须逐字相等")
}

// TestActualVsExpectedRejectsFabricatedValues：某侧已声明读不到却带着取值 ⇒ 直接拒
// （破坏验证 M1「缺成交当 0」的对端）。
func TestActualVsExpectedRejectsFabricatedValues(t *testing.T) {
	in := sampleInput(t)
	for i := range in.Dimensions {
		if in.Dimensions[i].Name == cdualrun.DimensionFills {
			in.Dimensions[i].Actual = ObservedSide{Reason: "quant.paper_equity 里没有这张 paper 的权益状态"}
			// 仍然带着 0：正是「缺成交折 0」的形态。
		}
	}
	_, err := BuildActualVsExpected(in)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "不得折 0")
}

// TestTCAFiveDimensionFillPair 是 V3A-11 / R4-6 的 TCA 场景：同窗口、同成本口径下，
// 把「成交」维扩成一对成交成本指标（fill_count + slippage_bps），验证五维成对计算
// 能把「实际成交 vs 预期成交」的成本偏差收敛成可判读的 delta 与容差状态。
//
// 为什么这补上了 V3A-11：此前成交维只在 data_gap 场景验过（fill_count=0），没有
// 「同窗口、同成本」的正向对照；这里两侧用的是同一份费率 / 滑点口径（见 refs 注释），
// 实际侧是 paper 执行账、预期侧是基线 run，成交成本偏差由 slippage_bps 承载。
func TestTCAFiveDimensionFillPair(t *testing.T) {
	tolerance := func(t *testing.T) cdualrun.Tolerance {
		t.Helper()
		tol := cdualrun.Tolerance{
			ToleranceID: "tca-fill-pair-test",
			Version:     cdualrun.ToleranceVersion,
			Items: []cdualrun.ToleranceItem{
				{Dimension: cdualrun.DimensionReturns, Metric: "equity_ratio", AbsTolerance: 0.01, MinSamples: 1},
				{Dimension: cdualrun.DimensionExposure, Metric: "position_count", RelTolerance: 0.5, MinSamples: 1},
				{Dimension: cdualrun.DimensionFills, Metric: "fill_count", AbsTolerance: 0.5, MinSamples: 1},
				{Dimension: cdualrun.DimensionFills, Metric: "slippage_bps", AbsTolerance: 2.0, MinSamples: 1},
				{Dimension: cdualrun.DimensionRisk, Metric: "max_drawdown", RelTolerance: 0.1, MinSamples: 1},
				{Dimension: cdualrun.DimensionStability, Metric: "data_gap_days", AbsTolerance: 1, MinSamples: 1},
			},
		}
		hash, err := tol.ComputeContentHash()
		require.NoError(t, err)
		tol.ContentHash = hash
		require.NoError(t, tol.Validate())
		return tol
	}

	build := func(t *testing.T, actualSlippage float64) ActualVsExpectedInput {
		t.Helper()
		in := sampleInput(t)
		in.Tolerance = tolerance(t)
		// 同窗口：单一 PeriodStart/End 覆盖两侧；同成本：两侧 ref 指向同一份费率快照口径。
		in.Dimensions = []ObservedDimension{
			sampleDimension(cdualrun.DimensionReturns, "equity_ratio", 1.05, 1.04),
			sampleDimension(cdualrun.DimensionExposure, "position_count", 3, 3),
			{
				Name:     cdualrun.DimensionFills,
				Actual:   presentSide("core://paper/paper-1/fills@2026-06-01..2026-06-02", testActualHash),
				Expected: presentSide("core://runs/run-1/fills@2026-06-01..2026-06-02", testExpectedHash),
				Metrics: []ObservedMetric{
					{Name: "fill_count", Actual: floatPtr(40), Expected: floatPtr(40)},
					{Name: "slippage_bps", Actual: floatPtr(actualSlippage), Expected: floatPtr(4.0)},
				},
			},
			sampleDimension(cdualrun.DimensionRisk, "max_drawdown", 0.10, 0.10),
			sampleDimension(cdualrun.DimensionStability, "data_gap_days", 0, 0),
		}
		return in
	}

	// 正例：成交成本偏差 1.0 bps，在容差 2.0 内。
	snapshot, err := BuildActualVsExpected(build(t, 5.0))
	require.NoError(t, err)
	require.NoError(t, snapshot.Validate())
	assert.Equal(t, cmonitor.CoverageComplete, snapshot.Coverage)

	fills := dimensionByName(t, snapshot, cdualrun.DimensionFills)
	require.Len(t, fills.Metrics, 2, "成交维应同时承载 fill_count 与 slippage_bps")
	// 指标按名字升序：fill_count < slippage_bps。
	assert.Equal(t, "fill_count", fills.Metrics[0].Name)
	assert.Equal(t, "slippage_bps", fills.Metrics[1].Name)
	assert.InDelta(t, 0.0, *fills.Metrics[0].Delta, 1e-12, "成交笔数无差")
	assert.InDelta(t, 1.0, *fills.Metrics[1].Delta, 1e-12, "成交成本偏差 = 5.0 − 4.0 bps")
	assert.Equal(t, cmonitor.ToleranceWithin, fills.Metrics[1].ToleranceStatus, "1.0 bps 在 2.0 容差内")

	// 反例：偏差 3.0 bps 超出容差 ⇒ exceeded（证明该维真的会咬）。
	exceeded, err := BuildActualVsExpected(build(t, 7.0))
	require.NoError(t, err)
	exceeds := dimensionByName(t, exceeded, cdualrun.DimensionFills)
	require.Len(t, exceeds.Metrics, 2)
	assert.Equal(t, cmonitor.ToleranceExceeded, exceeds.Metrics[1].ToleranceStatus,
		"3.0 bps 超出 2.0 容差必须判 exceeded")

	// 同输入两次派生指纹一致（同窗口 / 同成本的可重放性）。
	again, err := BuildActualVsExpected(build(t, 5.0))
	require.NoError(t, err)
	assert.Equal(t, snapshot.SnapshotID, again.SnapshotID)
	assert.Equal(t, snapshot.ContentHash, again.ContentHash)
}

// TestActualVsExpectedRejectsUndocumentedTolerance：两侧都有值但容差表没声明该指标 ⇒
// 该维 unavailable（不得默认判一致）。
func TestActualVsExpectedRejectsUndocumentedTolerance(t *testing.T) {
	in := sampleInput(t)
	in.Tolerance = cdualrun.Tolerance{
		ToleranceID: "drop-returns",
		Version:     cdualrun.ToleranceVersion,
		Items: []cdualrun.ToleranceItem{
			{Dimension: cdualrun.DimensionReturns, Metric: "other_metric", AbsTolerance: 0.01, MinSamples: 1},
			{Dimension: cdualrun.DimensionExposure, Metric: "position_count", RelTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionFills, Metric: "fill_count", AbsTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionRisk, Metric: "max_drawdown", RelTolerance: 0.1, MinSamples: 1},
			{Dimension: cdualrun.DimensionStability, Metric: "data_gap_days", AbsTolerance: 1, MinSamples: 1},
		},
	}
	hash, err := in.Tolerance.ComputeContentHash()
	require.NoError(t, err)
	in.Tolerance.ContentHash = hash

	snapshot, err := BuildActualVsExpected(in)
	require.NoError(t, err)
	dimension := dimensionByName(t, snapshot, cdualrun.DimensionReturns)
	assert.Equal(t, cmonitor.DimensionUnavailable, dimension.Status)
	assert.Contains(t, dimension.Reason, "容差表未声明")
	assert.Equal(t, cmonitor.CoverageUnavailable, snapshot.Coverage)
}
