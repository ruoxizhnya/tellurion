package router

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// 融合（先验 + 似然 + 收缩）的取值口径。
//
//	w_i = (1-λ)·p̂_i + λ·l̂_i
//
// 其中 p̂ 与 l̂ 分别是**归一后**的先验与似然。先归一后混合是刻意的：先验通常写成
// 1/N 或人工打的分（数量级 0.1~1），似然是训练段收益（数量级 0.0001~0.01），直接
// 线性相加会被量纲大的那一边单独决定结果 —— 那不是融合，是让似然改名。归一后两者
// 都是「质量占比」，λ 才有「向先验收缩」的真实含义：λ=0 纯先验、λ=1 纯似然。
var (
	// ErrNoEvidence 表示没有任何参与融合的策略。
	ErrNoEvidence = errors.New("router: 没有参与融合的策略")
	// ErrEmptyStrategy 表示证据里策略名为空 —— 权重无法归因，报告也不可解释。
	ErrEmptyStrategy = errors.New("router: 证据里的策略名为空")
	// ErrDuplicateStrategy 表示同一策略重复给出证据 —— 静默合并会让权重来源说不清。
	ErrDuplicateStrategy = errors.New("router: 策略重复登记")
	// ErrNegativeEvidence 表示先验或似然为负（也涵盖 NaN/Inf）。
	ErrNegativeEvidence = errors.New("router: 先验或似然为负或非有限")
	// ErrShrinkageRange 表示收缩系数越界。
	ErrShrinkageRange = errors.New("router: 收缩系数必须在 [0,1]")
	// ErrZeroPrior 表示先验质量全为零。
	ErrZeroPrior = errors.New("router: 先验质量为零，无法归一")
	// ErrZeroLikelihood 表示 λ>0 但训练段似然质量全为零。
	ErrZeroLikelihood = errors.New("router: 训练段似然质量为零，拒绝融合（不会退回先验假装通过）")
	// ErrDigestMismatch 表示权重与摘要对不上（被改动、或未经 BlendWeights 复算）。
	ErrDigestMismatch = errors.New("router: 权重与摘要不一致")
)

// Evidence 是一条策略证据。
//
// Prior 是先验（通常 1/N 或规则先验分），Likelihood 是**训练段**上的正值证据
// （本包的口径：训练段平均收益的正部，见 oos.go 的 trainLikelihood）。
// Samples 只进报告，不参与权重 —— 免得「样本数」悄悄改变可复算的权重。
type Evidence struct {
	Strategy   string
	Prior      float64
	Likelihood float64
	Samples    int
}

// BlendConfig 是融合参数。Shrinkage 就是公式里的 λ。
type BlendConfig struct {
	Shrinkage float64
}

// Weight 是一条策略的融合解释：五项数字缺一不可（见包注释的口径 3）。
type Weight struct {
	Strategy       string  `json:"strategy"`
	Prior          float64 `json:"prior"`           // 原始先验
	PriorNorm      float64 `json:"prior_norm"`      // 归一先验 p̂
	Likelihood     float64 `json:"likelihood"`      // 原始似然
	LikelihoodNorm float64 `json:"likelihood_norm"` // 归一似然 l̂
	Weight         float64 `json:"weight"`          // 最终权重 w = (1-λ)p̂ + λl̂
}

// Blend 是一次融合的结果。
//
// Weights 恒按 Strategy 字典序排列（不是输入顺序）：调用方拿到的切片顺序只由策略名
// 决定，与调用方怎么组织输入无关。Digest 是 λ 与全部 Weight 字段的规范化 SHA256。
type Blend struct {
	Lambda  float64  `json:"lambda"`
	Weights []Weight `json:"weights"`
	Digest  string   `json:"digest"`
}

