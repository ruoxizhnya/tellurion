package risk

// 换手门在手工单上的接线判据（V-35.P3，2026-12-01 接线）。
//
// 与冷静期同一套纪律，但真相不同：换手的当日已用来自**账本**（`SUM(notional)`），
// 不是进程内存的计数器。所以这一道门判的是「账本说今天还能不能放下这一张单」：
//
//   - 当日账未开 / 账读不到 / 内存已用与库内不一致 ⇒ reject，且三种理由必须能分开
//     （都写成「超限」等于把「不知道」洗成「用完了」）；
//   - 明确开账且本单名义额在剩余额度内 ⇒ pass，reason 点名读的是哪一天、开账权益、
//     已用/上限/剩余；
//   - 超限 ⇒ reject 并点名已用/上限/剩余/本单名义额；
//   - 声明适用却只有内存预算（没挂账本读面）⇒ 装配错误，不是业务拒绝。
//
// 破坏方式（都必须红）：把账本错误折成 pass、把 drift 记 pass、把超限判据放宽、
// 摘掉「无读面 ⇒ 装配错误」、同日不用冻结权益去读。

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// turnoverTestDay 是换手判据用的决策时刻（UTC 上午，折成交易日后是 2026-12-01）。
var turnoverTestDay = time.Date(2026, 12, 1, 1, 30, 0, 0, time.UTC)

// fakeTurnoverLedger 是账本读面的可注入替身：可指定读回值或读失败，并记录入参。
type fakeTurnoverLedger struct {
	reading TurnoverDayReading
	err     error
	calls   []TurnoverDayRequest
}

func (f *fakeTurnoverLedger) EnsureDay(_ context.Context, req TurnoverDayRequest) (TurnoverDayReading, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return TurnoverDayReading{}, f.err
	}
	return f.reading, nil
}

// turnoverReading 是「当日账已开、权益 100 万、日度比例 0.2（上限 20 万）」的读回。
func turnoverReading(used float64) TurnoverDayReading {
	return TurnoverDayReading{Day: turnoverTestDay, Equity: 1e6, DailyFraction: 0.2, Used: used}
}

// manualChainWithTurnover 装配一条「换手（账本读面） + 硬边界」的手工单链。
func manualChainWithTurnover(t *testing.T, ledger TurnoverLedger) *OrderChain {
	t.Helper()
	preset, err := ManualOrderPresetWith(GateTurnover)
	require.NoError(t, err)
	chain, err := NewOrderChain(OrderChainConfig{
		Bounds:                clipperBounds(),
		TurnoverDailyFraction: 0.2,
		TurnoverAccountID:     "acct-turnover-test",
		TurnoverLedger:        ledger,
		Presets:               []GatePreset{preset},
	})
	require.NoError(t, err)
	return chain
}

// turnoverRequest 是手工单请求 + 决策时刻（换手按它定交易日）。
func turnoverRequest() OrderChainRequest {
	req := manualRequest()
	req.Freshness = FreshnessObservation{DecisionTime: turnoverTestDay}
	return req
}

