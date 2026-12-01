package backtest

// V-40 收口：滑点默认值的**单一口径**。
//
// 修的是「两套默认值并存」：撮合（执行服务 fixed 模型）未配置时用
// fees.FixedSlippageRate（0.1%），而 backtest.Config 的默认曾是
// fees.DefaultSlippageRate（0.01%）—— 同一个 run 里进场付 0.1%、止损/止盈
// 出场（走 tracker.ExecuteTrade）付 0.01%，而配置里写 0.0001 既不等于「不
// 配置」，也不等于配置文档声称的默认值。
//
// 本文件的用例承接并收紧了 REV-19 的装配腿（原 engine_rev19_slippage_test.go
// 的两条断言），钉三件事：
//  1. 未配置 ⇒ 配置默认值 == 执行服务实际口径 == fees.FixedSlippageRate；
//  2. 显式配置 ⇒ 两条路径同值（既不出现「配了 0.0001 实际跑 0.001」，也不
//     出现「配了却只有一条路径跟随」）；
//  3. 锁定闸门读口（EffectiveCostCaliber）读到的值 == 配置值 == 执行值。
//
// 破坏验证：把 DefaultSlippageRate 改回 fees.DefaultSlippageRate，或把
// execConfig.SlippageRate 删掉（回到「传 0 让执行服务回落」），用例即复红。

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/fees"
	"github.com/ruoxizhnya/tellurion-kit/logging"
	"tellurion/pkg/backtest/execution"
)

// newEngineWithSlippage 造一个只关心滑点装配的引擎（其余配置取默认）。
// rate == 0 表示「不配置」，由引擎自己填默认值。
func newEngineWithSlippage(t *testing.T, rate float64) *Engine {
	t.Helper()
	v := viper.New()
	if rate > 0 {
		v.Set("backtest.slippage_rate", rate)
	}
	// 复用 engine_accessors_test.go 的 mockProvider（空实现，本测试不取数）。
	eng, err := NewEngine(v, &mockProvider{name: "v40-slippage"}, logging.WithContext(map[string]any{}))
	require.NoError(t, err)
	return eng
}

// slippageCaliberOf 取一条 run 会用到的滑点：配置值 + 执行服务值 + 闸门读口。
func slippageCaliberOf(t *testing.T, eng *Engine) (configRate, serviceRate, caliberRate float64) {
	t.Helper()
	svc, ok := eng.ExecutionBridge().Get().(*execution.BacktestExecutionService)
	require.True(t, ok, "默认执行服务应是 *execution.BacktestExecutionService")
	caliberRate, _ = eng.EffectiveCostCaliber()
	return eng.config.SlippageRate, svc.Config().SlippageRate, caliberRate
}

func TestSlippageCaliber_UnsetEqualsConfigDefaultEqualsService(t *testing.T) {
	t.Parallel()

	eng := newEngineWithSlippage(t, 0)
	cfgRate, svcRate, caliberRate := slippageCaliberOf(t, eng)

	assert.Equal(t, fees.FixedSlippageRate, DefaultSlippageRate,
		"引擎默认必须直接取撮合口径（fees.FixedSlippageRate），不得再自造第二套默认")
	assert.Equal(t, fees.FixedSlippageRate, cfgRate, "未配置时的配置默认值必须是 0.1%")
	assert.Equal(t, fees.FixedSlippageRate, svcRate, "未配置时执行服务的实际口径必须等于配置默认值")
	assert.Equal(t, cfgRate, caliberRate, "锁定闸门读到的口径必须等于配置值（同一真相）")
}

func TestSlippageCaliber_ExplicitValueReachesBothPaths(t *testing.T) {
	t.Parallel()

	// 0.0001 是**显式配置**：必须真的生效（两条路径同值），而不是被另一套
	// 默认值覆盖成 0.1%。
	eng := newEngineWithSlippage(t, 0.0001)
	cfgRate, svcRate, caliberRate := slippageCaliberOf(t, eng)

	assert.Equal(t, 0.0001, cfgRate, "显式配置的滑点必须原样留在配置里")
	assert.Equal(t, 0.0001, svcRate, "显式配置的滑点必须原样到达执行服务")
	assert.Equal(t, 0.0001, caliberRate, "锁定闸门读到的口径必须等于显式配置值")
}

func TestSlippageCaliber_WithOptionsConstructorSharesTheSameDefault(t *testing.T) {
	t.Parallel()

	eng, err := NewEngineWithOptions(Config{}, &mockProvider{name: "v40-caliber"})
	require.NoError(t, err)
	cfgRate, svcRate, caliberRate := slippageCaliberOf(t, eng)

	assert.Equal(t, fees.FixedSlippageRate, cfgRate)
	assert.Equal(t, fees.FixedSlippageRate, svcRate,
		"NewEngineWithOptions 此前根本不把滑点交给执行服务（执行服务回落同值纯属巧合），现在必须显式同值")
	assert.Equal(t, cfgRate, caliberRate)
}
