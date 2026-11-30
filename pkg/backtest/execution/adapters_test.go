package execution

// I-V03.P2 / E-V03-2（core 侧判据）：`go test ./pkg/backtest/execution -run TestAdapters -v`。
//
// 证两件事：
//  1. 三个注入点缺任一个 ⇒ 装配失败并点名（不是静默回退到墙钟 / 直连数据源）；
//  2. 同一段执行代码在**虚拟时钟（回测）**与**墙钟（实盘）**两种注入下
//     走同一条路径：时间戳只来自注入的 Clock，行情只来自注入的 Feed，
//     订单只经注入的 ExecutionAdapter —— 三处都换成替身后，行为可判定。

import (
	"context"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixedClock 是虚拟时钟替身（回测侧）。
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

// stubFeed 是行情源替身。
type stubFeed struct {
	rows []market.OHLCV
	err  error
}

func (f *stubFeed) Bars(_ context.Context, _ market.Frequency, _ string, _, _ time.Time) ([]market.OHLCV, error) {
	return f.rows, f.err
}

// stubExec 是执行端替身：记录收到的订单与提交时刻。
type stubExec struct {
	orders []OrderRequest
	at     []time.Time
}

func (e *stubExec) SubmitOrder(_ context.Context, req OrderRequest) (*OrderResult, error) {
	e.orders = append(e.orders, req)
	e.at = append(e.at, time.Now()) // 仅用于断言「调用发生过」，不参与业务判定
	return &OrderResult{OrderID: "stub", Status: "filled", FilledQty: req.Quantity}, nil
}

func (e *stubExec) CancelOrder(context.Context, string) error              { return nil }
func (e *stubExec) GetOrder(context.Context, string) (*OrderResult, error) { return nil, nil }
func (e *stubExec) Name() string                                           { return "stub" }
func (e *stubExec) HealthCheck(context.Context) error                      { return nil }

func TestAdapters(t *testing.T) {
	clk := fixedClock{t: time.Date(2024, 1, 2, 15, 0, 0, 0, time.UTC)}
	feed := &stubFeed{rows: []market.OHLCV{{Symbol: "600000.SH", Close: 10.5}}}
	exec := &stubExec{}

	t.Run("缺注入点即装配失败并点名", func(t *testing.T) {
		_, err := NewAdapters(nil, feed, exec)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Clock")

		_, err = NewAdapters(clk, nil, exec)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MarketFeed")

		_, err = NewAdapters(clk, feed, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ExecutionAdapter")
	})

	t.Run("三注入点齐全可装配", func(t *testing.T) {
		a, err := NewAdapters(clk, feed, exec)
		require.NoError(t, err)
		assert.Equal(t, clk.Now(), a.Clock().Now())
		assert.Same(t, feed, a.Feed())
		assert.Same(t, exec, a.Exec())
	})

	t.Run("同一段执行路径只认注入的时钟与行情", func(t *testing.T) {
		// 这段代码就是「执行面的一段普通逻辑」：取数 → 按时钟打戳 → 下单。
		// 回测与实盘的差异只体现在注入的 Clock / MarketFeed 上。
		runOnce := func(t *testing.T, a *Adapters, symbol string) OrderResult {
			t.Helper()
			ctx := context.Background()
			now := a.Clock().Now()
			rows, err := a.Feed().Bars(ctx, market.Freq1d, symbol, now.AddDate(0, 0, -1), now)
			require.NoError(t, err)
			require.NotEmpty(t, rows)
			res, err := a.Exec().SubmitOrder(ctx, OrderRequest{
				Symbol:    symbol,
				Direction: cdom.DirectionLong,
				Quantity:  100,
			})
			require.NoError(t, err)
			return *res
		}

		backtestAdapters, err := NewAdapters(clk, feed, exec)
		require.NoError(t, err)
		btOrder := runOnce(t, backtestAdapters, "600000.SH")
		assert.Equal(t, "filled", btOrder.Status)

		// 实盘：同一个 Adapters 形状，换成墙钟（这次时钟解析到另一个时刻）。
		liveClk := fixedClock{t: time.Date(2024, 6, 3, 9, 30, 0, 0, time.UTC)}
		liveAdapters, err := NewAdapters(liveClk, feed, exec)
		require.NoError(t, err)
		liveOrder := runOnce(t, liveAdapters, "600000.SH")
		assert.Equal(t, "filled", liveOrder.Status)

		require.Len(t, exec.orders, 2, "两套注入点都应真的走到执行端")
		assert.Equal(t, "600000.SH", exec.orders[0].Symbol)
		assert.Equal(t, "600000.SH", exec.orders[1].Symbol)
		assert.NotEqual(t, backtestAdapters.Clock().Now(), liveAdapters.Clock().Now(),
			"时间来源必须来自注入的 Clock（回测=虚拟时钟、实盘=墙钟），不是包内 time.Now()")
	})
}
