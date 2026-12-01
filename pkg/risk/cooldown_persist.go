package risk

// I-V35.P1 的**状态持久化与读面**：冷静期跨重启不能丢，也不能因为重启自动解除。
//
// 与熔断接管（`breaker.go` 的 `TakeoverStore` / `LoadTakeover` / `ReleaseBy`）同一套
// 纪律，逐条对上：
//
//   - 触发：**内存先进冷却**，再落库；落库失败返回 error，但内存保持冷却
//     （宁可多冷不可少冷，也不静默「看起来触发了其实没记」）；
//   - 恢复：重启后 `Restore` 从库里读回 active 记录并按**剩余交易日**恢复，
//     读失败 ⇒ 状态置 unknown，`CheckOpen` 一律拒绝（未知不是未冷却）；
//   - 解除：只有 `ReleaseBy(actor, reason)` 一条路，**落库成功才改内存**，
//     无痕解除（空操作人 / 空理由）当场拒绝；
//   - 到期与解除分开记：窗口自然到期由 `CheckOpen` 判 expired，人工放行记 release，
//     两者在事件表里是不同 kind，审计上不会把「长冷却自己到期」读成「有人放行」。
//
// ─── 时间口径（为什么既有 tick 又有日期）────────────────────────────
//
//   - **运行时按交易日**（`CooldownState` 的 tick，回测=交易日推进），保证同一 run
//     在任何机器上解冻时刻一致（ADR-044 D3，不读墙钟）；
//   - **持久化按日期锚**：库里的 `until_trading_day` 是触发日 + `WindowDays` 个
//     **自然日**。这是有意取的上界：遇周末/长假时真实交易日窗口会更晚，于是重启
//     之后**只会多冷、不会提前解冻**。往安全侧偏的自证：宁可少做几笔，不可在
//     亏损后立刻恢复开仓。
//   - 恢复时的「今天」由调用方显式传入（`Restore(ctx, today)`），本文件不读时钟。

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// CooldownTriggerActor 是「判据自动触发」的记录人（与人工解除的操作人区分）。
const CooldownTriggerActor = "risk:cooldown-trigger"

// CooldownClockActor 是「窗口自然到期」的记录人（到期不是放行，也不是触发）。
const CooldownClockActor = "risk:cooldown-clock"

// CooldownScopeDefault 是默认持久化分区（与 `TakeoverScopeDefault` 同形：按账户）。
//
// 冷却键本身已带标的/策略（`CooldownState.Key`），scope 只区分账户；读面与写面
// 必须用同一个 scope，否则门永远读到「没有冷却」。
const CooldownScopeDefault = "account:default"

// CooldownReleaseKind 是解除类别（到期 / 人工放行必须分得开）。
type CooldownReleaseKind string

const (
	// CooldownReleaseManual 是人工复核后提前放行（必须带操作人与理由）。
	CooldownReleaseManual CooldownReleaseKind = "release"
	// CooldownReleaseExpired 是窗口自然到期（不是放行，不改变「曾经冷过」这一事实）。
	CooldownReleaseExpired CooldownReleaseKind = "expired"
)

// CooldownRecord 是持久化的一行冷静期状态（读面与恢复的输入）。
type CooldownRecord struct {
	Scope string
	Key   string
	// Active 表示该键此刻仍在冷却。
	Active bool
	// TriggeredAt 是触发时刻（墙钟，留痕用，不参与到期判定）。
	TriggeredAt time.Time
	// TriggerReason 是触发理由（含判据版本与亏损 bps，人读）。
	TriggerReason string
	// UntilTradingDay 是解冻日（**日期锚**，见文件头）。
	UntilTradingDay time.Time
	// LossBps / ThresholdBps / Samples / PolicyVersion 是触发判据的取证。
	LossBps       float64
	ThresholdBps  float64
	Samples       int
	PolicyVersion string
	// LastReleasedAt / By / Reason / Kind 是最近一次解除的留痕（active 时为空）。
	LastReleasedAt    time.Time
	LastReleasedBy    string
	LastReleaseReason string
	LastReleaseKind   CooldownReleaseKind
}

