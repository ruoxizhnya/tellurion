package storage

// V-36.P3（E-V36-1）：熔断接管态的持久化落点。
//
// 两张表分工（与台账裁决一致）：
//   - `quant.risk_breaker_state`：**当前真相**，每个 scope 一行。active / 触发
//     原因 / 最近一次解除留痕都在这里，重启后读它恢复接管态；
//   - `quant.risk_breaker_events`：**只增审计**，trip / release 各一行；触发器
//     拒绝 UPDATE / DELETE（解除必须留痕，不留「事后改一笔」的口子）。
//
// 为什么不是 run 结果面 / config：`run.backtest_results` 是回测产物（一次 run
// 一行），接管理解为账户级实盘状态；config 已被 CORE-RISK-RETIRE 护栏禁止承载
// 限额，且「重启后归零」正是本单要治的缺陷。
//
// 状态行的 CHECK 是「无痕解除」的最后一道闸：active=false 必须同时带
// last_released_at / last_released_by / last_release_reason，裸 SQL 也改不出无痕记录。

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// BreakerTakeoverSchemaDDL 是 Migration 078：接管状态行 + 只增事件。
var BreakerTakeoverSchemaDDL = []string{
	// 当前真相：每个 scope 一行。active 为真时必须带触发时间与原因；为假时必须
	// 带完整的解除留痕（谁/何时/为什么）—— 不允许出现「悄悄取消接管」的行。
	`CREATE TABLE IF NOT EXISTS quant.risk_breaker_state (
		scope TEXT PRIMARY KEY,
		active BOOLEAN NOT NULL,
		tripped_at TIMESTAMPTZ,
		tripped_by TEXT NOT NULL DEFAULT '',
		last_released_at TIMESTAMPTZ,
		last_released_by TEXT NOT NULL DEFAULT '',
		last_release_reason TEXT NOT NULL DEFAULT '',
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CONSTRAINT risk_breaker_state_provenance CHECK (
			(active AND tripped_at IS NOT NULL AND btrim(tripped_by) <> '')
			OR
			(NOT active AND last_released_at IS NOT NULL
				AND btrim(last_released_by) <> '' AND btrim(last_release_reason) <> '')
		)
	)`,
	// 只增审计：trip / release 每次一行。actor 与 reason 都必填（留痕四要素：
	// 作用域 / 动作 / 谁 / 为什么）。
	`CREATE TABLE IF NOT EXISTS quant.risk_breaker_events (
		id BIGSERIAL PRIMARY KEY,
		scope TEXT NOT NULL,
		event TEXT NOT NULL CHECK (event IN ('trip', 'release')),
		actor TEXT NOT NULL CHECK (btrim(actor) <> ''),
		reason TEXT NOT NULL CHECK (btrim(reason) <> ''),
		observed_at TIMESTAMPTZ,
		equity DOUBLE PRECISION,
		drawdown DOUBLE PRECISION,
		daily_loss DOUBLE PRECISION,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	// 只增守卫：事件行不允许被改写或删除（回滚靠新增一条反向事件，而不是改历史）。
	`CREATE OR REPLACE FUNCTION quant.risk_breaker_events_reject_mutation()
	RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION 'quant.risk_breaker_events 只增不改：% 被拒绝（接管审计必须留痕）', TG_OP;
	END;
	$$`,
	`DROP TRIGGER IF EXISTS risk_breaker_events_append_only ON quant.risk_breaker_events`,
	`CREATE TRIGGER risk_breaker_events_append_only
	BEFORE UPDATE OR DELETE ON quant.risk_breaker_events
	FOR EACH ROW EXECUTE FUNCTION quant.risk_breaker_events_reject_mutation()`,
}

// BreakerTakeoverRecord 是 `quant.risk_breaker_state` 的一行。
type BreakerTakeoverRecord struct {
	Scope         string
	Active        bool
	TrippedAt     time.Time
	TrippedBy     string
	ReleasedAt    time.Time
	ReleasedBy    string
	ReleaseReason string
}

// BreakerTripRecord 是一次触发落库请求（观测值原样留痕，不在本层重算）。
type BreakerTripRecord struct {
	Scope      string
	Actor      string
	Reason     string
	ObservedAt time.Time
	Equity     float64
	Drawdown   float64
	DailyLoss  float64
}

// BreakerReleaseRecord 是一次解除落库请求；Actor / Reason 必填。
type BreakerReleaseRecord struct {
	Scope  string
	Actor  string
	Reason string
	At     time.Time
}

// LoadBreakerTakeover 读取当前接管态。
//
// 没有记录 = 该 scope 从未接管（返回零值 + nil）。只有查询失败才返回 error，
// 调用方不得把 error 当成「未接管」。
func (s *PostgresStore) LoadBreakerTakeover(ctx context.Context, scope string) (BreakerTakeoverRecord, error) {
	if s == nil || s.pool == nil {
		return BreakerTakeoverRecord{}, fmt.Errorf("storage: LoadBreakerTakeover: connection pool is not configured")
	}
	if scope == "" {
		return BreakerTakeoverRecord{}, fmt.Errorf("storage: LoadBreakerTakeover: scope 不能为空")
	}
	var (
		rec      BreakerTakeoverRecord
		tripped  *time.Time
		released *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT scope, active, tripped_at, tripped_by,
		       last_released_at, last_released_by, last_release_reason
		FROM quant.risk_breaker_state
		WHERE scope = $1`, scope).
		Scan(&rec.Scope, &rec.Active, &tripped, &rec.TrippedBy, &released, &rec.ReleasedBy, &rec.ReleaseReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return BreakerTakeoverRecord{Scope: scope}, nil
	}
	if err != nil {
		return BreakerTakeoverRecord{}, fmt.Errorf("storage: LoadBreakerTakeover(%q): %w", scope, err)
	}
	if tripped != nil {
		rec.TrippedAt = *tripped
	}
	if released != nil {
		rec.ReleasedAt = *released
	}
	return rec, nil
}

