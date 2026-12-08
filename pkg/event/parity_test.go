package event

// V3A-02 / R3-2（K2 制度对拍）：事件内核的撮合 / 组合 / 成本必须与**制度本身**
// 逐条对齐。本文件把六组制度（涨跌停 / 停牌 / T+1 / tick / 费用 / 参与率）收敛
// 成一张表，并对每条比较给出三态结论：
//
//   - 一致（parityMatch）：事件内核结果 == 制度参考值；
//   - 可归因（parityAttributable）：有差异但原因已文档化（附 reason）；
//   - 不可归因：既不相等又不能归因 —— 直接判失败（这正是 K2 未通过的形态）。
//
// 「参考值」尽量由**制度原语**算出（`tradingrule.LimitPrices` / `RoundToTick`、
// `portfolio.ComputeFees`、文档化的 T+1 可卖口径），而不是照抄事件内核的中间量；
// 这样一旦 `fill.go` / `portfolio.go` 引入规则的第二实现，比较就会分叉。
//
// 与 `e2e/v2/suite_test.go` 的 `TestK2RulesParity` 分工：那条是把制度期望值
// **写死**的跨内核 e2e 表；本条是包内对拍，用原语反算 + 三态分类，能指出是哪一组
// 漂移、并可被判为「可归因」。

import (
	"math"
	"reflect"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/fees"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/execution"
	"tellurion/pkg/portfolio"
	"tellurion/pkg/tradingrule"
)

// parityClass 是对拍结论的三态（一致 / 可归因）。第三态「不可归因」由
// assertParity 在「不相等且未归因」时直接 t.Fatalf 表达。
type parityClass int

const (
	parityMatch        parityClass = iota // 一致
	parityAttributable                    // 可归因：差异有文档化原因
)

// assertParity 比较事件内核结果与制度参考值并落三态结论。
func assertParity(t *testing.T, dimension string, got, want any, class parityClass, reason string) {
	t.Helper()
	if reflect.DeepEqual(got, want) {
		return
	}
	if class == parityAttributable {
		t.Logf("[可归因] %s：事件内核=%v 参考=%v（原因：%s）", dimension, got, want, reason)
		return
	}
	t.Fatalf("[不可归因] %s：事件内核=%v 参考=%v —— 事件内核与制度规则不一致，K2 未通过",
		dimension, got, want)
}

// parityMatcher 构造一个「成熟主板股、昨收 10 元、固定滑点 + 佣金」的判定器。
func parityMatcher(sym string, prevClose float64) *Matcher {
	return NewMatcher(FillConfig{
		PriceLimit:      tradingrule.DefaultPriceLimitConfig(),
		Names:           map[string]string{sym: "浦发银行"},
		PrevClose:       map[string]float64{sym: prevClose},
		AsOf:            time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		LiquidityFactor: 0.1,
		Cost: execution.NewCostModel(domain.ExecutionConfig{
			SlippageModel:  "fixed",
			CommissionRate: 0.0003,
			MinCommission:  5,
			SlippageRate:   0.0005,
		}),
	})
}

// TestK2InstitutionalParity 是六组制度的对拍主表。
func TestK2InstitutionalParity(t *testing.T) {
	const (
		sym = "600000.SH"
		ts  = int64(1_700_000_000_000)
	)
	m := parityMatcher(sym, 10.0)

	// ── 1. 涨跌停：参考值由 LimitPrices 反算（主板 ±10% → 11 / 9）─────────
	upper, lower := tradingrule.LimitPrices(10.0, 0.10)
	// 涨停价买入：不得成交。
	_, ok, err := m.Fill(parityOrder(t, sym, cdom.DirectionLong, 100, ts, 1),
		parityBar(t, ts, sym, upper, 1e6, market.TradingStatusLimitUp))
	require.NoError(t, err)
	assertParity(t, "涨跌停-涨停买入", ok, false, parityMatch, "")
	// 跌停价卖出：不得成交。
	_, ok, err = m.Fill(parityOrder(t, sym, cdom.DirectionClose, 100, ts, 2),
		parityBar(t, ts, sym, lower, 1e6, market.TradingStatusTrading))
	require.NoError(t, err)
	assertParity(t, "涨跌停-跌停卖出", ok, false, parityMatch, "")
	// 涨停价下一个 tick 买入：应成交。
	_, ok, err = m.Fill(parityOrder(t, sym, cdom.DirectionLong, 100, ts, 3),
		parityBar(t, ts, sym, upper-0.01, 1e6, market.TradingStatusTrading))
	require.NoError(t, err)
	assertParity(t, "涨跌停-未到涨停可买", ok, true, parityMatch, "")

	// ── 2. 停牌：不可交易即不成交 ──────────────────────────────────────
	_, ok, err = m.Fill(parityOrder(t, sym, cdom.DirectionLong, 100, ts, 4),
		parityBar(t, ts, sym, 10.0, 1e6, market.TradingStatusSuspended))
	require.NoError(t, err)
	assertParity(t, "停牌-不成交", ok, false, parityMatch, "")

	// ── 3. tick：成交价必须落在 0.01 元 tick 网格上 ───────────────────
	fill, ok, err := m.Fill(parityOrder(t, sym, cdom.DirectionLong, 100, ts, 5),
		parityBar(t, ts, sym, 10.03, 1e6, market.TradingStatusTrading))
	require.NoError(t, err)
	require.True(t, ok)
	assertParity(t, "tick-成交价落网格", tradingrule.RoundToTick(fill.Price()), fill.Price(), parityMatch, "")

	// ── 4. 费用：撮合层佣金 == 成本核佣金，且不低于最低佣金 ──────────────
	value := fill.Price() * fill.Quantity()
	wantCommission := m.cfg.Cost.Commission(value)
	assertParity(t, "费用-撮合佣金", fill.Fee(), wantCommission, parityMatch, "")
	assertParity(t, "费用-不低于最低佣金", fill.Fee() >= 5.0, true, parityMatch, "")

	// ── 5. 参与率：成交上限 = floor(当日成交量 × 参与率) ────────────────
	fill, ok, err = m.Fill(parityOrder(t, sym, cdom.DirectionLong, 5000, ts, 6),
		parityBar(t, ts, sym, 10.0, 20000, market.TradingStatusTrading))
	require.NoError(t, err)
	require.True(t, ok)
	assertParity(t, "参与率-成交量上限", fill.Quantity(), math.Floor(20000*0.1), parityMatch, "")

	// ── 6. T+1：当日买入当日不可卖，次日放行（组合状态机口径）────────────
	p := NewPortfolio(100000)
	require.NoError(t, p.ApplyFill(sym, cdom.DirectionLong, 1000, 10, 5))
	assertParity(t, "T+1-当日可卖数量", p.Sellable(sym), float64(0), parityMatch, "")
	p.RollDay()
	assertParity(t, "T+1-次日可卖数量", p.Sellable(sym), float64(1000), parityMatch, "")
}

