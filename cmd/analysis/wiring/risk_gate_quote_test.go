package wiring

// V-42.P4 输入新鲜度的装配腿（E-V42-7）：`LivePortfolioReader.ReferenceQuote` 的三档取数
// 与**同源纪律**。
//
// 这一组用例钉的不是「取到了价」，而是「价与时戳是不是同一个对象给的」：
// `TestReferenceQuotePriceAndAsOfComeFromSameQuote` 让 `GetLatestPrice` 与
// `GetLatestQuote` 给出**不同**的价格 —— 实现一旦改成「A 源定价 + B 源配时戳」，
// 拿到的价就不是 12 而是 11，立刻红。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	"tellurion/pkg/trading"
)

// timedProvider 给「不支持 quote」的行情实现补上一条自带时戳的快照口，
// 其余方法委托给内嵌实现（未实现的方法保持 nil 内嵌，本组用例不会调到）。
type timedProvider struct {
	marketdata.Provider
	quotes map[string]marketdata.Quote
	err    error
}

func (p *timedProvider) GetLatestQuote(symbol string) (marketdata.Quote, error) {
	if p.err != nil {
		return marketdata.Quote{}, p.err
	}
	q, ok := p.quotes[symbol]
	if !ok {
		return marketdata.Quote{}, errors.New("quote unavailable")
	}
	return q, nil
}

func TestReferenceQuotePositionPriceHasNoAsOf(t *testing.T) {
	t.Parallel()

	// 持仓价优先（与 `ReferencePrice` 同序），但 `PositionInfo` 结构上没有时戳 ⇒ 零 AsOf。
	trader := &gateTrader{positions: []trading.PositionInfo{{Symbol: "600000.SH", Quantity: 100, CurrentPrice: 11}}}
	mem := marketdata.NewInMemoryProvider()
	mem.SetPrice("600000.SH", 99)

	q, err := NewLivePortfolioReader(trader, mem).ReferenceQuote(context.Background(), "600000.SH", mktTime(2026, 12, 1, 10, 0))
	require.NoError(t, err)
	assert.InDelta(t, 11, q.Price, 1e-9, "持仓现价优先于行情面（与 ReferencePrice 同序）")
	assert.Equal(t, risk.SourceBrokerPosition, q.Source)
	assert.False(t, q.HasAsOf(), "持仓行没有时戳时必须如实留零，不得编一个「现在」")

	// 零 AsOf 送进判据 ⇒ 不可判（不是新鲜，也不是过期）。
	err = q.Validate(mktTime(2026, 12, 1, 10, 0))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "没有 as-of")
}

func TestReferenceQuotePriceAndAsOfComeFromSameQuote(t *testing.T) {
	t.Parallel()

	decision := mktTime(2026, 12, 1, 10, 0)
	asOf := mktTime(2026, 12, 1, 9, 59)
	mem := marketdata.NewInMemoryProvider()
	mem.SetPrice("600000.SH", 11) // 无时戳的取数口：价 11，不带时刻
	provider := &timedProvider{
		Provider: mem,
		quotes:   map[string]marketdata.Quote{"600000.SH": {Symbol: "600000.SH", Timestamp: asOf, Close: 12}},
	}

	q, err := NewLivePortfolioReader(&gateTrader{}, provider).ReferenceQuote(context.Background(), "600000.SH", decision)
	require.NoError(t, err)
	assert.InDelta(t, 12, q.Price, 1e-9, "价必须取自那条带时戳的 Quote，不能拿 GetLatestPrice 的 11 来配它的时刻")
	assert.True(t, q.AsOf.Equal(asOf), "as-of 必须与价格出自同一次快照")
	assert.Equal(t, risk.SourceRealtimeQuote, q.Source)
	require.NoError(t, q.Validate(decision))
}

