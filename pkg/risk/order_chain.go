package risk

// V-42.P4 / I-V42.P4：闸门链的**唯一执行入口**。
//
// 执行顺序不在这里写死，而是逐道走 `GateOrderSteps()`（唯一顺序来源）；本文件只
// 负责「每一道门怎么判」。`Firewall.Admit` 与 `ClipToBudget` 都委派到这里，
// 它们不再各自排一遍顺序（2026-12-01 裁决：单点归属）。
//
// 三个入口，一条顺序源：
//   - `Evaluate`      整链（否决类 + 裁剪类），策略 run 的订单路径；
//   - `EvaluateClip`  只走裁剪类，给已经过完否决类的调用方（如换手预算单点）；
//   - 都不接受「自己再排一次」——它们都在 `GateOrderSteps()` 上过滤，不是另立顺序。
//
// 失败语义：
//   - **业务拒绝**走 `OrderChainDecision`（Allowed=false + Gate + Reason），不是 error；
//   - **装配/内部错误**才返回 error（声明适用却没配置、来源未知、状态机坏了）；
//   - 否决类命中 ⇒ `Decision.Clip` 保持零值（不产出权重）；
//   - 裁剪类只收紧：每一步只会把权重/手数往下调（`TestPostprocessOrder` 逐门对拍）。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
)

// OrderChainConfig 是闸门链的装配输入。
//
// 某一道门的配置「零值」= 未配置；`NewOrderChain` 不因未配置而报错（手工单今天
// 没有一条输入腿，它确实不需要任何一个配置），但 `Evaluate` 会拒绝执行「声明适用
// 却没配置」的组合 —— 缺省不等于跳过。
type OrderChainConfig struct {
	Bounds Bounds
	// Freshness 是**按墙钟**计龄的新鲜度阈值（旧实现，策略 run 路径在用）。
	Freshness FreshnessConfig
	// SessionFreshness 是**按交易时钟**计龄的新鲜度判据（E-V42-7，手工单路径）。
	//
	// 两套语义互斥：同时配置即装配错误 —— 同一份价不能既按墙钟、又按交易时钟判
	// （同一份输入会得出两个「新鲜」定义）。装上它之后，新鲜度门的三种结局是
	// pass（两条上界都满足）/ reject（真的陈旧或未来时戳）/ not_evaluated
	// （缺 as-of、缺决策时刻、日历读不到/不认识当天/与行情源矛盾）——
	// **不可判绝不记 pass**。
	SessionFreshness *SessionFreshnessConfig
	// Cooldown 是**内存**冷静期状态机（确定性 tick，回测/策略 run 用）。
	//
	// 它只对「同一个 run 内自己推进 tick」的调用方成立；冷启动时它是空表，把它
	// 当成「没在冷却」等于每次重启清空库里的冷却 —— 实盘入口必须用
	// `PersistentCooldown`（见下）。
	Cooldown CooldownConfig
	// PersistentCooldown 是冷静期的**持久化读面**（真相 = 状态行 + 放行记录）。
	//
	// 装上它之后，冷静期门按库判三态：active ⇒ reject；读不到/unknown ⇒ reject
	// （未知不是未冷却）；明确 clear（无记录 / 已解除 / 窗口已到期）⇒ pass。
	// 与内存 `Cooldown` 互斥：同一道门不许有两个真相源。
	PersistentCooldown    *PersistentCooldown
	Breaker               BreakerConfig
	TurnoverDailyFraction float64
	// TurnoverLedger 是换手门的**账本读面**（当日已用的真相在库里的 `SUM(notional)`）。
	//
	// 装上它之后，换手门按账本判：未开账/读不到/内存已用与库内不一致 ⇒ reject；
	// 明确开账且未超限 ⇒ pass；超限 ⇒ reject 并点名已用/上限。判据是**strict**的 ——
	// 不裁剪、不记账（账本是真相，裁剪一个手工单的数量等于替用户改单）。
	// 没装它时保持原裁剪语义（策略 run 的 `TurnoverBudget`）。
	TurnoverLedger TurnoverLedger
	// TurnoverAccountID 是换手账的账户作用域（换手是账户级口径，不是标的级）。
	//
	// 挂 `TurnoverLedger` 时必须给：缺账户只能拒，不许拿空串当默认账户。
	TurnoverAccountID string
	// Presets 覆盖某来源的**默认适用集**（不传即用 `PresetFor` 的默认声明）。
	//
	// 为什么需要它：适用集必须与「本链真的装了什么」一致 —— 接管态读面没接线时，
	// 熔断门对某来源只能报 not_evaluated；接线了才配改成适用。默认集只是其中一种
	// 装配形态，装配层据此显式声明，而不是让 `Evaluate` 猜。
	Presets []GatePreset
}

// OrderChain 是闸门链的执行器（状态机：冷静期 / 熔断 / 换手预算）。
type OrderChain struct {
	bounds    Bounds
	freshness FreshnessConfig
	// sessionFreshness 非 nil 时，新鲜度门改由交易时钟判据裁决（与 freshness 互斥）。
	sessionFreshness *SessionFreshnessConfig
	cooldown         *CooldownState
	// persistentCooldown 非 nil 时，冷静期门改由持久化读面裁决（手工单路径）。
	persistentCooldown *PersistentCooldown
	breaker            *BreakerState
	budget             *TurnoverBudget
	// turnoverLedger 非 nil 时，换手门改由账本读面裁决（手工单路径）。
	turnoverLedger    TurnoverLedger
	turnoverAccountID string

	configured map[Gate]bool
	presets    map[OrderSource]GatePreset
}

