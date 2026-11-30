package state

import (
	"errors"
	"fmt"
	"sync"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion/pkg/backtest/tracker"
)

import "tellurion/pkg/domain"

// BacktestState holds the state of a backtest run.
//
// Concurrency model (P1-20, ODR-013 Sprint 6):
//   - The Engine's btMu protects the `backtests` map (registration / lookup).
//   - Each BacktestState has its own mu RWMutex protecting its mutable fields
//     (Status / Result / Error / CompletedAt) and a frozen flag.
//   - Read paths (GetBacktestResult / Status / Trades / Equity / Params) take
//     state.mu.RLock() to safely observe a coherent snapshot.
//   - Write paths (Status / Result / Error / CompletedAt updates) take
//     state.mu.Lock() and are rejected if the state is already frozen.
//   - Once a backtest finishes (success or failure), Freeze() is called and
//     the state becomes immutable. This both prevents accidental mutation
//     from late callbacks and unlocks a fast read path.
//
// Pre-freeze write paths (only the running backtest goroutine mutates a
// single state at a time) are serialized through state.mu.Lock(); the
// race detector then has a single owner for any field write, eliminating
// the "Status written by goroutine A, read by goroutine B" race that
// the old map-pointer model could not catch.
type BacktestState struct {
	mu     sync.RWMutex
	frozen bool

	// ID is set once at construction and never changes. Safe to read
	// without locking (immutable after construction).
	ID string

	// Status 是运行态与契约终态的并集：StatusRunning（运行中，不属于
	// ResultSpec 的终态三值）+ StatusCompleted / StatusInvalid / StatusFailed
	// （契约冻结终态）。写入只经 SetStatus，非法值 fail-closed 拒绝。
	// Mutated by the backtest goroutine and observed by API handlers.
	// Protected by mu.
	Status string

	// Params is set at construction and never changes. The struct
	// is value-copied by getter callers, so the snapshot is safe to
	// hand out without further locking. The slice fields inside
	// (StockPool) are not mutated after construction.
	Params domain.BacktestParams

	// Result is non-nil only after Status == "completed". Protected
	// by mu.
	Result *cdom.BacktestResult

	// Tracker has its own internal mutex. Calling its methods is safe
	// from multiple goroutines; the BacktestState-level mu is not
	// held during Tracker access. The Tracker pointer itself never
	// changes after construction.
	Tracker *tracker.Tracker

	// StartedAt is set at construction and never changes.
	StartedAt time.Time

	// CompletedAt is set when the backtest finishes (success or failure).
	// Protected by mu.
	CompletedAt time.Time

	// Error is set on failure; nil otherwise. Protected by mu.
	Error error

	// TargetPositions is only mutated by the running backtest goroutine.
	// It is not read by API handlers, so the BacktestState-level mu is
	// not required for these accesses. Future code that exposes
	// TargetPositions to readers should add locking here.
	TargetPositions map[string]*domain.TargetPosition

	// TerminalPositions 是**强制平仓之前**的期末持仓快照（QT-78）。
	//
	// 回测收尾会强平所有持仓以结算收益，强平后 Tracker 里一条都不剩；
	// 而分析产物（Brinson / 因子归因）要的是「最后一个交易日收盘时仍
	// 持有的仓位」。快照在强平前抄一份，权重口径是快照里的末日收盘市值。
	//
	// Protected by mu.
	TerminalPositions []domain.Position

	// terminalPositionsSet 区分「快照确实为空（策略末日空仓）」与
	// 「还没有快照（运行中 / 没走强平收尾的旧路径）」。前者仍然是一个
	// 真实观测，不能被当成「没有」，否则读面会退回 Tracker 的空表。
	terminalPositionsSet bool

	// monitor 是 run 收尾的监控结论（CORE-V2-P2A-A）。nil = 还没算 / 没走
	// P2a 收尾路径的旧 run —— 读面据此给显式 monitor_unavailable，
	// 而不是编一份「一切正常」。
	//
	// Protected by mu.
	monitor *RunMonitorReport
}

// StatusRunning 是 run 的运行态。契约 ResultSpec 只冻结终态三值
// （completed / invalid / failed），运行态由本包定义。
const StatusRunning = "running"

// ErrInvalidStatus 表示写入的状态不在白名单内。调用方据此 fail-closed，
// 不做 normalize —— 未知值必须暴露，而不是被猜成某个合法值。
var ErrInvalidStatus = errors.New("backtest: invalid status")

// validStatuses 是 Status 的唯一合法集合：运行态 + 契约终态三值。
var validStatuses = map[string]struct{}{
	StatusRunning:             {},
	contracts.StatusCompleted: {},
	contracts.StatusFailed:    {},
	contracts.StatusInvalid:   {},
}

// SetStatus atomically updates the status.
//
// 未知状态直接拒绝（ErrInvalidStatus），状态保持不变；frozen 后是 no-op，
// 返回当前状态与 ok=false。两种拒绝都不会写入任何值。
func (s *BacktestState) SetStatus(status string) (prev string, ok bool, err error) {
	if _, valid := validStatuses[status]; !valid {
		return "", false, fmt.Errorf("%w: %q", ErrInvalidStatus, status)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return s.Status, false, nil
	}
	prev = s.Status
	s.Status = status
	return prev, true, nil
}

