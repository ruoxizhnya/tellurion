package risk

// V-36.P3（E-V36-1）：熔断接管态的**持久化标志与读面**。
//
// 为什么必须持久化：`BreakerState` 是进程内状态机，重启即归零。实盘里「接管」
// 是账户级事实，不因服务重启而解除；解除必须留痕（谁/何时/为什么）。因此：
//   - 状态真相落库（core `quant.risk_breaker_state`），trip / release 各写一条
//     只增事件（`quant.risk_breaker_events`）；
//   - 启动读库恢复接管态；读不到时状态是 unknown（**不是** clear）；
//   - 解除必须 `ReleaseBy` 且落库成功才改内存。
//
// 与 ADR-048 的边界：本文件不持有权益曲线、不算回撤；观测值仍由上游按
// `metrics.CalculateMaxDrawdown` 口径算好推入（`BreakerInput`）。

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// TakeoverScopeDefault 是默认接管作用域。
//
// 今天 core 只有一个实盘账户通道，故作用域是固定标签而不是账户号；将来多账户
// 时由装配层改为按账户/组合标识传入（存储层主键已按 scope 分区）。
const TakeoverScopeDefault = "account:default"

// SystemTakeoverActor 是系统触发（不是人工解除）时事件行的操作人。
const SystemTakeoverActor = "risk:breaker-observer"

// TakeoverStatus 是接管态的三值状态。
type TakeoverStatus string

const (
	// TakeoverClear 表示判过、当前不在接管态。
	TakeoverClear TakeoverStatus = "clear"
	// TakeoverActive 表示已知处于接管态。
	TakeoverActive TakeoverStatus = "active"
	// TakeoverUnknown 表示**读不到**接管状态（库不可达 / 表缺失 / 未接线）。
	// 它既不是 active 也不是 clear —— 未知不得被当成未接管。
	TakeoverUnknown TakeoverStatus = "unknown"
)

// TakeoverRecord 是接管态的持久化事实。
type TakeoverRecord struct {
	Scope     string
	Active    bool
	TrippedAt time.Time
	TrippedBy string
	// ReleasedAt / ReleasedBy / ReleaseReason 是**最近一次**解除的留痕。
	ReleasedAt    time.Time
	ReleasedBy    string
	ReleaseReason string
}

// TakeoverTrip 是一次触发落库请求。
//
// Input 直接复用 `BreakerInput`（已登记的观测点形状），不在这里新增第二份
// equity/drawdown 字段：观测值由上游算好，risk 只落原值留痕。
type TakeoverTrip struct {
	Scope      string
	ObservedAt time.Time
	TrippedBy  string
	Input      BreakerInput
}

// TakeoverRelease 是一次解除落库请求；Actor / Reason 必填（留痕）。
type TakeoverRelease struct {
	Scope  string
	Actor  string
	Reason string
	At     time.Time
}

// TakeoverStore 是接管态的持久化端口（生产实现：core `pkg/storage`）。
//
// 契约：
//   - `LoadBreakerTakeover` 在**没有记录**时返回零值记录 + nil（新账户从未接管
//     是合法事实），只有在读失败时才返回 error；
//   - `RecordBreakerTrip` 幂等：已在接管态时重复调用不产生第二条触发事件；
//   - `RecordBreakerRelease` 只允许解除**当前 active** 的记录，并要求 Actor /
//     Reason 非空；违反即 error，调用方不得据此改内存状态。
type TakeoverStore interface {
	LoadBreakerTakeover(ctx context.Context, scope string) (TakeoverRecord, error)
	RecordBreakerTrip(ctx context.Context, trip TakeoverTrip) error
	RecordBreakerRelease(ctx context.Context, release TakeoverRelease) error
}

// TakeoverView 是读面（HTTP / 日志）用的只读视图。
type TakeoverView struct {
	Scope         string         `json:"scope"`
	Status        TakeoverStatus `json:"status"`
	Active        bool           `json:"active"`
	TrippedAt     time.Time      `json:"tripped_at,omitempty"`
	TrippedBy     string         `json:"tripped_by,omitempty"`
	ReleasedAt    time.Time      `json:"released_at,omitempty"`
	ReleasedBy    string         `json:"released_by,omitempty"`
	ReleaseReason string         `json:"release_reason,omitempty"`
	// Persisted 报告本次结论是否来自持久化存储（false = 纯进程内状态）。
	Persisted bool `json:"persisted"`
}

// AttachTakeoverStore 给状态机挂上持久化存储与作用域。
//
// 显式传 nil 存储 = 装配错误（不挂就别调；「没挂」不等于「未接管」）。
func (s *BreakerState) AttachTakeoverStore(store TakeoverStore, scope string) error {
	if s == nil {
		return fmt.Errorf("risk: 熔断状态机未装配")
	}
	if store == nil {
		return fmt.Errorf("risk: 接管存储为 nil —— 不挂持久化就不要调用本方法（未挂 ≠ 未接管）")
	}
	if strings.TrimSpace(scope) == "" {
		return fmt.Errorf("risk: 接管作用域不能为空")
	}
	s.takeoverStore = store
	s.takeoverScope = scope
	return nil
}

// HasTakeoverStore 报告接管态读面是否已挂上。
//
// `TakeoverOnly` 的熔断门靠它自证「查过」：没挂读面却声明只裁决接管态，
// 等于把「没接线」说成「查过且 clear」。
func (s *BreakerState) HasTakeoverStore() bool {
	return s != nil && s.takeoverStore != nil
}

