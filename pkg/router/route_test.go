package router

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// routeBlend 造一份可复算的权重（λ=0 的等权先验，或 λ=1 的纯似然）。
func routeBlend(t *testing.T, likelihoods map[string]float64, shrinkage float64) Blend {
	t.Helper()
	var ev []Evidence
	for _, name := range []string{"gamma", "alpha", "beta"} { // 故意乱序喂进去
		ev = append(ev, Evidence{Strategy: name, Prior: 1, Likelihood: likelihoods[name]})
	}
	b, err := BlendWeights(ev, BlendConfig{Shrinkage: shrinkage})
	require.NoError(t, err)
	return b
}

// TestRouteSplitsBudgetExactly 钉住「权重 → 预算」的整数换算与 Σ预算 == 预算。
func TestRouteSplitsBudgetExactly(t *testing.T) {
	t.Parallel()

	// λ=1、似然 5:3:2 ⇒ 权重 0.5 / 0.3 / 0.2。
	b := routeBlend(t, map[string]float64{"alpha": 5, "beta": 3, "gamma": 2}, 1)
	alloc, err := Route(b, 1000, 10)
	require.NoError(t, err)

	require.Len(t, alloc, 3)
	assert.Equal(t, "alpha", alloc[0].Strategy, "输出必须按策略名升序")
	assert.Equal(t, "beta", alloc[1].Strategy)
	assert.Equal(t, "gamma", alloc[2].Strategy)
	assert.InDelta(t, 500, alloc[0].Budget, 1e-9)
	assert.InDelta(t, 300, alloc[1].Budget, 1e-9)
	assert.InDelta(t, 200, alloc[2].Budget, 1e-9)
	assert.InDelta(t, 1000, Total(alloc), 1e-9, "Σ预算必须等于预算")
}

// TestRouteRemainderIsDeterministic 钉住取整余数的分配规则：大权重优先、同权按名字。
func TestRouteRemainderIsDeterministic(t *testing.T) {
	t.Parallel()

	// 三个等权（λ=0 纯先验）⇒ 33.33 格 × 3，余 1 格给字典序最前的 alpha。
	b := routeBlend(t, map[string]float64{}, 0)
	alloc, err := Route(b, 100, 1)
	require.NoError(t, err)

	assert.InDelta(t, 34, alloc[0].Budget, 1e-9, "余数第一格该给 alpha（同权按名字升序）")
	assert.InDelta(t, 33, alloc[1].Budget, 1e-9)
	assert.InDelta(t, 33, alloc[2].Budget, 1e-9)
	assert.InDelta(t, 100, Total(alloc), 1e-9)

	// 多次调用逐位一致（余数分配不依赖任何 map 迭代顺序）。
	for i := 0; i < 50; i++ {
		again, err := Route(b, 100, 1)
		require.NoError(t, err)
		require.Equal(t, alloc, again, "第 %d 次路由结果变了", i)
	}
}

// TestRouteRejectsBadInput 把入口校验钉住：不替调用方猜零头去哪儿，也不接受被改过的权重。
func TestRouteRejectsBadInput(t *testing.T) {
	t.Parallel()

	b := routeBlend(t, map[string]float64{"alpha": 5, "beta": 3, "gamma": 2}, 1)

	t.Run("tick 非正", func(t *testing.T) {
		_, err := Route(b, 100, 0)
		assert.ErrorIs(t, err, ErrInvalidTick)
	})

	t.Run("预算非正", func(t *testing.T) {
		_, err := Route(b, 0, 1)
		assert.ErrorIs(t, err, ErrInvalidBudget)
	})

	t.Run("预算不是 tick 整数倍", func(t *testing.T) {
		_, err := Route(b, 1000, 300)
		assert.ErrorIs(t, err, ErrInvalidBudget)
	})

	t.Run("权重被篡改", func(t *testing.T) {
		tampered := b
		tampered.Weights = append([]Weight(nil), b.Weights...)
		tampered.Weights[0].Weight = math.Nextafter(tampered.Weights[0].Weight, 2)
		_, err := Route(tampered, 100, 1)
		assert.ErrorIs(t, err, ErrDigestMismatch)
	})
}

// TestRouteVaryingBudgetStaysExact 扩一圈边界：预算与 tick 变小时仍然分毫不差。
func TestRouteVaryingBudgetStaysExact(t *testing.T) {
	t.Parallel()

	b := routeBlend(t, map[string]float64{"alpha": 5, "beta": 3, "gamma": 2}, 1)
	for _, tc := range []struct{ budget, tick float64 }{
		{10, 1}, {7, 1}, {1000, 100}, {12345, 5}, {3, 3},
	} {
		alloc, err := Route(b, tc.budget, tc.tick)
		require.NoError(t, err, "budget=%v tick=%v", tc.budget, tc.tick)
		assert.InDelta(t, tc.budget, Total(alloc), 1e-9, "budget=%v tick=%v 的 Σ预算不对", tc.budget, tc.tick)
		for _, a := range alloc {
			assert.GreaterOrEqual(t, a.Budget, 0.0)
		}
	}
}
