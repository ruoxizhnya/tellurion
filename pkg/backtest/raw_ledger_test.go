package backtest

// V-20.P1（E-V20-2）判据：引擎只认真实量 —— 归一化迁到特征层后，**同一份输入
// 得到同一组数值**，且原始量（账本/行情/因子原始值）不被归一化改写。
//
// 这个文件是迁移的「同值证明」，不是「守卫绿了」的证明：
//   - `legacyZScoreCrossSection` / `legacyCSZScore` 是迁移前两份实现的**逐字副本**
//     （内存中已删除，副本只活在本测试里，作为对拍基准）；
//   - 对固定输入逐个比较「迁移前 vs 迁移后」的数值：能被二进制精确表示的输入
//     要求**逐位一致**；十进制价格这类不可精确求和的输入按 ULP 报差值，
//     并把差值打进日志（`reports/v2/E-V20-2/migration.md` 抄的就是这份输出）。
//
// 为什么十进制那组不追到逐位：迁移前的实现直接遍历 map 求和，Go 的 map 遍历
// 顺序随机 ⇒ 它自己的结果就不是逐位可复现的。迁移后按标的升序累加（ADR-044 D3
// 「浮点累加序固定」），因此与「旧算法 + 固定升序」逐位一致，与「旧算法 + 随机序」
// 最多差 1 ULP —— 这条是本文件要钉住的全部差别。

import (
	"math"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion/pkg/backtest/cache"
	"tellurion/pkg/domain"
	expr "tellurion/pkg/expression"
	"tellurion/pkg/feature"
	strategicexpr "tellurion/pkg/strategy/expression"
)

// legacyZScoreCrossSection 是迁移前 `pkg/backtest/factor_derive.go` 的实现逐字副本。
//
// **不要修改**：它是对拍基准，改一个字符这份证明就失效了。
func legacyZScoreCrossSection(raw map[string]float64) (map[string]float64, bool) {
	n := 0
	sum := 0.0
	for _, v := range raw {
		if math.IsNaN(v) {
			continue
		}
		sum += v
		n++
	}
	if n < 2 {
		return nil, false
	}
	mean := sum / float64(n)

	sumSq := 0.0
	for _, v := range raw {
		if math.IsNaN(v) {
			continue
		}
		d := v - mean
		sumSq += d * d
	}
	std := math.Sqrt(sumSq / float64(n))
	if std == 0 {
		return nil, false
	}

	out := make(map[string]float64, n)
	for s, v := range raw {
		if math.IsNaN(v) {
			continue
		}
		out[s] = (v - mean) / std
	}
	return out, true
}

// legacyZScoreCrossSectionSorted 是「旧算式 + 固定升序累加」。
//
// 用来把两种差别分开：算法有没有变（对比它：必须逐位一致）、累加序有没有变
// （对比上面的原版：十进制输入最多差 1 ULP）。等价于把迁移前实现里的 map
// 遍历换成排序遍历，其余一字不动。
func legacyZScoreCrossSectionSorted(raw map[string]float64) (map[string]float64, bool) {
	symbols := make([]string, 0, len(raw))
	for s, v := range raw {
		if math.IsNaN(v) {
			continue
		}
		symbols = append(symbols, s)
	}
	if len(symbols) < 2 {
		return nil, false
	}
	sort.Strings(symbols)

	sum := 0.0
	for _, s := range symbols {
		sum += raw[s]
	}
	mean := sum / float64(len(symbols))

	sumSq := 0.0
	for _, s := range symbols {
		d := raw[s] - mean
		sumSq += d * d
	}
	std := math.Sqrt(sumSq / float64(len(symbols)))
	if std == 0 {
		return nil, false
	}

	out := make(map[string]float64, len(symbols))
	for _, s := range symbols {
		out[s] = (raw[s] - mean) / std
	}
	return out, true
}

