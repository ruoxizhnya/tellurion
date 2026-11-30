package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	btstate "tellurion/pkg/backtest/state"
)

// CORE-V2-P2A-A：监控读面的三种回答（见 newBacktestMonitorHandler 的注释）。
//
// 这里用假 source 直接驱动 handler：读面的分支逻辑与「结论怎么算」是两件事，
// 后者在 pkg/backtest 的 TestP2A_MonitorWired / TestP2A_MonitorFailureVisible
// 里用真 run 钉住。

type fakeMonitorSource struct {
	report *backtest.RunMonitorReport
	found  bool
}

func (f fakeMonitorSource) GetBacktestMonitorReport(string) (*backtest.RunMonitorReport, bool) {
	return f.report, f.found
}

func serveMonitorRequest(t *testing.T, h gin.HandlerFunc, id string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/backtest/:id/monitor", h)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/backtest/"+id+"/monitor", nil))
	return rec
}

func decodeMonitorBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), "响应体必须是 JSON：%s", rec.Body.String())
	return body
}

func sampleReport() *btstate.RunMonitorReport {
	return &btstate.RunMonitorReport{
		Status:     btstate.MonitorStatusDegraded,
		ComputedAt: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC),
		Regime: btstate.RegimeSummary{
			Observations:       20,
			Fallbacks:          11,
			TrendCounts:        map[string]int{"sideways": 20},
			VolatilityCounts:   map[string]int{"medium": 20},
			DominantTrend:      "sideways",
			DominantVolatility: "medium",
			FirstDate:          "2024-01-02",
			LastDate:           "2024-01-31",
		},
		Drift: btstate.DriftSummary{
			Available: true,
			Detected:  true,
			DriftType: "degradation",
			Severity:  "high",
			Statistic: -4.2,
			Message:   "mean shifted",
		},
		Performance: btstate.PerformanceSummary{
			Observations:  20,
			RollingSharpe: 0.1,
			MaxDrawdown:   0.02,
			WinRate:       0.45,
		},
	}
}

func TestBacktestMonitorSurface_WithReport(t *testing.T) {
	handler := newBacktestMonitorHandler(
		fakeMonitorSource{report: sampleReport(), found: true},
		func(context.Context, string) (*backtest.Job, error) {
			t.Fatal("内存态有结论时不得去查 job 存储")
			return nil, nil
		},
		time.Now,
	)

	rec := serveMonitorRequest(t, handler, "run-1")
	require.Equal(t, http.StatusOK, rec.Code)

	body := decodeMonitorBody(t, rec)
	require.Equal(t, "run-1", body["backtest_id"])
	require.Equal(t, "degraded", body["status"])
	// 验收②：读面必须出现 regime 与 drift 两类结论字段，且非空。
	regime, ok := body["regime"].(map[string]any)
	require.True(t, ok, "读面缺少 regime 结论：%v", body)
	require.Equal(t, float64(20), regime["observations"])
	drift, ok := body["drift"].(map[string]any)
	require.True(t, ok, "读面缺少 drift 结论：%v", body)
	require.Equal(t, true, drift["available"])
	require.Equal(t, true, drift["detected"])
}

func TestBacktestMonitorSurface_StateWithoutReport(t *testing.T) {
	handler := newBacktestMonitorHandler(
		fakeMonitorSource{report: nil, found: true},
		func(context.Context, string) (*backtest.Job, error) { return nil, nil },
		time.Now,
	)

	rec := serveMonitorRequest(t, handler, "run-2")
	require.Equal(t, http.StatusOK, rec.Code)

	body := decodeMonitorBody(t, rec)
	require.Equal(t, "monitor_unavailable", body["status"])
	require.Equal(t, "monitor_report_missing", body["reason"])
}

func TestBacktestMonitorSurface_PersistedRunHasNoEvidence(t *testing.T) {
	handler := newBacktestMonitorHandler(
		fakeMonitorSource{report: nil, found: false},
		func(context.Context, string) (*backtest.Job, error) { return &backtest.Job{}, nil },
		time.Now,
	)

	rec := serveMonitorRequest(t, handler, "run-3")
	require.Equal(t, http.StatusOK, rec.Code)

	body := decodeMonitorBody(t, rec)
	require.Equal(t, "monitor_unavailable", body["status"])
	require.Equal(t, "persisted_run_has_no_monitor_evidence", body["reason"],
		"持久化 run 没有监控证据时必须显式说明，不得返回空对象")
}

func TestBacktestMonitorSurface_UnknownRunIs404(t *testing.T) {
	handler := newBacktestMonitorHandler(
		fakeMonitorSource{report: nil, found: false},
		func(context.Context, string) (*backtest.Job, error) { return nil, nil },
		time.Now,
	)

	rec := serveMonitorRequest(t, handler, "run-missing")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestBacktestMonitorSurface_LookupErrorIs500(t *testing.T) {
	handler := newBacktestMonitorHandler(
		fakeMonitorSource{report: nil, found: false},
		func(context.Context, string) (*backtest.Job, error) { return nil, errors.New("db down") },
		time.Now,
	)

	rec := serveMonitorRequest(t, handler, "run-4")
	require.Equal(t, http.StatusInternalServerError, rec.Code,
		"查存储失败不能被读成「run 不存在」")
}
