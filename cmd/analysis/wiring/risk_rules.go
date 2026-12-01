package wiring

// risk_rules.go —— QT-66 的 risk 规则快照取数接线（裁-10 / 裁-11）。
//
// 修的是什么：`quant.run_provenance.risk_rules_hash` 在 QT-63 之后仍恒写空串
// （`pkg/backtest/provenance.go`），「同 hash 不同结果」的最后一列没有兑现。
// 本文件把「按 run 取一次 hash」做成 provider：
//
//  1. `HTTPRiskRulesProvider` —— run 提交时调 risk 仓的
//     `POST /api/risk/resolve`；run_spec 钉了 hash 就按锁定 hash 解析，
//     否则 `{"ruleset":"latest"}`。core 不按规则文件重算（第二真相）。
//  2. `AttachRiskRulesFromConfig` —— 主引擎（`StrategyRuntimeModule.Init`）与
//     walk-forward 的窗口引擎（`cmd/analysis` 的 newEngine 工厂）都经这
//     **同一个装配函数**接线；漏一处的路径会退回「恒空串」而没人发现。
//
// 配置（`risk_service.*`）：
//   - `resolve_enabled`：显式开关。false = 不接取数口 —— **每个要写 provenance
//     的 run 都会以 `risk_rules_unavailable` 失败**，不再接受空串（E-V44-3）。
//     同一开关仍决定进程内 RiskManager 的限额来源（false ⇒ 内置常量）。
//   - `resolve_url`：risk 服务基址（必填；`risk_service.url` 已随
//     CORE-RISK-REMOTE-FALLBACK-DEAD 删除，不存在可回落对象）。
//   - `resolve_token`：服务间凭证（Bearer）。risk 开 secret 后必填，否则 401。
//   - `resolve_timeout`：单次 resolve 超时，缺省 10s。
//
// 配置了但取不到（no_approved_rules / snapshot_not_found / 5xx / 超时）
// 一律失败 —— 引擎侧转成 `ErrRiskRulesUnavailable`，run = failed。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"

	"tellurion/pkg/backtest"
	"tellurion/pkg/risk"
)

const (
	// riskResolvePath 是 risk 仓的规则集引用解析端点（X3b）。
	riskResolvePath = "/api/risk/resolve"

	defaultRiskRulesResolveTimeout = 10 * time.Second
	riskResolveMaxBody             = 1 << 20 // 1 MiB：快照元数据不该比这更大
)

// HTTPRiskRulesProvider 是 `backtest.RiskRulesProvider` 的 HTTP 实现。
type HTTPRiskRulesProvider struct {
	endpoint string
	token    string
	client   *http.Client
}

// NewHTTPRiskRulesProvider 构造 provider（不带凭证）。baseURL 只允许 http/https。
func NewHTTPRiskRulesProvider(baseURL string, timeout time.Duration) (*HTTPRiskRulesProvider, error) {
	return NewHTTPRiskRulesProviderWithToken(baseURL, "", timeout)
}

// NewHTTPRiskRulesProviderWithToken 构造带 `Authorization: Bearer` 的 provider。
//
// 为什么必须有：risk 仓的 `POST /api/risk/resolve` 在 policy 表里是
// trader|admin（auth.go 的 requireAuth 一律 fail-closed）。risk 一旦配了
// secret，不带凭证的调用恒 401 ⇒ 裁-11 口径下每个 run 直接 failed。
// token 为空时不发头（回环 + 无 secret 的本地开发仍免密）。
func NewHTTPRiskRulesProviderWithToken(baseURL, token string, timeout time.Duration) (*HTTPRiskRulesProvider, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("risk resolve: invalid base URL %q (want http(s)://host[:port])", baseURL)
	}
	if timeout <= 0 {
		timeout = defaultRiskRulesResolveTimeout
	}
	return &HTTPRiskRulesProvider{
		endpoint: base + riskResolvePath,
		token:    strings.TrimSpace(token),
		client:   &http.Client{Timeout: timeout},
	}, nil
}

type riskResolveRequest struct {
	Hash    string `json:"hash,omitempty"`
	Ruleset string `json:"ruleset,omitempty"`
}

type riskResolveResponse struct {
	RiskRulesHash string          `json:"risk_rules_hash"`
	Snapshot      json.RawMessage `json:"snapshot"`
}

