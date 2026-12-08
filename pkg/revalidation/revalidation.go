package revalidation

// revalidation.go —— 再验证触发的**八类可观测源**（V3 M3c T13 core 腿）。
//
// 设计依据：`tellurion-docs:docs/design/v3-0-m3-implementation-design.md` §4.3
// （`Trigger.kind` 八类闭集 / `state` 三值 / `source_ref` / `observed_at` / `reason`）、
// §6（三态 fail-closed：`unavailable` 不得降成 `not_fired`）、§8.4、裁决 D-5
// （触发只产事件，不自动改状态）。
//
// ─── 本文件回答什么、不回答什么 ───────────────────────────────────────
//
// 回答：把**调用方给的 baseline**（上一轮登记的定义口径）与本仓**这一次真的观测到的
// 当前值**做机械比较，逐类给出 `fired / not_fired / unavailable` + 可复核 `source_ref`。
// 比较规则只有三种：字符串不等、版本不等、活动间隔超过 `dormant_after_days`。
//
// 不回答：不定义阈值（阈值 / baseline 归 orchestration 评估器配置）、不评估是否
// 该降权 / 暂停 / 退役（D-5）、不写任何状态（本包没有 I/O，连时钟都不读 ——
// `observed_at` 由调用方注入，同一输入两次调用逐字相等）。
//
// ─── 三条不可越过的纪律 ───────────────────────────────────────────────
//
//  1. **读不到不折成「没触发」**：观测源读不到（`Observation.Reason` 非空）或
//     baseline 缺该类字段 ⇒ `unavailable` + 具体 reason。`not_fired` 只有一个来源：
//     真的比过且相同。
//  2. **没有源就不编**：本仓不持有的源（定义身份归 strategy、执行语义锁档经 sink
//     交 orchestration 等）由调用方以 `Reason` 显式登记为 `unavailable`，本包不
//     替它发明一个「看起来对」的值。
//  3. **顺序与条数冻结**：`sources` 恰好 8 条，顺序与 `Kinds` 一致（跨仓冻结契约，
//     orchestration 侧评估器按 kind 取值）。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/canonical"
)

// Kind 是再验证触发的八类闭集（设计 §4.3，顺序即响应顺序）。
type Kind string

const (
	KindSnapshotChanged           Kind = "snapshot_changed"
	KindLabelChanged              Kind = "label_changed"
	KindDefinitionChanged         Kind = "definition_changed"
	KindExecutionSemanticsChanged Kind = "execution_semantics_changed"
	KindDriftDetected             Kind = "drift_detected"
	KindCostCapacityInvalid       Kind = "cost_capacity_invalid"
	KindDependencyUpgraded        Kind = "dependency_upgraded"
	KindDormantRestart            Kind = "dormant_restart"
)

// Kinds 是八类的**冻结顺序**（响应 `sources` 必须逐位对应）。
var Kinds = []Kind{
	KindSnapshotChanged,
	KindLabelChanged,
	KindDefinitionChanged,
	KindExecutionSemanticsChanged,
	KindDriftDetected,
	KindCostCapacityInvalid,
	KindDependencyUpgraded,
	KindDormantRestart,
}

// State 是单类源的三值结论（设计 §4.3 / §6）。
type State string

const (
	// StateFired 表示当前观测值相对 baseline **确实变了**。
	StateFired State = "fired"
	// StateNotFired 表示比过且相同（只有真的比过才允许出现）。
	StateNotFired State = "not_fired"
	// StateUnavailable 表示源读不到 / baseline 缺字段 ⇒ 不可判（绝不是「没触发」）。
	StateUnavailable State = "unavailable"
)

// Source 是响应里的一类源。
type Source struct {
	Kind Kind `json:"kind"`
	// State 三值闭集；`unavailable` 必须带 Reason。
	State State `json:"state"`
	// SourceRef 是可寻址坐标（`scheme://...`）；观测到值时必填，且同一输入逐字相等。
	// 读不到时为空串（没有可指的观测）。
	SourceRef string `json:"source_ref"`
	// Reason 是读不到 / 缺 baseline 的原因；非空 ⇒ State 必须是 unavailable。
	Reason string `json:"reason"`
}

// Baseline 是调用方登记的上轮口径（全部可缺省：缺哪类即该类 `unavailable`）。
type Baseline struct {
	DatasetSnapshotHash    string `json:"dataset_snapshot_hash"`
	LabelVersion           string `json:"label_version"`
	ExecutionSemanticsHash string `json:"execution_semantics_hash"`
	CostModelRef           string `json:"cost_model_ref"`
	EngineVersion          string `json:"engine_version"`
	ContractsVersion       string `json:"contracts_version"`
	LastActivityAt         string `json:"last_activity_at"`
	// DormantAfterDays 是休眠判定天数；0（缺省）= 不判休眠 ⇒ 该类 unavailable。
	DormantAfterDays int `json:"dormant_after_days"`
}

