package trading

// E-V35-1 的实盘侧接线判据（I-V35.P1）：止损成交 → 判据 → 状态机，失败不吞。
//
// 这里钉的是原来 `_ = cs.Trigger(key)` 的两处毛病：错误没有人看、任何一笔止损都
// 冷却。现在：接判据后小亏不冷却；判据不可执行（缺权益）时错走 onError；
// 未接判据时保留旧口径但只报一次「未经判据」。

import (
	"strings"
	"testing"
	"time"

	"tellurion/pkg/risk"
)

func tradingTestState(t *testing.T) *risk.CooldownState {
	t.Helper()
	state, err := risk.NewCooldownState(risk.CooldownConfig{Scope: risk.CooldownScopeSymbol, Window: 3})
	if err != nil {
		t.Fatalf("NewCooldownState: %v", err)
	}
	return state
}

func tradingTestPolicy() risk.CooldownTriggerPolicy {
	return risk.CooldownTriggerPolicy{
		Version:          "cooldown-loss-window-v1",
		WindowDays:       3,
		LossWindowDays:   3,
		LossThresholdBps: 300,
		EquityBasis:      risk.CooldownEquityBasisMarkToMarket,
	}
}

func TestHandleStopLossCooldown(t *testing.T) {
	t.Parallel()

	day := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)

	t.Run("接判据：小亏不冷却、越线才冷却", func(t *testing.T) {
		t.Parallel()

		state := tradingTestState(t)
		ctl, err := risk.NewCooldownController(state, tradingTestPolicy())
		if err != nil {
			t.Fatalf("NewCooldownController: %v", err)
		}
		e := &LiveEngine{cooldown: state, cooldownCtl: ctl, cooldownEquity: func() float64 { return 1_000_000 }}
		var errs []error
		e.onError = func(err error) { errs = append(errs, err) }

		e.handleStopLossCooldown("600000.SH", -5_000, day)
		if err := state.CheckOpen("600000.SH"); err != nil {
			t.Fatalf("0.5%% 的止损不该冷却：%v", err)
		}
		if len(errs) != 0 {
			t.Fatalf("正常结论不该报错：%v", errs)
		}

		e.handleStopLossCooldown("600000.SH", -40_000, day)
		if err := state.CheckOpen("600000.SH"); err == nil {
			t.Fatal("累计 4.5%% 越线后必须冷却")
		}
		if len(errs) != 0 {
			t.Fatalf("触发成功不该报错：%v", errs)
		}
	})

	t.Run("判据不可执行（缺权益）⇒ onError 收到，冷却未生效", func(t *testing.T) {
		t.Parallel()

		state := tradingTestState(t)
		ctl, err := risk.NewCooldownController(state, tradingTestPolicy())
		if err != nil {
			t.Fatalf("NewCooldownController: %v", err)
		}
		e := &LiveEngine{cooldown: state, cooldownCtl: ctl}
		var errs []error
		e.onError = func(err error) { errs = append(errs, err) }

		e.handleStopLossCooldown("600000.SH", -40_000, day)
		if len(errs) != 1 {
			t.Fatalf("判据未执行必须上报一次，得到 %d 条", len(errs))
		}
		if !strings.Contains(errs[0].Error(), "冷却未生效") {
			t.Fatalf("错误必须点名冷却未生效：%v", errs[0])
		}
		if err := state.CheckOpen("600000.SH"); err != nil {
			t.Fatalf("判据未执行不等于冷却：%v", err)
		}
	})

	t.Run("未接判据：旧口径无条件冷却，但只报一次「未经判据」", func(t *testing.T) {
		t.Parallel()

		state := tradingTestState(t)
		e := &LiveEngine{cooldown: state}
		var errs []error
		e.onError = func(err error) { errs = append(errs, err) }

		e.handleStopLossCooldown("600000.SH", -1, day)
		if err := state.CheckOpen("600000.SH"); err == nil {
			t.Fatal("未接判据时行为应与接线前一致（无条件触发）")
		}
		e.handleStopLossCooldown("600000.SZ", -1, day)
		if len(errs) != 1 {
			t.Fatalf("「未经判据」只报一次，得到 %d 条", len(errs))
		}
		if !strings.Contains(errs[0].Error(), "未经判据") {
			t.Fatalf("错误必须点名「未经判据」：%v", errs[0])
		}
	})

	t.Run("装配：nil 控制器 / nil 权益来源 ⇒ 拒绝", func(t *testing.T) {
		t.Parallel()

		e := &LiveEngine{}
		if err := e.SetCooldownController(nil, func() float64 { return 1 }); err == nil {
			t.Fatal("nil 控制器必须拒绝（撤判据请用 SetCooldownState(nil)）")
		}
		state := tradingTestState(t)
		ctl, err := risk.NewCooldownController(state, tradingTestPolicy())
		if err != nil {
			t.Fatalf("NewCooldownController: %v", err)
		}
		if err := e.SetCooldownController(ctl, nil); err == nil {
			t.Fatal("缺权益来源必须拒绝（判据会永远不可执行）")
		}
	})
}
