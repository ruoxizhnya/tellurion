// Package backtest provides the backtesting engine for quantitative trading strategies.
package tracker

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/fees"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/portfolio"
	"tellurion/pkg/settlement"
)

import "tellurion/pkg/domain"

// Tracker maintains portfolio state during a backtest run.
type Tracker struct {
	mu sync.RWMutex

	// Portfolio state
	cash        float64
	positions   map[string]*domain.Position
	initialCash float64

	// History
	portfolioValues []cdom.PortfolioValue
	trades          []cdom.Trade
	equityCurve     []cdom.PortfolioValue

	// asOf 是回测的「今天」——引擎推进到哪个交易日，这里就是哪天。
	//
	// P1-12：从前 GetPortfolio 里写的是 time.Now()，于是策略判断调仓日时
	// 拿到的是墙钟时间。后果是 weekly / monthly 回测的成交取决于你周几跑
	// ——同一份代码周一跑有信号、周四跑零成交，回测不可复现。
	// 回测里根本不该有墙钟：一切时间都来自被回放的日期序列。
	asOf time.Time

	// Configuration
	commissionRate   float64
	slippageRate     float64
	liquidityFactor  float64 // fraction of prev day volume used for partial fill threshold
	shortSellingRate float64 // annual securities lending rate accrued daily on short positions

	// Trading rules (loaded from config)
	trading contracts.TradingConfig

	// Order log for tracking all orders
	orderLog *OrderLog

	// stockNames maps symbol -> display name, used to detect risk-warning
	// (ST-family) stocks for the daily buy cap (AUD-22). The engine
	// refreshes it once per trading day, because risk-warning status is
	// not static — a stock can be placed under or released from a warning
	// at any time, so a table set once at construction would apply
	// today's ST list to a 2015 backtest.
	//
	// It is a table rather than a per-call argument because there are TWO
	// order entry points — ExecuteTrade and ApplyTrade — and the
	// PRODUCTION path is ApplyTrade (NewEngine always installs an
	// execution service, so executeViaExecutionService wins whenever the
	// direction is not Hold). Threading a name through only ExecuteTrade
	// would have produced a guard that is green in unit tests and inert in
	// production; see docs/TASKS.md AUD-22.
	stockNames map[string]string

	// dailyRWBuy is the number of shares of each risk-warning stock bought
	// on dailyRWBuyDay. Reset when the trade date moves to another day.
	// Guarded by mu.
	dailyRWBuy    map[string]float64
	dailyRWBuyDay time.Time

	// fillObserver 是**成交落账之后**的只读观察点（V-35.P3 换手记账接线）。
	//
	// 为什么挂在 Tracker 而不是引擎的成交调用点：开仓（ExecuteTrade /
	// ApplyTrade）、平仓（ClosePosition 委托 ExecuteTrade）、止损、exec-algo
	// 子单、摘牌强平、尾部强平一共有 8 个调用点，写在外面迟早漏一个；而
	// 「已记进 t.trades 的成交」只有 ExecuteTrade / ApplyTrade 两个落账点。
	// 挂在落账点之后，换手记账的事实与结果里的 trades 同源。
	//
	// 观察器在 t.mu 写锁内调用：run 内日循环单线程，观察器不得回调 Tracker
	// （否则自锁）。nil = 不观察（零行为变化）。
	fillObserver FillObserver

	logger zerolog.Logger
}

// Fill 是一笔**已落账**成交的只读快照。
//
// 只给记账/审计用，不参与撮合与持仓计算：Quantity/Price 是最终成交值
// （T+1 部分成交后已按实际数量改写），Side 按成交方向与开平仓语义给出
// buy/sell —— 平多头是 sell，平空头是 buy（不是按「平仓」一律记 sell）。
type Fill struct {
	Symbol   string
	Side     string // "buy" | "sell"
	Quantity float64
	Price    float64
	FilledAt time.Time
}

// FillObserver 在成交落账之后收到事实。不得回调 Tracker（调用点在写锁内）。
type FillObserver func(Fill)

// SetFillObserver 设置成交观察器（装配期一次性；nil = 不观察）。
func (t *Tracker) SetFillObserver(obs FillObserver) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.fillObserver = obs
}

// fillSide 把撮合方向折成记账侧方向。
//
// 平仓要按被平仓位的多空来定：平多头是卖出（印花税适用），平空头是买入
// （回补，不缴印花税）—— 与两个落账点各自的费用分支同一口径。仓位不存在
// 时按 sell 记：两个落账点都会在仓位缺失时返回错误、不会走到观察器。
func fillSide(direction cdom.Direction, pos *domain.Position) string {
	switch direction {
	case cdom.DirectionLong:
		return "buy"
	case cdom.DirectionShort:
		return "sell"
	case cdom.DirectionClose:
		if pos != nil && pos.Quantity < 0 {
			return "buy"
		}
		return "sell"
	default:
		return ""
	}
}

// notifyFill 把已落账成交交给观察器（调用方必须已持有写锁）。
func (t *Tracker) notifyFill(trade cdom.Trade, side string) {
	if t.fillObserver == nil || side == "" {
		return
	}
	t.fillObserver(Fill{
		Symbol:   trade.Symbol,
		Side:     side,
		Quantity: trade.Quantity,
		Price:    trade.Price,
		FilledAt: trade.Timestamp,
	})
}

// NewTracker creates a new portfolio tracker.
func NewTracker(initialCapital, commissionRate, slippageRate float64, trading contracts.TradingConfig, logger zerolog.Logger) *Tracker {
	// Use defaults if trading config is empty
	if trading.StampTaxRate == 0 {
		trading = contracts.DefaultTradingConfig()
	}

	return &Tracker{
		cash:             initialCapital,
		initialCash:      initialCapital,
		positions:        make(map[string]*domain.Position),
		commissionRate:   commissionRate,
		slippageRate:     slippageRate,
		liquidityFactor:  0.1, // default: 10% of prev day volume
		shortSellingRate: contracts.DefaultShortSellingRate,
		trading:          trading,
		orderLog:         &OrderLog{},
		logger:           logger.With().Str("component", "tracker").Logger(),
	}
}

