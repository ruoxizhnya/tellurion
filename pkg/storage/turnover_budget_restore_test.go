package storage

// E-V35-4 补记 · 「预算侧回填」的真库判据（`CORE-V2-W5-V42-TURNOVER-RESTORE`）。
//
// 本单要治的缺陷：`risk.TurnoverBudget` 没有「按账本回填已用」的入口，于是重启
// 之后已用额度从 0 起算 —— 当日已打出去的换手被当成没发生过。
//
// 三条要钉住的（真库，`TEST_DATABASE_DSN`；无库显式 skip）：
//   - 新预算对象（Used=0、且因此拒单）用库里读回回填后，Used == `SUM(notional)`；
//   - **内存与库内不一致要红**：内存多记（`Consume` 了没落库的成交）与库内多记
//     （裸 SQL 记了成交、预算没跟着记）各一条 `ErrTurnoverBudgetDrift`；
//   - 重启拿**新权益**建当日预算再回填 ⇒ `ErrTurnoverBudgetMismatch`，额度不被放大。
//
// 真库口径与 E-V35-4 相同：专用库 `tellurion_turnover_test`（宿主 PG 16.15
// `127.0.0.1:5432`），**不碰** `tellurion-next` 活栈（`:15432` / `:55432`）。

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
	"tellurion/pkg/turnover"
)

// turnoverRiskReading 是装配层搬运工：`turnover.DayState` → `risk.LedgerDay`
// （两侧刻意不互相 import，字段一一对应由这里负责）。
func turnoverRiskReading(state turnover.DayState) risk.LedgerDay {
	return risk.LedgerDay{
		Day:           state.Day.TradeDate,
		Equity:        state.Equity,
		DailyFraction: state.DailyFraction,
		Used:          state.Used,
	}
}

// TestTurnoverBudgetRestoreMatchesStoredSum 钉住重启回填：已用额度来自库里的成交额之和。
func TestTurnoverBudgetRestoreMatchesStoredSum(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	account := uniqueTurnoverAccount("budget-restore")
	day := turnoverDay(2026, 12, 1)

	src := newTurnoverTestSource(t, store, day)
	openTurnoverDay(t, src, account, day, 1_000_000, 0.15)
	recordTurnoverFill(t, src, account, day, "fill-1", 30_000)
	recordTurnoverFill(t, src, account, day, "fill-2", 12_500)

	state, err := src.Load(ctx, turnover.DayKey{AccountID: account, TradeDate: day})
	require.NoError(t, err)

	// 重启路径：新预算对象（已用从 0 起，因此拒单），用库里读回回填。
	budget, err := risk.NewTurnoverBudget(0.15)
	require.NoError(t, err)
	require.Error(t, budget.Consume(1), "回填前必须拒单（未初始化 ≠ 无约束）")

	reading := turnoverRiskReading(state)
	require.NoError(t, budget.Restore(reading))
	require.InDelta(t, 42_500, budget.Used(), 1e-9,
		"重启后已用额度必须从库里读回（归零等于当日额度凭空恢复）")
	require.InDelta(t, state.Remaining(), budget.Remaining(), 1e-9, "剩余额度必须与读面一致")
	require.NoError(t, budget.Reconcile(reading), "内存已用应与库内 SUM(notional) 一致")

	// ── 红一：内存多记一笔（闸门记了账，成交没落库）──
	require.NoError(t, budget.Consume(1_000))
	require.ErrorIs(t, budget.Reconcile(reading), risk.ErrTurnoverBudgetDrift,
		"内存已用多于库内 SUM(notional) 必须红")
	require.InDelta(t, 43_500, budget.Used(), 1e-9, "核对只报告，不回滚内存")
}

// TestTurnoverBudgetReconcileCatchesUnaccountedFill 钉住反方向：库内多出一笔成交
// （另一进程记的、或漏接线），预算没跟着记 ⇒ 同样红。
func TestTurnoverBudgetReconcileCatchesUnaccountedFill(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	account := uniqueTurnoverAccount("budget-unaccounted")
	day := turnoverDay(2026, 12, 1)

	src := newTurnoverTestSource(t, store, day)
	openTurnoverDay(t, src, account, day, 1_000_000, 0.15)
	recordTurnoverFill(t, src, account, day, "fill-1", 30_000)

	state, err := src.Load(ctx, turnover.DayKey{AccountID: account, TradeDate: day})
	require.NoError(t, err)
	budget, err := risk.NewTurnoverBudget(0.15)
	require.NoError(t, err)
	require.NoError(t, budget.Restore(turnoverRiskReading(state)))
	require.NoError(t, budget.Reconcile(turnoverRiskReading(state)))

	// 裸 SQL 记一笔成交：库内已用变大，内存预算毫不知情。
	_, err = store.pool.Exec(ctx, `
		INSERT INTO quant.turnover_budget_fills
			(account_id, trade_date, fill_ref, symbol, side, notional)
		VALUES ($1, $2, 'fill-direct', '600000.SH', 'buy', 2500)`, account, day)
	require.NoError(t, err)

	fresh, err := src.Load(ctx, turnover.DayKey{AccountID: account, TradeDate: day})
	require.NoError(t, err)
	require.InDelta(t, 32_500, fresh.Used, 1e-9)
	require.ErrorIs(t, budget.Reconcile(turnoverRiskReading(fresh)), risk.ErrTurnoverBudgetDrift,
		"库内已用多于内存（有成交没记账）必须红")
	require.InDelta(t, 30_000, budget.Used(), 1e-9, "核对不改写内存（改哪侧要人裁决）")
}

// TestTurnoverBudgetRestoreRejectsNewEquityAfterRestart 钉住「重启不得改额度」：
// 进程重启后若先按**新权益**建当日预算，再拿库里的账回填，必须拒绝而不是把额度放大。
func TestTurnoverBudgetRestoreRejectsNewEquityAfterRestart(t *testing.T) {
	store := newTurnoverLedgerTestStore(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	account := uniqueTurnoverAccount("budget-newequity")
	day := turnoverDay(2026, 12, 1)

	src := newTurnoverTestSource(t, store, day)
	openTurnoverDay(t, src, account, day, 1_000_000, 0.15) // 当日额度冻结为 15 万
	recordTurnoverFill(t, src, account, day, "fill-1", 30_000)

	state, err := src.Load(ctx, turnover.DayKey{AccountID: account, TradeDate: day})
	require.NoError(t, err)

	budget, err := risk.NewTurnoverBudget(0.15)
	require.NoError(t, err)
	require.NoError(t, budget.Reset(day, 1_200_000), "重启后按新权益先建了当日预算")

	err = budget.Restore(turnoverRiskReading(state))
	require.ErrorIs(t, err, risk.ErrTurnoverBudgetMismatch,
		"库里冻结的是 100 万权益，拿 120 万回填必须拒（否则当日额度被放大到 18 万）")
	require.InDelta(t, 180_000, budget.Limit(), 1e-6, "被拒的回填不改动预算自身状态")
	require.InDelta(t, 0, budget.Used(), 1e-9)
}
