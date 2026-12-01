package metrics

// V-01.P3 · Deflated Sharpe Ratio（DSR）。
//
// 为什么需要：Sharpe 是「挑出来的那一个」的统计量，试验次数越多，最大值越
// 容易被运气推高。DSR 把「选择偏差 + 非正态」一起折进去，回答的是「在做了 N
// 次试验的前提下，这个 Sharpe 还显著吗」（Bailey & López de Prado, The
// Deflated Sharpe Ratio；设计 §1 V-01.P3、高层设计 §2 风险清单）。
//
// 落点与口径（ADR-048）：
//   - 唯一权威落点就是本包：净值/回撤/Sharpe 的公式只有这一份，DSR 复用同一
//     份日收益与同一个 Sharpe 定义（`CalculateSharpeRatio` 的 mean/std 口径），
//     不另立公式；
//   - DSR 只消费权益曲线派生的**日收益**与「同批试验的 Sharpe 集合」，不重建
//     持仓与现金流（ADR-048 D2）；
//   - 新增指标不改动既有指标公式，因此不需要新 `metric_caliber_id`；口径版本
//     仍随 run provenance 的 `MetricCaliberID` 记录。
//
// 失败语义（设计 §2.2 I-V01.P3「样本不足标「未评估」，不输出单点 Sharpe
// 结论」）：任何一项前提不成立都返回 Defined=false + 可读 Reason，由序列化
// 侧按既有约定写成 `null` + `undefined_metrics`——**不返回 NaN**，也不填 0。

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/ruoxizhnya/tellurion-kit/statistics"
)

const (
	// MinDeflatedSharpeObservations 是 DSR 可评估的最小日收益样本数（一年约 244 个
	// A 股交易日，取四分之一年）。少于它时偏度/峰度与 Sharpe 的估计误差会主导
	// DSR 本身，给一个数字只会被当成结论——这与 V-26 小样本纪律同口径：不判，
	// 而不是判一个不可靠的结论。
	MinDeflatedSharpeObservations = 60

	// minDeflatedSharpeTrials 是选择偏差可估的最小试验数：只有一次试验时
	// SR0 = 0，DSR 退化成 PSR，「校正选择偏差」这句话就不成立。
	minDeflatedSharpeTrials = 2

	// eulerGamma 是 Euler–Mascheroni 常数（SR0 的期望最大值公式里的系数）。
	eulerGamma = 0.5772156649015329
)

// DeflatedSharpe 是 DSR 的计算结果。
//
// 未定义时 Value 恒为 0 且 Defined=false——消费端必须看 Defined，不能把 0
// 当成「DSR 很差」；序列化（MarshalJSON）直接写 null，与 walk-forward 报告
// 的 `null + undefined_metrics` 约定一致。
type DeflatedSharpe struct {
	// Observations 是日收益样本数 n。
	Observations int
	// Trials 是同批试验数 N。
	Trials int
	// Sharpe 是本次（被选中的）策略的日频 Sharpe（未年化，与 DSR 公式同量纲）。
	Sharpe float64
	// ExpectedMaxSharpe 是零假设下 N 次试验的期望最大 Sharpe（SR0）。
	ExpectedMaxSharpe float64
	// ZScore 是 DSR 的正态分位点。
	ZScore float64
	// Value 是 DSR 本身（0~1；越大越不像运气）。
	Value float64
	// Defined 报告本次是否可评估。
	Defined bool
	// Reason 是「未评估」的原因（Defined=true 时为空）。
	Reason string
}

// UndefinedMetric 返回 (是否未定义, 原因)，便于调用方拼 `undefined_metrics` 清单。
func (d DeflatedSharpe) UndefinedMetric() (bool, string) {
	if d.Defined {
		return false, ""
	}
	return true, d.Reason
}

// MarshalJSON 让「未评估」写成 null（不写 0，也不写 NaN）。
func (d DeflatedSharpe) MarshalJSON() ([]byte, error) {
	if !d.Defined {
		return []byte("null"), nil
	}
	type plain struct {
		Observations      int     `json:"observations"`
		Trials            int     `json:"trials"`
		Sharpe            float64 `json:"sharpe"`
		ExpectedMaxSharpe float64 `json:"expected_max_sharpe"`
		ZScore            float64 `json:"z_score"`
		Value             float64 `json:"value"`
	}
	return json.Marshal(plain{
		Observations:      d.Observations,
		Trials:            d.Trials,
		Sharpe:            d.Sharpe,
		ExpectedMaxSharpe: d.ExpectedMaxSharpe,
		ZScore:            d.ZScore,
		Value:             d.Value,
	})
}

