package mining

// 因子版本的生命周期状态机（I-V13.P1 / ADR-045 D2）。
//
// 账本（registration_book.go）记「谁在什么时候把哪一版接进来」；本文件记
// 「这一版走到了哪一步」。两件事分开但不分家：状态是账本记录上的一个字段，
// 迁移与登记共用同一条审计流——一个因子版本凭哪份证据上线，要能在同一处
// 回答。六态迁移：draft → screened → validated → approved → production →
// retired；回滚（rolled_back）是账本操作，见 Rollback。

import (
	"errors"
	"fmt"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

// ErrIllegalTransition 是非法迁移的哨兵：跳过中间态、倒退、从终态再出发
// 一律拒绝（fail-closed），且拒绝本身也写审计。
var ErrIllegalTransition = errors.New("mining: illegal lifecycle transition")

// ErrRoleSeparation 是治理角色冲突的哨兵：同一个人不得同时占提出/验证/批准
// 中的两个角色——除非带一份**有限期**的显式例外（ADR-045 D6）。
var ErrRoleSeparation = errors.New("mining: governance role separation violated")

// ErrMissingEvidence 是证据包缺失/不匹配的哨兵（ADR-045 D5）。
var ErrMissingEvidence = errors.New("mining: promotion evidence missing or mismatched")

// RoleException 是同人兼任的显式破例：原因 + 到期时刻。
//
// 破例必须有限期：到期即失效，下一次迁移一律重判。不允许「先例已经破了」
// 这种无限期借口——否则角色分离会在第一次例外之后永久失效。
type RoleException struct {
	Reason    string
	ExpiresAt time.Time
}

// validate 校验例外本身可用（原因非空 + 尚未到期）。
func (e RoleException) validate(at time.Time) error {
	if strings.TrimSpace(e.Reason) == "" {
		return fmt.Errorf("%w: 例外必须写明原因", ErrRoleSeparation)
	}
	if !e.ExpiresAt.After(at) {
		return fmt.Errorf("%w: 例外已于 %s 到期（破例有限期，到期即失效）", ErrRoleSeparation, e.ExpiresAt.Format(time.RFC3339))
	}
	return nil
}

// CanTransition 报告 from → to 是否是一条允许的生命周期迁移。
//
// 边表的唯一权威在 `pkg/domain`（库写路径也要用同一张表），本包不复制一份。
func CanTransition(from, to domain.RegistrationStatus) bool {
	return domain.CanTransition(from, to)
}

// Transition 把一个版本推到下一个生命周期态，写审计（谁/何时/为什么）。
//
// 拒收三种情况并**都留痕**（ActionTransitionRejected）：
//   - 目标态未知（含 rolled_back —— 回滚只能走 Rollback，不能当普通迁移）；
//   - 迁移边不在允许表内（跳步/倒退/从终态再出发）；
//   - actor 为空（审计「谁」不可缺）。
//
// 目标版本不存在直接报错：状态迁移的前提是「这一版在册」。
func (b *RegistrationBook) Transition(name cdom.FactorType, versionHash string, to domain.RegistrationStatus, actor, reason string, at time.Time) (*domain.FactorRegistration, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.guardWritable("transition"); err != nil {
		return nil, err
	}
	reg, ok := b.byNameHash[name][versionHash]
	if !ok {
		return nil, fmt.Errorf("factor %q: version %s not registered; nothing to transition", name, versionHash)
	}
	if !to.Valid() || to == domain.RegistrationRolledBack {
		err := fmt.Errorf("%w: factor %q version %s → %q (回滚只能走 Rollback，未知状态不收)", ErrIllegalTransition, name, versionHash, to)
		b.auditIllegal(name, versionHash, to, actor, err)
		return nil, err
	}
	if to == domain.RegistrationValidated || to == domain.RegistrationApproved {
		err := fmt.Errorf("%w: factor %q version %s → %q 必须走 MarkValidated / Approve（角色分离与证据包在专用入口校验）",
			ErrIllegalTransition, name, versionHash, to)
		b.auditIllegal(name, versionHash, to, actor, err)
		return nil, err
	}
	if strings.TrimSpace(actor) == "" {
		err := fmt.Errorf("%w: factor %q version %s → %q: actor missing (审计「谁」不可缺)", ErrIllegalTransition, name, versionHash, to)
		b.auditIllegal(name, versionHash, to, actor, err)
		return nil, err
	}
	from := reg.Status
	if !CanTransition(from, to) {
		err := fmt.Errorf("%w: factor %q version %s: %s → %s 不是允许的迁移（跳步/倒退/终态再出发一律拒绝）",
			ErrIllegalTransition, name, versionHash, from, to)
		b.auditIllegal(name, versionHash, to, actor, err)
		return nil, err
	}

	reg.Status = to
	b.audit = append(b.audit, domain.RegistrationAuditEntry{
		Name:        name,
		VersionHash: versionHash,
		Action:      domain.ActionTransition,
		Actor:       actor,
		Reason:      reason,
		Detail:      fmt.Sprintf("%s → %s", from, to),
		At:          at,
	})
	out := *reg
	return &out, nil
}

// auditIllegal 把一次被拒绝的迁移写进审计流。
func (b *RegistrationBook) auditIllegal(name cdom.FactorType, versionHash string, to domain.RegistrationStatus, actor string, cause error) {
	b.audit = append(b.audit, domain.RegistrationAuditEntry{
		Name:        name,
		VersionHash: versionHash,
		Action:      domain.ActionTransitionRejected,
		Actor:       actor,
		Reason:      cause.Error(),
		Detail:      fmt.Sprintf("attempted → %s", to),
		At:          time.Now().UTC(),
	})
}

// MarkValidated 是 screened → validated 的唯一入口（精验签核）。
//
// 验证人与提出人必须是不同的人；同人兼任只有在带一份**有限期**例外时放行，
// 例外原样记在登记记录上（谁批的破例、为什么、什么时候到期）。拒绝留痕。
func (b *RegistrationBook) MarkValidated(name cdom.FactorType, versionHash, validator, reason string, exception *RoleException, at time.Time) (*domain.FactorRegistration, error) {
	return b.signOff(name, versionHash, domain.RegistrationValidated, validator, reason, nil, exception, at)
}

// Approve 是 validated → approved 的唯一入口（审批转正）。
//
// 审批人不得与提出人、验证人同一人（例外同上）。证据包（ADR-045 D5）必须
// 六项齐全，且其 definition_hash 必须等于这一版的版本哈希——证据只能证明
// 「这一版」，拿旧版报告给新版背书在这里被拒。
func (b *RegistrationBook) Approve(name cdom.FactorType, versionHash, approver, reason string, evidence *domain.FactorPromotionEvidence, exception *RoleException, at time.Time) (*domain.FactorRegistration, error) {
	return b.signOff(name, versionHash, domain.RegistrationApproved, approver, reason, evidence, exception, at)
}

// signOff 是两个治理签核入口的共用实现：状态边 → 角色 → 例外 → 证据 → 审计。
func (b *RegistrationBook) signOff(name cdom.FactorType, versionHash string, to domain.RegistrationStatus, actor, reason string, evidence *domain.FactorPromotionEvidence, exception *RoleException, at time.Time) (*domain.FactorRegistration, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.guardWritable("sign-off"); err != nil {
		return nil, err
	}
	reg, ok := b.byNameHash[name][versionHash]
	if !ok {
		return nil, fmt.Errorf("factor %q: version %s not registered; nothing to sign off", name, versionHash)
	}
	if strings.TrimSpace(actor) == "" {
		err := fmt.Errorf("%w: factor %q version %s → %q: actor missing（签核必须记「谁」）", ErrRoleSeparation, name, versionHash, to)
		b.auditIllegal(name, versionHash, to, actor, err)
		return nil, err
	}
	from := reg.Status
	if !domain.CanTransition(from, to) {
		err := fmt.Errorf("%w: factor %q version %s: %s → %s 不是允许的迁移", ErrIllegalTransition, name, versionHash, from, to)
		b.auditIllegal(name, versionHash, to, actor, err)
		return nil, err
	}

	// 证据包：只有 approved 需要，且是硬前置（缺了不放行、不「差不多」）。
	if to == domain.RegistrationApproved {
		if evidence == nil {
			err := fmt.Errorf("%w: factor %q version %s: 证据包缺失（精验报告/5+1/OOS/快照身份/定义 hash 五项齐全才能 approved）", ErrMissingEvidence, name, versionHash)
			b.auditIllegal(name, versionHash, to, actor, err)
			return nil, err
		}
		if err := evidence.Validate(); err != nil {
			err = fmt.Errorf("factor %q version %s: %w", name, versionHash, err)
			b.auditIllegal(name, versionHash, to, actor, err)
			return nil, err
		}
		if evidence.DefinitionHash != versionHash {
			err := fmt.Errorf("%w: factor %q version %s: 证据包指向定义 %s（拿别的版本给这一版背书）",
				ErrMissingEvidence, name, versionHash, evidence.DefinitionHash)
			b.auditIllegal(name, versionHash, to, actor, err)
			return nil, err
		}
	}

	// 角色冲突：新签核人与已有角色同人 → 必须有限期例外。
	conflict := ""
	switch to {
	case domain.RegistrationValidated:
		if actor == reg.ProposedBy {
			conflict = fmt.Sprintf("validated_by=%s 同时是 proposed_by", actor)
		}
	case domain.RegistrationApproved:
		if actor == reg.ProposedBy {
			conflict = fmt.Sprintf("approved_by=%s 同时是 proposed_by", actor)
		} else if actor == reg.ValidatedBy {
			conflict = fmt.Sprintf("approved_by=%s 同时是 validated_by", actor)
		}
	}
	if conflict != "" {
		if exception == nil {
			err := fmt.Errorf("%w: factor %q version %s: %s（同人兼任必须登记有限期例外）", ErrRoleSeparation, name, versionHash, conflict)
			b.auditIllegal(name, versionHash, to, actor, err)
			return nil, err
		}
		if err := exception.validate(at); err != nil {
			err = fmt.Errorf("factor %q version %s: %w（%s）", name, versionHash, err, conflict)
			b.auditIllegal(name, versionHash, to, actor, err)
			return nil, err
		}
		expires := exception.ExpiresAt
		reg.ExceptionExpiresAt = &expires
		reg.ExceptionReason = exception.Reason
	}

	switch to {
	case domain.RegistrationValidated:
		reg.ValidatedBy = actor
	case domain.RegistrationApproved:
		reg.ApprovedBy = actor
		reg.Evidence = evidence
	}
	reg.Status = to
	detail := fmt.Sprintf("%s → %s", from, to)
	if to == domain.RegistrationApproved {
		detail += fmt.Sprintf("；证据包 %s", evidence.Hash())
	}
	if conflict != "" {
		detail += fmt.Sprintf("；角色例外：%s（到期 %s）", exception.Reason, exception.ExpiresAt.Format(time.RFC3339))
	}
	b.audit = append(b.audit, domain.RegistrationAuditEntry{
		Name:        name,
		VersionHash: versionHash,
		Action:      domain.ActionTransition,
		Actor:       actor,
		Reason:      reason,
		Detail:      detail,
		At:          at,
	})
	out := *reg
	return &out, nil
}

// Status 返回某版本的当前生命周期态；不存在 → ok=false。
func (b *RegistrationBook) Status(name cdom.FactorType, versionHash string) (domain.RegistrationStatus, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	reg, ok := b.byNameHash[name][versionHash]
	if !ok {
		return "", false
	}
	return reg.Status, true
}
