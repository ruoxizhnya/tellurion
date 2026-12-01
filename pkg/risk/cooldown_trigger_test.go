package risk

// E-V35-1 的**触发判据**测试（I-V35.P1）：什么事件该让某个键进冷却。
//
// 断言的是「一条判据覆盖两个极端」：单笔大亏与连续小亏都必须越线，且
// 窗口外、其它键、盈利抵消都不能被算进来。

import (
	"math"
	"strings"
	"testing"
	"time"
)

func cooldownPnlDay(day int) time.Time {
	return time.Date(2026, 11, day, 0, 0, 0, 0, time.UTC)
}

func testCooldownPolicy() CooldownTriggerPolicy {
	return CooldownTriggerPolicy{
		Version:          "cooldown-loss-window-v1",
		WindowDays:       3,
		LossWindowDays:   3,
		LossThresholdBps: 300, // 3%
	}
}

// TestCooldownTriggerPolicy 钉住判据本体。
func TestCooldownTriggerPolicy(t *testing.T) {
	t.Parallel()

	const equity = 1_000_000.0
	asOf := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	policy := testCooldownPolicy()

	cases := []struct {
		name    string
		fills   []RealizedPnL
		trigger bool
		samples int
	}{
		{
			name:    "单笔大亏越线",
			fills:   []RealizedPnL{{Key: "600000.SH", Day: asOf, PnL: -40_000, Reason: "stop_loss"}},
			trigger: true,
			samples: 1,
		},
		{
			name: "连续小亏累加越线",
			fills: []RealizedPnL{
				{Key: "600000.SH", Day: cooldownPnlDay(25), PnL: -12_000, Reason: "stop_loss"},
				{Key: "600000.SH", Day: cooldownPnlDay(26), PnL: -12_000, Reason: "stop_loss"},
				{Key: "600000.SH", Day: asOf, PnL: -12_000, Reason: "stop_loss"},
			},
			trigger: true,
			samples: 3,
		},
		{
			name: "两笔小亏未越线",
			fills: []RealizedPnL{
				{Key: "600000.SH", Day: cooldownPnlDay(26), PnL: -12_000, Reason: "stop_loss"},
				{Key: "600000.SH", Day: asOf, PnL: -12_000, Reason: "stop_loss"},
			},
			trigger: false,
			samples: 2,
		},
		{
			name: "盈利抵消后不触发（净额口径）",
			fills: []RealizedPnL{
				{Key: "600000.SH", Day: cooldownPnlDay(26), PnL: -40_000, Reason: "stop_loss"},
				{Key: "600000.SH", Day: asOf, PnL: 20_000, Reason: "take_profit"},
			},
			trigger: false,
			samples: 2,
		},
		{
			name: "窗口外的大亏不计入（窗口 = 最近 3 个有平仓的交易日）",
			fills: []RealizedPnL{
				{Key: "600000.SH", Day: cooldownPnlDay(20), PnL: -500_000, Reason: "stop_loss"},
				{Key: "600000.SH", Day: cooldownPnlDay(25), PnL: -1_000, Reason: "stop_loss"},
				{Key: "600000.SH", Day: cooldownPnlDay(26), PnL: -1_000, Reason: "stop_loss"},
				{Key: "600000.SH", Day: asOf, PnL: -1_000, Reason: "stop_loss"},
			},
			trigger: false,
			samples: 3,
		},
		{
			name: "其它键的亏损不计入",
			fills: []RealizedPnL{
				{Key: "000001.SZ", Day: asOf, PnL: -500_000, Reason: "stop_loss"},
				{Key: "600000.SH", Day: asOf, PnL: -1_000, Reason: "stop_loss"},
			},
			trigger: false,
			samples: 1,
		},
		{
			name:    "窗口内无该键样本",
			fills:   []RealizedPnL{{Key: "000001.SZ", Day: asOf, PnL: -500_000}},
			trigger: false,
			samples: 0,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			decision, err := EvaluateCooldownTrigger(policy, "600000.SH", tc.fills, asOf, equity)
			if err != nil {
				t.Fatalf("EvaluateCooldownTrigger: %v", err)
			}
			if decision.Trigger != tc.trigger {
				t.Fatalf("触发判定 = %v，期望 %v（%s）", decision.Trigger, tc.trigger, decision.Reason)
			}
			if decision.Samples != tc.samples {
				t.Fatalf("样本数 = %d，期望 %d", decision.Samples, tc.samples)
			}
			if decision.Reason == "" {
				t.Fatal("判定必须带理由（读面与审计直接用它）")
			}
			if decision.PolicyVersion != policy.Version {
				t.Fatalf("判定必须带上判据版本，得到 %q", decision.PolicyVersion)
			}
		})
	}

	t.Run("阈值边界：恰好等于阈值即触发（>=）", func(t *testing.T) {
		t.Parallel()

		fills := []RealizedPnL{{Key: "600000.SH", Day: asOf, PnL: -30_000}}
		decision, err := EvaluateCooldownTrigger(policy, "600000.SH", fills, asOf, equity)
		if err != nil {
			t.Fatalf("EvaluateCooldownTrigger: %v", err)
		}
		if !decision.Trigger {
			t.Fatalf("恰好 %v bps 应触发（阈值 %v），得到 %v", decision.LossBps, policy.LossThresholdBps, decision.LossBps)
		}
		if math.Abs(decision.LossBps-300) > 1e-9 {
			t.Fatalf("亏损 bps = %v，期望 300", decision.LossBps)
		}
	})

	t.Run("判据未登记 / 输入不可用 ⇒ 显式失败（不是「不冷却」）", func(t *testing.T) {
		t.Parallel()

		bad := []struct {
			name   string
			policy CooldownTriggerPolicy
			asOf   time.Time
			equity float64
		}{
			{"缺版本", CooldownTriggerPolicy{WindowDays: 3, LossWindowDays: 3, LossThresholdBps: 300}, asOf, equity},
			{"阈值为 0", CooldownTriggerPolicy{Version: "v", WindowDays: 3, LossWindowDays: 3}, asOf, equity},
			{"窗口为 0", CooldownTriggerPolicy{Version: "v", LossWindowDays: 3, LossThresholdBps: 300}, asOf, equity},
			{"统计窗口为 0", CooldownTriggerPolicy{Version: "v", WindowDays: 3, LossThresholdBps: 300}, asOf, equity},
			{"asOf 零值", policy, time.Time{}, equity},
			{"权益为 0", policy, asOf, 0},
			{"权益非有限", policy, asOf, math.Inf(1)},
		}
		for _, tc := range bad {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				if _, err := EvaluateCooldownTrigger(tc.policy, "600000.SH", nil, tc.asOf, tc.equity); err == nil {
					t.Fatal("不可用的判据/输入必须报错 —— 静默返回「不触发」等于没有这道门")
				}
			})
		}
		if _, err := EvaluateCooldownTrigger(policy, " ", nil, asOf, equity); err == nil {
			t.Fatal("缺键必须报错")
		}
	})

	t.Run("确定性：同输入两次判定逐位一致", func(t *testing.T) {
		t.Parallel()

		fills := []RealizedPnL{
			{Key: "600000.SH", Day: cooldownPnlDay(26), PnL: -20_000},
			{Key: "600000.SH", Day: asOf, PnL: -20_000},
		}
		first, err := EvaluateCooldownTrigger(policy, "600000.SH", fills, asOf, equity)
		if err != nil {
			t.Fatalf("EvaluateCooldownTrigger: %v", err)
		}
		second, err := EvaluateCooldownTrigger(policy, "600000.SH", fills, asOf, equity)
		if err != nil {
			t.Fatalf("EvaluateCooldownTrigger: %v", err)
		}
		if first != second {
			t.Fatalf("两次判定不一致：\n%v\n%v", first, second)
		}
		if !strings.Contains(first.Reason, "bps") {
			t.Fatalf("理由要点名亏损 bps：%q", first.Reason)
		}
	})
}
