package model_test

// host_test.go 是推理宿主的行为判据（设计 §10 T4 行 + 裁决 D-5）。
//
// 每条用例只回答一个问题，且都能被「改坏」的代码变红：
//
//	TestModelUnavailableFallsBackToBaseline   —— 模型族未接时回确定性基线
//	TestNoSilentKeepLastOutput                —— 回退不得沿用上一次的输出（D-5 的核心）
//	TestInferenceFailureDoesNotFakeSuccess    —— 推理失败不得被记成模型路径
//	TestRejectPolicyProducesNothing           —— 拒绝 = 不产出，而不是悄悄回基线
//	TestDriftUsesOnDriftAction                —— 超差走 on_drift（不是 on_unavailable）
//	TestDriftCheckFailureIsFailClosed         —— 判不了同样回退，不当成通过
//	TestLastKnownGoodNeedsExplicitAnchor      —— last_known_good 必须有匹配的版本锚
//	TestBaselineIsDeterministic               —— 同输入两次逐字相等
//	TestDecisionDigestDistinguishesPaths      —— 指纹区分「模型」与「回退」
//	TestInputValidation                       —— 输入形状逐项拒
//	TestNewHostRejects*                       —— 装配判据（制品 / 策略 / plugin 格式）

import (
	"context"
	"errors"
	"strings"
	"testing"

	contractsmodel "github.com/ruoxizhnya/tellurion-contracts/model"

	"tellurion/pkg/model"
)

// ─── 夹具 ──────────────────────────────────────────────────────────────

const (
	testArtifactID    = "0123456789abcdef0123456789abcdef"
	testCalibrationID = "fedcba9876543210fedcba9876543210"
	testPolicyID      = "00112233445566778899aabbccddeeff"
	testDefinitionHex = "1111111111111111111111111111111111111111111111111111111111111111"
)

// testArtifact 构造一份形状合法的制品引用；format 可换成非法值做反例。
func testArtifact(t *testing.T, format string) contractsmodel.ModelArtifactRef {
	t.Helper()
	ref := contractsmodel.ModelArtifactRef{
		ArtifactID:     testArtifactID,
		DefinitionHash: testDefinitionHex,
		ModelFamily:    contractsmodel.FamilyRouter,
		CodeRef:        "codesrc://tellurion/router",
		WeightsRef:     "weights://run/2026-12-08/router",
		Format:         format,
		TrainDataRef:   "dataset://pit/snapshot-2026-12-01",
		TrainedAt:      "2026-12-01T00:00:00Z",
	}
	hash, err := ref.ComputeArtifactHash()
	if err != nil {
		t.Fatalf("计算制品指纹失败: %v", err)
	}
	ref.ArtifactHash = hash
	if err := ref.Validate(); err != nil {
		t.Fatalf("夹具制品不合法: %v", err)
	}
	return ref
}

// testPolicy 构造一份回退策略（三个去向都可指定）。
func testPolicy(t *testing.T, onUnavailable, onDrift string) contractsmodel.FallbackPolicy {
	t.Helper()
	policy := contractsmodel.FallbackPolicy{
		PolicyID:      testPolicyID,
		OnUnavailable: onUnavailable,
		OnDrift:       onDrift,
		OnRetrainFail: contractsmodel.FallbackBaseline,
	}
	hash, err := policy.ComputeContentHash()
	if err != nil {
		t.Fatalf("计算策略指纹失败: %v", err)
	}
	policy.ContentHash = hash
	if err := policy.Validate(); err != nil {
		t.Fatalf("夹具策略不合法: %v", err)
	}
	return policy
}

// testServing 构造指向给定制品与策略的服务配置。
func testServing(t *testing.T, artifactHash string, policy contractsmodel.FallbackPolicy) contractsmodel.ServingConfig {
	t.Helper()
	cfg := contractsmodel.ServingConfig{
		ArtifactHash:      artifactHash,
		CalibrationID:     testCalibrationID,
		FallbackPolicyRef: "model-fallback://" + policy.PolicyID + "/" + policy.ContentHash,
		DeterminismSeed:   20261208,
	}
	id, err := cfg.ComputeServingID()
	if err != nil {
		t.Fatalf("计算服务身份失败: %v", err)
	}
	cfg.ServingID = id
	if err := cfg.Validate(); err != nil {
		t.Fatalf("夹具服务配置不合法: %v", err)
	}
	return cfg
}