// SetResult atomically sets the result. No-op if frozen.
func (s *BacktestState) SetResult(r *cdom.BacktestResult) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return false
	}
	s.Result = r
	return true
}

// SetError atomically sets the error. No-op if frozen.
func (s *BacktestState) SetError(err error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return false
	}
	s.Error = err
	return true
}

// SetMonitorReport 记录 run 收尾的监控结论（CORE-V2-P2A-A）。No-op if frozen.
//
// 与 SetResult 同一时序：引擎在 runBacktestInternal 返回前调用，此后
// RunBacktest 才 Freeze —— 冻结之后不再接受写入，读面读到的就是终值。
func (s *BacktestState) SetMonitorReport(r *RunMonitorReport) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return false
	}
	s.monitor = r
	return true
}

// MonitorReport 返回监控结论的副本（nil = 该 run 没有这份观测）。
//
// 返回副本而不是指针：读面可能在写入方还在跑时命中（运行中的 run），
// 外泄内部指针会让调用方与引擎竞争同一个结构。
func (s *BacktestState) MonitorReport() *RunMonitorReport {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.monitor == nil {
		return nil
	}
	cp := *s.monitor
	cp.Unavailable = append([]string(nil), s.monitor.Unavailable...)
	return &cp
}

// SetTerminalPositions 记录强平前的期末持仓快照（QT-78）。
// 入参被复制一份保存，调用方后续修改自己的切片不会影响快照。No-op if frozen.
func (s *BacktestState) SetTerminalPositions(positions []domain.Position) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return false
	}
	snapshot := make([]domain.Position, len(positions))
	copy(snapshot, positions)
	s.TerminalPositions = snapshot
	s.terminalPositionsSet = true
	return true
}

// GetTerminalPositions 返回期末持仓快照的副本。
// ok=false 表示该 run 没有记录过快照（运行中，或没走强平收尾的旧路径）。
func (s *BacktestState) GetTerminalPositions() ([]domain.Position, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.terminalPositionsSet {
		return nil, false
	}
	out := make([]domain.Position, len(s.TerminalPositions))
	copy(out, s.TerminalPositions)
	return out, true
}

// SetCompletedAt atomically sets the completion timestamp. No-op if frozen.
func (s *BacktestState) SetCompletedAt(t time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return false
	}
	s.CompletedAt = t
	return true
}

// GetStatus safely reads the current status.
func (s *BacktestState) GetStatus() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Status
}

// GetResult safely reads the result pointer. May be nil if the
// backtest is still running or failed.
//
// GetResult 返回内部结果指针，不复制：结果含权益曲线与成交明细，
// 每个调用点复制一遍是 O(n) 的无谓开销。
//
// 所有权：只读视图，调用方不得修改其字段或切片。需要跨边界（HTTP 响应 /
// 导出 / 落库）时必须在边界处防御拷贝 —— 见 Engine.buildBacktestResponse
// 与 Engine.ResponseFromState。
func (s *BacktestState) GetResult() *cdom.BacktestResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Result
}

// GetError safely reads the error. Nil if the backtest succeeded.
func (s *BacktestState) GetError() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Error
}

// GetCompletedAt safely reads the completion timestamp.
// Zero value if the backtest is still running.
func (s *BacktestState) GetCompletedAt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.CompletedAt
}

// IsCompleted reports whether the backtest has finished (success or failure).
// Safe to call concurrently.
func (s *BacktestState) IsCompleted() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.frozen
}

// IsFrozen is an alias for IsCompleted that emphasizes the immutability
// semantics. After Freeze, the state never changes again.
func (s *BacktestState) IsFrozen() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.frozen
}

// Freeze makes the state immutable. Called once when the backtest
// finishes (success or failure). All subsequent Set* calls become
// no-ops, and IsFrozen / IsCompleted return true. Safe to call
// multiple times (idempotent).
func (s *BacktestState) Freeze() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen = true
}

// BacktestStateSnapshot is a value copy of all read-only fields, taken
// atomically. Use Snapshot() to read multiple fields coherently without
// holding the lock for the duration of the consumer's work.
type BacktestStateSnapshot struct {
	ID          string
	Status      string
	Params      domain.BacktestParams
	Result      *cdom.BacktestResult
	StartedAt   time.Time
	CompletedAt time.Time
	Error       error
	Frozen      bool
}

// Snapshot returns an atomic, value-copied view of the state. Safe to
// call concurrently; the returned struct is decoupled from the live
// state (mutations after Snapshot returns are not visible in the
// returned copy).
//
// Result 字段与 GetResult 返回同一指针、同一只读约定：不得修改其字段/切片。
func (s *BacktestState) Snapshot() BacktestStateSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return BacktestStateSnapshot{
		ID:          s.ID,
		Status:      s.Status,
		Params:      s.Params,
		Result:      s.Result,
		StartedAt:   s.StartedAt,
		CompletedAt: s.CompletedAt,
		Error:       s.Error,
		Frozen:      s.frozen,
	}
}
