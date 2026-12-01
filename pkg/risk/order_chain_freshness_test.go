package risk

// 新鲜度门在手工单上的**三态判据**（V-42.P4 否决类第一道 / E-V42-7）。
//
// 这道门要回答的是「这份价是多少个交易小时之前的」，不是「墙钟差多少」。三种结局
// 缺一不可，且**互不伪装**：
//
//	pass          两条上界（交易龄 / 墙钟龄）同时满足；
//	reject        真的陈旧（任一上界超限）或未来时戳（前视泄漏）；
//	not_evaluated 不可判 —— 缺 as-of、缺决策时刻、日历读不到 / 不认识当天 / 与行情源矛盾。
//
// 破坏方式（每条都会让下面的子用例红）：
//   - 缺 as-of 记 pass（把「不知道」洗成「新鲜」）；
//   - 陈旧记 pass（把「过期」洗成「新鲜」）；
//   - 装配时声明本门适用却没配阈值（运行期拿零值算 ⇒ 必须报装配错误，不是判过）。

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// manualChainWithFreshness 装配一条「硬边界 + 新鲜度」的手工单链。
//
// 阈值显式给出（交易龄 / 墙钟龄），日历用包内 `fakeCalendar`（与 E-V42-7 主体判据
// 共用同一份替身），时段/时区走推荐值。
func manualChainWithFreshness(t *testing.T, calendar TradingCalendar, maxTradingAge, maxWallAge time.Duration) *OrderChain {
	t.Helper()
	cfg := sessionConfig(calendar, maxTradingAge)
	cfg.MaxWallAge = maxWallAge
	chain, err := NewOrderChain(OrderChainConfig{
		Bounds:           clipperBounds(),
		SessionFreshness: &cfg,
		Presets:          []GatePreset{manualPresetWith(t, GateFreshness)},
	})
	require.NoError(t, err)
	return chain
}

// manualPresetWith 是 `ManualOrderPresetWith` 的测试包装（构造失败即用例失败）。
func manualPresetWith(t *testing.T, gates ...Gate) GatePreset {
	t.Helper()
	preset, err := ManualOrderPresetWith(gates...)
	require.NoError(t, err)
	return preset
}

// manualFreshnessRequest 构造一条带参考价与决策时刻的手工单请求。
func manualFreshnessRequest(quote ReferenceQuote, decision time.Time) OrderChainRequest {
	req := manualRequest()
	req.Quote = quote
	req.Freshness = FreshnessObservation{DecisionTime: decision}
	return req
}

