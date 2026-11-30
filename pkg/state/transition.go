package state

// V-10.P2（E-V10-1）：纯转移。
//
// `Apply(state, action, params)` 是状态推进的**唯一**入口，签名里三个参数
// 各承担一条纪律：
//
//   - state 只读：转移返回新状态，绝不改入参（失败时原样返回）；
//   - action 是意图：它描述「想做什么」，不携带时间，也不携带随机性；
//   - params 承载一切外部输入：`Now`（时钟）与 `RNG`（随机源）。
//
// 「随机源显式注入」不是洁癖：状态机里唯一的非确定性是「成交与否」，
// 用全局 rand 就等于让「同参复现」依赖进程启动顺序。缺 RNG 时这里
// **拒绝执行**（`ErrMissingRandomSource`），不退回 math/rand 的全局源。
//
// 本文件不许出现 I/O 与隐式时钟（判据 TestPureTransition 用 AST 钉住）。

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"
)

var (
	// ErrIllegalTransition 表示当前状态不接受该动作（转移矩阵里没有这条边）。
	ErrIllegalTransition = errors.New("state: 非法状态转移")
	// ErrMissingRandomSource 表示动作需要随机源但调用方没有注入。
	ErrMissingRandomSource = errors.New("state: 缺少显式随机源（不允许退回全局 rand）")
	// ErrNonMonotonicTime 表示转移时间早于状态时点（时间不可回退）。
	ErrNonMonotonicTime = errors.New("state: 转移时间早于状态时点")
)

// ActionKind 是动作词表。
type ActionKind string

const (
	// ActionStartRun 启动 run：初始化 → 运行。
	ActionStartRun ActionKind = "start_run"
	// ActionHaltRun 熔断：运行 → 熔断（必须写明原因）。
	ActionHaltRun ActionKind = "halt_run"
	// ActionResumeRun 解除熔断：熔断 → 运行。
	ActionResumeRun ActionKind = "resume_run"
	// ActionCloseRun 收口：任意非终态 → 终态。
	ActionCloseRun ActionKind = "close_run"
	// ActionProposeDecision 提出假设/意图：空闲/已否决 → 待定。
	ActionProposeDecision ActionKind = "propose_decision"
	// ActionCommitDecision 提交决策：待定 → 已提交。
	ActionCommitDecision ActionKind = "commit_decision"
	// ActionRejectDecision 否决决策：待定/已提交 → 已否决。
	ActionRejectDecision ActionKind = "reject_decision"
	// ActionSubmitOrder 交给执行面下单：已提交 → 成交后回空闲。
	ActionSubmitOrder ActionKind = "submit_order"
	// ActionClosePosition 平掉某标的的仓位（熔断中也允许）。
	ActionClosePosition ActionKind = "close_position"
)

var knownActionKinds = []ActionKind{
	ActionStartRun, ActionHaltRun, ActionResumeRun, ActionCloseRun,
	ActionProposeDecision, ActionCommitDecision, ActionRejectDecision,
	ActionSubmitOrder, ActionClosePosition,
}

// Valid 报告动作是否在词表内。
func (k ActionKind) Valid() bool {
	for _, known := range knownActionKinds {
		if k == known {
			return true
		}
	}
	return false
}

// String 让 ActionKind 可直接进日志/错误信息。
func (k ActionKind) String() string { return string(k) }

// StateAction 是一次转移的意图。
//
// 名字刻意带 State 前缀：contracts 的 engine 包已导出 `Action`（int32 的
// 引擎动作码），同名两份类型会让「动作」这个词在两处各自演化
// （internal/repoguard 的 shadow 契约类型判据）。
type StateAction struct {
	// Kind 是动作种类。
	Kind ActionKind
	// Symbol 是标的（下单 / 平仓用）。
	Symbol string
	// Weight 是目标权重（下单用；净值占比，(0,1]）。
	Weight float64
	// Reason 是原因（熔断必填）。
	Reason string
}

// TransitionParams 承载转移需要的外部输入。
type TransitionParams struct {
	// Now 是转移发生的时点（必填；状态机内部不读墙钟）。
	Now time.Time
	// FillProbability 是成交概率（[0,1]；下单动作使用）。
	FillProbability float64
	// RNG 是显式随机源（下单动作必填）。调用方负责种子，从而负责可复现。
	RNG *rand.Rand
}

// runTransitionMatrix 是运行态的合法转移矩阵（缺边 = 拒绝）。
var runTransitionMatrix = map[RunPhase]map[ActionKind]RunPhase{
	RunPhaseInitializing: {
		ActionStartRun: RunPhaseRunning,
		ActionCloseRun: RunPhaseClosed,
	},
	RunPhaseRunning: {
		ActionHaltRun:  RunPhaseHalted,
		ActionCloseRun: RunPhaseClosed,
	},
	RunPhaseHalted: {
		ActionResumeRun: RunPhaseRunning,
		ActionCloseRun:  RunPhaseClosed,
	},
	RunPhaseClosed: {},
}

