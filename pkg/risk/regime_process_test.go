package risk

// V-06.P3 / V-06.P5 的消费点与失败口径用例（E-V06-3）。
//
//   - `TestProcessConsumption` 钉住「OU 估计真的被用来改写趋势判定」：均值回归
//     序列在趋势视界内回归时，趋势必须被降成 sideways；估计不可用或半衰期长于
//     视界时**不得**改写（也就不得塞默认参数去过滤）。
//   - `TestEstimateUnavailable` 钉住「估不出来就明说」：状态为 unavailable、
//     原因非空、参数保持零值，且同一实例上一次的成功估计不会被沿用。
//
// 数据全部是确定性构造（固定种子的 OU 路径 + 固定斜坡），不依赖网络与库。

import (
	"context"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
)

// ouPriceBars 生成一条 OU 对数价路径（价格 = exp(x)），可附加末段线性漂移。
//
//   - theta 是均值回归速度（每交易日），半衰期 = ln2/theta；
//   - rampPerDay 叠在最后 rampDays 天上，用来制造「价格明显偏离均值」的情形。
func ouPriceBars(symbol string, days int, meanLog, theta, sigma float64, seed int64, rampDays int, rampPerDay float64) []domain.OHLCV {
	rng := rand.New(rand.NewSource(seed))
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)

	x := meanLog
	bars := make([]domain.OHLCV, 0, days)
	for i := 0; i < days; i++ {
		x += theta*(meanLog-x) + sigma*rng.NormFloat64()
		level := x
		if rampDays > 0 && i >= days-rampDays {
			level += rampPerDay * float64(i-(days-rampDays)+1)
		}
		price := math.Exp(level)
		bars = append(bars, domain.OHLCV{
			Symbol: symbol,
			Date:   start.AddDate(0, 0, i),
			Open:   price,
			High:   price,
			Low:    price,
			Close:  price,
			Volume: 1_000_000,
		})
	}
	return bars
}

// flatBars 生成一条恒定价格序列：没有离散度 ⇒ kit 的 AR(1) 系数不可定义，
// `FitOU` 必须返回 ErrNotIdentified（这正是「估不出来」的原型）。
func flatBars(symbol string, days int, price float64) []domain.OHLCV {
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	out := make([]domain.OHLCV, 0, days)
	for i := 0; i < days; i++ {
		out = append(out, domain.OHLCV{
			Symbol: symbol,
			Date:   start.AddDate(0, 0, i),
			Open:   price, High: price, Low: price, Close: price, Volume: 1_000_000,
		})
	}
	return out
}

func newProcessDetector() *RegimeDetector {
	return NewRegimeDetector(RegimeConfig{FastMAPeriod: 50, SlowMAPeriod: 200, VolLookback: 252}, zerolog.Nop())
}

// TestProcessConsumption：OU 估计进入趋势判定（V-06.P3 的消费点）。
func TestProcessConsumption(t *testing.T) {
	rd := newProcessDetector()

	// 第 1 层：过滤语义（纯函数）。逐情形钉住「只降不升」。
	short := MeanReversionEstimate{Status: RegimeEstimateOK, HalfLifeDays: 11.6, MeanReversion: 0.06}
	long := MeanReversionEstimate{Status: RegimeEstimateOK, HalfLifeDays: 346, MeanReversion: 0.002}
	unavailable := MeanReversionEstimate{Status: RegimeEstimateUnavailable, Reasons: []string{"参数不可识别"}}

	cases := []struct {
		name      string
		trend     string
		estimate  MeanReversionEstimate
		wantTrend string
		wantFired bool
	}{
		{"bear + 短半衰期 ⇒ 降为 sideways", "bear", short, "sideways", true},
		{"bull + 短半衰期 ⇒ 降为 sideways", "bull", short, "sideways", true},
		{"bear + 长半衰期 ⇒ 保留", "bear", long, "bear", false},
		{"bear + 不可用 ⇒ 保留（不按默认参数过滤）", "bear", unavailable, "bear", false},
		{"本来就 sideways ⇒ 不动也不标记", "sideways", short, "sideways", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotTrend, fired := rd.applyMeanReversionFilter(tc.trend, tc.estimate)
			assert.Equal(t, tc.wantTrend, gotTrend)
			assert.Equal(t, tc.wantFired, fired)
		})
	}

	// 第 2 层：端到端接线 —— 可用估计必须从 `AssessRegime` 流到判定结果上。
	//
	// 夹具是纯 OU 路径（θ=0.06 ⇒ 半衰期约 11.6 个交易日，252 个交易日窗口）。
	// 这里**不**断言规则判定的趋势字符串：`detectTrend` 今天对任何单边行情都返回
	// sideways（见下方注释），夹具无法稳定造出非 sideways 的规则判定。过滤语义由
	// 第 1 层逐情形覆盖，这一层只验证「估计 → 结果」的接线段没有断。
	bars := ouPriceBars("600000.SH", 252, math.Log(100), 0.06, 0.012, 42, 0, 0)
	assessment, err := rd.AssessRegime(context.Background(), bars)
	require.NoError(t, err)

	est := assessment.MeanReversion
	require.True(t, est.Available(), "构造出来的 OU 路径必须能估出可用参数，原因：%v", est.Reasons)
	assert.Equal(t, 1, est.SymbolsEvaluated)
	assert.Equal(t, 1, est.SymbolsUsable)
	assert.Positive(t, est.MeanReversion, "θ 必须为正（均值回归）")
	assert.LessOrEqual(t, est.HalfLifeDays, 100.0, "半衰期必须短于趋势视界（慢均线 200）的一半")
	assert.Equal(t, 252, est.Window, "估计窗口径必须写进结果（V-06.P4 的参数快照靠它）")

	// 规则判定今天是 sideways ⇒ 过滤不触发也不标记（不是「只要估出来就标记」）。
	assert.Equal(t, "sideways", assessment.Regime.Trend)
	assert.False(t, est.Filtered)
}

