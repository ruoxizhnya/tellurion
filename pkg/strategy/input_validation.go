// E-V29-2 的 fail-fast 校验（I-V29.P3）：策略表达式与参数在**构造期**判定，
// 不合格立即返回结构化错误，绝不进入 bar 循环之后才炸。
//
// 两个入口：
//
//   - `ValidateSignalExpression`：DSL 表达式解析 + 闸门 + 资源配额；
//   - `ValidateStrategyParams`：manifest 参数 schema 对齐（必填 / 未声明 / 类型 / 范围）；
//
// 以及聚合入口 `ValidateStrategyInputs`：一次调用报全所有问题（fail-fast 的
// 「一次改完」形态，避免「改一条重启一次」）。
//
// 数据依赖为零：本文件全部是纯函数，不需要行情/Provider —— 这正是「执行前」
// 的含义（调用方在任何取数与回测之前调用它）。
package strategy

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ruoxizhnya/tellurion-contracts/run"
	expr "tellurion/pkg/expression"
)

// expressionPositionPattern 从 DSL 解析器文案里提取字符位置。
//
// parser 的错误固定形如 `unexpected character 'x' at position 12`；
// 提取不到时 Position 留空（不编造位置）。
var expressionPositionPattern = regexp.MustCompile(`position (\d+)`)

// maxFormulaEcho 是错误里回显表达式的上限（rune），避免一条错误把整段配置
// 抄进日志。
const maxFormulaEcho = 80

// ValidateSignalExpression 在构造期编译策略表达式。
//
// 失败口径：
//   - 空表达式 / 语法错 / 闸门拒绝 / 配额超限 ⇒ `*InputError`；
//   - Owner=策略定义（表达式是策略作者写的，不是调用方的参数）；
//   - Kind=ErrInvalidExpression；解析位置从解析器文案里提取为 `offset N`。
//
// 返回 nil 表达式时调用方**没有**可求值 AST —— 不存在「先跑再看」的中间态。
func ValidateSignalExpression(field, formula string) (*expr.Expression, error) {
	field = strings.TrimSpace(field)
	if field == "" {
		field = "expression"
	}
	if strings.TrimSpace(formula) == "" {
		return nil, NewInputError(InputErrorSpec{
			Owner:   OwnerStrategyDefinition,
			Field:   field,
			Kind:    ErrInvalidExpression,
			Problem: fmt.Sprintf("字段 %q 的表达式为空：没有可求值的公式", field),
			Fix:     fmt.Sprintf("在 %q 写一条 DSL 公式（例如 cs_rank(close) > 0.8）；不走表达式策略就删掉该字段", field),
		})
	}

	compiled, err := expr.Compile(formula, expr.DefaultLimits())
	if err != nil {
		position := expressionPosition(err.Error())
		return nil, NewInputError(InputErrorSpec{
			Owner:    OwnerStrategyDefinition,
			Field:    field,
			Position: position,
			Kind:     ErrInvalidExpression,
			Cause:    err,
			Problem:  fmt.Sprintf("表达式 %q 无法编译：%v", truncateFormula(formula), err),
			Fix: fmt.Sprintf(
				"按上面指出的位置修 %q 的语法（括号配对 / 算子两侧留空格 / 函数参数个数），或改用 manifest 里已有的算子名",
				field),
		})
	}
	return compiled, nil
}

// expressionPosition 从解析器文案提取 `offset N`；没有位置信息时返回空串。
func expressionPosition(msg string) string {
	m := expressionPositionPattern.FindStringSubmatch(msg)
	if len(m) != 2 {
		return ""
	}
	return fmt.Sprintf("offset %s", m[1])
}

// truncateFormula 按 rune 截断回显（超出上限加省略号）。
func truncateFormula(formula string) string {
	if utf8.RuneCountInString(formula) <= maxFormulaEcho {
		return formula
	}
	return string([]rune(formula)[:maxFormulaEcho]) + "…"
}

