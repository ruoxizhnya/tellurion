package wiring

// V-36.P3（E-V36-1）：把 core 的存储层适配成 `risk.TakeoverStore`。
//
// 端口开在消费侧（`pkg/risk`），实现侧是 `pkg/storage`：`pkg/storage` 不 import
// `pkg/risk`（裁决库与存储层各自独立），本文件是唯一的翻译层。与
// `risk_events.go` 的 AlertOutbox 同一取向。

import (
	"context"
	"fmt"

	"tellurion/pkg/risk"
	"tellurion/pkg/storage"
)

// BreakerTakeoverStore 是 `risk.TakeoverStore` 的 PG 实现。
type BreakerTakeoverStore struct {
	store *storage.PostgresStore
}

// NewBreakerTakeoverStore 构造适配器。store 为 nil 时保留对象但所有方法都会
// 返回 error —— 装配层用它表达「未接线」，而不是让读面误判成「未接管」。
func NewBreakerTakeoverStore(store *storage.PostgresStore) *BreakerTakeoverStore {
	return &BreakerTakeoverStore{store: store}
}

// LoadBreakerTakeover 实现 risk.TakeoverStore。
func (a *BreakerTakeoverStore) LoadBreakerTakeover(ctx context.Context, scope string) (risk.TakeoverRecord, error) {
	if a == nil || a.store == nil {
		return risk.TakeoverRecord{}, fmt.Errorf("breaker takeover: postgres store 未装配")
	}
	rec, err := a.store.LoadBreakerTakeover(ctx, scope)
	if err != nil {
		return risk.TakeoverRecord{}, err
	}
	return risk.TakeoverRecord{
		Scope:         rec.Scope,
		Active:        rec.Active,
		TrippedAt:     rec.TrippedAt,
		TrippedBy:     rec.TrippedBy,
		ReleasedAt:    rec.ReleasedAt,
		ReleasedBy:    rec.ReleasedBy,
		ReleaseReason: rec.ReleaseReason,
	}, nil
}

// RecordBreakerTrip 实现 risk.TakeoverStore。
func (a *BreakerTakeoverStore) RecordBreakerTrip(ctx context.Context, trip risk.TakeoverTrip) error {
	if a == nil || a.store == nil {
		return fmt.Errorf("breaker takeover: postgres store 未装配")
	}
	return a.store.RecordBreakerTrip(ctx, storage.BreakerTripRecord{
		Scope:      trip.Scope,
		Actor:      risk.SystemTakeoverActor,
		Reason:     trip.TrippedBy,
		ObservedAt: trip.ObservedAt,
		Equity:     trip.Input.Equity,
		Drawdown:   trip.Input.Drawdown,
		DailyLoss:  trip.Input.DailyLoss,
	})
}

// RecordBreakerRelease 实现 risk.TakeoverStore。
func (a *BreakerTakeoverStore) RecordBreakerRelease(ctx context.Context, release risk.TakeoverRelease) error {
	if a == nil || a.store == nil {
		return fmt.Errorf("breaker takeover: postgres store 未装配")
	}
	return a.store.RecordBreakerRelease(ctx, storage.BreakerReleaseRecord{
		Scope:  release.Scope,
		Actor:  release.Actor,
		Reason: release.Reason,
		At:     release.At,
	})
}

var _ risk.TakeoverStore = (*BreakerTakeoverStore)(nil)
