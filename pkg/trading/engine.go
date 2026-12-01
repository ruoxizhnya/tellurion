package trading

import (
	"context"
	"fmt"
	"sync"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
)

import "tellurion/pkg/domain"

// LiveEngine manages live trading execution
type LiveEngine struct {
	broker          Broker
	orderManager    *OrderManager
	positionManager *PositionManager
	dataFeed        DataFeed

	// AUD-31（2026-09-22）：这里原有一个 `portfolio *domain.Portfolio`
	// 字段，从构造之后**从未被写入过** —— 于是 GetPortfolio() 恒返回
	// 「初始资金 + 空持仓」，现金也从不随成交增减。它的唯一消费方是
	// /api/paper/* 那批从未挂载的端点（AUD-19 已整条删除）。
	// 组合状态的真实来源是 positionManager（AUD-16 起 mark-to-market
	// 会真的写回），所以这个字段连同 GetPortfolio() 一并删掉，
	// 而不是留着一个永远说谎的读数。
	config domain.ExecutionConfig

	mu      sync.RWMutex
	running bool
	stopCh  chan struct{}

	// cooldown 是 V-35.P5（E-V35-3）的冷静期状态机，与回测侧
	// （pkg/backtest 的 runContext.cooldown）用的是 `pkg/risk` 的**同一处**入口。
	//
	// nil = 本进程未接线（行为与接线前一致）。装配点缺失是已知缺口，见 risk 仓
	// docs/TASKS.md 的 RISK-V35-COOLDOWN-UNWIRED：LiveEngine 今天没有生产构造点，
	// 所以「路径已接线」不等于「生产已生效」。
	cooldown *risk.CooldownState

	// cooldownCtl 是止损成交的**判据接线**（I-V35.P1）。nil = 未接判据：
	// 止损仍走旧口径（任何一笔都触发），并通过 onError 报一次「未经判据」。
	cooldownCtl *risk.CooldownController
	// cooldownEquity 提供触发判据的**权益点值**（元）：处理这笔止损成交那一刻的
	// 账户总权益（现金 + 持仓市值），不是曲线、不是可用资金、不是初始资金。
	//
	// 用 `(float64, error)` 而不是 `float64`：取不到时必须让「判据未执行、冷却未
	// 生效」可见（走 onError），而不是返回 0 让 bps 阈值除以一个假分母。
	// nil 且已接控制器 ⇒ 每次止损都通过 onError 上报「判据未执行」，不静默。
	cooldownEquity func() (float64, error)
	// cooldownLegacyOnce 让「未接判据」只报一次，避免每个止损一条重复错误掩盖别的告警。
	cooldownLegacyOnce sync.Once

	onOrderUpdate func(order domain.Order)
	onTrade       func(trade cdom.Trade)
	onError       func(err error)
}

// Broker interface for order execution
type Broker interface {
	Connect() error
	Disconnect() error
	SubmitOrder(order domain.Order) (string, error)
	CancelOrder(orderID string) error
	GetOrderStatus(orderID string) (string, error)
	GetPositions() ([]domain.Position, error)
	// GetAccountBalance 返回**账户总权益**的点值（元）：现金 + 持仓市值。
	//
	// 这个口径是契约的一部分，不是命名巧合：冷静期判据的阈值是 `bps of equity`，
	// 用它当分母（见 `LiveCooldownWiring.Equity`）。返回「可用资金」或「昨收净资产」
	// 的实现会让同一个 3% 折成另一个亏损金额 —— 口径错了用例看不出来，只能靠这里
	// 与装配方自证。取不到就返回 error，不许用 0 顶替。
	GetAccountBalance() (float64, error)
}

// DataFeed interface for real-time market data
type DataFeed interface {
	Subscribe(symbols []string) error
	Unsubscribe(symbols []string) error
	GetQuote(symbol string) (Quote, error)
	SetCallback(callback func(Quote))
}

// Quote represents a real-time market quote.
//
// S7-P1-2 (ODR-043): Quote now lives in pkg/marketdata (the lower layer).
// This alias preserves backward compatibility for all existing `trading.Quote`
// references. The canonical definition is marketdata.Quote.
type Quote = marketdata.Quote

