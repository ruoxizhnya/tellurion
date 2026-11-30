package state

// V-10.P1（E-V10-1）：受控随机状态机的**状态模型**。
//
// 设计 §1 V-10 的落点：`pkg/state/model.go` 定义 `MarketState` /
// `PortfolioState` / `RiskState` / `InfoSet`，**字段带时间戳**。
//
// 为什么要单独三个子态而不是一个大 struct：三者的时点来源完全不同
//（行情快照 / 组合结算 / 风控判据），合成一个 `as_of` 就等于宣称它们永远
// 同时生效——回测里最容易出前视偏差的地方恰恰是「这三者不同步」。
//
// 时点缺失不许静默：任何一态的 `AsOf` 为零值都是一次配置/接线错误，
// 必须当场失败（`ErrMissingTimestamp`），不能当成「从零开始」继续跑。

import (
	"errors"
	"fmt"
	"math"
	"time"
)

var (
	// ErrMissingTimestamp 表示状态缺时点（`AsOf` 为零值）。
	ErrMissingTimestamp = errors.New("state: 状态缺时点（as_of 必须显式声明）")
	// ErrAsOfMismatch 表示三个子态的时点不一致。
	ErrAsOfMismatch = errors.New("state: 市场态/持仓态/风险态的时点不一致")
	// ErrInvalidState 表示状态取值越界或不在词表内。
	ErrInvalidState = errors.New("state: 状态取值非法")
)

// grossWeightEpsilon 吸收浮点累加误差（0.1+0.2 之类的权重和）。
const grossWeightEpsilon = 1e-9

// RunPhase 是**运行态**的显式状态集（一次 run 的生命周期位置）。
type RunPhase string

const (
	// RunPhaseInitializing 已装配、尚未开始推进。
	RunPhaseInitializing RunPhase = "initializing"
	// RunPhaseRunning 正在推进（允许推进决策与下单）。
	RunPhaseRunning RunPhase = "running"
	// RunPhaseHalted 已熔断（禁止开新仓，允许平仓）。
	RunPhaseHalted RunPhase = "halted"
	// RunPhaseClosed 已收口 —— 终态，不再接受任何转移。
	RunPhaseClosed RunPhase = "closed"
)

var knownRunPhases = []RunPhase{
	RunPhaseInitializing, RunPhaseRunning, RunPhaseHalted, RunPhaseClosed,
}

// Valid 报告运行态是否在词表内。
func (p RunPhase) Valid() bool {
	for _, k := range knownRunPhases {
		if p == k {
			return true
		}
	}
	return false
}

// String 让 RunPhase 可直接进日志/错误信息。
func (p RunPhase) String() string { return string(p) }

// Terminal 报告这是否是终态（不再接受任何转移）。
func (p RunPhase) Terminal() bool { return p == RunPhaseClosed }

// DecisionPhase 是**决策态**的显式状态集（假设 → 意图 → 订单的所处位置）。
type DecisionPhase string

const (
	// DecisionPhaseIdle 没有进行中的决策。
	DecisionPhaseIdle DecisionPhase = "idle"
	// DecisionPhaseProposed 已有待定的假设/意图。
	DecisionPhaseProposed DecisionPhase = "proposed"
	// DecisionPhaseCommitted 已提交，等待执行面生成订单。
	DecisionPhaseCommitted DecisionPhase = "committed"
	// DecisionPhaseRejected 已被否决（可重新提议）。
	DecisionPhaseRejected DecisionPhase = "rejected"
)

var knownDecisionPhases = []DecisionPhase{
	DecisionPhaseIdle, DecisionPhaseProposed, DecisionPhaseCommitted, DecisionPhaseRejected,
}

// Valid 报告决策态是否在词表内。
func (p DecisionPhase) Valid() bool {
	for _, k := range knownDecisionPhases {
		if p == k {
			return true
		}
	}
	return false
}

// String 让 DecisionPhase 可直接进日志/错误信息。
func (p DecisionPhase) String() string { return string(p) }

