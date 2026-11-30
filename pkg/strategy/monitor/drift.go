package monitor

import (
	"fmt"
	"math"

	"github.com/ruoxizhnya/tellurion-kit/statistics"
)

// CORE-V2-P2A-A-MONITOR-SKELETON（ODR-076 D3）：drift 侧的真实实现。
//
// 现状订正：`pkg/ai/drift` 包已不存在，`pkg/strategy/monitor` 的
// `DriftDetector` 接口在此之前**没有任何实现** —— `SetDriftDetector` 的注释
// 指向一个幽灵类型。本文件补上唯一实现，并把口径写死成可复算的：
//
//   - 输入按时间序切成**参考窗 / 当前窗**（各取后半段的一半，等长）；
//   - 均值位移按**参考窗样本标准差**归一（z 分数）；参考窗方差为 0 时退化为
//     「位移绝对值 > 0 即报」，避免除零产出 Inf/NaN；
//   - 波动放大按两窗标准差比值判断；
//   - **零随机**：同输入同输出。漂移结论要能被人对拍，不能每次跑出新答案。
//
// 这里只回答「数据上有没有位移」，不回答「该不该停策略」：后者由
// `StrategyMonitor.CheckStatus` 的阈值与 P2a-b 的基线对照决定。
const (
	// DefaultDriftMinSamplesPerWindow 是单个窗口的最小样本数。
	// 两个窗口共需 2×该值；不足时返回空结论而不是报错 —— 「还判断不了」
	// 不是故障。
	DefaultDriftMinSamplesPerWindow = 10

	// DefaultDriftZThreshold 是判定位移显著的 z 分数门槛。
	DefaultDriftZThreshold = 2.0

	// driftHighSeverityZ 之上判 high（monitor 会升级成 Critical 告警）。
	driftHighSeverityZ = 3.0

	// driftVarianceRatio 是波动放大的判定阈值（当前窗标准差 / 参考窗）。
	driftVarianceRatio = 2.0

	// driftZeroTolerance 是参考窗方差为 0 时判定「有位移」的下限。
	// 取 1e-12 而不是 0：浮点累加的噪声不该被读成位移。
	driftZeroTolerance = 1e-12
)

// TwoWindowDriftDetector 是 `DriftDetector` 的生产实现（确定性两窗对拍）。
//
// 零值可用：两个字段留 0 时分别回落默认值。
type TwoWindowDriftDetector struct {
	// MinSamplesPerWindow 是单窗最小样本数，<=0 时用默认值。
	MinSamplesPerWindow int
	// ZThreshold 是均值位移的显著性门槛，<=0 时用默认值。
	ZThreshold float64
}

// NewTwoWindowDriftDetector 返回默认配置的检测器。
func NewTwoWindowDriftDetector() *TwoWindowDriftDetector {
	return &TwoWindowDriftDetector{
		MinSamplesPerWindow: DefaultDriftMinSamplesPerWindow,
		ZThreshold:          DefaultDriftZThreshold,
	}
}

// DetectAll 对一段按时间升序的序列做两窗对拍，返回至多两条结论：
// 均值位移（先）与波动放大（后）。样本不足时返回 (nil, nil)。
//
// 返回的 `DriftType` 只会是 `degradation` / `improvement` / `variance_change`；
// 「改善」是否上报由调用方决定（`CheckStatus` 只上报不利漂移）。
func (d *TwoWindowDriftDetector) DetectAll(values []float64) ([]*DriftResult, error) {
	minSamples := d.MinSamplesPerWindow
	if minSamples <= 0 {
		minSamples = DefaultDriftMinSamplesPerWindow
	}
	threshold := d.ZThreshold
	if threshold <= 0 {
		threshold = DefaultDriftZThreshold
	}

	window := len(values) / 2
	if window < minSamples {
		return nil, nil
	}
	reference := values[len(values)-2*window : len(values)-window]
	current := values[len(values)-window:]

	results := make([]*DriftResult, 0, 2)

	refMean := statistics.Mean(reference)
	curMean := statistics.Mean(current)
	refStd := statistics.SampleStdDev(reference)
	delta := curMean - refMean

	switch {
	case refStd > 0:
		z := delta / refStd
		if math.Abs(z) >= threshold {
			driftType := "degradation"
			if delta > 0 {
				driftType = "improvement"
			}
			severity := "medium"
			if math.Abs(z) >= driftHighSeverityZ {
				severity = "high"
			}
			results = append(results, &DriftResult{
				DriftDetected: true,
				DriftType:     driftType,
				Severity:      severity,
				Statistic:     z,
				Message: fmt.Sprintf(
					"mean shifted by %.6f (z=%.2f) between reference and current window",
					delta, z),
			})
		}
	case math.Abs(delta) > driftZeroTolerance:
		// 参考窗方差为 0：z 分数没有定义，用位移绝对值判定，并如实说明
		// 判据退化 —— 不让读者以为这是标准化后的结论。
		driftType := "degradation"
		if delta > 0 {
			driftType = "improvement"
		}
		results = append(results, &DriftResult{
			DriftDetected: true,
			DriftType:     driftType,
			Severity:      "high",
			Statistic:     delta,
			Message: fmt.Sprintf(
				"mean shifted by %.6f with zero-variance reference window (z undefined)",
				delta),
		})
	}

	// 波动放大：均值不变但风险变了，同样是一次漂移。
	if refStd > 0 {
		curStd := statistics.SampleStdDev(current)
		if ratio := curStd / refStd; ratio >= driftVarianceRatio {
			results = append(results, &DriftResult{
				DriftDetected: true,
				DriftType:     "variance_change",
				Severity:      "medium",
				Statistic:     ratio,
				Message: fmt.Sprintf(
					"volatility ratio %.2f between reference and current window", ratio),
			})
		}
	}

	return results, nil
}
