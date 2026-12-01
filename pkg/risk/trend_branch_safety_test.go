package risk

// DD-10 的下游安全判据：`bull` / `bear` 分支第一次真正可达之后，**不会做错事**。
//
// 这条链路此前所有实现都只在 `sideways` 下跑过（Trend 恒为 sideways），所以
// 「分支里的数乘出来合不合法」从来没有被验证过。这里逐 trend × 逐 volatility
// 断言的是**不变量**，不是「看起来合理」：
//   - 权重落在 [MinPositionWeight, MaxPositionWeight]，且有限（无 NaN/Inf）；
//   - 止损价 < 当前价、止盈价 > 当前价（多头语义，方向不许翻）；
//   - 数量非负且是交易单位（`NormalizeOrderQuantity` 的产出不会被趋势分支改坏）；
//   - 批量路径与单笔路径给出同样的合法区间（两条路径各有一套 clamp）。

import (
	"context"
	"math"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
)

func newSizingManager(t *testing.T) *RiskManager {
	t.Helper()
	rm, err := NewRiskManager(DefaultRiskManagerConfig(), zerolog.Nop())
	require.NoError(t, err)
	return rm
}

// sizingBars 生成 60 根带波幅的日线，供 ATR（默认 14）使用。
func sizingBars(symbol string) []domain.OHLCV {
	bars := make([]domain.OHLCV, 60)
	for i := range bars {
		close := 10.0 + float64(i%7)*0.1
		bars[i] = domain.OHLCV{
			Symbol: symbol,
			Open:   close, High: close * 1.02, Low: close * 0.98, Close: close, Volume: 1_000_000,
		}
	}
	return bars
}

func assertSizingInvariants(t *testing.T, label string, ps domain.PositionSize, price float64, cfg RiskManagerConfig) {
	t.Helper()
	require.False(t, math.IsNaN(ps.Weight) || math.IsInf(ps.Weight, 0), "%s: 权重必须有限", label)
	assert.GreaterOrEqual(t, ps.Weight, cfg.MinPositionWeight, "%s: 权重不得低于最小仓位", label)
	assert.LessOrEqual(t, ps.Weight, cfg.MaxPositionWeight, "%s: 权重不得突破单票上限", label)
	assert.False(t, math.IsNaN(ps.Size) || math.IsInf(ps.Size, 0), "%s: 数量必须有限", label)
	assert.GreaterOrEqual(t, ps.Size, 0.0, "%s: 数量不得为负", label)
	assert.Less(t, ps.StopLoss, price, "%s: 多头止损价必须在当前价之下（trend 分支不得把方向翻掉）", label)
	assert.Greater(t, ps.TakeProfit, price, "%s: 多头止盈价必须在当前价之上", label)
	// cap_binding 只标记「基数被单票上限截断」：此时最终权重未必等于上限
	// （信号强度在上限之后还会缩一次），但绝不能突破上限。
	if ps.CapBinding {
		assert.LessOrEqual(t, ps.Weight, cfg.MaxPositionWeight,
			"%s: cap_binding=true 时权重不得突破单票上限", label)
	}
}

