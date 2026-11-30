package risk

// V-44.P4（E-V44-1 的风控防火墙腿）：**四闸门串联**。
//
// 四道闸门（设计 §I-V44.P4）：边界 → 流动性 → 冷静期 → 熔断。
// 顺序有讲究，不是为了好看：
//   - 边界/流动性先做：它们只依赖请求自身的数，最便宜，且能把「这笔单根本不该
//     存在」挡在状态机之前（不要在坏单上空转冷却/熔断状态）；
//   - 冷静期在熔断之前：冷静期是「这只票/这个策略刚出过事」的短期约束，熔断是
//     账户级的接管态；先判短期，回报的原因才指向最近的触发事件；
//   - 熔断最后：它是终局接管态，一旦成立，前面几道门判什么都无所谓了。
//
// fail-closed 的三条落点：
//  1. `NewFirewall` 缺任何一道闸门的配置 ⇒ 装配失败（少一道门 ≠ 这道门放行）；
//  2. 闸门需要的数（ADT / 权益 / 价格）拿不到 ⇒ 拒绝，不当成「无约束」；
//  3. `Admit` 只在配置自身坏掉时返回 error；业务拒绝走 `FirewallDecision`
//     （拒绝是正常结论，不是异常）。
//
// 与 `CheckOrder` 的分工（ADR-046 §5.4）：本防火墙裁的是**参数包 + 开仓意图**，
// `CheckOrder` 裁的是**订单**（数量/停牌/单票权重）。两者不得互相替代。

import "errors"

// Gate 是闸门标识（拒绝时必须点名是哪一道）。
type Gate string

const (
	// GateBounds 是参数硬边界闸门（权重上限 / 杠杆上限 / 版本缺失）。
	GateBounds Gate = "bounds"
	// GateLiquidity 是流动性闸门（ADT 未知 / 参与率截断到 0）。
	GateLiquidity Gate = "liquidity"
	// GateCooldown 是冷静期闸门。
	GateCooldown Gate = "cooldown"
	// GateBreaker 是熔断接管闸门。
	GateBreaker Gate = "breaker"
)

// FirewallConfig 是四闸门的配置；三项都必填。
type FirewallConfig struct {
	Bounds   Bounds
	Cooldown CooldownConfig
	Breaker  BreakerConfig
}

// Firewall 是四闸门串联器。
type Firewall struct {
	bounds   Bounds
	cooldown *CooldownState
	breaker  *BreakerState
}

// NewFirewall 装配防火墙；任何一道闸门配置不可用即失败。
func NewFirewall(cfg FirewallConfig) (*Firewall, error) {
	if err := cfg.Bounds.Validate(); err != nil {
		return nil, err
	}
	cooldown, err := NewCooldownState(cfg.Cooldown)
	if err != nil {
		return nil, err
	}
	breaker, err := NewBreakerState(cfg.Breaker)
	if err != nil {
		return nil, err
	}
	return &Firewall{bounds: cfg.Bounds, cooldown: cooldown, breaker: breaker}, nil
}

// Cooldown 暴露冷静期状态机（触发/推进时钟由装配层驱动）。
func (f *Firewall) Cooldown() *CooldownState { return f.cooldown }

// Breaker 暴露熔断状态机（权益点由组合状态机喂入）。
func (f *Firewall) Breaker() *BreakerState { return f.breaker }

// Bounds 返回生效的硬边界（装配日志 / 审计用）。
func (f *Firewall) Bounds() Bounds { return f.bounds }

// FirewallRequest 是一次开仓/加仓意图进入执行前的完整输入。
type FirewallRequest struct {
	Symbol       string
	Strategy     string
	TargetWeight float64
	Leverage     float64
	Price        float64
	Equity       float64
	ADT          float64
}

// FirewallDecision 是防火墙结论。
//
// `Allowed=false` 时 `Gate` 一定是四道门之一且 `Reason` 非空；`Allowed=true` 时
// `Clip` 携带裁剪后的可执行参数（可能与请求不同，`Clip.Clipped` 会说明）。
type FirewallDecision struct {
	Allowed bool
	Gate    Gate
	Reason  string
	Clip    ClipResult
}

// Admit 判定一次**开仓/加仓**意图能否进入执行。
func (f *Firewall) Admit(req FirewallRequest) (FirewallDecision, error) {
	if f == nil {
		return FirewallDecision{}, errors.New("risk: 防火墙未装配 —— 缺闸门不等于放行")
	}

	// ① 边界 + ② 流动性（同一个裁剪器，失败时由 ClipFailure 给出闸门归属）。
	clip, err := Clip(ClipRequest{
		Symbol:       req.Symbol,
		TargetWeight: req.TargetWeight,
		Leverage:     req.Leverage,
		Price:        req.Price,
		Equity:       req.Equity,
		ADT:          req.ADT,
	}, f.bounds)
	if err != nil {
		var failure *ClipFailure
		if errors.As(err, &failure) {
			return FirewallDecision{Allowed: false, Gate: failure.Gate, Reason: failure.Error()}, nil
		}
		return FirewallDecision{}, err
	}

	// ③ 冷静期：只挡新开仓/加仓。
	key, err := f.cooldown.Key(req.Symbol, req.Strategy)
	if err != nil {
		// 键算不出来（例如 symbol 范围却没给标的）= 这道门没法判 ⇒ 拒绝，不是跳过。
		return FirewallDecision{Allowed: false, Gate: GateCooldown, Reason: err.Error()}, nil
	}
	if err := f.cooldown.CheckOpen(key); err != nil {
		return FirewallDecision{Allowed: false, Gate: GateCooldown, Reason: err.Error()}, nil
	}

	// ④ 熔断接管态：禁止新开仓/加仓。
	if err := f.breaker.CheckOpen(); err != nil {
		return FirewallDecision{Allowed: false, Gate: GateBreaker, Reason: err.Error()}, nil
	}

	return FirewallDecision{Allowed: true, Clip: clip}, nil
}

// AdmitReduce 判定一次**减仓/平仓**能否进入执行。
//
// 只做「防火墙是否装配」这一条检查：冷静期与熔断**不得**阻断减仓（V-35.P2）——
// 把止损锁在风控里，等于风控自己在制造风险。
func (f *Firewall) AdmitReduce() error {
	if f == nil {
		return errors.New("risk: 防火墙未装配 —— 缺闸门不等于放行")
	}
	return nil
}