// NewLiveEngine creates a new live trading engine
func NewLiveEngine(
	broker Broker,
	dataFeed DataFeed,
	config domain.ExecutionConfig,
) *LiveEngine {
	return &LiveEngine{
		broker:          broker,
		dataFeed:        dataFeed,
		orderManager:    NewOrderManager(broker, config),
		positionManager: NewPositionManager(),
		config:          config,
		stopCh:          make(chan struct{}),
	}
}

// SetCallbacks sets the event callbacks
func (e *LiveEngine) SetCallbacks(
	onOrderUpdate func(order domain.Order),
	onTrade func(trade cdom.Trade),
	onError func(err error),
) {
	e.onOrderUpdate = onOrderUpdate
	e.onTrade = onTrade
	e.onError = onError
}

// Start starts the live trading engine
func (e *LiveEngine) Start(ctx context.Context, symbols []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.running {
		return fmt.Errorf("engine already running")
	}

	if err := e.broker.Connect(); err != nil {
		return fmt.Errorf("failed to connect to broker: %w", err)
	}

	positions, err := e.broker.GetPositions()
	if err != nil {
		return fmt.Errorf("failed to get positions: %w", err)
	}
	for _, pos := range positions {
		e.positionManager.UpdatePosition(pos)
	}

	e.dataFeed.SetCallback(e.handleQuote)

	if err := e.dataFeed.Subscribe(symbols); err != nil {
		return fmt.Errorf("failed to subscribe to symbols: %w", err)
	}

	e.running = true
	go e.orderManager.Run(ctx)
	go e.run(ctx)

	return nil
}

// Stop stops the live trading engine.
//
// Sprint 6 P0-2 (CQ-009): the previous implementation held e.mu across
// Unsubscribe() and Disconnect(), which are network I/O. A misbehaving
// broker or data feed could block the caller's goroutine for an
// arbitrary duration while every other LiveEngine accessor (Start,
// IsRunning, etc.) waits on the same mutex. The fix splits the
// critical section into a state-only phase (lock held) and an I/O
// phase (lock released).
func (e *LiveEngine) Stop(symbols []string) error {
	// ── Phase 1: state transition under lock ────────────────────────
	// Only flip flags and signal run-loop. Network calls live outside
	// the critical section so a slow broker can't freeze the engine.
	e.mu.Lock()
	if !e.running {
		e.mu.Unlock()
		return nil
	}
	close(e.stopCh)
	e.running = false
	e.mu.Unlock()

	// ── Phase 2: network I/O without the lock ───────────────────────
	// close(stopCh) above is sufficient to make the run() goroutine
	// exit, so we can drain broker / data feed independently of
	// engine state. If Unsubscribe fails we still attempt Disconnect
	// (best-effort teardown) and return the first error.
	var firstErr error
	if err := e.dataFeed.Unsubscribe(symbols); err != nil {
		firstErr = fmt.Errorf("failed to unsubscribe: %w", err)
	}
	if err := e.broker.Disconnect(); err != nil {
		if firstErr == nil {
			firstErr = fmt.Errorf("failed to disconnect from broker: %w", err)
		}
		// Don't shadow firstErr — both failures are reported
		// separately via log-friendly concatenation would be ideal,
		// but for now we just return the unsubscribe error if any.
	}
	return firstErr
}

// IsRunning returns whether the engine is running
func (e *LiveEngine) IsRunning() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.running
}

// AUD-31（2026-09-22）：GetPortfolio() 已删除 —— 它返回的 `e.portfolio`
// 从构造后从未被更新，是个恒假读数（「初始资金 + 空持仓」）。同时它
// 无锁返回内部指针（AUD-23），调用方既能读到半更新状态也能改写引擎组合。
// 组合的真实来源是 positionManager：
//   - 持仓：GetPositions() / GetPosition(symbol)
//   - 汇总：GetTotalMarketValue() / GetTotalUnrealizedPnL() / GetTotalRealizedPnL()
// 若将来要做实盘组合视图，应在 PositionManager 上加一个带锁的快照方法，
// 而不是恢复一个「构造时算一次」的字段。

// GetPositions returns current positions
func (e *LiveEngine) GetPositions() []domain.Position {
	return e.positionManager.GetPositions()
}

// SetCooldownState 接线冷静期（V-35.P5 / E-V35-3）。nil = 未接线（行为不变）。
//
// 必须在 Start / SubmitOrder 之前调用：运行期热替换会让「已经冷却中的标的」
// 突然放行，那不是配置变更，是一次静默绕过。
func (e *LiveEngine) SetCooldownState(cs *risk.CooldownState) {
	e.mu.Lock()
	e.cooldown = cs
	e.mu.Unlock()
}

