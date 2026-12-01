package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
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

// FactorAuditActionWidthDDL 是 Migration 073：审计动作列宽修正。
//
// Migration 069 把动作枚举扩到 register / rollback / transition /
// transition_rejected，但动作列从 Migration 053 起就是 `VARCHAR(16)`——
// `transition_rejected` 有 19 个字符，CHECK 允许、物理上存不下，任何一次
// 「被拒留痕」都会撞 22001。枚举与列宽必须同时成立，否则「拒绝也要留痕」
// 只在纸面上成立（本缺陷由 I-V13.P6 补上写入口后在真库上实测暴露）。
//
// 只放宽类型、不改语义：动作仍是那四个枚举值，CHECK 不动。
var FactorAuditActionWidthDDL = []string{
	`ALTER TABLE factor_registration_audit ALTER COLUMN action TYPE TEXT`,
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

// MarkFactorRegistrationValidated 是 screened → validated 的库侧写入口
// （精验签核，I-V13.P6）。
//
// 判定不在本文件：`domain.SignOff` 是唯一实现，进程内账本与库路径共用。
// 本函数只负责「锁行 → 判定 → 乐观 UPDATE → 同事务写审计」。
func (s *PostgresStore) MarkFactorRegistrationValidated(ctx context.Context, name cdom.FactorType, versionHash, validator, reason string, exception *domain.RoleException, at time.Time) error {
	return s.signOffFactorRegistration(ctx, name, versionHash, domain.RegistrationValidated, validator, reason, nil, exception, at)
}

// ApproveFactorRegistration 是 validated → approved 的库侧写入口（审批转正，
// I-V13.P6；证据包 I-V13.P2 / ADR-045 D5）。
func (s *PostgresStore) ApproveFactorRegistration(ctx context.Context, name cdom.FactorType, versionHash, approver, reason string, evidence *domain.FactorPromotionEvidence, exception *domain.RoleException, at time.Time) error {
	return s.signOffFactorRegistration(ctx, name, versionHash, domain.RegistrationApproved, approver, reason, evidence, exception, at)
}

// signOffFactorRegistration 是两条治理签核写入口的共用实现。
//
// 事务边界即纪律：
//   - 读行用 `FOR UPDATE` 锁住这一版，判定基于库里的**当前**状态（不是调用方
//     手里的旧投影）；
//   - UPDATE 再带一次 `AND status = from` 做乐观并发——并发签核时后到者会看到
//     状态已前进而拒绝，绝不把一条过期迁移写进账本；
//   - 状态与审计在同一事务里落，二者要么都在、要么都不在。
//
// 被拒绝时**只提交审计那条写**（状态一行不动）：`transition_rejected` 记录
// 「谁试过越过哪一条治理线」，如果跟着拒绝一起回滚，等于系统对越权尝试失忆。
func (s *PostgresStore) signOffFactorRegistration(ctx context.Context, name cdom.FactorType, versionHash string, to domain.RegistrationStatus, actor, reason string, evidence *domain.FactorPromotionEvidence, exception *domain.RoleException, at time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin sign-off %s@%s: %w", name, versionHash, err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // 提交后再回滚是 no-op

	reg, err := loadFactorRegistrationForUpdate(ctx, tx, name, versionHash)
	if err != nil {
		return err
	}

	outcome, signErr := domain.SignOff(reg, to, actor, evidence, exception, at)
	if signErr != nil {
		rejection := domain.RegistrationAuditEntry{
			Name:        name,
			VersionHash: versionHash,
			Action:      domain.ActionTransitionRejected,
			Actor:       actor,
			Reason:      signErr.Error(),
			Detail:      fmt.Sprintf("attempted → %s", to),
			At:          time.Now().UTC(),
		}
		if auditErr := appendRegistrationAuditWith(ctx, tx, rejection); auditErr != nil {
			return fmt.Errorf("factor %q version %s: sign-off rejected (%v) and rejection audit failed: %w", name, versionHash, signErr, auditErr)
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return fmt.Errorf("commit rejection audit %s@%s: %w", name, versionHash, commitErr)
		}
		return signErr
	}

	var evidenceArg any
	if outcome.Registration.Evidence != nil {
		raw, err := json.Marshal(outcome.Registration.Evidence)
		if err != nil {
			return fmt.Errorf("marshal promotion evidence %q: %w", name, err)
		}
		evidenceArg = string(raw)
	}
	const query = `
		UPDATE factor_registrations
		SET status = $4,
		    validated_by = $5,
		    approved_by = $6,
		    exception_expires_at = $7,
		    exception_reason = $8,
		    promotion_evidence = $9::jsonb
		WHERE factor_name = $1 AND version_hash = $2 AND status = $3
	`
	tag, err := tx.Exec(ctx, query,
		string(name), versionHash, string(outcome.From), string(outcome.Registration.Status),
		outcome.Registration.ValidatedBy, outcome.Registration.ApprovedBy,
		outcome.Registration.ExceptionExpiresAt, outcome.Registration.ExceptionReason,
		evidenceArg,
	)
	if err != nil {
		return fmt.Errorf("sign off factor registration %s@%s: %w", name, versionHash, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("factor %q: version %s is not in state %s; refusing %s → %s (stale ledger projection)",
			name, versionHash, outcome.From, outcome.From, outcome.Registration.Status)
	}
	if err := appendRegistrationAuditWith(ctx, tx, domain.RegistrationAuditEntry{
		Name:        name,
		VersionHash: versionHash,
		Action:      domain.ActionTransition,
		Actor:       actor,
		Reason:      reason,
		Detail:      signOffDetail(outcome),
		At:          at,
	}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit sign-off %s@%s: %w", name, versionHash, err)
	}
	return nil
}

// loadFactorRegistrationForUpdate 锁读一条登记（不存在 → 明确报错，不做 upsert）。
func loadFactorRegistrationForUpdate(ctx context.Context, tx pgx.Tx, name cdom.FactorType, versionHash string) (domain.FactorRegistration, error) {
	query := `SELECT ` + factorRegistrationColumns + `
		FROM factor_registrations
		WHERE factor_name = $1 AND version_hash = $2
		FOR UPDATE
	`
	reg, err := scanFactorRegistration(tx.QueryRow(ctx, query, string(name), versionHash))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.FactorRegistration{}, fmt.Errorf("factor %q: version %s not registered; nothing to sign off", name, versionHash)
		}
		return domain.FactorRegistration{}, fmt.Errorf("load factor registration %s@%s for sign-off: %w", name, versionHash, err)
	}
	return reg, nil
}

// signOffDetail 是审计里的「改了什么」：状态边 / 证据包指纹 / 角色例外。
// 与进程内账本（pkg/mining.signOff）同一拼法，事后两条审计流可对读。
func signOffDetail(o domain.SignOffOutcome) string {
	detail := fmt.Sprintf("%s → %s", o.From, o.Registration.Status)
	if o.Registration.Status == domain.RegistrationApproved && o.Registration.Evidence != nil {
		detail += fmt.Sprintf("；证据包 %s", o.Registration.Evidence.Hash())
	}
	if o.ExceptionApplied && o.Registration.ExceptionExpiresAt != nil {
		detail += fmt.Sprintf("；角色例外：%s（到期 %s）",
			o.Registration.ExceptionReason, o.Registration.ExceptionExpiresAt.Format(time.RFC3339))
	}
	return detail
}

