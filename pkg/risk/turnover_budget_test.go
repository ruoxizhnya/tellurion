package risk

// E-V35-2（I-V35.P3）：日度换手预算 —— 计量、拒绝、与裁剪器的协作。
//
// 三条要钉住的东西：
//  1. 预算按日记账、按显式 `Reset` 换日，不依赖墙钟；
//  2. 超预算**拒绝**（`ErrTurnoverBudgetExceeded`），不是静默丢单，也不是部分记账；
//  3. 与裁剪器同一入口：先边界/流动性裁剪，再按剩余预算**可见地**降级
//     （`Reasons` 留 turnover_budget→…），预算连 1 股都放不下时拒绝。

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var budgetDay = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func newBudget(t *testing.T, fraction float64, equity float64) *TurnoverBudget {
	t.Helper()
	budget, err := NewTurnoverBudget(fraction)
	require.NoError(t, err)
	require.NoError(t, budget.Reset(budgetDay, equity))
	return budget
}

func TestTurnoverBudget(t *testing.T) {
	t.Parallel()

	t.Run("比例必须落在 (0,1]", func(t *testing.T) {
		t.Parallel()

		for _, fraction := range []float64{0, -0.1, 1.5, math.NaN()} {
			_, err := NewTurnoverBudget(fraction)
			require.Error(t, err)
		}
	})

	t.Run("日度上限 = 当日权益 × 比例，Consume 递减剩余", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.2, 1e7)
		assert.Equal(t, 2e6, budget.Limit())
		assert.Equal(t, 2e6, budget.Remaining())

		require.NoError(t, budget.Consume(5e5))
		assert.Equal(t, 5e5, budget.Used())
		assert.Equal(t, 1.5e6, budget.Remaining())
	})

	t.Run("超预算 ⇒ 拒绝且不记账", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.1, 1e6) // 上限 1e5
		require.NoError(t, budget.Consume(9e4))

		err := budget.Consume(2e4)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrTurnoverBudgetExceeded)
		assert.Equal(t, 9e4, budget.Used(), "被拒绝的成交不得部分记账")
	})

	t.Run("换日 Reset 清空已用额度", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.1, 1e6)
		require.NoError(t, budget.Consume(9e4))

		require.NoError(t, budget.Reset(budgetDay.AddDate(0, 0, 1), 1e6))
		assert.Zero(t, budget.Used())
		assert.Equal(t, 1e5, budget.Remaining())
	})

	t.Run("权益非正/日期缺失 ⇒ Reset 拒绝（无预算不等于无约束）", func(t *testing.T) {
		t.Parallel()

		budget, err := NewTurnoverBudget(0.1)
		require.NoError(t, err)
		require.Error(t, budget.Reset(time.Time{}, 1e6))
		require.Error(t, budget.Reset(budgetDay, 0))
		require.Error(t, budget.Reset(budgetDay, -1))
	})

	t.Run("未初始化时拒绝记账与裁剪", func(t *testing.T) {
		t.Parallel()

		budget, err := NewTurnoverBudget(0.1)
		require.NoError(t, err)
		require.Error(t, budget.Consume(1))

		_, err = ClipToBudget(baseRequest(), clipperBounds(), budget)
		require.Error(t, err)

		_, err = ClipToBudget(baseRequest(), clipperBounds(), nil)
		require.Error(t, err, "缺预算对象不得当成无预算约束")
	})

	t.Run("预算充足 ⇒ 与 Clip 结果逐位一致，并记账", func(t *testing.T) {
		t.Parallel()

		bounds := clipperBounds()
		req := baseRequest() // 5 万股 × 10 元 = 50 万元
		want, err := Clip(req, bounds)
		require.NoError(t, err)

		budget := newBudget(t, 0.2, 1e7) // 上限 200 万元
		got, err := ClipToBudget(req, bounds, budget)
		require.NoError(t, err)

		assert.Equal(t, math.Float64bits(want.Quantity), math.Float64bits(got.Quantity))
		assert.Equal(t, math.Float64bits(want.Weight), math.Float64bits(got.Weight))
		assert.False(t, got.Clipped)
		assert.Equal(t, 5e5, budget.Used())
	})

	t.Run("预算不足 ⇒ 可见降级到剩余额度（floor 到整股）", func(t *testing.T) {
		t.Parallel()

		bounds := clipperBounds()
		req := baseRequest()              // 请求 5 万股 = 50 万元
		budget := newBudget(t, 0.02, 1e7) // 上限 20 万元 ⇒ 只剩 2 万股
		got, err := ClipToBudget(req, bounds, budget)
		require.NoError(t, err)

		assert.True(t, got.Clipped)
		assert.Equal(t, 20000.0, got.Quantity)
		assert.Contains(t, got.Reasons, "turnover_budget→200000.00")
		assert.Equal(t, 2e5, budget.Used(), "降级后预算刚好用尽")
		assert.Zero(t, budget.Remaining())
	})

	t.Run("剩余不足 1 股 ⇒ 拒绝（不返回 0 股）", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.2, 1e7)
		require.NoError(t, budget.Consume(2e6-5)) // 只剩 5 元，价格 10 元

		_, err := ClipToBudget(baseRequest(), clipperBounds(), budget)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrTurnoverBudgetExceeded)
	})

	t.Run("确定性：同一天重置后同一输入逐位一致", func(t *testing.T) {
		t.Parallel()

		bounds := clipperBounds()
		req := baseRequest()
		budget := newBudget(t, 0.02, 1e7)

		first, err := ClipToBudget(req, bounds, budget)
		require.NoError(t, err)

		require.NoError(t, budget.Reset(budgetDay, 1e7))
		second, err := ClipToBudget(req, bounds, budget)
		require.NoError(t, err)

		assert.Equal(t, math.Float64bits(first.Quantity), math.Float64bits(second.Quantity))
		assert.Equal(t, first, second)
	})

	t.Run("裁剪先于预算：边界拒绝时预算不扣减", func(t *testing.T) {
		t.Parallel()

		budget := newBudget(t, 0.2, 1e7)
		bad := baseRequest()
		bad.ADT = 0 // 流动性未知 ⇒ Clip 直接拒绝

		_, err := ClipToBudget(bad, clipperBounds(), budget)
		require.Error(t, err)
		assert.Zero(t, budget.Used(), "没成交就不该扣预算")
	})
}
