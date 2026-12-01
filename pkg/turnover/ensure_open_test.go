package turnover

// E-V35-4 补记：手工单路径的**惰性开账**生产者（`Source.EnsureOpen`）。
//
// 五条纪律各一条用例：
//   - 当日没开账 ⇒ 就先开一次（手工单不必自己判「今天开过没有」）；
//   - 已开账且权益/口径一致 ⇒ 只读回，**不重开**（重开会把已用额度清零）；
//   - 已开账但权益或口径变了 ⇒ `ErrDayAlreadyOpened`，且不落库；
//   - 日历取数失败 ⇒ 拒，**且不落库**（取数失败 ≠ 休市，也 ≠ 可以开额）；
//   - 日历不含当日 ⇒ 拒，且不落库；读账的其他失败 ⇒ 拒（不得当成「没开账」去开一份）。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// scriptedLedger 让「当日开没开账」可控：读面返回 loadErr，开账/记账单独计数，
// 用来断言「已开账不重开」「被拒的不落库」「读失败不落库」。
type scriptedLedger struct {
	loaded    DayState
	loadErr   error
	loadCalls int
	opens     []OpenRequest
	fills     []FillRequest
}

func (l *scriptedLedger) OpenDay(_ context.Context, req OpenRequest) (DayState, error) {
	l.opens = append(l.opens, req)
	return DayState{Day: req.Day, Equity: req.Equity, DailyFraction: req.DailyFraction}, nil
}

func (l *scriptedLedger) RecordFill(_ context.Context, req FillRequest) (DayState, error) {
	l.fills = append(l.fills, req)
	return l.loaded, nil
}

func (l *scriptedLedger) LoadDay(_ context.Context, _ DayKey) (DayState, error) {
	l.loadCalls++
	if l.loadErr != nil {
		return DayState{}, l.loadErr
	}
	return l.loaded, nil
}

func ensureOpenSource(t *testing.T, ledger *scriptedLedger, calendar *fakeCalendar) *Source {
	t.Helper()
	src, err := NewSource(ledger, calendar)
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	return src
}

// TestEnsureOpenOpensUnopenedDay 钉住「当日没开账就先开」这条主路径。
func TestEnsureOpenOpensUnopenedDay(t *testing.T) {
	t.Parallel()

	// 存储端把「没有这一行」包成 ErrDayNotOpened：源要能穿过包装认出来。
	ledger := &scriptedLedger{loadErr: fmt.Errorf("storage: LoadTurnoverDay: %w", ErrDayNotOpened)}
	src := ensureOpenSource(t, ledger, &fakeCalendar{days: []time.Time{day(2026, 12, 1)}})

	state, err := src.EnsureOpen(context.Background(), validOpen(t, day(2026, 12, 1)))
	if err != nil {
		t.Fatalf("未开账应惰性开账，得到 %v", err)
	}
	if len(ledger.opens) != 1 {
		t.Fatalf("应落一次开账，实际 %d 次", len(ledger.opens))
	}
	if ledger.loadCalls != 1 {
		t.Errorf("应先读一次账再决定开不开，实际读 %d 次", ledger.loadCalls)
	}
	if state.Used != 0 {
		t.Errorf("新开的当日账已用必须是 0，得到 %v", state.Used)
	}
}

// TestEnsureOpenReadsBackOpenedDay 钉住「已开账只读回、不重开」：
// 重开等于把当日已用清零（额度凭空恢复）。
func TestEnsureOpenReadsBackOpenedDay(t *testing.T) {
	t.Parallel()

	tradeDate := day(2026, 12, 1)
	ledger := &scriptedLedger{loaded: DayState{
		Day:           DayKey{AccountID: "acct-1", TradeDate: tradeDate},
		Equity:        1_000_000,
		DailyFraction: 0.15,
		Used:          42_500,
	}}
	src := ensureOpenSource(t, ledger, &fakeCalendar{days: []time.Time{tradeDate}})

	state, err := src.EnsureOpen(context.Background(), validOpen(t, tradeDate))
	if err != nil {
		t.Fatalf("已开账应读回，得到 %v", err)
	}
	if state.Used != 42_500 {
		t.Errorf("已开账必须原样读回已用额度，得到 %v", state.Used)
	}
	if len(ledger.opens) != 0 {
		t.Errorf("已开账不得重开，实际开账 %d 次", len(ledger.opens))
	}
}

// TestEnsureOpenRejectsReopenWithNewTerms 钉住「同日重开只在权益与日比例完全一致时幂等」。
func TestEnsureOpenRejectsReopenWithNewTerms(t *testing.T) {
	t.Parallel()

	tradeDate := day(2026, 12, 1)
	cases := []struct {
		name   string
		mutate func(*OpenRequest)
	}{
		{"换一份更大的权益", func(r *OpenRequest) { r.Equity = 2_000_000 }},
		{"换一个口径", func(r *OpenRequest) { r.DailyFraction = 0.5 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ledger := &scriptedLedger{loaded: DayState{
				Day:           DayKey{AccountID: "acct-1", TradeDate: tradeDate},
				Equity:        1_000_000,
				DailyFraction: 0.15,
				Used:          42_500,
			}}
			src := ensureOpenSource(t, ledger, &fakeCalendar{days: []time.Time{tradeDate}})

			req := validOpen(t, tradeDate)
			c.mutate(&req)
			_, err := src.EnsureOpen(context.Background(), req)
			if !errors.Is(err, ErrDayAlreadyOpened) {
				t.Fatalf("同日换口径重开必须拒（ErrDayAlreadyOpened），得到 %v", err)
			}
			if len(ledger.opens) != 0 {
				t.Errorf("被拒的重开不得落库，实际落 %d 次", len(ledger.opens))
			}
		})
	}
}

