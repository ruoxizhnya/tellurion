// E-V09-3 / I-V09.P4：表达式资源配额的拒绝面。
package expression

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestLimits 钉住配额校验与拒绝面：节点/深度/窗口/回看/规模/内存/时间。
func TestLimits(t *testing.T) {
	t.Run("默认配额自洽", func(t *testing.T) {
		limits := DefaultLimits()
		if err := limits.Validate(); err != nil {
			t.Fatalf("DefaultLimits 不合法：%v", err)
		}
		expr := mustParseExpression(t, "ts_corr(close, open, 20) + ts_rank(close, 10)")
		if err := limits.CheckExpression(expr); err != nil {
			t.Errorf("默认配额拒绝常规表达式：%v", err)
		}
		if err := limits.CheckEvalFootprint(5000, 4000); err != nil {
			t.Errorf("默认配额拒绝常规规模（5000×4000 ≈ 160MiB）：%v", err)
		}
	})

	t.Run("负数配置拒绝", func(t *testing.T) {
		cases := []Limits{
			{MaxNodes: -1},
			{MaxDepth: -1},
			{MaxWindow: -1},
			{MaxLookback: -1},
			{MaxSymbols: -1},
			{MaxBars: -1},
			{MaxMemoryBytes: -1},
			{MaxEvalDuration: -time.Second},
		}
		for i, limits := range cases {
			if err := limits.Validate(); err == nil {
				t.Errorf("case %d 的负数配额未被拒绝：%+v", i, limits)
			}
		}
	})

	t.Run("零值不限", func(t *testing.T) {
		expr := mustParseExpression(t, strings.Repeat("close + ", 300)+"close")
		if err := (Limits{}).CheckExpression(expr); err != nil {
			t.Errorf("零值 Limits 应表示不限，却拒绝了 601 节点表达式：%v", err)
		}
		if b := (Limits{}).NewEvalBudget(); b != nil {
			t.Errorf("MaxEvalDuration=0 时不应创建预算，got %v", b)
		}
	})

	t.Run("节点数超限", func(t *testing.T) {
		expr := mustParseExpression(t, strings.Repeat("close + ", 300)+"close")
		err := Limits{MaxNodes: 100}.CheckExpression(expr)
		assertLimitError(t, err, "nodes")
	})

	t.Run("深度超限", func(t *testing.T) {
		expr := mustParseExpression(t, strings.Repeat("abs(", 40)+"close"+strings.Repeat(")", 40))
		err := Limits{MaxDepth: 32}.CheckExpression(expr)
		assertLimitError(t, err, "depth")
	})

	t.Run("窗口超限", func(t *testing.T) {
		expr := mustParseExpression(t, "ts_mean(close, 5000)")
		err := Limits{MaxWindow: 2048}.CheckExpression(expr)
		assertLimitError(t, err, "window")
	})

	t.Run("回看超限", func(t *testing.T) {
		expr := mustParseExpression(t, "ts_mean(close, 200)")
		err := Limits{MaxLookback: 100}.CheckExpression(expr)
		assertLimitError(t, err, "lookback")
	})

	t.Run("递推无限回看不误拒", func(t *testing.T) {
		expr := mustParseExpression(t, "ts_rma(close, 10)")
		if err := (Limits{MaxLookback: 5, MaxWindow: 2048}).CheckExpression(expr); err != nil {
			t.Errorf("递推算子的 ∞ 回看不该被 MaxLookback 误拒：%v", err)
		}
	})

	t.Run("规模与内存", func(t *testing.T) {
		limits := Limits{MaxSymbols: 100, MaxBars: 1000, MaxMemoryBytes: 500_000}
		assertLimitError(t, limits.CheckEvalFootprint(101, 10), "symbols")
		assertLimitError(t, limits.CheckEvalFootprint(10, 1001), "bars")
		// 100 × 1000 × 8 = 800000 > 1MiB
		assertLimitError(t, limits.CheckEvalFootprint(100, 1000), "memory")
		if err := limits.CheckEvalFootprint(-1, 10); err == nil {
			t.Error("负数规模未被拒绝")
		}
	})

	t.Run("时间预算", func(t *testing.T) {
		// 注入时钟：预算 1s，模拟已过去 2s。
		budget := Limits{MaxEvalDuration: time.Second}.NewEvalBudget()
		if budget == nil {
			t.Fatal("MaxEvalDuration>0 时应创建预算")
		}
		if err := budget.Exceeded(); err != nil {
			t.Fatalf("刚创建的预算不应超限：%v", err)
		}
		budget.start = budget.start.Add(-2 * time.Second)
		assertLimitError(t, budget.Exceeded(), "time")
		if elapsed := budget.Elapsed(); elapsed < 2*time.Second {
			t.Errorf("Elapsed=%s，want ≥2s", elapsed)
		}
		var nilBudget *EvalBudget
		if err := nilBudget.Exceeded(); err != nil {
			t.Errorf("nil 预算应视为不监控：%v", err)
		}
		if elapsed := nilBudget.Elapsed(); elapsed != 0 {
			t.Errorf("nil 预算 Elapsed=%s，want 0", elapsed)
		}
	})

	t.Run("nil 表达式拒绝", func(t *testing.T) {
		if err := (Limits{MaxNodes: 1}).CheckExpression(nil); err == nil {
			t.Error("nil Expression 未被拒绝")
		}
	})
}

// assertLimitError 断言 err 是携带指定配额名的 LimitError。
func assertLimitError(t *testing.T, err error, limit string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望触发 %q 配额，实际未拒绝", limit)
	}
	var limitErr *LimitError
	if !errors.As(err, &limitErr) {
		t.Fatalf("错误类型不是 *LimitError：%T %v", err, err)
	}
	if limitErr.Limit != limit {
		t.Errorf("触发的配额是 %q，want %q（错误：%v）", limitErr.Limit, limit, err)
	}
	if !strings.Contains(limitErr.Error(), limit) {
		t.Errorf("LimitError.Error() 未点名配额 %q：%s", limit, limitErr.Error())
	}
}

// mustParseExpression 解析并校验，返回 *Expression。
func mustParseExpression(t *testing.T, formula string) *Expression {
	t.Helper()
	parsed, err := NewParser().Parse(formula)
	if err != nil {
		t.Fatalf("解析 %q：%v", formula, err)
	}
	if err := parsed.Validate(); err != nil {
		t.Fatalf("校验 %q：%v", formula, err)
	}
	return parsed
}
