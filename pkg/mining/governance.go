package mining

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
)

// ─── 治理层三件之一、之二：过拟合检测 + 样本外验证（D8 ③2） ──────────────
//
// 过拟合检测：多重检验校正。核心事实（先例 pkg/ai/validation 的
// StatisticalInput.NumTrials）——试了 N 次才撞出来的结果，显著性要按 N
// 收紧；NumTrials 必须**含失败**，只统计成功次数等于把最有力的那部分
// 选择偏差藏起来。本文件把那条先例公式在因子场景落地（IC 的 t 值），
// 并显式把「无法评估」判为过拟合（fail-closed：说不清 = 不放行）。

// DefaultAlpha 是名义显著性水平（与 pkg/ai/validation 同值）。
const DefaultAlpha = 0.05

// OverfitInput 是过拟合检测的输入。
type OverfitInput struct {
	// IC 是候选因子的样本内信息系数（IC）。
	IC float64
	// NumPeriods 是观测期数（交易日）。
	NumPeriods int
	// NumTrials 是本轮共试了多少候选（**含失败**）。
	NumTrials int
	// FailedTrials 是其中失败多少次（失败率本身是信号）。
	FailedTrials int
	// Alpha 是校正后显著性水平；0 表示用 DefaultAlpha。
	//
	// 由预注册规则传入（I-V11.P2）：门槛必须在看到结果前定下并在本轮锁定。
	Alpha float64
}

// OverfitResult 是过拟合检测的输出。
type OverfitResult struct {
	RawPValue      float64 `json:"raw_p_value"`
	AdjustedPValue float64 `json:"adjusted_p_value"`
	Significant    bool    `json:"significant"`
	// Overfit = 校正后仍不显著（或无法评估）。true 即「疑似过拟合，拒收」。
	Overfit bool     `json:"overfit"`
	Reasons []string `json:"reasons,omitempty"`
}

// DetectOverfit 对候选做多重检验校正。
//
//	z   = |IC| × sqrt(期数)            —— IC 的 t 近似（H0: 真实 IC = 0）
//	raw = 2·(1 − Φ(z))                 —— 单次检验的 p 值
//	adj = 1 − (1 − raw)^NumTrials      —— 族系误差（试 N 次至少中一次的概率）
//
// 校正后 p ≥ alpha ⇒ Overfit=true。输入不合法（期数/尝试次数非正、失败次数
// 越界、IC NaN）同样判 Overfit=true 并附理由——**说不清就不放行**，与验证器链
// 「缺任何一个就给不出诚实的概率」同款 fail-closed 立场。
func DetectOverfit(in OverfitInput) OverfitResult {
	if in.NumPeriods <= 0 || in.NumTrials <= 0 ||
		in.FailedTrials < 0 || in.FailedTrials > in.NumTrials ||
		math.IsNaN(in.IC) || math.IsInf(in.IC, 0) {
		return OverfitResult{
			Overfit: true,
			Reasons: []string{fmt.Sprintf(
				"过拟合检测无法进行：观测期数=%d、尝试次数=%d、失败次数=%d、IC=%.4f 不构成可评估输入——缺任何一项都不放行",
				in.NumPeriods, in.NumTrials, in.FailedTrials, in.IC)},
		}
	}

	alpha := in.Alpha
	if alpha <= 0 {
		alpha = DefaultAlpha
	}
	z := math.Abs(in.IC) * math.Sqrt(float64(in.NumPeriods))
	rawP := 2 * (1 - normalCDF(z))
	if rawP < 0 {
		rawP = 0
	}
	adjP := 1 - math.Pow(1-rawP, float64(in.NumTrials))
	if adjP > 1 {
		adjP = 1
	}

	res := OverfitResult{
		RawPValue:      rawP,
		AdjustedPValue: adjP,
		Significant:    adjP < alpha,
		Overfit:        adjP >= alpha,
	}
	if res.Overfit {
		res.Reasons = append(res.Reasons, fmt.Sprintf(
			"试了 %d 次之后 IC=%.4f 已不显著：校正后 p=%.4f ≥ %.4f（单次 p=%.4f）——这个 IC 的大头可能来自选择偏差，不是因子本身",
			in.NumTrials, in.IC, adjP, alpha, rawP))
	}
	if in.FailedTrials > 0 && float64(in.FailedTrials)/float64(in.NumTrials) > 0.5 {
		res.Reasons = append(res.Reasons, fmt.Sprintf(
			"%d/%d 次尝试失败——成功样本只占少数，在这上面挑最优，选择偏差比看上去更大",
			in.FailedTrials, in.NumTrials))
	}
	return res
}

// DefaultMinRetention 是样本外验证的最小保留比（Out/In 幅度）。
const DefaultMinRetention = 0.5

// OOSInput 是样本外验证的输入。
type OOSInput struct {
	InSampleIC  float64
	OutSampleIC float64
	// MinRetention 为 0 时用 DefaultMinRetention。
	MinRetention float64
}

// OOSResult 是样本外验证的输出。
type OOSResult struct {
	Pass      bool     `json:"pass"`
	Retention float64  `json:"retention"`
	Reasons   []string `json:"reasons,omitempty"`
}

