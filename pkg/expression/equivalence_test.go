// E-V09-2 / I-V09.P3：双引擎等价（批量向量化 vs 逐 bar 增量）。
//
// 判据（设计 §3 E-V09-2）：同一表达式、同一数据，两条求值路径必须逐点一致
// （容差 1e-12，NaN 视同相等）：
//
//	引擎 A（批量 / 向量化）：`Evaluator.Evaluate` 一次喂整条序列；
//	引擎 B（增量 / 逐 bar）：对每根 bar t，只喂 [0..t] 的前缀再取末值
//	        —— 这正是流式引擎（BarHandler / indicator.Step）必须产出的序列，
//	        任何「看了未来数据」的窗口实现都会在这里分叉。
//
// 递推算子（ts_rma / ts_ewma / ts_kalman）另加一路**独立实现**对拍：
// `pkg/indicator` 的 Step 实例逐 bar Update/Value（与 Batch 共享递推核，
// 但调用路径独立）。三路一致才算过。
package expression

import (
	"math"
	"testing"

	"tellurion/pkg/indicator"
)

// dualEngineBars 是等价测试的样本长度：覆盖最长 warmup（ts_rma 14、
// ts_ewma α=0.3 ≈ 39、ts_corr/lag 等），保证每条表达式都有有效尾段。
const dualEngineBars = 60

// dualSeries 生成确定性序列（正弦 + 线性漂移），避免手写长样本的漂移。
func dualSeries(n int, phase float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = 50 + 10*math.Sin(phase+float64(i)*0.3) + float64(i)*0.1
	}
	return out
}

// dualProvider 构造单 symbol 快照；prefix 为 0 表示整条序列。
func dualProvider(prefix int) *mockProvider {
	closeSeries := dualSeries(dualEngineBars, 0.2)
	openSeries := dualSeries(dualEngineBars, 1.1)
	if prefix > 0 {
		closeSeries = closeSeries[:prefix]
		openSeries = openSeries[:prefix]
	}
	return &mockProvider{
		symbols: []string{"A"},
		data: map[string]map[string][]float64{
			"A": {"close": closeSeries, "open": openSeries},
		},
	}
}

// dualEngineFormulas 覆盖 FIR 窗口、滞后/差分、排序、相关、递推与嵌套/逻辑组合。
// 横截面算子不在此列：它的「增量」维度是截面成员变化，不是时间前缀，另由
// cs_neutralize_test.go 的截面语义用例覆盖。
var dualEngineFormulas = []string{
	"ts_mean(close, 5)",
	"ts_std(close, 5)",
	"ts_sum(close, 5)",
	"ts_max(close, 5)",
	"ts_min(close, 5)",
	"ts_delay(close, 3)",
	"ts_delta(close, 3)",
	"ts_pct_change(close, 5)",
	"ts_rank(close, 5)",
	"ts_corr(close, open, 5)",
	"ts_rma(close, 14)",
	"ts_ewma(close, 0.3)",
	"ts_kalman(close, 0.1, 0.5)",
	"ts_mean(close, 5) + ts_std(close, 5)",
	"ts_rma(close + 1, 14)",
	"neg(ts_delta(close, 2))",
	"ts_mean(close, 5) > 0 AND open > 0",
}