// Session 是市场时段（市场态的一部分：同一价格在不同时段含义不同）。
type Session string

const (
	// SessionPreOpen 集合竞价 / 盘前。
	SessionPreOpen Session = "pre_open"
	// SessionOpen 连续竞价。
	SessionOpen Session = "open"
	// SessionClosed 收盘后。
	SessionClosed Session = "closed"
)

var knownSessions = []Session{SessionPreOpen, SessionOpen, SessionClosed}

// Valid 报告时段是否在词表内。
func (s Session) Valid() bool {
	for _, k := range knownSessions {
		if s == k {
			return true
		}
	}
	return false
}

// String 让 Session 可直接进日志/错误信息。
func (s Session) String() string { return string(s) }

// MarketState 是市场态：一个标的在某一时点的可见行情视图。
//
// `Prices` 是 PIT 价格序列（V-23.P2 的 `InfoSet`）：状态里存的是「按 as_of
// 能取到什么」，而不是「表里有什么」——后者是未来函数的第一入口。
type MarketState struct {
	// Symbol 是标的代码（本切片单标的；组合级市场态由多个视图组成）。
	Symbol string
	// Session 是当前时段。
	Session Session
	// AsOf 是该视图的时点（必填）。
	AsOf time.Time
	// Prices 是价格 PIT 视图（必填：没有可见价格就没有市场态）。
	Prices *InfoSet[float64]
}

// Validate 校验市场态的必填项。
func (m MarketState) Validate() error {
	if m.AsOf.IsZero() {
		return fmt.Errorf("%w: MarketState(%q)", ErrMissingTimestamp, m.Symbol)
	}
	if m.Symbol == "" {
		return fmt.Errorf("%w: MarketState 缺少 symbol", ErrInvalidState)
	}
	if !m.Session.Valid() {
		return fmt.Errorf("%w: MarketState(%s) 的时段 %q 不在词表内", ErrInvalidState, m.Symbol, m.Session)
	}
	if m.Prices == nil {
		return fmt.Errorf("%w: MarketState(%s) 缺少价格 PIT 视图", ErrInvalidState, m.Symbol)
	}
	return nil
}

// PortfolioState 是持仓态：归一化净值下的现金与各标的权重。
//
// 本切片按「净值 = 1」记账（权重是净值占比），所以现金 + 总权重 = 1；
// 绝对金额记账在 V-12 的组合结算里落地，那里同样要守这里的权重顺序。
type PortfolioState struct {
	// AsOf 是该持仓的结算时点（必填）。
	AsOf time.Time
	// Cash 是现金权重（[0,1]）。
	Cash float64
	// Positions 是 symbol → 权重。
	Positions map[string]float64
}

// GrossWeight 返回持仓总权重。
func (p PortfolioState) GrossWeight() float64 {
	total := 0.0
	for _, w := range p.Positions {
		total += w
	}
	return total
}

// Clone 深拷贝持仓（map 必须复制：转移是纯函数，不得与调用方共享可变状态）。
func (p PortfolioState) Clone() PortfolioState {
	positions := make(map[string]float64, len(p.Positions))
	for symbol, w := range p.Positions {
		positions[symbol] = w
	}
	p.Positions = positions
	return p
}

// Validate 校验持仓态的取值域。
func (p PortfolioState) Validate() error {
	if p.AsOf.IsZero() {
		return fmt.Errorf("%w: PortfolioState", ErrMissingTimestamp)
	}
	if !isFinite(p.Cash) || p.Cash < 0 {
		return fmt.Errorf("%w: 现金 %v 必须是 [0,1] 内的有限值", ErrInvalidState, p.Cash)
	}
	for symbol, w := range p.Positions {
		if symbol == "" {
			return fmt.Errorf("%w: 持仓出现空标的", ErrInvalidState)
		}
		if !isFinite(w) || w < 0 || w > 1 {
			return fmt.Errorf("%w: %s 的权重 %v 必须是 [0,1] 内的有限值", ErrInvalidState, symbol, w)
		}
	}
	if gross := p.GrossWeight(); gross > 1+grossWeightEpsilon {
		return fmt.Errorf("%w: 持仓总权重 %v 超过 1", ErrInvalidState, gross)
	}
	return nil
}

