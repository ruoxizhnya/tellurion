package turnover

// E-V35-4 的无库腿：记账源（源 + 读面）的失败语义。
//
// 四条纪律各一条用例：
//   - 缺账本 / 缺日历 ⇒ **装配期**就失败，不得等到第一笔单；
//   - 日历不含当日（含「日历还没同步到当日」，两者在取数口上无法区分）⇒ 拒开账；
//   - 日历取数失败 ⇒ 拒开账（取不到 ≠ 这天不交易，也 ≠ 随便开）；
//   - 未开账的读面 ⇒ `ErrDayNotOpened`，不得返回零值 + nil（读不到 ≠ 用了 0）。

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

// fakeLedger 记录源到底把什么交给了存储层。
type fakeLedger struct {
	opened  []OpenRequest
	fills   []FillRequest
	loadKey DayKey
	state   DayState
	err     error
}

func (f *fakeLedger) OpenDay(_ context.Context, req OpenRequest) (DayState, error) {
	f.opened = append(f.opened, req)
	if f.err != nil {
		return DayState{}, f.err
	}
	return DayState{Day: req.Day, Equity: req.Equity, DailyFraction: req.DailyFraction}, nil
}

func (f *fakeLedger) RecordFill(_ context.Context, req FillRequest) (DayState, error) {
	f.fills = append(f.fills, req)
	if f.err != nil {
		return DayState{}, f.err
	}
	return f.state, nil
}

func (f *fakeLedger) LoadDay(_ context.Context, key DayKey) (DayState, error) {
	f.loadKey = key
	if f.err != nil {
		return DayState{}, f.err
	}
	return f.state, nil
}

// fakeCalendar 用一份固定日历回答窗口查询（与 marketdata 的取数口同形）。
type fakeCalendar struct {
	days  []time.Time
	err   error
	calls int
}

func (c *fakeCalendar) GetTradingDays(_ context.Context, start, end time.Time) ([]time.Time, error) {
	c.calls++
	if c.err != nil {
		return nil, c.err
	}
	out := make([]time.Time, 0, len(c.days))
	for _, d := range c.days {
		if !d.Before(start) && !d.After(end) {
			out = append(out, d)
		}
	}
	return out, nil
}

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func validOpen(t *testing.T, tradeDate time.Time) OpenRequest {
	t.Helper()
	return OpenRequest{
		Day:           DayKey{AccountID: "acct-1", TradeDate: tradeDate},
		Equity:        1_000_000,
		DailyFraction: 0.15,
		OpenedBy:      "test",
	}
}

func TestNewSourceRequiresLedgerAndCalendar(t *testing.T) {
	t.Parallel()

	if _, err := NewSource(nil, &fakeCalendar{}); !errors.Is(err, ErrLedgerNotConfigured) {
		t.Errorf("缺账本必须装配失败（ErrLedgerNotConfigured），得到 %v", err)
	}
	if _, err := NewSource(&fakeLedger{}, nil); !errors.Is(err, ErrCalendarNotConfigured) {
		t.Errorf("缺日历必须装配失败（ErrCalendarNotConfigured），得到 %v", err)
	}
	if _, err := NewSource(&fakeLedger{}, &fakeCalendar{}); err != nil {
		t.Errorf("两者齐备时应装配成功，得到 %v", err)
	}
}

