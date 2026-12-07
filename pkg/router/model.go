package router

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

// V-42 `I-V42.P1` 的生产端载体：模型工件。
//
// 这一层只回答一件事：**「这套权重是哪个模型算出来的、能不能被复算」**。
// 设计（§V-42 P1）要求载体写明推理运行时、权重来源与版本、硬件与延迟预算；
// 缺任何一项，工件就不合法 —— 没有版本的模型和没有版本号的参数包一样不可审计。
//
// 工件刻意是**数据**而不是代码：本进程不下载、不加载任意二进制，只按固定表
// 查状态概率。`Carrier` 目前只接受 `table`；换载体必须先有新的推理实现与本包
// 的验收用例，不能靠往 JSON 里多写一个字段就声称支持。
//
// # 状态键
//
// `States` 的键是一个**由调用方传入的规范化状态串**（生产里由 `RiskManager.DetectRegime`
// 得到 trend/volatility 后拼成 `trend|volatility`）。本包不推断状态、也不做默认回落：
// 工件没覆盖的状态一律 `ErrUnknownState` —— 「没配」不是「用默认模型」。
//
// # 冻结验证证据
//
// 每个状态可以携带一份冻结的 `OOSReport`（`I-V42.P6` 的三条判据）以及校准报告
// （`I-V42.P2`）与参数包身份。它们**不是**本包算出来的，而是模型晋升时由离线
// 评估管线写入工件的；本包只核对「报告里的权重摘要 == 当前模型后处理后的权重摘要」，
// 从而拒绝「验证后被改过的模型」。工件本身的可信度由部署方负责，本包不假装能
// 独立复算离线数据集。
var (
	// ErrModelNotConfigured 表示没有装配任何模型工件。
	ErrModelNotConfigured = errors.New("router: 模型工件未装配")
	// ErrInvalidModel 表示模型工件不合法。
	ErrInvalidModel = errors.New("router: 模型工件不合法")
	// ErrUnknownState 表示工件没有覆盖请求的状态。
	ErrUnknownState = errors.New("router: 模型未覆盖该状态")
	// ErrUnsupportedCarrier 表示工件声明的推理载体本进程不支持。
	ErrUnsupportedCarrier = errors.New("router: 不支持的模型载体")
)

// ModelSpec 是模型工件的身份与运行约束（P1 的必填面）。
type ModelSpec struct {
	Name            string  `json:"name"`
	Carrier         string  `json:"carrier"`           // 目前只接受 "table"
	Runtime         string  `json:"runtime"`           // 推理运行时（如 "go"）
	Version         string  `json:"version"`           // 模型版本（必填）
	WeightsSource   string  `json:"weights_source"`    // 权重来源（训练任务 / 数据集 id）
	WeightsDigest   string  `json:"weights_digest"`    // 权重来源的摘要（审计用）
	Hardware        string  `json:"hardware"`          // 目标硬件（如 "cpu"）
	LatencyBudgetMS float64 `json:"latency_budget_ms"` // 单次推理延迟预算（毫秒）
}

// CalibrationReport 是 `I-V42.P2` 的校准结论（模型工件携带）。
type CalibrationReport struct {
	Method  string  `json:"method"`
	Samples int     `json:"samples"`
	ECE     float64 `json:"ece"`
	Brier   float64 `json:"brier"`
	Passed  bool    `json:"passed"`
	Source  string  `json:"source"`
}

// PackIdentity 是参数包身份（`I-V42.P6` 的第四条件）。
//
// 本包不内置参数包目录：`Pipeline` 通过 `PackResolver` 向装配层核验它是否真实存在。
// resolver 为 nil 时该条件保持 false（not evaluated），绝不当成通过。
type PackIdentity struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Source  string `json:"source"`
}

// ModelValidation 是工件携带的冻结证据。
type ModelValidation struct {
	// OOS 是冻结的样本外报告（`Gate` 的三条判据读它）。
	OOS *OOSReport `json:"oos,omitempty"`
	// Calibration 是校准结论；缺席 ≠ 通过。
	Calibration *CalibrationReport `json:"calibration,omitempty"`
	// ParameterPack 是这套权重所依赖的参数包身份；缺席 ≠ 不依赖参数包。
	ParameterPack *PackIdentity `json:"parameter_pack,omitempty"`
}

// StateModel 是一个状态上的离散概率与冻结证据。
type StateModel struct {
	// Probabilities 必须恰好覆盖 `ModelArtifact.Options`，且合计为 1（浮点容差 1e-9）。
	Probabilities map[string]float64 `json:"probabilities"`
	Validation    ModelValidation    `json:"validation"`
}

// ModelArtifact 是 P1 的完整工件。
type ModelArtifact struct {
	Spec        ModelSpec             `json:"spec"`
	Options     []string              `json:"options"`
	States      map[string]StateModel `json:"states"`
	Shrinkage   float64               `json:"shrinkage"`
	MinGain     float64               `json:"min_gain"`
	GateMinGain float64               `json:"gate_min_gain"`
	PostProcess PostProcessConfig     `json:"post_process"`
}