// NewOrderChain 装配闸门链：配了的门做配置校验，配错即失败。
func NewOrderChain(cfg OrderChainConfig) (*OrderChain, error) {
	chain := &OrderChain{configured: map[Gate]bool{}}

	if cfg.Bounds.BoundsVersion != "" {
		// 按门校验（ADR-046 补篇 §11）：权重/杠杆组在边界门适用时必须齐；
		// 参与率只在流动性门适用时要求（见下方 configured[GateLiquidity]）。
		if err := cfg.Bounds.ValidateWeightLeverage(); err != nil {
			return nil, err
		}
		chain.bounds = cfg.Bounds
		chain.configured[GateBounds] = true
	}
	if cfg.Freshness.MaxAge != 0 && cfg.SessionFreshness != nil {
		return nil, fmt.Errorf(
			"risk: 新鲜度同时配了两套判据（墙钟 MaxAge 与交易时钟 SessionFreshness）—— 同一份价不能有两个「新鲜」定义，只许留一个")
	}
	if cfg.SessionFreshness != nil {
		if err := cfg.SessionFreshness.Validate(); err != nil {
			return nil, err
		}
		chain.sessionFreshness = cfg.SessionFreshness
		chain.configured[GateFreshness] = true
	}
	if cfg.Freshness.MaxAge != 0 {
		if err := cfg.Freshness.Validate(); err != nil {
			return nil, err
		}
		chain.freshness = cfg.Freshness
		chain.configured[GateFreshness] = true
	}
	if cfg.PersistentCooldown != nil {
		if cfg.Cooldown.Scope != "" || cfg.Cooldown.Window != 0 {
			return nil, fmt.Errorf(
				"risk: 冷静期同时配了内存状态机与持久化读面 —— 同一道门不许有两个真相源，只许留一个")
		}
		chain.persistentCooldown = cfg.PersistentCooldown
		chain.cooldown = cfg.PersistentCooldown.State()
		chain.configured[GateCooldown] = true
	} else if cfg.Cooldown.Scope != "" || cfg.Cooldown.Window != 0 {
		cooldown, err := NewCooldownState(cfg.Cooldown)
		if err != nil {
			return nil, err
		}
		chain.cooldown = cooldown
		chain.configured[GateCooldown] = true
	}
	// 熔断门的装配条件是「本配置声明了至少一个维度」：登记值或显式关闭开关。
	// 未登记（nil）不等于关闭 —— 装上来之后 `CheckOpen` 会把它判成「不可判」，
	// 而不是悄悄当作「没超限」（2026-12-01 三态订正）。
	if cfg.Breaker.HasAnyDimension() {
		breaker, err := NewBreakerState(cfg.Breaker)
		if err != nil {
			return nil, err
		}
		chain.breaker = breaker
		chain.configured[GateBreaker] = true
	}
	if cfg.TurnoverDailyFraction != 0 {
		budget, err := NewTurnoverBudget(cfg.TurnoverDailyFraction)
		if err != nil {
			return nil, err
		}
		chain.budget = budget
		chain.configured[GateTurnover] = true
	}
	if cfg.TurnoverLedger != nil {
		// 账本与口径必须同时给出：开账要冻结「当日权益 × 日度比例」，缺比例就开不出
		// 一份有意义的额度；缺账户则连账的键都不成立（换手是账户级口径）。
		if cfg.TurnoverDailyFraction == 0 {
			return nil, fmt.Errorf(
				"risk: 换手门挂了账本读面却没有日度比例（risk.turnover.daily_fraction）—— 账本与口径必须同时给出，不写代码默认值")
		}
		if cfg.TurnoverAccountID == "" {
			return nil, fmt.Errorf(
				"risk: 换手门挂了账本读面却没有账户（risk.turnover.account_id）—— 换手是账户级口径，空账户不得当默认账户")
		}
		chain.turnoverLedger = cfg.TurnoverLedger
		chain.turnoverAccountID = cfg.TurnoverAccountID
	}
	if cfg.Bounds.BoundsVersion == "" {
		// 未配置边界时，边界门与流动性门都不可装配：让 `Evaluate` 对
		// 「声明适用却没配置」的组合报装配错误（而不是悄悄跳过）。
		chain.configured[GateLiquidity] = false
	} else {
		// 装配期按门校验（ADR-046 补篇 §11）：权重/杠杆组在边界门适用时必须齐；
		// 参与率只在流动性门适用时要求 —— 参与率 0 视为「本链不含流动性门」，
		// 不为它编造上限。
		if err := cfg.Bounds.ValidateWeightLeverage(); err != nil {
			return nil, err
		}
		chain.configured[GateBounds] = true
		if cfg.Bounds.ParticipationCap != 0 {
			if err := cfg.Bounds.ValidateParticipation(); err != nil {
				return nil, err
			}
			chain.configured[GateLiquidity] = true
		}
	}
	for _, preset := range cfg.Presets {
		if err := preset.Validate(); err != nil {
			return nil, err
		}
		if chain.presets == nil {
			chain.presets = map[OrderSource]GatePreset{}
		}
		chain.presets[preset.Source] = preset
	}
	return chain, nil
}

// Bounds 返回生效的硬边界（审计 / 装配日志用）。
func (c *OrderChain) Bounds() Bounds { return c.bounds }

// Cooldown 暴露冷静期状态机（触发/推进时钟由装配层驱动）。
func (c *OrderChain) Cooldown() *CooldownState { return c.cooldown }

// Breaker 暴露熔断状态机（权益点由组合状态机喂入）。
func (c *OrderChain) Breaker() *BreakerState { return c.breaker }

// Budget 暴露换手预算（按日 `Reset` 由装配层驱动）。
func (c *OrderChain) Budget() *TurnoverBudget { return c.budget }

// GateOrderIdentity 返回本次实现使用的闸门顺序身份（进 provenance / 响应）。
func (c *OrderChain) GateOrderIdentity() (version, hash string) {
	return GateOrderVersion, GateOrderHash()
}

// OrderChainRequest 是一次闸门链裁决的完整输入。
//
// 字段口径由调用方负责：`ADT` 是当日可交易量（V-34.P1 的 20 日中位），
// `Equity` 是账户权益，`Freshness` 是三条时戳（显式，不读墙钟）。
type OrderChainRequest struct {
	Source       OrderSource
	Symbol       string
	Strategy     string
	TargetWeight float64
	Leverage     float64
	Price        float64
	Equity       float64
	ADT          float64
	// ADTAsOf 是那次 ADT 读数的基准日（取数口 `ADTReading.AsOf`，含当日）。
	//
	// 为什么要它：流动性门记 `pass` 必须说得出「算的是哪个参与率、哪个 ADT、哪一天」。
	// 只有数字没有日期时，审计无法把这次容量结论对回到某一天的量；因此零值时
	// 门会记 `not_evaluated`（并说清缺的是 as-of），而不是把「不知道哪一天」洗成 pass。
	// 裁剪本身仍按已知 ADT 执行（见 `runGate` 的 `GateLiquidity` 分支）。
	ADTAsOf   time.Time
	Freshness FreshnessObservation
	// Quote 是**带 as-of 的参考价**（价、时刻、来源出自同一次取数），
	// 供交易时钟新鲜度判据消费（`OrderChainConfig.SessionFreshness`）。
	//
	// 为什么不复用 `Price` + `Freshness.MarketDataAsOf` 拼一份：那等于「A 源定价 +
	// B 源配时戳」，会拼出一个从未存在过的事实（`SameSourceRule`）。调用方必须原样
	// 传入取数口给的那个 `ReferenceQuote`；取数失败就传零值，由门判不可判。
	Quote ReferenceQuote
}

