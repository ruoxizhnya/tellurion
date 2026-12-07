package risk

// V-33.P1 / V-33.P4 / V-34.P2 的最小可验收切片：**唯一裁剪器**（ADR-046 D3）。
//
// 为什么宿主是 core 的 `pkg/risk` 而不是 risk 仓：ADR-046 §5.3 —— core 不能 import
// `tellurion-risk/internal/rule`，且既有护栏禁止 core 在缺 RiskManager 时回连 risk
// 服务（`pkg/backtest/risk_remote_fallback_guard_test.go`）。裁剪器若落在 risk 侧，
// 「唯一入口」物理上不可达；执行必须留在 core 进程内。
//
// 三条纪律：
//   - 只依赖纯数值（不 import risk internal、不发起远程调用、不读时钟）；
//   - 裁剪是**参数包**进入执行前的唯一入口，与 `CheckOrder`（订单级裁决：数量/
//     停牌/单票权重）不是一回事，二者不得互相替代（ADR-046 §5.4）；
//   - 边界必须带版本号：改边界 = 新版本，不得原地改（`BoundsVersion` 缺省即拒绝，
//     否则「同一份参数被两次不同的边界裁过」在审计上无法区分）。
//
// fail-closed 的落点：任何「算不出来」的事实（ADT 未知、价格非正、权益非正、
// 版本缺失）都返回错误，绝不退化成「没有约束」。这正是 V-34 的不变量：未知流动性
// 不得被当成「无流动性约束」。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
)

// Bounds 是参数包的硬边界（`parameter_bounds` 规则在 core 执行侧的最小字段集）。
//
// 只放**执行必须**的四项：单票权重上限、杠杆上限、参与率上限、边界版本。
// 行业/风格暴露、止损区间等其余字段属于 V-33.P3/P6 的完整裁剪面，由那条线扩展
// 本结构，不在这里prejudge。
type Bounds struct {
	// MaxPositionWeight 是单票目标权重上限，取值 (0,1]。
	MaxPositionWeight float64
	// MaxLeverage 是杠杆上限，取值 >=1（1 = 不允许融资）。
	MaxLeverage float64
	// ParticipationCap 是单笔可占当日成交量的比例，取值 (0,1]。
	ParticipationCap float64
	// BoundsVersion 是边界版本标识（进快照 hash 与 provenance）；空 = 拒绝。
	BoundsVersion string
}

// Validate 校验边界**整体**可用（权重/杠杆组 + 参与率组）。
//
// 需要同时走硬边界门与流动性门的调用方（`Clip`、`EvaluateClip`）用它；
// 只走其中一道的调用方必须用下面两个按门拆开的校验（ADR-046 补篇 §11）：
// 参与率只被流动性门消费，流动性门不适用时「参与率未配置」不是缺配置。
func (b Bounds) Validate() error {
	if err := b.ValidateWeightLeverage(); err != nil {
		return err
	}
	return b.ValidateParticipation()
}

// ValidateWeightLeverage 只校验**硬边界门**消费的字段：版本 + 单票权重上限 + 杠杆上限。
//
// 拆开的理由：手工单路径没有 ADT 取数口，流动性门不适用，参与率在这一侧没有
// 配置来源；若仍强制它齐备，装配方就只能编一个参与率，那是把「不需要」洗成
// 「有约束」。
func (b Bounds) ValidateWeightLeverage() error {
	if b.BoundsVersion == "" {
		return fmt.Errorf("risk: 参数边界缺少 bounds_version —— 改边界必须换版本，没有版本号的边界无法审计（ADR-046 D3）")
	}
	if !positive(b.MaxPositionWeight) || b.MaxPositionWeight > 1 {
		return fmt.Errorf("risk: MaxPositionWeight 必须落在 (0,1]，得到 %v", b.MaxPositionWeight)
	}
	if !positive(b.MaxLeverage) || b.MaxLeverage < 1 {
		return fmt.Errorf("risk: MaxLeverage 必须 >=1（1 = 不允许融资），得到 %v", b.MaxLeverage)
	}
	return nil
}

// ValidateParticipation 只校验**流动性门**消费的参与率上限。
func (b Bounds) ValidateParticipation() error {
	if !positive(b.ParticipationCap) || b.ParticipationCap > 1 {
		return fmt.Errorf("risk: ParticipationCap 必须落在 (0,1]，得到 %v", b.ParticipationCap)
	}
	return nil
}

