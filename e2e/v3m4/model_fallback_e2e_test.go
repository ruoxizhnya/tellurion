// Package v3m4 是 V3.0 M4 的端到端用例：把「模型不可用 ⇒ 回确定性基线」这条回退语义
// 串成一条可复现的进程内链路，并把四条边界钉成事实。
//
// 设计依据：`tellurion-docs:docs/design/v3-0-m4-implementation-design.md` §8.3 / §9 /
// §10 T6 行 / §11 出口 4 条，裁决 D-5 / D-7。
//
// ─── 本包钉住什么 ──────────────────────────────────────────────────
//
// 模型族未接（`Predictor == nil`，即 M4 落地时的生产状态）时，宿主必须给出**确定性基线**
// 而不是「上一次的输出 / 0 / 默认值」，并且三条出口互斥、可指认：
//
//  1. 不可用 ⇒ `PathFallback` + `Action=baseline`，输出与 `Baseline{}.Predict` 逐字相等；
//  2. 同输入两次 ⇒ `Output` / `Decision` 的 canonical 字节与 digest 逐字相等；
//  3. `on_unavailable=reject` ⇒ `ErrRejected` 且**不产出**任何分数（无假的模型输出）；
//  4. `unavailable` / `inconclusive` 的评估结论**不得**被当作 `passed`（读不到 ≠ 通过）；
//  5. `event_kernel` 已注册但未获权威（模型路径一致不构成「事件权威已验证」）。
//
// ─── 为什么是一个「能跑到模型路径」的替身 ─────────────────────────
//
// 第 1 条是负结论。只有本包**也能**走到 `PathModel`（`TestV3M4ModelPathIsDistinguishableFromBaseline`
// 的正例 + 反证腿），第 1 条才不是「夹具永远只回退」的空断言。
//
// ─── 不重复的边界 ─────────────────────────────────────────────────
//
// 装配判据（制品 / 策略 / 服务配置 / plugin 格式）与各条回退分支已由 `pkg/model/host_test.go`
// 覆盖；引擎 / 日循环的接线（run 起点判一次、拒绝即 run 失败 / 503）由
// `pkg/backtest/model_decider_test.go` / `cmd/paperday/model_test.go` 与
// `internal/repoguard/model_inference_boundary_test.go` 覆盖。本包只验端到端语义，
// 零 DB、零网络、零新依赖。
package v3m4

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	contractsmodel "github.com/ruoxizhnya/tellurion-contracts/model"

	"tellurion/pkg/backtest"
	"tellurion/pkg/event"
	coremodel "tellurion/pkg/model"
)

// ── 链的固定输入（全部字面量：同输入两次 ⇒ 同字节）─────────────────

const (
	v3m4ArtifactID    = "0123456789abcdef0123456789abcdef"
	v3m4CalibrationID = "fedcba9876543210fedcba9876543210"
	v3m4PolicyID      = "00112233445566778899aabbccddeeff"
	v3m4DefinitionHex = "1111111111111111111111111111111111111111111111111111111111111111"
	v3m4ArtifactHash  = "2222222222222222222222222222222222222222222222222222222222222222"

	v3m4BaselineRef = "core://runs/run-baseline/result@2026-12-08T00:00:00Z"
	v3m4ProtocolRef = "orchestration://run/research_protocols/protocol-2026-12-01"
)

// v3m4Input 是本次推理的固定输入（时点 UTC 秒级；票池升序且去重）。
func v3m4Input() coremodel.Input {
	return coremodel.Input{
		AsOf:    "2026-12-08T00:00:00Z",
		Symbols: []string{"000001.SZ", "600000.SH", "600519.SH"},
	}
}

// ── 装配 helper（字段集与 pkg/model 的生产装配同源）────────────────