// OrderChainDecision 是一次裁决结论。
//
// `Gates` 逐门给出结论（**含未评估的**）：未评估是第三态，不得渲染成通过。
type OrderChainDecision struct {
	Allowed bool
	Gate    Gate
	Reason  string
	Clip    ClipResult

	Preset           OrderSource
	GateOrderVersion string
	GateOrderHash    string
	Gates            []GateAssessment
}

// Assessment 返回某道门的结论；第二返回值 false 表示本链不认识这道门。
func (d OrderChainDecision) Assessment(gate Gate) (GateAssessment, bool) {
	for _, a := range d.Gates {
		if a.Gate == gate {
			return a, true
		}
	}
	return GateAssessment{}, false
}

// ChainVerdict 是整链的**总体结论**：不许只给逐门明细、让调用方自己推。
//
// 为什么必须有它：六道门全 `not_evaluated` 时，明细读起来仍然像「过了」。
// 「本次订单未经任何风控闸门裁决」是一个必须显式出现的事实，不能被逐门状态稀释。
type ChainVerdict string

const (
	// ChainVerdictAdjudicated 表示至少一道门真的评估过且全部通过。
	ChainVerdictAdjudicated ChainVerdict = "adjudicated"
	// ChainVerdictRejected 表示被某道门拒绝。
	ChainVerdictRejected ChainVerdict = "rejected"
	// ChainVerdictNotAdjudicated 表示适用集里**没有任何一道门真的判过** ——
	// 本次订单未经任何风控闸门裁决（空不等于通过）。
	ChainVerdictNotAdjudicated ChainVerdict = "not_adjudicated"
)

// Verdict 返回总体结论（由逐门状态派生，唯一口径）。
func (d OrderChainDecision) Verdict() ChainVerdict {
	evaluated := 0
	for _, gate := range d.Gates {
		switch gate.Status {
		case GateStatusReject:
			return ChainVerdictRejected
		case GateStatusPass:
			evaluated++
		}
	}
	if evaluated == 0 {
		return ChainVerdictNotAdjudicated
	}
	return ChainVerdictAdjudicated
}

// Summary 返回可直接进响应/日志的一句总体结论（与 `Verdict` 同源，禁止另写一套措辞）。
func (d OrderChainDecision) Summary() string {
	switch d.Verdict() {
	case ChainVerdictRejected:
		if d.Gate == "" {
			return "订单被闸门链拒绝"
		}
		return fmt.Sprintf("订单被 %s 闸门拒绝", d.Gate)
	case ChainVerdictNotAdjudicated:
		return fmt.Sprintf("本次订单未经任何风控闸门裁决（来源 %s：%d 道门全部未评估）",
			d.Preset, notEvaluatedCount(d.Gates))
	default:
		return fmt.Sprintf("订单经 %d 道风控闸门评估并通过（来源 %s）", evaluatedCount(d.Gates), d.Preset)
	}
}

// ToOrderVerdict 把闸门链结论折成**订单级** `Verdict`（唯一的转换点）。
//
// 为什么需要它：链上拒绝本来就知道「是哪一道门拒的」（`Decision.Gate`），
// 但订单级裁决结构（`Verdict`）早于闸门链存在。若在转换时只搬 `Allowed/Reason`，
// Gate 就被丢在这一跳上——调用方再想回答「被哪道门拒」只能去解析 Reason 的散文。
// 因此：拒绝时 Gate 原样带出，放行时留空（无命中）。
//
// DecisionID 由调用方给（链的输入 `OrderChainRequest` 不带决策身份，那属于订单
// 意图的形状）；这里只保证「同一个值原样进 Verdict」，不生成、不补默认。
//
// 不叫 `Verdict()`：那个名字已被「整链总体结论」（ChainVerdict）占用，两者是
// 不同层的东西（一个回答「这条链怎么判的」，一个要接回订单级裁决的形状）。
func (d OrderChainDecision) ToOrderVerdict(decisionID string) Verdict {
	verdict := Verdict{
		Allowed:    d.Allowed,
		Reason:     d.Reason,
		DecisionID: decisionID,
	}
	if !d.Allowed {
		verdict.Gate = string(d.Gate)
	}
	return verdict
}

func evaluatedCount(gates []GateAssessment) int {
	n := 0
	for _, gate := range gates {
		if gate.Status == GateStatusPass || gate.Status == GateStatusReject {
			n++
		}
	}
	return n
}

func notEvaluatedCount(gates []GateAssessment) int {
	n := 0
	for _, gate := range gates {
		if gate.Status == GateStatusNotEvaluated {
			n++
		}
	}
	return n
}

// Evaluate 执行整条链（否决类在前，裁剪类在后，顺序来自 `GateOrderSteps()`）。
//
// 它是 `EvaluateContext` 的薄包装：没有 ctx 的调用方（既有测试 / 纯规则路径）行为
// 不变；需要交易日历的门（交易时钟新鲜度）必须走 `EvaluateContext`，否则日历取数
// 拿不到取消/超时。
func (c *OrderChain) Evaluate(req OrderChainRequest) (OrderChainDecision, error) {
	return c.EvaluateContext(context.Background(), req)
}

