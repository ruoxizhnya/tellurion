package expression

import (
	"fmt"
	"math"
	"testing"

	"tellurion/pkg/domain"
)

func TestCheck_ClampSinglePosition(t *testing.T) {
	r, _ := NewRiskController(RiskConfig{
		MaxPositionPct: 0.10,
	})
	weights := map[string]float64{"A": 0.25} // above cap
	got, err := r.Check(weights, nil)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !approxEqual(got["A"], 0.10) {
		t.Errorf("A: got %.4f, want 0.10 (clamped)", got["A"])
	}
}

func TestCheck_TruncateToMaxOpenPositions(t *testing.T) {
	r, _ := NewRiskController(RiskConfig{
		MaxPositionPct:   1.0, // no per-stock cap
		MaxOpenPositions: 3,
		MinCashBuffer:    0,
	})
	// 5 positions with different weights; top-3 should be kept.
	weights := map[string]float64{
		"A": 0.30, "B": 0.10, "C": 0.25, "D": 0.05, "E": 0.20,
	}
	got, err := r.Check(weights, nil)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 positions after truncation, got %d: %+v", len(got), got)
	}
	// Top-3 by weight: A (0.30), C (0.25), E (0.20)
	for _, s := range []string{"A", "C", "E"} {
		if _, ok := got[s]; !ok {
			t.Errorf("expected %s in result (top-3), missing", s)
		}
	}
	for _, s := range []string{"B", "D"} {
		if _, ok := got[s]; ok {
			t.Errorf("expected %s to be truncated (bottom-2), present", s)
		}
	}
}

func TestCheck_ScaleDownForCashBuffer(t *testing.T) {
	r, _ := NewRiskController(RiskConfig{
		MaxPositionPct: 1.0,  // no per-stock cap
		MinCashBuffer:  0.10, // max total = 0.90
	})
	// 5 positions × 0.20 = 1.0 > 0.90 → scale to 0.18 each
	weights := map[string]float64{
		"A": 0.20, "B": 0.20, "C": 0.20, "D": 0.20, "E": 0.20,
	}
	got, err := r.Check(weights, nil)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	sum := 0.0
	for _, w := range got {
		sum += w
	}
	maxTotal := 1.0 - 0.10
	if sum > maxTotal+1e-9 {
		t.Errorf("sum = %.6f, want ≤ %.2f (cash buffer)", sum, maxTotal)
	}
	if !approxEqual(sum, maxTotal) {
		t.Errorf("sum = %.6f, want exactly %.2f (scaled to cap)", sum, maxTotal)
	}
}

func TestCheck_NilPortfolio(t *testing.T) {
	r, _ := NewRiskController(RiskConfig{
		MaxPositionPct: 0.10,
	})
	weights := map[string]float64{"A": 0.05}
	got, err := r.Check(weights, nil)
	if err != nil {
		t.Fatalf("Check with nil portfolio: %v", err)
	}
	if !approxEqual(got["A"], 0.05) {
		t.Errorf("A: got %.4f, want 0.05", got["A"])
	}
}

func TestCheck_NonNilPortfolio(t *testing.T) {
	r, _ := NewRiskController(RiskConfig{
		MaxPositionPct: 0.10,
	})
	weights := map[string]float64{"A": 0.05}
	portfolio := &domain.Portfolio{Cash: 1000, TotalValue: 10000}
	got, err := r.Check(weights, portfolio)
	if err != nil {
		t.Fatalf("Check with portfolio: %v", err)
	}
	if !approxEqual(got["A"], 0.05) {
		t.Errorf("A: got %.4f, want 0.05", got["A"])
	}
}

// TestCheck_TopN_TiedWeights_Deterministic 钉住「等权时 top-N 的取舍不能来自
// map 遍历顺序」。
//
// 背景（2026-11-30 真栈实测）：默认表达式 `cs_rank(close) > 0.8` 让所有通过
// 的票拿到**同一个** strength，等权 sizing 后 weight 完全相同；此时
// `MaxOpenPositions` 的截断若只按 weight 排序（sort.Slice 不稳定）且 entries
// 由 map 遍历生成，同一请求重跑会选中不同的 N 只 —— 实测两次 run 成交
// 114 vs 108 笔。裁决口径改为 `(weight desc, symbol asc)`。
func TestCheck_TopN_TiedWeights_Deterministic(t *testing.T) {
	r, err := NewRiskController(RiskConfig{
		MaxPositionPct:   1.0,
		MaxOpenPositions: 20,
		MinCashBuffer:    0,
	})
	if err != nil {
		t.Fatalf("NewRiskController: %v", err)
	}

	// 40 只等权：平手是常态而不是边角料。
	weights := make(map[string]float64, 40)
	want := make([]string, 0, 20)
	for i := 0; i < 40; i++ {
		sym := fmt.Sprintf("S%02d.SH", i)
		weights[sym] = 0.02
		if i < 20 {
			want = append(want, sym)
		}
	}

	// 一次不够：map 迭代顺序每次调用都可能不同，单次恰好相同不能算通过。
	const rounds = 200
	for round := 0; round < rounds; round++ {
		got, err := r.Check(weights, nil)
		if err != nil {
			t.Fatalf("round %d: Check: %v", round, err)
		}
		if len(got) != 20 {
			t.Fatalf("round %d: 期望 20 个持仓，得到 %d", round, len(got))
		}
		for _, sym := range want {
			if _, ok := got[sym]; !ok {
				t.Fatalf("round %d: 平手裁决必须按 symbol 升序取前 20 只，缺 %s（实际保留 %v）",
					round, sym, sortedSymbols(got))
			}
		}
	}
}

