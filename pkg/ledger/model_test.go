package ledger

// I-V17.P1（E-V17-1）判据：账本模型的主键/外键语义与「缺失不伪装成零」。
//
// 设计 §1 V-17 的失败语义：「缺 `arrival_price` 记「未覆盖」，不填 0」、
// 「主键含 order_id/fill_id，外键 decision_id」。这里逐条把它变成可失败用例：
// 缺决策引用的订单/成交、同日可卖的持仓批次、断裂的现金余额链、超量成交
// 都必须被拒绝，而不是静默入账。

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustPrice(t *testing.T, v float64) PriceObservation {
	t.Helper()
	obs, err := CapturePrice(v)
	require.NoError(t, err)
	return obs
}

func orderFixture(t *testing.T) OrderLedgerEntry {
	t.Helper()
	return OrderLedgerEntry{
		OrderID:      "ORD-1",
		DecisionID:   "dec-1",
		Symbol:       "600000.SH",
		Side:         SideBuy,
		OrderType:    "market",
		Quantity:     1000,
		ArrivalPrice: mustPrice(t, 10.0),
		SubmittedAt:  time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC),
	}
}

func fillFixture(t *testing.T, order OrderLedgerEntry) FillLedgerEntry {
	t.Helper()
	return FillLedgerEntry{
		FillID:       order.OrderID + "-F1",
		OrderID:      order.OrderID,
		DecisionID:   order.DecisionID,
		Symbol:       order.Symbol,
		Side:         order.Side,
		Quantity:     order.Quantity,
		Price:        10.05,
		Fee:          31.15,
		FeeCaliberID: "ashare-commission-v1",
		FilledAt:     order.SubmittedAt.Add(time.Minute),
	}
}