// EvaluateContext 执行整条链，并把 ctx 传给需要外部取数的门（当前只有交易时钟新鲜度）。
//
// ctx 只影响「取数」这一步，不改变判定口径：取不到就说「不可判」（not_evaluated），
// 绝不因为超时/取消而记 pass。
func (c *OrderChain) EvaluateContext(ctx context.Context, req OrderChainRequest) (OrderChainDecision, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil {
		return OrderChainDecision{}, errors.New("risk: 闸门链未装配 —— 缺闸门不等于放行")
	}
	preset, err := c.presetFor(req.Source)
	if err != nil {
		return OrderChainDecision{}, err
	}
	if err := preset.Validate(); err != nil {
		return OrderChainDecision{}, err
	}
	for _, step := range preset.Applicable {
		if !c.configured[step.Gate] {
			return OrderChainDecision{}, fmt.Errorf(
				"risk: 来源 %s 声明 %s 闸门适用，但链上没有它的配置 —— 声明了适用就不许拿「没配置」当跳过",
				req.Source, step.Gate)
		}
	}
	// 声明「只裁决接管态」却没挂读面：这不是「查过且 clear」，是没接线（装配错误）。
	if c.breaker != nil && c.breaker.Config().TakeoverOnly && !c.breaker.HasTakeoverStore() {
		return OrderChainDecision{}, fmt.Errorf(
			"risk: 熔断门声明只裁决接管态，但未挂接管态读面 —— 没接线不等于查过（装配错误，不是业务拒绝）")
	}
	// 冷静期同理：冷启动的内存状态机是空表，拿它判「没在冷却」会把库里仍在冷却
	// 的键读成 clear（照熔断那条：声明适用却没挂读面 = 装配错误）。
	//
	// 策略 run 例外：它的冷却由同一 run 的 tick 推进（回测可复现、不读库），内存
	// 状态机就是它的真相；实盘入口（手工单等）必须挂持久化读面。
	if preset.Applies(GateCooldown) && preset.Source != SourceStrategyRun && c.persistentCooldown == nil {
		return OrderChainDecision{}, fmt.Errorf(
			"risk: 来源 %s 声明冷静期闸门适用，但链上只有内存状态机（未挂持久化读面）—— "+
				"冷启动空表会把「库里仍在冷却」读成 clear；没接线不等于查过（装配错误，不是业务拒绝）",
			req.Source)
	}
	// 换手同理：内存预算是从 0 起算的计数器，拿它判「今天已经成交了多少」会在每次重启
	// 后把当日额度凭空恢复。手工单必须挂账本读面；策略 run 例外（同一 run 内自己记账）。
	if preset.Applies(GateTurnover) && preset.Source != SourceStrategyRun && c.turnoverLedger == nil {
		return OrderChainDecision{}, fmt.Errorf(
			"risk: 来源 %s 声明换手闸门适用，但链上只有内存预算（未挂账本读面）—— "+
				"重启后内存已用从 0 起算会把当日额度凭空恢复；没接线不等于没有额度限制（装配错误，不是业务拒绝）",
			req.Source)
	}

	decision := OrderChainDecision{
		Allowed:          true,
		Preset:           preset.Source,
		GateOrderVersion: GateOrderVersion,
		GateOrderHash:    GateOrderHash(),
	}
	state := newClipState(req)
	clipDone := false

	for _, step := range GateOrderSteps() {
		if !preset.Applies(step.Gate) {
			decision.Gates = append(decision.Gates, GateAssessment{
				Gate:     step.Gate,
				Class:    step.Class,
				Position: step.Position,
				Status:   GateStatusNotEvaluated,
				Reason:   preset.NotEvaluated[step.Gate],
			})
			continue
		}
		outcome, runErr := c.runGate(ctx, step.Gate, req, &state, &clipDone)
		if runErr != nil {
			return OrderChainDecision{}, runErr
		}
		if outcome.status == GateStatusReject {
			decision.Allowed = false
			decision.Gate = step.Gate
			decision.Reason = outcome.reason
			// 否决类不产出权重；裁剪类拒绝同样不返回「半个可执行结果」。
			decision.Clip = ClipResult{}
			decision.Gates = append(decision.Gates, GateAssessment{
				Gate: step.Gate, Class: step.Class, Position: step.Position,
				Status: GateStatusReject, Reason: outcome.reason,
			})
			return decision, nil
		}
		decision.Gates = append(decision.Gates, GateAssessment{
			Gate: step.Gate, Class: step.Class, Position: step.Position,
			Status: outcome.status, Reason: outcome.reason,
		})
	}

	if clipDone {
		if err := state.commitTurnover(c.budget); err != nil {
			return OrderChainDecision{}, err
		}
		decision.Clip = state.result(c.bounds)
	}
	return decision, nil
}

// EvaluateClip 只走裁剪类（换手 → 边界 → 流动性），供已经过完否决类的调用方使用。
//
// 它不是为了绕开否决类：调用方要么刚走完 `Evaluate`，要么根本不在订单路径上
// （`ClipToBudget` 的换手单点）。顺序仍来自同一条 `GateOrderSteps()`。
func (c *OrderChain) EvaluateClip(req ClipRequest, budget *TurnoverBudget) (ClipResult, error) {
	if c == nil {
		return ClipResult{}, errors.New("risk: 闸门链未装配 —— 缺闸门不等于放行")
	}
	if err := c.bounds.Validate(); err != nil {
		return ClipResult{}, failClip(GateBounds, "%s", err)
	}
	if budget == nil {
		return ClipResult{}, errors.New("risk: 缺换手预算 —— 未装配不等于无约束")
	}
	state := newClipState(OrderChainRequest{
		Symbol: req.Symbol, TargetWeight: req.TargetWeight, Leverage: req.Leverage,
		Price: req.Price, Equity: req.Equity, ADT: req.ADT,
	})
	state.budget = budget
	for _, step := range GateStepsInClass(GateClassClip) {
		if err := runClipGate(&state, step.Gate, c.bounds); err != nil {
			return ClipResult{}, err
		}
	}
	if err := state.commitTurnover(budget); err != nil {
		return ClipResult{}, err
	}
	return state.result(c.bounds), nil
}

// gateResult 是一道门在本次裁决里的三态结论（pass / reject / not_evaluated）。
//
// 为什么要能就地返回 `not_evaluated`：有些门「适用」但只能判一半（例如只裁决接管态
// 的熔断门）。判了一半就报 pass，等于把「查过了」冒充成「判过了」。
type gateResult struct {
	status GateStatus
	reason string
}

