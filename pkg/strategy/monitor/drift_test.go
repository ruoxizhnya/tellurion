package monitor

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// CORE-V2-P2A-A-MONITOR-SKELETON：drift 侧的**唯一生产实现**。
//
// 背景（实测）：`pkg/ai/drift` 包已不存在，`monitor.go:27/45/225` 注释里引用的
// `drift.Detector` 是幽灵引用 —— 整个仓里 `DriftDetector` 接口没有任何实现，
// 所以 `SetDriftDetector` 从来没有被真正接上过。本用例钉住这个检测器的行为：
// 确定性（同输入同输出）、只在样本够时才下结论、退化/改善/方差变化三类分得清。

// windowSeries 生成「围绕 center 小幅波动」的确定性序列，长度 n。
// 用固定模式而不是随机数：结论必须可复算，不能每次跑出不同答案。
func windowSeries(center, amp float64, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		if i%2 == 0 {
			out[i] = center + amp
		} else {
			out[i] = center - amp
		}
	}
	return out
}

func refThen(cur []float64) []float64 {
	out := make([]float64, 0, len(refThenRef)+len(cur))
	out = append(out, refThenRef...)
	return append(out, cur...)
}

// refThenRef 是两个窗口共用的参考段（20 天，均值 0.01、振幅 0.001）。
var refThenRef = windowSeries(0.01, 0.001, 20)

func TestTwoWindowDriftDetector_NoDriftWhenStable(t *testing.T) {
	d := NewTwoWindowDriftDetector()
	values := refThen(windowSeries(0.01, 0.001, 20))

	results, err := d.DetectAll(values)
	require.NoError(t, err)
	require.Empty(t, results, "两个窗口同分布时不得报漂移，实际 %+v", results)
}

func TestTwoWindowDriftDetector_DetectsDegradation(t *testing.T) {
	d := NewTwoWindowDriftDetector()
	// 参考段均值 +0.01，当前段均值 -0.01：收益水平整体下移。
	values := refThen(windowSeries(-0.01, 0.001, 20))

	results, err := d.DetectAll(values)
	require.NoError(t, err)
	require.NotEmpty(t, results, "收益整体下移必须报漂移")

	first := results[0]
	require.True(t, first.DriftDetected)
	require.Equal(t, "degradation", first.DriftType, "下移是退化，不是改善")
	require.Equal(t, "high", first.Severity, "20 倍标准差的位移应判 high")
	require.NotEmpty(t, first.Message)
	require.False(t, math.IsInf(first.Statistic, 0) || math.IsNaN(first.Statistic),
		"statistic 必须是有限值（Inf/NaN 进不了 JSON）")
}

func TestTwoWindowDriftDetector_ImprovementIsLabelled(t *testing.T) {
	d := NewTwoWindowDriftDetector()
	values := refThen(windowSeries(0.03, 0.001, 20))

	results, err := d.DetectAll(values)
	require.NoError(t, err)
	require.NotEmpty(t, results)
	require.Equal(t, "improvement", results[0].DriftType,
		"上移要如实标改善 —— 由 monitor.CheckStatus 决定是否上报，检测器不替它隐藏")
}

func TestTwoWindowDriftDetector_DetectsVarianceChange(t *testing.T) {
	d := NewTwoWindowDriftDetector()
	// 均值不变（两窗都是 0），但当前段波动放大 10 倍。
	values := append(windowSeries(0, 0.001, 20), windowSeries(0, 0.01, 20)...)

	results, err := d.DetectAll(values)
	require.NoError(t, err)
	require.NotEmpty(t, results, "波动放大同样是一次漂移")
	require.Equal(t, "variance_change", results[0].DriftType)
	require.NotEqual(t, "high", results[0].Severity, "方差变化不是方向性退化，不判 high")
}

func TestTwoWindowDriftDetector_InsufficientSamples(t *testing.T) {
	d := NewTwoWindowDriftDetector()

	for _, values := range [][]float64{nil, {0.01}, refThenRef[:5]} {
		results, err := d.DetectAll(values)
		require.NoError(t, err, "样本不足不是错误（是「还判断不了」）")
		require.Empty(t, results)
	}
}

func TestTwoWindowDriftDetector_ZeroVarianceReference(t *testing.T) {
	d := NewTwoWindowDriftDetector()
	// 参考段完全不动（方差 0），当前段整体下移：归一化会除零，
	// 必须走「位移绝对值」分支，而不是返回 Inf/NaN 或静默不报。
	// 参考段必须**精确**为常量（20 个 0）才算零方差：重复 0.01 时
	// 浮点均值与元素有 1e-18 级偏差，样本标准差不为 0，会走 z 分支。
	values := append(make([]float64, 20), windowSeries(-0.02, 0, 20)...)

	results, err := d.DetectAll(values)
	require.NoError(t, err)
	require.NotEmpty(t, results)
	require.Equal(t, "degradation", results[0].DriftType)
	require.Equal(t, "high", results[0].Severity)
	require.False(t, math.IsInf(results[0].Statistic, 0) || math.IsNaN(results[0].Statistic))
}

func TestTwoWindowDriftDetector_Deterministic(t *testing.T) {
	values := refThen(windowSeries(-0.01, 0.001, 20))

	first, err := NewTwoWindowDriftDetector().DetectAll(values)
	require.NoError(t, err)
	second, err := NewTwoWindowDriftDetector().DetectAll(values)
	require.NoError(t, err)

	require.Equal(t, first, second, "同输入必须同输出（结论要可复算）")
}

func TestTwoWindowDriftDetector_ZeroValueUsesDefaults(t *testing.T) {
	// 零值可用：两个字段留 0 时回落默认（否则装配层忘了 New 就永远「判断不了」）。
	d := &TwoWindowDriftDetector{}
	results, err := d.DetectAll(refThen(windowSeries(-0.01, 0.001, 20)))
	require.NoError(t, err)
	require.NotEmpty(t, results)
}

func TestTwoWindowDriftDetector_ZeroVarianceWithoutShiftIsQuiet(t *testing.T) {
	// 参考窗与当前窗都完全不动：方差为 0 且没有位移 ⇒ 不得报漂移
	// （零方差分支只在「有位移」时才该出声）。
	values := make([]float64, 40)
	results, err := NewTwoWindowDriftDetector().DetectAll(values)
	require.NoError(t, err)
	require.Empty(t, results)
}

func TestTwoWindowDriftDetector_ZeroVarianceImprovement(t *testing.T) {
	// 零方差参考段 + 上移：同样要走零方差分支，并如实标 improvement。
	values := append(make([]float64, 20), windowSeries(0.02, 0, 20)...)
	results, err := NewTwoWindowDriftDetector().DetectAll(values)
	require.NoError(t, err)
	require.NotEmpty(t, results)
	require.Equal(t, "improvement", results[0].DriftType)
}
