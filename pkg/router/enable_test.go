package router

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// goodReport 是三条判据都成立的那份报告（训练/评估分段相接不重叠、增益为正、摘要可复算）。
func goodReport(t *testing.T) OOSReport {
	t.Helper()
	report, err := BlendOOS(oosFixture(), fixtureSplit(), OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}})
	require.NoError(t, err)
	require.True(t, report.Passed)
	return report
}

// TestEnablementGrantsWhenAllThreeHold 三条都成立才启用，且启用是显式动作。
func TestEnablementGrantsWhenAllThreeHold(t *testing.T) {
	report := goodReport(t)

	en := Gate(report, GateConfig{})
	require.True(t, en.Enabled(), "三条判据都成立时门禁必须放行：%v", en.Reasons())
	require.Len(t, en.Conditions, 3)
	for _, c := range en.Conditions {
		assert.True(t, c.OK, "%s 应为通过：%s", c.Name, c.Detail)
	}
	assert.Equal(t, report.Weights.Digest, en.WeightsDigest)
	assert.Equal(t, report.EvalDigest, en.EvalDigest)

	active, err := Activate(report, en)
	require.NoError(t, err)
	assert.True(t, active.Enabled())

	weights, ok := active.Weights()
	require.True(t, ok)
	assert.Equal(t, report.Weights.Digest, weights.Digest)

	alloc, err := active.Route(1000, 10)
	require.NoError(t, err)
	assert.InDelta(t, 1000, Total(alloc), 1e-9, "启用后的路由仍然分毫不差")
}

// TestEnablementRejectsNoGain 是「无增益仍启用必须红」的落点。
//
// 训练段说 alpha 最好、评估段却反转 —— 增益为负。门禁必须拒绝，且 `Activate` 不能给出
// 任何可执行权重（不是警告后继续）。
func TestEnablementRejectsNoGain(t *testing.T) {
	reversed := []StrategyReturns{
		{Strategy: "alpha", Returns: flatThen(0.0020, -0.0010)},
		{Strategy: "beta", Returns: flatThen(0.0005, 0.0005)},
		{Strategy: "gamma", Returns: flatThen(-0.0010, 0.0020)},
	}
	report, buildErr := BlendOOS(reversed, fixtureSplit(), OOSConfig{Blend: BlendConfig{Shrinkage: 0.5}})
	require.ErrorIs(t, buildErr, ErrNoOOSGain, "夹具前提：这份报告本身就该因无增益被拒")

	en := Gate(report, GateConfig{})
	assert.False(t, en.Enabled(), "无增益不得启用")
	assert.False(t, en.Conditions[0].OK, "oos_gain 判据必须红")
	assert.Contains(t, strings.Join(en.Reasons(), "\n"), ConditionOOSGain)

	active, err := Activate(report, en)
	assert.ErrorIs(t, err, ErrNotEnabled)
	assert.False(t, active.Enabled(), "门禁不过时拿到的凭证必须不可用")
	_, ok := active.Weights()
	assert.False(t, ok, "门禁不过时不得交出任何权重")
	_, err = active.Route(1000, 10)
	assert.ErrorIs(t, err, ErrNotEnabled)
}

// TestEnablementRejectsOverlappingSegments 分段重叠必须在启用时再判一次，而不是只信建报告时。
func TestEnablementRejectsOverlappingSegments(t *testing.T) {
	report := goodReport(t)
	report.Split.Eval.Start = report.Split.Train.End - 1 // 训练段压进评估段

	en := Gate(report, GateConfig{})
	assert.False(t, en.Enabled())
	require.Len(t, en.Conditions, 3)
	assert.False(t, en.Conditions[1].OK, "segments_disjoint 判据必须红：%s", en.Conditions[1].Detail)
	assert.Contains(t, en.Conditions[1].Detail, "重叠")

	_, err := Activate(report, en)
	assert.ErrorIs(t, err, ErrNotEnabled)
}

// TestEnablementRejectsTamperedWeights 摘要不可复算（被改过）不得启用。
func TestEnablementRejectsTamperedWeights(t *testing.T) {
	report := goodReport(t)
	report.Weights.Weights[0].Weight += 0.01

	en := Gate(report, GateConfig{})
	assert.False(t, en.Enabled())
	assert.False(t, en.Conditions[2].OK, "digest_verifiable 判据必须红：%s", en.Conditions[2].Detail)
	assert.Contains(t, strings.Join(en.Reasons(), "\n"), ConditionDigestVerifiable)
}

// TestEnablementComputedIsNotActive 钉住「算出来 ≠ 生效」。
//
// 零值 Active 不可用；一份通过门禁的报告也只有在 Activate 之后才有可执行句柄。
func TestEnablementComputedIsNotActive(t *testing.T) {
	var zero Active
	assert.False(t, zero.Enabled(), "零值 Active 必须是未启用")
	_, ok := zero.Weights()
	assert.False(t, ok)
	_, err := zero.Route(1000, 10)
	assert.ErrorIs(t, err, ErrNotEnabled)

	// 报告本身已经是「算出来」的状态：它可通过门禁，但不带任何启用态。
	report := goodReport(t)
	assert.False(t, Gate(report, GateConfig{MinGain: 1}).Enabled(), "门槛收紧后同一份报告不得继续算数")
}

// TestEnablementMismatchRejected 凭证必须与这份报告绑定（拿 A 的凭证启 B 必须红）。
func TestEnablementMismatchRejected(t *testing.T) {
	base := goodReport(t)
	en := Gate(base, GateConfig{})
	require.True(t, en.Enabled())

	t.Run("评估段被换掉", func(t *testing.T) {
		other := base
		other.EvalDigest = "0000000000000000000000000000000000000000000000000000000000000000"
		_, err := Activate(other, en)
		assert.ErrorIs(t, err, ErrEnablementMismatch)
	})

	t.Run("权重被换掉", func(t *testing.T) {
		other := base
		tampered := base.Weights
		tampered.Weights = append([]Weight(nil), base.Weights.Weights...)
		tampered.Weights[0].Weight += 0.01
		other.Weights = tampered
		_, err := Activate(other, en)
		assert.ErrorIs(t, err, ErrEnablementMismatch)
	})
}