// GetCash returns the current cash balance.
func (t *Tracker) GetCash() float64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cash
}

// SetShortSellingRate overrides the annual securities lending rate
// used to accrue daily interest on short positions in AdvanceDay.
// Pass 0 to disable short-selling cost accrual. The rate is expressed
// as a fraction (e.g. 0.106 for 10.6%/year) and converted to a daily
// rate using TradingDaysPerYear (252).
func (t *Tracker) SetShortSellingRate(rate float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.shortSellingRate = rate
}

// GetShortSellingRate returns the configured annual securities lending rate.
func (t *Tracker) GetShortSellingRate() float64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.shortSellingRate
}

// feeSchedule returns the tracker's fee configuration as a fees.AShareFees
// struct, for use with portfolio.ComputeFees (S7-P1-1). This bridges the
// flat Tracker fields (commissionRate + trading.*) to the shared fee-
// calculation primitive, ensuring tracker and mock_trader can never drift
// on the commission/transfer/stamp formula.
//
// AUD-20 (ODR-065): asOf is the TRADE DATE, and it selects the stamp-tax
// rate in force on that day. Reading t.trading.StampTaxRate directly (as
// this method used to) charges the post-2023-08-28 rate to every sell in
// the window, which UNDERSTATES cost — and therefore OVERSTATES return —
// for every sell before the cut. Pass the trade's own timestamp; do NOT
// pass time.Now() (see the asOf field comment above: a backtest has no
// wall clock, and mixing one in is exactly the P1-12 defect).
//
// Callers must already hold t.mu (Lock or RLock) — this method is lock-free
// to avoid reentrant RLock deadlock (Go's sync.RWMutex is NOT reentrant).
func (t *Tracker) feeSchedule(asOf time.Time) fees.AShareFees {
	return fees.AShareFees{
		CommissionRate: t.commissionRate,
		// Date-segmented: 0.1% before 2023-08-28, 0.05% on/after it.
		StampTaxRate:    fees.StampTaxRateFor(asOf, t.trading.StampTaxRate, t.trading.StampTaxRateBefore),
		TransferFeeRate: t.trading.TransferFeeRate,
		MinCommission:   t.trading.MinCommission,
		SlippageRate:    t.slippageRate,
	}
}

// SetStockNames replaces the symbol -> display-name table used for
// risk-warning (ST-family) detection (AUD-22).
//
// engine_daily.go calls this once per trading day with that day's stock
// metadata. It is the ONLY place that populates the table, and the
// end-to-end test TestEngine_RiskWarningDailyBuyCap_ProductionPath pins
// that wiring — a table nobody fills in would make the cap a silent
// no-op, which is exactly the failure mode AUD-14 and AUD-35 were about.
//
// Passing nil or an empty map is legal and means "no names known"; in
// that state no risk-warning cap is applied. That is a deliberate
// fail-OPEN choice (an unknown name must not block legitimate trading),
// and it is why an unknown name at buy time is logged — see
// enforceRiskWarningDailyBuy.
func (t *Tracker) SetStockNames(names map[string]string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stockNames = names
}

// enforceRiskWarningDailyBuy applies the per-investor daily cumulative
// buy cap for risk-warning stocks and records the fill when it passes.
//
// Regulatory basis (rule text verified 2026-09-22, see
// pkg/marketdata/riskwarning.go for the citations):
//
//	沪深主板/创业板  50 万股   沪 4.4.10 / 深 4.5.4
//	北交所           20 万股   北 4.5.4（2026-08-31 起施行）
//	科创板           不适用    沪 6.14 科创板 ST 不进风险警示板
//
// 口径：委托买入 + 当日已买入 + 已申报未成交未撤销 ≤ 上限；
// 普通账户与信用账户合并计算。例外：回购、5% 以上股东按已披露计划增持 —
// 本函数不区分委托来源，故对例外情形会**多拦**，这是刻意的保守方向。
//
// Buy side only: the cap is on 买入, and a short is an opening sale.
// Non-positive quantities and non-risk-warning names are no-ops.
//
// Callers must hold t.mu (Lock).
func (t *Tracker) enforceRiskWarningDailyBuy(symbol string, qty float64, asOf time.Time) error {
	if qty <= 0 {
		return nil
	}
	name, known := t.stockNames[symbol]
	if !known || name == "" {
		// Fail open, but loudly: an unpopulated table means the engine
		// forgot to call SetStockNames, and an empty name means getStock
		// failed for this symbol (the key is present but carries a zero
		// Stock). Silence here would look identical to "no risk warnings
		// in this backtest", which is the one thing we must not confuse
		// it with.
		t.logger.Warn().
			Str("symbol", symbol).
			Msg("risk-warning daily buy cap not evaluated: stock name unknown " +
				"(SetStockNames not populated, or getStock failed for this symbol)")
		return nil
	}
	if !marketdata.IsRiskWarningName(name) {
		return nil
	}
	capShares := marketdata.RiskWarningDailyBuyCap(symbol)
	if capShares <= 0 {
		return nil
	}

	// Reset the accumulator when the trading day changes. Trades are
	// expected in non-decreasing date order (the engine advances one day
	// at a time); an out-of-order earlier date would restart the counter,
	// which is conservative in neither direction but cannot happen on the
	// engine's path.
	day := asOf.Truncate(24 * time.Hour)
	if !day.Equal(t.dailyRWBuyDay) {
		t.dailyRWBuy = nil
		t.dailyRWBuyDay = day
	}
	if t.dailyRWBuy == nil {
		t.dailyRWBuy = make(map[string]float64)
	}

	already := t.dailyRWBuy[symbol]
	if already+qty > capShares {
		return fmt.Errorf(
			"risk-warning daily buy cap exceeded for %s (%s): already bought %.0f today, "+
				"order for %.0f would total %.0f, cap is %.0f shares/day",
			symbol, name, already, qty, already+qty, capShares)
	}
	t.dailyRWBuy[symbol] = already + qty
	return nil
}