// testInput 是两条票池的推理输入（升序）。
func testInput() model.Input {
	return model.Input{
		AsOf:    "2026-12-08T00:00:00Z",
		Symbols: []string{"000001.SZ", "600000.SH"},
	}
}

// newHost 组装一份「模型族未接」的宿主（最常见形态：M4 T4 落地时的生产状态）。
func newHost(t *testing.T, policy contractsmodel.FallbackPolicy, mutate func(*model.Config)) *model.Host {
	t.Helper()
	artifact := testArtifact(t, "purego")
	cfg := model.Config{
		Artifact: artifact,
		Serving:  testServing(t, artifact.ArtifactHash, policy),
		Policy:   policy,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	host, err := model.NewHost(cfg)
	if err != nil {
		t.Fatalf("构造宿主失败: %v", err)
	}
	return host
}

// scriptedPredictor 是「前 n 次成功、之后报错」的推理器替身。
type scriptedPredictor struct {
	artifactHash string
	score        float64
	failFromCall int
	calls        int
}

func (p *scriptedPredictor) ArtifactHash() string { return p.artifactHash }

func (p *scriptedPredictor) Predict(_ context.Context, in model.Input) (model.Output, error) {
	p.calls++
	if p.calls >= p.failFromCall {
		return model.Output{}, errors.New("权重文件缺失")
	}
	scores := make(map[string]float64, len(in.Symbols))
	for _, symbol := range in.Symbols {
		scores[symbol] = p.score
	}
	return model.Output{Scores: scores}, nil
}

// driftValidator 是超差判定替身：reason/err 由用例指定。
type driftValidator struct {
	reason string
	err    error
}

func (v driftValidator) Check(context.Context, model.Input, model.Output) (string, error) {
	return v.reason, v.err
}

// ─── 回退语义 ──────────────────────────────────────────────────────────

// TestModelUnavailableFallsBackToBaseline：模型族未接（Predictor == nil）必须回确定性基线，
// 且原因 / 动作如实可指认 —— 不许把它说成「模型给了分」。
func TestModelUnavailableFallsBackToBaseline(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	host := newHost(t, policy, nil)

	decision, err := host.Decide(context.Background(), testInput())
	if err != nil {
		t.Fatalf("模型不可用不是错误（应回基线）: %v", err)
	}
	if decision.Path != model.PathFallback {
		t.Fatalf("path=%q，期望 %q（模型族未接）", decision.Path, model.PathFallback)
	}
	if decision.Cause != model.CauseModelUnavailable {
		t.Fatalf("cause=%q，期望 %q", decision.Cause, model.CauseModelUnavailable)
	}
	if decision.Action != contractsmodel.FallbackBaseline {
		t.Fatalf("action=%q，期望 %q", decision.Action, contractsmodel.FallbackBaseline)
	}
	if strings.TrimSpace(decision.Reason) == "" {
		t.Fatal("回退必须写明原因（留痕）")
	}

	want, err := (model.Baseline{}).Predict(context.Background(), testInput())
	if err != nil {
		t.Fatalf("基线推理失败: %v", err)
	}
	for symbol, score := range want.Scores {
		if decision.Output.Scores[symbol] != score {
			t.Fatalf("%s 的基线分数=%v，期望 %v", symbol, decision.Output.Scores[symbol], score)
		}
	}
	if len(decision.Output.Scores) != len(want.Scores) {
		t.Fatalf("基线分数条数=%d，期望 %d", len(decision.Output.Scores), len(want.Scores))
	}
}

// TestNoSilentKeepLastOutput 是 D-5 的核心判据：模型成功一次之后失败，
// 第二次结论**不得**沿用上一次的分数（那等于编造），必须是基线。
func TestNoSilentKeepLastOutput(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	predictor := &scriptedPredictor{
		artifactHash: testArtifact(t, "purego").ArtifactHash,
		score:        0.25,
		failFromCall: 2, // 第 1 次成功，第 2 次报错
	}
	host := newHost(t, policy, func(cfg *model.Config) {
		cfg.Artifact = testArtifact(t, "purego")
		cfg.Predictor = predictor
		cfg.Serving = testServing(t, cfg.Artifact.ArtifactHash, policy)
	})

	first, err := host.Decide(context.Background(), testInput())
	if err != nil {
		t.Fatalf("第一次推理应成功: %v", err)
	}
	if first.Path != model.PathModel {
		t.Fatalf("第一次 path=%q，期望 %q", first.Path, model.PathModel)
	}
	if first.Output.Scores["000001.SZ"] != 0.25 {
		t.Fatalf("第一次分数=%v，期望 0.25（模型原始分数）", first.Output.Scores["000001.SZ"])
	}

	second, err := host.Decide(context.Background(), testInput())
	if err != nil {
		t.Fatalf("第二次推理失败应回基线而不是返回 error: %v", err)
	}
	if !second.Fallback() {
		t.Fatal("第二次推理失败却仍然标成模型路径 —— 那就是「失败伪造成功」")
	}
	if second.Cause != model.CauseInferenceError {
		t.Fatalf("cause=%q，期望 %q", second.Cause, model.CauseInferenceError)
	}
	for symbol, score := range second.Output.Scores {
		if score == 0.25 {
			t.Fatalf("%s 回退后仍拿到上一次的模型分数 0.25 —— 这就是「静默保持上次输出」", symbol)
		}
	}

	firstDigest, err := first.Digest()
	if err != nil {
		t.Fatalf("第一次指纹失败: %v", err)
	}
	secondDigest, err := second.Digest()
	if err != nil {
		t.Fatalf("第二次指纹失败: %v", err)
	}
	if firstDigest == secondDigest {
		t.Fatal("回退结论与模型结论的指纹相同 —— 留痕无法区分「跑了模型」与「回了基线」")
	}
}

// TestInferenceFailureDoesNotFakeSuccess：推理器一直报错时，结论必须是回退，
// 且不得出现空分数以外的任何「看起来像成功」的形状。
func TestInferenceFailureDoesNotFakeSuccess(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	predictor := &scriptedPredictor{
		artifactHash: testArtifact(t, "purego").ArtifactHash,
		score:        0.5,
		failFromCall: 1,
	}
	host := newHost(t, policy, func(cfg *model.Config) {
		cfg.Artifact = testArtifact(t, "purego")
		cfg.Predictor = predictor
		cfg.Serving = testServing(t, cfg.Artifact.ArtifactHash, policy)
	})

	decision, err := host.Decide(context.Background(), testInput())
	if err != nil {
		t.Fatalf("推理失败应回基线（不是返回 error）: %v", err)
	}
	if decision.Path == model.PathModel {
		t.Fatal("推理失败被记成模型路径 —— 日循环会据此伪造成功")
	}
	if !decision.Produced() {
		t.Fatal("回退到基线却没有分数：基线永远可执行，空分数说明回退没真的发生")
	}
	if decision.Output.Scores["600000.SH"] != 1 {
		t.Fatalf("回退分数=%v，期望基线 1", decision.Output.Scores["600000.SH"])
	}
}

// TestRejectPolicyProducesNothing：策略要求 reject 时不得产出分数，
// 也不得偷偷换成基线（那是「改策略」）。
func TestRejectPolicyProducesNothing(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackReject, contractsmodel.FallbackBaseline)
	host := newHost(t, policy, nil)

	decision, err := host.Decide(context.Background(), testInput())
	if !errors.Is(err, model.ErrRejected) {
		t.Fatalf("期望 ErrRejected，得到 %v", err)
	}
	if decision.Produced() {
		t.Fatalf("reject 策略下仍产出了 %d 条分数 —— 拒绝必须是「不产出」", len(decision.Output.Scores))
	}
	if decision.Action != contractsmodel.FallbackReject {
		t.Fatalf("action=%q，期望 %q", decision.Action, contractsmodel.FallbackReject)
	}
}

