package main

// I-V02.P1（core 侧切片）：分析面的**能力声明与执法**。
//
// 设计口径（设计 §1 I-V02.P1 / E-V02-1 的 core 腿）：
//   - **分析面只声明只读能力**：本进程的能力词表里不存在「下单/撤单/改风控」
//     这类写能力。任何路由若要了未声明的能力，一律拒绝（fail-closed）——
//     分析面不能因为「某条路由需要」就顺手把写能力加进声明表。
//   - **实际路由受能力校验保护**：不是「检测到越权就打日志」。服务身份落在
//     没有能力声明的路由上、或所持能力不满足路由要求，直接 401/403 并写审计；
//     处理器不会被调用。
//
// 与 `route_policy.go`（角色 × 端点）的关系：两者是**并列的两把闸**，
// 不是替代。角色表回答「这个调用方是谁」，能力表回答「这个平面允许做什么」。
// 顺序上能力闸挂在角色闸之后，因此它看到的是已认证的身份。
//
// 能力声明的传输面（token 里的 claim）属 `tellurion-kit:auth/service_token.go`
// （设计 I-V02.P1 的 kit 腿，本轮不在本仓）。本文件只定义 core 侧的**消费面**：
// `WithCapabilities` 把调用方声明的能力放进请求上下文，装配层/中间件在认证
// 之后调用它。未携带声明的真人调用仍由角色策略执法（它们在能力面上没有诉求）。

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	kitauth "github.com/ruoxizhnya/tellurion-kit/auth"

	"tellurion/pkg/auth"
)

// AnalysisCapability 是分析面的一条能力名。
//
// 它是 kit `auth.Capability` 的**别名**，不是平行词表：能力闭集只有 kit 一份
// 真相（`auth.KnownCapabilities()`）。本仓若自造 `analysis:read` 之类的名字，
// 签出来的令牌永远无法携带它，能力闸就只会「看起来在工作」。
type AnalysisCapability = kitauth.Capability

const (
	// CapabilityAnalysisRead 读取分析产物（回测结果、报告、读面）—— 对应 kit 的 `run:read`。
	CapabilityAnalysisRead AnalysisCapability = kitauth.CapRunRead
	// CapabilityAnalysisRun 触发一次运行（起回测 / walk-forward）—— 对应 kit 的 `run:execute`。
	//
	// 它仍是**只读平面内的计算触发**，不是下单：`run:execute` 不含任何写库/下单语义，
	// 写能力（`:write`）在本平面一律不声明。
	CapabilityAnalysisRun AnalysisCapability = kitauth.CapRunExecute
)

// analysisCapabilityClaims 是本服务**声明**的能力集合。
//
// 只读平面：只声明「读结果」与「触发运行」两条，且都来自 kit 的闭集。
// 下单 / 撤单 / 改限额 / 触发熔断之类的能力属于执行面进程，本平面不持有；
// 跨面只能走显式意图（IntentEnvelope），不能靠一个 token 从控制面打到执行面。
var analysisCapabilityClaims = []AnalysisCapability{
	CapabilityAnalysisRead,
	CapabilityAnalysisRun,
}

