// Package model 是 V3 M4 T4 的**纯 Go 推理宿主骨架**（族类无关主干）。
//
// 它只回答一个问题：**这一次推理到底由谁给出结论**。三种结局互斥且必须可指认：
//
//  1. 模型给出结论（`PathModel`）；
//  2. 模型不可用 / 推理失败 / 超差 ⇒ 回**确定性基线**（`PathFallback` + `Action=baseline`）；
//  3. 回退策略要求拒绝 ⇒ **不产出**，调用方拿到 error（`Action=reject`）。
//
// 设计真相：`tellurion-docs:docs/design/v3-0-m4-implementation-design.md` §1.2 / §5 / §8.3 /
// §10 T4 行 + 裁决 D-5。逐条落成判据：
//
//   - **不做 `plugin.Open`**（§1.2 红线）：推理只走纯 Go / 可静态校验路径。制品形状里的
//     `format` 含 `plugin` 由 `tellurion-contracts/model.Validate` 直接拒（见
//     `TestNewHostRejectsPluginArtifactFormat`）；本包自身也不得出现插件加载
//     （结构护栏 `internal/repoguard/model_no_plugin_test.go`）。
//   - **失败回基线，不静默降级**（D-5）：宿主**不持有上一次输出**，任何失败路径都不会
//     拿「上次的分数」或 0 / 默认值顶替 —— 结构上做不到，所以也不可能悄悄发生。
//   - **确定性**（§10 T4 验收）：同一 `Input` 两次推理必须逐字节相等。`Output` 与
//     `Decision` 都有 canonical 字节与内容派生指纹，用例直接比字节（见
//     `TestBaselineIsDeterministic` / `TestDecisionDigestIsStable`）。
//   - **不实现任何具体模型族**（§10 Tier 2 才展开）：本包只定义 `Predictor` 端口与
//     回退语义；GBDT / DL / 生成式特征 / 路由 / 蒸馏的推理实现由闸门选族后另单落地。
//     模型族未接 ⇒ `Predictor == nil` ⇒ 如实记 `CauseModelUnavailable` 并回基线。
//
// 边界：本包零 I/O、零时钟、零随机、零存储、零 DDL。它读不到行情、写不了库、也不知道
// 「哪个族该上线」—— 那归 strategy（制品 / 生命周期）、orchestration（预注册对照 /
// 证据）、analytics（扣费后增量）。core 只拥有「基线永远可执行 + 回退必须留痕」这半边。
package model

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/canonical"
)

// 域标签（本包是 owner；与 contracts 的 `tellurion.model.*`（五个形状）分开命名，
// 免得把「推理宿主的运行期指纹」读成「契约形状身份」）。
const (
	// DomainOutput 是 `Output` 内容指纹的域标签。
	DomainOutput = "tellurion.core.model.inference.output/v1"
	// DomainDecision 是 `Decision` 内容指纹的域标签。
	DomainDecision = "tellurion.core.model.inference.decision/v1"
)

// timestampLayout 是推理输入的时点口径（UTC 秒级、`Z` 结尾，与 contracts 同源）。
const timestampLayout = time.RFC3339

// Input 是一次推理请求（族类无关）。
//
// 只有两件东西：**哪一天**（`AsOf`）与**看哪些标的、看到什么**（`Symbols` / `Features`）。
// 这里刻意不出现「上一期持仓」「上次的分数」这类历史态 —— 无状态是「不静默保持上次输出」
// 的结构保证（设计 D-5）。
type Input struct {
	// AsOf 是信息截止时刻（RFC3339、UTC、秒级、`Z` 结尾）。
	AsOf string `json:"as_of"`
	// Symbols 是本次可打分的标的（升序、去重、非空）。
	Symbols []string `json:"symbols"`
	// Features 是可选的逐标的特征（symbol → feature → 值）。键必须属于 `Symbols`：
	// 出现了不在票池里的标的，说明调用方与宿主对「这次看什么」理解不一致，直接拒。
	Features map[string]map[string]float64 `json:"features,omitempty"`
}

