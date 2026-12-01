package ledger

// I-V36.P5（E-V36-2）判据：ACK 是**订单/持仓落账的确认**，不是「通道回了个 200」。
//
// 设计口径（`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 V-36）：
// 落点 `core:pkg/ledger/ack.go`，**不复用** `broker.order_acks`（那张表是回执
// 幂等映射）；失败语义 =「ACK 缺失不视为成交」。broker 侧管通道边界（柜台没回话
// → `unknown_state` + `ack=nil`），core 侧管落账门禁，两边各管一段。
//
// 这里逐条把口径变成可失败用例：
//  1. 没有确认 → 成交 / 持仓都不得落账（不是告警，是拒绝）；
//  2. 链能证明顺序与归属：seq 连续、prev 闭合、产生方可查；
//  3. 重复 / 乱序 / 张冠李戴必须拒绝；
//  4. 链缺一环要报出来，不能从缺口前「接着算」；
//  5. 审计流重放走同一道门禁（链完整但缺确认，重放依然红）。

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// filledAck 是一条「已全部成交」的确认夹具（每笔订单的第一环）。
func filledAck(t *testing.T, order OrderLedgerEntry) AckEntry {
	t.Helper()
	return AckEntry{
		AckID:          order.OrderID + "-A1",
		OrderID:        order.OrderID,
		Seq:            1,
		Status:         AckFilled,
		Producer:       "counter:mock",
		FilledQuantity: order.Quantity,
		ConfirmedAt:    order.SubmittedAt.Add(time.Minute),
	}
}

// lotFixture 是一笔由 orderFixture 的买单派生的持仓批次。
func lotFixture(order OrderLedgerEntry) PositionLot {
	return PositionLot{
		LotID:        "LOT-1",
		DecisionID:   order.DecisionID,
		Symbol:       order.Symbol,
		Quantity:     order.Quantity,
		CostPrice:    10.05,
		AcquiredAt:   order.SubmittedAt.Add(time.Minute),
		SellableFrom: order.SubmittedAt.Add(24 * time.Hour),
	}
}