// analysisRouteCapabilities 是「路由 → 所需能力」的明文表。
//
// 覆盖面：`route_policy.go` 里 **Service 档**的全部路由（服务令牌唯一能落的
// 档位）+ 显式登记的读面。守卫测试双向核对：Service 档每条路由都必须表态，
// 表里的每条键都必须是策略表里真实存在的路由。
var analysisRouteCapabilities = map[string]AnalysisCapability{
	// Service 档：无人干预的出网腿（起回测 / walk-forward）—— 需要 run:execute。
	"POST /api/backtest":    CapabilityAnalysisRun,
	"POST /api/walkforward": CapabilityAnalysisRun,
	// 窗口锁签发 / 复判（V-27.P3）：纯算法，不跑回测、不写库、不改任何状态，
	// 因此只要 run:read；它不是「触发一次运行」，不该拿 run:execute 当通用放行券
	// （route_capability_test 把 run:execute 钉在那两条运行触发路由上）。
	"POST /api/walkforward/window-lock": CapabilityAnalysisRead,

	// 只读 POST（纯计算，不写库）—— 只需要 run:read。
	"POST /api/v1/ohlcv/bulk":       CapabilityAnalysisRead,
	"POST /api/expression/validate": CapabilityAnalysisRead,
	// V-27.P3 读面：逐窗指标聚合既不跑回测也不落库，不该拿 run:execute 当放行券
	// （route_capability_test 把 run:execute 钉在那两条运行触发路由上）。
	"POST /api/walkforward/metrics":     CapabilityAnalysisRead,
	"POST /api/risk/calculate_position": CapabilityAnalysisRead,
	"POST /api/risk/check_stoploss":     CapabilityAnalysisRead,
	"POST /api/risk/detect_regime":      CapabilityAnalysisRead,
	"POST /api/risk/router_decision":    CapabilityAnalysisRead,

	// 显式登记的读端点。
	"GET /api/backtest/:id/provenance":     CapabilityAnalysisRead,
	"GET /api/runs/:id/portfolio-snapshot": CapabilityAnalysisRead,
	"GET /api/runs/:id/factor-exposures":   CapabilityAnalysisRead,
	"GET /api/fundamental/:symbol":         CapabilityAnalysisRead,
}

// 能力判定原因（进审计与响应体，便于事后归因）。
const (
	capabilityDeniedNoRouteEntry       = "no_capability_for_route"
	capabilityDeniedNotDeclaredByPlane = "capability_not_declared_by_plane"
	capabilityDeniedInsufficient       = "insufficient_capability"
	capabilityAllowed                  = "allowed"
)

// CapabilityDecision 是一次能力校验的结果（审计记录的形状）。
type CapabilityDecision struct {
	Route    string
	Required AnalysisCapability
	Granted  []AnalysisCapability
	Role     auth.Role
	Allowed  bool
	Reason   string
}

// CapabilityAuditSink 记录能力校验结果。拒绝必须落审计，而不是只打日志：
// sink 为 nil 时拒绝仍然生效（只是没有下游写入点），放行同样不依赖 sink。
type CapabilityAuditSink func(CapabilityDecision)

// capabilityContextKey 是调用方能力声明在 gin context 里的键。
const capabilityContextKey = "analysis.capabilities"

// WithCapabilities 把调用方声明的能力放进请求上下文（认证之后调用）。
func WithCapabilities(c *gin.Context, caps []AnalysisCapability) {
	c.Set(capabilityContextKey, append([]AnalysisCapability(nil), caps...))
}

// capabilitiesFromContext 取调用方的能力声明；第二个返回值表示「是否携带」。
//
// 「未携带」与「携带空集」是两件事：前者是真人调用（由角色策略执法），
// 后者是机器调用明确声明「我没有能力」——后者会被拒绝。
func capabilitiesFromContext(c *gin.Context) ([]AnalysisCapability, bool) {
	v, ok := c.Get(capabilityContextKey)
	if !ok {
		return nil, false
	}
	caps, ok := v.([]AnalysisCapability)
	return caps, ok
}

// capabilitiesOfCaller 取「这一次请求实际持有的能力」。
//
// 优先用认证阶段写进上下文的 claims（生产路径）：服务令牌的 `capabilities`
// claim 必须在这里被**真的读到**，否则能力闸看到「未携带」就会按真人放行，
// kit 侧的声明等于白签。其次才用 `WithCapabilities` 的显式注入（测试与其他面）。
//
// 返回 `present=true` 的三种情形：服务身份（哪怕 claim 是空集 —— 空集意味着
// 「我没有能力」，必须被拒）、显式注入了能力集合。
func capabilitiesOfCaller(c *gin.Context) ([]AnalysisCapability, bool) {
	if caps, ok := capabilitiesFromContext(c); ok {
		return caps, true
	}
	v, ok := c.Get(auth.CtxClaims)
	if !ok {
		return nil, false
	}
	claims, ok := v.(*auth.Claims)
	if !ok || claims == nil {
		return nil, false
	}
	if auth.Role(claims.Role) != auth.RoleService {
		return nil, false
	}
	caps := make([]AnalysisCapability, 0, len(claims.Capabilities))
	for _, raw := range claims.Capabilities {
		caps = append(caps, AnalysisCapability(raw))
	}
	return caps, true
}

