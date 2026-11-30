package main

// I-V02.P1（core 侧判据）：`go test ./cmd/analysis -run TestCapability -v`。
//
// 证四件事：
//  1. **只声明只读**：本平面的能力词表里没有写/执行能力（按 `:read` 后缀判）；
//  2. **路由受真实执法**：服务身份落在没有能力声明的路由上 ⇒ 403，处理器
//     不被调用，审计拿到一条 Allowed=false 的记录（不是只打日志）；
//  3. **声明覆盖**：`route_policy.go` 的 Service 档每条路由都在能力表里表态，
//     且能力表的每条键都真的是策略表里的路由（双向核对）；
//  4. **越权能力被拒**：路由若要求一个本平面没声明的能力，判定直接拒绝
//     （分析面不得行使执行面能力）。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	kitauth "github.com/ruoxizhnya/tellurion-kit/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion/pkg/auth"
)

// capabilityProbe 是一次请求的夹具。
type capabilityProbe struct {
	role    auth.Role
	caps    []AnalysisCapability
	capsSet bool
	// claimsRole / claimsCaps 走「认证中间件写进 context 的 claims」这条路，
	// 与真实服务令牌同形（V-02.P1 的接线判据）。
	claimsRole auth.Role
	claimsCaps []string
	path       string
	method     string
}

// capabilityTestRouter 只装能力闸（不含业务 handler），便于判定「谁被拦」。
func capabilityTestRouter(t *testing.T, sink CapabilityAuditSink) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()

	// 身份注入替身：与 auth.Middleware 写进 context 的形态一致。
	r.Use(func(c *gin.Context) {
		if role := c.Request.Header.Get("X-Test-Role"); role != "" {
			c.Set(auth.CtxRole, auth.Role(role))
		}
		if claimsRole := c.Request.Header.Get("X-Test-Token-Role"); claimsRole != "" {
			c.Set(auth.CtxClaims, &auth.Claims{
				Role:         claimsRole,
				Capabilities: c.Request.Header.Values("X-Test-Token-Capability"),
			})
		}
		if caps := c.Request.Header.Values("X-Test-Capabilities"); len(caps) > 0 {
			parsed := make([]AnalysisCapability, 0, len(caps))
			for _, c2 := range caps {
				for _, part := range strings.Split(c2, ",") {
					if part = strings.TrimSpace(part); part != "" {
						parsed = append(parsed, AnalysisCapability(part))
					}
				}
			}
			WithCapabilities(c, parsed)
		}
		c.Next()
	})
	r.Use(capabilityMiddleware(sink))

	ok := func(c *gin.Context) { c.String(http.StatusOK, "ok") }
	r.POST("/api/backtest", ok)
	r.GET("/api/backtest/:id/provenance", ok)
	r.GET("/api/unregistered-route", ok) // 故意制造「能力表里没有」的路由
	return r
}

