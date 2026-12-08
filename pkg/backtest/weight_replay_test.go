package backtest

// weight_replay 的行为与边界测试。
//
// 最强的一条是 `TestWeightReplayMatchesEventKernel`：把同一份 bar 与 signals 分别喂给
// Go 内核的 weight_replay 与事件内核的 `event.RunDaily`，两者用**同一套费率、同一套
// 制度规则、同一成交时点（收盘）、零滑点**，因此终值权益必须几乎逐位一致。这条一旦
// 分叉，说明 batch 腿与 event 腿从公式层就不可比 —— 那正是 batch_event_diff 要避免的。
//
// 它同时也是「batch 侧口径」这张裁决的可执行证据：Go 内核确实在消费 `RunSpec.signals`，
// 且与事件内核同口径。

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	market "github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/event"
)

// wrTestBar 构造一根日频 domain.OHLCV（batch 侧输入）。
func wrTestBar(sym string, day time.Time, close, vol float64) domain.OHLCV {
	return domain.OHLCV{
		Symbol: sym,
		Date:   day,
		Open:   close,
		High:   close,
		Low:    close,
		Close:  close,
		Volume: vol,
	}
}

// evTestBar 构造一根 event.MarketBar（事件内核输入），字段与制度对拍夹具一致。
func evTestBar(t *testing.T, day time.Time, sym string, close, vol float64) market.MarketBar {
	t.Helper()
	bar, err := market.NewMarketBar(market.MarketBarFields{
		TimestampUTCms: day.UnixMilli(),
		Symbol:         sym,
		Open:           close,
		High:           close,
		Low:            close,
		Close:          close,
		Volume:         vol,
		IsTradable:     true,
		AdjustFactor:   1,
		TradingStatus:  market.TradingStatusTrading,
		Frequency:      market.Freq1d,
		VisibleAt:      day,
		PriceUnit:      market.PriceUnitCNYPerShare,
		VolumeUnit:     market.VolumeUnitShare,
	})
	require.NoError(t, err)
	return bar
}

// TestWeightReplayMatchesEventKernel 断言 batch(weight_replay) 与 event_kernel 对同一
// 份输入产出几乎一致的终值权益（同费率、同制度、同收盘、零滑点）。
func TestWeightReplayMatchesEventKernel(t *testing.T) {
	const (
		symA = "600000.SH"
		symB = "000001.SZ"
		cap0 = 1_000_000.0
		vol  = 1e9
	)
	// A 逐日上涨（恒定权重 ⇒ 逐步卖出）、B 逐日下跌（恒定权重 ⇒ 逐步买入），
	// 于是两条腿都会同时经历买入与卖出，覆盖面更宽。
	type row struct {
		a, b float64
	}
	days := []time.Time{
		time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC),
	}
	prices := []row{
		{a: 10.00, b: 20.00},
		{a: 10.20, b: 19.80},
		{a: 10.40, b: 19.60},
		{a: 10.60, b: 19.40},
	}

	signals := []contracts.SignalWeight{
		{Symbol: symA, Weight: 0.5, AsOf: "2026-09-01"},
		{Symbol: symB, Weight: 0.3, AsOf: "2026-09-01"},
	}

	// batch 侧输入。
	batchBars := map[string][]domain.OHLCV{symA: {}, symB: {}}
	// event 侧输入。
	var evBars []market.MarketBar
	for i, d := range days {
		batchBars[symA] = append(batchBars[symA], wrTestBar(symA, d, prices[i].a, vol))
		batchBars[symB] = append(batchBars[symB], wrTestBar(symB, d, prices[i].b, vol))
		evBars = append(evBars, evTestBar(t, d, symA, prices[i].a, vol), evTestBar(t, d, symB, prices[i].b, vol))
	}

	batchValues, batchTrades, err := weightReplay(cap0, signals, batchBars, zerolog.Nop())
	require.NoError(t, err)
	require.NotEmpty(t, batchTrades, "本例应产生成交（买入或卖出至少一笔）")
	require.Len(t, batchValues, len(days))
	batchFinal := batchValues[len(batchValues)-1].TotalValue

	evRes, err := event.RunDaily(evBars, signals, event.DailyConfig{InitialCapital: cap0})
	require.NoError(t, err)
	require.NotEmpty(t, evRes.Equity)
	evFinal := evRes.Equity[len(evRes.Equity)-1].TotalValue

	// 同费率、同制度、同收盘、零滑点 ⇒ 终值权益只应差浮点噪声（1 分以内）。
	require.InDeltaf(t, evFinal, batchFinal, 0.01,
		"batch(weight_replay) 终值 %.6f 与 event_kernel 终值 %.6f 偏差过大 —— 两腿口径不可比", batchFinal, evFinal)

	// 两条腿都真的建了仓（不是现金曲线冒充）：首日权益应低于期初（买入 + 费用）。
	require.Less(t, batchValues[0].TotalValue, cap0, "首日应已建仓，权益低于期初现金")
	require.Greater(t, batchFinal, cap0, "本例价格组合应整体上涨，终值高于期初")
}

// TestWeightReplayStockPoolGuards 钉住 weight_replay 的三条输入边界（fail-closed）。
func TestWeightReplayStockPoolGuards(t *testing.T) {
	base := BacktestRequest{
		Strategy:   WeightReplayStrategy,
		FillTiming: "same_close",
		Signals: []contracts.SignalWeight{
			{Symbol: "600000.SH", Weight: 0.5, AsOf: "2026-09-01"},
			{Symbol: "000001.SZ", Weight: 0.3, AsOf: "2026-09-01"},
			{Symbol: "600000.SH", Weight: 0.6, AsOf: "2026-09-02"}, // 重复 symbol
		},
	}

	t.Run("空 signals 拒绝", func(t *testing.T) {
		req := base
		req.Signals = nil
		_, err := weightReplayStockPool(req)
		require.Error(t, err)
	})

	t.Run("非 same_close 拒绝", func(t *testing.T) {
		req := base
		req.FillTiming = "next_open"
		_, err := weightReplayStockPool(req)
		require.Error(t, err)
	})

	t.Run("same_close + 合法 signals：返回去重排序后的标的", func(t *testing.T) {
		got, err := weightReplayStockPool(base)
		require.NoError(t, err)
		require.Equal(t, []string{"000001.SZ", "600000.SH"}, got)
	})

	t.Run("空 symbol 拒绝", func(t *testing.T) {
		req := base
		req.Signals = append([]contracts.SignalWeight(nil), base.Signals...)
		req.Signals = append(req.Signals, contracts.SignalWeight{Symbol: "", Weight: 0.1, AsOf: "2026-09-01"})
		_, err := weightReplayStockPool(req)
		require.Error(t, err)
	})
}

// TestWeightReplayRejectsEmptyBars 钉住「没有行情就拒绝推进」（缺失 ≠ 权重 0）。
func TestWeightReplayRejectsEmptyBars(t *testing.T) {
	_, _, err := weightReplay(1_000_000, []contracts.SignalWeight{
		{Symbol: "600000.SH", Weight: 0.5, AsOf: "2026-09-01"},
	}, map[string][]domain.OHLCV{}, zerolog.Nop())
	require.Error(t, err)
	require.NotEmpty(t, err.Error())
}
