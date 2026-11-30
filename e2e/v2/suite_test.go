// Package v2 是 V2.0 的跨仓/跨内核 e2e 测试床（设计 §0.2 表 0-2：`e2e/v2`
// 在 W0 建成，W1+ 填充用例）。
//
// W0 的出口判据只有一条：`go test ./e2e/...` 能跑到本包（即使只跑空套件）。
// W2 起逐条填充：本文件已把 K1（逐位一致）与 K2（制度对拍）落成真实用例；
// 其余占位用例仍显式 `t.Skip` 并写清填充条件——伪造「通过」的空用例比不建
// 更糟，它会让 `-run` 看起来已经是绿的。
package v2

import (
	"math"
	"testing"
	"time"

	cdomain "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion/pkg/domain"
	"tellurion/pkg/event"
	"tellurion/pkg/execution"
	"tellurion/pkg/tradingrule"
)

// skipReason 是所有占位用例共用的理由（每条用例在调用处再补一句自己的依赖）。
const skipReason = "W2 填充：本用例依赖事件内核（pkg/event / V-12）与 pkg/state / pkg/feature " +
	"的最小切片；W0 只建目录与空套件，建成前的 E- 一律按设计标「未覆盖」"

// k2Bar 构造一根合法的日频 bar（本包 e2e 用例共用）。
func k2Bar(t *testing.T, ts int64, symbol string, close, volume float64, status market.TradingStatus) market.MarketBar {
	t.Helper()
	tradable := status == market.TradingStatusTrading || status == market.TradingStatusLimitUp
	bar, err := market.NewMarketBar(market.MarketBarFields{
		TimestampUTCms: ts,
		Symbol:         symbol,
		Open:           close,
		High:           close,
		Low:            close,
		Close:          close,
		Volume:         volume,
		IsTradable:     tradable,
		AdjustFactor:   1,
		TradingStatus:  status,
		Frequency:      market.Freq1d,
		VisibleAt:      time.UnixMilli(ts),
		PriceUnit:      market.PriceUnitCNYPerShare,
		VolumeUnit:     market.VolumeUnitShare,
	})
	require.NoError(t, err)
	return bar
}

// k2Order 构造一个市价订单事件（本包 e2e 用例共用）。
func k2Order(t *testing.T, symbol string, side cdomain.Direction, qty float64, ts int64, seq uint64) market.OrderEvent {
	t.Helper()
	o, err := market.NewOrderEvent("ord", "dec", symbol, side, qty, market.Optional[float64]{}, ts, time.UnixMilli(ts), seq)
	require.NoError(t, err)
	return o
}

// TestK1Bitwise 对应 E-V12-1：同一输入两次事件内核 run 逐位一致。
func TestK1Bitwise(t *testing.T) {
	bars := []market.MarketBar{
		k2Bar(t, 1_700_000_000_000, "600000.SH", 10, 1e6, market.TradingStatusTrading),
		k2Bar(t, 1_700_000_000_000, "000001.SZ", 12, 1e6, market.TradingStatusTrading),
		k2Bar(t, 1_700_000_086_400, "600000.SH", 10.1, 1e6, market.TradingStatusTrading),
	}
	r1, err := event.Run(bars)
	require.NoError(t, err)
	r2, err := event.Run(bars)
	require.NoError(t, err)
	require.Equal(t, r1.Digest, r2.Digest, "同一输入两次 run 必须逐位一致")
	require.Equal(t, 3, r1.Events)
}