// Validate 校验推理输入的形状（时点 → 标的 → 特征）。
func (in Input) Validate() error {
	trimmed := strings.TrimSpace(in.AsOf)
	if trimmed == "" {
		return fmt.Errorf("%w: as_of 必填（没有信息截止时刻的推理无法复盘）", ErrInvalidInput)
	}
	parsed, err := time.Parse(timestampLayout, trimmed)
	if err != nil {
		return fmt.Errorf("%w: as_of=%q 不是 RFC3339 时刻：%v", ErrInvalidInput, in.AsOf, err)
	}
	if !strings.HasSuffix(trimmed, "Z") {
		return fmt.Errorf("%w: as_of=%q 必须以 Z 结尾（UTC 口径，不得写时区偏移）", ErrInvalidInput, in.AsOf)
	}
	if parsed.Nanosecond() != 0 {
		return fmt.Errorf("%w: as_of=%q 带小数秒（时点必须秒级）", ErrInvalidInput, in.AsOf)
	}
	if parsed.Format(timestampLayout) != trimmed {
		return fmt.Errorf("%w: as_of=%q 不是规范写法（秒级 UTC 应写成 %q）",
			ErrInvalidInput, in.AsOf, parsed.Format(timestampLayout))
	}

	if len(in.Symbols) == 0 {
		return fmt.Errorf("%w: symbols 为空（没有标的就没有可打分的东西，回退基线也无从落笔）", ErrInvalidInput)
	}
	for i, symbol := range in.Symbols {
		if strings.TrimSpace(symbol) == "" || symbol != strings.TrimSpace(symbol) {
			return fmt.Errorf("%w: symbols[%d]=%q 必须是非空、无首尾空白的标的代码", ErrInvalidInput, i, symbol)
		}
		if i > 0 && in.Symbols[i-1] >= symbol {
			return fmt.Errorf("%w: symbols 必须升序且不重复：第 %d 条 %q 不小于第 %d 条 %q",
				ErrInvalidInput, i-1, in.Symbols[i-1], i, symbol)
		}
	}

	inSymbols := make(map[string]struct{}, len(in.Symbols))
	for _, symbol := range in.Symbols {
		inSymbols[symbol] = struct{}{}
	}
	for symbol, features := range in.Features {
		if _, ok := inSymbols[symbol]; !ok {
			return fmt.Errorf("%w: features 的标的 %q 不在 symbols 里（两处对「这次看什么」理解不一致）",
				ErrInvalidInput, symbol)
		}
		for name, value := range features {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("%w: features[%q] 含空的特征名", ErrInvalidInput, symbol)
			}
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return fmt.Errorf("%w: features[%q][%q]=%v 不是有限数（缺值要显式缺，不能拿 NaN 顶）",
					ErrInvalidInput, symbol, name, value)
			}
		}
	}
	return nil
}

// Output 是一次推理的产物：**逐标的打分**（越大越优）。
//
// 为什么是分数而不是权重：把分数变成目标组合是组合构建的事（owner = `pkg/portfolio/policy`，
// V3 M1 T3）。宿主若自己出一份权重，core 里就会出现第二套组合构建口径。
type Output struct {
	// Scores 是 symbol → 分数（有限数、≤6 位小数；键集合必须是输入票池的子集）。
	Scores map[string]float64 `json:"scores"`
}

// Validate 校验打分形状：非空、键有序可枚举、值有限且可 canonical 编码。
func (o Output) Validate() error {
	if len(o.Scores) == 0 {
		return fmt.Errorf("%w: scores 为空（有票池却没有一条分数，等于没推理）", ErrInvalidOutput)
	}
	for symbol, score := range o.Scores {
		if strings.TrimSpace(symbol) == "" {
			return fmt.Errorf("%w: scores 含空标的", ErrInvalidOutput)
		}
		if math.IsNaN(score) || math.IsInf(score, 0) {
			return fmt.Errorf("%w: scores[%q]=%v 不是有限数", ErrInvalidOutput, symbol, score)
		}
		if _, err := canonical.Number(score); err != nil {
			return fmt.Errorf("%w: scores[%q] 无法 canonical 编码：%v", ErrInvalidOutput, symbol, err)
		}
	}
	return nil
}

// CanonicalBytes 返回打分的 canonical 字节（`scores` 按 symbol 升序，书写序不影响指纹）。
func (o Output) CanonicalBytes() ([]byte, error) {
	symbols := make([]string, 0, len(o.Scores))
	for symbol := range o.Scores {
		symbols = append(symbols, symbol)
	}
	sort.Strings(symbols)

	objects := make([]string, 0, len(symbols))
	for _, symbol := range symbols {
		encodedSymbol, err := canonical.String(symbol)
		if err != nil {
			return nil, fmt.Errorf("model: scores 的标的 %q 无法编码：%v", symbol, err)
		}
		encodedScore, err := canonical.Number(o.Scores[symbol])
		if err != nil {
			return nil, fmt.Errorf("model: scores[%q] 无法编码：%v", symbol, err)
		}
		objects = append(objects, canonical.Object([]canonical.Field{
			{Key: "score", Value: encodedScore},
			{Key: "symbol", Value: encodedSymbol},
		}))
	}
	body := canonical.Object([]canonical.Field{
		{Key: "scores", Value: canonical.ObjectArray(objects)},
	})
	return []byte(body), nil
}