func TestAckChain(t *testing.T) {
	t.Run("没有确认：成交与持仓都不得落账", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))

		unacked := fillFixture(t, order)
		require.ErrorIs(t, book.AppendFill(unacked), ErrUnacknowledged)
		assert.Empty(t, book.Fills(), "未确认的成交不得留在账本里")

		// 「受理」不是成交：柜台只说收到了，没说成交了多少。
		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-1-A1", OrderID: order.OrderID, Seq: 1, Status: AckAccepted,
			Producer: "counter:mock", ConfirmedAt: order.SubmittedAt.Add(time.Second),
		}))
		require.ErrorIs(t, book.AppendFill(unacked), ErrUnacknowledged)

		// 持仓由成交派生，同样不得先于确认入账。
		lot := lotFixture(order)
		require.ErrorIs(t, book.AppendLot(lot), ErrUnacknowledged)
		assert.Empty(t, book.Lots())

		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-1-A2", OrderID: order.OrderID, Seq: 2, Status: AckFilled,
			Producer: "counter:mock", FilledQuantity: order.Quantity,
			ConfirmedAt: order.SubmittedAt.Add(2 * time.Second),
		}))
		require.NoError(t, book.AppendFill(fillFixture(t, order)))
		require.NoError(t, book.AppendLot(lot))
		require.NoError(t, book.CheckConservation())
	})

	t.Run("部分确认只能落已确认的那部分", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))
		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-1-A1", OrderID: order.OrderID, Seq: 1, Status: AckPartialFilled,
			Producer: "counter:mock", FilledQuantity: 400,
			ConfirmedAt: order.SubmittedAt.Add(time.Minute),
		}))

		first := fillFixture(t, order)
		first.FillID = "ORD-1-F1"
		first.Quantity = 400
		require.NoError(t, book.AppendFill(first))

		beyond := fillFixture(t, order)
		beyond.FillID = "ORD-1-F2"
		beyond.Quantity = 200
		require.ErrorIs(t, book.AppendFill(beyond), ErrUnacknowledged,
			"确认 400 股不得支撑 600 股的成交")
		assert.Len(t, book.Fills(), 1)
	})

	t.Run("链能证明顺序与归属：seq 连续、prev 闭合、产生方可查", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))

		for _, ack := range []AckEntry{
			{AckID: "ORD-1-A1", Seq: 1, Status: AckAccepted},
			{AckID: "ORD-1-A2", Seq: 2, Status: AckPartialFilled, FilledQuantity: 600},
			{AckID: "ORD-1-A3", Seq: 3, Status: AckFilled, FilledQuantity: 1000},
		} {
			ack.OrderID = order.OrderID
			ack.Producer = "counter:mock"
			ack.ConfirmedAt = order.SubmittedAt.Add(time.Duration(ack.Seq) * time.Second)
			require.NoError(t, book.AppendAck(ack))
		}

		got := book.Acks(order.OrderID)
		require.Len(t, got, 3)
		assert.Equal(t, auditGenesis, got[0].PrevAckHash, "首环无前驱")
		for i := 1; i < len(got); i++ {
			prevHash, err := got[i-1].Hash()
			require.NoError(t, err)
			assert.Equal(t, prevHash, got[i].PrevAckHash, "第 %d 环必须指向第 %d 环", i+1, i)
		}
		for i, ack := range got {
			assert.Equal(t, uint64(i+1), ack.Seq)
			assert.Equal(t, order.OrderID, ack.OrderID, "确认必须挂在自己的订单上")
			assert.Equal(t, "counter:mock", ack.Producer, "确认必须能回答「谁说的」")
		}
		require.NoError(t, VerifyAckChain(got))
	})

	t.Run("重复确认拒绝", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))
		first := filledAck(t, order)
		require.NoError(t, book.AppendAck(first))

		// 同一条确认再送一遍（序号往后挪也不改变「同一条」）。
		replayed := first
		replayed.Seq = 2
		require.ErrorIs(t, book.AppendAck(replayed), ErrAckDuplicate)

		// 换了确认号但序号相同：同一环被确认了两次。
		sameSeq := first
		sameSeq.AckID = "ORD-1-A9"
		require.ErrorIs(t, book.AppendAck(sameSeq), ErrAckDuplicate)

		// 终态（已全部成交）之后不许再补确认。
		late := AckEntry{
			AckID: "ORD-1-A3", OrderID: order.OrderID, Seq: 2, Status: AckCancelled,
			Producer: "counter:mock", Reason: "柜台撤单",
			ConfirmedAt: order.SubmittedAt.Add(3 * time.Second),
		}
		require.ErrorIs(t, book.AppendAck(late), ErrAckOutOfOrder)
	})

	t.Run("乱序确认拒绝", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))

		skipped := AckEntry{
			AckID: "ORD-1-A2", OrderID: order.OrderID, Seq: 2, Status: AckPartialFilled,
			Producer: "counter:mock", FilledQuantity: 400,
			ConfirmedAt: order.SubmittedAt.Add(2 * time.Second),
		}
		err := book.AppendAck(skipped)
		require.ErrorIs(t, err, ErrAckOutOfOrder, "第一环没来就先送第二环")
		assert.Contains(t, err.Error(), "缺第 1 环")

		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-1-A1", OrderID: order.OrderID, Seq: 1, Status: AckAccepted,
			Producer: "counter:mock", ConfirmedAt: order.SubmittedAt.Add(time.Second),
		}))
		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-1-A2", OrderID: order.OrderID, Seq: 2, Status: AckPartialFilled,
			Producer: "counter:mock", FilledQuantity: 800,
			ConfirmedAt: order.SubmittedAt.Add(2 * time.Second),
		}))

		// 确认进度倒退（800 → 500）：后到的确认不能抹掉先到的成交。
		regress := AckEntry{
			AckID: "ORD-1-A3", OrderID: order.OrderID, Seq: 3, Status: AckPartialFilled,
			Producer: "counter:mock", FilledQuantity: 500,
			ConfirmedAt: order.SubmittedAt.Add(3 * time.Second),
		}
		require.ErrorIs(t, book.AppendAck(regress), ErrAckOutOfOrder)
	})

	t.Run("张冠李戴（确认挂到别的订单上）拒绝", func(t *testing.T) {
		book := NewBook()
		a := orderFixture(t)
		b := a
		b.OrderID = "ORD-2"
		b.DecisionID = "dec-2"
		b.Quantity = 100
		require.NoError(t, book.AppendOrder(a))
		require.NoError(t, book.AppendOrder(b))

		// 账本里根本没有这笔订单。
		ghost := filledAck(t, a)
		ghost.OrderID = "ORD-404"
		require.ErrorIs(t, book.AppendAck(ghost), ErrAckMisattributed)

		// 确认的成交量超过目标订单的委托量：这是「挂错了单」而不是「成交多了一点」。
		swapped := filledAck(t, a)
		swapped.OrderID = b.OrderID
		swapped.AckID = "ORD-2-A1"
		require.ErrorIs(t, book.AppendAck(swapped), ErrAckMisattributed)

		// 声称接在**别的订单**的确认之后：确认链不能拼接。
		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-1-A1", OrderID: a.OrderID, Seq: 1, Status: AckAccepted,
			Producer: "counter:mock", ConfirmedAt: a.SubmittedAt.Add(time.Second),
		}))
		otherTail, err := book.Acks(a.OrderID)[0].Hash()
		require.NoError(t, err)
		forged := AckEntry{
			AckID: "ORD-2-A1", OrderID: b.OrderID, Seq: 1, Status: AckAccepted,
			Producer: "counter:mock", PrevAckHash: otherTail,
			ConfirmedAt: b.SubmittedAt.Add(time.Second),
		}
		require.ErrorIs(t, book.AppendAck(forged), ErrAckMisattributed)

		// 已属于 A 的确认号不能再挂到 B 上。
		reused := AckEntry{
			AckID: "ORD-1-A1", OrderID: b.OrderID, Seq: 1, Status: AckAccepted,
			Producer: "counter:mock", ConfirmedAt: b.SubmittedAt.Add(time.Second),
		}
		require.ErrorIs(t, book.AppendAck(reused), ErrAckMisattributed)
	})

	t.Run("缺一环要报出来，不能跳过", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))
		for _, ack := range []AckEntry{
			{AckID: "ORD-1-A1", Seq: 1, Status: AckAccepted},
			{AckID: "ORD-1-A2", Seq: 2, Status: AckPartialFilled, FilledQuantity: 400},
			{AckID: "ORD-1-A3", Seq: 3, Status: AckFilled, FilledQuantity: 1000},
		} {
			ack.OrderID = order.OrderID
			ack.Producer = "counter:mock"
			ack.ConfirmedAt = order.SubmittedAt.Add(time.Duration(ack.Seq) * time.Second)
			require.NoError(t, book.AppendAck(ack))
		}
		full := book.Acks(order.OrderID)
		require.NoError(t, VerifyAckChain(full))

		// 中间少了一环（比如落库丢了）：必须报出来，不能从缺口前接着算。
		gapped := []AckEntry{full[0], full[2]}
		err := VerifyAckChain(gapped)
		require.ErrorIs(t, err, ErrAckChainBroken)
		assert.Contains(t, err.Error(), "缺第 2 环")

		// prev 被改成首环：链断在第二环。
		tampered := []AckEntry{full[0], full[1], full[2]}
		tampered[1].PrevAckHash = auditGenesis
		require.ErrorIs(t, VerifyAckChain(tampered), ErrAckChainBroken)

		// 同一个确认号出现在两笔订单上：归属不成立。
		other := orderFixture(t)
		other.OrderID = "ORD-2"
		borrowed := full[0]
		borrowed.OrderID = other.OrderID
		require.ErrorIs(t, VerifyAckChain([]AckEntry{full[0], borrowed}), ErrAckChainBroken)

		// 形状非法的记录直接判链坏（不是默默跳过）。
		mute := full[0]
		mute.Producer = ""
		require.ErrorIs(t, VerifyAckChain([]AckEntry{mute}), ErrAckChainBroken)

		// 同一订单上确认号重复出现。
		require.ErrorIs(t, VerifyAckChain([]AckEntry{full[0], full[1], full[0]}), ErrAckDuplicate)
	})

	t.Run("确认与订单事实不符：状态与成交量必须自洽", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))

		cases := []struct {
			name string
			ack  AckEntry
		}{
			{"受理却带成交量", AckEntry{Status: AckAccepted, FilledQuantity: 100}},
			{"拒绝却带成交量", AckEntry{Status: AckRejected, FilledQuantity: 100, Reason: "风控拒绝"}},
			{"部分成交却为 0", AckEntry{Status: AckPartialFilled}},
			{"部分成交却等于委托量", AckEntry{Status: AckPartialFilled, FilledQuantity: order.Quantity}},
			{"全部成交却与委托量不符", AckEntry{Status: AckFilled, FilledQuantity: 600}},
			{"撤销却已全部成交", AckEntry{Status: AckCancelled, FilledQuantity: order.Quantity, Reason: "撤单"}},
		}
		for i, tc := range cases {
			ack := tc.ack
			ack.AckID = fmt.Sprintf("ORD-1-A%d", i+1)
			ack.OrderID = order.OrderID
			ack.Seq = 1
			ack.Producer = "counter:mock"
			ack.ConfirmedAt = order.SubmittedAt.Add(time.Second)
			require.ErrorIs(t, book.AppendAck(ack), ErrEntryInvalid, tc.name)
		}
		assert.Empty(t, book.Acks(order.OrderID), "被拒的确认不得留在链上")
	})

	t.Run("持仓：重复批次与超确认量的批次都拒绝", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))
		require.NoError(t, book.AppendAck(filledAck(t, order)))

		lot := lotFixture(order)
		require.NoError(t, book.AppendLot(lot))
		require.ErrorIs(t, book.AppendLot(lot), ErrLedgerDuplicate)

		// 已确认 1000 股 → 再挂 100 股批次就是凭空多出持仓。
		extra := lot
		extra.LotID = "LOT-2"
		extra.Quantity = 100
		require.ErrorIs(t, book.AppendLot(extra), ErrUnacknowledged)
		assert.Len(t, book.Lots(), 1)
	})

	t.Run("通道 200 不是确认：形状就拒绝", func(t *testing.T) {
		book := NewBook()
		order := orderFixture(t)
		require.NoError(t, book.AppendOrder(order))

		// 「回了个 200」：没有确认号、没有序号、没有产生方、没有结论。
		bare := AckEntry{OrderID: order.OrderID}
		require.ErrorIs(t, book.AppendAck(bare), ErrEntryInvalid)

		// 把 HTTP 状态当结论：不在词表内。
		weird := filledAck(t, order)
		weird.Status = "http_200"
		require.ErrorIs(t, book.AppendAck(weird), ErrEntryInvalid)

		// 不知道是谁说的：不算确认。
		nobody := filledAck(t, order)
		nobody.Producer = "  "
		require.ErrorIs(t, book.AppendAck(nobody), ErrEntryInvalid)

		// 其余缺项同理：缺订单号 / 缺序号 / 缺时间 / 成交量为负。
		noOrder := filledAck(t, order)
		noOrder.OrderID = " "
		require.ErrorIs(t, book.AppendAck(noOrder), ErrEntryInvalid)

		noSeq := filledAck(t, order)
		noSeq.Seq = 0
		require.ErrorIs(t, book.AppendAck(noSeq), ErrEntryInvalid)

		noTime := filledAck(t, order)
		noTime.ConfirmedAt = time.Time{}
		require.ErrorIs(t, book.AppendAck(noTime), ErrEntryInvalid)

		negative := filledAck(t, order)
		negative.FilledQuantity = -1
		require.ErrorIs(t, book.AppendAck(negative), ErrEntryInvalid)

		// 已知失败必须写原因，否则事后无法解释「为什么没成交」。
		silent := AckEntry{
			AckID: "ORD-1-A1", OrderID: order.OrderID, Seq: 1, Status: AckRejected,
			Producer: "counter:mock", ConfirmedAt: order.SubmittedAt.Add(time.Second),
		}
		require.ErrorIs(t, book.AppendAck(silent), ErrEntryInvalid)

		// 没成交的状态不得携带原因（原因只解释「为什么没成」）。
		chatty := filledAck(t, order)
		chatty.Reason = "顺便说一句"
		require.ErrorIs(t, book.AppendAck(chatty), ErrEntryInvalid)

		// 单独使用确认链时也是同一条门禁（不是靠账本兜）。
		require.ErrorIs(t, NewAckChain().Append(bare), ErrEntryInvalid)
	})

	t.Run("审计重放执行同一道门禁", func(t *testing.T) {
		order := orderFixture(t)

		// 哈希链完整，但成交流里没有确认 → 重放必须红（语义门禁，不是加密门禁）。
		var noAck bytes.Buffer
		w := NewAuditWriter(&noAck)
		require.NoError(t, w.AppendOrder(order))
		require.NoError(t, w.AppendFill(fillFixture(t, order)))
		_, err := VerifyAudit(bytes.NewReader(noAck.Bytes()))
		require.NoError(t, err, "哈希链本身是完整的")
		_, err = ReplayAudit(bytes.NewReader(noAck.Bytes()))
		require.ErrorIs(t, err, ErrUnacknowledged)

		// 确认在流里 → 重放通过，且确认链可读回。
		var withAck bytes.Buffer
		w = NewAuditWriter(&withAck)
		require.NoError(t, w.AppendOrder(order))
		require.NoError(t, w.AppendAck(filledAck(t, order)))
		require.NoError(t, w.AppendFill(fillFixture(t, order)))
		book, err := ReplayAudit(bytes.NewReader(withAck.Bytes()))
		require.NoError(t, err)
		require.Len(t, book.Fills(), 1)
		assert.Len(t, book.Acks(order.OrderID), 1)
		require.NoError(t, book.CheckConservation())
	})
}

// TestAckChain_NoAckIsNotAFill 是「没有 ACK 不得视为成交」的单点断言：
// 账本里订单在、成交数据也齐全，唯独少了确认 —— 成交依然不得入账。
func TestAckChain_NoAckIsNotAFill(t *testing.T) {
	book := NewBook()
	order := orderFixture(t)
	require.NoError(t, book.AppendOrder(order))

	err := book.AppendFill(fillFixture(t, order))
	require.ErrorIs(t, err, ErrUnacknowledged)
	assert.Empty(t, book.Fills())
	assert.NoError(t, book.CheckConservation(), "什么都没落账的账本自身仍然守恒")
}