// runGate 执行一道门；error 表示装配/内部错误（调用方 503），不是业务拒绝。
func (c *OrderChain) runGate(ctx context.Context, gate Gate, req OrderChainRequest, state *clipState, clipDone *bool) (gateResult, error) {
	switch gate {
	case GateFreshness:
		if c.sessionFreshness != nil {
			return c.judgeSessionFreshness(ctx, req), nil
		}
		if err := c.freshness.Check(req.Freshness); err != nil {
			return gateResult{status: GateStatusReject, reason: err.Error()}, nil
		}
	case GateBreaker:
		if err := c.breaker.CheckOpen(); err != nil {
			return gateResult{status: GateStatusReject, reason: err.Error()}, nil
		}
		if c.breaker.Config().TakeoverOnly {
			// 只核查了接管态：查过的部分不得记 pass（2026-12-01 裁决）。
			return gateResult{
				status: GateStatusNotEvaluated,
				reason: c.breaker.TakeoverUnadjudicatedReason(),
			}, nil
		}
	case GateCooldown:
		key, err := c.cooldown.Key(req.Symbol, req.Strategy)
		if err != nil {
			return gateResult{status: GateStatusReject, reason: err.Error()}, nil
		}
		// 持久化读面优先：真相在库（状态行 + 放行记录），内存只是同一份事实的投影。
		if c.persistentCooldown != nil {
			return c.judgePersistedCooldown(ctx, key, req.Freshness.DecisionTime), nil
		}
		if err := c.cooldown.CheckOpen(key); err != nil {
			return gateResult{status: GateStatusReject, reason: err.Error()}, nil
		}
	case GateTurnover:
		// 账本读面优先：真相在库（当日 SUM(notional)），内存只是同一份事实的投影。
		if c.turnoverLedger != nil {
			return c.judgeTurnoverLedger(ctx, req), nil
		}
		if !c.budgetInitialized() {
			return gateResult{
				status: GateStatusReject,
				reason: "risk: 换手预算未初始化（缺当日权益）—— 无预算不等于无约束（V-35.P3）",
			}, nil
		}
		state.budget = c.budget
		if err := state.applyTurnover(); err != nil {
			return splitClipFailure(err)
		}
	case GateBounds:
		reason, err := state.applyBounds(c.bounds)
		if err != nil {
			return splitClipFailure(err)
		}
		if reason != "" {
			return gateResult{status: GateStatusReject, reason: reason}, nil
		}
		*clipDone = true
	case GateLiquidity:
		// 适用集里出现流动性门 ⇒ 参与率上限已登记（v0.22.0 的 participation_cap）。
		// ADT 不可判时按来源分两种结论（2026-12-01 裁决，三种状态不得混成一个）：
		//   - 策略 run：ADT 是它的取数口算好传进来的，未知 ⇒ **reject**（V-34：
		//     未知流动性不得视为无约束）；
		//   - 手工单（实盘入口）：本链没有 ADT 取数口，取不到是「不可判」⇒
		//     **not_evaluated** 并点名缺什么，不阻塞下单；把它做成 reject 或 503
		//     等于拿缺一个取数口把每张手工单打掉。
		if !positive(req.ADT) || !finite(req.ADT) {
			if req.Source == SourceStrategyRun {
				return gateResult{status: GateStatusReject,
					reason: fmt.Sprintf("risk: %s 的 ADT 未知（%v）—— 未知流动性不得视为无约束，拒绝执行（V-34）", req.Symbol, req.ADT)}, nil
			}
			return gateResult{status: GateStatusNotEvaluated,
				reason: fmt.Sprintf("参与率上限已登记（participation_cap=%v），但本链没有 %s 的 ADT 读数（取数口未接线）—— "+
					"流动性门不可判（not_evaluated），不当作「额度无限」", c.bounds.ParticipationCap, req.Symbol)}, nil
		}
		reason, err := state.applyLiquidity(c.bounds)
		if err != nil {
			return splitClipFailure(err)
		}
		if reason != "" {
			return gateResult{status: GateStatusReject, reason: reason}, nil
		}
		*clipDone = true
		// pass 必须说得出算的是哪个参与率、哪个 ADT、哪一天（ADR-046 补篇 §11）。
		// 缺少基准日 ⇒ 不记 pass（结论照旧按已知 ADT 裁剪，报告不得冒充「知道哪一天」）。
		if req.ADTAsOf.IsZero() {
			return gateResult{status: GateStatusNotEvaluated,
				reason: fmt.Sprintf("参与率已按 ADT=%v×%v 校验/裁剪，但读数没有基准日（as-of 缺失）—— 说不出算的是哪一天，不记 pass",
					req.ADT, c.bounds.ParticipationCap)}, nil
		}
		return gateResult{status: GateStatusPass,
			reason: fmt.Sprintf("participation=%v@adt=%v@asof=%s",
				c.bounds.ParticipationCap, req.ADT, req.ADTAsOf.UTC().Format("2006-01-02"))}, nil
	default:
		return gateResult{}, fmt.Errorf("risk: 未知闸门 %q —— 认不出的门不得跳过得过", gate)
	}
	return gateResult{status: GateStatusPass}, nil
}

// judgeSessionFreshness 用交易时钟判据裁决新鲜度（E-V42-7）。
//
// 三种结局，缺一不可：
//   - pass：两条上界（交易龄 / 墙钟龄）同时满足；
//   - reject：真的陈旧（任一上界超限）或未来时戳（口径错位 / 前视泄漏）；
//   - not_evaluated：不可判 —— 缺 as-of、缺决策时刻、日历读不到、日历不认识当天、
//     日历与行情源矛盾。**不可判不是新鲜**，不得记 pass。
func (c *OrderChain) judgeSessionFreshness(ctx context.Context, req OrderChainRequest) gateResult {
	quote := req.Quote
	if !quote.HasAsOf() {
		return gateResult{status: GateStatusNotEvaluated, reason: freshnessUndecidableReason(quote)}
	}
	if err := c.sessionFreshness.Check(ctx, quote, req.Freshness.DecisionTime); err != nil {
		switch {
		case errors.Is(err, ErrFreshnessUndecidable):
			return gateResult{
				status: GateStatusNotEvaluated,
				reason: freshnessUndecidableReason(quote) + "；判据：" + err.Error(),
			}
		case errors.Is(err, ErrCalendarUnavailable),
			errors.Is(err, ErrCalendarDayUnknown),
			errors.Is(err, ErrCalendarContradiction):
			// 缺日历算不出交易龄：不可判（不是「过期」也不是「新鲜」）。
			return gateResult{
				status: GateStatusNotEvaluated,
				reason: "新鲜度不可判（交易日历）：" + err.Error(),
			}
		default:
			return gateResult{status: GateStatusReject, reason: err.Error()}
		}
	}
	return gateResult{status: GateStatusPass}
}

