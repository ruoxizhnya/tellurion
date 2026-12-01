package main

// V-27 对抗复核（H1/H2/H3）落成的常驻判据：生产入口的隔离带与测试窗锁。
//
// 三条原始攻击面（临时仓 tw-adv-v27 的 adv_*_test.go）在入口层的期望行为：
//   - 隔离带不可被静默跳过：缺参数 / 两项皆 0 / 负数 ⇒ 400，且不产出报告；
//   - 摘掉锁不能绕过改参拒绝：锁由服务端按身份签发并记录，请求里没有锁也一样拒；
//   - 重铸的锁不被采信：客户端自铸的锁即便自洽（Verify 通过）也 400。
//
// 另外钉住自证块：成功报告必须带 leakage_control，且其 digest 与「同一份日历 +
// 同一参数」独立算出的锁一致 —— 报告不能只是嘴上说「我锁过了」。

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion/pkg/backtest/walkforward"
)

// leakageTestDays 生成 n 个连续工作日（当作交易日历）。
func leakageTestDays(n int) []time.Time {
	days := make([]time.Time, 0, n)
	d := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for len(days) < n {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			days = append(days, d)
		}
		d = d.AddDate(0, 0, 1)
	}
	return days
}

func leakageTestParams() domain.WalkForwardParams {
	return domain.WalkForwardParams{
		TrainDays:    ptrInt(60),
		TestDays:     ptrInt(20),
		StepDays:     ptrInt(20),
		MinTrainDays: ptrInt(30),
	}
}

func leakageTestGap() walkforward.PurgeEmbargoSpec {
	return walkforward.PurgeEmbargoSpec{PurgeDays: 5, EmbargoDays: 3}
}

// wfStubRunner 记录引擎实际发出的回测请求，并返回一份 completed 响应。
type wfStubRunner struct {
	mu   sync.Mutex
	reqs []contracts.BacktestRequest
}

func (r *wfStubRunner) RunBacktest(_ context.Context, req contracts.BacktestRequest) (*contracts.BacktestResponse, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return &contracts.BacktestResponse{
		Status:       contracts.StatusCompleted,
		SharpeRatio:  1.1,
		AnnualReturn: 0.08,
		MaxDrawdown:  -0.05,
		WinRate:      0.55,
		TotalTrades:  24,
	}, nil
}

func (r *wfStubRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reqs)
}

type leakageRouter struct {
	router *gin.Engine
	runner *wfStubRunner
}

// newLeakageRouter 装配与生产同形的路由：引擎与锁签发共用同一份日历。
func newLeakageRouter(t *testing.T, days []time.Time) *leakageRouter {
	t.Helper()
	gin.SetMode(gin.TestMode)
	runner := &wfStubRunner{}
	calendar := func(_ context.Context, _, _ time.Time) ([]time.Time, error) { return days, nil }
	wfEng := walkforward.NewWalkForwardEngine(
		func() (contracts.EngineRunner, error) { return runner, nil }, zerolog.Nop())
	wfEng.SetTradingDaysSource(calendar)

	r := gin.New()
	registerWalkForwardRoutes(r, wfEng, calendar, zerolog.Nop())
	return &leakageRouter{router: r, runner: runner}
}

func (h *leakageRouter) post(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/walkforward", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	return w
}

// leakageBody 造一份基准请求，mutate 里按需改/删字段。
func leakageBody(t *testing.T, mutate func(m map[string]any)) string {
	t.Helper()
	m := map[string]any{
		"strategy":        "momentum",
		"stock_pool":      []string{"600000.SH"},
		"start_date":      "2020-01-01",
		"end_date":        "2022-12-31",
		"initial_capital": 1_000_000,
		"walk_forward_params": map[string]any{
			"train_days": 60, "test_days": 20, "step_days": 20, "min_train_days": 30,
		},
		"purge_embargo": map[string]any{"purge_days": 5, "embargo_days": 3},
	}
	if mutate != nil {
		mutate(m)
	}
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	return string(raw)
}

// leakageReport 是响应里判据关心的部分。
type leakageReport struct {
	Windows []leakageWindow `json:"windows"`
	Leakage struct {
		PurgeEmbargo struct {
			PurgeDays   int    `json:"purge_days"`
			EmbargoDays int    `json:"embargo_days"`
			GapDays     int    `json:"gap_days"`
			Source      string `json:"source"`
		} `json:"purge_embargo"`
		TestWindowLock struct {
			Locked   bool   `json:"locked"`
			Digest   string `json:"digest"`
			Folds    int    `json:"folds"`
			Issuer   string `json:"issuer"`
			IssuedAt string `json:"issued_at"`
		} `json:"test_window_lock"`
		OOSValid  bool     `json:"oos_valid"`
		OOSStatus string   `json:"oos_status"`
		Warnings  []string `json:"warnings"`
	} `json:"leakage_control"`
}

