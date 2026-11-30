// E-V09-1 / I-V09.P2：算子声明（ADR-028 §4 七项 + 语法维度）与窗口/周期闸门。
//
// 判据（设计 §3 E-V09-1 + I-V09.P2 行）：每个已登记算子都必须有完整声明；
// 窗口/周期位必须拒绝 0 / 负数 / 非整数。
package expression

import (
	"math"
	"strings"
	"testing"
)

// TestOperatorSpec 遍历注册表，钉住每个算子的声明完整性与语义约束。
func TestOperatorSpec(t *testing.T) {
	allowedInit := map[string]bool{
		"none": true, "x[0]": true, "sma(first,N)": true,
		"p0=r": true, "zero": true, "inf(never)": true,
	}
	allowedNaN := map[string]bool{"propagate": true, "unknown→NaN": true}
	categories := map[OpCategory]bool{
		CatTimeSeries: true, CatCrossSectional: true, CatUnary: true, CatBinary: true,
	}

	for name, def := range operatorRegistry {
		view := LookupOperator(name)
		if !view.Found {
			t.Errorf("算子 %q 在注册表里但 LookupOperator 返回 Found=false", name)
			continue
		}
		if view.Name != name || view.Category != def.Category || view.Arity != def.Arity {
			t.Errorf("算子 %q 的只读快照与注册表不一致：%+v", name, view)
		}
		if !categories[view.Category] {
			t.Errorf("算子 %q 的类别 %q 不在受控集合内", name, view.Category)
		}
		if view.Spec.Name != name {
			t.Errorf("算子 %q 的 Spec.Name=%q，与注册名不一致", name, view.Spec.Name)
		}
		if view.Spec.Signature == "" || !strings.Contains(view.Spec.Signature, name) {
			t.Errorf("算子 %q 的类型签名缺失或未点名自己：%q", name, view.Spec.Signature)
		}
		if !view.Spec.Causal {
			t.Errorf("算子 %q 的 Causal=false —— 前视算子不许进内核（ADR-028 §4）", name)
		}
		if !allowedInit[view.Spec.Init] {
			t.Errorf("算子 %q 的 Init=%q 不在受控词表内", name, view.Spec.Init)
		}
		if !allowedNaN[view.Spec.NaNPolicy] {
			t.Errorf("算子 %q 的 NaNPolicy=%q 不在受控词表内", name, view.Spec.NaNPolicy)
		}
		if view.Spec.State {
			if view.Spec.Lookback != 0 {
				t.Errorf("算子 %q State=true 时 Lookback 必须是 0（∞ 约定），got %d", name, view.Spec.Lookback)
			}
			if view.Spec.Init == "none" {
				t.Errorf("算子 %q 是递推算子却没有 Init 规则", name)
			}
		}
		for _, idx := range view.ScalarParams {
			if idx < 0 || idx >= view.Arity {
				t.Errorf("算子 %q 的 ScalarParams 越界 [%d]（arity=%d）", name, idx, view.Arity)
			}
		}
		for _, idx := range view.PositiveIntParams {
			if idx < 0 || idx >= view.Arity {
				t.Errorf("算子 %q 的 PositiveIntParams 越界 [%d]（arity=%d）", name, idx, view.Arity)
			}
			if !intSliceContains(view.ScalarParams, idx) {
				t.Errorf("算子 %q 的窗口/周期位 [%d] 同时也是标量位；否则 `ts_x(field, window)` 会把序列当窗口", name, idx)
			}
		}
	}

	// 窗口/周期声明表：新增这类参数位时必须同步这里（防漏声明）。
	wantWindows := map[string][]int{
		"ts_mean":       {1},
		"ts_std":        {1},
		"ts_sum":        {1},
		"ts_max":        {1},
		"ts_min":        {1},
		"ts_delay":      {1},
		"ts_delta":      {1},
		"ts_pct_change": {1},
		"ts_corr":       {2},
		"ts_rank":       {1},
		"ts_rma":        {1},
	}
	for name, want := range wantWindows {
		def, ok := operatorRegistry[name]
		if !ok {
			t.Errorf("窗口声明表里的算子 %q 未登记", name)
			continue
		}
		if !equalIntSlices(def.PositiveIntParams, want) {
			t.Errorf("算子 %q 的 PositiveIntParams=%v，want %v", name, def.PositiveIntParams, want)
		}
	}
	for name, def := range operatorRegistry {
		if _, declared := wantWindows[name]; !declared && len(def.PositiveIntParams) > 0 {
			t.Errorf("算子 %q 声明了 PositiveIntParams=%v，但不在窗口声明表里（新增请在测试中登记）",
				name, def.PositiveIntParams)
		}
	}
}

