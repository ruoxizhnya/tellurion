package risk

// V-42.P4 的链语义判据（实现设计的验收名：`TestPostprocessOrder`）。
//
// 盯四件事：
//  1. 否决类先于裁剪类，且否决命中**不产出权重**（`Clip` 零值）；
//  2. 裁剪类内部：换手 → 边界 → 流动性，单调只减；
//  3. 未评估的闸门是第三态，不渲染成通过，也不因缺输入拒掉整单；
//  4. 「声明适用却没配置」是装配错误，不许悄悄跳过。

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPostprocessOrder(t *testing.T) {
	t.Parallel()

	t.Run("新鲜度先于熔断：两条都命中时报新鲜度", func(t *testing.T) {
		chain, req := freshStrategyChain(t)
		tripChainBreaker(t, chain)
		req.Freshness.MarketDataAsOf = req.Freshness.DecisionTime.Add(-72 * time.Hour)

		decision, err := chain.Evaluate(req)
		require.NoError(t, err)
		assert.False(t, decision.Allowed)
		assert.Equal(t, GateFreshness, decision.Gate, "顺序固定：新鲜度 → 熔断")
		assert.Contains(t, decision.Reason, "过期")
		assertZeroClip(t, decision.Clip, "否决命中不得产出权重")
	})

	t.Run("熔断先于冷静期：两条都命中时报熔断", func(t *testing.T) {
		chain, req := freshStrategyChain(t)
		tripChainBreaker(t, chain)
		require.NoError(t, chain.Cooldown().Trigger(req.Symbol))

		decision, err := chain.Evaluate(req)
		require.NoError(t, err)
		assert.False(t, decision.Allowed)
		assert.Equal(t, GateBreaker, decision.Gate, "顺序固定：熔断 → 冷静期")
		assertZeroClip(t, decision.Clip, "否决命中不得产出权重")
	})

	t.Run("否决先于裁剪：熔断与越界同时命中时报熔断", func(t *testing.T) {
		chain, req := freshStrategyChain(t)
		tripChainBreaker(t, chain)
		req.TargetWeight = 0.9 // 远超 10% 的单票上限

		decision, err := chain.Evaluate(req)
		require.NoError(t, err)
		assert.Equal(t, GateBreaker, decision.Gate,
			"否决类必须先跑：状态机不该在注定被拒的单上算裁剪，报告也要指向真正的拒绝原因")
		assertZeroClip(t, decision.Clip, "否决命中不得产出权重")
	})

	t.Run("换手先于边界：超预算且超权重时首条理由是换手", func(t *testing.T) {
		chain, req := freshStrategyChain(t)
		// 权益 1e7 × 0.001 = 1 万元预算；请求 0.9 × 1e7 = 900 万元。
		require.NoError(t, chain.Budget().Reset(day(2026, 12, 1), 1e7))
		chain.budget.dailyFraction = 0.001
		req.TargetWeight = 0.9

		decision, err := chain.Evaluate(req)
		require.NoError(t, err)
		require.True(t, decision.Allowed, "换手是可裁剪的：%s", decision.Reason)
		require.NotEmpty(t, decision.Clip.Reasons)
		assert.Contains(t, decision.Clip.Reasons[0], "turnover_budget→",
			"裁剪顺序固定：换手 → 边界 → 流动性（行为变化点，旧的实现是边界在前）")
		assert.LessOrEqual(t, decision.Clip.Weight, 0.9, "裁剪只能收紧")
		assert.LessOrEqual(t, decision.Clip.Quantity*req.Price, 1e7*0.001+1e-6, "不得超过剩余预算")
	})

	t.Run("裁剪单调只减：每一步都不会把量放大", func(t *testing.T) {
		chain, req := freshStrategyChain(t)
		req.TargetWeight = 0.5
		req.ADT = 1e4 // 参与率 10% ⇒ 容量 1000 股，远小于权重换出来的量

		decision, err := chain.Evaluate(req)
		require.NoError(t, err)
		require.True(t, decision.Allowed, decision.Reason)
		assert.True(t, decision.Clip.Clipped, "这次请求必须被裁")
		assert.LessOrEqual(t, decision.Clip.Weight, 0.5)
		assert.LessOrEqual(t, decision.Clip.Quantity, math.Floor(1e4*clipperBounds().ParticipationCap))
	})
}

