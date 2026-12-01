package risk

// V-44.P4（E-V44-1 的风控防火墙腿）：**整链裁决**。
//
// 闸门与顺序不再由本文件排：唯一顺序来源是 `GateOrderSteps()`，唯一执行入口是
// `OrderChain.Evaluate`（2026-12-01 裁决，见 `docs/design/adr-046-amendment-gate-order.md`）。
// 本文件只剩「策略 run 这一类订单怎么装链」。
//
// 顺序（两类，不是一条编号链）：
//   - 否决类（命中即拒，不产出权重）：输入新鲜度 → 熔断 → 冷静期；
//   - 裁剪类（只能收紧、单调只减）：换手预算 → 硬边界 → 流动性。
//
// 否决类先跑的理由：状态机不该在注定被拒的请求上空转；裁剪也不该给一个终将被熔断
// 拒掉的单算出可执行量。裁剪内部先换手再边界：换手是「今天还剩多少额度」，边界是
// 「这一笔最多多大」，先看额度才不会算出一个根本下不出去的量再被砍第二次。
//
// fail-closed 的三条落点：
//  1. `NewFirewall` 缺任何一道闸门的配置 ⇒ 装配失败（少一道门 ≠ 这道门放行）；
//  2. 闸门需要的数（ADT / 权益 / 价格 / 时戳）拿不到 ⇒ 该门拒绝，不当成「无约束」；
//  3. `Admit` 只在配置自身坏掉时返回 error；业务拒绝走 `FirewallDecision`
//     （拒绝是正常结论，不是异常）。
//
// 与 `CheckOrder` 的分工（ADR-046 §5.4）：本防火墙裁的是**参数包 + 开仓意图**，
// `CheckOrder` 裁的是**订单**（数量/停牌/单票权重）。两者不得互相替代，也不得被
// 当成同一条链的两段。

import (
	"errors"
	"fmt"
	"time"
)

// FirewallConfig 是策略 run 的整链配置；每一项都必填。
type FirewallConfig struct {
	Bounds                Bounds
	Freshness             FreshnessConfig
	Cooldown              CooldownConfig
	Breaker               BreakerConfig
	TurnoverDailyFraction float64
}

// Firewall 是策略 run 的闸门链接配器。
type Firewall struct {
	chain *OrderChain
}

// NewFirewall 装配防火墙；任何一道闸门配置不可用即失败。
func NewFirewall(cfg FirewallConfig) (*Firewall, error) {
	if err := cfg.Bounds.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.Freshness.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.Cooldown.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.Breaker.Validate(); err != nil {
		return nil, err
	}
	if !positive(cfg.TurnoverDailyFraction) || cfg.TurnoverDailyFraction > 1 {
		return nil, fmt.Errorf("risk: 日度换手比例必须落在 (0,1]，得到 %v —— 少一道门不等于这道门放行",
			cfg.TurnoverDailyFraction)
	}
	chain, err := NewOrderChain(OrderChainConfig{
		Bounds:                cfg.Bounds,
		Freshness:             cfg.Freshness,
		Cooldown:              cfg.Cooldown,
		Breaker:               cfg.Breaker,
		TurnoverDailyFraction: cfg.TurnoverDailyFraction,
	})
	if err != nil {
		return nil, err
	}
	return &Firewall{chain: chain}, nil
}

// Chain 返回底层的闸门链（装配日志 / 审计读顺序身份用）。
func (f *Firewall) Chain() *OrderChain { return f.chain }

// Cooldown 暴露冷静期状态机（触发/推进时钟由装配层驱动）。
func (f *Firewall) Cooldown() *CooldownState { return f.chain.Cooldown() }

// Breaker 暴露熔断状态机（权益点由组合状态机喂入）。
func (f *Firewall) Breaker() *BreakerState { return f.chain.Breaker() }

// Bounds 返回生效的硬边界（装配日志 / 审计用）。
func (f *Firewall) Bounds() Bounds { return f.chain.Bounds() }

// FirewallRequest 是一次开仓/加仓意图进入执行前的完整输入。
//
// `Freshness` 是显式时戳（决策时刻不读墙钟）；`ADT` 是当日可交易量（V-34.P1 口径，
// 由调用方按单一口径算好传入 —— 本包不自己算 ADT，否则就是第二套流动性口径）。
type FirewallRequest struct {
	Symbol       string
	Strategy     string
	TargetWeight float64
	Leverage     float64
	Price        float64
	Equity       float64
	ADT          float64
	// ADTAsOf 是 ADT 读数的基准日（取数口 `ADTReading.AsOf`）。
	//
	// 流动性门记 `pass` 必须说得出「哪个参与率、哪个 ADT、哪一天」：零值时门记
	// `not_evaluated` 并点名缺 as-of（裁剪仍按已知 ADT 执行）。见 `OrderChainRequest.ADTAsOf`。
	ADTAsOf   time.Time
	Freshness FreshnessObservation
}

// FirewallDecision 是防火墙结论。
//
// `Allowed=false` 时 `Gate` 一定是被拒的那道门且 `Reason` 非空；`Allowed=true` 时
// `Clip` 携带裁剪后的可执行参数（可能与请求不同，`Clip.Clipped` 会说明）。
// `Gates` 逐门给出结论（含未评估的第三态），`GateOrderVersion/Hash` 是本次所用
// 顺序的身份，可直接进 provenance。
type FirewallDecision struct {
	Allowed bool
	Gate    Gate
	Reason  string
	Clip    ClipResult

	GateOrderVersion string
	GateOrderHash    string
	Gates            []GateAssessment
}

// Admit 判定一次**开仓/加仓**意图能否进入执行。
func (f *Firewall) Admit(req FirewallRequest) (FirewallDecision, error) {
	if f == nil || f.chain == nil {
		return FirewallDecision{}, errors.New("risk: 防火墙未装配 —— 缺闸门不等于放行")
	}
	decision, err := f.chain.Evaluate(OrderChainRequest{
		Source:       SourceStrategyRun,
		Symbol:       req.Symbol,
		Strategy:     req.Strategy,
		TargetWeight: req.TargetWeight,
		Leverage:     req.Leverage,
		Price:        req.Price,
		Equity:       req.Equity,
		ADT:          req.ADT,
		ADTAsOf:      req.ADTAsOf,
		Freshness:    req.Freshness,
	})
	if err != nil {
		return FirewallDecision{}, err
	}
	return FirewallDecision{
		Allowed:          decision.Allowed,
		Gate:             decision.Gate,
		Reason:           decision.Reason,
		Clip:             decision.Clip,
		GateOrderVersion: decision.GateOrderVersion,
		GateOrderHash:    decision.GateOrderHash,
		Gates:            decision.Gates,
	}, nil
}

// AdmitReduce 判定一次**减仓/平仓**能否进入执行。
//
// 只做「防火墙是否装配」这一条检查：冷静期与熔断**不得**阻断减仓（V-35.P2）——
// 把止损锁在风控里，等于风控自己在制造风险。
func (f *Firewall) AdmitReduce() error {
	if f == nil || f.chain == nil {
		return errors.New("risk: 防火墙未装配 —— 缺闸门不等于放行")
	}
	return nil
}
