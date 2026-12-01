package router

import (
	"errors"
	"fmt"
	"math"
)

// `I-V42.P6` 的生产启用管线。
//
// 顺序是唯一且不可跳的：
//
//	模型推理 → PostProcessSteps() 后处理 → Gate（三条判据）→ 四条件 → Activate → Route
//
// 其中：
//   - `PostProcess` 是后处理的**唯一**入口，它内部只按 `PostProcessSteps()` 执行；
//     本文件不写第二套「归一/上限/取整/再归一」；
//   - `Activate` 是产出可执行权重（`Active`）的**唯一**入口；本文件不直接调
//     `Route(blend, …)` 把未启用的权重路由出去；
//   - 四条件里的「V2 参数包存在」不在本包假装通过：没有装配 `PackResolver` 时，
//     该条件保持 false，`Activate` 不会被调用。
//
// 也就是说：**算出来（Blend）≠ 生效（Active）**。生产端只把候选权重与门禁账
// 返回给调用方；真正的执行面必须拿 `Active`，而 `Active` 只能由这里在四条件
// 全部成立后换出。
var (
	// ErrPipelineConfig 表示管线配置非法。
	ErrPipelineConfig = errors.New("router: 启用管线配置非法")
)

// 四条件（P6）里本管线自己核验的三条 + 一条由后处理/验证摘要一致性体现。
const (
	// ConditionCalibration 是 `I-V42.P2` 的校准条件。
	ConditionCalibration = "calibration"
	// ConditionLatency 是 `I-V42.P5` 的延迟预算条件（只测单次推理，不做降级）。
	ConditionLatency = "latency"
	// ConditionParameterPack 是 P6 的第四条件：V2 参数包存在。
	ConditionParameterPack = "parameter_pack"
	// ConditionModelDigest 证明「冻结验证的就是当前这套权重」。
	ConditionModelDigest = "model_validation_digest"
)

// PackInfo 是装配层核验到的参数包事实。
type PackInfo struct {
	ID      string
	Version string
	Source  string
}

// PackResolver 是参数包目录的窄接口（由装配层提供）。
//
// nil 表示本进程没有参数包目录：P6 第四条件按「不可判」处理，绝不当成通过。
type PackResolver interface {
	ResolveParameterPack(id, version string) (PackInfo, bool)
}

// PipelineConfig 是启用管线的门槛。
type PipelineConfig struct {
	Gate GateConfig
}

// Pipeline 把运行时、后处理、门禁与路由钉在一条链上。
type Pipeline struct {
	runtime *Runtime
	cfg     PipelineConfig
	packs   PackResolver
}

// NewPipeline 构造启用管线。
func NewPipeline(runtime *Runtime, cfg PipelineConfig, packs PackResolver) (*Pipeline, error) {
	if runtime == nil {
		return nil, NewPipelineConfigError("runtime 为空（没有模型工件）")
	}
	if math.IsNaN(cfg.Gate.MinGain) || math.IsInf(cfg.Gate.MinGain, 0) || cfg.Gate.MinGain < 0 {
		return nil, NewPipelineConfigError(fmt.Sprintf("gate.min_gain 非法: %v", cfg.Gate.MinGain))
	}
	return &Pipeline{runtime: runtime, cfg: cfg, packs: packs}, nil
}

// NewPipelineConfigError 构造一个带口径说明的配置错误。
func NewPipelineConfigError(detail string) error {
	return fmt.Errorf("%w: %s", ErrPipelineConfig, detail)
}

// DecideRequest 是一次路由决策请求。
//
// State 是调用方传入的规范化状态串（本包不推断）；Budget/Tick 是路由到执行面的
// 预算与最小变动单位，未启用时也照常校验（非法输入返回 400，不静默忽略）。
type DecideRequest struct {
	State  string  `json:"state"`
	Budget float64 `json:"budget"`
	Tick   float64 `json:"tick"`
}

// Decision 是一次完整决策的账。
//
// `Enabled=false` 时 `Allocations` 必须缺席：没有通过四条件的权重不得变成预算。
type Decision struct {
	State         string             `json:"state"`
	Model         ModelSpec          `json:"model"`
	ModelDigest   string             `json:"model_digest"`
	Probabilities map[string]float64 `json:"probabilities"`
	Blend         Blend              `json:"blend"`
	PostProcess   PostProcessResult  `json:"post_process"`
	Gate          Enablement         `json:"gate"`
	GateEvaluated bool               `json:"gate_evaluated"`
	Preconditions []Condition        `json:"preconditions"`
	Enabled       bool               `json:"enabled"`
	Blockers      []string           `json:"blockers"`
	Allocations   []Allocation       `json:"allocations,omitempty"`
	LatencyMS     float64            `json:"latency_ms"`
}

