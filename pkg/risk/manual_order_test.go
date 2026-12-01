package risk

// 手工单硬边界接线的判据（2026-12-01）。
//
// 三条要钉住的事实：
//  1. 校验按门拆开：权重/杠杆组齐即可让边界门装配，参与率只在流动性门适用时要求；
//  2. 边界从 `CheckOrder` 的同一份限额派生（单一真相，不另读配置）；
//  3. 杠杆 1 是**结构性事实**（本通道无融资字段），不是可被静默改写的默认值。

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	contractsrisk "github.com/ruoxizhnya/tellurion-contracts/risk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBoundsValidationSplitByGate(t *testing.T) {
	t.Parallel()

	// 手工单形态：有版本、有权重上限、有杠杆（结构性 1），没有参与率。
	manualOnly := Bounds{
		MaxPositionWeight: 0.10,
		MaxLeverage:       ManualOrderLeverage,
		BoundsVersion:     "manual-order-builtin-default",
	}

	assert.NoError(t, manualOnly.ValidateWeightLeverage(),
		"边界门只看权重与杠杆：参与率缺失不得拦住它")
	assert.Error(t, manualOnly.ValidateParticipation(),
		"流动性门必须要求参与率，不能拿 0 当「无约束」")
	assert.Error(t, manualOnly.Validate(),
		"整体校验仍要求两组俱全（Clip/EvaluateClip 这种双门调用方用）")

	missingVersion := manualOnly
	missingVersion.BoundsVersion = ""
	assert.Error(t, missingVersion.ValidateWeightLeverage(), "没有版本号的口径必须拒")

	badLeverage := manualOnly
	badLeverage.MaxLeverage = 0.5
	assert.Error(t, badLeverage.ValidateWeightLeverage(), "杠杆上限必须 >=1")
}

func TestManualOrderBoundsFromPolicy(t *testing.T) {
	t.Parallel()

	t.Run("出厂限额 ⇒ 权重取 policy、版本用显式标签、杠杆结构性 1", func(t *testing.T) {
		policy := BuiltinPolicy()
		bounds, err := ManualOrderBounds(policy)
		require.NoError(t, err)

		assert.InDelta(t, policy.Config.MaxPositionWeight, bounds.MaxPositionWeight, 1e-12,
			"权重上限必须与 CheckOrder 同一份限额")
		assert.Equal(t, ManualOrderLeverage, bounds.MaxLeverage)
		assert.Equal(t, "manual-order-builtin-default", bounds.BoundsVersion)
		assert.Zero(t, bounds.ParticipationCap,
			"上限未登记（participation_cap 缺键）时参与率必须留空，不许编一个上限")
		assert.NoError(t, bounds.ValidateWeightLeverage())
		assert.NotEmpty(t, bounds.VersionHash(), "内容摘要必须可算（审计兜底）")
	})

	t.Run("接入 risk 服务 ⇒ 版本用快照内容地址", func(t *testing.T) {
		policy := BuiltinPolicy()
		policy.ParameterBoundsVersionHash = "sha256:abc123"
		bounds, err := ManualOrderBounds(policy)
		require.NoError(t, err)
		assert.Equal(t, "sha256:abc123", bounds.BoundsVersion)
	})

	t.Run("拿不到权重上限 ⇒ 拒绝装配（不补默认）", func(t *testing.T) {
		policy := BuiltinPolicy()
		policy.Config.MaxPositionWeight = 0
		_, err := ManualOrderBounds(policy)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "单票权重上限")
	})
}