// TestDriftUsesOnDriftAction：超差必须走 on_drift。夹具把 on_drift 设成 reject，
// 于是「走了 on_unavailable 的 baseline」会立刻以「没有 error」暴露出来。
func TestDriftUsesOnDriftAction(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackReject)
	predictor := &scriptedPredictor{
		artifactHash: testArtifact(t, "purego").ArtifactHash,
		score:        0.75,
		failFromCall: 99,
	}
	host := newHost(t, policy, func(cfg *model.Config) {
		cfg.Artifact = testArtifact(t, "purego")
		cfg.Predictor = predictor
		cfg.Serving = testServing(t, cfg.Artifact.ArtifactHash, policy)
		cfg.Validator = driftValidator{reason: "滚动 IC 跌破容差"}
	})

	decision, err := host.Decide(context.Background(), testInput())
	if !errors.Is(err, model.ErrRejected) {
		t.Fatalf("超差应走 on_drift=reject，得到 %v（若为 nil 说明走了 on_unavailable=baseline）", err)
	}
	if decision.Cause != model.CauseDriftExceeded {
		t.Fatalf("cause=%q，期望 %q", decision.Cause, model.CauseDriftExceeded)
	}
	if !strings.Contains(decision.Reason, "滚动 IC") {
		t.Fatalf("回退理由丢失了判定器给的原因：%q", decision.Reason)
	}
}

