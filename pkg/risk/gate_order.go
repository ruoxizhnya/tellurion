package risk

// V-42.P4 / I-V42.P4：闸门链的**唯一顺序来源**与顺序版本化。
//
// ─── 为什么是两类，不是一条编号链 ──────────────────────────────────
//
// vision（v2-0-vision-register.md:649）对 V-42 的原文是「随后经冷静期、换手预算
// 与硬边界裁剪」——三样并列，没有给全集顺序；高层设计（v2-0-high-level-design.md:1002）
// 把冷静期与换手并成一项、熔断排在最后；实现设计（v2-0-implementation-design.md:857）
// 又把「陈旧的预测」排在最前。三份文本互相矛盾，2026-12-01 裁决按 vision 优先：
//
//   - **否决类（veto）**：命中即拒，**不产出权重**。固定顺序
//     输入新鲜度 → 熔断 → 冷静期。
//   - **裁剪类（clip）**：只能收紧、单调只减。固定顺序
//     换手预算 → 硬边界 → 流动性。
//
// 两种语义混在一条链里，调用方与报告就分不清「没通过」（根本没有可执行权重）与
// 「被削了」（有可执行权重，但比请求小）；而且否决必须先跑：状态机不该在注定被拒
// 的请求上空转，裁剪也不该给一个终将被熔断拒掉的单算出可执行量。裁决全文见
// `docs/design/adr-046-amendment-gate-order.md`。
//
// ─── 顺序是契约：改顺序必须能被判据检出 ────────────────────────────
//
// 顺序不是代码里的调用次序，而是**带版本的身份**：`GateOrderVersion` 是人写的
// 标签，`GateOrderHash` 是对「类别/名称/位置」规范化渲染后的内容摘要。只有标签时，
// 调换两道门没人发现；只有摘要时，说不清是哪一版。两者一起进 provenance（
// `pkg/backtest.ClipProvenance`），一次 run 用哪一版顺序才可回查。
//
// 旧版本处置：**拒绝、不兼容**。记录版本与当前实现不一致时，重算一律拒并报
// 「不可比」——不许静默按新顺序重跑出数（那会让两份不同顺序的数字看起来可比）。

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// GateClass 是闸门语义类别（否决 / 裁剪）。
type GateClass string

const (
	// GateClassVeto 是否决类：命中即拒，不产出权重。
	GateClassVeto GateClass = "veto"
	// GateClassClip 是裁剪类：只能收紧，单调只减。
	GateClassClip GateClass = "clip"
)

// Gate 是闸门标识（拒绝时必须点名是哪一道）。
type Gate string

const (
	// GateFreshness 是输入新鲜度闸门（预测/行情过期即拒）。
	GateFreshness Gate = "freshness"
	// GateBreaker 是熔断接管闸门。
	GateBreaker Gate = "breaker"
	// GateCooldown 是冷静期闸门。
	GateCooldown Gate = "cooldown"
	// GateTurnover 是日度换手预算闸门。
	GateTurnover Gate = "turnover"
	// GateBounds 是参数硬边界闸门（权重上限 / 杠杆上限 / 版本缺失）。
	GateBounds Gate = "bounds"
	// GateLiquidity 是流动性闸门（ADT 未知 / 参与率截断到 0）。
	GateLiquidity Gate = "liquidity"
)

// GateStep 是闸门在**整链**里的位置（Position 为 0 基全局序号）。
type GateStep struct {
	Class    GateClass
	Gate     Gate
	Position int
}

// gateOrderSteps 是**唯一**的顺序定义：别处不许再排一遍。
//
// 改它的代价：`GateOrderHash` 变 ⇒ golden 用例红；`GateOrderVersion` 必须同时升，
// 否则「同版本不同顺序」无法审计。
var gateOrderSteps = []GateStep{
	{Class: GateClassVeto, Gate: GateFreshness, Position: 0},
	{Class: GateClassVeto, Gate: GateBreaker, Position: 1},
	{Class: GateClassVeto, Gate: GateCooldown, Position: 2},
	{Class: GateClassClip, Gate: GateTurnover, Position: 3},
	{Class: GateClassClip, Gate: GateBounds, Position: 4},
	{Class: GateClassClip, Gate: GateLiquidity, Position: 5},
}

