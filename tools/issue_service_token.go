//go:build ignore
// +build ignore

// issue_service_token 是 QT-77 的**唯一签发入口**：调用 tellurion-kit 的
// `TokenService.IssueServiceTokenWithCapabilities`，不自己拼 JWT、不自己定 claim 形状。
//
// 用法（secret 只从 env 读；不进 argv、不进日志、不出现在退出码里）：
//
//	JWT_SECRET=... go run tools/issue_service_token.go -sub service:analysis \
//	  -capabilities run:execute,data:read -ttl 720h
//
// stdout 只输出 token 本身（方便 `$(...)` 捕获）；其余信息一律走 stderr。
// 签发失败以退出码 2 结束，且不会回显 secret。
//
// V-02.P1（2026-12-01）：kit 的服务令牌现在必须声明 capabilities，`ParseServiceToken`
// 对无声明/空声明/越权一律拒绝。本工具因此**改用它**并要求 `-capabilities` 显式给出
// ——不给能力就签不出令牌，而不是签一个必然 401 的令牌让别人去猜。
//
// 为什么 subject 必须是 `service:<repo>`：裁-17 把服务身份定死成这个前缀，
// kit 的 middleware / httpadapter 只对 `role=service` 豁免「数字 subject」
// 校验；签一个 `service:` 之外的主体却仍是 service 角色，等于绕开那道豁免的
// 命名前提。这里当场拒绝，而不是签出来让别人 401。
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	kitauth "github.com/ruoxizhnya/tellurion-kit/auth"
)

func main() {
	sub := flag.String("sub", "", "服务主体，必须是 service:<repo>（例：service:analysis）")
	caps := flag.String("capabilities", "", "逗号分隔的能力声明（必填，白名单见 kit auth.KnownCapabilities()，例：run:execute,data:read）")
	ttl := flag.Duration("ttl", 30*24*time.Hour, "有效期（部署口径：服务 token 30 天，见 deploy/README.md）")
	secretEnv := flag.String("secret-env", "JWT_SECRET", "存放共享 JWT secret 的环境变量名")
	issuer := flag.String("issuer", "tellurion", "iss（签发方）")
	flag.Parse()

	subject := strings.TrimSpace(*sub)
	if !strings.HasPrefix(subject, "service:") || strings.TrimSpace(strings.TrimPrefix(subject, "service:")) == "" {
		fail("-sub 必须是 service:<repo>，收到 %q", *sub)
	}
	capabilities, err := parseCapabilities(*caps)
	if err != nil {
		fail("%v", err)
	}
	if *ttl <= 0 {
		fail("-ttl 必须为正，收到 %s", *ttl)
	}
	secret := strings.TrimSpace(os.Getenv(*secretEnv))
	if secret == "" {
		// 明确点名变量名，但不打印任何值；也不回落到配置文件 —— 签发是运维动作，
		// 不允许「碰巧读了某个 yaml」这种来源。
		fail("环境变量 %s 为空：签发必须显式注入共享 JWT secret", *secretEnv)
	}

	svc := kitauth.NewTokenService(kitauth.Config{
		JWTSecret: []byte(secret),
		Issuer:    *issuer,
	})
	token, err := svc.IssueServiceTokenWithCapabilities(subject, kitauth.ServiceRole, *ttl, capabilities)
	if err != nil {
		fail("签发失败: %v", err)
	}

	fmt.Fprintf(os.Stderr, "issued sub=%s role=%s capabilities=%v ttl=%s iss=%s (secret from %s)\n",
		subject, kitauth.ServiceRole, capabilities, ttl.String(), *issuer, *secretEnv)
	fmt.Println(token)
}

// parseCapabilities 把 `-capabilities` 解析成 kit 的能力闭集。
//
// 空串 ⇒ 明确报错（而不是交给 kit 报「不允许空集合」——运维要看的是
// 「这个参数没给」，不是「白名单里没有空字符串」）。去重但保持给出顺序，
// 让 token 的线形状与运维输入可对读。
func parseCapabilities(raw string) ([]kitauth.Capability, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("-capabilities 必填：服务令牌必须声明能力（白名单：%v）", kitauth.KnownCapabilities())
	}
	seen := make(map[kitauth.Capability]bool, 4)
	out := make([]kitauth.Capability, 0, 4)
	for _, part := range strings.Split(trimmed, ",") {
		c := kitauth.Capability(strings.TrimSpace(part))
		if c == "" {
			return nil, fmt.Errorf("-capabilities 含空项（收到 %q）", raw)
		}
		if !c.Valid() {
			return nil, fmt.Errorf("未知能力 %q（白名单：%v）", c, kitauth.KnownCapabilities())
		}
		if seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out, nil
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "issue_service_token: "+format+"\n", args...)
	os.Exit(2)
}