// GetPosition returns a copy of the position for a symbol.
func (t *Tracker) GetPosition(symbol string) (*domain.Position, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	pos, exists := t.positions[symbol]
	if !exists {
		return nil, false
	}
	// 返回深拷贝：Metadata map 也是新的，调用方改它不会写回 tracker。
	copy := pos.Clone()
	return &copy, true
}

// GetAllPositions returns all current positions.
func (t *Tracker) GetAllPositions() map[string]domain.Position {
	t.mu.RLock()
	defer t.mu.RUnlock()
	result := make(map[string]domain.Position)
	for sym, pos := range t.positions {
		result[sym] = pos.Clone()
	}
	return result
}

// GetPortfolioValue calculates the total portfolio value at current prices.
func (t *Tracker) GetPortfolioValue(prices map[string]float64) float64 {
	t.mu.RLock()
	defer t.mu.RUnlock()

	totalValue := t.cash
	for _, sym := range sortedKeys(t.positions) {
		pos := t.positions[sym]
		if price, ok := prices[sym]; ok {
			pos.MarketValue = pos.Quantity * price
			pos.CurrentPrice = price
			pos.UnrealizedPnL = (price - pos.AvgCost) * pos.Quantity
			totalValue += pos.MarketValue
		}
	}
	return totalValue
}

// OrderExecutionOpts holds options for trade execution.
type OrderExecutionOpts struct {
	OrderType  domain.OrderType
	LimitPrice float64
	DayBar     *domain.OHLCV // today's OHLCV bar (needed for limit order fill check)
}