// TestEnsureOpenFailsClosedOnCalendarError 钉住「取数失败 ≠ 休市」，两者都不得开额度。
func TestEnsureOpenFailsClosedOnCalendarError(t *testing.T) {
	t.Parallel()

	ledger := &scriptedLedger{loadErr: ErrDayNotOpened}
	calendar := &fakeCalendar{err: errors.New("data service unreachable")}
	src := ensureOpenSource(t, ledger, calendar)

	_, err := src.EnsureOpen(context.Background(), validOpen(t, day(2026, 12, 1)))
	if err == nil {
		t.Fatal("日历取数失败必须拒，实际放行")
	}
	if errors.Is(err, ErrTradeDateNotOnCalendar) {
		t.Errorf("「取数失败」不应伪装成「日历不含当日」：%v", err)
	}
	if len(ledger.opens) != 0 || ledger.loadCalls != 0 {
		t.Errorf("日历失败时不得读账/开账，实际 load=%d open=%d", ledger.loadCalls, len(ledger.opens))
	}
}

// TestEnsureOpenRejectsHoliday 钉住「日历不含当日」：休市与日历未同步都拒开额度。
func TestEnsureOpenRejectsHoliday(t *testing.T) {
	t.Parallel()

	ledger := &scriptedLedger{loadErr: ErrDayNotOpened}
	src := ensureOpenSource(t, ledger, &fakeCalendar{days: []time.Time{day(2026, 12, 1)}})

	_, err := src.EnsureOpen(context.Background(), validOpen(t, day(2026, 12, 5)))
	if !errors.Is(err, ErrTradeDateNotOnCalendar) {
		t.Fatalf("日历不含当日必须拒（ErrTradeDateNotOnCalendar），得到 %v", err)
	}
	if !strings.Contains(err.Error(), "无法区分") {
		t.Errorf("拒绝理由要写清「无法区分休市与日历未覆盖」，得到 %q", err.Error())
	}
	if len(ledger.opens) != 0 {
		t.Errorf("被日历拒掉的开账不得落库，实际落 %d 次", len(ledger.opens))
	}
}

// TestEnsureOpenFailsClosedOnLoadError 钉住「读账失败」不得退化成「没开账就去开」：
// 那样数据库抖一下就把当日已用清零了。
func TestEnsureOpenFailsClosedOnLoadError(t *testing.T) {
	t.Parallel()

	ledger := &scriptedLedger{loadErr: errors.New("connection reset")}
	src := ensureOpenSource(t, ledger, &fakeCalendar{days: []time.Time{day(2026, 12, 1)}})

	_, err := src.EnsureOpen(context.Background(), validOpen(t, day(2026, 12, 1)))
	if err == nil {
		t.Fatal("读账失败必须拒，实际放行")
	}
	if errors.Is(err, ErrDayNotOpened) {
		t.Errorf("读账失败不得伪装成「未开账」：%v", err)
	}
	if len(ledger.opens) != 0 {
		t.Errorf("读账失败时不得开账（会把当日已用清零），实际开 %d 次", len(ledger.opens))
	}
}

// TestEnsureOpenValidatesBeforeCalendar 钉住「非法请求不碰日历、不碰账本」。
func TestEnsureOpenValidatesBeforeCalendar(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		mutate func(*OpenRequest)
	}{
		{"账户为空", func(r *OpenRequest) { r.Day.AccountID = "" }},
		{"交易日为零值", func(r *OpenRequest) { r.Day.TradeDate = time.Time{} }},
		{"权益为 0", func(r *OpenRequest) { r.Equity = 0 }},
		{"口径为 0", func(r *OpenRequest) { r.DailyFraction = 0 }},
		{"缺操作人", func(r *OpenRequest) { r.OpenedBy = " " }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ledger := &scriptedLedger{loadErr: ErrDayNotOpened}
			calendar := &fakeCalendar{days: []time.Time{day(2026, 12, 1)}}
			src := ensureOpenSource(t, ledger, calendar)

			req := validOpen(t, day(2026, 12, 1))
			c.mutate(&req)
			if _, err := src.EnsureOpen(context.Background(), req); err == nil {
				t.Fatal("非法开账请求必须被拒，实际放行")
			}
			if calendar.calls != 0 {
				t.Errorf("非法请求不应去查日历，实际查了 %d 次", calendar.calls)
			}
			if ledger.loadCalls != 0 || len(ledger.opens) != 0 {
				t.Errorf("非法请求不得碰账本，实际 load=%d open=%d", ledger.loadCalls, len(ledger.opens))
			}
		})
	}
}

// TestEnsureOpenRequiresWiring 钉住装配纪律（缺账本/缺日历 ⇒ 装配期失败，不是运行时）。
func TestEnsureOpenRequiresWiring(t *testing.T) {
	t.Parallel()

	if _, err := NewSource(nil, &fakeCalendar{}); !errors.Is(err, ErrLedgerNotConfigured) {
		t.Errorf("缺账本必须装配失败，得到 %v", err)
	}
	if _, err := NewSource(&scriptedLedger{}, nil); !errors.Is(err, ErrCalendarNotConfigured) {
		t.Errorf("缺日历必须装配失败，得到 %v", err)
	}

	// 空 Source（未装配）不得退化成「默默开账」。
	var bare Source
	if _, err := bare.EnsureOpen(context.Background(), validOpen(t, day(2026, 12, 1))); !errors.Is(err, ErrLedgerNotConfigured) {
		t.Errorf("未装配的 Source 必须拒，得到 %v", err)
	}
}