// LoadTakeover 从持久化存储恢复接管态（启动时调用）。
//
// 语义：
//   - 读到 active ⇒ 内存进入接管态（重启后仍拦开仓）；
//   - 读到 clear（含无记录）⇒ 清空接管态，并保留最近一次解除的留痕；
//   - 读失败 ⇒ 状态置 unknown 并返回 error。**未知不当作未接管**：
//     `CheckOpen` 之后会拒绝。
func (s *BreakerState) LoadTakeover(ctx context.Context) error {
	if s == nil {
		return fmt.Errorf("risk: 熔断状态机未装配")
	}
	if s.takeoverStore == nil {
		return fmt.Errorf("risk: 未挂接管存储 —— 重启后无法确认接管态（未接线 ≠ 未接管）")
	}
	rec, err := s.takeoverStore.LoadBreakerTakeover(ctx, s.takeoverScope)
	if err != nil {
		s.status = TakeoverUnknown
		return fmt.Errorf("risk: 接管状态不可读：%w —— 未知不当作未接管", err)
	}
	s.applyRecord(rec)
	return nil
}

// applyRecord 把持久化记录折成内存状态（唯一折算点）。
func (s *BreakerState) applyRecord(rec TakeoverRecord) {
	s.releasedAt = rec.ReleasedAt
	s.releasedBy = rec.ReleasedBy
	s.releaseReason = rec.ReleaseReason
	if rec.Active {
		s.tripped = true
		s.trippedBy = rec.TrippedBy
		s.trippedAt = rec.TrippedAt
		s.status = TakeoverActive
		return
	}
	s.tripped = false
	s.trippedBy = ""
	s.status = TakeoverClear
}

// ReleaseBy 解除接管：**先落库、后改内存**，且必须给出操作人与理由。
//
// 落库失败 ⇒ 直接返回 error，内存保持接管态（不允许「内存解封、库里仍接管」）。
func (s *BreakerState) ReleaseBy(ctx context.Context, actor, reason string) error {
	if s == nil {
		return fmt.Errorf("risk: 熔断状态机未装配")
	}
	if !s.tripped {
		return fmt.Errorf("risk: 当前未处于熔断接管态，无需解除")
	}
	actor = strings.TrimSpace(actor)
	reason = strings.TrimSpace(reason)
	if actor == "" {
		return fmt.Errorf("risk: 解除熔断必须给出操作人（解除必须留痕：谁/何时/为什么）")
	}
	if reason == "" {
		return fmt.Errorf("risk: 解除熔断必须给出理由（无恢复证据不得解除）")
	}
	at := time.Now().UTC()
	if s.takeoverStore != nil {
		if err := s.takeoverStore.RecordBreakerRelease(ctx, TakeoverRelease{
			Scope:  s.takeoverScope,
			Actor:  actor,
			Reason: reason,
			At:     at,
		}); err != nil {
			return fmt.Errorf("risk: 解除未落库：%w —— 接管态保持不变（不做内存单边解封）", err)
		}
	}
	s.tripped = false
	s.trippedBy = ""
	s.releasedAt = at
	s.releasedBy = actor
	s.releaseReason = reason
	s.status = TakeoverClear
	return nil
}

// Takeover 返回当前接管态视图（含持久化与否）。
func (s *BreakerState) Takeover() TakeoverView {
	if s == nil {
		return TakeoverView{Scope: TakeoverScopeDefault, Status: TakeoverUnknown}
	}
	scope := s.takeoverScope
	if scope == "" {
		scope = TakeoverScopeDefault
	}
	return TakeoverView{
		Scope:         scope,
		Status:        s.statusOrClear(),
		Active:        s.tripped,
		TrippedAt:     s.trippedAt,
		TrippedBy:     s.trippedBy,
		ReleasedAt:    s.releasedAt,
		ReleasedBy:    s.releasedBy,
		ReleaseReason: s.releaseReason,
		Persisted:     s.takeoverStore != nil,
	}
}

// statusOrClear 把零值状态折成 clear（只可能是「新建后尚未读库」的进程内实例）。
func (s *BreakerState) statusOrClear() TakeoverStatus {
	if s.status == "" {
		return TakeoverClear
	}
	return s.status
}

// ReadTakeover 是**不需要状态机**的只读面：直接问持久化存储当前接管态。
//
// 未接线 / 读失败都返回 `TakeoverUnknown` + error；调用方（HTTP 读面）必须把
// 这两种情况报成 503，绝不能渲染成「clear / active=false」。
func ReadTakeover(ctx context.Context, store TakeoverStore, scope string) (TakeoverView, error) {
	if strings.TrimSpace(scope) == "" {
		scope = TakeoverScopeDefault
	}
	if store == nil {
		return TakeoverView{Scope: scope, Status: TakeoverUnknown},
			fmt.Errorf("risk: 接管存储未接线 —— 无法回答是否处于接管态")
	}
	rec, err := store.LoadBreakerTakeover(ctx, scope)
	if err != nil {
		return TakeoverView{Scope: scope, Status: TakeoverUnknown},
			fmt.Errorf("risk: 接管状态不可读：%w", err)
	}
	return viewFromRecord(rec), nil
}

// viewFromRecord 把持久化记录折成只读视图（唯一折算点，与 applyRecord 同口径）。
func viewFromRecord(rec TakeoverRecord) TakeoverView {
	status := TakeoverClear
	if rec.Active {
		status = TakeoverActive
	}
	return TakeoverView{
		Scope:         rec.Scope,
		Status:        status,
		Active:        rec.Active,
		TrippedAt:     rec.TrippedAt,
		TrippedBy:     rec.TrippedBy,
		ReleasedAt:    rec.ReleasedAt,
		ReleasedBy:    rec.ReleasedBy,
		ReleaseReason: rec.ReleaseReason,
		Persisted:     true,
	}
}
