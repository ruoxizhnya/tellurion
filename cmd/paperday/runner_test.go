package main

// runner_test.go —— run-day 语义的单测（替身依赖，零 DB / 零 DSN）。
//
// 覆盖 T8 验收列的语义腿：首推种子 → 次日推进（bar 可得 / 缺失两态）→
// 同日幂等 → 乱序 409 → baseline 未完成 409 → spec_hash 篡改 400 →
// bar 表不可用 503。真库腿（DDL 迁移幂等 + 状态面真存储）在
// paperday_db_test.go（TEST_DATABASE_DSN）。
//
// 每条用例都同时断言「正确态」与「不冒充」：缺口日照常 200 且 error_code 空、
// 缺测指标不返回、baseline 未完成不折成空仓继续跑。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/forwardpaper"

	"tellurion/pkg/storage"
)

// ─── 替身 ────────────────────────────────────────────────────────────

type fakeBaseline struct {
	rec *storage.BacktestResultRecord
	err error
}

func (f *fakeBaseline) GetBacktestResult(_ context.Context, runID string) (*storage.BacktestResultRecord, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.rec == nil || f.rec.RunID != runID {
		return nil, storage.ErrBacktestResultNotFound
	}
	return f.rec, nil
}

type fakeEquity struct {
	states map[string]*storage.PaperEquityState
	saves  int
}

func newFakeEquity() *fakeEquity { return &fakeEquity{states: map[string]*storage.PaperEquityState{}} }

func (f *fakeEquity) clone(st *storage.PaperEquityState) *storage.PaperEquityState {
	out := *st
	out.Positions = make(map[string]float64, len(st.Positions))
	for k, v := range st.Positions {
		out.Positions[k] = v
	}
	return &out
}

func (f *fakeEquity) LoadPaperEquity(_ context.Context, paperID string) (*storage.PaperEquityState, error) {
	st, ok := f.states[paperID]
	if !ok {
		return nil, storage.ErrPaperEquityNotFound
	}
	return f.clone(st), nil
}

func (f *fakeEquity) SavePaperEquity(_ context.Context, st *storage.PaperEquityState) (*storage.PaperEquityState, error) {
	f.saves++
	f.states[st.PaperID] = f.clone(st)
	return f.clone(st), nil
}

// fakeBars：closes[symbol][day] = 当日收盘；缺失 = 缺口。err = DB 不可用。
type fakeBars struct {
	closes map[string]map[string]float64
	err    error
}

func (f *fakeBars) Bars(_ context.Context, freq market.Frequency, symbol string, start, _ time.Time) ([]market.OHLCV, error) {
	if freq != market.Freq1d {
		return nil, errors.New("fakeBars: 只支持 1d")
	}
	if f.err != nil {
		return nil, f.err
	}
	day := start.Format("2006-01-02")
	if close, ok := f.closes[symbol][day]; ok {
		return []market.OHLCV{{Symbol: symbol, Date: start, Close: close, Frequency: market.Freq1d}}, nil
	}
	return nil, nil
}

// ─── 夹具 ────────────────────────────────────────────────────────────

func makeSpec(t *testing.T, paperID string) forwardpaper.Spec {
	t.Helper()
	spec := forwardpaper.Spec{
		PaperID:        paperID,
		DefinitionHash: strings.Repeat("a", 64),
		ProtocolRef:    "protocol://research/p-1",
		AccountID:      "paper-acct-1",
		UniverseRef:    "csi300",
		StartDate:      "2026-01-01",
		EndDate:        "2026-12-31",
		CalendarRef:    "calendar://xSHE-xsSZE",
		CostModelRef:   "cost://default",
		RiskPolicyRef:  "risk://default",
		BaselineRef:    "core://runs/run-1",
		StopConditions: []forwardpaper.StopCondition{{Kind: forwardpaper.StopMaxDrawdown, Threshold: 0.2}},
		RegisteredBy:   "tester",
		RegisteredAt:   "2026-01-01T00:00:00Z",
	}
	hash, err := spec.ComputeSpecHash()
	require.NoError(t, err)
	spec.SpecHash = hash
	return spec
}