// leakageWindow 是报告里单折的切窗边界（只取判据要用的字段）。
type leakageWindow struct {
	TrainStart string `json:"train_start"`
	TrainEnd   string `json:"train_end"`
	TestStart  string `json:"test_start"`
	TestEnd    string `json:"test_end"`
}

// spanDays 数闭区间内的工作日数（与 leakageTestDays 的日历口径一致）。
func spanDays(t *testing.T, start, end string) int {
	t.Helper()
	s, err := time.Parse("2006-01-02", start)
	require.NoError(t, err, "start=%q", start)
	e, err := time.Parse("2006-01-02", end)
	require.NoError(t, err, "end=%q", end)
	n := 0
	for d := s; !d.After(e); d = d.AddDate(0, 0, 1) {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			n++
		}
	}
	return n
}

// TestADV_BandCanNeverBeSkippedSilently 钉住 H1：隔离带缺失/为 0/为负一律 400，
// 且**不产出任何报告**（不许交回一份 gap=0 却看起来正常的报告）。
func TestADV_BandCanNeverBeSkippedSilently(t *testing.T) {
	days := leakageTestDays(400)

	cases := []struct {
		name   string
		mutate func(m map[string]any)
		want   string
	}{
		{
			name:   "完全不传隔离带",
			mutate: func(m map[string]any) { delete(m, "purge_embargo") },
			want:   "purge_embargo",
		},
		{
			name:   "两项都是 0",
			mutate: func(m map[string]any) { m["purge_embargo"] = map[string]any{"purge_days": 0, "embargo_days": 0} },
			want:   "purge_days",
		},
		{
			name:   "purge 为负",
			mutate: func(m map[string]any) { m["purge_embargo"] = map[string]any{"purge_days": -1, "embargo_days": 3} },
			want:   "purge_days",
		},
		{
			name:   "embargo 为负",
			mutate: func(m map[string]any) { m["purge_embargo"] = map[string]any{"purge_days": 5, "embargo_days": -2} },
			want:   "embargo_days",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newLeakageRouter(t, days)
			w := h.post(t, leakageBody(t, tc.mutate))

			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), tc.want, "400 必须点名缺失/非法的隔离带字段")
			assert.NotContains(t, w.Body.String(), `"windows"`, "被拒时不得交出报告")
			assert.Zero(t, h.runner.callCount(), "被拒时不得启动任何窗口回测")
		})
	}
}

