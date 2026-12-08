package backtest

import (
	"errors"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/require"

	btstate "tellurion/pkg/backtest/state"
	"tellurion/pkg/strategy/monitor"
)

// CORE-V2-P2A-A-MONITOR-SKELETON：run 收尾报告的口径。
//
// 这里不跑引擎（那是 engine_monitor_test.go 的活），只钉「给定三段输入，
// 报告该说什么」：三态判定、改善不上报、失败必须显式 unavailable。

func equityPoints(values ...float64) []cdom.PortfolioValue {
	out := make([]cdom.PortfolioValue, len(values))
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	for i, v := range values {
		out[i] = cdom.PortfolioValue{
			Date:       start.AddDate(0, 0, i),
			TotalValue: v,
		}
	}
	return out
}

// flatEquity 生成 n 天的权益曲线：日收益在 +0.20% / +0.05% 之间交替。
// 必须**有波动**：恒定收益的样本标准差是 0，Sharpe 按定义是 0，
// 会被性能阈值判成 degraded —— 那是测试数据的问题，不是被测逻辑的问题。
func flatEquity(n int) []cdom.PortfolioValue {
	values := make([]float64, n)
	v := 1_000_000.0
	for i := range values {
		values[i] = v
		if i%2 == 0 {
			v *= 1.002
		} else {
			v *= 1.0005
		}
	}
	return equityPoints(values...)
}

func regimeDays(n int) []btstate.RegimeObservation {
	out := make([]btstate.RegimeObservation, n)
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	for i := range out {
		out[i] = btstate.RegimeObservation{
			Date:       start.AddDate(0, 0, i),
			Trend:      "up",
			Volatility: "low",
		}
	}
	return out
}

func TestBuildRunMonitorReport_OK(t *testing.T) {
	report := buildRunMonitorReport("run-monitor-test", regimeDays(40), flatEquity(41), nil, time.Now())
	// detector=nil 是「没装配」，不是「没事」。
	require.Equal(t, btstate.MonitorStatusUnavailable, report.Status)
	require.Contains(t, report.Unavailable, "drift_detector_not_configured")

	report = buildRunMonitorReport("run-monitor-test", regimeDays(40), flatEquity(41), newStubDetector(nil, nil), time.Now())
	require.Equal(t, btstate.MonitorStatusOK, report.Status, "unavailable=%v", report.Unavailable)
	require.True(t, report.Drift.Available)
	require.False(t, report.Drift.Detected)
	require.Equal(t, 40, report.Regime.Observations)
	require.Equal(t, "up", report.Regime.DominantTrend)
	require.Equal(t, "low", report.Regime.DominantVolatility)
	require.Equal(t, 40, report.Performance.Observations)
	require.Greater(t, report.Performance.RollingSharpe, 0.0)
	require.False(t, report.ComputedAt.IsZero())
}

func TestBuildRunMonitorReport_DriftDegrades(t *testing.T) {
	detector := newStubDetector([]*monitor.DriftResult{{
		DriftDetected: true,
		DriftType:     "degradation",
		Severity:      "high",
		Statistic:     -4.2,
		Message:       "mean shifted",
	}}, nil)

	report := buildRunMonitorReport("run-monitor-test", regimeDays(20), flatEquity(21), detector, time.Now())
	require.Equal(t, btstate.MonitorStatusDegraded, report.Status)
	require.True(t, report.Drift.Detected)
	require.Equal(t, "degradation", report.Drift.DriftType)
	require.Equal(t, "high", report.Drift.Severity)
}

func TestBuildRunMonitorReport_ImprovementIsNotDegradation(t *testing.T) {
	detector := newStubDetector([]*monitor.DriftResult{{
		DriftDetected: true,
		DriftType:     "improvement",
		Severity:      "high",
		Statistic:     4.2,
	}}, nil)

	report := buildRunMonitorReport("run-monitor-test", regimeDays(20), flatEquity(21), detector, time.Now())
	require.False(t, report.Drift.Detected, "改善不算退化，不得让状态变 degraded")
	require.Equal(t, btstate.MonitorStatusOK, report.Status)
}

func TestBuildRunMonitorReport_DetectorErrorIsVisible(t *testing.T) {
	report := buildRunMonitorReport("run-monitor-test", regimeDays(20), flatEquity(21),
		newStubDetector(nil, errors.New("boom")), time.Now())

	require.Equal(t, btstate.MonitorStatusUnavailable, report.Status,
		"检测器报错必须显式 monitor_unavailable，不得静默返回 ok")
	require.False(t, report.Drift.Available)
	require.False(t, report.Drift.Detected)
	require.Contains(t, report.Unavailable, "drift_detector_error: boom")
}

