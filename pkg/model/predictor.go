package model

// predictor.go 是推理宿主的两条端口与**确定性基线**（设计 §10 T4 行：纯 Go 推理 + 基线）。
//
// 端口只有两个，都是窄接口：
//
//   - `Predictor`：某个模型族的纯 Go 推理实现（族内代码由 Tier 2 单落地）；
//   - `Validator`：可选的超差判定（漂移 / 增量转负且超容差）。缺它会退化成「模型说什么
//     就是什么」，所以 `Host` 允许它为 nil，但**判不了时同样回基线**（见 host.go）。
//
// 基线（`Baseline`）是本包唯一自带的推理实现，也是整个 M4 的兜底：它不读行情、不读库、
// 不看特征，只把输入票池等权打分。等权不是「聪明的策略」，而是「没有任何证据时不许
// 偏袒任何标的」这一条纪律的可执行形态 —— 它的价值在于**永远可执行、永远可复现**。

import (
	"context"
	"errors"
)

// 哨兵错误：全部可用 `errors.Is` 判定。
var (
	// ErrInvalidInput 表示推理输入不合形状（时点 / 票池 / 特征）。
	ErrInvalidInput = errors.New("model: 推理输入不合形状")
	// ErrInvalidOutput 表示推理器给出的产物不合形状（空 / 非有限 / 不可 canonical）。
	ErrInvalidOutput = errors.New("model: 推理产物不合形状")
	// ErrPolicyMismatch 表示服务配置引用的回退策略与装载的策略不是同一份。
	ErrPolicyMismatch = errors.New("model: 回退策略与服务配置不匹配")
	// ErrArtifactMismatch 表示推理器服务的制品与上线制品不一致。
	ErrArtifactMismatch = errors.New("model: 推理器与上线制品不一致")
	// ErrRejected 表示回退策略要求拒绝：**不产出**任何分数（fail-closed）。
	ErrRejected = errors.New("model: 回退策略要求拒绝，不产出结论")
	// ErrFallbackUndeliverable 表示 `last_known_good:<hash>` 的版本锚内容不可交付。
	ErrFallbackUndeliverable = errors.New("model: last_known_good 回退不可交付")
)

// Predictor 是一个模型族的纯 Go 推理实现（端口）。
//
// 实现纪律（宿主无法逐条校验，但用例与评审可以）：
//   - **确定性**：同一 `Input` 两次必须给出逐字相等的 `Output`（不许读时钟、不许随机、
//     不许依赖 map 遍历序）；
//   - **纯 Go**：不得 `plugin.Open`、不得在推理里发起跨进程调用（设计 §1.2 红线）；
//   - **失败要报错**：模型文件缺失、校准不可用、权重不匹配一律 `return err`，不许
//     返回一个「看起来正常」的空分数 —— 那会让宿主误判为模型成功。
type Predictor interface {
	// ArtifactHash 返回本推理器服务的制品身份（64 位小写 hex）。
	// `NewHost` 用它把推理器钉死在 `ServingConfig.ArtifactHash` 上。
	ArtifactHash() string
	// Predict 执行一次推理。
	Predict(ctx context.Context, in Input) (Output, error)
}

// Validator 是可选的**超差判定**端口（漂移 / 增量转负且超过容差）。
//
// 返回空串表示「在容差内」；返回非空 reason 表示「超差，必须回退」。返回 error 表示
// **判不了** —— 宿主按 fail-closed 处理（回基线），绝不当成「通过」。
type Validator interface {
	Check(ctx context.Context, in Input, out Output) (reason string, err error)
}

// Baseline 是**确定性基线**推理器：把输入票池等权打分（每个标的 1）。
//
// 它没有制品身份（`ArtifactHash` 返回空串）—— 基线不是模型制品，也不该被当成
// 「某个 artifact_hash 的推理结果」记账。它的分数是常量，所以同输入必然逐字相等。
type Baseline struct{}

// 编译期守卫：基线必须满足推理器端口。
var _ Predictor = Baseline{}

// ArtifactHash 返回空串：基线没有制品身份（它不是模型制品）。
func (Baseline) ArtifactHash() string { return "" }

// Predict 对输入票池等权打分。
//
// 输入先过 `Validate`：票池为空 / 时点不规范一律报错 —— 基线不得用「空票池 + 空分数」
// 伪装成一次成功的推理。
func (Baseline) Predict(_ context.Context, in Input) (Output, error) {
	if err := in.Validate(); err != nil {
		return Output{}, err
	}
	scores := make(map[string]float64, len(in.Symbols))
	for _, symbol := range in.Symbols {
		scores[symbol] = baselineScore
	}
	return Output{Scores: scores}, nil
}

// baselineScore 是基线的逐标的分数。
//
// 取 1 而不是 1/n：分数是**序**而不是权重（权重是 `pkg/portfolio/policy` 的事），
// 全 1 表达的是「没有证据，所有标的一视同仁」，读数时也不会因为票池大小变化而变形。
const baselineScore = 1.0

// LastKnownGood 是 `last_known_good:<artifact_hash>` 回退动作的**显式版本锚内容**。
//
// 它与「静默保持上次输出」的区别只有一条，但是关键的一条：**它必须由调用方显式登记、
// 且锚定一个制品版本**。宿主自己从不记「上一次的分数」，所以没有这个结构时
// `last_known_good` 一律不可交付（返回 `ErrFallbackUndeliverable`），不会悄悄退化成
// 「沿用上一次」。
type LastKnownGood struct {
	// ArtifactHash 是这份快照对应的制品身份（64 位小写 hex）。
	ArtifactHash string
	// Output 是那次制品在**当时输入**上产出的分数快照。
	Output Output
}