// Request 是端点请求体（wire 形状，跨仓冻结）。
type Request struct {
	DefinitionHash string   `json:"definition_hash"`
	ObservedAt     string   `json:"observed_at,omitempty"`
	Baseline       Baseline `json:"baseline"`
}

// Response 是端点响应体（wire 形状，跨仓冻结）。
type Response struct {
	DefinitionHash string   `json:"definition_hash"`
	ObservedAt     string   `json:"observed_at"`
	Sources        []Source `json:"sources"`
}

// Observation 是一类源在本仓的一次观测：Value + Ref = 观测到，Reason = 读不到。
//
// 三态由字段本身表达：`Reason` 非空 ⇒ 读不到（此时 Value / Ref 必须为空）；
// `Reason` 为空 ⇒ 读到了（Value / Ref 必填）。`NewObservation` 是唯一的构造入口。
type Observation struct {
	Value  string
	Ref    string
	Reason string
}

// NewObservation 构造一个「观测到了」的观测（value / ref 必填）。
func NewObservation(value, ref string) Observation {
	return Observation{Value: value, Ref: ref}
}

// Unavailable 构造一个「读不到」的观测（reason 必填）。
func Unavailable(reason string) Observation {
	return Observation{Reason: reason}
}

// Missing 报告该观测是否读不到。
func (o Observation) Missing() bool { return strings.TrimSpace(o.Reason) != "" }

// DependencyObservation 是依赖升级源的两个分量（引擎版本 + 契约版本）与观测坐标。
type DependencyObservation struct {
	EngineVersion    string
	ContractsVersion string
	Ref              string
	Reason           string
}

// ActivityObservation 是本仓 paper 活动的可复核水位。
type ActivityObservation struct {
	// PaperID 是活动水位所属的 paper（可空：无行时为空且必带 Reason）。
	PaperID string
	// At 是最近一次推进时刻（UTC）。
	At     time.Time
	Ref    string
	Reason string
}

// Observations 是一次调用里本仓对七类源的实际观测（definition_changed 归 strategy，
// 本仓固定 unavailable，因此不在其中）。
type Observations struct {
	DatasetSnapshot    Observation
	LabelVersion       Observation
	ExecutionSemantics Observation
	CostCapacity       Observation
	Drift              Observation
	Dependencies       DependencyObservation
	LastActivity       ActivityObservation
}

// timeLayout 是 wire 的时间口径：UTC、秒级、`Z` 结尾（设计 §5）。
const timeLayout = "2006-01-02T15:04:05Z"

// ErrInvalidRequest 是请求形状不成立（400）的哨兵。
var ErrInvalidRequest = errors.New("revalidation: 请求形状不成立")

// ParseRequest 严格解码 body：未知字段 / 尾部多余字节 / definition_hash 非法 /
// 时间格式不符 ⇒ error（不默认放行）。
func ParseRequest(body []byte) (Request, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var req Request
	if err := decoder.Decode(&req); err != nil {
		return Request{}, fmt.Errorf("%w: body 无法解析（未知字段一律拒绝）：%v", ErrInvalidRequest, err)
	}
	// 尾部检查：`{"…"}{"…"}` 这类「多段 JSON」必须拒绝（Accept 一个对象，不是流）。
	if err := ensureEOF(decoder); err != nil {
		return Request{}, err
	}
	if err := req.Validate(); err != nil {
		return Request{}, err
	}
	return req, nil
}

// ensureEOF 报告解码器后面还有没有非空白内容。
func ensureEOF(decoder *json.Decoder) error {
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("%w: 尾部多余内容无法解析：%v", ErrInvalidRequest, err)
	}
	return fmt.Errorf("%w: body 只能有一个 JSON 对象（尾部还有第二段）", ErrInvalidRequest)
}

// Validate 校验请求形状（definition_hash 64 位小写 hex、时间口径、天数非负）。
func (r Request) Validate() error {
	if !IsLowerHex(r.DefinitionHash, 64) {
		return fmt.Errorf("%w: definition_hash=%q 必须是 64 位小写 hex", ErrInvalidRequest, r.DefinitionHash)
	}
	if strings.TrimSpace(r.ObservedAt) != "" {
		if _, err := ParseWireTime(r.ObservedAt); err != nil {
			return fmt.Errorf("%w: observed_at：%v", ErrInvalidRequest, err)
		}
	}
	if strings.TrimSpace(r.Baseline.LastActivityAt) != "" {
		if _, err := ParseWireTime(r.Baseline.LastActivityAt); err != nil {
			return fmt.Errorf("%w: baseline.last_activity_at：%v", ErrInvalidRequest, err)
		}
	}
	if r.Baseline.DormantAfterDays < 0 {
		return fmt.Errorf("%w: baseline.dormant_after_days=%d 不能为负（0 = 不判休眠）",
			ErrInvalidRequest, r.Baseline.DormantAfterDays)
	}
	return nil
}

