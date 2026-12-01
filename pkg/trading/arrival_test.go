package trading

// I-V17.P7（E-V17-4）：决策时点价捕获的判据。
//
// 每条用例钉住一个「捕获失败」形态：缺行情源 / 读失败 / 非正价 / 缺来源 /
// 缺时戳，都必须落成 uncovered + 原因，而不是 captured 或 0。反过来，
// 有完整观测时必须原样带出来源与时戳 —— 少了这两样，TCA 无法复核。

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/ledger"
)

type fakeArrivalSource struct {
	name  string
	quote ArrivalQuote
	err   error
	calls int
}

func (f *fakeArrivalSource) Name() string { return f.name }

func (f *fakeArrivalSource) ObserveArrival(_ context.Context, _ string, _ cdom.Direction) (ArrivalQuote, error) {
	f.calls++
	return f.quote, f.err
}

func TestDecisionArrivalCapture(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 31, 0, 0, time.UTC)

	t.Run("有完整观测：captured 带值、来源与时戳", func(t *testing.T) {
		src := &fakeArrivalSource{
			name:  "realtime_l1",
			quote: ArrivalQuote{Price: 10.25, Source: "realtime_l1", ObservedAt: at},
		}
		obs := CaptureArrival(context.Background(), src, "600000.SH", cdom.DirectionLong)
		require.NoError(t, obs.Validate())
		assert.True(t, obs.Known())
		assert.Equal(t, 10.25, obs.Value)
		assert.Equal(t, "realtime_l1", obs.Source)
		assert.Equal(t, at, obs.ObservedAt)
		assert.Empty(t, obs.Reason)
		assert.Equal(t, 1, src.calls)
	})

	t.Run("行情源未装配：uncovered 且原因必填", func(t *testing.T) {
		obs := CaptureArrival(context.Background(), nil, "600000.SH", cdom.DirectionLong)
		assertUncovered(t, obs)
		assert.Contains(t, obs.Reason, "未装配")
	})

	t.Run("读取失败：uncovered 且原因含源名", func(t *testing.T) {
		src := &fakeArrivalSource{name: "realtime_l1", err: errors.New("connection reset")}
		obs := CaptureArrival(context.Background(), src, "600000.SH", cdom.DirectionLong)
		assertUncovered(t, obs)
		assert.Contains(t, obs.Reason, "realtime_l1")
		assert.Contains(t, obs.Reason, "connection reset")
	})

	t.Run("非正价或非有限数：uncovered", func(t *testing.T) {
		for _, price := range []float64{0, -1, math.NaN(), math.Inf(1)} {
			src := &fakeArrivalSource{
				name:  "realtime_l1",
				quote: ArrivalQuote{Price: price, Source: "realtime_l1", ObservedAt: at},
			}
			obs := CaptureArrival(context.Background(), src, "600000.SH", cdom.DirectionLong)
			assertUncovered(t, obs)
			assert.Contains(t, obs.Reason, "非法价格", "price=%v 必须说明是非法价格", price)
		}
	})

	t.Run("缺来源：uncovered（无法归因到哪一路行情）", func(t *testing.T) {
		src := &fakeArrivalSource{name: "realtime_l1", quote: ArrivalQuote{Price: 10.25, ObservedAt: at}}
		obs := CaptureArrival(context.Background(), src, "600000.SH", cdom.DirectionLong)
		assertUncovered(t, obs)
		assert.Contains(t, obs.Reason, "来源")
	})

	t.Run("缺时戳：uncovered（无法确定是哪个时刻的价）", func(t *testing.T) {
		src := &fakeArrivalSource{name: "realtime_l1", quote: ArrivalQuote{Price: 10.25, Source: "realtime_l1"}}
		obs := CaptureArrival(context.Background(), src, "600000.SH", cdom.DirectionLong)
		assertUncovered(t, obs)
		assert.Contains(t, obs.Reason, "时戳")
	})
}

func TestQuoteFeedArrivalSourceUsesOppositeSide(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 31, 0, 0, time.UTC)

	t.Run("买入取卖一、卖出取买一", func(t *testing.T) {
		src, err := NewQuoteFeedArrivalSource("bar_replay", func(symbol string) (Quote, error) {
			return Quote{Symbol: symbol, Timestamp: at, Bid: 9.99, Ask: 10.01, Close: 10.5}, nil
		})
		require.NoError(t, err)
		assert.Equal(t, "bar_replay", src.Name(), "来源名必须可用于归因")

		buy, err := src.ObserveArrival(context.Background(), "600000.SH", cdom.DirectionLong)
		require.NoError(t, err)
		assert.Equal(t, 10.01, buy.Price, "买入的到达价必须是卖一，不是收盘价")
		assert.Equal(t, "bar_replay", buy.Source)
		assert.Equal(t, at, buy.ObservedAt)

		sell, err := src.ObserveArrival(context.Background(), "600000.SH", cdom.DirectionClose)
		require.NoError(t, err)
		assert.Equal(t, 9.99, sell.Price, "卖出的到达价必须是买一，不是收盘价")
	})

	t.Run("对应一侧缺报价：报错而不是回退收盘价", func(t *testing.T) {
		src, err := NewQuoteFeedArrivalSource("bar_replay", func(string) (Quote, error) {
			return Quote{Timestamp: at, Close: 10.5}, nil
		})
		require.NoError(t, err)
		_, err = src.ObserveArrival(context.Background(), "600000.SH", cdom.DirectionLong)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "收盘价")
	})

	t.Run("缺时戳：报错", func(t *testing.T) {
		src, err := NewQuoteFeedArrivalSource("bar_replay", func(string) (Quote, error) {
			return Quote{Bid: 9.99, Ask: 10.01}, nil
		})
		require.NoError(t, err)
		_, err = src.ObserveArrival(context.Background(), "600000.SH", cdom.DirectionLong)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "时戳")
	})

	t.Run("构造参数非法：拒绝", func(t *testing.T) {
		_, err := NewQuoteFeedArrivalSource("  ", func(string) (Quote, error) { return Quote{}, nil })
		require.Error(t, err)
		_, err = NewQuoteFeedArrivalSource("bar_replay", nil)
		require.Error(t, err)
	})
}

// assertUncovered 断言观测是「未覆盖且原因必填」，并且不参与计算。
func assertUncovered(t *testing.T, obs ledger.PriceObservation) {
	t.Helper()
	require.NoError(t, obs.Validate(), "uncovered 观测必须自洽（原因必填）")
	assert.Equal(t, ledger.PriceUncovered, obs.State)
	assert.False(t, obs.Known())
	assert.Zero(t, obs.Value, "未覆盖的值必须是 0 且不参与计算")
	assert.NotEmpty(t, obs.Reason)
}
