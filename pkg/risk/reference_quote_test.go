package risk

// E-V42-7 的判据之一：**参考价必须带 as-of，拿不到时戳不得冒充「当前」**。
//
// 这里钉的是端口本身（`ReferenceQuote` / `ReferenceQuoteReader`），不含交易时钟判定
// （那在 `freshness_session_test.go`）。四类拒绝各一条：价格非法、来源未登记、缺 as-of、
// as-of 在未来。

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReferenceQuoteValidate(t *testing.T) {
	t.Parallel()

	decision := mkt(2026, 12, 1, 10, 0)
	timed := ReferenceQuote{Price: 10.5, AsOf: mkt(2026, 12, 1, 9, 59), Source: SourceRealtimeQuote}

	t.Run("带时戳的价可判", func(t *testing.T) {
		require.NoError(t, timed.Validate(decision))
		assert.True(t, timed.HasAsOf())
	})

	t.Run("缺时戳 ⇒ 拒（不可判，不是新鲜）", func(t *testing.T) {
		err := (ReferenceQuote{Price: 10.5, Source: SourceBrokerPosition}).Validate(decision)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "没有 as-of")
		assert.Contains(t, err.Error(), "缺时戳不等于新鲜")
	})

	t.Run("零值 AsOf 不会被当成「很久以前」或「现在」", func(t *testing.T) {
		q := ReferenceQuote{Price: 10.5, Source: SourceMarketBar}
		assert.False(t, q.HasAsOf())
		assert.Error(t, q.Validate(decision), "零 AsOf 必须拦住，不然下游会拿 0001-01-01 算出一个负数交易龄")
	})

	t.Run("非正/非有限价 ⇒ 拒", func(t *testing.T) {
		for _, price := range []float64{0, -1, math.NaN()} {
			q := ReferenceQuote{Price: price, AsOf: timed.AsOf, Source: SourceRealtimeQuote}
			require.Error(t, q.Validate(decision), "price=%v", price)
		}
	})

	t.Run("未登记来源 ⇒ 拒", func(t *testing.T) {
		q := ReferenceQuote{Price: 10.5, AsOf: timed.AsOf, Source: ReferencePriceSource("unknown_feed")}
		err := q.Validate(decision)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "未登记")
	})

	t.Run("未来时戳 ⇒ 拒（前视泄漏不是更新鲜）", func(t *testing.T) {
		q := ReferenceQuote{Price: 10.5, AsOf: decision.Add(time.Minute), Source: SourceRealtimeQuote}
		err := q.Validate(decision)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "未来时戳")
	})

	t.Run("来源能力表", func(t *testing.T) {
		assert.True(t, SourceRealtimeQuote.Timed())
		assert.True(t, SourceMarketBar.Timed())
		assert.False(t, SourceBrokerPosition.Timed(), "持仓行结构上没有时戳，不得自称定时")
		assert.True(t, SourceBrokerPosition.Known())
		assert.False(t, ReferencePriceSource("").Known())
	})
}

// TestReferenceQuoteReaderIsAPort 钉住「取数口不接受隐式当前时刻」：decision 是显式入参。
func TestReferenceQuoteReaderIsAPort(t *testing.T) {
	t.Parallel()

	var reader ReferenceQuoteReader = referenceQuoteFunc(func(_ context.Context, _ string, decision time.Time) (ReferenceQuote, error) {
		return ReferenceQuote{Price: 1, AsOf: decision.Add(-time.Minute), Source: SourceRealtimeQuote}, nil
	})
	q, err := reader.ReferenceQuote(context.Background(), "600000.SH", mkt(2026, 12, 1, 10, 0))
	require.NoError(t, err)
	assert.True(t, q.HasAsOf())
}

type referenceQuoteFunc func(ctx context.Context, symbol string, decision time.Time) (ReferenceQuote, error)

func (f referenceQuoteFunc) ReferenceQuote(ctx context.Context, symbol string, decision time.Time) (ReferenceQuote, error) {
	return f(ctx, symbol, decision)
}
