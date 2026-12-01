package storage

// SVC-ORCH-G3 · run.backtest_results 的读写。
//
// 分工（docs/design/qt-decoupling/data-service-contract-and-ownership.md §表）：
//   - 任务面（pending / running / cancelled、租约、优先级）归 orchestration 的
//     `run.backtest_jobs`；
//   - 结果面（回测结论与载荷）归 core 的 `run.backtest_results`，**单一写者 = core**，
//     orchestration 只经 API 拿 `result_uri` 指针。
//
// 因此本表只存「结论轴」`result_status`（K9 三值）与结果载荷，不存队列生命周期
// 状态。run_id 与 orchestration 的 job_id 同值，两侧靠它对齐。

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"tellurion/pkg/persistence"
)

// ErrBacktestResultNotFound 表示该 run 尚无结果行（消费侧应 fail-closed）。
var ErrBacktestResultNotFound = errors.New("storage: backtest result not found")

// BacktestResultRecord 是 run.backtest_results 的一行。
type BacktestResultRecord struct {
	RunID        string          `json:"run_id"`
	ResultStatus string          `json:"result_status"`
	Result       json.RawMessage `json:"result,omitempty"`
	ErrorMessage string          `json:"error_message,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
	// FinishedAt 是 run 的完成时刻（结果行落结论时置 now()）。保留期判据
	// 用它，而不是 created_at：长跑 run 的 created_at 会显著早于完成时间。
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// DetailPurgedAt 非空表示明细（portfolio_values / trades）已按保留期
	// 策略清理；为空且 result 里无这两个键表示「从未有过明细」，两者不同。
	DetailPurgedAt *time.Time `json:"detail_purged_at,omitempty"`
	// LockedParamsVerification 是「这条 run 的锁定参数是怎么验的」的结论，
	// 取值见 pkg/persistence 的三态常量（V-40 · LOCKED-PARAMS-RECORD）。
	//
	// 写入口径：同步 / 技能车道 = verified（入口闸门与执行同一请求）；worker
	// 异步车道 = unverifiable（锁定块到不了执行进程）。存量行 = unrecorded。
	LockedParamsVerification string `json:"locked_params_verification"`
	// GateOrderVersion / GateOrderHash 是这条 run 所用**闸门顺序**的身份
	// （V-42.P4 · GATE-ORDER-PERSISTENCE）：版本字符串 + 顺序渲染的内容摘要。
	//
	// 写入门径强制表态（任一为空即拒），存量行两列为空。
	GateOrderVersion string `json:"gate_order_version"`
	GateOrderHash    string `json:"gate_order_hash"`
	// GateOrderStatus 是读面派生状态：registered / unrecorded（见
	// persistence.GateOrderStatusOf）。刻意不加 omitempty ——「没有这个键」
	// 会被消费侧读成「未登记」或「当前版本」，两者都不是事实。
	GateOrderStatus string `json:"gate_order_status"`
}

// BacktestResultsSchemaDDL 建表 DDL —— migrate() 的 Migration 063 执行的就是这组语句。
var BacktestResultsSchemaDDL = []string{
	`CREATE SCHEMA IF NOT EXISTS run`,
	`CREATE TABLE IF NOT EXISTS run.backtest_results (
		run_id        VARCHAR(64)  PRIMARY KEY,
		result_status VARCHAR(20)  NOT NULL,
		result        JSONB,
		error_message TEXT,
		created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
		updated_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
		CONSTRAINT backtest_results_result_status_check
			CHECK (result_status IN ('completed','invalid','failed'))
	)`,
	`CREATE INDEX IF NOT EXISTS idx_backtest_results_result_status
		ON run.backtest_results(result_status)`,
}

// validBacktestResultStatus 是 K9 三值：completed / invalid / failed。
func validBacktestResultStatus(status string) bool {
	switch status {
	case "completed", "invalid", "failed":
		return true
	default:
		return false
	}
}

// BacktestResultLockVerificationSchemaDDL 是 Migration 076：结果面上记「这条
// run 的锁定参数是怎么验的」（V-40 · `CORE-V2-V40-LOCKED-PARAMS-RECORD`）。
//
// 为什么只前滚、不改 063 的 CREATE TABLE：Migration 063 已记账，改它的文本会
// 让账本指纹不符（CORE-MIGRATION-REPLAY-GUARD 拒绝启动）；存量库靠
// ADD COLUMN IF NOT EXISTS 补齐。
//
// 默认值 `unrecorded` 只服务**存量行与旁路 SQL**：新写入由
// SaveBacktestResult 强制表态（空值直接拒绝），所以默认值不可能把「没记」
// 伪装成「已验证」——它只能把「没记」显式写成「没记」。
var BacktestResultLockVerificationSchemaDDL = []string{
	`ALTER TABLE run.backtest_results
		ADD COLUMN IF NOT EXISTS locked_params_verification VARCHAR(16) NOT NULL DEFAULT 'unrecorded'`,
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conname = 'backtest_results_locked_params_verification_check'
		) THEN
			ALTER TABLE run.backtest_results
				ADD CONSTRAINT backtest_results_locked_params_verification_check
				CHECK (locked_params_verification IN ('verified','unverifiable','unrecorded'));
		END IF;
	END $$`,
}