// TestOrderChainManualPreset reports 未评估 instead of 通过。
//
// 判据（上级裁决）：把某一类订单的未评估闸门渲染成 `pass`，本用例必须红。
func TestOrderChainManualPreset(t *testing.T) {
	t.Parallel()

	// 手工单的适用集只有硬边界门（2026-12-01 接线），所以装配一份边界即可。
	bounds, err := ManualOrderBounds(BuiltinPolicy())
	require.NoError(t, err)
	chain, err := NewOrderChain(OrderChainConfig{Bounds: bounds})
	require.NoError(t, err)

	decision, err := chain.Evaluate(OrderChainRequest{
		Source:       SourceManualOrder,
		Symbol:       "000001.SZ",
		TargetWeight: 0.05,
		Leverage:     ManualOrderLeverage,
		Price:        10,
		Equity:       1e6,
	})
	require.NoError(t, err)

	assert.True(t, decision.Allowed,
		"缺输入的其余五道不得拒绝整单：用假入口换假拒绝同样不可接受（裁决原文）")
	require.Len(t, decision.Gates, len(GateOrderSteps()))

	for _, assessment := range decision.Gates {
		if assessment.Gate == GateBounds {
			assert.Equal(t, GateStatusPass, assessment.Status, "硬边界门必须真判")
			continue
		}
		assert.Equal(t, GateStatusNotEvaluated, assessment.Status,
			"%s 在手工单下没有被评估，不得显示成 pass", assessment.Gate)
		assert.NotEmpty(t, assessment.Reason, "%s 必须写清为什么没评估", assessment.Gate)
	}
	assert.Equal(t, ChainVerdictAdjudicated, decision.Verdict(),
		"有一道门真判过且通过 ⇒ adjudicated")
	_, ok := decision.Assessment(GateFreshness)
	assert.True(t, ok, "响应/日志必须能逐门读出结论")
}

// TestOrderChainManualBoundsRejectsOversize：超权重上限必须真的被这道门拒。
func TestOrderChainManualBoundsRejectsOversize(t *testing.T) {
	t.Parallel()

	bounds, err := ManualOrderBounds(BuiltinPolicy())
	require.NoError(t, err)
	chain, err := NewOrderChain(OrderChainConfig{Bounds: bounds})
	require.NoError(t, err)

	decision, err := chain.Evaluate(OrderChainRequest{
		Source:       SourceManualOrder,
		Symbol:       "000001.SZ",
		TargetWeight: 0.5, // BuiltinPolicy 的上限是 0.10
		Leverage:     ManualOrderLeverage,
		Price:        10,
		Equity:       1e6,
	})
	require.NoError(t, err)
	assert.True(t, decision.Allowed, "边界是**裁剪类**：超限裁到上限，不是拒绝")
	assert.True(t, decision.Clip.Clipped)
	assert.InDelta(t, 0.10, decision.Clip.Weight, 1e-9)
	assert.Equal(t, ChainVerdictAdjudicated, decision.Verdict())
}

