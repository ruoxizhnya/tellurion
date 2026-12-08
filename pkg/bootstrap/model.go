package bootstrap

// model.go 是 V3 M4 T4 的**生产接线**：把 `model.*` 配置读成 contracts 五形状，
// 算三个派生指纹，再交给 `pkg/model.NewHost` 做五道装配判据。
//
// # 为什么在 bootstrap 而不在 pkg/model
//
// `pkg/model` 是纯形状 + 推理语义（零 I/O、零配置），`pkg/bootstrap` 才是「把部署
// 配置翻译成装配产物」的地方（与 BuildRiskManager / BuildExecutionTrader 同层）。
// 反过来把 viper 塞进 pkg/model 会让「宿主只看形状」这条边界出现第二个真相。
//
// # 派生字段不许配置
//
// `artifact_hash` / `fallback.content_hash` / `serving.serving_id` /
// `fallback_policy_ref` 全部**由内容现算**：契约的 Validate 会复算比对，
// 「配置里自报一个 hash」只会在装配期被拒（或者更糟：两处各写一份、彼此不一致）。
// 所以本文件只读原始字段，派生字段一个都不进配置。
//
// # 半配置不静默忽略
//
// `model.enabled` 缺省 false ⇒ 返回 nil（引擎行为与接线前逐字节一致）。但
// 「enabled=false 却填了制品」不是「未启用」，是**配错了**：填了一半配置的人以为
// 模型已经上线，而 run 里一条模型留痕都没有。这种情况在装配期拒绝，而不是装作没看见。

import (
	"fmt"
	"strings"

	"github.com/rs/zerolog"
	contractsmodel "github.com/ruoxizhnya/tellurion-contracts/model"
	"github.com/spf13/viper"

	"tellurion/pkg/model"
)

// modelFallbackPolicyRefScheme 与 contracts / pkg/model 同口径
// （`model-fallback://<policy_id>/<content_hash>`）。
const modelFallbackPolicyRefScheme = "model-fallback"

// `model.*` 配置键的闭集。派生字段（artifact_hash / content_hash / serving_id /
// fallback_policy_ref）**故意不在其中**：它们由 `LoadModelHost` 现算。
const (
	modelKeyEnabled         = "model.enabled"
	modelKeyArtifactID      = "model.artifact.artifact_id"
	modelKeyDefinitionHash  = "model.artifact.definition_hash"
	modelKeyModelFamily     = "model.artifact.model_family"
	modelKeyCodeRef         = "model.artifact.code_ref"
	modelKeyWeightsRef      = "model.artifact.weights_ref"
	modelKeyFormat          = "model.artifact.format"
	modelKeyTrainDataRef    = "model.artifact.train_data_ref"
	modelKeyTrainedAt       = "model.artifact.trained_at"
	modelKeyPolicyID        = "model.fallback.policy_id"
	modelKeyOnUnavailable   = "model.fallback.on_unavailable"
	modelKeyOnDrift         = "model.fallback.on_drift"
	modelKeyOnRetrainFail   = "model.fallback.on_retrain_fail"
	modelKeyCalibrationID   = "model.serving.calibration_id"
	modelKeyDeterminismSeed = "model.serving.determinism_seed"
)

// modelConfigKeys 是 `BindModelEnv` 与「半配置」判定共用的键清单。
var modelConfigKeys = []string{
	modelKeyEnabled,
	modelKeyArtifactID,
	modelKeyDefinitionHash,
	modelKeyModelFamily,
	modelKeyCodeRef,
	modelKeyWeightsRef,
	modelKeyFormat,
	modelKeyTrainDataRef,
	modelKeyTrainedAt,
	modelKeyPolicyID,
	modelKeyOnUnavailable,
	modelKeyOnDrift,
	modelKeyOnRetrainFail,
	modelKeyCalibrationID,
	modelKeyDeterminismSeed,
}

// BindModelEnv 把 `model.*` 绑定到 `MODEL_*` 环境变量。
//
// analysis / worker 的 `LoadConfig` 已开 `AutomaticEnv + "."→"_"`，无需再绑；
// 本函数是给**只用 env 的进程**（cmd/paperday 自己 `viper.New()`）准备的入口，
// 免得那份 env 键名在本仓出现第二套拼写。
func BindModelEnv(v *viper.Viper) {
	if v == nil {
		return
	}
	for _, key := range modelConfigKeys {
		_ = v.BindEnv(key, strings.ToUpper(strings.ReplaceAll(key, ".", "_")))
	}
}

