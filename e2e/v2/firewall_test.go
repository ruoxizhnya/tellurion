package v2

// E-V44-1 · 风控防火墙腿（I-V44.P4）：**四闸门可失败用例**。
//
// 判据入口：`go test ./e2e/v2 -run TestFirewallChain -v`（设计 §I-V44.P4 / §3）。
// 失败条件：任一闸门缺失、或某道闸门「该拒的时候拒不掉」。
//
// 每条子用例至少覆盖一个**可失败**方向；全绿的用例只证明「不误杀」，不能替代
// 「能拒」。另外单独验证两条容易做反的语义：
//   - 冷静期/熔断期间**减仓仍然允许**（把止损锁在风控里 = 风控制造风险）；
//   - 缺闸门配置 ⇒ 装配失败（少一道门不等于这道门放行）。

import (
	"math"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest/metrics"
	"tellurion/pkg/risk"
)

// firewallBounds 是四闸门用例共用的硬边界。
func firewallBounds() risk.Bounds {
	return risk.Bounds{
		MaxPositionWeight: 0.2,
		MaxLeverage:       1,
		ParticipationCap:  0.1,
		BoundsVersion:     "pb-v1",
	}
}

// breakerDrawdownOnly 只登记回撤阈值，日亏维度用显式开关关闭（关不等于 0）。
func breakerDrawdownOnly(v float64) risk.BreakerConfig {
	return risk.BreakerConfig{MaxDrawdown: &v, DisableDailyLoss: true}
}

// newFirewall 装配一个六道闸门齐全的防火墙。
func newFirewall(t *testing.T) *risk.Firewall {
	t.Helper()
	fw, err := risk.NewFirewall(risk.FirewallConfig{
		Bounds:                firewallBounds(),
		Freshness:             risk.FreshnessConfig{MaxAge: 48 * time.Hour},
		Cooldown:              risk.CooldownConfig{Scope: risk.CooldownScopeSymbol, Window: 3},
		Breaker:               breakerDrawdownOnly(0.1),
		TurnoverDailyFraction: 1,
	})
	require.NoError(t, err)
	require.NoError(t, fw.Chain().Budget().Reset(firewallDecisionTime(), 1_000_000))
	return fw
}

// firewallDecisionTime 是各子用例共用的显式决策时刻（不读墙钟）。
func firewallDecisionTime() time.Time {
	return time.Date(2026, 9, 1, 9, 30, 0, 0, time.UTC)
}

// firewallReq 是「正常可放行」的一次开仓意图（各子用例只改动需要失败的那一项）。
func firewallReq() risk.FirewallRequest {
	decisionAt := firewallDecisionTime()
	return risk.FirewallRequest{
		Symbol:       "600000.SH",
		Strategy:     "momentum",
		TargetWeight: 0.1,
		Leverage:     1,
		Price:        10,
		Equity:       1_000_000,
		ADT:          1_000_000,
		ADTAsOf:      decisionAt,
		Freshness: risk.FreshnessObservation{
			PredictionAsOf: decisionAt.Add(-30 * time.Minute),
			MarketDataAsOf: decisionAt.Add(-5 * time.Minute),
			DecisionTime:   decisionAt,
		},
	}
}