// ValidateStrategyParams 按 manifest 的 params schema 校验请求参数。
//
// 一次返回全部问题（`*IssuesError`），每条都是 `*InputError`：
//   - 未声明的键 ⇒ Kind=ErrUnknownParameter，Owner=用户输入；
//   - 缺必填项 ⇒ Kind=ErrMissingParameter，Owner=用户输入；
//   - 类型不符 / 非有限数 / 越界 ⇒ ErrParameterType / ErrParameterRange；
//   - manifest 自己把参数类型写坏 ⇒ ErrParameterType，Owner=策略定义。
func ValidateStrategyParams(m run.StrategyManifest, params map[string]any) error {
	declared := make(map[string]run.ParamSchema, len(m.Params))
	for _, p := range m.Params {
		declared[p.Name] = p
	}

	var issues []error
	for _, key := range sortedMapKeys(params) {
		p, ok := declared[key]
		if !ok {
			issues = append(issues, NewInputError(InputErrorSpec{
				Owner: OwnerUserInput,
				Field: "strategy_params." + key,
				Kind:  ErrUnknownParameter,
				Problem: fmt.Sprintf("参数 %q 未在 manifest.params 中声明（已声明：%s）",
					key, strings.Join(schemaNames(m.Params), ", ")),
				Fix: fmt.Sprintf("从 strategy_params 删除 %q，或先在 manifest.params 里声明它的 type/范围", key),
			}))
			continue
		}
		if issue := validateParamValue(p, params[key]); issue != nil {
			issues = append(issues, issue)
		}
	}

	for _, p := range m.Params {
		if !p.Required {
			continue
		}
		if _, given := params[p.Name]; given {
			continue
		}
		issues = append(issues, NewInputError(InputErrorSpec{
			Owner: OwnerUserInput,
			Field: "strategy_params." + p.Name,
			Kind:  ErrMissingParameter,
			Problem: fmt.Sprintf("缺少 manifest 声明的必填参数 %q（required=true；manifest 默认值 %s 不能替代显式给值）",
				p.Name, describeDefault(p.Default)),
			Fix: fmt.Sprintf("在 strategy_params 中显式给出 %q（本次请求没带这个键）", p.Name),
		}))
	}

	if len(issues) == 0 {
		return nil
	}
	return &IssuesError{Subject: fmt.Sprintf("策略 %q 的参数", m.StrategyID), Issues: issues}
}