// TestDualEngineEquivalence 逐条表达式对拍「批量 vs 逐 bar 前缀」。
func TestDualEngineEquivalence(t *testing.T) {
	fullClose := dualSeries(dualEngineBars, 0.2)
	for _, formula := range dualEngineFormulas {
		formula := formula
		t.Run(formula, func(t *testing.T) {
			ast := mustParse(t, formula)

			batch, err := NewEvaluator(dualProvider(0)).Evaluate(ast, 0)
			if err != nil {
				t.Fatalf("批量求值 %q: %v", formula, err)
			}
			batchSeries, ok := batch["A"]
			if !ok {
				t.Fatalf("批量求值 %q 没有 symbol A 的结果", formula)
			}
			if len(batchSeries) != dualEngineBars {
				t.Fatalf("批量求值 %q 长度 %d，want %d", formula, len(batchSeries), dualEngineBars)
			}

			for bar := 0; bar < dualEngineBars; bar++ {
				incremental, err := NewEvaluator(dualProvider(bar+1)).Evaluate(ast, 0)
				if err != nil {
					t.Fatalf("增量求值 %q @bar %d: %v", formula, bar, err)
				}
				series, ok := incremental["A"]
				if !ok || len(series) == 0 {
					t.Fatalf("增量求值 %q @bar %d 为空", formula, bar)
				}
				assertEquivalentValue(t, formula, bar, series[len(series)-1], batchSeries[bar])
			}

			// 因果性：只改样本**最后一根** close，不能影响 bar < 末根的批量值。
			// 任何偷看未来的窗口/递推实现都会在这里分叉。
			perturbedSeries := append([]float64(nil), fullClose...)
			perturbedSeries[len(perturbedSeries)-1] += 1000
			perturbed := dualProvider(0)
			perturbed.data["A"]["close"] = perturbedSeries
			changed, err := NewEvaluator(perturbed).Evaluate(ast, 0)
			if err != nil {
				t.Fatalf("扰动末根后求值 %q: %v", formula, err)
			}
			for bar := 0; bar < dualEngineBars-1; bar++ {
				assertEquivalentValue(t, formula+"（末根扰动）", bar, changed["A"][bar], batchSeries[bar])
			}
		})
	}
}

// TestDualEngineEquivalenceStatefulStep 是递推算子的第三路对拍：
// 表达式批量结果 == indicator.Step 逐 bar 结果（独立调用路径，同一递推核）。
func TestDualEngineEquivalenceStatefulStep(t *testing.T) {
	cases := []struct {
		name    string
		formula string
		step    func(t *testing.T) indicator.Indicator
	}{
		{
			name:    "ts_rma(close,14)",
			formula: "ts_rma(close, 14)",
			step: func(t *testing.T) indicator.Indicator {
				ind, err := indicator.NewRMA(14)
				if err != nil {
					t.Fatalf("NewRMA: %v", err)
				}
				return ind
			},
		},
		{
			name:    "ts_ewma(close,0.3)",
			formula: "ts_ewma(close, 0.3)",
			step: func(t *testing.T) indicator.Indicator {
				ind, err := indicator.NewEWMA(0.3)
				if err != nil {
					t.Fatalf("NewEWMA: %v", err)
				}
				return ind
			},
		},
		{
			name:    "ts_kalman(close,0.1,0.5)",
			formula: "ts_kalman(close, 0.1, 0.5)",
			step: func(t *testing.T) indicator.Indicator {
				ind, err := indicator.NewKalman(0.1, 0.5)
				if err != nil {
					t.Fatalf("NewKalman: %v", err)
				}
				return ind
			},
		},
	}

	closeSeries := dualSeries(dualEngineBars, 0.2)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			batch, err := NewEvaluator(dualProvider(0)).Evaluate(mustParse(t, tc.formula), 0)
			if err != nil {
				t.Fatalf("批量求值 %q: %v", tc.formula, err)
			}
			batchSeries := batch["A"]

			ind := tc.step(t)
			for bar, x := range closeSeries {
				if err := ind.Update(x); err != nil {
					t.Fatalf("%s Update(%v) @bar %d: %v", tc.name, x, bar, err)
				}
				want, verr := ind.Value()
				if verr != nil {
					// 未预热 = unknown：批量侧必须用 NaN 表达，不是 0、不是未来值。
					if !math.IsNaN(batchSeries[bar]) {
						t.Errorf("%s @bar %d: Step 未预热（%v），批量值却是 %v（应为 NaN）",
							tc.name, bar, verr, batchSeries[bar])
					}
					continue
				}
				assertEquivalentValue(t, tc.name+"（Step）", bar, batchSeries[bar], want)
			}
		})
	}
}

// assertEquivalentValue 按「NaN 视同相等 + 容差 1e-12」比较两个点值。
func assertEquivalentValue(t *testing.T, label string, bar int, got, want float64) {
	t.Helper()
	if math.IsNaN(got) && math.IsNaN(want) {
		return
	}
	if math.IsNaN(got) != math.IsNaN(want) {
		t.Errorf("%s @bar %d: got %v vs want %v（NaN 状态不一致）", label, bar, got, want)
		return
	}
	if diff := math.Abs(got - want); diff > 1e-12 {
		t.Errorf("%s @bar %d: got %.17g vs want %.17g（diff=%.3g）", label, bar, got, want, diff)
	}
}
