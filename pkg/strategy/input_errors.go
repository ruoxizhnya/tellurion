// E-V29-2（I-V29.P3 fail-fast / I-V29.P6 可读错误）的 core 腿。
//
// 设计 §3 的口径：策略表达式与参数的错误必须**结构化**，四要素缺一不可：
//
//   - 谁的问题：Owner（用户输入 / 策略定义 / 平台配置 / 上游服务）；
//   - 哪个字段或表达式位置：Field（必填）+ Position（表达式解析位置，可空）；
//   - 缺什么 / 错在哪：Problem；
//   - 怎么修：Fix（动作 + 改哪个键/哪个文件）。
//
// 为什么在**构造期**拒笼统文案：`fmt.Errorf("invalid expression")`、
// `"参数错误"` 这类文案一旦进了生产日志，排查成本全部转嫁给读日志的人。
// 把它挡在错误**生成处**（`NewInputError` 的规格校验）比事后 review 可靠：
// 漏写四要素的调用点当场变成一条「错误规格不合格」，并由 `TestReadableError`
// 钉住。agent 侧（tellurion-agent）已按同一口径落地，本文件不 import 它的包。
package strategy

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Owner 是问题的归属方。只允许四类：归属方一旦含糊，修的人就找错了对象。
type Owner string

const (
	// OwnerUserInput：请求体 / `strategy_params` 里的取值 —— 调用方改。
	OwnerUserInput Owner = "user_input"
	// OwnerStrategyDefinition：策略声明 / 表达式本身 —— 策略作者改。
	OwnerStrategyDefinition Owner = "strategy_definition"
	// OwnerPlatformConfig：进程配置（viper / 环境变量）—— 运维改。
	OwnerPlatformConfig Owner = "platform_config"
	// OwnerUpstreamService：上游服务或数据源不可用 —— 上游修。
	OwnerUpstreamService Owner = "upstream_service"
)

// String 返回中文标签（进错误文本，便于运维一眼分工）。
func (o Owner) String() string {
	switch o {
	case OwnerUserInput:
		return "用户输入"
	case OwnerStrategyDefinition:
		return "策略定义"
	case OwnerPlatformConfig:
		return "平台配置"
	case OwnerUpstreamService:
		return "上游服务"
	default:
		return string(o)
	}
}

// valid 报告归属方是否在四类词表内。
func (o Owner) valid() bool {
	switch o {
	case OwnerUserInput, OwnerStrategyDefinition, OwnerPlatformConfig, OwnerUpstreamService:
		return true
	default:
		return false
	}
}

// 归属方哨兵：`errors.Is(err, ErrUserInput)` 即可分类，不必 As 之后再比字段。
var (
	ErrUserInput          = errors.New("strategy: 问题归属=用户输入")
	ErrStrategyDefinition = errors.New("strategy: 问题归属=策略定义")
	ErrPlatformConfig     = errors.New("strategy: 问题归属=平台配置")
	ErrUpstreamService    = errors.New("strategy: 问题归属=上游服务")
)

// sentinel 返回归属方对应的哨兵错误（未登记返回 nil）。
func (o Owner) sentinel() error {
	switch o {
	case OwnerUserInput:
		return ErrUserInput
	case OwnerStrategyDefinition:
		return ErrStrategyDefinition
	case OwnerPlatformConfig:
		return ErrPlatformConfig
	case OwnerUpstreamService:
		return ErrUpstreamService
	default:
		return nil
	}
}

// 场景哨兵（与归属方正交：同一场景可以落在不同 owner 上，例如「参数类型未声明」
// 是策略定义的问题，「参数类型不符」是用户输入的问题）。
var (
	// ErrInvalidExpression 表示策略表达式无法编译（语法 / 闸门 / 配额）。
	ErrInvalidExpression = errors.New("strategy: 表达式非法")
	// ErrMissingParameter 表示 manifest 声明必填的参数没有给值。
	ErrMissingParameter = errors.New("strategy: 缺少必填参数")
	// ErrUnknownParameter 表示出现了 manifest 未声明的参数键。
	ErrUnknownParameter = errors.New("strategy: 未声明参数")
	// ErrParameterType 表示参数类型与声明不符（或声明本身类型未定义）。
	ErrParameterType = errors.New("strategy: 参数类型不符")
	// ErrParameterRange 表示参数值越出声明的范围。
	ErrParameterRange = errors.New("strategy: 参数越界")
	// ErrInvalidStrategyConfig 表示策略配置项不在词表内（例如 action 拼错）。
	ErrInvalidStrategyConfig = errors.New("strategy: 策略配置非法")
)

