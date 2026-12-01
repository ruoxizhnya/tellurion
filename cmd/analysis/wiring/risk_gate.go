package wiring

// risk_gate.go —— P1a④（CORE-V2-P1A-CHECKORDER-ZERO-BROKER，ODR-075 D1）
// 的装配腿：把「账户 / 持仓 / 参考价」这三类只读事实接到 `risk.CheckOrder`。
//
// 为什么适配层住在这里：`pkg/risk` 是裁决库，不该认识 broker HTTP 通道
// （`pkg/trading`）与行情面（`pkg/marketdata`）；装配层的职责就是把这两个
// 来源翻成裁决需要的形状（与 live_trader_port.go 同一条分层理由）。
//
// ─── 事实口径（不做二次解释）───────────────────────────────────────
//   - 权益      = `LiveTrader.GetAccount().TotalAssets`（broker 侧的账户事实）
//   - 单票市值  = `GetPositions()` 的 MarketValue；字段缺省（0）时退到
//                  Quantity × CurrentPrice —— 两者都是同一行的事实，
//                  不在这里重算估值模型。
//   - 参考价    = 持仓里的 CurrentPrice；无持仓时问行情 provider 的
//                  GetLatestPrice。两者都拿不到 ⇒ 报错，由裁决侧拒绝
//                  （「查不到价格」不能翻译成「权重合规」）。
//
// 停牌事实源：今天 core 没有停牌的数据面（`pkg/marketdata/riskwarning.go`
// 只有 ST 名称判定与当日买入上限），故闸门构造时传 nil 并在启动日志打
// `tradability_check=not_configured` —— 不假装已检查（ODR-075 D1 ③
// 「若在场上则接，不新增数据面」）。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	"tellurion/pkg/trading"
)

// LivePortfolioReader 把 broker 通道与行情面适配成 risk.PortfolioReader。
type LivePortfolioReader struct {
	trader   trading.LiveTrader
	provider marketdata.Provider
}

// NewLivePortfolioReader 构造适配器。trader 必填（权益与持仓的唯一来源）；
// provider 可空 —— 只在「无持仓且需要市价折算」时才会被用到，空时该路径
// 返回错误（裁决侧据此拒绝，不静默跳过权重）。
func NewLivePortfolioReader(trader trading.LiveTrader, provider marketdata.Provider) *LivePortfolioReader {
	return &LivePortfolioReader{trader: trader, provider: provider}
}

// AccountView 实现 risk.PortfolioReader。
func (r *LivePortfolioReader) AccountView(ctx context.Context) (risk.AccountView, error) {
	if r == nil || r.trader == nil {
		return risk.AccountView{}, errors.New("risk gate: broker channel not attached — 无法读取账户事实")
	}
	account, err := r.trader.GetAccount(ctx)
	if err != nil {
		return risk.AccountView{}, fmt.Errorf("risk gate: get account: %w", err)
	}
	if account == nil {
		return risk.AccountView{}, errors.New("risk gate: broker returned no account snapshot")
	}
	positions, err := r.trader.GetPositions(ctx)
	if err != nil {
		return risk.AccountView{}, fmt.Errorf("risk gate: get positions: %w", err)
	}
	view := risk.AccountView{
		Equity:        account.TotalAssets,
		PositionValue: make(map[string]float64, len(positions)),
	}
	for _, p := range positions {
		if strings.TrimSpace(p.Symbol) == "" {
			continue
		}
		value := p.MarketValue
		if value == 0 && p.Quantity != 0 && p.CurrentPrice != 0 {
			value = p.Quantity * p.CurrentPrice
		}
		view.PositionValue[p.Symbol] = value
	}
	return view, nil
}

// ReferencePrice 实现 risk.PortfolioReader：先看持仓里的现价，再问行情面。
func (r *LivePortfolioReader) ReferencePrice(ctx context.Context, symbol string) (float64, error) {
	if r != nil && r.trader != nil {
		positions, err := r.trader.GetPositions(ctx)
		if err == nil {
			for _, p := range positions {
				if p.Symbol == symbol && p.CurrentPrice > 0 {
					return p.CurrentPrice, nil
				}
			}
		}
	}
	if r == nil || r.provider == nil {
		return 0, fmt.Errorf("risk gate: no market data provider for %s reference price", symbol)
	}
	price, err := r.provider.GetLatestPrice(ctx, symbol)
	if err != nil {
		return 0, fmt.Errorf("risk gate: latest price for %s: %w", symbol, err)
	}
	return price, nil
}

// 编译期断言：适配器满足裁决侧的端口。
var _ risk.PortfolioReader = (*LivePortfolioReader)(nil)

// ─── 带 as-of 的参考价（V-42.P4 输入新鲜度，E-V42-7） ─────────────────
//
// 缺陷现场：`ReferencePrice` 只返回 `float64`，于是「这个价是多少分钟前的」无从判断 ——
// 新鲜度门缺的不是接线，是**输入**。`risk.ReferenceQuoteReader` 补的就是这条腿。
//
// 同源纪律（`risk.ReferenceQuote` 头部）：**价与时戳必须出自同一次取数**。三档优先级与
// `ReferencePrice` 一致（先持仓、后行情），但每一档只从**同一个对象**里同时取价与时刻：
//
//	持仓行     → `CurrentPrice` + **零 as-of**（`PositionInfo` 结构上无时间字段）
//	行情快照   → `Quote.Close` + `Quote.Timestamp`（同一个 Quote）
//	K 线       → bar `Close` + bar `VisibleAt`（同一根 bar）
//
// **绝不跨源拼接**：不拿持仓价配行情时戳，也不拿 `GetLatestPrice` 的价配 `GetLatestQuote`
// 的时刻。两个源不一致时，以**产出被采纳价格的那个源**为准，另一个源不参与判定 ——
// 事后「取更晚的那个」等于用一个从未与这份价同时成立的事实给它背书。
//
// 拿不到时戳时**返回零 `AsOf` 而不是编一个「现在」**：旧实现不许默认成当前，
// 由 `risk.ReferenceQuote.Validate` 判成「不可判」。今天生产链恰好就落在这一档：
// `trading.PositionInfo` 无时戳，`marketdata.Provider.GetLatestPrice` 也不返回时刻。

