package main

// P1a④ 的 HTTP 行为腿（CORE-V2-P1A-CHECKORDER-ZERO-BROKER，ODR-075 D1）：
// 手工下单被同步裁决拒绝时，broker（`LiveTrader.SubmitOrder`）**调用次数为 0**，
// 且返回专用错误码 `risk_rejected`（422），而不是模糊的 400 rejected。
//
// 为什么这条必须存在：`createOrder` 曾是「解析请求 → 直接 trader.SubmitOrder」，
// 订单一路无闸门。行为腿盯的是「现在真的拦住了」，与 pkg/trading 的 AST 结构
// 护栏（`exec_submit_risk_check_test.go`）互补：一个管形状，一个管事实。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/risk"
	"tellurion/pkg/trading"
)

// countingTrader 统计 SubmitOrder 次数；拒绝路径的判据就是「0 次」。
type countingTrader struct {
	mu      sync.Mutex
	submits int
}

func (c *countingTrader) SubmitOrder(_ context.Context, symbol string, dir cdom.Direction,
	orderType domain.OrderType, qty, price float64) (*trading.OrderResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.submits++
	return &trading.OrderResult{OrderID: "should-not-exist", Symbol: symbol,
		Direction: dir, OrderType: orderType, Quantity: qty, Price: price, Status: "filled"}, nil
}

func (c *countingTrader) CancelOrder(context.Context, string) error { return nil }
func (c *countingTrader) GetOrder(context.Context, string) (*trading.OrderResult, error) {
	return nil, nil
}
func (c *countingTrader) GetPositions(context.Context) ([]trading.PositionInfo, error) {
	return nil, nil
}
func (c *countingTrader) GetAccount(context.Context) (*trading.AccountInfo, error) {
	return &trading.AccountInfo{TotalAssets: 1_000_000, Cash: 1_000_000}, nil
}
func (c *countingTrader) Name() string                      { return "counting_trader" }
func (c *countingTrader) HealthCheck(context.Context) error { return nil }
func (c *countingTrader) EmergencyFlatten(context.Context, string) (*trading.EmergencyFlattenResult, error) {
	return &trading.EmergencyFlattenResult{}, nil
}

func (c *countingTrader) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.submits
}

func postOrderBody(t *testing.T, h *ExecutionHandler, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/execution/orders", h.createOrder)
	req := httptest.NewRequest(http.MethodPost, "/api/execution/orders", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// TestExecution_RejectedOrderZeroBrokerCalls：150 股（非整手）被数量规则拒绝
// ⇒ broker 0 次调用 + 422 + code=risk_rejected + rule=quantity。
func TestExecution_RejectedOrderZeroBrokerCalls(t *testing.T) {
	t.Parallel()

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "",
		WithExecutionRiskGate(newTestRiskGate(t)))

	w := postOrderBody(t, h, `{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":150,"price":10}`)

	require.Equal(t, http.StatusUnprocessableEntity, w.Code, "风控拒绝必须是 422，不是模糊 400：%s", w.Body.String())
	var resp struct {
		Status string `json:"status"`
		Code   string `json:"code"`
		Rule   string `json:"rule"`
		Error  string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "rejected", resp.Status)
	assert.Equal(t, risk.ErrCodeRiskRejected, resp.Code, "必须给出专用错误码")
	assert.Equal(t, "quantity", resp.Rule)
	assert.NotEmpty(t, resp.Error)

	assert.Equal(t, 0, trader.calls(), "被拒订单不得触碰 broker（调用次数必须为 0）")
}

// TestExecution_WeightRejectedOrderZeroBrokerCalls：10 万股 × 10 元 = 100 万名义
// 金额 = 100% 权益 ⇒ 超单票 10% 上限，broker 0 次。
func TestExecution_WeightRejectedOrderZeroBrokerCalls(t *testing.T) {
	t.Parallel()

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "",
		WithExecutionRiskGate(newTestRiskGate(t)))

	w := postOrderBody(t, h, `{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":100000,"price":10}`)

	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), risk.ErrCodeRiskRejected)
	assert.Contains(t, w.Body.String(), "position_weight")
	assert.Equal(t, 0, trader.calls(), "权重超限的订单不得触碰 broker")
}

// TestExecution_AllowedOrderReachesBroker：合规订单仍然正常报送，
// 证明闸门不是「一律拒绝」的假绿。
func TestExecution_AllowedOrderReachesBroker(t *testing.T) {
	t.Parallel()

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "",
		WithExecutionRiskGate(newTestRiskGate(t)))

	w := postOrderBody(t, h, `{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`)

	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	assert.Equal(t, 1, trader.calls(), "合规订单必须报送一次")
}

// TestExecution_NilRiskGateFailsClosed：未装配闸门 ⇒ 503 且 broker 0 次，
// 而不是「没有闸门所以直接发」。
func TestExecution_NilRiskGateFailsClosed(t *testing.T) {
	t.Parallel()

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "")

	w := postOrderBody(t, h, `{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`)

	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "risk gate not configured")
	assert.Equal(t, 0, trader.calls(), "闸门未装配时不得报送")
}