func TestManualOrderTurnoverGate(t *testing.T) {
	t.Parallel()

	t.Run("账读不到 ⇒ reject，理由不是「超限」", func(t *testing.T) {
		t.Parallel()

		ledger := &fakeTurnoverLedger{err: errors.New("pq: connection reset by peer")}
		decision, err := manualChainWithTurnover(t, ledger).Evaluate(turnoverRequest())
		require.NoError(t, err)

		assert.False(t, decision.Allowed, "读不到账不得当成「今天还没用额度」")
		assert.Equal(t, GateTurnover, decision.Gate)
		assert.Contains(t, decision.Reason, "换手账不可用")
		assert.Contains(t, decision.Reason, "connection reset", "账本的失败原因必须原样带出，不能折成一句「超限」")
		assert.NotContains(t, decision.Reason, "超过当日换手剩余额度")
		assert.Equal(t, ChainVerdictRejected, decision.Verdict())
	})

	t.Run("当日账未开（开账失败）⇒ reject，与「超限」分得开", func(t *testing.T) {
		t.Parallel()

		ledger := &fakeTurnoverLedger{err: errors.New("turnover: 当日换手账未开 —— 读不到账不等于额度为 0，拒绝放行")}
		decision, err := manualChainWithTurnover(t, ledger).Evaluate(turnoverRequest())
		require.NoError(t, err)

		assert.False(t, decision.Allowed)
		assert.Equal(t, GateTurnover, decision.Gate)
		assert.Contains(t, decision.Reason, "当日换手账未开")
		assert.Contains(t, decision.Reason, "不是「没有额度限制」")
		assert.NotContains(t, decision.Reason, "超过当日换手剩余额度")
	})

	t.Run("日历不含当日 ⇒ reject，日历口径原样带出", func(t *testing.T) {
		t.Parallel()

		ledger := &fakeTurnoverLedger{err: errors.New("turnover: 交易日历不含该日期 —— 拒绝开账")}
		decision, err := manualChainWithTurnover(t, ledger).Evaluate(turnoverRequest())
		require.NoError(t, err)

		assert.False(t, decision.Allowed)
		assert.Equal(t, GateTurnover, decision.Gate)
		assert.Contains(t, decision.Reason, "交易日历不含该日期")
		assert.NotContains(t, decision.Reason, "超过当日换手剩余额度")
	})

	t.Run("已开账且未超限 ⇒ pass，reason 点名哪份账，且不记账", func(t *testing.T) {
		t.Parallel()

		ledger := &fakeTurnoverLedger{reading: turnoverReading(80000)}
		chain := manualChainWithTurnover(t, ledger)
		decision, err := chain.Evaluate(turnoverRequest())
		require.NoError(t, err)

		require.True(t, decision.Allowed, "账明确已开、本单名义额 50000 < 剩余 120000，必须放行：%s", decision.Reason)
		assert.Equal(t, ChainVerdictAdjudicated, decision.Verdict())
		assessment, ok := decision.Assessment(GateTurnover)
		require.True(t, ok)
		assert.Equal(t, GateStatusPass, assessment.Status)
		assert.Contains(t, assessment.Reason, "2026-12-01", "必须说出读的是哪一天")
		assert.Contains(t, assessment.Reason, "开账权益 1000000.00", "必须说出额度是按哪份权益切的")
		assert.Contains(t, assessment.Reason, "已用 80000.00")
		assert.Contains(t, assessment.Reason, "上限 200000.00")
		assert.Contains(t, assessment.Reason, "50000.00", "必须说出本单名义额")
		assert.Len(t, ledger.calls, 1)

		budget := chain.Budget()
		require.NotNil(t, budget)
		assert.Equal(t, 80000.0, budget.Used(), "账本已用只回填、不再 Consume：重复记账会让下一笔莫名超限")
	})

	t.Run("超限 ⇒ reject，点名已用/上限/剩余/本单", func(t *testing.T) {
		t.Parallel()

		ledger := &fakeTurnoverLedger{reading: turnoverReading(190000)}
		decision, err := manualChainWithTurnover(t, ledger).Evaluate(turnoverRequest())
		require.NoError(t, err)

		assert.False(t, decision.Allowed, "剩余 10000 < 本单 50000，必须拒")
		assert.Equal(t, GateTurnover, decision.Gate)
		assert.Contains(t, decision.Reason, "已用 190000.00")
		assert.Contains(t, decision.Reason, "上限 200000.00")
		assert.Contains(t, decision.Reason, "剩余 10000.00")
		assert.Contains(t, decision.Reason, "50000.00")
	})

	t.Run("内存已用与库内 SUM(notional) 不一致 ⇒ reject（drift）", func(t *testing.T) {
		t.Parallel()

		ledger := &fakeTurnoverLedger{reading: turnoverReading(2000)}
		chain := manualChainWithTurnover(t, ledger)
		// 内存里记的是 1000（例如成交记了账却没落库），库里是 2000。
		require.NoError(t, chain.Budget().Restore(LedgerDay{
			Day: turnoverTestDay, Equity: 1e6, DailyFraction: 0.2, Used: 1000,
		}))

		decision, err := chain.Evaluate(turnoverRequest())
		require.NoError(t, err)

		assert.False(t, decision.Allowed, "两侧已用对不上时不得挑一个信")
		assert.Equal(t, GateTurnover, decision.Gate)
		assert.Contains(t, decision.Reason, "核对不通过")
		assert.Contains(t, decision.Reason, "不一致")
	})

	t.Run("同日读账用开账时冻结的权益", func(t *testing.T) {
		t.Parallel()

		ledger := &fakeTurnoverLedger{reading: TurnoverDayReading{
			Day: turnoverTestDay, Equity: 2e6, DailyFraction: 0.2, Used: 0,
		}}
		chain := manualChainWithTurnover(t, ledger)
		require.NoError(t, chain.Budget().Restore(LedgerDay{
			Day: turnoverTestDay, Equity: 2e6, DailyFraction: 0.2, Used: 0,
		}))

		decision, err := chain.Evaluate(turnoverRequest())
		require.NoError(t, err)

		require.Len(t, ledger.calls, 1)
		assert.Equal(t, 2e6, ledger.calls[0].Equity,
			"同日必须用开账冻结的权益去读：换一份权益会被账本判成改写当日额度")
		assert.True(t, decision.Allowed, "%s", decision.Reason)
		assessment, ok := decision.Assessment(GateTurnover)
		require.True(t, ok)
		assert.Equal(t, GateStatusPass, assessment.Status)
		assert.Contains(t, assessment.Reason, "开账权益 2000000.00")
	})

	t.Run("缺决策时刻 ⇒ reject（不按「没有额度」放行）", func(t *testing.T) {
		t.Parallel()

		ledger := &fakeTurnoverLedger{reading: turnoverReading(0)}
		decision, err := manualChainWithTurnover(t, ledger).Evaluate(manualRequest())
		require.NoError(t, err)

		assert.False(t, decision.Allowed)
		assert.Equal(t, GateTurnover, decision.Gate)
		assert.Contains(t, decision.Reason, "决策时刻")
		assert.Empty(t, ledger.calls, "没有交易日就不该去动账本")
	})

	t.Run("声明适用却没有账本读面 ⇒ 装配错误，不是业务拒绝", func(t *testing.T) {
		t.Parallel()

		preset, err := ManualOrderPresetWith(GateTurnover)
		require.NoError(t, err)
		chain, err := NewOrderChain(OrderChainConfig{
			Bounds:                clipperBounds(),
			TurnoverDailyFraction: 0.2,
			Presets:               []GatePreset{preset},
		})
		require.NoError(t, err)

		_, err = chain.Evaluate(turnoverRequest())
		require.Error(t, err, "没接线不等于查过：这里必须是装配错误（入口 503），不是放行")
		assert.Contains(t, err.Error(), "未挂账本读面")
	})

	t.Run("账本与口径/账户必须同时给出", func(t *testing.T) {
		t.Parallel()

		_, err := NewOrderChain(OrderChainConfig{
			Bounds:                clipperBounds(),
			TurnoverDailyFraction: 0.2,
			TurnoverLedger:        &fakeTurnoverLedger{},
		})
		require.Error(t, err, "有账本没账户 → 账的键都不成立")
		assert.Contains(t, err.Error(), "没有账户")

		_, err = NewOrderChain(OrderChainConfig{
			Bounds:            clipperBounds(),
			TurnoverAccountID: "acct-turnover-test",
			TurnoverLedger:    &fakeTurnoverLedger{},
		})
		require.Error(t, err, "有账本没日度比例 → 开不出一份有意义的额度")
		assert.Contains(t, err.Error(), "没有日度比例")
	})
}

