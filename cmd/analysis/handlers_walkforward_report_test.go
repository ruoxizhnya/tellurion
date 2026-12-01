package main

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	contractsdomain "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWriteWalkForwardReport_MalformedReportFails 钉住「结构性畸形 ⇒ 返回错误且不写响应」。
//
// 背景：gin 的 Context.Render 在 json.Marshal 失败时只记 c.Errors 然后 Abort，
// 收尾 WriteHeaderNow 补一个 200 —— 客户端收到 **200 + 空 body**。所以 handler
// 必须自己 marshal 并在失败时不写任何响应（由调用方回 500）。
// 破坏验证锚点：去掉 helper 里的 `return err` ⇒ 本用例变红。
func TestWriteWalkForwardReport_MalformedReportFails(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	// 函数值无法被 encoding/json 序列化：用它代表「结构上畸形的报告」。
	err := writeWalkForwardReport(c, map[string]any{"broken": func() {}}, nil)
	require.Error(t, err, "畸形报告必须让序列化失败，不得静默写空响应")
	assert.Equal(t, 0, w.Body.Len(), "失败时不得写任何 body")
	assert.False(t, c.Writer.Written(), "失败时不得已经把状态码刷出去")
}

// TestWriteWalkForwardReport_NonFiniteIsEncodable 钉住 2026-12-01 裁决：
// 指标未定义**不是**错误 —— 报告照常 200，字段写 null 且带 undefined_metrics。
//
// 这条把 contracts 的行为接到 handler 边界上：若 contracts 的 MarshalJSON 被
// 去掉，这里会退化成 500（或空 body），用例变红。
func TestWriteWalkForwardReport_NonFiniteIsEncodable(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	report := &contractsdomain.WalkForwardReport{
		StrategyID:     "momentum",
		Universe:       "csi300",
		AvgDegradation: math.NaN(),
		Windows: []*contractsdomain.WalkForwardResult{
			{WindowIndex: 1, OOSvsTrain: math.NaN(), TestSharpe: 0.8},
		},
	}

	require.NoError(t, writeWalkForwardReport(c, report, nil), "指标未定义不得让报告失败")
	assert.Equal(t, http.StatusOK, w.Code)

	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), "body 必须是可解析 JSON")

	// 字段保留、值为 null。
	v, ok := got["avg_degradation"]
	require.True(t, ok, "avg_degradation 字段必须保留")
	assert.Nil(t, v, "未定义指标写 null")

	// 空 body 是本条要防的原始症状。
	assert.NotZero(t, w.Body.Len())

	list, ok := got["undefined_metrics"].([]any)
	require.True(t, ok, "必须带 undefined_metrics")
	assert.Len(t, list, 1)
	assert.Equal(t, "avg_degradation", list[0].(map[string]any)["metric"])

	windows := got["windows"].([]any)
	require.Len(t, windows, 1)
	w0 := windows[0].(map[string]any)
	assert.Nil(t, w0["oos_vs_train"])
	assert.Equal(t, 0.8, w0["test_sharpe"], "有限指标不得被改写")
	assert.Len(t, w0["undefined_metrics"].([]any), 1)
}

// TestWriteWalkForwardReport_WritesBody 保证正常报告仍然是 200 + 可解析 JSON。
func TestWriteWalkForwardReport_WritesBody(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	require.NoError(t, writeWalkForwardReport(c, map[string]any{"windows": 3, "avg_test_sharpe": 1.25}, nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))

	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), "body 必须是可解析 JSON")
	assert.EqualValues(t, 3, got["windows"])
	assert.Equal(t, 1.25, got["avg_test_sharpe"])
}