// CapabilityDeclaredByPlane 报告某能力是否在本平面声明表内。
func CapabilityDeclaredByPlane(cap AnalysisCapability) bool {
	for _, c := range analysisCapabilityClaims {
		if c == cap {
			return true
		}
	}
	return false
}

// evaluateCapability 是能力判定的**纯函数**（中间件与单测共用同一套规则）。
//
// 判定顺序：
//  1. 路由要求的能力若本平面没声明 ⇒ 拒绝（分析面不得行使写/执行能力）；
//  2. 路由没有能力声明时：服务身份拒绝（无能力声明 = 无授权），真人放行
//     （由角色策略执法）；
//  3. 调用方携带了能力声明时，必须包含路由要求的能力。
func evaluateCapability(required AnalysisCapability, routeDeclared bool, caps []AnalysisCapability, capsPresent bool, role auth.Role) (bool, string) {
	if routeDeclared && !CapabilityDeclaredByPlane(required) {
		return false, capabilityDeniedNotDeclaredByPlane
	}
	if !routeDeclared {
		if role == auth.RoleService {
			return false, capabilityDeniedNoRouteEntry
		}
		return true, capabilityAllowed
	}
	if capsPresent && !containsCapability(caps, required) {
		return false, capabilityDeniedInsufficient
	}
	return true, capabilityAllowed
}

// containsCapability 报告能力集合是否包含目标能力。
func containsCapability(caps []AnalysisCapability, want AnalysisCapability) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

// capabilityMiddleware 按路由表执法：拒绝即中断请求（403），并写审计。
//
// 挂载顺序必须在 `auth.Middleware()` 与 `authz.Middleware()` 之后：它读的是
// 已认证身份的角色。
func capabilityMiddleware(sink CapabilityAuditSink) gin.HandlerFunc {
	return func(c *gin.Context) {
		fullPath := c.FullPath()
		if fullPath == "" {
			c.Next() // 未匹配路由：404 由 gin 兜底
			return
		}
		key := c.Request.Method + " " + fullPath
		required, routeDeclared := analysisRouteCapabilities[key]
		role, hasRole := auth.RoleFromContext(c)
		if !hasRole {
			role = ""
		}
		caps, capsPresent := capabilitiesOfCaller(c)

		allowed, reason := evaluateCapability(required, routeDeclared, caps, capsPresent, role)
		decision := CapabilityDecision{
			Route:    key,
			Required: required,
			Granted:  caps,
			Role:     role,
			Allowed:  allowed,
			Reason:   reason,
		}
		if sink != nil {
			sink(decision)
		}
		if allowed {
			c.Next()
			return
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"error":    "analysis plane denied by capability policy",
			"reason":   reason,
			"route":    key,
			"required": string(required),
			"role":     string(role),
			"hint":     "分析面只声明只读能力（" + joinCapabilityNames(analysisCapabilityClaims) + "）；服务令牌必须携带能力声明",
		})
	}
}

// joinCapabilityNames 把声明能力拼成可读串（响应体与错误信息共用）。
func joinCapabilityNames(caps []AnalysisCapability) string {
	names := make([]string, 0, len(caps))
	for _, c := range caps {
		names = append(names, string(c))
	}
	return strings.Join(names, ", ")
}

// logCapabilityAudit 是生产审计 sink：把每次能力判定写进结构化日志。
//
// 日志字段与 `CapabilityDecision` 一一对应，便于与执行面的审计对账。
func logCapabilityAudit(logger zerolog.Logger) CapabilityAuditSink {
	return func(d CapabilityDecision) {
		ev := logger.Info()
		if !d.Allowed {
			ev = logger.Warn()
		}
		ev.Str("route", d.Route).
			Str("required", string(d.Required)).
			Str("role", string(d.Role)).
			Bool("allowed", d.Allowed).
			Str("reason", d.Reason).
			Strs("granted", capabilityStrings(d.Granted)).
			Msg("analysis capability check")
	}
}

// capabilityStrings 把能力集合折成日志字段。
func capabilityStrings(caps []AnalysisCapability) []string {
	out := make([]string, 0, len(caps))
	for _, c := range caps {
		out = append(out, string(c))
	}
	return out
}