// ExecuteTrade executes a trade and returns the trade record.
// opts may be nil (defaults to market order at given price).
func (t *Tracker) ExecuteTrade(symbol string, direction cdom.Direction, quantity float64, price float64, timestamp time.Time, opts *OrderExecutionOpts) (*cdom.Trade, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	orderType := domain.OrderTypeMarket
	limitPrice := price
	var dayBar *domain.OHLCV
	if opts != nil {
		orderType = opts.OrderType
		limitPrice = opts.LimitPrice
		dayBar = opts.DayBar
	}

	// --- Limit order fill check ---
	filledQty := quantity
	executionPrice := price
	orderStatus := "filled"

	if orderType == domain.OrderTypeLimit && dayBar != nil {
		limitFilled := false
		if direction == cdom.DirectionLong {
			// Buy limit: fills if price dropped to or below limit
			if dayBar.Low <= limitPrice {
				limitFilled = true
				executionPrice = min(limitPrice, dayBar.Close)
			}
		} else if direction == cdom.DirectionShort {
			// Sell limit: fills if price rose to or above limit
			if dayBar.High >= limitPrice {
				limitFilled = true
				executionPrice = max(limitPrice, dayBar.Close)
			}
		}
		if !limitFilled {
			// Expired — record order and return
			order := domain.Order{
				ID:         uuid.New().String(),
				Symbol:     symbol,
				Direction:  direction,
				OrderType:  orderType,
				Quantity:   quantity,
				LimitPrice: limitPrice,
				Timestamp:  timestamp,
				FilledQty:  0,
				FillPrice:  0,
				Status:     "expired",
			}
			t.orderLog.Record(order)
			return nil, fmt.Errorf("limit order expired: %s %s @ %.4f (day low=%.4f high=%.4f)",
				direction, symbol, limitPrice, dayBar.Low, dayBar.High)
		}
	}

	// --- Partial fill: liquidity check ---
	if dayBar != nil && dayBar.Volume > 0 {
		maxLiquidity := dayBar.Volume * t.liquidityFactor
		if filledQty > maxLiquidity {
			filledQty = maxLiquidity
			orderStatus = "partial"
			t.logger.Info().
				Str("symbol", symbol).
				Float64("requested", quantity).
				Float64("filled", filledQty).
				Float64("max_liquidity", maxLiquidity).
				Msg("Partial fill: liquidity constraint")
		}
	}

	// --- Apply slippage (for market orders only; limit orders use LimitPrice) ---
	if orderType != domain.OrderTypeLimit {
		switch direction {
		case cdom.DirectionLong:
			executionPrice = price * (1 + t.slippageRate)
		case cdom.DirectionShort:
			executionPrice = price * (1 - t.slippageRate)
		case cdom.DirectionClose:
			if pos, exists := t.positions[symbol]; exists {
				if pos.Quantity > 0 {
					executionPrice = price * (1 - t.slippageRate)
				} else {
					executionPrice = price * (1 + t.slippageRate)
				}
			}
		}
	}

	tradeValue := filledQty * executionPrice
	// S7-P1-1: delegate fee math to the shared primitive. Stamp tax
	// applies on the sell side: closing long (DirectionClose) and opening
	// short (DirectionShort). A-share stamp tax is sell-side-only and
	// date-segmented (0.1% before 2023-08-28, 0.05% since) — the rate is
	// resolved per trade in feeSchedule, not hard-coded here.
	isSell := direction == cdom.DirectionClose || direction == cdom.DirectionShort
	fb := portfolio.ComputeFees(tradeValue, isSell, t.feeSchedule(timestamp))

	trade := &cdom.Trade{
		ID:          uuid.New().String(),
		Symbol:      symbol,
		Direction:   direction,
		Quantity:    filledQty,
		FilledQty:   filledQty,
		Price:       executionPrice,
		Commission:  fb.Commission,
		TransferFee: fb.TransferFee,
		StampTax:    fb.StampTax,
		Timestamp:   timestamp,
		PendingQty:  quantity - filledQty, // track unfilled portion
	}

	// 撮合已定、落账前先定记账侧方向：后面的 Close 分支会把仓位删掉，
	// 事后再看 t.positions 就分不清平的是多还是空。
	side := fillSide(direction, t.positions[symbol])

	switch direction {
	case cdom.DirectionLong:
		// Cost includes commission + transfer fee (stamp tax does not apply to buy)
		cost := tradeValue + fb.Total()
		if cost > t.cash {
			return nil, fmt.Errorf("insufficient cash: required %.2f, available %.2f", cost, t.cash)
		}
		// AUD-22: per-investor daily cumulative buy cap for risk-warning
		// stocks. Checked before any state mutation so a rejected order
		// leaves the portfolio and the cash balance untouched.
		if err := t.enforceRiskWarningDailyBuy(symbol, filledQty, timestamp); err != nil {
			return nil, err
		}
		t.cash -= cost

		tradeDate := timestamp.Truncate(24 * time.Hour)

		if existing, exists := t.positions[symbol]; exists {
			totalQty := existing.Quantity + filledQty
			if settlement.IsFlat(totalQty) {
				// S7-P0-17 (ODR-043): the buy exactly offsets an existing
				// short (e.g. short 100 + buy 100 = flat). Delete the
				// position so a later close returns "position not found"
				// instead of the confusing "cannot close position: quantity
				// is zero", and so AvgCost isn't computed as NaN from the
				// divide-by-zero below. Only the DirectionClose branch
				// previously had this cleanup.
				delete(t.positions, symbol)
			} else {
				// Update average cost
				existing.AvgCost = (existing.AvgCost*existing.Quantity + executionPrice*filledQty) / totalQty
				existing.Quantity = totalQty
				existing.EntryDate = timestamp

				// T+1 tracking: if new trading day, reset today's qty (yesterday's already set by AdvanceDay)
				lastBuyDate := existing.BuyDate.Truncate(24 * time.Hour)
				if !lastBuyDate.Equal(tradeDate) {
					// New trading day: today's qty starts fresh (yesterday's carry already in QuantityYesterday)
					existing.QuantityToday = 0
				}
				existing.QuantityToday += filledQty
				existing.BuyDate = timestamp
			}
		} else {
			t.positions[symbol] = &domain.Position{
				Symbol:            symbol,
				Quantity:          filledQty,
				AvgCost:           executionPrice,
				EntryDate:         timestamp,
				BuyDate:           timestamp,
				QuantityToday:     filledQty, // newly bought, not sellable until T+1
				QuantityYesterday: 0,
			}
		}

	case cdom.DirectionShort:
		// Short selling: receive cash, owe shares (commission + transfer fee deducted)
		proceeds := tradeValue - fb.Total()
		t.cash += proceeds

		if existing, exists := t.positions[symbol]; exists {
			existing.Quantity -= filledQty
			if settlement.IsFlat(existing.Quantity) {
				// S7-P0-17 (ODR-043): the short exactly offsets an existing
				// long (e.g. long 100 + short 100 = flat). Delete the ghost
				// position; see the matching guard in DirectionLong above.
				delete(t.positions, symbol)
			}
		} else {
			t.positions[symbol] = &domain.Position{
				Symbol:    symbol,
				Quantity:  -filledQty, // negative for short
				AvgCost:   executionPrice,
				EntryDate: timestamp,
			}
		}

	case cdom.DirectionClose:
		if pos, exists := t.positions[symbol]; exists {
			closeQty := abs(pos.Quantity)
			if closeQty <= 0 {
				return nil, fmt.Errorf("cannot close position: quantity is zero")
			}

			if pos.Quantity > 0 {
				// Closing long position — enforce T+1 settlement (A-share rule)
				tradeDate := timestamp.Truncate(24 * time.Hour)
				buyDate := pos.BuyDate.Truncate(24 * time.Hour)

				// If BuyDate is today AND no carryover from previous days, all shares bought today — T+1 violation
				// Note: if BuyDate == today but QuantityYesterday > 0, we have sellable shares from a prior position
				if buyDate.Equal(tradeDate) && pos.QuantityYesterday == 0 {
					t.logger.Warn().
						Str("symbol", symbol).
						Float64("attempted_sell", quantity).
						Float64("can_sell", 0).
						Time("trade_date", timestamp).
						Msg("T+1 violation: attempted to sell shares bought today")
					return nil, fmt.Errorf("T+1 settlement violation: cannot sell shares bought on %s (today: %s)", buyDate.Format("2006-01-02"), tradeDate.Format("2006-01-02"))
				}

				// canSell = QuantityYesterday (shares from previous days that can be sold today)
				// QuantityToday shares cannot be sold today (T+1 rule)
				canSell := pos.QuantityYesterday

				// actualQty = min(canSell, requested, position_size)
				actualQty := min(canSell, min(quantity, closeQty))
				if actualQty <= 0 {
					return nil, fmt.Errorf("T+1 settlement violation: no shares available to sell (all bought today)")
				}

				if actualQty < quantity {
					t.logger.Warn().
						Str("symbol", symbol).
						Float64("attempted_sell", quantity).
						Float64("actual_sell", actualQty).
						Float64("can_sell", canSell).
						Time("timestamp", timestamp).
						Msg("T+1 partial fill: reducing sell quantity to sellable shares")
				}

				// Recalculate commission, transfer fee, and stamp tax based on actualQty.
				// S7-P1-1: closing long is a sell-side transaction (stamp tax applies).
				actualTradeValue := actualQty * executionPrice
				actualFb := portfolio.ComputeFees(actualTradeValue, true, t.feeSchedule(timestamp))

				// Update trade record
				trade.Quantity = actualQty
				trade.Commission = actualFb.Commission
				trade.TransferFee = actualFb.TransferFee
				trade.StampTax = actualFb.StampTax

				// Update yesterday qty
				pos.QuantityYesterday -= actualQty

				// Closing long: apply stamp tax (date-segmented, see
				// feeSchedule) + commission, calculate PnL
				pnl := (executionPrice - pos.AvgCost) * actualQty
				pos.RealizedPnL += pnl - actualFb.Commission - actualFb.StampTax
				t.cash += actualQty*executionPrice - actualFb.Total()
				pos.Quantity -= actualQty
			} else {
				// Closing short position — no T+1 restriction
				actualQty := min(quantity, closeQty)
				if actualQty <= 0 {
					return nil, fmt.Errorf("cannot close position: quantity is zero")
				}
				// S7-P1-1: closing short is a buy-back (no stamp tax).
				actualTradeValue := actualQty * executionPrice
				actualFb := portfolio.ComputeFees(actualTradeValue, false, t.feeSchedule(timestamp))

				// Update trade record with actual values
				trade.Quantity = actualQty
				trade.Commission = actualFb.Commission
				trade.TransferFee = actualFb.TransferFee
				// No stamp tax for short close (stamp tax only on sell of long positions)

				pnl := (pos.AvgCost - executionPrice) * actualQty
				pos.RealizedPnL += pnl - actualFb.Commission - actualFb.TransferFee
				t.cash += actualQty*executionPrice - actualFb.Commission - actualFb.TransferFee
				pos.Quantity += actualQty
			}

			// Remove position if fully closed
			if settlement.IsFlat(pos.Quantity) {
				delete(t.positions, symbol)
			}
		} else {
			return nil, fmt.Errorf("position not found for symbol %s", symbol)
		}
	}

	// Update position market value and unrealized PnL
	if pos, exists := t.positions[symbol]; exists {
		pos.MarketValue = abs(pos.Quantity) * price
		pos.CurrentPrice = price
		pos.UnrealizedPnL = (price - pos.AvgCost) * pos.Quantity
	}

	t.trades = append(t.trades, *trade)

	// V-35.P3：成交已落账（持仓/现金/成交列表都已更新）⇒ 交给观察器记账。
	t.notifyFill(*trade, side)

	// Record order in order log
	order := domain.Order{
		ID:         uuid.New().String(),
		Symbol:     symbol,
		Direction:  direction,
		OrderType:  orderType,
		Quantity:   quantity,
		LimitPrice: limitPrice,
		Timestamp:  timestamp,
		FilledQty:  filledQty,
		FillPrice:  executionPrice,
		Status:     orderStatus,
	}
	t.orderLog.Record(order)

	t.logger.Debug().
		Str("symbol", symbol).
		Str("direction", string(direction)).
		Str("order_type", string(orderType)).
		Float64("filled_qty", filledQty).
		Float64("price", executionPrice).
		Float64("commission", fb.Commission).
		Str("status", orderStatus).
		Time("timestamp", timestamp).
		Msg("Trade executed")

	return trade, nil
}

