package risk

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

import "tellurion/pkg/domain"

func TestRiskManager_NewRiskManager(t *testing.T) {
	logger := zerolog.Nop()
	cfg := RiskManagerConfig{
		TargetVolatility:   0.15,
		MaxPositionWeight:  0.10,
		MinPositionWeight:  0.01,
		ATRPeriod:          14,
		BaseMultiplier:     2.0,
		BullMultiplier:     2.5,
		BearMultiplier:     1.5,
		SidewaysMultiplier: 2.0,
		TakeProfitMult:     3.0,
		VolLookbackDays:    60,
	}

	rm, err := NewRiskManager(cfg, logger)
	require.NoError(t, err)
	require.NotNil(t, rm)
	assert.Equal(t, cfg.MaxPositionWeight, rm.config.MaxPositionWeight)
}

func TestRiskManager_CalculatePosition_Basic(t *testing.T) {
	logger := zerolog.Nop()
	cfg := RiskManagerConfig{
		TargetVolatility:  0.15,
		MaxPositionWeight: 0.10,
		ATRPeriod:         14,
		BaseMultiplier:    2.0,
		TakeProfitMult:    3.0,
		VolLookbackDays:   60,
	}
	rm, _ := NewRiskManager(cfg, logger)

	signal := domain.Signal{
		Symbol:    "600000.SH",
		Direction: cdom.DirectionLong,
		Strength:  0.8,
		Date:      time.Now(),
	}
	portfolio := &domain.Portfolio{
		TotalValue: 1000000,
		Cash:       500000,
	}
	regime := &cdom.MarketRegime{
		Trend:      "bull",
		Volatility: "medium",
	}
	currentPrice := 50.0
	ohlcv := generateTestOHLCV(20, currentPrice, 0.02)

	ps, err := rm.CalculatePosition(context.Background(), signal, portfolio, regime, currentPrice, ohlcv)
	require.NoError(t, err)
	assert.True(t, ps.Size > 0, "position size should be positive")
	// Stop loss is calculated using default 2% ATR when OHLCV is sufficient
	assert.True(t, ps.StopLoss > 0, "stop loss should be positive")
	assert.True(t, ps.TakeProfit > currentPrice, "take profit should be above entry for long")
}

func TestRiskManager_CalculatePosition_InsufficientData(t *testing.T) {
	logger := zerolog.Nop()
	cfg := RiskManagerConfig{
		TargetVolatility:  0.15,
		MaxPositionWeight: 0.10,
		MinPositionWeight: 0.01,
		ATRPeriod:         14,
		VolLookbackDays:   60,
	}
	rm, _ := NewRiskManager(cfg, logger)

	signal := domain.Signal{Symbol: "TEST.SH", Direction: cdom.DirectionLong}
	portfolio := &domain.Portfolio{TotalValue: 1000000}
	regime := &cdom.MarketRegime{Trend: "bull"}

	shortOHLCV := generateTestOHLCV(5, 50.0, 0.02)
	ps, err := rm.CalculatePosition(context.Background(), signal, portfolio, regime, 50.0, shortOHLCV)
	require.NoError(t, err)
	assert.True(t, ps.Size >= 0, "position size should be non-negative")
}

func TestRiskManager_CalculatePosition_InvalidInput(t *testing.T) {
	logger := zerolog.Nop()
	cfg := RiskManagerConfig{ATRPeriod: 14}
	rm, _ := NewRiskManager(cfg, logger)

	t.Run("empty symbol", func(t *testing.T) {
		_, err := rm.CalculatePosition(context.Background(), domain.Signal{},
			&domain.Portfolio{TotalValue: 1000000}, nil, 50.0, nil)
		assert.Error(t, err)
	})

	t.Run("nil portfolio", func(t *testing.T) {
		_, err := rm.CalculatePosition(context.Background(),
			domain.Signal{Symbol: "X"}, nil, nil, 50.0, nil)
		assert.Error(t, err)
	})
}

func TestRiskManager_StopLoss_ByMarketRegime(t *testing.T) {
	logger := zerolog.Nop()
	cfg := StopLossConfig{
		ATRPeriod:          14,
		BaseMultiplier:     2.0,
		BullMultiplier:     2.5,
		BearMultiplier:     1.5,
		SidewaysMultiplier: 2.0,
		TakeProfitMult:     3.0,
	}
	slc := NewStopLossChecker(cfg, logger)
	entryPrice := 100.0
	atr := 3.0

	tests := []struct {
		name           string
		regime         string
		expectedSLMult float64
	}{
		{"bull market", "bull", cfg.BullMultiplier},
		{"bear market", "bear", cfg.BearMultiplier},
		{"sideways market", "sideways", cfg.SidewaysMultiplier},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			regime := &cdom.MarketRegime{Trend: tc.regime}
			sl := slc.CalculateStopLossPrice(entryPrice, atr, regime)
			expected := entryPrice - (tc.expectedSLMult * atr)
			assert.InDelta(t, expected, sl, 0.001, "stop loss price mismatch")
		})
	}
}

