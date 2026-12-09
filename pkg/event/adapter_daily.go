package event

// V3A-02 / R3-1（K1 完形）：日频适配器——把 MarketBar 序列适配为按日推进的事件内核 run。
//
// 本文件把「日频 bar 流 + 目标权重信号」推进成一条可重放的权益曲线与成交序列：
//   - bar 先按 (日期, 标的) 稳定排序，日序与标的序都只取决于输入集合；
//   - 每个交易日：用当日收盘价估值 → 按目标权重算目标手数 → 先卖后买生成订单 →
//     经 `Matcher`（唯一规则集）判成交 → `Portfolio` 落账 → 记权益点 → T+1 滚动；
//   - 输出含权益曲线、成交数、成交明细与逐位稳定的 SHA-256 摘要。
//
// 非目标：不复制涨跌停 / 整手 / 参与率规则（全经 `Matcher`/`tradingrule`）；不产生
// 权威指标（K3 前事件内核只作对照，ADR-044 D6）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/fees"

	"tellurion/pkg/portfolio"
	"tellurion/pkg/tradingrule"
)

// PortfolioSnapshot 是事件内核在每个交易日决策前提供给信号源的只读组合视图。
//
// 它是**副本**：信号源改它不影响内核状态。`Prices` 只含当日有可交易 bar 的
// 标的（当日收盘价）；`Positions` 是 symbol → 持仓数量（无持仓的标的不出现）。
type PortfolioSnapshot struct {
	// Date 是当前交易日（UTC 零点）。
	Date time.Time
	// Cash 是决策前的现金。
	Cash float64
	// TotalValue 是按当日收盘估值后的总权益（现金 + 持仓市值）。
	TotalValue float64
	// Positions 是 symbol → 持仓数量。
	Positions map[string]float64
	// Prices 是 symbol → 当日收盘价。
	Prices map[string]float64
}

// SignalSource 是事件内核的按日目标权重供给端口（K3 切片 A）。
//
// 语义与静态 `engine.SignalWeight` 一致：返回 map 即「当日生效的目标权重」，
// 每个标的至多一条；未出现的持仓标的按权重 0 处理（清仓，受 T+1 约束）。
// 权重必须 ∈ [0,1]，越界 / NaN / 空 symbol 一律报错——不做截断或跳过。
type SignalSource interface {
	SignalsFor(ctx context.Context, snap PortfolioSnapshot) (map[string]float64, error)
}

// staticSource 把冻结的 `engine.SignalWeight` 序列适配成按日信号源。
type staticSource struct {
	series map[string][]weightPoint
}

func (s staticSource) SignalsFor(_ context.Context, snap PortfolioSnapshot) (map[string]float64, error) {
	return activeWeights(s.series, snap.Date), nil
}

// DailyConfig 是日频适配器的输入参数。
type DailyConfig struct {
	// InitialCapital 是初始现金，必须 > 0。
	InitialCapital float64
	// Fill 是撮合层的制度参数；其 AsOf / PrevClose 会按日被适配器覆盖。
	Fill FillConfig
	// Fees 是费率表；零值字段按 contracts 的监管默认值补全。
	Fees fees.AShareFees
}

// DailyResult 是一次事件内核 run 的产出。
type DailyResult struct {
	// Equity 是逐交易日的权益点（按日期升序）。
	Equity []cdom.PortfolioValue
	// Fills 是成交笔数。
	Fills int
	// Trades 是成交明细（按发生序）。
	Trades []cdom.Trade
	// Digest 是权益曲线 + 成交序列的 SHA-256 摘要，用于逐位重放核对。
	Digest string
}

// weightPoint 是单个标的的一条目标权重（生效日 asOf）。
type weightPoint struct {
	asOf   time.Time
	weight float64
}

