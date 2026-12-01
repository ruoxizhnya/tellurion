package auth

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	kitauth "github.com/ruoxizhnya/tellurion-kit/auth"
)

// TestServiceTokenClaims_AreTheOnesTheDeploymentReliesOn 钉住 QT-77 的那条跨仓缝：
// 运维用 `tools/issue_service_token.go`（消费 kit `IssueServiceToken`）签出来的
// token，落到 core / risk / data 的校验侧时，**角色必须正好是 `service`、主体必须
// 正好是 `service:<repo>`、kind 必须是 access**。
//
// 这不是重复 kit 的签发用例：kit 会独立发版，本仓的部署清单与 route_policy 是
// 按这三个值写的；kit 改了 claim 形状而 pin 的本仓没跟，这里先红，而不是上线后
// 每个服务间调用 401。
func TestServiceTokenClaims_AreTheOnesTheDeploymentReliesOn(t *testing.T) {
	svc := kitauth.NewTokenService(kitauth.Config{
		JWTSecret: []byte("qt77-test-secret-not-used-in-deployments"),
		Issuer:    "tellurion",
	})
	token, err := svc.IssueServiceToken("service:analysis", kitauth.ServiceRole, 30*24*time.Hour)
	require.NoError(t, err)
	require.NotEmpty(t, token)

	claims, err := svc.Parse(token)
	require.NoError(t, err)
	assert.Equal(t, "service:analysis", claims.Subject, "sub 必须是 service:<repo>（裁-17）")
	assert.Equal(t, kitauth.ServiceRole, claims.Role, "role 必须是 service —— 其他角色在服务端 403 或 401")
	assert.Equal(t, "service:analysis", claims.Username, "审计需要非空 actor；kit 把 username 镜像成 subject")
	assert.Equal(t, kitauth.KindAccess, claims.Kind, "服务 token 只有 access 半边，没有 refresh")
	assert.Equal(t, "tellurion", claims.Issuer)
}

// TestServiceTokenCapabilitiesSurviveCoreParse 钉住 V-02.P1 的 kit→core 接线：
// kit 签发的 `capabilities` claim 必须被**本仓的** `Parse` 解出来。
//
// 为什么这条必须有：能力闸（`cmd/analysis/route_capability.go`）判断越权时
// 读的是本仓 `Claims.Capabilities`。若本仓 Claims 少了该字段，encoding/json 会
// 静默丢弃 claim，闸门看到「未携带」就把服务调用当真人放行 —— 越权检查变成
// 装饰品，而且没有任何报错能提示这件事。
func TestServiceTokenCapabilitiesSurviveCoreParse(t *testing.T) {
	const secret = "qt77-capability-wiring-secret-not-used-in-deployments"
	kitSvc := kitauth.NewTokenService(kitauth.Config{
		JWTSecret: []byte(secret),
		Issuer:    "tellurion",
	})
	token, err := kitSvc.IssueServiceTokenWithCapabilities(
		"service:analysis", kitauth.ServiceRole, 30*24*time.Hour,
		[]kitauth.Capability{kitauth.CapRunRead, kitauth.CapRunExecute},
	)
	require.NoError(t, err)

	coreSvc := NewService(nil, Config{JWTSecret: []byte(secret)})
	claims, err := coreSvc.Parse(token)
	require.NoError(t, err, "core 侧必须能解析 kit 签发的能力令牌")
	assert.Equal(t, []string{string(kitauth.CapRunRead), string(kitauth.CapRunExecute)}, claims.Capabilities,
		"capabilities claim 在 core Parse 后必须原样保留（丢了就等于越权闸失效）")
}

// TestLegacyServiceTokenIsRejectedByParseServiceToken 钉住 kit v0.6.0 的**升级后果**：
// 不带 `capabilities` 的老服务令牌，在服务间校验路径（`ParseServiceToken`）上被拒；
// 按 `tools/issue_service_token.go` 的新参数重签之后，同一主体恢复可用。
//
// 为什么这条必须在本仓：pin 一升，服务间调用会直接 401，而症状（「昨天还能调，今天
// 全线 401」）与「secret 轮换漏了某一个服务」一模一样。把「老令牌必拒 / 新令牌必通」
// 固化成用例，升级时先在这里红，而不是在运行栈上排查。
//
// 注意范围：本仓入站中间件走 `Parse`（宽松），所以老令牌在 core 入站**不会**立刻
// 401 —— 真正拒绝它的是用 `ParseServiceToken` 校验的对端（data / risk / analytics）。
// 本条只钉住 kit 的行为，不改变 core 入站策略。
func TestLegacyServiceTokenIsRejectedByParseServiceToken(t *testing.T) {
	const secret = "qt77-legacy-token-upgrade-secret-not-used-in-deployments"
	kitSvc := kitauth.NewTokenService(kitauth.Config{
		JWTSecret: []byte(secret),
		Issuer:    "tellurion",
	})

	legacy, err := kitSvc.IssueServiceToken("service:analysis", kitauth.ServiceRole, 30*24*time.Hour)
	require.NoError(t, err)

	_, legacyErr := kitSvc.ParseServiceToken(legacy)
	require.Error(t, legacyErr, "不带 capabilities 的老服务令牌必须被 ParseServiceToken 拒收")
	assert.ErrorIs(t, legacyErr, kitauth.ErrMissingCapabilities,
		"拒绝原因必须是「缺能力声明」，而不是签名/过期这类无关错误")

	fresh, err := kitSvc.IssueServiceTokenWithCapabilities(
		"service:analysis", kitauth.ServiceRole, 30*24*time.Hour,
		[]kitauth.Capability{kitauth.CapRunExecute},
	)
	require.NoError(t, err)

	claims, err := kitSvc.ParseServiceToken(fresh)
	require.NoError(t, err, "重签（带 capability）之后同一主体必须重新通过服务间校验")
	assert.Equal(t, []kitauth.Capability{kitauth.CapRunExecute}, claims.Capabilities)
}
