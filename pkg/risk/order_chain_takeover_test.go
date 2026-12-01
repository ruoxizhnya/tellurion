package risk

// 熔断门在手工单上的接线判据（2026-12-01 裁决）：
//
//   - 接管态 active 或**读不到** ⇒ reject（硬否决，理由必须点明是接管态）；
//   - 接管态 clear ⇒ 该门记 `not_evaluated`，reason 写清「接管态已核查为 clear；
//     阈值触发因无权益观测生产者为不可判」—— 查过一半不得冒充判过；
//   - 判定「只裁决接管态」却没挂读面 ⇒ 装配错误（不是业务拒绝，也不是 clear）。
//
// 破坏方式：把 clear 记成 pass、把未挂读面当成 clear、把读失败折成未接管 —— 三种
// 都会让下面的子用例红。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// manualChainWithTakeover 装配一条「硬边界 + 熔断（只裁决接管态）」的手工单链，
// 并把读面挂上、按 store 的状态加载一次（与生产装配同序）。读面夹具复用
// `breaker_persist_test.go` 的 `fakeTakeoverStore`（可注入 active / 读失败）。
func manualChainWithTakeover(t *testing.T, store TakeoverStore) *OrderChain {
	t.Helper()
	chain, err := NewOrderChain(OrderChainConfig{
		Bounds:  clipperBounds(),
		Breaker: BreakerConfig{TakeoverOnly: true},
		Presets: []GatePreset{ManualOrderPresetWithBreakerTakeover()},
	})
	require.NoError(t, err)
	require.NoError(t, chain.Breaker().AttachTakeoverStore(store, TakeoverScopeDefault))
	// 读失败不阻止装配（生产里也只记日志）：状态会落 unknown，由判据断言它被拒。
	_ = chain.Breaker().LoadTakeover(context.Background())
	return chain
}

func manualRequest() OrderChainRequest {
	return OrderChainRequest{
		Source:       SourceManualOrder,
		Symbol:       "600000.SH",
		TargetWeight: 0.05,
		Leverage:     ManualOrderLeverage,
		Price:        10,
		Equity:       1e6,
	}
}

func TestManualOrderBreakerTakeoverGate(t *testing.T) {
	t.Parallel()

	t.Run("接管态 clear ⇒ 熔断门仍是 not_evaluated，不得记 pass", func(t *testing.T) {
		chain := manualChainWithTakeover(t, &fakeTakeoverStore{})

		decision, err := chain.Evaluate(manualRequest())
		require.NoError(t, err)

		breaker, ok := decision.Assessment(GateBreaker)
		require.True(t, ok, "熔断门必须出现在逐门明细里")
		assert.Equal(t, GateStatusNotEvaluated, breaker.Status,
			"只核查了接管态就报 pass = 把「查过」冒充成「判过」")
		assert.Contains(t, breaker.Reason, "接管态", "reason 必须点明查过的是接管态")
		assert.Contains(t, breaker.Reason, "阈值触发", "reason 必须点明阈值触发仍不可判")

		// 计数的诚实代价：evaluated 仍然只算硬边界那一项。
		assert.Equal(t, ChainVerdictAdjudicated, decision.Verdict(), "硬边界真判过，整链仍是「已裁决」")
		evaluated := 0
		for _, gate := range decision.Gates {
			if gate.Status == GateStatusPass || gate.Status == GateStatusReject {
				evaluated++
			}
		}
		assert.Equal(t, 1, evaluated, "只有硬边界算评估过；熔断门不得被算进 evaluated")
	})

	t.Run("接管态 active ⇒ reject，理由点明接管", func(t *testing.T) {
		chain := manualChainWithTakeover(t, &fakeTakeoverStore{
			has: true,
			rec: TakeoverRecord{Scope: TakeoverScopeDefault, Active: true, TrippedBy: "max_drawdown 0.12 >= 0.1"},
		})

		decision, err := chain.Evaluate(manualRequest())
		require.NoError(t, err)
		assert.False(t, decision.Allowed)
		assert.Equal(t, GateBreaker, decision.Gate)
		assert.Contains(t, decision.Reason, "接管")
	})

	t.Run("接管态读不到 ⇒ reject（未知不等于未接管）", func(t *testing.T) {
		chain := manualChainWithTakeover(t, &fakeTakeoverStore{
			loadErr: errors.New("connection refused"),
		})

		decision, err := chain.Evaluate(manualRequest())
		require.NoError(t, err)
		assert.False(t, decision.Allowed)
		assert.Equal(t, GateBreaker, decision.Gate)
		assert.True(t, strings.Contains(decision.Reason, "不可读") || strings.Contains(decision.Reason, "未知"),
			"读失败必须说成「不可读/未知」，不能折成「未接管」：%s", decision.Reason)
	})

	t.Run("声明只裁决接管态却没挂读面 ⇒ 装配错误（不是 clear）", func(t *testing.T) {
		chain, err := NewOrderChain(OrderChainConfig{
			Bounds:  clipperBounds(),
			Breaker: BreakerConfig{TakeoverOnly: true},
			Presets: []GatePreset{ManualOrderPresetWithBreakerTakeover()},
		})
		require.NoError(t, err)

		_, evalErr := chain.Evaluate(manualRequest())
		require.Error(t, evalErr, "没挂读面还声明适用 = 装配错误，必须 503 而不是判过")
		assert.Contains(t, evalErr.Error(), "没接线不等于查过")
	})

	t.Run("默认适用集（读面未接线）下熔断门仍是不适用", func(t *testing.T) {
		chain, err := NewOrderChain(OrderChainConfig{Bounds: clipperBounds()})
		require.NoError(t, err)

		decision, err := chain.Evaluate(manualRequest())
		require.NoError(t, err)
		breaker, ok := decision.Assessment(GateBreaker)
		require.True(t, ok)
		assert.Equal(t, GateStatusNotEvaluated, breaker.Status)
		assert.Contains(t, breaker.Reason, "CORE-V2-W5-V42-MANUAL-ORDER-SOURCES",
			"不适用原因必须仍点名 P0 前置单")
	})
}

// TestManualOrderPresetWithBreakerTakeover 钉死这套适用集的内容：只多熔断一道，
// 且不适用原因必须随之消失（不许「既声明适用又留着不适用」）。
func TestManualOrderPresetWithBreakerTakeover(t *testing.T) {
	t.Parallel()

	preset := ManualOrderPresetWithBreakerTakeover()
	require.NoError(t, preset.Validate())
	assert.Equal(t, SourceManualOrder, preset.Source)

	var gates []Gate
	for _, step := range preset.Applicable {
		gates = append(gates, step.Gate)
	}
	assert.Equal(t, []Gate{GateBreaker, GateBounds}, gates, "顺序必须与整链一致（熔断在边界之前）")
	assert.Empty(t, preset.NotEvaluated[GateBreaker], "已适用的门不得再写「不适用」")
	require.Len(t, preset.NotEvaluated, len(GateOrderSteps())-2)
	for _, gate := range []Gate{GateFreshness, GateCooldown, GateTurnover, GateLiquidity} {
		assert.Contains(t, preset.NotEvaluated[gate], "CORE-V2-W5-V42-MANUAL-ORDER-SOURCES",
			"%s 的不适用原因必须仍点名 P0 前置单", gate)
	}
}
