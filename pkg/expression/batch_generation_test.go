// E-V09-4 / I-V09：批量生成的可重放、可中断、无状态泄漏证据。
//
// 判据（设计 §3 E-V09-4 行 + vision §V-09）：批量生成数千条候选必须
// 「可重放、可中断」且**无跨候选状态泄漏**；耗时随候选数近似线性（失败
// 条件是泄漏或非线性膨胀，不是绝对毫秒数）。
//
// 本测试只做编译（解析 + 闸门 + 配额 + 哈希），不绑数据 —— 海选的求值
// 成本由 V-11 的批次证据覆盖。
package expression

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// batchGenerationThreshold 是「数千条」的下限。
const batchGenerationThreshold = 2000

// batchGenerationFormulas 用固定文法生成确定性候选批次（>2000 条）：
// 窗口算子 × 字段 × 窗口、两两差分、横截面排名与差分、字段比率、一元变换。
func batchGenerationFormulas() []string {
	fields := []string{"close", "open", "high", "low", "volume", "turnover", "pe", "roe", "turnover_rate"}
	windows := []int{3, 5, 10, 20, 60}
	windowOps := []string{"ts_mean", "ts_std", "ts_sum", "ts_max", "ts_min", "ts_rank", "ts_pct_change", "ts_delta"}

	seen := make(map[string]bool)
	out := make([]string, 0, 2400)
	add := func(formula string) {
		if seen[formula] {
			return
		}
		seen[formula] = true
		out = append(out, formula)
	}

	base := make([]string, 0, len(fields)*len(windows)*len(windowOps))
	for _, op := range windowOps {
		for _, field := range fields {
			for _, window := range windows {
				formula := fmt.Sprintf("%s(%s, %d)", op, field, window)
				base = append(base, formula)
				add(formula)
			}
		}
	}

	for i, formula := range base {
		other := base[(i*7+11)%len(base)]
		add(fmt.Sprintf("(%s) - (%s)", formula, other))
		add("cs_rank(" + formula + ")")
		add("(" + formula + ") - cs_rank(" + formula + ")")
		add("abs(" + formula + ")")
		add("neg(" + formula + ")")
	}

	for _, a := range fields {
		for _, b := range fields {
			if a == b {
				continue
			}
			add(fmt.Sprintf("%s / (%s + 1)", a, b))
		}
	}
	return out
}

// compileBatch 顺序编译候选 [start, len)，每轮检查时间预算；返回已产出的
// 哈希、下一个未处理下标。
func compileBatch(formulas []string, start int, budget *EvalBudget) (hashes []string, next int, err error) {
	for i := start; i < len(formulas); i++ {
		if budgetErr := budget.Exceeded(); budgetErr != nil {
			return hashes, i, budgetErr
		}
		expr, compileErr := Compile(formulas[i], DefaultLimits())
		if compileErr != nil {
			return nil, i, fmt.Errorf("候选 %d %q 编译失败: %w", i, formulas[i], compileErr)
		}
		hashes = append(hashes, expr.ExpressionHash())
	}
	return hashes, len(formulas), nil
}