func TestManualOrderFreshnessGate(t *testing.T) {
	t.Parallel()

	// 2026-12-01 是周二；12-04 周五；12-05/06 周末；12-07 周一；12-08 周二。
	days := []time.Time{day(2026, 12, 1), day(2026, 12, 4), day(2026, 12, 7), day(2026, 12, 8)}

	t.Run("新鲜 ⇒ pass（两条上界都满足）", func(t *testing.T) {
		chain := manualChainWithFreshness(t, &fakeCalendar{days: days}, 30*time.Minute, 8*time.Hour)

		decision, err := chain.Evaluate(manualFreshnessRequest(ReferenceQuote{
			Price:  10,
			AsOf:   mkt(2026, 12, 1, 9, 55),
			Source: SourceMarketBar,
		}, mkt(2026, 12, 1, 10, 0)))
		require.NoError(t, err)

		freshness, ok := decision.Assessment(GateFreshness)
		require.True(t, ok, "新鲜度门必须出现在逐门明细里")
		assert.Equal(t, GateStatusPass, freshness.Status)
		assert.Empty(t, freshness.Reason, "真判过且新鲜时不该带「不可判」原因")
		assert.True(t, decision.Allowed)
	})

	t.Run("持仓价无时戳 ⇒ not_evaluated，不得记 pass（生产今天的真实形状）", func(t *testing.T) {
		chain := manualChainWithFreshness(t, &fakeCalendar{days: days}, 30*time.Minute, 8*time.Hour)

		decision, err := chain.Evaluate(manualFreshnessRequest(ReferenceQuote{
			// 持仓行给得出价格，但结构上给不出时戳（PositionInfo 无时间字段）。
			Price:  10,
			Source: SourceBrokerPosition,
		}, mkt(2026, 12, 1, 10, 0)))
		require.NoError(t, err)

		freshness, ok := decision.Assessment(GateFreshness)
		require.True(t, ok)
		assert.Equal(t, GateStatusNotEvaluated, freshness.Status,
			"缺 as-of 记 pass = 把「不知道」洗成「没问题」")
		assert.Contains(t, freshness.Reason, "持仓无时戳", "reason 必须点名缺的是持仓那条腿的时戳")
		assert.Contains(t, freshness.Reason, "不可判不等于新鲜")
		assert.Contains(t, freshness.Reason, "CORE-V2-W5-V42-MANUAL-ORDER-SOURCES")

		// 计数口径：新鲜度不可判不改变 evaluated（仍然只有硬边界）。
		evaluated := 0
		for _, gate := range decision.Gates {
			if gate.Status == GateStatusPass || gate.Status == GateStatusReject {
				evaluated++
			}
		}
		assert.Equal(t, 1, evaluated, "不可判的门不得被算进 evaluated")
	})

	t.Run("取数口没给出带 as-of 的报价 ⇒ not_evaluated", func(t *testing.T) {
		chain := manualChainWithFreshness(t, &fakeCalendar{days: days}, 30*time.Minute, 8*time.Hour)

		// 零值 = 取数失败 / 该源无时戳：handler 如实传零，不编「现在」。
		decision, err := chain.Evaluate(manualFreshnessRequest(ReferenceQuote{}, mkt(2026, 12, 1, 10, 0)))
		require.NoError(t, err)

		freshness, ok := decision.Assessment(GateFreshness)
		require.True(t, ok)
		assert.Equal(t, GateStatusNotEvaluated, freshness.Status)
		assert.Contains(t, freshness.Reason, "取数口")
		assert.Contains(t, freshness.Reason, "不可判不等于新鲜")
	})

	t.Run("交易龄超限 ⇒ reject（盘中拿了上午的价）", func(t *testing.T) {
		chain := manualChainWithFreshness(t, &fakeCalendar{days: days}, 30*time.Minute, 8*time.Hour)

		decision, err := chain.Evaluate(manualFreshnessRequest(ReferenceQuote{
			Price:  10,
			AsOf:   mkt(2026, 12, 1, 9, 30),
			Source: SourceMarketBar,
		}, mkt(2026, 12, 1, 10, 5)))
		require.NoError(t, err)

		freshness, ok := decision.Assessment(GateFreshness)
		require.True(t, ok)
		assert.Equal(t, GateStatusReject, freshness.Status)
		assert.False(t, decision.Allowed)
		assert.Equal(t, GateFreshness, decision.Gate)
		assert.Contains(t, decision.Reason, "过期")
	})

	t.Run("墙钟超限 ⇒ reject（节前收盘价在节后开市，交易龄小也不等于新鲜）", func(t *testing.T) {
		// 交易龄阈值放大到 24h，隔离出墙钟腿：12-04(五)15:00 → 12-08(二)09:31
		// 交易龄约 4h1m，墙钟却是 90.5h > 72h。
		chain := manualChainWithFreshness(t, &fakeCalendar{days: days}, 24*time.Hour, 72*time.Hour)

		decision, err := chain.Evaluate(manualFreshnessRequest(ReferenceQuote{
			Price:  10,
			AsOf:   mkt(2026, 12, 4, 15, 0),
			Source: SourceMarketBar,
		}, mkt(2026, 12, 8, 9, 31)))
		require.NoError(t, err)

		freshness, ok := decision.Assessment(GateFreshness)
		require.True(t, ok)
		assert.Equal(t, GateStatusReject, freshness.Status,
			"只判交易龄会把「节前价在节后开市」判成新鲜（那一刻交易龄恰为 0）")
		assert.Contains(t, decision.Reason, "墙钟")
	})

	t.Run("未来时戳 ⇒ reject（前视泄漏不是「更新鲜」）", func(t *testing.T) {
		chain := manualChainWithFreshness(t, &fakeCalendar{days: days}, 30*time.Minute, 8*time.Hour)

		decision, err := chain.Evaluate(manualFreshnessRequest(ReferenceQuote{
			Price:  10,
			AsOf:   mkt(2026, 12, 1, 10, 5),
			Source: SourceMarketBar,
		}, mkt(2026, 12, 1, 10, 0)))
		require.NoError(t, err)

		freshness, ok := decision.Assessment(GateFreshness)
		require.True(t, ok)
		assert.Equal(t, GateStatusReject, freshness.Status)
		assert.Contains(t, decision.Reason, "未来")
	})

	t.Run("日历读不到 ⇒ not_evaluated（不是「过期」，也不是「新鲜」）", func(t *testing.T) {
		chain := manualChainWithFreshness(t, &fakeCalendar{err: errors.New("data 502")}, 30*time.Minute, 8*time.Hour)

		decision, err := chain.Evaluate(manualFreshnessRequest(ReferenceQuote{
			Price:  10,
			AsOf:   mkt(2026, 12, 1, 9, 55),
			Source: SourceMarketBar,
		}, mkt(2026, 12, 1, 10, 0)))
		require.NoError(t, err)

		freshness, ok := decision.Assessment(GateFreshness)
		require.True(t, ok)
		assert.Equal(t, GateStatusNotEvaluated, freshness.Status)
		assert.Contains(t, freshness.Reason, "交易日历")
		assert.False(t, strings.Contains(freshness.Reason, "过期"), "日历读不到不等于价格过期")
	})
}

