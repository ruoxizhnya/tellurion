package storage

// V-35.P3 / E-V35-4 · `CORE-V2-W5-V42-TURNOVER-LEDGER` 的判据。
//
// 两条腿：
//   - 无库的 DDL 形状：两张表与只增触发器必须在迁移序列里，且建表语句只出现一次
//     （Migration 079 确实接进了 allMigrationStatements）；
//   - 有库的语义（`TEST_DATABASE_DSN`，无库显式 skip）：**重启后已用额度不归零**、
//     跨交易日重置（且非交易日开不了账）、未开账的读面拒绝、重复成交只计一次、
//     超限照记（成交已发生）、同日重开不得改额度、库层兜底（外键 + 只增触发器）。
//
// 本表的成交明细**只增**（触发器拒 UPDATE/DELETE），所以用例不做清理：
// 账户名带纳秒时间戳，每次运行互不相干。

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"tellurion/pkg/testenv"
	"tellurion/pkg/turnover"
)

func TestTurnoverBudgetLedgerDDL(t *testing.T) {
	t.Parallel()

	joined := strings.Join(allMigrationStatements(), "\n")
	for _, want := range []string{
		"quant.turnover_budget_days",
		"quant.turnover_budget_fills",
		"PRIMARY KEY (account_id, trade_date)",
		"UNIQUE (account_id, trade_date, fill_ref)",
		"REFERENCES quant.turnover_budget_days (account_id, trade_date)",
		"turnover_budget_fills_append_only",
		"EXECUTE FUNCTION quant.turnover_budget_fills_reject_mutation()",
		"daily_fraction > 0 AND daily_fraction <= 1",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("迁移序列缺 %q（Migration 079 没接进 allMigrationStatements？）", want)
		}
	}
	// 建表只能有一条：两条 = 第二份可执行真相。
	if got := strings.Count(joined, "CREATE TABLE IF NOT EXISTS quant.turnover_budget_days"); got != 1 {
		t.Errorf("quant.turnover_budget_days 的 CREATE TABLE 出现 %d 次, want 1", got)
	}
	if got := strings.Count(joined, "CREATE TABLE IF NOT EXISTS quant.turnover_budget_fills"); got != 1 {
		t.Errorf("quant.turnover_budget_fills 的 CREATE TABLE 出现 %d 次, want 1", got)
	}
}

// TestTurnoverLedgerRejectsInvalidInputBeforeSQL 钉住「非法请求不碰数据库」。
// 用 nil pool 的 store：真走到 SQL 会 panic，用例因此也能反证校验确实在前面。
func TestTurnoverLedgerRejectsInvalidInputBeforeSQL(t *testing.T) {
	t.Parallel()

	ledger := NewPostgresTurnoverLedger(&PostgresStore{})
	ctx := context.Background()
	dayKey := turnover.DayKey{AccountID: "acct", TradeDate: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}

	invalidOpens := []turnover.OpenRequest{
		{Day: turnover.DayKey{TradeDate: dayKey.TradeDate}, Equity: 1, DailyFraction: 0.1, OpenedBy: "x"},
		{Day: dayKey, Equity: 0, DailyFraction: 0.1, OpenedBy: "x"},
		{Day: dayKey, Equity: 1, DailyFraction: 2, OpenedBy: "x"},
		{Day: dayKey, Equity: 1, DailyFraction: 0.1},
	}
	for i, req := range invalidOpens {
		if _, err := ledger.OpenDay(ctx, req); err == nil {
			t.Errorf("非法开账 #%d 必须被拒，实际放行", i)
		}
	}

	invalidFills := []turnover.FillRequest{
		{Day: dayKey, Symbol: "600000.SH", Side: turnover.SideBuy, Notional: 1},
		{Day: dayKey, FillRef: "f", Side: turnover.SideBuy, Notional: 1},
		{Day: dayKey, FillRef: "f", Symbol: "600000.SH", Side: "hold", Notional: 1},
		{Day: dayKey, FillRef: "f", Symbol: "600000.SH", Side: turnover.SideBuy, Notional: 0},
	}
	for i, req := range invalidFills {
		if _, err := ledger.RecordFill(ctx, req); err == nil {
			t.Errorf("非法成交记账 #%d 必须被拒，实际放行", i)
		}
	}
}

