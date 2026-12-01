// E-V29-2 的可读错误判据（I-V29.P6）：错误文本必须自带四要素 ——
// 谁的（Owner）/ 哪个字段或表达式位置（Field+Position）/ 缺什么/错在哪
// （Problem）/ 怎么修（Fix）。用断言钉住，不靠人眼 review。
package strategy

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/run"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestReadableError 钉住「只给堆栈/只说失败」的反面：文本里必须能直接读到
// 字段名与修法。
func TestReadableError(t *testing.T) {
	manifest := testManifest()

	cases := []struct {
		name        string
		err         error
		mustContain []string
	}{
		{
			name:        "空表达式",
			err:         exprErr("signal.expression", ""),
			mustContain: []string{"[策略定义]", "signal.expression", "为空", "修法：", "DSL"},
		},
		{
			name:        "语法错且带位置",
			err:         exprErr("signal.expression", "close = 1"),
			mustContain: []string{"[策略定义]", "signal.expression", "offset", "修法：", "括号"},
		},
		{
			name:        "缺必填参数",
			err:         ValidateStrategyParams(manifest, map[string]any{"lookback": 20}),
			mustContain: []string{"[用户输入]", "strategy_params.top_n", "必填", "修法：", "显式给出"},
		},
		{
			name:        "未声明参数",
			err:         ValidateStrategyParams(manifest, map[string]any{"lookback": 20, "top_n": 5, "bogus": 1}),
			mustContain: []string{"strategy_params.bogus", "未在 manifest.params", "修法：", "manifest.params"},
		},
		{
			name:        "类型不符",
			err:         ValidateStrategyParams(manifest, map[string]any{"lookback": 20, "top_n": "5"}),
			mustContain: []string{"strategy_params.top_n", "必须是数值", "修法：", "改成数值"},
		},
		{
			name:        "越界",
			err:         ValidateStrategyParams(manifest, map[string]any{"lookback": 500, "top_n": 5}),
			mustContain: []string{"strategy_params.lookback", "上界 250", "修法：", "[5, 250]"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Error(t, tc.err)
			msg := tc.err.Error()
			for _, want := range tc.mustContain {
				assert.Contains(t, msg, want, "错误文本必须可读：%s", msg)
			}
			assert.False(t, IsVagueMessage(msg), "错误文本不得笼统：%s", msg)

			var issue *InputError
			if assert.ErrorAs(t, tc.err, &issue, "每条错误都必须是结构化的") {
				assert.NotEmpty(t, issue.Fix, "Fix 必填：要告诉人怎么改")
				assert.NotEmpty(t, issue.Problem, "Problem 必填：要点名缺什么/错在哪")
			}
		})
	}
}

// TestReadableError_ConstructorRejectsVagueMessages 钉住「构造期拒笼统文案」：
// `fmt.Errorf("参数错误")` 这类空话不允许被包装成结构化错误放行。
func TestReadableError_ConstructorRejectsVagueMessages(t *testing.T) {
	cases := []struct {
		name string
		spec InputErrorSpec
	}{
		{
			name: "参数错误",
			spec: InputErrorSpec{
				Owner:   OwnerUserInput,
				Field:   "strategy_params.window",
				Problem: "参数错误",
				Fix:     `在 strategy_params 中显式给出 "window"=20`,
			},
		},
		{
			name: "执行失败（Fix 不可执行）",
			spec: InputErrorSpec{
				Owner:   OwnerUserInput,
				Field:   "strategy_params.window",
				Problem: `参数 "window" 比声明上限 250 大`,
				Fix:     "执行失败",
			},
		},
		{
			name: "error",
			spec: InputErrorSpec{
				Owner:   OwnerPlatformConfig,
				Field:   "backtest.risk_free_rate",
				Problem: "error",
				Fix:     "把 backtest.risk_free_rate 设成 [0,1) 的数值",
			},
		},
		{
			name: "缺字段名",
			spec: InputErrorSpec{
				Owner:   OwnerStrategyDefinition,
				Field:   "   ",
				Problem: "表达式无法编译：parse failed: expected ')'",
				Fix:     "补齐括号后重试",
			},
		},
		{
			name: "未知归属方",
			spec: InputErrorSpec{
				Owner:   Owner("someone"),
				Field:   "signal.expression",
				Problem: "表达式无法编译：parse failed: expected ')'",
				Fix:     "补齐括号后重试",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := NewInputError(tc.spec)
			require.Error(t, err)
			require.ErrorIs(t, err, ErrErrorSpecInvalid, "笼统文案必须被构造期拒绝")

			var specErr *ErrorSpecError
			require.ErrorAs(t, err, &specErr)
			assert.NotEmpty(t, specErr.Reason)
			var issue *InputError
			assert.False(t, errors.As(err, &issue), "笼统文案不得被包装成结构化错误放行")
			assert.Contains(t, err.Error(), "四要素")
		})
	}

	t.Run("四要素齐全则构造成功", func(t *testing.T) {
		err := NewInputError(InputErrorSpec{
			Owner:   OwnerUserInput,
			Field:   "strategy_params.window",
			Problem: `参数 "window" 缺少取值（manifest 声明 required=true）`,
			Fix:     `在 strategy_params 中显式给出 "window"=20`,
			Kind:    ErrMissingParameter,
		})
		require.Error(t, err, "NewInputError 返回的是 error 值（合格时即结构化错误本体）")
		assert.False(t, errors.Is(err, ErrErrorSpecInvalid), "合格规格不得被当成规格错误")

		var issue *InputError
		require.ErrorAs(t, err, &issue)
		assert.Equal(t, OwnerUserInput, issue.Owner)
		assert.Equal(t, "strategy_params.window", issue.Field)
		require.ErrorIs(t, err, ErrMissingParameter)
		require.ErrorIs(t, err, ErrUserInput)
	})

	t.Run("IsVagueMessage 的判定口径", func(t *testing.T) {
		for _, vague := range []string{"", "参数错误", "执行失败", "error", "invalid expression", "失败"} {
			assert.True(t, IsVagueMessage(vague), "%q 应判为笼统", vague)
		}
		for _, readable := range []string{
			`参数 "window" 缺少取值（manifest 声明 required=true）`,
			`表达式 "close = 1" 无法编译：unexpected character '=' at position 6`,
		} {
			assert.False(t, IsVagueMessage(readable), "%q 不应判为笼统", readable)
		}
	})
}

