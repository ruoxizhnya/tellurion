package backtest

import (
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/fees"
	"github.com/stretchr/testify/assert"
)

// TestBacktestFeeConstants_AliasedToFees (S7-P1-4, ODR-043)
//
// pkg/backtest previously defined DefaultCommissionRate / DefaultStampTaxRate
// / DefaultTransferFeeRate / DefaultMinCommission / DefaultSlippageRate as
// independent literals that happened to match pkg/fees. That is a drift
// hazard: changing the rate in pkg/fees (the canonical source) would NOT
// propagate to pkg/backtest, causing backtest-vs-live P&L divergence.
//
// After S7-P1-4 the backtest constants are const-aliased to fees.Default*.
// This test guards the aliasing: if someone ever reverts a constant to an
// independent literal, this test fails immediately.
//
// 滑点（DefaultSlippageRate）自 contracts v0.14.0 起也是 fees.Default* 家族的一员：
// `fees.DefaultSlippageRate = FixedSlippageRate`（全系统单一默认 0.1%）。此处两条
// 断言（core 别名 + contracts 单一默认）合起来守「回测与模拟盘不再有两套默认」。
func TestBacktestFeeConstants_AliasedToFees(t *testing.T) {
	assert.Equal(t, fees.DefaultCommissionRate, DefaultCommissionRate,
		"backtest.DefaultCommissionRate must alias fees.DefaultCommissionRate")
	assert.Equal(t, fees.DefaultStampTaxRate, DefaultStampTaxRate,
		"backtest.DefaultStampTaxRate must alias fees.DefaultStampTaxRate")
	assert.Equal(t, fees.DefaultTransferFeeRate, DefaultTransferFeeRate,
		"backtest.DefaultTransferFeeRate must alias fees.DefaultTransferFeeRate")
	assert.Equal(t, fees.DefaultMinCommission, DefaultMinCommission,
		"backtest.DefaultMinCommission must alias fees.DefaultMinCommission")
	// V-40 收口（2026-12-01）+ contracts v0.14.0：滑点是**全系统单一默认**。
	//
	// 历史：core 引擎默认曾是 0.0001（别名 fees.DefaultSlippageRate），而撮合
	// 实际用 fees.FixedSlippageRate（0.001）—— 同一个 run 里进场付 0.1%、止损
	// 出场付 0.01%。core 先收成「引擎默认 = 撮合口径」（`4fab448`），contracts
	// v0.14.0 再把 `fees.DefaultSlippageRate` 本身改成 `= FixedSlippageRate`。
	//
	// 现在两侧都必须指向同一个值，任一侧再分叉（例如有人把 contracts 的默认
	// 改回 0.0001，或在这里换回别名）本条即红 —— 这就是「单一默认」的守卫。
	assert.Equal(t, fees.FixedSlippageRate, DefaultSlippageRate,
		"backtest.DefaultSlippageRate must alias fees.FixedSlippageRate (引擎生效默认 = 撮合口径)")
	assert.Equal(t, fees.FixedSlippageRate, fees.DefaultSlippageRate,
		"contracts v0.14.0 起 fees.DefaultSlippageRate 必须是单一默认（= FixedSlippageRate）；"+
			"它若被改回 0.0001，回测(0.1%)与模拟盘(0.01%)的对比会再次失真")
	assert.Equal(t, DefaultSlippageRate, fees.DefaultSlippageRate,
		"core 默认与 contracts 默认必须是同一个值（全系统单一默认，无分域）")
}