// LoadModelArtifact 读取并校验一个模型工件文件。
//
// 空路径 = 未装配（`ErrModelNotConfigured`），不是「用默认模型」。
func LoadModelArtifact(path string) (ModelArtifact, error) {
	if strings.TrimSpace(path) == "" {
		return ModelArtifact{}, ErrModelNotConfigured
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ModelArtifact{}, fmt.Errorf("%w: 读取 %s 失败: %v", ErrInvalidModel, path, err)
	}
	artifact, err := ParseModelArtifact(data)
	if err != nil {
		return ModelArtifact{}, fmt.Errorf("%s: %w", path, err)
	}
	return artifact, nil
}

// ParseModelArtifact 解析并校验模型工件 JSON。
//
// 严格解码（未知字段报错）：工件是部署期输入，拼错一个键必须当场失败，
// 而不是让某条约束悄悄不生效。
func ParseModelArtifact(data []byte) (ModelArtifact, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var artifact ModelArtifact
	if err := dec.Decode(&artifact); err != nil {
		return ModelArtifact{}, fmt.Errorf("%w: 解析 JSON 失败: %v", ErrInvalidModel, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return ModelArtifact{}, fmt.Errorf("%w: JSON 末尾还有多余内容", ErrInvalidModel)
	}
	if err := artifact.Validate(); err != nil {
		return ModelArtifact{}, err
	}
	return artifact, nil
}

// Validate 校验工件的 P1 必填面与内部一致性。
func (a ModelArtifact) Validate() error {
	if err := a.Spec.validate(); err != nil {
		return err
	}
	if len(a.Options) == 0 {
		return fmt.Errorf("%w: options 为空 —— 没有任何可融合的选项", ErrInvalidModel)
	}
	options := make(map[string]struct{}, len(a.Options))
	for _, opt := range a.Options {
		if strings.TrimSpace(opt) == "" {
			return fmt.Errorf("%w: options 含空 id", ErrInvalidModel)
		}
		if _, dup := options[opt]; dup {
			return fmt.Errorf("%w: options 重复 id %q", ErrInvalidModel, opt)
		}
		options[opt] = struct{}{}
	}
	// 本单只接「模型先验」这一种生产者：似然来自训练段，不写在工件里。
	// λ>0 而似然全零会让 BlendWeights 拒绝；与其运行期报错，不如装配期点名。
	if a.Shrinkage != 0 {
		return fmt.Errorf("%w: shrinkage 必须为 0（模型先验生产者不携带训练段似然，λ=%v）",
			ErrInvalidModel, a.Shrinkage)
	}
	if err := validateNonNegativeFinite("min_gain", a.MinGain); err != nil {
		return err
	}
	if err := validateNonNegativeFinite("gate_min_gain", a.GateMinGain); err != nil {
		return err
	}
	if len(a.States) == 0 {
		return fmt.Errorf("%w: states 为空 —— 模型不覆盖任何状态", ErrInvalidModel)
	}
	// 状态键按字典序遍历，保证校验错误信息可复现。
	for _, state := range sortedKeys(a.States) {
		if strings.TrimSpace(state) == "" {
			return fmt.Errorf("%w: states 含空状态键", ErrInvalidModel)
		}
		if err := a.States[state].validate(state, a.Options, options, a.MinGain); err != nil {
			return err
		}
	}
	return nil
}

func (s ModelSpec) validate() error {
	required := []struct {
		name  string
		value string
	}{
		{"spec.name", s.Name},
		{"spec.carrier", s.Carrier},
		{"spec.runtime", s.Runtime},
		{"spec.version", s.Version},
		{"spec.weights_source", s.WeightsSource},
		{"spec.weights_digest", s.WeightsDigest},
		{"spec.hardware", s.Hardware},
	}
	for _, item := range required {
		if strings.TrimSpace(item.value) == "" {
			return fmt.Errorf("%w: %s 必填（没有版本/来源的模型不可审计）", ErrInvalidModel, item.name)
		}
	}
	if s.Carrier != "table" {
		return fmt.Errorf("%w: %q（当前只实现 table 载体）", ErrUnsupportedCarrier, s.Carrier)
	}
	if math.IsNaN(s.LatencyBudgetMS) || math.IsInf(s.LatencyBudgetMS, 0) || s.LatencyBudgetMS <= 0 {
		return fmt.Errorf("%w: spec.latency_budget_ms 必须为正有限数（%v）", ErrInvalidModel, s.LatencyBudgetMS)
	}
	return nil
}

func (m StateModel) validate(state string, optionOrder []string, options map[string]struct{}, minGain float64) error {
	if len(m.Probabilities) != len(optionOrder) {
		return fmt.Errorf("%w: state %q 的概率项 %d 个，options %d 个（必须逐项覆盖，不得漏/多）",
			ErrInvalidModel, state, len(m.Probabilities), len(optionOrder))
	}
	var sum float64
	for _, opt := range optionOrder {
		p, ok := m.Probabilities[opt]
		if !ok {
			return fmt.Errorf("%w: state %q 缺少选项 %q 的概率", ErrInvalidModel, state, opt)
		}
		if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1 {
			return fmt.Errorf("%w: state %q 选项 %q 的概率 %v 不合法（必须在 [0,1] 内）",
				ErrInvalidModel, state, opt, p)
		}
		sum += p
	}
	for opt := range m.Probabilities {
		if _, ok := options[opt]; !ok {
			return fmt.Errorf("%w: state %q 含未登记选项 %q", ErrInvalidModel, state, opt)
		}
	}
	if math.Abs(sum-1) > 1e-9 {
		return fmt.Errorf("%w: state %q 的概率合计 %.17g ≠ 1（容差 1e-9）", ErrInvalidModel, state, sum)
	}
	if m.Validation.OOS != nil {
		if err := validateFrozenOOS(*m.Validation.OOS, optionOrder, minGain); err != nil {
			return fmt.Errorf("state %q: %w", state, err)
		}
	}
	if m.Validation.Calibration != nil {
		if err := m.Validation.Calibration.validate(); err != nil {
			return fmt.Errorf("state %q: %w", state, err)
		}
	}
	if m.Validation.ParameterPack != nil {
		if err := m.Validation.ParameterPack.validate(); err != nil {
			return fmt.Errorf("state %q: %w", state, err)
		}
	}
	return nil
}

func validateFrozenOOS(report OOSReport, optionOrder []string, minGain float64) error {
	if report.Samples <= 0 {
		return fmt.Errorf("%w: OOS 报告 samples 必须为正（%d）", ErrInvalidModel, report.Samples)
	}
	if err := report.Split.Validate(report.Samples); err != nil {
		return fmt.Errorf("%w: OOS 报告分段非法: %v", ErrInvalidModel, err)
	}
	if err := report.Weights.Verify(); err != nil {
		return fmt.Errorf("%w: OOS 报告权重不可复算: %v", ErrInvalidModel, err)
	}
	if len(report.Weights.Weights) != len(optionOrder) {
		return fmt.Errorf("%w: OOS 报告权重项 %d 个，options %d 个",
			ErrInvalidModel, len(report.Weights.Weights), len(optionOrder))
	}
	seen := make(map[string]struct{}, len(report.Weights.Weights))
	for _, w := range report.Weights.Weights {
		seen[w.Strategy] = struct{}{}
	}
	for _, opt := range optionOrder {
		if _, ok := seen[opt]; !ok {
			return fmt.Errorf("%w: OOS 报告缺少选项 %q 的权重", ErrInvalidModel, opt)
		}
	}
	if report.EvalDigest == "" {
		return fmt.Errorf("%w: OOS 报告缺少 eval_digest", ErrInvalidModel)
	}
	if math.IsNaN(report.Gain) || math.IsInf(report.Gain, 0) {
		return fmt.Errorf("%w: OOS 报告 gain 非有限", ErrInvalidModel)
	}
	// 报告自己声明的通过结论必须与工件门槛一致，避免「写着 passed 但增益不达标」。
	if report.Passed != (report.Gain > minGain) {
		return fmt.Errorf("%w: OOS 报告 passed=%v 与 gain=%.17g / min_gain=%.17g 不一致",
			ErrInvalidModel, report.Passed, report.Gain, minGain)
	}
	return nil
}

func (c CalibrationReport) validate() error {
	if strings.TrimSpace(c.Method) == "" {
		return fmt.Errorf("%w: 校准报告 method 必填", ErrInvalidModel)
	}
	if strings.TrimSpace(c.Source) == "" {
		return fmt.Errorf("%w: 校准报告 source 必填", ErrInvalidModel)
	}
	if c.Samples <= 0 {
		return fmt.Errorf("%w: 校准报告 samples 必须为正（%d）", ErrInvalidModel, c.Samples)
	}
	if err := validateNonNegativeFinite("calibration.ece", c.ECE); err != nil {
		return err
	}
	if err := validateNonNegativeFinite("calibration.brier", c.Brier); err != nil {
		return err
	}
	return nil
}

func (p PackIdentity) validate() error {
	if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.Version) == "" || strings.TrimSpace(p.Source) == "" {
		return fmt.Errorf("%w: 参数包身份必须同时有 id / version / source", ErrInvalidModel)
	}
	return nil
}

func validateNonNegativeFinite(name string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return fmt.Errorf("%w: %s 必须为非负有限数（%v）", ErrInvalidModel, name, v)
	}
	return nil
}

// sortedKeys 返回 map 的键（升序）。只用于校验错误信息的固定顺序，不进任何算式。
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
