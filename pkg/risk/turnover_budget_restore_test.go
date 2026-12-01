package risk

// E-V35-4 补记：预算侧的**回填**（`Restore`）与**核对**（`Reconcile`）。
//
// 换手门接线之前缺的两件事之一：预算对象没有「按账本回填已用」的入口，
// 于是每次重启都从 0 起算（额度凭空恢复）。四条要钉住的东西：
//   - 回填前拒单（未初始化 ≠ 无约束），回填后已用 = 账本值；
//   - 同日重开只在权益与日比例**完全一致**时幂等，否则 `ErrTurnoverBudgetMismatch`
//     —— 不能让重启拿新权益把额度变大；
//   - 额度不得倒回更早的交易日；
//   - 内存已用与账本已用不一致 ⇒ `ErrTurnoverBudgetDrift`（差一分钱也算）。

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// budgetReading 是「账本读回」的样例：默认账户权益 100 万、口径 10%。
func budgetReading(day time.Time, equity, fraction, used float64) LedgerDay {
	return LedgerDay{Day: day, Equity: equity, DailyFraction: fraction, Used: used}
}

func TestTurnoverBudgetRestore(t *testing.T) {
	t.Parallel()

	t.Run("回填前拒单，回填后按账本已用起算", func(t *testing.T) {
		t.Parallel()

		budget, err := NewTurnoverBudget(0.1)
		require.NoError(t, err)
		require.Error(t, budget.Consume(1), "重启后还没回填时必须拒单（未初始化 ≠ 无约束）")

		require.NoError(t, budget.Restore(budgetReading(budgetDay, 1e6, 0.1, 4.25e4)))
		assert.Equal(t, 4.25e4, budget.Used())
		assert.Equal(t, 1e5, budget.Limit())
		assert.Equal(t, 1e5-4.25e4, budget.Remaining())
	})

	t.Run("同一天同一份账重放幂等，已用以账本为准", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.1, 1e6)
		require.NoError(t, budget.Restore(budgetReading(budgetDay, 1e6, 0.1, 1e4)))
		require.NoError(t, budget.Restore(budgetReading(budgetDay, 1e6, 0.1, 3e4)),
			"worker 重启会重放同一份开账事实，必须幂等")
		assert.Equal(t, 3e4, budget.Used(), "重放时已用额度以账本为准，不叠加")
	})

	t.Run("同日换权益回填 ⇒ 拒绝且不改写", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.1, 1e6)
		require.NoError(t, budget.Restore(budgetReading(budgetDay, 1e6, 0.1, 1e4)))

		err := budget.Restore(budgetReading(budgetDay, 2e6, 0.1, 1e4))
		require.ErrorIs(t, err, ErrTurnoverBudgetMismatch,
			"重启拿新权益回填 = 把当日额度变大")
		assert.Equal(t, 1e5, budget.Limit(), "被拒的回填不得改动已冻结的权益")
		assert.Equal(t, 1e4, budget.Used())
	})

	t.Run("口径漂移 ⇒ 拒绝（换口径同样放大额度）", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.1, 1e6)
		err := budget.Restore(budgetReading(budgetDay, 1e6, 0.2, 0))
		require.ErrorIs(t, err, ErrTurnoverBudgetMismatch)
		assert.Equal(t, 1e5, budget.Limit(), "被拒的回填不得改动当日额度")
	})

	t.Run("回填更早的交易日 ⇒ 拒绝", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.1, 1e6) // 已初始化在 12-01
		err := budget.Restore(budgetReading(budgetDay.AddDate(0, 0, -1), 1e6, 0.1, 0))
		require.ErrorIs(t, err, ErrTurnoverBudgetMismatch, "额度不得倒回已经用掉的那一天")
		assert.Equal(t, 1e5, budget.Limit())
	})

	t.Run("新交易日回填 ⇒ 换一把账", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.1, 1e6)
		require.NoError(t, budget.Consume(5e4))

		next := budgetDay.AddDate(0, 0, 1)
		require.NoError(t, budget.Restore(budgetReading(next, 1.01e6, 0.1, 0)))
		assert.Zero(t, budget.Used(), "新交易日是一行新账，已用从 0 起")
		assert.Equal(t, 1.01e6*0.1, budget.Limit())
	})

	t.Run("超限回填是事实，不拒也不改小", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.1, 1e6)
		require.NoError(t, budget.Restore(budgetReading(budgetDay, 1e6, 0.1, 1.5e5)),
			"超限成交照记（与账本同口径），回填必须如实")
		assert.Equal(t, 1.5e5, budget.Used())
		assert.Zero(t, budget.Remaining())
		require.ErrorIs(t, budget.Consume(1), ErrTurnoverBudgetExceeded)
	})

	t.Run("非法读回一律拒且不留半初始化状态", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name    string
			reading LedgerDay
		}{
			{"缺交易日", budgetReading(time.Time{}, 1e6, 0.1, 0)},
			{"权益为 0", budgetReading(budgetDay, 0, 0.1, 0)},
			{"权益为负", budgetReading(budgetDay, -1e6, 0.1, 0)},
			{"权益为 NaN", budgetReading(budgetDay, math.NaN(), 0.1, 0)},
			{"口径为 0", budgetReading(budgetDay, 1e6, 0, 0)},
			{"口径大于 1", budgetReading(budgetDay, 1e6, 1.5, 0)},
			{"已用为负", budgetReading(budgetDay, 1e6, 0.1, -1)},
			{"已用为 NaN", budgetReading(budgetDay, 1e6, 0.1, math.NaN())},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()

				budget, err := NewTurnoverBudget(0.1)
				require.NoError(t, err)
				require.Error(t, budget.Restore(c.reading))
				assert.Zero(t, budget.Limit(), "回填失败不得留下半初始化状态")
				require.Error(t, budget.Consume(1), "回填失败后仍是未初始化：拒单")
			})
		}
	})

	t.Run("nil 预算不得当成无约束", func(t *testing.T) {
		t.Parallel()

		var budget *TurnoverBudget
		require.Error(t, budget.Restore(budgetReading(budgetDay, 1e6, 0.1, 0)))
	})
}