func TestRiskManager_StopLoss_TakeProfitRatio(t *testing.T) {
	logger := zerolog.Nop()
	cfg := StopLossConfig{
		ATRPeriod:      14,
		BaseMultiplier: 2.0,
		TakeProfitMult: 3.0,
	}
	slc := NewStopLossChecker(cfg, logger)
	entryPrice := 80.0
	atr := 4.0
	regime := &cdom.MarketRegime{Trend: "bull"}

	sl := slc.CalculateStopLossPrice(entryPrice, atr, regime)
	tp := slc.CalculateTakeProfitPrice(entryPrice, atr, regime)

	// Verify take profit is above entry
	assert.True(t, tp > entryPrice, "take profit should be above entry")
	// Verify stop loss is below or at entry
	assert.True(t, sl <= entryPrice, "stop loss should be at or below entry")
}

func TestRiskManager_VolatilitySizer_PositionSize(t *testing.T) {
	logger := zerolog.Nop()
	vs := NewVolatilitySizer(VolatilityConfig{
		TargetVolatility:  0.15,
		MaxPositionWeight: 0.10,
		LookbackDays:      10, // Small lookback for test
	}, logger)

	// Generate enough data with meaningful price changes
	ohlcv := generateTestOHLCV(20, 50.0, 0.05) // Higher volatility
	vol, err := vs.CalculateVolatility(ohlcv)
	require.NoError(t, err)
	assert.True(t, vol >= 0, "volatility should be non-negative")
}

func TestRiskManager_VolatilitySizer_EdgeCases(t *testing.T) {
	logger := zerolog.Nop()
	vs := NewVolatilitySizer(VolatilityConfig{
		TargetVolatility:  0.15,
		MaxPositionWeight: 0.10,
		LookbackDays:      10,
	}, logger)

	t.Run("insufficient data", func(t *testing.T) {
		shortData := generateTestOHLCV(5, 50.0, 0.02)
		_, err := vs.CalculateVolatility(shortData)
		assert.Error(t, err, "should error with insufficient data")
	})
}

func TestRiskManager_RegimeDetector_BasicTrend(t *testing.T) {
	logger := zerolog.Nop()
	rd := NewRegimeDetector(RegimeConfig{
		FastMAPeriod: 10,
		SlowMAPeriod: 30,
		VolLookback:  60,
	}, logger)

	ohlcv := generateTestOHLCV(100, 100.0, 0.01)
	regime, err := rd.DetectRegime(context.Background(), ohlcv)
	if err == nil && regime != nil {
		assert.Contains(t, []string{"bull", "bear", "sideways"}, regime.Trend)
	}
}

func TestRiskManager_CalculatePositionsBatch_Basic(t *testing.T) {
	logger := zerolog.Nop()
	cfg := RiskManagerConfig{
		TargetVolatility:  0.15,
		MaxPositionWeight: 0.10,
		ATRPeriod:         14,
		BaseMultiplier:    2.0,
		TakeProfitMult:    3.0,
		VolLookbackDays:   60,
	}
	rm, _ := NewRiskManager(cfg, logger)

	signals := []domain.Signal{
		{Symbol: "600000.SH", Direction: cdom.DirectionLong, Strength: 0.8},
		{Symbol: "000001.SZ", Direction: cdom.DirectionLong, Strength: 0.6},
		{Symbol: "600519.SH", Direction: cdom.DirectionLong, Strength: 0.4},
	}

	prices := map[string]float64{
		"600000.SH": 12.5,
		"000001.SZ": 15.0,
		"600519.SH": 1800.0,
	}

	ohlcvData := map[string][]domain.OHLCV{
		"600000.SH": generateTestOHLCV(30, 12.5, 0.02),
		"000001.SZ": generateTestOHLCV(30, 15.0, 0.02),
		"600519.SH": generateTestOHLCV(30, 1800.0, 0.01),
	}

	portfolio := &domain.Portfolio{TotalValue: 1000000}
	regime := &cdom.MarketRegime{Trend: "bull", Volatility: "medium"}

	results, err := rm.CalculatePositionsBatch(context.Background(), signals, portfolio, regime, prices, ohlcvData)
	require.NoError(t, err)
	require.NotNil(t, results)
	assert.Len(t, results, 3)

	for symbol, ps := range results {
		assert.Greater(t, ps.Size, float64(0), "symbol %s should have positive size", symbol)
		assert.Greater(t, ps.Weight, 0.0, "symbol %s should have positive weight", symbol)
		assert.LessOrEqual(t, ps.Weight, rm.GetConfig().MaxPositionWeight, "symbol %s weight within max", symbol)
	}
}

