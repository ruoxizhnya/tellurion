package metrics

// V-01.P3 · DSR 的执法测试（E-V01-3 的 core 腿）。
//
// 三条口径：
//  1. 数值必须与公式独立复算一致（测试里另写一遍 Bailey–López de Prado 的
//     式子，用 math.Erfc 而非实现里的 normalCDF），防止实现抄错符号/常数；
//  2. 单调性：试验数越多（同样离散度）DSR 越低，Sharpe 越高 DSR 越高——
//     前者是「选择偏差」，后者是「真实优势」，两者混了公式就一定不对；
//  3. 未评估的六种前提逐条有可读 Reason，并且序列化写 null（不写 0/NaN）。

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dsrTestReturns 造一段确定性日收益：漂移 + 正弦波动 + 一个可复现的偏度来源。
//
// 不用随机数：DSR 的判据要可重复，任何一次失败都能按同一份输入复现。
func dsrTestReturns(n int, drift float64) []float64 {
	returns := make([]float64, n)
	for i := range returns {
		x := float64(i)
		returns[i] = drift +
			0.006*math.Sin(x/7.0) +
			0.003*math.Cos(x/3.0) +
			0.002*float64((i%5)-2)/2.0
	}
	return returns
}

// dsrTestTrialSharpes 造 N 个试验的日频 Sharpe（围绕 0.03 有确定离散度）。
func dsrTestTrialSharpes(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		x := float64(i)
		out[i] = 0.03 + 0.004*math.Sin(x/1.7) + 0.001*float64(i%3)
	}
	return out
}

// expectedDSR 是公式的**独立**复算（用 Erfc 与逐项手写矩）。
func expectedDSR(returns, trialSharpes []float64) (sharpe, sr0, z, dsr float64) {
	n := float64(len(returns))

	var mean float64
	for _, r := range returns {
		mean += r
	}
	mean /= n

	var m2, m3, m4 float64
	for _, r := range returns {
		d := r - mean
		m2 += d * d
		m3 += d * d * d
		m4 += d * d * d * d
	}
	// 样本标准差（与 CalculateSharpeRatio 一致）：除以 n-1。
	std := math.Sqrt(m2 / (n - 1))
	sharpe = mean / std

	var tm float64
	for _, s := range trialSharpes {
		tm += s
	}
	tm /= float64(len(trialSharpes))
	var tss float64
	for _, s := range trialSharpes {
		tss += (s - tm) * (s - tm)
	}
	trialStd := math.Sqrt(tss / float64(len(trialSharpes)-1))

	nTrials := float64(len(trialSharpes))
	const gamma = 0.5772156649015329
	sr0 = trialStd * ((1-gamma)*inverseNormalForTest(1-1/nTrials) +
		gamma*inverseNormalForTest(1-1/(nTrials*math.E)))

	skew := (m3 / n) / math.Pow(m2/n, 1.5)
	kurt := (m4 / n) / math.Pow(m2/n, 2)

	z = (sharpe - sr0) * math.Sqrt(n-1) / math.Sqrt(1-skew*sharpe+(kurt-1)/4*sharpe*sharpe)
	dsr = 0.5 * math.Erfc(-z/math.Sqrt2)
	return sharpe, sr0, z, dsr
}

