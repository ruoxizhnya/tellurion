package router

import (
	"errors"
	"math"
	"testing"
)

func TestRuntimeProduceIsDeterministic(t *testing.T) {
	t.Parallel()

	runtime, err := NewRuntime(fixtureArtifact(t))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	first, err := runtime.Produce("bull|low")
	if err != nil {
		t.Fatalf("Produce: %v", err)
	}
	second, err := runtime.Produce("bull|low")
	if err != nil {
		t.Fatalf("Produce again: %v", err)
	}
	if first.RawBlend.Digest != second.RawBlend.Digest {
		t.Fatalf("同一输入两次融合摘要不一致: %s != %s", first.RawBlend.Digest, second.RawBlend.Digest)
	}
	if first.PostProcess.Blend.Digest != second.PostProcess.Blend.Digest {
		t.Fatalf("同一输入两次后处理摘要不一致: %s != %s",
			first.PostProcess.Blend.Digest, second.PostProcess.Blend.Digest)
	}
	if first.ModelDigest == "" || first.ModelDigest != second.ModelDigest {
		t.Fatalf("模型摘要缺失或不稳定: %q / %q", first.ModelDigest, second.ModelDigest)
	}
}

func TestRuntimeProduceUnknownStateIsRefused(t *testing.T) {
	t.Parallel()

	runtime, err := NewRuntime(fixtureArtifact(t))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	if _, err := runtime.Produce("bear|high"); !errors.Is(err, ErrUnknownState) {
		t.Fatalf("未覆盖状态应报 ErrUnknownState，得到 %v", err)
	}
}

func TestRuntimeProducePostProcessOrderAndWeights(t *testing.T) {
	t.Parallel()

	runtime, err := NewRuntime(fixtureArtifact(t))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	candidate, err := runtime.Produce("bull|low")
	if err != nil {
		t.Fatalf("Produce: %v", err)
	}

	// 这组数字把「cap 在 round 前」钉死：cap→round 得 0.6/0.4；
	// 若顺序反过来（round→cap）会得到 0.5/0.5 再归一成 0.5556/0.4444。
	alpha, ok := candidate.PostProcess.Blend.WeightOf("alpha")
	if !ok {
		t.Fatal("alpha 不在融合结果里")
	}
	beta, ok := candidate.PostProcess.Blend.WeightOf("beta")
	if !ok {
		t.Fatal("beta 不在融合结果里")
	}
	if math.Abs(alpha-0.6) > 1e-12 || math.Abs(beta-0.4) > 1e-12 {
		t.Fatalf("后处理权重不符（cap→round 顺序被破坏？）: alpha=%.17g beta=%.17g", alpha, beta)
	}
	if len(candidate.PostProcess.Breaches) == 0 || candidate.PostProcess.Breaches[0] != "alpha" {
		t.Fatalf("再归一后仍超上限的策略必须被点名，得到 %v", candidate.PostProcess.Breaches)
	}
}

func TestRuntimeArtifactIsCopied(t *testing.T) {
	t.Parallel()

	runtime, err := NewRuntime(fixtureArtifact(t))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	artifact := runtime.Artifact()
	entry := artifact.States["bull|low"]
	entry.Probabilities["alpha"] = 0
	artifact.States["bull|low"] = entry

	candidate, err := runtime.Produce("bull|low")
	if err != nil {
		t.Fatalf("Produce: %v", err)
	}
	if candidate.Probabilities["alpha"] != 0.62 {
		t.Fatalf("调用方改 Artifact() 返回值不得影响运行时: %v", candidate.Probabilities["alpha"])
	}
}

func TestRuntimeNilIsNotConfigured(t *testing.T) {
	t.Parallel()

	var runtime *Runtime
	if _, err := runtime.Produce("bull|low"); !errors.Is(err, ErrModelNotConfigured) {
		t.Fatalf("nil runtime 应报未装配，得到 %v", err)
	}
	if runtime.ArtifactDigest() != "" {
		t.Fatal("nil runtime 的摘要必须为空")
	}
}
