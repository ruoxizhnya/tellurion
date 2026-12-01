package ledger

// I-V17.P5（E-V17-2）判据：账本查询的四种切片 + 超时降级 + 保留策略。
//
// 设计 §1 V-17 的失败语义：「超时降级只读日聚合」。
// 用例还钉住一条容易被写坏的细节：arrival_price 未覆盖的成交**不参与滑点均值**，
// 只计入 Undetermined —— 否则均值会朝着「成本更低」偏。

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func queryFixture(t *testing.T) *Book {
	t.Helper()
	book := NewBook()
	day1 := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)

	add := func(order OrderLedgerEntry, fill FillLedgerEntry) {
		require.NoError(t, book.AppendOrder(order))
		require.NoError(t, book.AppendAck(filledAck(t, order)))
		require.NoError(t, book.AppendFill(fill))
	}

	small := OrderLedgerEntry{
		OrderID: "A", DecisionID: "dec-a", Symbol: "600000.SH", Side: SideBuy,
		OrderType: "market", Quantity: 1000, Algorithm: "twap",
		ArrivalPrice: mustPrice(t, 10.00), SubmittedAt: day1,
	}
	add(small, FillLedgerEntry{
		FillID: "A-F1", OrderID: "A", DecisionID: "dec-a", Symbol: "600000.SH", Side: SideBuy,
		Quantity: 1000, Price: 10.05, Fee: 31.15, FeeCaliberID: "ashare-commission-v1",
		FilledAt: day1.Add(time.Minute),
	})

	large := OrderLedgerEntry{
		OrderID: "B", DecisionID: "dec-b", Symbol: "000001.SZ", Side: SideBuy,
		OrderType: "market", Quantity: 30000, Algorithm: "vwap",
		ArrivalPrice: mustPrice(t, 20.00), SubmittedAt: day1.Add(24 * time.Hour),
	}
	add(large, FillLedgerEntry{
		FillID: "B-F1", OrderID: "B", DecisionID: "dec-b", Symbol: "000001.SZ", Side: SideBuy,
		Quantity: 30000, Price: 20.10, Fee: 200, FeeCaliberID: "ashare-commission-v1",
		FilledAt: day1.Add(24*time.Hour + time.Minute),
	})

	// 第三笔：决策时点没有 bar，arrival 未覆盖 —— 滑点必须不可判定。
	noArrival := OrderLedgerEntry{
		OrderID: "C", DecisionID: "dec-c", Symbol: "600000.SH", Side: SideSell,
		OrderType: "market", Quantity: 2000,
		ArrivalPrice: UncoveredPrice("决策时点无 bar"), SubmittedAt: day1,
	}
	add(noArrival, FillLedgerEntry{
		FillID: "C-F1", OrderID: "C", DecisionID: "dec-c", Symbol: "600000.SH", Side: SideSell,
		Quantity: 2000, Price: 10.00, Fee: 20, FeeCaliberID: "ashare-commission-v1",
		FilledAt: day1.Add(2 * time.Minute),
	})
	return book
}