// v3m4Artifact 构造一份形状合法的制品引用（`format=purego`，设计 §1.2 红线内）。
func v3m4Artifact(t *testing.T) contractsmodel.ModelArtifactRef {
	t.Helper()
	ref := contractsmodel.ModelArtifactRef{
		ArtifactID:     v3m4ArtifactID,
		DefinitionHash: v3m4DefinitionHex,
		ModelFamily:    contractsmodel.FamilyRouter,
		CodeRef:        "codesrc://tellurion/router",
		WeightsRef:     "weights://run/2026-12-08/router",
		Format:         "purego",
		TrainDataRef:   "dataset://pit/snapshot-2026-12-01",
		TrainedAt:      "2026-12-01T00:00:00Z",
	}
	hash, err := ref.ComputeArtifactHash()
	require.NoError(t, err)
	ref.ArtifactHash = hash
	require.NoError(t, ref.Validate())
	return ref
}

// v3m4Policy 构造一份回退策略（三个去向显式写全，不留空串编码）。
func v3m4Policy(t *testing.T, onUnavailable, onDrift string) contractsmodel.FallbackPolicy {
	t.Helper()
	policy := contractsmodel.FallbackPolicy{
		PolicyID:      v3m4PolicyID,
		OnUnavailable: onUnavailable,
		OnDrift:       onDrift,
		OnRetrainFail: contractsmodel.FallbackBaseline,
	}
	hash, err := policy.ComputeContentHash()
	require.NoError(t, err)
	policy.ContentHash = hash
	require.NoError(t, policy.Validate())
	return policy
}

// v3m4Serving 构造指向给定制品与策略的服务配置。
func v3m4Serving(t *testing.T, artifactHash string, policy contractsmodel.FallbackPolicy) contractsmodel.ServingConfig {
	t.Helper()
	cfg := contractsmodel.ServingConfig{
		ArtifactHash:      artifactHash,
		CalibrationID:     v3m4CalibrationID,
		FallbackPolicyRef: "model-fallback://" + policy.PolicyID + "/" + policy.ContentHash,
		DeterminismSeed:   20261208,
	}
	id, err := cfg.ComputeServingID()
	require.NoError(t, err)
	cfg.ServingID = id
	require.NoError(t, cfg.Validate())
	return cfg
}