// CooldownState 返回已接线的冷静期状态机；nil = 未接线。
func (e *LiveEngine) CooldownState() *risk.CooldownState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cooldown
}

// SetCooldownController 接线止损成交的**触发判据**（I-V35.P1）。
//
// `equity` 必须返回触发那一刻的**账户总权益点值**（现金 + 持仓市值）：判据阈值是
// bps，没有权益就折不出金额，`ObserveStopLoss` 会返回错误——这里直接拒绝装配，
// 避免上线后每次止损都报「判据不可执行」却没人改。取数失败要返回 error，不要
// 返回 0（0 会被判据当成「不可执行」，但错误原因就丢了）。
//
// 生产构造请走 `NewWiredLiveEngine`：它把状态机、落库、重启恢复与这里的接线绑成
// 一件事，缺一件即构造失败。
//
// 未接线（nil）时止损仍是「任何一笔都触发」的旧口径，且每次都会经 `onError`
// 报一次「未经判据」：不再有 `_ =` 这种把失败吞掉的写法。
func (e *LiveEngine) SetCooldownController(ctl *risk.CooldownController, equity func() (float64, error)) error {
	if ctl == nil {
		return fmt.Errorf("trading: SetCooldownController 传入 nil —— 撤判据请用 SetCooldownState(nil)，不要用 nil 控制器冒充「已接线」")
	}
	if equity == nil {
		return fmt.Errorf("trading: 冷静期判据缺少权益来源 —— bps 阈值无法折成金额")
	}
	e.mu.Lock()
	e.cooldownCtl = ctl
	e.cooldown = ctl.State()
	e.cooldownEquity = equity
	e.mu.Unlock()
	return nil
}

// CooldownController 返回已接线的判据控制器；nil = 未接判据。
func (e *LiveEngine) CooldownController() *risk.CooldownController {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cooldownCtl
}

// AdvanceCooldown 推进冷静期逻辑时钟（tick = 交易日）。
//
// 实盘没有日循环，时钟源只能是调用方（交易会话）：**每个交易日开头**调一次，
// 与回测日循环里的 `rc.advanceCooldown()` 同位置、同口径 —— 到期边界两侧才会
// 给同一个答案。未接线时返回错误而不是静默 no-op（少一道门 ≠ 这道门放行）。
func (e *LiveEngine) AdvanceCooldown(ticks int) error {
	cs := e.CooldownState()
	if cs == nil {
		return fmt.Errorf("live: 冷静期未接线，无法推进时钟（未装配不等于放行）")
	}
	return cs.Advance(ticks)
}

// SubmitOrder submits a new order through the order manager
func (e *LiveEngine) SubmitOrder(order domain.Order) (string, error) {
	// V-35.P2/P5：冷静期只挡**新开仓/加仓**；平仓/减仓走紧急通道，永不被此闸门拦下
	// （把止损锁在风控里 = 风控自己在制造风险）。
	if order.Direction == cdom.DirectionLong || order.Direction == cdom.DirectionShort {
		if cs := e.CooldownState(); cs != nil {
			key, err := cs.Key(order.Symbol, "")
			if err != nil {
				return "", fmt.Errorf("live: 冷静期键不可用（%w）—— 这道门没法判，故拒绝", err)
			}
			if err := cs.CheckOpen(key); err != nil {
				return "", err
			}
		}
	}
	return e.orderManager.SubmitOrder(order)
}

// GetOrders returns all orders
func (e *LiveEngine) GetOrders() []domain.Order {
	return e.orderManager.GetOrders()
}

// SetPriceCageValidator (P1-5, ODR-018) wires the A-share price cage
// validator and a reference-price provider into the engine. The provider
// receives the order's symbol and must return a ReferencePrice snapshot
// (best bid/ask + prev close). When set, all subsequent limit orders
// are validated before being forwarded to the broker.
func (e *LiveEngine) SetPriceCageValidator(v *CageValidator, refProvider func(symbol string) ReferencePrice) {
	e.orderManager.SetPriceCageValidator(v, refProvider)
}

// GetOrder returns a specific order by ID
func (e *LiveEngine) GetOrder(orderID string) (domain.Order, bool) {
	return e.orderManager.GetOrder(orderID)
}

// CancelOrder cancels a pending order
func (e *LiveEngine) CancelOrder(orderID string) error {
	return e.orderManager.CancelOrder(orderID)
}

