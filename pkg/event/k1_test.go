package event

// V3A-02 / R3-1（K1 完形）的判据：事件内核能产出权益曲线与成交，且可确定性重放。
//
// 覆盖：
//   - TestEventKernelProducesEquityCurve：三个交易日推进后权益曲线与成交齐备；
//   - TestEventKernelDeterministicReplay：同输入两次 run 的摘要与权益逐位一致；
//   - TestPortfolioT1BlocksSameDaySell：T+1 拒绝当日买入当日卖出，次日放行；
//   - TestPortfolioBuyCostAndAvgCost：买入扣现金 + 费用、均价加权正确；
//   - TestKernelImplementsEngineRunner：Kernel 经 EngineRunner 接口跑通。

import (
	"context"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	directionLong  = cdom.DirectionLong
	directionClose = cdom.DirectionClose
)

func mkK1Bar(t *testing.T, tsMs int64, symbol string, close, volume float64) market.MarketBar {
	t.Helper()
	bar, err := market.NewMarketBar(market.MarketBarFields{
		TimestampUTCms: tsMs,
		Symbol:         symbol,
		Open:           close,
		High:           close,
		Low:            close,
		Close:          close,
		Volume:         volume,
		IsTradable:     true,
		AdjustFactor:   1,
		TradingStatus:  market.TradingStatusTrading,
		Frequency:      market.Freq1d,
		VisibleAt:      time.UnixMilli(tsMs),
		PriceUnit:      market.PriceUnitCNYPerShare,
		VolumeUnit:     market.VolumeUnitShare,
	})
	require.NoError(t, err)
	return bar
}

func dayMs(y int, m time.Month, d int) int64 {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).UnixMilli()
}

func k1Bars(t *testing.T) []market.MarketBar {
	t.Helper()
	const sym = "600000.SH"
	return []market.MarketBar{
		mkK1Bar(t, dayMs(2026, 9, 1), sym, 10, 1e9),
		mkK1Bar(t, dayMs(2026, 9, 2), sym, 11, 1e9),
		mkK1Bar(t, dayMs(2026, 9, 3), sym, 12, 1e9),
	}
}

func k1Signals() []cengine.SignalWeight {
	return []cengine.SignalWeight{
		{Symbol: "600000.SH", Weight: 0.9, AsOf: "2026-09-01"},
	}
}

func TestEventKernelProducesEquityCurve(t *testing.T) {
	res, err := RunDaily(k1Bars(t), k1Signals(), DailyConfig{InitialCapital: 100000})
	require.NoError(t, err)

	require.Len(t, res.Equity, 3, "三个交易日应产出三个权益点")
	for _, pv := range res.Equity {
		assert.Greater(t, pv.TotalValue, 0.0, "权益必须为正")
		assert.InDelta(t, pv.Cash+pv.Positions, pv.TotalValue, 1e-6, "权益 = 现金 + 持仓市值")
	}
	assert.GreaterOrEqual(t, res.Fills, 1, "至少应有一笔成交")
	assert.NotEmpty(t, res.Trades, "成交明细不应为空")
	assert.Len(t, res.Digest, 64, "摘要必须是 64 位 hex")

	assert.Greater(t, res.Equity[2].TotalValue, res.Equity[0].TotalValue,
		"价格 10→12 且持仓，末日权益应高于首日")
}

func TestEventKernelDeterministicReplay(t *testing.T) {
	r1, err := RunDaily(k1Bars(t), k1Signals(), DailyConfig{InitialCapital: 100000})
	require.NoError(t, err)
	r2, err := RunDaily(k1Bars(t), k1Signals(), DailyConfig{InitialCapital: 100000})
	require.NoError(t, err)

	assert.Equal(t, r1.Digest, r2.Digest, "同输入两次 run 的摘要必须逐位一致")
	require.Len(t, r2.Equity, len(r1.Equity))
	for i := range r1.Equity {
		assert.Equal(t, r1.Equity[i].TotalValue, r2.Equity[i].TotalValue,
			"第 %d 个权益点必须逐位一致", i)
	}
	assert.Equal(t, r1.Fills, r2.Fills)
}