// TestSourceOpenRejectsDateMissingFromCalendar 钉住「日历缺当日」的处置。
//
// 日历返回空列表有两种可能（当日休市 / 日历未覆盖当日），取数口无法区分；
// 两种都必须拒 —— 若把「查不到」当成「可以开」，就会用一个本不该存在的
// 交易日开出一份新额度。
func TestSourceOpenRejectsDateMissingFromCalendar(t *testing.T) {
	t.Parallel()

	ledger := &fakeLedger{}
	calendar := &fakeCalendar{days: []time.Time{day(2026, 12, 1)}} // 不含 12-05
	src, err := NewSource(ledger, calendar)
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}

	_, err = src.Open(context.Background(), validOpen(t, day(2026, 12, 5)))
	if !errors.Is(err, ErrTradeDateNotOnCalendar) {
		t.Fatalf("日历不含当日必须拒开账（ErrTradeDateNotOnCalendar），得到 %v", err)
	}
	if !strings.Contains(err.Error(), "无法区分") {
		t.Errorf("拒绝理由要写清「无法区分休市与日历未覆盖」，得到 %q", err.Error())
	}
	if len(ledger.opened) != 0 {
		t.Errorf("被日历拒掉的开账不得落到存储层，实际落了 %d 次", len(ledger.opened))
	}
}

// TestSourceOpenFailsClosedOnCalendarError 钉住「日历取数失败」不是放行的借口。
func TestSourceOpenFailsClosedOnCalendarError(t *testing.T) {
	t.Parallel()

	ledger := &fakeLedger{}
	src, err := NewSource(ledger, &fakeCalendar{err: errors.New("data service unreachable")})
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}

	_, err = src.Open(context.Background(), validOpen(t, day(2026, 12, 1)))
	if err == nil {
		t.Fatal("日历取数失败必须拒开账，实际放行")
	}
	if errors.Is(err, ErrTradeDateNotOnCalendar) {
		t.Errorf("「取数失败」不应伪装成「日历不含当日」：%v", err)
	}
	if len(ledger.opened) != 0 {
		t.Errorf("日历失败时不得落存储层，实际落了 %d 次", len(ledger.opened))
	}
}

// TestSourceOpenNormalizesTradeDate 钉住日期归一：带时区的时刻不能被换算成前一天。
func TestSourceOpenNormalizesTradeDate(t *testing.T) {
	t.Parallel()

	shanghai := time.FixedZone("CST", 8*3600)
	tradeDate := time.Date(2026, 12, 1, 0, 30, 0, 0, shanghai) // 上海 12-01 00:30

	ledger := &fakeLedger{}
	calendar := &fakeCalendar{days: []time.Time{day(2026, 12, 1)}} // 日历按上海日期给
	src, err := NewSource(ledger, calendar)
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}

	if _, err := src.Open(context.Background(), validOpen(t, tradeDate)); err != nil {
		t.Fatalf("开账应成功，得到 %v", err)
	}
	if len(ledger.opened) != 1 {
		t.Fatalf("应落一次开账，实际 %d 次", len(ledger.opened))
	}
	got := ledger.opened[0].Day.TradeDate
	if !got.Equal(day(2026, 12, 1)) {
		t.Errorf("交易日应归一为 2026-12-01（UTC 零点），得到 %s", got.Format(time.RFC3339))
	}
}

// TestSourceOpenValidatesBeforeCalendar 钉住「非法请求不会先去问日历」。
func TestSourceOpenValidatesBeforeCalendar(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		mutate func(*OpenRequest)
	}{
		{"账户为空", func(r *OpenRequest) { r.Day.AccountID = "" }},
		{"交易日为零值", func(r *OpenRequest) { r.Day.TradeDate = time.Time{} }},
		{"权益为 0", func(r *OpenRequest) { r.Equity = 0 }},
		{"权益为负", func(r *OpenRequest) { r.Equity = -1 }},
		{"权益为 NaN", func(r *OpenRequest) { r.Equity = math.NaN() }},
		{"口径为 0", func(r *OpenRequest) { r.DailyFraction = 0 }},
		{"口径大于 1", func(r *OpenRequest) { r.DailyFraction = 1.5 }},
		{"缺操作人", func(r *OpenRequest) { r.OpenedBy = "  " }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ledger := &fakeLedger{}
			calendar := &fakeCalendar{days: []time.Time{day(2026, 12, 1)}}
			src, err := NewSource(ledger, calendar)
			if err != nil {
				t.Fatalf("NewSource: %v", err)
			}
			req := validOpen(t, day(2026, 12, 1))
			c.mutate(&req)

			if _, err := src.Open(context.Background(), req); err == nil {
				t.Fatal("非法开账请求必须被拒，实际放行")
			}
			if calendar.calls != 0 {
				t.Errorf("非法请求不应去查日历，实际查了 %d 次", calendar.calls)
			}
			if len(ledger.opened) != 0 {
				t.Errorf("非法请求不得落存储层，实际落了 %d 次", len(ledger.opened))
			}
		})
	}
}