// TestManualOrderParticipationCapThreeState 钉住 `v0.22.0` 的三种状态（不得混成一个）：
//   - `not_configured`：`participation_cap` 未登记（nil）⇒ 门**不在适用集**，
//     不 503、不阻塞下单，reason 点名「未登记」；
//   - `not_evaluated`：上限已登记 ⇒ 门进适用集，但本链没有 ADT 读数 ⇒ 记
//     `not_evaluated` 并点名缺读数（仍放行，不当作「额度无限」）；
//   - `reject`：超限 ⇒ 拒，reason 说得出参与率与 ADT。
//
// 503 只用于「preset 声明适用、但链上没有配置」那一种（把 nil 做成 503 会让
// 治理面没登记一个值变成每张手工单都停机）。
func TestManualOrderParticipationCapThreeState(t *testing.T) {
	t.Parallel()

	policyWithCap := func(v float64) Policy {
		p := BuiltinPolicy()
		p.ParameterBounds = &contractsrisk.ParameterBounds{
			ParticipationCap: &v, BoundsVersion: "pb-v1",
		}
		p.ParameterBoundsVersionHash = "sha256:pb-v1"
		return p
	}
	manualReq := func() OrderChainRequest {
		return OrderChainRequest{
			Source:       SourceManualOrder,
			Symbol:       "600000.SH",
			TargetWeight: 0.05,
			Leverage:     ManualOrderLeverage,
			Price:        10,
			Equity:       1e6,
		}
	}

	t.Run("未登记（nil）⇒ 门不在适用集，不 503、不阻塞", func(t *testing.T) {
		bounds, err := ManualOrderBounds(BuiltinPolicy())
		require.NoError(t, err)
		require.Zero(t, bounds.ParticipationCap, "nil 必须留 0（= 本链没有流动性门）")

		chain, err := NewOrderChain(OrderChainConfig{Bounds: bounds})
		require.NoError(t, err)
		decision, err := chain.Evaluate(manualReq())
		require.NoError(t, err, "未登记不得变成装配错误（503）")
		assert.True(t, decision.Allowed)

		liquidity, ok := decision.Assessment(GateLiquidity)
		require.True(t, ok, "逐门明细必须含流动性门（未评估也要出现）")
		assert.Equal(t, GateStatusNotEvaluated, liquidity.Status)
		assert.Contains(t, liquidity.Reason, "未登记")
	})

	t.Run("503 只用于「声明适用却没配置」", func(t *testing.T) {
		bounds, err := ManualOrderBounds(BuiltinPolicy()) // 未登记 ⇒ 链上没配流动性门
		require.NoError(t, err)
		preset, err := ManualOrderPresetWith(GateLiquidity) // 却声明它适用
		require.NoError(t, err)
		chain, err := NewOrderChain(OrderChainConfig{Bounds: bounds, Presets: []GatePreset{preset}})
		require.NoError(t, err)

		_, err = chain.Evaluate(manualReq())
		require.Error(t, err, "声明适用却没配置必须是装配错误（503），不是放行也不是业务拒绝")
		assert.Contains(t, err.Error(), "没有它的配置")
	})

	t.Run("登记了上限但链上没有 ADT 读数 ⇒ not_evaluated，不阻塞", func(t *testing.T) {
		bounds, err := ManualOrderBounds(policyWithCap(0.1))
		require.NoError(t, err)
		require.InDelta(t, 0.1, bounds.ParticipationCap, 1e-12, "登记的上限必须进 Bounds")

		preset, err := ManualOrderPresetWith(GateLiquidity)
		require.NoError(t, err)
		chain, err := NewOrderChain(OrderChainConfig{Bounds: bounds, Presets: []GatePreset{preset}})
		require.NoError(t, err)

		decision, err := chain.Evaluate(manualReq()) // ADT 留零：本链没有取数口
		require.NoError(t, err)
		assert.True(t, decision.Allowed, "不可判不等于拒绝：不能拿缺一个取数口把每张手工单打掉")

		liquidity, ok := decision.Assessment(GateLiquidity)
		require.True(t, ok)
		assert.Equal(t, GateStatusNotEvaluated, liquidity.Status, "不可判不得记 pass（会被读成「额度够」）")
		assert.Contains(t, liquidity.Reason, "ADT")
		assert.Contains(t, liquidity.Reason, "不可判")
	})

	t.Run("超限 ⇒ reject，reason 说得出参与率与 ADT", func(t *testing.T) {
		bounds, err := ManualOrderBounds(policyWithCap(0.1))
		require.NoError(t, err)
		preset, err := ManualOrderPresetWith(GateLiquidity)
		require.NoError(t, err)
		chain, err := NewOrderChain(OrderChainConfig{Bounds: bounds, Presets: []GatePreset{preset}})
		require.NoError(t, err)

		req := manualReq()
		req.ADT = 5 // 5 股 × 10% = 0 股 ⇒ 不足 1 股
		req.ADTAsOf = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		decision, err := chain.Evaluate(req)
		require.NoError(t, err)
		assert.False(t, decision.Allowed)
		assert.Equal(t, GateLiquidity, decision.Gate)
		assert.Contains(t, decision.Reason, "参与率")
		assert.Contains(t, decision.Reason, "5")
	})

	t.Run("pass 说得出参与率、ADT 与哪一天", func(t *testing.T) {
		bounds, err := ManualOrderBounds(policyWithCap(0.1))
		require.NoError(t, err)
		preset, err := ManualOrderPresetWith(GateLiquidity)
		require.NoError(t, err)
		chain, err := NewOrderChain(OrderChainConfig{Bounds: bounds, Presets: []GatePreset{preset}})
		require.NoError(t, err)

		req := manualReq()
		req.ADT = 1e6
		req.ADTAsOf = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		decision, err := chain.Evaluate(req)
		require.NoError(t, err)
		require.True(t, decision.Allowed, decision.Reason)

		liquidity, ok := decision.Assessment(GateLiquidity)
		require.True(t, ok)
		assert.Equal(t, GateStatusPass, liquidity.Status)
		assert.Contains(t, liquidity.Reason, "participation=0.1")
		assert.Contains(t, liquidity.Reason, "asof=2026-12-01")
	})

	t.Run("显式非法值 ⇒ 装配失败（不进门，也不悄悄当未登记）", func(t *testing.T) {
		for _, v := range []float64{0, -0.1, 1.5} {
			_, err := ManualOrderBounds(policyWithCap(v))
			require.Error(t, err, "非法参与率上限 %v 必须在装配期失败", v)
			assert.Contains(t, err.Error(), "参与率上限")
		}
	})
}

