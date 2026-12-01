package main

// I-V11.P3：海选只有淘汰权——「海选直接转正」在本进程里不是被约定禁止，
// 而是路由表上根本没有那条路。
//
// 本用例查的是**分析进程暴露面**：所有已注册路由里没有审批/转正/生命周期
// 端点，几个最可能被误加的转正路径一律 404。海选面自身「只有 Screen 一个
// 方法、账本最远到 screened」在 `pkg/mining.TestScreenSurfaceEliminationOnly`。
//
// 为什么不用反射去查 mining 类型：`internal/repoguard` 的未接线包白名单要求
// `pkg/mining` 在「无导入者」状态（它的生产入口随 SVC-CORE-DATA-RETIRE 退役），
// 在 cmd/analysis 的测试里导入它会让白名单立刻变陈旧。所以这边只测本进程
// 对外暴露面，两处合起来覆盖「转正接口不存在」。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScreenNoPromotion(t *testing.T) {
	t.Run("路由表里没有转正端点", func(t *testing.T) {
		router := gin.New()
		require.NotPanics(t, func() { registerRoutes(router, newMinimalDeps()) })
		for _, r := range router.Routes() {
			lower := strings.ToLower(r.Path)
			for _, verb := range []string{"approve", "promote", "activate", "lifecycle"} {
				assert.NotContains(t, lower, verb,
					"analysis 不得暴露转正/审批端点（%s %s）", r.Method, r.Path)
			}
		}
	})

	t.Run("猜得到的转正路径一律 404", func(t *testing.T) {
		router := gin.New()
		require.NotPanics(t, func() { registerRoutes(router, newMinimalDeps()) })
		for _, path := range []string{
			"/api/factor/registrations/approve",
			"/api/factor/registrations/promote",
			"/api/factor/registrations/validated",
			"/api/factor/approve",
			"/api/factor/promote",
		} {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)
			assert.Equal(t, http.StatusNotFound, w.Code, "%s 不该存在（转正没有捷径）", path)
		}
	})
}
