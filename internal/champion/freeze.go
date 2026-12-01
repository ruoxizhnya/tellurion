package champion

// I-V44.P6 / E-V44-3：V1 冠军冻结语义。
//
// 为什么需要这一单元：`docs/v1-champion.md` 目前在 a 段保持
// `status: unfrozen`，而 `TestV1ChampionDocStaysUnfrozen` 只证明「文档没被
// 冻」——它是一条反向断言。真正缺的是**冻结之后语义真的生效**：V2 不能覆盖
// V1 的记录、不能把 V1 标成某个 V2 阶段的等价物、不能把 V1 放进可晋级范围；
// 解冻必须是显式动作并留审计；冻结状态必须读得出来（谁冻的、为什么、何时）。
//
// 四条纪律：
//
//  1. **状态只由持久事件日志推出**（`FreezeStore`），不是进程内布尔开关。
//     重启只会重放同一份日志 —— 所以「重启自然解冻」在结构上不成立；
//     调用方读日志失败必须当错误处理，不能当空日志（空日志 = 从未冻结）。
//  2. **解冻要审计**：人、原因、证据坐标缺一即拒绝。加载日志时同样校验，
//     所以一条被篡改的「无审计解冻」会让整份状态不可信，而不是悄悄放行。
//  3. **冻结期间对 V1 的写入一律拒绝**：覆盖身份、标记阶段等价物、放入
//     可晋级范围三条路径分别点名，不合并成一句「不允许」。
//  4. **读面是一等公民**：`State`/`Explain` 直接回答「是不是冻结、谁冻的、
//     什么时候、为什么」，不要求读的人去翻事件日志。
//
// 本文件是纯领域逻辑（唯一外部能力是 `FreezeStore` 的读写）：不碰存储实现、
// 不碰 HTTP、不碰 `pkg/risk`/`pkg/backtest`（那边迁移在途）。

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// 冻结语义的哨兵错误：调用方用 errors.Is 取证，不解析错误字符串。
var (
	// ErrV1Frozen 表示 V1 处于冻结期，对它的写入被拒。
	ErrV1Frozen = errors.New("champion: V1 已冻结，写入被拒")
	// ErrFreezeInvalid 表示冻结/解冻登记的形状不合法（缺人、缺原因、缺坐标等）。
	ErrFreezeInvalid = errors.New("champion: 冻结登记不合法")
	// ErrUnfreezeAuditMissing 表示解冻缺少审计（人 / 原因 / 证据坐标）。
	ErrUnfreezeAuditMissing = errors.New("champion: 解冻缺少审计")
	// ErrFreezeStoreMissing 表示没有持久日志：此时「未冻结」是不可判定的，
	// 不能当成默认未冻结。
	ErrFreezeStoreMissing = errors.New("champion: 缺少冻结事件日志，冻结状态不可判定")
	// ErrNotFrozen 表示对未冻结的 V1 发起解冻。
	ErrNotFrozen = errors.New("champion: V1 未冻结")
	// ErrAlreadyFrozen 表示对已冻结的 V1 再次冻结。
	ErrAlreadyFrozen = errors.New("champion: V1 已冻结，不能重复冻结")
	// ErrV1WriteInvalid 表示写入请求形状不合法（未知写入种类等）。
	ErrV1WriteInvalid = errors.New("champion: V1 写入请求不合法")
)

// FreezeEventKind 是事件种类（冻结 / 解冻），也是持久日志的唯一合法词表。
type FreezeEventKind string

const (
	// FreezeEventFreeze 是冻结动作。
	FreezeEventFreeze FreezeEventKind = "freeze"
	// FreezeEventUnfreeze 是解冻动作（必须带审计三件套）。
	FreezeEventUnfreeze FreezeEventKind = "unfreeze"
)

// FreezeEvent 是持久日志里的一条动作记录（append-only）。
type FreezeEvent struct {
	// Kind 是动作种类。
	Kind FreezeEventKind
	// StrategyID 是被冻结的 V1 策略身份。
	StrategyID string
	// IdentityHash 是冻结时的身份 hash（冻结的是「这一个版本」，不是名字）。
	IdentityHash string
	// Actor 是执行人（来自受信鉴权转发）。
	Actor string
	// Reason 是冻结/解冻原因（人可读，进读面）。
	Reason string
	// Reference 是依据坐标（裁决 / 报告 / 事故单）；解冻时必填。
	Reference string
	// At 是动作时刻。
	At time.Time
}