// TestDriftCheckFailureIsFailClosed：判定器报错 = 判不了 ⇒ 回基线（不是放行）。
func TestDriftCheckFailureIsFailClosed(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	predictor := &scriptedPredictor{
		artifactHash: testArtifact(t, "purego").ArtifactHash,
		score:        0.75,
		failFromCall: 99,
	}
	host := newHost(t, policy, func(cfg *model.Config) {
		cfg.Artifact = testArtifact(t, "purego")
		cfg.Predictor = predictor
		cfg.Serving = testServing(t, cfg.Artifact.ArtifactHash, policy)
		cfg.Validator = driftValidator{err: errors.New("指标序列读不到")}
	})

	decision, err := host.Decide(context.Background(), testInput())
	if err != nil {
		t.Fatalf("判定不可用应回基线而不是报错: %v", err)
	}
	if decision.Path != model.PathFallback || decision.Cause != model.CauseDriftExceeded {
		t.Fatalf("path/cause=%q/%q，期望 fallback/drift_exceeded", decision.Path, decision.Cause)
	}
	if decision.Output.Scores["000001.SZ"] != 1 {
		t.Fatalf("回退分数=%v，期望基线 1（判不了不得放行模型分数 0.75）",
			decision.Output.Scores["000001.SZ"])
	}
}

// TestLastKnownGoodNeedsExplicitAnchor：`last_known_good:<hash>` 只在版本锚
// 逐字匹配时交付；否则不可交付（不退化、不沿用上次）。
func TestLastKnownGoodNeedsExplicitAnchor(t *testing.T) {
	t.Parallel()

	anchor := strings.Repeat("ab", 32)
	policy := testPolicy(t, contractsmodel.FallbackLastKnownGoodPrefix+anchor, contractsmodel.FallbackBaseline)
	snapshotOut := model.Output{Scores: map[string]float64{
		"000001.SZ": 0.4,
		"600000.SH": 0.6,
	}}

	t.Run("锚匹配时交付登记的快照", func(t *testing.T) {
		host := newHost(t, policy, func(cfg *model.Config) {
			cfg.LastKnownGood = &model.LastKnownGood{ArtifactHash: anchor, Output: snapshotOut}
		})
		decision, err := host.Decide(context.Background(), testInput())
		if err != nil {
			t.Fatalf("锚匹配应可交付: %v", err)
		}
		if decision.Action != contractsmodel.FallbackLastKnownGoodPrefix+anchor {
			t.Fatalf("action=%q，期望 last_known_good:%s", decision.Action, anchor)
		}
		if decision.Output.Scores["600000.SH"] != 0.6 {
			t.Fatalf("交付的快照分数=%v，期望 0.6", decision.Output.Scores["600000.SH"])
		}
	})

	t.Run("没有登记时不可交付", func(t *testing.T) {
		host := newHost(t, policy, nil)
		decision, err := host.Decide(context.Background(), testInput())
		if !errors.Is(err, model.ErrFallbackUndeliverable) {
			t.Fatalf("期望 ErrFallbackUndeliverable，得到 %v", err)
		}
		if decision.Produced() {
			t.Fatal("不可交付却产出了分数 —— 那是拿别的交付物冒充版本锚")
		}
	})

	t.Run("锚不匹配时不可交付", func(t *testing.T) {
		host := newHost(t, policy, func(cfg *model.Config) {
			cfg.LastKnownGood = &model.LastKnownGood{
				ArtifactHash: strings.Repeat("cd", 32),
				Output:       snapshotOut,
			}
		})
		if _, err := host.Decide(context.Background(), testInput()); !errors.Is(err, model.ErrFallbackUndeliverable) {
			t.Fatalf("期望 ErrFallbackUndeliverable，得到 %v", err)
		}
	})
}

