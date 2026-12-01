package storage

// V-36.P3（E-V36-1）core 腿：熔断接管态的持久化判据。
//
// 两条腿：
//   - 无库的 DDL 形状：两张表必须进迁移序列，状态行的 provenance CHECK 与事件表
//     的只增触发器必须在文本里（否则「无痕解除」会在库层失去最后一道闸）；
//   - 有库的语义（`TEST_DATABASE_DSN`，无库 skip）：trip 幂等、release 必须带
//     操作人/理由、裸 SQL 把 active 改 false 会被 CHECK 拒、事件行不可 UPDATE/DELETE。

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/testenv"
)

func TestBreakerTakeoverDDL(t *testing.T) {
	t.Parallel()

	joined := strings.Join(allMigrationStatements(), "\n")
	for _, want := range []string{
		"quant.risk_breaker_state",
		"quant.risk_breaker_events",
		"risk_breaker_state_provenance",
		"(active AND tripped_at IS NOT NULL AND btrim(tripped_by) <> '')",
		"(NOT active AND last_released_at IS NOT NULL",
		"risk_breaker_events_append_only",
		"EXECUTE FUNCTION quant.risk_breaker_events_reject_mutation()",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("迁移序列缺 %q（Migration 078 没接进 allMigrationStatements？）", want)
		}
	}
}

func newBreakerTakeoverTestStore(t *testing.T) *PostgresStore {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		testenv.SkipNoDB(t)
	}
	store, err := NewPostgresStoreConnected(ctx, dsn)
	if err != nil {
		t.Fatalf("[testdb] TEST_DATABASE_DSN 已设置但连不上（fail-loud）: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `SELECT 1 FROM quant.risk_breaker_state LIMIT 1`); err != nil {
		t.Skipf("quant.risk_breaker_state unavailable (run migrations first): %v", err)
	}
	return store
}

// TestBreakerTakeoverPersistenceSemantics 是接管态持久化的行为判据。
//
// 事件表只增（触发器拒 UPDATE/DELETE），因此本用例**不清理事件行**：作用域带
// 时间戳，每次运行互不干扰；状态行在结束时删除即可。
func TestBreakerTakeoverPersistenceSemantics(t *testing.T) {
	store := newBreakerTakeoverTestStore(t)
	ctx := context.Background()
	scope := fmt.Sprintf("test-breaker-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = store.pool.Exec(cleanupCtx, `DELETE FROM quant.risk_breaker_state WHERE scope = $1`, scope)
	})

	// 从未接管：零值 + nil（不是 error）。
	rec, err := store.LoadBreakerTakeover(ctx, scope)
	require.NoError(t, err)
	assert.False(t, rec.Active)

	observed := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, store.RecordBreakerTrip(ctx, BreakerTripRecord{
		Scope: scope, Actor: "risk:breaker-observer", Reason: "max_drawdown 0.120000 >= 0.100000",
		ObservedAt: observed, Equity: 8.8e6, Drawdown: 0.12, DailyLoss: 0.01,
	}))

	rec, err = store.LoadBreakerTakeover(ctx, scope)
	require.NoError(t, err)
	require.True(t, rec.Active)
	assert.Equal(t, "max_drawdown 0.120000 >= 0.100000", rec.TrippedBy)
	assert.True(t, observed.Equal(rec.TrippedAt), "触发时间必须落库（何时）")

	// 幂等：重复触发不写第二条事件。
	require.NoError(t, store.RecordBreakerTrip(ctx, BreakerTripRecord{
		Scope: scope, Actor: "risk:breaker-observer", Reason: "max_drawdown 0.130000 >= 0.100000",
		ObservedAt: observed.AddDate(0, 0, 1), Equity: 8.7e6, Drawdown: 0.13, DailyLoss: 0.01,
	}))
	var tripEvents int
	require.NoError(t, store.pool.QueryRow(ctx,
		`SELECT count(*) FROM quant.risk_breaker_events WHERE scope = $1`, scope).Scan(&tripEvents))
	assert.Equal(t, 1, tripEvents, "重复触发不是新事实，不得重复写事件")

	// 无操作人 / 无理由的解除一律拒，状态保持接管。
	require.Error(t, store.RecordBreakerRelease(ctx, BreakerReleaseRecord{
		Scope: scope, Actor: " ", Reason: "复盘完成", At: time.Now().UTC(),
	}))
	require.Error(t, store.RecordBreakerRelease(ctx, BreakerReleaseRecord{
		Scope: scope, Actor: "risk-ops", Reason: "", At: time.Now().UTC(),
	}))
	rec, err = store.LoadBreakerTakeover(ctx, scope)
	require.NoError(t, err)
	require.True(t, rec.Active, "拒绝的解除不得改状态")

	// 裸 SQL 把 active 改 false 但不写 provenance ⇒ CHECK 拒绝（无痕解除在库层过不去）。
	_, err = store.pool.Exec(ctx,
		`UPDATE quant.risk_breaker_state SET active = FALSE WHERE scope = $1`, scope)
	require.Error(t, err, "没有解除留痕的状态行不得变成 inactive")
	assert.Contains(t, err.Error(), "risk_breaker_state_provenance")
	rec, err = store.LoadBreakerTakeover(ctx, scope)
	require.NoError(t, err)
	require.True(t, rec.Active, "被 CHECK 拒后状态仍必须是接管")

	// 合规解除：落库成功并留下操作人/理由/时间。
	released := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	require.NoError(t, store.RecordBreakerRelease(ctx, BreakerReleaseRecord{
		Scope: scope, Actor: "risk-ops", Reason: "复盘完成：仓位已降到上限内", At: released,
	}))
	rec, err = store.LoadBreakerTakeover(ctx, scope)
	require.NoError(t, err)
	assert.False(t, rec.Active)
	assert.Equal(t, "risk-ops", rec.ReleasedBy)
	assert.Equal(t, "复盘完成：仓位已降到上限内", rec.ReleaseReason)
	assert.True(t, released.Equal(rec.ReleasedAt))

	// 已解除再解除 ⇒ 拒（不能靠重复解除刷审计）。
	require.Error(t, store.RecordBreakerRelease(ctx, BreakerReleaseRecord{
		Scope: scope, Actor: "risk-ops", Reason: "再来一次", At: time.Now().UTC(),
	}))

	// 事件表只增：UPDATE / DELETE 都被触发器拒绝。
	_, err = store.pool.Exec(ctx,
		`UPDATE quant.risk_breaker_events SET reason = 'rewritten' WHERE scope = $1`, scope)
	require.Error(t, err, "接管审计事件不得被改写")
	_, err = store.pool.Exec(ctx,
		`DELETE FROM quant.risk_breaker_events WHERE scope = $1`, scope)
	require.Error(t, err, "接管审计事件不得被删除")

	var events int
	require.NoError(t, store.pool.QueryRow(ctx,
		`SELECT count(*) FROM quant.risk_breaker_events WHERE scope = $1`, scope).Scan(&events))
	assert.Equal(t, 2, events, "trip + release 各一条")
}
