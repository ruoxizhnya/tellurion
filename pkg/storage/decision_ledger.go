package storage

// V-01.P2（E-V01-2）：决策账本落库。
//
// 表 `quant.decision_ledger` 是 `decision.Ledger` 端口的唯一生产实现：
// 只追加（`ON CONFLICT DO NOTHING` + 受影响行数判定），审计字段齐全：
//
//	谁（actor）· 何时（created_at / as_of / recorded_at）·
//	基于什么输入（三份 hash）· 结论（hypothesis / state / 参数包）·
//	证据（evidence_refs）
//
// DDL 的唯一真相仍是 `pkg/storage/postgres.go` 的迁移序列（SPEC-R-01）：
// 本文件的 `DecisionLedgerSchemaDDL` 由 `allMigrationStatements()` 追加在
// **最末尾**（Migration 068），不另开建表路径。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"tellurion/pkg/decision"
)

// DecisionLedgerSchemaDDL 建表 DDL —— 由 allMigrationStatements() 的
// Migration 068 执行。
//
// ⚠️ 必须追加在 `allMigrationStatements()` 的**最末尾**：迁移版本 = 完整语句
// 序列的下标 + 1，向中间插入会让存量库的账本指纹全部错位
// （CORE-MIGRATION-REPLAY-GUARD）。
var DecisionLedgerSchemaDDL = []string{
	`CREATE SCHEMA IF NOT EXISTS quant`,
	`CREATE TABLE IF NOT EXISTS quant.decision_ledger (
		decision_id              VARCHAR(64)  PRIMARY KEY,
		created_at               TIMESTAMPTZ  NOT NULL,
		as_of                    TIMESTAMPTZ  NOT NULL,
		actor                    VARCHAR(128) NOT NULL,
		dataset_snapshot_hash    VARCHAR(64)  NOT NULL,
		factor_set_hash          VARCHAR(64)  NOT NULL DEFAULT '',
		info_set_hash            VARCHAR(64)  NOT NULL,
		hypothesis               TEXT         NOT NULL,
		rationale                TEXT         NOT NULL DEFAULT '',
		param_package_id         VARCHAR(128) NOT NULL,
		param_package_version    VARCHAR(128) NOT NULL,
		effective_params         JSONB        NOT NULL DEFAULT '{}'::jsonb,
		evidence_refs            JSONB        NOT NULL DEFAULT '[]'::jsonb,
		state                    VARCHAR(16)  NOT NULL,
		recorded_at              TIMESTAMPTZ  NOT NULL DEFAULT now()
	)`,
	// 复盘与质量归因按 as_of 切片（V-01.P4/P5）：没有索引就是全表扫。
	`CREATE INDEX IF NOT EXISTS idx_decision_ledger_as_of ON quant.decision_ledger (as_of)`,
	`CREATE INDEX IF NOT EXISTS idx_decision_ledger_state ON quant.decision_ledger (state, as_of)`,
}

// PostgresDecisionLedger 是 decision.Ledger 的 PG 实现。
type PostgresDecisionLedger struct {
	store *PostgresStore
}

var _ decision.Ledger = (*PostgresDecisionLedger)(nil)

// NewPostgresDecisionLedger 在既有连接池上构造账本适配器。
func NewPostgresDecisionLedger(store *PostgresStore) *PostgresDecisionLedger {
	return &PostgresDecisionLedger{store: store}
}

// Append 追加一条决策记录。
//
// 顺序是刻意的：**先校验记录、再碰数据库**。这样非法记录永远不会产生一次
// 无效写入，也让无 DSN 的单测能覆盖到校验分支。
func (l *PostgresDecisionLedger) Append(ctx context.Context, rec decision.DecisionRecord) error {
	if err := rec.Validate(); err != nil {
		return err
	}
	if l == nil || l.store == nil || l.store.pool == nil {
		return fmt.Errorf("storage: decision ledger 未连接数据库")
	}

	params, err := json.Marshal(nonNilMap(rec.EffectiveParams))
	if err != nil {
		return fmt.Errorf("storage: decision %s 的 effective_params 无法序列化: %w", rec.ID, err)
	}
	refs, err := json.Marshal(rec.EvidenceRefs)
	if err != nil {
		return fmt.Errorf("storage: decision %s 的 evidence_refs 无法序列化: %w", rec.ID, err)
	}

	const q = `
		INSERT INTO quant.decision_ledger (
			decision_id, created_at, as_of, actor,
			dataset_snapshot_hash, factor_set_hash, info_set_hash,
			hypothesis, rationale, param_package_id, param_package_version,
			effective_params, evidence_refs, state
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13::jsonb,$14)
		ON CONFLICT (decision_id) DO NOTHING
	`
	tag, err := l.store.pool.Exec(ctx, q,
		rec.ID, rec.CreatedAt, rec.AsOf, rec.Actor,
		rec.Input.DatasetSnapshotHash, rec.Input.FactorSetHash, rec.Input.InfoSetHash,
		rec.Hypothesis, rec.Rationale, rec.ParamPackage.ID, rec.ParamPackage.VersionHash,
		string(params), string(refs), string(rec.State),
	)
	if err != nil {
		return fmt.Errorf("storage: 追加决策 %s 失败: %w", rec.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %q（账本只追加，不覆盖既有历史）", decision.ErrLedgerDuplicate, rec.ID)
	}
	return nil
}

// Get 读回一条决策记录；不存在返回 (零值, false, nil)。
func (l *PostgresDecisionLedger) Get(ctx context.Context, decisionID string) (decision.DecisionRecord, bool, error) {
	if l == nil || l.store == nil || l.store.pool == nil {
		return decision.DecisionRecord{}, false, fmt.Errorf("storage: decision ledger 未连接数据库")
	}

	const q = `
		SELECT decision_id, created_at, as_of, actor,
		       dataset_snapshot_hash, factor_set_hash, info_set_hash,
		       hypothesis, rationale, param_package_id, param_package_version,
		       effective_params, evidence_refs, state
		FROM quant.decision_ledger WHERE decision_id = $1
	`
	var (
		rec    decision.DecisionRecord
		params []byte
		refs   []byte
		state  string
	)
	err := l.store.pool.QueryRow(ctx, q, decisionID).Scan(
		&rec.ID, &rec.CreatedAt, &rec.AsOf, &rec.Actor,
		&rec.Input.DatasetSnapshotHash, &rec.Input.FactorSetHash, &rec.Input.InfoSetHash,
		&rec.Hypothesis, &rec.Rationale, &rec.ParamPackage.ID, &rec.ParamPackage.VersionHash,
		&params, &refs, &state,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return decision.DecisionRecord{}, false, nil
		}
		return decision.DecisionRecord{}, false, fmt.Errorf("storage: 读取决策 %s 失败: %w", decisionID, err)
	}

	if err := json.Unmarshal(params, &rec.EffectiveParams); err != nil {
		return decision.DecisionRecord{}, false, fmt.Errorf("storage: 决策 %s 的 effective_params 解析失败: %w", decisionID, err)
	}
	if err := json.Unmarshal(refs, &rec.EvidenceRefs); err != nil {
		return decision.DecisionRecord{}, false, fmt.Errorf("storage: 决策 %s 的 evidence_refs 解析失败: %w", decisionID, err)
	}
	rec.State = decision.DecisionState(state)
	return rec, true, nil
}

// nonNilMap 让 JSONB 列拿到 `{}` 而不是 `null`。
func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