func TestQuery(t *testing.T) {
	ctx := context.Background()

	t.Run("全量切片：成交笔数/数量/成交额/费用/平均滑点", func(t *testing.T) {
		report, err := queryFixture(t).Query(ctx, QueryOptions{})
		require.NoError(t, err)
		assert.False(t, report.Degraded)

		total := report.Total
		assert.Equal(t, 3, total.Fills)
		assert.InDelta(t, 33000, total.Quantity, 1e-9)
		assert.InDelta(t, 10050+603000+20000, total.Notional, 1e-6)
		assert.InDelta(t, 31.15+200+20, total.Fee, 1e-6)

		// 两笔可算（各 +50bps），第三笔 arrival 未覆盖 → 只入 Undetermined。
		assert.True(t, total.Slippage.Known)
		assert.Equal(t, 2, total.Slippage.Count)
		assert.InDelta(t, 50, total.Slippage.AvgBps, 1e-6)
		assert.Equal(t, 1, total.Slippage.Undetermined)

		require.Len(t, report.Symbols, 2)
		assert.Equal(t, "000001.SZ", report.Symbols[0].Key)
		assert.Equal(t, "600000.SH", report.Symbols[1].Key)
		assert.Equal(t, 2, report.Symbols[1].Fills)
		assert.Equal(t, 1, report.Symbols[1].Slippage.Undetermined)

		require.Len(t, report.Algorithms, 3, "空算法名也是一组（无算法单）")
		assert.Equal(t, "", report.Algorithms[0].Key)

		require.Len(t, report.Buckets, 3)
		assert.Equal(t, "small", report.Buckets[0].Key)
		assert.Equal(t, 2, report.Buckets[0].Fills)
		assert.Equal(t, "mid", report.Buckets[1].Key)
		assert.Equal(t, 0, report.Buckets[1].Fills)
		assert.Equal(t, "large", report.Buckets[2].Key)
		assert.Equal(t, 1, report.Buckets[2].Fills)

		t.Logf("全量：fills=%d qty=%.0f notional=%.2f fee=%.2f slip_avg=%.2fbps slip_count=%d undetermined=%d",
			total.Fills, total.Quantity, total.Notional, total.Fee,
			total.Slippage.AvgBps, total.Slippage.Count, total.Slippage.Undetermined)
	})

	t.Run("过滤：标的与时间段", func(t *testing.T) {
		book := queryFixture(t)
		day2 := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

		bySymbol, err := book.Query(ctx, QueryOptions{Symbols: []string{"600000.SH"}})
		require.NoError(t, err)
		assert.Equal(t, 2, bySymbol.Total.Fills)

		byTime, err := book.Query(ctx, QueryOptions{From: day2})
		require.NoError(t, err)
		assert.Equal(t, 1, byTime.Total.Fills)
		assert.Equal(t, "000001.SZ", byTime.Symbols[0].Key)

		byAlgo, err := book.Query(ctx, QueryOptions{Algorithms: []string{"twap"}})
		require.NoError(t, err)
		assert.Equal(t, 1, byAlgo.Total.Fills)

		empty, err := book.Query(ctx, QueryOptions{Symbols: []string{"999999.SH"}})
		require.NoError(t, err)
		assert.Equal(t, 0, empty.Total.Fills)
		assert.False(t, empty.Total.Slippage.Known)
	})

	t.Run("超预算：降级只读日聚合，且不宣称滑点", func(t *testing.T) {
		// 用已过期的 ctx 截止时间做确定性触发（墙钟预算在纳秒尺度上不可靠）。
		expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
		defer cancel()

		report, err := queryFixture(t).Query(expired, QueryOptions{TimeBudget: time.Nanosecond})
		require.NoError(t, err)
		assert.True(t, report.Degraded)
		require.Len(t, report.Days, 2)
		assert.Equal(t, 3, report.Total.Fills)
		assert.False(t, report.Total.Slippage.Known, "降级结果不得给出逐笔滑点均值")
		assert.Equal(t, 3, report.Total.Slippage.Undetermined)
	})

	t.Run("ctx 取消：显式报错而不是返回半份结果", func(t *testing.T) {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		_, err := queryFixture(t).Query(cancelled, QueryOptions{})
		require.Error(t, err)
	})

	t.Run("保留策略：只分类不删除，零天/零时刻拒绝", func(t *testing.T) {
		book := queryFixture(t)
		fills := book.Fills()
		now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

		split, err := RetentionPolicy{KeepDays: 1}.Split(now, fills)
		require.NoError(t, err)
		assert.Len(t, split.Archive, 2, "12-01 的两笔成交超出 1 天保留窗")
		assert.Len(t, split.Hot, 1, "12-02 的成交仍在窗内")
		assert.Len(t, book.Fills(), 3, "分类不得删除账本记录")

		_, err = RetentionPolicy{KeepDays: 0}.Split(now, fills)
		require.Error(t, err)

		_, err = RetentionPolicy{KeepDays: 7}.Split(time.Time{}, fills)
		require.Error(t, err)
	})
}
