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
	"strings"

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
