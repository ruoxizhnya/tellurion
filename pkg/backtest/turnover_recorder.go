package backtest

// V-35.P3 换手记账的**成交侧接线**（E-V35-4 的另一半）。
//
// 缺陷现场（2026-12-01）：`turnover.Source.RecordFill` 没有任何生产调用点，
// 于是 `SUM(fills.notional)` 恒 0，换手门读到「当日已用 0」只能稳定 pass。
// 库里没有成交记录是真的，但那不等于换手机制生效。
//
// 本文件只解决一件事：**回测/研究路径的真实成交，落进换手日账**。
//
//	① 接线点 = `pkg/backtest/tracker` 的落账点（ExecuteTrade / ApplyTrade）。
//	   所有成交路径（信号开平仓、exec-algo 子单、止损、摘牌强平、尾部强平）
//	   都会经过这两个方法，挂在别处迟早漏一条。观察器在成交**已落账**之后
//	   触发，所以记进账本的名义额与结果里的 `trades` 同源。
//	② 作用域 = `backtest:<runID>`，**不写实盘账户**。研究成交不是实盘成交，
//	   混进 `risk.turnover.account_id` 的日账会让实盘闸门按回测算账
//	   （与熔断观测生产者 `backtest:<runID>` 同一纪律）。
//	③ 开账 = 每个交易日开头一次 `EnsureOpen`，权益取「上一交易日收盘权益」
//	   （首日 = initial_capital）——那是账户事实，不是从成交额反推的。
//	   日历 = 本 run 已从 provider 取到的交易日集合，不新造日历、不拿工作日
//	   冒充交易日。
//	④ 失败 = run 失败。开账失败意味着当日没有额度口径；记账失败意味着
//	   `Used` 会少记。两者都会让换手门读到一份假的「已用」，不许吞。
//
// 实盘侧仍未接：core 没有成交回报流（`XTPTrader.QueryFills` 是恒失败桩、
// broker 装配的是 Mock）。这里不造数据源、不拿合成成交凑数 —— 那条缺口
// 仍挂在 `CORE-V2-W5-LIVE-FILL-FEED`，本文件不宣称已解决。

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"tellurion/pkg/backtest/tracker"
	"tellurion/pkg/turnover"
)

// TurnoverRunAccountPrefix 是回测/研究路径的换手账账户作用域前缀。
//
// 与实盘账户（`risk.turnover.account_id`）刻意分开：研究 run 的成交记进
// 实盘账户日账，等于让实盘闸门按回测的成交额拒绝/放行真实订单。
const TurnoverRunAccountPrefix = "backtest:"

// TurnoverRecorderConfig 是换手记账的**装配期**不可变配置。
type TurnoverRecorderConfig struct {
	// DailyFraction 是当日换手上限比例（相对权益），账本契约要求落在 (0,1]。
	DailyFraction float64
	// OpenedBy 是开账留痕（谁开的当日额度），不能为空。
	OpenedBy string
}

// SetTurnoverRecorder 接线换手记账（装配期一次性）。
//
// ledger 由装配层注入（生产 = storage.PostgresTurnoverLedger），本包不认识
// 数据库；nil ledger 一律拒绝 —— 没有账本就只能得到一份「内存里自己觉得
// 用了多少」的假账。
func (e *Engine) SetTurnoverRecorder(ledger turnover.Ledger, cfg TurnoverRecorderConfig) error {
	if e == nil {
		return fmt.Errorf("backtest: 换手记账接线时引擎为 nil")
	}
	if ledger == nil {
		return fmt.Errorf("backtest: 换手记账需要账本端口（turnover.Ledger）—— 拒绝装配一个只在内存里累加的换手")
	}
	if !(cfg.DailyFraction > 0 && cfg.DailyFraction <= 1) || math.IsNaN(cfg.DailyFraction) || math.IsInf(cfg.DailyFraction, 0) {
		return fmt.Errorf("backtest: 换手日比例必须落在 (0,1]，得到 %v", cfg.DailyFraction)
	}
	if strings.TrimSpace(cfg.OpenedBy) == "" {
		return fmt.Errorf("backtest: 换手开账必须留操作人（谁开的当日额度）")
	}
	cfg.OpenedBy = strings.TrimSpace(cfg.OpenedBy)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.turnoverLedger = ledger
	e.turnoverCfg = &cfg
	return nil
}

