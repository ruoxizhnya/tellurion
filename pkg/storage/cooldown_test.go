package storage

// E-V35-1 的 core 存储腿（I-V35.P1）：冷静期状态与只增审计的库层判据。
//
// 两条腿：
//   - 无库的 DDL 形状：Migration 080 必须进迁移序列；状态行 provenance CHECK 与
//     事件表的只增触发器必须在文本里（「无痕解除」在库层就过不去）；
//   - 有库的语义（`TEST_DATABASE_DSN`，无库 skip）：触发续期取较大解冻日、
//     裸 SQL 取消冷却被 CHECK 拒、事件行不可 UPDATE/DELETE、到期与放行分 kind。

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
	"tellurion/pkg/testenv"
)

func TestCooldownDDL(t *testing.T) {
	t.Parallel()

	joined := strings.Join(allMigrationStatements(), "\n")
	for _, want := range []string{
		"quant.risk_cooldown_state",
		"quant.risk_cooldown_events",
		"risk_cooldown_state_provenance",
		"(active AND triggered_at IS NOT NULL",
		"(NOT active AND last_released_at IS NOT NULL",
		"last_release_kind IN ('release', 'expired')",
		"risk_cooldown_events_append_only",
		"EXECUTE FUNCTION quant.risk_cooldown_events_reject_mutation()",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("迁移序列缺 %q（Migration 080 没接进 allMigrationStatements？）", want)
		}
	}
}

func newCooldownTestStore(t *testing.T) *PostgresStore {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		// 缺 DSN **默认红**：这条用例问的是「库层的 provenance CHECK 与只增触发器
		// 能不能挡住无痕解除」。SKIP 只能说明「没验」，不能让 `ok tellurion/pkg/storage`
		// 看起来像验过了（今晚踩过的坑）。无库环境必须显式放行，且放行时打印横幅。
		if os.Getenv("SKIP_DB_TESTS") == "1" {
			fmt.Fprintln(os.Stderr, "[testdb] 本套件未验证任何数据库语义：TestCooldownPersistenceSemantics 因 SKIP_DB_TESTS=1 被跳过（TEST_DATABASE_DSN 未设置）—— 这是「没跑」，不是「通过」。")
			t.Skip("SKIP_DB_TESTS=1：显式放行；本套件未验证任何数据库语义")
		}
		t.Fatalf("[testdb] 本套件未验证任何数据库语义：TEST_DATABASE_DSN 未设置。" +
			"这条用例钉的是冷静期的库层留痕（状态行 provenance CHECK、只增事件、续期取较大解冻日），" +
			"跳过等于没验。无库环境请显式设 SKIP_DB_TESTS=1（会打印「未验证」横幅）。")
	}
	store, err := NewPostgresStoreConnected(ctx, dsn)
	if err != nil {
		t.Fatalf("[testdb] TEST_DATABASE_DSN 已设置但连不上（fail-loud）: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `SELECT 1 FROM quant.risk_cooldown_state LIMIT 1`); err != nil {
		t.Fatalf("[testdb] 本套件未验证任何数据库语义：quant.risk_cooldown_state 不可用（先跑迁移 080）: %v", err)
	}
	return store
}

