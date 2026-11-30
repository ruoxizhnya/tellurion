package strategy

// I-V29.P4（core 侧，E-V29-3）与 I-V29.P2/P3 的首个可验收切片：
// 策略声明的**指纹**与**启动校验**。
//
// 契约侧（`contracts/run`）只做「声明自身是否自洽」；本文件补上需要外部
// 真相的那一半：
//   - 特征在不在目录里、类型与单位对不对；
//   - 参数是否越界、是否缺必填、是否出现未声明的键；
//   - 数据依赖的数据集是否登记。
//
// 失败口径：一次启动校验把所有缺项**一起**报出来（`KernelDeclarationError`
// 逐条列出 owner 与修复动作），而不是让运维改一条重启一次。
//
// `ManifestHash` 是 run 身份的一个分量（V-29.P4）：声明变了就换 hash，
// 声明缺失时不写帧 ⇒ 历史 `run_spec_hash` 逐字节不变（ADR-047 D2）。

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/run"
)

// manifestHashDomain 是策略声明指纹的域标签。
//
// 域标签的作用是防止「一个恰好等于另一个 hash 输入串」的冒充；`v1` 与
// run_spec_hash 的 `v1` 同代（ADR-047 D2：不改 run_spec_hash 口径 —— 本
// 指纹只新增一个**可选分量**，不改变既有分量编码）。
const manifestHashDomain = "tellurion.strategy_manifest_hash.v1"

// ManifestHash 返回策略声明的指纹（hex）。
//
// 编码顺序写死在这里；改顺序 / 改字段集等于让所有历史声明指纹失效。
// 先 `Validate()` 再编码：一份自相矛盾的声明没有稳定指纹可言。
func ManifestHash(m run.StrategyManifest) (string, error) {
	if err := m.Validate(); err != nil {
		return "", fmt.Errorf("strategy: manifest hash: %w", err)
	}
	c := contracts.NewCanonical(manifestHashDomain)
	c.Str("strategy_id", m.StrategyID)
	c.Str("version", m.Version)
	c.Str("frequency", string(m.Frequency))
	c.SymbolSet("universe", m.Universe)

	for _, f := range m.RequiredFeatures {
		c.Str("feature", f.Name)
		c.Str("feature_dtype", string(f.DType))
		c.Str("feature_unit", f.Unit)
		c.Str("feature_required", strconv.FormatBool(f.Required))
	}
	for _, p := range m.Params {
		c.Str("param", p.Name)
		c.Str("param_type", string(p.Type))
		c.Str("param_min", formatOptionalFloat(p.Min))
		c.Str("param_max", formatOptionalFloat(p.Max))
		c.Str("param_required", strconv.FormatBool(p.Required))
		c.Str("param_default", formatParamDefault(p.Default))
	}
	for _, d := range m.DataDependencies {
		c.Str("dataset", d.Dataset)
		c.Str("dataset_frequency", string(d.Frequency))
		c.Int("dataset_max_staleness_seconds", d.MaxStalenessSeconds)
	}
	return c.Hex()
}

// formatOptionalFloat 把 nil / 数值折成稳定的字符串（nil = 该侧无界）。
func formatOptionalFloat(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'g', -1, 64)
}

// formatParamDefault 把默认值折成稳定字符串（nil = 无默认值）。
func formatParamDefault(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%T:%v", v, v)
}

// KernelFeature 是特征目录里一条登记的元数据（启动校验的外部真相）。
type KernelFeature struct {
	DType domain.DType
	Unit  string
}

// KernelEnvironment 是启动校验所需的外部真相。
//
// nil 的 `Datasets` 表示「数据依赖目录未接入」：此时任何一条
// `data_dependencies` 都无法核对，按 fail-closed 报缺项，而不是默认通过。
type KernelEnvironment struct {
	Features map[string]KernelFeature
	Datasets map[string]bool
}

// KernelDeclarationError 汇总一次启动校验的全部问题（可读、逐条点名）。
type KernelDeclarationError struct {
	StrategyID string
	Problems   []string
}

// Error 实现 error（每条一行，末行给修复指向）。
func (e *KernelDeclarationError) Error() string {
	return fmt.Sprintf("strategy: %q 的声明无法启动（%d 项）：\n- %s",
		e.StrategyID, len(e.Problems), strings.Join(e.Problems, "\n- "))
}