// GateOrderSteps 返回整链的副本（调用方不得通过它改顺序）。
func GateOrderSteps() []GateStep {
	out := make([]GateStep, len(gateOrderSteps))
	copy(out, gateOrderSteps)
	return out
}

// GateStepsInClass 返回某一类闸门，顺序仍是整链的相对顺序。
func GateStepsInClass(class GateClass) []GateStep {
	var out []GateStep
	for _, step := range gateOrderSteps {
		if step.Class == class {
			out = append(out, step)
		}
	}
	return out
}

// GateOrderVersion 是本实现的闸门顺序版本。
//
// 什么时候必须升：任何「会让同一份输入走过不同顺序」的改动 —— 调换两道、增删一道、
// 把某道门在两类之间搬动。升版本之后旧 run 与新 run **不可直接比较**。
const GateOrderVersion = "gate-order-v1"

// RenderGateOrder 返回顺序的规范化渲染：每行 `<class>/<gate>@<position>`，`\n` 连接，
// 无空格、无尾随换行。规则写死，改渲染规则等于改 hash 口径，必须升版本。
func RenderGateOrder() string {
	var b strings.Builder
	for i, step := range gateOrderSteps {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s/%s@%d", step.Class, step.Gate, step.Position)
	}
	return b.String()
}

// GateOrderHash 返回顺序身份的内容摘要：sha256(version + "\n" + render)，hex。
func GateOrderHash() string {
	sum := sha256.Sum256([]byte(GateOrderVersion + "\n" + RenderGateOrder()))
	return hex.EncodeToString(sum[:])
}

// ErrGateOrderIncomparable 是「顺序版本不可比」的哨兵错误。
//
// 为什么不是普通 error：调用方（重算入口 / provenance 校验）必须能判定「这不是
// 数据坏了，是口径变了」，从而拒绝出数而不是重试。
var ErrGateOrderIncomparable = errors.New(
	"risk: 闸门顺序不可比 —— 记录的 gate_order_version 与当前实现不一致，禁止按新顺序重算")

// RequireGateOrder 校验记录的顺序身份与当前实现一致；不一致即「不可比」。
func RequireGateOrder(version, hash string) error {
	if version == "" || hash == "" {
		return fmt.Errorf("%w（记录缺少 gate_order_version/gate_order_hash：%q/%q）",
			ErrGateOrderIncomparable, version, hash)
	}
	if version != GateOrderVersion {
		return fmt.Errorf("%w（记录 %q，当前 %q）", ErrGateOrderIncomparable, version, GateOrderVersion)
	}
	if hash != GateOrderHash() {
		return fmt.Errorf("%w（记录 hash %s，当前 %s —— 版本号没换但顺序被改过）",
			ErrGateOrderIncomparable, hash, GateOrderHash())
	}
	return nil
}

// ── 适用闸门集：按订单来源显式声明 ──────────────────────────────────
//
// 「走到」不等于「每道门都适用」。手工单没有预测、没有 ADT、没有熔断触发源 ——
// 这不是闸门失效，是**这一类订单没有这条输入腿**。适用集必须显式声明在调用点
// （`GatePreset`），不能靠「没传就是跳过」；不适用的门是第三种状态
// （`GateStatusNotEvaluated`），既不算通过，也不因缺输入把整单拒掉。
//
// 删/改适用集不是「改一个数组」：`presetGolden` 逐条钉死每一类的适用集与不适用
// 原因，改动即红；真要改，必须在 ADR 里写台账与裁决依据。

