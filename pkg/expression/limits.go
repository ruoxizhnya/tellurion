// 表达式执行的资源配额（I-V09.P4 / E-V09-3）。
//
// 背景（vision §V-09）：DSL 必须「资源上限生效」——节点数、嵌套深度、
// 窗口、回看长度、样本规模与求值时间都要有上限，超限**拒绝并给出可审计的
// 错误**，而不是等 OOM / 长尾卡住再兜底。
//
// 与 L1 闸门（`Expression.Validate`）的分工：
//   - 闸门回答「这个表达式合不合法」（算子/字段/arity/窗口类型）；
//   - 本文件回答「这个合法表达式**能不能跑得起**」（成本上限）。
//
// 两者都 fail-closed，但错误类型不同：`LimitError` 携带配额名与实测值，
// 便于上层（海选批次 / Agent）把「太贵」与「写错」区分开。
//
// 零值语义：`Limits{}` 表示**不设上限**（调用方显式选择）。生产入口应使用
// `DefaultLimits()`；`Validate()` 拒绝负数配置（负值既不是上限也不是不限，
// 一定是调用方写错了）。
package expression

import (
	"fmt"
	"time"
)

// Limits 是表达式的资源配额。每个字段的 0 值都表示「本项不限」。
type Limits struct {
	// MaxNodes 是 AST 节点总数的上限（字面量/字段/算子/运算符各算一个）。
	MaxNodes int
	// MaxDepth 是 AST 嵌套深度上限（根节点深度为 1）。
	MaxDepth int
	// MaxWindow 是单个窗口/周期参数的上限（ts_mean(close, N) 的 N）。
	MaxWindow int
	// MaxLookback 是静态推导出的有限回看长度上限。递推算子（State=true）
	// 的回看是 ∞，不受本项约束 —— 由 MaxBars 在求值规模上兜底。
	MaxLookback int
	// MaxSymbols 是单次求值的横截面成员数上限。
	MaxSymbols int
	// MaxBars 是单次求值的序列长度上限。
	MaxBars int
	// MaxMemoryBytes 是单次求值结果内存的估算上限（symbols × bars × 8 字节，
	// 只计结果矩阵，不含临时量 —— 这是下界估算，不是精确分配器）。
	MaxMemoryBytes int64
	// MaxEvalDuration 是单次求值的时间预算；0 = 不限。
	MaxEvalDuration time.Duration
}

// DefaultLimits 是生产默认配额：足以覆盖数千条候选与常规窗口，又能挡住
// 指数级膨胀与无界回看。
func DefaultLimits() Limits {
	return Limits{
		MaxNodes:        512,
		MaxDepth:        32,
		MaxWindow:       2048,
		MaxLookback:     4096,
		MaxSymbols:      10000,
		MaxBars:         100000,
		MaxMemoryBytes:  512 << 20, // 512 MiB 结果矩阵
		MaxEvalDuration: 30 * time.Second,
	}
}

// Validate 校验配额配置本身（fail-closed：负数一定是调用方写错）。
func (l Limits) Validate() error {
	fields := []struct {
		name string
		val  int
	}{
		{"MaxNodes", l.MaxNodes},
		{"MaxDepth", l.MaxDepth},
		{"MaxWindow", l.MaxWindow},
		{"MaxLookback", l.MaxLookback},
		{"MaxSymbols", l.MaxSymbols},
		{"MaxBars", l.MaxBars},
	}
	for _, f := range fields {
		if f.val < 0 {
			return fmt.Errorf("expression limits: %s=%d 非法（0=不限，正数=上限）", f.name, f.val)
		}
	}
	if l.MaxMemoryBytes < 0 {
		return fmt.Errorf("expression limits: MaxMemoryBytes=%d 非法（0=不限）", l.MaxMemoryBytes)
	}
	if l.MaxEvalDuration < 0 {
		return fmt.Errorf("expression limits: MaxEvalDuration=%s 非法（0=不限）", l.MaxEvalDuration)
	}
	return nil
}

// LimitError 是一条被触发的配额，携带配额名与实测值（可审计、可机读）。
type LimitError struct {
	// Limit 是配额名：nodes / depth / window / lookback / symbols / bars /
	// memory / time。
	Limit string
	// Got 是实测值（窗口/回看/规模为个数，memory 为字节，time 为纳秒）。
	Got int64
	// Max 是配置的上限。
	Max int64
}