// RunDaily 用日频 bar 流与目标权重信号推进事件内核，产出权益曲线与成交。
//
// signals 的语义对齐 K15 `SignalWeight`：某标的的权重从其 as_of 起生效（首个
// 日期 ≥ as_of 的 bar 起算）；晚于该标的后续信号的 as_of 时被覆盖。权重 ∈ [0,1]，
// 视为组合层面的目标占比。
func RunDaily(bars []market.MarketBar, signals []cengine.SignalWeight, cfg DailyConfig) (DailyResult, error) {
	series, err := parseSignals(signals)
	if err != nil {
		return DailyResult{}, err
	}
	return runDaily(context.Background(), bars, staticSource{series: series}, cfg)
}

// RunDailyWithSource 用逐日信号源推进事件内核（K3 切片 A）。
//
// 与 RunDaily 走同一段推进实现，唯一差别是「每天的目标权重从哪来」：信号源
// 每个交易日被调用一次（按日期升序），拿到当日收盘估值后的组合快照。
// src 为 nil 直接拒绝——没有信号源时只会静默跑成一条现金曲线。
func RunDailyWithSource(ctx context.Context, bars []market.MarketBar, src SignalSource, cfg DailyConfig) (DailyResult, error) {
	if src == nil {
		return DailyResult{}, fmt.Errorf("event: RunDailyWithSource 需要非 nil 的信号源")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return runDaily(ctx, bars, src, cfg)
}

// runDaily 是两条入口共用的推进实现。
func runDaily(ctx context.Context, bars []market.MarketBar, src SignalSource, cfg DailyConfig) (DailyResult, error) {
	if cfg.InitialCapital <= 0 {
		return DailyResult{}, fmt.Errorf("event: initial_capital 必须 > 0，得到 %v", cfg.InitialCapital)
	}
	feesCfg := cfg.Fees
	feesCfg.ApplyDefaults()

	ordered := append([]market.MarketBar(nil), bars...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].TimestampUTCms() != ordered[j].TimestampUTCms() {
			return ordered[i].TimestampUTCms() < ordered[j].TimestampUTCms()
		}
		return ordered[i].Symbol() < ordered[j].Symbol()
	})

	port := NewPortfolio(cfg.InitialCapital)
	lastPrice := make(map[string]float64)
	prevClose := make(map[string]float64)

	h := sha256.New()
	var res DailyResult
	seq := uint64(0)

	for start := 0; start < len(ordered); {
		dayMs := ordered[start].TimestampUTCms()
		end := start
		for end < len(ordered) && ordered[end].TimestampUTCms() == dayMs {
			end++
		}
		dayBars := ordered[start:end]
		dayTime := time.UnixMilli(dayMs)

		closePrices := make(map[string]float64, len(dayBars))
		for _, bar := range dayBars {
			if bar.IsTradable() {
				closePrices[bar.Symbol()] = bar.Close()
				lastPrice[bar.Symbol()] = bar.Close()
			}
		}

		_, totalValue := port.MarkToMarket(lastPrice)

		snap := portfolioSnapshot(dayTime, port, closePrices, totalValue)
		active, err := src.SignalsFor(ctx, snap)
		if err != nil {
			return DailyResult{}, fmt.Errorf("event: %s 取信号失败: %w", dayTime.UTC().Format("2006-01-02"), err)
		}
		if active == nil {
			active = map[string]float64{}
		}
		if err := validateWeights(active); err != nil {
			return DailyResult{}, err
		}

		matcher := NewMatcher(FillConfig{
			PriceLimit:      cfg.Fill.PriceLimit,
			Names:           cfg.Fill.Names,
			PrevClose:       copyPrices(prevClose),
			TradeDays:       cfg.Fill.TradeDays,
			NewStockDays:    cfg.Fill.NewStockDays,
			AsOf:            dayTime,
			LiquidityFactor: cfg.Fill.LiquidityFactor,
			Cost:            cfg.Fill.Cost,
		})

		sells, buys := planOrders(port, active, closePrices, totalValue)

		apply := func(plans []orderPlan) error {
			for _, pl := range plans {
				bar, ok := findBar(dayBars, pl.symbol)
				if !ok {
					continue
				}
				seq++
				order, err := market.NewOrderEvent(
					fmt.Sprintf("evt-order-%d", seq), "evt-decision",
					pl.symbol, pl.side, pl.qty, market.Optional[float64]{},
					dayMs, dayTime, seq,
				)
				if err != nil {
					return err
				}
				fill, ok, err := matcher.Fill(order, bar)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				tradeValue := fill.Price() * fill.Quantity()
				isSell := pl.side == cdom.DirectionClose
				fb := portfolio.ComputeFees(tradeValue, isSell, feesCfg)
				if err := port.ApplyFill(pl.symbol, pl.side, fill.Quantity(), fill.Price(), fb.Total()); err != nil {
					// 报单被现金 / T+1 约束拒绝：本笔不落账（不计入成交），继续。
					continue
				}
				res.Fills++
				res.Trades = append(res.Trades, cdom.Trade{
					ID:          fmt.Sprintf("evt-trade-%d", seq),
					Symbol:      pl.symbol,
					Direction:   pl.side,
					Quantity:    fill.Quantity(),
					FilledQty:   fill.Quantity(),
					Price:       fill.Price(),
					Commission:  fb.Commission,
					TransferFee: fb.TransferFee,
					StampTax:    fb.StampTax,
					Timestamp:   dayTime,
				})
				fmt.Fprintf(h, "F|%d|%s|%s|%.6f|%.6f\n", dayMs, pl.symbol, pl.side, fill.Quantity(), fill.Price())
			}
			return nil
		}

		if err := apply(sells); err != nil {
			return DailyResult{}, err
		}
		if err := apply(buys); err != nil {
			return DailyResult{}, err
		}

		positionsValue, equity := port.MarkToMarket(lastPrice)
		res.Equity = append(res.Equity, cdom.PortfolioValue{
			Date:       dayTime,
			TotalValue: equity,
			Cash:       port.Cash(),
			Positions:  positionsValue,
		})
		fmt.Fprintf(h, "E|%d|%.6f\n", dayMs, equity)

		port.RollDay()
		for sym, c := range closePrices {
			prevClose[sym] = c
		}
		start = end
	}

	res.Digest = hex.EncodeToString(h.Sum(nil))
	return res, nil
}

