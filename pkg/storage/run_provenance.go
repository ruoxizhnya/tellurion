package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"tellurion/pkg/persistence"
)

// V3A-03 / R2-1：storage 侧沿用「类型别名 + 常量别名」的既有形态，
// 让调用方不必同时 import persistence。
const (
	DefinitionBound   = persistence.DefinitionBound
	DefinitionUnbound = persistence.DefinitionUnbound
)

// QT-63 · quant.run_provenance 的读写。
//
// 这张表只存**输入身份**（三份 hash + 生效参数 + 生效口径），**不存 run 状态**：
// 生命周期状态归编排的 run.backtest_jobs，结论归 run.backtest_results
// （SVC-ORCH-G3 收尾腿后 core 的本地队列表已退役）；两边写状态迟早
// 各说各话。查状态用 join / 视图（QT-44）。
//
// 落点裁决与迁移债（O1 时由 run.run_artifacts 双写/对拍/切读/停写后取代）见
// docs/TASKS.md QT-63 ③-①。

// ErrRunProvenanceConflict 表示同一个 run_id 被写入了不同的身份。
//
// 这不是「重复插入」而是「这个 id 已经属于另一份输入」—— 静默覆盖会让一份结果
// 的 provenance 指向别人的输入，比没有 provenance 更危险。故 fail-loud，
// 不做 ON CONFLICT DO NOTHING。
var ErrRunProvenanceConflict = errors.New("storage: run_provenance identity conflict")

// RunProvenanceRecord 是 quant.run_provenance 的一行。
//
// 定义在 `pkg/persistence`（叶子包）：`pkg/backtest` 的写入端口与这里共用同一
// 个类型，但回测包不再 import 本包（SVC-CORE-RUN-RETIRE ③）。别名让外部
// 调用方继续写 `storage.RunProvenanceRecord`，类型身份不变。
type RunProvenanceRecord = persistence.RunProvenanceRecord

// RunProvenanceSchemaDDL 建表 DDL —— migrate() 的 Migration 056 执行的就是这组语句。
//
// 列长度用 VARCHAR 而不是 CHAR：CHAR(64) 会补空格，空 artifact_hash 读回来是
// 64 个空格，比较时又是另一个值 —— 空白填充在「身份」这种列上没有好处。
var RunProvenanceSchemaDDL = []string{
	`CREATE SCHEMA IF NOT EXISTS quant`,
	`CREATE TABLE IF NOT EXISTS quant.run_provenance (
		run_id                VARCHAR(64)  PRIMARY KEY,
		run_spec_hash         VARCHAR(64)  NOT NULL,
		dataset_snapshot_hash VARCHAR(64)  NOT NULL,
		artifact_hash         VARCHAR(64)  NOT NULL DEFAULT '',
		version_hash          VARCHAR(128) NOT NULL DEFAULT '',
		strategy_ref_input    VARCHAR(256) NOT NULL DEFAULT '',
		params_json           JSONB        NOT NULL DEFAULT '{}'::jsonb,
		params_hash           VARCHAR(64)  NOT NULL,
		seed                  BIGINT       NOT NULL DEFAULT 0,
		kernel                VARCHAR(32)  NOT NULL,
		engine_version        VARCHAR(128) NOT NULL,
		fill_timing           VARCHAR(32)  NOT NULL,
		risk_rules_hash       VARCHAR(64),
		created_at            TIMESTAMPTZ  NOT NULL DEFAULT now()
	)`,
	// 「同参复现」是拿 hash 查的（QT-63 ③-⑥）：没有索引，这条查询就是全表扫。
	`CREATE INDEX IF NOT EXISTS idx_run_provenance_run_spec_hash ON quant.run_provenance (run_spec_hash)`,
}

// RunProvenanceDefinitionBindingDDL 是 Migration 083（V3A-03 / R2-1）的增量 DDL。
//
// **必须单独成一条迁移、追加在 migrationStatements() 末尾**，不能并进上面的
// `RunProvenanceSchemaDDL`：
//
//   - 迁移身份是「数组下标 + 1」+ 语句文本 SHA-256（postgres.go:775-795）；
//   - 改一条已应用语句的文本 ⇒ 指纹不符，`planMigrations` 拒绝启动；
//   - 在中间插入语句 ⇒ 后续所有版本号整体错位，同样拒绝启动。
//
// 所以即使「还在开发阶段」，历史迁移也只能追加、不能改写。老库靠
// `ADD COLUMN IF NOT EXISTS` 补齐，这正是 Migration 061 的同款写法。
var RunProvenanceDefinitionBindingDDL = []string{
	`ALTER TABLE quant.run_provenance ADD COLUMN IF NOT EXISTS definition_hash VARCHAR(64) NOT NULL DEFAULT ''`,
	`ALTER TABLE quant.run_provenance ADD COLUMN IF NOT EXISTS definition_binding VARCHAR(16) NOT NULL DEFAULT 'unbound'`,
}

