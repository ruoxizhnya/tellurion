package main

// healthz_test.go —— X-PROBE-CANONICAL-HEALTHZ 的 core 腿。
//
// 三条事实必须同时成立：
//  1. `/healthz` 返回 200，字段与 `/health` 同构（status + service + timestamp）；
//  2. `/health` 与 `/api/health` 仍然可用（滚动升级期间旧编排还在打它们），
//     但带 `Deprecation: true` + Warning 头 —— 兼容不是静默的；
//  3. 探针不走限流（豁免名单的硬编码断言在 rate_limit_exempt_test.go）。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/auth"
)

func getProbe(t *testing.T, path string) (*httptest.ResponseRecorder, map[string]string) {
	t.Helper()
	router := contractRouter(t)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	router.ServeHTTP(w, req)

	var body map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	return w, body
}

func TestHealthzIsCanonicalProbe(t *testing.T) {
	t.Parallel()

	canonicalResp, canonical := getProbe(t, "/healthz")
	require.Equal(t, http.StatusOK, canonicalResp.Code)
	assert.Equal(t, "healthy", canonical["status"])
	assert.Equal(t, "analysis-service", canonical["service"])
	assert.NotEmpty(t, canonical["timestamp"])
	assert.Empty(t, canonicalResp.Header().Get("Deprecation"), "规范探针不应被标 deprecated")

	// 别名与规范名的 body 同构：同样三个键，status/service 取值一致。
	for _, alias := range []string{"/health", "/api/health"} {
		resp, body := getProbe(t, alias)
		require.Equal(t, http.StatusOK, resp.Code, "%s 在兼容期内必须仍可用", alias)
		assert.Equal(t, canonical["status"], body["status"])
		assert.Equal(t, canonical["service"], body["service"])
		assert.NotEmpty(t, body["timestamp"])
		assert.Len(t, body, len(canonical), "%s 与 /healthz 的字段集合必须同构", alias)

		assert.Equal(t, "true", resp.Header().Get("Deprecation"),
			"%s 是 deprecated 别名，必须显式标注而不是静默保留", alias)
		assert.Contains(t, resp.Header().Get("Warning"), "/healthz",
			"%s 的 Warning 要指向规范名", alias)
	}
}

// TestHealthzIsReachableUnderRealAuth 钉住「第 1 态（有 JWT_SECRET）下探针
// 仍免鉴权」。
//
// 为什么必须单列：探针路径的公开性由 `pkg/auth.publicPaths` 这份**手抄名单**
// 决定，而中间件先于路由匹配运行。名单里少了 `/healthz` 时，开放态（中间件
// no-op）一切正常，**只有真鉴权栈**才会 401 —— 于是 compose 的 healthcheck
// 判 unhealthy、`depends_on: service_healthy` 把整栈卡死。2026-12-01 真鉴权
// 隔离栈冷启动实测到这条（analysis-service 日志连排 `GET /healthz 401`）。
//
// 破坏验证锚点：把 `/healthz` 从 publicPaths 删掉 ⇒ 这里变 401 红。
func TestHealthzIsReachableUnderRealAuth(t *testing.T) {
	t.Parallel()

	svc := auth.NewService(nil, auth.Config{JWTSecret: []byte("probe-real-auth")})
	require.True(t, svc.Enabled(), "本用例的前提是第 1 态")

	r := gin.New()
	r.Use(svc.Middleware())
	// 生产里 healthHandler 是 main() 内的闭包，这里用等价形状（同三键）即可：
	// 本用例测的是**公开名单**，不是 body 形状（那是 TestHealthzIsCanonicalProbe）。
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "healthy", "service": "analysis-service"})
	})
	r.GET("/readyz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ready"}) })

	for _, path := range []string{"/healthz", "/readyz"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		assert.NotEqual(t, http.StatusUnauthorized, w.Code,
			"%s 在真鉴权下必须免鉴权可达（探针不持有用户 token）：%s", path, w.Body.String())
		assert.Equal(t, http.StatusOK, w.Code, "%s 应回 200", path)
	}

	// 反证腿：非公开路径仍然必须 401，否则上面的 200 分不清「名单生效」与
	// 「中间件整体没生效」。
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/backtest/bt-1/report", nil))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}