// CooldownTriggerEvent 是一条触发事件（只增）。
type CooldownTriggerEvent struct {
	Scope           string
	Key             string
	Actor           string
	Reason          string
	ObservedAt      time.Time
	TradingDay      time.Time
	UntilTradingDay time.Time
	LossBps         float64
	ThresholdBps    float64
	Samples         int
	PolicyVersion   string
}

// CooldownReleaseEvent 是一条解除事件（只增；kind 区分 release / expired）。
type CooldownReleaseEvent struct {
	Scope  string
	Key    string
	Actor  string
	Reason string
	Kind   CooldownReleaseKind
	At     time.Time
}

// CooldownStore 是冷静期的持久化端口（PG 实现见 `pkg/storage/cooldown.go`）。
//
// 三个方法都必须在**失败时返回错误**：本文件不提供「落库失败就当成功」的后路，
// 否则「重启后冷却丢了」会变成静默行为。
type CooldownStore interface {
	LoadCooldowns(ctx context.Context, scope string) ([]CooldownRecord, error)
	RecordCooldownTrigger(ctx context.Context, event CooldownTriggerEvent) error
	RecordCooldownRelease(ctx context.Context, event CooldownReleaseEvent) error
}

// CooldownRestoreReport 是一次重启恢复的结论（进日志与读面）。
type CooldownRestoreReport struct {
	Scope string
	// Restored 是被恢复为冷却中的键。
	Restored []string
	// Expired 是库里仍是 active、但按今天已经到期的键（**不恢复**，但也没丢）。
	Expired []string
	// Today 是恢复用的「今天」（调用方显式传入）。
	Today time.Time
}

// PersistentCooldown 把「判据 → 落库 → 内存」与「读库 → 内存」接成一条路径。
//
// 它是冷静期**唯一的写入口**：裸 `CooldownState.Trigger` 不落库，生产路径不得
// 直接调用（接线由 `TriggerIfWarranted` 承担，见 `cooldown_trigger.go` 文件头）。
type PersistentCooldown struct {
	state  *CooldownState
	store  CooldownStore
	scope  string
	policy CooldownTriggerPolicy
}

// NewPersistentCooldown 装配写/读路径；任一处不可用即失败（缺一道闸门 ≠ 放行）。
func NewPersistentCooldown(state *CooldownState, store CooldownStore, scope string, policy CooldownTriggerPolicy) (*PersistentCooldown, error) {
	if state == nil {
		return nil, fmt.Errorf("risk: 冷静期持久化需要状态机（nil 会让 CheckOpen panic）")
	}
	if store == nil {
		return nil, fmt.Errorf("risk: 冷静期持久化需要 store —— 没有库就没有「重启后不丢」，不要装配成内存版冒充")
	}
	if strings.TrimSpace(scope) == "" {
		return nil, fmt.Errorf("risk: 冷静期持久化需要 scope（库里的状态按 scope 分区）")
	}
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	// 内存窗口与持久化窗口必须同源：否则「内存按 3 个 tick 解冻、库里写 5 天」，
	// 重启前后是两条不同的规则。
	if state.Config().Window != policy.WindowDays {
		return nil, fmt.Errorf("risk: 冷静期窗口不一致：状态机 %d tick，判据 %d 天 —— 两者必须是同一口径",
			state.Config().Window, policy.WindowDays)
	}
	return &PersistentCooldown{state: state, store: store, scope: scope, policy: policy}, nil
}

// State 返回底层状态机（只读用途：CheckOpen / Tick / Config）。
func (p *PersistentCooldown) State() *CooldownState { return p.state }

