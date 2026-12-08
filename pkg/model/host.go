package model

// host.go 是推理宿主本体：一次推理的三条出口与回退语义（设计 §8.3 + 裁决 D-5）。
//
// # 三条出口，互斥且必须可指认
//
//	PathModel                              —— 模型给出分数
//	PathFallback + Action=baseline         —— 回确定性基线（默认，永远可执行）
//	PathFallback + Action=reject           —— 不产出，调用方拿 error（fail-closed）
//	PathFallback + Action=last_known_good:<hash> —— 回到显式登记的版本锚
//
// # 为什么「失败回基线」不需要额外开关
//
// 宿主**只持不可变装配**（服务配置 / 策略 / 推理器 / 判定器 / 版本锚），不持任何
// 「上一次输出」的可变字段。于是「静默保持上次输出」不是「我们记得别这么做」，
// 而是**结构上不存在那条路径**：回退时唯一的分数来源是 `Baseline.Predict` 或显式
// 登记的 `LastKnownGood`。破坏验证（把回退改成沿用上一次）会立刻让
// `TestNoSilentKeepLastOutput` 变红。
//
// # 判不了即回基线
//
// 推理器报错、产物不合形状、超差判定器报错 —— 三种都回退，且 `Cause` 各不相同：
// 前两者 `CauseInferenceError`，后者 `CauseDriftExceeded`（理由里写清「判定不可用」）。
// 任何一条都**不会**把这一次说成成功。

import (
	"context"
	"fmt"
	"strings"

	contractsmodel "github.com/ruoxizhnya/tellurion-contracts/model"
)

// fallbackPolicyRefScheme 是 `ServingConfig.fallback_policy_ref` 的坐标 scheme
// （与 contracts 同口径：`model-fallback://<policy_id>/<content_hash>`）。
const fallbackPolicyRefScheme = "model-fallback"

// Config 是宿主的装配输入（全部不可变；`NewHost` 之后不再改）。
type Config struct {
	// Artifact 是上线制品的引用（contracts `ModelArtifactRef`）。
	//
	// 之所以要它而不只是 `Serving.ArtifactHash`：制品的 `format` 是「不做 plugin」
	// 这条红线的**形状判据**（`ModelArtifactRef.Validate` 拒含 `plugin` 的格式），
	// 而 `ServingConfig` 里没有这个字段。宿主是推理的唯一入口，插件路径必须在
	// 这里就断掉，而不是等某个族内实现自己记得别加载。
	Artifact contractsmodel.ModelArtifactRef
	// Serving 是上线服务配置（contracts `ServingConfig`）。
	Serving contractsmodel.ServingConfig
	// Policy 是该服务配置引用的回退策略（contracts `FallbackPolicy`）。
	Policy contractsmodel.FallbackPolicy
	// Predictor 是模型推理器；nil = **模型族未接 / 不可用**，每次推理都如实
	// 记 `CauseModelUnavailable` 并回退。这不是错误：M4 T4 只落骨架，族内推理
	// 由闸门选族后另单落地（设计 §10 Tier 2）。
	Predictor Predictor
	// Validator 是可选的超差判定；nil = 不做超差判定（此时模型结论直接生效）。
	Validator Validator
	// LastKnownGood 是 `last_known_good:<hash>` 回退动作的版本锚内容；nil = 不可交付。
	LastKnownGood *LastKnownGood
}

// Host 是一次上线配置的推理宿主（并发安全：只有不可变字段）。
type Host struct {
	artifact      contractsmodel.ModelArtifactRef
	serving       contractsmodel.ServingConfig
	policy        contractsmodel.FallbackPolicy
	predictor     Predictor
	validator     Validator
	lastKnownGood *LastKnownGood
}