// decisionTransitionMatrix 是决策态的合法转移矩阵（缺边 = 拒绝）。
//
// `ActionSubmitOrder` 的落点写成 Idle 只是矩阵上的边：实际落点取决于成交
// 与否（未成交时决策保持已提交，等待下一次提交）。
var decisionTransitionMatrix = map[DecisionPhase]map[ActionKind]DecisionPhase{
	DecisionPhaseIdle: {
		ActionProposeDecision: DecisionPhaseProposed,
	},
	DecisionPhaseProposed: {
		ActionCommitDecision: DecisionPhaseCommitted,
		ActionRejectDecision: DecisionPhaseRejected,
	},
	DecisionPhaseCommitted: {
		ActionSubmitOrder:    DecisionPhaseIdle,
		ActionRejectDecision: DecisionPhaseRejected,
	},
	DecisionPhaseRejected: {
		ActionProposeDecision: DecisionPhaseProposed,
	},
}

// Apply 在给定参数下把动作作用到状态上，返回**新状态**。
//
// 失败语义：返回错误，并原样返回入参 state —— 调用方不会拿到「做了一半」的
// 状态。所有拒绝都归到四个哨兵错误之一，便于上层做策略（记录 / 熔断 / 重试）。
func Apply(s State, a StateAction, p TransitionParams) (State, error) {
	if err := s.Validate(); err != nil {
		return s, fmt.Errorf("state: 入参状态非法: %w", err)
	}
	if !a.Kind.Valid() {
		return s, fmt.Errorf("%w: 未知动作 %q", ErrIllegalTransition, a.Kind)
	}
	if p.Now.IsZero() {
		return s, fmt.Errorf("%w: 转移必须显式给出 Now", ErrMissingTimestamp)
	}
	if p.Now.Before(s.AsOf()) {
		return s, fmt.Errorf("%w: now=%s < as_of=%s",
			ErrNonMonotonicTime,
			p.Now.UTC().Format(time.RFC3339Nano),
			s.AsOf().UTC().Format(time.RFC3339Nano))
	}

	next := s.Clone()
	next.stamp(p.Now)

	switch a.Kind {
	case ActionStartRun, ActionHaltRun, ActionResumeRun, ActionCloseRun:
		to, ok := runTransitionMatrix[s.RunPhase][a.Kind]
		if !ok {
			return s, illegal(s, a)
		}
		next.RunPhase = to
		switch a.Kind {
		case ActionHaltRun:
			if strings.TrimSpace(a.Reason) == "" {
				return s, fmt.Errorf("%w: 熔断必须写明原因", ErrInvalidState)
			}
			next.Risk.Halted = true
			next.Risk.Reason = a.Reason
		case ActionResumeRun:
			next.Risk.Halted = false
			next.Risk.Reason = ""
		}

	case ActionProposeDecision, ActionCommitDecision, ActionRejectDecision:
		if s.RunPhase != RunPhaseRunning {
			return s, illegal(s, a)
		}
		to, ok := decisionTransitionMatrix[s.DecisionPhase][a.Kind]
		if !ok {
			return s, illegal(s, a)
		}
		next.DecisionPhase = to

	case ActionSubmitOrder:
		if s.RunPhase != RunPhaseRunning || s.Risk.Halted {
			return s, illegal(s, a)
		}
		if _, ok := decisionTransitionMatrix[s.DecisionPhase][ActionSubmitOrder]; !ok {
			return s, illegal(s, a)
		}
		if a.Symbol == "" {
			return s, fmt.Errorf("%w: 下单缺少 symbol", ErrInvalidState)
		}
		if !isFinite(a.Weight) || a.Weight <= 0 || a.Weight > 1 {
			return s, fmt.Errorf("%w: 下单权重 %v 必须是 (0,1] 内的有限值", ErrInvalidState, a.Weight)
		}
		if !isFinite(p.FillProbability) || p.FillProbability < 0 || p.FillProbability > 1 {
			return s, fmt.Errorf("%w: 成交概率 %v 必须是 [0,1] 内的有限值", ErrInvalidState, p.FillProbability)
		}
		if p.RNG == nil {
			return s, fmt.Errorf("%w: 下单动作必须注入 RNG", ErrMissingRandomSource)
		}
		// 唯一的非确定性就在这一行，且它的来源是调用方注入的 RNG。
		if p.RNG.Float64() < p.FillProbability {
			next.Portfolio.Positions[a.Symbol] += a.Weight
			next.Portfolio.Cash -= a.Weight
			next.DecisionPhase = DecisionPhaseIdle
		}

	case ActionClosePosition:
		if s.RunPhase == RunPhaseClosed {
			return s, illegal(s, a)
		}
		if a.Symbol == "" {
			return s, fmt.Errorf("%w: 平仓缺少 symbol", ErrInvalidState)
		}
		weight, held := s.Portfolio.Positions[a.Symbol]
		if !held {
			return s, fmt.Errorf("%w: %s 没有持仓可平", ErrIllegalTransition, a.Symbol)
		}
		next.Portfolio.Cash += weight
		delete(next.Portfolio.Positions, a.Symbol)
	}

	// fail-closed：任何不满足不变量的结果都不许流出去（含越过风控上限的开仓）。
	if err := next.Validate(); err != nil {
		return s, fmt.Errorf("state: 转移结果非法: %w", err)
	}
	return next, nil
}

// illegal 把「当前状态不接受该动作」统一成哨兵错误，并带上可读上下文。
func illegal(s State, a StateAction) error {
	return fmt.Errorf("%w: 运行态=%s 决策态=%s 不接受动作 %s",
		ErrIllegalTransition, s.RunPhase, s.DecisionPhase, a.Kind)
}
