package bootstrap

// model_test.go 是 V3 M4 T4 生产接线的判据：配置 → 五形状 → 宿主。
//
// 断言三件事（对应设计 §10 T4 + 裁决 D-5）：
//   - 未启用 = nil（引擎行为与接线前逐字节一致），半配置 = 装配期报错；
//   - 派生指纹由内容现算（形状过契约 Validate，等于复算一致）；
//   - 启用后每次推理如实回确定性基线（Predictor 未接），结论指纹稳定可留痕。

import (
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"

	coremodel "tellurion/pkg/model"
)

// validModelConfig 是一份形状齐全的 `model.*` 配置（不含派生字段 —— 它们必须现算）。
func validModelConfig() map[string]any {
	return map[string]any{
		"model.enabled":                  true,
		"model.artifact.artifact_id":     strings.Repeat("a", 32),
		"model.artifact.definition_hash": strings.Repeat("b", 64),
		"model.artifact.model_family":    "gbdt",
		"model.artifact.code_ref":        "repo://tellurion-strategy/gbdt/train",
		"model.artifact.weights_ref":     "s3://models/gbdt/weights.bin",
		"model.artifact.format":          "onnx",
		"model.artifact.train_data_ref":  "snapshot://market/2026-11-30",
		"model.artifact.trained_at":      "2026-12-01T00:00:00Z",
		"model.fallback.policy_id":       strings.Repeat("c", 32),
		"model.fallback.on_unavailable":  "baseline",
		"model.fallback.on_drift":        "baseline",
		"model.fallback.on_retrain_fail": "baseline",
		"model.serving.calibration_id":   strings.Repeat("d", 32),
		"model.serving.determinism_seed": int64(7),
	}
}

func newModelViper(settings map[string]any) *viper.Viper {
	v := viper.New()
	for key, value := range settings {
		v.Set(key, value)
	}
	return v
}

// TestLoadModelHostDisabledReturnsNil：缺省未启用 ⇒ (nil, nil)，不产生任何装配。
func TestLoadModelHostDisabledReturnsNil(t *testing.T) {
	t.Parallel()

	host, err := LoadModelHost(viper.New(), zerolog.Nop())
	if err != nil {
		t.Fatalf("未启用不得报错: %v", err)
	}
	if host != nil {
		t.Fatal("model.enabled 缺省 false 时必须返回 nil（引擎不产生推理调用）")
	}
}

// TestLoadModelHostRejectsHalfConfig：enabled=false 但填了制品 ⇒ 装配期报错，
// 不许把「配了一半」静默当成「未启用」（那会让填配置的人以为模型已上线）。
func TestLoadModelHostRejectsHalfConfig(t *testing.T) {
	t.Parallel()

	v := viper.New()
	v.Set("model.artifact.format", "onnx")

	host, err := LoadModelHost(v, zerolog.Nop())
	if err == nil {
		t.Fatalf("半配置必须被拒，实际 host=%v", host)
	}
	if !strings.Contains(err.Error(), "model.enabled") {
		t.Fatalf("错误必须点名 model.enabled，得到: %v", err)
	}
}

// TestLoadModelHostRejectsInvalidField：原始字段非法 ⇒ 装配期报错（fail-closed）。
func TestLoadModelHostRejectsInvalidField(t *testing.T) {
	t.Parallel()

	settings := validModelConfig()
	settings["model.artifact.artifact_id"] = "not-a-hex"

	if _, err := LoadModelHost(newModelViper(settings), zerolog.Nop()); err == nil {
		t.Fatal("非法 artifact_id 必须在装配期被拒（只升 tag 的配置不许带病跑）")
	}
}

// TestLoadModelHostRejectsPluginFormat：制品格式含 plugin ⇒ 拒绝（设计 §1.2 红线）。
func TestLoadModelHostRejectsPluginFormat(t *testing.T) {
	t.Parallel()

	settings := validModelConfig()
	settings["model.artifact.format"] = "onnx-plugin"

	_, err := LoadModelHost(newModelViper(settings), zerolog.Nop())
	if err == nil {
		t.Fatal("含 plugin 的制品格式必须被拒（Windows 不支持 -buildmode=plugin）")
	}
	if !strings.Contains(err.Error(), "plugin") {
		t.Fatalf("错误必须点名 plugin，得到: %v", err)
	}
}

