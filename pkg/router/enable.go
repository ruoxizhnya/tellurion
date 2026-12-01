package router

import (
	"errors"
	"fmt"
)

// 启用门禁（设计 §V-42 `I-V42.P6` 的本仓可执行部分）。
//
// # 只做三件能真判的事
//
// 设计里 P6 的四条件还有一条「V2 参数包存在」，它至今不成立（参数包不存在），所以本条
// 只把**可执行的三条**落成硬门禁：OOS 增益成立、训练/评估不重叠、权重摘要可复算。
// 缺 V2 参数包那条不在这里假装通过 —— 谁要启用，必须自己再补那一条。
//
// # 「算出来」不等于「生效」
//
// `BlendOOS` 产出的是一份**候选**（报告）：它证明「这套权重在评估段上成立」，但它没有
// 任何「已启用」的状态。要生效必须用一份 `Gate` 给出的 `Enablement` 去换 `Active`；
// 执行面只接受 `Active`。零值 `Active` 是不可用的，所以「忘了门禁直接路由」会拿到一个
// 未启用的句柄，而不是悄悄生效的权重。
//
// 这不是给警告后继续：`Activate` 在门禁不通过时返回 `ErrNotEnabled`，调用方拿不到
// 任何可执行权重。
var (
	// ErrNotEnabled 表示门禁未通过（三条里有一条不成立）。
	ErrNotEnabled = errors.New("router: 融合结果未通过启用门禁")
	// ErrEnablementMismatch 表示启用凭证与这份融合结果不匹配（拿 A 的凭证启 B）。
	ErrEnablementMismatch = errors.New("router: 启用凭证与这份融合结果不匹配")
)

// 三条判据的名字（报告与用例都按名字断言，别改成序号）。
const (
	ConditionOOSGain          = "oos_gain"
	ConditionSegmentsDisjoint = "segments_disjoint"
	ConditionDigestVerifiable = "digest_verifiable"
)

// Condition 是一条判据的结果与依据。
type Condition struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// GateConfig 是门禁参数。
//
// MinGain 与 `OOSConfig.MinGain` 分开是有意的：建报告时的门槛决定「这份报告算不算通过」，
// 启用时的门槛决定「现在能不能上」。收紧门槛不需要重跑评估，但也不需要假装没变。
type GateConfig struct {
	MinGain float64 `json:"min_gain"`
}

// Enablement 是一次门禁判定的结果。它只装事实，不装「建议」。
type Enablement struct {
	Conditions    []Condition `json:"conditions"`
	WeightsDigest string      `json:"weights_digest"`
	EvalDigest    string      `json:"eval_digest"`
	Gain          float64     `json:"gain"`
}

// Enabled 返回三条判据是否全部成立。
func (e Enablement) Enabled() bool {
	if len(e.Conditions) != 3 {
		return false
	}
	for _, c := range e.Conditions {
		if !c.OK {
			return false
		}
	}
	return true
}

// Reasons 返回未通过的原因（全部失败项，不只第一条）。
func (e Enablement) Reasons() []string {
	var out []string
	for _, c := range e.Conditions {
		if !c.OK {
			out = append(out, fmt.Sprintf("%s: %s", c.Name, c.Detail))
		}
	}
	return out
}