// judgePersistedCooldown 用持久化读面裁决冷静期（手工单路径）。
//
// 与熔断接管的关键差别：冷静期**不依赖权益曲线**，完全由状态行 + 放行记录决定，
// 所以「查清了没在冷却」是一次真裁决（`clear` 记 pass），不需要留成 not_evaluated。
//
// 三态（缺一不可）：
//   - 冷却键存在、active 且未到期 ⇒ reject（点名解冻日与触发理由）；
//   - 状态读不到 / unknown ⇒ reject（**未知不是未冷却**）；
//   - 明确 clear（无记录 / 已解除 / 窗口已到期）⇒ pass。
//
// 「今天」取请求的决策时刻（链内不读钟，ADR-044 D3）；没有决策时刻就无法判断
// 解冻日是否已过 —— 那按未知处理（拒绝），不按「没在冷却」放行。
func (c *OrderChain) judgePersistedCooldown(ctx context.Context, key string, decisionTime time.Time) gateResult {
	scope := c.persistentCooldown.Scope()
	if decisionTime.IsZero() {
		return gateResult{status: GateStatusReject, reason: "risk: 冷静期状态不可判：请求没有给出决策时刻（无法确定今天是否已过解冻日）—— 未知不是未冷却，禁止新开仓/加仓"}
	}
	views, err := c.persistentCooldown.View(ctx, decisionTime)
	if err != nil {
		return gateResult{status: GateStatusReject, reason: fmt.Sprintf(
			"risk: 冷静期状态读不到（scope=%s）：%v —— 未知不是未冷却，禁止新开仓/加仓", scope, err)}
	}
	today := truncateToDay(decisionTime)
	for _, view := range views {
		if view.Key != key {
			continue
		}
		switch {
		case view.Status == CooldownStatusUnknown:
			reason := view.Reason
			if reason == "" {
				reason = "读面没有给出结论"
			}
			return gateResult{status: GateStatusReject, reason: fmt.Sprintf(
				"risk: 冷静期 %s 状态未知（scope=%s）：%s —— 未知不是未冷却", key, scope, reason)}
		case view.Active && view.RemainingDays > 0:
			reason := fmt.Sprintf(
				"risk: %s 处于冷静期：解冻日 %s（剩余 %d 天，今天 %s），触发理由：%s —— 禁止新开仓/加仓，减仓不受限",
				key, view.UntilTradingDay.Format("2006-01-02"), view.RemainingDays,
				today.Format("2006-01-02"), view.TriggerReason)
			if !view.Persisted {
				reason += "；该条仅在内存中（触发落库失败，重启后会丢）"
			}
			return gateResult{status: GateStatusReject, reason: reason}
		case view.Active:
			// 库里仍是 active，但解冻日已过：窗口按日期自然到期。到期不是解除
			// （留痕由下一次 Restore 补记）；把已到期的窗口读成「仍在冷却」会让
			// 冷却只能靠重启解除。
			return gateResult{status: GateStatusPass, reason: fmt.Sprintf(
				"冷静期窗口已到期：%s 的解冻日 %s 早于今天 %s（库中 active 行的 expired 留痕由下次 Restore 补记）—— 本单不在冷却中",
				key, view.UntilTradingDay.Format("2006-01-02"), today.Format("2006-01-02"))}
		default:
			reason := fmt.Sprintf("冷静期状态读自持久化（scope=%s）：%s 无 active 冷却记录", scope, key)
			if !view.LastReleasedAt.IsZero() {
				reason += fmt.Sprintf("；最近一次解除 %s（kind=%s，操作人 %s，理由：%s）",
					view.LastReleasedAt.Format("2006-01-02"), view.LastReleaseKind,
					view.LastReleasedBy, view.LastReleaseReason)
			}
			return gateResult{status: GateStatusPass, reason: reason}
		}
	}
	return gateResult{status: GateStatusPass, reason: fmt.Sprintf(
		"冷静期状态读自持久化（scope=%s）：库中没有 %s 的冷却记录 —— 未在冷却", scope, key)}
}

