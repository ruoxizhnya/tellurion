// E-V29-2 的 fail-fast 判据（I-V29.P3）：非法表达式 / 缺参数必须在**执行前**
// 报错，且错误可按场景与归属方用 `errors.Is` 分类。
//
// 「执行前」在本仓的落法：校验入口是纯函数（零 Provider、零行情、零回测），
// 失败时不返回任何可求值对象 —— 见每个用例对返回值/对象的断言。
package strategy

import (
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/run"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFailFast 钉住「跑到一半才炸」的反面：构造期就拒绝，且拒绝可分类。
func TestFailFast(t *testing.T) {
	t.Run("非法表达式在构造期拒绝且可按场景分类", func(t *testing.T) {
		structural := []string{
			"cs_rank(close",    // 括号未闭合
			"close >",          // 缺右操作数
			"ts_delta(close,)", // 函数参数缺失
		}
		for _, formula := range structural {
			compiled, err := ValidateSignalExpression("signal.expression", formula)
			require.Error(t, err, "formula=%q 必须被拒", formula)
			assert.Nil(t, compiled, "失败时不得返回可求值 AST —— 否则会跑到一半才炸")
			require.ErrorIs(t, err, ErrInvalidExpression, "formula=%q", formula)
			require.ErrorIs(t, err, ErrStrategyDefinition, "表达式属于策略定义，不是用户输入")

			var issue *InputError
			require.ErrorAs(t, err, &issue)
			assert.Equal(t, OwnerStrategyDefinition, issue.Owner)
			assert.Equal(t, "signal.expression", issue.Field)
		}
	})

	t.Run("词法错给出表达式位置", func(t *testing.T) {
		compiled, err := ValidateSignalExpression("signal.expression", "close = 1")
		require.Error(t, err)
		assert.Nil(t, compiled)
		var issue *InputError
		require.ErrorAs(t, err, &issue)
		assert.Contains(t, issue.Position, "offset", "词法错误必须点出位置")
	})

	t.Run("空表达式同样是构造期失败", func(t *testing.T) {
		compiled, err := ValidateSignalExpression("signal.expression", "   ")
		require.Error(t, err)
		assert.Nil(t, compiled)
		require.ErrorIs(t, err, ErrInvalidExpression)
	})

	t.Run("缺必填参数在构造期拒绝并点名", func(t *testing.T) {
		manifest := testManifest()
		err := ValidateStrategyParams(manifest, map[string]any{"lookback": 20}) // top_n 缺
		require.Error(t, err)
		require.ErrorIs(t, err, ErrMissingParameter)
		require.ErrorIs(t, err, ErrUserInput)
		assert.True(t, IsIssuesError(err))

		var issue *InputError
		require.ErrorAs(t, err, &issue)
		assert.Equal(t, "strategy_params.top_n", issue.Field)
	})

	t.Run("未声明 / 类型不符 / 越界各自可分类", func(t *testing.T) {
		manifest := testManifest()
		cases := []struct {
			name   string
			params map[string]any
			want   error
		}{
			{"未声明", map[string]any{"lookback": 20, "top_n": 5, "bogus": 1}, ErrUnknownParameter},
			{"类型不符", map[string]any{"lookback": 20, "top_n": "5"}, ErrParameterType},
			{"越界", map[string]any{"lookback": 500, "top_n": 5}, ErrParameterRange},
		}
		for _, tc := range cases {
			err := ValidateStrategyParams(manifest, tc.params)
			require.Error(t, err, tc.name)
			require.ErrorIs(t, err, tc.want, tc.name)
			require.ErrorIs(t, err, ErrUserInput, tc.name)
		}
	})

	t.Run("声明侧的错归属策略定义", func(t *testing.T) {
		manifest := testManifest()
		manifest.Params = append(manifest.Params, run.ParamSchema{Name: "mode", Type: run.ParamType("enum")})
		err := ValidateStrategyParams(manifest, map[string]any{"lookback": 20, "top_n": 5, "mode": "x"})
		require.Error(t, err)
		require.ErrorIs(t, err, ErrParameterType)
		require.ErrorIs(t, err, ErrStrategyDefinition, "manifest 把类型写坏是策略作者的问题")
	})

	t.Run("一次报全而不是改一条重启一次", func(t *testing.T) {
		manifest := testManifest()
		err := ValidateStrategyInputs(
			manifest,
			map[string]any{"lookback": 500, "bogus": 1}, // 越界 + 未声明 + 缺 top_n
			map[string]string{"signal.expression": "close = 1"},
		)
		require.Error(t, err)
		var issues *IssuesError
		require.ErrorAs(t, err, &issues)
		assert.Len(t, issues.Issues, 4, "范围/未声明/缺必填/表达式 四条必须一次报全")

		for _, want := range []error{ErrParameterRange, ErrUnknownParameter, ErrMissingParameter, ErrInvalidExpression} {
			require.ErrorIs(t, err, want)
		}
	})

	t.Run("合格的输入在构造期放行", func(t *testing.T) {
		manifest := testManifest()
		require.NoError(t, ValidateStrategyInputs(
			manifest,
			map[string]any{"lookback": 20, "top_n": 5},
			map[string]string{"signal.expression": "cs_rank(close) > 0.8"},
		))
	})
}
