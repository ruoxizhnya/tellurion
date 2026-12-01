package brokerhttp

// CORE-V2-V17-ARRIVAL-LEDGER-WRITE 的消费端判据：成交回执读取面。
//
// 钉两件事：
//  1. `since` 原样透传（含边界语义由通道负责，本端不在本地过滤）；
//  2. 费用按通道口径回带（佣金 + 印花税 + 过户费），三项都为 0 也是通道说
//     「没有费用」，不是本端把缺失填成 0。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	broker "github.com/ruoxizhnya/tellurion-contracts/broker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTraderFillReceipts(t *testing.T) {
	t.Parallel()

	filledAt := time.Date(2026, 12, 1, 9, 31, 0, 0, time.UTC)
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	var gotSince string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/broker/accounts/ACC-1/fills", r.URL.Path)
		gotSince = r.URL.Query().Get("since")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]broker.Fill{
			{
				FillID:        "MOCK-F-000001",
				ClientOrderID: "core-ord-1",
				Symbol:        "600519",
				Side:          broker.SideBuy,
				Quantity:      100,
				Price:         10.5,
				Commission:    5,
				StampTax:      0,
				TransferFee:   0.05,
				FilledAt:      filledAt,
			},
		})
	}))
	t.Cleanup(srv.Close)

	trader, err := NewTrader(BrokerHTTPOptions{
		BaseURL:      srv.URL,
		ServiceToken: "token",
		AccountID:    "ACC-1",
	})
	require.NoError(t, err)

	receipts, err := trader.FillReceipts(context.Background(), since)
	require.NoError(t, err)
	assert.Equal(t, since.Format(time.RFC3339Nano), gotSince, "since 必须原样透传（含边界语义归通道）")

	require.Len(t, receipts, 1)
	receipt := receipts[0]
	assert.Equal(t, "MOCK-F-000001", receipt.FillID)
	assert.Equal(t, "core-ord-1", receipt.OrderID)
	assert.Equal(t, 100.0, receipt.Quantity)
	assert.Equal(t, 10.5, receipt.Price)
	require.NotNil(t, receipt.Fee, "通道回带了费用，不得置 nil")
	assert.InDelta(t, 5.05, *receipt.Fee, 1e-9, "费用 = 佣金 + 印花税 + 过户费")
	assert.Equal(t, filledAt, receipt.FilledAt)

	// 零值 since = 全量：不写查询参数。
	_, err = trader.FillReceipts(context.Background(), time.Time{})
	require.NoError(t, err)
	assert.Empty(t, gotSince, "零值 since 表示全量，不应带查询参数")
}