// TestOrderChainApplicableButUnconfigured：声明适用却没配置 = 装配错误（不是放行）。
func TestOrderChainApplicableButUnconfigured(t *testing.T) {
	t.Parallel()

	chain, err := NewOrderChain(OrderChainConfig{})
	require.NoError(t, err)

	_, err = chain.Evaluate(OrderChainRequest{Source: SourceStrategyRun, Symbol: "600000.SH"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "声明")
	assert.Contains(t, err.Error(), "配置")
}

// TestFreshnessGate 覆盖否决类的第一道门（缺时戳 / 未来时戳 / 超龄 / 无预测腿）。
func TestFreshnessGate(t *testing.T) {
	t.Parallel()

	cfg := FreshnessConfig{MaxAge: 48 * time.Hour}
	decisionAt := day(2026, 12, 1).Add(9*time.Hour + 30*time.Minute)

	t.Run("缺决策时刻 ⇒ 拒", func(t *testing.T) {
		err := cfg.Check(FreshnessObservation{MarketDataAsOf: decisionAt.Add(-time.Minute)})
		assert.Error(t, err)
	})
	t.Run("行情时戳缺失 ⇒ 拒（缺时戳≠新鲜）", func(t *testing.T) {
		err := cfg.Check(FreshnessObservation{DecisionTime: decisionAt})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "缺时戳")
	})
	t.Run("行情未来时戳 ⇒ 拒", func(t *testing.T) {
		err := cfg.Check(FreshnessObservation{
			MarketDataAsOf: decisionAt.Add(time.Minute), DecisionTime: decisionAt,
		})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "未来时戳")
	})
	t.Run("行情超龄 ⇒ 拒", func(t *testing.T) {
		err := cfg.Check(FreshnessObservation{
			MarketDataAsOf: decisionAt.Add(-49 * time.Hour), DecisionTime: decisionAt,
		})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "过期")
	})
	t.Run("无预测腿 ⇒ 只判行情，且如实报告 absent", func(t *testing.T) {
		obs := FreshnessObservation{MarketDataAsOf: decisionAt.Add(-time.Minute), DecisionTime: decisionAt}
		require.NoError(t, cfg.Check(obs))
		assert.True(t, cfg.PredictionAbsent(obs), "没有预测不是「预测新鲜」")
	})
	t.Run("预测超龄 ⇒ 拒", func(t *testing.T) {
		err := cfg.Check(FreshnessObservation{
			PredictionAsOf: decisionAt.Add(-49 * time.Hour),
			MarketDataAsOf: decisionAt.Add(-time.Minute),
			DecisionTime:   decisionAt,
		})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "预测")
	})
	t.Run("阈值必须为正", func(t *testing.T) {
		assert.Error(t, FreshnessConfig{}.Check(FreshnessObservation{DecisionTime: decisionAt, MarketDataAsOf: decisionAt}))
	})
}

// TestTurnoverBudgetMustBeOpened 钉死「未开账 ≠ 无约束」。
//
// 独立复核 Q3-1：`e2e/v2` 的 helper 自己 `Budget().Reset(...)`，把「未开账」这条
// 依赖盖住了 —— 把「未开账 ⇒ 拒绝」改成「跳过换手门」时全仓仍绿。本用例**不预开账**，
// 直接走 `Firewall.Admit`，于是这条退化必然红。
func TestTurnoverBudgetMustBeOpened(t *testing.T) {
	t.Parallel()

	fw, err := NewFirewall(FirewallConfig{
		Bounds:                clipperBounds(),
		Freshness:             FreshnessConfig{MaxAge: 48 * time.Hour},
		Cooldown:              CooldownConfig{Scope: CooldownScopeSymbol, Window: 3},
		Breaker:               drawdownOnly(0.2),
		TurnoverDailyFraction: 0.5,
	})
	require.NoError(t, err, "装配期不要求已开账：开账是每个交易日由装配层驱动的")

	decision, err := fw.Admit(FirewallRequest{
		Symbol:       "600000.SH",
		Strategy:     "test",
		TargetWeight: 0.05,
		Leverage:     1,
		Price:        10,
		Equity:       1e7,
		ADT:          1e9,
		ADTAsOf:      day(2026, 12, 1),
		Freshness: FreshnessObservation{
			PredictionAsOf: day(2026, 12, 1).Add(9 * time.Hour),
			MarketDataAsOf: day(2026, 12, 1).Add(9*time.Hour + 25*time.Minute),
			DecisionTime:   day(2026, 12, 1).Add(9*time.Hour + 30*time.Minute),
		},
	})
	require.NoError(t, err)
	assert.False(t, decision.Allowed, "换手预算没开账就必须拒绝 —— 未开账不等于无约束")
	assert.Equal(t, GateTurnover, decision.Gate)
	assert.Contains(t, decision.Reason, "未初始化")
	assertZeroClip(t, decision.Clip, "被拒的订单不得产出权重")

	// 同一份请求，开账后必须放行（证明拒绝的理由是「未开账」而不是别的门）。
	require.NoError(t, fw.Chain().Budget().Reset(day(2026, 12, 1), 1e7))
	decision, err = fw.Admit(FirewallRequest{
		Symbol: "600000.SH", Strategy: "test", TargetWeight: 0.05, Leverage: 1,
		Price: 10, Equity: 1e7, ADT: 1e9,
		ADTAsOf: day(2026, 12, 1),
		Freshness: FreshnessObservation{
			PredictionAsOf: day(2026, 12, 1).Add(9 * time.Hour),
			MarketDataAsOf: day(2026, 12, 1).Add(9*time.Hour + 25*time.Minute),
			DecisionTime:   day(2026, 12, 1).Add(9*time.Hour + 30*time.Minute),
		},
	})
	require.NoError(t, err)
	assert.True(t, decision.Allowed, decision.Reason)
}

