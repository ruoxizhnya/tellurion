package router

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 分段属于「样本序号」：训练 [0,120)、评估 [120,200)，两段相接不重叠。
const (
	fixtureSamples  = 200
	fixtureTrainEnd = 120
)

// oosFixture 是 OOS 用例的确定性夹具（不用随机数：报告里的数字必须能被人手算复核）。
//
// 生成规则：returns[t] = base + wiggle，奇数期取反（base 取训练段或评估段那份）。
// 训练段只有 alpha 明显赚钱、gamma 亏钱；评估段 alpha 的优势缩小。
// 期望：λ=0.5 时权重向 alpha 倾斜，评估段组合收益高于等权基线。
func oosFixture() []StrategyReturns {
	specs := []struct {
		strategy  string
		trainBase float64
		evalBase  float64
		wiggle    float64
	}{
		{"alpha", 0.0020, 0.0015, 0.001},
		{"gamma", -0.0010, -0.0005, 0.001},
		{"beta", 0.0005, 0.0005, 0.001},
	}
	out := make([]StrategyReturns, 0, len(specs))
	for _, spec := range specs {
		returns := make([]float64, fixtureSamples)
		for t := 0; t < fixtureSamples; t++ {
			base := spec.trainBase
			if t >= fixtureTrainEnd {
				base = spec.evalBase
			}
			w := spec.wiggle
			if t%2 == 1 {
				w = -w
			}
			returns[t] = base + w
		}
		out = append(out, StrategyReturns{Strategy: spec.strategy, Returns: returns})
	}
	return out
}

func fixtureSplit() OOSSplit {
	return OOSSplit{
		Train: Segment{Start: 0, End: fixtureTrainEnd},
		Eval:  Segment{Start: fixtureTrainEnd, End: fixtureSamples},
	}
}

// TestBlendOOSGain 是 E-V42-4 的判据本体：训练段定权重、评估段必须超过等权基线。
//
// 同时把报告要用的数字原样打出来（`go test ./pkg/router -run TestBlendOOSGain -v`），
// `reports/v2/E-V42-4/blend-oos.md` 里的数字就是这次实跑的转写，不是手写估计。
func TestBlendOOSGain(t *testing.T) {
	report, err := BlendOOS(oosFixture(), fixtureSplit(), OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}})
	require.NoError(t, err)
	require.True(t, report.Passed)

	// 分段结构：训练段先于评估段、两段不重叠（报告要证明的第一件事）。
	assert.Equal(t, fixtureSplit(), report.Split)
	assert.LessOrEqual(t, report.Split.Train.End, report.Split.Eval.Start, "训练段必须在评估段之前")
	assert.Equal(t, 120, report.Split.Train.Len())
	assert.Equal(t, 80, report.Split.Eval.Len())

	// 方向性断言：训练段最强的 alpha 拿到最大权重，评估段增益为正。
	aw, _ := report.Weights.WeightOf("alpha")
	bw, _ := report.Weights.WeightOf("beta")
	gw, _ := report.Weights.WeightOf("gamma")
	assert.Greater(t, aw, bw)
	assert.Greater(t, bw, gw)
	assert.Greater(t, report.Gain, 0.0, "增益必须为正才算通过")

	// 报告数字（md 报告从这里转写）。
	t.Logf("train=[%d,%d) eval=[%d,%d) samples=%d λ=%.2f",
		report.Split.Train.Start, report.Split.Train.End,
		report.Split.Eval.Start, report.Split.Eval.End, report.Samples, report.Weights.Lambda)
	t.Logf("train_digest=%s\neval_digest=%s\nweights_digest=%s",
		report.TrainDigest, report.EvalDigest, report.Weights.Digest)
	t.Logf("| strategy | train_mean | likelihood | weight | eval_mean | contribution |")
	t.Logf("|---|---|---|---|---|---|")
	for _, s := range report.Strategies {
		lik := trainLikelihood(s.TrainMean)
		t.Logf("| %s | %.6f | %.6f | %.6f | %.6f | %.8f |",
			s.Strategy, s.TrainMean, lik, s.Weight, s.EvalMean, s.Contribution)
	}
	t.Logf("blend_eval_mean=%.8f baseline_eval_mean=%.8f gain=%.8f", report.BlendEvalMean, report.BaselineEvalMean, report.Gain)
	t.Logf("blend_hit=%.4f baseline_hit=%.4f", report.BlendHit, report.BaselineHit)
	t.Logf("%s", report.Weights.Explain())

	// 报告可解释性：每条策略都留了训练段均值 → 似然 → 权重的链条。
	for _, s := range report.Strategies {
		assert.NotZero(t, s.Weight, "%s 的权重不该为 0（先验份仍在）", s.Strategy)
	}
	// 组合评估段均值必须等于各策略贡献之和（报告的算术自洽）。
	var contributionSum float64
	for _, s := range report.Strategies {
		contributionSum += s.Contribution
	}
	assert.InDelta(t, report.BlendEvalMean, contributionSum, 1e-15)
}