// TestK2FeeBreakdownParity 是「费用」维度的完整口径对拍：事件内核 run 产出的
// 每笔成交的三项费用，必须等于 `portfolio.ComputeFees` 对同笔成交额的重算。
//
// 这是真正独立的对拍：RunDaily 记的是成交明细，ComputeFees 是 tracker / 实盘
// 共用的唯一费率原语；两者一旦分叉（例如漏收卖出印花税），这里立刻红。
func TestK2FeeBreakdownParity(t *testing.T) {
	const sym = "600000.SH"
	f := fees.AShareFees{}
	f.ApplyDefaults()

	bars := []market.MarketBar{
		parityBar(t, dayMs(2026, 9, 1), sym, 10.0, 1e9, market.TradingStatusTrading),
		parityBar(t, dayMs(2026, 9, 2), sym, 10.0, 1e9, market.TradingStatusTrading),
		parityBar(t, dayMs(2026, 9, 3), sym, 10.0, 1e9, market.TradingStatusTrading),
	}
	// day1 建仓 50%，day2 清仓（触发一笔卖出，验证印花税只在卖出侧）。
	signals := []cengine.SignalWeight{
		{Symbol: sym, Weight: 0.5, AsOf: "2026-09-01"},
		{Symbol: sym, Weight: 0.0, AsOf: "2026-09-02"},
	}

	res, err := RunDaily(bars, signals, DailyConfig{InitialCapital: 100000, Fees: f})
	require.NoError(t, err)
	require.NotEmpty(t, res.Trades, "本场景应至少产生买卖各一笔成交")

	sawBuy, sawSell := false, false
	for _, tr := range res.Trades {
		isSell := tr.Direction == cdom.DirectionClose
		tv := tr.Price * tr.Quantity
		want := portfolio.ComputeFees(tv, isSell, f)
		assertParity(t, "费用-佣金", tr.Commission, want.Commission, parityMatch, "")
		assertParity(t, "费用-过户费", tr.TransferFee, want.TransferFee, parityMatch, "")
		assertParity(t, "费用-印花税", tr.StampTax, want.StampTax, parityMatch, "")
		assertParity(t, "费用-合计", tr.Commission+tr.TransferFee+tr.StampTax, want.Total(), parityMatch, "")
		if isSell {
			sawSell = true
		} else {
			sawBuy = true
		}
	}
	require.True(t, sawBuy, "应有一笔买入")
	require.True(t, sawSell, "应有一笔卖出（验证卖出侧印花税）")
}

// parityBar 构造一根带指定交易状态的日频 bar（制度对拍共用）。
func parityBar(t *testing.T, ts int64, symbol string, close, volume float64, status market.TradingStatus) market.MarketBar {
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

// parityOrder 构造一个市价订单事件（制度对拍共用）。
func parityOrder(t *testing.T, symbol string, side cdom.Direction, qty float64, ts int64, seq uint64) market.OrderEvent {
	t.Helper()
	o, err := market.NewOrderEvent("ord", "dec", symbol, side, qty, market.Optional[float64]{}, ts, time.UnixMilli(ts), seq)
	require.NoError(t, err)
	return o
}