func TestBuildRunMonitorReport_DriftEvidenceCoordinates(t *testing.T) {
	detected := newStubDetector([]*monitor.DriftResult{{
		DriftDetected: true,
		DriftType:     "degradation",
		Severity:      "high",
		Statistic:     -4.2,
		Message:       "mean shifted",
	}}, nil)

	report := buildRunMonitorReport("run-drift-evidence", regimeDays(20), flatEquity(21), detected, time.Now())
	require.True(t, report.Drift.Available)
	require.Contains(t, report.Drift.Ref, "core://runs/run-drift-evidence/monitor/drift@")
	require.Len(t, report.Drift.Hash, 64, "漂移证据指纹必须是 64 位 hex")

	// 确定性：结论相同（时点不同）必须得到同一个 hash —— hash 只覆盖结论，不覆盖时间。
	again := buildRunMonitorReport("run-drift-evidence", regimeDays(20), flatEquity(21), detected, time.Now().Add(time.Hour))
	require.Equal(t, report.Drift.Hash, again.Drift.Hash)

	// 没测（detector=nil）⇒ 没结论就没坐标，不得伪造引用。
	unavailable := buildRunMonitorReport("run-drift-evidence", regimeDays(20), flatEquity(21), nil, time.Now())
	require.False(t, unavailable.Drift.Available)
	require.Empty(t, unavailable.Drift.Ref)
	require.Empty(t, unavailable.Drift.Hash)
}

func TestBuildRunMonitorReport_PerformanceDegrades(t *testing.T) {
	// 回撤 50%：没有任何漂移，但性能阈值就该让它 degraded。
	values := equityPoints(1_000_000, 500_000, 520_000, 480_000, 510_000)
	report := buildRunMonitorReport("run-monitor-test", regimeDays(len(values)), values, newStubDetector(nil, nil), time.Now())
	require.Equal(t, btstate.MonitorStatusDegraded, report.Status)
	require.False(t, report.Drift.Detected)
	require.Greater(t, report.Performance.MaxDrawdown, 0.15)
}

func TestDailyReturns_GuardsNonPositivePreviousValue(t *testing.T) {
	// 前值 <= 0 时记 0 收益，不产出 Inf/NaN（上游数据问题不在指标层放大）。
	returns := dailyReturns(equityPoints(0, 100, 110))
	require.Len(t, returns, 2)
	require.Equal(t, 0.0, returns[0])
	require.InDelta(t, 0.1, returns[1], 1e-12)

	require.Nil(t, dailyReturns(nil))
	require.Nil(t, dailyReturns(equityPoints(100)))
}

func TestBuildRunMonitorReport_MissingInputsAreUnavailable(t *testing.T) {
	// 没有权益曲线：算不出指标，也不能冒充 ok。
	report := buildRunMonitorReport("run-monitor-test", regimeDays(5), nil, newStubDetector(nil, nil), time.Now())
	require.Equal(t, btstate.MonitorStatusUnavailable, report.Status)
	require.Contains(t, report.Unavailable, "portfolio_values_insufficient")

	// 没有 regime 观测：regime 那一半没覆盖。
	report = buildRunMonitorReport("run-monitor-test", nil, flatEquity(10), newStubDetector(nil, nil), time.Now())
	require.Equal(t, btstate.MonitorStatusUnavailable, report.Status)
	require.Contains(t, report.Unavailable, "regime_observations_missing")
}

func TestSummarizeRegime_CountsFallbacksAndBreaksTies(t *testing.T) {
	obs := []btstate.RegimeObservation{
		{Date: time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC), Trend: "up", Volatility: "low"},
		{Date: time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC), Trend: "down", Volatility: "low", Fallback: true},
	}
	summary := summarizeRegime(obs)
	require.Equal(t, 2, summary.Observations)
	require.Equal(t, 1, summary.Fallbacks)
	require.Equal(t, "down", summary.DominantTrend, "平票取字典序最小（确定性）")
	require.Equal(t, "low", summary.DominantVolatility)
	require.Equal(t, "2024-01-02", summary.FirstDate)
	require.Equal(t, "2024-01-03", summary.LastDate)
}

// stubDetector 是测试用的 DriftDetector：可控返回 / 可控报错。
type stubDetector struct {
	results []*monitor.DriftResult
	err     error
}

func newStubDetector(results []*monitor.DriftResult, err error) *stubDetector {
	return &stubDetector{results: results, err: err}
}

func (s *stubDetector) DetectAll([]float64) ([]*monitor.DriftResult, error) {
	return s.results, s.err
}