// BacktestResultGateOrderSchemaDDL 是 Migration 077：结果面上记「这条 run 用的是
// 哪一版闸门顺序」（V-42.P4 · `CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE`）。
//
// 与 Migration 076 同形：只前滚、不改 063 的 CREATE TABLE（账本指纹），存量库靠
// ADD COLUMN IF NOT EXISTS 补齐。
//
// 默认空串只服务**存量行与旁路 SQL**：新写入由 SaveBacktestResult 强制表态
// （任一为空即拒），所以默认值只能把「没记」显式写成「没记」，不可能把一条
// 从没记过顺序的行伪装成「当前版本」。读面由 persistence.GateOrderStatusOf
// 把两列皆空折成 unrecorded —— 默认值不是回落依据，读面的判定才是。
var BacktestResultGateOrderSchemaDDL = []string{
	`ALTER TABLE run.backtest_results
		ADD COLUMN IF NOT EXISTS gate_order_version VARCHAR(64) NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS gate_order_hash    VARCHAR(64) NOT NULL DEFAULT ''`,
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conname = 'backtest_results_gate_order_check'
		) THEN
			ALTER TABLE run.backtest_results
				ADD CONSTRAINT backtest_results_gate_order_check
				CHECK ((gate_order_version = '' AND gate_order_hash = '')
					OR (gate_order_version <> '' AND length(gate_order_hash) = 64));
		END IF;
	END $$`,
}

// validateGateOrder 是写入期的「必须表态」校验（发生在任何 SQL 之前）。
//
// 只接受完整身份：版本非空 + 64 位 sha256 hex 摘要。空值不是「未知」，是
// 「这条写入路径没想过自己跑在哪一版顺序上」——那正是本列要消灭的东西。
func validateGateOrder(id persistence.GateOrderIdentity) error {
	if id.Version == "" || id.Hash == "" {
		return fmt.Errorf("gate_order_version/gate_order_hash 是必填表态（得到 %q/%q）："+
			"结果面必须记下这条 run 用的是哪一版闸门顺序（V-42.P4）", id.Version, id.Hash)
	}
	if len(id.Hash) != 64 {
		return fmt.Errorf("gate_order_hash 必须是 64 位 sha256 hex，得到 %q", id.Hash)
	}
	if _, err := hex.DecodeString(id.Hash); err != nil {
		return fmt.Errorf("gate_order_hash 不是合法 hex：%w", err)
	}
	return nil
}

// validLockedParamsVerification 判定写入值是否合法。
// 只接受 verified / unverifiable：写入是**表态**，不是「留个默认」。存量才
// 允许 unrecorded（它只由迁移默认值产生，任何代码路径都不得主动写它）。
func validLockedParamsVerification(v string) bool {
	switch v {
	case persistence.LockedParamsVerified, persistence.LockedParamsUnverifiable:
		return true
	default:
		return false
	}
}

// resultHasDetail 判断结果载荷是否带明细键（portfolio_values / trades）。
// 重写结果时只有新载荷真的带明细才清掉 detail_purged_at；failed 空载荷不
// 会把「已按策略清理」的痕迹抹掉。
func resultHasDetail(result json.RawMessage) bool {
	if len(result) == 0 {
		return false
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(result, &probe); err != nil {
		return false
	}
	_, hasEquity := probe["portfolio_values"]
	_, hasTrades := probe["trades"]
	return hasEquity || hasTrades
}

// requireRecomputable 是**重算入口**的守卫：同 run_id 覆盖写 = 用当前实现重算
// 一条已有的 run（worker 重试 / 重跑）。旧行带着别的门序身份（或存量行压根没
// 登记）时，两份数字不可比 —— 拒绝覆盖，而不是把不可比静默洗成可比。
//
// 这是有意的取舍：将来若需要「同一条 run 换口径重跑」，必须开新的 run_id，
// 不能覆盖同一条 —— 否则新旧两份数字会挤在同一个 id 上，「哪一版顺序算的」
// 就永久丢了。这条守卫看起来像 bug 的地方，正是它想拦住的地方。
//
// 并发说明：这是写前的一次读判定，不加锁。两个写者同时覆盖同一个 run_id 时
// 仍是「后写覆盖先写」（与既有 ON CONFLICT 语义一致），守卫拦的是「跨版本
// 覆盖」这一类，不是写写竞争。
func (s *PostgresStore) requireRecomputable(ctx context.Context, runID string) error {
	const q = `SELECT gate_order_version, gate_order_hash FROM run.backtest_results WHERE run_id = $1`
	var version, hash string
	err := s.pool.QueryRow(ctx, q, runID).Scan(&version, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // 首写：没有旧结论可覆盖。
	}
	if err != nil {
		return fmt.Errorf("read existing gate order for %s: %w", runID, err)
	}
	existing := persistence.GateOrderIdentity{Version: version, Hash: hash}
	if err := existing.RequireComparable(); err != nil {
		return fmt.Errorf("SaveBacktestResult: 门序版本不可比，拒绝重算 run %s：%w", runID, err)
	}
	return nil
}

// SaveBacktestResult 写入 / 覆盖一条结果行。
//
// 语义：同 run_id 重写即覆盖结论文与载荷（worker 重试或重跑），`created_at`
// 保留首次写入时间，`updated_at` 刷新。`completed` / `invalid` 必须带载荷；
// `failed` 允许载荷为空并携带 error_message。
func (s *PostgresStore) SaveBacktestResult(ctx context.Context, rec *BacktestResultRecord) (*BacktestResultRecord, error) {
	if rec == nil {
		return nil, fmt.Errorf("SaveBacktestResult: nil record")
	}
	if rec.RunID == "" {
		return nil, fmt.Errorf("SaveBacktestResult: run_id is required")
	}
	if !validBacktestResultStatus(rec.ResultStatus) {
		return nil, fmt.Errorf("SaveBacktestResult: invalid result_status %q", rec.ResultStatus)
	}
	// 写入必须表态：哪条车道写进来的，就写那条车道的真实结论。空值不是
	// 「未知」，是「这条代码路径没想过」——那正是本列要消灭的东西。
	if !validLockedParamsVerification(rec.LockedParamsVerification) {
		return nil, fmt.Errorf(
			"SaveBacktestResult: locked_params_verification = %q is not an assertion "+
				"(sync/skill lanes write %q, the async worker lane writes %q; only the migration default may say %q)",
			rec.LockedParamsVerification, persistence.LockedParamsVerified,
			persistence.LockedParamsUnverifiable, persistence.LockedParamsUnrecorded)
	}
	// 门序身份同样是表态：哪一版顺序算出的这份结论，就写哪一版。空值不是
	// 「未知」，是这条写入路径没想过自己被谁调起。
	gateOrder := persistence.GateOrderIdentity{Version: rec.GateOrderVersion, Hash: rec.GateOrderHash}
	if err := validateGateOrder(gateOrder); err != nil {
		return nil, fmt.Errorf("SaveBacktestResult: %w", err)
	}
	var payload any
	if len(rec.Result) > 0 {
		if !json.Valid(rec.Result) {
			return nil, fmt.Errorf("SaveBacktestResult: result is not valid JSON")
		}
		payload = string(rec.Result)
	} else if rec.ResultStatus != "failed" {
		return nil, fmt.Errorf("SaveBacktestResult: result is required for result_status %q", rec.ResultStatus)
	}
	// 覆盖写 = 重算：旧结论的门序与当前实现不可比时拒绝，不静默出新数。
	if err := s.requireRecomputable(ctx, rec.RunID); err != nil {
		return nil, err
	}

	const q = `
		INSERT INTO run.backtest_results (run_id, result_status, result, error_message, locked_params_verification, gate_order_version, gate_order_hash, finished_at)
		VALUES ($1,$2,$3::jsonb,$4,$5,$6,$7,now())
		ON CONFLICT (run_id) DO UPDATE SET
			result_status = EXCLUDED.result_status,
			result        = EXCLUDED.result,
			error_message = EXCLUDED.error_message,
			locked_params_verification = EXCLUDED.locked_params_verification,
			gate_order_version = EXCLUDED.gate_order_version,
			gate_order_hash    = EXCLUDED.gate_order_hash,
			finished_at   = now(),
			detail_purged_at = CASE WHEN $8 THEN NULL
			                        ELSE run.backtest_results.detail_purged_at END,
			updated_at    = now()
		RETURNING run_id, result_status, result, COALESCE(error_message,''),
		          created_at, updated_at, finished_at, detail_purged_at, locked_params_verification,
		          gate_order_version, gate_order_hash
	`
	var out BacktestResultRecord
	err := s.pool.QueryRow(ctx, q, rec.RunID, rec.ResultStatus, payload, rec.ErrorMessage,
		rec.LockedParamsVerification, gateOrder.Version, gateOrder.Hash, resultHasDetail(rec.Result)).Scan(
		&out.RunID, &out.ResultStatus, &out.Result, &out.ErrorMessage,
		&out.CreatedAt, &out.UpdatedAt, &out.FinishedAt, &out.DetailPurgedAt,
		&out.LockedParamsVerification, &out.GateOrderVersion, &out.GateOrderHash,
	)
	if err != nil {
		return nil, fmt.Errorf("save backtest result for %s: %w", rec.RunID, err)
	}
	out.GateOrderStatus = persistence.GateOrderStatusOf(out.GateOrderVersion, out.GateOrderHash)
	return &out, nil
}

// GetBacktestResult 读回一条结果行；不存在时返回 ErrBacktestResultNotFound。
func (s *PostgresStore) GetBacktestResult(ctx context.Context, runID string) (*BacktestResultRecord, error) {
	const q = `
		SELECT run_id, result_status, result, COALESCE(error_message,''),
		       created_at, updated_at, finished_at, detail_purged_at, locked_params_verification,
		       gate_order_version, gate_order_hash
		FROM run.backtest_results WHERE run_id = $1
	`
	var out BacktestResultRecord
	err := s.pool.QueryRow(ctx, q, runID).Scan(
		&out.RunID, &out.ResultStatus, &out.Result, &out.ErrorMessage,
		&out.CreatedAt, &out.UpdatedAt, &out.FinishedAt, &out.DetailPurgedAt,
		&out.LockedParamsVerification, &out.GateOrderVersion, &out.GateOrderHash,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: run_id %q", ErrBacktestResultNotFound, runID)
		}
		return nil, fmt.Errorf("get backtest result for %s: %w", runID, err)
	}
	out.GateOrderStatus = persistence.GateOrderStatusOf(out.GateOrderVersion, out.GateOrderHash)
	return &out, nil
}

// ListBacktestResults 按 created_at 降序读回结果面作业（最多 limit 条）。
//
// 列表页用它补齐「没有任务行」的作业：同步回测与迁移前的存量只存在于结果
// 面，任务面列表里看不到它们。
func (s *PostgresStore) ListBacktestResults(ctx context.Context, limit int) ([]*BacktestResultRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	const q = `
		SELECT run_id, result_status, result, COALESCE(error_message,''),
		       created_at, updated_at, finished_at, detail_purged_at, locked_params_verification,
		       gate_order_version, gate_order_hash
		FROM run.backtest_results ORDER BY created_at DESC LIMIT $1
	`
	rows, err := s.pool.Query(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list backtest results: %w", err)
	}
	defer rows.Close()

	out := make([]*BacktestResultRecord, 0, limit)
	for rows.Next() {
		var rec BacktestResultRecord
		if err := rows.Scan(&rec.RunID, &rec.ResultStatus, &rec.Result, &rec.ErrorMessage,
			&rec.CreatedAt, &rec.UpdatedAt, &rec.FinishedAt, &rec.DetailPurgedAt,
			&rec.LockedParamsVerification, &rec.GateOrderVersion, &rec.GateOrderHash); err != nil {
			return nil, fmt.Errorf("scan backtest result: %w", err)
		}
		rec.GateOrderStatus = persistence.GateOrderStatusOf(rec.GateOrderVersion, rec.GateOrderHash)
		out = append(out, &rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate backtest results: %w", err)
	}
	return out, nil
}