// RecordBreakerTrip 落一次触发（幂等：已在接管态时不写第二条事件）。
//
// 事务内先 `FOR UPDATE` 锁状态行再决定 insert / update，保证并发触发只有一条
// 状态迁移与一条事件；事件永远与状态迁移同事务提交（不会出现「事件有、状态无」）。
func (s *PostgresStore) RecordBreakerTrip(ctx context.Context, rec BreakerTripRecord) error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("storage: RecordBreakerTrip: connection pool is not configured")
	}
	if rec.Scope == "" {
		return fmt.Errorf("storage: RecordBreakerTrip: scope 不能为空")
	}
	if rec.Actor == "" || rec.Reason == "" {
		return fmt.Errorf("storage: RecordBreakerTrip: actor/reason 必填（触发也必须留痕）")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("storage: RecordBreakerTrip: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var active bool
	err = tx.QueryRow(ctx,
		`SELECT active FROM quant.risk_breaker_state WHERE scope = $1 FOR UPDATE`, rec.Scope).Scan(&active)
	switch {
	case err == nil && active:
		// 已在接管态：幂等返回，不重复写事件（重复触发不是新事实）。
		return nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("storage: RecordBreakerTrip: lock state: %w", err)
	case errors.Is(err, pgx.ErrNoRows):
		if _, err = tx.Exec(ctx, `
			INSERT INTO quant.risk_breaker_state
				(scope, active, tripped_at, tripped_by, updated_at)
			VALUES ($1, TRUE, $2, $3, NOW())`,
			rec.Scope, nullableTime(rec.ObservedAt), rec.Reason); err != nil {
			return fmt.Errorf("storage: RecordBreakerTrip: insert state: %w", err)
		}
	default:
		if _, err = tx.Exec(ctx, `
			UPDATE quant.risk_breaker_state
			SET active = TRUE, tripped_at = $2, tripped_by = $3, updated_at = NOW()
			WHERE scope = $1`,
			rec.Scope, nullableTime(rec.ObservedAt), rec.Reason); err != nil {
			return fmt.Errorf("storage: RecordBreakerTrip: update state: %w", err)
		}
	}

	if _, err = tx.Exec(ctx, `
		INSERT INTO quant.risk_breaker_events
			(scope, event, actor, reason, observed_at, equity, drawdown, daily_loss)
		VALUES ($1, 'trip', $2, $3, $4, $5, $6, $7)`,
		rec.Scope, rec.Actor, rec.Reason, nullableTime(rec.ObservedAt),
		rec.Equity, rec.Drawdown, rec.DailyLoss); err != nil {
		return fmt.Errorf("storage: RecordBreakerTrip: insert event: %w", err)
	}
	return tx.Commit(ctx)
}

// RecordBreakerRelease 落一次解除：只允许解除**当前 active** 的记录。
//
// 三条拒绝（都返回 error，调用方不得改内存）：无记录 / 已非 active / actor 或
// reason 为空。状态更新与事件写入同事务；CHECK 约束再兜一层「无痕解除」。
func (s *PostgresStore) RecordBreakerRelease(ctx context.Context, rec BreakerReleaseRecord) error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("storage: RecordBreakerRelease: connection pool is not configured")
	}
	if rec.Scope == "" {
		return fmt.Errorf("storage: RecordBreakerRelease: scope 不能为空")
	}
	if rec.Actor == "" || rec.Reason == "" {
		return fmt.Errorf("storage: RecordBreakerRelease: actor/reason 必填（解除必须留痕：谁/何时/为什么）")
	}
	at := rec.At
	if at.IsZero() {
		at = time.Now().UTC()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("storage: RecordBreakerRelease: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var active bool
	err = tx.QueryRow(ctx,
		`SELECT active FROM quant.risk_breaker_state WHERE scope = $1 FOR UPDATE`, rec.Scope).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("storage: RecordBreakerRelease(%q): 没有接管记录 —— 未接管不是「可以无痕解除」", rec.Scope)
	}
	if err != nil {
		return fmt.Errorf("storage: RecordBreakerRelease: lock state: %w", err)
	}
	if !active {
		return fmt.Errorf("storage: RecordBreakerRelease(%q): 当前不在接管态，无需解除", rec.Scope)
	}

	if _, err = tx.Exec(ctx, `
		UPDATE quant.risk_breaker_state
		SET active = FALSE, last_released_at = $2, last_released_by = $3,
		    last_release_reason = $4, updated_at = NOW()
		WHERE scope = $1 AND active = TRUE`,
		rec.Scope, at, rec.Actor, rec.Reason); err != nil {
		return fmt.Errorf("storage: RecordBreakerRelease: update state: %w", err)
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO quant.risk_breaker_events
			(scope, event, actor, reason, observed_at)
		VALUES ($1, 'release', $2, $3, $4)`,
		rec.Scope, rec.Actor, rec.Reason, at); err != nil {
		return fmt.Errorf("storage: RecordBreakerRelease: insert event: %w", err)
	}
	return tx.Commit(ctx)
}

// nullableTime 把零值时间折成 SQL NULL（观测点日期可能未给）。
func nullableTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
