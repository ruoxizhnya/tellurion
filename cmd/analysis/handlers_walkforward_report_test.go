package main

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWriteWalkForwardReport_RejectsNonFinite 钉住「报告含非有限浮点时必须显式失败」。
//
// 背景：gin 的 Context.Render 在 json.Marshal 失败时只记 c.Errors 然后 Abort，收尾时
// WriteHeaderNow 补一个 200 —— 客户端收到的是 **200 + 空 body**。walk-forward 报告的
// OOSvsTrain 在 trainSharpe ≈ 0 时是 math.NaN()（pkg/backtest/walkforward REV-20），
// 真实窗口几乎必然命中，真鉴权隔离栈上实测 3 次调用全部 200 / Content-Length: 0。
// 破坏验证锚点：把 helper 里的 `if err != nil { return err }` 去掉 ⇒ 本用例变红
// （会拿到 2xx + 空 body，而不是 error）。
func TestWriteWalkForwardReport_RejectsNonFinite(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	// 只放一个会触发 marshal 错误的字段：NaN / ±Inf 都是 encoding/json 不支持的值。
	err := writeWalkForwardReport(c, map[string]any{
		"oos_vs_train": math.NaN(),
		"avg":          math.Inf(1),
	})
	require.Error(t, err, "非有限浮点必须让序列化失败，不得静默写空响应")
	assert.Equal(t, 0, w.Body.Len(), "失败时不得写任何 body")
	assert.False(t, c.Writer.Written(), "失败时不得已经把状态码刷出去")
}

// TestWriteWalkForwardReport_WritesBody 保证正常报告仍然是 200 + 可解析 JSON。
func TestWriteWalkForwardReport_WritesBody(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	require.NoError(t, writeWalkForwardReport(c, map[string]any{"windows": 3, "avg_test_sharpe": 1.25}))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))

	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), "body 必须是可解析 JSON")
	assert.EqualValues(t, 3, got["windows"])
	assert.Equal(t, 1.25, got["avg_test_sharpe"])
}