// TestOperatorSpecWindowGate 钉住窗口/周期的拒绝面与常量表达式口径。
func TestOperatorSpecWindowGate(t *testing.T) {
	illegal := []struct {
		formula string
		slot    string
	}{
		{"ts_mean(close, 0)", "第 1 个参数"},
		{"ts_mean(close, -5)", "第 1 个参数"},
		{"ts_mean(close, 2.5)", "第 1 个参数"},
		{"ts_std(close, 0)", "第 1 个参数"},
		{"ts_rank(close, 0)", "第 1 个参数"},
		{"ts_delay(close, 0)", "第 1 个参数"},
		{"ts_delta(close, -1)", "第 1 个参数"},
		{"ts_pct_change(close, 0)", "第 1 个参数"},
		{"ts_corr(close, open, 0)", "第 2 个参数"},
		{"ts_rma(close, 0)", "第 1 个参数"},
	}
	for _, tc := range illegal {
		parsed, err := NewParser().Parse(tc.formula)
		if err != nil {
			t.Fatalf("%q 在解析期就失败（窗口闸门应在 Validate 里点名参数位）：%v", tc.formula, err)
		}
		err = parsed.Validate()
		if err == nil {
			t.Errorf("%q 过了闸门 —— 窗口/周期必须是 ≥1 的整数", tc.formula)
			continue
		}
		if !strings.Contains(err.Error(), tc.slot) {
			t.Errorf("%q 的报错没有点名参数位 %q：%v", tc.formula, tc.slot, err)
		}
	}

	// 合法：窗口 1、以及常量表达式窗口（10/2 = 5）都必须通过，且 warmup
	// 推导与求值使用同一个常量折叠口径。
	legal := []struct {
		formula    string
		wantWarmup int
	}{
		{"ts_mean(close, 1)", 0},
		{"ts_mean(close, 10 / 2)", 4},
		{"ts_corr(close, open, 6)", 5},
		{"ts_delay(close, 1)", 1},
		{"ts_ewma(close, 2 / 4)", 20}, // α 是浮点标量，不受正整数闸门约束；常量折叠后 α=0.5
	}
	for _, tc := range legal {
		parsed, err := NewParser().Parse(tc.formula)
		if err != nil {
			t.Fatalf("合法表达式 %q 解析失败：%v", tc.formula, err)
		}
		if err := parsed.Validate(); err != nil {
			t.Errorf("合法表达式 %q 未过闸门：%v", tc.formula, err)
		}
		if got := DeriveWarmup(parsed.AST); got != tc.wantWarmup {
			t.Errorf("%q 的 warmup=%d，want %d（常量窗口折叠口径不一致）", tc.formula, got, tc.wantWarmup)
		}
	}
}

// TestConstantFloatFolding 钉住常量折叠的接受面与拒绝面。
func TestConstantFloatFolding(t *testing.T) {
	accepted := map[string]float64{
		"5":           5,
		"-5":          -5,
		"10 / 2":      5,
		"2 ^ 3":       8,
		"abs(neg(7))": 7,
		"sqrt(16)":    4,
	}
	for formula, want := range accepted {
		node := mustParse(t, formula)
		got, ok := constantFloat(node)
		if !ok {
			t.Errorf("%q 应可折叠为常量", formula)
			continue
		}
		if math.Abs(got-want) > 1e-12 {
			t.Errorf("%q 折叠为 %v，want %v", formula, got, want)
		}
	}

	rejected := []string{"close", "ts_mean(close, 5)", "cs_rank(close)", "1 / 0"}
	for _, formula := range rejected {
		node := mustParse(t, formula)
		if _, ok := constantFloat(node); ok {
			t.Errorf("%q 不应被折叠为标量常量", formula)
		}
	}
}

func intSliceContains(xs []int, want int) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func equalIntSlices(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