// Policy 返回生效判据（审计用）。
func (p *PersistentCooldown) Policy() CooldownTriggerPolicy { return p.policy }

// Scope 返回持久化分区。
func (p *PersistentCooldown) Scope() string { return p.scope }

// Evaluate 只判定、不落库、不改内存（用于报表与「为什么没触发」的复核）。
func (p *PersistentCooldown) Evaluate(key string, fills []RealizedPnL, asOf time.Time, equity float64) (CooldownDecision, error) {
	return EvaluateCooldownTrigger(p.policy, key, fills, asOf, equity)
}

// TriggerIfWarranted 按判据判定，越线才触发（**唯一**生产触发路径）。
//
// 顺序有意如此：先判据（没有证据不触发）→ 内存进冷却 → 落库 → 失败上报。
// 内存先于库，是因为「漏记一条事件」比「多冷一个窗口」危险得多；但落库失败
// 必须返回 error，让装配方告警——否则重启后这段冷却就真的没了。
func (p *PersistentCooldown) TriggerIfWarranted(
	ctx context.Context,
	key string,
	fills []RealizedPnL,
	asOf time.Time,
	equity float64,
) (CooldownDecision, error) {
	decision, err := EvaluateCooldownTrigger(p.policy, key, fills, asOf, equity)
	if err != nil {
		return decision, err
	}
	if !decision.Trigger {
		return decision, nil
	}

	if err := p.state.Trigger(key); err != nil {
		return decision, err
	}

	tradingDay := truncateToDay(asOf)
	until := tradingDay.AddDate(0, 0, p.policy.WindowDays)
	event := CooldownTriggerEvent{
		Scope:           p.scope,
		Key:             key,
		Actor:           CooldownTriggerActor,
		Reason:          decision.Reason,
		ObservedAt:      asOf,
		TradingDay:      tradingDay,
		UntilTradingDay: until,
		LossBps:         decision.LossBps,
		ThresholdBps:    decision.ThresholdBps,
		Samples:         decision.Samples,
		PolicyVersion:   decision.PolicyVersion,
	}
	if err := p.store.RecordCooldownTrigger(ctx, event); err != nil {
		// 内存仍保持冷却（安全侧），但必须上报：这条冷却没有持久化，重启会丢。
		return decision, fmt.Errorf("risk: 冷静期 %s 已在本进程生效，但**落库失败**（重启后会丢，必须告警）: %w", key, err)
	}
	return decision, nil
}

// ReleaseBy 人工解除某个键的冷却：必须带操作人与理由，**落库成功才改内存**。
func (p *PersistentCooldown) ReleaseBy(ctx context.Context, key, actor, reason string, at time.Time) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("risk: 冷静期解除缺少键")
	}
	if strings.TrimSpace(actor) == "" {
		return fmt.Errorf("risk: 冷静期解除缺少操作人 —— 无痕解除不可接受（谁放的、凭什么）")
	}
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("risk: 冷静期解除缺少理由 —— 无痕解除不可接受")
	}
	if at.IsZero() {
		return fmt.Errorf("risk: 冷静期解除需要显式时刻（零值会被读成 0001-01-01）")
	}
	atTick, ok := p.state.Until(key)
	if !ok || p.state.Tick() >= atTick {
		return fmt.Errorf("risk: %s 当前不在冷却中（没有可解除的状态）", key)
	}
	event := CooldownReleaseEvent{
		Scope:  p.scope,
		Key:    key,
		Actor:  actor,
		Reason: reason,
		Kind:   CooldownReleaseManual,
		At:     at,
	}
	if err := p.store.RecordCooldownRelease(ctx, event); err != nil {
		return fmt.Errorf("risk: 冷静期 %s 解除落库失败，内存仍保持冷却（不做无痕解除）: %w", key, err)
	}
	p.state.Release(key)
	return nil
}