// ParseWireTime 解析 wire 时间：必须是 UTC、秒级、`Z` 结尾（`2026-12-08T09:00:00Z`）。
func ParseWireTime(raw string) (time.Time, error) {
	parsed, err := time.Parse(timeLayout, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q 不是 RFC3339 UTC 秒级时间（形如 2026-12-08T09:00:00Z）", raw)
	}
	return parsed, nil
}

// FormatWireTime 把时刻渲染成 wire 口径（UTC、秒级、`Z`）。
func FormatWireTime(at time.Time) string { return at.UTC().Format(timeLayout) }

// ObservedAtOrDefault 返回本次实际使用的 `observed_at`：调用方给了就用它（可复算），
// 否则用注入的 now（服务端时钟只在这一处被使用）。
func (r Request) ObservedAtOrDefault(now time.Time) (time.Time, error) {
	if strings.TrimSpace(r.ObservedAt) == "" {
		return now.UTC().Truncate(time.Second), nil
	}
	return ParseWireTime(r.ObservedAt)
}

// Build 把请求与观测收敛成响应（纯函数：不读时钟、不读外部状态、不做 I/O）。
func Build(in Request, observedAt time.Time, obs Observations) Response {
	sources := make([]Source, 0, len(Kinds))
	for _, kind := range Kinds {
		sources = append(sources, buildSource(kind, in.Baseline, observedAt, obs))
	}
	return Response{
		DefinitionHash: in.DefinitionHash,
		ObservedAt:     FormatWireTime(observedAt),
		Sources:        sources,
	}
}

// buildSource 按 kind 分派（八类各一段，比较规则全部可见）。
func buildSource(kind Kind, baseline Baseline, observedAt time.Time, obs Observations) Source {
	switch kind {
	case KindSnapshotChanged:
		return compare(kind, baseline.DatasetSnapshotHash, "baseline.dataset_snapshot_hash", obs.DatasetSnapshot)
	case KindLabelChanged:
		return compare(kind, baseline.LabelVersion, "baseline.label_version", obs.LabelVersion)
	case KindDefinitionChanged:
		// 定义身份归 tellurion-strategy：core 不持有定义资产 registry，没有可观测值。
		return Source{Kind: kind, State: StateUnavailable,
			Reason: "定义身份归 tellurion-strategy（core 不持有定义资产 registry）；本类由 orchestration 侧评估器用自己的定义源覆盖"}
	case KindExecutionSemanticsChanged:
		return compare(kind, baseline.ExecutionSemanticsHash, "baseline.execution_semantics_hash", obs.ExecutionSemantics)
	case KindDriftDetected:
		// 漂移判据需要「按定义的指标序列 + 阈值」，两者都不在本仓；v1 wire 也没有
		// drift 的 baseline 字段 ⇒ 没有可比对象，任何 fired / not_fired 都是编的。
		reason := obs.Drift.Reason
		if strings.TrimSpace(reason) == "" {
			reason = "漂移判据需要按定义的指标序列与阈值（均不在本仓；v1 baseline 也没有 drift 字段）" +
				"⇒ 不能判 fired / not_fired"
		}
		return Source{Kind: kind, State: StateUnavailable, Reason: reason}
	case KindCostCapacityInvalid:
		return compare(kind, baseline.CostModelRef, "baseline.cost_model_ref", obs.CostCapacity)
	case KindDependencyUpgraded:
		return buildDependencySource(baseline, obs.Dependencies)
	case KindDormantRestart:
		return buildDormantSource(baseline, observedAt, obs.LastActivity)
	}
	// 闭集外不可能到达（Kinds 就是闭集本身）；返回 unavailable 而不是 panic。
	return Source{Kind: kind, State: StateUnavailable, Reason: "未知触发类型（不在八类闭集内）"}
}

// compare 是「当前观测值 vs baseline 值」的机械比较。
//
// `baselineLabel` 只用于 reason 文本（点出缺的是哪个 baseline 字段）。
func compare(kind Kind, baselineValue, baselineLabel string, obs Observation) Source {
	if obs.Missing() {
		return Source{Kind: kind, State: StateUnavailable, Reason: obs.Reason}
	}
	if strings.TrimSpace(baselineValue) == "" {
		return Source{
			Kind:   kind,
			State:  StateUnavailable,
			Reason: baselineLabel + " 缺省（没有可比的 baseline，不把缺省读成「未触发」）",
		}
	}
	if strings.TrimSpace(obs.Value) == "" || strings.TrimSpace(obs.Ref) == "" {
		return Source{
			Kind:   kind,
			State:  StateUnavailable,
			Reason: "观测值为空（没有值得比较的当前值，不拿空串冒充身份）",
		}
	}
	state := StateNotFired
	if obs.Value != baselineValue {
		state = StateFired
	}
	return Source{Kind: kind, State: state, SourceRef: obs.Ref}
}