// OrderSource 是订单来源（适用闸门集的键）。
type OrderSource string

const (
	// SourceStrategyRun 是策略 run（参数包经后处理链进入执行）：六道门全适用。
	SourceStrategyRun OrderSource = "strategy_run"
	// SourceManualOrder 是手工单（HTTP `/api/execution/orders`）：今天没有一条
	// 输入腿（见各门的不适用原因），全部落第三态，并登记 P0 前置单。
	SourceManualOrder OrderSource = "manual_order"
)

// GateStatus 是单道闸门在一次裁决里的状态。
type GateStatus string

const (
	// GateStatusPass 表示评估过且通过（**只有真评估过才允许出现**）。
	GateStatusPass GateStatus = "pass"
	// GateStatusReject 表示评估过且拒绝。
	GateStatusReject GateStatus = "reject"
	// GateStatusNotEvaluated 表示本次裁决**没有评估**这道门（第三态，不是通过）。
	GateStatusNotEvaluated GateStatus = "not_evaluated"
)

// GateAssessment 是一道门在一次裁决里的结论（每次裁决都逐门产出，含未评估的）。
type GateAssessment struct {
	Gate     Gate       `json:"gate"`
	Class    GateClass  `json:"class"`
	Position int        `json:"position"`
	Status   GateStatus `json:"status"`
	// Reason 在 reject / not_evaluated 时必填：前者是拒绝原因，后者是「为什么不适用」。
	Reason string `json:"reason,omitempty"`
}

// GatePreset 是「订单来源 → 适用闸门集」的显式声明。
type GatePreset struct {
	Source OrderSource
	// Applicable 是本来源适用的闸门（必须是整链的子集，且保持整链相对顺序）。
	Applicable []GateStep
	// NotEvaluated 记录其余闸门的不适用原因（必须覆盖全部剩余闸门，原因非空）。
	NotEvaluated map[Gate]string
}

// StrategyRunPreset 返回策略 run 的适用集：六道门全部适用。
func StrategyRunPreset() GatePreset {
	steps := GateOrderSteps()
	return GatePreset{Source: SourceStrategyRun, Applicable: steps, NotEvaluated: map[Gate]string{}}
}

// ManualOrderPreset 返回手工单的适用集：今天只有**硬边界**能真判。
//
// 为什么边界能判（2026-12-01 判定）：它的输入腿已在场 —— 账户权益、参考价、
// 单票权重上限都被 `CheckOrder` 使用（`PortfolioReader` + `Policy`），handler 用
// `quantity × 参考价 / 权益` 折出目标权重即可。装配口径见 `ManualOrderBounds`。
//
// 其余五道仍不适用，原因逐条写清「缺的是触发源/取数口，不是补一个默认值」，
// 并指向 P0 前置单 `CORE-V2-W5-V42-MANUAL-ORDER-SOURCES`。补上任何一条之后，
// 改动必须同时改这里、golden 用例与 ADR 台账。
func ManualOrderPreset() GatePreset {
	var boundsStep GateStep
	for _, step := range GateOrderSteps() {
		if step.Gate == GateBounds {
			boundsStep = step
			break
		}
	}
	return GatePreset{
		Source:     SourceManualOrder,
		Applicable: []GateStep{boundsStep},
		NotEvaluated: map[Gate]string{
			GateFreshness: "手工单没有预测输入，也没有行情时戳取数口（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES 补触发源）",
			GateBreaker:   "手工单路径没有权益曲线观测生产者（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES 补触发源）",
			GateCooldown:  "手工单没有标的/策略冷却触发源（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES 补触发源）",
			GateTurnover:  "手工单路径没有日度换手记账面（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES 补触发源）",
			GateLiquidity: "参与率上限未登记（parameter_bounds.participation_cap 缺键）—— 流动性门不在适用集，不阻塞下单（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES 补 ADT 取数口）",
		},
	}
}

