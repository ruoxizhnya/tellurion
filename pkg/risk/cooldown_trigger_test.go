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
		EquityBasis:      CooldownEquityBasisMarkToMarket,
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
			{"缺版本", CooldownTriggerPolicy{WindowDays: 3, LossWindowDays: 3, LossThresholdBps: 300, EquityBasis: CooldownEquityBasisMarkToMarket}, asOf, equity},
			{"阈值为 0", CooldownTriggerPolicy{Version: "v", WindowDays: 3, LossWindowDays: 3, EquityBasis: CooldownEquityBasisMarkToMarket}, asOf, equity},
			{"窗口为 0", CooldownTriggerPolicy{Version: "v", LossWindowDays: 3, LossThresholdBps: 300, EquityBasis: CooldownEquityBasisMarkToMarket}, asOf, equity},
			{"统计窗口为 0", CooldownTriggerPolicy{Version: "v", WindowDays: 3, LossThresholdBps: 300, EquityBasis: CooldownEquityBasisMarkToMarket}, asOf, equity},
			// V-35.P6：权益口径是判据的一部分，缺了它 bps 阈值没有分母。
			{"缺权益口径", CooldownTriggerPolicy{Version: "v", WindowDays: 3, LossWindowDays: 3, LossThresholdBps: 300}, asOf, equity},
			{"未登记的权益口径", CooldownTriggerPolicy{Version: "v", WindowDays: 3, LossWindowDays: 3, LossThresholdBps: 300, EquityBasis: "avg_cost"}, asOf, equity},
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

// TestCooldownTriggerPolicyIdentity 钉住「判据身份」这根针（V-35.P6）。
//
// 身份串要进 `run_spec_hash`，所以它必须**逐项有牙**：任何一个参数改了而身份
// 不变，就等于「换了判据、run 身份却不变」——这单要治的正是这件事。
func TestCooldownTriggerPolicyIdentity(t *testing.T) {
	t.Parallel()

	base, err := testCooldownPolicy().Identity()
	if err != nil {
		t.Fatalf("Identity: %v", err)
	}
	if again, err := testCooldownPolicy().Identity(); err != nil || again != base {
		t.Fatalf("同一份判据必须同一个身份：%q vs %q（err=%v）", base, again, err)
	}

	cases := []struct {
		name string
		mut  func(*CooldownTriggerPolicy)
	}{
		{"版本", func(p *CooldownTriggerPolicy) { p.Version = "cooldown-loss-window-v2" }},
		{"冷却窗口", func(p *CooldownTriggerPolicy) { p.WindowDays = 4 }},
		{"统计窗口", func(p *CooldownTriggerPolicy) { p.LossWindowDays = 5 }},
		{"阈值", func(p *CooldownTriggerPolicy) { p.LossThresholdBps = 400 }},
		// 阈值用最短往返表示：300.001 与 300.002 必须不是同一个身份。
		// 用 %.2f 格式化就会把它们四舍五入成同一个串（两个判据一个身份）。
		{"阈值的小数位", func(p *CooldownTriggerPolicy) { p.LossThresholdBps = 300.001 }},
		{"权益口径", func(p *CooldownTriggerPolicy) { p.EquityBasis = "avg_cost" }},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p := testCooldownPolicy()
			tc.mut(&p)
			got, err := p.Identity()
			if err == nil && got == base {
				t.Fatalf("改了「%s」而判据身份不变 = 参数换了 run 身份不变（%q）", tc.name, got)
			}
			if err == nil {
				return
			}
			// 权益口径换成未登记值时 Validate 会拒 —— 那也是「不能静默当成同一条判据」。
			if !strings.Contains(err.Error(), "权益口径") {
				t.Fatalf("「%s」的拒绝理由必须点名权益口径：%v", tc.name, err)
			}
		})
	}

	// 阈值的小数位单独再钉一次：两个只差 0.001bps 的判据必须是两个身份。
	near := testCooldownPolicy()
	near.LossThresholdBps = 300.001
	nearer := testCooldownPolicy()
	nearer.LossThresholdBps = 300.002
	a, errA := near.Identity()
	b, errB := nearer.Identity()
	if errA != nil || errB != nil {
		t.Fatalf("Identity: %v / %v", errA, errB)
	}
	if a == b {
		t.Fatalf("300.001bps 与 300.002bps 得到同一个身份 %q —— 阈值被格式化成了同一个数", a)
	}
}

// TestCooldownTriggerPolicyValidateRejectsUnknownEquityBasis 钉住「口径必须有实现」。
func TestCooldownTriggerPolicyValidateRejectsUnknownEquityBasis(t *testing.T) {
	t.Parallel()

	p := testCooldownPolicy()
	p.EquityBasis = ""
	if err := p.Validate(); err == nil {
		t.Fatal("缺权益口径必须拒绝 —— bps 阈值没有分母")
	}
	p.EquityBasis = "avg_cost"
	if err := p.Validate(); err == nil {
		t.Fatal("未登记的权益口径必须拒绝 —— 不能拿一个没有计算实现的标签当分母")
	}
	p.EquityBasis = CooldownEquityBasisMarkToMarket
	if err := p.Validate(); err != nil {
		t.Fatalf("登记口径必须可用：%v", err)
	}
}
