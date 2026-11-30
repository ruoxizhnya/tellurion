package state

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// CORE-V2-P2A-A：监控结论在 state 上的读写语义。
//
// 三条：未设置时读 nil（不是空对象）、写入是副本（外部改不到内部）、
// 冻结后写入被拒（run 收尾之后不允许再改观测）。

func TestMonitorReportAccessors(t *testing.T) {
	var s BacktestState

	require.Nil(t, s.MonitorReport(), "没设置时必须返回 nil —— 空对象会被读成「测了没事」")

	report := &RunMonitorReport{
		Status:     MonitorStatusDegraded,
		ComputedAt: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC),
		Unavailable: []string{
			"drift_detector_error: boom",
		},
	}
	require.True(t, s.SetMonitorReport(report))

	got := s.MonitorReport()
	require.NotNil(t, got)
	require.Equal(t, MonitorStatusDegraded, got.Status)

	// 副本语义：调用方改返回值不得影响内部状态。
	got.Status = MonitorStatusOK
	got.Unavailable[0] = "tampered"
	require.Equal(t, MonitorStatusDegraded, s.MonitorReport().Status)
	require.Equal(t, "drift_detector_error: boom", s.MonitorReport().Unavailable[0])

	// 冻结后写入被拒（RunBacktest 在收尾后统一 Freeze）。
	s.Freeze()
	require.False(t, s.SetMonitorReport(&RunMonitorReport{Status: MonitorStatusOK}),
		"冻结之后不得再改监控结论")
	require.Equal(t, MonitorStatusDegraded, s.MonitorReport().Status)
}