// TestOrderTargetWeightFailClosed：折不出权重时必须报错，绝不当成「权重 0 合法」。
func TestOrderTargetWeightFailClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	ok := stubFacts{equity: 1e6, ref: 10}

	weight, ref, equity, err := OrderTargetWeight(ctx, ok, "600000.SH", 1000, 10)
	require.NoError(t, err)
	assert.InDelta(t, 1000*10/1e6, weight, 1e-12)
	assert.InDelta(t, 10, ref, 1e-12)
	assert.InDelta(t, 1e6, equity, 1e-12)

	_, _, _, err = OrderTargetWeight(ctx, nil, "600000.SH", 1000, 10)
	assert.Error(t, err, "缺读取面不得当成权重 0")

	_, _, _, err = OrderTargetWeight(ctx, stubFacts{equity: 0, ref: 10}, "600000.SH", 1000, 10)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "权益")

	_, _, _, err = OrderTargetWeight(ctx, stubFacts{equity: 1e6, ref: 0}, "600000.SH", 1000, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "参考价")
}

// stubFacts 是 AccountFacts 的最小桩。
type stubFacts struct {
	equity float64
	ref    float64
	err    error
}

func (s stubFacts) AccountView(context.Context) (AccountView, error) {
	return AccountView{Equity: s.equity}, s.err
}

func (s stubFacts) ReferencePrice(context.Context, string) (float64, error) {
	return s.ref, s.err
}

// TestManualOrderLeverageIsStructuralFact 钉住「1 是结构事实」的表述。
//
// 它不测数值（数值由 `TestManualOrderRequestHasNoLeverageField` 守），而是确保
// 常量本身没被改成「可配置」的形状，且注释里带着「无融资通道」的事实依据。
func TestManualOrderLeverageIsStructuralFact(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 1.0, ManualOrderLeverage)
	source := readPackageFile(t, "manual_order.go")
	assert.Contains(t, source, "结构性",
		"杠杆 1 必须写明是结构事实 —— 否则它就是下一个「0 等于不限」")
	assert.Contains(t, source, "融资",
		"必须写明依据：提单接口没有融资字段")
	assert.False(t, strings.Contains(source, "ManualOrderLeverage = 0."),
		"杠杆口径不得被改成可调的小数")
}

// readPackageFile 读本包源文件（判据用；只读不写）。
func readPackageFile(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(name)
	require.NoError(t, err)
	require.NotEmpty(t, content, "%s 读不到内容 —— 判据会空转", name)
	return string(content)
}