// ApplyTrade applies a pre-computed trade (from ExecutionService) to the portfolio.
// Unlike ExecuteTrade which calculates slippage/commission internally, ApplyTrade
// uses the trade's already-computed Price. This enables pluggable execution
// models via ExecutionService.
//
// REV-07: FEES are NOT taken from the trade — they are recomputed here via
// portfolio.ComputeFees and written back onto the trade, exactly like the
// Close branch below and ExecuteTrade do. The ExecutionService only sets
// Commission (its own formula), leaving TransferFee/StampTax at zero; taking
// that at face value made the production path (NewEngine always installs an
// execution service) fee-free on transfer fees and stamp tax, while the
// in-memory path charged them in full — backtest returns were systematically
// overstated. Cash direction is unchanged (buy pays / short-open receives);
// only the fees are now complete.
func (t *Tracker) ApplyTrade(trade cdom.Trade) (*cdom.Trade, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	symbol := trade.Symbol
	direction := trade.Direction
	quantity := trade.Quantity
	executionPrice := trade.Price
	timestamp := trade.Timestamp

	if quantity <= 0 {
		return nil, fmt.Errorf("invalid trade quantity: %f", quantity)
	}

	tradeValue := quantity * executionPrice

	// 同 ExecuteTrade：平仓分支会删仓位，方向必须在落账前定。
	side := fillSide(direction, t.positions[symbol])

	switch direction {
	case cdom.DirectionLong:
		// REV-07：买入费用经 ComputeFees 重算并覆盖 trade（isSell=false：
		// A 股印花税只卖侧收；过户费照收）。原样采信 ExecutionService 只设
		// 了 Commission 的 trade 会让过户费全免（transferFee 恒零）。
		fb := portfolio.ComputeFees(tradeValue, false, t.feeSchedule(timestamp))
		trade.Commission, trade.TransferFee, trade.StampTax = fb.Commission, fb.TransferFee, 0
		// Cost includes commission + transfer fee (stamp tax does not apply to buy)
		cost := tradeValue + fb.Total()
		if cost > t.cash {
			return nil, fmt.Errorf("insufficient cash: required %.2f, available %.2f", cost, t.cash)
		}
		// AUD-22: same cap as ExecuteTrade. This is the PRODUCTION path —
		// NewEngine always installs an execution service, so buys reach the
		// portfolio through ApplyTrade, not ExecuteTrade. Enforcing in only
		// one of the two would leave the other silently uncapped.
		if err := t.enforceRiskWarningDailyBuy(symbol, quantity, timestamp); err != nil {
			return nil, err
		}
		t.cash -= cost

		tradeDate := timestamp.Truncate(24 * time.Hour)

		if existing, exists := t.positions[symbol]; exists {
			totalQty := existing.Quantity + quantity
			if settlement.IsFlat(totalQty) {
				// S7-P0-17 (ODR-043): buy exactly offsets existing short
				// → flat. Delete to avoid ghost zero-quantity position and
				// AvgCost NaN. See ExecuteTrade for the full rationale.
				delete(t.positions, symbol)
			} else {
				// Update average cost
				existing.AvgCost = (existing.AvgCost*existing.Quantity + executionPrice*quantity) / totalQty
				existing.Quantity = totalQty
				existing.EntryDate = timestamp

				// T+1 tracking
				lastBuyDate := existing.BuyDate.Truncate(24 * time.Hour)
				if !lastBuyDate.Equal(tradeDate) {
					existing.QuantityToday = 0
				}
				existing.QuantityToday += quantity
				existing.BuyDate = timestamp
			}
		} else {
			t.positions[symbol] = &domain.Position{
				Symbol:            symbol,
				Quantity:          quantity,
				AvgCost:           executionPrice,
				EntryDate:         timestamp,
				BuyDate:           timestamp,
				QuantityToday:     quantity,
				QuantityYesterday: 0,
			}
		}

	case cdom.DirectionShort:
		// REV-07：卖空开仓是卖出侧（印花税适用）。原代码 _ = trade.StampTax
		// 直接丢弃 ⇒ 印花税全免。
		fb := portfolio.ComputeFees(tradeValue, true, t.feeSchedule(timestamp))
		trade.Commission, trade.TransferFee, trade.StampTax = fb.Commission, fb.TransferFee, fb.StampTax
		// Short selling: receive cash, owe shares
		proceeds := tradeValue - fb.Total()
		t.cash += proceeds

		if existing, exists := t.positions[symbol]; exists {
			existing.Quantity -= quantity
			if settlement.IsFlat(existing.Quantity) {
				// S7-P0-17 (ODR-043): short exactly offsets existing long
				// → flat. Delete the ghost position.
				delete(t.positions, symbol)
			}
		} else {
			t.positions[symbol] = &domain.Position{
				Symbol:    symbol,
				Quantity:  -quantity,
				AvgCost:   executionPrice,
				EntryDate: timestamp,
			}
		}

	case cdom.DirectionClose:
		if pos, exists := t.positions[symbol]; exists {
			closeQty := abs(pos.Quantity)
			if closeQty <= 0 {
				return nil, fmt.Errorf("cannot close position: quantity is zero")
			}

			if pos.Quantity > 0 {
				// Closing long position
				tradeDate := timestamp.Truncate(24 * time.Hour)
				buyDate := pos.BuyDate.Truncate(24 * time.Hour)

				if buyDate.Equal(tradeDate) && pos.QuantityYesterday == 0 {
					return nil, fmt.Errorf("T+1 settlement violation: cannot sell shares bought on %s (today: %s)", buyDate.Format("2006-01-02"), tradeDate.Format("2006-01-02"))
				}

				canSell := pos.QuantityYesterday
				actualQty := min(canSell, min(quantity, closeQty))
				if actualQty <= 0 {
					return nil, fmt.Errorf("T+1 settlement violation: no shares available to sell")
				}
				// REV-22-(5)：T+1 部分成交要有簿记——实际只卖了 actualQty，
				// trade.FilledQty/PendingQty 必须如实反映（ExecuteTrade 的
				// 开仓路径 :398 早就这么做了，Close 路径漏了）。
				trade.FilledQty = actualQty
				trade.PendingQty = 0

				actualTradeValue := actualQty * executionPrice
				// S7-P1-1: closing long is a sell-side transaction (stamp tax applies).
				actualFb := portfolio.ComputeFees(actualTradeValue, true, t.feeSchedule(timestamp))

				// Override trade values with actual
				trade.Quantity = actualQty
				trade.Commission = actualFb.Commission
				trade.TransferFee = actualFb.TransferFee
				trade.StampTax = actualFb.StampTax

				pos.QuantityYesterday -= actualQty
				pnl := (executionPrice - pos.AvgCost) * actualQty
				pos.RealizedPnL += pnl - actualFb.Commission - actualFb.StampTax
				t.cash += actualQty*executionPrice - actualFb.Total()
				pos.Quantity -= actualQty
			} else {
				// Closing short position
				actualQty := min(quantity, closeQty)
				if actualQty <= 0 {
					return nil, fmt.Errorf("cannot close position: quantity is zero")
				}
				// REV-22-(5)：同上，空头回补的簿记（对齐开仓路径）。
				trade.FilledQty = actualQty
				trade.PendingQty = 0
				// S7-P1-1: closing short is a buy-back (no stamp tax).
				actualTradeValue := actualQty * executionPrice
				actualFb := portfolio.ComputeFees(actualTradeValue, false, t.feeSchedule(timestamp))

				trade.Quantity = actualQty
				trade.Commission = actualFb.Commission
				trade.TransferFee = actualFb.TransferFee

				pnl := (pos.AvgCost - executionPrice) * actualQty
				pos.RealizedPnL += pnl - actualFb.Commission - actualFb.TransferFee
				t.cash += actualQty*executionPrice - actualFb.Commission - actualFb.TransferFee
				pos.Quantity += actualQty
			}

			if settlement.IsFlat(pos.Quantity) {
				delete(t.positions, symbol)
			}
		} else {
			return nil, fmt.Errorf("position not found for symbol %s", symbol)
		}
	}

	// Update position market value
	if pos, exists := t.positions[symbol]; exists {
		pos.MarketValue = abs(pos.Quantity) * executionPrice
		pos.CurrentPrice = executionPrice
		pos.UnrealizedPnL = (executionPrice - pos.AvgCost) * pos.Quantity
	}

	t.trades = append(t.trades, trade)

	// V-35.P3：成交已落账 ⇒ 交给观察器记账（生产路径走这里：NewEngine
	// 恒装执行服务，开仓/平仓经 ApplyTrade）。
	t.notifyFill(trade, side)

	t.logger.Debug().
		Str("symbol", symbol).
		Str("direction", string(direction)).
		Float64("qty", quantity).
		Float64("price", executionPrice).
		Float64("commission", trade.Commission).
		Float64("transfer_fee", trade.TransferFee).
		Float64("stamp_tax", trade.StampTax).
		Time("timestamp", timestamp).
		Msg("Trade applied")

	return &trade, nil
}