// ValidateStrategyInputs 是构造期的聚合入口：参数 + 表达式一次校验、一次报全。
//
// 调用方在任何取数/回测之前调用它；返回 nil 才能构造策略实例。
// `expressions` 的键是字段路径（如 `signal.expression`），值是 DSL 公式。
func ValidateStrategyInputs(m run.StrategyManifest, params map[string]any, expressions map[string]string) error {
	var issues []error

	if err := ValidateStrategyParams(m, params); err != nil {
		var aggregated *IssuesError
		if errors.As(err, &aggregated) {
			issues = append(issues, aggregated.Issues...)
		} else {
			issues = append(issues, err)
		}
	}

	fields := make([]string, 0, len(expressions))
	for field := range expressions {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	for _, field := range fields {
		if _, err := ValidateSignalExpression(field, expressions[field]); err != nil {
			issues = append(issues, err)
		}
	}

	if len(issues) == 0 {
		return nil
	}
	return &IssuesError{Subject: fmt.Sprintf("策略 %q 的输入", m.StrategyID), Issues: issues}
}

// validateParamValue 校验单个参数值（类型 → 有限性 → 范围）。
func validateParamValue(p run.ParamSchema, value any) error {
	switch p.Type {
	case run.ParamTypeNumber:
		f, ok := numericValue(value)
		if !ok {
			return NewInputError(InputErrorSpec{
				Owner:   OwnerUserInput,
				Field:   "strategy_params." + p.Name,
				Kind:    ErrParameterType,
				Problem: fmt.Sprintf("参数 %q 必须是数值，得到 %T(%v)", p.Name, value, value),
				Fix:     fmt.Sprintf("把 strategy_params.%s 改成数值（例如 20，而不是 %q）", p.Name, fmt.Sprint(value)),
			})
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return NewInputError(InputErrorSpec{
				Owner:   OwnerUserInput,
				Field:   "strategy_params." + p.Name,
				Kind:    ErrParameterRange,
				Problem: fmt.Sprintf("参数 %q 必须是有限数值，得到 %v", p.Name, f),
				Fix:     fmt.Sprintf("把 strategy_params.%s 换成有限数值（不要 NaN/Inf）", p.Name),
			})
		}
		if p.Min != nil && f < *p.Min {
			return NewInputError(InputErrorSpec{
				Owner:   OwnerUserInput,
				Field:   "strategy_params." + p.Name,
				Kind:    ErrParameterRange,
				Problem: fmt.Sprintf("参数 %q = %v 低于声明下界 %v（区间 %s）", p.Name, f, *p.Min, describeBounds(p)),
				Fix:     fmt.Sprintf("把 strategy_params.%s 调到 %s 之内", p.Name, describeBounds(p)),
			})
		}
		if p.Max != nil && f > *p.Max {
			return NewInputError(InputErrorSpec{
				Owner:   OwnerUserInput,
				Field:   "strategy_params." + p.Name,
				Kind:    ErrParameterRange,
				Problem: fmt.Sprintf("参数 %q = %v 高于声明上界 %v（区间 %s）", p.Name, f, *p.Max, describeBounds(p)),
				Fix:     fmt.Sprintf("把 strategy_params.%s 调到 %s 之内", p.Name, describeBounds(p)),
			})
		}
	case run.ParamTypeString:
		if _, ok := value.(string); !ok {
			return NewInputError(InputErrorSpec{
				Owner:   OwnerUserInput,
				Field:   "strategy_params." + p.Name,
				Kind:    ErrParameterType,
				Problem: fmt.Sprintf("参数 %q 必须是 string，得到 %T(%v)", p.Name, value, value),
				Fix:     fmt.Sprintf("把 strategy_params.%s 改成字符串字面量", p.Name),
			})
		}
	case run.ParamTypeBool:
		if _, ok := value.(bool); !ok {
			return NewInputError(InputErrorSpec{
				Owner:   OwnerUserInput,
				Field:   "strategy_params." + p.Name,
				Kind:    ErrParameterType,
				Problem: fmt.Sprintf("参数 %q 必须是 bool，得到 %T(%v)", p.Name, value, value),
				Fix:     fmt.Sprintf("把 strategy_params.%s 改成 true/false", p.Name),
			})
		}
	default:
		return NewInputError(InputErrorSpec{
			Owner:   OwnerStrategyDefinition,
			Field:   "manifest.params." + p.Name,
			Kind:    ErrParameterType,
			Problem: fmt.Sprintf("manifest 里参数 %q 的 type %q 未声明或非法（词表：number / string / bool）", p.Name, p.Type),
			Fix:     fmt.Sprintf("在 manifest.params 中给 %q 写 type=number|string|bool 之一", p.Name),
		})
	}
	return nil
}

// sortedMapKeys 返回参数键的升序副本（错误顺序稳定，便于比对与回归）。
func sortedMapKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// schemaNames 返回 manifest 声明的参数名（升序；空时给 `(none)`）。
func schemaNames(params []run.ParamSchema) []string {
	out := make([]string, 0, len(params))
	for _, p := range params {
		out = append(out, p.Name)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return []string{"(none)"}
	}
	return out
}

// describeDefault 把默认值折成人读文本。
func describeDefault(v any) string {
	if v == nil {
		return "无默认值"
	}
	return fmt.Sprintf("%v", v)
}

// describeBounds 把 [min,max] 折成文本（nil 侧写 `-∞` / `+∞`）。
func describeBounds(p run.ParamSchema) string {
	minText, maxText := "-∞", "+∞"
	if p.Min != nil {
		minText = fmt.Sprintf("%v", *p.Min)
	}
	if p.Max != nil {
		maxText = fmt.Sprintf("%v", *p.Max)
	}
	return fmt.Sprintf("[%s, %s]", minText, maxText)
}
