package storage

// I-V35.P1 / E-V35-1：冷静期的**持久化状态与只增审计**（Migration 080）。
//
// 与熔断接管（Migration 078）同形：
//   - `quant.risk_cooldown_state`：当前真相，键 = (scope, key)。active 必须带触发
//     时间 + 理由 + 解冻日；非 active 必须带完整解除留痕 —— 「悄悄取消冷却」在库层
//     就写不进去；
//   - `quant.risk_cooldown_events`：只增事件。trigger / release / expired 三类分开
//     记，`release_kind` 让「人工放行」与「窗口自然到期」永远分得开。
//
// 为什么必须落库：冷静期只活在进程内时，重启即归零——「亏完再启动就能立刻开仓」
// 正是这道门要挡的事。恢复路径见 `pkg/risk/cooldown_persist.go` 的 `Restore`。

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"tellurion/pkg/risk"
)

// CooldownSchemaDDL 是 Migration 080：冷静期状态行 + 只增事件。
var CooldownSchemaDDL = []string{
	`CREATE TABLE IF NOT EXISTS quant.risk_cooldown_state (
		scope TEXT NOT NULL,
		key TEXT NOT NULL CHECK (btrim(key) <> ''),
		active BOOLEAN NOT NULL,
		triggered_at TIMESTAMPTZ,
		trigger_reason TEXT NOT NULL DEFAULT '',
		until_trading_day DATE,
		loss_bps DOUBLE PRECISION,
		threshold_bps DOUBLE PRECISION,
		samples INTEGER,
		policy_version TEXT NOT NULL DEFAULT '',
		last_released_at TIMESTAMPTZ,
		last_released_by TEXT NOT NULL DEFAULT '',
		last_release_reason TEXT NOT NULL DEFAULT '',
		last_release_kind TEXT NOT NULL DEFAULT '',
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (scope, key),
		CONSTRAINT risk_cooldown_state_provenance CHECK (
			(active AND triggered_at IS NOT NULL
				AND btrim(trigger_reason) <> '' AND until_trading_day IS NOT NULL)
			OR
			(NOT active AND last_released_at IS NOT NULL
				AND btrim(last_released_by) <> '' AND btrim(last_release_reason) <> ''
				AND last_release_kind IN ('release', 'expired'))
		)
	)`,
	`CREATE TABLE IF NOT EXISTS quant.risk_cooldown_events (
		id BIGSERIAL PRIMARY KEY,
		scope TEXT NOT NULL,
		key TEXT NOT NULL CHECK (btrim(key) <> ''),
		event TEXT NOT NULL CHECK (event IN ('trigger', 'release')),
		release_kind TEXT NOT NULL DEFAULT '',
		actor TEXT NOT NULL CHECK (btrim(actor) <> ''),
		reason TEXT NOT NULL CHECK (btrim(reason) <> ''),
		observed_at TIMESTAMPTZ,
		trading_day DATE,
		until_trading_day DATE,
		loss_bps DOUBLE PRECISION,
		threshold_bps DOUBLE PRECISION,
		samples INTEGER,
		policy_version TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CONSTRAINT risk_cooldown_events_kind CHECK (
			(event = 'trigger' AND release_kind = '')
			OR (event = 'release' AND release_kind IN ('release', 'expired'))
		)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_risk_cooldown_events_key
		ON quant.risk_cooldown_events (scope, key, created_at DESC)`,
	`CREATE OR REPLACE FUNCTION quant.risk_cooldown_events_reject_mutation()
	RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION 'quant.risk_cooldown_events 只增不改：% 被拒绝（冷静期审计必须留痕）', TG_OP;
	END;
	$$`,
	`DROP TRIGGER IF EXISTS risk_cooldown_events_append_only ON quant.risk_cooldown_events`,
	`CREATE TRIGGER risk_cooldown_events_append_only
	BEFORE UPDATE OR DELETE ON quant.risk_cooldown_events
	FOR EACH ROW EXECUTE FUNCTION quant.risk_cooldown_events_reject_mutation()`,
}