// TestCheck_CashBuffer_SumOrderStable 钉住「缩放比的求和不能来自 map 遍历序」。
//
// 浮点加法不满足结合律：同一组 weight，换一种累加顺序，`sum` 就差最后几位，
// 缩放比跟着差，最终股数会不同。口径与 tracker / pkg/backtest 的
// sortedKeys 一致 —— 定序后再累加。
//
// 断言用 Float64bits 逐位比较：1e-9 的容差会让这条用例对尾数差异失明。
func TestCheck_CashBuffer_SumOrderStable(t *testing.T) {
	r, err := NewRiskController(RiskConfig{
		MaxPositionPct:   1.0,
		MaxOpenPositions: 1000,
		MinCashBuffer:    0.5, // 总和会被缩到 0.5
	})
	if err != nil {
		t.Fatalf("NewRiskController: %v", err)
	}

	weights := make(map[string]float64, 40)
	for i := 0; i < 40; i++ {
		// 不可精确表示的值：不同累加顺序得到不同尾数。
		weights[fmt.Sprintf("S%02d.SH", i)] = 0.017 + float64(i)/7.0
	}

	base, err := r.Check(weights, nil)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	baseBits := bitsOf(base)

	const rounds = 200
	for round := 0; round < rounds; round++ {
		got, err := r.Check(weights, nil)
		if err != nil {
			t.Fatalf("round %d: Check: %v", round, err)
		}
		gotBits := bitsOf(got)
		if len(gotBits) != len(baseBits) {
			t.Fatalf("round %d: 持仓数不稳：%d vs %d", round, len(gotBits), len(baseBits))
		}
		for sym, b := range baseBits {
			if gotBits[sym] != b {
				t.Fatalf("round %d: %s 的权重逐位不一致（缩放比随求和顺序漂移）：%v vs %v",
					round, sym, gotBits[sym], b)
			}
		}
	}
}

// bitsOf 把权重表折成「symbol → float64 位模式」，用于逐位比较。
func bitsOf(weights map[string]float64) map[string]uint64 {
	out := make(map[string]uint64, len(weights))
	for sym, w := range weights {
		out[sym] = math.Float64bits(w)
	}
	return out
}

func TestCheck_EmptyWeights(t *testing.T) {
	r, _ := NewRiskController(RiskConfig{})
	got, err := r.Check(map[string]float64{}, nil)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected empty map, got %d entries", len(got))
	}
}

func TestCheck_NegativeWeightsClamped(t *testing.T) {
	r, _ := NewRiskController(RiskConfig{
		MaxPositionPct: 0.10,
	})
	weights := map[string]float64{"A": -0.05, "B": 0.08}
	got, err := r.Check(weights, nil)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	// Negative weight should be clamped to 0 and excluded.
	if _, ok := got["A"]; ok {
		t.Errorf("A: expected to be excluded (negative weight), got %.4f", got["A"])
	}
	if !approxEqual(got["B"], 0.08) {
		t.Errorf("B: got %.4f, want 0.08", got["B"])
	}
}

// TestCheck_MaxDrawdownFieldAccepted verifies MaxDrawdown is accepted
// without error (documented no-op in v1).
func TestCheck_MaxDrawdownFieldAccepted(t *testing.T) {
	r, err := NewRiskController(RiskConfig{
		MaxPositionPct: 0.10,
		MaxDrawdown:    0.20, // accepted but not enforced
	})
	if err != nil {
		t.Fatalf("NewRiskController with MaxDrawdown: %v", err)
	}
	weights := map[string]float64{"A": 0.05}
	_, err = r.Check(weights, nil)
	if err != nil {
		t.Errorf("Check with MaxDrawdown cfg: unexpected error: %v", err)
	}
}
