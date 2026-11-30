package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// Context keys for storing identity info on *gin.Context.
const (
	CtxUserID   = "auth.user_id"
	CtxUsername = "auth.username"
	CtxRole     = "auth.role"
	CtxClaims   = "auth.claims"
)

// CodeAuthUnavailable is the machine-readable code returned with the 503 body
// when authentication is not configured. Clients (SPA, agents) switch on it to
// tell "you need a token" (401) from "this instance cannot accept writes at
// all" (503) instead of retrying forever.
const CodeAuthUnavailable = "auth_unavailable"

// AbortAuthUnavailable writes the canonical 503 response for the
// authentication-unavailable posture and aborts the chain. Exported so the
// authz middleware and handlers that gate protected resources directly all
// answer with the exact same status + code.
func AbortAuthUnavailable(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
		"code": CodeAuthUnavailable,
		"error": "authentication is not configured on this instance; " +
			"write and protected endpoints are unavailable. " +
			"Set JWT_SECRET to enable authentication, or opt in to local open access with " +
			"AUTH_INSECURE=true on a loopback-only exposure.",
	})
}

// Middleware returns a gin middleware that enforces JWT auth when a secret is
// configured. In the other two postures it upholds the startup decision:
//
//   - open access (explicit opt-in): no-op, dev / CI / e2e only;
//   - authentication unavailable (no secret, no opt-in): public paths and
//     reads keep working, but every mutating request answers
//     503 `auth_unavailable` instead of silently being accepted.
//
// On success the middleware stores the user ID, username, and role in the
// gin.Context so downstream handlers can read them via UserFromContext.
func (s *Service) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !s.Enabled() {
			if s.Unavailable() && !isPublicPath(c.Request.URL.Path) && isMutating(c.Request.Method) {
				AbortAuthUnavailable(c)
				return
			}
			c.Next()
			return
		}
		// Skip auth for the login endpoint itself. The caller can use
		// the path matcher; we just check the route.
		if isPublicPath(c.Request.URL.Path) {
			c.Next()
			return
		}

		header := c.GetHeader("Authorization")
		if header == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "missing Authorization header",
			})
			return
		}
		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "Authorization header must be 'Bearer <token>'",
			})
			return
		}
		claims, err := s.Parse(parts[1])
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "invalid or expired token",
			})
			return
		}
		if claims.Kind != "access" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "refresh token cannot be used as access token",
			})
			return
		}
		// Service tokens are not backed by a `users` row: tellurion-kit's
		// IssueServiceToken writes the caller-chosen subject straight into
		// `sub` (e.g. "service:risk"), which is not an int64. Requiring a
		// numeric subject here would 401 every legitimate service token —
		// the role is the authorisation, not a user id. No user id is
		// fabricated: audit rows for these requests carry user_id NULL and
		// role "service".
		if Role(claims.Role) == RoleService {
			c.Set(CtxUsername, claims.Username)
			c.Set(CtxRole, RoleService)
			c.Set(CtxClaims, claims)
			c.Next()
			return
		}
		uid, err := claims.UserIDInt64()
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "malformed token subject",
			})
			return
		}
		c.Set(CtxUserID, uid)
		c.Set(CtxUsername, claims.Username)
		c.Set(CtxRole, Role(claims.Role))
		c.Set(CtxClaims, claims)
		c.Next()
	}
}

// RequireRole is the auth-aware variant of the package-level RequireRole: it
// mirrors the Service posture instead of assuming authentication is on.
//
//   - unavailable: 503 `auth_unavailable`. The route is protected and this
//     instance cannot authorize anybody, so it must fail loudly — 401 would
//     suggest "get a token", which is impossible with no secret.
//   - open access: no-op, matching a no-op Middleware (no CtxRole is set).
//   - JWT enforced: delegates to the package-level RequireRole.
//
// Rule: whenever a route group is guarded by s.Middleware(), guard it
// with s.RequireRole(...) — not auth.RequireRole(...). The two
// decisions (is auth on? what role is needed?) must agree, and only
// the Service knows the first answer.
//
// Place AFTER s.Middleware().
func (s *Service) RequireRole(allowed ...Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		if s.Unavailable() {
			AbortAuthUnavailable(c)
			return
		}
		if !s.Enabled() {
			c.Next()
			return
		}
		RequireRole(allowed...)(c)
	}
}

// RequireRole returns a middleware that aborts with 403 if the caller's
// role is not in the allowed set. Place AFTER Middleware().
//
// Prefer Service.RequireRole for route groups guarded by
// Service.Middleware() — see its doc comment for why.
func RequireRole(allowed ...Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		role, ok := RoleFromContext(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "no authenticated user (RequireRole placed before Middleware?)",
			})
			return
		}
		for _, r := range allowed {
			if r == role {
				c.Next()
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"error": "insufficient role",
			"have":  string(role),
			"need":  rolesToStrings(allowed),
		})
	}
}

