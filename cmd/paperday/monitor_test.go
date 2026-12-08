package main

// monitor_test.go —— 五维实际 vs 预期只读端点的单测（CORE-V3-M3B-ACTUAL-EXPECTED）。
//
// 三条主腿对应工单验收：
//   - 五维全 present 的正例（200 + 契约 Validate 通过 + 只读：不写任何状态）；
//   - 缺 baseline / baseline 未完成 ⇒ 对应维 unavailable（不当成「实际=预期」）；
//   - 缺 actual（paper 还没推进）⇒ 成交维 unavailable，**不是** 0 与预期相等。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
	cmonitor "github.com/ruoxizhnya/tellurion-contracts/monitor"

	"tellurion/pkg/storage"
)

// ─── 替身 ────────────────────────────────────────────────────────────

// failingMonitorEquity 让权益面读失败（模拟「库读不到」⇒ 503，不得折成缺数据）。
type failingMonitorEquity struct{ err error }

func (f failingMonitorEquity) LoadPaperEquity(context.Context, string) (*storage.PaperEquityState, error) {
	return nil, f.err
}

func (f failingMonitorEquity) SavePaperEquity(context.Context, *storage.PaperEquityState) (*storage.PaperEquityState, error) {
	return nil, f.err
}

// failingMonitorBaseline 让基线面读失败（同上）。
type failingMonitorBaseline struct{ err error }

func (f failingMonitorBaseline) GetBacktestResult(context.Context, string) (*storage.BacktestResultRecord, error) {
	return nil, f.err
}

// ─── 夹具 ────────────────────────────────────────────────────────────

// actualExpectedTolerance 是 v1 五维端点能诚实回答的指标名（与 monitor.go 的表一致）。
func actualExpectedTolerance(t *testing.T) cdualrun.Tolerance {
	t.Helper()
	tolerance := cdualrun.Tolerance{
		ToleranceID: "paperday-actual-expected-v1",
		Version:     cdualrun.ToleranceVersion,
		Items: []cdualrun.ToleranceItem{
			{Dimension: cdualrun.DimensionReturns, Metric: metricEquityRatio, AbsTolerance: 0.01, MinSamples: 1},
			{Dimension: cdualrun.DimensionExposure, Metric: metricPositionCount, RelTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionFills, Metric: metricFillCount, AbsTolerance: 0.5, MinSamples: 1},
			{Dimension: cdualrun.DimensionRisk, Metric: metricMaxDrawdown, AbsTolerance: 0.001, MinSamples: 1},
			{Dimension: cdualrun.DimensionStability, Metric: metricDataGapDays, AbsTolerance: 1, MinSamples: 1},
		},
	}
	hash, err := tolerance.ComputeContentHash()
	require.NoError(t, err)
	tolerance.ContentHash = hash
	return tolerance
}

// advancedPaperState 造一张已推进到 2026-06-01 的权益状态（只读面就是读它）。
func advancedPaperState() *storage.PaperEquityState {
	return &storage.PaperEquityState{
		PaperID:       "paper-1",
		Equity:        1_050_000,
		Positions:     map[string]float64{"600519.SH": 100, "000858.SZ": 200},
		PeakEquity:    1_100_000,
		LastGapDays:   0,
		InitialEquity: 1_000_000,
		LastDay:       "2026-06-01",
	}
}

// monitorDeps 装配端点依赖：权益状态已推进，基线是 run-1 的 completed 结果。
func monitorDeps(t *testing.T) *RunnerDeps {
	t.Helper()
	equity := newFakeEquity()
	equity.states["paper-1"] = advancedPaperState()
	return &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   equity,
		Logger:   zerolog.Nop(),
	}
}

func monitorRequest(t *testing.T) actualVsExpectedRequest {
	t.Helper()
	return actualVsExpectedRequest{
		Spec:        makeSpec(t, "paper-1"),
		Tolerance:   actualExpectedTolerance(t),
		PeriodStart: "2026-06-01",
		PeriodEnd:   "2026-06-02",
	}
}

func doActualVsExpected(t *testing.T, deps *RunnerDeps, req actualVsExpectedRequest) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(req)
	require.NoError(t, err)
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/paper/actual-vs-expected", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	handleActualVsExpected(c, deps)
	return w
}

// parseSnapshot 用契约的**严格**解码 + Validate 读响应体（未知字段 / 指纹不复算即红）。
func parseSnapshot(t *testing.T, w *httptest.ResponseRecorder) cmonitor.ActualVsExpected {
	t.Helper()
	snapshot, err := cmonitor.ParseActualVsExpected(w.Body.Bytes())
	require.NoError(t, err, "响应体必须是合法快照：%s", w.Body.String())
	return snapshot
}

