package event

// V3A-02 / R3-1（K1 完形）：事件内核的组合状态机。
//
// 目标：让事件内核从「只算事件序摘要」升级为「能推进现金 / 持仓 / T+1 / 成本并
// 产出权益曲线」。语义与 `pkg/backtest/tracker` 的核心口径对齐（同一套费率原语、
// 同一套 T+1 规则），但**不接管权威**：K3 之前日频引擎仍是唯一权威（ADR-044 D6）。
//
// 对齐要点（与 tracker.go 逐条一致）：
//   - 费率只经 `pkg/portfolio.ComputeFees`（S7-P1-1 的唯一公式），状态机不重写费率；
//   - 买入：现金 -= 成交额 + 费用；均价加权；T+1 记「今日买入不可卖」；
//   - 卖出：只可卖「昨日及以前」的份额（T+1），现金 += 成交额 − 费用；
//   - 估值：持仓市值 = Σ 数量 × 当日收盘；权益 = 现金 + 持仓市值。
//
// 非目标：不做空（A 股长仓研究场景）；不实现完整印花税分段（费率由调用方注入的
// `fees.AShareFees` 决定，K2 制度对拍时再按日分段）。

import (
	"fmt"
	"math"
	"sort"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// holding 是组合里单个标的的持仓状态。
//
// `today` 是**当日买入、尚未过 T+1** 的份额；可卖数量 = qty − today。日终
// `RollDay` 把 today 归零，于是次日全部可卖。
type holding struct {
	qty     float64
	avgCost float64
	today   float64
}

// Portfolio 是事件内核的组合状态机（现金 + 多头持仓）。
type Portfolio struct {
	cash  float64
	holds map[string]*holding
}

// NewPortfolio 以初始现金构造空组合。
func NewPortfolio(initialCash float64) *Portfolio {
	return &Portfolio{cash: initialCash, holds: make(map[string]*holding)}
}

// Cash 返回当前现金。
func (p *Portfolio) Cash() float64 { return p.cash }

// Qty 返回某标的的持仓数量（无持仓为 0）。
func (p *Portfolio) Qty(symbol string) float64 {
	if h, ok := p.holds[symbol]; ok {
		return h.qty
	}
	return 0
}

// Symbol 返回全部持仓标的（升序，确定序）。
func (p *Portfolio) Symbols() []string {
	out := make([]string, 0, len(p.holds))
	for s := range p.holds {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// Sellable 返回某标的当日可卖数量（持仓 − 今日买入）。
func (p *Portfolio) Sellable(symbol string) float64 {
	h, ok := p.holds[symbol]
	if !ok {
		return 0
	}
	v := h.qty - h.today
	if v < 0 {
		return 0
	}
	return v
}

// ApplyFill 把一笔成交应用到组合。
//
//   - `DirectionLong`：买入。现金不足即拒绝（返回错误，成交不落账）——调用方应
//     在发单前按现金约束裁剪数量。
//   - `DirectionClose`：卖出平多。受 T+1 约束：最多卖出 `Sellable`，超出即拒绝。
//   - 其它方向：K1 不做空，返回错误。
//
// fee 是**完整费用**（佣金 + 过户费 + 卖出印花税），由调用方经
// `portfolio.ComputeFees` 算好传入；本状态机不重算费率。
func (p *Portfolio) ApplyFill(symbol string, side cdom.Direction, qty, price, fee float64) error {
	if qty <= 0 || price <= 0 {
		return fmt.Errorf("event: 非法成交 qty=%v price=%v", qty, price)
	}
	switch side {
	case cdom.DirectionLong:
		cost := price*qty + fee
		if cost > p.cash+1e-9 {
			return fmt.Errorf("event: 现金不足：需要 %.2f，可用 %.2f", cost, p.cash)
		}
		p.cash -= cost
		h, ok := p.holds[symbol]
		if !ok {
			h = &holding{}
			p.holds[symbol] = h
		}
		total := h.qty + qty
		if total > 1e-9 {
			h.avgCost = (h.avgCost*h.qty + price*qty) / total
		} else {
			h.avgCost = price
		}
		h.qty = total
		h.today += qty
		return nil
	case cdom.DirectionClose:
		h, ok := p.holds[symbol]
		if !ok {
			return fmt.Errorf("event: 平仓标的不存在：%s", symbol)
		}
		sellable := h.qty - h.today
		if qty > sellable+1e-9 {
			return fmt.Errorf("event: T+1 约束：%s 可卖 %.0f，请求卖 %.0f", symbol, sellable, qty)
		}
		proceeds := price*qty - fee
		p.cash += proceeds
		h.qty -= qty
		if math.Abs(h.qty) < 1e-8 {
			delete(p.holds, symbol)
		}
		return nil
	default:
		return fmt.Errorf("event: K1 组合状态机不支持方向 %q（仅 long/close）", side)
	}
}

// RollDay 在日终把「当日买入」变成「次日可卖」（T+1）。
func (p *Portfolio) RollDay() {
	for _, h := range p.holds {
		h.today = 0
	}
}

// MarkToMarket 用给定价格表对组合估值，返回 (持仓市值, 总权益)。
//
// 遍历顺序显式排序：浮点加法不满足结合律，换序会差最后几位，破坏逐位可重放
// （仓库 P1-14）。缺价的持仓按 `avgCost` 估值（保守），并在返回值里保持确定。
func (p *Portfolio) MarkToMarket(prices map[string]float64) (positionsValue, totalValue float64) {
	for _, sym := range p.Symbols() {
		h := p.holds[sym]
		price, ok := prices[sym]
		if !ok || price <= 0 {
			price = h.avgCost
		}
		positionsValue += h.qty * price
	}
	return positionsValue, p.cash + positionsValue
}