// ManualOrderPresetWithBreakerTakeover 是手工单在**接管态读面已接线**时的适用集：
// 硬边界（V-33） + 熔断（V-36，只裁决接管态）。
//
// 「只裁决接管态」是刻意的窄化（见 `BreakerConfig.TakeoverOnly`）：熔断门能回答
// 「账户现在是否处于接管态」（持久化真相），不能回答「今天亏得是否超过阈值」
// （那要上游权益观测生产者）。所以它通过时 reason 会写明这条边界，报告不得把
// `pass` 读成「亏损未超限」。
//
// 默认的 `ManualOrderPreset()` 保持不变：读面没接线时熔断门必须报 `not_evaluated`，
// 两套适用集由装配层按「本链真的装了什么」选择，不由运行期猜。
func ManualOrderPresetWithBreakerTakeover() GatePreset {
	preset, err := ManualOrderPresetWith(GateBreaker)
	if err != nil {
		// 参数是常量，构造失败只可能是本文件写错（不是运行期状态），直接 panic 更诚实。
		panic(err)
	}
	return preset
}

// ManualOrderPresetWith 返回手工单在**额外接线若干门**之后的适用集。
//
// `gates` 只允许列「装配层真的装了源」的门；其余仍留在 `NotEvaluated` 并保留原因。
// 适用集的顺序永远取自 `GateOrderSteps()`（不按调用方给的参数顺序），否则链顺序
// 会随装配代码的书写次序漂移。
func ManualOrderPresetWith(gates ...Gate) (GatePreset, error) {
	preset := ManualOrderPreset()
	wired := make(map[Gate]bool, len(gates))
	for _, gate := range gates {
		if _, ok := preset.NotEvaluated[gate]; !ok {
			return GatePreset{}, fmt.Errorf(
				"risk: 门 %s 在手工单适用集里既不是「不适用」也无法登记为适用 —— 认不出的门不得跳过得过", gate)
		}
		if wired[gate] {
			return GatePreset{}, fmt.Errorf("risk: 门 %s 被重复声明为适用", gate)
		}
		wired[gate] = true
	}
	keep := make(map[Gate]bool, len(preset.Applicable)+len(wired))
	for _, step := range preset.Applicable {
		keep[step.Gate] = true
	}
	for gate := range wired {
		keep[gate] = true
	}
	applicable := make([]GateStep, 0, len(keep))
	for _, step := range GateOrderSteps() {
		if keep[step.Gate] {
			applicable = append(applicable, step)
		}
	}
	preset.Applicable = applicable
	for gate := range wired {
		delete(preset.NotEvaluated, gate)
	}
	if err := preset.Validate(); err != nil {
		return GatePreset{}, err
	}
	return preset, nil
}

// PresetFor 按来源返回适用集；未知来源返回错误（认不出的来源不得默认全适用）。
func PresetFor(source OrderSource) (GatePreset, error) {
	switch source {
	case SourceStrategyRun:
		return StrategyRunPreset(), nil
	case SourceManualOrder:
		return ManualOrderPreset(), nil
	default:
		return GatePreset{}, fmt.Errorf("risk: 未知订单来源 %q（只接受 strategy_run / manual_order）—— 认不出来源不得默认全适用", source)
	}
}

