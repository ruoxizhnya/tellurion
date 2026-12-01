package risk

// I-V35.P1 的**接线层**：把「止损成交」这一条事实喂给触发判据。
//
// 为什么需要它：判据要两样输入——窗口内的已实现亏损序列、触发日权益。这两样
// 分别住在回测的 tracker 与实盘的持仓/账户侧，判据本身不持有状态。没有这层，
// 两个调用点只能各自拼一遍（第 2 套口径），或者继续退回「任何止损都触发」。
//
// 三条约束：
//   - **权益缺失 = 判据不可执行**：`StopLossObservation.Equity <= 0` 直接返回错误，
//     不得退化成「不冷却」（门消失）也不得退化成「无条件冷却」（判据白写）；
//   - 账本有界：止损成交按条累积，超过 `cooldownLedgerCap` 丢最旧的（判据只看最近
//     `LossWindowDays` 个交易日，长历史只会白占内存）；
//   - 回测侧没有持久化：控制器允许 `pc == nil`，此时只做「判据 + 内存状态」，
//     与实盘落库路径共用同一判据函数（不是第二套规则）。

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// ErrCooldownEquityMissing 表示没有权益，判据不可执行。
var ErrCooldownEquityMissing = fmt.Errorf("risk: 冷静期判据缺少权益 —— bps 阈值无法折成金额，判据不可执行")

// cooldownLedgerCap 是止损成交账本的上限（条）。
const cooldownLedgerCap = 512

// StopLossObservation 是一次止损成交的已实现亏损（判据的唯一事实输入）。
type StopLossObservation struct {
	// Key 是冷却键（与 `CooldownState.Key` 同源）。
	Key string
	// Day 是该笔成交所属交易日。
	Day time.Time
	// RealizedPnL 是该笔平仓的已实现盈亏（元；负数 = 亏）。
	//
	// 必须用**成交前**的持仓成本算：成交后均价已并入本次成交，再算会得到 0。
	RealizedPnL float64
	// Equity 是触发日权益（元）。<=0 / 非有限 ⇒ 判据不可执行（见文件头）。
	Equity float64
}

// CooldownController 是止损成交 → 判据 → 状态（→ 落库）的唯一接线。
type CooldownController struct {
	state  *CooldownState
	pc     *PersistentCooldown
	policy CooldownTriggerPolicy

	mu    sync.Mutex
	fills []RealizedPnL
}

// NewCooldownController 装配**无持久化**的控制器（回测 / 单次 run）。
func NewCooldownController(state *CooldownState, policy CooldownTriggerPolicy) (*CooldownController, error) {
	if state == nil {
		return nil, fmt.Errorf("risk: 冷静期控制器需要状态机")
	}
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	if state.Config().Window != policy.WindowDays {
		return nil, fmt.Errorf("risk: 冷静期窗口不一致：状态机 %d tick，判据 %d 天", state.Config().Window, policy.WindowDays)
	}
	return &CooldownController{state: state, policy: policy}, nil
}

// NewPersistentCooldownController 装配**带落库**的控制器（实盘）。
//
// 判据与窗口取自 `PersistentCooldown`，两处不会再出现「窗口不一致」。
func NewPersistentCooldownController(pc *PersistentCooldown) (*CooldownController, error) {
	if pc == nil {
		return nil, fmt.Errorf("risk: 冷静期控制器需要 PersistentCooldown")
	}
	return &CooldownController{state: pc.State(), pc: pc, policy: pc.Policy()}, nil
}

// State 返回底层状态机（`CheckOpen` / `Advance` 用）。
func (c *CooldownController) State() *CooldownState { return c.state }

// Policy 返回生效判据。
func (c *CooldownController) Policy() CooldownTriggerPolicy { return c.policy }

// Fills 返回账本里的止损成交条数（读面/测试用）。
func (c *CooldownController) Fills() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.fills)
}

// ObserveStopLoss 记一笔止损成交并跑判据。
//
// 返回 error 的两类原因都必须被调用方**上报**（日志/onError），不得 `_ =`：
// 缺权益（判据不可执行）、落库失败。error 为 nil 且 `decision.Trigger == false`
// 是**正常结论**（没越线），不是失败。
func (c *CooldownController) ObserveStopLoss(ctx context.Context, obs StopLossObservation) (CooldownDecision, error) {
	if obs.Key == "" {
		return CooldownDecision{}, fmt.Errorf("risk: 冷静期观测缺少键")
	}
	if obs.Day.IsZero() {
		return CooldownDecision{}, fmt.Errorf("risk: 冷静期观测缺少交易日")
	}
	if !positive(obs.Equity) || !finite(obs.Equity) {
		return CooldownDecision{}, fmt.Errorf("%w: 权益 %v", ErrCooldownEquityMissing, obs.Equity)
	}

	c.mu.Lock()
	c.fills = append(c.fills, RealizedPnL{Key: obs.Key, Day: obs.Day, PnL: obs.RealizedPnL, Reason: "stop_loss"})
	if len(c.fills) > cooldownLedgerCap {
		c.fills = append([]RealizedPnL(nil), c.fills[len(c.fills)-cooldownLedgerCap:]...)
	}
	fills := append([]RealizedPnL(nil), c.fills...)
	c.mu.Unlock()

	if c.pc != nil {
		return c.pc.TriggerIfWarranted(ctx, obs.Key, fills, obs.Day, obs.Equity)
	}
	decision, err := EvaluateCooldownTrigger(c.policy, obs.Key, fills, obs.Day, obs.Equity)
	if err != nil {
		return decision, err
	}
	if !decision.Trigger {
		return decision, nil
	}
	if err := c.state.Trigger(obs.Key); err != nil {
		return decision, err
	}
	return decision, nil
}
