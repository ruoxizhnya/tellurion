package ledger

// I-V17.P2（E-V17-1）判据：JSONL 审计链不可篡改 + 日聚合双写对账。
//
// 设计 §1 V-17 的失败语义：「双写不一致告警并阻断 TCA」。
// 这里用可失败用例钉住三件事：
//   1. 在线写 → 校验 → 重放，成交流与账本逐笔一致；
//   2. 改一个字节（payload / 删行 / 换行）链就断，且断点可定位；
//   3. 外部日聚合少一天 / 数字对不上时，`DiffAggregates` 必须报出差异。

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func auditFixture(t *testing.T) (OrderLedgerEntry, FillLedgerEntry) {
	t.Helper()
	order := orderFixture(t)
	return order, fillFixture(t, order)
}

func TestDualAudit(t *testing.T) {
	t.Run("写 → 校验 → 重放：账本与审计逐笔一致", func(t *testing.T) {
		order, fill := auditFixture(t)
		var buf bytes.Buffer
		w := NewAuditWriter(&buf)
		require.NoError(t, w.AppendOrder(order))
		require.NoError(t, w.AppendAck(filledAck(t, order)))
		require.NoError(t, w.AppendFill(fill))
		require.NoError(t, w.AppendCash(CashLedgerEntry{
			EntryID:      "C-1",
			Account:      "paper",
			Currency:     "CNY",
			Kind:         CashBuy,
			Amount:       -10081.15,
			BalanceAfter: 899918.85,
			RefID:        order.OrderID,
			At:           order.SubmittedAt.Add(time.Minute),
		}))

		records, err := VerifyAudit(bytes.NewReader(buf.Bytes()))
		require.NoError(t, err)
		require.Len(t, records, 4)
		assert.Equal(t, uint64(0), records[0].Seq)
		assert.Equal(t, auditGenesis, records[0].PrevHash)
		assert.Equal(t, records[0].Hash, records[1].PrevHash)

		book, err := ReplayAudit(bytes.NewReader(buf.Bytes()))
		require.NoError(t, err)
		require.NoError(t, book.CheckConservation())

		replayedFills := book.Fills()
		require.Len(t, replayedFills, 1)
		assert.Equal(t, fill.FillID, replayedFills[0].FillID)
		assert.Equal(t, fill.Fee, replayedFills[0].Fee)
	})

	t.Run("篡改 payload：链立即断", func(t *testing.T) {
		order, fill := auditFixture(t)
		var buf bytes.Buffer
		w := NewAuditWriter(&buf)
		require.NoError(t, w.AppendOrder(order))
		require.NoError(t, w.AppendFill(fill))

		tampered := strings.Replace(buf.String(), `"fee":31.15`, `"fee":0`, 1)
		require.NotEqual(t, buf.String(), tampered, "夹具里应有可被替换的费用字段")

		_, err := VerifyAudit(strings.NewReader(tampered))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrAuditBroken)
	})

	t.Run("删行 / 换行：prev_hash 与 seq 都能抓", func(t *testing.T) {
		order, fill := auditFixture(t)
		var buf bytes.Buffer
		w := NewAuditWriter(&buf)
		require.NoError(t, w.AppendOrder(order))
		require.NoError(t, w.AppendFill(fill))

		lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
		require.Len(t, lines, 2)

		dropped := lines[1] + "\n"
		_, err := VerifyAudit(strings.NewReader(dropped))
		require.Error(t, err, "删掉首行后剩余行的 seq 不再从 0 开始")

		swapped := lines[1] + "\n" + lines[0] + "\n"
		_, err = VerifyAudit(strings.NewReader(swapped))
		require.Error(t, err)
	})

	t.Run("链没断但语义破坏：重放仍红", func(t *testing.T) {
		order, _ := auditFixture(t)
		var buf bytes.Buffer
		w := NewAuditWriter(&buf)
		require.NoError(t, w.AppendOrder(order))

		ghost := FillLedgerEntry{
			FillID:       "F-ghost",
			OrderID:      "ORD-404",
			DecisionID:   "dec-1",
			Symbol:       "600000.SH",
			Side:         SideBuy,
			Quantity:     100,
			Price:        10.0,
			Fee:          5,
			FeeCaliberID: "ashare-commission-v1",
			FilledAt:     order.SubmittedAt.Add(time.Minute),
		}
		require.NoError(t, w.AppendFill(ghost))

		_, err := VerifyAudit(bytes.NewReader(buf.Bytes()))
		require.NoError(t, err, "链本身必须完整")

		_, err = ReplayAudit(bytes.NewReader(buf.Bytes()))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrFillWithoutOrder)
	})

	t.Run("日聚合：按 UTC 日 × 标的归并", func(t *testing.T) {
		order := orderFixture(t)
		buy := fillFixture(t, order)
		sell := buy
		sell.FillID = "F-2"
		sell.Side = SideSell
		sell.Quantity = 400
		sell.Price = 10.20
		sell.Fee = 12.4

		// 时区不同的同一 UTC 日必须归到一天。
		nextDayTz := buy
		nextDayTz.FillID = "F-3"
		nextDayTz.FilledAt = time.Date(2026, 12, 2, 9, 30, 0, 0, time.FixedZone("CST", 8*3600))

		rows := AggregateDaily([]FillLedgerEntry{buy, sell, nextDayTz})
		require.Len(t, rows, 2)
		require.Equal(t, "2026-12-01", rows[0].Date)
		assert.Equal(t, 2, rows[0].Fills)
		assert.InDelta(t, 1000, rows[0].BuyQty, 1e-9)
		assert.InDelta(t, 400, rows[0].SellQty, 1e-9)
		assert.InDelta(t, 31.15+12.4, rows[0].Fee, 1e-9)
		assert.Equal(t, "2026-12-02", rows[1].Date, "CST 09:30 归到 UTC 当日 01:30")

		// 跨日边界：CST 00:30 = UTC 前一日 16:30，必须归到前一日。
		crossDay := buy
		crossDay.FillID = "F-4"
		crossDay.FilledAt = time.Date(2026, 12, 2, 0, 30, 0, 0, time.FixedZone("CST", 8*3600))
		merged := AggregateDaily([]FillLedgerEntry{buy, sell, crossDay})
		require.Len(t, merged, 1)
		assert.Equal(t, "2026-12-01", merged[0].Date)
		assert.Equal(t, 3, merged[0].Fills)

		require.Empty(t, DiffAggregates(rows, rows), "同一份聚合自比必须无差异")
	})

	t.Run("双写不一致：外部日表少一天 / 数字不同都要报", func(t *testing.T) {
		order := orderFixture(t)
		fill := fillFixture(t, order)
		ledgerAgg := AggregateDaily([]FillLedgerEntry{fill})

		// 外部腿（data 仓由同一批成交聚合）：费用口径写错 + 漏了另一天。
		external := append([]DailyAggregate(nil), ledgerAgg...)
		external[0].Fee = 0
		external = append(external, DailyAggregate{
			Date: "2026-12-02", Symbol: "600000.SH", Fills: 1, BuyQty: 100,
		})

		diffs := DiffAggregates(ledgerAgg, external)
		require.NotEmpty(t, diffs, "双写不一致必须报出差异")
		fields := map[string]bool{}
		for _, diff := range diffs {
			fields[diff.Date+"|"+diff.Field] = true
		}
		assert.True(t, fields["2026-12-01|fee"], "费用差异必须被抓到")
		assert.True(t, fields["2026-12-02|fills"], "漏写的一天必须被抓到")
	})

	t.Run("审计行是单行 JSON（可逐行重放）", func(t *testing.T) {
		order, _ := auditFixture(t)
		var buf bytes.Buffer
		w := NewAuditWriter(&buf)
		require.NoError(t, w.AppendOrder(order))

		line := strings.TrimSpace(buf.String())
		require.False(t, strings.Contains(line, "\n"), "一行一条记录")
		var rec AuditRecord
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		assert.Equal(t, auditKindOrder, rec.Kind)
	})
}