// legacyCSZScore 是迁移前 `pkg/expression/operators.go` 的 csZScore 逐字副本。
func legacyCSZScore(values []float64) []float64 {
	n := len(values)
	if n == 0 {
		return []float64{}
	}

	sum := 0.0
	count := 0
	for _, v := range values {
		if !math.IsNaN(v) {
			sum += v
			count++
		}
	}
	if count == 0 {
		result := make([]float64, n)
		for i := range result {
			result[i] = math.NaN()
		}
		return result
	}
	mean := sum / float64(count)

	sumSq := 0.0
	for _, v := range values {
		if !math.IsNaN(v) {
			diff := v - mean
			sumSq += diff * diff
		}
	}
	std := math.Sqrt(sumSq / float64(count))

	result := make([]float64, n)
	for i, v := range values {
		if math.IsNaN(v) || std == 0 {
			result[i] = math.NaN()
		} else {
			result[i] = (v - mean) / std
		}
	}
	return result
}

// ulpDistance 返回两个浮点数的 ULP 距离（按绝对值比较，NaN 返回极大值）。
func ulpDistance(a, b float64) uint64 {
	if math.IsNaN(a) != math.IsNaN(b) {
		return math.MaxUint64
	}
	if math.IsNaN(a) && math.IsNaN(b) {
		return 0
	}
	ia, ib := math.Float64bits(math.Abs(a)), math.Float64bits(math.Abs(b))
	if ia > ib {
		return ia - ib
	}
	return ib - ia
}