// ─── 确定性 ────────────────────────────────────────────────────────────

// TestBaselineIsDeterministic：同输入两次逐字相等（足迹到指纹）。
func TestBaselineIsDeterministic(t *testing.T) {
	t.Parallel()

	baseline := model.Baseline{}
	in := testInput()
	first, err := baseline.Predict(context.Background(), in)
	if err != nil {
		t.Fatalf("基线推理失败: %v", err)
	}
	second, err := baseline.Predict(context.Background(), in)
	if err != nil {
		t.Fatalf("基线推理失败: %v", err)
	}
	firstBytes, err := first.CanonicalBytes()
	if err != nil {
		t.Fatalf("第一次 canonical 失败: %v", err)
	}
	secondBytes, err := second.CanonicalBytes()
	if err != nil {
		t.Fatalf("第二次 canonical 失败: %v", err)
	}
	if string(firstBytes) != string(secondBytes) {
		t.Fatalf("同输入两次字节不等：\n%s\n%s", firstBytes, secondBytes)
	}
	firstDigest, err := first.Digest()
	if err != nil {
		t.Fatalf("第一次指纹失败: %v", err)
	}
	secondDigest, err := second.Digest()
	if err != nil {
		t.Fatalf("第二次指纹失败: %v", err)
	}
	if firstDigest != secondDigest {
		t.Fatalf("同输入两次指纹不等：%s vs %s", firstDigest, secondDigest)
	}
	for symbol, score := range first.Scores {
		if score != 1 {
			t.Fatalf("%s 的基线分数=%v，期望等权 1", symbol, score)
		}
	}
}

// TestHostDecisionIsDeterministic：宿主结论（含回退）两次逐字相等。
func TestHostDecisionIsDeterministic(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	host := newHost(t, policy, nil)

	first, err := host.Decide(context.Background(), testInput())
	if err != nil {
		t.Fatalf("第一次推理失败: %v", err)
	}
	second, err := host.Decide(context.Background(), testInput())
	if err != nil {
		t.Fatalf("第二次推理失败: %v", err)
	}
	firstBytes, err := first.CanonicalBytes()
	if err != nil {
		t.Fatalf("第一次 canonical 失败: %v", err)
	}
	secondBytes, err := second.CanonicalBytes()
	if err != nil {
		t.Fatalf("第二次 canonical 失败: %v", err)
	}
	if string(firstBytes) != string(secondBytes) {
		t.Fatalf("同输入两次结论字节不等：\n%s\n%s", firstBytes, secondBytes)
	}
}

// TestDecisionDigestDistinguishesPaths：只改 path 一个字段，指纹必须变
// （否则「留痕」就是一句空话）。
func TestDecisionDigestDistinguishesPaths(t *testing.T) {
	t.Parallel()

	out := model.Output{Scores: map[string]float64{"000001.SZ": 1}}
	asModel := model.Decision{Path: model.PathModel, ArtifactHash: strings.Repeat("ab", 32), Output: out}
	asFallback := model.Decision{Path: model.PathFallback, Cause: model.CauseModelUnavailable,
		Action: contractsmodel.FallbackBaseline, ArtifactHash: strings.Repeat("ab", 32), Output: out,
		Reason: "模型族未接"}

	modelDigest, err := asModel.Digest()
	if err != nil {
		t.Fatalf("模型结论指纹失败: %v", err)
	}
	fallbackDigest, err := asFallback.Digest()
	if err != nil {
		t.Fatalf("回退结论指纹失败: %v", err)
	}
	if modelDigest == fallbackDigest {
		t.Fatal("path 不同却指纹相同 —— 无法从指纹分辨「跑了模型」与「回了基线」")
	}
}

// ─── 输入形状 ──────────────────────────────────────────────────────────