// TestBlendOOSWeightsIgnoreEvalRows 是「没偷看未来」的机器证据。
//
// 把评估段的收益整体放大一千倍（并且平移），权重摘要必须纹丝不动 —— 权重只由训练段
// 决定；变的只能是评估段指纹与报告里的评估数字。
func TestBlendOOSWeightsIgnoreEvalRows(t *testing.T) {
	split := fixtureSplit()
	base, err := BlendOOS(oosFixture(), split, OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}})
	require.NoError(t, err)

	mutated := oosFixture()
	for i := range mutated {
		for t := split.Eval.Start; t < split.Eval.End; t++ {
			mutated[i].Returns[t] = mutated[i].Returns[t]*1000 + 0.5
		}
	}
	after, err := BlendOOS(mutated, split, OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}})
	require.NoError(t, err, "评估段被放大后增益更大，不该变成错误")

	assert.Equal(t, base.Weights.Digest, after.Weights.Digest,
		"评估段改了，权重摘要却变了 —— 说明权重读到了评估段（偷看未来）")
	assert.Equal(t, base.Weights.Weights, after.Weights.Weights, "权重必须逐位一致")
	assert.Equal(t, base.TrainDigest, after.TrainDigest, "训练段没动，指纹不该变")
	assert.NotEqual(t, base.EvalDigest, after.EvalDigest, "评估段指纹必须变（证明改的确实是评估段）")
	assert.NotEqual(t, base.BlendEvalMean, after.BlendEvalMean, "评估数字该跟着评估段变")
}

// TestBlendOOSRejectsOverlap 钉住分段校验：重叠区间一律拒绝，不给「顺手套用」留口子。
func TestBlendOOSRejectsOverlap(t *testing.T) {
	t.Parallel()

	series := oosFixture()

	cases := []struct {
		name  string
		split OOSSplit
		want  error
	}{
		{
			name:  "训练段压进评估段",
			split: OOSSplit{Train: Segment{Start: 0, End: 130}, Eval: Segment{Start: 120, End: 200}},
			want:  ErrSegmentsOverlap,
		},
		{
			name:  "完全重合",
			split: OOSSplit{Train: Segment{Start: 0, End: 200}, Eval: Segment{Start: 0, End: 200}},
			want:  ErrSegmentsOverlap,
		},
		{
			name:  "评估段为空",
			split: OOSSplit{Train: Segment{Start: 0, End: 120}, Eval: Segment{Start: 120, End: 120}},
			want:  ErrEmptySegment,
		},
		{
			name:  "越界",
			split: OOSSplit{Train: Segment{Start: 0, End: 120}, Eval: Segment{Start: 120, End: 201}},
			want:  ErrOutOfRange,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := BlendOOS(series, tc.split, OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}})
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)
		})
	}

	// 允许两段之间留空档：那不是重叠。
	gap := OOSSplit{Train: Segment{Start: 0, End: 100}, Eval: Segment{Start: 120, End: 200}}
	_, err := BlendOOS(series, gap, OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}})
	assert.NoError(t, err, "留空档的合法分段不该被拒")
}

// TestBlendOOSNoGainRejected 钉住 E-V42-4 的失败态：无增益（或增益不够）必须拒绝，
// 不允许「先启用再说」。
func TestBlendOOSNoGainRejected(t *testing.T) {
	t.Parallel()

	// 训练段说 alpha 最好、评估段却反转 —— 融合会押错方向，增益为负。
	reversed := []StrategyReturns{
		{Strategy: "alpha", Returns: flatThen(0.0020, -0.0010)},
		{Strategy: "beta", Returns: flatThen(0.0005, 0.0005)},
		{Strategy: "gamma", Returns: flatThen(-0.0010, 0.0020)},
	}
	report, err := BlendOOS(reversed, fixtureSplit(), OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNoOOSGain)
	assert.False(t, report.Passed, "失败的报告不得标通过")
	assert.Less(t, report.Gain, 0.0, "反转夹具的增益应为负")

	// 增益为正但低于门槛：同样拒绝（门槛是「至少这么多」而不是「正就行」）。
	tight := OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}, MinGain: 0.01}
	_, err = BlendOOS(oosFixture(), fixtureSplit(), tight)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNoOOSGain, "增益 4bp 低于 100bp 门槛时必须红")
}

// TestBlendOOSRejectsBadSeries 把入口校验钉住。
func TestBlendOOSRejectsBadSeries(t *testing.T) {
	t.Parallel()

	t.Run("长度不一致", func(t *testing.T) {
		t.Parallel()
		series := []StrategyReturns{
			{Strategy: "a", Returns: make([]float64, fixtureSamples)},
			{Strategy: "b", Returns: make([]float64, fixtureSamples-1)},
		}
		_, err := BlendOOS(series, fixtureSplit(), OOSConfig{})
		assert.ErrorIs(t, err, ErrSeriesMismatch)
	})

	t.Run("NaN 收益", func(t *testing.T) {
		t.Parallel()
		series := oosFixture()
		series[0].Returns[0] = math.NaN()
		_, err := BlendOOS(series, fixtureSplit(), OOSConfig{})
		assert.ErrorIs(t, err, ErrNonFiniteReturn)
	})

	t.Run("空序列", func(t *testing.T) {
		t.Parallel()
		_, err := BlendOOS(nil, fixtureSplit(), OOSConfig{})
		assert.ErrorIs(t, err, ErrNoEvidence)
	})
}

// flatThen 生成「前 120 期 train、后 80 期 eval」的平坦序列（夹具辅助）。
func flatThen(train, eval float64) []float64 {
	out := make([]float64, fixtureSamples)
	for t := range out {
		if t < fixtureTrainEnd {
			out[t] = train
		} else {
			out[t] = eval
		}
	}
	return out
}

// 确保 Explain 输出在报告里可读（避免有人把它改成一行 JSON 后报告失真）。
func TestBlendOOSExplainRendering(t *testing.T) {
	t.Parallel()

	report, err := BlendOOS(oosFixture(), fixtureSplit(), OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}})
	require.NoError(t, err)

	explain := report.Weights.Explain()
	assert.True(t, strings.Contains(explain, "likelihood"), "可解释账要列出似然列：%s", explain)
	assert.True(t, strings.Contains(explain, fmt.Sprintf("%.17g", report.Weights.Sum())), "可解释账要带权重合计")
}