// TestAD3_AD4_AD5_WalkForwardTriState 钉住 contracts v0.17.0 的三态判据：
//
//   - 省略 ⇒ 默认口径（窗口 250/60/60，min_train=train/2；risk_free_rate nil）；
//   - 显式 0 ⇒ 400，且错误点名那个字段（不得兜成默认值）；
//   - 正常值 ⇒ 逐字段到达引擎（切窗边界与回测请求上的本金/无风险利率）。
//
// 每个子用例用独立 router：锁按「策略/股票池/区间」签发，同 router 下换参数
// 会被 H3 判成改参，那是另一条用例的地盘。
func TestAD3_AD4_AD5_WalkForwardTriState(t *testing.T) {
	days := leakageTestDays(400)

	t.Run("省略窗口参数与 risk_free_rate ⇒ 默认口径", func(t *testing.T) {
		h := newLeakageRouter(t, days)
		w := h.post(t, leakageBody(t, func(m map[string]any) {
			delete(m, "walk_forward_params")
			delete(m, "risk_free_rate")
		}))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		var got leakageReport
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.NotEmpty(t, got.Windows)
		assert.Equal(t, 245, spanDays(t, got.Windows[0].TrainStart, got.Windows[0].TrainEnd),
			"省略 train_days ⇒ 默认 250；报告里的训练段是扣除 purge(5) 后的可用段")
		assert.Equal(t, 60, spanDays(t, got.Windows[0].TestStart, got.Windows[0].TestEnd),
			"省略 test_days ⇒ 默认 60 必须真的用于切窗")

		require.NotEmpty(t, h.runner.reqs)
		for _, r := range h.runner.reqs {
			assert.Nil(t, r.RiskFreeRate, "省略 risk_free_rate ⇒ nil 原样下传（由引擎取默认口径）")
			assert.Equal(t, 1_000_000.0, r.InitialCapital, "initial_capital 必须逐窗口到达引擎")
		}
	})

	t.Run("正常值 ⇒ 逐字段生效", func(t *testing.T) {
		h := newLeakageRouter(t, days)
		w := h.post(t, leakageBody(t, func(m map[string]any) {
			m["risk_free_rate"] = 0
		}))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		var got leakageReport
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.NotEmpty(t, got.Windows)
		assert.Equal(t, 55, spanDays(t, got.Windows[0].TrainStart, got.Windows[0].TrainEnd),
			"train_days=60 逐字段生效（报告段已扣 purge 5）")
		assert.Equal(t, 20, spanDays(t, got.Windows[0].TestStart, got.Windows[0].TestEnd))

		require.NotEmpty(t, h.runner.reqs)
		for _, r := range h.runner.reqs {
			require.NotNil(t, r.RiskFreeRate, "显式 0 必须是非 nil 的 0（不是「未提供」）")
			assert.Equal(t, 0.0, *r.RiskFreeRate, "显式 0% 必须原样到达引擎")
		}
	})

	t.Run("显式 0 的窗口字段 ⇒ 400 且点名", func(t *testing.T) {
		cases := []struct {
			field  string
			mutate func(m map[string]any)
		}{
			{"train_days", func(m map[string]any) { m["walk_forward_params"].(map[string]any)["train_days"] = 0 }},
			{"test_days", func(m map[string]any) { m["walk_forward_params"].(map[string]any)["test_days"] = 0 }},
			{"step_days", func(m map[string]any) { m["walk_forward_params"].(map[string]any)["step_days"] = 0 }},
			{"min_train_days", func(m map[string]any) { m["walk_forward_params"].(map[string]any)["min_train_days"] = 0 }},
		}
		for _, tc := range cases {
			t.Run(tc.field, func(t *testing.T) {
				h := newLeakageRouter(t, days)
				w := h.post(t, leakageBody(t, tc.mutate))
				require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
				assert.Contains(t, w.Body.String(), tc.field, "错误必须点名被拒的字段")
				assert.Zero(t, h.runner.callCount(), "被拒的请求不得开跑任何窗口")
			})
		}
	})

	t.Run("initial_capital 必填", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			mutate func(m map[string]any)
		}{
			{"省略", func(m map[string]any) { delete(m, "initial_capital") }},
			{"显式 0", func(m map[string]any) { m["initial_capital"] = 0 }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := newLeakageRouter(t, days)
				w := h.post(t, leakageBody(t, tc.mutate))
				require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
				assert.Contains(t, w.Body.String(), "initial_capital")
				assert.Zero(t, h.runner.callCount(), "没有本金不得开跑")
			})
		}
	})
}

// TestADV_BandAndLockAreAttested 钉住自证块：成功报告必须写明生效的隔离带与
// 服务端签发的锁，且 digest 与「同一份日历 + 同一参数」独立算出的锁一致。
func TestADV_BandAndLockAreAttested(t *testing.T) {
	days := leakageTestDays(400)
	h := newLeakageRouter(t, days)

	w := h.post(t, leakageBody(t, nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var got leakageReport
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), "响应必须是可解析 JSON")

	assert.Equal(t, 5, got.Leakage.PurgeEmbargo.PurgeDays)
	assert.Equal(t, 3, got.Leakage.PurgeEmbargo.EmbargoDays)
	assert.Equal(t, 8, got.Leakage.PurgeEmbargo.GapDays, "gap = purge + embargo")
	assert.Equal(t, "request", got.Leakage.PurgeEmbargo.Source, "来源必须自证是请求显式给出")

	assert.True(t, got.Leakage.TestWindowLock.Locked)
	assert.Equal(t, "core.walkforward", got.Leakage.TestWindowLock.Issuer)
	assert.NotEmpty(t, got.Leakage.TestWindowLock.IssuedAt)
	_, err := time.Parse(time.RFC3339, got.Leakage.TestWindowLock.IssuedAt)
	require.NoError(t, err, "签发时间必须是可复核的 RFC3339")
	assert.Equal(t, len(got.Windows), got.Leakage.TestWindowLock.Folds, "锁定折数必须等于实际产出折数")

	assert.True(t, got.Leakage.OOSValid)
	assert.Equal(t, "locked", got.Leakage.OOSStatus)

	want, err := walkforward.LockTestWindows(days, leakageTestParams(), leakageTestGap())
	require.NoError(t, err)
	assert.Equal(t, want.Digest, got.Leakage.TestWindowLock.Digest,
		"报告里的锁必须就是同一份日历/参数算出来的那把锁（不是随便一个 Digest）")
}

