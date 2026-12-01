package risk

// E-V35-1 的**持久化与读面**判据（I-V35.P1）。
//
// 四刀对着四件事：
//   - 重启后冷却丢失 ⇒ 红（`Restore` 后 `CheckOpen` 必须拒绝）；
//   - 触发不留痕 ⇒ 红（触发必须落库并带 actor/reason/bps）；
//   - 解除无痕 ⇒ 红（空操作人/空理由拒绝；落库失败不改内存）；
//   - 冷却期内仍放行开仓 ⇒ 红（`CheckOpen` 与读面必须一致地报 active）。

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

// fakeCooldownStore 是可控的持久化替身：记录事件、可注入失败。
type fakeCooldownStore struct {
	records     map[string]CooldownRecord
	trigEvents  []CooldownTriggerEvent
	relEvents   []CooldownReleaseEvent
	failLoad    error
	failTrigger error
	failRelease error
}

func newFakeCooldownStore() *fakeCooldownStore {
	return &fakeCooldownStore{records: map[string]CooldownRecord{}}
}

func (f *fakeCooldownStore) LoadCooldowns(_ context.Context, scope string) ([]CooldownRecord, error) {
	if f.failLoad != nil {
		return nil, f.failLoad
	}
	out := make([]CooldownRecord, 0, len(f.records))
	for _, rec := range f.records {
		if rec.Scope == scope {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (f *fakeCooldownStore) RecordCooldownTrigger(_ context.Context, ev CooldownTriggerEvent) error {
	if f.failTrigger != nil {
		return f.failTrigger
	}
	f.trigEvents = append(f.trigEvents, ev)
	f.records[ev.Scope+"/"+ev.Key] = CooldownRecord{
		Scope:           ev.Scope,
		Key:             ev.Key,
		Active:          true,
		TriggeredAt:     ev.ObservedAt,
		TriggerReason:   ev.Reason,
		UntilTradingDay: ev.UntilTradingDay,
		LossBps:         ev.LossBps,
		ThresholdBps:    ev.ThresholdBps,
		Samples:         ev.Samples,
		PolicyVersion:   ev.PolicyVersion,
	}
	return nil
}

func (f *fakeCooldownStore) RecordCooldownRelease(_ context.Context, ev CooldownReleaseEvent) error {
	if f.failRelease != nil {
		return f.failRelease
	}
	f.relEvents = append(f.relEvents, ev)
	rec := f.records[ev.Scope+"/"+ev.Key]
	rec.Active = false
	rec.LastReleasedAt = ev.At
	rec.LastReleasedBy = ev.Actor
	rec.LastReleaseReason = ev.Reason
	rec.LastReleaseKind = ev.Kind
	f.records[ev.Scope+"/"+ev.Key] = rec
	return nil
}

const (
	cooldownTestScope = "account:test"
	cooldownTestKey   = "600000.SH"
)

var (
	cooldownTestAsOf  = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cooldownTestToday = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
)

func newTestPersistentCooldown(t *testing.T, store CooldownStore) *PersistentCooldown {
	t.Helper()
	state, err := NewCooldownState(CooldownConfig{Scope: CooldownScopeSymbol, Window: 3})
	if err != nil {
		t.Fatalf("NewCooldownState: %v", err)
	}
	pc, err := NewPersistentCooldown(state, store, cooldownTestScope, testCooldownPolicy())
	if err != nil {
		t.Fatalf("NewPersistentCooldown: %v", err)
	}
	return pc
}

// bigLossFills 是一笔越线的已实现亏损（4% 权益 > 3% 阈值）。
func bigLossFills() []RealizedPnL {
	return []RealizedPnL{{Key: cooldownTestKey, Day: cooldownTestAsOf, PnL: -40_000, Reason: "stop_loss"}}
}

// TestCooldownPersistence 钉住触发/恢复/解除/读面四项留痕纪律。
func TestCooldownPersistence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("触发：判据越线后落库并立刻挡住开仓", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		pc := newTestPersistentCooldown(t, store)

		decision, err := pc.TriggerIfWarranted(ctx, cooldownTestKey, bigLossFills(), cooldownTestAsOf, 1_000_000)
		if err != nil {
			t.Fatalf("TriggerIfWarranted: %v", err)
		}
		if !decision.Trigger {
			t.Fatalf("应触发：%s", decision.Reason)
		}
		if len(store.trigEvents) != 1 {
			t.Fatalf("触发必须落一条事件，得到 %d 条", len(store.trigEvents))
		}
		event := store.trigEvents[0]
		if event.Actor != CooldownTriggerActor {
			t.Fatalf("事件必须带记录人 %q，得到 %q", CooldownTriggerActor, event.Actor)
		}
		if !strings.Contains(event.Reason, "bps") || event.PolicyVersion == "" {
			t.Fatalf("事件必须带判据取证（bps + 版本）：%+v", event)
		}
		if want := cooldownTestAsOf.AddDate(0, 0, 3); !event.UntilTradingDay.Equal(want) {
			t.Fatalf("解冻日 = %s，期望 %s", event.UntilTradingDay, want)
		}
		if err := pc.State().CheckOpen(cooldownTestKey); err == nil {
			t.Fatal("冷却期内必须拒绝开仓")
		}
	})

	t.Run("未越线：不落库、不冷却", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		pc := newTestPersistentCooldown(t, store)

		small := []RealizedPnL{{Key: cooldownTestKey, Day: cooldownTestAsOf, PnL: -1_000}}
		decision, err := pc.TriggerIfWarranted(ctx, cooldownTestKey, small, cooldownTestAsOf, 1_000_000)
		if err != nil {
			t.Fatalf("TriggerIfWarranted: %v", err)
		}
		if decision.Trigger {
			t.Fatal("未越线不得触发")
		}
		if len(store.trigEvents) != 0 {
			t.Fatalf("未触发不得写事件，得到 %d 条", len(store.trigEvents))
		}
		if err := pc.State().CheckOpen(cooldownTestKey); err != nil {
			t.Fatalf("未触发时不应挡住开仓：%v", err)
		}
	})

	t.Run("触发落库失败：内存仍冷却但必须上报（重启会丢）", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		store.failTrigger = errors.New("db down")
		pc := newTestPersistentCooldown(t, store)

		_, err := pc.TriggerIfWarranted(ctx, cooldownTestKey, bigLossFills(), cooldownTestAsOf, 1_000_000)
		if err == nil || !strings.Contains(err.Error(), "落库失败") {
			t.Fatalf("落库失败必须上报，得到 %v", err)
		}
		if err := pc.State().CheckOpen(cooldownTestKey); err == nil {
			t.Fatal("落库失败时内存仍应保持冷却（宁可多冷不可少冷）")
		}
	})

	t.Run("重启后恢复：不 Restore 就放行，Restore 后必须拒绝", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		before := newTestPersistentCooldown(t, store)
		if _, err := before.TriggerIfWarranted(ctx, cooldownTestKey, bigLossFills(), cooldownTestAsOf, 1_000_000); err != nil {
			t.Fatalf("TriggerIfWarranted: %v", err)
		}

		// 模拟重启：新进程、空状态机。
		restarted := newTestPersistentCooldown(t, store)
		if err := restarted.State().CheckOpen(cooldownTestKey); err != nil {
			t.Fatalf("未恢复的裸状态不该自己知道冷却（这正说明必须 Restore）：%v", err)
		}

		report, err := restarted.Restore(ctx, cooldownTestToday)
		if err != nil {
			t.Fatalf("Restore: %v", err)
		}
		if len(report.Restored) != 1 || report.Restored[0] != cooldownTestKey {
			t.Fatalf("恢复清单 = %v，期望 [%s]", report.Restored, cooldownTestKey)
		}
		if err := restarted.State().CheckOpen(cooldownTestKey); err == nil {
			t.Fatal("重启恢复后必须仍在冷却（重启不得自动解除）")
		}
		until, ok := restarted.State().Until(cooldownTestKey)
		if !ok || until != 2 {
			t.Fatalf("剩余窗口 = %d（存在=%v），期望 2 个交易日（12-02 → 12-04）", until, ok)
		}
	})

	t.Run("重启恢复：读库失败 ⇒ unknown，开仓一律拒绝", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		store.failLoad = errors.New("db down")
		pc := newTestPersistentCooldown(t, store)

		if _, err := pc.Restore(ctx, cooldownTestToday); err == nil {
			t.Fatal("读库失败必须返回错误")
		}
		if pc.State().Unknown() == "" {
			t.Fatal("读库失败必须把状态置为 unknown")
		}
		if err := pc.State().CheckOpen(cooldownTestKey); err == nil {
			t.Fatal("状态未知时不得放行开仓（未知不是未冷却）")
		}
	})

	t.Run("到期：不恢复且记 expired（不是人工放行）", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		before := newTestPersistentCooldown(t, store)
		if _, err := before.TriggerIfWarranted(ctx, cooldownTestKey, bigLossFills(), cooldownTestAsOf, 1_000_000); err != nil {
			t.Fatalf("TriggerIfWarranted: %v", err)
		}

		restarted := newTestPersistentCooldown(t, store)
		later := cooldownTestAsOf.AddDate(0, 0, 5)
		report, err := restarted.Restore(ctx, later)
		if err != nil {
			t.Fatalf("Restore: %v", err)
		}
		if len(report.Expired) != 1 || report.Expired[0] != cooldownTestKey {
			t.Fatalf("到期清单 = %v，期望 [%s]", report.Expired, cooldownTestKey)
		}
		if err := restarted.State().CheckOpen(cooldownTestKey); err != nil {
			t.Fatalf("已到期不应再挡开仓：%v", err)
		}
		if len(store.relEvents) != 1 || store.relEvents[0].Kind != CooldownReleaseExpired {
			t.Fatalf("到期必须留痕且类别为 expired：%+v", store.relEvents)
		}
		if store.relEvents[0].Actor != CooldownClockActor {
			t.Fatalf("到期记录人 = %q，期望 %q", store.relEvents[0].Actor, CooldownClockActor)
		}
	})

	t.Run("解除：必须带操作人与理由，落库成功才改内存", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		pc := newTestPersistentCooldown(t, store)
		if _, err := pc.TriggerIfWarranted(ctx, cooldownTestKey, bigLossFills(), cooldownTestAsOf, 1_000_000); err != nil {
			t.Fatalf("TriggerIfWarranted: %v", err)
		}

		if err := pc.ReleaseBy(ctx, cooldownTestKey, "", "复核放行", cooldownTestAsOf); err == nil {
			t.Fatal("空操作人必须拒绝（无痕解除）")
		}
		if err := pc.ReleaseBy(ctx, cooldownTestKey, "ops", "", cooldownTestAsOf); err == nil {
			t.Fatal("空理由必须拒绝（无痕解除）")
		}
		if len(store.relEvents) != 0 {
			t.Fatalf("被拒的解除不得落库，得到 %d 条", len(store.relEvents))
		}
		if err := pc.State().CheckOpen(cooldownTestKey); err == nil {
			t.Fatal("解除失败后必须仍在冷却")
		}

		store.failRelease = errors.New("db down")
		if err := pc.ReleaseBy(ctx, cooldownTestKey, "ops", "复核放行", cooldownTestAsOf); err == nil {
			t.Fatal("解除落库失败必须上报")
		}
		if err := pc.State().CheckOpen(cooldownTestKey); err == nil {
			t.Fatal("落库失败时内存不得提前解除（否则重启后状态与库不一致）")
		}

		store.failRelease = nil
		if err := pc.ReleaseBy(ctx, cooldownTestKey, "ops", "复核放行", cooldownTestAsOf); err != nil {
			t.Fatalf("ReleaseBy: %v", err)
		}
		if err := pc.State().CheckOpen(cooldownTestKey); err != nil {
			t.Fatalf("解除后应放行开仓：%v", err)
		}
		if len(store.relEvents) != 1 || store.relEvents[0].Kind != CooldownReleaseManual {
			t.Fatalf("解除事件 = %+v，期望一条 release", store.relEvents)
		}
		if err := pc.ReleaseBy(ctx, cooldownTestKey, "ops", "再放一次", cooldownTestAsOf); err == nil {
			t.Fatal("不在冷却中时解除必须报错")
		}
	})

	t.Run("读面：与 CheckOpen 同口径，且失败不渲染成「没有冷却」", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		pc := newTestPersistentCooldown(t, store)
		if _, err := pc.TriggerIfWarranted(ctx, cooldownTestKey, bigLossFills(), cooldownTestAsOf, 1_000_000); err != nil {
			t.Fatalf("TriggerIfWarranted: %v", err)
		}

		views, err := pc.View(ctx, cooldownTestToday)
		if err != nil {
			t.Fatalf("View: %v", err)
		}
		if len(views) != 1 {
			t.Fatalf("读面行数 = %d，期望 1", len(views))
		}
		view := views[0]
		if view.Status != CooldownStatusActive || !view.Active || !view.Persisted {
			t.Fatalf("读面必须报 active 且来自库：%+v", view)
		}
		if view.RemainingDays != 2 {
			t.Fatalf("剩余天数 = %d，期望 2", view.RemainingDays)
		}
		if view.TriggerReason == "" || view.PolicyVersion == "" || math.Abs(view.LossBps-400) > 1e-9 {
			t.Fatalf("读面必须带触发取证（理由/版本/亏损 bps）：%+v", view)
		}
		if err := pc.State().CheckOpen(cooldownTestKey); err == nil {
			t.Fatal("读面报 active 时 CheckOpen 必须拒绝 —— 两者同口径")
		}

		store.failLoad = errors.New("db down")
		views, err = pc.View(ctx, cooldownTestToday)
		if err == nil {
			t.Fatal("读面读库失败必须返回错误")
		}
		if len(views) != 1 || views[0].Status != CooldownStatusUnknown {
			t.Fatalf("读面失败必须渲染成 unknown（不是 clear）：%+v", views)
		}
	})

	t.Run("读面：内存里有、库里没有的键必须出现（Persisted=false）", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		store.failTrigger = errors.New("db down")
		pc := newTestPersistentCooldown(t, store)
		if _, err := pc.TriggerIfWarranted(ctx, cooldownTestKey, bigLossFills(), cooldownTestAsOf, 1_000_000); err == nil {
			t.Fatal("落库失败应上报")
		}

		store.failTrigger = nil
		views, err := pc.View(ctx, cooldownTestAsOf)
		if err != nil {
			t.Fatalf("View: %v", err)
		}
		if len(views) != 1 || views[0].Persisted {
			t.Fatalf("内存中的冷却必须出现在读面并标 Persisted=false：%+v", views)
		}
	})

	t.Run("装配：窗口不一致 / 缺 store / 缺 scope 都必须失败", func(t *testing.T) {
		t.Parallel()

		state, err := NewCooldownState(CooldownConfig{Scope: CooldownScopeSymbol, Window: 3})
		if err != nil {
			t.Fatalf("NewCooldownState: %v", err)
		}
		if _, err := NewPersistentCooldown(state, newFakeCooldownStore(), cooldownTestScope, CooldownTriggerPolicy{
			Version: "v", WindowDays: 5, LossWindowDays: 3, LossThresholdBps: 300,
			EquityBasis: CooldownEquityBasisMarkToMarket,
		}); err == nil {
			t.Fatal("内存窗口与判据窗口不一致必须拒绝装配")
		}
		if _, err := NewPersistentCooldown(nil, newFakeCooldownStore(), cooldownTestScope, testCooldownPolicy()); err == nil {
			t.Fatal("缺状态机必须拒绝")
		}
		if _, err := NewPersistentCooldown(state, nil, cooldownTestScope, testCooldownPolicy()); err == nil {
			t.Fatal("缺 store 必须拒绝（不要用内存版冒充持久化）")
		}
		if _, err := NewPersistentCooldown(state, newFakeCooldownStore(), " ", testCooldownPolicy()); err == nil {
			t.Fatal("缺 scope 必须拒绝")
		}
	})

	t.Run("恢复幂等：两次 Restore 结论一致且仍冷却", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		before := newTestPersistentCooldown(t, store)
		if _, err := before.TriggerIfWarranted(ctx, cooldownTestKey, bigLossFills(), cooldownTestAsOf, 1_000_000); err != nil {
			t.Fatalf("TriggerIfWarranted: %v", err)
		}
		restarted := newTestPersistentCooldown(t, store)
		first, err := restarted.Restore(ctx, cooldownTestToday)
		if err != nil {
			t.Fatalf("Restore: %v", err)
		}
		second, err := restarted.Restore(ctx, cooldownTestToday)
		if err != nil {
			t.Fatalf("Restore: %v", err)
		}
		if len(first.Restored) != 1 || len(second.Restored) != 1 {
			t.Fatalf("两次恢复的清单应一致：%v / %v", first.Restored, second.Restored)
		}
		if err := restarted.State().CheckOpen(cooldownTestKey); err == nil {
			t.Fatal("幂等恢复后仍应冷却")
		}
	})
}