// makeBaselineResult 用契约类型构造结果载荷（保证与 run.backtest_results 里
// 真实落库的 BacktestResponse JSON 同形）。
func makeBaselineResult(t *testing.T) *storage.BacktestResultRecord {
	t.Helper()
	d1, err := time.Parse(time.RFC3339, "2026-05-30T00:00:00Z")
	require.NoError(t, err)
	d2 := d1.AddDate(0, 0, 1)
	resp := contracts.BacktestResponse{
		ID:     "run-1",
		Status: "completed",
		PortfolioValues: []domain.PortfolioValue{
			{Date: d1, TotalValue: 1_000_000, Cash: 100_000, Positions: 900_000},
			{Date: d2, TotalValue: 1_050_000, Cash: 100_000, Positions: 950_000},
		},
		Trades: []domain.Trade{
			{ID: "t1", Symbol: "600519.SH", Direction: domain.DirectionLong, Quantity: 100, FilledQty: 100},
			{ID: "t2", Symbol: "000858.SZ", Direction: domain.DirectionLong, Quantity: 200, FilledQty: 200},
		},
	}
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	return &storage.BacktestResultRecord{
		RunID:                    "run-1",
		ResultStatus:             "completed",
		Result:                   raw,
		LockedParamsVerification: "unverifiable",
		GateOrderVersion:         "gate-order/v1",
		GateOrderHash:            strings.Repeat("0", 64),
	}
}

func doRunDay(t *testing.T, deps *RunnerDeps, spec forwardpaper.Spec, tradingDay string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(runDayRequest{Spec: spec, TradingDay: tradingDay})
	require.NoError(t, err)
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/paper/run-day", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	handleRunDay(c, deps)
	return w
}

func decodeResponse(t *testing.T, w *httptest.ResponseRecorder) runDayResponse {
	t.Helper()
	var out runDayResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), "响应体: %s", w.Body.String())
	return out
}

// ─── 用例 ────────────────────────────────────────────────────────────

// 首推：种子权益 = baseline 期末权益（1,050,000），当日 bar 全可得 ⇒ 立即按
// 收盘 mark-to-market（100×10 + 200×5 = 2000）。
func TestRunDayFirstAdvanceSeedsAndMarks(t *testing.T) {
	deps := &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   newFakeEquity(),
		Bars: &fakeBars{closes: map[string]map[string]float64{
			"600519.SH": {"2026-06-01": 10.0},
			"000858.SZ": {"2026-06-01": 5.0},
		}},
		Logger: zerolog.Nop(),
	}
	spec := makeSpec(t, "paper-1")
	w := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	out := decodeResponse(t, w)
	assert.Equal(t, "paper-1", out.PaperID)
	assert.Equal(t, "2026-06-01", out.TradingDay)
	assert.Equal(t, forwardpaper.StateRunning, out.State)
	assert.Empty(t, out.RunID, "v1 无成交：run_id 必空")
	assert.Empty(t, out.DecisionID, "v1 无决策：decision_id 必空")
	assert.Equal(t, 0, out.Filled, "v1 不调仓：filled 恒 0")
	assert.Empty(t, out.ErrorCode)
	assert.Equal(t, 0, out.Metrics.DataGapDays)
	assert.InDelta(t, 1_050_000, out.Metrics.InitialEquity, 1e-9, "种子 = baseline 期末权益")
	// 峰值 = max(种子 1_050_000, 当日市值 2000) = 1_050_000 ⇒ 回撤 = (1.05M-2000)/1.05M
	assert.InDelta(t, 1048000.0/1050000.0, out.Metrics.MaxDrawdown, 1e-12)

	st, err := deps.Equity.LoadPaperEquity(context.Background(), "paper-1")
	require.NoError(t, err)
	assert.InDelta(t, 2000, st.Equity, 1e-9)
	assert.InDelta(t, 1_050_000, st.PeakEquity, 1e-9)
	assert.Equal(t, map[string]float64{"600519.SH": 100, "000858.SZ": 200}, st.Positions)
	assert.Equal(t, "2026-06-01", st.LastDay)
}

// 次日推进（bar 可得）：权益按新收盘重估，峰值只升不降。
func TestRunDaySecondDayMarksWithNewCloses(t *testing.T) {
	deps := &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   newFakeEquity(),
		Bars: &fakeBars{closes: map[string]map[string]float64{
			"600519.SH": {"2026-06-01": 10.0, "2026-06-02": 12.0},
			"000858.SZ": {"2026-06-01": 5.0, "2026-06-02": 5.0},
		}},
		Logger: zerolog.Nop(),
	}
	spec := makeSpec(t, "paper-1")
	w1 := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusOK, w1.Code, w1.Body.String())
	w2 := doRunDay(t, deps, spec, "2026-06-02")
	require.Equal(t, http.StatusOK, w2.Code, w2.Body.String())

	out := decodeResponse(t, w2)
	assert.Equal(t, 1_050_000.0, out.Metrics.InitialEquity)
	assert.InDelta(t, 1047800.0/1050000.0, out.Metrics.MaxDrawdown, 1e-12,
		"次日权益 = 100×12 + 200×5 = 2200，回撤分母仍取峰值")

	st, err := deps.Equity.LoadPaperEquity(context.Background(), "paper-1")
	require.NoError(t, err)
	assert.InDelta(t, 2200, st.Equity, 1e-9)
	assert.Equal(t, "2026-06-02", st.LastDay)
}