// RiskState 是风险态：本切片只有「是否熔断 + 毛敞口上限」两项，
// 更细的规则留在 pkg/risk（同步裁决），状态机只消费它的结论。
type RiskState struct {
	// AsOf 是这条风控判据的时点（必填）。
	AsOf time.Time
	// Halted 表示是否熔断。
	Halted bool
	// Reason 是熔断原因（Halted 时必须写明）。
	Reason string
	// MaxGrossWeight 是毛敞口上限（(0,1]）。
	MaxGrossWeight float64
}

// Validate 校验风险态的取值域。
func (r RiskState) Validate() error {
	if r.AsOf.IsZero() {
		return fmt.Errorf("%w: RiskState", ErrMissingTimestamp)
	}
	if !isFinite(r.MaxGrossWeight) || r.MaxGrossWeight <= 0 || r.MaxGrossWeight > 1 {
		return fmt.Errorf("%w: 毛敞口上限 %v 必须在 (0,1] 内", ErrInvalidState, r.MaxGrossWeight)
	}
	if r.Halted && r.Reason == "" {
		return fmt.Errorf("%w: 熔断态必须写明原因", ErrInvalidState)
	}
	return nil
}

// State 是状态机的完整状态：运行态 + 决策态 + 三个带时点的子态。
type State struct {
	RunPhase      RunPhase
	DecisionPhase DecisionPhase
	Market        MarketState
	Portfolio     PortfolioState
	Risk          RiskState
}

// AsOf 返回组合层面的时点（以市场态为准；Validate 保证三态同点）。
func (s State) AsOf() time.Time { return s.Market.AsOf }

// Clone 深拷贝状态：转移只产出新状态，绝不共享可变部分。
func (s State) Clone() State {
	s.Portfolio = s.Portfolio.Clone()
	return s
}

// stamp 把三态时点推进到 now（转移里唯一的「时间写入点」）。
func (s *State) stamp(now time.Time) {
	s.Market.AsOf = now
	s.Portfolio.AsOf = now
	s.Risk.AsOf = now
}

// Validate 校验组合状态：枚举在词表内、三态时点齐全且一致、敞口在上限内。
func (s State) Validate() error {
	if !s.RunPhase.Valid() {
		return fmt.Errorf("%w: 运行态 %q 不在词表内", ErrInvalidState, s.RunPhase)
	}
	if !s.DecisionPhase.Valid() {
		return fmt.Errorf("%w: 决策态 %q 不在词表内", ErrInvalidState, s.DecisionPhase)
	}
	if err := s.Market.Validate(); err != nil {
		return err
	}
	if err := s.Portfolio.Validate(); err != nil {
		return err
	}
	if err := s.Risk.Validate(); err != nil {
		return err
	}
	if !s.Portfolio.AsOf.Equal(s.Market.AsOf) || !s.Risk.AsOf.Equal(s.Market.AsOf) {
		return fmt.Errorf("%w: market=%s portfolio=%s risk=%s",
			ErrAsOfMismatch,
			s.Market.AsOf.UTC().Format(time.RFC3339Nano),
			s.Portfolio.AsOf.UTC().Format(time.RFC3339Nano),
			s.Risk.AsOf.UTC().Format(time.RFC3339Nano))
	}
	if gross := s.Portfolio.GrossWeight(); gross > s.Risk.MaxGrossWeight+grossWeightEpsilon {
		return fmt.Errorf("%w: 持仓总权重 %v 越过风控上限 %v", ErrInvalidState, gross, s.Risk.MaxGrossWeight)
	}
	return nil
}

// isFinite 报告 v 是否为有限浮点数（NaN/Inf 一律不算）。
func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
