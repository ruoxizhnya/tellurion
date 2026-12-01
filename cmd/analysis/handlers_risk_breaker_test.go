package main

// V-36.P3（E-V36-1）读面判据：`GET /api/risk/breaker` 的三态。
//
// 核心失败形态：把「未接线 / 读失败」渲染成 `status=clear` 或 `active=false`
// （读不到冒充未接管）。两种 503 都必须**没有 active 键**。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
)

type fakeBreakerTakeoverReader struct {
	rec risk.TakeoverRecord
	err error
}

func (f *fakeBreakerTakeoverReader) LoadBreakerTakeover(_ context.Context, scope string) (risk.TakeoverRecord, error) {
	if f.err != nil {
		return risk.TakeoverRecord{}, f.err
	}
	return f.rec, nil
}

func breakerRouter(t *testing.T, reader *fakeBreakerTakeoverReader) *gin.Engine {
	t.Helper()
	handler := newTestRiskHandler(t)
	if reader != nil {
		handler.WithBreakerTakeover(reader, risk.TakeoverScopeDefault)
	}
	router := gin.New()
	handler.RegisterRoutes(router)
	return router
}

func getBreaker(t *testing.T, router *gin.Engine) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/risk/breaker", nil)
	router.ServeHTTP(w, req)
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "响应必须是 JSON：%s", w.Body.String())
	return w.Code, body
}

func TestBreakerTakeoverReadFace(t *testing.T) {
	t.Parallel()

	t.Run("未接线 ⇒ 503，且没有 active 键", func(t *testing.T) {
		t.Parallel()
		code, body := getBreaker(t, breakerRouter(t, nil))
		assert.Equal(t, http.StatusServiceUnavailable, code)
		assert.Equal(t, "unwired", body["status"])
		_, hasActive := body["active"]
		assert.False(t, hasActive, "未接线不得渲染成 active=false（读不到 ≠ 未接管）")
	})

	t.Run("读失败 ⇒ 503 status=unknown，且没有 active 键", func(t *testing.T) {
		t.Parallel()
		code, body := getBreaker(t, breakerRouter(t, &fakeBreakerTakeoverReader{err: errors.New("db down")}))
		assert.Equal(t, http.StatusServiceUnavailable, code)
		assert.Equal(t, string(risk.TakeoverUnknown), body["status"])
		_, hasActive := body["active"]
		assert.False(t, hasActive, "读失败不得渲染成 active=false")
	})

	t.Run("接管中 ⇒ 200 active", func(t *testing.T) {
		t.Parallel()
		at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		code, body := getBreaker(t, breakerRouter(t, &fakeBreakerTakeoverReader{rec: risk.TakeoverRecord{
			Scope: risk.TakeoverScopeDefault, Active: true, TrippedAt: at,
			TrippedBy: "max_drawdown 0.120000 >= 0.100000",
		}}))
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, string(risk.TakeoverActive), body["status"])
		assert.Equal(t, true, body["active"])
		assert.Equal(t, "max_drawdown 0.120000 >= 0.100000", body["tripped_by"])
	})

	t.Run("已解除 ⇒ 200 clear 带解除留痕", func(t *testing.T) {
		t.Parallel()
		code, body := getBreaker(t, breakerRouter(t, &fakeBreakerTakeoverReader{rec: risk.TakeoverRecord{
			Scope: risk.TakeoverScopeDefault, Active: false,
			ReleasedAt: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC),
			ReleasedBy: "risk-ops", ReleaseReason: "复盘完成",
		}}))
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, string(risk.TakeoverClear), body["status"])
		assert.Equal(t, false, body["active"])
		assert.Equal(t, "risk-ops", body["released_by"])
		assert.Equal(t, "复盘完成", body["release_reason"])
	})
}
