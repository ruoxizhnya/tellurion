package router

import (
	"math"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// likelihoodUnit 是似然的缩放因子（2^-12，二进制精确）。
//
// 下面四个似然取 1/3、1/7、1/9、1/11 再缩放：这四个数的二进制表示都除不尽，**不同加法
// 顺序会得到差一个 ulp 的和**。这正是「按输入顺序累加」会露馅的地方 —— 用 0.1/0.2/0.3
// 这种「人看着不顺眼、机器算着刚好相等」的数当夹具，会把顺序依赖放过去。
const likelihoodUnit = 1.0 / 4096

// blendFixture 是融合用例的固定证据（顺序特意打乱：等宽先验 + 只有 alpha 训练段最强）。
func blendFixture() []Evidence {
	return []Evidence{
		{Strategy: "gamma", Prior: 0.25, Likelihood: 0, Samples: 120},
		{Strategy: "alpha", Prior: 0.25, Likelihood: likelihoodUnit / 3, Samples: 120},
		{Strategy: "beta", Prior: 0.25, Likelihood: likelihoodUnit / 7, Samples: 120},
		{Strategy: "delta", Prior: 0.25, Likelihood: likelihoodUnit / 9, Samples: 120},
		{Strategy: "epsilon", Prior: 0.25, Likelihood: likelihoodUnit / 11, Samples: 120},
	}
}

// TestBlendWeightsDeterministic 钉住口径 1：同样的证据与参数，权重逐位一致。
//
// 反证方向：把 BlendWeights 改成「按输入顺序累加」或「map 遍历累加」，本用例的
// 乱序子用例会红（浮点加法不满足结合律，末位会变）。
func TestBlendWeightsDeterministic(t *testing.T) {
	t.Parallel()

	base, err := BlendWeights(blendFixture(), BlendConfig{Shrinkage: 0.5})
	require.NoError(t, err)

	t.Run("重复调用逐位一致", func(t *testing.T) {
		for i := 0; i < 50; i++ {
			got, err := BlendWeights(blendFixture(), BlendConfig{Shrinkage: 0.5})
			require.NoError(t, err)
			require.Equal(t, base.Digest, got.Digest, "第 %d 次复算的摘要变了", i)
			require.Equal(t, base.Weights, got.Weights, "第 %d 次复算的权重逐位不一致", i)
		}
	})

	t.Run("输入顺序不影响权重", func(t *testing.T) {
		rng := rand.New(rand.NewSource(42)) // 固定种子：失败可复现
		ev := blendFixture()
		for i := 0; i < 200; i++ {
			rng.Shuffle(len(ev), func(a, b int) { ev[a], ev[b] = ev[b], ev[a] })
			got, err := BlendWeights(ev, BlendConfig{Shrinkage: 0.5})
			require.NoError(t, err)
			require.Equal(t, base.Digest, got.Digest, "打乱输入后摘要变了（第 %d 次）", i)
		}
	})

	t.Run("输出恒按策略名升序", func(t *testing.T) {
		var names []string
		for _, w := range base.Weights {
			names = append(names, w.Strategy)
		}
		sorted := append([]string(nil), names...)
		sort.Strings(sorted)
		assert.Equal(t, sorted, names, "输出顺序必须只由策略名决定")
	})

	t.Run("权重合计为 1", func(t *testing.T) {
		assert.InDelta(t, 1.0, base.Sum(), 1e-12)
	})
}

// TestBlendShrinkageEndpoints 钉住 λ 的语义：0 纯先验、1 纯似然。
func TestBlendShrinkageEndpoints(t *testing.T) {
	t.Parallel()

	ev := blendFixture()

	priorOnly, err := BlendWeights(ev, BlendConfig{Shrinkage: 0})
	require.NoError(t, err)
	for _, w := range priorOnly.Weights {
		assert.InDelta(t, w.PriorNorm, w.Weight, 1e-15, "λ=0 时权重应等于归一先验（%s）", w.Strategy)
	}

	likelihoodOnly, err := BlendWeights(ev, BlendConfig{Shrinkage: 1})
	require.NoError(t, err)
	for _, w := range likelihoodOnly.Weights {
		assert.InDelta(t, w.LikelihoodNorm, w.Weight, 1e-15, "λ=1 时权重应等于归一似然（%s）", w.Strategy)
	}

	// 端点的先后关系：alpha 训练段最强，λ 越大权重越大；lambda=1 时 gamma 归零。
	mid, err := BlendWeights(ev, BlendConfig{Shrinkage: 0.5})
	require.NoError(t, err)
	pw, _ := priorOnly.WeightOf("alpha")
	lw, _ := likelihoodOnly.WeightOf("alpha")
	mw, _ := mid.WeightOf("alpha")
	assert.Less(t, pw, mw, "λ 增大应让训练段强的策略权重上升")
	assert.Less(t, mw, lw)

	gw, _ := likelihoodOnly.WeightOf("gamma")
	assert.Zero(t, gw, "训练段没有似然的策略在 λ=1 时权重必须为 0")
}

// TestBlendExplainable 钉住口径 3：五项数字齐全且互相自洽。
func TestBlendExplainable(t *testing.T) {
	t.Parallel()

	b, err := BlendWeights(blendFixture(), BlendConfig{Shrinkage: 0.3})
	require.NoError(t, err)

	var priorMass, likelihoodMass float64
	for _, w := range b.Weights {
		priorMass += w.Prior
		likelihoodMass += w.Likelihood
	}
	for _, w := range b.Weights {
		assert.InDelta(t, w.Prior/priorMass, w.PriorNorm, 1e-15, "%s 的归一先验不可复算", w.Strategy)
		assert.InDelta(t, w.Likelihood/likelihoodMass, w.LikelihoodNorm, 1e-15, "%s 的归一似然不可复算", w.Strategy)
		assert.InDelta(t, 0.7*w.PriorNorm+0.3*w.LikelihoodNorm, w.Weight, 1e-15, "%s 的权重不是 (1-λ)p̂+λl̂", w.Strategy)
	}

	explain := b.Explain()
	for _, s := range []string{"alpha", "beta", "gamma", "delta", "epsilon", "λ=0.3000", b.Digest} {
		assert.Contains(t, explain, s, "可解释账缺 %q —— 缺项即视为不可解释", s)
	}
}

// TestBlendVerifyRejectsTamper 钉住「权重必须能复算」：改一位就该被抓住。
func TestBlendVerifyRejectsTamper(t *testing.T) {
	t.Parallel()

	b, err := BlendWeights(blendFixture(), BlendConfig{Shrinkage: 0.5})
	require.NoError(t, err)
	require.NoError(t, b.Verify())

	tampered := b
	tampered.Weights = append([]Weight(nil), b.Weights...)
	tampered.Weights[0].Weight = math.Nextafter(tampered.Weights[0].Weight, 2)

	err = tampered.Verify()
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDigestMismatch)

	// 拿掉摘要（例如手工拼一个 Blend）同样不算通过。
	blank := b
	blank.Digest = ""
	assert.ErrorIs(t, blank.Verify(), ErrDigestMismatch)
}