// TestEstimateUnavailable：估不出来时必须显式不可用，且不沿用上一次的结果。
func TestEstimateUnavailable(t *testing.T) {
	rd := newProcessDetector()
	ctx := context.Background()

	t.Run("无离散度的序列", func(t *testing.T) {
		bars := flatBars("600000.SH", 300, 100)
		assessment, err := rd.AssessRegime(ctx, bars)
		require.NoError(t, err, "估计不可用不是错误：规则判定仍然要给")

		est := assessment.MeanReversion
		assert.Equal(t, RegimeEstimateUnavailable, est.Status)
		assert.False(t, est.Available())
		require.NotEmpty(t, est.Reasons, "不可用必须带原因，不能只留一个空状态")
		assert.Equal(t, 1, est.SymbolsEvaluated)
		assert.Zero(t, est.SymbolsUsable)
		assert.Zero(t, est.MeanReversion, "不可用时不得塞默认 θ")
		assert.Zero(t, est.HalfLifeDays, "不可用时不得塞默认半衰期")
		assert.False(t, est.Filtered, "估计不可用不得参与趋势过滤")
		assert.Equal(t, rd.detectTrend(bars), assessment.Regime.Trend,
			"估计不可用时趋势必须保持规则判定（不按默认参数过滤）")
	})

	t.Run("估计窗短于 kit 最小样本", func(t *testing.T) {
		short := NewRegimeDetector(RegimeConfig{FastMAPeriod: 20, SlowMAPeriod: 50, VolLookback: 20}, zerolog.Nop())
		bars := ouPriceBars("600000.SH", 60, math.Log(100), 0.06, 0.012, 11, 0, 0)
		assessment, err := short.AssessRegime(ctx, bars)
		require.NoError(t, err)

		est := assessment.MeanReversion
		assert.Equal(t, RegimeEstimateUnavailable, est.Status)
		assert.Equal(t, 20, est.Window)
		require.NotEmpty(t, est.Reasons)
		assert.Contains(t, est.Reasons[0], "最小样本", "原因必须说清是窗口太短，而不是含糊的失败")
	})

	t.Run("不得沿用上一次的成功估计", func(t *testing.T) {
		good := ouPriceBars("600000.SH", 252, math.Log(100), 0.06, 0.012, 42, 0, 0)
		first, err := rd.AssessRegime(ctx, good)
		require.NoError(t, err)
		require.True(t, first.MeanReversion.Available(), "第一次必须是可用估计")

		second, err := rd.AssessRegime(ctx, flatBars("600000.SH", 300, 100))
		require.NoError(t, err)
		assert.Equal(t, RegimeEstimateUnavailable, second.MeanReversion.Status)
		assert.Zero(t, second.MeanReversion.MeanReversion,
			"第二次估不出来时必须回到零值，不能沿用第一次的 θ（V-06.P5）")
		assert.Zero(t, second.MeanReversion.HalfLifeDays,
			"第二次估不出来时必须回到零值，不能沿用第一次的半衰期")
	})

	t.Run("部分标的可用时取可用者的中位数", func(t *testing.T) {
		mixed := append(ouPriceBars("600000.SH", 252, math.Log(100), 0.06, 0.012, 42, 0, 0),
			flatBars("000001.SZ", 252, 50)...)
		assessment, err := rd.AssessRegime(ctx, mixed)
		require.NoError(t, err)

		est := assessment.MeanReversion
		assert.Equal(t, RegimeEstimateOK, est.Status)
		assert.Equal(t, 2, est.SymbolsEvaluated)
		assert.Equal(t, 1, est.SymbolsUsable)
		assert.Positive(t, est.MeanReversion)
	})
}