// AuditMiddleware records every mutating request (POST/PUT/DELETE/PATCH) to
// the audit_logs table. The body is hashed (not stored) so we keep a
// fingerprint without leaking PII.
//
// Place AFTER Middleware() so the user_id / role are populated. Failures to
// write the audit row are logged and swallowed; a broken audit log should
// not take down the API.
func (s *Service) AuditMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Capture body so we can hash it. The original request body is
		// restored so downstream handlers can still read it.
		var bodyHash string
		if c.Request.Body != nil && isMutating(c.Request.Method) {
			body, err := io.ReadAll(c.Request.Body)
			if err == nil {
				h := sha256.Sum256(body)
				bodyHash = hex.EncodeToString(h[:])
				// Re-wrap the body so handlers can re-read it.
				c.Request.Body = io.NopCloser(strings.NewReader(string(body)))
			}
		}

		c.Next()

		// Only log mutating methods. GET requests are too noisy and not
		// what the audit log is for.
		if !isMutating(c.Request.Method) {
			return
		}

		entry := AuditLog{
			IP:          c.ClientIP(),
			Endpoint:    c.Request.URL.Path,
			Method:      c.Request.Method,
			PayloadHash: bodyHash,
			TraceID:     c.GetHeader("X-Request-ID"),
			StatusCode:  c.Writer.Status(),
		}
		if uid, ok := c.Get(CtxUserID); ok {
			if v, ok := uid.(int64); ok {
				entry.UserID = &v
			}
		}
		if role, ok := c.Get(CtxRole); ok {
			if v, ok := role.(Role); ok {
				entry.Role = string(v)
			}
		}

		if err := s.RecordAudit(c.Request.Context(), entry); err != nil {
			// Best-effort. Log to stderr via gin if we can; otherwise
			// silently swallow. Audit loss is bad but not catastrophic.
			c.Error(err) // attach to gin's error chain
		}
	}
}

// UserFromContext returns the authenticated user ID and role, or false if
// the request is unauthenticated (or the middleware is disabled).
func UserFromContext(c *gin.Context) (int64, Role, bool) {
	uidVal, uidOK := c.Get(CtxUserID)
	roleVal, roleOK := c.Get(CtxRole)
	if !uidOK || !roleOK {
		return 0, "", false
	}
	uid, ok1 := uidVal.(int64)
	role, ok2 := roleVal.(Role)
	return uid, role, ok1 && ok2
}

// RoleFromContext returns just the role, or "" / false.
func RoleFromContext(c *gin.Context) (Role, bool) {
	v, ok := c.Get(CtxRole)
	if !ok {
		return "", false
	}
	r, ok := v.(Role)
	return r, ok
}

// publicPaths are the request paths that bypass the JWT middleware. They are
// whitelisted *before* route matching, so a path missing from this list 401s
// even if it is registered — and even if it does not exist at all.
//
// This list is a hand-maintained mirror of the route table in
// cmd/analysis.registerAuthRoutes. The mirror is the hazard: adding a route
// there and forgetting it here produces a silent 401, which is exactly how a
// login page would end up unable to ask whether it should be a login page.
// cmd/analysis/auth_public_paths_test.go scans the route table and fails if the
// two disagree — do not rely on remembering.
var publicPaths = []string{
	"/api/auth/login",
	"/api/auth/refresh",
	// The SPA must be able to ask "is auth on, and is the first-admin window
	// still open?" before it holds any credential, and must be able to claim
	// that window on a fresh instance. See the handlers for why.
	"/api/auth/status",
	"/api/auth/bootstrap",
	"/health",
	"/api/health",
	// `/healthz` 是 X-PROBE-CANONICAL-HEALTHZ 之后的规范探针名，compose 的
	// healthcheck 与 k8s/systemd 探针都打它。它此前**漏在这份名单里** ——
	// 开放态（无 secret）下中间件是 no-op，所以一直是 200；一旦配上 JWT_SECRET
	// 进第 1 态，探针立刻 401，容器被判 unhealthy，`depends_on: service_healthy`
	// 把整条栈卡死。2026-12-01 真鉴权隔离栈冷启动实测到这条（analysis-service
	// 日志里连排 `GET /healthz 401`）。探针必须免鉴权，与 /health、/readyz 同档。
	"/healthz",
	// 就绪探针必须免鉴权：k8s / systemd / 负载均衡不持有用户 token。它只返回
	// 「库能否 ping + 关键表是否在」，不含业务数据。
	"/readyz",
	"/api/readyz",
	"/metrics",
}

// PublicPaths returns a copy of the unauthenticated path whitelist. Exported so
// the route table can be machine-checked against it (see publicPaths).
func PublicPaths() []string {
	out := make([]string, len(publicPaths))
	copy(out, publicPaths)
	return out
}

// isPublicPath returns true for routes that are always unauthenticated
// (login, refresh, status, bootstrap, health, metrics).
func isPublicPath(path string) bool {
	for _, p := range publicPaths {
		if path == p {
			return true
		}
	}
	return false
}

// isMutating reports whether the HTTP method is one that changes state.
func isMutating(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func rolesToStrings(rs []Role) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = string(r)
	}
	return out
}

// ErrUnauthenticated is returned by helpers when the context has no user.
var ErrUnauthenticated = errors.New("auth: request has no authenticated user")