// FreezeStore 是冻结事件日志的持久读写面。
//
// **实现必须是持久化的**：本类型靠它回答「重启之后是否仍冻结」。把事件放在
// 进程内存里的实现只适用于测试（重启即丢事件 = 静默解冻），不得接到生产。
type FreezeStore interface {
	// Events 返回全部事件，按发生顺序（append-only，新的在后）。
	Events(ctx context.Context) ([]FreezeEvent, error)
	// Append 追加一条事件；实现必须持久化后才返回 nil。
	Append(ctx context.Context, event FreezeEvent) error
}

// FreezeRecord 是一次冻结动作的输入。
type FreezeRecord struct {
	// StrategyID 是被冻结的策略身份（必填）。
	StrategyID string
	// IdentityHash 是冻结的身份 hash（必填：冻结的是版本，不是名字）。
	IdentityHash string
	// Actor 是执行人（必填）。
	Actor string
	// Reason 是冻结原因（必填：读面要回答「为什么冻结」）。
	Reason string
	// Reference 是依据坐标（可空：冻结可以在事故现场直接做）。
	Reference string
	// At 是动作时刻（必填，零值即拒绝：没有时间的审计无法排序）。
	At time.Time
}

// UnfreezeRequest 是一次解冻动作的输入（审计三件套必填）。
type UnfreezeRequest struct {
	// Actor 是执行人。
	Actor string
	// Reason 是解冻原因。
	Reason string
	// Reference 是解冻依据坐标（复审记录 / 裁决）：解冻必须有据可查。
	Reference string
	// At 是动作时刻。
	At time.Time
}

// FreezeState 是读面：冻结与否、谁冻的、何时、为什么。
type FreezeState struct {
	// Frozen 报告当前是否处于冻结期。
	Frozen bool
	// StrategyID / IdentityHash 是被冻结的对象。
	StrategyID   string
	IdentityHash string
	// Since / Actor / Reason / Reference 是本次冻结的来处。
	Since     time.Time
	Actor     string
	Reason    string
	Reference string
	// UnfrozenAt / UnfrozenActor / UnfreezeRef 是最近一次解冻的审计（未解冻为空）。
	UnfrozenAt    time.Time
	UnfrozenActor string
	UnfreezeRef   string
	// Events 是重放用的事件副本（按发生顺序）。
	Events []FreezeEvent
}

// Explain 给出一句可直接进日志/报告的说明。
//
// 读面要能自解释：值班的人拿到 `Frozen=true` 之后，下一个问题一定是
// 「谁冻的、什么时候、为什么」，这里一次答完。
func (s FreezeState) Explain() string {
	if !s.Frozen {
		if !s.UnfrozenAt.IsZero() {
			return fmt.Sprintf("V1 %s 未冻结：最近一次解冻 %s 由 %s 执行（依据 %s）",
				s.StrategyID, s.UnfrozenAt.Format(time.RFC3339), s.UnfrozenActor, s.UnfreezeRef)
		}
		return fmt.Sprintf("V1 %s 未冻结：日志中没有冻结动作", s.StrategyID)
	}
	return fmt.Sprintf("V1 %s（身份 %s）自 %s 起冻结，执行人 %s，原因：%s",
		s.StrategyID, s.IdentityHash, s.Since.Format(time.RFC3339), s.Actor, s.Reason)
}

// V1WriteKind 是试图改写 V1 的写入种类。
type V1WriteKind string

const (
	// V1WriteIdentity 是覆盖 V1 的身份记录（V2 不得改写 V1）。
	V1WriteIdentity V1WriteKind = "identity"
	// V1WriteStage 是把 V1 标记成某个阶段（含「与 V2 阶段等价」）。
	V1WriteStage V1WriteKind = "stage"
	// V1WritePromotion 是把 V1 放进可晋级范围。
	V1WritePromotion V1WriteKind = "promotion"
)

// V1Write 是一次针对 V1 的写请求。
type V1Write struct {
	// TargetID 是被写的对象（只有等于冻结对象时才受冻结约束）。
	TargetID string
	// Kind 是写入种类。
	Kind V1WriteKind
	// Stage 是 Kind=stage 时试图写入的阶段。
	Stage Stage
	// Author 是发起方（进拒绝原因，便于追责）。
	Author string
}

// V1Freeze 是 V1 冻结语义的入口（并发安全）。
//
// 状态不缓存在结构里：每次判定都从 store 重放。事件日志很小，而「缓存与
// 日志不一致」正是冻结语义最不能出的错。
type V1Freeze struct {
	store FreezeStore
	mu    sync.Mutex
}

// NewV1Freeze 构造冻结入口；没有持久日志即拒绝（不可判定不等于未冻结）。
func NewV1Freeze(store FreezeStore) (*V1Freeze, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: 冻结状态必须有持久事件日志，重启后由同一份日志重建", ErrFreezeStoreMissing)
	}
	return &V1Freeze{store: store}, nil
}