// ProcessDividend credits cash when a dividend is paid for a held position.
// divAmt is the cash dividend per share (e.g. 0.10 means 0.10 CNY per share).
// The credit is: position.Quantity * dividend.DivAmt
// For long positions only; short positions are liabilities (no dividend paid to holder).
func (t *Tracker) ProcessDividend(symbol string, dividend domain.Dividend) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	pos, exists := t.positions[symbol]
	if !exists || pos.Quantity <= 0 {
		return nil
	}

	dividendCredit := pos.Quantity * dividend.DivAmt
	t.cash += dividendCredit

	// AD-6：PayDate 是 `*time.Time`（nil = 方案未实施，还没定派息日）。
	// nil 时不写这个字段，而不是用零时刻冒充 0001-01-01。
	event := t.logger.Info().
		Str("symbol", symbol).
		Float64("quantity", pos.Quantity).
		Float64("div_amt", dividend.DivAmt).
		Float64("credit", dividendCredit)
	if dividend.PayDate != nil {
		event = event.Time("pay_date", *dividend.PayDate)
	}
	event.Msg("Dividend credited to cash")

	return nil
}

func (t *Tracker) ProcessSplit(symbol string, split domain.Split) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	pos, exists := t.positions[symbol]
	if !exists || pos.Quantity <= 0 {
		return nil
	}

	oldQty := pos.Quantity
	oldCost := pos.AvgCost

	if split.StkDivRatio > 0 {
		additionalShares := oldQty * split.StkDivRatio
		pos.Quantity += additionalShares
		pos.AvgCost = (oldCost * oldQty) / pos.Quantity
		pos.QuantityToday += additionalShares
	}

	if split.CashDivRatio > 0 {
		cashCredit := oldQty * split.CashDivRatio
		t.cash += cashCredit
	}

	t.logger.Info().
		Str("symbol", symbol).
		Float64("old_qty", oldQty).
		Float64("new_qty", pos.Quantity).
		Float64("old_cost", oldCost).
		Float64("new_cost", pos.AvgCost).
		Float64("stk_div_ratio", split.StkDivRatio).
		Float64("cash_div_ratio", split.CashDivRatio).
		Msg("Stock split/dividend processed")

	return nil
}