// GetTrades returns all executed trades
func (e *LiveEngine) GetTrades() []cdom.Trade {
	return e.orderManager.GetTrades()
}

func (e *LiveEngine) run(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-e.stopCh:
			return
		case <-ticker.C:
			e.updatePortfolio()
		}
	}
}

func (e *LiveEngine) handleQuote(quote Quote) {
	orders := e.orderManager.GetPendingOrders()
	for i := range orders {
		order := orders[i]
		if order.Symbol != quote.Symbol {
			continue
		}
		e.tryFillOrder(&order, quote)
	}
}

// tryFillOrder evaluates whether a pending order should fill against the
// incoming quote and, if so, executes the fill at the appropriate price.
//
// P1-3 (ODR-016) — LiveEngine 限价单实现.
//
// Order-type semantics:
//
//   - Market:   fill at Ask (buy) / Bid (sell) immediately.
//   - Limit:    fill only when the market crosses the limit price.
//     Buy  → Ask <= LimitPrice
//     Sell → Bid >= LimitPrice
//     (crossing the spread, conservative for the taker side.)
//   - Stop:     a stop order. Once the market touches the stop price, it
//     becomes a market order and fills at the next available
//     price. StopBuy triggers on Ask >= StopPrice, StopSell on
//     Bid <= StopPrice.
//   - Trailing: a trailing stop. We track a high water mark (HWM) per
//     pending order. The trigger price is HWM - TrailOffset.
//     Buy  triggers when Ask <= trigger
//     Sell triggers when Bid <= trigger
//     Only meaningful for Sell/Close direction in practice but
//     the engine supports both for symmetry.
//
// The function updates the in-memory order (HWM for trailing orders,
// status transition) via the OrderManager and emits the onTrade callback
// when a fill occurs.
func (e *LiveEngine) tryFillOrder(order *domain.Order, quote Quote) {
	if order == nil {
		return
	}

	// Trailing orders require per-quote HWM bookkeeping regardless of fill.
	if order.OrderType == domain.OrderTypeTrailing {
		e.updateTrailingHWM(order, quote)
	}

	if !e.shouldFill(order, quote) {
		return
	}

	fillPrice := e.computeFillPrice(order, quote)

	trade := cdom.Trade{
		ID:         generateID(),
		Symbol:     order.Symbol,
		Direction:  order.Direction,
		Quantity:   order.Quantity,
		Price:      fillPrice,
		Commission: calculateCommission(fillPrice*order.Quantity, e.config),
		Timestamp:  quote.Timestamp,
	}

	// V-35.P5（E-V35-3）：**保护性止损成交 ⇒ 该标的进入冷静期**。
	//
	// 只看 Stop / Trailing 且方向为卖出侧：这两类是「风控把人从仓位里请出去」
	// 的动作；普通限价/市价卖单是策略主动减仓，不构成「刚出过事」。
	stopLoss := (order.OrderType == domain.OrderTypeStop || order.OrderType == domain.OrderTypeTrailing) &&
		(order.Direction == cdom.DirectionShort || order.Direction == cdom.DirectionClose)
	// I-V35.P1：判据要「这一笔的已实现盈亏」，必须用**成交前**的持仓均价算；
	// UpdateFromTrade 之后均价已并入本次成交，再算就是 0。
	avgCost := 0.0
	hasPosition := false
	if stopLoss {
		if pos, ok := e.positionManager.GetPosition(order.Symbol); ok {
			avgCost, hasPosition = pos.AvgCost, true
		}
	}

	e.orderManager.UpdateOrderStatus(order.ID, "filled")
	e.positionManager.UpdateFromTrade(trade)

	if stopLoss {
		realized := 0.0
		if hasPosition {
			realized = (fillPrice - avgCost) * order.Quantity
		}
		e.handleStopLossCooldown(order.Symbol, realized, quote.Timestamp)
	}

	if e.onOrderUpdate != nil {
		filled := *order
		filled.FillPrice = fillPrice
		filled.FilledQty = order.Quantity
		filled.Status = "filled"
		e.onOrderUpdate(filled)
	}
	if e.onTrade != nil {
		e.onTrade(trade)
	}
}