// TestRawLedger 是 E-V20-2 的入口：迁移前后同值 + 原始量不被改写。
func TestRawLedger(t *testing.T) {
	t.Parallel()

	t.Run("截面 z-score：迁移前后同值", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			desc   string
			values map[string]float64
			// exact 表示所有中间和都能被 float64 精确表示（此时累加顺序不影响结果，
			// 可以与「随机遍历序」的原版逐位对拍）。
			exact bool
		}{
			{"整数四只票", map[string]float64{"a": 1, "b": 2, "c": 3, "d": 4}, true},
			{"含负值与零", map[string]float64{"a": -2, "b": -1, "c": 0, "d": 1, "e": 2}, true},
			{"缺失混入", map[string]float64{"a": 1, "b": math.NaN(), "c": 3, "d": 4}, true},
			{"大幅值", map[string]float64{"a": 1e9, "b": 1e9 + 1, "c": 1e9 + 2}, true},
			{"单样本", map[string]float64{"a": 1}, true},
			{"全等截面", map[string]float64{"a": 2, "b": 2, "c": 2}, true},
			{"空截面", map[string]float64{}, true},
			{"十进制价格", map[string]float64{"a": 10.1, "b": 10.35, "c": 9.87, "d": 11.02}, false},
			{"极小值", map[string]float64{"a": 1e-9, "b": 2e-9, "c": 3e-9, "d": 4e-9}, false},
		}

		for _, c := range cases {
			got, gotOK := feature.CrossSectionZScore(c.values)
			sortedWant, sortedOK := legacyZScoreCrossSectionSorted(c.values)
			rawWant, rawOK := legacyZScoreCrossSection(c.values)

			assert.Equal(t, sortedOK, gotOK, "%s：产出与否必须一致", c.desc)
			assert.Equal(t, rawOK, gotOK, "%s：产出与否必须一致（原版）", c.desc)
			if !gotOK {
				continue
			}

			// ① 算法没变：与「旧算式 + 固定升序」逐位一致。
			require.Equal(t, len(sortedWant), len(got), "%s：标的数一致", c.desc)
			for _, sym := range sortedSymbols(got) {
				assert.Equal(t, math.Float64bits(sortedWant[sym]), math.Float64bits(got[sym]),
					"%s：%s 与旧算式不逐位一致（want %v got %v）", c.desc, sym, sortedWant[sym], got[sym])
			}

			// ② 与迁移前原版对拍：精确输入逐位一致；十进制/极小值输入按相对误差
			// 1e-12 判定，并把实际 ULP 差值打进日志（差值幅度本身就是证据）。
			for _, sym := range sortedSymbols(got) {
				if c.exact {
					assert.Equal(t, math.Float64bits(rawWant[sym]), math.Float64bits(got[sym]),
						"%s：%s 与迁移前实现不逐位一致（want %v got %v）", c.desc, sym, rawWant[sym], got[sym])
					continue
				}
				tol := 1e-12 * math.Max(1, math.Abs(rawWant[sym]))
				assert.InDelta(t, rawWant[sym], got[sym], tol,
					"%s：%s 与迁移前实现的差超过相对 1e-12（%v vs %v）", c.desc, sym, rawWant[sym], got[sym])
				t.Logf("%s: %s 迁移前=%v(%#016x) 迁移后=%v(%#016x) ΔULP=%d",
					c.desc, sym, rawWant[sym], math.Float64bits(rawWant[sym]),
					got[sym], math.Float64bits(got[sym]), ulpDistance(rawWant[sym], got[sym]))
			}
		}
	})

	t.Run("截面 z-score：迁移后逐位可复现（旧版做不到）", func(t *testing.T) {
		t.Parallel()
		in := map[string]float64{"a": 10.1, "b": 10.35, "c": 9.87, "d": 11.02, "e": 8.5, "f": 12.7}

		first, ok := feature.CrossSectionZScore(in)
		require.True(t, ok)
		for i := 0; i < 200; i++ {
			again, _ := feature.CrossSectionZScore(in)
			for _, sym := range sortedSymbols(first) {
				require.Equal(t, math.Float64bits(first[sym]), math.Float64bits(again[sym]),
					"第 %d 次重复调用的 %s 变了 —— 累加序没有固定（ADR-044 D3）", i, sym)
			}
		}

		// 反证：原版的随机遍历序确实会漂（若它从不漂，说明这条差异是臆想的）。
		drifted := false
		base, baseOK := legacyZScoreCrossSection(in)
		require.True(t, baseOK)
		for i := 0; i < 200 && !drifted; i++ {
			again, _ := legacyZScoreCrossSection(in)
			for _, sym := range sortedSymbols(base) {
				if math.Float64bits(base[sym]) != math.Float64bits(again[sym]) {
					drifted = true
					t.Logf("迁移前实现第 %d 次调用时 %s 已漂移：%v → %v", i, sym, base[sym], again[sym])
					break
				}
			}
		}
		t.Logf("迁移前实现 200 次重复调用是否出现漂移：%v（这条只做观察，不作断言——"+
			"随机序有时不漂；断言在上一段：迁移后必须永远不漂）", drifted)
	})

	t.Run("切片版（表达式 cs_zscore）：迁移前后逐位一致", func(t *testing.T) {
		t.Parallel()
		cases := [][]float64{
			{1, 2, 3, 4},
			{math.NaN(), math.NaN()},
			{},
			{1, math.NaN(), 3},
			{3, 3, 3},
			{10.1, 10.35, 9.87, 11.02},
			{-1, -2, -3},
			{1e-9, 2e-9, 3e-9},
		}
		for _, in := range cases {
			want := legacyCSZScore(in)
			got := feature.CrossSectionZScoreSlice(in)
			require.Equal(t, len(want), len(got), "长度必须一致（输入 %v）", in)
			for i := range want {
				assert.Equal(t, math.Float64bits(want[i]), math.Float64bits(got[i]),
					"输入 %v 第 %d 位与迁移前实现不逐位一致（want %v got %v）", in, i, want[i], got[i])
			}
		}
	})

	t.Run("引擎派生路径：同值且不改写原始量", func(t *testing.T) {
		t.Parallel()

		d1 := time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC)
		d2 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
		prices := map[string][]float64{
			"600000.SH": {10.10, 10.35},
			"000001.SZ": {12.30, 12.05},
			"300750.SZ": {180.5, 182.25},
			"600519.SH": {1500.0, 1490.5},
		}
		bars := rawLedgerBars(prices, []time.Time{d1, d2})
		before := rawLedgerBars(prices, []time.Time{d1, d2}) // 深拷贝，用于「原始量没变」对拍

		evaluator := expr.NewEvaluator(strategicexpr.NewOHLCVDataProvider(bars))
		def := domain.FactorDefinition{Name: cdom.FactorType("cs_probe"), Formula: "close"}
		dayKey := map[string]time.Time{
			d1.Format("2006-01-02"): d1,
			d2.Format("2006-01-02"): d2,
		}

		got, err := deriveFactorCrossSections(evaluator, def, bars, dayKey)
		require.NoError(t, err)
		require.Len(t, got, 2, "两个交易日各一份截面")

		for _, day := range []time.Time{d1, d2} {
			raw := make(map[string]float64, len(prices))
			for sym, series := range prices {
				raw[sym] = series[dayIndex(day, d1, d2)]
			}
			want, wantOK := legacyZScoreCrossSectionSorted(raw)
			require.True(t, wantOK)
			require.Equal(t, len(want), len(got[day]), "%s：截面标的数", day.Format("2006-01-02"))
			for _, sym := range sortedSymbols(want) {
				assert.Equal(t, math.Float64bits(want[sym]), math.Float64bits(got[day][sym]),
					"%s %s：派生路径与迁移前算式不逐位一致", day.Format("2006-01-02"), sym)
			}
			for _, sym := range sortedSymbols(got[day]) {
				t.Logf("同值表 %s %s：迁移前=%v(%#016x) 迁移后=%v(%#016x)",
					day.Format("2006-01-02"), sym,
					want[sym], math.Float64bits(want[sym]),
					got[day][sym], math.Float64bits(got[day][sym]))
			}
		}

		// 原始量必须一字未动：归一化是「读出来算」，不是「写回去」。
		assert.True(t, reflect.DeepEqual(before, bars), "派生因子改写了原始行情（账本被污染）")
		_ = d2
	})

	t.Run("缓存读路径只承载特征层产物", func(t *testing.T) {
		t.Parallel()

		acc := cache.NewFactorCacheAccessor(zerolog.Nop())
		day := time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC)
		factor := cdom.FactorType("cs_probe")

		raw := map[string]float64{"a": 10.1, "b": 10.35, "c": 9.87, "d": 11.02}
		z, ok := feature.CrossSectionZScore(raw)
		require.True(t, ok)
		acc.Load(map[cdom.FactorType]map[time.Time]map[string]float64{factor: {day: z}})

		for sym, want := range z {
			got, hit := acc.Get(factor, day, sym)
			require.True(t, hit, "%s 缓存命中", sym)
			assert.Equal(t, math.Float64bits(want), math.Float64bits(got),
				"%s：缓存读路径改写了特征层产物（读路径不得再归一化）", sym)
		}
	})
}

// sortedSymbols 返回 map 的键升序（日志与断言输出稳定，便于 diff）。
func sortedSymbols[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// dayIndex 返回 day 在两天序列里的下标（本文件只有两天的 fixture）。
func dayIndex(day, d1, d2 time.Time) int {
	if day.Equal(d1) {
		return 0
	}
	if day.Equal(d2) {
		return 1
	}
	return 0
}

// rawLedgerBars 按「symbol -> 每日收盘价」造日线 fixture。
func rawLedgerBars(prices map[string][]float64, dates []time.Time) map[string][]domain.OHLCV {
	bars := make(map[string][]domain.OHLCV, len(prices))
	for sym, series := range prices {
		rows := make([]domain.OHLCV, len(series))
		for i, close := range series {
			rows[i] = domain.OHLCV{
				Symbol: sym,
				Date:   dates[i],
				Open:   close,
				High:   close,
				Low:    close,
				Close:  close,
				Volume: 1e6,
			}
		}
		bars[sym] = rows
	}
	return bars
}