// TestCooldownPersistenceSemantics 是库层的行为判据。
//
// 事件表只增，因此不清理事件行：scope 带时间戳，各次运行互不干扰。
func TestCooldownPersistenceSemantics(t *testing.T) {
	store := newCooldownTestStore(t)
	ctx := context.Background()
	scope := fmt.Sprintf("test-cooldown-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = store.pool.Exec(cleanupCtx, `DELETE FROM quant.risk_cooldown_state WHERE scope = $1`, scope)
	})

	// 从未触发：空结果 + nil（不是 error）。
	records, err := store.LoadCooldowns(ctx, scope)
	require.NoError(t, err)
	assert.Empty(t, records)

	day1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	until1 := day1.AddDate(0, 0, 3)
	require.NoError(t, store.RecordCooldownTrigger(ctx, risk.CooldownTriggerEvent{
		Scope: scope, Key: "600000.SH", Actor: risk.CooldownTriggerActor,
		Reason:     "窗口[11-27,12-01] 3 笔已实现合计 -40000.00 元 = 400.00 bps（阈值 300.00 bps）",
		ObservedAt: day1, TradingDay: day1, UntilTradingDay: until1,
		LossBps: 400, ThresholdBps: 300, Samples: 3, PolicyVersion: "cooldown-loss-window-v1",
	}))

	records, err = store.LoadCooldowns(ctx, scope)
	require.NoError(t, err)
	require.Len(t, records, 1)
	rec := records[0]
	require.True(t, rec.Active)
	assert.Equal(t, "600000.SH", rec.Key)
	assert.Equal(t, 400.0, rec.LossBps)
	assert.Equal(t, 3, rec.Samples)
	assert.Equal(t, "cooldown-loss-window-v1", rec.PolicyVersion)
	assert.True(t, until1.Equal(rec.UntilTradingDay), "解冻日必须落库（重启后靠它算剩余窗口）")
	assert.NotEmpty(t, rec.TriggerReason, "触发理由必须落库")

	// 冷却中再次触发：续期取较大解冻日，并再写一条事件（又一次亏损是新事实）。
	until2 := day1.AddDate(0, 0, 5)
	require.NoError(t, store.RecordCooldownTrigger(ctx, risk.CooldownTriggerEvent{
		Scope: scope, Key: "600000.SH", Actor: risk.CooldownTriggerActor,
		Reason:     "窗口[11-28,12-02] 4 笔已实现合计 -50000.00 元 = 500.00 bps（阈值 300.00 bps）",
		ObservedAt: day1.AddDate(0, 0, 1), TradingDay: day1.AddDate(0, 0, 1), UntilTradingDay: until2,
		LossBps: 500, ThresholdBps: 300, Samples: 4, PolicyVersion: "cooldown-loss-window-v1",
	}))
	records, err = store.LoadCooldowns(ctx, scope)
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.True(t, until2.Equal(records[0].UntilTradingDay), "续期只能延长，取较大解冻日")

	var triggerEvents int
	require.NoError(t, store.pool.QueryRow(ctx,
		`SELECT count(*) FROM quant.risk_cooldown_events WHERE scope = $1 AND event = 'trigger'`, scope).Scan(&triggerEvents))
	assert.Equal(t, 2, triggerEvents, "再次越线是新事实，必须各留一条")

	// 无操作人 / 无理由的解除一律拒，状态保持冷却。
	require.Error(t, store.RecordCooldownRelease(ctx, risk.CooldownReleaseEvent{
		Scope: scope, Key: "600000.SH", Actor: " ", Reason: "复核放行", Kind: risk.CooldownReleaseManual,
		At: time.Now().UTC(),
	}))
	require.Error(t, store.RecordCooldownRelease(ctx, risk.CooldownReleaseEvent{
		Scope: scope, Key: "600000.SH", Actor: "risk-ops", Reason: "", Kind: risk.CooldownReleaseManual,
		At: time.Now().UTC(),
	}))
	require.Error(t, store.RecordCooldownRelease(ctx, risk.CooldownReleaseEvent{
		Scope: scope, Key: "no-such-key", Actor: "risk-ops", Reason: "x", Kind: risk.CooldownReleaseManual,
		At: time.Now().UTC(),
	}))
	records, err = store.LoadCooldowns(ctx, scope)
	require.NoError(t, err)
	require.True(t, records[0].Active, "被拒的解除不得改状态")

	// 裸 SQL 把 active 改 false 但不写 provenance ⇒ CHECK 拒绝（无痕解除在库层过不去）。
	_, err = store.pool.Exec(ctx,
		`UPDATE quant.risk_cooldown_state SET active = FALSE WHERE scope = $1`, scope)
	require.Error(t, err, "没有解除留痕的状态行不得变成 inactive")
	assert.Contains(t, err.Error(), "risk_cooldown_state_provenance")

	// 合规解除：人工放行，kind=release。
	released := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	require.NoError(t, store.RecordCooldownRelease(ctx, risk.CooldownReleaseEvent{
		Scope: scope, Key: "600000.SH", Actor: "risk-ops", Reason: "复核：止损参数已修正",
		Kind: risk.CooldownReleaseManual, At: released,
	}))
	records, err = store.LoadCooldowns(ctx, scope)
	require.NoError(t, err)
	assert.False(t, records[0].Active)
	assert.Equal(t, "risk-ops", records[0].LastReleasedBy)
	assert.Equal(t, risk.CooldownReleaseManual, records[0].LastReleaseKind)

	// 事件表只增：UPDATE / DELETE 都被触发器拒绝。
	_, err = store.pool.Exec(ctx,
		`UPDATE quant.risk_cooldown_events SET reason = '改一下' WHERE scope = $1`, scope)
	require.Error(t, err, "冷静期事件不得被改写")
	_, err = store.pool.Exec(ctx,
		`DELETE FROM quant.risk_cooldown_events WHERE scope = $1`, scope)
	require.Error(t, err, "冷静期事件不得被删除")
}