func monitorDimension(t *testing.T, snapshot cmonitor.ActualVsExpected, name cdualrun.Dimension) cmonitor.Dimension {
	t.Helper()
	for _, dimension := range snapshot.Dimensions {
		if dimension.Name == string(name) {
			return dimension
		}
	}
	t.Fatalf("快照里没有维度 %s", name)
	return cmonitor.Dimension{}
}

// ─── 用例 ────────────────────────────────────────────────────────────

// TestPaperdayActualVsExpectedAllDimensionsPresent：五维全 present 的正例。
//
// actual = paper 执行账（权益比 1.05、2 只持仓、0 成交、回撤 0.045455、缺口 0）；
// expected = 基线 run（权益比 1.05、2 只净多头、2 笔成交、回撤 0、没有 data_gap_skipped）。
// 断言端点**只读**：权益状态一次都没被写回。
func TestPaperdayActualVsExpectedAllDimensionsPresent(t *testing.T) {
	deps := monitorDeps(t)
	w := doActualVsExpected(t, deps, monitorRequest(t))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	snapshot := parseSnapshot(t, w)
	require.Len(t, snapshot.Dimensions, 5)
	assert.Equal(t, cmonitor.CoverageComplete, snapshot.Coverage)
	assert.Empty(t, snapshot.Unresolved)
	for _, dimension := range snapshot.Dimensions {
		require.Equal(t, cmonitor.DimensionPresent, dimension.Status, "%s 应 present：%s", dimension.Name, dimension.Reason)
		assert.Contains(t, dimension.ActualRef, "core://paper/paper-1/equity@2026-06-01")
		assert.Contains(t, dimension.ExpectedRef, "core://runs/run-1/result@")
	}

	returns := monitorDimension(t, snapshot, cdualrun.DimensionReturns).Metrics[0]
	assert.InDelta(t, 1.05, *returns.Actual, 1e-9, "实际 = 权益 / 种子权益")
	assert.InDelta(t, 1.05, *returns.Expected, 1e-9, "预期 = 基线期末 / 期初总权益")
	assert.Equal(t, cmonitor.ToleranceWithin, returns.ToleranceStatus)

	fills := monitorDimension(t, snapshot, cdualrun.DimensionFills).Metrics[0]
	assert.InDelta(t, 0, *fills.Actual, 1e-12, "buy-and-hold v1 成交确为 0（事实，不是缺测）")
	assert.InDelta(t, 2, *fills.Expected, 1e-12)
	assert.Equal(t, cmonitor.ToleranceExceeded, fills.ToleranceStatus)

	risk := monitorDimension(t, snapshot, cdualrun.DimensionRisk).Metrics[0]
	assert.InDelta(t, 50000.0/1100000.0, *risk.Actual, 1e-6)
	assert.InDelta(t, 0, *risk.Expected, 1e-12)

	// 只读语义：不得推进 / 写回权益状态。
	assert.Equal(t, 0, deps.Equity.(*fakeEquity).saves, "只读端点不得写 quant.paper_equity")
}

// TestPaperdayActualVsExpectedMissingBaselineIsUnavailable：缺 baseline / 未完成 ⇒
// 对应维 unavailable（不折 0、不当成「实际=预期」）。
func TestPaperdayActualVsExpectedMissingBaselineIsUnavailable(t *testing.T) {
	cases := []struct {
		name     string
		baseline BaselineReader
	}{
		{
			name:     "run 不存在",
			baseline: &fakeBaseline{},
		},
		{
			name: "run 未完成",
			baseline: &fakeBaseline{rec: func() *storage.BacktestResultRecord {
				rec := makeBaselineResult(t)
				rec.ResultStatus = "failed"
				return rec
			}()},
		},
		{
			name: "明细已按保留期清理",
			baseline: &fakeBaseline{rec: func() *storage.BacktestResultRecord {
				rec := makeBaselineResult(t)
				rec.DetailPurgedAt = &rec.CreatedAt
				return rec
			}()},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			equity := newFakeEquity()
			equity.states["paper-1"] = advancedPaperState()
			deps := &RunnerDeps{Baseline: tc.baseline, Equity: equity, Logger: zerolog.Nop()}

			w := doActualVsExpected(t, deps, monitorRequest(t))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())

			snapshot := parseSnapshot(t, w)
			require.Len(t, snapshot.Dimensions, 5)
			assert.Equal(t, cmonitor.CoverageUnavailable, snapshot.Coverage)
			for _, dimension := range snapshot.Dimensions {
				assert.Equal(t, cmonitor.DimensionUnavailable, dimension.Status,
					"%s 缺基线时必须 unavailable，不得用实际值冒充预期", dimension.Name)
				assert.Contains(t, dimension.Reason, "预期侧读不到")
				assert.Empty(t, dimension.Metrics, "unavailable 不得带任何数值")
			}
		})
	}
}

