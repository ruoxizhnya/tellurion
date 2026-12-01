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

// 分段与 OOS 评估。
//
// 这一段存在的唯一理由是把「权重是用哪段定的、在哪段上评估的」变成**可检查的类型**，
// 而不是报告里的一句人话：`OOSSplit.Validate` 拒绝重叠，`BlendOOS` 只把训练段切片交给
// 拟合，评估段的数字只出现在返回值里、不回写权重。
var (
	// ErrEmptySegment 表示训练段或评估段长度为 0。
	ErrEmptySegment = errors.New("router: 训练段或评估段为空")
	// ErrOutOfRange 表示分段越出样本范围。
	ErrOutOfRange = errors.New("router: 分段越出样本范围")
	// ErrSegmentsOverlap 表示训练段与评估段重叠 —— 那样权重就在偷看未来。
	ErrSegmentsOverlap = errors.New("router: 训练段与评估段重叠")
	// ErrSeriesMismatch 表示多策略序列长度不一致（无法逐期对齐评估）。
	ErrSeriesMismatch = errors.New("router: 策略序列长度不一致")
	// ErrNonFiniteReturn 表示序列里出现 NaN/Inf。
	ErrNonFiniteReturn = errors.New("router: 收益序列含 NaN/Inf")
	// ErrNoOOSGain 表示评估段上没有超过基线的增益（设计 §3 E-V42-4 的失败态：
	// 「无增益仍启用」——本包的做法是直接拒绝，不给调用方留「先启用再说」的口子）。
	ErrNoOOSGain = errors.New("router: 评估段上没有超过等权基线的增益")
)

// Segment 是样本上的闭开区间 [Start, End)（按样本序号，不按日期 —— 对齐由调用方负责）。
type Segment struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Len 返回区间长度。
func (s Segment) Len() int { return s.End - s.Start }

// OOSSplit 是训练段与评估段。
//
// 名字带 OOS 前缀是为了不和 contracts 的 Split 同名：同名两份类型就是两份真相，
// `internal/repoguard` 的同名契约守卫会（正确地）报红。
//
// 允许两段之间留空档（Train.End < Eval.Start 合法）；不允许相接以外的任何重叠
// （Train.End > Eval.Start 一律拒绝）。
type OOSSplit struct {
	Train Segment `json:"train"`
	Eval  Segment `json:"eval"`
}

// Validate 校验分段：都非空、都在 [0,n) 内、且训练段完全早于评估段。
func (s OOSSplit) Validate(n int) error {
	if n <= 0 {
		return fmt.Errorf("%w: 样本数 %d", ErrOutOfRange, n)
	}
	for _, seg := range []Segment{s.Train, s.Eval} {
		if seg.Len() <= 0 {
			return fmt.Errorf("%w: [%d,%d)", ErrEmptySegment, seg.Start, seg.End)
		}
		if seg.Start < 0 || seg.End > n {
			return fmt.Errorf("%w: [%d,%d) 不在 [0,%d) 内", ErrOutOfRange, seg.Start, seg.End, n)
		}
	}
	if s.Train.End > s.Eval.Start {
		return fmt.Errorf("%w: train=[%d,%d) eval=[%d,%d) —— 权重会读到评估段的行情",
			ErrSegmentsOverlap, s.Train.Start, s.Train.End, s.Eval.Start, s.Eval.End)
	}
	return nil
}

// StrategyReturns 是一条策略的逐期收益（与样本序号对齐）。
type StrategyReturns struct {
	Strategy string
	Returns  []float64
}

// OOSConfig 是 OOS 融合参数。
//
// MinGain 是评估段上「相对等权基线」的平均收益增益下限：增益必须**严格大于**它。
// 零值表示「必须正增益」，这是刻意的最小值 —— 0 增益也算失败。
type OOSConfig struct {
	Blend   BlendConfig
	MinGain float64
}

// StrategyOOS 是一条策略在报告里的逐项数字。
type StrategyOOS struct {
	Strategy     string
	Weight       float64
	TrainMean    float64
	EvalMean     float64
	Contribution float64 // 该策略对组合评估段平均收益的贡献 = weight × eval_mean
}

// OOSReport 是一次「训练段定权重、评估段评估」的完整结果。
//
// TrainDigest / EvalDigest 是两段输入的规范化指纹：它们让「改坏评估段后权重不变」
// 这件事可以被机器验证 —— 权重摘要（Weights.Digest）必须纹丝不动，只有 EvalDigest 变。
type OOSReport struct {
	Split            OOSSplit
	Samples          int
	Weights          Blend
	Strategies       []StrategyOOS
	TrainDigest      string
	EvalDigest       string
	BlendEvalMean    float64
	BaselineEvalMean float64
	Gain             float64
	BlendHit         float64
	BaselineHit      float64
	Passed           bool
}

