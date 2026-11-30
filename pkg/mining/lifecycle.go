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

	reg, ok := b.byNameHash[name][versionHash]
	if !ok {
		return nil, fmt.Errorf("factor %q: version %s not registered; nothing to transition", name, versionHash)
	}
	if !to.Valid() || to == domain.RegistrationRolledBack {
		err := fmt.Errorf("%w: factor %q version %s → %q (回滚只能走 Rollback，未知状态不收)", ErrIllegalTransition, name, versionHash, to)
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
