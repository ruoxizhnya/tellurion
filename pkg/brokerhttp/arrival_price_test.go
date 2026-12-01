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
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest/execution"
	"tellurion/pkg/domain"
	"tellurion/pkg/ledger"
	"tellurion/pkg/trading"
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

// ─── 写侧：决策时点捕获 → wire（I-V17.P7 / E-V17-4） ──────────────────

// stubArrivalSource 是可控的决策时点行情源。
type stubArrivalSource struct {
	name  string
	quote trading.ArrivalQuote
	err   error
}

func (s *stubArrivalSource) Name() string {
	if s.name == "" {
		return "realtime_l1"
	}
	return s.name
}

func (s *stubArrivalSource) ObserveArrival(context.Context, string, cdom.Direction) (trading.ArrivalQuote, error) {
	return s.quote, s.err
}

// 捕获成功：wire 必须带上 arrival_price，结果里带来源与时戳。
func TestBrokerHTTPPortSendsCapturedArrivalPrice(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 31, 0, 0, time.UTC)
	srv, fake := newFakeBroker(t, "service-token", nil)
	port := newBrokerPortForTest(t, srv,
		fixedClientOrderID("core-arrival-send"),
		func(o *BrokerHTTPOptions) {
			o.ArrivalSource = &stubArrivalSource{
				quote: trading.ArrivalQuote{Price: 10.25, Source: "realtime_l1", ObservedAt: at},
			}
		})

	res, err := port.SubmitOrder(context.Background(), execution.OrderRequest{
		Symbol:    "600000.SH",
		Direction: cdom.DirectionLong,
		OrderType: domain.OrderTypeLimit,
		Quantity:  100,
		Price:     9.9,
	})
	require.NoError(t, err)
	require.NotNil(t, res)

	reqs := fake.recordedRequests()
	require.Len(t, reqs, 1)
	require.NotNil(t, reqs[0].ArrivalPrice, "捕获成功必须把 arrival_price 放上 wire")
	assert.Equal(t, 10.25, *reqs[0].ArrivalPrice, "到达价不得被委托价 9.9 顶替")

	assert.True(t, res.ArrivalPrice.Known())
	assert.Equal(t, 10.25, res.ArrivalPrice.Value)
	assert.Equal(t, "realtime_l1", res.ArrivalPrice.Source, "结果必须能回答是哪一路行情")
	assert.Equal(t, at, res.ArrivalPrice.ObservedAt, "结果必须能回答是哪个时刻")
}

// 捕获失败（未装配行情源）：wire 不得出现该键，结果 uncovered 且原因必填。
func TestBrokerHTTPPortOmitsArrivalWhenUncaptured(t *testing.T) {
	srv, fake := newFakeBroker(t, "service-token", nil)
	port := newBrokerPortForTest(t, srv, fixedClientOrderID("core-arrival-nosrc"))

	res, err := port.SubmitOrder(context.Background(), execution.OrderRequest{
		Symbol:    "600000.SH",
		Direction: cdom.DirectionLong,
		OrderType: domain.OrderTypeLimit,
		Quantity:  100,
		Price:     9.9,
	})
	require.NoError(t, err)
	require.NotNil(t, res)

	reqs := fake.recordedRequests()
	require.Len(t, reqs, 1)
	assert.Nil(t, reqs[0].ArrivalPrice, "未捕获必须用缺键表达，不得填 0")

	assert.False(t, res.ArrivalPrice.Known())
	assert.Equal(t, ledger.PriceUncovered, res.ArrivalPrice.State)
	assert.Zero(t, res.ArrivalPrice.Value)
	assert.Contains(t, res.ArrivalPrice.Reason, "未装配")
	require.NoError(t, res.ArrivalPrice.Validate())
}

// 非法观测（captured 值为 0）：发请求前就拒绝，不得留下一张无到达价的真订单。
func TestBrokerHTTPPortRejectsInvalidArrivalBeforeWire(t *testing.T) {
	srv, fake := newFakeBroker(t, "service-token", nil)
	port := newBrokerPortForTest(t, srv, fixedClientOrderID("core-arrival-invalid"))

	_, err := port.SubmitOrder(context.Background(), execution.OrderRequest{
		Symbol:    "600000.SH",
		Direction: cdom.DirectionLong,
		OrderType: domain.OrderTypeLimit,
		Quantity:  100,
		Price:     9.9,
		// captured 但值为 0：不是「到达价为零」，是脏数据。
		ArrivalPrice: ledger.PriceObservation{State: ledger.PriceCaptured, Value: 0},
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ledger.ErrArrivalPriceInvalid), "非法到达价必须是 ErrArrivalPriceInvalid：%v", err)
	assert.Zero(t, fake.postCount(), "非法到达价不得发到通道")
}

// 调用方已捕获：逐字沿用，不被通道侧捕获点覆盖。
func TestBrokerHTTPPortForwardsCallerCapturedArrival(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	caller, err := ledger.CapturePriceAt(10.5, "decision_feed", at)
	require.NoError(t, err)

	srv, fake := newFakeBroker(t, "service-token", nil)
	port := newBrokerPortForTest(t, srv,
		fixedClientOrderID("core-arrival-caller"),
		func(o *BrokerHTTPOptions) {
			o.ArrivalSource = &stubArrivalSource{
				quote: trading.ArrivalQuote{Price: 99.9, Source: "realtime_l1", ObservedAt: at.Add(time.Second)},
			}
		})

	_, err = port.SubmitOrder(context.Background(), execution.OrderRequest{
		Symbol:       "600000.SH",
		Direction:    cdom.DirectionLong,
		OrderType:    domain.OrderTypeLimit,
		Quantity:     100,
		Price:        9.9,
		ArrivalPrice: caller,
	})
	require.NoError(t, err)

	reqs := fake.recordedRequests()
	require.Len(t, reqs, 1)
	require.NotNil(t, reqs[0].ArrivalPrice)
	assert.Equal(t, 10.5, *reqs[0].ArrivalPrice, "调用方已捕获的到达价必须逐字沿用")
}