// ErrErrorSpecInvalid 表示构造结构化错误时给的规格本身不合格（典型：笼统文案）。
//
// 它不是运行期业务错误，而是**调用点写错了错误**：本包所有错误构造都过
// `NewInputError`，规格不合格时返回 `*ErrorSpecError`，由用例当场抓红。
var ErrErrorSpecInvalid = errors.New("strategy: 错误规格不合格")

// ErrorSpecError 是「这条错误本身写不清楚」的报错。
type ErrorSpecError struct {
	// Field 是规格里给出的字段名（可能为空 —— 空本身也是一种不合格）。
	Field string
	// Reason 说明哪一项不合格（归属方 / 字段名 / Problem / Fix）。
	Reason string
}

// Error 实现 error；文本必须自解释（它自己也要能被人修）。
func (e *ErrorSpecError) Error() string {
	field := e.Field
	if strings.TrimSpace(field) == "" {
		field = "<空>"
	}
	return fmt.Sprintf(
		"[strategy] 拒绝构造笼统错误（field=%s）：%s —— 请按四要素改写：谁的（Owner）/ 哪个字段（Field）/ 缺什么（Problem）/ 怎么修（Fix）",
		field, e.Reason)
}

// Unwrap 让 `errors.Is(err, ErrErrorSpecInvalid)` 成立。
func (e *ErrorSpecError) Unwrap() error { return ErrErrorSpecInvalid }

// InputError 是策略输入类问题的结构化错误。
//
// 字段语义见文件头。`Kind` / `Cause` 只参与 `errors.Is` / `errors.As`，
// 不重复打印 —— 可读文本由 Owner/Field/Position/Problem/Fix 拼成，避免
// 同一句话在日志里出现两遍。
type InputError struct {
	Owner    Owner  `json:"owner"`
	Field    string `json:"field"`
	Position string `json:"position,omitempty"`
	Problem  string `json:"problem"`
	Fix      string `json:"fix"`
	// Kind 是场景哨兵（ErrInvalidExpression 等），可空。
	Kind error `json:"-"`
	// Cause 是底层原因（解析器错误等），可空。
	Cause error `json:"-"`
}

// Error 实现 error，固定形如：
//
//	[用户输入] strategy_params.top_n：缺少 manifest 声明的必填参数 "top_n"；修法：在 strategy_params 中显式给出 "top_n"=5
func (e *InputError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s", e.Owner, e.Field)
	if e.Position != "" {
		fmt.Fprintf(&b, "（%s）", e.Position)
	}
	fmt.Fprintf(&b, "：%s", e.Problem)
	if e.Fix != "" {
		fmt.Fprintf(&b, "；修法：%s", e.Fix)
	}
	return b.String()
}

// Unwrap 返回归属方哨兵、场景哨兵与底层原因（nil 项由 errors.Is 忽略）。
func (e *InputError) Unwrap() []error {
	out := make([]error, 0, 3)
	if s := e.Owner.sentinel(); s != nil {
		out = append(out, s)
	}
	if e.Kind != nil {
		out = append(out, e.Kind)
	}
	if e.Cause != nil {
		out = append(out, e.Cause)
	}
	return out
}

// InputErrorSpec 是 `NewInputError` 的入参（字面量构造，便于调用点一次写全）。
type InputErrorSpec struct {
	Owner    Owner
	Field    string
	Position string
	Problem  string
	Fix      string
	Kind     error
	Cause    error
}

// NewInputError 构造一条结构化错误；规格不合格时返回 `*ErrorSpecError`。
//
// 返回值类型是 `error`（而不是 `*InputError`），调用点因此可以无分支地
// `return NewInputError(...)`；合格与否由本函数在**构造期**判定。
func NewInputError(spec InputErrorSpec) error {
	if err := spec.validate(); err != nil {
		return err
	}
	return &InputError{
		Owner:    spec.Owner,
		Field:    spec.Field,
		Position: spec.Position,
		Problem:  spec.Problem,
		Fix:      spec.Fix,
		Kind:     spec.Kind,
		Cause:    spec.Cause,
	}
}

