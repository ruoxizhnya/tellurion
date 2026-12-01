package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

// 因子登记账本（D4 因子注册表治理细则——治理库的 DB 侧形态）。
//
// 与 pkg/data.RegistrationBook（进程内账本）的关系：账本是「管」的读路径、
// 本表是它的持久投影——一条登记 = 一行（factor_name, version_hash 主键），
// 定义快照存 JSONB（让回滚后的老版本**自包含**、可复现，不依赖别处还留着
// 旧定义对象）。
//
// 四样齐全（公式 / 哈希 / 登记人 / 生效日）由**两道关卡**共同守住
// （fail-closed）：
//
//	① Go 写入路径：reg.Validate() 拒收缺样登记；
//	② DB 约束（见 Migration 053）：registrar 非空 + 内核体存在 + 状态枚举，
//	   连「绕过写入路径直接 INSERT」也被库拒绝。
//
// 哈希纪律同 D3 的 factor_definitions：写入时以 Definition.VersionHash()
// 派生值为准；加载时重新 derive 与库里存的版本比对，不符即拒载。

// SaveFactorRegistration 幂等写入一条登记（按 factor_name + version_hash）。
//
// 「原样重放同一版」= 幂等 no-op（与 D3 的 SaveFactorDefinitions 同款）：
// 同一 (名, 哈希) 重复登记不新增行、不重复留痕。改内容必然改哈希 → 新行。
func (s *PostgresStore) SaveFactorRegistration(ctx context.Context, reg domain.FactorRegistration) error {
	if err := reg.Validate(); err != nil {
		return err
	}
	defJSON, err := json.Marshal(reg.Definition)
	if err != nil {
		return fmt.Errorf("marshal factor definition %q: %w", reg.Definition.Name, err)
	}
	// 证据包只存引用与哈希（正文在 orchestration），无证据时为 NULL。
	var evidenceArg any
	if reg.Evidence != nil {
		evidenceJSON, err := json.Marshal(reg.Evidence)
		if err != nil {
			return fmt.Errorf("marshal promotion evidence %q: %w", reg.Definition.Name, err)
		}
		evidenceArg = string(evidenceJSON)
	}
	const query = `
		INSERT INTO factor_registrations (
			factor_name, version_hash, definition, registrar, status, registered_at,
			proposed_by, validated_by, approved_by, exception_expires_at, exception_reason,
			promotion_evidence,
			run_spec_hash, dataset_snapshot_hash, data_version, seed,
			comparison_segment, comparison_start_date, comparison_end_date,
			comparison_commission_rate, comparison_slippage_rate
		)
		VALUES ($1, $2, $3::jsonb, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb,
			$13, $14, $15, $16, $17, $18, $19, $20, $21)
		ON CONFLICT (factor_name, version_hash) DO NOTHING
	`
	// run 身份整块为空表示「这一版没绑定 run」——与 Migration 081 的
	// 「全有全无」约束同义：不存在「登记了但字段空」。
	identity := reg.RunIdentity
	if identity == nil {
		identity = &domain.FactorRunIdentity{}
	}
	tag, err := s.pool.Exec(ctx, query,
		string(reg.Definition.Name), reg.VersionHash, string(defJSON),
		reg.Registrar, string(reg.Status), reg.RegisteredAt,
		reg.ProposedBy, reg.ValidatedBy, reg.ApprovedBy,
		reg.ExceptionExpiresAt, reg.ExceptionReason,
		evidenceArg,
		identity.RunSpecHash, identity.DatasetSnapshotHash, identity.DataVersion, identity.Seed,
		string(identity.Comparison.Segment), identity.Comparison.StartDate, identity.Comparison.EndDate,
		identity.Comparison.CommissionRate, identity.Comparison.SlippageRate,
	)
	if err != nil {
		return fmt.Errorf("save factor registration %s@%s: %w", reg.Definition.Name, reg.VersionHash, err)
	}
	if tag.RowsAffected() == 0 {
		return nil // 幂等：同一版本已在册
	}
	return s.appendRegistrationAudit(ctx, domain.RegistrationAuditEntry{
		Name:        reg.Definition.Name,
		VersionHash: reg.VersionHash,
		Action:      domain.ActionRegister,
		Actor:       reg.Registrar,
		Reason:      "",
		Detail:      fmt.Sprintf("kernel=%s caliber=%s effective_from=%s", reg.Definition.Kernel, reg.Definition.Caliber, reg.Definition.EffectiveFrom),
		At:          reg.RegisteredAt,
	})
}