// Decide 执行一次「推理 → 后处理 → 门禁 → 四条件 → 启用 → 路由」。
//
// 失败口径：
//   - 状态未覆盖 / 预算非法：直接返回 error（请求级错误，由 HTTP 层映射 4xx）；
//   - 任一启用条件不成立：返回 `Decision{Enabled:false}` 与逐条 `Blockers`，
//     不返回任何分配，也不“先启用再说”。
func (p *Pipeline) Decide(req DecideRequest) (Decision, error) {
	if p == nil || p.runtime == nil {
		return Decision{}, ErrModelNotConfigured
	}
	if err := validateBudgetTick(req.Budget, req.Tick); err != nil {
		return Decision{}, err
	}

	candidate, err := p.runtime.Produce(req.State)
	if err != nil {
		return Decision{}, err
	}

	decision := Decision{
		State:         candidate.State,
		Model:         candidate.Model,
		ModelDigest:   candidate.ModelDigest,
		Probabilities: candidate.Probabilities,
		Blend:         candidate.PostProcess.Blend,
		PostProcess:   candidate.PostProcess,
		LatencyMS:     candidate.LatencyMS,
	}

	validation := candidate.Validation
	var report OOSReport
	digestOK := false
	switch {
	case validation.OOS == nil:
		decision.Blockers = append(decision.Blockers,
			"oos_gain: 工件未携带冻结的 OOS 报告 —— 启用门禁未评估（不得启用）")
	default:
		report = *validation.OOS
		decision.Gate = Gate(report, p.cfg.Gate)
		decision.GateEvaluated = true
		// 冻结验证的权重必须就是当前模型后处理后的权重；否则模型在验证后被改过。
		digestOK = report.Weights.Digest == candidate.PostProcess.Blend.Digest
		if !digestOK {
			decision.Blockers = append(decision.Blockers, fmt.Sprintf(
				"%s: 冻结报告的权重摘要 %s 与当前后处理权重 %s 不一致 —— 模型在验证后被改过",
				ConditionModelDigest, report.Weights.Digest, candidate.PostProcess.Blend.Digest))
		}
		for _, reason := range decision.Gate.Reasons() {
			decision.Blockers = append(decision.Blockers, reason)
		}
	}

	decision.Preconditions = []Condition{
		calibrationCondition(validation.Calibration),
		latencyCondition(candidate),
		parameterPackCondition(validation.ParameterPack, p.packs),
	}
	for _, condition := range decision.Preconditions {
		if !condition.OK {
			decision.Blockers = append(decision.Blockers,
				fmt.Sprintf("%s: %s", condition.Name, condition.Detail))
		}
	}

	if len(decision.Blockers) > 0 {
		return decision, nil
	}
	// 到这里：三条门禁成立、摘要一致、校准通过、延迟在预算内、参数包被装配层核验。
	if !digestOK {
		// 防御性兜底：上面的 blocker 分支已经覆盖；这里再挡一次，避免未来改动绕过。
		decision.Blockers = append(decision.Blockers, ConditionModelDigest+": 权重摘要不一致")
		return decision, nil
	}
	active, err := Activate(report, decision.Gate)
	if err != nil {
		decision.Blockers = append(decision.Blockers, "activate: "+err.Error())
		return decision, nil
	}
	allocations, err := active.Route(req.Budget, req.Tick)
	if err != nil {
		return decision, err
	}
	decision.Enabled = true
	decision.Allocations = allocations
	return decision, nil
}

func calibrationCondition(report *CalibrationReport) Condition {
	if report == nil {
		return Condition{
			Name:   ConditionCalibration,
			OK:     false,
			Detail: "未携带校准报告（I-V42.P2 未进入生产路径）—— 缺席不等于通过",
		}
	}
	detail := fmt.Sprintf("method=%s samples=%d ece=%.6g brier=%.6g source=%s passed=%v",
		report.Method, report.Samples, report.ECE, report.Brier, report.Source, report.Passed)
	return Condition{Name: ConditionCalibration, OK: report.Passed, Detail: detail}
}

func latencyCondition(candidate Candidate) Condition {
	detail := fmt.Sprintf("latency=%.6gms budget=%.6gms",
		candidate.LatencyMS, candidate.Model.LatencyBudgetMS)
	return Condition{
		Name:   ConditionLatency,
		OK:     candidate.WithinBudget,
		Detail: detail,
	}
}

func parameterPackCondition(identity *PackIdentity, resolver PackResolver) Condition {
	if identity == nil {
		return Condition{
			Name:   ConditionParameterPack,
			OK:     false,
			Detail: "模型未声明参数包身份（V2 参数包不存在）—— 不可判，不得启用",
		}
	}
	if resolver == nil {
		return Condition{
			Name: ConditionParameterPack,
			OK:   false,
			Detail: fmt.Sprintf(
				"模型声明的参数包 %s@%s 无法核验：本进程未装配参数包目录 —— 不可判，不得启用",
				identity.ID, identity.Version),
		}
	}
	info, ok := resolver.ResolveParameterPack(identity.ID, identity.Version)
	if !ok {
		return Condition{
			Name: ConditionParameterPack,
			OK:   false,
			Detail: fmt.Sprintf("装配层找不到参数包 %s@%s —— 声明的包不存在等于没有包",
				identity.ID, identity.Version),
		}
	}
	if info.Source != "" && identity.Source != "" && info.Source != identity.Source {
		return Condition{
			Name: ConditionParameterPack,
			OK:   false,
			Detail: fmt.Sprintf("参数包来源不一致：模型声明 %s，装配层是 %s",
				identity.Source, info.Source),
		}
	}
	return Condition{
		Name:   ConditionParameterPack,
		OK:     true,
		Detail: fmt.Sprintf("id=%s version=%s source=%s（装配层核验）", info.ID, info.Version, info.Source),
	}
}
