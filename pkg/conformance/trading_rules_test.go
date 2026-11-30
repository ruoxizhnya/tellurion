package conformance

// I-V22.P6（E-V22-1 / E-V22-5）core 腿：交易规则对拍与差异归因。
//
// 背景：core 里同一条「交易制度」被三个引擎各实现一部分 ——
//
//	规则层 pkg/tradingrule    ：涨跌停档位、tick、申报量归一（纯函数）
//	撮合层 pkg/event          ：可得性（涨停买不进/停牌）+ 归一 + 参与率截断 + 费用
//	执行层 pkg/backtest/execution：滑点与佣金（**不持有交易状态、不做归一/截断**）
//
// 三者职责不同，差异是**设计使然**，但差异必须是**写下来的**。本文件做两件事：
//
//  1. `TestTradingRuleConformance`：每个引擎对自己那部分规则逐条对拍
//     （期望值按交易所制度写死，不由任一引擎反算）；
//  2. `TestTradingRuleDiffAttribution`：把同一输入喂给三层，产出的每一处不同
//     必须命中 `knownDivergences` 里已登记的原因；出现未登记差异即红
//     （「未归因不得宣称保真」），已登记差异消失也红（陈旧归因表同样在撒谎）。
//
// 设计 §1 V-22.P6 原计划还有 `e2e/v2/diff_attribution_test.go`：该文件所在包
// 正被另一路会话改动（`e2e/v2/suite_test.go` 在飞），本会话跳过，e2e 级归因
// 留待该路合入后补齐。本文件的归因表在包级即可复现，不依赖 e2e 编排。

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	cdomain "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	btexec "tellurion/pkg/backtest/execution"
	"tellurion/pkg/domain"
	"tellurion/pkg/event"
	"tellurion/pkg/execution"
	"tellurion/pkg/tradingrule"
)

const (
	conformanceSymbol = "600000.SH"
	conformanceTS     = int64(1_700_000_000_000)
	prevClose         = 10.0
)

// conformanceBar 构造一根合法的日频 bar（本文件共用）。
func conformanceBar(t *testing.T, close, volume float64, status market.TradingStatus) market.MarketBar {
	t.Helper()
	tradable := status == market.TradingStatusTrading || status == market.TradingStatusLimitUp
	bar, err := market.NewMarketBar(market.MarketBarFields{
		TimestampUTCms: conformanceTS,
		Symbol:         conformanceSymbol,
		Open:           close,
		High:           close,
		Low:            close,
		Close:          close,
		Volume:         volume,
		IsTradable:     tradable,
		AdjustFactor:   1,
		TradingStatus:  status,
		Frequency:      market.Freq1d,
		VisibleAt:      time.UnixMilli(conformanceTS),
		PriceUnit:      market.PriceUnitCNYPerShare,
		VolumeUnit:     market.VolumeUnitShare,
	})
	require.NoError(t, err)
	return bar
}

// conformanceOrder 构造一个市价订单事件。
func conformanceOrder(t *testing.T, side cdomain.Direction, qty float64, seq uint64) market.OrderEvent {
	t.Helper()
	o, err := market.NewOrderEvent("ord", "dec", conformanceSymbol, side, qty, market.Optional[float64]{}, conformanceTS, time.UnixMilli(conformanceTS), seq)
	require.NoError(t, err)
	return o
}

// conformanceMatcher 返回与 e2e 同口径的撮合器（固定滑点 + 参与率 10%）。
func conformanceMatcher(t *testing.T) *event.Matcher {
	t.Helper()
	return event.NewMatcher(event.FillConfig{
		PriceLimit:      tradingrule.DefaultPriceLimitConfig(),
		Names:           map[string]string{conformanceSymbol: "浦发银行"},
		PrevClose:       map[string]float64{conformanceSymbol: prevClose},
		AsOf:            time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		LiquidityFactor: 0.1,
		Cost: execution.NewCostModel(domain.ExecutionConfig{
			SlippageModel: "fixed", CommissionRate: 0.0003, MinCommission: 5, SlippageRate: 0.0005,
		}),
	})
}