// TestADV_LockOmission_CannotBypass 钉住 H3 的第一半：不带锁 ≠ 不受约束。
// 同一身份先跑一次（服务端签发锁），再把 test_days 改大 —— 即便请求里没有
// 任何锁字段，也必须被拒，且不产出报告。
func TestADV_LockOmission_CannotBypass(t *testing.T) {
	days := leakageTestDays(400)
	h := newLeakageRouter(t, days)

	first := h.post(t, leakageBody(t, nil))
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	callsAfterFirst := h.runner.callCount()
	require.Positive(t, callsAfterFirst)

	// 同样的身份（策略/股票池/区间），只把 test_days 调大，且**不带锁**。
	tampered := h.post(t, leakageBody(t, func(m map[string]any) {
		params := m["walk_forward_params"].(map[string]any)
		params["test_days"] = 40
	}))
	require.Equal(t, http.StatusBadRequest, tampered.Code, tampered.Body.String())
	assert.Contains(t, tampered.Body.String(), "测试窗已锁定")
	assert.Contains(t, tampered.Body.String(), "test_days", "拒绝必须点名被改的参数")
	assert.NotContains(t, tampered.Body.String(), `"windows"`, "被拒时不得交出报告")
	assert.Equal(t, callsAfterFirst, h.runner.callCount(), "被拒的改参请求不得再跑任何窗口")
}

// TestADV_LockForgery_ClientLockRejected 钉住 H3 的第二半：客户端自铸的锁不被采信。
//
// 先在库内证明这把伪造锁是**自洽**的（Verify 通过 —— 正是无密钥 Digest 的边界），
// 再证明生产入口拒绝它：锁的约束力来自服务端记录，不来自请求里的那段 JSON。
func TestADV_LockForgery_ClientLockRejected(t *testing.T) {
	days := leakageTestDays(400)
	h := newLeakageRouter(t, days)

	forgedParams := leakageTestParams()
	forgedParams.TestDays = ptrInt(40)
	gap := leakageTestGap()

	forged, err := walkforward.LockTestWindows(days, forgedParams, gap)
	require.NoError(t, err)
	require.NoError(t, forged.Verify(days, forgedParams, gap),
		"自铸锁与它自己的口径自洽 —— 这正是 Digest 无密钥的边界")

	w := h.post(t, leakageBody(t, func(m map[string]any) {
		m["walk_forward_params"] = map[string]any{
			"train_days": 60, "test_days": 40, "step_days": 20, "min_train_days": 30,
		}
		m["test_window_lock"] = forged
	}))

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "test_window_lock")
	assert.Contains(t, w.Body.String(), "not accepted")
	assert.Zero(t, h.runner.callCount(), "带自铸锁的请求不得启动任何窗口")
}

// TestWriteWalkForwardReport_MergeKeepsNonFiniteSemantics 钉住「自证块并入」不破坏
// 报告自己的 MarshalJSON：NaN 指标仍写 null + undefined_metrics，同时带 leakage_control。
func TestWriteWalkForwardReport_MergeKeepsNonFiniteSemantics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	report := &domain.WalkForwardReport{
		StrategyID:     "momentum",
		AvgDegradation: math.NaN(),
		Windows:        []*domain.WalkForwardResult{{WindowIndex: 1, TestSharpe: 0.8}},
	}
	control := newLeakageControl(leakageTestGap(), &issuedWalkForwardLock{
		lock: &walkforward.OOSLock{Digest: "deadbeef", Folds: make([]walkforward.LockedFold, 3)},
	})

	require.NoError(t, writeWalkForwardReport(c, report, &control))
	require.Equal(t, http.StatusOK, w.Code)

	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Nil(t, got["avg_degradation"], "未定义指标仍写 null（自证块不得吃掉报告自己的 MarshalJSON）")
	assert.NotNil(t, got["undefined_metrics"])
	lc, ok := got["leakage_control"].(map[string]any)
	require.True(t, ok, "必须带 leakage_control")
	assert.Equal(t, true, lc["oos_valid"])
	assert.Equal(t, "locked", lc["oos_status"])
}