// TestK2RulesParity 对应 E-V12-2：制度对拍表逐条通过。
//
// 对拍的是「事件内核撮合层 vs 制度本身」，表按制度写死期望值（不是用同一
// 规则集反算）——若 `pkg/event/fill.go` 引入规则第二实现，本表变红。
func TestK2RulesParity(t *testing.T) {
	const (
		sym = "600000.SH"
		ts  = int64(1_700_000_000_000)
	)
	m := event.NewMatcher(event.FillConfig{
		PriceLimit:      tradingrule.DefaultPriceLimitConfig(),
		Names:           map[string]string{sym: "浦发银行"},
		PrevClose:       map[string]float64{sym: 10.0},
		AsOf:            time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		LiquidityFactor: 0.1,
		Cost: execution.NewCostModel(domain.ExecutionConfig{
			SlippageModel: "fixed", CommissionRate: 0.0003, MinCommission: 5, SlippageRate: 0.0005,
		}),
	})

	// ── 涨跌停：涨停买不进 / 跌停卖不出 ──────────────────────────────
	_, ok, err := m.Fill(k2Order(t, sym, cdomain.DirectionLong, 100, ts, 1),
		k2Bar(t, ts, sym, 11.0, 1e6, market.TradingStatusLimitUp))
	require.NoError(t, err)
	assert.False(t, ok, "涨停买入不得成交")

	_, ok, err = m.Fill(k2Order(t, sym, cdomain.DirectionClose, 100, ts, 2),
		k2Bar(t, ts, sym, 9.0, 1e6, market.TradingStatusTrading))
	require.NoError(t, err)
	assert.False(t, ok, "跌停卖出不得成交")

	// ── 正常买入：整手 / tick / 费用 ────────────────────────────────
	bar := k2Bar(t, ts, sym, 10.0, 1e6, market.TradingStatusTrading)
	fill, ok, err := m.Fill(k2Order(t, sym, cdomain.DirectionLong, 100, ts, 3), bar)
	require.NoError(t, err)
	require.True(t, ok)
	assert.InDelta(t, 100, fill.Quantity(), 1e-9, "主板整手 100")
	assert.InDelta(t, math.Round(fill.Price()*100)/100, fill.Price(), 1e-9, "成交价按 0.01 元 tick 取整")
	assert.GreaterOrEqual(t, fill.Fee(), 5.0, "费用不低于最低佣金且非负")

	// ── 整手归一：150 → 100 ─────────────────────────────────────────
	fill, ok, err = m.Fill(k2Order(t, sym, cdomain.DirectionLong, 150, ts, 4), bar)
	require.NoError(t, err)
	require.True(t, ok)
	assert.InDelta(t, 100, fill.Quantity(), 1e-9, "150 股向下归一为 100")

	// ── 参与率截断：20000×10% = 2000 ────────────────────────────────
	fill, ok, err = m.Fill(k2Order(t, sym, cdomain.DirectionLong, 5000, ts, 5),
		k2Bar(t, ts, sym, 10.0, 20000, market.TradingStatusTrading))
	require.NoError(t, err)
	require.True(t, ok)
	assert.InDelta(t, 2000, fill.Quantity(), 1e-9, "成交不得超过当日成交量×参与率")

	// ── 停牌不成交 ─────────────────────────────────────────────────
	_, ok, err = m.Fill(k2Order(t, sym, cdomain.DirectionLong, 100, ts, 6),
		k2Bar(t, ts, sym, 10.0, 1e6, market.TradingStatusSuspended))
	require.NoError(t, err)
	assert.False(t, ok, "停牌不得成交")
}

// TestStrategyParity 对应 E-V03-2：同一策略在 Go 内核与进程外内核上意图序列一致。
func TestStrategyParity(t *testing.T) {
	t.Skip(skipReason + "（I-V03.P4 同构测试台）")
}

// TestMutationParity 对应 E-V03-3：变异测试只红一边即判定分叉。
func TestMutationParity(t *testing.T) {
	t.Skip(skipReason + "（I-V03.P5 变异测试）")
}

// TestExecutionAutonomy 对应 E-V02-2：控制面停机后执行面自治降仓（不放新风险）。
func TestExecutionAutonomy(t *testing.T) {
	t.Skip(skipReason + "（I-V02.P3 执行面自治：需 pkg/trading 的 risk_cache 与离线策略快照）")
}
