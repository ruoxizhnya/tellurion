package backtest

// E-V35-1 的回测侧接线判据（I-V35.P1）：止损成交 → 判据 → run 级状态机。
//
// 钉两件事：接了判据后**小亏不冷却、越线才冷却**（旧口径是任何一笔都冷却）；
// 判据不可执行（缺权益）时**不冷却但也不静默**（日志 Error，状态机保持干净）。

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"tellurion/pkg/risk"
)

func wiringTestPolicy() risk.CooldownTriggerPolicy {
	return risk.CooldownTriggerPolicy{
		Version:          "cooldown-loss-window-v1",
		WindowDays:       3,
		LossWindowDays:   3,
		LossThresholdBps: 300,
		EquityBasis:      risk.CooldownEquityBasisMarkToMarket,
	}
}

func TestTriggerCooldownWiring(t *testing.T) {
	t.Parallel()

	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	logger := zerolog.Nop()

	newCtl := func(t *testing.T) (*risk.CooldownState, *runContext) {
		t.Helper()
		state, err := risk.NewCooldownState(risk.CooldownConfig{Scope: risk.CooldownScopeSymbol, Window: 3})
		if err != nil {
			t.Fatalf("NewCooldownState: %v", err)
		}
		ctl, err := risk.NewCooldownController(state, wiringTestPolicy())
		if err != nil {
			t.Fatalf("NewCooldownController: %v", err)
		}
		return state, &runContext{cooldown: state, cooldownCtl: ctl}
	}

	t.Run("小亏不冷却，越线才冷却", func(t *testing.T) {
		t.Parallel()

		state, rc := newCtl(t)
		rc.triggerCooldown(context.Background(), "600000.SH", day, -5_000, 1_000_000, logger)
		if err := state.CheckOpen("600000.SH"); err != nil {
			t.Fatalf("0.5%% 的止损不该触发冷却（旧口径会触发）：%v", err)
		}
		rc.triggerCooldown(context.Background(), "600000.SH", day, -40_000, 1_000_000, logger)
		if err := state.CheckOpen("600000.SH"); err == nil {
			t.Fatal("累计 4.5%% 越线后必须冷却")
		}
	})

	t.Run("缺权益：判据不执行、不冷却、状态机不被污染", func(t *testing.T) {
		t.Parallel()

		state, rc := newCtl(t)
		rc.triggerCooldown(context.Background(), "600000.SH", day, -40_000, 0, logger)
		if err := state.CheckOpen("600000.SH"); err != nil {
			t.Fatalf("判据未执行不应产生冷却：%v", err)
		}
		if rc.cooldownCtl.Fills() != 0 {
			t.Fatalf("判据未执行时不应记账，得到 %d 笔", rc.cooldownCtl.Fills())
		}
	})

	t.Run("未接判据：保留旧口径但不再静默", func(t *testing.T) {
		t.Parallel()

		state, err := risk.NewCooldownState(risk.CooldownConfig{Scope: risk.CooldownScopeSymbol, Window: 3})
		if err != nil {
			t.Fatalf("NewCooldownState: %v", err)
		}
		rc := &runContext{cooldown: state}
		rc.triggerCooldown(context.Background(), "600000.SH", day, -1, 1_000_000, logger)
		if err := state.CheckOpen("600000.SH"); err == nil {
			t.Fatal("未接判据时止损仍会无条件冷却（旧口径），这里确认行为未被静默改变")
		}
	})
}