// RunProvenanceProtocolRefsDDL 是 Migration 084（V3A-05 / R2-3）的增量 DDL。
//
// 补上「研究协议先于结果」在执行侧落点：protocol_hash 记「这条 run 属于哪一份
// 研究协议」，universe_ref / label_ref 记「用了协议里的哪个宇宙 / 标签」。
//
// 与 Migration 083 同一条纪律：单独成组、追加在末尾，不并进建表文本、不改历史
// 语句（迁移身份含语句指纹，改写会让老库拒绝启动）。老库靠
// `ADD COLUMN IF NOT EXISTS` 补齐。
var RunProvenanceProtocolRefsDDL = []string{
	`ALTER TABLE quant.run_provenance ADD COLUMN IF NOT EXISTS protocol_hash VARCHAR(64) NOT NULL DEFAULT ''`,
	`ALTER TABLE quant.run_provenance ADD COLUMN IF NOT EXISTS protocol_binding VARCHAR(16) NOT NULL DEFAULT 'unbound'`,
	`ALTER TABLE quant.run_provenance ADD COLUMN IF NOT EXISTS universe_ref VARCHAR(256) NOT NULL DEFAULT ''`,
	`ALTER TABLE quant.run_provenance ADD COLUMN IF NOT EXISTS label_ref VARCHAR(256) NOT NULL DEFAULT ''`,
}

// SaveRunProvenance 写入一行 provenance。
//
// 幂等边界：同一个 run_id **且四份 hash 全同**重复写入是允许的（进程重试、
// 断点续写都会走到）；任何一份 hash 不同 → ErrRunProvenanceConflict。
// 实现是一条语句内完成判断，避免「先查后写」的竞态窗口：
//
//	ON CONFLICT DO UPDATE ... WHERE 四 hash 全等
//
// WHERE 不成立时 Postgres 不报错、只返回 0 行受影响 —— 那正是身份漂移，必须
// 由调用方转成错误，不能当成功吞掉。
func (s *PostgresStore) SaveRunProvenance(ctx context.Context, rec *RunProvenanceRecord) error {
	if rec == nil {
		return fmt.Errorf("SaveRunProvenance: nil record")
	}
	paramsJSON := rec.ParamsJSON
	if len(paramsJSON) == 0 {
		paramsJSON = []byte("{}")
	}
	if !json.Valid(paramsJSON) {
		return fmt.Errorf("SaveRunProvenance: params_json is not valid JSON")
	}
	binding, err := normalizeDefinitionBinding(rec)
	if err != nil {
		return err
	}
	protocolBinding, err := normalizeProtocolBinding(rec)
	if err != nil {
		return err
	}

	const q = `
		INSERT INTO quant.run_provenance (
			run_id, run_spec_hash, dataset_snapshot_hash, artifact_hash, version_hash,
			strategy_ref_input, params_json, params_hash, seed, kernel, engine_version,
			fill_timing, risk_rules_hash, definition_hash, definition_binding,
			protocol_hash, protocol_binding, universe_ref, label_ref
		) VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,$11,$12,NULLIF($13,''),$14,$15,$16,$17,$18,$19)
		ON CONFLICT (run_id) DO UPDATE SET run_id = EXCLUDED.run_id
		WHERE quant.run_provenance.run_spec_hash         = EXCLUDED.run_spec_hash
		  AND quant.run_provenance.dataset_snapshot_hash = EXCLUDED.dataset_snapshot_hash
		  AND quant.run_provenance.artifact_hash         = EXCLUDED.artifact_hash
		  AND quant.run_provenance.version_hash          = EXCLUDED.version_hash
		  AND quant.run_provenance.definition_hash       = EXCLUDED.definition_hash
		  AND quant.run_provenance.protocol_hash         = EXCLUDED.protocol_hash
	`
	tag, err := s.pool.Exec(ctx, q,
		rec.RunID, rec.RunSpecHash, rec.DatasetSnapshotHash, rec.ArtifactHash, rec.VersionHash,
		rec.StrategyRefInput, string(paramsJSON), rec.ParamsHash, rec.Seed, rec.Kernel, rec.EngineVersion,
		rec.FillTiming, rec.RiskRulesHash, rec.DefinitionHash, binding,
		rec.ProtocolHash, protocolBinding, rec.UniverseRef, rec.LabelRef,
	)
	if err != nil {
		return fmt.Errorf("save run provenance for %s: %w", rec.RunID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: run_id %q already recorded with a different input identity "+
			"(run_spec_hash=%s)", ErrRunProvenanceConflict, rec.RunID, rec.RunSpecHash)
	}
	return nil
}

// normalizeDefinitionBinding 把 definition 的「hash + 状态」规范成一致的两值事实。
func normalizeDefinitionBinding(rec *RunProvenanceRecord) (string, error) {
	return normalizeHashBinding(rec.DefinitionHash, rec.DefinitionBinding, "definition_hash", "definition_binding")
}

// normalizeProtocolBinding 对 protocol_hash 施加与 definition_hash 相同的两值事实口径（V3A-05 / R2-3）。
func normalizeProtocolBinding(rec *RunProvenanceRecord) (string, error) {
	return normalizeHashBinding(rec.ProtocolHash, rec.ProtocolBinding, "protocol_hash", "protocol_binding")
}