// TurnoverRecorderConfig 返回本引擎的换手记账配置（未接线时 ok=false）。
func (e *Engine) TurnoverRecorderConfig() (TurnoverRecorderConfig, bool) {
	if e == nil {
		return TurnoverRecorderConfig{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.turnoverLedger == nil || e.turnoverCfg == nil {
		return TurnoverRecorderConfig{}, false
	}
	return *e.turnoverCfg, true
}

// runTradingCalendar 把本 run 已取到的交易日集合折成 `turnover.TradingCalendar`。
//
// 不拿 provider 再查一遍：日循环的 tradingDays 就是数据面给出的交易日，
// 再查一次只会把「数据面抖动」引进开账路径，且可能得到不同的集合。
type runTradingCalendar struct {
	days []time.Time
}

// GetTradingDays 返回窗口内真实存在的交易日（与 provider 的口径一致）。
func (c runTradingCalendar) GetTradingDays(_ context.Context, start, end time.Time) ([]time.Time, error) {
	s := turnover.NormalizeDate(start)
	e := turnover.NormalizeDate(end)
	out := make([]time.Time, 0, len(c.days))
	for _, d := range c.days {
		n := turnover.NormalizeDate(d)
		if n.Before(s) || n.After(e) {
			continue
		}
		out = append(out, n)
	}
	return out, nil
}

// attachTurnover 为本 run 构造换手记账源并挂上成交观察器。
//
// 未接线（引擎没有 ledger / cfg）⇒ nil：行为与接线前逐字节一致，也不记账。
func (rc *runContext) attachTurnover(ctx context.Context, state *BacktestState, tradingDays []time.Time) error {
	if rc == nil || rc.e == nil || state == nil || state.Tracker == nil {
		return nil
	}
	rc.e.mu.RLock()
	ledger := rc.e.turnoverLedger
	cfg := rc.e.turnoverCfg
	logger := rc.e.logger
	rc.e.mu.RUnlock()
	if ledger == nil || cfg == nil {
		return nil
	}
	if strings.TrimSpace(state.ID) == "" {
		return fmt.Errorf("backtest: 换手记账需要 run 身份（account=%s<run_id>），当前 run 没有 ID", TurnoverRunAccountPrefix)
	}

	src, err := turnover.NewSource(ledger, runTradingCalendar{days: tradingDays})
	if err != nil {
		return fmt.Errorf("backtest: 换手记账源构造失败（run=%s）：%w —— 记账面未就绪，本 run 不得继续", state.ID, err)
	}

	rc.turnover = src
	rc.turnoverAccount = TurnoverRunAccountPrefix + state.ID
	rc.turnoverCfg = *cfg
	rc.turnoverCtx = ctx
	rc.turnoverSeq = 0
	rc.turnoverErr = nil
	rc.turnoverFillCount = 0
	state.Tracker.SetFillObserver(rc.observeTurnoverFill)

	logger.Info().
		Str("account", rc.turnoverAccount).
		Float64("daily_fraction", cfg.DailyFraction).
		Str("opened_by", cfg.OpenedBy).
		Msg("Turnover ledger wired for this run — every booked fill is recorded (SUM(notional) = 当日已用)")
	return nil
}

// openTurnoverDay 在每个交易日开头开当日账（已开则只读回核对）。
//
// 权益口径：上一交易日收盘权益（首日 = initial_capital）。刻意不用当日
// mark-to-market 价：那是收盘后才知道的数，拿它当预算基数会用到未来信息。
func (rc *runContext) openTurnoverDay(ctx context.Context, state *BacktestState, date time.Time, logger zerolog.Logger) error {
	if rc == nil || rc.turnover == nil || state == nil {
		return nil
	}
	equity := rc.turnoverOpeningEquity(state)
	if !(equity > 0) || math.IsNaN(equity) || math.IsInf(equity, 0) {
		return fmt.Errorf("backtest: 换手日账开账权益非正（account=%s date=%s equity=%v）—— 预算算不出来不等于无额度，本 run 不得继续",
			rc.turnoverAccount, turnover.FormatDate(date), equity)
	}

	if _, err := rc.turnover.EnsureOpen(ctx, turnover.OpenRequest{
		Day:           turnover.DayKey{AccountID: rc.turnoverAccount, TradeDate: date},
		Equity:        equity,
		DailyFraction: rc.turnoverCfg.DailyFraction,
		OpenedBy:      rc.turnoverCfg.OpenedBy,
	}); err != nil {
		return fmt.Errorf("backtest: 换手日账开账失败（account=%s date=%s）：%w —— 记账面未就绪，本 run 不得继续",
			rc.turnoverAccount, turnover.FormatDate(date), err)
	}

	logger.Debug().
		Str("account", rc.turnoverAccount).
		Str("date", turnover.FormatDate(date)).
		Float64("equity", equity).
		Msg("Turnover day ledger opened (equity = previous close, frozen for the day)")
	return nil
}

// turnoverOpeningEquity 取开账权益：上一交易日收盘权益，首日取初始资金。
func (rc *runContext) turnoverOpeningEquity(state *BacktestState) float64 {
	values := state.Tracker.GetPortfolioValues()
	if len(values) == 0 {
		return state.Params.InitialCapital
	}
	return values[len(values)-1].TotalValue
}

// observeTurnoverFill 是成交观察器：把一笔已落账成交记进当日换手账。
//
// 失败不 panic、不吞：记下第一处错误（并逐笔打 Error），由日循环收口时
// 让 run 失败 —— 「少记一笔换手」比「跑完一份看起来正常的回测」更危险。
func (rc *runContext) observeTurnoverFill(f tracker.Fill) {
	if rc == nil || rc.turnover == nil {
		return
	}
	notional := f.Quantity * f.Price
	if f.Symbol == "" || !(f.Quantity > 0) || !(f.Price > 0) || !(notional > 0) || math.IsNaN(notional) || math.IsInf(notional, 0) {
		rc.recordTurnoverError(fmt.Errorf("成交事实不完整（symbol=%q side=%q qty=%v price=%v notional=%v）—— 记账不猜",
			f.Symbol, f.Side, f.Quantity, f.Price, notional))
		return
	}

	rc.turnoverSeq++
	seq := rc.turnoverSeq
	_, err := rc.turnover.RecordFill(rc.turnoverCtx, turnover.FillRequest{
		Day:      turnover.DayKey{AccountID: rc.turnoverAccount, TradeDate: f.FilledAt},
		FillRef:  fmt.Sprintf("%s#%06d", rc.turnoverAccount, seq),
		Symbol:   f.Symbol,
		Side:     f.Side,
		Notional: notional,
		FilledAt: f.FilledAt,
	})
	if err != nil {
		rc.recordTurnoverError(fmt.Errorf("第 %d 笔成交记账失败（account=%s symbol=%s side=%s notional=%.6f date=%s）：%w",
			seq, rc.turnoverAccount, f.Symbol, f.Side, notional, turnover.FormatDate(f.FilledAt), err))
		return
	}
	rc.turnoverFillCount++
}

// recordTurnoverError 只保留第一处错误（后续错误继续打日志，不覆盖首因）。
func (rc *runContext) recordTurnoverError(err error) {
	rc.e.logger.Error().
		Str("account", rc.turnoverAccount).
		Err(err).
		Msg("Turnover fill recording failed — this run's Used is not trustworthy (not swallowed)")
	if rc.turnoverErr == nil {
		rc.turnoverErr = err
	}
}

// turnoverFailure 收口：记账链上任一处失败 ⇒ run 失败。
func (rc *runContext) turnoverFailure() error {
	if rc == nil || rc.turnoverErr == nil {
		return nil
	}
	return fmt.Errorf("backtest: 换手记账未落地（account=%s，已记 %d 笔）—— Used 会少记，结果不可信：%w",
		rc.turnoverAccount, rc.turnoverFillCount, rc.turnoverErr)
}
