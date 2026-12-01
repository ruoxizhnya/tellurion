package storage

// V-35.P3 / E-V35-4：换手预算的日度记账面（`CORE-V2-W5-V42-TURNOVER-LEDGER`）。
//
// 两张表分工：
//   - `quant.turnover_budget_days`：**当日的账**。键 = (account_id, trade_date)，
//     冻结当日权益与口径；开账幂等且**不接受改写**（同日重开只在完全一致时成功）；
//   - `quant.turnover_budget_fills`：**只增的成交明细**。键 = (account_id,
//     trade_date, fill_ref)，外键指回日账（没开账记不了，库层兜底）；
//     触发器拒绝 UPDATE / DELETE。
//
// 已用额度 = `SUM(fills.notional)` **现算**，不维护一个可被覆盖的 used 列：
// 累计列在并发/重试下会丢失更新，而「重启后额度归零」正是本单要治的缺陷，
// 不能再引入一个能被写坏的单点。
//
// 为什么落 `quant` 而不是 `run.*`：回测结果面是「一次 run 一行」的产物，
// 日度换手是**账户级实盘状态**（与 `quant.risk_breaker_state` 同层），
// 重启后必须原样读回。

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"tellurion/pkg/turnover"
)

// TurnoverBudgetLedgerSchemaDDL 是 Migration 079：日账 + 只增成交明细。
var TurnoverBudgetLedgerSchemaDDL = []string{
	// 当日的账：权益必须为正（算不出来不当成「无额度」），口径落在 (0,1]，
	// 开账必须留操作人（谁给了当日额度）。
	`CREATE TABLE IF NOT EXISTS quant.turnover_budget_days (
		account_id     VARCHAR(64) NOT NULL,
		trade_date     DATE NOT NULL,
		equity         DOUBLE PRECISION NOT NULL CHECK (equity > 0),
		daily_fraction DOUBLE PRECISION NOT NULL CHECK (daily_fraction > 0 AND daily_fraction <= 1),
		opened_by      TEXT NOT NULL CHECK (btrim(opened_by) <> ''),
		opened_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (account_id, trade_date)
	)`,
	// 成交明细：只增。fill_ref 是幂等键 —— 回执/重试把同一笔成交上报两次时
	// 只计一次换手；外键保证「没开账的日期记不进去」。
	`CREATE TABLE IF NOT EXISTS quant.turnover_budget_fills (
		id BIGSERIAL PRIMARY KEY,
		account_id VARCHAR(64) NOT NULL,
		trade_date DATE NOT NULL,
		fill_ref   VARCHAR(128) NOT NULL CHECK (btrim(fill_ref) <> ''),
		symbol     VARCHAR(32) NOT NULL CHECK (btrim(symbol) <> ''),
		side       VARCHAR(16) NOT NULL CHECK (side IN ('buy','sell')),
		notional   DOUBLE PRECISION NOT NULL CHECK (notional > 0),
		filled_at  TIMESTAMPTZ,
		recorded_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (account_id, trade_date, fill_ref),
		FOREIGN KEY (account_id, trade_date)
			REFERENCES quant.turnover_budget_days (account_id, trade_date)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_turnover_budget_fills_day
		ON quant.turnover_budget_fills (account_id, trade_date)`,
	// 只增守卫：成交是既成事实，改历史等于改当天的换手。
	`CREATE OR REPLACE FUNCTION quant.turnover_budget_fills_reject_mutation()
	RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION 'quant.turnover_budget_fills 只增不改：% 被拒绝（换手记账必须留痕）', TG_OP;
	END;
	$$`,
	`DROP TRIGGER IF EXISTS turnover_budget_fills_append_only ON quant.turnover_budget_fills`,
	`CREATE TRIGGER turnover_budget_fills_append_only
	BEFORE UPDATE OR DELETE ON quant.turnover_budget_fills
	FOR EACH ROW EXECUTE FUNCTION quant.turnover_budget_fills_reject_mutation()`,
}

// PostgresTurnoverLedger 是 turnover.Ledger 的 PG 实现。
type PostgresTurnoverLedger struct {
	store *PostgresStore
}

var _ turnover.Ledger = (*PostgresTurnoverLedger)(nil)

// NewPostgresTurnoverLedger 在既有连接池上构造记账面。
func NewPostgresTurnoverLedger(store *PostgresStore) *PostgresTurnoverLedger {
	return &PostgresTurnoverLedger{store: store}
}

// OpenDay 开账（幂等，不改写）。
//
// 同日重复开账只在权益与口径**完全一致**时成功：worker 重启会重放同一份
// 开账事实，那是幂等；而「拿一份新权益覆盖当日账」会把额度静默变大，
// 返回 `ErrDayAlreadyOpened`。
func (l *PostgresTurnoverLedger) OpenDay(ctx context.Context, req turnover.OpenRequest) (turnover.DayState, error) {
	// 先校验、再碰数据库：非法开账永远不产生一次无效写入（也便于无库用例覆盖）。
	normalized, err := req.Normalized()
	if err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: OpenTurnoverDay: %w", err)
	}
	if l == nil || l.store == nil || l.store.pool == nil {
		return turnover.DayState{}, fmt.Errorf("storage: turnover ledger 未连接数据库")
	}

	const insert = `
		INSERT INTO quant.turnover_budget_days
			(account_id, trade_date, equity, daily_fraction, opened_by)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (account_id, trade_date) DO NOTHING`
	if _, err := l.store.pool.Exec(ctx, insert,
		normalized.Day.AccountID, normalized.Day.TradeDate,
		normalized.Equity, normalized.DailyFraction, normalized.OpenedBy); err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: OpenTurnoverDay(%s/%s): %w",
			normalized.Day.AccountID, turnover.FormatDate(normalized.Day.TradeDate), err)
	}

	state, err := l.LoadDay(ctx, normalized.Day)
	if err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: OpenTurnoverDay 回读: %w", err)
	}
	if state.Equity != normalized.Equity || state.DailyFraction != normalized.DailyFraction {
		return turnover.DayState{}, fmt.Errorf("%w（已记 equity=%.10g/fraction=%.10g，本次 equity=%.10g/fraction=%.10g）",
			turnover.ErrDayAlreadyOpened,
			state.Equity, state.DailyFraction, normalized.Equity, normalized.DailyFraction)
	}
	return state, nil
}