// conformanceBacktestExec 返回与回测默认装配同口径的执行服务（固定滑点）。
func conformanceBacktestExec() *btexec.BacktestExecutionService {
	cfg := domain.DefaultExecutionConfig()
	cfg.SlippageModel = "fixed"
	cfg.SlippageRate = 0.0005
	cfg.CommissionRate = 0.0003
	cfg.MinCommission = 5
	return btexec.NewBacktestExecutionService(cfg)
}

// TestTradingRuleConformance 是规则层与撮合层的逐条对拍。
//
// 期望值按交易所制度写死：涨停价 = tick(prevClose×1.1)、150 股向下归一为 100、
// 参与率 10% 截断、tick 取整到 0.01 元、费用不低于最低佣金。
func TestTradingRuleConformance(t *testing.T) {
	// ── 规则层：档位 / tick / 归一 ─────────────────────────────────
	upper, lower := tradingrule.LimitPrices(prevClose, 0.10)
	assert.InDelta(t, 11.00, upper, 1e-9, "主板涨停价 = tick(10×1.1)")
	assert.InDelta(t, 9.00, lower, 1e-9, "主板跌停价 = tick(10×0.9)")
	assert.InDelta(t, 10.01, tradingrule.RoundToTick(10.005), 1e-9, "0.01 元 tick 四舍五入")
	assert.InDelta(t, 100, tradingrule.NormalizeQuantity(150, conformanceSymbol), 1e-9, "主板 150 股向下归一为 100")
	assert.NoError(t, tradingrule.ValidateQuantity(100, conformanceSymbol, false))
	assert.Error(t, tradingrule.ValidateQuantity(150, conformanceSymbol, false), "150 股不是合法申报量")

	m := conformanceMatcher(t)

	// ── 撮合层：可得性 ────────────────────────────────────────────
	_, ok, err := m.Fill(conformanceOrder(t, cdomain.DirectionLong, 100, 1),
		conformanceBar(t, upper, 1e6, market.TradingStatusLimitUp))
	require.NoError(t, err)
	assert.False(t, ok, "涨停不得买入")

	_, ok, err = m.Fill(conformanceOrder(t, cdomain.DirectionClose, 100, 2),
		conformanceBar(t, lower, 1e6, market.TradingStatusLimitDown))
	require.NoError(t, err)
	assert.False(t, ok, "跌停不得卖出")

	_, ok, err = m.Fill(conformanceOrder(t, cdomain.DirectionLong, 100, 3),
		conformanceBar(t, prevClose, 1e6, market.TradingStatusSuspended))
	require.NoError(t, err)
	assert.False(t, ok, "停牌不得成交")

	// ── 撮合层：归一 / 截断 / tick / 费用 ─────────────────────────
	normal := conformanceBar(t, prevClose, 1e6, market.TradingStatusTrading)

	fill, ok, err := m.Fill(conformanceOrder(t, cdomain.DirectionLong, 150, 4), normal)
	require.NoError(t, err)
	require.True(t, ok)
	assert.InDelta(t, 100, fill.Quantity(), 1e-9, "150 股归一为 100 后再成交")
	// tick 取整：成交价必须落在 0.01 元 tick 上，且落在「参考价 ~ 参考价+固定滑点」区间内。
	assert.InDelta(t, math.Round(fill.Price()*100), fill.Price()*100, 1e-6, "成交价必须对齐 0.01 元 tick")
	assert.GreaterOrEqual(t, fill.Price(), prevClose, "买入成交价不得低于参考价")
	assert.LessOrEqual(t, fill.Price(), prevClose*(1+0.0005)+0.005, "固定滑点 5bps 上界（含取整误差）")
	assert.GreaterOrEqual(t, fill.Fee(), 5.0, "费用不低于最低佣金")

	thin := conformanceBar(t, prevClose, 20_000, market.TradingStatusTrading)
	fill, ok, err = m.Fill(conformanceOrder(t, cdomain.DirectionLong, 5000, 5), thin)
	require.NoError(t, err)
	require.True(t, ok)
	assert.InDelta(t, 2000, fill.Quantity(), 1e-9, "参与率 10% × 20000 = 2000 截断")
}

// divergenceCause 是一条已登记差异的原因。
type divergenceCause struct {
	// Scenario 是场景名。
	Scenario string
	// Aspect 是差异维度（availability / quantity / price / fee）。
	Aspect string
	// Cause 是原因（写给人看，含职责归属）。
	Cause string
}