// exprErr 只保留表达式校验的错误（表驱动用例保持一行）。
func exprErr(field, formula string) error {
	_, err := ValidateSignalExpression(field, formula)
	return err
}

// TestReadableError_ParameterFamilies 覆盖参数校验的其余分支：string/bool 类型、
// 非有限数、下界、默认值说明、超长表达式回显截断，以及聚合错误里的 nil 槽位。
func TestReadableError_ParameterFamilies(t *testing.T) {
	manifest := testManifest()
	manifest.Params = append(manifest.Params,
		run.ParamSchema{Name: "universe_mode", Type: run.ParamTypeString},
		run.ParamSchema{Name: "rebalance", Type: run.ParamTypeBool},
		run.ParamSchema{
			Name: "smoothing", Type: run.ParamTypeNumber, Required: true,
			Default: 5,
			Min:     floatPtr(0), Max: floatPtr(10),
		},
	)
	base := map[string]any{"lookback": 20, "top_n": 5, "universe_mode": "all", "rebalance": true, "smoothing": 5}

	t.Run("string 类型不符", func(t *testing.T) {
		params := cloneParams(base)
		params["universe_mode"] = 1
		err := ValidateStrategyParams(manifest, params)
		require.ErrorIs(t, err, ErrParameterType)
		assert.Contains(t, err.Error(), "strategy_params.universe_mode")
		assert.Contains(t, err.Error(), "字符串")
	})

	t.Run("bool 类型不符", func(t *testing.T) {
		params := cloneParams(base)
		params["rebalance"] = "true"
		err := ValidateStrategyParams(manifest, params)
		require.ErrorIs(t, err, ErrParameterType)
		assert.Contains(t, err.Error(), "true/false")
	})

	t.Run("NaN 不算数值", func(t *testing.T) {
		params := cloneParams(base)
		params["lookback"] = math.NaN()
		err := ValidateStrategyParams(manifest, params)
		require.ErrorIs(t, err, ErrParameterRange)
		assert.Contains(t, err.Error(), "有限数值")
	})

	t.Run("低于下界", func(t *testing.T) {
		params := cloneParams(base)
		params["lookback"] = 1
		err := ValidateStrategyParams(manifest, params)
		require.ErrorIs(t, err, ErrParameterRange)
		assert.Contains(t, err.Error(), "下界 5")
	})

	t.Run("缺必填且带默认值时说明默认值不能替代", func(t *testing.T) {
		params := cloneParams(base)
		delete(params, "smoothing")
		err := ValidateStrategyParams(manifest, params)
		require.ErrorIs(t, err, ErrMissingParameter)
		assert.Contains(t, err.Error(), "默认值 5")
	})

	t.Run("超长表达式回显被截断", func(t *testing.T) {
		err := exprErr("signal.expression", strings.Repeat("close + ", 20))
		require.ErrorIs(t, err, ErrInvalidExpression)
		assert.Contains(t, err.Error(), "…")
	})

	t.Run("声明为空时列出 (none)", func(t *testing.T) {
		err := ValidateStrategyParams(run.StrategyManifest{StrategyID: "empty"}, map[string]any{"bogus": 1})
		require.ErrorIs(t, err, ErrUnknownParameter)
		assert.Contains(t, err.Error(), "(none)")
	})

	t.Run("聚合错误跳过 nil 槽位", func(t *testing.T) {
		one := NewInputError(InputErrorSpec{
			Owner: OwnerUserInput, Field: "strategy_params.x",
			Problem: `参数 "x" 缺少取值`, Fix: `在 strategy_params 中显式给出 "x"=1`,
		})
		err := &IssuesError{Subject: "策略 \"demo\" 的参数", Issues: []error{nil, one}}
		assert.Contains(t, err.Error(), "（1 项）")
		require.ErrorIs(t, err, ErrUserInput)
	})
}

// cloneParams 复制参数表（子用例互不污染）。
func cloneParams(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}