// judgeTurnoverLedger 用账本读面裁决日度换手（V-35.P3，手工单路径）。
//
// 与内存裁剪的关键差别：账本是**当日已用的唯一真相**，所以这里判的是「这一张单能不能
// 落在剩余额度里」，不是「把权重裁到剩余额度内」—— 手工单是一张具体的单，裁小了就是
// 一个用户没要求的数量，静默改单比拒绝更难审计。
//
// 四态（缺一不可）：
//   - 未开账 / 读不到 / 日历不含当日 ⇒ reject（错误原样带出，不许都写成「超限」）；
//   - 内存已用与库内 `SUM(notional)` 对不上（drift），或权益/口径/交易日不一致 ⇒ reject；
//   - 明确开账且本单名义额在剩余额度内 ⇒ pass（reason 点名哪一天、开账权益、已用/上限）；
//   - 超限 ⇒ reject 并点名已用/上限/剩余/本单名义额。
func (c *OrderChain) judgeTurnoverLedger(ctx context.Context, req OrderChainRequest) gateResult {
	decisionTime := req.Freshness.DecisionTime
	if decisionTime.IsZero() {
		return gateResult{status: GateStatusReject, reason: "risk: 换手账不可用：请求没有给出决策时刻（无法确定交易日）—— 读不到账不等于没有额度限制，拒绝放行（V-35.P3）"}
	}
	if !positive(req.Equity) || !finite(req.Equity) {
		return gateResult{status: GateStatusReject, reason: fmt.Sprintf(
			"risk: 换手账不可用：权益 %v 非正或非有限 —— 预算算不出来不等于没有预算，拒绝放行（V-35.P3）", req.Equity)}
	}
	if !positive(req.Price) || !finite(req.Price) {
		return gateResult{status: GateStatusReject, reason: fmt.Sprintf(
			"risk: 换手账不可用：%s 的价格 %v 非法 —— 本单名义额算不出来，拒绝放行（V-35.P3）", req.Symbol, req.Price)}
	}
	// 同日必须用**开账时冻结的权益**去读：额度是按那一份权益切出来的，换一份权益去读
	// 会被账本判成「改写当日账」（同日开账只在权益与口径逐位一致时成立）。
	// 新交易日（或本进程还没开过账）才用请求权益。
	equity := req.Equity
	if c.budget.initialized && sameBudgetDay(c.budget.day, decisionTime) {
		equity = c.budget.equity
	}
	account := c.turnoverAccountID
	tradeDay := budgetDate(decisionTime).Format("2006-01-02")
	reading, err := c.turnoverLedger.EnsureDay(ctx, TurnoverDayRequest{
		AccountID:     account,
		TradeDate:     decisionTime,
		Equity:        equity,
		DailyFraction: c.budget.DailyFraction(),
	})
	if err != nil {
		return gateResult{status: GateStatusReject, reason: fmt.Sprintf(
			"risk: 换手账不可用（账户 %s / %s）：%v —— 未开账、读不到、日历不含当日都不是「没有额度限制」，拒绝放行（V-35.P3）",
			account, tradeDay, err)}
	}
	ledger := LedgerDay{
		Day: reading.Day, Equity: reading.Equity,
		DailyFraction: reading.DailyFraction, Used: reading.Used,
	}
	// 同日 ⇒ 核对（drift/mismatch 都拒）；其余（未初始化、跨到新交易日）⇒ 回填：
	// Restore 负责换账，Reconcile 会以「预算是昨天」拒绝跨日。
	if c.budget.initialized && sameBudgetDay(c.budget.day, ledger.Day) {
		if err := c.budget.Reconcile(ledger); err != nil {
			return gateResult{status: GateStatusReject, reason: fmt.Sprintf(
				"risk: 换手账核对不通过（账户 %s / %s）：%v —— 内存已用与库内 SUM(notional) 不是同一份事实，拒绝放行（V-35.P3）",
				account, tradeDay, err)}
		}
	} else if err := c.budget.Restore(ledger); err != nil {
		return gateResult{status: GateStatusReject, reason: fmt.Sprintf(
			"risk: 换手账回填失败（账户 %s / %s）：%v —— 当日额度以开账时冻结的权益与口径为准，拒绝放行（V-35.P3）",
			account, tradeDay, err)}
	}
	notional := math.Abs(req.TargetWeight) * req.Equity
	if notional > c.budget.Remaining()+turnoverUsedEpsilon {
		return gateResult{status: GateStatusReject, reason: fmt.Sprintf(
			"risk: %s 本单名义额 %.2f 元超过当日换手剩余额度（账户 %s / %s：当日已用 %.2f / 上限 %.2f / 剩余 %.2f）—— 换手门不裁剪手工单，超限即拒（V-35.P3）",
			req.Symbol, notional, account, tradeDay, c.budget.Used(), c.budget.Limit(), c.budget.Remaining())}
	}
	return gateResult{status: GateStatusPass, reason: fmt.Sprintf(
		"换手账读自持久化（账户 %s / %s，开账权益 %.2f × 日度比例 %.4g = 上限 %.2f）：当日已用 %.2f，剩余 %.2f；本单名义额 %.2f 未超限",
		account, tradeDay, c.budget.equity, c.budget.DailyFraction(),
		c.budget.Limit(), c.budget.Used(), c.budget.Remaining(), notional)}
}

// freshnessUndecidableReason 按来源点名「为什么算不出交易龄」。
//
// 生产今天落在这里：持仓价结构上无时戳（`broker_position`）。把它说成「新鲜」是
// 把「不知道」洗成「没问题」；说成「过期」也不对（那是另一个硬事实，会误导处置）。
func freshnessUndecidableReason(quote ReferenceQuote) string {
	switch {
	case quote.Source == SourceBrokerPosition:
		return "新鲜度不可判：参考价来自持仓行（broker_position），持仓无时戳（PositionInfo 没有时间字段）—— 不可判不等于新鲜（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES）"
	case quote.Source == "":
		return "新鲜度不可判：参考价取数口没有给出带 as-of 的报价（取数失败或该源无时戳）—— 不可判不等于新鲜（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES）"
	default:
		return fmt.Sprintf(
			"新鲜度不可判：参考价来源 %q 未带 as-of —— 缺时戳不等于新鲜（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES）", quote.Source)
	}
}

// splitClipFailure 把裁剪门的失败折成「业务拒绝」，装配/内部错误原样上抛。
func splitClipFailure(err error) (gateResult, error) {
	reason, internal := clipFailureReason(err)
	if internal != nil {
		return gateResult{}, internal
	}
	return gateResult{status: GateStatusReject, reason: reason}, nil
}

// presetFor 返回本链对某来源生效的适用集：装配期显式声明的优先，否则用默认声明。
func (c *OrderChain) presetFor(source OrderSource) (GatePreset, error) {
	if preset, ok := c.presets[source]; ok {
		return preset, nil
	}
	return PresetFor(source)
}

// budgetInitialized 报告换手预算是否已按日开账。
func (c *OrderChain) budgetInitialized() bool {
	return c.budget != nil && c.budget.initialized
}

// clipFailureReason 把裁剪门的失败折成「业务拒绝原因」；装配/内部错误原样上抛。
func clipFailureReason(err error) (string, error) {
	var failure *ClipFailure
	if errors.As(err, &failure) {
		return failure.Error(), nil
	}
	return "", err
}

// ── 裁剪状态：一道门外一个 ──────────────────────────────────────────
//
// 裁剪类三步共用这一个状态：换手先把权重压到预算内，边界再压到参数上限内，
// 流动性最后按 ADT×参与率折成手数。每一步只减不增，`result` 是唯一的出口。

type clipState struct {
	// req 是**入参快照**：equity/price/ADT 只作「权重↔股数」换算口径，不累计、
	// 不派生（ADR-048 D1/D2：risk 侧不持有第二份净值）。这里刻意不在状态里再存
	// 一份 equity —— 多存一份就是多一个可能漂移的权益站点。
	req      OrderChainRequest
	weight   float64
	quantity float64
	clipped  bool
	reasons  []string

	budget         *TurnoverBudget
	turnoverActive bool
}

func newClipState(req OrderChainRequest) clipState {
	return clipState{req: req, weight: req.TargetWeight}
}