func (e *LimitError) Error() string {
	if e.Limit == "time" {
		return fmt.Sprintf("expression limits: %s 预算超限：已用 %s，上限 %s",
			e.Limit, time.Duration(e.Got), time.Duration(e.Max))
	}
	return fmt.Sprintf("expression limits: %s 超限：%d > %d", e.Limit, e.Got, e.Max)
}

// CheckExpression 静态检查表达式是否在配额内（节点/深度/窗口/回看）。
//
// 不做 `Validate()`（合法性与成本是两件事）；调用方通常在 Validate 之后调用。
func (l Limits) CheckExpression(expr *Expression) error {
	if expr == nil || expr.AST == nil {
		return fmt.Errorf("expression limits: nil expression/AST")
	}
	if err := l.Validate(); err != nil {
		return err
	}

	nodes := 0
	var visit func(node Node, depth int) error
	visit = func(node Node, depth int) error {
		if node == nil {
			return nil
		}
		nodes++
		if l.MaxNodes > 0 && nodes > l.MaxNodes {
			return &LimitError{Limit: "nodes", Got: int64(nodes), Max: int64(l.MaxNodes)}
		}
		if l.MaxDepth > 0 && depth > l.MaxDepth {
			return &LimitError{Limit: "depth", Got: int64(depth), Max: int64(l.MaxDepth)}
		}
		if fn, ok := node.(*FunctionNode); ok && l.MaxWindow > 0 {
			if def, registered := operatorRegistry[fn.Name]; registered {
				for _, idx := range def.PositiveIntParams {
					if idx < 0 || idx >= len(fn.Args) {
						continue // 越界由闸门报「注册表错误」，这里不重复
					}
					if v, ok := constantFloat(fn.Args[idx]); ok && int64(v) > int64(l.MaxWindow) {
						return &LimitError{Limit: "window", Got: int64(v), Max: int64(l.MaxWindow)}
					}
				}
			}
		}
		for _, child := range node.Children() {
			if err := visit(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(expr.AST, 1); err != nil {
		return err
	}

	if l.MaxLookback > 0 {
		bars, infinite := DeriveLookback(expr.AST)
		if !infinite && int64(bars) > int64(l.MaxLookback) {
			return &LimitError{Limit: "lookback", Got: int64(bars), Max: int64(l.MaxLookback)}
		}
	}
	return nil
}

// CheckEvalFootprint 检查一次求值的横截面成员数、序列长度与结果内存估算。
func (l Limits) CheckEvalFootprint(symbols, bars int) error {
	if err := l.Validate(); err != nil {
		return err
	}
	if symbols < 0 || bars < 0 {
		return fmt.Errorf("expression limits: footprint 入参非法 symbols=%d bars=%d", symbols, bars)
	}
	if l.MaxSymbols > 0 && symbols > l.MaxSymbols {
		return &LimitError{Limit: "symbols", Got: int64(symbols), Max: int64(l.MaxSymbols)}
	}
	if l.MaxBars > 0 && bars > l.MaxBars {
		return &LimitError{Limit: "bars", Got: int64(bars), Max: int64(l.MaxBars)}
	}
	if l.MaxMemoryBytes > 0 {
		need := int64(symbols) * int64(bars) * 8
		if need > l.MaxMemoryBytes {
			return &LimitError{Limit: "memory", Got: need, Max: l.MaxMemoryBytes}
		}
	}
	return nil
}

// EvalBudget 是一次求值的时间预算。批量宿主（海选 / Agent）在每个候选、
// 每个 symbol 批次之间调用 `Exceeded()`，超限即中止并记录 LimitError。
type EvalBudget struct {
	limit time.Duration
	start time.Time
	now   func() time.Time
}

// NewEvalBudget 按配额创建时间预算；MaxEvalDuration=0 时返回 nil（不监控）。
func (l Limits) NewEvalBudget() *EvalBudget {
	if l.MaxEvalDuration <= 0 {
		return nil
	}
	return &EvalBudget{limit: l.MaxEvalDuration, start: time.Now(), now: time.Now}
}

// Elapsed 返回预算开始时至今的耗时。
func (b *EvalBudget) Elapsed() time.Duration {
	if b == nil {
		return 0
	}
	return b.now().Sub(b.start)
}

// Exceeded 报告是否已超出时间预算；未超出返回 nil。
func (b *EvalBudget) Exceeded() error {
	if b == nil {
		return nil
	}
	elapsed := b.Elapsed()
	if elapsed > b.limit {
		return &LimitError{Limit: "time", Got: int64(elapsed), Max: int64(b.limit)}
	}
	return nil
}