func TestLedgerModel(t *testing.T) {
	t.Run("arrival_price：缺失只能显式未覆盖，不能用 0 冒充", func(t *testing.T) {
		_, err := CapturePrice(0)
		require.Error(t, err, "0 不是可捕获的价格")
		_, err = CapturePrice(-1)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrEntryInvalid))

		bogus := PriceObservation{State: PriceUncovered, Value: 12.5, Reason: "bar 缺失"}
		require.Error(t, bogus.Validate(), "未覆盖却带值必须拒绝")

		noReason := PriceObservation{State: PriceUncovered}
		require.Error(t, noReason.Validate(), "未覆盖必须写原因")

		uncovered := UncoveredPrice("bar 缺失")
		require.NoError(t, uncovered.Validate())
		assert.False(t, uncovered.Known())
		assert.Zero(t, uncovered.Value)
	})

	t.Run("订单：缺 decision_id / 数量非正 / 缺时报一律拒绝", func(t *testing.T) {
		base := orderFixture(t)
		require.NoError(t, base.Validate())

		noDecision := base
		noDecision.DecisionID = "  "
		assert.ErrorIs(t, noDecision.Validate(), ErrEntryInvalid)

		zeroQty := base
		zeroQty.Quantity = 0
		assert.ErrorIs(t, zeroQty.Validate(), ErrEntryInvalid)

		noTime := base
		noTime.SubmittedAt = time.Time{}
		assert.ErrorIs(t, noTime.Validate(), ErrEntryInvalid)

		badSide := base
		badSide.Side = "long"
		assert.ErrorIs(t, badSide.Validate(), ErrEntryInvalid)
	})

	t.Run("账本只追加：重复主键不覆盖", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))

		replaced := order
		replaced.Quantity = 2000
		err := book.AppendOrder(replaced)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrLedgerDuplicate)

		got, ok := book.Order(order.OrderID)
		require.True(t, ok)
		assert.InDelta(t, 1000, got.Quantity, 1e-9, "重复写入不得改写既有记录")
	})

	t.Run("成交：必须引用账本内订单，且决策/标的/方向一致", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))

		orphan := fillFixture(t, order)
		orphan.OrderID = "ORD-404"
		assert.True(t, errors.Is(book.AppendFill(orphan), ErrFillWithoutOrder))

		wrongDecision := fillFixture(t, order)
		wrongDecision.DecisionID = "dec-other"
		assert.ErrorIs(t, book.AppendFill(wrongDecision), ErrEntryInvalid)

		wrongSide := fillFixture(t, order)
		wrongSide.Side = SideSell
		assert.ErrorIs(t, book.AppendFill(wrongSide), ErrEntryInvalid)

		noCaliber := fillFixture(t, order)
		noCaliber.FeeCaliberID = ""
		assert.ErrorIs(t, book.AppendFill(noCaliber), ErrEntryInvalid)
	})

	t.Run("同一订单超量成交拒绝", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))
		// 柜台先确认 800 股，账本才可能落这 800 股（I-V36.P5）。
		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-1-A1", OrderID: order.OrderID, Seq: 1, Status: AckPartialFilled,
			Producer: "counter:mock", FilledQuantity: 800,
			ConfirmedAt: order.SubmittedAt.Add(time.Minute),
		}))

		partial := fillFixture(t, order)
		partial.FillID = "F-partial"
		partial.Quantity = 800
		require.NoError(t, book.AppendFill(partial))

		over := fillFixture(t, order)
		over.FillID = "F-over"
		over.Quantity = 300
		assert.ErrorIs(t, book.AppendFill(over), ErrOverfill)

		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-1-A2", OrderID: order.OrderID, Seq: 2, Status: AckFilled,
			Producer: "counter:mock", FilledQuantity: order.Quantity,
			ConfirmedAt: order.SubmittedAt.Add(2 * time.Minute),
		}))
		rest := fillFixture(t, order)
		rest.FillID = "F-rest"
		rest.Quantity = 200
		require.NoError(t, book.AppendFill(rest), "补足委托量仍应接受")
	})

	t.Run("持仓批次：同日可卖违反 T+1", func(t *testing.T) {
		lot := PositionLot{
			LotID:        "LOT-1",
			DecisionID:   "dec-1",
			Symbol:       "600000.SH",
			Quantity:     1000,
			CostPrice:    10.05,
			AcquiredAt:   time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC),
			SellableFrom: time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC),
		}
		assert.ErrorIs(t, lot.Validate(), ErrEntryInvalid)

		lot.SellableFrom = time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
		require.NoError(t, lot.Validate())
	})

	t.Run("守恒校验：一致账本为绿，余额链断裂为红", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))
		require.NoError(t, book.AppendAck(filledAck(t, order)))
		require.NoError(t, book.AppendFill(fillFixture(t, order)))
		require.NoError(t, book.AppendLot(PositionLot{
			LotID:        "LOT-1",
			DecisionID:   order.DecisionID,
			Symbol:       order.Symbol,
			Quantity:     order.Quantity,
			CostPrice:    10.05,
			AcquiredAt:   order.SubmittedAt.Add(time.Minute),
			SellableFrom: order.SubmittedAt.Add(24 * time.Hour),
		}))
		require.NoError(t, book.AppendCash(CashLedgerEntry{
			EntryID:      "C-1",
			Account:      "paper",
			Currency:     "CNY",
			Kind:         CashBuy,
			Amount:       -10081.15,
			BalanceAfter: 899918.85,
			RefID:        order.OrderID,
			At:           order.SubmittedAt.Add(time.Minute),
		}))
		require.NoError(t, book.CheckConservation())

		// 余额链断裂：第二笔的期初应为 899918.85，却写成了 900000。
		require.NoError(t, book.AppendCash(CashLedgerEntry{
			EntryID:      "C-2",
			Account:      "paper",
			Currency:     "CNY",
			Kind:         CashSell,
			Amount:       5000,
			BalanceAfter: 900000,
			RefID:        "ORD-2",
			At:           order.SubmittedAt.Add(2 * time.Minute),
		}))
		err := book.CheckConservation()
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCashChainBroken), "期望余额链断裂，实际: %v", err)
	})

	t.Run("记录 hash：同内容同 hash，改一字节即变", func(t *testing.T) {
		order := orderFixture(t)
		h1, err := order.Hash()
		require.NoError(t, err)
		h2, err := order.Hash()
		require.NoError(t, err)
		assert.Equal(t, h1, h2)
		assert.Len(t, h1, 64)

		changed := order
		changed.Quantity = 1200
		h3, err := changed.Hash()
		require.NoError(t, err)
		assert.NotEqual(t, h1, h3)
	})
}