// TestOrderChainVerdict 钉死总体结论：不许只给逐门明细让调用方自己推。
//
// 判据（上级裁决）：把总体标记去掉、或让「全空」渲染成正常（adjudicated），本用例必红。
func TestOrderChainVerdict(t *testing.T) {
	t.Parallel()

	t.Run("全空 ⇒ not_adjudicated，并显式说明未经任何闸门裁决", func(t *testing.T) {
		// 适用集里的门全部未评估：直接构造裁决，而不是找一条「没有适用门」的来源
		// （2026-12-01 接线后手工单已有硬边界门，没有任何来源是全空的）。
		decision := OrderChainDecision{
			Allowed: true,
			Preset:  SourceManualOrder,
			Gates: []GateAssessment{
				{Gate: GateFreshness, Class: GateClassVeto, Position: 0, Status: GateStatusNotEvaluated, Reason: "x"},
				{Gate: GateBounds, Class: GateClassClip, Position: 4, Status: GateStatusNotEvaluated, Reason: "y"},
			},
		}

		assert.Equal(t, ChainVerdictNotAdjudicated, decision.Verdict(),
			"适用集里没有任何一道真的判过 ⇒ 空不等于通过")
		assert.Contains(t, decision.Summary(), "未经任何风控闸门裁决",
			"总体结论必须是一句能读的话，不能只是个枚举值")
	})

	t.Run("全过 ⇒ adjudicated，并报出评估门数", func(t *testing.T) {
		chain, req := freshStrategyChain(t)
		decision, err := chain.Evaluate(req)
		require.NoError(t, err)
		assert.Equal(t, ChainVerdictAdjudicated, decision.Verdict())
		assert.Contains(t, decision.Summary(), "6 道")
	})

	t.Run("被拒 ⇒ rejected，且总结点名那道门", func(t *testing.T) {
		chain, req := freshStrategyChain(t)
		tripChainBreaker(t, chain)
		decision, err := chain.Evaluate(req)
		require.NoError(t, err)
		assert.Equal(t, ChainVerdictRejected, decision.Verdict())
		assert.Contains(t, decision.Summary(), string(GateBreaker))
	})
}

// tripChainBreaker 把熔断状态机推到接管态。
func tripChainBreaker(t *testing.T, chain *OrderChain) {
	t.Helper()
	require.NoError(t, chain.Breaker().Observe(BreakerInput{
		Date: day(2026, 12, 1), Equity: 1e7, Drawdown: 0.5,
	}))
	require.True(t, chain.Breaker().Tripped())
}

// assertZeroClip 断言「没有产出权重」（Clip 含切片，不能直接用 == 比较）。
func assertZeroClip(t *testing.T, clip ClipResult, msg string) {
	t.Helper()
	assert.Empty(t, clip.Symbol, msg)
	assert.Zero(t, clip.Weight, msg)
	assert.Zero(t, clip.Quantity, msg)
	assert.False(t, clip.Clipped, msg)
	assert.Empty(t, clip.Reasons, msg)
}
