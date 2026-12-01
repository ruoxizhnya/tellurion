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
			"流动性门不适用时参与率必须留空，不许编一个上限")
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