// CalculateDeflatedSharpeRatio 计算 DSR。
//
// 参数：
//   - returns：策略的**日收益**序列（由权益曲线派生，见 CalculateReturns）；
//   - trialSharpes：同批试验各自的日频 Sharpe（含被选中的这一个）。试验数 N 与
//     试验间 Sharpe 方差都从它来——不给 N 与方差，DSR 无从校正选择偏差。
//
// 公式（Bailey & López de Prado）：
//
//	SR0 = sqrt(Var(SR_trials)) * ((1-γ)·Φ⁻¹(1-1/N) + γ·Φ⁻¹(1-1/(N·e)))
//	DSR = Φ( (SR - SR0)·sqrt(n-1) / sqrt(1 - γ3·SR + (γ4-1)/4·SR²) )
//
// 其中 SR 是日频 Sharpe，γ3 为收益偏度、γ4 为收益峰度（非超额），γ 为
// Euler–Mascheroni 常数。
//
// 未定义（Defined=false）的六种情形都在 Reason 里点名，没有一种退化成 0/NaN。
func CalculateDeflatedSharpeRatio(returns []float64, trialSharpes []float64) DeflatedSharpe {
	out := DeflatedSharpe{
		Observations: len(returns),
		Trials:       len(trialSharpes),
	}

	if len(returns) < MinDeflatedSharpeObservations {
		out.Reason = fmt.Sprintf("样本不足：日收益 %d 条 < %d 条 ⇒ DSR 未评估",
			len(returns), MinDeflatedSharpeObservations)
		return out
	}
	if len(trialSharpes) < minDeflatedSharpeTrials {
		out.Reason = fmt.Sprintf("试验数不足：%d 次 < %d 次 ⇒ 选择偏差不可估 ⇒ DSR 未评估",
			len(trialSharpes), minDeflatedSharpeTrials)
		return out
	}

	for i, r := range returns {
		if math.IsNaN(r) || math.IsInf(r, 0) {
			out.Reason = fmt.Sprintf("日收益含非有限值（第 %d 条）⇒ DSR 未评估", i+1)
			return out
		}
	}
	for i, s := range trialSharpes {
		if math.IsNaN(s) || math.IsInf(s, 0) {
			out.Reason = fmt.Sprintf("试验 Sharpe 含非有限值（第 %d 次试验）⇒ DSR 未评估", i+1)
			return out
		}
	}

	stdDev := statistics.SampleStdDev(returns)
	if stdDev < minDailyDispersionForRatio {
		out.Reason = fmt.Sprintf("日收益离散度 %.3g 低于可测下限 %.3g ⇒ Sharpe 无定义 ⇒ DSR 未评估",
			stdDev, minDailyDispersionForRatio)
		return out
	}

	n := float64(len(returns))
	sharpe := statistics.Mean(returns) / stdDev
	out.Sharpe = sharpe

	// 试验间 Sharpe 方差：选择偏差的规模。
	trialStd := statistics.SampleStdDev(trialSharpes)
	trialVar := trialStd * trialStd
	if !(trialVar > 0) {
		out.Reason = fmt.Sprintf("试验间 Sharpe 方差为 %.3g ⇒ 选择偏差不可估 ⇒ DSR 未评估", trialVar)
		return out
	}
	trials := float64(len(trialSharpes))
	sr0 := trialStd * ((1-eulerGamma)*inverseNormalCDF(1-1/trials) +
		eulerGamma*inverseNormalCDF(1-1/(trials*math.E)))
	if math.IsNaN(sr0) || math.IsInf(sr0, 0) {
		out.Reason = fmt.Sprintf("期望最大 Sharpe 非有限（N=%d, 试验标准差=%.3g）⇒ DSR 未评估", len(trialSharpes), trialStd)
		return out
	}
	out.ExpectedMaxSharpe = sr0

	skew := momentSkewness(returns)
	kurt := momentKurtosis(returns)
	// 分母是「非正态校正」：1 - γ3·SR + (γ4-1)/4·SR²。
	denomSq := 1 - skew*sharpe + (kurt-1)/4*sharpe*sharpe
	if !(denomSq > 0) || math.IsNaN(denomSq) || math.IsInf(denomSq, 0) {
		out.Reason = fmt.Sprintf("偏度/峰度校正项非正（skew=%.3g kurt=%.3g SR=%.3g ⇒ 项=%.3g）⇒ DSR 未定义",
			skew, kurt, sharpe, denomSq)
		return out
	}

	z := (sharpe - sr0) * math.Sqrt(n-1) / math.Sqrt(denomSq)
	if math.IsNaN(z) || math.IsInf(z, 0) {
		out.Reason = fmt.Sprintf("DSR 分位点非有限（SR=%.3g SR0=%.3g）⇒ DSR 未评估", sharpe, sr0)
		return out
	}

	out.ZScore = z
	out.Value = normalCDF(z)
	out.Defined = true
	return out
}