// BlendWeights 按「先验 + 似然 + 收缩」算组合权重。
//
// 可复算的实现要点（改之前先读包注释口径 1）：
//   - 先按策略名字典序把证据排好序，之后**所有**累加都在这份切片上按固定顺序做；
//   - 重复策略用 map 判成员，但从不遍历那份 map；迭代顺序不进任何算式；
//   - 权重与摘要里只出现 %.17g 的规范数字，跨进程/跨平台一致。
func BlendWeights(evidence []Evidence, cfg BlendConfig) (Blend, error) {
	if math.IsNaN(cfg.Shrinkage) || math.IsInf(cfg.Shrinkage, 0) || cfg.Shrinkage < 0 || cfg.Shrinkage > 1 {
		return Blend{}, fmt.Errorf("%w: λ=%v", ErrShrinkageRange, cfg.Shrinkage)
	}
	if len(evidence) == 0 {
		return Blend{}, ErrNoEvidence
	}

	ordered := make([]Evidence, len(evidence))
	copy(ordered, evidence)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Strategy < ordered[j].Strategy })

	// 只做成员判断，不遍历 —— 这不是状态机，迭代顺序不进算式。
	seen := make(map[string]struct{}, len(ordered))
	var priorMass, likelihoodMass float64
	for _, ev := range ordered {
		if ev.Strategy == "" {
			return Blend{}, ErrEmptyStrategy
		}
		if _, dup := seen[ev.Strategy]; dup {
			return Blend{}, fmt.Errorf("%w: %s", ErrDuplicateStrategy, ev.Strategy)
		}
		seen[ev.Strategy] = struct{}{}
		if !isFiniteNonNegative(ev.Prior) || !isFiniteNonNegative(ev.Likelihood) {
			return Blend{}, fmt.Errorf("%w: %s prior=%v likelihood=%v",
				ErrNegativeEvidence, ev.Strategy, ev.Prior, ev.Likelihood)
		}
		priorMass += ev.Prior
		likelihoodMass += ev.Likelihood
	}
	if priorMass <= 0 {
		return Blend{}, fmt.Errorf("%w: Σprior=%v", ErrZeroPrior, priorMass)
	}
	if cfg.Shrinkage > 0 && likelihoodMass <= 0 {
		return Blend{}, fmt.Errorf("%w: λ=%v Σlikelihood=%v", ErrZeroLikelihood, cfg.Shrinkage, likelihoodMass)
	}

	weights := make([]Weight, len(ordered))
	for i, ev := range ordered {
		p := ev.Prior / priorMass
		l := 0.0
		if likelihoodMass > 0 {
			l = ev.Likelihood / likelihoodMass
		}
		weights[i] = Weight{
			Strategy:       ev.Strategy,
			Prior:          ev.Prior,
			PriorNorm:      p,
			Likelihood:     ev.Likelihood,
			LikelihoodNorm: l,
			Weight:         (1-cfg.Shrinkage)*p + cfg.Shrinkage*l,
		}
	}

	b := Blend{Lambda: cfg.Shrinkage, Weights: weights}
	b.Digest = blendDigest(b)
	return b, nil
}

// Verify 复算摘要，证明「这份权重与它的输入对得上」。
//
// 调用方拿到的 Blend 可能是从 JSON / 报告里读回来的，字段被改过也会长得像真的；
// 唯一可靠的判据是重新算一遍摘要。
func (b Blend) Verify() error {
	if got := blendDigest(b); got != b.Digest {
		return fmt.Errorf("%w: got %s want %s", ErrDigestMismatch, got, b.Digest)
	}
	return nil
}

// WeightOf 返回某策略的权重；第二个返回值为 false 表示该策略没参与融合。
func (b Blend) WeightOf(strategy string) (float64, bool) {
	for _, w := range b.Weights {
		if w.Strategy == strategy {
			return w.Weight, true
		}
	}
	return 0, false
}

// Sum 按固定顺序累加全部权重（用于报告与自检，不进权重计算）。
func (b Blend) Sum() float64 {
	var total float64
	for _, w := range b.Weights {
		total += w.Weight
	}
	return total
}

// Explain 给出逐策略的可解释账：λ、五项数字与归一后的合计。
//
// 「不可解释 → 拒绝启用」的落点：调用方拿到 Blend 后必须能回答
// 「这条权重是先验来的还是训练段似然来的、各占多少」。
func (b Blend) Explain() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "λ=%.4f\n", b.Lambda)
	fmt.Fprintf(&sb, "%-12s %12s %12s %12s %12s %12s\n", "strategy", "prior", "prior_norm", "likelihood", "lik_norm", "weight")
	for _, w := range b.Weights {
		fmt.Fprintf(&sb, "%-12s %12.6f %12.6f %12.6f %12.6f %12.6f\n",
			w.Strategy, w.Prior, w.PriorNorm, w.Likelihood, w.LikelihoodNorm, w.Weight)
	}
	fmt.Fprintf(&sb, "Σweight=%.17g digest=%s\n", b.Sum(), b.Digest)
	return sb.String()
}

// blendDigest 是规范化摘要：把 Weight 按策略名排序后，以 %.17g 逐字段编码再 SHA256。
//
// 用 %.17g 而不是 %v：float64 的往返精度在这里是必需的，否则「改了第 17 位」这种
// 篡改会算不出差异。
func blendDigest(b Blend) string {
	ordered := make([]Weight, len(b.Weights))
	copy(ordered, b.Weights)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Strategy < ordered[j].Strategy })

	var sb strings.Builder
	fmt.Fprintf(&sb, "lambda=%.17g\n", b.Lambda)
	for _, w := range ordered {
		fmt.Fprintf(&sb, "%s\t%.17g\t%.17g\t%.17g\t%.17g\t%.17g\n",
			w.Strategy, w.Prior, w.PriorNorm, w.Likelihood, w.LikelihoodNorm, w.Weight)
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:])
}

// isFiniteNonNegative 判定一个数字可用作质量：非 NaN、非 Inf、非负。
func isFiniteNonNegative(v float64) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return false
	}
	return v >= 0
}
