package wiring

// event_kernel_test.go：事件内核生产装配的两条腿。
//
//  1. `eventBarSource` 只按 signals 的标的取数，缺行情即拒绝（不静默当成 0）；
//  2. `eventMetricsRunner` 用 `pkg/backtest/metrics`（唯一实现）补齐指标，
//     并声明 `same_close` 成交口径 + `same_close_fill` 偏差。

import (
	"context"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	"tellurion/pkg/backtest/metrics"
	"tellurion/pkg/event"
	"tellurion/pkg/marketdata"
)

// fakeReader 是 `marketdata.BarReader` 的内存实现（按 symbol 返回预置行）。
type fakeReader struct {
	rows map[string][]market.OHLCV
}

func (f fakeReader) Bars(_ context.Context, _ market.Frequency, symbol string, _, _ time.Time) ([]market.OHLCV, error) {
	return f.rows[symbol], nil
}

func testAssembler(t *testing.T) *marketdata.BarAssembler {
	t.Helper()
	asm, err := newEventBarAssembler()
	require.NoError(t, err)
	return asm
}

// dailyRow 造一条合法日线行（收盘后 15:00 CST 可见）。
func dailyRow(symbol string, day time.Time, close float64) market.OHLCV {
	visible := time.Date(day.Year(), day.Month(), day.Day(), 15, 0, 0, 0, time.FixedZone("CST", 8*3600))
	return market.OHLCV{
		Symbol:    symbol,
		Date:      day,
		Open:      close,
		High:      close * 1.01,
		Low:       close * 0.99,
		Close:     close,
		Volume:    1_000_000,
		Frequency: market.Freq1d,
		VisibleAt: visible,
	}
}

func TestEventBarSourceUsesSignalSymbols(t *testing.T) {
	day1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", day1, 10), dailyRow("600000.SH", day2, 10.2)},
		"000001.SZ": {dailyRow("000001.SZ", day1, 12), dailyRow("000001.SZ", day2, 11.8)},
		"999999.SH": {dailyRow("999999.SH", day1, 1)}, // 不在 signals 里：不该被取
	}}
	src := &eventBarSource{router: reader, asm: testAssembler(t)}

	req := cengine.BacktestRequest{
		StartDate: "2026-09-01",
		EndDate:   "2026-09-02",
		Signals: []cengine.SignalWeight{
			{Symbol: "600000.SH", Weight: 0.5, AsOf: "2026-09-01"},
			{Symbol: "000001.SZ", Weight: 0.5, AsOf: "2026-09-01"},
		},
	}
	bars, err := src.DailyBars(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, bars, 4, "只取 signals 里的两个标的 × 两个交易日")
	for _, bar := range bars {
		assert.NotEqual(t, "999999.SH", bar.Symbol(), "不在 signals 里的标的不得进入事件内核")
	}
}

func TestEventBarSourceFailsOnMissingBars(t *testing.T) {
	day1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", day1, 10)},
	}}
	src := &eventBarSource{router: reader, asm: testAssembler(t)}

	_, err := src.DailyBars(context.Background(), cengine.BacktestRequest{
		StartDate: "2026-09-01",
		EndDate:   "2026-09-02",
		Signals: []cengine.SignalWeight{
			{Symbol: "600000.SH", Weight: 0.5, AsOf: "2026-09-01"},
			{Symbol: "000001.SZ", Weight: 0.5, AsOf: "2026-09-01"},
		},
	})
	require.Error(t, err, "缺行情的信号标的必须让 run 失败")
	assert.Contains(t, err.Error(), "000001.SZ")

	_, err = src.DailyBars(context.Background(), cengine.BacktestRequest{
		StartDate: "2026-09-01",
		EndDate:   "2026-09-02",
	})
	assert.Error(t, err, "没有 signals 就没有标的可推进")
}

func TestEventMetricsRunnerUsesSharedMetrics(t *testing.T) {
	day1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", day1, 10), dailyRow("600000.SH", day2, 10.5)},
	}}
	src := &eventBarSource{router: reader, asm: testAssembler(t)}
	runner := &eventMetricsRunner{kernel: event.NewKernel(src, event.KernelConfig{})}

	req := cengine.BacktestRequest{
		Strategy:       event.WeightReplayStrategy,
		StockPool:      []string{"600000.SH"},
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-02",
		InitialCapital: 100_000,
		Signals: []cengine.SignalWeight{
			{Symbol: "600000.SH", Weight: 0.5, AsOf: "2026-09-01"},
		},
	}
	resp, err := runner.RunBacktest(context.Background(), req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.GreaterOrEqual(t, resp.TotalTrades, 1)

	// 指标必须等于「同一份权益曲线 + 成交」经唯一实现算出来的值（不另写公式）。
	want := metrics.GenerateBacktestResult(
		resp.PortfolioValues, resp.Trades, backtest.DefaultRiskFreeRate,
		day1, day2, req.InitialCapital,
	)
	assert.Equal(t, want.TotalReturn, resp.TotalReturn)
	assert.Equal(t, want.SharpeRatio, resp.SharpeRatio)
	assert.Equal(t, want.SortinoRatio, resp.SortinoRatio)
	assert.Equal(t, want.MaxDrawdown, resp.MaxDrawdown)
	assert.Equal(t, want.CalmarRatio, resp.CalmarRatio)
	assert.Equal(t, want.TotalTrades, resp.TotalTrades)

	// 成交口径：事件内核按当日 bar 收盘成交。
	assert.Equal(t, string(cengine.FillTimingSameClose), resp.FillTiming)
	assert.Contains(t, resp.KnownBias, "same_close_fill")
}