// 三态诚实：当日行情全缺 ⇒ 照常 200，data_gap_days = len(positions)，
// error_code 空、state=running 不变、权益不动 —— 缺口由编排侧停止条件判。
func TestRunDayGapDayReturns200Honest(t *testing.T) {
	deps := &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   newFakeEquity(),
		Bars: &fakeBars{closes: map[string]map[string]float64{
			"600519.SH": {"2026-06-01": 10.0}, // 次日两票都缺
			"000858.SZ": {"2026-06-01": 5.0},
		}},
		Logger: zerolog.Nop(),
	}
	spec := makeSpec(t, "paper-1")
	require.Equal(t, http.StatusOK, doRunDay(t, deps, spec, "2026-06-01").Code)
	w := doRunDay(t, deps, spec, "2026-06-02")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	out := decodeResponse(t, w)
	assert.Equal(t, 2, out.Metrics.DataGapDays, "当日缺口 = 持仓票数")
	assert.Equal(t, forwardpaper.StateRunning, out.State)
	assert.Empty(t, out.ErrorCode, "缺口日不是失败日：error_code 必空")
	assert.Equal(t, 1_050_000.0, out.Metrics.InitialEquity)
	assert.InDelta(t, 1048000.0/1050000.0, out.Metrics.MaxDrawdown, 1e-12,
		"缺口日权益不动 ⇒ 回撤口径不变")

	st, err := deps.Equity.LoadPaperEquity(context.Background(), "paper-1")
	require.NoError(t, err)
	assert.InDelta(t, 2000, st.Equity, 1e-9, "部分 bar 缺失 ⇒ 不重估（全部或没有）")
	assert.Equal(t, 2, st.LastGapDays)
	assert.Equal(t, "2026-06-02", st.LastDay, "缺口日也登记（该日已成行）")
}

// 同日幂等：重复触发不重复推进 —— 第二次用翻倍的收盘价，权益也不动
// （破坏验证①的对端：幂等去掉 ⇒ 本用例红）。
func TestRunDaySameDayIdempotent(t *testing.T) {
	bars := &fakeBars{closes: map[string]map[string]float64{
		"600519.SH": {"2026-06-01": 10.0},
		"000858.SZ": {"2026-06-01": 5.0},
	}}
	deps := &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   newFakeEquity(),
		Bars:     bars,
		Logger:   zerolog.Nop(),
	}
	spec := makeSpec(t, "paper-1")
	w1 := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusOK, w1.Code, w1.Body.String())
	first := decodeResponse(t, w1)
	saves := deps.Equity.(*fakeEquity).saves

	// 篡改行情（翻倍）再推同一天：幂等读回必须无视。
	bars.closes["600519.SH"]["2026-06-01"] = 20.0
	w2 := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusOK, w2.Code, w2.Body.String())
	second := decodeResponse(t, w2)

	assert.Equal(t, first, second, "同日重推必须逐字段等于首推读回")
	assert.Equal(t, saves, deps.Equity.(*fakeEquity).saves, "同日重推不得再写状态")
}

// 乱序：trading_day 早于 last_day ⇒ 409 paper_day_out_of_order
// （破坏验证②的对端：乱序不拒 ⇒ 本用例红）。
func TestRunDayOutOfOrderRejected(t *testing.T) {
	deps := &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   newFakeEquity(),
		Bars: &fakeBars{closes: map[string]map[string]float64{
			"600519.SH": {"2026-06-01": 10.0, "2026-06-02": 12.0},
			"000858.SZ": {"2026-06-01": 5.0, "2026-06-02": 5.0},
		}},
		Logger: zerolog.Nop(),
	}
	spec := makeSpec(t, "paper-1")
	require.Equal(t, http.StatusOK, doRunDay(t, deps, spec, "2026-06-02").Code)
	w := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, codePaperDayOutOfOrder, body["error_code"])
}

// baseline 未完成 / 不存在 ⇒ 409（环境缺数据 ≠ 策略失败，也不折成空仓跑）。
func TestRunDayBaselineNotCompleted(t *testing.T) {
	rec := makeBaselineResult(t)
	rec.ResultStatus = "failed"

	t.Run("status 非 completed", func(t *testing.T) {
		deps := &RunnerDeps{Baseline: &fakeBaseline{rec: rec}, Equity: newFakeEquity(),
			Bars: &fakeBars{}, Logger: zerolog.Nop()}
		w := doRunDay(t, deps, makeSpec(t, "paper-1"), "2026-06-01")
		require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, codeBaselineNotCompleted, body["error_code"])
	})

	t.Run("run 不存在", func(t *testing.T) {
		deps := &RunnerDeps{Baseline: &fakeBaseline{}, Equity: newFakeEquity(),
			Bars: &fakeBars{}, Logger: zerolog.Nop()}
		w := doRunDay(t, deps, makeSpec(t, "paper-1"), "2026-06-01")
		require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, codeBaselineNotCompleted, body["error_code"])
	})
}