// State 重放日志并返回当前冻结状态与来处。
func (f *V1Freeze) State(ctx context.Context) (FreezeState, error) {
	return f.state(ctx)
}

// Frozen 回答「当前是否冻结」。
func (f *V1Freeze) Frozen(ctx context.Context) (bool, error) {
	state, err := f.state(ctx)
	if err != nil {
		return false, err
	}
	return state.Frozen, nil
}

// Freeze 执行一次冻结（已冻结时拒绝重复冻结）。
func (f *V1Freeze) Freeze(ctx context.Context, record FreezeRecord) error {
	if err := validateFreezeRecord(record); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	state, err := f.stateLocked(ctx)
	if err != nil {
		return err
	}
	if state.Frozen {
		return fmt.Errorf("%w: %s 自 %s 起已冻结", ErrAlreadyFrozen, state.StrategyID, state.Since.Format(time.RFC3339))
	}
	event := FreezeEvent{
		Kind:         FreezeEventFreeze,
		StrategyID:   strings.TrimSpace(record.StrategyID),
		IdentityHash: strings.TrimSpace(record.IdentityHash),
		Actor:        strings.TrimSpace(record.Actor),
		Reason:       strings.TrimSpace(record.Reason),
		Reference:    strings.TrimSpace(record.Reference),
		At:           record.At,
	}
	return f.store.Append(ctx, event)
}

// Unfreeze 执行一次解冻。
//
// 解冻是**显式动作**：必须由人带着原因与依据坐标发起，并写进持久日志。
// 改配置、重启、丢事件都不会让状态变成「未冻结」——前两者不产生审计，
// 后者会让日志自相矛盾（解冻事件出现在冻结之前）而被拒绝。
func (f *V1Freeze) Unfreeze(ctx context.Context, request UnfreezeRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	state, err := f.stateLocked(ctx)
	if err != nil {
		return err
	}
	if !state.Frozen {
		return fmt.Errorf("%w: 没有可解冻的冻结动作", ErrNotFrozen)
	}
	if err := validateUnfreezeAudit(request); err != nil {
		return err
	}
	event := FreezeEvent{
		Kind:         FreezeEventUnfreeze,
		StrategyID:   state.StrategyID,
		IdentityHash: state.IdentityHash,
		Actor:        strings.TrimSpace(request.Actor),
		Reason:       strings.TrimSpace(request.Reason),
		Reference:    strings.TrimSpace(request.Reference),
		At:           request.At,
	}
	return f.store.Append(ctx, event)
}

// Guard 判定一次针对 V1 的写入是否放行。
//
// 冻结期间三个面分别拒绝：覆盖身份、标记阶段（含 V2 阶段的等价物）、
// 放进可晋级范围。拒绝原因点名发起方与具体路径，避免「不允许」这种
// 无法定位的回复。
func (f *V1Freeze) Guard(ctx context.Context, write V1Write) error {
	if strings.TrimSpace(write.TargetID) == "" {
		return fmt.Errorf("%w: 缺少 target_id", ErrV1WriteInvalid)
	}
	switch write.Kind {
	case V1WriteIdentity, V1WriteStage, V1WritePromotion:
	default:
		return fmt.Errorf("%w: 未知写入种类 %q", ErrV1WriteInvalid, write.Kind)
	}

	state, err := f.state(ctx)
	if err != nil {
		return err
	}
	if !state.Frozen || write.TargetID != state.StrategyID {
		return nil
	}
	author := strings.TrimSpace(write.Author)
	if author == "" {
		author = "未署名发起方"
	}
	switch write.Kind {
	case V1WriteIdentity:
		return fmt.Errorf("%w: %s 试图覆盖已冻结的 V1 身份（自 %s 起冻结，执行人 %s）",
			ErrV1Frozen, author, state.Since.Format(time.RFC3339), state.Actor)
	case V1WriteStage:
		return fmt.Errorf("%w: %s 试图把已冻结的 V1 标记为阶段 %q（冻结的 V1 不与任何阶段等价）",
			ErrV1Frozen, author, write.Stage)
	default:
		return fmt.Errorf("%w: %s 试图把已冻结的 V1 放进可晋级范围", ErrV1Frozen, author)
	}
}

// FilterPromotable 从候选集合里剔除冻结的 V1。
//
// 这是读面的「不得让 V1 出现在可晋级范围」：调用方不必自己记得 V1 是否冻结，
// 过滤由本方法做，漏掉一次就是一次不该发生的晋级。
func (f *V1Freeze) FilterPromotable(ctx context.Context, candidates []string) ([]string, error) {
	state, err := f.state(ctx)
	if err != nil {
		return nil, err
	}
	kept := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if state.Frozen && candidate == state.StrategyID {
			continue
		}
		kept = append(kept, candidate)
	}
	return kept, nil
}