// ValidateKernelDeclaration 按 `run.StrategyManifest` 校验内核能否启动。
//
// 校验项（与设计 §1 I-V29.P2/P3 的判据一致）：
//   - 声明自身自洽（委托契约侧 `Validate`）；
//   - `required_features` 每条在特征目录中登记，且 dtype / unit 与声明一致；
//     `required=false` 的特征允许缺失（策略必须自己处理缺失分支）；
//   - `params`：必填项必须给值、未声明的键必须拒绝、数值必须落在 [Min,Max]；
//   - `data_dependencies` 每条数据集必须登记。
//
// 返回 nil 表示可以启动；否则返回 `*KernelDeclarationError`（`errors.As` 可取）。
func ValidateKernelDeclaration(m run.StrategyManifest, env KernelEnvironment, params map[string]any) error {
	if err := m.Validate(); err != nil {
		return &KernelDeclarationError{StrategyID: m.StrategyID, Problems: []string{err.Error()}}
	}

	var problems []string

	for _, f := range m.RequiredFeatures {
		meta, ok := env.Features[f.Name]
		if !ok {
			if f.Required {
				problems = append(problems, fmt.Sprintf(
					"缺少特征 %q（required=true）：特征目录里没有这条登记 —— owner=特征目录，先登记再启动", f.Name))
			}
			continue
		}
		if meta.DType != f.DType {
			problems = append(problems, fmt.Sprintf(
				"特征 %q 的 dtype 不一致：声明 %q，目录 %q", f.Name, f.DType, meta.DType))
		}
		if meta.Unit != f.Unit {
			problems = append(problems, fmt.Sprintf(
				"特征 %q 的 unit 不一致：声明 %q，目录 %q（单位错是最难发现的错）", f.Name, f.Unit, meta.Unit))
		}
	}

	declared := make(map[string]run.ParamSchema, len(m.Params))
	for _, p := range m.Params {
		declared[p.Name] = p
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, ok := declared[k]; !ok {
			problems = append(problems, fmt.Sprintf(
				"参数 %q 未在 manifest 中声明 —— 未声明的参数拒绝注入（known: %s）", k, strings.Join(sortedParamNames(declared), ", ")))
			continue
		}
		if err := checkParamValue(declared[k], params[k]); err != nil {
			problems = append(problems, err.Error())
		}
	}
	for _, p := range m.Params {
		if !p.Required {
			continue
		}
		if _, ok := params[p.Name]; !ok {
			problems = append(problems, fmt.Sprintf(
				"缺少必填参数 %q（manifest 声明 required=true，默认值不能替代显式给值）", p.Name))
		}
	}

	for _, d := range m.DataDependencies {
		if !env.Datasets[d.Dataset] {
			problems = append(problems, fmt.Sprintf(
				"数据依赖 %q 未登记（频率 %q）—— owner=数据目录，先登记数据集再启动", d.Dataset, d.Frequency))
		}
	}

	if len(problems) > 0 {
		return &KernelDeclarationError{StrategyID: m.StrategyID, Problems: problems}
	}
	return nil
}

// sortedParamNames 返回声明的参数名（升序，便于错误信息稳定可读）。
func sortedParamNames(declared map[string]run.ParamSchema) []string {
	out := make([]string, 0, len(declared))
	for k := range declared {
		out = append(out, k)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return []string{"(none)"}
	}
	return out
}

// checkParamValue 按声明校验单个参数值（类型 + 数值范围）。
func checkParamValue(p run.ParamSchema, v any) error {
	switch p.Type {
	case run.ParamTypeNumber:
		f, ok := numericValue(v)
		if !ok {
			return fmt.Errorf("参数 %q 必须是数值，得到 %T(%v)", p.Name, v, v)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("参数 %q 必须有限，得到 %v", p.Name, f)
		}
		if p.Min != nil && f < *p.Min {
			return fmt.Errorf("参数 %q = %v 低于声明的下界 %v", p.Name, f, *p.Min)
		}
		if p.Max != nil && f > *p.Max {
			return fmt.Errorf("参数 %q = %v 高于声明的上界 %v", p.Name, f, *p.Max)
		}
	case run.ParamTypeString:
		if _, ok := v.(string); !ok {
			return fmt.Errorf("参数 %q 必须是 string，得到 %T(%v)", p.Name, v, v)
		}
	case run.ParamTypeBool:
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("参数 %q 必须是 bool，得到 %T(%v)", p.Name, v, v)
		}
	default:
		return fmt.Errorf("参数 %q 的类型未声明或非法：%q", p.Name, p.Type)
	}
	return nil
}

// numericValue 把 Go 数值宽度折成 float64。
func numericValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	default:
		return 0, false
	}
}

// IsKernelDeclarationError 报告错误是否为声明校验失败（供启动路径分支）。
func IsKernelDeclarationError(err error) bool {
	var declErr *KernelDeclarationError
	return errors.As(err, &declErr)
}