func TestFirewallChain(t *testing.T) {
	t.Run("全绿：四闸门都过，返回裁剪后的可执行参数", func(t *testing.T) {
		fw := newFirewall(t)
		decision, err := fw.Admit(firewallReq())
		require.NoError(t, err)
		require.True(t, decision.Allowed, "正常意图应放行，实际拒绝原因：%s", decision.Reason)
		assert.Equal(t, "", string(decision.Gate))
		assert.False(t, decision.Clip.Clipped)
		assert.InDelta(t, 10000, decision.Clip.Quantity, 1e-9, "0.1×100万÷10元 = 1万股")
	})

	t.Run("闸门一 · 边界：杠杆越界必拒（不可裁剪）", func(t *testing.T) {
		fw := newFirewall(t)
		req := firewallReq()
		req.Leverage = 3

		decision, err := fw.Admit(req)
		require.NoError(t, err, "业务拒绝不是异常")
		require.False(t, decision.Allowed)
		assert.Equal(t, risk.GateBounds, decision.Gate)
		assert.Contains(t, decision.Reason, "杠杆")
	})

	t.Run("闸门一 · 边界：权重超限可见地裁到上限（拒绝 vs 裁剪要分得清）", func(t *testing.T) {
		fw := newFirewall(t)
		req := firewallReq()
		req.TargetWeight = 0.5

		decision, err := fw.Admit(req)
		require.NoError(t, err)
		require.True(t, decision.Allowed)
		assert.True(t, decision.Clip.Clipped, "超限必须显式标记为裁剪")
		assert.LessOrEqual(t, decision.Clip.Weight, firewallBounds().MaxPositionWeight+1e-12)
		assert.NotEmpty(t, decision.Clip.Reasons)
	})

	t.Run("闸门一 · 边界：缺 bounds_version 装配即失败", func(t *testing.T) {
		b := firewallBounds()
		b.BoundsVersion = ""
		_, err := risk.NewFirewall(risk.FirewallConfig{
			Bounds:                b,
			Freshness:             risk.FreshnessConfig{MaxAge: 48 * time.Hour},
			Cooldown:              risk.CooldownConfig{Scope: risk.CooldownScopeSymbol, Window: 3},
			Breaker:               breakerDrawdownOnly(0.1),
			TurnoverDailyFraction: 1,
		})
		require.Error(t, err, "没有版本号的边界不允许装配（改边界必须换版本）")
	})

	t.Run("闸门二 · 流动性：ADT 未知必拒，不当成「无约束」", func(t *testing.T) {
		fw := newFirewall(t)
		req := firewallReq()
		req.ADT = 0

		decision, err := fw.Admit(req)
		require.NoError(t, err)
		require.False(t, decision.Allowed, "未知流动性不得放行（V-34）")
		assert.Equal(t, risk.GateLiquidity, decision.Gate)
		assert.Contains(t, decision.Reason, "ADT")
	})

	t.Run("闸门二 · 流动性：成交量太小则裁到参与率上限", func(t *testing.T) {
		fw := newFirewall(t)
		req := firewallReq()
		req.ADT = 1000 // 参与率 0.1 ⇒ 上限 100 股

		decision, err := fw.Admit(req)
		require.NoError(t, err)
		require.True(t, decision.Allowed)
		assert.True(t, decision.Clip.Clipped)
		assert.InDelta(t, 100, decision.Clip.Quantity, 1e-9)
	})

	t.Run("闸门三 · 冷静期：触发后拒绝开仓，窗口过后自动解除", func(t *testing.T) {
		fw := newFirewall(t)
		key, err := fw.Cooldown().Key("600000.SH", "momentum")
		require.NoError(t, err)
		require.NoError(t, fw.Cooldown().Trigger(key))

		decision, err := fw.Admit(firewallReq())
		require.NoError(t, err)
		require.False(t, decision.Allowed, "冷静期内不得开仓")
		assert.Equal(t, risk.GateCooldown, decision.Gate)

		// 冷却期内的减仓不受阻：否则止损也被锁住。
		require.NoError(t, fw.AdmitReduce())

		// 推进到解冻时刻 ⇒ 自动放行（半开区间 [trigger, trigger+window)）。
		require.NoError(t, fw.Cooldown().Advance(3))
		decision, err = fw.Admit(firewallReq())
		require.NoError(t, err)
		assert.True(t, decision.Allowed, "窗口结束后应解除冷却，实际：%s", decision.Reason)
	})

	t.Run("闸门三 · 冷静期：时钟不得倒退", func(t *testing.T) {
		fw := newFirewall(t)
		require.Error(t, fw.Cooldown().Advance(-1), "逻辑时钟严格单调（ADR-044 D3）")
	})

	t.Run("闸门四 · 熔断：回撤触发后禁止开仓，减仓仍允许，无理由不得解除", func(t *testing.T) {
		fw := newFirewall(t)
		day := func(i int) time.Time { return time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i) }

		// 回撤由 core metrics 算出（ADR-048 D1：唯一公式），risk 层只收观测值。
		curve := []cdom.PortfolioValue{
			{Date: day(0), TotalValue: 100},
			{Date: day(1), TotalValue: 70},
		}
		dd, _ := metrics.CalculateMaxDrawdown(curve) // 负数口径：-0.3
		require.NoError(t, fw.Breaker().Observe(risk.BreakerInput{
			Date: day(1), Equity: 70, Drawdown: -dd, DailyLoss: 0.30,
		}))
		require.True(t, fw.Breaker().Tripped())
		assert.InDelta(t, 0.3, fw.Breaker().Drawdown(), 1e-9, "回撤口径来自 core metrics")

		decision, err := fw.Admit(firewallReq())
		require.NoError(t, err)
		require.False(t, decision.Allowed, "熔断接管期间不得开仓")
		assert.Equal(t, risk.GateBreaker, decision.Gate)

		require.NoError(t, fw.AdmitReduce(), "熔断期间必须允许保护性减仓")

		require.Error(t, fw.Breaker().Release(""), "无恢复证据不得解除熔断")
		require.NoError(t, fw.Breaker().Release("演练：回撤已复核并经人工确认"))
		require.False(t, fw.Breaker().Tripped())
	})

	t.Run("闸门四 · 熔断：非法观测不得被当成「未触发」", func(t *testing.T) {
		fw := newFirewall(t)
		require.Error(t, fw.Breaker().Observe(risk.BreakerInput{
			Date: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), Equity: 100, Drawdown: math.NaN(),
		}), "NaN 会让比较静默为 false（等于永不熔断），必须报错")
		require.False(t, fw.Breaker().Tripped())

		day := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
		require.NoError(t, fw.Breaker().Observe(risk.BreakerInput{Date: day, Equity: 100}))
		require.Error(t, fw.Breaker().Observe(risk.BreakerInput{Date: day, Equity: 99}),
			"同日两个观测点会让「单日亏损」无定义")
	})

	t.Run("闸门四 · 熔断：阈值全未登记且无关闭开关不允许装配", func(t *testing.T) {
		_, err := risk.NewFirewall(risk.FirewallConfig{
			Bounds:                firewallBounds(),
			Freshness:             risk.FreshnessConfig{MaxAge: 48 * time.Hour},
			Cooldown:              risk.CooldownConfig{Scope: risk.CooldownScopeSymbol, Window: 3},
			Breaker:               risk.BreakerConfig{},
			TurnoverDailyFraction: 1,
		})
		require.Error(t, err, "一个什么都不判的熔断器不该被装配进来充数（未登记 ≠ 关闭）")
	})

	t.Run("闸门三 · 冷静期：窗口 0 不允许装配", func(t *testing.T) {
		_, err := risk.NewFirewall(risk.FirewallConfig{
			Bounds:                firewallBounds(),
			Freshness:             risk.FreshnessConfig{MaxAge: 48 * time.Hour},
			Cooldown:              risk.CooldownConfig{Scope: risk.CooldownScopeSymbol, Window: 0},
			Breaker:               breakerDrawdownOnly(0.1),
			TurnoverDailyFraction: 1,
		})
		require.Error(t, err)
	})

	t.Run("未装配的防火墙一律拒绝（nil 不等于放行）", func(t *testing.T) {
		var fw *risk.Firewall
		_, err := fw.Admit(firewallReq())
		require.Error(t, err)
		require.Error(t, fw.AdmitReduce())
	})
}
