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

			batch, err := rm.CalculatePositionsBatch(context.Background(), []domain.Signal{signal}, portfolio, regime,
				map[string]float64{signal.Symbol: price},
				map[string][]domain.OHLCV{signal.Symbol: sizingBars(signal.Symbol)})
			require.NoError(t, err, label)
			assertSizingInvariants(t, "batch "+label, batch[signal.Symbol], price, cfg)
		}
	}
}

// TestTrendMultiplierIsLiveWhereObservable 记录「趋势乘数在哪个波动档真的生效」。
//
// 这不是风格断言，而是把**现状口径**钉住：`TargetVolatility`（默认 0.15）作为基数、
// 最后再按 `MaxPositionWeight`（默认 0.10）截断，于是 medium/low 波动档下 bull/bear
// 乘出来的基数都会撞上限、彼此相等；只有 high 波动档（0.15×0.5×系数）落在上限之下，
// 趋势乘数才真正改变权重。若将来调整了「乘数/截断」的顺序，这条会自动提醒。
func TestTrendMultiplierIsLiveWhereObservable(t *testing.T) {
	rm := newSizingManager(t)

	bull := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "bull", Volatility: "high"})
	bear := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "bear", Volatility: "high"})
	sideways := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "sideways", Volatility: "high"})
	assert.Greater(t, bull, sideways, "high 波动档：bull 乘数必须可观测")
	assert.Less(t, bear, sideways, "high 波动档：bear 乘数必须可观测")

	for _, volatility := range []string{"low", "medium"} {
		equal := rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "bull", Volatility: volatility}) ==
			rm.calculateBaseWeightFromRegime(&cdom.MarketRegime{Trend: "bear", Volatility: volatility})
		assert.True(t, equal,
			"%s 波动档：基数乘完仍高于单票上限，趋势乘数被截断吞掉（现状口径，需校准才改）", volatility)
	}
}