func TestReachableTrendBranchesProduceValidSizing(t *testing.T) {
	rm := newSizingManager(t)
	cfg := rm.config
	portfolio := &domain.Portfolio{TotalValue: 1_000_000, Cash: 1_000_000}
	signal := domain.Signal{Symbol: "600000.SH", Strength: 0.8, CompositeScore: 0.6}
	const price = 10.0

	for _, trend := range []string{"bull", "bear", "sideways"} {
		for _, volatility := range []string{"low", "medium", "high"} {
			regime := &cdom.MarketRegime{Trend: trend, Volatility: volatility}
			label := trend + "/" + volatility

			single, err := rm.CalculatePosition(context.Background(), signal, portfolio, regime, price, sizingBars(signal.Symbol))
			require.NoError(t, err, label)
			assertSizingInvariants(t, "single "+label, single, price, cfg)
			// cap_binding 的格子归属：只有「乘数会把基数推过上限」的格子才为真
			// —— bull/sideways 在 low/medium 档撞上限；bear 在上限之后减仓，
			// 永远不截断；high 档基数低于上限。
			wantCap := (volatility == "low" || volatility == "medium") && trend != "bear"
			assert.Equal(t, wantCap, single.CapBinding, "single %s: cap_binding 格子归属", label)
			if trend == "bear" {
				// 减仓不能被单票上限吞掉：bear 的权重必须严格低于上限，
				// 且不得被标成「被截断」（那会让记账自相矛盾）。
				assert.Less(t, single.Weight, cfg.MaxPositionWeight,
					"single %s: bear 减仓必须可观测（权重不得等于单票上限）", label)
				assert.False(t, single.CapBinding, "single %s: bear 减仓后不应标 cap_binding", label)
			}

			batch, err := rm.CalculatePositionsBatch(context.Background(), []domain.Signal{signal}, portfolio, regime,
				map[string]float64{signal.Symbol: price},
				map[string][]domain.OHLCV{signal.Symbol: sizingBars(signal.Symbol)})
			require.NoError(t, err, label)
			assertSizingInvariants(t, "batch "+label, batch[signal.Symbol], price, cfg)
			assert.Equal(t, wantCap, batch[signal.Symbol].CapBinding, "batch %s: cap_binding 格子归属", label)
		}
	}
}

// TestTrendMultiplierIsLiveWhereObservable 钉住「趋势乘数在哪些格子里可观测、
// 哪些被单票上限截断」，并证明截断**被记账**（不许静默消失）。
//
// 口径（裁决 CORE-RISK-TREND-MULTIPLIER-CAP-ORDER）：
//   - bull 乘数在上限**之前**施加，medium/low 档基数撞上限 ⇒ 乘数在结果里消失，
//     必须返回 capBinding=true 由监控/报告带出；
//   - bear 乘数在上限**之后**施加，最终权重必然低于上限 ⇒ 减仓在任何波动档都
//     可观测，且此时不得再标 cap_binding（否则读面分不清「被吃掉」与「减仓生效」）。
func TestTrendMultiplierIsLiveWhereObservable(t *testing.T) {
	rm := newSizingManager(t)
	cfg := rm.config

	bullHigh, capBullHigh := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "bull", Volatility: "high"})
	bearHigh, capBearHigh := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "bear", Volatility: "high"})
	sidewaysHigh, capSidewaysHigh := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "sideways", Volatility: "high"})
	assert.Greater(t, bullHigh, sidewaysHigh, "high 波动档：bull 乘数必须可观测")
	assert.Less(t, bearHigh, sidewaysHigh, "high 波动档：bear 乘数必须可观测")
	assert.False(t, capBullHigh || capBearHigh || capSidewaysHigh,
		"high 波动档基数低于上限，任何趋势都不该标 cap_binding")

	for _, volatility := range []string{"low", "medium"} {
		bull, capBull := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "bull", Volatility: volatility})
		bear, capBear := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "bear", Volatility: volatility})
		sideways, capSideways := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "sideways", Volatility: volatility})

		assert.InDelta(t, cfg.MaxPositionWeight, bull, 1e-12,
			"%s 波动档：bull 乘出来的基数高于上限，结果必然落在上限", volatility)
		assert.True(t, capBull,
			"%s 波动档：bull 被单票上限截断必须记 cap_binding，不许静默消失", volatility)
		assert.True(t, capSideways,
			"%s 波动档：基数本身已撞上限，同样要记账", volatility)

		assert.Less(t, bear, sideways,
			"%s 波动档：bear 减仓不得被单票上限抵消（必须低于 sideways）", volatility)
		assert.InDelta(t, sideways*bearTrendWeightFactor, bear, 1e-12,
			"%s 波动档：bear 乘数必须在上限之后施加", volatility)
		assert.False(t, capBear,
			"%s 波动档：bear 减仓后最终权重离开上限，不得标 cap_binding", volatility)
	}
}