// TestSourceFillAndLoadCarryThrough 钉住记账/读面的透传身份（不额外查日历）。
func TestSourceFillAndLoadCarryThrough(t *testing.T) {
	t.Parallel()

	ledger := &fakeLedger{state: DayState{Used: 12345}}
	calendar := &fakeCalendar{days: []time.Time{day(2026, 12, 1)}}
	src, err := NewSource(ledger, calendar)
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}

	state, err := src.RecordFill(context.Background(), FillRequest{
		Day:      DayKey{AccountID: "acct-1", TradeDate: day(2026, 12, 1)},
		FillRef:  "fill-1",
		Symbol:   "600000.SH",
		Side:     SideBuy,
		Notional: 10_000,
	})
	if err != nil {
		t.Fatalf("记账应成功，得到 %v", err)
	}
	if state.Used != 12345 {
		t.Errorf("读面应原样返回存储层的已用额度，得到 %v", state.Used)
	}
	if len(ledger.fills) != 1 || ledger.fills[0].FillRef != "fill-1" {
		t.Errorf("记账应透传到存储层，实际 %+v", ledger.fills)
	}
	if calendar.calls != 0 {
		t.Errorf("记账不该回查日历（开账时已判过交易日），实际查了 %d 次", calendar.calls)
	}

	if _, err := src.Load(context.Background(), DayKey{AccountID: "acct-1", TradeDate: day(2026, 12, 1)}); err != nil {
		t.Fatalf("读账应成功，得到 %v", err)
	}
	if !ledger.loadKey.TradeDate.Equal(day(2026, 12, 1)) {
		t.Errorf("读面应把日期归一后下传，得到 %s", ledger.loadKey.TradeDate)
	}
}

// TestSourceLoadKeepsNotOpened 钉住「未开账」不被读面折成零值。
func TestSourceLoadKeepsNotOpened(t *testing.T) {
	t.Parallel()

	src, err := NewSource(&fakeLedger{err: ErrDayNotOpened}, &fakeCalendar{})
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	_, err = src.Load(context.Background(), DayKey{AccountID: "acct-1", TradeDate: day(2026, 12, 1)})
	if !errors.Is(err, ErrDayNotOpened) {
		t.Fatalf("未开账必须返回 ErrDayNotOpened，得到 %v", err)
	}
}

// TestDayStateLimitAndRemaining 钉住读面派生量（额度 / 剩余 / 用尽）。
func TestDayStateLimitAndRemaining(t *testing.T) {
	t.Parallel()

	state := DayState{Equity: 1_000_000, DailyFraction: 0.15, Used: 100_000}
	if got := state.Limit(); got != 150_000 {
		t.Errorf("Limit = %v, want 150000", got)
	}
	if got := state.Remaining(); got != 50_000 {
		t.Errorf("Remaining = %v, want 50000", got)
	}
	if state.Exhausted() {
		t.Error("未用尽时 Exhausted 应为 false")
	}

	state.Used = 200_000 // 超限是事实（成交已发生），不是错误
	if got := state.Remaining(); got != 0 {
		t.Errorf("超限时 Remaining 必须夹到 0，得到 %v", got)
	}
	if !state.Exhausted() {
		t.Error("超限时 Exhausted 应为 true")
	}

	if zero := (DayState{}); zero.Limit() != 0 || zero.Remaining() != 0 {
		t.Errorf("零值账的额度必须是 0（不是 NaN），得到 limit=%v remaining=%v", zero.Limit(), zero.Remaining())
	}
}
