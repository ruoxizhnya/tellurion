package router

import (
	"math"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// postProcessFixture 造一组「一超多小」的权重：λ=1 时即似然占比 62:20:12:6。
func postProcessFixture(t *testing.T) Blend {
	t.Helper()
	ev := []Evidence{
		{Strategy: "delta", Prior: 1, Likelihood: 6},
		{Strategy: "alpha", Prior: 1, Likelihood: 62},
		{Strategy: "gamma", Prior: 1, Likelihood: 12},
		{Strategy: "beta", Prior: 1, Likelihood: 20},
	}
	b, err := BlendWeights(ev, BlendConfig{Shrinkage: 1})
	require.NoError(t, err)
	return b
}

// swappedPostProcess 是「把 cap 与 round 对调」后的同一套管线（只在本文件里用来证明
// 顺序不可交换）。
//
// 为什么要在用例里重写一遍而不是给 PostProcess 加个开关：顺序是**产品口径**，不是配置项。
// 加开关等于把「可以换顺序」写进 API；在用例里写死一份错的顺序，才是「钉住顺序」。
func swappedPostProcess(b Blend, cfg PostProcessConfig) []float64 {
	weights := make([]Weight, len(b.Weights))
	copy(weights, b.Weights)
	sort.Slice(weights, func(i, j int) bool { return weights[i].Strategy < weights[j].Strategy })

	// 1. 归一
	var total float64
	for i := range weights {
		total += weights[i].Weight
	}
	for i := range weights {
		weights[i].Weight /= total
	}
	// 2'. 取整（提前）
	if cfg.Grid > 0 {
		for i := range weights {
			weights[i].Weight = math.Round(weights[i].Weight/cfg.Grid) * cfg.Grid
		}
	}
	// 3'. 上限（后移）
	if cfg.MaxWeight > 0 {
		for i := range weights {
			if weights[i].Weight > cfg.MaxWeight {
				weights[i].Weight = cfg.MaxWeight
			}
		}
	}
	// 4. 再归一
	total = 0
	for i := range weights {
		total += weights[i].Weight
	}
	out := make([]float64, len(weights))
	for i := range weights {
		out[i] = weights[i].Weight / total
	}
	return out
}

// TestPostProcessOrderIsPinned 把顺序本身钉进用例。
//
// 对调 cap 与 round 会算出不同的数（下面的 1e-4 断言），所以顺序不是实现细节；只要有人
// 换序，这个用例与 TestPostProcessSwappedOrderDiffers 会一起红。
func TestPostProcessOrderIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []Step{StepNormalize, StepCap, StepRound, StepRenormalize}, PostProcessSteps(),
		"后处理顺序被改动了：调用方与报告都按这个顺序复算")
}

// TestPostProcessFixedOrderNumbers 钉住固定顺序算出来的具体数字。
//
// 上限 0.3333 **刻意不在取整粒度（0.01）上**：只有这样「先 cap 后 round」与「先 round
// 后 cap」才会得到不同的数（0.33 vs 0.3333），顺序才有可观测的差别。
func TestPostProcessFixedOrderNumbers(t *testing.T) {
	t.Parallel()

	b := postProcessFixture(t)
	result, err := PostProcess(b, PostProcessConfig{MaxWeight: 0.3333, Grid: 0.01})
	require.NoError(t, err)

	got := map[string]float64{}
	for _, w := range result.Blend.Weights {
		got[w.Strategy] = w.Weight
	}
	// 0.62 → cap 0.3333 → round 0.33；其余 0.20/0.12/0.06 不动；合计 0.71 → 再归一。
	assert.InDelta(t, 0.33/0.71, got["alpha"], 1e-12)
	assert.InDelta(t, 0.20/0.71, got["beta"], 1e-12)
	assert.InDelta(t, 0.12/0.71, got["gamma"], 1e-12)
	assert.InDelta(t, 0.06/0.71, got["delta"], 1e-12)
	assert.InDelta(t, 1.0, result.Blend.Sum(), 1e-12, "再归一之后的合计必须是 1")

	assert.Equal(t, []string{"alpha"}, result.Capped, "只有 alpha 触到上限")
	assert.Equal(t, []string{"alpha"}, result.Breaches,
		"再归一会把被压掉的份额放回去 —— alpha 最终仍高于上限，必须如实点名")
	assert.NoError(t, result.Blend.Verify(), "后处理产物必须可复算")
}

