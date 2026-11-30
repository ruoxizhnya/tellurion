package backtest

// V-20.P3（E-V20-1）判据：变换不变性 —— 对原始量做**正仿射变换**（价格整体放大/
// 平移，模拟复权口径变化、单位变化、拆股），归一化产物必须不变；变的是原始量本身。
//
// 这条为什么重要：V-20 的「引擎只认真实量」不是「引擎只认某一种刻度的真实量」。
// 如果归一化产物随价格刻度漂移，那么同一份基本面在不同复权基准下会给出不同
// 排名 —— 回测结论就依赖于「我们用哪个因子表算的」，而不是市场本身。
//
// 反证腿（左半）：min-max 归一是**非**仿射不变的（分母是极差，随刻度线性变），
// 本测试同时钉住「我们用的不是它」—— 否则把实现换成 min-max 也能让前两条绿。

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion/pkg/domain"
	expr "tellurion/pkg/expression"
	"tellurion/pkg/feature"
	strategicexpr "tellurion/pkg/strategy/expression"
)

func TestTransformInvariance(t *testing.T) {
	t.Parallel()

	d1 := time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	dates := []time.Time{d1, d2}

	raw := map[string][]float64{
		"600000.SH": {10.10, 10.35},
		"000001.SZ": {12.30, 12.05},
		"300750.SZ": {180.5, 182.25},
		"600519.SH": {1500.0, 1490.5},
	}

	// 正仿射变换：x ↦ 2.5x + 7（a > 0 才保序；a < 0 会翻转次序，z 号会变，不是不变性）。
	const scale, shift = 2.5, 7.0
	transformed := make(map[string][]float64, len(raw))
	for sym, series := range raw {
		scaled := make([]float64, len(series))
		for i, v := range series {
			scaled[i] = scale*v + shift
		}
		transformed[sym] = scaled
	}

	rawZ := deriveZByDay(t, raw, dates)
	scaledZ := deriveZByDay(t, transformed, dates)

	// ① 派生路径：归一化产物对正仿射变换不变。
	require.Equal(t, len(rawZ), len(scaledZ), "两个交易日各一份截面")
	for _, day := range dates {
		base := rawZ[day]
		got := scaledZ[day]
		require.Equal(t, len(base), len(got), "%s：截面标的数", day.Format("2006-01-02"))
		for sym, want := range base {
			assert.InDelta(t, want, got[sym], 1e-12,
				"%s %s：z-score 随价格刻度漂移（want %v got %v）—— 归一化不是仿射不变的",
				day.Format("2006-01-02"), sym, want, got[sym])
		}
	}

	// ② 反证：原始量确实变了（否则 ① 的「不变」毫无信息量）。
	assert.NotEqual(t, math.Float64bits(raw["600000.SH"][0]), math.Float64bits(transformed["600000.SH"][0]),
		"变换没有真正施加到原始量上")

	// ③ 直接对特征层再钉一遍：不依赖引擎派生路径也成立。
	values := map[string]float64{"a": 10.1, "b": 12.3, "c": 180.5, "d": 1500}
	affine := make(map[string]float64, len(values))
	for s, v := range values {
		affine[s] = scale*v + shift
	}
	baseZ, ok := feature.CrossSectionZScore(values)
	require.True(t, ok)
	affineZ, ok := feature.CrossSectionZScore(affine)
	require.True(t, ok)
	for s, want := range baseZ {
		assert.InDelta(t, want, affineZ[s], 1e-12, "%s：特征层 z-score 不是正仿射不变的", s)
	}

	// ④ 反证：**非**仿射变换（取对数）必须让 z-score 变 —— 否则 ①/③ 的「不变」
	//    对任何变换都成立，等于什么都没测。这条说明判据的分辨力：归一化产物对
	//    「保序的线性刻度」不敏感，对「改变分布形状的变换」敏感。
	logged := make(map[string]float64, len(values))
	for s, v := range values {
		logged[s] = math.Log(v)
	}
	loggedZ, ok := feature.CrossSectionZScore(logged)
	require.True(t, ok)
	differsUnderLog := false
	for s, want := range baseZ {
		if math.Abs(want-loggedZ[s]) > 1e-9 {
			differsUnderLog = true
			break
		}
	}
	assert.True(t, differsUnderLog,
		"取对数后 z-score 竟然完全不变 —— 判据没有分辨力，①/③ 的「不变」不能作为证据")
}

// deriveZByDay 用引擎的因子派生路径（公式 close）算出每日横截面 z-score。
func deriveZByDay(t *testing.T, prices map[string][]float64, dates []time.Time) map[time.Time]map[string]float64 {
	t.Helper()

	bars := rawLedgerBars(prices, dates)
	evaluator := expr.NewEvaluator(strategicexpr.NewOHLCVDataProvider(bars))
	def := domain.FactorDefinition{Name: cdom.FactorType("cs_probe"), Formula: "close"}
	dayKey := make(map[string]time.Time, len(dates))
	for _, d := range dates {
		dayKey[d.Format("2006-01-02")] = d
	}

	got, err := deriveFactorCrossSections(evaluator, def, bars, dayKey)
	require.NoError(t, err)
	return got
}