// buildDependencySource 比较引擎版本与契约版本（两个分量都必须有 baseline 才能判）。
func buildDependencySource(baseline Baseline, obs DependencyObservation) Source {
	kind := KindDependencyUpgraded
	var missing []string
	if strings.TrimSpace(baseline.EngineVersion) == "" {
		missing = append(missing, "baseline.engine_version")
	}
	if strings.TrimSpace(baseline.ContractsVersion) == "" {
		missing = append(missing, "baseline.contracts_version")
	}
	if len(missing) > 0 {
		return Source{Kind: kind, State: StateUnavailable,
			Reason: strings.Join(missing, " / ") + " 缺省（依赖升级有两个分量，缺一个就下不了结论）"}
	}
	if strings.TrimSpace(obs.Reason) != "" {
		return Source{Kind: kind, State: StateUnavailable, Reason: obs.Reason}
	}
	if strings.TrimSpace(obs.EngineVersion) == "" || strings.TrimSpace(obs.ContractsVersion) == "" ||
		strings.TrimSpace(obs.Ref) == "" {
		return Source{Kind: kind, State: StateUnavailable,
			Reason: "依赖版本观测不完整（引擎版本与契约版本必须都有值，且带可寻址坐标）"}
	}
	state := StateNotFired
	if obs.EngineVersion != baseline.EngineVersion || obs.ContractsVersion != baseline.ContractsVersion {
		state = StateFired
	}
	return Source{Kind: kind, State: state, SourceRef: obs.Ref}
}

// buildDormantSource 用「活动间隔 > dormant_after_days」判休眠后重启。
func buildDormantSource(baseline Baseline, observedAt time.Time, activity ActivityObservation) Source {
	kind := KindDormantRestart
	if strings.TrimSpace(baseline.LastActivityAt) == "" {
		return Source{Kind: kind, State: StateUnavailable,
			Reason: "baseline.last_activity_at 缺省（没有活动起点就判不了休眠）"}
	}
	if baseline.DormantAfterDays <= 0 {
		return Source{Kind: kind, State: StateUnavailable,
			Reason: "baseline.dormant_after_days 未声明（0 = 不判休眠；未声明不是「没休眠」）"}
	}
	if strings.TrimSpace(activity.Reason) != "" {
		return Source{Kind: kind, State: StateUnavailable, Reason: activity.Reason}
	}
	lastActivity, err := ParseWireTime(baseline.LastActivityAt)
	if err != nil {
		return Source{Kind: kind, State: StateUnavailable, Reason: "baseline.last_activity_at 无法解析：" + err.Error()}
	}
	threshold := time.Duration(baseline.DormantAfterDays) * 24 * time.Hour
	state := StateNotFired
	if observedAt.Sub(lastActivity) > threshold {
		state = StateFired
	}
	return Source{Kind: kind, State: state, SourceRef: activity.Ref}
}

// LabelCatalogHash 把按定义名升序的「名称 + 版本指纹」目录折成 64 位小写 hex。
//
// 入参是 `(name, version_hash)` 对；调用方（cmd/paperday）用
// `pkg/domain.BuiltinFactorDefinitions` 的 `VersionHash()` 填。排序在这里做：
// 上游列表顺序变化不得改变目录指纹。
func LabelCatalogHash(entries [][2]string) (string, error) {
	sorted := make([][2]string, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i][0] != sorted[j][0] {
			return sorted[i][0] < sorted[j][0]
		}
		return sorted[i][1] < sorted[j][1]
	})
	objects := make([]string, 0, len(sorted))
	for _, entry := range sorted {
		name, err := canonical.String(entry[0])
		if err != nil {
			return "", err
		}
		version, err := canonical.String(entry[1])
		if err != nil {
			return "", err
		}
		objects = append(objects, canonical.Object([]canonical.Field{
			{Key: "name", Value: name},
			{Key: "version_hash", Value: version},
		}))
	}
	return canonical.Hash("tellurion.revalidation.label_catalog/v1",
		[]byte(canonical.ObjectArray(objects))), nil
}

// IsLowerHex 报告 s 是否是定长小写 hex 串。
func IsLowerHex(s string, length int) bool {
	if len(s) != length {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
