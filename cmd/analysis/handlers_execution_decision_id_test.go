package main

// V3 M1 T5 的 HTTP 腿：手工单（`POST /api/execution/orders`）的 `decision_id` 必填。
//
// 为什么这条必须存在：`risk.CheckOrder` 对空 `decision_id` 一律拒绝（fail-closed
// 不变量），但那道拒绝的文案是「决策缺失」——调用方读到它只会以为风控在拦单，
// 而真正的问题是**请求漏了一个必填字段**。手工单入口必须在请求层就说清楚，
// 且**不许伪造**（uuid / 时间派生 / 用订单号顶替都不行）：伪造的 id 指向一条
// 不存在的决策，比空串更坏——它能骗过所有「非空」校验。
//
// 同时保留反证腿：给了 decision_id 的合规订单照常 201、broker 恰好一次 ——
// 否则「必填」就会退化成「一律拒绝」的假绿。

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
)

// TestManualOrderRequiresDecisionID：缺 `decision_id`（或只有空白）⇒ 400 +
// 专用错误码 `decision_id_required`，broker 零调用。
func TestManualOrderRequiresDecisionID(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
	}{
		{
			name: "缺字段",
			body: `{"symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`,
		},
		{
			name: "空串",
			body: `{"decision_id":"","symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`,
		},
		{
			name: "只有空白",
			body: `{"decision_id":"   ","symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`,
		},
		{
			// 空 id 但订单本身合法：必须仍是 400，不得因为「单子没问题」就放过。
			name: "空白 id + 合规订单",
			body: `{"decision_id":" \t ","symbol":"600000.SH","side":"long","type":"market","quantity":100,"price":0}`,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			trader := &countingTrader{}
			h := NewExecutionHandler(trader, zerolog.Nop(), "",
				WithExecutionRiskGate(newTestRiskGate(t)))

			w := postOrderBody(t, h, tc.body)

			require.Equal(t, http.StatusBadRequest, w.Code,
				"缺 decision_id 是请求不合法（400），不是风控拒绝（422）：%s", w.Body.String())
			var resp struct {
				Status string `json:"status"`
				Code   string `json:"code"`
				Field  string `json:"field"`
				Error  string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "400 响应必须是 JSON：%s", w.Body.String())
			assert.Equal(t, errCodeDecisionIDRequired, resp.Code, "必须给出能驱动调用方补字段的专用错误码")
			assert.Equal(t, "decision_id", resp.Field, "必须点名缺的是哪个字段")
			assert.NotEmpty(t, resp.Error, "必须给人读得懂的原因（伪造 id 比空串更坏）")
			assert.NotContains(t, resp.Code, risk.ErrCodeRiskRejected,
				"请求不合法与「订单被风控拒绝」是两种错误，不得混用错误码")
			assert.Equal(t, 0, trader.calls(), "缺决策身份的单不得触碰 broker")
		})
	}
}

// TestManualOrderWithDecisionIDReachesBroker：反证腿 —— 补上 decision_id 后
// 合规订单照常 201，且 broker 恰好被调一次（不是「一律拒绝」）。
func TestManualOrderWithDecisionIDReachesBroker(t *testing.T) {
	t.Parallel()

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "",
		WithExecutionRiskGate(newTestRiskGate(t)))

	w := postOrderBody(t, h,
		`{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`)

	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	assert.Equal(t, 1, trader.calls(), "合规订单必须报送一次")
}

// TestManualOrderRequestCarriesDecisionIDField：结构层钉住字段名（JSON `decision_id`）。
//
// 为什么不用「只要请求能过」代替：字段名写错（如 `decisionId`）时 gin 会**静默忽略**
// 未知字段，于是「必填」在真实调用方那里变成恒 400 —— 本用例把它变成编译期可见的断言。
func TestManualOrderRequestCarriesDecisionIDField(t *testing.T) {
	t.Parallel()

	typ := reflect.TypeOf(createOrderRequest{})
	f, ok := typ.FieldByName("DecisionID")
	require.True(t, ok, "createOrderRequest 缺 DecisionID 字段 —— 手工单无法携带决策身份")
	assert.Equal(t, "decision_id", f.Tag.Get("json"),
		"JSON 字段名必须是 decision_id（与 risk.OrderIntent / OrderRecord 一致）")
}