// AdvanceDay shifts QuantityToday → QuantityYesterday at the end of each trading day.
// This implements T+1 settlement: shares bought today become sellable tomorrow.
//
// In the same pass it accrues one day of securities lending interest on every
// open short position (Quantity < 0). The daily cost is:
//
//	cost = position_value * (shortSellingRate / TradingDaysPerYear)
//
// where position_value is abs(Quantity) * CurrentPrice (falling back to AvgCost
// when CurrentPrice has not been populated). The cost is deducted from cash.
// The rate defaults to DefaultShortSellingRate (10.6%/year) and can be tuned
// via SetShortSellingRate.
func (t *Tracker) AdvanceDay(date time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.logger.Debug().
		Time("date", date).
		Msg("Advancing day for T+1 settlement")

	for sym, pos := range t.positions {
		if pos.QuantityToday > 0 {
			pos.QuantityYesterday += pos.QuantityToday
			pos.QuantityToday = 0
			t.logger.Debug().
				Str("symbol", sym).
				Float64("quantity_yesterday", pos.QuantityYesterday).
				Msg("T+1 rollover: yesterday quantity updated")
		}
	}

	// Accrue daily short-selling (securities lending) interest on open
	// short positions. The cost is deducted from cash.
	if t.shortSellingRate <= 0 {
		return
	}
	dailyRate := t.shortSellingRate / float64(contracts.TradingDaysPerYear)
	totalLendingCost := 0.0
	for sym, pos := range t.positions {
		if pos.Quantity >= 0 {
			continue
		}
		price := pos.CurrentPrice
		if price <= 0 {
			price = pos.AvgCost
		}
		positionValue := abs(pos.Quantity) * price
		cost := positionValue * dailyRate
		t.cash -= cost
		totalLendingCost += cost
		t.logger.Debug().
			Str("symbol", sym).
			Float64("short_qty", abs(pos.Quantity)).
			Float64("position_value", positionValue).
			Float64("lending_cost", cost).
			Msg("Short-selling interest accrued")
	}
	if totalLendingCost > 0 {
		t.logger.Info().
			Time("date", date).
			Float64("total_lending_cost", totalLendingCost).
			Float64("cash_after", t.cash).
			Float64("annual_rate", t.shortSellingRate).
			Msg("Short-selling interest accrued for trading day")
	}
}

// RecordDailyValue records the portfolio value for a given day.
func (t *Tracker) RecordDailyValue(date time.Time, prices map[string]float64) cdom.PortfolioValue {
	t.mu.Lock()
	defer t.mu.Unlock()

	cash := t.cash
	positionsValue := 0.0

	// Update positions with current prices
	//
	// REV-22-(4)：当日取不到价（停牌摘牌缺口 / pricesCache 缺 symbol）时，
	// 旧代码直接跳过 ⇒ 该持仓从当日权益里**无痕消失**，曲线无痕跳水。
	// 兜底 = 最后一次已知价（pos.CurrentPrice，与 forceCloseDelisted 同一
	// 模式），并用 Warn 点名——静默消失变成显式降级。
	for _, sym := range sortedKeys(t.positions) {
		pos := t.positions[sym]
		price, ok := prices[sym]
		if !ok {
			price = pos.CurrentPrice
			if price > 0 {
				t.logger.Warn().
					Time("date", date).
					Str("symbol", sym).
					Float64("stale_price", price).
					Msg("No price for held symbol today — valuing at last known price (REV-22-(4))")
			}
		}
		if price > 0 {
			pos.CurrentPrice = price
			pos.MarketValue = abs(pos.Quantity) * price
			pos.UnrealizedPnL = (price - pos.AvgCost) * pos.Quantity
			// For long positions: add market value to equity
			// For short positions: subtract market value (liability to buy back)
			if pos.Quantity > 0 {
				positionsValue += pos.MarketValue
			} else {
				positionsValue -= pos.MarketValue
			}
		}
	}

	totalValue := cash + positionsValue

	pv := cdom.PortfolioValue{
		Date:       date,
		TotalValue: totalValue,
		Cash:       cash,
		Positions:  positionsValue,
	}

	t.portfolioValues = append(t.portfolioValues, pv)
	t.equityCurve = append(t.equityCurve, pv)

	return pv
}