// RecordFill 记一笔成交（成交后记账）。
//
// 三条纪律：
//   - 当日未开账 ⇒ `ErrDayNotOpened`（没账可记，不等于额度为 0）；
//   - 同一 `fill_ref` 重复上报 ⇒ 幂等：不重复计一次换手（返回当前账）；
//   - **超限照记**：成交已经是既成事实，拒绝入账只会让一笔真实换手在重启后
//     消失；超限由读面如实给出（`Used > Limit`），由闸门在下单前拒绝下一笔。
//
// 并发：事务内先 `FOR UPDATE` 锁当日账行，再求和再插入 —— 同一账户同一天
// 的记账因此串行，不会出现「两个写者各读到旧和、各加一笔」。
func (l *PostgresTurnoverLedger) RecordFill(ctx context.Context, req turnover.FillRequest) (turnover.DayState, error) {
	normalized, err := req.Normalized()
	if err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: RecordTurnoverFill: %w", err)
	}
	if l == nil || l.store == nil || l.store.pool == nil {
		return turnover.DayState{}, fmt.Errorf("storage: turnover ledger 未连接数据库")
	}

	tx, err := l.store.pool.Begin(ctx)
	if err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: RecordTurnoverFill: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var state turnover.DayState
	state.Day = normalized.Day
	err = tx.QueryRow(ctx, `
		SELECT equity, daily_fraction, opened_at
		FROM quant.turnover_budget_days
		WHERE account_id = $1 AND trade_date = $2
		FOR UPDATE`,
		normalized.Day.AccountID, normalized.Day.TradeDate).
		Scan(&state.Equity, &state.DailyFraction, &state.OpenedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return turnover.DayState{}, fmt.Errorf("%w（账户 %s / %s）",
			turnover.ErrDayNotOpened, normalized.Day.AccountID, turnover.FormatDate(normalized.Day.TradeDate))
	}
	if err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: RecordTurnoverFill: lock day: %w", err)
	}

	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(notional), 0)
		FROM quant.turnover_budget_fills
		WHERE account_id = $1 AND trade_date = $2`,
		normalized.Day.AccountID, normalized.Day.TradeDate).Scan(&state.Used); err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: RecordTurnoverFill: sum used: %w", err)
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO quant.turnover_budget_fills
			(account_id, trade_date, fill_ref, symbol, side, notional, filled_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (account_id, trade_date, fill_ref) DO NOTHING`,
		normalized.Day.AccountID, normalized.Day.TradeDate, normalized.FillRef,
		normalized.Symbol, normalized.Side, normalized.Notional, nullIfZero(normalized.FilledAt))
	if err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: RecordTurnoverFill: insert: %w", err)
	}
	if tag.RowsAffected() == 1 {
		state.Used += normalized.Notional
	}

	if err := tx.Commit(ctx); err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: RecordTurnoverFill: commit: %w", err)
	}
	return state, nil
}

// LoadDay 读当日账（读面）。
//
// 没有这一行 = **没开账**，返回 `ErrDayNotOpened` 而不是零值 + nil：
// 「读不到」与「用了 0」是两件事，混在一起就等于替调用方给出一个
// 「额度还没动」的结论。查询失败单独包装，调用方同样拒绝（fail-closed）。
func (l *PostgresTurnoverLedger) LoadDay(ctx context.Context, key turnover.DayKey) (turnover.DayState, error) {
	if l == nil || l.store == nil || l.store.pool == nil {
		return turnover.DayState{}, fmt.Errorf("storage: turnover ledger 未连接数据库")
	}

	var state turnover.DayState
	err := l.store.pool.QueryRow(ctx, `
		SELECT d.account_id, d.trade_date, d.equity, d.daily_fraction, d.opened_at,
		       COALESCE((
		           SELECT SUM(f.notional)
		           FROM quant.turnover_budget_fills f
		           WHERE f.account_id = d.account_id AND f.trade_date = d.trade_date
		       ), 0)
		FROM quant.turnover_budget_days d
		WHERE d.account_id = $1 AND d.trade_date = $2`,
		key.AccountID, turnover.NormalizeDate(key.TradeDate)).
		Scan(&state.Day.AccountID, &state.Day.TradeDate, &state.Equity,
			&state.DailyFraction, &state.OpenedAt, &state.Used)
	if errors.Is(err, pgx.ErrNoRows) {
		return turnover.DayState{}, fmt.Errorf("%w（账户 %s / %s）",
			turnover.ErrDayNotOpened, key.AccountID, turnover.FormatDate(key.TradeDate))
	}
	if err != nil {
		return turnover.DayState{}, fmt.Errorf("storage: LoadTurnoverDay(%s/%s): %w",
			key.AccountID, turnover.FormatDate(key.TradeDate), err)
	}
	return state, nil
}

// nullIfZero 把零值时间折成 SQL NULL（成交时戳可能没有给出）。
//
// 这里不借用 `nullableTime`（它在熔断接管文件里）：本单的代码不得依赖
// 别单尚未提交的辅助函数，否则单独检出本单时编译不过。
func nullIfZero(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