// applyTurnover 把权重压到「剩余预算能买到的量」以内（只能收紧）。
//
// 预算用尽返回 `*ClipFailure`（带 `ErrTurnoverBudgetExceeded` 哨兵，`errors.Is` 可判）；
// 配置/记账坏掉返回普通 error（装配问题，不是业务拒绝）。
func (s *clipState) applyTurnover() error {
	if s.budget == nil {
		return errors.New("risk: 换手预算未装配 —— 缺闸门不等于放行")
	}
	if !s.budget.initialized {
		return errors.New("risk: 换手预算未初始化（缺当日权益）—— 无预算不等于无约束")
	}
	if !positive(s.req.Price) || !finite(s.req.Price) {
		return failClip(GateTurnover, "risk: %s 的价格 %v 非法 —— 换手预算折不成手数", s.req.Symbol, s.req.Price)
	}
	if !positive(s.req.Equity) || !finite(s.req.Equity) {
		return failClip(GateTurnover, "risk: 权益 %v 非正 —— 换手预算折不成权重", s.req.Equity)
	}
	remaining := s.budget.Remaining()
	allowed := remaining / s.req.Price
	if s.weight*s.req.Equity/s.req.Price > allowed {
		shares := floorToShare(allowed)
		if shares < 1 {
			return failClip(GateTurnover, "%w（剩余 %.2f 元 < 价格 %.2f 元/股）",
				ErrTurnoverBudgetExceeded, remaining, s.req.Price)
		}
		s.weight = shares * s.req.Price / s.req.Equity
		s.clipped = true
		s.reasons = append(s.reasons, fmt.Sprintf("turnover_budget→%.2f", remaining))
	}
	s.turnoverActive = true
	return nil
}

// applyBounds 执行硬边界的可裁剪部分（权重上限），杠杆越界是**拒绝**（不可裁剪）。
func (s *clipState) applyBounds(bounds Bounds) (string, error) {
	if err := bounds.ValidateWeightLeverage(); err != nil {
		return "", failClip(GateBounds, "%s", err)
	}
	if s.req.Symbol == "" {
		return "", failClip(GateBounds, "risk: 裁剪请求缺少标的")
	}
	if !finite(s.weight) || s.weight < 0 {
		return "", failClip(GateBounds, "risk: %s 的目标权重 %v 非法（必须有限且 >=0）", s.req.Symbol, s.weight)
	}
	if !positive(s.req.Price) || !finite(s.req.Price) {
		return "", failClip(GateBounds, "risk: %s 的价格 %v 非法 —— 没有价格就无法把权重折成股数", s.req.Symbol, s.req.Price)
	}
	if !positive(s.req.Equity) || !finite(s.req.Equity) {
		return "", failClip(GateBounds, "risk: 权益 %v 非正 —— 无法把权重折成股数（不能当作「权重为 0」放行）", s.req.Equity)
	}
	if s.weight > bounds.MaxPositionWeight {
		s.weight = bounds.MaxPositionWeight
		s.clipped = true
		s.reasons = append(s.reasons, fmt.Sprintf("position_weight→%v", bounds.MaxPositionWeight))
	}
	if s.req.Leverage > bounds.MaxLeverage {
		return "", failClip(GateBounds,
			"risk: %s 请求杠杆 %v 超过硬边界 %v —— 杠杆不可裁剪（裁剪会让杠杆策略以非杠杆形态出数），拒绝执行",
			s.req.Symbol, s.req.Leverage, bounds.MaxLeverage)
	}
	return "", nil
}

// applyLiquidity 执行流动性约束（ADT 未知即拒；参与率超限即裁；不足 1 股即拒）。
func (s *clipState) applyLiquidity(bounds Bounds) (string, error) {
	if err := bounds.ValidateParticipation(); err != nil {
		return "", failClip(GateLiquidity, "%s", err)
	}
	if !positive(s.req.ADT) || !finite(s.req.ADT) {
		return "", failClip(GateLiquidity,
			"risk: %s 的 ADT 未知（%v）—— 未知流动性不得视为无约束，拒绝执行（V-34）", s.req.Symbol, s.req.ADT)
	}
	quantity := s.weight * s.req.Equity / s.req.Price
	capQty := floorToShare(s.req.ADT * bounds.ParticipationCap)
	if quantity > capQty {
		quantity = capQty
		s.clipped = true
		s.reasons = append(s.reasons, fmt.Sprintf("participation→%v", bounds.ParticipationCap))
	}
	if quantity < 1 {
		return "", failClip(GateLiquidity,
			"risk: %s 裁剪后不足 1 股（ADT %v × 参与率 %v = %v）—— 不可行，拒绝下单",
			s.req.Symbol, s.req.ADT, bounds.ParticipationCap, capQty)
	}
	s.quantity = quantity
	s.weight = quantity * s.req.Price / s.req.Equity
	if s.weight > bounds.MaxPositionWeight {
		// 只可能因浮点取整发生；显式夹紧并记为裁剪，避免「裁剪后仍越界」。
		s.weight = bounds.MaxPositionWeight
		s.clipped = true
		s.reasons = append(s.reasons, "position_weight_rounding")
	}
	return "", nil
}

// commitTurnover 按最终名义金额记账（未参与换手闸时是 no-op）。
func (s *clipState) commitTurnover(budget *TurnoverBudget) error {
	if !s.turnoverActive || budget == nil {
		return nil
	}
	if s.quantity <= 0 {
		// 裁剪类没有跑完（例如只跑了换手单点却没走流动性）⇒ 不可记账。
		return errors.New("risk: 换手记账缺少最终手数 —— 裁剪链没有给出可执行量")
	}
	notional := s.quantity * s.req.Price
	if notional > budget.Remaining() {
		return fmt.Errorf("%w（剩余 %.2f，本次 %.2f）", ErrTurnoverBudgetExceeded, budget.Remaining(), notional)
	}
	return budget.Consume(notional)
}

// result 产出裁剪结论（带边界身份）。
func (s *clipState) result(bounds Bounds) ClipResult {
	return ClipResult{
		Symbol:        s.req.Symbol,
		Weight:        s.weight,
		Quantity:      s.quantity,
		Clipped:       s.clipped,
		Reasons:       append([]string(nil), s.reasons...),
		BoundsVersion: bounds.BoundsVersion,
		BoundsHash:    bounds.VersionHash(),
	}
}