// spec_hash 篡改 ⇒ 400 spec_hash_mismatch（破坏验证③的对端：不复算 ⇒ 本用例红）。
func TestRunDaySpecHashTamperRejected(t *testing.T) {
	deps := &RunnerDeps{Baseline: &fakeBaseline{rec: makeBaselineResult(t)}, Equity: newFakeEquity(),
		Bars: &fakeBars{}, Logger: zerolog.Nop()}
	spec := makeSpec(t, "paper-1")
	tampered := spec
	tampered.AccountID = "attacker-account" // 改内容不改编译指纹（模拟中途篡改）
	tampered.SpecHash = spec.SpecHash
	w := doRunDay(t, deps, tampered, "2026-06-01")
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, codeSpecHashMismatch, body["error_code"])
}

// 形状非法（契约 Validate 拒）：account_id 空 ⇒ 400 invalid_params。
func TestRunDayInvalidSpecRejected(t *testing.T) {
	deps := &RunnerDeps{Baseline: &fakeBaseline{rec: makeBaselineResult(t)}, Equity: newFakeEquity(),
		Bars: &fakeBars{}, Logger: zerolog.Nop()}
	spec := makeSpec(t, "paper-1")
	spec.AccountID = ""
	hash, err := spec.ComputeSpecHash()
	require.NoError(t, err)
	spec.SpecHash = hash
	w := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, codeInvalidParams, body["error_code"])

	t.Run("baseline_ref 形状", func(t *testing.T) {
		spec2 := makeSpec(t, "paper-1")
		spec2.BaselineRef = "orch://runs/run-1"
		hash2, err := spec2.ComputeSpecHash()
		require.NoError(t, err)
		spec2.SpecHash = hash2
		w2 := doRunDay(t, deps, spec2, "2026-06-01")
		require.Equal(t, http.StatusBadRequest, w2.Code, w2.Body.String())
	})

	t.Run("trading_day 非规范日期", func(t *testing.T) {
		w3 := doRunDay(t, deps, makeSpec(t, "paper-1"), "2026/06/01")
		require.Equal(t, http.StatusBadRequest, w3.Code, w3.Body.String())
	})
}

// bar 表不可用（DB 错误）⇒ 503 paper_store_unavailable（与「当日缺口」分开）。
func TestRunDayBarSourceUnavailable503(t *testing.T) {
	deps := &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   newFakeEquity(),
		Bars:     &fakeBars{err: errors.New("connection refused")},
		Logger:   zerolog.Nop(),
	}
	w := doRunDay(t, deps, makeSpec(t, "paper-1"), "2026-06-01")
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, codePaperStoreUnavailable, body["error_code"])
}

// completed 但载荷推不出期末权益 ⇒ 409 baseline_result_unusable。
func TestRunDayBaselineResultUnusable(t *testing.T) {
	rec := makeBaselineResult(t)
	rec.Result = []byte(`{"id":"run-1","status":"completed"}`)
	deps := &RunnerDeps{Baseline: &fakeBaseline{rec: rec}, Equity: newFakeEquity(),
		Bars: &fakeBars{}, Logger: zerolog.Nop()}
	w := doRunDay(t, deps, makeSpec(t, "paper-1"), "2026-06-01")
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, codeBaselineResultUnusable, body["error_code"])
}

// baseline 期末已无净多头（全清仓）：合法 —— v1 组合为空、权益恒定、缺口 0。
func TestRunDayEmptyPositionsBaseline(t *testing.T) {
	rec := makeBaselineResult(t)
	var resp contracts.BacktestResponse
	require.NoError(t, json.Unmarshal(rec.Result, &resp))
	resp.Trades = nil
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	rec.Result = raw

	deps := &RunnerDeps{Baseline: &fakeBaseline{rec: rec}, Equity: newFakeEquity(),
		Bars: &fakeBars{closes: map[string]map[string]float64{}}, Logger: zerolog.Nop()}
	w := doRunDay(t, deps, makeSpec(t, "paper-1"), "2026-06-01")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	out := decodeResponse(t, w)
	assert.Equal(t, 0, out.Metrics.DataGapDays, "空仓没有可缺的 bar")
	assert.Equal(t, 1_050_000.0, out.Metrics.InitialEquity)
	assert.InDelta(t, 0, out.Metrics.MaxDrawdown, 1e-12, "空仓权益恒等于种子 ⇒ 回撤 0")
}
