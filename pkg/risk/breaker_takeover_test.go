package risk

// E-V36-1（I-V36.P3）core 腿：熔断接管后的**动作分级**。
//
// 判据：`go test ./pkg/risk -run TestBreakerTakeover -v`。
// 这条要治的失败形态是「接管后仍加仓」：接管态若只靠日志与口头约定，开仓路径照样
// 能走到执行。所以判定按**动作类别**做，且未知类别一律报错（认不出 != 放行）。
//
// 与 V-36.P1（净值单源）的边界：回撤/日亏由上游算好（`BreakerInput`），本文件
// 不重算净值，只判阈值与动作 —— 在 risk 内重算净值是 ADR-048 D6 的违规形态。

import (
	"context"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
)

// takeoverDay 是熔断观测点的基准日。
var takeoverDay = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// f64 取指针（BreakerConfig 的阈值是指针三态：nil = 未登记）。
func f64(v float64) *float64 { return &v }

// drawdownOnly 只登记回撤阈值，并显式关闭日亏维度（关闭走开关，不借 0）。
func drawdownOnly(v float64) BreakerConfig {
	return BreakerConfig{MaxDrawdown: f64(v), DisableDailyLoss: true}
}

// tripBreaker 把注入到 manager 的熔断状态机推到接管态（回撤 12% > 阈值 10%）。
func tripBreaker(t *testing.T, rm *RiskManager) {
	t.Helper()
	require.NotNil(t, rm.Breaker(), "用例必须注入熔断状态机")
	require.NoError(t, rm.Breaker().Observe(BreakerInput{
		Date: takeoverDay, Equity: 8.8e6, Drawdown: 0.12, DailyLoss: 0.0,
	}))
	require.True(t, rm.Breaker().Tripped())
}

func newManagerWithBreaker(t *testing.T) *RiskManager {
	t.Helper()
	rm := newRiskManager(t)
	breaker, err := NewBreakerState(drawdownOnly(0.1))
	require.NoError(t, err)
	rm.SetBreaker(breaker)
	return rm
}

func TestBreakerTakeover(t *testing.T) {
	t.Parallel()

	t.Run("未触发：四类动作全部放行", func(t *testing.T) {
		t.Parallel()

		rm := newManagerWithBreaker(t)
		for _, action := range []ActionKind{ActionOpen, ActionAdd, ActionReduce, ActionFlatten} {
			require.NoError(t, rm.AdmitIntent(action), "未触发时 %s 应放行", action)
		}
	})

	t.Run("触发后：禁止新开仓/加仓，允许减仓/平仓", func(t *testing.T) {
		t.Parallel()

		rm := newManagerWithBreaker(t)
		tripBreaker(t, rm)

		for _, action := range []ActionKind{ActionOpen, ActionAdd} {
			err := rm.AdmitIntent(action)
			require.Error(t, err, "%s 在接管态必须被拒", action)
			assert.Contains(t, err.Error(), "熔断接管", "拒绝原因必须点名接管态，便于自动化分类")
		}
		for _, action := range []ActionKind{ActionReduce, ActionFlatten} {
			require.NoError(t, rm.AdmitIntent(action), "%s 是保护性动作，不得被接管挡住", action)
		}
	})

	t.Run("接管态下开仓路径（CalculatePosition）被拒", func(t *testing.T) {
		t.Parallel()

		rm := newManagerWithBreaker(t)
		tripBreaker(t, rm)

		_, err := rm.CalculatePosition(context.Background(), freezeTestSignal(),
			&domain.Portfolio{TotalValue: 1e7}, &cdom.MarketRegime{Trend: "bull"}, 10, nil)
		require.Error(t, err)
	})

	t.Run("未知动作类别 ⇒ 报错（认不出不等于放行）", func(t *testing.T) {
		t.Parallel()

		rm := newManagerWithBreaker(t)
		require.Error(t, rm.AdmitIntent("buy_more"))
	})

	t.Run("回撤收敛不自动解除：解除必须显式带理由", func(t *testing.T) {
		t.Parallel()

		rm := newManagerWithBreaker(t)
		tripBreaker(t, rm)

		// 回撤回到 0 也不解除 —— 自动解除等于没有接管（无恢复证据不得解除）。
		require.NoError(t, rm.Breaker().Observe(BreakerInput{
			Date: takeoverDay.AddDate(0, 0, 1), Equity: 1e7, Drawdown: 0, DailyLoss: 0,
		}))
		require.True(t, rm.Breaker().Tripped())
		require.Error(t, rm.AdmitIntent(ActionOpen))

		require.Error(t, rm.Breaker().Release(""), "无理由不得解除")
		require.True(t, rm.Breaker().Tripped())

		require.NoError(t, rm.Breaker().Release("复盘完成：确认仓位已降到上限内"))
		require.NoError(t, rm.AdmitIntent(ActionOpen), "显式解除后恢复开仓")
	})

	t.Run("与冻结独立：冻结解除后接管态仍拦开仓", func(t *testing.T) {
		t.Parallel()

		rm := newManagerWithBreaker(t)
		tripBreaker(t, rm)
		require.NoError(t, rm.Freeze("人工复核"))
		rm.Unfreeze()

		require.Error(t, rm.AdmitIntent(ActionOpen), "冻结解除不等于接管解除")
	})
}