func TestTurnoverBudgetReconcile(t *testing.T) {
	t.Parallel()

	restored := func(t *testing.T) (*TurnoverBudget, LedgerDay) {
		t.Helper()
		budget := newBudget(t, 0.1, 1e6)
		reading := budgetReading(budgetDay, 1e6, 0.1, 4.25e4)
		require.NoError(t, budget.Restore(reading))
		return budget, reading
	}

	t.Run("两侧一致 ⇒ 通过", func(t *testing.T) {
		t.Parallel()

		budget, reading := restored(t)
		require.NoError(t, budget.Reconcile(reading))
	})

	t.Run("内存多记 ⇒ ErrTurnoverBudgetDrift", func(t *testing.T) {
		t.Parallel()

		budget, reading := restored(t)
		require.NoError(t, budget.Consume(1_000))
		require.ErrorIs(t, budget.Reconcile(reading), ErrTurnoverBudgetDrift,
			"内存已用多于账本 = 有一笔成交没落库，必须红")
	})

	t.Run("内存少记 ⇒ ErrTurnoverBudgetDrift", func(t *testing.T) {
		t.Parallel()

		budget, _ := restored(t)
		more := budgetReading(budgetDay, 1e6, 0.1, 4.35e4)
		require.ErrorIs(t, budget.Reconcile(more), ErrTurnoverBudgetDrift,
			"账本已用多于内存 = 有一笔成交没记账，必须红")
	})

	t.Run("差一分钱也算不一致", func(t *testing.T) {
		t.Parallel()

		budget, reading := restored(t)
		reading.Used += 0.01
		require.ErrorIs(t, budget.Reconcile(reading), ErrTurnoverBudgetDrift,
			"容差只吸收求和尾差，不能吞掉真实缺口")
	})

	t.Run("身份不一致（日/权益/口径）⇒ ErrTurnoverBudgetMismatch", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name   string
			mutate func(*LedgerDay)
		}{
			{"另一个交易日", func(r *LedgerDay) { r.Day = budgetDay.AddDate(0, 0, 1) }},
			{"另一份权益", func(r *LedgerDay) { r.Equity = 1e6 + 1 }},
			{"另一个口径", func(r *LedgerDay) { r.DailyFraction = 0.2 }},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()

				budget, reading := restored(t)
				c.mutate(&reading)
				require.ErrorIs(t, budget.Reconcile(reading), ErrTurnoverBudgetMismatch)
			})
		}
	})

	t.Run("未初始化 ⇒ 拒绝（没有可核对的额度）", func(t *testing.T) {
		t.Parallel()

		budget, err := NewTurnoverBudget(0.1)
		require.NoError(t, err)
		require.Error(t, budget.Reconcile(budgetReading(budgetDay, 1e6, 0.1, 0)))
	})

	t.Run("核对不改写任何一侧", func(t *testing.T) {
		t.Parallel()

		budget, _ := restored(t)
		before := budget.Used()
		moved := budgetReading(budgetDay, 1e6, 0.1, 9e4)
		require.Error(t, budget.Reconcile(moved))
		assert.Equal(t, before, budget.Used(), "核对只报告，不改内存")
		assert.Equal(t, 9e4, moved.Used, "更不改账本读回的那份")
	})
}
