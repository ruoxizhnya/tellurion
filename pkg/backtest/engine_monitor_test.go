package backtest

import (
	"context"
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/strategy/monitor"
)

// CORE-V2-P2A-A-MONITOR-SKELETON：接线腿（run 收尾真的挂结论）。
//
// 两条用例对应 TASKS.md 里 P2a ⑤①②③ 的可机械部分：
//   - TestP2A_MonitorWired          ：一次真 run 后读面有 regime + drift 结论；
//   - TestP2A_MonitorFailureVisible ：监控计算失败 ⇒ 读面显式 monitor_unavailable。
//
// 破坏验证（见施工记录）：删掉 runBacktestInternal 里的 SetMonitorReport 调用
// ⇒ 第一条用例在 `report == nil` 处红。

func runP2AMonitorScenario(t *testing.T, runID string, setup func(*Engine)) (*Engine, *BacktestResponse) {
	t.Helper()
	registerQT63Probe(t)

	sc := provenanceBaseline()
	prov := provenanceProvider(t, sc.pool, sc.days)
	eng, err := NewEngine(provenanceViper(sc.seed, sc.commission, sc.slippage, sc.stampTax), prov, zerolog.Nop())
	require.NoError(t, err)
	applyOptions(eng, provenanceBaseOptions(t))
	if setup != nil {
		setup(eng)
	}

	resp, err := eng.RunBacktest(context.Background(), BacktestRequest{
		Strategy:       qt63ProbeName,
		StockPool:      sc.pool,
		StartDate:      provenanceTestStart.Format("2006-01-02"),
		EndDate:        provenanceTestStart.AddDate(0, 0, sc.days-1).Format("2006-01-02"),
		InitialCapital: 1_000_000,
		RiskFreeRate:   ptrF64(0.03),
		RunID:          runID,
	})
	require.NoError(t, err, "基线 run 不应失败")
	return eng, resp
}

func TestP2A_MonitorWired(t *testing.T) {
	const runID = "p2a-monitor-wired"
	eng, resp := runP2AMonitorScenario(t, runID, nil)
	require.Equal(t, StatusCompleted, resp.Status)

	report, found := eng.GetBacktestMonitorReport(runID)
	require.True(t, found, "刚跑完的 run 必须在内存态里")
	require.NotNil(t, report, "run 收尾必须挂监控结论 —— 没挂就是 P2a 的调用点丢了")

	require.Contains(t, []string{MonitorStatusOK, MonitorStatusDegraded}, report.Status,
		"正常 run 的状态只能是 ok / degraded，unavailable 说明组件没接上")
	require.Empty(t, report.Unavailable)
	require.Equal(t, 20, report.Regime.Observations, "日循环每个交易日一条 regime 观测")
	require.Equal(t, "sideways", report.Regime.DominantTrend,
		"本仓未注入 RiskManager 时 regime 逐日回落默认值，汇总须如实反映")
	require.Greater(t, report.Regime.Fallbacks, 0,
		"未注入 RiskManager 时 regime 检测会失败并回落默认值；回落次数必须被算出来"+
			"（否则「一整年 sideways」分不清是市场如此还是检测一直失败）")
	require.LessOrEqual(t, report.Regime.Fallbacks, report.Regime.Observations)
	require.True(t, report.Drift.Available, "默认装配了确定性两窗检测器")
	require.NotZero(t, report.Performance.Observations)
	require.False(t, report.ComputedAt.IsZero(), "结论必须带计算时间")

	// CORE-RISK-TREND-MULTIPLIER-CAP-ORDER：仓位裁剪记账必须挂在读面上。
	// 本夹具的 regime 逐日回落 {sideways, medium}，基数 0.15 撞单票上限
	// 0.10 ⇒ 趋势乘数在结果里不可观测，cap_binding 必须如实带出 ——
	// 记账不进报告，这条裁决就退化回「参数看起来生效」。
	require.Greater(t, report.Sizing.Orders, 0,
		"本 run 产出了 sizing 结果，裁剪记账必须进监控报告")
	require.Greater(t, report.Sizing.CapBinding, 0,
		"sideways/medium 档基数撞上限，cap_binding 必须可见（不许静默消失）")
	require.Zero(t, report.Sizing.BearReduced,
		"回落 regime 是 sideways，不该产生 bear 减仓计数")
}

func TestP2A_MonitorFailureVisible(t *testing.T) {
	const runID = "p2a-monitor-failure"
	eng, resp := runP2AMonitorScenario(t, runID, func(e *Engine) { e.SetMonitorDriftDetector(failingDetector{}) })
	require.Equal(t, StatusCompleted, resp.Status, "监控失败不得改变 run 的终态")

	report, found := eng.GetBacktestMonitorReport(runID)
	require.True(t, found)
	require.NotNil(t, report)
	require.Equal(t, MonitorStatusUnavailable, report.Status,
		"检测器报错必须显式 monitor_unavailable，不得静默返回 ok 或空对象")
	require.False(t, report.Drift.Available, "没算出来的漂移结论不得标成可用")
	require.False(t, report.Drift.Detected)
	require.NotEmpty(t, report.Unavailable)
	require.Contains(t, report.Unavailable[0], "drift_detector_error")
}

// failingDetector 模拟「漂移后端挂了」。
type failingDetector struct{}

func (failingDetector) DetectAll([]float64) ([]*monitor.DriftResult, error) {
	return nil, errors.New("drift backend unavailable")
}
