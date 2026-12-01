package risk

// E-V35-1 的**接线层**判据（I-V35.P1）：止损成交 → 判据 → 状态。
//
// 这几条钉的是「判据真的被用上」，而不是「调用点还在直接 Trigger」：
//   - 一笔小亏不冷却（旧口径会冷却）；
//   - 窗口内累加越线才冷却（同一键、跨日）；
//   - 缺权益 = 判据不可执行（报错，不静默不冷却、也不退化成无条件冷却）；
//   - 落库失败 = 上报（内存仍冷却）。

import (
	"context"
	"errors"
	"testing"
	"time"
)

func controllerTestState(t *testing.T, window int) *CooldownState {
	t.Helper()
	state, err := NewCooldownState(CooldownConfig{Scope: CooldownScopeSymbol, Window: window})
	if err != nil {
		t.Fatalf("NewCooldownState: %v", err)
	}
	return state
}

func TestCooldownController(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	day1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	const equity = 1_000_000.0

	t.Run("单笔小亏不冷却（旧口径会冷却）", func(t *testing.T) {
		t.Parallel()

		state := controllerTestState(t, 3)
		ctl, err := NewCooldownController(state, testCooldownPolicy())
		if err != nil {
			t.Fatalf("NewCooldownController: %v", err)
		}
		decision, err := ctl.ObserveStopLoss(ctx, StopLossObservation{Key: "600000.SH", Day: day1, RealizedPnL: -5_000, Equity: equity})
		if err != nil {
			t.Fatalf("ObserveStopLoss: %v", err)
		}
		if decision.Trigger {
			t.Fatalf("单笔 0.5%% 亏损不应越线（阈值 %v bps）：%s", decision.ThresholdBps, decision.Reason)
		}
		if err := state.CheckOpen("600000.SH"); err != nil {
			t.Fatalf("未越线不得冷却：%v", err)
		}
		if ctl.Fills() != 1 {
			t.Fatalf("账本应记 1 笔，得到 %d", ctl.Fills())
		}
	})

	t.Run("跨日累加越线才冷却，且只冷却该键", func(t *testing.T) {
		t.Parallel()

		state := controllerTestState(t, 3)
		ctl, err := NewCooldownController(state, testCooldownPolicy())
		if err != nil {
			t.Fatalf("NewCooldownController: %v", err)
		}
		for _, day := range []time.Time{day1, day2} {
			decision, err := ctl.ObserveStopLoss(ctx, StopLossObservation{Key: "600000.SH", Day: day, RealizedPnL: -12_000, Equity: equity})
			if err != nil {
				t.Fatalf("ObserveStopLoss(%s): %v", day, err)
			}
			if decision.Trigger {
				t.Fatalf("%s 时累计 240 bps 未越线，不该触发", day.Format("2006-01-02"))
			}
		}
		decision, err := ctl.ObserveStopLoss(ctx, StopLossObservation{Key: "600000.SH", Day: day2, RealizedPnL: -12_000, Equity: equity})
		if err != nil {
			t.Fatalf("ObserveStopLoss: %v", err)
		}
		if !decision.Trigger {
			t.Fatalf("第三笔累计 360 bps 应越线：%s", decision.Reason)
		}
		if err := state.CheckOpen("600000.SH"); err == nil {
			t.Fatal("越线后该键必须冷却")
		}
		if err := state.CheckOpen("000001.SZ"); err != nil {
			t.Fatalf("冷却不得波及其它键：%v", err)
		}
	})

	t.Run("缺权益 ⇒ 判据不可执行（报错，不冷却也不无条件冷却）", func(t *testing.T) {
		t.Parallel()

		state := controllerTestState(t, 3)
		ctl, err := NewCooldownController(state, testCooldownPolicy())
		if err != nil {
			t.Fatalf("NewCooldownController: %v", err)
		}
		if _, err := ctl.ObserveStopLoss(ctx, StopLossObservation{Key: "600000.SH", Day: day1, RealizedPnL: -40_000}); !errors.Is(err, ErrCooldownEquityMissing) {
			t.Fatalf("缺权益必须返回 ErrCooldownEquityMissing，得到 %v", err)
		}
		if err := state.CheckOpen("600000.SH"); err != nil {
			t.Fatalf("判据未执行 ≠ 触发冷却：%v", err)
		}
		if ctl.Fills() != 0 {
			t.Fatal("判据不可执行时不应记入账本（否则后续窗口会被脏数据污染）")
		}
	})

	t.Run("落库失败 ⇒ 上报错误，内存仍冷却", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		store.failTrigger = errors.New("db down")
		pc := newTestPersistentCooldown(t, store)
		ctl, err := NewPersistentCooldownController(pc)
		if err != nil {
			t.Fatalf("NewPersistentCooldownController: %v", err)
		}
		_, err = ctl.ObserveStopLoss(ctx, StopLossObservation{Key: cooldownTestKey, Day: cooldownTestAsOf, RealizedPnL: -40_000, Equity: equity})
		if err == nil {
			t.Fatal("落库失败必须上报")
		}
		if err := ctl.State().CheckOpen(cooldownTestKey); err == nil {
			t.Fatal("落库失败时内存仍应冷却")
		}
	})

	t.Run("装配：nil 状态机 / 窗口不一致 / 判据未登记 ⇒ 拒绝", func(t *testing.T) {
		t.Parallel()

		if _, err := NewCooldownController(nil, testCooldownPolicy()); err == nil {
			t.Fatal("缺状态机必须拒绝")
		}
		state := controllerTestState(t, 3)
		if _, err := NewCooldownController(state, CooldownTriggerPolicy{
			Version: "v", WindowDays: 5, LossWindowDays: 3, LossThresholdBps: 300,
			EquityBasis: CooldownEquityBasisMarkToMarket,
		}); err == nil {
			t.Fatal("窗口不一致必须拒绝")
		}
		bad := testCooldownPolicy()
		bad.Version = ""
		if _, err := NewCooldownController(state, bad); err == nil {
			t.Fatal("判据未登记必须拒绝")
		}
		if _, err := NewPersistentCooldownController(nil); err == nil {
			t.Fatal("缺 PersistentCooldown 必须拒绝")
		}
	})
}