// VersionHash 返回边界**内容**的稳定摘要（sha256 hex）。
//
// 版本号是人写的标签，hash 是实际数值的指纹，两者缺一不可：
//   - 只有版本号：有人原地改数值却不换版本，审计上两次裁剪看起来「同一版」；
//   - 只有 hash：能发现数值变了，但说不出「这是哪一版」。
//
// 规范化串用 strconv 的最短往返格式（'g', -1），保证同一份数值在任何平台上
// 得到同一个 hash；改数值语义必须换版本号（`Validate` 只挡空版本，
// 「改了就换版本」是人必须遵守的纪律，hash 是发现违约的手段）。
func (b Bounds) VersionHash() string {
	canonical := "version=" + b.BoundsVersion +
		"|max_weight=" + strconv.FormatFloat(b.MaxPositionWeight, 'g', -1, 64) +
		"|max_leverage=" + strconv.FormatFloat(b.MaxLeverage, 'g', -1, 64) +
		"|participation=" + strconv.FormatFloat(b.ParticipationCap, 'g', -1, 64)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// ClipRequest 是一次「参数包进入执行前」的裁剪请求。
//
// `TargetWeight` 是策略给出的目标权重（研究/模型侧），`ADT` 是当日可交易量的口径
// （V-34.P1 的 20 日中位成交量，由调用方按单一口径算出后传入 —— 本函数不自己
// 算 ADT，否则就成了第二套流动性口径）。
type ClipRequest struct {
	Symbol       string
	TargetWeight float64
	Leverage     float64
	Price        float64
	Equity       float64
	ADT          float64
}

// ClipResult 是裁剪后的可执行参数；`Clipped` 为真时 `Reasons` 点名被裁的维度。
type ClipResult struct {
	Symbol   string
	Weight   float64
	Quantity float64
	Clipped  bool
	Reasons  []string
	// BoundsVersion / BoundsHash 是**产生本次结果**的边界身份（I-V33.P4）。
	//
	// 审计问题永远是「这笔成交量是被哪一版、哪一组数值裁出来的」：只留版本号时，
	// 原地改数值的边界无法被发现；只留 hash 时，说不清是哪一版。两者随结果一起
	// 走，provenance 才有东西可记（`pkg/backtest.ClipProvenance`）。
	BoundsVersion string
	BoundsHash    string
}

// ClipFailure 是裁剪失败的结构化原因：`Gate` 指出是哪道闸门拒的。
//
// 为什么需要它：防火墙要如实回报「哪道闸门拒了」。靠匹配错误字符串来分类会把
// 判据绑死在措辞上（改一句文案就换一道闸门），所以分类在这里一次定死。
type ClipFailure struct {
	Gate Gate
	Err  error
}

// Error 实现 error。
func (e *ClipFailure) Error() string { return e.Err.Error() }

// Unwrap 让 errors.Is/As 能穿透到原始错误。
func (e *ClipFailure) Unwrap() error { return e.Err }

// failClip 构造一条带闸门归属的裁剪失败。
func failClip(gate Gate, format string, args ...any) error {
	return &ClipFailure{Gate: gate, Err: fmt.Errorf(format, args...)}
}

// Clip 是裁剪类（边界 → 流动性）的**单点实现**（ADR-046 D3）。
//
// 它不是顺序源：整链的顺序来自 `GateOrderSteps()`，`Clip` 只是「没有换手预算、
// 也没有否决类状态」的调用方使用的两步组合（`OrderChain.EvaluateClip` 用的也是
// 同一份 `clipState`，不是第二套数学）。
//
// 两步内部的顺序固定：版本/边界可用性 → 权重上限 → 杠杆硬边界 → 流动性上限 →
// 可行性。顺序有意义：先拒绝「不可用的边界」，再裁；否则一个零参与率会被裁成
// 「成交 0 股」，看起来像正常裁剪，实际是配置坏了。
func Clip(req ClipRequest, bounds Bounds) (ClipResult, error) {
	if err := bounds.Validate(); err != nil {
		return ClipResult{}, failClip(GateBounds, "%s", err)
	}
	state := newClipState(OrderChainRequest{
		Symbol:       req.Symbol,
		TargetWeight: req.TargetWeight,
		Leverage:     req.Leverage,
		Price:        req.Price,
		Equity:       req.Equity,
		ADT:          req.ADT,
	})
	if err := runClipGate(&state, GateBounds, bounds); err != nil {
		return ClipResult{}, err
	}
	if err := runClipGate(&state, GateLiquidity, bounds); err != nil {
		return ClipResult{}, err
	}
	return state.result(bounds), nil
}

// runClipGate 执行一道裁剪门；拒绝折成 `*ClipFailure`（点名闸门）。
func runClipGate(state *clipState, gate Gate, bounds Bounds) error {
	var reject string
	var err error
	switch gate {
	case GateTurnover:
		err = state.applyTurnover()
	case GateBounds:
		reject, err = state.applyBounds(bounds)
	case GateLiquidity:
		reject, err = state.applyLiquidity(bounds)
	default:
		return fmt.Errorf("risk: 未知裁剪闸门 %q —— 认不出不得跳过", gate)
	}
	if err != nil {
		return err
	}
	if reject != "" {
		return failClip(gate, "%s", reject)
	}
	return nil
}

// floorToShare 把股数向下取整（交易所只接受整股申报）。
func floorToShare(v float64) float64 { return math.Floor(v) }

// positive 报告 v 是有限正数。
func positive(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

// finite 报告 v 不是 Inf/NaN（0 与负数算有限）。
func finite(v float64) bool { return !math.IsInf(v, 0) && !math.IsNaN(v) }