// handleStopLossCooldown 把一次保护性止损成交喂给触发判据（I-V35.P1）。
//
// 三条路径全部留痕，不再有 `_ =` 那种「失败也没人知道」的写法：
//   - 已接判据：`ObserveStopLoss`；没越线是**正常结论**（不冷却，不是失败），
//     判据不可执行（缺权益 / 权益取数失败）或落库失败走 `onError`（Error 级，
//     冷却没生效）——缺权益时**不观测**，绝不用 0 或旧值凑一个分母；
//   - 只接了状态机：旧口径无条件触发，并经 `onError` 报一次「未经判据」；
//   - 都没接：什么也不做（与接线前一致）。
//
// `realizedPnL` 必须由调用方用**成交前**均价算好（见 fill 路径的 `avgCost` 快照）。
func (e *LiveEngine) handleStopLossCooldown(symbol string, realizedPnL float64, at time.Time) {
	cs := e.CooldownState()
	ctl := e.CooldownController()
	if cs == nil && ctl == nil {
		return
	}
	key, err := cs.Key(symbol, "")
	if err != nil {
		e.emitError(fmt.Errorf("trading: 冷静期键无法派生（symbol=%s）: %w", symbol, err))
		return
	}

	if ctl == nil {
		e.cooldownLegacyOnce.Do(func() {
			e.emitError(fmt.Errorf("trading: 止损冷却未经判据（V-35.P1 未接线）—— 当前口径是「任何一笔止损都冷却」，本次运行结果不能当作判据生效过"))
		})
		if err := cs.Trigger(key); err != nil {
			e.emitError(fmt.Errorf("trading: 冷静期触发失败（symbol=%s key=%s）: %w", symbol, key, err))
		}
		return
	}

	// 权益点值取不到 = 判据没有分母 = 冷却没生效：必须可见，且**不观测**。
	// 不用 0 / 上次值 / 初始资金顶替：那会产出一条「按假分母判过」的结论。
	e.mu.RLock()
	equityFn := e.cooldownEquity
	e.mu.RUnlock()
	if equityFn == nil {
		e.emitError(fmt.Errorf("trading: 冷静期判据未执行，冷却未生效（symbol=%s key=%s）：缺权益来源", symbol, key))
		return
	}
	equity, equityErr := equityFn()
	if equityErr != nil {
		e.emitError(fmt.Errorf("trading: 冷静期判据未执行，冷却未生效（symbol=%s key=%s）: %w", symbol, key, equityErr))
		return
	}
	if _, err := ctl.ObserveStopLoss(context.Background(), risk.StopLossObservation{
		Key:         key,
		Day:         at,
		RealizedPnL: realizedPnL,
		Equity:      equity,
	}); err != nil {
		// 判据不可执行 = 冷却没生效：必须可见（这正是原来 `_ =` 吞掉的那类事实）。
		e.emitError(fmt.Errorf("trading: 冷静期判据未执行，冷却未生效（symbol=%s key=%s）: %w", symbol, key, err))
	}
}

// emitError 走引擎的错误通道（nil 时忽略：构造方没接错误回调）。
func (e *LiveEngine) emitError(err error) {
	if e.onError != nil {
		e.onError(err)
	}
}

// shouldFill returns true when the order's trigger condition is met by the
// current quote. It is order-type and direction aware.
func (e *LiveEngine) shouldFill(order *domain.Order, quote Quote) bool {
	switch order.OrderType {
	case domain.OrderTypeMarket:
		return true

	case domain.OrderTypeLimit:
		// Crossing-the-spread semantics: a buy limit is fillable when the
		// ask is at or below the limit; a sell limit is fillable when the
		// bid is at or above the limit.
		if order.LimitPrice <= 0 {
			// Misconfigured limit order — skip rather than silently fill.
			return false
		}
		switch order.Direction {
		case cdom.DirectionLong:
			return quote.Ask > 0 && quote.Ask <= order.LimitPrice
		case cdom.DirectionShort, cdom.DirectionClose:
			return quote.Bid > 0 && quote.Bid >= order.LimitPrice
		}

	case domain.OrderTypeStop:
		if order.StopPrice <= 0 {
			return false
		}
		switch order.Direction {
		case cdom.DirectionLong:
			// Stop buy: triggered when price breaks out upward.
			return quote.Ask >= order.StopPrice
		case cdom.DirectionShort, cdom.DirectionClose:
			// Stop sell / protective stop: triggered when price breaks down.
			return quote.Bid > 0 && quote.Bid <= order.StopPrice
		}

	case domain.OrderTypeTrailing:
		trigger := e.trailingTriggerPrice(order)
		if trigger <= 0 {
			return false
		}
		switch order.Direction {
		case cdom.DirectionLong:
			// Defensive trailing-buy: only fill when ask is sane.
			return quote.Ask > 0 && quote.Ask <= trigger
		case cdom.DirectionShort, cdom.DirectionClose:
			return quote.Bid > 0 && quote.Bid <= trigger
		}
	}
	return false
}