// latestQuoteProvider 是「自带时戳的实时快照」这条取数口。
//
// 它**不进** `marketdata.Provider` 接口：只有 `*marketdata.RealtimeProvider` 实现它，而分析栈
// 今天装的是 `DataAdapter`（无 quote）。用窄接口 + 类型断言取值，缺这条口子时如实退到 K 线档，
// 不为了「让新鲜度可判」给 `Provider` 加一个没人实现的方法。
type latestQuoteProvider interface {
	GetLatestQuote(symbol string) (marketdata.Quote, error)
}

// barLookback 是回看 K 线的窗口长度。
//
// 取 30 天而不是「几个交易日」：节假日连休（春节/国庆）最长可跨两周，窗口太短会让
// 「最近一根 bar」取不到，把可判的输入误算成不可判。取到之后仍按 `VisibleAt` 选最晚的一根，
// 长窗口不改变判定口径。
const barLookback = 30 * 24 * time.Hour

// ReferenceQuote 实现 risk.ReferenceQuoteReader。
//
// `decision` 由调用方显式给出（不读墙钟）：它是「as-of 不得在未来」的上界，也是 K 线窗口的右端。
func (r *LivePortfolioReader) ReferenceQuote(ctx context.Context, symbol string, decision time.Time) (risk.ReferenceQuote, error) {
	if decision.IsZero() {
		return risk.ReferenceQuote{}, fmt.Errorf("risk gate: %s 的参考价需要显式决策时刻 —— 零值会被读成 0001-01-01", symbol)
	}
	if r == nil || r.trader == nil {
		return risk.ReferenceQuote{}, errors.New("risk gate: broker channel not attached — 无法读取持仓以取参考价")
	}

	positions, err := r.trader.GetPositions(ctx)
	if err == nil {
		for _, p := range positions {
			if p.Symbol == symbol && p.CurrentPrice > 0 {
				// 同一行持仓给出价格；它**没有** as-of，故 AsOf 留零值（不可判，不编时戳）。
				return risk.ReferenceQuote{Price: p.CurrentPrice, Source: risk.SourceBrokerPosition}, nil
			}
		}
	}

	if r.provider == nil {
		return risk.ReferenceQuote{}, fmt.Errorf("risk gate: no market data provider for %s reference quote", symbol)
	}

	var quoteErr error
	if timed, ok := r.provider.(latestQuoteProvider); ok {
		quote, err := timed.GetLatestQuote(symbol)
		if err != nil {
			quoteErr = err
		} else if quote.Close > 0 && !math.IsInf(quote.Close, 0) {
			// 价与时刻都来自这同一个 Quote（同源）；Timestamp 为空时照样如实返回零 AsOf。
			return risk.ReferenceQuote{
				Price:  quote.Close,
				AsOf:   quote.Timestamp,
				Source: risk.SourceRealtimeQuote,
			}, nil
		}
	}

	bars, err := r.provider.GetOHLCV(ctx, symbol, decision.Add(-barLookback), decision)
	if err != nil {
		if quoteErr != nil {
			return risk.ReferenceQuote{}, fmt.Errorf(
				"risk gate: %s 的参考价取不到 —— 实时快照失败（%v），K 线也失败（%w）", symbol, quoteErr, err)
		}
		return risk.ReferenceQuote{}, fmt.Errorf("risk gate: OHLCV for %s: %w", symbol, err)
	}

	var (
		picked   bool
		barPrice float64
		barAsOf  time.Time
	)
	for _, bar := range bars {
		if !(bar.Close > 0) || math.IsInf(bar.Close, 0) {
			continue
		}
		if !bar.VisibleAt.IsZero() && bar.VisibleAt.After(decision) {
			// 未来可见的 bar 不可用（前视泄漏），既不能定价也不能定时。
			continue
		}
		// 只保留「可见时刻最晚」的一根；零 VisibleAt 视为未声明（不比任何已声明时刻更新）。
		if picked && !bar.VisibleAt.After(barAsOf) {
			continue
		}
		picked, barPrice, barAsOf = true, bar.Close, bar.VisibleAt
	}
	if !picked {
		if quoteErr != nil {
			return risk.ReferenceQuote{}, fmt.Errorf("risk gate: %s 既无实时快照（%v）也无可用 K 线", symbol, quoteErr)
		}
		return risk.ReferenceQuote{}, fmt.Errorf("risk gate: %s 在 [%s, %s] 窗口内没有可用的 K 线 —— 无法给出参考价",
			symbol, decision.Add(-barLookback).Format(time.RFC3339), decision.Format(time.RFC3339))
	}
	// 价与 as-of 都取自这一根 bar；VisibleAt 未声明时如实留零（不可判）。
	return risk.ReferenceQuote{Price: barPrice, AsOf: barAsOf, Source: risk.SourceMarketBar}, nil
}

// 编译期断言：适配器满足新鲜度判据的取数口。
var _ risk.ReferenceQuoteReader = (*LivePortfolioReader)(nil)

