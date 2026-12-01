package risk

// V-36.P3（E-V36-1）：熔断接管态的持久化与读面判据。
//
// 三条要治的失败形态（每条都能红）：
//  1. 重启即解封：持久化记录是 active，但新进程当未接管；
//  2. 读不到当未接管：存储读失败被折成 clear；
//  3. 解除无痕：内存解封而库里仍是接管，或解除不写操作人/理由/事件。
//
// 判据：`go test ./pkg/risk -run TestBreakerTakeover`。

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeTakeoverStore 是内存版 TakeoverStore：可注入读/写失败，便于把三条失败
// 形态各钉一个用例。
type fakeTakeoverStore struct {
	rec        TakeoverRecord
	has        bool
	trips      []TakeoverTrip
	rel        []TakeoverRelease
	loadErr    error
	tripErr    error
	releaseErr error
}

func (f *fakeTakeoverStore) LoadBreakerTakeover(_ context.Context, scope string) (TakeoverRecord, error) {
	if f.loadErr != nil {
		return TakeoverRecord{}, f.loadErr
	}
	if !f.has {
		return TakeoverRecord{Scope: scope}, nil
	}
	return f.rec, nil
}

func (f *fakeTakeoverStore) RecordBreakerTrip(_ context.Context, trip TakeoverTrip) error {
	if f.tripErr != nil {
		return f.tripErr
	}
	f.trips = append(f.trips, trip)
	f.has = true
	f.rec = TakeoverRecord{
		Scope:         trip.Scope,
		Active:        true,
		TrippedAt:     trip.ObservedAt,
		TrippedBy:     trip.TrippedBy,
		ReleasedAt:    f.rec.ReleasedAt,
		ReleasedBy:    f.rec.ReleasedBy,
		ReleaseReason: f.rec.ReleaseReason,
	}
	return nil
}

func (f *fakeTakeoverStore) RecordBreakerRelease(_ context.Context, rel TakeoverRelease) error {
	if f.releaseErr != nil {
		return f.releaseErr
	}
	if !f.has || !f.rec.Active {
		return fmt.Errorf("fake store: 当前不在接管态")
	}
	f.rel = append(f.rel, rel)
	f.rec.Active = false
	f.rec.ReleasedAt = rel.At
	f.rec.ReleasedBy = rel.Actor
	f.rec.ReleaseReason = rel.Reason
	return nil
}

// adjudicableConfig 两个维度都登记，用于「判过没超限」的基线。
func adjudicableConfig() BreakerConfig {
	return BreakerConfig{MaxDrawdown: f64(0.1), DailyLossLimit: f64(0.05)}
}

func TestBreakerTakeoverSurvivesRestart(t *testing.T) {
	t.Parallel()

	store := &fakeTakeoverStore{}
	first, err := NewBreakerState(adjudicableConfig())
	require.NoError(t, err)
	require.NoError(t, first.AttachTakeoverStore(store, TakeoverScopeDefault))
	require.NoError(t, first.LoadTakeover(context.Background()))
	require.False(t, first.Tripped(), "库里没有记录 = 从未接管")

	require.NoError(t, first.Observe(BreakerInput{
		Date: takeoverDay, Equity: 8.8e6, Drawdown: 0.12, DailyLoss: 0.01,
	}))
	require.True(t, first.Tripped())
	require.Len(t, store.trips, 1, "触发必须落库")

	// 「重启」：全新状态机，唯一输入是持久化存储。
	restarted, err := NewBreakerState(adjudicableConfig())
	require.NoError(t, err)
	require.NoError(t, restarted.AttachTakeoverStore(store, TakeoverScopeDefault))
	require.NoError(t, restarted.LoadTakeover(context.Background()))

	require.True(t, restarted.Tripped(), "重启后必须知道自己仍在接管态")
	assert.Equal(t, TakeoverActive, restarted.Takeover().Status)
	err = restarted.CheckOpen()
	require.Error(t, err, "接管态跨重启仍然拦开仓")
	assert.Contains(t, err.Error(), "熔断接管中")
}

func TestBreakerTakeoverUnreadableIsNotClear(t *testing.T) {
	t.Parallel()

	store := &fakeTakeoverStore{loadErr: errors.New("db unreachable")}
	breaker, err := NewBreakerState(adjudicableConfig())
	require.NoError(t, err)
	require.NoError(t, breaker.AttachTakeoverStore(store, TakeoverScopeDefault))

	err = breaker.LoadTakeover(context.Background())
	require.Error(t, err, "读失败必须外抛，不得静默")
	assert.Equal(t, TakeoverUnknown, breaker.Takeover().Status,
		"读不到 ≠ clear（这是本单的核心失败形态）")

	err = breaker.CheckOpen()
	require.Error(t, err, "未知接管状态必须拒绝新开仓")
	assert.Contains(t, err.Error(), "不可读")

	// 视图也不得给出 active=false：Status 是 unknown，Active 只在已知时可信。
	assert.False(t, breaker.Takeover().Active)
}