// knownDivergences 是**写下来的**差异归因表。
//
// 每一行都是一个设计裁决：该维度由哪层负责、另两层为什么不同。任何未命中
// 本表的差异都必须当红处理 —— 那就是「未归因却宣称保真」。
var knownDivergences = []divergenceCause{
	{
		Scenario: "涨停买入",
		Aspect:   "availability",
		Cause:    "可得性判定归撮合层（pkg/event 持交易状态与涨跌停档位）；执行服务只按 quote 成交，不持交易状态",
	},
	{
		Scenario: "150 股买入",
		Aspect:   "quantity",
		Cause:    "申报量归一归规则层/撮合层（pkg/tradingrule.NormalizeQuantity）；执行服务不校验整手，按委托量成交",
	},
	{
		Scenario: "5000 股 x 20000 量",
		Aspect:   "quantity",
		Cause:    "参与率截断归撮合层（需要 bar volume 与 LiquidityFactor）；执行服务无参与率参数",
	},
	{
		Scenario: "150 股买入",
		Aspect:   "price",
		Cause:    "tick 取整只在撮合层（pkg/tradingrule.RoundToTick）；执行服务保留滑点后的原始价（10.005）",
	},
	{
		Scenario: "卖出 1 万股",
		Aspect:   "fee",
		Cause:    "费用基数不同：撮合层佣金按 tick 取整后的成交价计（10.00×1e4×0.03% = 30.000），执行服务按未取整的滑点价计（9.995×1e4×0.03% = 29.985）；本用例两侧都只算佣金，印花税/过户费在 pkg/fees 的结算口径另计",
	},
}

// findCause 在归因表里查找原因。
func findCause(scenario, aspect string) (string, bool) {
	for _, d := range knownDivergences {
		if d.Scenario == scenario && d.Aspect == aspect {
			return d.Cause, true
		}
	}
	return "", false
}

