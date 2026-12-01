// E-V29-2 的构造路径判据：表达式策略在 `New*` 阶段就拒绝非法表达式/词表外配置，
// 不会先返回一个「看起来能用」的实例再去第一个 bar 上炸。
//
// 本文件用外部测试包（strategy_test）以便 import 子包 expression —— 子包
// 反过来 import 本包，内部测试包会成环，外部测试包不会。
package strategy_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/strategy"
	"tellurion/pkg/strategy/expression"
)

// TestFailFast_ConstructionPath 钉住构造期拒绝，并确认错误仍是结构化的。
func TestFailFast_ConstructionPath(t *testing.T) {
	t.Run("NewSignalGenerator 拒绝非法表达式", func(t *testing.T) {
		gen, err := expression.NewSignalGenerator(expression.SignalConfig{Expression: "cs_rank(close"})
		require.Error(t, err)
		assert.Nil(t, gen, "失败时不得返回可运行生成器")

		require.ErrorIs(t, err, strategy.ErrInvalidExpression)
		require.ErrorIs(t, err, strategy.ErrStrategyDefinition)
		var issue *strategy.InputError
		require.ErrorAs(t, err, &issue)
		assert.Equal(t, "signal.expression", issue.Field)
		assert.Contains(t, err.Error(), "修法：")
	})

	t.Run("NewSignalGenerator 拒绝词表外 action", func(t *testing.T) {
		gen, err := expression.NewSignalGenerator(expression.SignalConfig{
			Expression: "close > 0",
			Action:     "hold",
		})
		require.Error(t, err)
		assert.Nil(t, gen)

		require.ErrorIs(t, err, strategy.ErrInvalidStrategyConfig)
		var issue *strategy.InputError
		require.ErrorAs(t, err, &issue)
		assert.Equal(t, "signal.action", issue.Field)
	})

	t.Run("NewExpressionStrategy 在构造期即失败", func(t *testing.T) {
		strat, err := expression.NewExpressionStrategy("bad", expression.ExpressionStrategyConfig{
			SignalCfg: expression.SignalConfig{Expression: "close >"},
		})
		require.Error(t, err, "非法表达式必须在构造期失败，而不是到 Generate 才炸")
		assert.Nil(t, strat)

		var issue *strategy.InputError
		require.ErrorAs(t, err, &issue, "外层 %%w 包装后仍须能取出结构化错误")
		assert.Equal(t, strategy.OwnerStrategyDefinition, issue.Owner)
	})

	t.Run("合法表达式在构造期放行", func(t *testing.T) {
		gen, err := expression.NewSignalGenerator(expression.SignalConfig{
			Expression: "cs_rank(close) > 0.8",
			Action:     "buy",
		})
		require.NoError(t, err)
		require.NotNil(t, gen)
	})
}