// TestLoadModelHostFallsBackToBaseline：启用后每次 Decide 如实回确定性基线，
// 指纹稳定（同一输入两次逐字相等），且派生身份过契约复算。
func TestLoadModelHostFallsBackToBaseline(t *testing.T) {
	t.Parallel()

	host, err := LoadModelHost(newModelViper(validModelConfig()), zerolog.Nop())
	if err != nil {
		t.Fatalf("合法配置必须构造出宿主: %v", err)
	}
	if host == nil {
		t.Fatal("启用后宿主不得为 nil")
	}
	if err := host.Artifact().Validate(); err != nil {
		t.Fatalf("派生 artifact_hash 必须过契约复算: %v", err)
	}
	if err := host.Serving().Validate(); err != nil {
		t.Fatalf("派生 serving_id 必须过契约复算: %v", err)
	}
	if err := host.Policy().Validate(); err != nil {
		t.Fatalf("派生回退策略 content_hash 必须过契约复算: %v", err)
	}

	in := modelTestInput()
	first, err := host.Decide(context.Background(), in)
	if err != nil {
		t.Fatalf("模型族未接不是错误（应回基线）: %v", err)
	}
	if !first.Fallback() {
		t.Fatalf("Predictor=nil 时必须走回退路径，得到 %q", first.Path)
	}
	if first.Cause != coremodel.CauseModelUnavailable {
		t.Fatalf("回退原因必须是 model_unavailable，得到 %q", first.Cause)
	}
	if first.Action != "baseline" {
		t.Fatalf("回退动作必须是 baseline，得到 %q", first.Action)
	}
	if !first.Produced() {
		t.Fatal("回基线必须带可用分数（基线永远可执行）")
	}
	for _, symbol := range in.Symbols {
		if score, ok := first.Output.Scores[symbol]; !ok || score != 1 {
			t.Fatalf("基线必须对 %s 等权打分 1，得到 %v", symbol, first.Output.Scores)
		}
	}

	second, err := host.Decide(context.Background(), in)
	if err != nil {
		t.Fatalf("第二次推理不得报错: %v", err)
	}
	firstDigest, err := first.Digest()
	if err != nil {
		t.Fatalf("结论必须可指纹化: %v", err)
	}
	secondDigest, err := second.Digest()
	if err != nil {
		t.Fatalf("结论必须可指纹化: %v", err)
	}
	if firstDigest != secondDigest {
		t.Fatalf("同一输入两次推理必须逐字相等（确定性）: %s != %s", firstDigest, secondDigest)
	}
}

// TestLoadModelHostFromEnv：paperday 的 env-only 路径（BindModelEnv）必须能装配。
func TestLoadModelHostFromEnv(t *testing.T) {
	for key, value := range map[string]string{
		"MODEL_ENABLED":                  "true",
		"MODEL_ARTIFACT_ARTIFACT_ID":     strings.Repeat("a", 32),
		"MODEL_ARTIFACT_DEFINITION_HASH": strings.Repeat("b", 64),
		"MODEL_ARTIFACT_MODEL_FAMILY":    "gbdt",
		"MODEL_ARTIFACT_CODE_REF":        "repo://tellurion-strategy/gbdt/train",
		"MODEL_ARTIFACT_WEIGHTS_REF":     "s3://models/gbdt/weights.bin",
		"MODEL_ARTIFACT_FORMAT":          "onnx",
		"MODEL_ARTIFACT_TRAIN_DATA_REF":  "snapshot://market/2026-11-30",
		"MODEL_ARTIFACT_TRAINED_AT":      "2026-12-01T00:00:00Z",
		"MODEL_FALLBACK_POLICY_ID":       strings.Repeat("c", 32),
		"MODEL_FALLBACK_ON_UNAVAILABLE":  "baseline",
		"MODEL_FALLBACK_ON_DRIFT":        "baseline",
		"MODEL_FALLBACK_ON_RETRAIN_FAIL": "baseline",
		"MODEL_SERVING_CALIBRATION_ID":   strings.Repeat("d", 32),
		"MODEL_SERVING_DETERMINISM_SEED": "7",
	} {
		t.Setenv(key, value)
	}

	v := viper.New()
	BindModelEnv(v)
	host, err := LoadModelHost(v, zerolog.Nop())
	if err != nil {
		t.Fatalf("env-only 装配失败: %v", err)
	}
	if host == nil {
		t.Fatal("MODEL_ENABLED=true 时宿主不得为 nil")
	}
	if host.Serving().DeterminismSeed != 7 {
		t.Fatalf("determinism_seed 未从 env 读到，得到 %d", host.Serving().DeterminismSeed)
	}
}

// modelTestInput 是模型测试共用的推理输入（升序票池 + UTC 秒级时点）。
func modelTestInput() coremodel.Input {
	return coremodel.Input{
		AsOf:    "2026-12-08T00:00:00Z",
		Symbols: []string{"000001.SZ", "600000.SH"},
	}
}