type riskResolveError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// ResolveRiskRulesHash 实现 backtest.RiskRulesProvider。
//
// 钉 hash 与 latest 二选一，形态与 risk 仓 `rule.ResolveRequest` 一致；
// 响应里的 hash 必须是 64 位小写 hex（risk 的 DDL CHECK 同口径），
// 形状不符即失败 —— 不做「拿一个像 hash 的串顶上」。
func (p *HTTPRiskRulesProvider) ResolveRiskRulesHash(ctx context.Context, pinnedHash string) (string, error) {
	req := riskResolveRequest{Ruleset: "latest"}
	if pin := strings.TrimSpace(pinnedHash); pin != "" {
		req = riskResolveRequest{Hash: pin}
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("risk resolve: marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, strings.NewReader(string(payload)))
	if err != nil {
		return "", fmt.Errorf("risk resolve: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.token)
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("risk resolve: POST %s: %w", p.endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, riskResolveMaxBody))
	if err != nil {
		return "", fmt.Errorf("risk resolve: read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", riskResolveStatusError(p.endpoint, resp.StatusCode, body)
	}

	var out riskResolveResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("risk resolve: decode response: %w", err)
	}
	if !isRiskRulesHash(out.RiskRulesHash) {
		return "", fmt.Errorf("risk resolve: response risk_rules_hash %q is not 64 lowercase hex", out.RiskRulesHash)
	}
	return out.RiskRulesHash, nil
}

// riskResolveStatusError 把非 200 响应折成错误。401 / 503 是「risk 没配鉴权或
// 凭证不匹配」的典型信号：文案必须直接给出两条可操作出路，否则装配期只会看到
// 一次莫名其妙的启动失败。行为不变，只把「怎么办」写进错误。
func riskResolveStatusError(endpoint string, status int, body []byte) error {
	err := fmt.Errorf("risk resolve: POST %s: status %d: %s", endpoint, status, errorDetail(body))
	if status == http.StatusUnauthorized || status == http.StatusServiceUnavailable {
		return fmt.Errorf("%w — tellurion-risk 未启用鉴权或凭证不匹配。两条出路（二选一）："+
			"(1) 给 tellurion-risk 配 JWT_SECRET，并用同一 secret 签发 service token 注入 "+
			"risk_service.resolve_token（env RISK_SERVICE_RESOLVE_TOKEN）；"+
			"(2) 让 tellurion-risk 在回环/回环发布态启动并显式声明 "+
			"AUTH_INSECURE_EXPOSURE=loopback-published", err)
	}
	return err
}

// errorDetail 把 risk 的错误体折成「code: message」，没有 code 就回原文。
func errorDetail(body []byte) string {
	var e riskResolveError
	if err := json.Unmarshal(body, &e); err == nil && e.Code != "" {
		return strings.TrimSpace(e.Code + ": " + e.Error)
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		return "(empty body)"
	}
	return text
}

// isRiskRulesHash 与 risk 仓 `rule_snapshots.risk_rules_hash` 的 CHECK 同口径。
func isRiskRulesHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ResolvePolicySnapshot 取「latest」快照的**完整 canonical JSON** 与 hash。
//
// SVC-CORE-RISK-RETIRE（2026-11-09）：限额真相源从 risk_manager.* 迁到快照。
// 与 `ResolveRiskRulesHash` 打同一个端点；差别只在本方法要求响应里带 snapshot
// 且 hash 通过 64-hex 形状检查。解析与内容寻址校验交给
// `pkg/risk.PolicyFromSnapshot`（contracts/risk 的 Verify 重新 derive）。
func (p *HTTPRiskRulesProvider) ResolvePolicySnapshot(ctx context.Context) (string, []byte, error) {
	payload, err := json.Marshal(riskResolveRequest{Ruleset: "latest"})
	if err != nil {
		return "", nil, fmt.Errorf("risk resolve: marshal request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, strings.NewReader(string(payload)))
	if err != nil {
		return "", nil, fmt.Errorf("risk resolve: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.token)
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return "", nil, fmt.Errorf("risk resolve: POST %s: %w", p.endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, riskResolveMaxBody))
	if err != nil {
		return "", nil, fmt.Errorf("risk resolve: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", nil, riskResolveStatusError(p.endpoint, resp.StatusCode, body)
	}

	var out riskResolveResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return "", nil, fmt.Errorf("risk resolve: decode response: %w", err)
	}
	if !isRiskRulesHash(out.RiskRulesHash) {
		return "", nil, fmt.Errorf("risk resolve: response risk_rules_hash %q is not 64 lowercase hex", out.RiskRulesHash)
	}
	if len(out.Snapshot) == 0 || string(out.Snapshot) == "null" {
		return "", nil, fmt.Errorf("risk resolve: response for %s has no snapshot", out.RiskRulesHash)
	}
	return out.RiskRulesHash, out.Snapshot, nil
}

// LoadRiskPolicy 是 analysis 进程的限额装配入口（SVC-CORE-RISK-RETIRE）。
//
// `risk_service.resolve_enabled=false` = 本部署未接入 risk 服务：返回
// `risk.BuiltinPolicy()`（代码常量），并打 `risk_policy_source=builtin_default`
// 警告；true 但取不到快照 ⇒ 返回 error，由调用方 fail-fast（不拿默认限额顶上）。
func LoadRiskPolicy(v *viper.Viper, logger zerolog.Logger) (risk.Policy, error) {
	if v == nil || !v.GetBool("risk_service.resolve_enabled") {
		logger.Warn().
			Str("risk_policy_source", "builtin_default").
			Msg("risk limits are NOT loaded from tellurion-risk (resolve_enabled=false) — using built-in defaults; " +
				"this deployment cannot claim snapshot-derived limits")
		return risk.BuiltinPolicy(), nil
	}

	base := strings.TrimSpace(v.GetString("risk_service.resolve_url"))
	if base == "" {
		return risk.Policy{}, fmt.Errorf("risk_service.resolve_enabled=true 但 risk_service.resolve_url 为空" +
			"（tellurion-risk 的默认地址是 http://localhost:8089；risk_service.url 已删除，不存在回落）")
	}
	timeout := v.GetDuration("risk_service.resolve_timeout")
	if timeout <= 0 {
		timeout = defaultRiskRulesResolveTimeout
	}

	provider, err := NewHTTPRiskRulesProviderWithToken(base, v.GetString("risk_service.resolve_token"), timeout)
	if err != nil {
		return risk.Policy{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	hash, snapshot, err := provider.ResolvePolicySnapshot(ctx)
	if err != nil {
		return risk.Policy{}, fmt.Errorf("risk policy: cannot load limits from %s: %w", base+riskResolvePath, err)
	}
	policy, err := risk.PolicyFromSnapshot(snapshot)
	if err != nil {
		return risk.Policy{}, err
	}
	if policy.RiskRulesHash != hash {
		return risk.Policy{}, fmt.Errorf("risk policy: resolve hash %s != snapshot hash %s", hash, policy.RiskRulesHash)
	}

	logger.Info().
		Str("risk_policy_source", policy.Source).
		Str("risk_rules_hash", hash).
		Str("scope", string(policy.Scope)).
		Str("endpoint", base+riskResolvePath).
		Msg("risk limits loaded from tellurion-risk snapshot (SVC-CORE-RISK-RETIRE)")
	return policy, nil
}

// AttachRiskRulesFromConfig 是 QT-66 的唯一装配函数（主引擎与窗口引擎共用）。
//
// 返回 error 的只有「显式启用但配置不合法」：把坏配置推迟到第一次 run
// 才暴露，等于让整批回测在提交时集体失败。
func AttachRiskRulesFromConfig(eng *backtest.Engine, v *viper.Viper, logger zerolog.Logger) error {
	if eng == nil {
		return nil
	}
	if v == nil || !v.GetBool("risk_service.resolve_enabled") {
		// 不接取数口 = 本次部署无法回答「这个 run 用哪套规则」。这类 run 现在
		// 会在提交时以 `risk_rules_unavailable` 失败；日志必须把后果说全，
		// 否则运维会把「provenance 少一列」当成小事（E-V44-3）。
		logger.Error().
			Str("risk_rules_status", "not_attached").
			Msg("risk rules resolve is not configured — every run that writes provenance will FAIL with " +
				"risk_rules_unavailable (empty risk_rules_hash is no longer accepted; E-V44-3)")
		eng.SetRiskRulesProvider(nil)
		return nil
	}

	base := strings.TrimSpace(v.GetString("risk_service.resolve_url"))
	if base == "" {
		// 不回落：`risk_service.url` 已随 CORE-RISK-REMOTE-FALLBACK-DEAD 删除
		// （它曾是 engine 的死回落，指向 analysis 自己的 :8085，没有
		// `/api/risk/resolve`）。宁可装配期直接拒，也不把「少配一项」变成
		// 「每个 run 都 404 → failed」、且失败点推迟到提交时才出现。
		return fmt.Errorf("risk_service.resolve_enabled=true 但 risk_service.resolve_url 为空" +
			"（tellurion-risk 的默认地址是 http://localhost:8089；risk_service.url 已删除，不存在回落）")
	}
	timeout := v.GetDuration("risk_service.resolve_timeout")
	if timeout <= 0 {
		timeout = defaultRiskRulesResolveTimeout
	}

	provider, err := NewHTTPRiskRulesProviderWithToken(base, v.GetString("risk_service.resolve_token"), timeout)
	if err != nil {
		return err
	}
	eng.SetRiskRulesProvider(provider)
	logger.Info().
		Str("endpoint", base+riskResolvePath).
		Dur("timeout", timeout).
		Bool("with_token", strings.TrimSpace(v.GetString("risk_service.resolve_token")) != "").
		Msg("risk rules resolve provider attached (QT-66)")
	return nil
}