// NewHost 校验并构造宿主。
//
// 五道装配判据（任一不过即拒，因为「配错了还能跑」比不跑更糟）：
//  1. 制品 / 策略 / 服务配置的形状各自过契约 `Validate`（含派生指纹复算；
//     制品的 `format` 含 `plugin` 在这里就被拒 —— 设计 §1.2 红线）；
//  2. 服务配置的 `artifact_hash` 就是装载制品的 `artifact_hash`；
//  3. 服务配置引用的回退策略**就是**装载的这一份（`policy_id` + `content_hash` 都对上）；
//  4. 推理器服务的制品**就是**上线制品（`ArtifactHash` 逐字相等）；
//  5. 版本锚内容若存在，必须是可用的打分（`Output.Validate`）。
func NewHost(cfg Config) (*Host, error) {
	if err := cfg.Artifact.Validate(); err != nil {
		return nil, fmt.Errorf("model: 制品引用不合契约：%w", err)
	}
	if err := cfg.Policy.Validate(); err != nil {
		return nil, fmt.Errorf("model: 回退策略不合契约：%w", err)
	}
	if err := cfg.Serving.Validate(); err != nil {
		return nil, fmt.Errorf("model: 服务配置不合契约：%w", err)
	}

	if cfg.Serving.ArtifactHash != cfg.Artifact.ArtifactHash {
		return nil, fmt.Errorf("%w: 服务配置指向制品 %q，装载的制品是 %q",
			ErrArtifactMismatch, cfg.Serving.ArtifactHash, cfg.Artifact.ArtifactHash)
	}

	wantRef := fmt.Sprintf("%s://%s/%s", fallbackPolicyRefScheme, cfg.Policy.PolicyID, cfg.Policy.ContentHash)
	if cfg.Serving.FallbackPolicyRef != wantRef {
		return nil, fmt.Errorf("%w: serving.fallback_policy_ref=%q，装载的策略是 %q"+
			"（引用了别的策略就等于没有策略）", ErrPolicyMismatch, cfg.Serving.FallbackPolicyRef, wantRef)
	}

	if cfg.Predictor != nil {
		got := cfg.Predictor.ArtifactHash()
		if got != cfg.Serving.ArtifactHash {
			return nil, fmt.Errorf("%w: 推理器服务 %q，上线制品 %q",
				ErrArtifactMismatch, got, cfg.Serving.ArtifactHash)
		}
	}

	if cfg.LastKnownGood != nil {
		if err := cfg.LastKnownGood.Output.Validate(); err != nil {
			return nil, fmt.Errorf("model: last_known_good 的打分不可用：%w", err)
		}
		if !isLowerHex(cfg.LastKnownGood.ArtifactHash, 64) {
			return nil, fmt.Errorf("model: last_known_good.artifact_hash=%q 不是 64 位小写 hex"+
				"（无锚的最近良好版本退化成「保持上次输出」）", cfg.LastKnownGood.ArtifactHash)
		}
		snapshot := *cfg.LastKnownGood
		snapshot.Output = snapshot.Output.Clone()
		cfg.LastKnownGood = &snapshot
	}

	return &Host{
		artifact:      cfg.Artifact,
		serving:       cfg.Serving,
		policy:        cfg.Policy,
		predictor:     cfg.Predictor,
		validator:     cfg.Validator,
		lastKnownGood: cfg.LastKnownGood,
	}, nil
}

// Artifact 返回上线制品引用的副本（装配期事实，只读）。
func (h *Host) Artifact() contractsmodel.ModelArtifactRef {
	if h == nil {
		return contractsmodel.ModelArtifactRef{}
	}
	return h.artifact
}

// Serving 返回上线服务配置的副本（装配期事实，只读）。
func (h *Host) Serving() contractsmodel.ServingConfig {
	if h == nil {
		return contractsmodel.ServingConfig{}
	}
	return h.serving
}

// Policy 返回回退策略的副本（装配期事实，只读）。
func (h *Host) Policy() contractsmodel.FallbackPolicy {
	if h == nil {
		return contractsmodel.FallbackPolicy{}
	}
	return h.policy
}

