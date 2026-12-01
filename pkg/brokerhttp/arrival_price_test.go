package brokerhttp

// 读侧解码判据（BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH 的 core 读侧）：
// 通道回带的 `arrival_price`（contracts v0.12.0 的可选字段）不再在解码处被丢掉，
// 且三态在 `ledger.DecodeArrivalPrice` 一处收口：
//
//	缺键 / null   → uncovered（带原因，值 0，不参与滑点计算）
//	有限正数      → captured（按原值回带，不得被成交价顶替）
//	显式 0 / 负数 → ErrArrivalPriceInvalid（读侧不返回「到达价为 0」的结果）

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/backtest/execution"
	"tellurion/pkg/domain"
	"tellurion/pkg/ledger"
)

func arrivalPricePtr(v float64) *float64 { return &v }

// placePendingOrder 下一笔限价单（停在受理态）。
func placePendingOrder(t *testing.T, port *BrokerHTTPPort) {
	t.Helper()
	_, err := port.SubmitOrder(context.Background(), execution.OrderRequest{
		Symbol:    "600000.SH",
		Direction: cdom.DirectionLong,
		OrderType: domain.OrderTypeLimit,
		Quantity:  100,
		Price:     9.9,
	})
	require.NoError(t, err)
}

func TestBrokerHTTPPortDecodesBackedArrivalPrice(t *testing.T) {
	srv, fake := newFakeBroker(t, "service-token", nil)
	port := newBrokerPortForTest(t, srv, fixedClientOrderID("core-arrival-1"))
	placePendingOrder(t, port)

	// 通道回带 10.25，而委托价是 9.9：到达价不得被委托价/成交价顶替。
	fake.setArrival("core-arrival-1", arrivalPricePtr(10.25))

	got, err := port.GetOrder(context.Background(), "core-arrival-1")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.True(t, got.ArrivalPrice.Known(), "有值必须解成 captured")
	assert.Equal(t, ledger.PriceCaptured, got.ArrivalPrice.State)
	assert.Equal(t, 10.25, got.ArrivalPrice.Value)
	assert.Empty(t, got.ArrivalPrice.Reason, "captured 不得携带未覆盖原因")
	assert.Equal(t, 9.9, got.Price, "原始委托价仍来自本地缓存")
}

func TestBrokerHTTPPortKeepsAbsentArrivalUncovered(t *testing.T) {
	srv, fake := newFakeBroker(t, "service-token", nil)
	port := newBrokerPortForTest(t, srv, fixedClientOrderID("core-arrival-2"))
	placePendingOrder(t, port)
	require.Nil(t, fake.arrivalOf("core-arrival-2"), "通道没回带时 wire 上不该有该键")

	got, err := port.GetOrder(context.Background(), "core-arrival-2")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.False(t, got.ArrivalPrice.Known(), "通道没回带时不得伪装成有值")
	assert.Equal(t, ledger.PriceUncovered, got.ArrivalPrice.State)
	assert.Zero(t, got.ArrivalPrice.Value, "未覆盖的值必须是 0 且不参与计算")
	assert.Equal(t, arrivalUncoveredReason, got.ArrivalPrice.Reason)
	require.NoError(t, got.ArrivalPrice.Validate())
}

// 只用 JSON 能表达的两个非法值：NaN/±Inf 写不进 wire（encoding/json 直接报错），
// 它们的拒绝由 `ledger.DecodeArrivalPrice` 的用例钉住。
func TestBrokerHTTPPortRejectsIllegalBackedArrivalPrice(t *testing.T) {
	cases := []struct {
		name string
		raw  *float64
	}{
		{"显式 0", arrivalPricePtr(0)},
		{"负数", arrivalPricePtr(-1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, fake := newFakeBroker(t, "service-token", nil)
			port := newBrokerPortForTest(t, srv, fixedClientOrderID("core-arrival-bad"))
			placePendingOrder(t, port)
			fake.setArrival("core-arrival-bad", tc.raw)

			got, err := port.GetOrder(context.Background(), "core-arrival-bad")
			require.Error(t, err, "非法到达价不得被读成值或未覆盖")
			assert.Nil(t, got, "不得返回到达价为 0 的结果")
			assert.True(t, errors.Is(err, ledger.ErrArrivalPriceInvalid), "应是 ErrArrivalPriceInvalid：%v", err)
			assert.False(t, errors.Is(err, ledger.ErrArrivalUncovered), "非法值不得洗白成未覆盖")
		})
	}
}

// 成交补查路径：订单已在通道里，非法到达价不得让下单报失败（否则调用方会换
// client_order_id 重发成真重复单），但必须写进 Message 且到达价留成
// uncovered（原因写明是回带非法），而不是 0。
func TestBrokerHTTPPortFilledSubmitKeepsIllegalArrivalVisible(t *testing.T) {
	srv, fake := newFakeBroker(t, "service-token", map[string]float64{"600000": 9.85})
	fake.arrivalOnPlace = arrivalPricePtr(0)
	port := newBrokerPortForTest(t, srv, fixedClientOrderID("core-arrival-3"))

	res, err := port.SubmitOrder(context.Background(), execution.OrderRequest{
		Symbol:    "600000.SH",
		Direction: cdom.DirectionLong,
		OrderType: domain.OrderTypeMarket,
		Quantity:  100,
	})
	require.NoError(t, err, "已受理/已成交的订单不得因为回带脏值报失败")
	require.NotNil(t, res)
	assert.Equal(t, "filled", res.Status)

	assert.False(t, res.ArrivalPrice.Known(), "回带非法值不得当成到达价")
	assert.Equal(t, ledger.PriceUncovered, res.ArrivalPrice.State)
	assert.Zero(t, res.ArrivalPrice.Value)
	assert.Contains(t, res.ArrivalPrice.Reason, "非法", "原因必须写明是回带非法值，便于 TCA 追")
	assert.Contains(t, res.Message, "arrival_price invalid")
	assert.Equal(t, 9.85, res.FillPrice, "成交价不受到达价解码失败影响")
}