// normalizeHashBinding 把「hash + 状态」规范成一致的两值事实（definition / protocol 共用）。
//
// 三条拒绝（都是调用方自相矛盾，不允许写入）：
//   - hash 为空却声称 bound —— 空串不是绑定；
//   - hash 非空却声称 unbound —— 有身份却说没有；
//   - hash 非空但不是 64 位小写 hex —— 契约要求的形状（V3A-03 / V3A-05）。
//
// 未显式给状态时按 hash 推导：非空 → bound，空 → unbound。
func normalizeHashBinding(hash, binding, hashField, bindingField string) (string, error) {
	hasHash := hash != ""
	if hasHash && !isLowerHex64(hash) {
		return "", fmt.Errorf(
			"SaveRunProvenance: %s 必须是 64 位小写 hex，实际 %q", hashField, hash)
	}
	switch binding {
	case "":
		if hasHash {
			return DefinitionBound, nil
		}
		return DefinitionUnbound, nil
	case DefinitionBound:
		if !hasHash {
			return "", fmt.Errorf("SaveRunProvenance: %s=bound 但 %s 为空", bindingField, hashField)
		}
		return DefinitionBound, nil
	case DefinitionUnbound:
		if hasHash {
			return "", fmt.Errorf("SaveRunProvenance: %s=unbound 但 %s 非空", bindingField, hashField)
		}
		return DefinitionUnbound, nil
	default:
		return "", fmt.Errorf("SaveRunProvenance: 未知 %s %q", bindingField, binding)
	}
}

// isLowerHex64 判断字符串是否为 64 位小写 hex（sha256 十六进制）。
func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
func (s *PostgresStore) GetRunProvenance(ctx context.Context, runID string) (*RunProvenanceRecord, error) {
	const q = `
		SELECT run_id, run_spec_hash, dataset_snapshot_hash, artifact_hash, version_hash,
		       strategy_ref_input, params_json, params_hash, seed, kernel, engine_version,
		       fill_timing, COALESCE(risk_rules_hash, ''),
		       COALESCE(definition_hash, ''), COALESCE(definition_binding, 'unbound'),
		       COALESCE(protocol_hash, ''), COALESCE(protocol_binding, 'unbound'),
		       COALESCE(universe_ref, ''), COALESCE(label_ref, ''), created_at
		FROM quant.run_provenance WHERE run_id = $1
	`
	var rec RunProvenanceRecord
	err := s.pool.QueryRow(ctx, q, runID).Scan(
		&rec.RunID, &rec.RunSpecHash, &rec.DatasetSnapshotHash, &rec.ArtifactHash, &rec.VersionHash,
		&rec.StrategyRefInput, &rec.ParamsJSON, &rec.ParamsHash, &rec.Seed, &rec.Kernel,
		&rec.EngineVersion, &rec.FillTiming, &rec.RiskRulesHash,
		&rec.DefinitionHash, &rec.DefinitionBinding,
		&rec.ProtocolHash, &rec.ProtocolBinding, &rec.UniverseRef, &rec.LabelRef, &rec.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get run provenance for %s: %w", runID, err)
	}
	return &rec, nil
}

// GetLatestRunProvenance 读回 `created_at` 最新的一行（并列时按 run_id 降序，确定性）；
// 表里没有行时返回 (nil, nil)。
//
// 只读：本方法是再验证观测面（`POST /api/paper/revalidation-sources` 的
// snapshot_changed）的取数口 —— 它回答「本仓最近登记的那次 run 看到的是哪份数据集快照」，
// 不写任何行、不触发迁移。
func (s *PostgresStore) GetLatestRunProvenance(ctx context.Context) (*RunProvenanceRecord, error) {
	const q = `
		SELECT run_id, run_spec_hash, dataset_snapshot_hash, artifact_hash, version_hash,
		       strategy_ref_input, params_json, params_hash, seed, kernel, engine_version,
		       fill_timing, COALESCE(risk_rules_hash, ''),
		       COALESCE(definition_hash, ''), COALESCE(definition_binding, 'unbound'),
		       COALESCE(protocol_hash, ''), COALESCE(protocol_binding, 'unbound'),
		       COALESCE(universe_ref, ''), COALESCE(label_ref, ''), created_at
		FROM quant.run_provenance ORDER BY created_at DESC, run_id DESC LIMIT 1
	`
	var rec RunProvenanceRecord
	err := s.pool.QueryRow(ctx, q).Scan(
		&rec.RunID, &rec.RunSpecHash, &rec.DatasetSnapshotHash, &rec.ArtifactHash, &rec.VersionHash,
		&rec.StrategyRefInput, &rec.ParamsJSON, &rec.ParamsHash, &rec.Seed, &rec.Kernel,
		&rec.EngineVersion, &rec.FillTiming, &rec.RiskRulesHash,
		&rec.DefinitionHash, &rec.DefinitionBinding,
		&rec.ProtocolHash, &rec.ProtocolBinding, &rec.UniverseRef, &rec.LabelRef, &rec.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get latest run provenance: %w", err)
	}
	return &rec, nil
}
