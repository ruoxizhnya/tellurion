package storage

import (
	"context"
	"fmt"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

// 因子生命周期（I-V13.P1 / ADR-045 D2）的库侧落点。
//
// 账本的持久化真相是 factor_registrations.status：一条记录只有一个状态，
// 进程内 RegistrationBook 是它的投影（重启从库重建）。状态迁移必须同时
// 写状态与审计（同一张表 factor_registration_audit，与登记/回滚共用一条流）。
//
// 边表（哪条迁移合法）的唯一权威在 `pkg/domain.CanTransition` —— 库写路径
// 与进程内账本共用一张表，不在两处各写一份规则。

// FactorLifecycleSchemaDDL 是 Migration 069：把 status 枚举从「登记即生效」
// （active / rolled_back）升级为六态 + rolled_back，并扩展审计动作枚举。
//
// 为什么不新增列：一个版本在任一时刻只有一个状态。若保留 status='active'
// 再另加 lifecycle 列，就会出现「哪一列决定能不能参与计算」的双真相，
// 与 ADR-045 D2「唯一的生命周期记录」冲突。
//
// 存量映射：旧 `active` = 「登记即生效，被回测/生产读取过」，在六态模型里
// 对应 production（已上线）。映射到 approved 等于凭空声称走过证据审批，
// 映射到 draft 会让存量因子突然从计算里消失 —— production 是唯一既保语义
// 又不伪造证据的落点。
var FactorLifecycleSchemaDDL = []string{
	`DO $$
	BEGIN
		ALTER TABLE factor_registrations DROP CONSTRAINT IF EXISTS factor_registrations_status_known;
		UPDATE factor_registrations SET status = 'production' WHERE status = 'active';
		ALTER TABLE factor_registrations ADD CONSTRAINT factor_registrations_status_known
			CHECK (status IN ('draft', 'screened', 'validated', 'approved', 'production', 'retired', 'rolled_back'));
		ALTER TABLE factor_registration_audit DROP CONSTRAINT IF EXISTS factor_registration_audit_action_known;
		ALTER TABLE factor_registration_audit ADD CONSTRAINT factor_registration_audit_action_known
			CHECK (action IN ('register', 'rollback', 'transition', 'transition_rejected'));
	END $$`,
}

// FactorGovernanceRolesSchemaDDL 是 Migration 070：治理角色（提出/验证/批准）
// 与有限期例外（I-V13.P6 / ADR-045 D6）。
//
// 为什么落在账本行上而不是另开一张「角色表」：角色是**这一版登记**的属性
// （谁提出这一版、谁验的、谁批的），随版本一起回读才有意义；另开一表就要
// 在每个读取点 join 一次，且容易出现「行在、角色行丢了」的半截记录。
//
// 存量回填：旧行没有提出人，用 registrar 回填——登记人就是提出人，是唯一
// 有据可依的映射；验证/批准人留空（旧系统没有这两步，不伪造）。
var FactorGovernanceRolesSchemaDDL = []string{
	`DO $$
	BEGIN
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS proposed_by TEXT NOT NULL DEFAULT '';
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS validated_by TEXT NOT NULL DEFAULT '';
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS approved_by TEXT NOT NULL DEFAULT '';
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS exception_expires_at TIMESTAMPTZ;
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS exception_reason TEXT NOT NULL DEFAULT '';
		UPDATE factor_registrations SET proposed_by = registrar WHERE btrim(proposed_by) = '';
		ALTER TABLE factor_registrations DROP CONSTRAINT IF EXISTS factor_registrations_roles_separated;
		ALTER TABLE factor_registrations ADD CONSTRAINT factor_registrations_roles_separated CHECK (
			btrim(proposed_by) <> ''
			AND (validated_by = '' OR validated_by <> proposed_by OR exception_expires_at IS NOT NULL)
			AND (approved_by = '' OR approved_by <> proposed_by OR exception_expires_at IS NOT NULL)
			AND (approved_by = '' OR validated_by = '' OR approved_by <> validated_by OR exception_expires_at IS NOT NULL)
			AND (exception_expires_at IS NULL OR btrim(exception_reason) <> '')
		);
	END $$`,
}

// FactorPromotionEvidenceSchemaDDL 是 Migration 071：转正证据包（I-V13.P2 /
// ADR-045 D5）。
//
// 账本只存引用与哈希（JSONB 一列），报告正文落 orchestration 证据坐标。
// DB 兜底：status='approved' 必须有证据包——「证据缺失也批了」这类行连
// 直接 INSERT 都进不来。历史 production 行（映射自旧 active）不在此列：
// 那是升级前的既成事实，不回填伪造证据。
var FactorPromotionEvidenceSchemaDDL = []string{
	`DO $$
	BEGIN
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS promotion_evidence JSONB;
		ALTER TABLE factor_registrations DROP CONSTRAINT IF EXISTS factor_registrations_approved_evidence;
		ALTER TABLE factor_registrations ADD CONSTRAINT factor_registrations_approved_evidence
			CHECK (status <> 'approved' OR promotion_evidence IS NOT NULL);
	END $$`,
}

// FactorRunHashSchemaDDL 是 Migration 072：挖掘留痕的运行指纹（I-V11.P6）。
//
// 淘汰理由必须挂在一个具体轮次上（规则版本 + 快照身份 + 候选集合）：同一条
// 「样本外不达标」，不同规则、不同数据下的含义并不相同。历史行允许为空
// （COALESCE 读回空串），新行由流水线始终写入。
var FactorRunHashSchemaDDL = []string{
	`DO $$
	BEGIN
		ALTER TABLE factor_mining_records ADD COLUMN IF NOT EXISTS run_hash CHAR(64) NOT NULL DEFAULT '';
		ALTER TABLE factor_mining_records DROP CONSTRAINT IF EXISTS factor_mining_records_run_hash_full;
		ALTER TABLE factor_mining_records ADD CONSTRAINT factor_mining_records_run_hash_full
			CHECK (run_hash = '' OR run_hash ~ '^[0-9a-f]{64}$');
	END $$`,
}

// TransitionFactorRegistration 持久化一次生命周期迁移。
//
// 语义与进程内 `RegistrationBook.Transition` 逐条对齐（拒绝同三类：目标态
// 未知/回滚标记、非法边、缺 actor），差别只有「真相在库」：UPDATE 带
// `AND status = $3` 做乐观并发——库里的状态已经不是 from 时拒绝，绝不把
// 一条过期的迁移写进账本（状态机只能从它实际所在的态往前走）。
func (s *PostgresStore) TransitionFactorRegistration(ctx context.Context, name cdom.FactorType, versionHash string, from, to domain.RegistrationStatus, actor, reason string, at time.Time) error {
	if !to.Valid() || to == domain.RegistrationRolledBack {
		return fmt.Errorf("factor %q: version %s → %q: 未知状态（回滚走 RollbackFactorRegistration）", name, versionHash, to)
	}
	// validated / approved 不是普通迁移：角色分离、有限期例外与证据包必须在
	// 同一处判定。库侧这里只放行机械迁移，绝不做「审批捷径」——否则一条
	// 不带证据的 approved 会撞 DB CHECK，报出来的是约束名而不是原因。
	if to == domain.RegistrationValidated || to == domain.RegistrationApproved {
		return fmt.Errorf("factor %q: version %s → %q 必须走治理签核（角色/例外/证据），TransitionFactorRegistration 只做机械迁移", name, versionHash, to)
	}
	if strings.TrimSpace(actor) == "" {
		return fmt.Errorf("factor %q: transition actor missing (audit trail requires 'who')", name)
	}
	if !domain.CanTransition(from, to) {
		return fmt.Errorf("factor %q: version %s: %s → %s 不是允许的生命周期迁移", name, versionHash, from, to)
	}
	const query = `
		UPDATE factor_registrations
		SET status = $4
		WHERE factor_name = $1 AND version_hash = $2 AND status = $3
	`
	tag, err := s.pool.Exec(ctx, query, string(name), versionHash, string(from), string(to))
	if err != nil {
		return fmt.Errorf("transition factor registration %s@%s: %w", name, versionHash, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("factor %q: version %s is not in state %s; refusing %s → %s (stale ledger projection)",
			name, versionHash, from, from, to)
	}
	return s.appendRegistrationAudit(ctx, domain.RegistrationAuditEntry{
		Name:        name,
		VersionHash: versionHash,
		Action:      domain.ActionTransition,
		Actor:       actor,
		Reason:      reason,
		Detail:      fmt.Sprintf("%s → %s", from, to),
		At:          at,
	})
}