// Digest 是打分的内容指纹（域标签 `tellurion.core.model.inference.output/v1`）。
func (o Output) Digest() (string, error) {
	body, err := o.CanonicalBytes()
	if err != nil {
		return "", err
	}
	return canonical.Hash(DomainOutput, body), nil
}

// Clone 深拷贝打分（宿主返回的结论不得被调用方改到内部状态）。
func (o Output) Clone() Output {
	if o.Scores == nil {
		return Output{}
	}
	scores := make(map[string]float64, len(o.Scores))
	for symbol, score := range o.Scores {
		scores[symbol] = score
	}
	return Output{Scores: scores}
}

// Path 是「这次结论由谁给出」的两值闭集。
type Path string

const (
	// PathModel 表示结论来自模型（`Predictor` 成功且通过超差判定）。
	PathModel Path = "model"
	// PathFallback 表示结论来自回退（基线 / 最近良好版本 / 拒绝）。
	PathFallback Path = "fallback"
)

// Valid 报告路径是否在闭集内（零值 `""` → false）。
func (p Path) Valid() bool {
	return p == PathModel || p == PathFallback
}

// Cause 是回退原因（三值闭集；`PathModel` 时为 `CauseNone`）。
type Cause string

const (
	// CauseNone 表示没有回退（路径 = 模型）。
	CauseNone Cause = ""
	// CauseModelUnavailable 表示模型不可用：族类未接（`Predictor == nil`）或推理报错。
	CauseModelUnavailable Cause = "model_unavailable"
	// CauseInferenceError 表示推理器报错 / 产物不合形状。
	CauseInferenceError Cause = "inference_error"
	// CauseDriftExceeded 表示超差判定拒绝（含「超差判定本身不可用」——判不了同样回基线）。
	CauseDriftExceeded Cause = "drift_exceeded"
)

// Valid 报告原因是否在闭集内。
func (c Cause) Valid() bool {
	switch c {
	case CauseNone, CauseModelUnavailable, CauseInferenceError, CauseDriftExceeded:
		return true
	default:
		return false
	}
}

// Decision 是一次推理的**完整结论**：走了哪条路、为什么、实际用了什么、分数是什么。
//
// 它是「留痕」的最小单位：`Digest()` 对 path / cause / action / artifact_hash / output /
// reason 逐项取指纹，所以「跑了模型」与「跑了基线」不可能撞成同一个字节。
type Decision struct {
	// Path 是结论来源（模型 / 回退）。
	Path Path
	// Cause 是回退原因（模型路径为空）。
	Cause Cause
	// Action 是回退动作的**实际取值**（`baseline` / `reject` / `last_known_good:<64hex>`）；
	// 模型路径为空。
	Action string
	// ArtifactHash 是本次上线的制品身份（`ServingConfig.ArtifactHash`）。
	ArtifactHash string
	// Output 是实际生效的打分（拒绝时为空）。
	Output Output
	// Reason 是人读理由（回退必须写明为什么）。
	Reason string
}

// Fallback 报告这次结论是不是回退。
func (d Decision) Fallback() bool { return d.Path == PathFallback }

// Produced 报告这次结论是否**带可用分数**（拒绝 = 不产出）。
func (d Decision) Produced() bool { return len(d.Output.Scores) > 0 }

// CanonicalBytes 返回结论的 canonical 字节（字段序 = 结构体声明序）。
func (d Decision) CanonicalBytes() ([]byte, error) {
	output, err := d.Output.CanonicalBytes()
	if err != nil {
		return nil, err
	}
	fields := make([]canonical.Field, 0, 6)
	for _, part := range []struct{ key, value string }{
		{"artifact_hash", d.ArtifactHash},
		{"action", d.Action},
		{"cause", string(d.Cause)},
		{"path", string(d.Path)},
	} {
		encoded, err := canonical.String(part.value)
		if err != nil {
			return nil, fmt.Errorf("model: %s 无法编码：%v", part.key, err)
		}
		fields = append(fields, canonical.Field{Key: part.key, Value: encoded})
	}
	fields = append(fields, canonical.Field{Key: "output", Value: string(output)})
	reason, err := canonical.String(d.Reason)
	if err != nil {
		return nil, fmt.Errorf("model: reason 无法编码：%v", err)
	}
	fields = append(fields, canonical.Field{Key: "reason", Value: reason})
	return []byte(canonical.Object(fields)), nil
}

// Digest 是结论的内容指纹（域标签 `tellurion.core.model.inference.decision/v1`）。
func (d Decision) Digest() (string, error) {
	body, err := d.CanonicalBytes()
	if err != nil {
		return "", err
	}
	return canonical.Hash(DomainDecision, body), nil
}

// Clone 深拷贝结论（分数表必须复制）。
func (d Decision) Clone() Decision {
	d.Output = d.Output.Clone()
	return d
}