// Restore 从持久化状态恢复内存状态机（重启后的唯一入口）。
//
// `today` 由调用方传入（不读墙钟）：恢复只做「比较日期 + 设剩余窗口」，不产生新的
// 触发，也不解除任何东西。读失败 ⇒ unknown（`CheckOpen` 拒绝开仓）。
func (p *PersistentCooldown) Restore(ctx context.Context, today time.Time) (CooldownRestoreReport, error) {
	report := CooldownRestoreReport{Scope: p.scope, Today: truncateToDay(today)}
	if today.IsZero() {
		p.state.MarkUnknown("恢复冷静期时没有给出「今天」")
		return report, fmt.Errorf("risk: 恢复冷静期需要显式的 today（零值会被读成 0001-01-01）")
	}

	records, err := p.store.LoadCooldowns(ctx, p.scope)
	if err != nil {
		p.state.MarkUnknown(fmt.Sprintf("读取冷静期状态失败: %v", err))
		return report, fmt.Errorf("risk: 读取冷静期状态失败 —— 状态置未知（未知不是未冷却，开仓会被拒）: %w", err)
	}

	for _, record := range records {
		if !record.Active {
			continue
		}
		if record.UntilTradingDay.IsZero() {
			p.state.MarkUnknown(fmt.Sprintf("%s 的 active 记录缺解冻日", record.Key))
			return report, fmt.Errorf("risk: %s 的冷却记录缺解冻日 —— 无法判断剩余窗口，状态置未知", record.Key)
		}
		remaining := daysUntil(report.Today, truncateToDay(record.UntilTradingDay))
		if remaining <= 0 {
			// 到期不是解除：库里仍是 active 说明没有人放行过，这里只是不恢复。
			// 但到期也必须有痕 —— 否则读面上「这条冷却怎么结束的」无从回答。
			expired := CooldownReleaseEvent{
				Scope:  p.scope,
				Key:    record.Key,
				Actor:  CooldownClockActor,
				Reason: fmt.Sprintf("窗口自然到期（解冻日 %s，今天 %s）", record.UntilTradingDay.Format("2006-01-02"), report.Today.Format("2006-01-02")),
				Kind:   CooldownReleaseExpired,
				At:     report.Today,
			}
			if err := p.store.RecordCooldownRelease(ctx, expired); err != nil {
				return report, fmt.Errorf("risk: %s 已到期但到期留痕落库失败（不得静默结束冷却）: %w", record.Key, err)
			}
			report.Expired = append(report.Expired, record.Key)
			continue
		}
		if _, err := p.state.RestoreUntil(record.Key, p.state.Tick()+remaining); err != nil {
			p.state.MarkUnknown(err.Error())
			return report, err
		}
		report.Restored = append(report.Restored, record.Key)
	}
	p.state.ClearUnknown()
	return report, nil
}

// CooldownStatus 是读面给一个键的三态（与熔断接管同一口径）。
type CooldownStatus string

const (
	// CooldownStatusActive 表示冷却中（`CheckOpen` 必然拒绝）。
	CooldownStatusActive CooldownStatus = "active"
	// CooldownStatusClear 表示没有冷却。
	CooldownStatusClear CooldownStatus = "clear"
	// CooldownStatusUnknown 表示读不到状态（渲染成 clear 就是事故）。
	CooldownStatusUnknown CooldownStatus = "unknown"
)

// CooldownView 是读面的一行（谁在冷却、到哪天、凭什么、谁放行过）。
type CooldownView struct {
	Scope  string
	Key    string
	Status CooldownStatus
	Active bool
	// Persisted 表示这一行来自库（false = 只在内存里，落库失败或尚未落库）。
	Persisted bool
	// RemainingDays 是距解冻的剩余自然日（<=0 表示已到期）。
	RemainingDays     int
	TriggeredAt       time.Time
	TriggerReason     string
	UntilTradingDay   time.Time
	LossBps           float64
	ThresholdBps      float64
	Samples           int
	PolicyVersion     string
	LastReleasedAt    time.Time
	LastReleasedBy    string
	LastReleaseReason string
	LastReleaseKind   CooldownReleaseKind
	// Reason 在 unknown 时点名读不到什么。
	Reason string
}

