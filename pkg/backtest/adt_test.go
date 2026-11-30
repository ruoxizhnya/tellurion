package backtest

// E-V34-1（I-V34.P1）判据：ADT 口径 —— 20 日中位、as-of 过滤、停牌剔除、
// 新股不足即不可用，且「不可用」不返回可当容量用的零值。
//
// 这条为什么重要：容量口径决定「一笔大单能不能报出去」。把停牌日当 0 计入中位，
// 会把停牌股的容量压到 0 附近（无法与「真的没量」区分）；把未来 bar 算进窗口，
// 会让当日下单决策吃到收盘后才出现的成交量（前视偏差）；把新股「有几天算几天」，
// 会把上市首日的炒作量当成基准。四个子用例各自钉一条，任何一条被放宽都变红。

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
)

// adtDay 是测试用基准日：所有用例共用，避免各写各的日期漂移。
var adtDay = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

// adtBar 造一根日线，只填 ADT 关心的字段（量纲：股）。
func adtBar(symbol string, day time.Time, volume float64) domain.OHLCV {
	return domain.OHLCV{
		Symbol: symbol,
		Date:   day,
		Open:   10, High: 10.2, Low: 9.9, Close: 10.1,
		Volume: volume,
	}
}

// adtSeries 造 n 根连续交易日、量值为 volumes[i] 的日线（i = 0 是最早的一天）。
func adtSeries(symbol string, start time.Time, volumes []float64) []domain.OHLCV {
	out := make([]domain.OHLCV, 0, len(volumes))
	for i, v := range volumes {
		out = append(out, adtBar(symbol, start.AddDate(0, 0, i), v))
	}
	return out
}

// adtLinear 造 1..n 的等差量值，便于手算中位（偶数个时中位是中间两数均值）。
func adtLinear(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = float64(i + 1)
	}
	return out
}

