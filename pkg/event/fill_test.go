package event

// I-V12.P4 / I-V22.P5：撮合层只调用唯一规则集。
//
// 判据入口：`go test ./pkg/event -run TestFillUsesRuleSet -v`（设计 I-V12.P4 验收列），
// 判据口径：成交判定的涨跌停 / tick / 整手 / 参与率都经 `pkg/tradingrule`，
// 「规则第二实现 → 对拍失败」。本用例在包内钉住这层委派，跨仓制度对拍见
// `e2e/v2 -run TestK2RulesParity`（E-V12-2）。

import (
	"math"
	"testing"
	"time"

	cdomain "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion/pkg/domain"
	"tellurion/pkg/execution"
	"tellurion/pkg/tradingrule"
)

func mkFillBar(t *testing.T, ts int64, symbol string, close, volume float64, status market.TradingStatus) market.MarketBar {
	t.Helper()
	tradable := status == market.TradingStatusTrading || status == market.TradingStatusLimitUp
	bar, err := market.NewMarketBar(market.MarketBarFields{
		TimestampUTCms: ts,
		Symbol:         symbol,
		Open:           close,
		High:           close,
		Low:            close,
		Close:          close,
		Volume:         volume,
		IsTradable:     tradable,
		AdjustFactor:   1,
		TradingStatus:  status,
		Frequency:      market.Freq1d,
		VisibleAt:      time.UnixMilli(ts),
		PriceUnit:      market.PriceUnitCNYPerShare,
		VolumeUnit:     market.VolumeUnitShare,
	})
	require.NoError(t, err)
	return bar
}

func mkOrder(t *testing.T, symbol string, side cdomain.Direction, qty float64, ts int64, seq uint64) market.OrderEvent {
	t.Helper()
	o, err := market.NewOrderEvent("ord-1", "dec-1", symbol, side, qty, market.Optional[float64]{}, ts, time.UnixMilli(ts), seq)
	require.NoError(t, err)
	return o
}

func newK2Matcher() *Matcher {
	return NewMatcher(FillConfig{
		PriceLimit:      tradingrule.DefaultPriceLimitConfig(),
		Names:           map[string]string{"600000.SH": "浦发银行"},
		PrevClose:       map[string]float64{"600000.SH": 10.0},
		AsOf:            time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		LiquidityFactor: 0.1,
		Cost: execution.NewCostModel(domain.ExecutionConfig{
			SlippageModel: "fixed", CommissionRate: 0.0003, MinCommission: 5, SlippageRate: 0.0005,
		}),
	})
}

func TestFillUsesRuleSet(t *testing.T) {
	t.Parallel()
	const (
		sym = "600000.SH"
		ts  = int64(1_700_000_000_000)
	)
	m := newK2Matcher()

	// 涨跌停：涨停买不进、跌停卖不出（判据来自 pkg/tradingrule 的档位）。
	upBar := mkFillBar(t, ts, sym, 11.0, 1e6, market.TradingStatusLimitUp) // 10.0×1.1=11.0 涨停
	_, ok, err := m.Fill(mkOrder(t, sym, cdomain.DirectionLong, 100, ts, 1), upBar)
	require.NoError(t, err)
	assert.False(t, ok, "涨停买入不得成交")

	downBar := mkFillBar(t, ts, sym, 9.0, 1e6, market.TradingStatusTrading) // 10.0×0.9=9.0 跌停
	_, ok, err = m.Fill(mkOrder(t, sym, cdomain.DirectionClose, 100, ts, 2), downBar)
	require.NoError(t, err)
	assert.False(t, ok, "跌停卖出不得成交")

	// 正常买入：成交、整手、tick 对齐、费用非负。
	bar := mkFillBar(t, ts, sym, 10.0, 1e6, market.TradingStatusTrading)
	fill, ok, err := m.Fill(mkOrder(t, sym, cdomain.DirectionLong, 100, ts, 3), bar)
	require.NoError(t, err)
	require.True(t, ok, "涨跌停区间内应成交")
	assert.InDelta(t, 100, fill.Quantity(), 1e-9, "主板整手")
	assert.InDelta(t, math.Round(fill.Price()*100)/100, fill.Price(), 1e-9, "成交价按 tick 取整")
	assert.GreaterOrEqual(t, fill.Fee(), 5.0, "费用不低于最低佣金，且非负")

	// 整手归一：150 股 → 100 股。
	fill, ok, err = m.Fill(mkOrder(t, sym, cdomain.DirectionLong, 150, ts, 4), bar)
	require.NoError(t, err)
	require.True(t, ok)
	assert.InDelta(t, 100, fill.Quantity(), 1e-9, "150 股按主板整手向下归一为 100")

	// 参与率截断：成交量 20000 × 10% = 2000 股上限。
	thin := mkFillBar(t, ts, sym, 10.0, 20000, market.TradingStatusTrading)
	fill, ok, err = m.Fill(mkOrder(t, sym, cdomain.DirectionLong, 5000, ts, 5), thin)
	require.NoError(t, err)
	require.True(t, ok)
	assert.InDelta(t, 2000, fill.Quantity(), 1e-9, "成交不得超过当日成交量×参与率")

	// 停牌不成交。
	susp := mkFillBar(t, ts, sym, 10.0, 1e6, market.TradingStatusSuspended)
	_, ok, err = m.Fill(mkOrder(t, sym, cdomain.DirectionLong, 100, ts, 6), susp)
	require.NoError(t, err)
	assert.False(t, ok, "停牌不得成交")
}