// TestPostProcessSwappedOrderDiffers 是「顺序不可交换」的证据。
//
// 若某天对调后两边的数相同，说明上限或取整有一步是摆设 —— 那时应当**删掉那一步**并在
// 报告里说明，而不是把订单顺序断言删掉让用例变绿。
func TestPostProcessSwappedOrderDiffers(t *testing.T) {
	t.Parallel()

	cfg := PostProcessConfig{MaxWeight: 0.3333, Grid: 0.01}
	correct, err := PostProcess(postProcessFixture(t), cfg)
	require.NoError(t, err)
	swapped := swappedPostProcess(postProcessFixture(t), cfg)

	require.Len(t, swapped, len(correct.Blend.Weights))
	var maxDiff float64
	for i, w := range correct.Blend.Weights {
		d := math.Abs(w.Weight - swapped[i])
		if d > maxDiff {
			maxDiff = d
		}
	}
	assert.Greater(t, maxDiff, 1e-4,
		"cap 与 round 对调后结果相同（最大差 %v）—— 那样这两步里必有一是摆设，应删掉并说明，而不是保留顺序断言", maxDiff)
}

// TestPostProcessRoundsTinyWeightToZero 钉住取整的真实后果，防止有人偷偷加保底。
func TestPostProcessRoundsTinyWeightToZero(t *testing.T) {
	t.Parallel()

	ev := []Evidence{
		{Strategy: "alpha", Prior: 1, Likelihood: 5000},
		{Strategy: "beta", Prior: 1, Likelihood: 3000},
		{Strategy: "gamma", Prior: 1, Likelihood: 2000},
		{Strategy: "speck", Prior: 1, Likelihood: 4},
	}
	b, err := BlendWeights(ev, BlendConfig{Shrinkage: 1})
	require.NoError(t, err)

	result, err := PostProcess(b, PostProcessConfig{Grid: 0.01})
	require.NoError(t, err)
	for _, w := range result.Blend.Weights {
		if w.Strategy == "speck" {
			assert.Zero(t, w.Weight, "低于半格的权重必须被取整归零（grid=0.01, w≈0.0004）")
		}
	}
	assert.Greater(t, result.Rounded, 0)
	assert.InDelta(t, 1.0, result.Blend.Sum(), 1e-12)
}

// TestPostProcessRejectsBadInput 把入口校验钉住。
func TestPostProcessRejectsBadInput(t *testing.T) {
	t.Parallel()

	good := postProcessFixture(t)

	t.Run("权重被篡改", func(t *testing.T) {
		tampered := good
		tampered.Weights = append([]Weight(nil), good.Weights...)
		tampered.Weights[0].Weight = math.Nextafter(tampered.Weights[0].Weight, 2)
		_, err := PostProcess(tampered, PostProcessConfig{Grid: 0.01})
		assert.ErrorIs(t, err, ErrDigestMismatch)
	})

	t.Run("空权重", func(t *testing.T) {
		empty := Blend{Lambda: 0}
		empty.Digest = blendDigest(empty)
		_, err := PostProcess(empty, PostProcessConfig{Grid: 0.01})
		assert.ErrorIs(t, err, ErrEmptyWeights)
	})

	t.Run("上限越界", func(t *testing.T) {
		_, err := PostProcess(good, PostProcessConfig{MaxWeight: 1.5})
		assert.ErrorIs(t, err, ErrInvalidMaxWeight)
	})

	t.Run("粒度越界", func(t *testing.T) {
		_, err := PostProcess(good, PostProcessConfig{Grid: -0.01})
		assert.ErrorIs(t, err, ErrInvalidGrid)
	})

	t.Run("粒度粗到把一切归零", func(t *testing.T) {
		// 四条等权（λ=0 纯先验）各 0.25，grid=1 ⇒ 全部取整为 0 ⇒ 再归一无质量可归。
		equal := routeBlend(t, map[string]float64{}, 0)
		_, err := PostProcess(equal, PostProcessConfig{Grid: 1})
		assert.ErrorIs(t, err, ErrZeroWeight)
	})
}

// TestPostProcessDeterministic 后处理也必须能复算。
func TestPostProcessDeterministic(t *testing.T) {
	t.Parallel()

	cfg := PostProcessConfig{MaxWeight: 0.3333, Grid: 0.01}
	base, err := PostProcess(postProcessFixture(t), cfg)
	require.NoError(t, err)
	for i := 0; i < 50; i++ {
		again, err := PostProcess(postProcessFixture(t), cfg)
		require.NoError(t, err)
		require.Equal(t, base.Blend.Digest, again.Blend.Digest, "第 %d 次后处理的摘要变了", i)
		require.Equal(t, base.Blend.Weights, again.Blend.Weights)
	}
}