// TestTurnoverGateReasonDistinguishesFailures 钉住「三种不可用不许写成同一句」。
//
// 判据不是文案好看：把「读不到」写成「超限」会让运维去调额度，而真正要做的是修连接。
func TestTurnoverGateReasonDistinguishesFailures(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want string
	}{
		{"未开账", errors.New("turnover: 当日换手账未开"), "当日换手账未开"},
		{"读失败", errors.New("pq: timeout"), "pq: timeout"},
		{"日历不含当日", errors.New("turnover: 交易日历不含该日期"), "交易日历不含该日期"},
	}
	reasons := make(map[string]string, len(cases))
	for _, tc := range cases {
		decision, err := manualChainWithTurnover(t, &fakeTurnoverLedger{err: tc.err}).Evaluate(turnoverRequest())
		require.NoError(t, err)
		require.False(t, decision.Allowed)
		require.Contains(t, decision.Reason, tc.want)
		require.NotContains(t, decision.Reason, "超过当日换手剩余额度", "%s 不是超限", tc.name)
		reasons[tc.name] = decision.Reason
	}
	for name, reason := range reasons {
		others := 0
		for otherName, otherReason := range reasons {
			if otherName != name && otherReason == reason {
				others++
			}
		}
		assert.Zero(t, others, "%s 的拒绝理由与其他情形完全相同 —— 三种不可用必须分得开", name)
	}
	assert.True(t, strings.Contains(reasons["读失败"], "读不到") ||
		strings.Contains(reasons["读失败"], "pq: timeout"))
}
