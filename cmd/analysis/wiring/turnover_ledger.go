package wiring

// V-35.P3 换手门的**账本读面适配**：把 `turnover.Source`（交易日历裁决 + 惰性开账 +
// 日账读面）折成 `risk.TurnoverLedger`。
//
// 为什么要有这一层：`pkg/risk` 不 import `pkg/turnover`（预算的判据与账本的存储是
// 两件事，错误哨兵也不该打通），所以两边各有一份「读回口径」。这一层只做字段搬运，
// **不加工失败**：未开账 / 读不到 / 日历不含当日由数据面各自返回错误，闸门负责如实
// 拒绝并点名。折成零已用（"读不到就当今天还没用"）正是这条链要防的退化。

import (
	"context"
	"errors"

	"tellurion/pkg/risk"
	"tellurion/pkg/turnover"
)

// turnoverOpenedBy 是日账开账留痕的操作人（谁开的当日额度）。
//
// 手工单是**惰性开账**：没有哪个调用方会「提前开今天的账」，所以由本适配器在第一次
// 取账时代为开账，留痕固定点名这条路径（不是伪造某个人工操作人）。
const turnoverOpenedBy = "analysis-service:manual-order-gate"

// TurnoverLedgerAdapter 是 `risk.TurnoverLedger` 的生产实现。
type TurnoverLedgerAdapter struct {
	source *turnover.Source
}

// NewTurnoverLedger 装配适配器；缺数据源在装配期失败，不等到第一笔单。
func NewTurnoverLedger(source *turnover.Source) (risk.TurnoverLedger, error) {
	if source == nil {
		return nil, errors.New("wiring: 换手账读面需要 turnover.Source —— 没有账本就没有当日已用额度")
	}
	return TurnoverLedgerAdapter{source: source}, nil
}

// EnsureDay 取当日账（未开账则先按日历裁决开账）。
//
// 失败一律原样上抛：`turnover.ErrDayNotOpened` / `ErrTradeDateNotOnCalendar` /
// `ErrCalendarNotConfigured` 的文案本身就区分了「没记」与「没这一天」，闸门据此
// 点名拒绝；这里把它们折成同一种错误就等于抹掉了区分。
func (a TurnoverLedgerAdapter) EnsureDay(ctx context.Context, req risk.TurnoverDayRequest) (risk.TurnoverDayReading, error) {
	state, err := a.source.EnsureOpen(ctx, turnover.OpenRequest{
		Day:           turnover.DayKey{AccountID: req.AccountID, TradeDate: req.TradeDate},
		Equity:        req.Equity,
		DailyFraction: req.DailyFraction,
		OpenedBy:      turnoverOpenedBy,
	})
	if err != nil {
		return risk.TurnoverDayReading{}, err
	}
	return risk.TurnoverDayReading{
		Day:           state.Day.TradeDate,
		Equity:        state.Equity,
		DailyFraction: state.DailyFraction,
		Used:          state.Used,
	}, nil
}
