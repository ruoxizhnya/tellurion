package trading

// I-V17.P6（E-V17-1）判据：paper 成交写权威账本 + 决策引用 fail-closed。
//
// 设计 §1 V-17 的失败语义：「账本缺失→paper 结果不可晋级」。用例钉住三件事：
//   1. 接账本后，成交与账本逐笔一致（decision_id / arrival_price / 费用口径齐全）；
//   2. 决策解析不到 ⇒ Run 整段失败，且账本里不留半份记录；
//   3. 未接账本 ⇒ 行为不变但 `Promotable()` 明确回答不可晋级。
// 另钉一条确定性：订单号只用（交易日, 标的, 方向, 序号）派生，两段回放必须一致。

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-kit/clock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion/pkg/domain"
	"tellurion/pkg/execution"
	"tellurion/pkg/ledger"
)

// decisionForDate 把 (回放日, 信号) 解析成确定性决策身份。
func decisionForDate(date time.Time, sig domain.Signal) (string, bool) {
	return "dec-" + date.Format("20060102") + "-" + sig.Symbol, true
}

func newLedgerSession(t *testing.T, book *ledger.Book, resolve func(time.Time, domain.Signal) (string, bool)) *PaperSession {
	t.Helper()
	s, err := NewPaperSession(PaperSessionConfig{
		Provider:    testProvider(),
		Clock:       clock.NewVirtualClock(testDays[0]),
		Trader:      newPaperTrader(t),
		Logger:      zerolog.Nop(),
		Ledger:      book,
		DecisionFor: resolve,
	})
	require.NoError(t, err)
	return s
}

func TestPaperLedger(t *testing.T) {
	ctx := context.Background()

	t.Run("接账本：成交逐笔入账，decision/arrival/费用口径齐全", func(t *testing.T) {
		book := ledger.NewBook()
		s := newLedgerSession(t, book, decisionForDate)

		fills, err := s.Run(ctx, testSyms, testDays[0], testDays[2], newProbeBatch("000001.SZ"))
		require.NoError(t, err)
		require.NotEmpty(t, fills)

		require.NoError(t, book.CheckConservation())
		ledgerFills := book.Fills()
		require.Len(t, ledgerFills, len(fills))

		arrivalByDate := map[string]float64{
			"2026-01-05": 10, "2026-01-06": 11, "2026-01-07": 12,
		}
		for _, entry := range ledgerFills {
			assert.Equal(t, "000001.SZ", entry.Symbol)
			assert.Equal(t, paperVenue, entry.Venue)
			assert.Equal(t, execution.FeeCaliberID, entry.FeeCaliberID)
			assert.Equal(t, "dec-"+entry.FilledAt.Format("20060102")+"-"+entry.Symbol, entry.DecisionID)

			order, ok := book.Order(entry.OrderID)
			require.True(t, ok)
			assert.Equal(t, order.DecisionID, entry.DecisionID)
			require.True(t, order.ArrivalPrice.Known(), "当根 bar 存在时必须捕获 arrival")
			assert.InDelta(t, arrivalByDate[entry.FilledAt.Format("2006-01-02")], order.ArrivalPrice.Value, 1e-9)
		}

		ok, reason := s.Promotable()
		assert.True(t, ok, "接了账本且入账成功应可晋级，原因=%q", reason)
	})

	t.Run("决策解析不到：整段失败，且账本不留半份记录", func(t *testing.T) {
		book := ledger.NewBook()
		s := newLedgerSession(t, book, func(time.Time, domain.Signal) (string, bool) {
			return "", false
		})

		_, err := s.Run(ctx, testSyms, testDays[0], testDays[2], newProbeBatch("000001.SZ"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "decision_id")
		assert.Empty(t, book.Orders(), "fail-closed：解析失败不得留下半份订单")
		assert.Empty(t, book.Fills())
	})

	t.Run("未接账本：行为不变，但明确不可晋级", func(t *testing.T) {
		s := newSession(t, testProvider(), newPaperTrader(t))
		fills, err := s.Run(ctx, testSyms, testDays[0], testDays[2], newProbeBatch("000001.SZ"))
		require.NoError(t, err)
		require.NotEmpty(t, fills, "未接账本不得改变既有成交产出")

		ok, reason := s.Promotable()
		assert.False(t, ok)
		assert.Contains(t, reason, "未接入权威账本")
	})

	t.Run("构造：接账本但缺 DecisionFor 直接拒绝", func(t *testing.T) {
		_, err := NewPaperSession(PaperSessionConfig{
			Provider: testProvider(),
			Clock:    clock.NewVirtualClock(testDays[0]),
			Trader:   newPaperTrader(t),
			Ledger:   ledger.NewBook(),
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "DecisionFor")
	})

	t.Run("确定性：两段回放的订单号与成交号一致", func(t *testing.T) {
		runOnce := func() []string {
			book := ledger.NewBook()
			s := newLedgerSession(t, book, decisionForDate)
			_, err := s.Run(ctx, testSyms, testDays[0], testDays[2], newProbeBatch("000001.SZ"))
			require.NoError(t, err)
			ids := make([]string, 0, len(book.Fills()))
			for _, entry := range book.Fills() {
				ids = append(ids, entry.OrderID+"|"+entry.FillID)
			}
			return ids
		}
		assert.Equal(t, runOnce(), runOnce(), "订单号不得含墙钟/随机量")
	})
}
