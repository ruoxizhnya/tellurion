package tracker

// E-V12-3（I-V12.P3）：账本守恒。
//
// 判据入口：`go test ./pkg/backtest/tracker -run TestLedgerConservation -v`
//（设计 §3 钉定）。失败条件「现金+持仓市值≠权益」。
//
// 组合状态机（tracker）是事件内核唯一允许持有的「状态」。它必须满足：
//  1. 恒等式：权益 = 现金 + Σ(持仓数量 × 标记价)；
//  2. 平仓后无残值：无持仓时，任意标记价下权益 == 现金；
//  3. 往返同价交易后权益只被费用/滑点小幅侵蚀（不会凭空增减）；
//  4. 任何时点现金不为负。

import (
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertLedgerIdentity 独立重算「现金 + Σ持仓×标记价」，与 GetPortfolioValue 对拍。
func assertLedgerIdentity(t *testing.T, tr *Tracker, mark map[string]float64) {
	t.Helper()
	want := tr.GetCash()
	for sym, pos := range tr.GetAllPositions() {
		if px, ok := mark[sym]; ok {
			want += pos.Quantity * px
		}
	}
	assert.InDelta(t, want, tr.GetPortfolioValue(mark), 1e-6, "现金+持仓市值必须等于权益")
}

func TestLedgerConservation(t *testing.T) {
	const (
		initial = 1_000_000.0
		sym     = "600000.SH"
		qty     = 1000.0
		p       = 10.0
	)
	tr := newTestTracker(initial)
	day1 := time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2023, 1, 3, 0, 0, 0, 0, time.UTC)
	mark := map[string]float64{sym: p}

	// 事件 1：买入。
	buy, err := tr.ApplyTrade(cdom.Trade{Symbol: sym, Direction: cdom.DirectionLong, Quantity: qty, Price: p, Timestamp: day1})
	require.NoError(t, err)
	require.NotNil(t, buy)

	// 恒等式（权益 = 现金 + 持仓市值）。
	assertLedgerIdentity(t, tr, mark)

	pos, ok := tr.GetPosition(sym)
	require.True(t, ok, "买入后应持有仓位")
	assert.InDelta(t, qty, pos.Quantity, 1e-9)

	// 估值线性：标记价每涨 10 元，权益涨 qty×10（持仓数量未被漏算或重复计）。
	eq10 := tr.GetPortfolioValue(map[string]float64{sym: 10})
	eq20 := tr.GetPortfolioValue(map[string]float64{sym: 20})
	assert.InDelta(t, qty*10, eq20-eq10, 1e-6, "权益对标记价必须线性，斜率=持仓数量")

	assert.GreaterOrEqual(t, tr.GetCash(), 0.0, "现金不得为负")

	// 事件 2：T+1 后全部卖出。
	tr.AdvanceDay(day1)
	sell, err := tr.ApplyTrade(cdom.Trade{Symbol: sym, Direction: cdom.DirectionClose, Quantity: qty, Price: p, Timestamp: day2})
	require.NoError(t, err)
	require.NotNil(t, sell)

	// 平仓后无残值。
	finalEquity := tr.GetPortfolioValue(mark)
	assert.InDelta(t, tr.GetCash(), finalEquity, 1e-9, "平仓后权益必须等于现金（无幽灵持仓市值）")
	if pos2, ok2 := tr.GetPosition(sym); ok2 {
		assert.InDelta(t, 0.0, pos2.Quantity, 1e-9, "平仓后持仓应清零")
	}

	// 权益只被费用/滑点小幅侵蚀：小于初始、但不异常跳水。
	assert.Less(t, finalEquity, initial, "往返交易应因费用/滑点小幅减少权益")
	assert.Greater(t, finalEquity, initial*0.99, "权益不应异常缩水")

	// 费用非负。
	fees := buy.Commission + buy.TransferFee + buy.StampTax + sell.Commission + sell.TransferFee + sell.StampTax
	assert.GreaterOrEqual(t, fees, 0.0)
}
