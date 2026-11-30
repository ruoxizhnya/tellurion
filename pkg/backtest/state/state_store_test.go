package state

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// CORE-V2-P2A-A 的包级覆盖率补齐：LRU / Noop 两个 StateStore 此前没有任何
// 用例（`pkg/backtest` 侧只用了默认构造，没钉驱逐与删除语义）。
//
// 这不是为了刷数字：P2a 的读面依赖「内存态没有这次 run」这一分支
// （`GetBacktestMonitorReport` 返回 stateFound=false），而它正是 LRU 驱逐 /
// Delete 之后的状态 —— 那两条路径必须真的会长这样。

func TestLRUStateStore_EvictsLeastRecentlyUsed(t *testing.T) {
	store := NewLRUStateStore(2)
	require.Equal(t, 2, store.Capacity())

	store.Put("a", &BacktestState{ID: "a"})
	store.Put("b", &BacktestState{ID: "b"})
	// 触达 a ⇒ b 成为 LRU。
	_, ok := store.Get("a")
	require.True(t, ok)

	store.Put("c", &BacktestState{ID: "c"})
	require.Equal(t, 2, store.Len())

	_, ok = store.Get("b")
	require.False(t, ok, "容量满时淘汰最久未使用的条目")
	_, ok = store.Get("a")
	require.True(t, ok, "被触达过的条目不该先被淘汰")
	_, ok = store.Get("c")
	require.True(t, ok)
}

func TestLRUStateStore_PutOverwritesAndPromotes(t *testing.T) {
	store := NewLRUStateStore(2)
	first := &BacktestState{ID: "a"}
	store.Put("a", first)
	store.Put("b", &BacktestState{ID: "b"})

	replacement := &BacktestState{ID: "a"}
	store.Put("a", replacement)

	got, ok := store.Get("a")
	require.True(t, ok)
	require.Same(t, replacement, got, "同 id 覆盖必须换成新指针")
	require.Equal(t, 2, store.Len(), "覆盖不得增加条目数")
}

func TestLRUStateStore_DeleteAndEvict(t *testing.T) {
	store := NewLRUStateStore(5)
	for _, id := range []string{"a", "b", "c", "d"} {
		store.Put(id, &BacktestState{ID: id})
	}

	store.Delete("a")
	require.Equal(t, 3, store.Len())
	store.Delete("missing") // no-op
	require.Equal(t, 3, store.Len())

	evicted := store.Evict(1)
	require.Equal(t, 2, evicted)
	require.Equal(t, 1, store.Len())

	require.Equal(t, 1, store.Evict(0), "Evict(0) 清空剩余条目")
	require.Equal(t, 0, store.Len())
}

// 名字叫 Noop，但实测语义是「无界存储 + 永不自动驱逐」（见 state_store.go 的
// NewNoopStateStore 注释：returns an unbounded StateStore）。用例按**实际行为**
// 钉，避免被名字误导成「什么都不存」。
func TestNoopStateStore_RetainsButNeverAutomaticallyEvicts(t *testing.T) {
	store := NewNoopStateStore()
	store.Put("a", &BacktestState{ID: "a"})

	_, ok := store.Get("a")
	require.True(t, ok)
	require.Equal(t, 1, store.Len())

	require.Equal(t, 0, store.Evict(10), "Evict(N>0) 是 no-op")
	require.Equal(t, 1, store.Len())

	require.Equal(t, 1, store.Evict(0), "Evict(0) 清空并返回被清数量")
	require.Equal(t, 0, store.Len())

	store.Delete("a") // no-op，不得 panic
}

func TestUnboundedLRUStateStore_KeepsEverything(t *testing.T) {
	store := NewLRUStateStore(0)
	for _, id := range []string{"a", "b", "c"} {
		store.Put(id, &BacktestState{ID: id})
	}
	require.Equal(t, 3, store.Len(), "capacity<=0 表示不驱逐")
}