// View 读回当前冷静期读面（库为真相，内存里未落库的键补一行 Persisted=false）。
//
// 读失败返回 unknown 行 + error：调用方拿到错误还想渲染，看到的是 unknown 而不是
// 「一切正常，没有冷却」。
func (p *PersistentCooldown) View(ctx context.Context, today time.Time) ([]CooldownView, error) {
	if today.IsZero() {
		return []CooldownView{{Scope: p.scope, Status: CooldownStatusUnknown, Reason: "读面缺少 today"}},
			fmt.Errorf("risk: 冷静期读面需要显式的 today")
	}
	day := truncateToDay(today)
	records, err := p.store.LoadCooldowns(ctx, p.scope)
	if err != nil {
		return []CooldownView{{Scope: p.scope, Status: CooldownStatusUnknown, Reason: fmt.Sprintf("读取冷静期状态失败: %v", err)}},
			fmt.Errorf("risk: 冷静期读面读取失败: %w", err)
	}

	views := make([]CooldownView, 0, len(records))
	persisted := map[string]bool{}
	for _, record := range records {
		persisted[record.Key] = true
		view := CooldownView{
			Scope:             record.Scope,
			Key:               record.Key,
			Persisted:         true,
			TriggeredAt:       record.TriggeredAt,
			TriggerReason:     record.TriggerReason,
			UntilTradingDay:   truncateToDay(record.UntilTradingDay),
			LossBps:           record.LossBps,
			ThresholdBps:      record.ThresholdBps,
			Samples:           record.Samples,
			PolicyVersion:     record.PolicyVersion,
			LastReleasedAt:    record.LastReleasedAt,
			LastReleasedBy:    record.LastReleasedBy,
			LastReleaseReason: record.LastReleaseReason,
			LastReleaseKind:   record.LastReleaseKind,
		}
		if record.Active {
			if record.UntilTradingDay.IsZero() {
				view.Status = CooldownStatusUnknown
				view.Reason = "active 记录缺解冻日 —— 剩余窗口无法判定"
				views = append(views, view)
				continue
			}
			view.UntilTradingDay = truncateToDay(record.UntilTradingDay)
			view.RemainingDays = daysUntil(day, view.UntilTradingDay)
			view.Status = CooldownStatusActive
			view.Active = true
		} else {
			view.Status = CooldownStatusClear
		}
		views = append(views, view)
	}

	// 内存里有、库里没有的键：落库失败或本进程刚触发尚未落库。必须出现在读面里，
	// 否则「读面说没有冷却」与「CheckOpen 拒单」会互相矛盾。
	for key, until := range p.memoryUntil() {
		if persisted[key] {
			continue
		}
		views = append(views, CooldownView{
			Scope:         p.scope,
			Key:           key,
			Status:        CooldownStatusActive,
			Active:        true,
			Persisted:     false,
			RemainingDays: until - p.state.Tick(),
			PolicyVersion: p.policy.Version,
			Reason:        "仅在内存中：触发时落库失败，重启后会丢",
		})
	}
	return views, nil
}

// memoryUntil 复制一份内存冷却表（读面不持有状态机内部 map 的引用）。
func (p *PersistentCooldown) memoryUntil() map[string]int {
	return p.state.snapshot()
}

// daysUntil 返回从 from 到 to 的自然日差（to 早于 from 时为负）。
//
// 两侧都按 UTC 的「日」比较：库里 DATE 读回来是 UTC 零点，调用方传的 today 可能
// 带本地时区，直接相减会在时区边界上多算/少算一天。
func daysUntil(from, to time.Time) int {
	return int(to.Sub(from).Hours() / 24)
}