func TestBreakerTakeoverReleaseRequiresProvenanceAndDurability(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := &fakeTakeoverStore{}
	breaker, err := NewBreakerState(adjudicableConfig())
	require.NoError(t, err)
	require.NoError(t, breaker.AttachTakeoverStore(store, TakeoverScopeDefault))
	require.NoError(t, breaker.LoadTakeover(ctx))
	require.NoError(t, breaker.Observe(BreakerInput{
		Date: takeoverDay, Equity: 9e6, Drawdown: 0.11, DailyLoss: 0.01,
	}))
	require.True(t, breaker.Tripped())

	// ① 旧的 Release 在挂存储后必须拒绝：不允许无痕解除。
	err = breaker.Release("复盘完成")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ReleaseBy")
	require.True(t, breaker.Tripped(), "拒绝之后接管态不变")

	// ② 缺操作人 / 缺理由都拒。
	require.Error(t, breaker.ReleaseBy(ctx, " ", "复盘完成"))
	require.Error(t, breaker.ReleaseBy(ctx, "risk-ops", "  "))
	require.True(t, breaker.Tripped())

	// ③ 落库失败 ⇒ 不解封（不做内存单边解除）。
	store.releaseErr = errors.New("db write failed")
	err = breaker.ReleaseBy(ctx, "risk-ops", "复盘完成：仓位已降到上限内")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "未落库")
	require.True(t, breaker.Tripped())
	assert.Equal(t, TakeoverActive, breaker.Takeover().Status)

	// ④ 落库成功才生效，且事件带操作人/理由。
	store.releaseErr = nil
	require.NoError(t, breaker.ReleaseBy(ctx, "risk-ops", "复盘完成：仓位已降到上限内"))
	require.False(t, breaker.Tripped())
	require.Len(t, store.rel, 1)
	assert.Equal(t, "risk-ops", store.rel[0].Actor)
	assert.Equal(t, "复盘完成：仓位已降到上限内", store.rel[0].Reason)
	assert.False(t, store.rel[0].At.IsZero(), "解除时间必须落库（何时）")
	assert.Equal(t, TakeoverClear, breaker.Takeover().Status)

	// ⑤ 重启后读回的是「已解除」而不是接管态。
	restarted, err := NewBreakerState(adjudicableConfig())
	require.NoError(t, err)
	require.NoError(t, restarted.AttachTakeoverStore(store, TakeoverScopeDefault))
	require.NoError(t, restarted.LoadTakeover(ctx))
	require.False(t, restarted.Tripped())
	assert.Equal(t, "risk-ops", restarted.Takeover().ReleasedBy)
}

func TestBreakerTakeoverTripPersistenceFailureKeepsTakeover(t *testing.T) {
	t.Parallel()

	store := &fakeTakeoverStore{tripErr: errors.New("db write failed")}
	breaker, err := NewBreakerState(adjudicableConfig())
	require.NoError(t, err)
	require.NoError(t, breaker.AttachTakeoverStore(store, TakeoverScopeDefault))
	require.NoError(t, breaker.LoadTakeover(context.Background()))

	err = breaker.Observe(BreakerInput{
		Date: takeoverDay, Equity: 8.8e6, Drawdown: 0.12, DailyLoss: 0.01,
	})
	require.Error(t, err, "触发未落库必须响亮")
	assert.Contains(t, err.Error(), "未落库")
	require.True(t, breaker.Tripped(), "落库失败也不能把自己当成未触发")
	require.Error(t, breaker.CheckOpen())
}

func TestBreakerConfigTriState(t *testing.T) {
	t.Parallel()

	t.Run("全未登记且无关闭开关 ⇒ 不允许装配", func(t *testing.T) {
		_, err := NewBreakerState(BreakerConfig{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "未登记")
	})

	t.Run("显式 0 非法（0 不是关闭）", func(t *testing.T) {
		_, err := NewBreakerState(BreakerConfig{MaxDrawdown: f64(0), DisableDailyLoss: true})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "显式 0")
	})

	t.Run("登记值与关闭开关互斥", func(t *testing.T) {
		_, err := NewBreakerState(BreakerConfig{MaxDrawdown: f64(0.1), DisableMaxLoss: true})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "三态只能取其一")
	})

	t.Run("显式关闭是独立开关：不得借 0 表达", func(t *testing.T) {
		breaker, err := NewBreakerState(BreakerConfig{
			MaxDrawdown: f64(0.1), DisableDailyLoss: true,
		})
		require.NoError(t, err)
		require.NoError(t, breaker.CheckOpen(), "日亏被显式关闭、回撤判过未超限 ⇒ 通过")
	})

	t.Run("未登记的维度不可判：不是「没超限」", func(t *testing.T) {
		breaker, err := NewBreakerState(BreakerConfig{MaxDrawdown: f64(0.1)})
		require.NoError(t, err)
		err = breaker.CheckOpen()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "不可判")
		assert.Contains(t, err.Error(), "daily_loss")
	})

	t.Run("未登记维度不参与观测比较，但整门仍不可判", func(t *testing.T) {
		breaker, err := NewBreakerState(BreakerConfig{MaxDrawdown: f64(0.1)})
		require.NoError(t, err)
		require.NoError(t, breaker.Observe(BreakerInput{
			Date: takeoverDay, Equity: 1e7, Drawdown: 0.01, DailyLoss: 0.9,
		}))
		require.False(t, breaker.Tripped(), "日亏未登记 ⇒ 不能用它触发")
		require.Error(t, breaker.CheckOpen())
	})
}