// orderPlan 是一条待发委托。
type orderPlan struct {
	symbol string
	side   cdom.Direction
	qty    float64
}

// planOrders 按目标权重算目标手数，返回「先卖后买」两组委托。
//
// 先卖后买：卖出释放的现金供买入腿使用，避免「先买把现金占满、卖单无意义」的
// 伪约束。组内按 symbol 升序，确定性。
func planOrders(port *Portfolio, active map[string]float64, prices map[string]float64, totalValue float64) (sells, buys []orderPlan) {
	symbols := make([]string, 0, len(active)+len(port.Symbols()))
	seen := make(map[string]bool, len(active))
	for sym := range active {
		symbols = append(symbols, sym)
		seen[sym] = true
	}
	for _, sym := range port.Symbols() {
		if !seen[sym] {
			symbols = append(symbols, sym)
		}
	}
	sort.Strings(symbols)

	for _, sym := range symbols {
		price, ok := prices[sym]
		if !ok || price <= 0 {
			continue // 当日无 bar（停牌 / 数据缺口）：不交易
		}
		targetValue := active[sym] * totalValue
		targetQty := tradingrule.NormalizeQuantity(math.Floor(targetValue/price), sym)
		cur := port.Qty(sym)
		delta := targetQty - cur
		switch {
		case delta < 0:
			sells = append(sells, orderPlan{symbol: sym, side: cdom.DirectionClose, qty: -delta})
		case delta > 0:
			// 现金约束：买入量不得超过可负担的手数。
			afford := tradingrule.NormalizeQuantity(math.Floor(port.Cash()/price), sym)
			if delta > afford {
				delta = afford
			}
			if delta > 0 {
				buys = append(buys, orderPlan{symbol: sym, side: cdom.DirectionLong, qty: delta})
			}
		}
	}
	return sells, buys
}