// TestInputValidation 逐项钉住输入判据（时点 → 票池 → 特征）。
func TestInputValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   model.Input
	}{
		{"时点缺失", model.Input{Symbols: []string{"A"}}},
		{"时点带偏移", model.Input{AsOf: "2026-12-08T08:00:00+08:00", Symbols: []string{"A"}}},
		{"时点带小数秒", model.Input{AsOf: "2026-12-08T00:00:00.5Z", Symbols: []string{"A"}}},
		{"票池为空", model.Input{AsOf: "2026-12-08T00:00:00Z"}},
		{"票池未排序", model.Input{AsOf: "2026-12-08T00:00:00Z", Symbols: []string{"600000.SH", "000001.SZ"}}},
		{"票池重复", model.Input{AsOf: "2026-12-08T00:00:00Z", Symbols: []string{"A", "A"}}},
		{"特征含票池外标的", model.Input{
			AsOf:     "2026-12-08T00:00:00Z",
			Symbols:  []string{"A"},
			Features: map[string]map[string]float64{"B": {"mom": 1}},
		}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.in.Validate(); !errors.Is(err, model.ErrInvalidInput) {
				t.Fatalf("期望 ErrInvalidInput，得到 %v", err)
			}
			policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
			host := newHost(t, policy, nil)
			if _, err := host.Decide(context.Background(), tc.in); err == nil {
				t.Fatal("非法输入不得产生结论（连回退也不行：票池为空时基线无从落笔）")
			}
		})
	}
}

// ─── 装配判据 ──────────────────────────────────────────────────────────

// TestNewHostRejectsPluginArtifactFormat 是「不做 plugin.Open」的形状判据：
// 制品格式含 plugin 的装配直接拒（设计 §1.2 红线）。
func TestNewHostRejectsPluginArtifactFormat(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	artifact := testArtifact(t, "purego")
	cfg := model.Config{
		Artifact: artifact,
		Serving:  testServing(t, artifact.ArtifactHash, policy),
		Policy:   policy,
	}
	// 只改 format 不改指纹：契约的 Validate 会先撞上「指纹不匹配」，所以这里把
	// 指纹同步重算，确保拦下它的是 format 判据本身而不是指纹判据。
	cfg.Artifact.Format = "nativeplugin"
	hash, err := cfg.Artifact.ComputeArtifactHash()
	if err != nil {
		t.Fatalf("计算指纹失败: %v", err)
	}
	cfg.Artifact.ArtifactHash = hash
	cfg.Serving = testServing(t, cfg.Artifact.ArtifactHash, policy)

	if _, err := model.NewHost(cfg); err == nil {
		t.Fatal("format 含 plugin 的制品被放行 —— 推理路径可能引入插件加载")
	} else if !strings.Contains(err.Error(), "plugin") {
		t.Fatalf("拒绝理由未点名 plugin：%v", err)
	}
}

// TestNewHostRejectsPolicyMismatch：服务配置引用的策略必须就是装载的那一份。
func TestNewHostRejectsPolicyMismatch(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	other := testPolicy(t, contractsmodel.FallbackReject, contractsmodel.FallbackReject)
	artifact := testArtifact(t, "purego")
	cfg := model.Config{
		Artifact: artifact,
		Serving:  testServing(t, artifact.ArtifactHash, other), // 指向另一份策略
		Policy:   policy,
	}
	if _, err := model.NewHost(cfg); !errors.Is(err, model.ErrPolicyMismatch) {
		t.Fatalf("期望 ErrPolicyMismatch，得到 %v", err)
	}
}

// TestNewHostRejectsArtifactMismatch：推理器必须服务上线的那份制品。
func TestNewHostRejectsArtifactMismatch(t *testing.T) {
	t.Parallel()

	policy := testPolicy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	artifact := testArtifact(t, "purego")
	cfg := model.Config{
		Artifact:  artifact,
		Serving:   testServing(t, artifact.ArtifactHash, policy),
		Policy:    policy,
		Predictor: &scriptedPredictor{artifactHash: strings.Repeat("ef", 32), score: 1, failFromCall: 99},
	}
	if _, err := model.NewHost(cfg); !errors.Is(err, model.ErrArtifactMismatch) {
		t.Fatalf("期望 ErrArtifactMismatch，得到 %v", err)
	}
}