func TestReferenceQuoteFallsBackToBarVisibleAt(t *testing.T) {
	t.Parallel()

	decision := mktTime(2026, 12, 1, 16, 0)
	visible := mktTime(2026, 12, 1, 15, 0)
	mem := marketdata.NewInMemoryProvider()
	mem.LoadOHLCV("600000.SH", []domain.OHLCV{
		{Symbol: "600000.SH", Date: utcDate(2026, 12, 1), Close: 10, VisibleAt: visible},
	})

	// `*inmemoryProvider` 不实现 GetLatestQuote ⇒ 走 K 线档，as-of 取 bar 的 VisibleAt。
	q, err := NewLivePortfolioReader(&gateTrader{}, mem).ReferenceQuote(context.Background(), "600000.SH", decision)
	require.NoError(t, err)
	assert.InDelta(t, 10, q.Price, 1e-9)
	assert.True(t, q.AsOf.Equal(visible), "as-of 必须来自同一根 bar 的 PIT 可见时刻")
	assert.Equal(t, risk.SourceMarketBar, q.Source)
}

func TestReferenceQuoteUntimedBarKeepsZeroAsOf(t *testing.T) {
	t.Parallel()

	// 遗留取数路径不声明 VisibleAt（`OHLCV.Frequency` 同为未声明）：价可用、时刻不可判。
	mem := marketdata.NewInMemoryProvider()
	mem.LoadOHLCV("600000.SH", []domain.OHLCV{
		{Symbol: "600000.SH", Date: utcDate(2026, 12, 1), Close: 10},
	})

	q, err := NewLivePortfolioReader(&gateTrader{}, mem).ReferenceQuote(context.Background(), "600000.SH", mktTime(2026, 12, 1, 16, 0))
	require.NoError(t, err)
	assert.InDelta(t, 10, q.Price, 1e-9)
	assert.False(t, q.HasAsOf(), "bar 没声明可见时刻时不得用 bar 的 Date 或「现在」凑一个")
}

func TestReferenceQuoteIgnoresFutureBars(t *testing.T) {
	t.Parallel()

	mem := marketdata.NewInMemoryProvider()
	mem.LoadOHLCV("600000.SH", []domain.OHLCV{
		{Symbol: "600000.SH", Date: utcDate(2026, 12, 1), Close: 10, VisibleAt: mktTime(2026, 12, 1, 15, 0)},
		// 未来才可见的 bar：价 12，但决策时刻看不到它。
		{Symbol: "600000.SH", Date: utcDate(2026, 12, 1), Close: 12, VisibleAt: mktTime(2026, 12, 1, 17, 0)},
	})

	q, err := NewLivePortfolioReader(&gateTrader{}, mem).ReferenceQuote(context.Background(), "600000.SH", mktTime(2026, 12, 1, 16, 0))
	require.NoError(t, err)
	assert.InDelta(t, 10, q.Price, 1e-9, "未来可见的 bar 既不能定价也不能定时（前视泄漏）")
}

func TestReferenceQuoteErrors(t *testing.T) {
	t.Parallel()

	decision := mktTime(2026, 12, 1, 10, 0)

	_, err := NewLivePortfolioReader(nil, nil).ReferenceQuote(context.Background(), "600000.SH", decision)
	require.Error(t, err, "未接 broker 通道必须报错")

	_, err = NewLivePortfolioReader(&gateTrader{}, nil).ReferenceQuote(context.Background(), "600000.SH", decision)
	require.Error(t, err)

	_, err = NewLivePortfolioReader(&gateTrader{}, marketdata.NewInMemoryProvider()).
		ReferenceQuote(context.Background(), "000001.SZ", decision)
	require.Error(t, err, "无持仓、无快照、无 bar ⇒ 没有价可给，不得返回零价")

	_, err = NewLivePortfolioReader(&gateTrader{}, marketdata.NewInMemoryProvider()).
		ReferenceQuote(context.Background(), "600000.SH", time.Time{})
	require.Error(t, err, "缺决策时刻必须报错（零值会被读成 0001-01-01）")

	// 快照与 K 线都失败：错误里要同时点名两条腿。
	failing := &timedProvider{Provider: marketdata.NewInMemoryProvider(), err: errors.New("feed down")}
	_, err = NewLivePortfolioReader(&gateTrader{}, failing).ReferenceQuote(context.Background(), "600000.SH", decision)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "feed down")
}

// ─── 替身时刻 ────────────────────────────────────────────────────────

func mktTime(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, risk.MarketLocation())
}

func utcDate(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