// TestBatchGeneration 验证批量生成的可重放、可中断与无状态泄漏。
func TestBatchGeneration(t *testing.T) {
	formulas := batchGenerationFormulas()
	if len(formulas) < batchGenerationThreshold {
		t.Fatalf("批次只有 %d 条（下限 %d）—— 生成文法退化", len(formulas), batchGenerationThreshold)
	}

	started := time.Now()
	first, next, err := compileBatch(formulas, 0, nil)
	if err != nil {
		t.Fatalf("批量编译失败：%v", err)
	}
	elapsed := time.Since(started)
	if next != len(formulas) || len(first) != len(formulas) {
		t.Fatalf("批量编译未完整：next=%d len=%d total=%d", next, len(first), len(formulas))
	}
	t.Logf("批次 %d 条，编译耗时 %s（%.1f µs/条）",
		len(formulas), elapsed, float64(elapsed.Microseconds())/float64(len(formulas)))

	// 可重放：同批次再跑一遍，逐条哈希完全一致。
	replay, _, err := compileBatch(formulas, 0, nil)
	if err != nil {
		t.Fatalf("重放失败：%v", err)
	}
	assertHashSlicesEqual(t, "重放", first, replay)

	// 无状态泄漏：奇偶拆成两批分别跑，拼接后仍与整批逐条一致。
	evens := make([]string, 0, len(formulas)/2)
	odds := make([]string, 0, len(formulas)/2)
	for i, formula := range formulas {
		if i%2 == 0 {
			evens = append(evens, formula)
		} else {
			odds = append(odds, formula)
		}
	}
	evenHashes, _, err := compileBatch(evens, 0, nil)
	if err != nil {
		t.Fatalf("偶数批失败：%v", err)
	}
	oddHashes, _, err := compileBatch(odds, 0, nil)
	if err != nil {
		t.Fatalf("奇数批失败：%v", err)
	}
	interleaved := make([]string, len(formulas))
	for i := range formulas {
		if i%2 == 0 {
			interleaved[i] = evenHashes[i/2]
		} else {
			interleaved[i] = oddHashes[i/2]
		}
	}
	assertHashSlicesEqual(t, "交错批次", first, interleaved)

	// 可中断 + 可续跑：预算在批次中途超限，续跑完成后与整批一致。
	budget := Limits{MaxEvalDuration: time.Second}.NewEvalBudget()
	if budget == nil {
		t.Fatal("预算未创建")
	}
	base := budget.start
	calls := 0
	budget.now = func() time.Time {
		calls++
		return base.Add(time.Duration(calls) * 600 * time.Millisecond)
	}
	partial, resumeAt, err := compileBatch(formulas, 0, budget)
	var limitErr *LimitError
	if !errors.As(err, &limitErr) || limitErr.Limit != "time" {
		t.Fatalf("预算超限应返回 time LimitError，got %v", err)
	}
	if resumeAt <= 0 || resumeAt >= len(formulas) {
		t.Fatalf("中断点 %d 不在批次内部（0, %d）—— 无法证明可中断", resumeAt, len(formulas))
	}
	rest, _, err := compileBatch(formulas, resumeAt, nil)
	if err != nil {
		t.Fatalf("续跑失败：%v", err)
	}
	resumed := append(append([]string{}, partial...), rest...)
	assertHashSlicesEqual(t, "中断续跑", first, resumed)

	// 线性成本：后半批的单条均耗不应显著超过前半批（宽松 5× 门槛，
	// 防的是平方级膨胀，不是 CI 抖动）。
	half := len(formulas) / 2
	firstHalfStart := time.Now()
	if _, _, err := compileBatch(formulas[:half], 0, nil); err != nil {
		t.Fatalf("前半批失败：%v", err)
	}
	firstHalf := time.Since(firstHalfStart)
	secondHalfStart := time.Now()
	if _, _, err := compileBatch(formulas[half:], 0, nil); err != nil {
		t.Fatalf("后半批失败：%v", err)
	}
	secondHalf := time.Since(secondHalfStart)
	firstAvg := float64(firstHalf) / float64(half)
	secondAvg := float64(secondHalf) / float64(len(formulas)-half)
	t.Logf("前半批均耗 %.1f µs/条，后半批均耗 %.1f µs/条", firstAvg/1000, secondAvg/1000)
	if firstAvg > 0 && secondAvg > 5*firstAvg {
		t.Errorf("后半批单条均耗 %.1f µs 超过前半批 %.1f µs 的 5 倍 —— 耗时疑似非线性",
			secondAvg/1000, firstAvg/1000)
	}
}

func assertHashSlicesEqual(t *testing.T, label string, want, got []string) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%s 长度不一致：%d != %d", label, len(want), len(got))
	}
	for i := range want {
		if want[i] != got[i] {
			t.Fatalf("%s 第 %d 条哈希不一致：%s != %s", label, i, got[i], want[i])
		}
	}
}
