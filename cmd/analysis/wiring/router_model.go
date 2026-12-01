package wiring

// V-42 `I-V42.P1`：把模型工件装配成生产启用管线。
//
// 这是 `pkg/router` 在 core 的唯一生产装配点：模型工件路径来自
// `router.model_path`（环境变量 `ROUTER_MODEL_PATH`）。空路径 = 未装配：
// 返回 nil，由 `/api/risk/router_decision` 明确 503，而不是「用默认模型」。
//
// 参数包目录（P6 第四条件）当前没有生产来源，故传入 nil：`Pipeline` 会把
// `parameter_pack` 条件保持为 false 并点名「未装配参数包目录」，`Activate`
// 不会被调用。这不是遗漏，是设计 §V-42 P6 在当前阶段的真实状态。

import (
	"fmt"
	"strings"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"

	"tellurion/pkg/router"
)

// RouterModelConfigKey 是模型工件路径的配置键。
const RouterModelConfigKey = "router.model_path"

// BuildRouterRuntime 读取并校验模型工件，构造启用管线。
//
// 返回 (nil, nil) 表示「未配置」；配置了但工件不合法则返回 error（调用方必须
// fail-fast，不允许带着坏工件启动）。
func BuildRouterRuntime(v *viper.Viper, logger zerolog.Logger, packs router.PackResolver) (*router.Pipeline, error) {
	path := ""
	if v != nil {
		path = strings.TrimSpace(v.GetString(RouterModelConfigKey))
	}
	if path == "" {
		logger.Info().
			Str("router_model", "not_configured").
			Str("config_key", RouterModelConfigKey).
			Msg("V-42 router model not configured — /api/risk/router_decision will return 503")
		return nil, nil
	}

	artifact, err := router.LoadModelArtifact(path)
	if err != nil {
		return nil, fmt.Errorf("load V-42 router model %q: %w", path, err)
	}
	runtime, err := router.NewRuntime(artifact)
	if err != nil {
		return nil, fmt.Errorf("build V-42 router runtime %q: %w", path, err)
	}
	pipeline, err := router.NewPipeline(runtime, router.PipelineConfig{
		Gate: router.GateConfig{MinGain: artifact.GateMinGain},
	}, packs)
	if err != nil {
		return nil, fmt.Errorf("build V-42 router pipeline %q: %w", path, err)
	}

	logger.Info().
		Str("router_model", artifact.Spec.Name).
		Str("version", artifact.Spec.Version).
		Str("carrier", artifact.Spec.Carrier).
		Str("runtime", artifact.Spec.Runtime).
		Str("weights_source", artifact.Spec.WeightsSource).
		Float64("latency_budget_ms", artifact.Spec.LatencyBudgetMS).
		Int("states", len(artifact.States)).
		Int("options", len(artifact.Options)).
		Msg("V-42 router model loaded (P1 production end assembled)")

	if packs == nil {
		logger.Warn().
			Str("parameter_pack", "not_evaluated").
			Msg("V-42 parameter pack catalog not assembled — parameter_pack precondition stays false; Activate will refuse (by design)")
	}
	return pipeline, nil
}