// TestPaperdayActualVsExpectedMissingActualIsNotZero：paper 还没推进（没有权益状态）⇒
// 实际侧五维全部 unavailable；**成交维不得被写成 0 再与预期的 0 判成一致**
// （破坏验证 M1 的对端）。
func TestPaperdayActualVsExpectedMissingActualIsNotZero(t *testing.T) {
	deps := &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   newFakeEquity(), // 没有 paper-1 的状态
		Logger:   zerolog.Nop(),
	}
	w := doActualVsExpected(t, deps, monitorRequest(t))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	snapshot := parseSnapshot(t, w)
	assert.Equal(t, cmonitor.CoverageUnavailable, snapshot.Coverage)

	fills := monitorDimension(t, snapshot, cdualrun.DimensionFills)
	assert.Equal(t, cmonitor.DimensionUnavailable, fills.Status,
		"缺实际成交时该维必须 unavailable（0 是「确为 0」才能写）")
	assert.Contains(t, fills.Reason, "实际侧读不到")
	assert.Empty(t, fills.Metrics, "不得带 actual=0 与 expected=0 这种「相等」")

	for _, dimension := range snapshot.Dimensions {
		assert.NotEqual(t, cmonitor.DimensionPresent, dimension.Status, "%s 缺实际侧不得 present", dimension.Name)
	}
}

// TestPaperdayActualVsExpectedStoreFailuresAre503：库读不到 ⇒ 503 paper_store_unavailable
// （「读不到」不得静默成「缺数据」，破坏验证 M3 的对端）。
func TestPaperdayActualVsExpectedStoreFailuresAre503(t *testing.T) {
	t.Run("权益面读失败", func(t *testing.T) {
		deps := &RunnerDeps{
			Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
			Equity:   failingMonitorEquity{err: errors.New("connection refused")},
			Logger:   zerolog.Nop(),
		}
		w := doActualVsExpected(t, deps, monitorRequest(t))
		require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, codePaperStoreUnavailable, body["error_code"])
	})

	t.Run("基线面读失败", func(t *testing.T) {
		equity := newFakeEquity()
		equity.states["paper-1"] = advancedPaperState()
		deps := &RunnerDeps{
			Baseline: failingMonitorBaseline{err: errors.New("connection refused")},
			Equity:   equity,
			Logger:   zerolog.Nop(),
		}
		w := doActualVsExpected(t, deps, monitorRequest(t))
		require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, codePaperStoreUnavailable, body["error_code"])
	})
}

// TestPaperdayActualVsExpectedRejectsBadRequests：shape 类错误都是 400（spec 篡改有专属码）。
func TestPaperdayActualVsExpectedRejectsBadRequests(t *testing.T) {
	deps := monitorDeps(t)

	t.Run("spec_hash 篡改", func(t *testing.T) {
		req := monitorRequest(t)
		req.Spec.AccountID = "attacker-account"
		w := doActualVsExpected(t, deps, req)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, codeSpecHashMismatch, body["error_code"])
	})

	t.Run("容差表不合法", func(t *testing.T) {
		req := monitorRequest(t)
		req.Tolerance.ContentHash = strings.Repeat("0", 64)
		w := doActualVsExpected(t, deps, req)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	})

	t.Run("周期反向", func(t *testing.T) {
		req := monitorRequest(t)
		req.PeriodStart, req.PeriodEnd = "2026-06-02", "2026-06-01"
		w := doActualVsExpected(t, deps, req)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	})

	t.Run("baseline_ref 形状", func(t *testing.T) {
		req := monitorRequest(t)
		req.Spec.BaselineRef = "orch://runs/run-1"
		hash, err := req.Spec.ComputeSpecHash()
		require.NoError(t, err)
		req.Spec.SpecHash = hash
		w := doActualVsExpected(t, deps, req)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	})
}

// 编译期守卫：替身必须满足 handler 的依赖面。
var (
	_ EquityStore    = failingMonitorEquity{}
	_ BaselineReader = failingMonitorBaseline{}
)