var _ risk.CooldownStore = (*PostgresStore)(nil)

// LoadCooldowns 读取某个 scope 下的全部冷却状态。
//
// 空结果 = 该 scope 从未触发过冷却（不是错误）；只有查询失败才返回 error，
// 调用方不得把 error 当成「没有冷却」（`Restore` 会把它折成 unknown）。
func (s *PostgresStore) LoadCooldowns(ctx context.Context, scope string) ([]risk.CooldownRecord, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("storage: LoadCooldowns: connection pool is not configured")
	}
	if scope == "" {
		return nil, fmt.Errorf("storage: LoadCooldowns: scope 不能为空")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT scope, key, active, triggered_at, trigger_reason, until_trading_day,
		       COALESCE(loss_bps, 0), COALESCE(threshold_bps, 0), COALESCE(samples, 0),
		       policy_version, last_released_at, last_released_by, last_release_reason, last_release_kind
		FROM quant.risk_cooldown_state
		WHERE scope = $1
		ORDER BY key`, scope)
	if err != nil {
		return nil, fmt.Errorf("storage: LoadCooldowns(%q): %w", scope, err)
	}
	defer rows.Close()

	var out []risk.CooldownRecord
	for rows.Next() {
		var (
			rec      risk.CooldownRecord
			fired    *time.Time
			until    *time.Time
			released *time.Time
			kind     string
		)
		if err := rows.Scan(&rec.Scope, &rec.Key, &rec.Active, &fired, &rec.TriggerReason, &until,
			&rec.LossBps, &rec.ThresholdBps, &rec.Samples, &rec.PolicyVersion,
			&released, &rec.LastReleasedBy, &rec.LastReleaseReason, &kind); err != nil {
			return nil, fmt.Errorf("storage: LoadCooldowns: scan: %w", err)
		}
		if fired != nil {
			rec.TriggeredAt = *fired
		}
		if until != nil {
			rec.UntilTradingDay = *until
		}
		if released != nil {
			rec.LastReleasedAt = *released
		}
		rec.LastReleaseKind = risk.CooldownReleaseKind(kind)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: LoadCooldowns: rows: %w", err)
	}
	return out, nil
}

// RecordCooldownTrigger 落一次触发（状态迁移 + 事件同事务）。
//
// 与熔断 trip 的差别：冷却在**已冷却**时再次触发是新事实（又亏了一次、窗口续期），
// 所以不幂等跳过；`until_trading_day` 取旧值与新值的较大者（冷却只能延长）。
func (s *PostgresStore) RecordCooldownTrigger(ctx context.Context, ev risk.CooldownTriggerEvent) error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("storage: RecordCooldownTrigger: connection pool is not configured")
	}
	if ev.Scope == "" || ev.Key == "" {
		return fmt.Errorf("storage: RecordCooldownTrigger: scope/key 必填")
	}
	if ev.Actor == "" || ev.Reason == "" {
		return fmt.Errorf("storage: RecordCooldownTrigger: actor/reason 必填（触发也必须留痕）")
	}
	if ev.UntilTradingDay.IsZero() {
		return fmt.Errorf("storage: RecordCooldownTrigger: until_trading_day 必填（否则重启后无法判断剩余窗口）")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("storage: RecordCooldownTrigger: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err = tx.Exec(ctx, `
		INSERT INTO quant.risk_cooldown_state
			(scope, key, active, triggered_at, trigger_reason, until_trading_day,
			 loss_bps, threshold_bps, samples, policy_version, updated_at)
		VALUES ($1, $2, TRUE, $3, $4, $5, $6, $7, $8, $9, NOW())
		ON CONFLICT (scope, key) DO UPDATE SET
			active = TRUE,
			triggered_at = COALESCE(quant.risk_cooldown_state.triggered_at, EXCLUDED.triggered_at),
			trigger_reason = EXCLUDED.trigger_reason,
			until_trading_day = GREATEST(quant.risk_cooldown_state.until_trading_day, EXCLUDED.until_trading_day),
			loss_bps = EXCLUDED.loss_bps,
			threshold_bps = EXCLUDED.threshold_bps,
			samples = EXCLUDED.samples,
			policy_version = EXCLUDED.policy_version,
			updated_at = NOW()`,
		ev.Scope, ev.Key, nullableTime(ev.ObservedAt), ev.Reason, ev.UntilTradingDay,
		ev.LossBps, ev.ThresholdBps, ev.Samples, ev.PolicyVersion); err != nil {
		return fmt.Errorf("storage: RecordCooldownTrigger: upsert state: %w", err)
	}

	if _, err = tx.Exec(ctx, `
		INSERT INTO quant.risk_cooldown_events
			(scope, key, event, actor, reason, observed_at, trading_day, until_trading_day,
			 loss_bps, threshold_bps, samples, policy_version)
		VALUES ($1, $2, 'trigger', $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		ev.Scope, ev.Key, ev.Actor, ev.Reason, nullableTime(ev.ObservedAt), nullableTime(ev.TradingDay),
		ev.UntilTradingDay, ev.LossBps, ev.ThresholdBps, ev.Samples, ev.PolicyVersion); err != nil {
		return fmt.Errorf("storage: RecordCooldownTrigger: insert event: %w", err)
	}
	return tx.Commit(ctx)
}