// state 是并发安全的读面实现。
func (f *V1Freeze) state(ctx context.Context) (FreezeState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stateLocked(ctx)
}

// stateLocked 重放日志；调用方持锁。
func (f *V1Freeze) stateLocked(ctx context.Context) (FreezeState, error) {
	events, err := f.store.Events(ctx)
	if err != nil {
		// 读不到日志 ≠ 空日志：当成未冻结就是「重启自然解冻」的漏洞。
		return FreezeState{}, fmt.Errorf("%w: %v", ErrFreezeStoreMissing, err)
	}
	return replayFreezeEvents(events)
}

// replayFreezeEvents 把事件日志重放成读面状态，并校验日志自洽。
//
// 校验点：
//   - 词表外种类拒绝；
//   - freeze 必须发生在未冻结时，unfreeze 必须发生在冻结时（顺序自洽）；
//   - 解冻事件必须带齐审计三件套 —— 一条无审计解冻会让整份状态不可信。
func replayFreezeEvents(events []FreezeEvent) (FreezeState, error) {
	ordered := make([]FreezeEvent, len(events))
	copy(ordered, events)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].At.Before(ordered[j].At) })

	state := FreezeState{Events: ordered}
	for index, event := range ordered {
		switch event.Kind {
		case FreezeEventFreeze:
			if state.Frozen {
				return FreezeState{}, fmt.Errorf("%w: 第 %d 条 frozen 事件重复（%s 已冻结）", ErrFreezeInvalid, index, event.StrategyID)
			}
			if err := validateFreezeRecord(FreezeRecord{
				StrategyID:   event.StrategyID,
				IdentityHash: event.IdentityHash,
				Actor:        event.Actor,
				Reason:       event.Reason,
				Reference:    event.Reference,
				At:           event.At,
			}); err != nil {
				return FreezeState{}, fmt.Errorf("%w: 第 %d 条 %v", ErrFreezeInvalid, index, err)
			}
			state.Frozen = true
			state.StrategyID = event.StrategyID
			state.IdentityHash = event.IdentityHash
			state.Since = event.At
			state.Actor = event.Actor
			state.Reason = event.Reason
			state.Reference = event.Reference
		case FreezeEventUnfreeze:
			if !state.Frozen {
				return FreezeState{}, fmt.Errorf("%w: 第 %d 条解冻事件之前没有冻结动作", ErrFreezeInvalid, index)
			}
			if err := validateUnfreezeAudit(UnfreezeRequest{
				Actor:     event.Actor,
				Reason:    event.Reason,
				Reference: event.Reference,
				At:        event.At,
			}); err != nil {
				return FreezeState{}, fmt.Errorf("%w: 第 %d 条 %v", ErrFreezeInvalid, index, err)
			}
			state.Frozen = false
			state.UnfrozenAt = event.At
			state.UnfrozenActor = event.Actor
			state.UnfreezeRef = event.Reference
		default:
			return FreezeState{}, fmt.Errorf("%w: 第 %d 条事件种类 %q 不在词表内", ErrFreezeInvalid, index, event.Kind)
		}
	}
	return state, nil
}

// validateFreezeRecord 校验冻结登记：对象、身份、人、原因、时刻必填。
func validateFreezeRecord(record FreezeRecord) error {
	var missing []string
	if strings.TrimSpace(record.StrategyID) == "" {
		missing = append(missing, "strategy_id")
	}
	if strings.TrimSpace(record.IdentityHash) == "" {
		missing = append(missing, "identity_hash")
	}
	if strings.TrimSpace(record.Actor) == "" {
		missing = append(missing, "actor")
	}
	if strings.TrimSpace(record.Reason) == "" {
		missing = append(missing, "reason")
	}
	if record.At.IsZero() {
		missing = append(missing, "at")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: 冻结登记缺少 %s", ErrFreezeInvalid, strings.Join(missing, ", "))
	}
	return nil
}

// validateUnfreezeAudit 校验解冻审计：人、原因、证据坐标、时刻必填。
func validateUnfreezeAudit(request UnfreezeRequest) error {
	var missing []string
	if strings.TrimSpace(request.Actor) == "" {
		missing = append(missing, "actor")
	}
	if strings.TrimSpace(request.Reason) == "" {
		missing = append(missing, "reason")
	}
	if strings.TrimSpace(request.Reference) == "" {
		missing = append(missing, "reference")
	}
	if request.At.IsZero() {
		missing = append(missing, "at")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: 解冻必须写明 %s（人 / 原因 / 依据坐标缺一不可）",
			ErrUnfreezeAuditMissing, strings.Join(missing, ", "))
	}
	return nil
}