// doCapability 发一次请求并返回响应。
func doCapability(t *testing.T, r *gin.Engine, p capabilityProbe) *httptest.ResponseRecorder {
	t.Helper()
	method := p.method
	if method == "" {
		method = http.MethodGet
	}
	req := httptest.NewRequest(method, p.path, nil)
	if p.role != "" {
		req.Header.Set("X-Test-Role", string(p.role))
	}
	for _, c := range p.caps {
		req.Header.Add("X-Test-Capabilities", string(c))
	}
	if p.claimsRole != "" {
		req.Header.Set("X-Test-Token-Role", string(p.claimsRole))
	}
	for _, c := range p.claimsCaps {
		req.Header.Add("X-Test-Token-Capability", c)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestCapability(t *testing.T) {
	t.Run("能力词表来自 kit 闭集且只声明只读与运行触发", func(t *testing.T) {
		require.NotEmpty(t, analysisCapabilityClaims)
		known := make(map[kitauth.Capability]bool, 8)
		for _, k := range kitauth.KnownCapabilities() {
			known[k] = true
		}
		for _, c := range analysisCapabilityClaims {
			assert.True(t, known[c], "能力 %q 不在 kit 白名单内：签不出来的能力等于永拒", c)
			assert.NotContains(t, string(c), ":write", "分析面不得声明写能力（%q）", c)
		}
		// run:execute 只允许落在「触发一次运行」的两条路由上，不能成为通用放行券。
		runRoutes := map[string]bool{"POST /api/backtest": true, "POST /api/walkforward": true}
		for route, c := range analysisRouteCapabilities {
			if c == CapabilityAnalysisRun {
				assert.True(t, runRoutes[route], "run:execute 落在了非运行触发路由 %q", route)
			}
		}
	})

	t.Run("Service 档每条路由都表态，能力表无野键", func(t *testing.T) {
		entries := analysisRoutePolicy.Entries()
		for _, route := range analysisRoutePolicy.Service {
			_, ok := analysisRouteCapabilities[route]
			assert.True(t, ok, "Service 档路由 %q 没有能力声明 —— 服务令牌会撞上 no_capability_for_route", route)
		}
		for route, cap := range analysisRouteCapabilities {
			_, ok := entries[route]
			assert.True(t, ok, "能力表里的 %q 不是策略表中的真实路由 —— 表会漂移", route)
			assert.True(t, CapabilityDeclaredByPlane(cap),
				"路由 %q 要求的能力 %q 未在本平面声明", route, cap)
		}
	})

	t.Run("服务身份落在未表态路由上被真实拒绝", func(t *testing.T) {
		var decisions []CapabilityDecision
		r := capabilityTestRouter(t, func(d CapabilityDecision) { decisions = append(decisions, d) })

		w := doCapability(t, r, capabilityProbe{role: auth.RoleService, path: "/api/unregistered-route"})
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), capabilityDeniedNoRouteEntry)
		assert.NotContains(t, w.Body.String(), `"ok"`, "处理器不得被调用")

		require.NotEmpty(t, decisions)
		last := decisions[len(decisions)-1]
		assert.False(t, last.Allowed)
		assert.Equal(t, capabilityDeniedNoRouteEntry, last.Reason)
		assert.Equal(t, auth.RoleService, last.Role)
	})

	t.Run("服务身份走已表态路由放行并留审计", func(t *testing.T) {
		var decisions []CapabilityDecision
		r := capabilityTestRouter(t, func(d CapabilityDecision) { decisions = append(decisions, d) })

		w := doCapability(t, r, capabilityProbe{
			role:   auth.RoleService,
			method: http.MethodPost,
			path:   "/api/backtest",
		})
		assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

		require.NotEmpty(t, decisions)
		last := decisions[len(decisions)-1]
		assert.True(t, last.Allowed)
		assert.Equal(t, capabilityAllowed, last.Reason)
		assert.Equal(t, CapabilityAnalysisRun, last.Required)
	})

	t.Run("携带能力声明且满足要求时放行", func(t *testing.T) {
		r := capabilityTestRouter(t, nil)
		w := doCapability(t, r, capabilityProbe{
			role: auth.RoleService,
			caps: []AnalysisCapability{CapabilityAnalysisRead},
			path: "/api/backtest/:id/provenance",
		})
		// 路由参数要真实命中才能拿到 FullPath：这里用真实路径。
		if w.Code == http.StatusNotFound {
			w = doCapability(t, r, capabilityProbe{
				role: auth.RoleService,
				caps: []AnalysisCapability{CapabilityAnalysisRead},
				path: "/api/backtest/run-1/provenance",
			})
		}
		assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	})

	t.Run("携带能力声明但不满足要求时拒绝并审计", func(t *testing.T) {
		var decisions []CapabilityDecision
		r := capabilityTestRouter(t, func(d CapabilityDecision) { decisions = append(decisions, d) })

		w := doCapability(t, r, capabilityProbe{
			role:   auth.RoleService,
			method: http.MethodPost,
			path:   "/api/backtest",
			caps:   []AnalysisCapability{"execution:order"},
		})
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), capabilityDeniedInsufficient)

		require.NotEmpty(t, decisions)
		assert.Equal(t, capabilityDeniedInsufficient, decisions[len(decisions)-1].Reason)
	})

	t.Run("服务令牌的 capabilities claim 真的决定放行（不得按真人身位放行）", func(t *testing.T) {
		// 这条钉住 kit→core 的接线：令牌里的 capabilities claim 必须被读到。
		// 若 claims 被静默丢弃，闸门会看到「未携带」并按真人放行 —— 越权检查形同不存在。
		r := capabilityTestRouter(t, nil)

		// 服务令牌：无 capability ⇒ 拒绝（空集不是「没限制」）。
		w := doCapability(t, r, capabilityProbe{
			claimsRole: auth.RoleService,
			method:     http.MethodPost,
			path:       "/api/backtest",
		})
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), capabilityDeniedInsufficient)

		// 只有 run:read 却去触发运行 ⇒ 拒绝。
		w = doCapability(t, r, capabilityProbe{
			claimsRole: auth.RoleService,
			claimsCaps: []string{string(kitauth.CapRunRead)},
			method:     http.MethodPost,
			path:       "/api/backtest",
		})
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

		// 带 run:execute ⇒ 放行。
		w = doCapability(t, r, capabilityProbe{
			claimsRole: auth.RoleService,
			claimsCaps: []string{string(kitauth.CapRunExecute)},
			method:     http.MethodPost,
			path:       "/api/backtest",
		})
		assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	})

	t.Run("真人调用不受能力闸影响（角色策略执法）", func(t *testing.T) {
		r := capabilityTestRouter(t, nil)
		w := doCapability(t, r, capabilityProbe{role: auth.RoleTrader, path: "/api/unregistered-route"})
		assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	})

	t.Run("路由要求未声明能力时一律拒绝", func(t *testing.T) {
		allowed, reason := evaluateCapability("execution:order", true, nil, false, auth.RoleService)
		assert.False(t, allowed)
		assert.Equal(t, capabilityDeniedNotDeclaredByPlane, reason)

		// 对照腿：同一份输入换成已声明的只读能力 ⇒ 放行（判据不是「一律拒绝」）。
		allowed, reason = evaluateCapability(CapabilityAnalysisRead, true, nil, false, auth.RoleService)
		assert.True(t, allowed)
		assert.Equal(t, capabilityAllowed, reason)
	})

	t.Run("携带空能力声明的机器调用被拒绝", func(t *testing.T) {
		allowed, reason := evaluateCapability(CapabilityAnalysisRead, true, nil, true, auth.RoleService)
		assert.False(t, allowed, "「声明了但没有能力」必须拒绝，不能当成「没有声明」")
		assert.Equal(t, capabilityDeniedInsufficient, reason)
	})
}