// momentSkewness 是总体偏度 m3/m2^1.5（与 DSR 公式的样本矩口径一致）。
// 调用方已保证 len >= MinDeflatedSharpeObservations。
func momentSkewness(xs []float64) float64 {
	mean := statistics.Mean(xs)
	var m2, m3 float64
	for _, x := range xs {
		d := x - mean
		m2 += d * d
		m3 += d * d * d
	}
	n := float64(len(xs))
	m2 /= n
	m3 /= n
	if m2 <= 0 {
		return 0
	}
	return m3 / math.Pow(m2, 1.5)
}

// momentKurtosis 是总体峰度 m4/m2²（**非**超额峰度；正态分布为 3）。
func momentKurtosis(xs []float64) float64 {
	mean := statistics.Mean(xs)
	var m2, m4 float64
	for _, x := range xs {
		d := x - mean
		m2 += d * d
		m4 += d * d * d * d
	}
	n := float64(len(xs))
	m2 /= n
	m4 /= n
	if m2 <= 0 {
		return 0
	}
	return m4 / (m2 * m2)
}

// normalCDF 是标准正态分布函数。
func normalCDF(x float64) float64 {
	return 0.5 * math.Erfc(-x/math.Sqrt2)
}

// inverseNormalCDF 是标准正态分位函数（Acklam 有理逼近，绝对误差 < 1.15e-9）。
//
// 自己实现而不引第三方包的理由：DSR 只用到两个分位点，为它加一个统计分布
// 依赖不划算；精度对 DSR 的 1e-9 量级误差远小于收益估计本身的误差。
func inverseNormalCDF(p float64) float64 {
	if p <= 0 {
		return math.Inf(-1)
	}
	if p >= 1 {
		return math.Inf(1)
	}

	a := [6]float64{-3.969683028665376e+01, 2.209460984245205e+02, -2.759285104469687e+02,
		1.383577518672690e+02, -3.066479806614716e+01, 2.506628277459239e+00}
	b := [5]float64{-5.447609879822406e+01, 1.615858368580409e+02, -1.556989798598866e+02,
		6.680131188771972e+01, -1.328068155288572e+01}
	c := [6]float64{-7.784894002430293e-03, -3.223964580411365e-01, -2.400758277161838e+00,
		-2.549732539343734e+00, 4.374664141464968e+00, 2.938163982698783e+00}
	d := [4]float64{7.784695709041462e-03, 3.224671290700398e-01, 2.445134137142996e+00,
		3.754408661907416e+00}

	const pLow = 0.02425
	const pHigh = 1 - pLow

	switch {
	case p < pLow:
		q := math.Sqrt(-2 * math.Log(p))
		return (((((c[0]*q+c[1])*q+c[2])*q+c[3])*q+c[4])*q + c[5]) /
			((((d[0]*q+d[1])*q+d[2])*q+d[3])*q + 1)
	case p > pHigh:
		q := math.Sqrt(-2 * math.Log(1-p))
		return -(((((c[0]*q+c[1])*q+c[2])*q+c[3])*q+c[4])*q + c[5]) /
			((((d[0]*q+d[1])*q+d[2])*q+d[3])*q + 1)
	default:
		q := p - 0.5
		r := q * q
		return (((((a[0]*r+a[1])*r+a[2])*r+a[3])*r+a[4])*r + a[5]) * q /
			(((((b[0]*r+b[1])*r+b[2])*r+b[3])*r+b[4])*r + 1)
	}
}