// Validate 校验适用集声明自身可用：子集、保持整链顺序、剩余闸门必须有原因。
func (p GatePreset) Validate() error {
	if p.Source == "" {
		return fmt.Errorf("risk: 适用闸门集缺少订单来源")
	}
	declared := map[Gate]int{}
	for _, step := range p.Applicable {
		if _, dup := declared[step.Gate]; dup {
			return fmt.Errorf("risk: 适用闸门集 %s 重复声明 %s", p.Source, step.Gate)
		}
		declared[step.Gate] = step.Position
	}
	lastPos := -1
	for _, step := range p.Applicable {
		if step.Position < lastPos {
			return fmt.Errorf("risk: 适用闸门集 %s 的声明顺序与整链不一致（%s 的位置 %d）",
				p.Source, step.Gate, step.Position)
		}
		lastPos = step.Position
	}
	lastPos = -1
	for _, step := range gateOrderSteps {
		at, ok := declared[step.Gate]
		if !ok {
			if strings.TrimSpace(p.NotEvaluated[step.Gate]) == "" {
				return fmt.Errorf("risk: 适用闸门集 %s 既没声明 %s 适用，也没写不适用原因 —— 缺省不得等于跳过", p.Source, step.Gate)
			}
			continue
		}
		if at != step.Position {
			return fmt.Errorf("risk: 适用闸门集 %s 里 %s 的位置是 %d，整链是 %d —— 适用集不得重排顺序",
				p.Source, step.Gate, at, step.Position)
		}
		if at < lastPos {
			return fmt.Errorf("risk: 适用闸门集 %s 的顺序与整链不一致", p.Source)
		}
		lastPos = at
		if strings.TrimSpace(p.NotEvaluated[step.Gate]) != "" {
			return fmt.Errorf("risk: 适用闸门集 %s 同时声明 %s 适用与不适用", p.Source, step.Gate)
		}
	}
	for gate := range p.NotEvaluated {
		if _, ok := declared[gate]; ok {
			continue
		}
		if !knownGate(gate) {
			return fmt.Errorf("risk: 适用闸门集 %s 写了未知闸门 %q 的不适用原因", p.Source, gate)
		}
	}
	return nil
}

// WithNotEvaluatedReason 改写某道**不适用**门的原因，返回副本（原集不动）。
//
// 用途只有一种：装配层知道得比默认原因更具体。例：新鲜度的取数口已接线、但阈值
// 制度参数没配 —— 默认原因「没有行情时戳取数口」就已经不准确了，不适用原因必须
// 换成「阈值未配置」，否则读者会把「制度参数没配」误读成「取数口没接」，进而
// 以为补一条数据面就能让这道门开始判。
//
// 它**不能**把不适用的门改成适用：gate 已在 Applicable 里、或 reason 为空，都报错。
func (p GatePreset) WithNotEvaluatedReason(gate Gate, reason string) (GatePreset, error) {
	if strings.TrimSpace(reason) == "" {
		return GatePreset{}, fmt.Errorf("risk: 适用闸门集 %s 想给 %s 改写不适用原因，但原因是空的 —— 缺省不得等于跳过", p.Source, gate)
	}
	if p.Applies(gate) {
		return GatePreset{}, fmt.Errorf(
			"risk: 适用闸门集 %s 已声明 %s 适用，不能再写不适用原因 —— 要改口径请先把它从 Applicable 摘掉", p.Source, gate)
	}
	if _, ok := p.NotEvaluated[gate]; !ok {
		return GatePreset{}, fmt.Errorf("risk: 适用闸门集 %s 的不适用集合里没有 %s —— 认不出的门不得随手加原因", p.Source, gate)
	}
	out := GatePreset{Source: p.Source}
	out.Applicable = append([]GateStep(nil), p.Applicable...)
	out.NotEvaluated = make(map[Gate]string, len(p.NotEvaluated))
	for k, v := range p.NotEvaluated {
		out.NotEvaluated[k] = v
	}
	out.NotEvaluated[gate] = reason
	if err := out.Validate(); err != nil {
		return GatePreset{}, err
	}
	return out, nil
}

// Applies 报告某道门在本来源下是否适用。
func (p GatePreset) Applies(gate Gate) bool {
	for _, step := range p.Applicable {
		if step.Gate == gate {
			return true
		}
	}
	return false
}

// knownGate 报告 gate 是整链里的闸门。
func knownGate(gate Gate) bool {
	for _, step := range gateOrderSteps {
		if step.Gate == gate {
			return true
		}
	}
	return false
}
