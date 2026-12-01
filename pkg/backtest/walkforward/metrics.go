package walkforward

// 逐窗指标与汇总指标的**唯一实现**（V-27.P3 之后由读面端点调用）。
//
// 为什么要有这两个导出函数：编排把 WFA 拆成 train / test 子 run 自己跑，跑完只留下
// `run.backtest_results` 里的逐 run 指标。父作业要出「逐窗指标 + 汇总 + 过拟合启发式」，
// 而这份口径在本包里已经存在（`computeAggregateMetrics` / `detectOverfitting`，
// E-V44-2 的报告就是它算的）。让 analytics 或编排再写一份，就会有两个
// `overfit_score`——这是「算法只有一份」最典型的破口。
//
// 所以这里只做**搬运**：把一个「逐窗结果」列表交给同一对未导出函数，
// 不复制任何公式。新增/修改口径仍然只在这两个函数里发生。

import (
	"fmt"
	"math"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
)

// maxMetricsWindows 是单次聚合允许的窗口数上限。
//
// 只是防误用（聚合是 O(n)，没有外部 I/O）；真实的 3 年日频日历一年约 244 个交易日，
// 上千窗已远超任何实际口径。
const maxMetricsWindows = 2000

// ErrTooManyWindows 表示窗口数超过 maxMetricsWindows。
var ErrTooManyWindows = fmt.Errorf("walkforward: too many windows (max %d)", maxMetricsWindows)

// OOSvsTrainRatio 返回单窗「测试段相对训练段的 Sharpe 比」。
//
// 语义（REV-20）：两段是**同参数独立回测**，这个比值只回答「B 段行情里策略表现是
// A 段的几倍」，不回答「有没有过拟合」——没有优化步骤就没有 in-sample 拟合。
// `trainSharpe` 落在 0 附近时比值无定义，返回 NaN（由调用方决定写成 null 还是
// 计入 `undefined_metrics`）。
//
// 训练段 Sharpe ≈ 0 的判据（`> 1e-9`）是这一口径的**唯一**定义处：
// `runSingleWindow` 与新端点都调它，不各自写一遍阈值。
func OOSvsTrainRatio(trainSharpe, testSharpe float64) float64 {
	if trainSharpe > 1e-9 {
		return testSharpe / trainSharpe
	}
	return math.NaN()
}

// MetricsFor 用**同一份**实现补全报告的汇总指标与过拟合启发式分数。
//
// 输入只需每窗的 `TrainSharpe` / `TestSharpe` / `TestReturn` / `TestMaxDrawdown`
// （以及 `OOSvsTrain`，通常由 `OOSvsTrainRatio` 给出）；`TrainResult` / `TestResult`
// 允许为空——汇总与启发式都不读它们。
//
// 返回的报告里 `Windows` 即入参切片（不深拷贝）：调用方拿到的就是自己交进来的行，
// 汇总字段是新增的。这与 `RunWalkForward` 的产出同形，读的人不必分辨两种报告。
func MetricsFor(windows []*domain.WalkForwardResult) (domain.WalkForwardReport, error) {
	if len(windows) > maxMetricsWindows {
		return domain.WalkForwardReport{}, ErrTooManyWindows
	}
	report := domain.WalkForwardReport{Windows: windows}
	// 两个方法都不碰 engine 的 logger / runner，零值即可（不构造第二个引擎实例的语义）。
	engine := &WalkForwardEngine{}
	engine.computeAggregateMetrics(&report)
	engine.detectOverfitting(&report)
	return report, nil
}
