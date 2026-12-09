package wiring

// event_kernel_test.go：事件内核生产装配的两条腿。
//
//  1. `eventBarSource` 只按 signals 的标的取数，缺行情即拒绝（不静默当成 0）；
//  2. `eventMetricsRunner` 用 `pkg/backtest/metrics`（唯一实现）补齐指标，
//     并声明 `same_close` 成交口径 + `same_close_fill` 偏差。

import (
	"context"
	"math"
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
	"tellurion/pkg/storage"
)

// fakeReader 是 `marketdata.BarReader` 的内存实现（按 symbol 返回预置行）。
// fakeReader 按 [start, end] 过滤（与生产 Router 的窗口语义一致；不过滤会让
// 暖机 / run 窗口的边界测试失去意义），并按频率过滤（同一 symbol 可以同时
// 预置日线与分钟行：日线取数不会把分钟行当 bar，日内预热也不会取到日线）。
type fakeReader struct {
	rows map[string][]market.OHLCV
}

func (f fakeReader) Bars(_ context.Context, freq market.Frequency, symbol string, start, end time.Time) ([]market.OHLCV, error) {
	out := make([]market.OHLCV, 0, len(f.rows[symbol]))
	for _, row := range f.rows[symbol] {
		if row.Frequency != freq {
			continue
		}
		day := time.Date(row.Date.Year(), row.Date.Month(), row.Date.Day(), 0, 0, 0, 0, time.UTC)
		if day.Before(time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)) {
			continue
		}
		if day.After(time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)) {
			continue
		}
		out = append(out, row)
	}
	return out, nil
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

// intradayRow 造一条分钟 bar（CST 时点，一分钟后可见 —— 1m 线口径：
// 09:59 的 bar 10:00 才可见）。
func intradayRow(symbol string, day time.Time, hour, minute int, open, close float64) market.OHLCV {
	ts := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, market.AsiaShanghai)
	return market.OHLCV{
		Symbol:    symbol,
		Date:      ts,
		Open:      open,
		High:      math.Max(open, close) * 1.001,
		Low:       math.Min(open, close) * 0.999,
		Close:     close,
		Volume:    10_000,
		Frequency: market.Freq1m,
		VisibleAt: ts.Add(time.Minute),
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
	rec := &captureReferenceRecorder{}
	runner := &eventMetricsRunner{
		kernel:   event.NewKernel(src, event.KernelConfig{}),
		recorder: rec,
		phase:    backtest.PhaseBeforeK3,
	}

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

	// K3 切片 D：reference 产物必须落坐标账本（坐标 / 引擎 / 阶段 / 两份输入哈希）。
	require.NotNil(t, rec.rec, "reference run 必须写入账本")
	assert.Equal(t, event.KernelName, rec.rec.Engine)
	assert.Equal(t, string(backtest.PhaseBeforeK3), rec.rec.AuthorityPhase)
	assert.Len(t, rec.rec.DefinitionHash, 64)
	assert.Len(t, rec.rec.SignalsHash, 64)
	assert.NotEmpty(t, rec.rec.RunID, "调用方没给 run_id 时必须派生确定性坐标")
	require.Len(t, resp.ID, 64, "派生坐标是 64 位 hex（sha256）")
	assert.Equal(t, resp.ID, rec.rec.RunID)
	assert.Contains(t, string(rec.rec.MetricsJSON), `"total_return"`)
}

// captureReferenceRecorder 是 reference 账本的测试替身（捕获最近一次写入）。
type captureReferenceRecorder struct {
	rec *storage.ReferenceRunRecord
}

func (c *captureReferenceRecorder) SaveReferenceRun(_ context.Context, rec *storage.ReferenceRunRecord) error {
	c.rec = rec
	return nil
}

// TestEventKernelReferenceRunIDIsDeterministic 钉住「同输入 → 同坐标」：
// 两次同输入 run 派生出同一个 run_id（账本写入天然幂等），且信号顺序不影响哈希。
func TestEventKernelReferenceRunIDIsDeterministic(t *testing.T) {
	day1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", day1, 10), dailyRow("600000.SH", day2, 10.5)},
		"000001.SZ": {dailyRow("000001.SZ", day1, 12), dailyRow("000001.SZ", day2, 12.2)},
	}}

	base := cengine.BacktestRequest{
		Strategy:       event.WeightReplayStrategy,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-02",
		InitialCapital: 100_000,
		Signals: []cengine.SignalWeight{
			{Symbol: "600000.SH", Weight: 0.4, AsOf: "2026-09-01"},
			{Symbol: "000001.SZ", Weight: 0.4, AsOf: "2026-09-01"},
		},
	}
	runOnce := func(req cengine.BacktestRequest) (*cengine.BacktestResponse, *storage.ReferenceRunRecord) {
		rec := &captureReferenceRecorder{}
		runner := &eventMetricsRunner{
			kernel:   event.NewKernel(&eventBarSource{router: reader, asm: testAssembler(t)}, event.KernelConfig{}),
			recorder: rec,
			phase:    backtest.PhaseBeforeK3,
		}
		resp, err := runner.RunBacktest(context.Background(), req)
		require.NoError(t, err)
		require.NotNil(t, rec.rec)
		return resp, rec.rec
	}

	r1, rec1 := runOnce(base)
	shuffled := base
	shuffled.Signals = []cengine.SignalWeight{base.Signals[1], base.Signals[0]}
	r2, rec2 := runOnce(shuffled)

	assert.Equal(t, r1.ID, r2.ID, "同输入（信号顺序无关）必须派生出同一个坐标")
	assert.Equal(t, rec1.DefinitionHash, rec2.DefinitionHash)
	assert.Equal(t, rec1.SignalsHash, rec2.SignalsHash)
}