// BlendOOS 在训练段上定权重、在评估段上评估，增益不足即返回 ErrNoOOSGain。
//
// 反偷看是结构性的（不是纪律）：
//   - 证据只从 series[i].Returns[Train.Start:Train.End] 算（见 trainLikelihood）；
//   - 评估段只在拟合完成之后读一次，用于算报告里的数字；
//   - 分段重叠在入口就被 OOSSplit.Validate 拒掉。
//
// 返回错误时仍然返回报告（便于定位是哪一段、哪条策略导致的），但 Passed=false。
func BlendOOS(series []StrategyReturns, split OOSSplit, cfg OOSConfig) (OOSReport, error) {
	if len(series) == 0 {
		return OOSReport{}, ErrNoEvidence
	}
	n := len(series[0].Returns)
	for _, s := range series {
		if len(s.Returns) != n {
			return OOSReport{}, fmt.Errorf("%w: %s 有 %d 期，基准 %d 期", ErrSeriesMismatch, s.Strategy, len(s.Returns), n)
		}
	}
	if err := split.Validate(n); err != nil {
		return OOSReport{}, err
	}

	// 固定顺序：策略名排序。之后所有累加都按这份切片的顺序做 —— 与调用方给的顺序无关，
	// 也与任何 map 的遍历顺序无关（可复算口径）。
	ordered := make([]StrategyReturns, len(series))
	copy(ordered, series)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Strategy < ordered[j].Strategy })

	for _, s := range ordered {
		if s.Strategy == "" {
			return OOSReport{}, ErrEmptyStrategy
		}
		for _, v := range s.Returns {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return OOSReport{}, fmt.Errorf("%w: %s", ErrNonFiniteReturn, s.Strategy)
			}
		}
	}

	report := OOSReport{Split: split, Samples: n}
	report.TrainDigest = segmentDigest(ordered, split.Train)
	report.EvalDigest = segmentDigest(ordered, split.Eval)

	// ── 只在训练段上定权重 ────────────────────────────────────────────
	prior := 1 / float64(len(ordered))
	evidence := make([]Evidence, 0, len(ordered))
	for _, s := range ordered {
		trainMean := mean(s.Returns[split.Train.Start:split.Train.End])
		evidence = append(evidence, Evidence{
			Strategy:   s.Strategy,
			Prior:      prior,
			Likelihood: trainLikelihood(trainMean),
			Samples:    split.Train.Len(),
		})
	}
	weights, err := BlendWeights(evidence, cfg.Blend)
	if err != nil {
		return report, err
	}
	report.Weights = weights

	// ── 评估段：只读，不回写权重 ─────────────────────────────────────
	var blendMean, baselineSum float64
	strategyOOS := make([]StrategyOOS, len(ordered))
	for i, s := range ordered {
		trainMean := mean(s.Returns[split.Train.Start:split.Train.End])
		evalMean := mean(s.Returns[split.Eval.Start:split.Eval.End])
		w := weights.Weights[i].Weight
		blendMean += w * evalMean
		baselineSum += evalMean
		strategyOOS[i] = StrategyOOS{
			Strategy:     s.Strategy,
			Weight:       w,
			TrainMean:    trainMean,
			EvalMean:     evalMean,
			Contribution: w * evalMean,
		}
	}
	baselineMean := baselineSum / float64(len(ordered))

	// 逐期比较胜率：同一套权重，逐期合成收益 > 0 记为命中（不进权重，只进报告）。
	var blendHits, baselineHits int
	evalLen := split.Eval.Len()
	for t := split.Eval.Start; t < split.Eval.End; t++ {
		var blended, plain float64
		for i, s := range ordered {
			blended += weights.Weights[i].Weight * s.Returns[t]
			plain += s.Returns[t]
		}
		if blended > 0 {
			blendHits++
		}
		if plain/float64(len(ordered)) > 0 {
			baselineHits++
		}
	}

	report.Strategies = strategyOOS
	report.BlendEvalMean = blendMean
	report.BaselineEvalMean = baselineMean
	report.Gain = blendMean - baselineMean
	report.BlendHit = float64(blendHits) / float64(evalLen)
	report.BaselineHit = float64(baselineHits) / float64(evalLen)

	if !(report.Gain > cfg.MinGain) {
		return report, fmt.Errorf("%w: gain=%.17g ≤ min_gain=%.17g（blend=%.17g baseline=%.17g，train=[%d,%d) eval=[%d,%d)）",
			ErrNoOOSGain, report.Gain, cfg.MinGain, blendMean, baselineMean,
			split.Train.Start, split.Train.End, split.Eval.Start, split.Eval.End)
	}
	report.Passed = true
	return report, nil
}

// trainLikelihood 是「训练段似然」的口径：训练段平均收益的正部。
//
// 训练段亏钱的策略不获得似然质量，但仍保留先验质量（(1-λ) 那一半）—— 这是刻意的：
// 一次训练段的负均值不足以把一条策略永久清零，但也不该给它加码。
func trainLikelihood(trainMean float64) float64 {
	if trainMean > 0 {
		return trainMean
	}
	return 0
}

// mean 按切片顺序累加（固定顺序，保证同一输入逐位一致）。
func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var sum float64
	for _, v := range xs {
		sum += v
	}
	return sum / float64(len(xs))
}

// segmentDigest 是一段输入的规范化指纹（策略名 + %.17g 数值）。
//
// 它与权重摘要分工不同：权重摘要证明「权重没变」，段指纹证明「这段数据是这一份」。
func segmentDigest(series []StrategyReturns, seg Segment) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "span=[%d,%d)\n", seg.Start, seg.End)
	for _, s := range series {
		fmt.Fprintf(&sb, "%s", s.Strategy)
		for _, v := range s.Returns[seg.Start:seg.End] {
			fmt.Fprintf(&sb, "\t%.17g", v)
		}
		sb.WriteString("\n")
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:])
}
