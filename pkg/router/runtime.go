package router

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// Runtime 是 `I-V42.P1` 的生产推理运行时（确定性查表载体）。
//
// 它只做三件事：按状态取离散概率、用 `BlendWeights` 把概率变成组合权重、用
// `PostProcess` 把权重变成可路由的权重。它**不**决定能不能启用 —— 那是
// `Pipeline` / `I-V42.P6` 的事；也不读行情、不读库。
type Runtime struct {
	artifact ModelArtifact
	digest   string
	// latencyOverride 只供同包用例钉「超预算必须拒绝」这条判据。
	// 真实测量在 Windows 上可能得到 0，无法稳定构造超预算；生产路径永远为 nil。
	latencyOverride *float64
}

// Candidate 是一次模型推理的产物（尚未过启用门禁）。
type Candidate struct {
	State         string             `json:"state"`
	Model         ModelSpec          `json:"model"`
	ModelDigest   string             `json:"model_digest"`
	Probabilities map[string]float64 `json:"probabilities"`
	RawBlend      Blend              `json:"raw_blend"`
	PostProcess   PostProcessResult  `json:"post_process"`
	LatencyMS     float64            `json:"latency_ms"`
	WithinBudget  bool               `json:"within_budget"`
	// Validation 是工件为这个状态携带的冻结证据；它不进线上响应，
	// 只供 Pipeline 判门禁用（避免把一整套 OOS 明细塞进每次决策响应）。
	Validation ModelValidation `json:"-"`
}

// NewRuntime 校验并构造运行时。
func NewRuntime(artifact ModelArtifact) (*Runtime, error) {
	if err := artifact.Validate(); err != nil {
		return nil, err
	}
	digest, err := artifactDigest(artifact)
	if err != nil {
		return nil, err
	}
	return &Runtime{artifact: cloneArtifact(artifact), digest: digest}, nil
}

// ArtifactDigest 返回模型工件的规范化摘要（启动日志与决策响应共用）。
func (r *Runtime) ArtifactDigest() string {
	if r == nil {
		return ""
	}
	return r.digest
}

// Artifact 返回工件的深拷贝：调用方改它不得改到运行时的状态。
func (r *Runtime) Artifact() ModelArtifact {
	if r == nil {
		return ModelArtifact{}
	}
	return cloneArtifact(r.artifact)
}

// Produce 在给定状态上执行一次推理。
//
// 状态键由调用方给出（生产里来自 `RiskManager.DetectRegime`）。工件没覆盖的
// 状态一律拒绝，不做「取第一个状态」之类的回落 —— 那会把「没配」伪装成「判了」。
func (r *Runtime) Produce(state string) (Candidate, error) {
	if r == nil {
		return Candidate{}, ErrModelNotConfigured
	}
	entry, ok := r.artifact.States[state]
	if !ok {
		return Candidate{}, fmt.Errorf("%w: %q（已覆盖：%v）",
			ErrUnknownState, state, sortedKeys(r.artifact.States))
	}

	evidence := make([]Evidence, 0, len(r.artifact.Options))
	for _, opt := range r.artifact.Options {
		// 模型给出的是**先验概率**；训练段似然不在工件里，λ 必须为 0（装配期已校验）。
		evidence = append(evidence, Evidence{
			Strategy:   opt,
			Prior:      entry.Probabilities[opt],
			Likelihood: 0,
			Samples:    0,
		})
	}

	start := time.Now()
	raw, err := BlendWeights(evidence, BlendConfig{Shrinkage: r.artifact.Shrinkage})
	if err != nil {
		return Candidate{}, fmt.Errorf("router: 状态 %q 融合失败: %w", state, err)
	}
	processed, err := PostProcess(raw, r.artifact.PostProcess)
	if err != nil {
		return Candidate{}, fmt.Errorf("router: 状态 %q 后处理失败: %w", state, err)
	}
	latency := time.Since(start)
	latencyMS := float64(latency.Nanoseconds()) / 1e6
	if r.latencyOverride != nil {
		latencyMS = *r.latencyOverride
	}

	return Candidate{
		State:         state,
		Model:         r.artifact.Spec,
		ModelDigest:   r.digest,
		Probabilities: cloneProbabilities(entry.Probabilities),
		RawBlend:      raw,
		PostProcess:   processed,
		LatencyMS:     latencyMS,
		WithinBudget:  latencyMS <= r.artifact.Spec.LatencyBudgetMS,
		Validation:    cloneValidation(entry.Validation),
	}, nil
}

// artifactDigest 是工件的规范化摘要（json.Marshal 对 map 键排序，跨进程稳定）。
func artifactDigest(artifact ModelArtifact) (string, error) {
	data, err := json.Marshal(artifact)
	if err != nil {
		return "", fmt.Errorf("%w: 计算工件摘要失败: %v", ErrInvalidModel, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func cloneArtifact(a ModelArtifact) ModelArtifact {
	out := a
	out.Options = append([]string(nil), a.Options...)
	out.States = make(map[string]StateModel, len(a.States))
	for state, entry := range a.States {
		cloned := entry
		cloned.Probabilities = cloneProbabilities(entry.Probabilities)
		cloned.Validation = cloneValidation(entry.Validation)
		out.States[state] = cloned
	}
	return out
}

func cloneProbabilities(in map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneValidation(in ModelValidation) ModelValidation {
	out := in
	if in.OOS != nil {
		report := *in.OOS
		report.Weights = cloneBlend(in.OOS.Weights)
		report.Strategies = append([]StrategyOOS(nil), in.OOS.Strategies...)
		out.OOS = &report
	}
	if in.Calibration != nil {
		calibration := *in.Calibration
		out.Calibration = &calibration
	}
	if in.ParameterPack != nil {
		pack := *in.ParameterPack
		out.ParameterPack = &pack
	}
	return out
}

func cloneBlend(b Blend) Blend {
	out := b
	out.Weights = append([]Weight(nil), b.Weights...)
	return out
}
