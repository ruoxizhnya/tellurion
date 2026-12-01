package backtest

// V-35.P3：换手记账**落真库**的判据（回测/研究路径的成交侧接线）。
//
// 内存替身（turnover_recorder_test.go）证明「引擎每笔成交都调了 RecordFill」，
// 这条腿证明「那些调用真的写进了 quant.turnover_budget_days / _fills，且
// SUM(notional) 与结果里的 trades 同口径」—— 也就是换手门读到的 `Used`
// 从真实成交累计而来，而不是账本里一行没有。
//
// 口径与 breaker_observer_db_test.go 一致：缺 `TEST_DATABASE_DSN` 默认红，
// 只有显式 `SKIP_DB_TESTS=1` 才跳过 —— 「ok tellurion/pkg/backtest」不许
// 单独冒充「成交记账落库验过了」。

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/storage"
	"tellurion/pkg/testenv"
	"tellurion/pkg/turnover"
)

// newTurnoverDBStore 连真库并确保 Migration 079 的表在位。
//
// 建表走事务级 advisory lock（与熔断用例同一理由：并行包同时 CREATE TABLE
// IF NOT EXISTS 会撞 `tuple concurrently updated`）。
func newTurnoverDBStore(t *testing.T) *storage.PostgresStore {
	t.Helper()

	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		if os.Getenv("SKIP_DB_TESTS") == "1" {
			fmt.Fprintln(os.Stderr, "[testdb] 本套件未验证任何数据库语义：换手成交记账用例因 SKIP_DB_TESTS=1 被跳过（TEST_DATABASE_DSN 未设置）—— 这是「没跑」，不是「通过」。")
			t.Skip("SKIP_DB_TESTS=1：显式放行；本套件未验证任何数据库语义")
		}
		t.Fatalf("[testdb] 本套件未验证任何数据库语义：TEST_DATABASE_DSN 未设置。" +
			"这条用例钉的是「每笔回测成交真的写进 quant.turnover_budget_fills」，跳过等于没验。" +
			"无库环境请显式设 SKIP_DB_TESTS=1（会打印「未验证」横幅）。")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := storage.NewPostgresStoreConnected(ctx, dsn)
	require.NoError(t, err, "[testdb] TEST_DATABASE_DSN 已设置但连不上（fail-loud）")
	t.Cleanup(store.Close)

	if _, err := store.DB().Exec(ctx, `SELECT 1 FROM quant.turnover_budget_days LIMIT 1`); err == nil {
		return store
	}

	tx, err := store.DB().Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(790_079))
	require.NoError(t, err)
	for _, stmt := range storage.TurnoverBudgetLedgerSchemaDDL {
		_, err := tx.Exec(ctx, stmt)
		require.NoError(t, err, "建换手表失败：%s", stmt)
	}
	require.NoError(t, tx.Commit(ctx))
	return store
}

func TestTurnoverRecorderPersistsFillsToLedger(t *testing.T) {
	const symbol = "600519.SH"

	store := newTurnoverDBStore(t)
	ledger := storage.NewPostgresTurnoverLedger(store)

	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 10.50, 11.00}), symbol, zerolog.Nop())
	require.NoError(t, eng.SetTurnoverRecorder(ledger, turnoverTestConfig()))

	resp, err := eng.RunBacktest(context.Background(), breakerRequest(symbol))
	require.NoError(t, err)
	require.NotEmpty(t, resp.ID)
	require.NotEmpty(t, resp.Trades, "夹具必须真的产生成交，否则本用例什么也没证明")

	account := TurnoverRunAccountPrefix + resp.ID
	ctx := context.Background()

	// 每个交易日一行日账（含无成交日），权益为正、口径是接线时给的那一档。
	var dayCount int
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT COUNT(*) FROM quant.turnover_budget_days
		 WHERE account_id = $1 AND equity > 0 AND daily_fraction = $2`,
		account, turnoverTestConfig().DailyFraction).Scan(&dayCount))
	assert.Equal(t, 3, dayCount, "每个交易日都要在真库里开出当日账（账本一旦重启可原样读回）")

	// 成交明细：笔数与名义额都要和结果里的 trades 对得上。
	var fillCount int
	var totalNotional float64
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT COUNT(*), COALESCE(SUM(notional), 0)
		 FROM quant.turnover_budget_fills WHERE account_id = $1`, account).
		Scan(&fillCount, &totalNotional))
	assert.Equal(t, len(resp.Trades), fillCount, "每一笔已落账成交都要有且只有一条换手明细")

	var wantTotal float64
	byDay := make(map[string]float64)
	for _, tr := range resp.Trades {
		n := tr.Quantity * tr.Price
		wantTotal += n
		byDay[turnover.FormatDate(tr.Timestamp)] += n
	}
	assert.InDelta(t, wantTotal, totalNotional, 1e-6, "SUM(notional) 必须等于全部成交名义额")

	// 读面（生产 LoadDay）逐日读回的 Used 必须与当日成交名义额一致：
	// 这正是换手门「当日已用」的来源，不能是恒 0。
	for day, want := range byDay {
		d, perr := time.Parse("2006-01-02", day)
		require.NoError(t, perr)
		state, lerr := ledger.LoadDay(ctx, turnover.DayKey{AccountID: account, TradeDate: d})
		require.NoError(t, lerr, "日账必须可读回：%s", day)
		assert.InDelta(t, want, state.Used, 1e-6, "交易日 %s 的 Used 必须等于当日成交名义额", day)
		assert.Positive(t, state.Equity)
		assert.Equal(t, turnoverTestConfig().DailyFraction, state.DailyFraction)
	}

	// 明细必须带方向与成交时戳（不是拿零值顶替）。
	var buyRows, sellRows int
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT COUNT(*) FILTER (WHERE side = 'buy'), COUNT(*) FILTER (WHERE side = 'sell')
		 FROM quant.turnover_budget_fills WHERE account_id = $1`, account).
		Scan(&buyRows, &sellRows))
	assert.Positive(t, buyRows, "买入成交必须落库")
	assert.Positive(t, sellRows, "卖出成交（尾部强平）必须落库")

	var nullFilledAt int
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT COUNT(*) FROM quant.turnover_budget_fills
		 WHERE account_id = $1 AND filled_at IS NULL`, account).Scan(&nullFilledAt))
	assert.Zero(t, nullFilledAt, "成交时戳必须由成交本身给出，不许落 NULL")
}