func TestADT(t *testing.T) {
	t.Parallel()

	const symbol = "600000.SH"

	t.Run("20 日中位：偶数个观测取中间两个的均值", func(t *testing.T) {
		t.Parallel()

		// 样本 = 1..19 加一根 1e6 天量：中位 = (10+11)/2 = 10.5，均值 ≈ 5e4。
		// 这根天量就是用来区分「中位」与「均值」的 —— 换成均值本条立刻红。
		series := adtSeries(symbol, adtDay, adtLinear(ADTWindow))
		series[ADTWindow-1].Volume = 1_000_000

		got, err := ComputeADT(series, adtDay.AddDate(0, 0, ADTWindow-1))
		require.NoError(t, err)
		assert.Equal(t, symbol, got.Symbol)
		assert.Equal(t, ADTWindow, got.Window)
		assert.Equal(t, ADTWindow, got.Observations)
		assert.Equal(t, 10.5, got.Volume,
			"窗口内样本 = 1..19 加一根 1e6，中位 = (10+11)/2 = 10.5；"+
				"若实现用均值，结果会被 1e6 拉到 ~5e4")
		assert.Equal(t, adtDay.AddDate(0, 0, ADTWindow-1), got.LastDate)
		assert.Equal(t, adtDay.AddDate(0, 0, ADTWindow-1), got.AsOf)
	})

	t.Run("as-of：asOf 之后的 bar 不进窗口，早于窗口的 bar 也不进", func(t *testing.T) {
		t.Parallel()

		// 90 根历史 + 1 根「未来」天量。窗口应只取截至 asOf 的最后 20 根。
		volumes := make([]float64, 0, 91)
		for i := 0; i < 90; i++ {
			volumes = append(volumes, float64(1000+i))
		}
		series := adtSeries(symbol, adtDay, volumes)
		asOf := adtDay.AddDate(0, 0, 89)

		baseline, err := ComputeADT(series, asOf)
		require.NoError(t, err)

		withFuture := append(append([]domain.OHLCV{}, series...),
			adtBar(symbol, asOf.AddDate(0, 0, 1), 1e12))
		got, err := ComputeADT(withFuture, asOf)
		require.NoError(t, err)

		assert.Equal(t, math.Float64bits(baseline.Volume), math.Float64bits(got.Volume),
			"asOf 之后的天量 bar 必须物理不可见（否则就是前视偏差）")
		// 窗口 = 第 71..90 根（量 1070..1089），中位 = (1079+1080)/2 = 1079.5。
		assert.Equal(t, 1079.5, got.Volume)
		assert.Equal(t, asOf, got.LastDate)
	})

	t.Run("停牌剔除：零量 bar 不进样本，也不补 0", func(t *testing.T) {
		t.Parallel()

		// 20 根里 4 根零量（停牌），其余 16 根 = 100,200,...,1600。
		volumes := make([]float64, 0, ADTWindow)
		for i := 1; i <= 16; i++ {
			volumes = append(volumes, float64(i*100))
		}
		for i := 0; i < 4; i++ {
			volumes = append(volumes, 0)
		}
		series := adtSeries(symbol, adtDay, volumes)
		asOf := adtDay.AddDate(0, 0, ADTWindow-1)

		got, err := ComputeADT(series, asOf)
		require.NoError(t, err)
		assert.Equal(t, ADTWindow, got.Window)
		assert.Equal(t, 16, got.Observations)
		assert.Equal(t, 850.0, got.Volume,
			"16 个有效观测的中位 = (800+900)/2 = 850；"+
				"若把 4 根停牌当 0 计入（20 个样本），中位会掉到 650 —— 停牌越多容量越低，方向对量级错")
	})

	t.Run("停牌过半：有效观测不足半个窗口 ⇒ 不可用", func(t *testing.T) {
		t.Parallel()

		// 20 根里 11 根零量 ⇒ 有效观测 9 < ADTMinObservations(10)。
		volumes := []float64{100, 200, 300, 400, 500, 600, 700, 800, 900}
		for len(volumes) < ADTWindow {
			volumes = append(volumes, 0)
		}
		series := adtSeries(symbol, adtDay, volumes)

		got, err := ComputeADT(series, adtDay.AddDate(0, 0, ADTWindow-1))
		require.Error(t, err)
		require.ErrorIs(t, err, ErrADTTooFewObservations)
		assert.Zero(t, got.Volume, "失败时不得返回可当容量用的数值")
		assert.Zero(t, got.Observations)
	})

	t.Run("新股不足 20 个交易日 ⇒ 不可用", func(t *testing.T) {
		t.Parallel()

		series := adtSeries(symbol, adtDay, adtLinear(ADTWindow-1))
		got, err := ComputeADT(series, adtDay.AddDate(0, 0, ADTWindow-2))
		require.Error(t, err)
		require.ErrorIs(t, err, ErrADTShortHistory)
		assert.Zero(t, got.Volume, "新股不得「有几天算几天」：失败即没有容量")
	})

	t.Run("无历史 ⇒ 不可用", func(t *testing.T) {
		t.Parallel()

		got, err := ComputeADT(nil, adtDay)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrADTNoHistory)
		assert.Zero(t, got.Volume)

		// 全序列都晚于 asOf（尚未上市）与「无历史」同判。
		future := adtSeries(symbol, adtDay.AddDate(0, 0, 5), adtLinear(ADTWindow))
		_, err = ComputeADT(future, adtDay)
		require.ErrorIs(t, err, ErrADTNoHistory)
	})

	t.Run("asOf 零值 ⇒ 显式失败，不默认取最新", func(t *testing.T) {
		t.Parallel()

		series := adtSeries(symbol, adtDay, adtLinear(ADTWindow))
		_, err := ComputeADT(series, time.Time{})
		require.ErrorIs(t, err, ErrADTAsOfMissing,
			"零值 asOf 会被读成 0001-01-01；默认取最新会让「同一天重跑一致」失去锚点")
	})

	t.Run("确定性：同一输入两次调用逐位一致", func(t *testing.T) {
		t.Parallel()

		series := adtSeries(symbol, adtDay, adtLinear(ADTWindow))
		asOf := adtDay.AddDate(0, 0, ADTWindow-1)
		first, err := ComputeADT(series, asOf)
		require.NoError(t, err)
		second, err := ComputeADT(series, asOf)
		require.NoError(t, err)

		assert.Equal(t, math.Float64bits(first.Volume), math.Float64bits(second.Volume))
		assert.Equal(t, first, second)
	})

	t.Run("输入顺序无关：乱序序列得到同一结果", func(t *testing.T) {
		t.Parallel()

		ordered := adtSeries(symbol, adtDay, adtLinear(ADTWindow))
		shuffled := make([]domain.OHLCV, len(ordered))
		for i := range ordered {
			shuffled[len(ordered)-1-i] = ordered[i]
		}
		asOf := adtDay.AddDate(0, 0, ADTWindow-1)

		want, err := ComputeADT(ordered, asOf)
		require.NoError(t, err)
		got, err := ComputeADT(shuffled, asOf)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})
}