// turnoverTestCalendar 是固定日历：窗口内只返回显式列出的交易日。
type turnoverTestCalendar struct {
	days []time.Time
}

func (c turnoverTestCalendar) GetTradingDays(_ context.Context, start, end time.Time) ([]time.Time, error) {
	out := make([]time.Time, 0, len(c.days))
	for _, d := range c.days {
		if !d.Before(start) && !d.After(end) {
			out = append(out, d)
		}
	}
	return out, nil
}

func newTurnoverLedgerTestStore(t *testing.T) *PostgresStore {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		testenv.SkipNoDB(t)
	}
	store, err := NewPostgresStoreConnected(ctx, dsn)
	if err != nil {
		t.Fatalf("[testdb] TEST_DATABASE_DSN 已设置但连不上（fail-loud）: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `SELECT 1 FROM quant.turnover_budget_days LIMIT 1`); err != nil {
		store.Close()
		t.Skipf("quant.turnover_budget_days unavailable (run migrations first): %v", err)
	}
	return store
}

func turnoverDay(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func newTurnoverTestSource(t *testing.T, store *PostgresStore, days ...time.Time) *turnover.Source {
	t.Helper()
	src, err := turnover.NewSource(NewPostgresTurnoverLedger(store), turnoverTestCalendar{days: days})
	require.NoError(t, err)
	return src
}

func uniqueTurnoverAccount(prefix string) string {
	return fmt.Sprintf("test-turnover-%s-%d", prefix, time.Now().UnixNano())
}

func openTurnoverDay(t *testing.T, src *turnover.Source, account string, day time.Time, equity, fraction float64) turnover.DayState {
	t.Helper()
	state, err := src.Open(context.Background(), turnover.OpenRequest{
		Day:           turnover.DayKey{AccountID: account, TradeDate: day},
		Equity:        equity,
		DailyFraction: fraction,
		OpenedBy:      "e2e-test",
	})
	require.NoError(t, err, "开账应成功")
	return state
}

func recordTurnoverFill(t *testing.T, src *turnover.Source, account string, day time.Time, ref string, notional float64) turnover.DayState {
	t.Helper()
	state, err := src.RecordFill(context.Background(), turnover.FillRequest{
		Day:      turnover.DayKey{AccountID: account, TradeDate: day},
		FillRef:  ref,
		Symbol:   "600000.SH",
		Side:     turnover.SideBuy,
		Notional: notional,
	})
	require.NoError(t, err, "成交记账应成功")
	return state
}

// TestTurnoverLedgerRestartRestoresUsed 是本单唯一真正要命的那条：
// **进程重启后，当日已用额度必须仍然是已用值。**
//
// 归零等于额度凭空恢复 —— 当天已经打出去的换手在重启后会被当成没发生过。
// 用例用「关掉连接池 + 新建连接池 + 新建 Source」模拟重启，避免只换对象不换连接。
func TestTurnoverLedgerRestartRestoresUsed(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	ctx := context.Background()
	account := uniqueTurnoverAccount("restart")
	tradingDay := turnoverDay(2026, 12, 1)

	src := newTurnoverTestSource(t, store, tradingDay)
	openTurnoverDay(t, src, account, tradingDay, 1_000_000, 0.15)
	recordTurnoverFill(t, src, account, tradingDay, "fill-1", 30_000)
	recordTurnoverFill(t, src, account, tradingDay, "fill-2", 12_500)

	before, err := src.Load(ctx, turnover.DayKey{AccountID: account, TradeDate: tradingDay})
	require.NoError(t, err)
	require.InDelta(t, 42_500, before.Used, 1e-9)
	require.InDelta(t, 150_000, before.Limit(), 1e-9)

	// ── 重启：连接池关掉，重新连、重新装 ──
	store.Close()
	restartedStore := newTurnoverLedgerTestStore(t)
	restarted := newTurnoverTestSource(t, restartedStore, tradingDay)

	after, err := restarted.Load(ctx, turnover.DayKey{AccountID: account, TradeDate: tradingDay})
	require.NoError(t, err, "重启后读当日账必须成功（读不到账应拒绝，见下一条用例）")
	require.InDelta(t, before.Used, after.Used, 1e-9,
		"重启后已用额度必须从存储恢复；归零等于当日额度凭空恢复")
	require.InDelta(t, before.Remaining(), after.Remaining(), 1e-9,
		"重启后剩余额度必须与重启前一致")
	require.InDelta(t, before.Equity, after.Equity, 1e-9, "当日权益是冻结事实，重启不得重建")
	require.InDelta(t, before.DailyFraction, after.DailyFraction, 1e-12, "当日口径是冻结事实，重启不得重建")
}

// TestTurnoverLedgerCrossDayResetsByTradingCalendar 钉住「跨日重置按交易日」：
// 新交易日是一行新账（used=0），旧账原样留着；而**非交易日连开账都开不了**。
func TestTurnoverLedgerCrossDayResetsByTradingCalendar(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	ctx := context.Background()
	account := uniqueTurnoverAccount("crossday")

	d1 := turnoverDay(2026, 12, 1)
	d2 := turnoverDay(2026, 12, 2)
	holiday := turnoverDay(2026, 12, 5) // 日历不含当日
	src := newTurnoverTestSource(t, store, d1, d2)

	openTurnoverDay(t, src, account, d1, 1_000_000, 0.15)
	recordTurnoverFill(t, src, account, d1, "fill-d1", 50_000)

	// 新交易日：一行新账，已用为 0。
	opened := openTurnoverDay(t, src, account, d2, 1_010_000, 0.15)
	require.InDelta(t, 0, opened.Used, 1e-9, "新交易日已用额度必须从 0 开始")

	// 旧账不被新日清掉：两个交易日各是各的账。
	old, err := src.Load(ctx, turnover.DayKey{AccountID: account, TradeDate: d1})
	require.NoError(t, err)
	require.InDelta(t, 50_000, old.Used, 1e-9, "开新交易日后，旧交易日的已用额度必须原样保留")

	// 非交易日（且是另一天）连开账都不行：重置按交易日，不按自然日。
	_, err = src.Open(ctx, turnover.OpenRequest{
		Day:           turnover.DayKey{AccountID: account, TradeDate: holiday},
		Equity:        1_000_000,
		DailyFraction: 0.15,
		OpenedBy:      "e2e-test",
	})
	require.ErrorIs(t, err, turnover.ErrTradeDateNotOnCalendar,
		"日历不含当日必须拒开账（不能默认放行、也不能拿自然日当交易日）")
}

// TestTurnoverLedgerUnopenedDayIsRefused 钉住读面的 fail-closed：
// 读不到账 ≠ 当日用了 0。
func TestTurnoverLedgerUnopenedDayIsRefused(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	ctx := context.Background()
	account := uniqueTurnoverAccount("unopened")
	day := turnoverDay(2026, 12, 3)

	src := newTurnoverTestSource(t, store, day)
	state, err := src.Load(ctx, turnover.DayKey{AccountID: account, TradeDate: day})
	require.ErrorIs(t, err, turnover.ErrDayNotOpened,
		"未开账必须返回 ErrDayNotOpened，不得返回零值 + nil")
	require.Zero(t, state.Used)

	// 没开账也记不了账：库里没有这一天的账，凭成交不能凭空造出一份额度。
	_, err = src.RecordFill(ctx, turnover.FillRequest{
		Day:      turnover.DayKey{AccountID: account, TradeDate: day},
		FillRef:  "fill-orphan",
		Symbol:   "600000.SH",
		Side:     turnover.SideBuy,
		Notional: 1_000,
	})
	require.ErrorIs(t, err, turnover.ErrDayNotOpened)
}

// TestTurnoverLedgerDuplicateFillCountedOnce 钉住幂等键：回执/重试重复上报
// 同一笔成交时，换手不能计两次。
func TestTurnoverLedgerDuplicateFillCountedOnce(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	account := uniqueTurnoverAccount("dup")
	day := turnoverDay(2026, 12, 1)

	src := newTurnoverTestSource(t, store, day)
	openTurnoverDay(t, src, account, day, 1_000_000, 0.15)

	recordTurnoverFill(t, src, account, day, "fill-same", 20_000)
	second := recordTurnoverFill(t, src, account, day, "fill-same", 20_000)
	require.InDelta(t, 20_000, second.Used, 1e-9, "同一 fill_ref 第二次上报不得再加一笔")
}

// TestTurnoverLedgerOverLimitFillIsStillRecorded 钉住「超限照记」：
// 成交已经发生，拒绝入账只会让一笔真实换手在重启后消失；超限由读面如实给出。
func TestTurnoverLedgerOverLimitFillIsStillRecorded(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	account := uniqueTurnoverAccount("over")
	day := turnoverDay(2026, 12, 1)

	src := newTurnoverTestSource(t, store, day)
	openTurnoverDay(t, src, account, day, 100_000, 0.10) // 额度 = 10,000
	state := recordTurnoverFill(t, src, account, day, "fill-over", 25_000)

	require.InDelta(t, 25_000, state.Used, 1e-9, "超限的成交也必须记账（成交已是既成事实）")
	require.InDelta(t, 0, state.Remaining(), 1e-9, "超限时剩余额度夹到 0")
	require.True(t, state.Exhausted(), "超限时读面必须报用尽")
}

// TestTurnoverLedgerReopenCannotChangeDayBudget 钉住「重启不得改额度」：
// 同日重开只有在权益与口径完全一致时才是幂等重放，否则拒绝。
func TestTurnoverLedgerReopenCannotChangeDayBudget(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	account := uniqueTurnoverAccount("reopen")
	day := turnoverDay(2026, 12, 1)

	src := newTurnoverTestSource(t, store, day)
	openTurnoverDay(t, src, account, day, 1_000_000, 0.15)
	recordTurnoverFill(t, src, account, day, "fill-1", 5_000)

	// 同一份开账事实重放（worker 重启）：幂等，已用额度不丢。
	replayed := openTurnoverDay(t, src, account, day, 1_000_000, 0.15)
	require.InDelta(t, 5_000, replayed.Used, 1e-9, "重放开账不得清空已用额度")

	// 换一份权益重开：拒绝，且当日账保持原样。
	_, err := src.Open(context.Background(), turnover.OpenRequest{
		Day:           turnover.DayKey{AccountID: account, TradeDate: day},
		Equity:        2_000_000,
		DailyFraction: 0.15,
		OpenedBy:      "e2e-test",
	})
	require.ErrorIs(t, err, turnover.ErrDayAlreadyOpened,
		"同日换权益重开必须被拒（否则重启可以把当日额度变大）")

	state, err := src.Load(context.Background(), turnover.DayKey{AccountID: account, TradeDate: day})
	require.NoError(t, err)
	require.InDelta(t, 1_000_000, state.Equity, 1e-9, "被拒的重开不得改动已冻结的权益")
}

// TestTurnoverLedgerDatabaseGuards 钉住库层兜底：裸 SQL 也不能绕过记账纪律。
func TestTurnoverLedgerDatabaseGuards(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	ctx := context.Background()
	account := uniqueTurnoverAccount("guards")
	day := turnoverDay(2026, 12, 1)

	src := newTurnoverTestSource(t, store, day)
	openTurnoverDay(t, src, account, day, 1_000_000, 0.15)
	recordTurnoverFill(t, src, account, day, "fill-1", 1_000)

	// ① 没开账的日子记不进成交（外键）。
	_, err := store.pool.Exec(ctx, `
		INSERT INTO quant.turnover_budget_fills
			(account_id, trade_date, fill_ref, symbol, side, notional)
		VALUES ($1, $2, 'fill-orphan', '600000.SH', 'buy', 100)`,
		account, turnoverDay(2026, 12, 4))
	require.Error(t, err, "没有日账的日期必须被外键拒掉")

	// ② 成交明细只增：改历史与删历史都不行。
	_, err = store.pool.Exec(ctx, `
		UPDATE quant.turnover_budget_fills SET notional = 999
		WHERE account_id = $1 AND trade_date = $2`, account, day)
	require.Error(t, err, "成交明细不允许 UPDATE（改历史等于改当日换手）")
	require.Contains(t, err.Error(), "只增不改")

	_, err = store.pool.Exec(ctx, `
		DELETE FROM quant.turnover_budget_fills
		WHERE account_id = $1 AND trade_date = $2`, account, day)
	require.Error(t, err, "成交明细不允许 DELETE")
	require.Contains(t, err.Error(), "只增不改")
}