// computeFillPrice picks the execution price based on order type.
// Stop / Trailing orders convert to a market fill once triggered.
func (e *LiveEngine) computeFillPrice(order *domain.Order, quote Quote) float64 {
	// For stop / trailing that have been triggered, fill at the market side
	// the taker would naturally hit.
	if order.OrderType == domain.OrderTypeStop ||
		order.OrderType == domain.OrderTypeTrailing {
		if order.Direction == cdom.DirectionLong {
			return quote.Ask
		}
		return quote.Bid
	}
	if order.OrderType == domain.OrderTypeLimit {
		// Limit fill at limit price or better — for a buy, "better" is lower,
		// so we cap at the actual ask (conservative for the buyer).
		if order.Direction == cdom.DirectionLong {
			if quote.Ask > 0 && quote.Ask < order.LimitPrice {
				return quote.Ask
			}
		} else if quote.Bid > 0 && quote.Bid > order.LimitPrice {
			return quote.Bid
		}
		return order.LimitPrice
	}
	// Market
	if order.Direction == cdom.DirectionLong {
		return quote.Ask
	}
	return quote.Bid
}

// trailingTriggerPrice returns the price at which a trailing order would
// trigger given the current HWM. TrailAmount and TrailPercent are mutually
// exclusive; if both are set, TrailAmount wins (deterministic precedence).
func (e *LiveEngine) trailingTriggerPrice(order *domain.Order) float64 {
	if order.HighWaterMark <= 0 {
		return 0
	}
	offset := order.TrailAmount
	if offset <= 0 && order.TrailPercent > 0 {
		offset = order.HighWaterMark * order.TrailPercent
	}
	return order.HighWaterMark - offset
}

// updateTrailingHWM moves the order's high water mark up to the new high
// observed in the quote, but never down. It also persists the updated
// order back to the manager so future reads see the new HWM.
func (e *LiveEngine) updateTrailingHWM(order *domain.Order, quote Quote) {
	// Use the most aggressive side (Bid/Ask) for HWM tracking so the
	// trailing offset reflects the worst-case price for the holder.
	candidate := quote.Bid
	if quote.Ask > candidate {
		candidate = quote.Ask
	}
	if quote.High > candidate {
		candidate = quote.High
	}
	if candidate <= 0 {
		return
	}
	if order.HighWaterMark == 0 || candidate > order.HighWaterMark {
		order.HighWaterMark = candidate
		// Persist HWM back to the order store so a re-read sees it.
		e.orderManager.UpdateOrder(order.ID, order)
	}
}

// updatePortfolio marks every held position to market.
//
// AUD-16: the three assignments used to be made on the slice returned by
// GetPositions — which is a slice of copies — and never written back, so this
// function computed a mark for every position and threw it away. Every
// mark-to-market field (CurrentPrice / MarketValue / UnrealizedPnL) and both
// totals derived from them stayed 0 for the life of the engine. The write now
// goes through PositionManager.ApplyQuote, which mutates the stored position
// under its own lock.
//
// Two non-prices are rejected rather than applied:
//
//   - a quote error → the position keeps its last mark and is retried on the
//     next tick. An absent quote is not a price of zero.
//   - a non-positive price → same reason. A feed that hands back a zero-value
//     Quote without an error (this repo's own test double does) would otherwise
//     silently wipe the mark to zero.
func (e *LiveEngine) updatePortfolio() {
	positions := e.positionManager.GetPositions()
	for i := range positions {
		quote, err := e.dataFeed.GetQuote(positions[i].Symbol)
		if err != nil {
			continue
		}
		if quote.Close <= 0 {
			continue
		}
		e.positionManager.ApplyQuote(positions[i].Symbol, quote.Close)
	}
}

func calculateCommission(amount float64, config domain.ExecutionConfig) float64 {
	commission := amount * config.CommissionRate
	if commission < config.MinCommission {
		commission = config.MinCommission
	}
	return commission
}

func generateID() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
