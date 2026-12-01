package champion

// I-V44.P6 / E-V44-3 的持久腿判据（真库）。
//
// 每条用例钉一个失败面：
//  1. **冻结落库、重连仍冻结**：在一个连接池上冻结，关掉后新开连接池（等价于
//     新进程）重放同一份日志，状态仍是冻结；重复冻结仍被拒；
//  2. **篡改一行 hash ⇒ 读取报错**：链校验失败必须是错误，不能是「未冻结」；
//  3. **追加一条无审计解冻 ⇒ 读取报错**：哈希链自洽但状态机不自洽，同样不可判定。
//
// 真库上的删除/篡改走「临时禁用用户触发器」——这正是攻破只追加约束的方式，
// 用来证明哈希链能把它检出来，而不是假设「没人会改库」。

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"tellurion/pkg/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.RunWithDBSummary(m)) }

func TestPGFreezeStore(t *testing.T) {
	ctx := context.Background()
	if testenv.DatabaseDSN() == "" {
		testenv.SkipNoDB(t)
		return
	}
	pool := testenv.OpenPoolForTest(t)
	require.NoError(t, EnsureFreezeLogSchema(ctx, pool))

	reset := func() {
		_, err := pool.Exec(ctx, `ALTER TABLE champion.v1_freeze_log DISABLE TRIGGER USER`)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `DELETE FROM champion.v1_freeze_log`)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `ALTER TABLE champion.v1_freeze_log ENABLE TRIGGER USER`)
		require.NoError(t, err)
	}
	reset()
	t.Cleanup(reset)

	strategyID := "builtin:momentum@v1"
	record := FreezeRecord{
		StrategyID:   strategyID,
		IdentityHash: "sha256:" + strings.Repeat("a", 64),
		Actor:        "risk-owner@ops",
		Reason:       "V1 五要素验收完成，冻结为唯一权威",
		Reference:    "evidence:E-V44-3/freeze-pg-001",
		At:           time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
	}

	t.Run("冻结落库后重连仍是冻结", func(t *testing.T) {
		reset()
		first := testenv.OpenPoolForTest(t)
		store, err := NewPGFreezeStore(first)
		require.NoError(t, err)
		gate, err := NewV1Freeze(store)
		require.NoError(t, err)
		require.NoError(t, gate.Freeze(ctx, record))

		// 断开连接、重新开池 = 新进程读同一份日志。
		first.Close()
		freshPool := testenv.OpenPoolForTest(t)
		freshStore, err := NewPGFreezeStore(freshPool)
		require.NoError(t, err)
		freshGate, err := NewV1Freeze(freshStore)
		require.NoError(t, err)

		frozen, err := freshGate.Frozen(ctx)
		require.NoError(t, err)
		require.True(t, frozen, "重连后用同一份日志重建必须仍是冻结")

		state, err := freshGate.State(ctx)
		require.NoError(t, err)
		require.Equal(t, strategyID, state.StrategyID)
		require.Equal(t, record.Actor, state.Actor)
		require.Equal(t, record.Reason, state.Reason)

		// 重放出来的状态要能约束写入：重复冻结仍被拒。
		again := freshGate.Freeze(ctx, record)
		require.Error(t, again)
		require.True(t, errors.Is(again, ErrAlreadyFrozen), "实际 %v", again)
	})

	t.Run("篡改一行 hash，读取报错", func(t *testing.T) {
		reset()
		store, err := NewPGFreezeStore(pool)
		require.NoError(t, err)
		gate, err := NewV1Freeze(store)
		require.NoError(t, err)
		require.NoError(t, gate.Freeze(ctx, record))

		_, err = pool.Exec(ctx, `ALTER TABLE champion.v1_freeze_log DISABLE TRIGGER USER`)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `UPDATE champion.v1_freeze_log SET row_hash = $1 WHERE seq = 1`,
			"sha256:"+strings.Repeat("f", 64))
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `ALTER TABLE champion.v1_freeze_log ENABLE TRIGGER USER`)
		require.NoError(t, err)

		_, err = store.Events(ctx)
		require.Error(t, err, "篡改 row_hash 后读日志必须报错")
		require.True(t, errors.Is(err, ErrFreezeChainBroken), "应报链断裂，实际 %v", err)

		frozen, err := gate.Frozen(ctx)
		require.Error(t, err, "链断时冻结状态不可判定，必须报错")
		require.False(t, frozen)
		require.True(t, errors.Is(err, ErrFreezeStoreMissing), "不得降级成「正常未冻结」，实际 %v", err)
	})

	t.Run("追加无审计解冻，读取报错", func(t *testing.T) {
		reset()
		store, err := NewPGFreezeStore(pool)
		require.NoError(t, err)
		gate, err := NewV1Freeze(store)
		require.NoError(t, err)
		require.NoError(t, gate.Freeze(ctx, record))

		// 手工追加一条链上自洽、但缺审计的解冻行（模拟绕过 API 直接写库）。
		var headSeq int64
		var headHash string
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT seq, row_hash FROM champion.v1_freeze_log ORDER BY seq DESC LIMIT 1`).
			Scan(&headSeq, &headHash))
		unfreeze := FreezeEvent{
			Kind:         FreezeEventUnfreeze,
			StrategyID:   strategyID,
			IdentityHash: record.IdentityHash,
			Actor:        "ops@oncall",
			Reason:       "", // 无审计：读路径必须拒绝
			Reference:    "",
			At:           record.At.Add(time.Hour),
		}
		seq := headSeq + 1
		_, err = pool.Exec(ctx,
			`INSERT INTO champion.v1_freeze_log
			 (seq, kind, strategy_id, identity_hash, actor, reason, reference, at, prev_hash, row_hash)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			seq, string(unfreeze.Kind), unfreeze.StrategyID, unfreeze.IdentityHash,
			unfreeze.Actor, unfreeze.Reason, unfreeze.Reference, unfreeze.At,
			headHash, freezeRowDigest(seq, headHash, unfreeze))
		require.NoError(t, err)

		// 链本身是通的（哈希正确）——被拒的原因必须是「无审计解冻」。
		events, err := store.Events(ctx)
		require.NoError(t, err, "哈希链应自洽")
		require.Len(t, events, 2)

		frozen, err := gate.Frozen(ctx)
		require.Error(t, err, "无审计解冻必须让状态不可判定")
		require.False(t, frozen)
		require.True(t, errors.Is(err, ErrFreezeInvalid), "应报日志不自洽，实际 %v", err)
		require.Contains(t, err.Error(), "解冻", "错误原因必须指向解冻审计，而不是笼统的读取失败")
	})
}