// activeWeights 返回在 day 生效的目标权重（每标的一条）。
func activeWeights(series map[string][]weightPoint, day time.Time) map[string]float64 {
	out := make(map[string]float64)
	day = day.Truncate(24 * time.Hour)
	for sym, pts := range series {
		best := -1
		var bestAsOf time.Time
		for i, p := range pts {
			asOf := p.asOf.Truncate(24 * time.Hour)
			if asOf.After(day) {
				continue
			}
			if best < 0 || !asOf.Before(bestAsOf) {
				best = i
				bestAsOf = asOf
			}
		}
		if best >= 0 {
			out[sym] = pts[best].weight
		}
	}
	return out
}

// parseSignals 把 wire 形状解析为「标的 → 按 as_of 升序的权重序列」。
func parseSignals(signals []cengine.SignalWeight) (map[string][]weightPoint, error) {
	series := make(map[string][]weightPoint)
	for i, s := range signals {
		if s.Symbol == "" {
			return nil, fmt.Errorf("event: signals[%d].symbol 为空", i)
		}
		if math.IsNaN(s.Weight) || math.IsInf(s.Weight, 0) || s.Weight < 0 || s.Weight > 1 {
			return nil, fmt.Errorf("event: signals[%d] symbol=%q 的 weight=%v 不在 [0,1]", i, s.Symbol, s.Weight)
		}
		asOf, err := time.Parse("2006-01-02", s.AsOf)
		if err != nil {
			return nil, fmt.Errorf("event: signals[%d] symbol=%q 的 as_of=%q 不是 ISO 日期: %w", i, s.Symbol, s.AsOf, err)
		}
		series[s.Symbol] = append(series[s.Symbol], weightPoint{asOf: asOf, weight: s.Weight})
	}
	for sym := range series {
		pts := series[sym]
		sort.SliceStable(pts, func(a, b int) bool { return pts[a].asOf.Before(pts[b].asOf) })
		series[sym] = pts
	}
	return series, nil
}

// findBar 返回当日某标的的 bar。
func findBar(dayBars []market.MarketBar, symbol string) (market.MarketBar, bool) {
	for _, bar := range dayBars {
		if bar.Symbol() == symbol {
			return bar, true
		}
	}
	return market.MarketBar{}, false
}

// copyPrices 复制价格表（避免 Matcher 与后续 prevClose 更新共享底层 map）。
func copyPrices(in map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// portfolioSnapshot 构造当日决策前的组合快照（深拷贝，信号源改动不回流）。
func portfolioSnapshot(day time.Time, port *Portfolio, closePrices map[string]float64, totalValue float64) PortfolioSnapshot {
	positions := make(map[string]float64, len(port.holds))
	for _, sym := range port.Symbols() {
		positions[sym] = port.Qty(sym)
	}
	return PortfolioSnapshot{
		Date:       day,
		Cash:       port.Cash(),
		TotalValue: totalValue,
		Positions:  positions,
		Prices:     copyPrices(closePrices),
	}
}

// validateWeights 校验目标权重：symbol 非空、权重 ∈ [0,1] 且非 NaN/Inf。
//
// 按 symbol 升序校验，错误消息与 map 迭代序无关（同一输入两次 run 报同一条）。
func validateWeights(weights map[string]float64) error {
	symbols := make([]string, 0, len(weights))
	for sym := range weights {
		symbols = append(symbols, sym)
	}
	sort.Strings(symbols)
	for _, sym := range symbols {
		w := weights[sym]
		if sym == "" {
			return fmt.Errorf("event: 信号源的权重表含空 symbol")
		}
		if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 || w > 1 {
			return fmt.Errorf("event: 信号源 symbol=%q 的 weight=%v 不在 [0,1]", sym, w)
		}
	}
	return nil
}