// TestBlendRejectsBadEvidence 把入口校验钉住：坏输入不许算出一个「看起来正常」的权重。
func TestBlendRejectsBadEvidence(t *testing.T) {
	t.Parallel()

	good := Evidence{Strategy: "a", Prior: 1, Likelihood: 1}

	cases := []struct {
		name string
		ev   []Evidence
		cfg  BlendConfig
		want error
	}{
		{"空证据", nil, BlendConfig{Shrinkage: 0.5}, ErrNoEvidence},
		{"空策略名", []Evidence{{Strategy: "", Prior: 1, Likelihood: 1}}, BlendConfig{Shrinkage: 0.5}, ErrEmptyStrategy},
		{"重复策略", []Evidence{good, good}, BlendConfig{Shrinkage: 0.5}, ErrDuplicateStrategy},
		{"负先验", []Evidence{{Strategy: "a", Prior: -1, Likelihood: 1}}, BlendConfig{Shrinkage: 0.5}, ErrNegativeEvidence},
		{"NaN 似然", []Evidence{{Strategy: "a", Prior: 1, Likelihood: math.NaN()}}, BlendConfig{Shrinkage: 0.5}, ErrNegativeEvidence},
		{"λ 越界", []Evidence{good}, BlendConfig{Shrinkage: 1.5}, ErrShrinkageRange},
		{"先验全零", []Evidence{{Strategy: "a", Prior: 0, Likelihood: 1}}, BlendConfig{Shrinkage: 0.5}, ErrZeroPrior},
		{"似然全零且 λ>0", []Evidence{{Strategy: "a", Prior: 1, Likelihood: 0}}, BlendConfig{Shrinkage: 0.5}, ErrZeroLikelihood},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := BlendWeights(tc.ev, tc.cfg)
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)
		})
	}

	// λ=0 时似然不参与，全零似然必须放行（否则纯先验也用不了）。
	_, err := BlendWeights([]Evidence{{Strategy: "a", Prior: 1, Likelihood: 0}}, BlendConfig{Shrinkage: 0})
	assert.NoError(t, err)

	// 错误文案要能定位到策略，别只给一句「参数不对」。
	_, err = BlendWeights([]Evidence{good, {Strategy: "a"}}, BlendConfig{})
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "a"), "错误文案应点名策略：%v", err)
}
