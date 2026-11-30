package monitor

import (
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// CORE-V2-P2A-A：drift 检测器与 StrategyMonitor 的**合流**。
//
// 接线后 `CheckStatus` 是唯一消费漂移结论的地方（`engine.go` 收尾用的是同一份
// `DetectAll` 结论，但阈值口径在这里）。这条用例证明两件事：
//   1. 退化类漂移会被上报成 AlertDriftDetected 并把策略推到 Warning；
//   2. 「改善」不会被上报（检测器如实标 improvement，监控侧过滤掉）。
//
// 顺带覆盖 StrategyStatus.String / Stop / Restart / SetWindowSize 这些
// 此前零覆盖的公开面 —— 它们是告警抑制的基础，不能靠「没人调」保留。

func TestStrategyStatusStringIsLowercase(t *testing.T) {
	require.Equal(t, "active", StatusActive.String())
	require.Equal(t, "warning", StatusWarning.String())
	require.Equal(t, "stopped", StatusStopped.String())
	require.Equal(t, "unknown", StrategyStatus(99).String())
}

func TestSetWindowSizeIgnoresNonPositive(t *testing.T) {
	m := NewStrategyMonitor(DefaultAlertThresholds(), zerolog.Nop())
	m.SetWindowSize(3)
	m.Register("s")
	for i := 0; i < 5; i++ {
		require.NoError(t, m.Update("s", 0.01, 100+float64(i)))
	}
	state, err := m.GetState("s")
	require.NoError(t, err)
	require.Len(t, state.Returns, 3, "窗口按 SetWindowSize 截断")

	// 非正值被忽略：窗口不会变成 0（那会让 Returns 永远为空）。
	m.SetWindowSize(0)
	require.NoError(t, m.Update("s", 0.01, 200))
	state, err = m.GetState("s")
	require.NoError(t, err)
	require.Len(t, state.Returns, 3)
}

func TestStopSuppressesAlertsAndRestartResumes(t *testing.T) {
	thresholds := DefaultAlertThresholds()
	m := NewStrategyMonitor(thresholds, zerolog.Nop())
	m.Register("s")
	// 连续 5 天亏损 ⇒ 触发 ConsecutiveLoss（Critical）。
	for i := 0; i < 5; i++ {
		require.NoError(t, m.Update("s", -0.01, 100-float64(i)))
	}
	require.NotEmpty(t, m.CheckStatus())

	require.NoError(t, m.Stop("s"))
	require.Empty(t, m.CheckStatus(), "Stop 之后不得再产生告警")

	require.NoError(t, m.Restart("s"))
	require.NotEmpty(t, m.CheckStatus(), "Restart 之后恢复评估")

	require.Error(t, m.Stop("missing"))
	require.Error(t, m.Restart("missing"))
}

func TestCheckStatusReportsDegradationDriftOnly(t *testing.T) {
	// 参考段 +1%、当前段 -1%：退化漂移。
	degrading := append(windowSeries(0.01, 0.001, 20), windowSeries(-0.01, 0.001, 20)...)
	// 参考段 +1%、当前段 +3%：改善（不上报）。
	improving := append(windowSeries(0.01, 0.001, 20), windowSeries(0.03, 0.001, 20)...)

	newMonitor := func() *StrategyMonitor {
		// 阈值全关：只留漂移这一条，避免连续亏损 / 回撤噪声混进断言。
		m := NewStrategyMonitor(AlertThresholds{}, zerolog.Nop())
		m.SetDriftDetector(NewTwoWindowDriftDetector())
		m.Register("s")
		return m
	}

	m := newMonitor()
	for _, r := range degrading {
		require.NoError(t, m.Update("s", r, 100))
	}
	alerts := m.CheckStatus()
	require.Len(t, alerts, 1, "只该有一条漂移告警，实际 %+v", alerts)
	require.Equal(t, AlertDriftDetected, alerts[0].Type)
	require.Equal(t, SeverityCritical, alerts[0].Severity, "high 级漂移升级为 Critical")
	require.Contains(t, strings.ToLower(alerts[0].Message), "shifted")

	state, err := m.GetState("s")
	require.NoError(t, err)
	require.Equal(t, StatusWarning, state.Status, "触发告警的策略推到 Warning")

	m = newMonitor()
	for _, r := range improving {
		require.NoError(t, m.Update("s", r, 100))
	}
	require.Empty(t, m.CheckStatus(), "改善不是退化，不得上报")
}