// Decide 执行一次推理并给出**完整结论**。
//
// 返回 error 只有两种情形：
//   - 输入本身不成立（`ErrInvalidInput`）——调用方给的票池 / 时点有问题，不是模型的问题；
//   - 回退策略要求拒绝或版本锚不可交付（`ErrRejected` / `ErrFallbackUndeliverable`）。
//     此时 `Decision` 仍然返回（带 path/cause/action/reason），但 `Output` 为空 ——
//     「拒绝」是一个可留痕的结论，不是一次静默的失败。
//
// 其余一切（模型未接 / 推理报错 / 产物不合形状 / 超差 / 判定不可用）都**不返回 error**，
// 而是回退到基线并写明原因：失败回基线是正常路径，调用方不该被 error 逼着写一份
// 「那我继续用上次的吧」的分支。
func (h *Host) Decide(ctx context.Context, in Input) (Decision, error) {
	if h == nil {
		return Decision{}, fmt.Errorf("%w: 宿主未构造（nil）", ErrInvalidInput)
	}
	if err := in.Validate(); err != nil {
		return Decision{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	if h.predictor == nil {
		return h.fallback(ctx, in, CauseModelUnavailable,
			"模型族未接 / 制品不可用（Predictor 为 nil）：按回退策略回确定性基线")
	}

	out, err := h.predictor.Predict(ctx, in)
	if err != nil {
		return h.fallback(ctx, in, CauseInferenceError, "推理失败："+err.Error())
	}
	if err := out.Validate(); err != nil {
		return h.fallback(ctx, in, CauseInferenceError, "推理产物不合形状："+err.Error())
	}
	if err := checkScoresWithinUniverse(out, in); err != nil {
		return h.fallback(ctx, in, CauseInferenceError, "推理产物越界："+err.Error())
	}

	if h.validator != nil {
		reason, verr := h.validator.Check(ctx, in, out)
		if verr != nil {
			// 判不了 = 不能放行（fail-closed）：回基线而不是「当作通过」。
			return h.fallback(ctx, in, CauseDriftExceeded, "超差判定不可用："+verr.Error())
		}
		if strings.TrimSpace(reason) != "" {
			return h.fallback(ctx, in, CauseDriftExceeded, "超差："+reason)
		}
	}

	return Decision{
		Path:         PathModel,
		Cause:        CauseNone,
		ArtifactHash: h.serving.ArtifactHash,
		Output:       out.Clone(),
	}, nil
}

// fallback 按策略给出回退结论。
//
// 动作映射只有一处：`on_drift` 管超差，其余（不可用 / 推理失败）走 `on_unavailable`
// ——「推理失败」在语义上就是「模型这次不可用」，不该再有一个没人配置的第四字段。
// `on_retrain_fail` 由再训练流程（strategy 仓）自己消费：推理宿主不制造「再训练失败」。
func (h *Host) fallback(ctx context.Context, in Input, cause Cause, reason string) (Decision, error) {
	action := h.policy.OnUnavailable
	if cause == CauseDriftExceeded {
		action = h.policy.OnDrift
	}

	decision := Decision{
		Path:         PathFallback,
		Cause:        cause,
		Action:       action,
		ArtifactHash: h.serving.ArtifactHash,
		Reason:       reason,
	}

	switch {
	case action == contractsmodel.FallbackBaseline:
		out, err := (Baseline{}).Predict(ctx, in)
		if err != nil {
			return decision, fmt.Errorf("model: 基线推理失败（含基线在内都不可执行）：%w", err)
		}
		decision.Output = out
		return decision, nil

	case action == contractsmodel.FallbackReject:
		// 拒绝：不产出任何分数。返回 decision + error，调用方必须把它当失败处理
		// （例如让日循环失败），不得当成「这一天跑完了」。
		return decision, fmt.Errorf("%w: cause=%s（%s）", ErrRejected, cause, reason)

	case strings.HasPrefix(action, contractsmodel.FallbackLastKnownGoodPrefix):
		return h.lastKnownGoodDecision(decision, action)

	default:
		// 策略形状已在 NewHost 过 Validate；走到这里说明契约与宿主对动作词表理解不一致。
		return decision, fmt.Errorf("model: 回退动作 %q 不在闭集内（baseline / reject / %s<64hex>）",
			action, contractsmodel.FallbackLastKnownGoodPrefix)
	}
}

// lastKnownGoodDecision 交付显式登记的版本锚内容。
//
// 锚不匹配 / 没有登记 ⇒ `ErrFallbackUndeliverable`，**不**退化成基线也不退化成
// 「上一次的输出」：策略说了要回到哪一版，宿主没有那一版就只能说不。悄悄换一个
// 交付物，等于把「策略」改成了「宿主的心意」。
func (h *Host) lastKnownGoodDecision(decision Decision, action string) (Decision, error) {
	anchor := strings.TrimPrefix(action, contractsmodel.FallbackLastKnownGoodPrefix)
	if h.lastKnownGood == nil || h.lastKnownGood.ArtifactHash != anchor {
		return decision, fmt.Errorf("%w: 策略要求回到 %q，宿主登记的是 %q",
			ErrFallbackUndeliverable, anchor, h.registeredAnchor())
	}
	decision.Output = h.lastKnownGood.Output.Clone()
	return decision, nil
}

// registeredAnchor 返回宿主登记的版本锚（未登记时为空串，只用于错误信息）。
func (h *Host) registeredAnchor() string {
	if h.lastKnownGood == nil {
		return ""
	}
	return h.lastKnownGood.ArtifactHash
}

// checkScoresWithinUniverse 要求打分标的必须是输入票池的子集。
//
// 多出来的标的意味着推理器看到了这次输入里没有的东西（缓存串了 / 读到了别的窗口），
// 那种分数不该被当成「这次推理」的产物。
func checkScoresWithinUniverse(out Output, in Input) error {
	universe := make(map[string]struct{}, len(in.Symbols))
	for _, symbol := range in.Symbols {
		universe[symbol] = struct{}{}
	}
	for symbol := range out.Scores {
		if _, ok := universe[symbol]; !ok {
			return fmt.Errorf("scores 含输入票池外的标的 %q", symbol)
		}
	}
	return nil
}

// isLowerHex 报告 s 是否恰好 n 位 [0-9a-f]。
func isLowerHex(s string, n int) bool {
	if len(s) != n {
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