// Gate 对一份 OOS 报告做启用判定。
//
// 三条判据各自可独立失败，原因全部记录（不是短路：让人一次看清有几条不成立）。
func Gate(report OOSReport, cfg GateConfig) Enablement {
	en := Enablement{
		WeightsDigest: report.Weights.Digest,
		EvalDigest:    report.EvalDigest,
		Gain:          report.Gain,
	}

	// ① OOS 增益成立：报告本身通过 + 增益严格大于启用门槛。
	gainOK := report.Passed && report.Gain > cfg.MinGain
	gainDetail := fmt.Sprintf("gain=%.17g min_gain=%.17g passed=%v", report.Gain, cfg.MinGain, report.Passed)
	if !gainOK && report.Gain <= cfg.MinGain {
		gainDetail += " —— 无增益仍启用是设计 §3 E-V42-4 点名的失败态"
	}

	// ② 训练段与评估段不重叠（并且都在样本范围内）。
	splitErr := report.Split.Validate(report.Samples)
	splitDetail := fmt.Sprintf("train=[%d,%d) eval=[%d,%d) samples=%d",
		report.Split.Train.Start, report.Split.Train.End,
		report.Split.Eval.Start, report.Split.Eval.End, report.Samples)
	if splitErr != nil {
		splitDetail += " —— " + splitErr.Error()
	}

	// ③ 权重摘要可复算：字段被改过、或压根不是 BlendWeights 算出来的，都过不去。
	digestErr := report.Weights.Verify()
	digestDetail := "digest=" + report.Weights.Digest
	if digestErr != nil {
		digestDetail += " —— " + digestErr.Error()
	}

	en.Conditions = []Condition{
		{Name: ConditionOOSGain, OK: gainOK, Detail: gainDetail},
		{Name: ConditionSegmentsDisjoint, OK: splitErr == nil, Detail: splitDetail},
		{Name: ConditionDigestVerifiable, OK: digestErr == nil, Detail: digestDetail},
	}
	return en
}

// Active 是「这套组合权重已启用」的唯一凭证。
//
// 零值不可用（`Enabled()==false`、`Weights()` 返回 false）：未启用不是「空结构恰好能用」，
// 而是拿不到权重。
type Active struct {
	weights Blend
	split   OOSSplit
	gain    float64
	enabled bool
}

// Enabled 返回这份凭证是否可用。
func (a Active) Enabled() bool { return a.enabled }

// Weights 返回已启用的权重；未启用时第二个返回值为 false。
func (a Active) Weights() (Blend, bool) {
	if !a.enabled {
		return Blend{}, false
	}
	return a.weights, true
}

// Gain 返回启用时依据的 OOS 增益；未启用时第二个返回值为 false。
func (a Active) Gain() (float64, bool) {
	if !a.enabled {
		return 0, false
	}
	return a.gain, true
}

// Split 返回启用时依据的分段；未启用时第二个返回值为 false。
func (a Active) Split() (OOSSplit, bool) {
	if !a.enabled {
		return OOSSplit{}, false
	}
	return a.split, true
}

// Route 把已启用的权重路由成预算。
//
// 执行面只该拿 `Active` 调这个方法：`Route(blend, …)` 是纯换算，它不知道这份权重是否
// 通过门禁；`Active.Route` 才知道。
func (a Active) Route(budget, tick float64) ([]Allocation, error) {
	if !a.enabled {
		return nil, fmt.Errorf("%w: 未启用的组合不得路由到执行面", ErrNotEnabled)
	}
	return Route(a.weights, budget, tick)
}

// Activate 用一份门禁凭证换出可执行的 `Active`。
//
// 三重校验，任一不过都拒绝：
//   - 凭证必须 Enabled（三条判据都成立）；
//   - 凭证的权重摘要必须与这份报告的权重摘要一致（不能拿 A 的凭证启 B）；
//   - 凭证的评估段指纹必须与这份报告一致（评估过的那段数据不能换）。
func Activate(report OOSReport, en Enablement) (Active, error) {
	if !en.Enabled() {
		return Active{}, fmt.Errorf("%w: %v", ErrNotEnabled, en.Reasons())
	}
	// 报告里的权重必须自己能复算：只比摘要字符串挡不住「连摘要一起伪造」的输入。
	if err := report.Weights.Verify(); err != nil {
		return Active{}, fmt.Errorf("%w: 报告权重不可复算（%v）", ErrEnablementMismatch, err)
	}
	if en.WeightsDigest != report.Weights.Digest {
		return Active{}, fmt.Errorf("%w: 凭证摘要 %s，报告摘要 %s",
			ErrEnablementMismatch, en.WeightsDigest, report.Weights.Digest)
	}
	if en.EvalDigest != report.EvalDigest {
		return Active{}, fmt.Errorf("%w: 凭证评估段 %s，报告评估段 %s",
			ErrEnablementMismatch, en.EvalDigest, report.EvalDigest)
	}
	return Active{
		weights: report.Weights,
		split:   report.Split,
		gain:    report.Gain,
		enabled: true,
	}, nil
}