// DropLastRecordedOn 丢弃「最后一次记录」中日期等于 date 的条目（若存在）。
//
// REV-22-(2)：日循环含最后一天、强平后又要重记同一天——不先丢旧条目，
// 权益曲线末日就有两个观测（Sharpe/波动率多计一个点）。返回是否真的丢过。
func (t *Tracker) DropLastRecordedOn(date time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	day := date.Truncate(24 * time.Hour)
	dropped := false
	if n := len(t.portfolioValues); n > 0 && t.portfolioValues[n-1].Date.Truncate(24*time.Hour).Equal(day) {
		t.portfolioValues = t.portfolioValues[:n-1]
		dropped = true
	}
	if n := len(t.equityCurve); n > 0 && t.equityCurve[n-1].Date.Truncate(24*time.Hour).Equal(day) {
		t.equityCurve = t.equityCurve[:n-1]
	}
	return dropped
}

// GetPortfolioValues returns all recorded portfolio values.
func (t *Tracker) GetPortfolioValues() []cdom.PortfolioValue {
	t.mu.RLock()
	defer t.mu.RUnlock()
	result := make([]cdom.PortfolioValue, len(t.portfolioValues))
	copy(result, t.portfolioValues)
	return result
}

// GetTrades returns all executed trades.
func (t *Tracker) GetTrades() []cdom.Trade {
	t.mu.RLock()
	defer t.mu.RUnlock()
	result := make([]cdom.Trade, len(t.trades))
	copy(result, t.trades)
	return result
}

// GetEquityCurve returns the equity curve.
func (t *Tracker) GetEquityCurve() []cdom.PortfolioValue {
	t.mu.RLock()
	defer t.mu.RUnlock()
	result := make([]cdom.PortfolioValue, len(t.equityCurve))
	copy(result, t.equityCurve)
	return result
}

// GetTotalValue returns the current total portfolio value.
func (t *Tracker) GetTotalValue(prices map[string]float64) float64 {
	return t.GetPortfolioValue(prices)
}

// ClosePosition closes a position for a symbol.
// No lock needed here — ExecuteTrade acquires its own write lock.
func (t *Tracker) ClosePosition(symbol string, price float64, timestamp time.Time) (*cdom.Trade, error) {
	// Read position quantity without lock (ExecuteTrade locks internally)
	t.mu.RLock()
	pos, exists := t.positions[symbol]
	t.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("position not found for symbol %s", symbol)
	}

	// ExecuteTrade acquires its own write lock — no deadlock since we release RLock first
	return t.ExecuteTrade(symbol, cdom.DirectionClose, abs(pos.Quantity), price, timestamp, nil)
}

// HasPosition checks if there is an open position for a symbol.
func (t *Tracker) HasPosition(symbol string) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	pos, exists := t.positions[symbol]
	return exists && !settlement.IsFlat(pos.Quantity)
}

// SetAsOf 告诉 tracker 回测当前处于哪一天（P1-12）。
//
// 引擎必须在每个交易日**开始**时调用，先于任何信号生成与仓位计算 ——
// 否则策略看到的还是昨天的日期，调仓日判断会整体错一位。
func (t *Tracker) SetAsOf(date time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.asOf = date
}

// AsOf 返回回测的当前日期，未设置则返回零值。
func (t *Tracker) AsOf() time.Time {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.asOf
}

// GetPortfolio returns a snapshot of the current portfolio state.
func (t *Tracker) GetPortfolio(prices map[string]float64) *domain.Portfolio {
	t.mu.RLock()
	defer t.mu.RUnlock()

	positions := make(map[string]domain.Position)
	for _, sym := range sortedKeys(t.positions) {
		pos := t.positions[sym]
		if price, ok := prices[sym]; ok {
			posCopy := pos.Clone()
			posCopy.CurrentPrice = price
			posCopy.MarketValue = abs(pos.Quantity) * price
			posCopy.UnrealizedPnL = (price - pos.AvgCost) * pos.Quantity
			positions[sym] = posCopy
		}
	}

	totalValue := t.cash
	for _, sym := range sortedKeys(positions) {
		pos := positions[sym]
		// Long positions add value, short positions are liabilities
		if pos.Quantity > 0 {
			totalValue += pos.MarketValue
		} else {
			totalValue -= pos.MarketValue
		}
	}

	// 回测里的时间只能来自被回放的日期序列（P1-12）：asOf 由引擎每交易日
	// 设置。零值意味着调用方不是回测引擎（实时撮合、手写用例等），
	// 这时才退回墙钟 —— 实时场景下「现在」确实是现在。
	asOf := t.asOf
	if asOf.IsZero() {
		asOf = time.Now()
	}

	return &domain.Portfolio{
		Cash:       t.cash,
		Positions:  positions,
		TotalValue: totalValue,
		UpdatedAt:  asOf,
	}
}

// Reset resets the tracker to initial state.
func (t *Tracker) Reset(initialCapital float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cash = initialCapital
	t.initialCash = initialCapital
	t.positions = make(map[string]*domain.Position)
	t.portfolioValues = nil
	t.trades = nil
	t.equityCurve = nil
	t.asOf = time.Time{}
}

// sortedKeys 返回 map 的键，按字典序排好。
//
// 为什么必须有它：Go 的 map 遍历顺序是随机的，而持仓求和是浮点加法 ——
// 加法不满足结合律，换一种顺序结果就差最后几位（实测 1e-10）。这点差异
// 在回测里会随复利放大，最后变成不同的成交数量。要复现一份回测，
// 所有影响数值和顺序的遍历都得先定序（P1-14）。
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Helper functions
func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
