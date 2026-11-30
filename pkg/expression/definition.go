// 定义驱动的表达式编译（I-V04.P3 / E-V04-2）。
//
// 背景（蓝图 §5.2 / ADR-045）：因子定义从 Go 代码迁入「库里公式」——名字 +
// 公式文本 + 输入字段 + 版本哈希。新增/修改一个**公式型或叶子型**因子应当
// 只是**数据变化**（一行 FactorDefinition），不允许改 DDL、写 SQL、加 Go
// 出口。本文件提供这条路径的唯一编译入口：
//
//	Definition（最小投影）→ Compile → Validate → 资源配额 → CompiledDefinition
//
// 依赖方向：`pkg/expression` **不 import 领域包**（`pkg/domain` 已用注释冻结
// 这条反向依赖）。调用方把 `domain.FactorDefinition` 投影成 `Definition`
// 即可；两端字段一致性由测试（`TestDefinitionDriven`）对全部种子定义钉住。
package expression

import (
	"fmt"
	"sort"
	"strings"
)

// Definition 是因子定义在编译层的最小投影：只保留与求值相关的字段。
type Definition struct {
	// Name 是因子名（可空；仅用于错误信息）。不校验名册 —— 名册冻结属领域层。
	Name string
	// Formula 是主公式（DSL 语法）。
	Formula string
	// Validity 是可选的域过滤公式（同语法）：逐点非零且非 NaN 才算有效分数。
	// 缺失语义靠它承载，禁止用「乘 0/1 掩码」把域外值变成有效 0。
	Validity string
	// InputFields 是定义的输入字段声明（用于数据装配）。编译期与公式里
	// 实际引用的字段**双向核对**：装配与求值引用不一致 = 静默错位。
	InputFields []string
}

// CompiledDefinition 是编译产物：公式 AST + 可选的域过滤 AST。
type CompiledDefinition struct {
	Name       string
	Expression *Expression
	Validity   *Expression
	// InputFields 是规范化（去重、升序）后的输入字段集合。
	InputFields []string
}

// Compile 解析 + 闸门 + 资源配额，返回可求值表达式。
//
// `limits` 用零值表示不限；生产入口应传 `DefaultLimits()`。
func Compile(formula string, limits Limits) (*Expression, error) {
	if strings.TrimSpace(formula) == "" {
		return nil, fmt.Errorf("expression: 空公式")
	}
	if err := limits.Validate(); err != nil {
		return nil, err
	}
	expr, err := NewParser().Parse(formula)
	if err != nil {
		return nil, fmt.Errorf("解析失败: %w", err)
	}
	if err := expr.Validate(); err != nil {
		return nil, fmt.Errorf("闸门拒绝: %w", err)
	}
	if err := limits.CheckExpression(expr); err != nil {
		return nil, err
	}
	return expr, nil
}

// CompileDefinition 编译一条因子定义（零 DDL、零代码改动路径）。
func CompileDefinition(def Definition, limits Limits) (*CompiledDefinition, error) {
	label := def.Name
	if label == "" {
		label = "<unnamed>"
	}
	if strings.TrimSpace(def.Formula) == "" {
		return nil, fmt.Errorf("factor definition %q: formula 不能为空", label)
	}

	expr, err := Compile(def.Formula, limits)
	if err != nil {
		return nil, fmt.Errorf("factor definition %q: formula: %w", label, err)
	}

	derived := expr.InputFields()
	declared, err := normalizeFieldList(def.InputFields)
	if err != nil {
		return nil, fmt.Errorf("factor definition %q: %w", label, err)
	}
	if err := compareFieldLists(label, "input_fields", declared, derived); err != nil {
		return nil, err
	}

	var validity *Expression
	if strings.TrimSpace(def.Validity) != "" {
		validity, err = Compile(def.Validity, limits)
		if err != nil {
			return nil, fmt.Errorf("factor definition %q: validity: %w", label, err)
		}
		// 域过滤只能引用已声明的输入字段；多出来的字段没有装配来源。
		for _, field := range validity.InputFields() {
			if !containsString(declared, field) {
				return nil, fmt.Errorf("factor definition %q: validity 引用了未声明的输入字段 %q（声明：%v）",
					label, field, declared)
			}
		}
	}

	return &CompiledDefinition{
		Name:        def.Name,
		Expression:  expr,
		Validity:    validity,
		InputFields: declared,
	}, nil
}

// Hash 返回编译产物在 provenance 里的内容指纹：公式/有效性/输入集合。
func (c *CompiledDefinition) Hash() string {
	if c == nil || c.Expression == nil {
		return ""
	}
	validityHash := ""
	if c.Validity != nil {
		validityHash = c.Validity.ExpressionHash()
	}
	return hashParts("factor-definition", c.Name, c.Expression.ExpressionHash(), validityHash,
		strings.Join(c.InputFields, ","))
}

// InputFields 返回表达式引用的标识符集合（去重、升序）。
//
// 说明：横截面分组标签（如 `sector`）也会被计入 —— 它是公式的引用面，
// 是否属于「数据字段」由领域层按 FieldSource 判定（`IsDataField`）。
func (e *Expression) InputFields() []string {
	if e == nil || e.AST == nil {
		return nil
	}
	seen := make(map[string]bool)
	var walk func(node Node)
	walk = func(node Node) {
		if node == nil {
			return
		}
		if id, ok := node.(*IdentifierNode); ok {
			seen[id.Name] = true
		}
		for _, child := range node.Children() {
			walk(child)
		}
	}
	walk(e.AST)

	fields := make([]string, 0, len(seen))
	for name := range seen {
		fields = append(fields, name)
	}
	sort.Strings(fields)
	return fields
}

// normalizeFieldList 去空白、去重、排序；空元素视为声明错误。
func normalizeFieldList(fields []string) ([]string, error) {
	if len(fields) == 0 {
		return nil, fmt.Errorf("input_fields 至少声明一个字段")
	}
	seen := make(map[string]bool, len(fields))
	normalized := make([]string, 0, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			return nil, fmt.Errorf("input_fields 含空字段名")
		}
		if seen[field] {
			return nil, fmt.Errorf("input_fields 含重复字段 %q", field)
		}
		seen[field] = true
		normalized = append(normalized, field)
	}
	sort.Strings(normalized)
	return normalized, nil
}

// compareFieldLists 双向核对「声明字段」与「公式引用字段」。
func compareFieldLists(label, what string, declared, derived []string) error {
	if len(declared) == len(derived) {
		same := true
		for i := range declared {
			if declared[i] != derived[i] {
				same = false
				break
			}
		}
		if same {
			return nil
		}
	}
	return fmt.Errorf("factor definition %q: %s 与公式引用不一致（声明：%v，公式引用：%v）",
		label, what, declared, derived)
}

func containsString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
