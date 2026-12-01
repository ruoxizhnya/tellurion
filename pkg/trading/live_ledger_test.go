package trading

// CORE-V2-V17-ARRIVAL-LEDGER-WRITE 判据：实盘订单与成交写权威账本。
//
// 每条用例钉一个失败面：
//  1. mock 通道一笔下单 ⇒ 账本出现对应 order/fill，且守恒成立
//     （现金 + 持仓市值 = 初值 + 已实现盈亏 − 费用）；
//  2. 决策时点未捕获 ⇒ 账本里是 uncovered（带原因），**不是** captured 0；
//  3. 同 fill_id 同内容的重放 ⇒ 计为 replayed，不写第二笔；
//  4. 同 fill_id 但数量/价格/费用不符 ⇒ 报错，不落第二笔也不假装重放；
//  5. 缺 decision_id ⇒ 通道零调用、账本为空（fail-closed）；
//  6. 回执缺费用 ⇒ 报错，不以 0 入账；
//  7. 通道状态 unknown ⇒ 订单落账但不写确认（未决不是受理）。

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/execution"
	"tellurion/pkg/ledger"
)

// liveTestTime 是全部用例的固定时戳（不用墙钟）。
var liveTestTime = time.Date(2026, 12, 1, 9, 31, 0, 0, time.UTC)

// fakeLiveChannel 是 mock 通道：下单 + 成交回执读面（LiveTrader + FillReceiptSource）。
type fakeLiveChannel struct {
	mu          sync.Mutex
	submitCalls int
	result      *OrderResult
	receipts    []FillReceipt
	pulls       int
}

func (c *fakeLiveChannel) SubmitOrder(_ context.Context, symbol string, direction cdom.Direction,
	orderType domain.OrderType, quantity, _ float64) (*OrderResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.submitCalls++
	result := *c.result
	result.Symbol = symbol
	result.Direction = direction
	result.OrderType = orderType
	if result.Quantity == 0 {
		result.Quantity = quantity
	}
	return &result, nil
}

func (c *fakeLiveChannel) CancelOrder(context.Context, string) error { return nil }

func (c *fakeLiveChannel) GetOrder(context.Context, string) (*OrderResult, error) {
	return nil, errors.New("not implemented")
}

func (c *fakeLiveChannel) GetPositions(context.Context) ([]PositionInfo, error) {
	return nil, errors.New("not implemented")
}

func (c *fakeLiveChannel) GetAccount(context.Context) (*AccountInfo, error) {
	return nil, errors.New("not implemented")
}

func (c *fakeLiveChannel) Name() string { return "mock-channel" }

func (c *fakeLiveChannel) HealthCheck(context.Context) error { return nil }

func (c *fakeLiveChannel) EmergencyFlatten(context.Context, string) (*EmergencyFlattenResult, error) {
	return nil, errors.New("not implemented")
}

func (c *fakeLiveChannel) FillReceipts(_ context.Context, _ time.Time) ([]FillReceipt, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pulls++
	out := make([]FillReceipt, len(c.receipts))
	copy(out, c.receipts)
	return out, nil
}

func (c *fakeLiveChannel) submits() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.submitCalls
}

// filledChannel 造一个「一笔买入立即全部成交」的 mock 通道。
func filledChannel(arrival ledger.PriceObservation) *fakeLiveChannel {
	fee := 5.05
	return &fakeLiveChannel{
		result: &OrderResult{
			OrderID:      "core-ord-1",
			Status:       "filled",
			FilledQty:    100,
			FillPrice:    10.5,
			Fee:          fee,
			SubmittedAt:  liveTestTime,
			ArrivalPrice: arrival,
		},
		receipts: []FillReceipt{{
			FillID:   "MOCK-F-000001",
			OrderID:  "core-ord-1",
			Quantity: 100,
			Price:    10.5,
			Fee:      &fee,
			FilledAt: liveTestTime,
		}},
	}
}

// newLiveWriter 造一个接账本的实盘写入器（期初现金 100 万）。
func newLiveWriter(t *testing.T, channel *fakeLiveChannel, mutate func(*LiveLedgerConfig)) (*LiveLedgerWriter, *ledger.Book) {
	t.Helper()
	book := ledger.NewBook()
	cfg := LiveLedgerConfig{
		Book:        book,
		Trader:      channel,
		Receipts:    channel,
		Account:     "ACC-1",
		Currency:    "CNY",
		OpeningCash: 1_000_000,
		Now:         func() time.Time { return liveTestTime },
	}
	if mutate != nil {
		mutate(&cfg)
	}
	writer, err := NewLiveLedgerWriter(cfg)
	require.NoError(t, err)
	return writer, book
}

