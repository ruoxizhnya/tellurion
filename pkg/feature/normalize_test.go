package feature

// V-20.P2（E-V20-1）判据：特征层归一化是唯一实现，且口径逐位钉死。
//
// 这个用例存在的理由不是「跑通」——归一化太容易写对又太容易「顺手优化」：
// 把总体标准差换成样本标准差、把 std == 0 改成输出 0、把 NaN 当 0 参与
// 求和，任何一处都会让 K1 的逐位一致失效，却不会让代码编译不过。
// 所以这里对每一类偏差都留一条会红的断言。

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mustSameBits 断言两个浮点切片逐位相同（NaN 视作同一位型）。
func mustSameBits(t *testing.T, want, got []float64, msg string) {
	t.Helper()
	require.Equal(t, len(want), len(got), msg)
	for i := range want {
		assert.Equal(t, bits(want[i]), bits(got[i]), "%s: 第 %d 位不是逐位一致（want %v got %v）", msg, i, want[i], got[i])
	}
}

func bits(f float64) uint64 { return math.Float64bits(f) }

func TestNormalization(t *testing.T) {
	t.Parallel()

	t.Run("截面 z-score：golden 值（总体标准差）", func(t *testing.T) {
		t.Parallel()
		// mean = 2.5，总体方差 = 5/4 = 1.25，std = sqrt(1.25)。
		// 期望值手算：±1.5/std 与 ±0.5/std。
		got, ok := CrossSectionZScore(map[string]float64{"a": 1, "b": 2, "c": 3, "d": 4})
		require.True(t, ok)

		assert.InDelta(t, -1.3416407864998738, got["a"], 1e-15)
		assert.InDelta(t, -0.44721359549995787, got["b"], 1e-15)
		assert.InDelta(t, 0.44721359549995787, got["c"], 1e-15)
		assert.InDelta(t, 1.3416407864998738, got["d"], 1e-15)

		// 反证：样本标准差（除以 n-1）会得到不同数值，本函数必须不是它。
		sampleStd := math.Sqrt(5.0 / 3.0)
		assert.Greater(t, math.Abs((1-2.5)/sampleStd-got["a"]), 1e-12,
			"口径必须是总体标准差（除以 n）；换成样本标准差这里会红")
	})

	t.Run("截面 z-score：样本不足与全等截面都不产出", func(t *testing.T) {
		t.Parallel()
		if _, ok := CrossSectionZScore(map[string]float64{"a": 1}); ok {
			t.Error("单点截面必须不产出（单点没有相对强弱）")
		}
		if _, ok := CrossSectionZScore(map[string]float64{}); ok {
			t.Error("空截面必须不产出")
		}
		if _, ok := CrossSectionZScore(map[string]float64{"a": 2, "b": 2, "c": 2}); ok {
			t.Error("全等截面（std == 0）必须不产出 —— 输出 0 是伪信号")
		}
	})

	t.Run("截面 z-score：NaN 是缺失，跳过统计且不出现在结果里", func(t *testing.T) {
		t.Parallel()
		got, ok := CrossSectionZScore(map[string]float64{
			"a": 1, "b": 2, "c": 3, "missing": math.NaN(),
		})
		require.True(t, ok, "3 个有效样本足够产出")

		_, present := got["missing"]
		assert.False(t, present, "缺失标的不得出现在结果里（更不能写成 0）")
		assert.InDelta(t, -1.224744871391589, got["a"], 1e-15)
		assert.InDelta(t, 1.224744871391589, got["c"], 1e-15)
	})

	t.Run("切片版与 map 版同口径（表达式 DSL 的 cs_zscore）", func(t *testing.T) {
		t.Parallel()
		got := CrossSectionZScoreSlice([]float64{1, math.NaN(), 2, 3, 4})
		require.Len(t, got, 5)
		assert.True(t, math.IsNaN(got[1]), "缺失位必须保持 NaN，保持下标对齐")
		assert.InDelta(t, -1.3416407864998738, got[0], 1e-15)
		assert.InDelta(t, 1.3416407864998738, got[4], 1e-15)

		assert.Empty(t, CrossSectionZScoreSlice(nil), "空输入返回空切片（不是 nil 也不是 [NaN]）")

		allNaN := CrossSectionZScoreSlice([]float64{math.NaN(), math.NaN()})
		require.Len(t, allNaN, 2)
		assert.True(t, math.IsNaN(allNaN[0]) && math.IsNaN(allNaN[1]), "全缺失截面必须全 NaN")

		flat := CrossSectionZScoreSlice([]float64{3, 3, 3})
		require.Len(t, flat, 3)
		for i, v := range flat {
			assert.True(t, math.IsNaN(v), "std == 0 时第 %d 位必须是 NaN，不是 0", i)
		}
	})

	t.Run("截面 rank：单调、并列取平均位次、缺失不参与", func(t *testing.T) {
		t.Parallel()
		got, ok := CrossSectionRank(map[string]float64{
			"a": 1, "b": 2, "c": 2, "d": 4, "missing": math.NaN(),
		})
		require.True(t, ok)

		assert.InDelta(t, 0.0, got["a"], 1e-15)
		assert.InDelta(t, 0.5, got["b"], 1e-15, "并列块 {b,c} 的平均位次 = (1+2)/2 = 1.5，除以 3")
		assert.InDelta(t, 0.5, got["c"], 1e-15)
		assert.InDelta(t, 1.0, got["d"], 1e-15)
		_, present := got["missing"]
		assert.False(t, present)

		if _, ok := CrossSectionRank(map[string]float64{"a": 1}); ok {
			t.Error("单点截面不得产出 rank")
		}
	})

	t.Run("截面 rank 对输入顺序不敏感（确定性）", func(t *testing.T) {
		t.Parallel()
		first := map[string]float64{"a": 1, "b": 2, "c": 2, "d": 4}
		got1, _ := CrossSectionRank(first)

		// 反向插入：map 遍历顺序由 Go 随机化，同一份数据两次调用也必须同结果。
		got2, _ := CrossSectionRank(map[string]float64{"d": 4, "c": 2, "b": 2, "a": 1})
		assert.Equal(t, got1, got2, "并列位次不得依赖遍历顺序")

		for i := 0; i < 20; i++ {
			again, _ := CrossSectionRank(first)
			assert.Equal(t, bits(got1["b"]), bits(again["b"]))
		}
	})

	t.Run("时序标准化：只用拟合窗内的样本", func(t *testing.T) {
		t.Parallel()
		values := []float64{1, 2, 3, 4}
		dates := []time.Time{
			time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 8, 6, 0, 0, 0, 0, time.UTC),
		}
		spec := Spec{Kind: NormTimeSeriesStandardize, Window: 2, AsOf: dates[3]}
		got, err := TimeSeriesStandardize(values, dates, spec)
		require.NoError(t, err)
		require.Len(t, got, 4)

		// 窗 [3,4]：mean 3.5，总体 std = 0.5 ⇒ -1 / +1；窗外不产出。
		assert.True(t, math.IsNaN(got[0]) && math.IsNaN(got[1]), "窗口外的历史不得参与产出")
		assert.InDelta(t, -1.0, got[2], 1e-15)
		assert.InDelta(t, 1.0, got[3], 1e-15)
	})

	t.Run("时序标准化：拟合窗含未来即拒绝", func(t *testing.T) {
		t.Parallel()
		dates := []time.Time{
			time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC),
		}
		spec := Spec{Kind: NormTimeSeriesStandardize, AsOf: dates[1]} // 右端卡在中间
		out, err := TimeSeriesStandardize([]float64{1, 2, 3}, dates, spec)
		assert.True(t, errors.Is(err, ErrFutureLeak), "窗口含未来必须报 ErrFutureLeak，得到 %v", err)
		assert.Nil(t, out, "拒绝时不得返回半成品（否则调用方可能继续用）")
	})

	t.Run("时序标准化：NaN 跳过、全等窗口不产出、长度不一致报错", func(t *testing.T) {
		t.Parallel()
		dates := []time.Time{
			time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC),
		}
		got, err := TimeSeriesStandardize([]float64{1, math.NaN(), 3}, dates,
			Spec{Kind: NormTimeSeriesStandardize})
		require.NoError(t, err)
		// 有效样本 {1,3}：mean 2，std 1 ⇒ -1 / NaN / +1。
		assert.InDelta(t, -1.0, got[0], 1e-15)
		assert.True(t, math.IsNaN(got[1]), "缺失位保持 NaN")
		assert.InDelta(t, 1.0, got[2], 1e-15)

		flat, err := TimeSeriesStandardize([]float64{5, 5}, dates[:2], Spec{Kind: NormTimeSeriesStandardize})
		require.NoError(t, err)
		for i, v := range flat {
			assert.True(t, math.IsNaN(v), "全等窗口第 %d 位必须是 NaN", i)
		}

		_, err = TimeSeriesStandardize([]float64{1, 2}, dates, Spec{Kind: NormTimeSeriesStandardize})
		assert.True(t, errors.Is(err, ErrBadNormWindow), "长度不一致必须报错，得到 %v", err)
	})

	t.Run("对数收益：golden 值与非正价格", func(t *testing.T) {
		t.Parallel()
		got := LogReturns([]float64{100, 110, 121})
		require.Len(t, got, 3)
		assert.True(t, math.IsNaN(got[0]), "首位没有前值 ⇒ NaN")
		assert.InDelta(t, 0.09531017980432493, got[1], 1e-15)
		assert.InDelta(t, 0.09531017980432493, got[2], 1e-15)

		dirty := LogReturns([]float64{100, 0, -1, 121})
		assert.True(t, math.IsNaN(dirty[1]), "零价格不得算出收益")
		assert.True(t, math.IsNaN(dirty[2]), "负价格不得算出收益")
		assert.True(t, math.IsNaN(dirty[3]), "前值为负时后一位也不得产出")
	})

	t.Run("口径描述：缺版本/未知方法/负窗口一律拒绝", func(t *testing.T) {
		t.Parallel()
		if err := (Spec{}).WithDefaults().Validate(); !errors.Is(err, ErrUnknownNormKind) {
			t.Errorf("零值口径必须被拒（未知方法），得到 %v", err)
		}
		if err := (Spec{Kind: NormCrossSectionZScore}).Validate(); !errors.Is(err, ErrUnknownNormKind) {
			t.Errorf("缺版本号必须被拒（缺版本 = 不可复现），得到 %v", err)
		}
		if err := (Spec{Kind: NormCrossSectionZScore, Version: NormVersionV1, Window: -1}).Validate(); !errors.Is(err, ErrBadNormWindow) {
			t.Errorf("负窗口必须被拒，得到 %v", err)
		}
		require.NoError(t, (Spec{Kind: NormCrossSectionZScore, Version: NormVersionV1}).Validate())
	})

	t.Run("口径指纹：稳定且对窗口/方法敏感", func(t *testing.T) {
		t.Parallel()
		asOf := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
		base := Spec{Kind: NormCrossSectionZScore, Version: NormVersionV1, Window: 60, AsOf: asOf}
		fp := base.Fingerprint()
		assert.Equal(t, "cs_zscore/v1/w=60/asof=2026-09-01T00:00:00Z", fp)
		assert.Equal(t, fp, Spec{Kind: NormCrossSectionZScore, Version: "v1", Window: 60, AsOf: asOf.UTC()}.Fingerprint(),
			"同一口径必须得到同一串（AsOf 时区不影响）")

		longer := base
		longer.Window = 120
		assert.NotEqual(t, fp, longer.Fingerprint(), "窗口变了指纹必须变，否则复现不了")

		other := base
		other.Kind = NormCrossSectionRank
		assert.NotEqual(t, fp, other.Fingerprint(), "方法变了指纹必须变")
	})

	t.Run("确定性：同输入两次逐位一致", func(t *testing.T) {
		t.Parallel()
		in := map[string]float64{"a": 1.1, "b": 2.2, "c": 3.3, "d": math.NaN()}
		first, _ := CrossSectionZScore(in)
		second, _ := CrossSectionZScore(in)
		assert.Equal(t, first, second)

		sl := []float64{1.1, 2.2, 3.3}
		mustSameBits(t, CrossSectionZScoreSlice(sl), CrossSectionZScoreSlice(sl), "切片版两次调用")
		mustSameBits(t, LogReturns([]float64{1, 2, 4}), LogReturns([]float64{1, 2, 4}), "对数收益两次调用")
	})
}
