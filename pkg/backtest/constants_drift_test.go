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
// 例外：DefaultSlippageRate 别名的是 fees.FixedSlippageRate（撮合口径，0.1%），
// 不是 fees.DefaultSlippageRate（0.01%，模拟盘建议值）。理由见下方断言处的
// V-40 注释 —— 引擎的「默认值」必须等于它实际撮合用的值。
func TestBacktestFeeConstants_AliasedToFees(t *testing.T) {
	assert.Equal(t, fees.DefaultCommissionRate, DefaultCommissionRate,
		"backtest.DefaultCommissionRate must alias fees.DefaultCommissionRate")
	assert.Equal(t, fees.DefaultStampTaxRate, DefaultStampTaxRate,
		"backtest.DefaultStampTaxRate must alias fees.DefaultStampTaxRate")
	assert.Equal(t, fees.DefaultTransferFeeRate, DefaultTransferFeeRate,
		"backtest.DefaultTransferFeeRate must alias fees.DefaultTransferFeeRate")
	assert.Equal(t, fees.DefaultMinCommission, DefaultMinCommission,
		"backtest.DefaultMinCommission must alias fees.DefaultMinCommission")
	// V-40 收口（2026-12-01）：滑点是**有意的例外**。引擎的生效默认必须与
	// 撮合口径一致（fees.FixedSlippageRate，0.1%），而不是 paper/模拟盘的
	// 建议值 fees.DefaultSlippageRate（0.01%）—— 后者留在 contracts 给模拟盘用。
	// 这条从「别名默认值」改成「别名撮合口径」，正是因为两套默认并存会让同一个
	// run 里进场与止损出场付两种滑点，而配置默认值又不等于生效值。
	assert.Equal(t, fees.FixedSlippageRate, DefaultSlippageRate,
		"backtest.DefaultSlippageRate must alias fees.FixedSlippageRate (引擎生效默认 = 撮合口径)")
	assert.NotEqual(t, fees.DefaultSlippageRate, DefaultSlippageRate,
		"引擎默认不得再等于 fees.DefaultSlippageRate（0.01%）——那会退回「配置默认 ≠ 实际撮合」的两套默认")
}