// inverseNormalForTest 用二分法求 Φ⁻¹（与实现里的 Acklam 逼近完全独立）。
func inverseNormalForTest(p float64) float64 {
	lo, hi := -10.0, 10.0
	for i := 0; i < 200; i++ {
		mid := (lo + hi) / 2
		if 0.5*math.Erfc(-mid/math.Sqrt2) < p {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

// TestDeflatedSharpe 是 E-V01-3 core 腿的主用例：数值与独立复算一致。
func TestDeflatedSharpe(t *testing.T) {
	returns := dsrTestReturns(252, 0.0004)
	trials := dsrTestTrialSharpes(50)

	got := CalculateDeflatedSharpeRatio(returns, trials)
	require.True(t, got.Defined, "252 条日收益 + 50 次试验应当可评估：%s", got.Reason)

	wantSharpe, wantSR0, wantZ, wantDSR := expectedDSR(returns, trials)
	assert.InDelta(t, wantSharpe, got.Sharpe, 1e-12, "Sharpe 必须是同一份日频口径")
	assert.InDelta(t, wantSR0, got.ExpectedMaxSharpe, 1e-9, "SR0 必须与公式一致")
	assert.InDelta(t, wantZ, got.ZScore, 1e-9, "DSR 分位点必须与公式一致")
	assert.InDelta(t, wantDSR, got.Value, 1e-9, "DSR 必须与公式一致")

	assert.Equal(t, 252, got.Observations)
	assert.Equal(t, 50, got.Trials)
	assert.Greater(t, got.Value, 0.0)
	assert.Less(t, got.Value, 1.0)

	undefined, reason := got.UndefinedMetric()
	assert.False(t, undefined, "可评估时 UndefinedMetric 必须为 false")
	assert.Empty(t, reason)

	// 真实数字（报告引用同一份输出，不是手写期望值）。
	t.Logf("DSR 实测：n=%d N=%d SR=%.6f SR0=%.6f z=%.6f DSR=%.6f",
		got.Observations, got.Trials, got.Sharpe, got.ExpectedMaxSharpe, got.ZScore, got.Value)
}

// TestDeflatedSharpe_Monotonic 钉住两条方向性事实。
func TestDeflatedSharpe_Monotonic(t *testing.T) {
	returns := dsrTestReturns(252, 0.0004)

	t.Run("试验数越多 DSR 越低（选择偏差）", func(t *testing.T) {
		few := CalculateDeflatedSharpeRatio(returns, dsrTestTrialSharpes(5))
		require.True(t, few.Defined, few.Reason)
		many := CalculateDeflatedSharpeRatio(returns, dsrTestTrialSharpes(200))
		require.True(t, many.Defined, many.Reason)

		assert.Greater(t, few.Value, many.Value,
			"同样离散度下，200 次试验的期望最大 Sharpe 更高 ⇒ DSR 必须更低（实测 %f vs %f）",
			few.Value, many.Value)
		assert.Greater(t, many.ExpectedMaxSharpe, few.ExpectedMaxSharpe)
		t.Logf("选择偏差：N=5 → SR0=%.6f DSR=%.6f；N=200 → SR0=%.6f DSR=%.6f",
			few.ExpectedMaxSharpe, few.Value, many.ExpectedMaxSharpe, many.Value)
	})

	t.Run("收益越高 DSR 越高（真实优势）", func(t *testing.T) {
		low := CalculateDeflatedSharpeRatio(dsrTestReturns(252, 0.0002), dsrTestTrialSharpes(50))
		high := CalculateDeflatedSharpeRatio(dsrTestReturns(252, 0.0012), dsrTestTrialSharpes(50))
		require.True(t, low.Defined, low.Reason)
		require.True(t, high.Defined, high.Reason)

		assert.Greater(t, high.Value, low.Value,
			"同样的选择偏差下，更高的真实 Sharpe ⇒ DSR 必须更高（实测 %f vs %f）",
			high.Value, low.Value)
		t.Logf("真实优势：漂移 0.0002 → SR=%.6f DSR=%.6f；漂移 0.0012 → SR=%.6f DSR=%.6f",
			low.Sharpe, low.Value, high.Sharpe, high.Value)
	})

	t.Run("样本越长 DSR 越可信（sqrt(n-1) 项）", func(t *testing.T) {
		short := CalculateDeflatedSharpeRatio(dsrTestReturns(120, 0.0004), dsrTestTrialSharpes(50))
		long := CalculateDeflatedSharpeRatio(dsrTestReturns(504, 0.0004), dsrTestTrialSharpes(50))
		require.True(t, short.Defined, short.Reason)
		require.True(t, long.Defined, long.Reason)
		assert.Greater(t, long.Value, short.Value)
	})
}

// TestDeflatedSharpe_Undefined 逐条钉住「未评估」的前提，且不允许填 0/NaN。
func TestDeflatedSharpe_Undefined(t *testing.T) {
	trials := dsrTestTrialSharpes(50)

	cases := []struct {
		name    string
		returns []float64
		trials  []float64
		want    string
	}{
		{
			name:    "样本不足",
			returns: dsrTestReturns(MinDeflatedSharpeObservations-1, 0.0004),
			trials:  trials,
			want:    "样本不足",
		},
		{
			name:    "试验数不足",
			returns: dsrTestReturns(252, 0.0004),
			trials:  []float64{0.05},
			want:    "试验数不足",
		},
		{
			name:    "日收益含 NaN",
			returns: append(dsrTestReturns(252, 0.0004), math.NaN()),
			trials:  trials,
			want:    "非有限值",
		},
		{
			name:    "试验 Sharpe 含 Inf",
			returns: dsrTestReturns(252, 0.0004),
			trials:  append(dsrTestTrialSharpes(10), math.Inf(1)),
			want:    "非有限值",
		},
		{
			name:    "零波动样本",
			returns: make([]float64, 252),
			trials:  trials,
			want:    "离散度",
		},
		{
			name:    "试验间方差为 0",
			returns: dsrTestReturns(252, 0.0004),
			trials:  []float64{0.03, 0.03, 0.03},
			want:    "方差为 0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CalculateDeflatedSharpeRatio(tc.returns, tc.trials)
			assert.False(t, got.Defined)
			assert.Contains(t, got.Reason, tc.want)
			assert.Zero(t, got.Value, "未评估时不得给出数值（尤其是 0 冒充结果）")

			undefined, reason := got.UndefinedMetric()
			assert.True(t, undefined)
			assert.Equal(t, got.Reason, reason)

			raw, err := json.Marshal(got)
			require.NoError(t, err)
			assert.Equal(t, "null", string(raw), "未评估必须序列化成 null，不能是 0 或 NaN")
			assert.NotContains(t, string(raw), "NaN")
		})
	}
}

// TestDeflatedSharpe_MarshalDefined 钉住可评估时的 JSON 形状。
func TestDeflatedSharpe_MarshalDefined(t *testing.T) {
	got := CalculateDeflatedSharpeRatio(dsrTestReturns(252, 0.0004), dsrTestTrialSharpes(50))
	require.True(t, got.Defined, got.Reason)

	raw, err := json.Marshal(got)
	require.NoError(t, err)

	var decoded map[string]float64
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Contains(t, decoded, "observations")
	assert.Contains(t, decoded, "trials")
	assert.Contains(t, decoded, "sharpe")
	assert.Contains(t, decoded, "expected_max_sharpe")
	assert.Contains(t, decoded, "z_score")
	assert.Contains(t, decoded, "value")
}