// TestTradingRuleDiffAttribution 把同一输入喂三层，逐维度核对差异是否已归因。
//
// 判据两条：
//   - 观察到差异但归因表里没有 → 红（未归因不得宣称保真）；
//   - 归因表里登记了差异但实际已一致 → 红（陈旧归因表同样在撒谎）。
func TestTradingRuleDiffAttribution(t *testing.T) {
	m := conformanceMatcher(t)
	be := conformanceBacktestExec()

	type observation struct {
		Scenario string
		Aspect   string
		Event    string
		Backtest string
		Diverged bool
	}

	backtestOrder := func(qty float64) domain.Order {
		return domain.Order{
			Symbol: conformanceSymbol, Direction: cdomain.DirectionLong,
			OrderType: domain.OrderTypeMarket, Quantity: qty,
		}
	}
	backtestQuote := func(close, volume float64) btexec.Quote {
		return btexec.Quote{Symbol: conformanceSymbol, Open: close, High: close, Low: close, Close: close, Volume: volume}
	}

	var observations []observation

	// ── 场景 1：涨停买入 ─────────────────────────────────────────
	limitUp := conformanceBar(t, 11.0, 1e6, market.TradingStatusLimitUp)
	_, eventFilled, err := m.Fill(conformanceOrder(t, cdomain.DirectionLong, 100, 1), limitUp)
	require.NoError(t, err)
	trade, err := be.ExecuteOrder(backtestOrder(100), backtestQuote(11.0, 1e6))
	require.NoError(t, err)
	observations = append(observations, observation{
		Scenario: "涨停买入", Aspect: "availability",
		Event:    filledLabel(eventFilled),
		Backtest: "成交（无状态输入）",
		Diverged: eventFilled != (err == nil && trade.Quantity > 0),
	})

	// ── 场景 2：150 股买入（归一 + tick + 费用） ──────────────────
	normal := conformanceBar(t, prevClose, 1e6, market.TradingStatusTrading)
	fill, ok, err := m.Fill(conformanceOrder(t, cdomain.DirectionLong, 150, 2), normal)
	require.NoError(t, err)
	require.True(t, ok)
	trade, err = be.ExecuteOrder(backtestOrder(150), backtestQuote(prevClose, 1e6))
	require.NoError(t, err)

	observations = append(observations,
		observation{
			Scenario: "150 股买入", Aspect: "quantity",
			Event:    formatQty(fill.Quantity()),
			Backtest: formatQty(trade.Quantity),
			Diverged: math.Abs(fill.Quantity()-trade.Quantity) > 1e-9,
		},
		observation{
			Scenario: "150 股买入", Aspect: "price",
			Event:    formatPrice(fill.Price()),
			Backtest: formatPrice(trade.Price),
			Diverged: math.Abs(fill.Price()-trade.Price) > 1e-9,
		},
	)

	// ── 场景 2b：卖出 1 万股（费用口径：佣金下限/过户费/印花税） ──
	sellFill, ok, err := m.Fill(conformanceOrder(t, cdomain.DirectionClose, 10_000, 6), normal)
	require.NoError(t, err)
	require.True(t, ok)
	sellTrade, err := be.ExecuteOrder(domain.Order{
		Symbol: conformanceSymbol, Direction: cdomain.DirectionClose,
		OrderType: domain.OrderTypeMarket, Quantity: 10_000,
	}, backtestQuote(prevClose, 1e6))
	require.NoError(t, err)
	observations = append(observations, observation{
		Scenario: "卖出 1 万股", Aspect: "fee",
		Event:    formatPrice(sellFill.Fee()),
		Backtest: formatPrice(sellTrade.Commission),
		Diverged: math.Abs(sellFill.Fee()-sellTrade.Commission) > 1e-9,
	})

	// ── 场景 3：5000 股 × 20000 成交量（参与率截断） ──────────────
	thin := conformanceBar(t, prevClose, 20_000, market.TradingStatusTrading)
	fill, ok, err = m.Fill(conformanceOrder(t, cdomain.DirectionLong, 5000, 3), thin)
	require.NoError(t, err)
	require.True(t, ok)
	trade, err = be.ExecuteOrder(backtestOrder(5000), backtestQuote(prevClose, 20_000))
	require.NoError(t, err)
	observations = append(observations, observation{
		Scenario: "5000 股 x 20000 量", Aspect: "quantity",
		Event:    formatQty(fill.Quantity()),
		Backtest: formatQty(trade.Quantity),
		Diverged: math.Abs(fill.Quantity()-trade.Quantity) > 1e-9,
	})

	// ── 归因核对 ───────────────────────────────────────────────
	registered := map[string]bool{}
	for _, obs := range observations {
		cause, found := findCause(obs.Scenario, obs.Aspect)
		t.Logf("归因表 | %-16s | %-12s | 撮合=%-14s | 执行=%-14s | 差异=%v | 原因=%s",
			obs.Scenario, obs.Aspect, obs.Event, obs.Backtest, obs.Diverged, orNone(cause))
		if obs.Diverged {
			require.True(t, found, "%s / %s 存在差异但归因表未登记 —— 未归因不得宣称保真", obs.Scenario, obs.Aspect)
			registered[obs.Scenario+"|"+obs.Aspect] = true
			continue
		}
		assert.False(t, found, "%s / %s 已登记差异但实际一致 —— 陈旧归因表同样在撒谎", obs.Scenario, obs.Aspect)
	}

	for _, entry := range knownDivergences {
		assert.True(t, registered[entry.Scenario+"|"+entry.Aspect],
			"归因表条目 %s / %s 未被实际差异命中（陈旧条目）", entry.Scenario, entry.Aspect)
	}
}

// filledLabel 把「是否成交」转成表里的可读值。
func filledLabel(filled bool) string {
	if filled {
		return "成交"
	}
	return "不成交"
}

// orNone 在无归因时给出占位（表要可读）。
func orNone(cause string) string {
	if cause == "" {
		return "（无差异）"
	}
	return cause
}

// formatQty / formatPrice 只用于日志与表值展示，避免手抄误差。
func formatQty(v float64) string {
	return "qty=" + trimFloat(v)
}

func formatPrice(v float64) string {
	return "price=" + trimFloat(v)
}

// trimFloat 保留 6 位小数并去掉尾零。
func trimFloat(v float64) string {
	s := fmt.Sprintf("%.6f", v)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "-0" {
		return "0"
	}
	return s
}
