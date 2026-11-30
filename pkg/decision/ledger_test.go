package decision

// I-V01.P2（E-V01-2）判据：决策账本**只追加**。
//
// 「只追加」在这里是三件事，缺一条都不算账本：
//  1. 类型层没有 Update / Delete（方法集判据）；
//  2. 同一 decision_id 再写一次是错误，而不是覆盖 —— 覆盖会让一条已执行
//     订单的决策依据悄悄换成另一条；
//  3. 读出来的记录是副本：调用方改它不会改到账本里的历史。
//
// 本判据不依赖数据库：`Ledger` 是端口，`MemoryLedger` 是同语义的内存实现；
// Postgres 实现见 pkg/storage/decision_ledger.go（同一接口）。

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustRecord(t *testing.T, id string) DecisionRecord {
	t.Helper()
	rec := validRecord()
	rec.ID = id
	validated, err := NewDecisionRecord(rec)
	require.NoError(t, err)
	return validated
}

func TestLedgerAppendOnly(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("追加后可读回", func(t *testing.T) {
		t.Parallel()
		ledger := NewMemoryLedger()
		rec := mustRecord(t, "dec-100")

		require.NoError(t, ledger.Append(ctx, rec))
		got, ok, err := ledger.Get(ctx, "dec-100")
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, rec.ID, got.ID)
		assert.Equal(t, rec.Hypothesis, got.Hypothesis)
		assert.Equal(t, rec.Input.InfoSetHash, got.Input.InfoSetHash)
		assert.Equal(t, []string{"dec-100"}, ledger.IDs())
	})

	t.Run("同 id 重复追加是冲突而不是覆盖", func(t *testing.T) {
		t.Parallel()
		ledger := NewMemoryLedger()
		require.NoError(t, ledger.Append(ctx, mustRecord(t, "dec-200")))

		second := mustRecord(t, "dec-200")
		second.Hypothesis = "换一条完全不同的假设"
		err := ledger.Append(ctx, second)
		assert.True(t, errors.Is(err, ErrLedgerDuplicate), "重复 id 必须拒绝（%v）", err)

		got, ok, err := ledger.Get(ctx, "dec-200")
		require.NoError(t, err)
		require.True(t, ok)
		assert.NotEqual(t, "换一条完全不同的假设", got.Hypothesis, "历史被覆盖了")
		assert.Len(t, ledger.IDs(), 1, "失败追加不得留下第二条")
	})

	t.Run("未追加的 id 返回缺失", func(t *testing.T) {
		t.Parallel()
		ledger := NewMemoryLedger()
		_, ok, err := ledger.Get(ctx, "dec-404")
		require.NoError(t, err)
		assert.False(t, ok, "不存在必须返回 ok=false，不构造假记录")
	})

	t.Run("非法记录拒绝入账", func(t *testing.T) {
		t.Parallel()
		ledger := NewMemoryLedger()
		broken := validRecord()
		broken.Input.InfoSetHash = ""
		err := ledger.Append(ctx, broken)
		assert.True(t, errors.Is(err, ErrDecisionInvalid), "非法记录必须拒绝（%v）", err)
		assert.Empty(t, ledger.IDs())
	})

	t.Run("读出的记录是副本", func(t *testing.T) {
		t.Parallel()
		ledger := NewMemoryLedger()
		require.NoError(t, ledger.Append(ctx, mustRecord(t, "dec-300")))

		got, ok, err := ledger.Get(ctx, "dec-300")
		require.NoError(t, err)
		require.True(t, ok)
		got.EffectiveParams["lookback"] = 999
		got.EvidenceRefs[0].Key = "tampered"

		again, ok, err := ledger.Get(ctx, "dec-300")
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, 20, again.EffectiveParams["lookback"], "账本里的 map 被外部改动穿透了")
		assert.NotEqual(t, "tampered", again.EvidenceRefs[0].Key, "账本里的切片被外部改动穿透了")
	})

	t.Run("追加顺序可审计", func(t *testing.T) {
		t.Parallel()
		ledger := NewMemoryLedger()
		for _, id := range []string{"dec-a", "dec-b", "dec-c"} {
			require.NoError(t, ledger.Append(ctx, mustRecord(t, id)))
		}
		assert.Equal(t, []string{"dec-a", "dec-b", "dec-c"}, ledger.IDs(),
			"账本必须能按追加顺序回放（审计口径）")
	})

	t.Run("类型层没有改写/删除入口", func(t *testing.T) {
		t.Parallel()
		ptr := reflect.TypeOf((*MemoryLedger)(nil))
		var names []string
		for i := 0; i < ptr.NumMethod(); i++ {
			names = append(names, ptr.Method(i).Name)
		}
		sort.Strings(names)
		assert.Equal(t, []string{"Append", "Get", "IDs"}, names,
			"账本方法集变了：Append/Get/IDs 之外的任何方法都可能让历史被改写或删除")
	})
}