func TestPortfolioT1BlocksSameDaySell(t *testing.T) {
	p := NewPortfolio(100000)
	require.NoError(t, p.ApplyFill("600000.SH", directionLong, 1000, 10, 5))

	err := p.ApplyFill("600000.SH", directionClose, 100, 10, 5)
	require.Error(t, err, "当日买入当日不得卖出（T+1）")

	p.RollDay()
	require.NoError(t, p.ApplyFill("600000.SH", directionClose, 100, 10, 5), "次日应放行卖出")
	assert.InDelta(t, 900, p.Qty("600000.SH"), 1e-9)
}

func TestPortfolioBuyCostAndAvgCost(t *testing.T) {
	p := NewPortfolio(3000)
	require.NoError(t, p.ApplyFill("600000.SH", directionLong, 100, 10, 5))
	assert.InDelta(t, 1995, p.Cash(), 1e-6, "现金 = 3000 − (1000 + 费用 5)")

	require.NoError(t, p.ApplyFill("600000.SH", directionLong, 100, 12, 5))
	assert.InDelta(t, 790, p.Cash(), 1e-6, "现金 = 1995 − (1200 + 费用 5)")

	// 均价 = (10*100 + 12*100)/200 = 11；按 11 估值：持仓 2200，权益 2990。
	positions, total := p.MarkToMarket(map[string]float64{"600000.SH": 11})
	assert.InDelta(t, 2200, positions, 1e-6)
	assert.InDelta(t, 2990, total, 1e-6)
	assert.InDelta(t, 200, p.Qty("600000.SH"), 1e-9)
}

// fakeBarSource 是内存 bar 源，供 EngineRunner 接口腿使用。
type fakeBarSource struct {
	bars []market.MarketBar
}

func (f fakeBarSource) DailyBars(context.Context, cengine.BacktestRequest) ([]market.MarketBar, error) {
	return f.bars, nil
}

func TestKernelImplementsEngineRunner(t *testing.T) {
	k := NewKernel(fakeBarSource{bars: k1Bars(t)}, KernelConfig{})
	resp, err := k.RunBacktest(context.Background(), cengine.BacktestRequest{
		Strategy:       WeightReplayStrategy,
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
		Signals:        k1Signals(),
		RunID:          "k1-unit",
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "completed", resp.Status)
	assert.Len(t, resp.PortfolioValues, 3)
	assert.GreaterOrEqual(t, resp.TotalTrades, 1)
	assert.Greater(t, resp.TotalReturn, 0.0, "价格上行且持仓，总收益应为正")
}

// TestKernelRejectsNonWeightReplayInputs 钉住事件内核的输入边界：
// 没有 signals 或策略名不是 weight_replay 时一律拒绝 —— 静默跑成一条现金曲线
// 或「权重回放冒充别的策略」都是「以为在测 X 其实在测 Y」。
func TestKernelRejectsNonWeightReplayInputs(t *testing.T) {
	k := NewKernel(fakeBarSource{bars: k1Bars(t)}, KernelConfig{})

	_, err := k.RunBacktest(context.Background(), cengine.BacktestRequest{
		Strategy:       "momentum",
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
		Signals:        k1Signals(),
	})
	require.Error(t, err, "非 weight_replay 策略必须拒绝")
	assert.Contains(t, err.Error(), WeightReplayStrategy)

	_, err = k.RunBacktest(context.Background(), cengine.BacktestRequest{
		Strategy:       WeightReplayStrategy,
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
	})
	require.Error(t, err, "缺 signals 必须拒绝（否则只会产出一条现金曲线）")
	assert.Contains(t, err.Error(), "signals")
}