// RollbackFactorRegistration 回滚某一版登记：新引用不再命中，历史引用照旧。
//
// 只有**可解析**（approved / production）的版本可回滚；找不到、状态不可
// 回滚、已回滚 → 报错（fail-closed）。actor 为空 → 报错（审计「谁」不可缺）。
// 成功后追加审计留痕。
func (s *PostgresStore) RollbackFactorRegistration(ctx context.Context, name cdom.FactorType, versionHash, actor, reason string, at time.Time) error {
	if strings.TrimSpace(actor) == "" {
		return fmt.Errorf("factor %q: rollback actor missing (audit trail requires 'who')", name)
	}
	const query = `
		UPDATE factor_registrations
		SET status = 'rolled_back', rolled_back_at = $3, rolled_back_by = $4, rollback_reason = $5
		WHERE factor_name = $1 AND version_hash = $2 AND status IN ('approved', 'production')
	`
	tag, err := s.pool.Exec(ctx, query, string(name), versionHash, at, actor, reason)
	if err != nil {
		return fmt.Errorf("rollback factor registration %s@%s: %w", name, versionHash, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("factor %q: version %s is not approved/production; nothing to roll back", name, versionHash)
	}
	return s.appendRegistrationAudit(ctx, domain.RegistrationAuditEntry{
		Name:        name,
		VersionHash: versionHash,
		Action:      domain.ActionRollback,
		Actor:       actor,
		Reason:      reason,
		Detail:      "new references will no longer resolve this version; pinned (historical) references still hit",
		At:          at,
	})
}

// auditExecer 是「能写审计」的最小执行面（*pgxpool.Pool 与 pgx.Tx 都满足）。
//
// 为什么要这层抽象：签核写路径必须在**同一事务**里改状态与写审计——状态改了
// 而审计没写（或反之）会让「凭什么批的」无法回答。拒绝时的留痕同样要能提交，
// 见 factor_lifecycle.go 的 signOffFactorRegistration。
type auditExecer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func (s *PostgresStore) appendRegistrationAudit(ctx context.Context, e domain.RegistrationAuditEntry) error {
	return appendRegistrationAuditWith(ctx, s.pool, e)
}

func appendRegistrationAuditWith(ctx context.Context, ex auditExecer, e domain.RegistrationAuditEntry) error {
	const query = `
		INSERT INTO factor_registration_audit (factor_name, version_hash, action, actor, reason, detail, audited_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`
	if _, err := ex.Exec(ctx, query,
		string(e.Name), e.VersionHash, string(e.Action), e.Actor, e.Reason, e.Detail, e.At,
	); err != nil {
		return fmt.Errorf("append registration audit %s@%s: %w", e.Name, e.VersionHash, err)
	}
	return nil
}

// factorRegistrationColumns 是登记行的统一读列：全量加载与「锁单行签核」共用
// 同一份列清单，少一列就会让两条读路径看到不同的记录形状。
const factorRegistrationColumns = `factor_name, version_hash, definition, registrar, status,
		       registered_at, rolled_back_at, rolled_back_by, rollback_reason,
		       proposed_by, validated_by, approved_by, exception_expires_at, exception_reason,
		       promotion_evidence,
		       run_spec_hash, dataset_snapshot_hash, data_version, seed,
		       comparison_segment, comparison_start_date, comparison_end_date,
		       comparison_commission_rate, comparison_slippage_rate`

// rowScanner 是「能扫一行」的最小面（pgx.Rows 与 pgx.Row 都满足）。
type rowScanner interface {
	Scan(dest ...any) error
}

// scanFactorRegistration 把一行登记读成领域记录。
//
// 逐条重新 derive 哈希并与库里存的版本比对：不符 = 库被绕过写入路径改过
// → error（fail-closed），而不是「将就着用」。
func scanFactorRegistration(row rowScanner) (domain.FactorRegistration, error) {
	var reg domain.FactorRegistration
	var storedHash string
	var defJSON []byte
	var evidenceJSON []byte
	var runSpecHash, datasetSnapshotHash, dataVersion string
	var seed *int64
	var comparisonSegment, comparisonStart, comparisonEnd string
	var commissionRate, slippageRate float64
	if err := row.Scan(
		&reg.Definition.Name, &storedHash, &defJSON, &reg.Registrar, &reg.Status,
		&reg.RegisteredAt, &reg.RolledBackAt, &reg.RolledBackBy, &reg.RollbackReason,
		&reg.ProposedBy, &reg.ValidatedBy, &reg.ApprovedBy,
		&reg.ExceptionExpiresAt, &reg.ExceptionReason,
		&evidenceJSON,
		&runSpecHash, &datasetSnapshotHash, &dataVersion, &seed,
		&comparisonSegment, &comparisonStart, &comparisonEnd,
		&commissionRate, &slippageRate,
	); err != nil {
		return domain.FactorRegistration{}, err
	}
	// 整块为空 = 这一版没绑定 run（历史行与只做公式闸门的草稿都走这条），
	// 不补半截身份；只要有一列有值就整块还原，由 reg.Validate() 判齐不齐。
	if runSpecHash != "" || datasetSnapshotHash != "" || dataVersion != "" ||
		seed != nil || comparisonSegment != "" || comparisonStart != "" || comparisonEnd != "" {
		reg.RunIdentity = &domain.FactorRunIdentity{
			RunSpecHash:         strings.TrimSpace(runSpecHash),
			DatasetSnapshotHash: strings.TrimSpace(datasetSnapshotHash),
			DataVersion:         dataVersion,
			Seed:                seed,
			Comparison: domain.RegistrationComparison{
				Segment:        domain.RegistrationSegment(strings.TrimSpace(comparisonSegment)),
				StartDate:      strings.TrimSpace(comparisonStart),
				EndDate:        strings.TrimSpace(comparisonEnd),
				CommissionRate: commissionRate,
				SlippageRate:   slippageRate,
			},
		}
	}
	if err := json.Unmarshal(defJSON, &reg.Definition); err != nil {
		return domain.FactorRegistration{}, fmt.Errorf("unmarshal factor definition %q: %w", reg.Definition.Name, err)
	}
	if len(evidenceJSON) > 0 {
		reg.Evidence = &domain.FactorPromotionEvidence{}
		if err := json.Unmarshal(evidenceJSON, reg.Evidence); err != nil {
			return domain.FactorRegistration{}, fmt.Errorf("unmarshal promotion evidence %q: %w", reg.Definition.Name, err)
		}
	}
	derived := reg.Definition.VersionHash()
	if derived != storedHash {
		return domain.FactorRegistration{}, fmt.Errorf("factor registration %q: stored version hash %s does not match derived %s — the library row was modified outside the write path",
			reg.Definition.Name, storedHash, derived)
	}
	reg.VersionHash = derived
	return reg, nil
}

// LoadFactorRegistrations 读全部登记（按因子名、登记时刻升序）。
//
// 逐条重新 derive 哈希并与库里存的版本比对：不符 = 库被绕过写入路径改过
// → 返回 error（fail-closed），而不是「将就着用」。
func (s *PostgresStore) LoadFactorRegistrations(ctx context.Context) ([]domain.FactorRegistration, error) {
	query := `SELECT ` + factorRegistrationColumns + `
		FROM factor_registrations
		ORDER BY factor_name, registered_at
	`
	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("load factor registrations: %w", err)
	}
	defer rows.Close()

	var out []domain.FactorRegistration
	for rows.Next() {
		reg, err := scanFactorRegistration(rows)
		if err != nil {
			return nil, fmt.Errorf("scan factor registration: %w", err)
		}
		out = append(out, reg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate factor registrations: %w", err)
	}
	return out, nil
}

// LoadFactorRegistrationAudit 读全部审计留痕（按写入序）。
func (s *PostgresStore) LoadFactorRegistrationAudit(ctx context.Context) ([]domain.RegistrationAuditEntry, error) {
	const query = `
		SELECT factor_name, version_hash, action, actor, reason, detail, audited_at
		FROM factor_registration_audit
		ORDER BY id
	`
	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("load factor registration audit: %w", err)
	}
	defer rows.Close()

	var out []domain.RegistrationAuditEntry
	for rows.Next() {
		var e domain.RegistrationAuditEntry
		if err := rows.Scan(&e.Name, &e.VersionHash, &e.Action, &e.Actor, &e.Reason, &e.Detail, &e.At); err != nil {
			return nil, fmt.Errorf("scan factor registration audit: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate factor registration audit: %w", err)
	}
	return out, nil
}
