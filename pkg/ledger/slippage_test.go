package ledger

// I-V17.P3（E-V17-2）判据：逐笔滑点分解的四项加残差，以及两条失败语义。
//
// 设计 §1 V-17 的失败语义：「数据不足标「不可判定」」。
// 用例把「arrival 缺失 → 整条不可判定」「benchmark/冲击缺失 → 分项与残差不可判定」
// 分别钉住，并用买卖两侧验算方向取号（卖单跌价才是成本）。

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSlippageDecomposition(t *testing.T) {
	t.Run("买入：total = timing + impact + residual，费用独立成项", func(t *testing.T) {
		dec, err := DecomposeSlippage(SlippageRequest{
			Side:             SideBuy,
			Quantity:         1000,
			Arrival:          mustPrice(t, 10.00),
			FillPrice:        10.05,
			Benchmark:        mustPrice(t, 10.02),
			ModeledImpactBps: mustPrice(t, 15),
			Fee:              31.15,
		})
		require.NoError(t, err)

		assert.InDelta(t, 50, dec.TotalBps, 1e-6)
		assert.InDelta(t, 20, dec.TimingBps, 1e-6)
		assert.InDelta(t, 15, dec.ImpactBps, 1e-6)
		assert.InDelta(t, 15, dec.ResidualBps, 1e-6)
		assert.InDelta(t, 30.9950248756, dec.FeeBps, 1e-6)
		assert.True(t, dec.TimingKnown && dec.ImpactKnown && dec.ResidualKnown)
		assert.Empty(t, dec.Undetermined)

		t.Logf("买入样例：arrival=%.2f fill=%.2f benchmark=%.2f | total=%.2fbps timing=%.2fbps impact=%.2fbps residual=%.2fbps fee=%.2fbps",
			dec.ArrivalPrice, 10.05, 10.02, dec.TotalBps, dec.TimingBps, dec.ImpactBps, dec.ResidualBps, dec.FeeBps)
	})

	t.Run("卖出：跌价才是成本（方向取号不能写反）", func(t *testing.T) {
		dec, err := DecomposeSlippage(SlippageRequest{
			Side:             SideSell,
			Quantity:         500,
			Arrival:          mustPrice(t, 10.00),
			FillPrice:        9.97,
			Benchmark:        mustPrice(t, 9.99),
			ModeledImpactBps: mustPrice(t, 15),
			Fee:              10,
		})
		require.NoError(t, err)

		assert.InDelta(t, 30, dec.TotalBps, 1e-6, "卖出价低于 arrival 30bps 是成本，应为正")
		assert.InDelta(t, 10, dec.TimingBps, 1e-6)
		assert.InDelta(t, 5, dec.ResidualBps, 1e-6)

		better, err := DecomposeSlippage(SlippageRequest{
			Side:             SideSell,
			Quantity:         500,
			Arrival:          mustPrice(t, 10.00),
			FillPrice:        10.02,
			Benchmark:        mustPrice(t, 10.00),
			ModeledImpactBps: mustPrice(t, 5),
			Fee:              10,
		})
		require.NoError(t, err)
		assert.InDelta(t, -20, better.TotalBps, 1e-6, "卖得更贵是负成本")
	})

	t.Run("arrival_price 未覆盖：整条分解不可判定，不返回一堆 0", func(t *testing.T) {
		_, err := DecomposeSlippage(SlippageRequest{
			Side:      SideBuy,
			Quantity:  1000,
			Arrival:   UncoveredPrice("决策时点无 bar"),
			FillPrice: 10.05,
			Benchmark: mustPrice(t, 10.02),
			Fee:       31.15,
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrArrivalUncovered)
	})

	t.Run("benchmark 未覆盖：total 与 fee 仍给，timing/残差标不可判定", func(t *testing.T) {
		dec, err := DecomposeSlippage(SlippageRequest{
			Side:             SideBuy,
			Quantity:         1000,
			Arrival:          mustPrice(t, 10.00),
			FillPrice:        10.05,
			Benchmark:        UncoveredPrice("无当日 VWAP"),
			ModeledImpactBps: mustPrice(t, 15),
			Fee:              31.15,
		})
		require.NoError(t, err)
		assert.False(t, dec.TimingKnown)
		assert.False(t, dec.ResidualKnown)
		assert.InDelta(t, 50, dec.TotalBps, 1e-6)
		assert.Greater(t, dec.FeeBps, 0.0)
		assert.Equal(t, []string{"timing", "residual"}, dec.Undetermined)
		assert.True(t, strings.Contains(dec.UndeterminedReason(), "timing"))
	})

	t.Run("模型冲击未覆盖：残差不可判定，而不是当 0 算", func(t *testing.T) {
		dec, err := DecomposeSlippage(SlippageRequest{
			Side:             SideBuy,
			Quantity:         1000,
			Arrival:          mustPrice(t, 10.00),
			FillPrice:        10.05,
			Benchmark:        mustPrice(t, 10.02),
			ModeledImpactBps: UncoveredPrice("冲击参数未校准"),
			Fee:              31.15,
		})
		require.NoError(t, err)
		assert.True(t, dec.TimingKnown)
		assert.False(t, dec.ImpactKnown)
		assert.False(t, dec.ResidualKnown)
		assert.Equal(t, []string{"impact", "residual"}, dec.Undetermined)
	})

	t.Run("输入非法：数量/成交价/费用越界一律拒绝", func(t *testing.T) {
		cases := []SlippageRequest{
			{Side: SideBuy, Quantity: 0, Arrival: mustPrice(t, 10), FillPrice: 10, Benchmark: mustPrice(t, 10)},
			{Side: SideBuy, Quantity: 100, Arrival: mustPrice(t, 10), FillPrice: 0, Benchmark: mustPrice(t, 10)},
			{Side: SideBuy, Quantity: 100, Arrival: mustPrice(t, 10), FillPrice: 10, Benchmark: mustPrice(t, 10), Fee: -1},
			{Side: "long", Quantity: 100, Arrival: mustPrice(t, 10), FillPrice: 10, Benchmark: mustPrice(t, 10)},
		}
		for i, req := range cases {
			_, err := DecomposeSlippage(req)
			assert.Error(t, err, "case %d 应被拒绝", i)
			assert.True(t, errors.Is(err, ErrEntryInvalid), "case %d 应是 ErrEntryInvalid，实际 %v", i, err)
		}
	})
}