// RecordCooldownRelease 落一次解除：只允许解除**当前 active** 的记录。
//
// kind 区分 `release`（人工放行，必须带操作人与理由）与 `expired`（窗口自然到期，
// 由恢复/读面流程写入）。两者都不允许无痕：actor/reason 为空即拒绝。
func (s *PostgresStore) RecordCooldownRelease(ctx context.Context, ev risk.CooldownReleaseEvent) error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("storage: RecordCooldownRelease: connection pool is not configured")
	}
	if ev.Scope == "" || ev.Key == "" {
		return fmt.Errorf("storage: RecordCooldownRelease: scope/key 必填")
	}
	if ev.Actor == "" || ev.Reason == "" {
		return fmt.Errorf("storage: RecordCooldownRelease: actor/reason 必填（解除必须留痕：谁/何时/为什么）")
	}
	kind := ev.Kind
	if kind != risk.CooldownReleaseManual && kind != risk.CooldownReleaseExpired {
		return fmt.Errorf("storage: RecordCooldownRelease: 未知解除类别 %q（只接受 release / expired）", ev.Kind)
	}
	at := ev.At
	if at.IsZero() {
		at = time.Now().UTC()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("storage: RecordCooldownRelease: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var active bool
	err = tx.QueryRow(ctx,
		`SELECT active FROM quant.risk_cooldown_state WHERE scope = $1 AND key = $2 FOR UPDATE`,
		ev.Scope, ev.Key).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("storage: RecordCooldownRelease(%q/%q): 没有冷却记录 —— 未冷却不是「可以无痕解除」", ev.Scope, ev.Key)
	}
	if err != nil {
		return fmt.Errorf("storage: RecordCooldownRelease: lock state: %w", err)
	}
	if !active {
		return fmt.Errorf("storage: RecordCooldownRelease(%q/%q): 当前不在冷却中，无需解除", ev.Scope, ev.Key)
	}

	if _, err = tx.Exec(ctx, `
		UPDATE quant.risk_cooldown_state
		SET active = FALSE, last_released_at = $3, last_released_by = $4,
		    last_release_reason = $5, last_release_kind = $6, updated_at = NOW()
		WHERE scope = $1 AND key = $2 AND active = TRUE`,
		ev.Scope, ev.Key, at, ev.Actor, ev.Reason, string(kind)); err != nil {
		return fmt.Errorf("storage: RecordCooldownRelease: update state: %w", err)
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO quant.risk_cooldown_events
			(scope, key, event, release_kind, actor, reason, observed_at)
		VALUES ($1, $2, 'release', $3, $4, $5, $6)`,
		ev.Scope, ev.Key, string(kind), ev.Actor, ev.Reason, at); err != nil {
		return fmt.Errorf("storage: RecordCooldownRelease: insert event: %w", err)
	}
	return tx.Commit(ctx)
}