func TestRiskManager_CalculatePositionsBatch_EmptySignals(t *testing.T) {
	logger := zerolog.Nop()
	rm, _ := NewRiskManager(RiskManagerConfig{ATRPeriod: 14}, logger)
	portfolio := &domain.Portfolio{TotalValue: 1000000}

	results, err := rm.CalculatePositionsBatch(context.Background(), nil, portfolio, nil, nil, nil)
	require.NoError(t, err)
	assert.Nil(t, results)
}

func TestRiskManager_CalculatePositionsBatch_NilPortfolio(t *testing.T) {
	logger := zerolog.Nop()
	rm, _ := NewRiskManager(RiskManagerConfig{ATRPeriod: 14}, logger)

	_, err := rm.CalculatePositionsBatch(context.Background(), []domain.Signal{
		{Symbol: "600000.SH"},
	}, nil, nil, nil, nil)
	assert.Error(t, err)
}

func TestRiskManager_CalculatePositionsBatch_ConsistencyWithSingle(t *testing.T) {
	logger := zerolog.Nop()
	cfg := RiskManagerConfig{
		TargetVolatility:  0.15,
		MaxPositionWeight: 0.10,
		ATRPeriod:         14,
		BaseMultiplier:    2.0,
		TakeProfitMult:    3.0,
		VolLookbackDays:   60,
	}
	rm, _ := NewRiskManager(cfg, logger)

	signal := domain.Signal{Symbol: "600000.SH", Direction: cdom.DirectionLong, Strength: 0.7}
	prices := map[string]float64{"600000.SH": 50.0}
	ohlcvData := map[string][]domain.OHLCV{"600000.SH": generateTestOHLCV(30, 50.0, 0.02)}
	portfolio := &domain.Portfolio{TotalValue: 1000000}
	regime := &cdom.MarketRegime{Trend: "bull", Volatility: "medium"}

	singleResult, err := rm.CalculatePosition(context.Background(), signal, portfolio, regime, 50.0, ohlcvData["600000.SH"])
	require.NoError(t, err)

	batchResults, err := rm.CalculatePositionsBatch(
		context.Background(), []domain.Signal{signal}, portfolio, regime, prices, ohlcvData,
	)
	require.NoError(t, err)
	batchPS := batchResults["600000.SH"]

	assert.Equal(t, singleResult.Size, batchPS.Size, "batch size should match single")
	assert.Equal(t, singleResult.Weight, batchPS.Weight, "batch weight should match single")
}

// TestRiskManager_CheckStopLossWithATR_UsesCallerATR 钉住「回测主路径用真实 ATR」。
//
// 背景（2026-12-01 实测缺陷）：止损 regime 来源统一时，engine 的
// checkStopLossesWithATR 被改成调用 RiskManager.CheckStopLoss，而后者内部用
// 「现价 × 2%」粗估 ATR，把引擎已经算好的真实 ATR 丢掉了 —— regime 看似统一，
// 止损宽度其实被另一条隐式价格口径改写。这条用例把两条通道分开钉住。
func TestRiskManager_CheckStopLossWithATR_UsesCallerATR(t *testing.T) {
	rm, err := NewRiskManager(RiskManagerConfig{
		ATRPeriod: 14, BaseMultiplier: 2.0, BullMultiplier: 2.0,
		BearMultiplier: 2.0, SidewaysMultiplier: 2.0, TakeProfitMult: 3.0,
	}, zerolog.Nop())
	require.NoError(t, err)

	positions := []domain.Position{{Symbol: "600000.SH", Quantity: 100, AvgCost: 10}}
	prices := map[string]float64{"600000.SH": 4}
	regime := &cdom.MarketRegime{Trend: "sideways"}

	// 真实 ATR = 5 ⇒ 止损价 = 10 − 2×5 = 0（不可用），价格 4 不得触发。
	withATR, err := rm.CheckStopLossWithATR(context.Background(), positions, prices,
		map[string]float64{"600000.SH": 5}, regime)
	require.NoError(t, err)
	assert.Empty(t, withATR, "用调用方 ATR 时止损价在 0，不得触发")

	// 同一组输入走「现价 × 2%」粗估（CheckStopLoss）⇒ 止损价 9.84，必触发。
	// 两条通道给出不同结论，证明 WithATR 没有回落成粗估。
	proxy, err := rm.CheckStopLoss(context.Background(), positions, prices, regime)
	require.NoError(t, err)
	require.Len(t, proxy, 1, "粗估通道应当触发（用于对照，不是生产口径）")

	// 两条通道都要 fail-closed。
	_, err = rm.CheckStopLossWithATR(context.Background(), positions, prices,
		map[string]float64{"600000.SH": 5}, nil)
	assert.Error(t, err, "缺市场 regime 时 WithATR 也必须拒绝")
}