// LoadModelHost 从配置构造推理宿主；未启用返回 (nil, nil)。
//
// 返回 error 的三种情形都在**装配期**，服务拒绝启动（fail-closed）：
//  1. `model.enabled=false` 但填了其它 `model.*` 键（半配置）；
//  2. 原始字段凑不出合法形状（缺 / 非法 / 格式含 plugin）；
//  3. 五个形状彼此不自洽（`NewHost` 的装配判据）。
//
// `Predictor` 恒为 nil：M4 T4 只落「骨架 + 确定性基线 + 回退」，族内推理由闸门
// 选族后另单落地（设计 §10 Tier 2）。所以启用后每次 Decide 都如实记
// `CauseModelUnavailable` 并回基线 —— 启动日志必须把这件事说出来。
func LoadModelHost(v *viper.Viper, logger zerolog.Logger) (*model.Host, error) {
	if v == nil {
		return nil, fmt.Errorf("model: 配置对象为 nil（无法读取 model.* 键）")
	}
	if !v.GetBool(modelKeyEnabled) {
		if key := firstSetModelKey(v); key != "" {
			return nil, fmt.Errorf("model: 配了 %s 但 %s 不为 true —— "+
				"半配置不许静默忽略（要么启用模型，要么删掉 model.* 配置）", key, modelKeyEnabled)
		}
		return nil, nil
	}

	artifact := contractsmodel.ModelArtifactRef{
		ArtifactID:     v.GetString(modelKeyArtifactID),
		DefinitionHash: v.GetString(modelKeyDefinitionHash),
		ModelFamily:    contractsmodel.Family(v.GetString(modelKeyModelFamily)),
		CodeRef:        v.GetString(modelKeyCodeRef),
		WeightsRef:     v.GetString(modelKeyWeightsRef),
		Format:         v.GetString(modelKeyFormat),
		TrainDataRef:   v.GetString(modelKeyTrainDataRef),
		TrainedAt:      v.GetString(modelKeyTrainedAt),
	}
	artifactHash, err := artifact.ComputeArtifactHash()
	if err != nil {
		return nil, fmt.Errorf("model: 计算 artifact_hash 失败（制品字段无法 canonical 编码）: %w", err)
	}
	artifact.ArtifactHash = artifactHash

	policy := contractsmodel.FallbackPolicy{
		PolicyID:      v.GetString(modelKeyPolicyID),
		OnUnavailable: v.GetString(modelKeyOnUnavailable),
		OnDrift:       v.GetString(modelKeyOnDrift),
		OnRetrainFail: v.GetString(modelKeyOnRetrainFail),
	}
	policyHash, err := policy.ComputeContentHash()
	if err != nil {
		return nil, fmt.Errorf("model: 计算回退策略 content_hash 失败: %w", err)
	}
	policy.ContentHash = policyHash

	serving := contractsmodel.ServingConfig{
		ArtifactHash:      artifactHash,
		CalibrationID:     v.GetString(modelKeyCalibrationID),
		FallbackPolicyRef: fmt.Sprintf("%s://%s/%s", modelFallbackPolicyRefScheme, policy.PolicyID, policyHash),
		DeterminismSeed:   v.GetInt64(modelKeyDeterminismSeed),
	}
	servingID, err := serving.ComputeServingID()
	if err != nil {
		return nil, fmt.Errorf("model: 计算 serving_id 失败: %w", err)
	}
	serving.ServingID = servingID

	host, err := model.NewHost(model.Config{Artifact: artifact, Serving: serving, Policy: policy})
	if err != nil {
		return nil, fmt.Errorf("model: 推理宿主装配被拒（配置不成立，服务拒绝启动）: %w", err)
	}

	logger.Info().
		Str("artifact_hash", artifact.ArtifactHash).
		Str("serving_id", serving.ServingID).
		Str("model_family", string(artifact.ModelFamily)).
		Str("fallback_policy_ref", serving.FallbackPolicyRef).
		Int64("determinism_seed", serving.DeterminismSeed).
		Msg("model inference host assembled (V3 M4 T4) — fallback policy is the only executable path until a family is wired")
	// 这句 Warn 是「启用 ≠ 在跑模型」的唯一提示：没有它，启动日志看起来一切正常，
	// 而每一次 run 实际都在跑确定性基线（见 pkg/model 的 CauseModelUnavailable）。
	logger.Warn().Msg("模型族未接（Predictor=nil）：每次推理都会按回退策略回到确定性基线并留痕 —— " +
		"这是 M4 T4 的预期形态，族内推理须另单落地（设计 §10 Tier 2）")

	return host, nil
}

// firstSetModelKey 返回第一个被显式配置的 `model.*` 键（不含 enabled 本身）；
// 都没有配置时返回空串。
func firstSetModelKey(v *viper.Viper) string {
	for _, key := range modelConfigKeys {
		if key == modelKeyEnabled {
			continue
		}
		if v.IsSet(key) {
			return key
		}
	}
	return ""
}