// liveBuyRequest 是一笔带决策引用的市价买入。
func liveBuyRequest(decisionID string) LiveOrderRequest {
	return LiveOrderRequest{
		DecisionID:  decisionID,
		Symbol:      "600519.SH",
		Direction:   cdom.DirectionLong,
		OrderType:   domain.OrderTypeMarket,
		Quantity:    100,
		SubmittedAt: liveTestTime,
	}
}

// assertEquityConservation 校验「现金 + 持仓市值 = 初值 + 已实现盈亏 − 费用」。
//
// 持仓按最近一笔成交价估值、已实现盈亏按成交流算；本用例只有买入，
// 已实现为 0，等式退化成「现金 + 买入成本 = 初值 − 费用」—— 正好能抓住
// 「现金流水漏记或错记费用」这类写入错误。
func assertEquityConservation(t *testing.T, book *ledger.Book, opening float64) {
	t.Helper()
	cash := opening
	if entries := book.Cash(); len(entries) > 0 {
		cash = entries[len(entries)-1].BalanceAfter
	}
	netQty := map[string]float64{}
	marks := map[string]float64{}
	var fees, realized float64
	for _, fill := range book.Fills() {
		fees += fill.Fee
		marks[fill.Symbol] = fill.Price
		if fill.Side == ledger.SideBuy {
			netQty[fill.Symbol] += fill.Quantity
			continue
		}
		netQty[fill.Symbol] -= fill.Quantity
		realized += (fill.Price - marks[fill.Symbol]) * fill.Quantity
	}
	var marketValue float64
	for symbol, qty := range netQty {
		marketValue += qty * marks[symbol]
	}
	require.InDelta(t, cash+marketValue, opening+realized-fees, 1e-6,
		"守恒不成立：现金 %.4f + 市值 %.4f ≠ 初值 %.4f + 已实现 %.4f − 费用 %.4f",
		cash, marketValue, opening, realized, fees)
}

func TestLiveLedgerWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("mock 通道一笔买入：订单与成交落账，守恒成立", func(t *testing.T) {
		t.Parallel()
		arrival, err := ledger.CapturePriceAt(10.4, "realtime_l1", liveTestTime)
		require.NoError(t, err)
		channel := filledChannel(arrival)
		writer, book := newLiveWriter(t, channel, nil)

		result, err := writer.Submit(ctx, liveBuyRequest("dec-0001"))
		require.NoError(t, err)
		require.Equal(t, "core-ord-1", result.OrderID)
		assert.Equal(t, 1, channel.submits())

		orders := book.Orders()
		require.Len(t, orders, 1)
		order := orders[0]
		assert.Equal(t, "dec-0001", order.DecisionID, "订单必须能回溯到决策")
		assert.Equal(t, "600519.SH", order.Symbol)
		assert.Equal(t, ledger.SideBuy, order.Side)
		assert.Equal(t, 100.0, order.Quantity)
		require.True(t, order.ArrivalPrice.Known(), "决策时点已捕获的到达价必须原样落账")
		assert.Equal(t, 10.4, order.ArrivalPrice.Value)
		assert.Equal(t, "realtime_l1", order.ArrivalPrice.Source)
		assert.Equal(t, liveTestTime, order.ArrivalPrice.ObservedAt)

		fills := book.Fills()
		require.Len(t, fills, 1)
		fill := fills[0]
		assert.Equal(t, "MOCK-F-000001", fill.FillID)
		assert.Equal(t, "core-ord-1", fill.OrderID)
		assert.Equal(t, "dec-0001", fill.DecisionID, "成交单独拿出来也能回溯决策")
		assert.Equal(t, execution.FeeCaliberID, fill.FeeCaliberID)
		assert.Equal(t, 5.05, fill.Fee)
		assert.Equal(t, "mock-channel", fill.Venue)

		cash := book.Cash()
		require.Len(t, cash, 1)
		assert.InDelta(t, 1_000_000-100*10.5-5.05, cash[0].BalanceAfter, 1e-9)
		assert.Equal(t, "MOCK-F-000001", cash[0].RefID)

		require.NoError(t, book.CheckConservation())
		assertEquityConservation(t, book, 1_000_000)
	})

	t.Run("决策时点未捕获：账本记 uncovered 带原因，不是 captured 0", func(t *testing.T) {
		t.Parallel()
		channel := filledChannel(ledger.PriceObservation{})
		writer, book := newLiveWriter(t, channel, nil) // 无 ArrivalSource

		_, err := writer.Submit(ctx, liveBuyRequest("dec-0002"))
		require.NoError(t, err)

		orders := book.Orders()
		require.Len(t, orders, 1)
		obs := orders[0].ArrivalPrice
		assert.Equal(t, ledger.PriceUncovered, obs.State, "未捕获必须是 uncovered，不是 captured")
		assert.False(t, obs.Known())
		assert.Equal(t, 0.0, obs.Value, "uncovered 的值恒为 0 且不参与计算")
		assert.NotEmpty(t, obs.Reason, "未覆盖必须写原因，否则追不到数据缺口")
	})

	t.Run("同 fill_id 同内容的重放：计为 replayed，不写第二笔", func(t *testing.T) {
		t.Parallel()
		channel := filledChannel(ledger.PriceObservation{})
		writer, book := newLiveWriter(t, channel, nil)

		_, err := writer.Submit(ctx, liveBuyRequest("dec-0003"))
		require.NoError(t, err)

		replay, err := writer.Ingest(ctx)
		require.NoError(t, err)
		assert.Equal(t, 1, replay.Pulled)
		assert.Equal(t, 0, replay.Written, "重放不得算成新写入")
		assert.Equal(t, 1, replay.Replayed, "同一笔回执被重新读到必须计为 replayed")
		assert.Len(t, book.Fills(), 1, "同 fill_id 重放不得写第二笔")
		assert.Len(t, book.Cash(), 1)
		require.NoError(t, book.CheckConservation())
		assertEquityConservation(t, book, 1_000_000)
	})

	t.Run("同 fill_id 内容不一致：报错，不落第二笔也不假装重放", func(t *testing.T) {
		t.Parallel()
		channel := filledChannel(ledger.PriceObservation{})
		writer, book := newLiveWriter(t, channel, nil)

		_, err := writer.Submit(ctx, liveBuyRequest("dec-0004"))
		require.NoError(t, err)

		fee := 5.05
		collision := FillReceipt{
			FillID:   "MOCK-F-000001", // 撞号：同一笔成交号
			OrderID:  "core-ord-1",
			Quantity: 100,
			Price:    10.6, // 成交价不同
			Fee:      &fee,
			FilledAt: liveTestTime,
		}
		written, err := writer.RecordFill(ctx, collision)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrFillReceiptMismatch), "撞号必须归到 ErrFillReceiptMismatch（得到 %v）", err)
		assert.False(t, written)
		assert.Len(t, book.Fills(), 1, "撞号不得落第二笔")
		assert.Len(t, book.Cash(), 1)
	})

	t.Run("缺 decision_id：通道零调用，账本为空", func(t *testing.T) {
		t.Parallel()
		channel := filledChannel(ledger.PriceObservation{})
		writer, book := newLiveWriter(t, channel, nil)

		_, err := writer.Submit(ctx, liveBuyRequest(" "))
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrOrderWithoutDecision), "缺决策引用必须归到 ErrOrderWithoutDecision（得到 %v）", err)
		assert.Equal(t, 0, channel.submits(), "缺决策引用必须在报送前拦住，通道不得被调用")
		assert.Empty(t, book.Orders())
		assert.Empty(t, book.Fills())
	})

	t.Run("回执缺费用：报错，不以 0 入账", func(t *testing.T) {
		t.Parallel()
		channel := filledChannel(ledger.PriceObservation{})
		channel.receipts[0].Fee = nil // 通道没回带费用
		writer, book := newLiveWriter(t, channel, nil)

		_, err := writer.Submit(ctx, liveBuyRequest("dec-0005"))
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrFillReceiptFeeUnknown), "缺费用必须报错而不是记 0（得到 %v）", err)
		assert.Empty(t, book.Fills(), "费用未知的成交不得入账")
		assert.Empty(t, book.Cash())
	})

	t.Run("通道状态 unknown：订单落账但不写确认", func(t *testing.T) {
		t.Parallel()
		channel := filledChannel(ledger.PriceObservation{})
		channel.result.Status = "unknown"
		channel.receipts = nil
		writer, book := newLiveWriter(t, channel, nil)

		_, err := writer.Submit(ctx, liveBuyRequest("dec-0006"))
		require.NoError(t, err)
		require.Len(t, book.Orders(), 1)
		assert.Empty(t, book.Acks("core-ord-1"), "未决不是受理：unknown 不得写确认")
	})
}