// validate 判定规格是否四要素齐全、文案是否脱离「笼统」。
func (s InputErrorSpec) validate() error {
	if !s.Owner.valid() {
		return &ErrorSpecError{
			Field:  s.Field,
			Reason: fmt.Sprintf("归属方 %q 不在四类词表内（%s / %s / %s / %s）", s.Owner, OwnerUserInput, OwnerStrategyDefinition, OwnerPlatformConfig, OwnerUpstreamService),
		}
	}
	if strings.TrimSpace(s.Field) == "" {
		return &ErrorSpecError{Reason: "缺少字段名（Field）：修的人无法知道是哪个参数/哪条表达式"}
	}
	if IsVagueMessage(s.Problem) {
		return &ErrorSpecError{
			Field:  s.Field,
			Reason: fmt.Sprintf("Problem=%q 笼统（必须点名缺什么/错在哪）", s.Problem),
		}
	}
	if IsVagueMessage(s.Fix) {
		return &ErrorSpecError{
			Field:  s.Field,
			Reason: fmt.Sprintf("Fix=%q 不可执行（必须给出改哪个键/哪条表达式、改成什么）", s.Fix),
		}
	}
	return nil
}

// vagueChinesePhrases 是「看一眼仍然不知道改哪」的中文空话。
//
// 只在**整句**命中时判笼统的中文短语很少（它们几乎总以整句出现）；
// 英文单词（error / failed / invalid）很容易是长句的一部分（例如解析器的
// "invalid number at position 3"），因此统一放在 exactVague 里**精确匹配**，
// 不做包含判断 —— 否则会把合格的详细文案误杀。
var vagueChinesePhrases = []string{
	"参数错误", "参数有误", "参数不合法", "执行失败", "运行失败", "内部错误", "未知错误", "请求失败",
}

// exactVague 是「整句就是它」才算笼统的短语（小写比较）。
var exactVague = []string{
	"error", "errors", "failed", "failure", "invalid", "invalid expression",
	"invalid parameter", "invalid params", "bad request", "unknown error",
}

// IsVagueMessage 报告一段文案是否笼统到无法定位问题：空、过短（<8 字符）、
// 命中中文空话，或整句就是英文空话。
func IsVagueMessage(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	t = strings.Trim(t, " \t\r\n.。!！:：;；,，")
	if t == "" {
		return true
	}
	if utf8.RuneCountInString(t) < 8 {
		return true
	}
	for _, p := range vagueChinesePhrases {
		if strings.Contains(t, p) {
			return true
		}
	}
	for _, p := range exactVague {
		if t == p {
			return true
		}
	}
	return false
}

// IssuesError 汇总一次校验里的全部问题（fail-fast：一次报全，不是让运维
// 改一条重启一次）。
type IssuesError struct {
	// Subject 是被校验的对象（例如 `策略 "momentum-v2" 的输入`）。
	Subject string
	// Issues 是逐条结构化问题（通常都是 *InputError）。
	Issues []error
}

// Error 把每条问题一行列出。
func (e *IssuesError) Error() string {
	lines := make([]string, 0, len(e.Issues))
	for _, issue := range e.Issues {
		if issue == nil {
			continue
		}
		lines = append(lines, issue.Error())
	}
	return fmt.Sprintf("strategy: %s 不合格（%d 项）：\n- %s", e.Subject, len(lines), strings.Join(lines, "\n- "))
}

// Unwrap 让聚合错误也能被 `errors.Is` 逐条分类（Go 1.20+ 多错误展开）。
func (e *IssuesError) Unwrap() []error {
	out := make([]error, 0, len(e.Issues))
	for _, issue := range e.Issues {
		if issue != nil {
			out = append(out, issue)
		}
	}
	return out
}

// IsIssuesError 报告错误是否为聚合校验失败（供入口分支用）。
func IsIssuesError(err error) bool {
	var issues *IssuesError
	return errors.As(err, &issues)
}
