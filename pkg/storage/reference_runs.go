package storage

// V3A-02 / R3-1（K3 切片 D）：quant.reference_runs —— reference 产物的坐标账本。
//
// `k3_before` 阶段事件内核的产物一律是 reference（ADR-044 D6）：它们不进
// `run_provenance`（那是权威 run 的输入身份），也不进 `run.backtest_results`
// （结论面归权威引擎）。但 reference 产物必须**可被引用**——`batch_event_diff`
// 的 `event_run_id` 需要一个真实落库的坐标，否则「对拍过」只是一张内存截图。
//
// 本表只存坐标与摘要，不存权益曲线 / 成交明细（那些按结果面口径另行归置）：
//   - run_id：本次 reference run 的坐标（调用方给的 run_id，缺省时由输入摘要派生，
//     派生逻辑在装配层，见 wiring.referenceRunID）；
//   - engine / authority_phase：产物是谁、在哪个阶段算的（不可由读方猜）；
//   - definition_hash / signals_hash：输入身份（定义 = 策略+窗口+本金+票池；
//     信号流按排序后的内容寻址，与调用顺序无关）；
//   - metrics_json：指标摘要（同一输入重复跑必须得到同一组数，供对拍读）。
//
// 幂等边界与 run_provenance 同口径：同 run_id 且输入身份全同的重复写入允许，
// 任何一项不同即 ErrReferenceRunConflict —— 静默覆盖会让一个坐标指向两份输入。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrReferenceRunConflict 表示同一个 run_id 被写入了不同的输入身份。
var ErrReferenceRunConflict = errors.New("storage: reference_run identity conflict")

// ReferenceRunSchemaDDL 建表 DDL —— migrate() 的 Migration 085 执行的就是这组语句。
var ReferenceRunSchemaDDL = []string{
	`CREATE SCHEMA IF NOT EXISTS quant`,
	`CREATE TABLE IF NOT EXISTS quant.reference_runs (
		run_id          VARCHAR(64) PRIMARY KEY,
		engine          VARCHAR(32) NOT NULL,
		authority_phase VARCHAR(32) NOT NULL,
		definition_hash VARCHAR(64) NOT NULL,
		signals_hash    VARCHAR(64) NOT NULL DEFAULT '',
		metrics_json    JSONB       NOT NULL DEFAULT '{}'::jsonb,
		created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
	// 同一份定义可能被多次双跑；按定义查「最近一次 reference」是 diff 的读法。
	`CREATE INDEX IF NOT EXISTS idx_reference_runs_definition_hash ON quant.reference_runs (definition_hash)`,
}

// ReferenceRunRecord 是 quant.reference_runs 的一行。
type ReferenceRunRecord struct {
	RunID          string
	Engine         string
	AuthorityPhase string
	DefinitionHash string
	SignalsHash    string
	MetricsJSON    []byte
	CreatedAt      time.Time
}

// SaveReferenceRun 写入一行 reference run 账本。
//
// 幂等边界：同 run_id 且 (engine, authority_phase, definition_hash, signals_hash)
// 全同的重复写入是允许的（重试 / 断点续写）；任何一项不同 → ErrReferenceRunConflict。
// 判断与写入在同一条语句内完成，不留「先查后写」的竞态窗口。
func (s *PostgresStore) SaveReferenceRun(ctx context.Context, rec *ReferenceRunRecord) error {
	if rec == nil {
		return fmt.Errorf("SaveReferenceRun: nil record")
	}
	if rec.RunID == "" {
		return fmt.Errorf("SaveReferenceRun: run_id 为空（reference 产物必须有坐标）")
	}
	if len(rec.RunID) > 64 {
		return fmt.Errorf("SaveReferenceRun: run_id 超过 64 字符: %q", rec.RunID)
	}
	if rec.Engine == "" {
		return fmt.Errorf("SaveReferenceRun: engine 为空（产物是谁算的不能靠猜）")
	}
	if rec.AuthorityPhase == "" {
		return fmt.Errorf("SaveReferenceRun: authority_phase 为空（阶段不可空）")
	}
	if !isLowerHex64(rec.DefinitionHash) {
		return fmt.Errorf("SaveReferenceRun: definition_hash 必须是 64 位小写 hex，实际 %q", rec.DefinitionHash)
	}
	if rec.SignalsHash != "" && !isLowerHex64(rec.SignalsHash) {
		return fmt.Errorf("SaveReferenceRun: signals_hash 必须为空或 64 位小写 hex，实际 %q", rec.SignalsHash)
	}
	metricsJSON := rec.MetricsJSON
	if len(metricsJSON) == 0 {
		metricsJSON = []byte("{}")
	}
	if !json.Valid(metricsJSON) {
		return fmt.Errorf("SaveReferenceRun: metrics_json is not valid JSON")
	}

	const q = `
		INSERT INTO quant.reference_runs (run_id, engine, authority_phase, definition_hash, signals_hash, metrics_json)
		VALUES ($1,$2,$3,$4,$5,$6::jsonb)
		ON CONFLICT (run_id) DO UPDATE SET run_id = EXCLUDED.run_id
		WHERE quant.reference_runs.engine          = EXCLUDED.engine
		  AND quant.reference_runs.authority_phase = EXCLUDED.authority_phase
		  AND quant.reference_runs.definition_hash = EXCLUDED.definition_hash
		  AND quant.reference_runs.signals_hash    = EXCLUDED.signals_hash
	`
	tag, err := s.pool.Exec(ctx, q,
		rec.RunID, rec.Engine, rec.AuthorityPhase, rec.DefinitionHash, rec.SignalsHash, string(metricsJSON))
	if err != nil {
		return fmt.Errorf("save reference run %s: %w", rec.RunID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: run_id %q already recorded with a different input identity "+
			"(definition_hash=%s)", ErrReferenceRunConflict, rec.RunID, rec.DefinitionHash)
	}
	return nil
}

// GetReferenceRun 读回一行；不存在时返回 (nil, nil)。
func (s *PostgresStore) GetReferenceRun(ctx context.Context, runID string) (*ReferenceRunRecord, error) {
	const q = `
		SELECT run_id, engine, authority_phase, definition_hash, signals_hash, metrics_json, created_at
		FROM quant.reference_runs WHERE run_id = $1
	`
	var rec ReferenceRunRecord
	err := s.pool.QueryRow(ctx, q, runID).Scan(
		&rec.RunID, &rec.Engine, &rec.AuthorityPhase, &rec.DefinitionHash,
		&rec.SignalsHash, &rec.MetricsJSON, &rec.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get reference run %s: %w", runID, err)
	}
	return &rec, nil
}