// TestSessionFreshnessConfigIsExclusive 钉死「两套新鲜度语义不得同时生效」：
// 同时配置必须在装配期报错，而不是让同一份价有两个「新鲜」定义。
func TestSessionFreshnessConfigIsExclusive(t *testing.T) {
	t.Parallel()

	cfg := sessionConfig(&fakeCalendar{days: []time.Time{day(2026, 12, 1)}}, 30*time.Minute)
	_, err := NewOrderChain(OrderChainConfig{
		Bounds:           clipperBounds(),
		Freshness:        FreshnessConfig{MaxAge: time.Hour},
		SessionFreshness: &cfg,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "两套判据")
}

// TestManualOrderFreshnessApplicableWithoutThresholdsIsAssemblyError：
// 声明新鲜度适用却没配阈值 ⇒ 装配错误（不是「零值判过」）。
//
// 这条正是「装配全零还声明适用」的破坏验证：`OrderChain` 不允许拿没配置当跳过。
func TestManualOrderFreshnessApplicableWithoutThresholdsIsAssemblyError(t *testing.T) {
	t.Parallel()

	chain, err := NewOrderChain(OrderChainConfig{
		Bounds:  clipperBounds(),
		Presets: []GatePreset{manualPresetWith(t, GateFreshness)},
	})
	require.NoError(t, err)

	_, evalErr := chain.Evaluate(manualFreshnessRequest(ReferenceQuote{
		Price: 10, AsOf: mkt(2026, 12, 1, 9, 55), Source: SourceMarketBar,
	}, mkt(2026, 12, 1, 10, 0)))
	require.Error(t, evalErr, "声明适用却没配置 = 装配错误，必须 503，不得判过")
	assert.Contains(t, evalErr.Error(), "没配置")
}

// TestManualOrderPresetWithFreshness 钉死适用集内容：多接一道新鲜度，
// 顺序仍取整链（新鲜度在边界之前），不适用原因随之消失。
func TestManualOrderPresetWithFreshness(t *testing.T) {
	t.Parallel()

	preset := manualPresetWith(t, GateFreshness)
	require.NoError(t, preset.Validate())

	var gates []Gate
	for _, step := range preset.Applicable {
		gates = append(gates, step.Gate)
	}
	assert.Equal(t, []Gate{GateFreshness, GateBounds}, gates, "顺序必须与整链一致")
	assert.Empty(t, preset.NotEvaluated[GateFreshness])
	require.Len(t, preset.NotEvaluated, len(GateOrderSteps())-2)
}

// TestManualOrderPresetNotEvaluatedReasonOverride 钉住「取数口已接、阈值未配」的
// 原因改写：不许沿用「没有行情时戳取数口」（那会让人以为补一条数据面就能开始判）。
func TestManualOrderPresetNotEvaluatedReasonOverride(t *testing.T) {
	t.Parallel()

	reason := "新鲜度阈值未配置（risk.freshness.max_trading_age / max_wall_age）"
	preset, err := ManualOrderPreset().WithNotEvaluatedReason(GateFreshness, reason)
	require.NoError(t, err)
	assert.Equal(t, reason, preset.NotEvaluated[GateFreshness])

	// 不能把不适用的门改成适用，也不能给认不出的门加原因。
	_, err = preset.WithNotEvaluatedReason(GateBounds, reason)
	assert.Error(t, err, "已适用的门不得再写不适用原因")

	bad := Gate("not_a_gate")
	_, err = ManualOrderPreset().WithNotEvaluatedReason(bad, reason)
	assert.Error(t, err, "认不出的门不得随手加原因")
}