// ValidateOutOfSample 校验候选「换了时间段还站得住」。
//
// 判据（两条都要）：样本内外 IC **同号**，且幅度保留比 |Out|/|In| ≥ 阈值
// （默认 0.5）。fail-closed：样本内 IC 为 0 / NaN / 样本外缺失（NaN）
// 一律判不通过——「样本外没测」不等于「样本外通过」。
func ValidateOutOfSample(in OOSInput) OOSResult {
	retention := in.MinRetention
	if retention <= 0 {
		retention = DefaultMinRetention
	}
	if in.InSampleIC == 0 || math.IsNaN(in.InSampleIC) || math.IsInf(in.InSampleIC, 0) {
		return OOSResult{Pass: false, Reasons: []string{"样本内 IC 为 0 或非有限值——样本外验证无从谈起，不放行"}}
	}
	if math.IsNaN(in.OutSampleIC) || math.IsInf(in.OutSampleIC, 0) {
		return OOSResult{Pass: false, Reasons: []string{"样本外 IC 缺失——「没测」不等于「通过」，不放行"}}
	}

	ratio := math.Abs(in.OutSampleIC) / math.Abs(in.InSampleIC)
	res := OOSResult{Retention: ratio}
	if math.Signbit(in.InSampleIC) != math.Signbit(in.OutSampleIC) {
		res.Reasons = append(res.Reasons, fmt.Sprintf(
			"样本外 IC %.4f 与样本内 %.4f 符号相反——换个时间段就反号，判过拟合", in.OutSampleIC, in.InSampleIC))
		return res
	}
	if ratio < retention {
		res.Reasons = append(res.Reasons, fmt.Sprintf(
			"样本外 IC 保留比 %.2f < %.2f（样本内 %.4f → 样本外 %.4f）——失效太快", ratio, retention, in.InSampleIC, in.OutSampleIC))
		return res
	}
	res.Pass = true
	return res
}

// ─── 预注册规则版本锁定（I-V11.P2 / ADR-045 D7） ─────────────────────────
//
// 治理判据（显著性水平、样本外保留比）必须在**看到结果之前**定下来，并且
// 在一轮海选里锁死：跑完再把阈值调松，等于用结果反推门槛——那样「通过」
// 什么都不证明。故规则以内容指纹（Hash）登记，运行开始即锁定，运行后改
// 规则一律拒绝。

// ErrRulesLocked：本轮海选的判定规则已锁定，运行结束后不得再改。
var ErrRulesLocked = errors.New("mining: governance rules are locked for this run")

// GovernanceRules 是一轮海选的判定规则（可调参数的那部分）。
type GovernanceRules struct {
	// Alpha 是多重检验校正后的显著性水平（默认 DefaultAlpha）。
	Alpha float64 `json:"alpha"`
	// MinRetention 是样本外 IC 幅度保留比的下限（默认 DefaultMinRetention）。
	MinRetention float64 `json:"min_retention"`
}

// DefaultGovernanceRules 是出厂规则（与 DefaultAlpha / DefaultMinRetention 同值）。
func DefaultGovernanceRules() GovernanceRules {
	return GovernanceRules{Alpha: DefaultAlpha, MinRetention: DefaultMinRetention}
}

// Validate 校验规则落在可解释范围内（fail-closed：越界不是「更严格」，是没意义）。
func (r GovernanceRules) Validate() error {
	if !(r.Alpha > 0 && r.Alpha < 1) {
		return fmt.Errorf("governance rules: alpha=%v out of (0,1)", r.Alpha)
	}
	if !(r.MinRetention > 0 && r.MinRetention <= 1) {
		return fmt.Errorf("governance rules: min_retention=%v out of (0,1]", r.MinRetention)
	}
	return nil
}

// Hash 返回规则的版本指纹（由内容派生；改任一位即变）。
func (r GovernanceRules) Hash() string {
	canonical := fmt.Sprintf("mining-governance-rules\x00alpha=%.10f\x00min_retention=%.10f", r.Alpha, r.MinRetention)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// PreRegisterRules 在运行前登记本轮判定规则。运行开始后再调 → ErrRulesLocked。
//
// 规则先于结果登记是这条接口的**全部**意义：一件事先声明门槛的流程，「没
// 过」才有信息量。
func (p *Pipeline) PreRegisterRules(r GovernanceRules) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if p.rulesLocked {
		return fmt.Errorf("%w: hash=%s，本轮不接受新规则（%s）", ErrRulesLocked, p.rulesHash, r.Hash())
	}
	p.rules, p.rulesHash = r, r.Hash()
	return nil
}

// Rules 返回本轮实际使用的规则与指纹（未预注册时是出厂默认）。
func (p *Pipeline) Rules() (GovernanceRules, string) { return p.rules, p.rulesHash }

// normalCDF 是标准正态分布的累积分布函数：Φ(x) = ½(1 + erf(x/√2))。
// 与 pkg/ai/validation 的算法一致（同一把尺子）。
func normalCDF(x float64) float64 {
	return 0.5 * (1 + math.Erf(x/math.Sqrt2))
}