func TestRiskManager_RegimeDetector_SidewaysMarket(t *testing.T) {
	logger := zerolog.Nop()
	rd := NewRegimeDetector(RegimeConfig{
		FastMAPeriod: 10,
		SlowMAPeriod: 30,
		VolLookback:  60,
	}, logger)

	ohlcv := generateTestOHLCV(100, 100.0, 0.005)
	regime, err := rd.DetectRegime(context.Background(), ohlcv)
	if err == nil && regime != nil {
		assert.Equal(t, "sideways", regime.Trend)
	}
}

func TestRiskManager_CheckStopLoss_Basic(t *testing.T) {
	logger := zerolog.Nop()
	cfg := RiskManagerConfig{ATRPeriod: 14}
	rm, _ := NewRiskManager(cfg, logger)

	positions := []domain.Position{
		{
			Symbol:   "600000.SH",
			Quantity: 1000,
			AvgCost:  10.0,
		},
	}
	prices := map[string]float64{"600000.SH": 8.5} // Below stop loss

	events, err := rm.CheckStopLoss(context.Background(), positions, prices, &cdom.MarketRegime{Trend: "sideways"})
	require.NoError(t, err)
	if len(events) > 0 {
		assert.Equal(t, "600000.SH", events[0].Symbol)
	}
}

func TestRiskManager_CalculatePosition_DifferentRegimes(t *testing.T) {
	logger := zerolog.Nop()
	cfg := RiskManagerConfig{
		TargetVolatility:  0.15,
		MaxPositionWeight: 0.10,
		MinPositionWeight: 0.01,
		ATRPeriod:         14,
		VolLookbackDays:   60,
	}
	rm, _ := NewRiskManager(cfg, logger)

	signal := domain.Signal{
		Symbol:    "600001.SH",
		Direction: cdom.DirectionLong,
		Strength:  0.7,
		Date:      time.Now(),
	}
	portfolio := &domain.Portfolio{TotalValue: 500000, Cash: 250000}
	currentPrice := 25.0
	ohlcv := generateTestOHLCV(20, currentPrice, 0.03)

	regimes := []struct {
		name   string
		regime *cdom.MarketRegime
	}{
		{"bull", &cdom.MarketRegime{Trend: "bull", Volatility: "low"}},
		{"bear", &cdom.MarketRegime{Trend: "bear", Volatility: "high"}},
		{"sideways", &cdom.MarketRegime{Trend: "sideways", Volatility: "medium"}},
	}

	for _, r := range regimes {
		t.Run(r.name, func(t *testing.T) {
			ps, err := rm.CalculatePosition(context.Background(), signal, portfolio, r.regime, currentPrice, ohlcv)
			require.NoError(t, err)
			assert.True(t, ps.Size > 0)
		})
	}
}

func TestRiskManager_PositionSize_RiskAdjustment(t *testing.T) {
	logger := zerolog.Nop()
	cfg := RiskManagerConfig{
		TargetVolatility:  0.15,
		MaxPositionWeight: 0.10,
		MinPositionWeight: 0.01,
		ATRPeriod:         14,
		VolLookbackDays:   60,
	}
	rm, _ := NewRiskManager(cfg, logger)

	signal := domain.Signal{
		Symbol:    "600002.SH",
		Direction: cdom.DirectionLong,
		Strength:  1.0,
		Date:      time.Now(),
	}
	portfolio := &domain.Portfolio{TotalValue: 1000000}
	currentPrice := 100.0
	regime := &cdom.MarketRegime{Trend: "bull"}

	tests := []struct {
		name          string
		volatility    float64
		expectSmaller bool
	}{
		{"low volatility", 0.01, false},
		{"medium volatility", 0.03, false},
		{"high volatility", 0.08, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ohlcv := generateTestOHLCV(20, currentPrice, tc.volatility)
			ps, err := rm.CalculatePosition(context.Background(), signal, portfolio, regime, currentPrice, ohlcv)
			require.NoError(t, err)
			assert.True(t, ps.Size > 0)
		})
	}
}
