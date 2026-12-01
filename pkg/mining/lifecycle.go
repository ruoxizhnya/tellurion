package mining

// 因子版本的生命周期状态机（I-V13.P1 / ADR-045 D2）。
//
// 账本（registration_book.go）记「谁在什么时候把哪一版接进来」；本文件记
// 「这一版走到了哪一步」。两件事分开但不分家：状态是账本记录上的一个字段，
// 迁移与登记共用同一条审计流——一个因子版本凭哪份证据上线，要能在同一处
// 回答。六态迁移：draft → screened → validated → approved → production →
// retired；回滚（rolled_back）是账本操作，见 Rollback。

import (
	"fmt"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

// 签核判定（角色分离 / 有限期例外 / 证据包）的唯一实现在 `pkg/domain.SignOff`：
// 库写路径（pkg/storage）与进程内账本用的是同一份规则，本包只做「锁 + 审计 +
// 落地」三件事。三个哨兵与例外类型保持本包原名，调用方与用例不必改。
var (
	// ErrIllegalTransition 是非法迁移的哨兵：跳过中间态、倒退、从终态再出发
	// 一律拒绝（fail-closed），且拒绝本身也写审计。
	ErrIllegalTransition = domain.ErrIllegalTransition
	// ErrRoleSeparation 是治理角色冲突的哨兵：同一个人不得同时占提出/验证/
	// 批准中的两个角色——除非带一份**有限期**的显式例外（ADR-045 D6）。
	ErrRoleSeparation = domain.ErrRoleSeparation
	// ErrMissingEvidence 是证据包缺失/不匹配的哨兵（ADR-045 D5）。
	ErrMissingEvidence = domain.ErrMissingEvidence
)

// RoleException 是同人兼任的显式破例：原因 + 到期时刻（定义在 domain，
// 与库写路径共用同一个类型）。
type RoleException = domain.RoleException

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

// signOff 是治理签核入口的落地：判定交给 `domain.SignOff`（库写路径用同一份），
// 本函数只做「锁 → 审计 → 改投影」三件事，不复制任何判定条件。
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
	outcome, err := domain.SignOff(*reg, to, actor, evidence, exception, at)
	if err != nil {
		b.auditIllegal(name, versionHash, to, actor, err)
		return nil, err
	}

	*reg = outcome.Registration
	detail := fmt.Sprintf("%s → %s", outcome.From, outcome.Registration.Status)
	if outcome.Registration.Status == domain.RegistrationApproved {
		detail += fmt.Sprintf("；证据包 %s", outcome.Registration.Evidence.Hash())
	}
	if outcome.ExceptionApplied {
		detail += fmt.Sprintf("；角色例外：%s（到期 %s）",
			outcome.Registration.ExceptionReason, outcome.Registration.ExceptionExpiresAt.Format(time.RFC3339))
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