// v3m4Host 组装宿主：默认是「模型族未接」（`Predictor == nil`）的生产形态，
// `mutate` 用于把替身推理器接上（正例腿）。
func v3m4Host(t *testing.T, policy contractsmodel.FallbackPolicy, mutate func(*coremodel.Config)) *coremodel.Host {
	t.Helper()
	artifact := v3m4Artifact(t)
	cfg := coremodel.Config{
		Artifact: artifact,
		Serving:  v3m4Serving(t, artifact.ArtifactHash, policy),
		Policy:   policy,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	host, err := coremodel.NewHost(cfg)
	require.NoError(t, err)
	return host
}

// v3m4StubPredictor 是「模型族已接」的替身（常量分数），只用于正例腿：
// 证明本包的夹具能走到 `PathModel`，从而让「不可用 ⇒ fallback」不是空断言。
type v3m4StubPredictor struct {
	artifactHash string
	score        float64
}

// ArtifactHash 返回上线制品身份（`NewHost` 用它钉死推理器）。
func (p v3m4StubPredictor) ArtifactHash() string { return p.artifactHash }

// Predict 对票池逐标的给同一个常量分数（确定性，不读时钟 / 随机）。
func (p v3m4StubPredictor) Predict(_ context.Context, in coremodel.Input) (coremodel.Output, error) {
	scores := make(map[string]float64, len(in.Symbols))
	for _, symbol := range in.Symbols {
		scores[symbol] = p.score
	}
	return coremodel.Output{Scores: scores}, nil
}

// ── 判据 1：模型不可用 ⇒ 回确定性基线（不是 0、不是上次值）────────────

// TestV3M4ModelUnavailableFallsBackToBaseline 钉住 D-5 的主路径：
// `Predictor == nil` ⇒ `PathFallback` + `CauseModelUnavailable` + `Action=baseline`，
// 且实际产出与 `Baseline{}.Predict` **逐字相等**。
func TestV3M4ModelUnavailableFallsBackToBaseline(t *testing.T) {
	policy := v3m4Policy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	host := v3m4Host(t, policy, nil)
	in := v3m4Input()

	decision, err := host.Decide(context.Background(), in)
	require.NoError(t, err, "模型不可用不是错误：失败回基线是正常路径")

	assert.Equal(t, coremodel.PathFallback, decision.Path, "模型族未接却标成模型路径 —— 那就是伪造成功")
	assert.Equal(t, coremodel.CauseModelUnavailable, decision.Cause)
	assert.Equal(t, contractsmodel.FallbackBaseline, decision.Action)
	assert.NotEmpty(t, strings.TrimSpace(decision.Reason), "回退必须写明原因（留痕）")

	// 逐字相等：与基线在同一输入上的产物比 canonical 字节，不是「数值大致相等」。
	want, err := (coremodel.Baseline{}).Predict(context.Background(), in)
	require.NoError(t, err, "基线必须永远可执行")
	wantBytes, err := want.CanonicalBytes()
	require.NoError(t, err)
	gotBytes, err := decision.Output.CanonicalBytes()
	require.NoError(t, err)
	assert.Equal(t, string(wantBytes), string(gotBytes),
		"回退产出必须与 Baseline{} 逐字相等：换一个「看起来像基线」的分数就是编造")

	// 不是 0、不是上次值：基线是等权 1，条数与票池一致。
	require.Len(t, decision.Output.Scores, len(in.Symbols))
	for symbol, score := range decision.Output.Scores {
		assert.Equal(t, 1.0, score, "%s 的回退分数必须是基线等权 1（0 是「没数据」伪装成「指标为零」）", symbol)
	}
	assert.NotEqual(t, 0.0, decision.Output.Scores[in.Symbols[0]],
		"回退不得用 0 顶替模型输出")
}

// ── 判据 2：同输入两次逐字相等（含独立装配）──────────────────────

// TestV3M4DecisionIsByteIdenticalAcrossTwoRuns 钉住确定性：同一 `Input` 连续两次
// `Decide` 的 `Output` / `Decision` canonical 字节与 digest 逐字相等；另用**独立装配**
// 的第二个宿主再跑一次，证明结论不依赖任何实例内可变状态。
func TestV3M4DecisionIsByteIdenticalAcrossTwoRuns(t *testing.T) {
	policy := v3m4Policy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	host := v3m4Host(t, policy, nil)
	fresh := v3m4Host(t, policy, nil) // 同配置的第二次装配
	in := v3m4Input()

	first, err := host.Decide(context.Background(), in)
	require.NoError(t, err)
	second, err := host.Decide(context.Background(), in)
	require.NoError(t, err)
	third, err := fresh.Decide(context.Background(), in)
	require.NoError(t, err)

	for i, pair := range []struct {
		name string
		got  coremodel.Decision
	}{
		{"同一宿主第二次", second},
		{"独立装配的宿主", third},
	} {
		gotOut, err := pair.got.Output.CanonicalBytes()
		require.NoError(t, err)
		wantOut, err := first.Output.CanonicalBytes()
		require.NoError(t, err)
		assert.Equal(t, string(wantOut), string(gotOut), "第 %d 次（%s）的打分字节不等", i+2, pair.name)

		gotBytes, err := pair.got.CanonicalBytes()
		require.NoError(t, err)
		wantBytes, err := first.CanonicalBytes()
		require.NoError(t, err)
		assert.Equal(t, string(wantBytes), string(gotBytes), "第 %d 次（%s）的结论字节不等", i+2, pair.name)

		gotDigest, err := pair.got.Digest()
		require.NoError(t, err)
		wantDigest, err := first.Digest()
		require.NoError(t, err)
		assert.Equal(t, wantDigest, gotDigest, "第 %d 次（%s）的结论指纹不等", i+2, pair.name)
		assert.Len(t, gotDigest, 64, "结论指纹必须是 64 位小写 hex")
	}
}

// ── 判据 3：拒绝路径不产出（无假的模型输出、无 0 顶替）─────────────

// TestV3M4RejectPathProducesNothing 钉住 `on_unavailable=reject`：`errors.Is` 可判的
// `ErrRejected` + **零产出**，而不是「悄悄回基线」或「给一份 0」。
func TestV3M4RejectPathProducesNothing(t *testing.T) {
	policy := v3m4Policy(t, contractsmodel.FallbackReject, contractsmodel.FallbackBaseline)
	host := v3m4Host(t, policy, nil)

	decision, err := host.Decide(context.Background(), v3m4Input())
	require.Error(t, err, "reject 策略必须让调用方拿到失败（不得伪造成功）")
	assert.True(t, errors.Is(err, coremodel.ErrRejected), "错误必须可追溯到 ErrRejected，得到 %v", err)

	assert.False(t, decision.Produced(), "reject 策略下仍产出了分数 —— 拒绝必须是「不产出」")
	assert.Empty(t, decision.Output.Scores, "不得用 0 / 空壳打分顶替「拒绝」")
	assert.Equal(t, contractsmodel.FallbackReject, decision.Action)
	assert.Equal(t, coremodel.PathFallback, decision.Path)
	assert.NotEqual(t, coremodel.PathModel, decision.Path, "拒绝路径不得被记成模型路径")
	assert.NotEmpty(t, strings.TrimSpace(decision.Reason), "拒绝同样要留痕（审计要能读为什么没跑）")

	// 拒绝的结论仍可取指纹：留痕面没有断。
	digest, err := decision.Digest()
	require.NoError(t, err)
	assert.Len(t, digest, 64, "拒绝结论的指纹必须是 64 位小写 hex")
}

// ── 判据 4：负结论不折成通过（读不到 ≠ passed）────────────────────

// v3m4Evaluation 构造一条评估结论（`content_hash` 由内容派生，不自报）。
func v3m4Evaluation(
	t *testing.T,
	verdict contractsmodel.Verdict,
	reason string,
	increment *float64,
	metrics []contractsmodel.OOSMetric,
) contractsmodel.ModelEvaluation {
	t.Helper()
	if metrics == nil {
		metrics = []contractsmodel.OOSMetric{}
	}
	eval := contractsmodel.ModelEvaluation{
		EvalID:             v3m4ArtifactID,
		ArtifactHash:       v3m4ArtifactHash,
		BaselineRef:        v3m4BaselineRef,
		ProtocolRef:        v3m4ProtocolRef,
		OOSMetrics:         metrics,
		NetOfCostIncrement: increment,
		Verdict:            verdict,
		Reason:             reason,
	}
	hash, err := eval.ComputeContentHash()
	require.NoError(t, err)
	eval.ContentHash = hash
	return eval
}

// v3m4Ptr 取浮点指针（`net_of_cost_increment` 的 null / 有值是两件不同的事）。
func v3m4Ptr(value float64) *float64 { return &value }

// v3m4EvaluationPassable 是「能否被当作通过」的唯一判据：形状合法 **且** 裁决为 `passed`
// **且** 带扣费后增量。`unavailable` / `inconclusive` 无论形状多完整都过不去这一关。
func v3m4EvaluationPassable(eval contractsmodel.ModelEvaluation) bool {
	if err := eval.Validate(); err != nil {
		return false
	}
	return eval.Verdict == contractsmodel.VerdictPassed && eval.NetOfCostIncrement != nil
}

// TestV3M4NegativeVerdictIsNotPassed 钉住「读不到 / 判不了」不得写成「通过」：
// `unavailable` / `inconclusive` 是合法结论，但不是通过；带上数值则形状本身即被拒。
func TestV3M4NegativeVerdictIsNotPassed(t *testing.T) {
	t.Run("unavailable 形状合法但不得当作通过", func(t *testing.T) {
		eval := v3m4Evaluation(t, contractsmodel.VerdictUnavailable,
			"成交与成本输入读不到，无法判定扣费后增量", nil, nil)
		require.NoError(t, eval.Validate(), "unavailable 是合法结论（不是缺证据），形状必须自洽")
		assert.Equal(t, contractsmodel.VerdictUnavailable, eval.Verdict)
		assert.NotEqual(t, contractsmodel.VerdictPassed, eval.Verdict, "读不到不得写成 passed")
		assert.Nil(t, eval.NetOfCostIncrement, "unavailable 不得带任何数值")
		assert.Empty(t, eval.OOSMetrics, "unavailable 不得带任何指标")
		assert.False(t, v3m4EvaluationPassable(eval), "unavailable 不得通过「可当作通过」这一关")
	})

	t.Run("unavailable 带增量即被拒", func(t *testing.T) {
		eval := v3m4Evaluation(t, contractsmodel.VerdictUnavailable,
			"输入读不到", v3m4Ptr(0.5), nil)
		err := eval.Validate()
		require.Error(t, err, "unavailable 带数值必须被拒（不得用 0 / 估值顶替「读不到」）")
		assert.Contains(t, err.Error(), "net_of_cost_increment")
		assert.False(t, v3m4EvaluationPassable(eval), "形状不合法即不得通过")
	})

	t.Run("unavailable 带指标即被拒", func(t *testing.T) {
		eval := v3m4Evaluation(t, contractsmodel.VerdictUnavailable,
			"输入读不到", nil,
			[]contractsmodel.OOSMetric{{Name: "sharpe", Value: 0.8}})
		err := eval.Validate()
		require.Error(t, err, "unavailable 带指标必须被拒")
		assert.Contains(t, err.Error(), "oos_metrics")
	})

	t.Run("inconclusive 形状合法但不得当作通过", func(t *testing.T) {
		eval := v3m4Evaluation(t, contractsmodel.VerdictInconclusive,
			"样本外窗口内成交笔数不足，无法判定", nil, nil)
		require.NoError(t, eval.Validate(), "inconclusive 是合法结论（不得折成 failed / absent）")
		assert.NotEqual(t, contractsmodel.VerdictPassed, eval.Verdict)
		assert.False(t, v3m4EvaluationPassable(eval), "判不了不得通过「可当作通过」这一关")
	})

	t.Run("inconclusive 缺理由即被拒", func(t *testing.T) {
		eval := v3m4Evaluation(t, contractsmodel.VerdictInconclusive, "   ", nil, nil)
		err := eval.Validate()
		require.Error(t, err, "inconclusive 必须写清缺什么")
		assert.Contains(t, err.Error(), "reason")
	})

	// 反证腿：门不是恒 false —— 一份真正的 passed 必须过。
	t.Run("passed 正例过门", func(t *testing.T) {
		eval := v3m4Evaluation(t, contractsmodel.VerdictPassed,
			"扣费后增量 0.125，OOS sharpe 1.234", v3m4Ptr(0.125),
			[]contractsmodel.OOSMetric{{Name: "sharpe", Value: 1.234}})
		require.NoError(t, eval.Validate())
		assert.True(t, v3m4EvaluationPassable(eval), "门若对 passed 也说 false，上一条的 false 就没有意义")
	})
}

// ── 判据 5：event_kernel 已注册但未获权威（模型一致 ≠ 事件权威已验证）──────

// TestV3M4EventKernelRegisteredButNotAuthoritative 把「注册 ≠ 权威」钉成事实。
//
// 判据来自**真实注册表**（`contracts.EngineRegistry`，生产装配用同一个类型），
// 不是「在文件里搜字符串」。模型路径一致不说明事件权威已验证 —— K3 权威切换
// 未完成，事件内核产物一律 reference。
func TestV3M4EventKernelRegisteredButNotAuthoritative(t *testing.T) {
	registry := cengine.NewEngineRegistry()
	registry.Register(cengine.DefaultKernel, goKernelStub{})
	registry.Register(event.KernelName, goKernelStub{})

	names := registry.Names()
	require.Equal(t, []string{event.KernelName, cengine.DefaultKernel}, names,
		"注册集合变了：生产装配必须同时有 go 与 event_kernel；增删内核必须同步这条用例")

	_, err := registry.Resolve(event.KernelName)
	require.NoError(t, err, "K3 注册后 Resolve(event_kernel) 必须成功")

	_, err = backtest.NewMetricAuthority(backtest.EngineEventKernel, false).Class(backtest.PhaseBeforeK3)
	assert.Error(t, err, "K3 前事件内核不得单跑出数")
	class, err := backtest.NewMetricAuthority(backtest.EngineEventKernel, true).Class(backtest.PhaseBeforeK3)
	require.NoError(t, err)
	assert.Equal(t, backtest.ArtifactReference, class, "K3 前事件内核产物只能是 reference")

	// pkg/event 的 `Run` 产出只有「事件数 + 摘要」；绩效指标由 RunDaily +
	// pkg/backtest/metrics 产出，不在这个形状里重复实现。
	result, err := event.Run(nil)
	require.NoError(t, err)
	assert.Equal(t, 0, result.Events)
	assert.Len(t, result.Digest, 64, "摘要必须是 64 位小写 hex")

	typ := reflect.TypeOf(event.RunResult{})
	require.Equal(t, 2, typ.NumField(),
		"pkg/event 的 Run 产出形状变了：只允许 {事件数, 摘要}；出现第三个字段就要先证明它不是重复实现")
	assert.Equal(t, "Events", typ.Field(0).Name)
	assert.Equal(t, "Digest", typ.Field(1).Name)
}

// goKernelStub 是 `contracts.EngineRunner` 的最小实现，只为让注册表接受「go 内核」
// 这一条登记（本用例从不真正跑回测）。
type goKernelStub struct{}

// RunBacktest 永不被调用（本用例只验注册集合）。
func (goKernelStub) RunBacktest(context.Context, cengine.BacktestRequest) (*cengine.BacktestResponse, error) {
	return nil, errors.New("v3m4 e2e: goKernelStub 不执行回测（只验注册集合）")
}

// ── 正例腿：模型路径与基线可分辨（让判据 1 不空）────────────────

// TestV3M4ModelPathIsDistinguishableFromBaseline 用替身推理器走到 `PathModel`，
// 与同输入的回退结论比指纹：两条路的结论文节必须不同。
//
// 这条用例的价值是**反证**：`TestV3M4ModelUnavailableFallsBackToBaseline` 的
// 「path=fallback」若在一个永远只会回退的夹具上跑，就什么也没证明。
func TestV3M4ModelPathIsDistinguishableFromBaseline(t *testing.T) {
	policy := v3m4Policy(t, contractsmodel.FallbackBaseline, contractsmodel.FallbackBaseline)
	artifact := v3m4Artifact(t)
	host := v3m4Host(t, policy, func(cfg *coremodel.Config) {
		cfg.Artifact = artifact
		cfg.Serving = v3m4Serving(t, artifact.ArtifactHash, policy)
		cfg.Predictor = v3m4StubPredictor{artifactHash: artifact.ArtifactHash, score: 2}
	})
	in := v3m4Input()

	modelDecision, err := host.Decide(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, coremodel.PathModel, modelDecision.Path, "接上了推理器却仍走回退：夹具无法走到模型路径")
	assert.Equal(t, coremodel.CauseNone, modelDecision.Cause)
	assert.Equal(t, "", modelDecision.Action, "模型路径没有回退动作")
	assert.Equal(t, artifact.ArtifactHash, modelDecision.ArtifactHash)

	fallbackHost := v3m4Host(t, policy, nil)
	fallbackDecision, err := fallbackHost.Decide(context.Background(), in)
	require.NoError(t, err)
	require.True(t, fallbackDecision.Fallback())

	modelDigest, err := modelDecision.Digest()
	require.NoError(t, err)
	fallbackDigest, err := fallbackDecision.Digest()
	require.NoError(t, err)
	assert.NotEqual(t, modelDigest, fallbackDigest,
		"模型结论与回退结论指纹相同 —— 留痕无法分辨「跑了模型」与「回了基线」")

	modelBytes, err := modelDecision.CanonicalBytes()
	require.NoError(t, err)
	fallbackBytes, err := fallbackDecision.CanonicalBytes()
	require.NoError(t, err)
	assert.NotEqual(t, string(modelBytes), string(fallbackBytes))
}
