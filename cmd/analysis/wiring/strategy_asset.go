package wiring

// strategy_asset.go —— QT-32 K11：AI 产物的回测入口闸门。
//
// 修的是什么：`strategy_ref` 非空的 run 今天可以直接进引擎 —— 资产服务里
// 一个 `built` / `validated` 甚至 `rejected` 的版本，只要调用方写对 id，
// 就能拿到一条「看起来完全正常」的回测结果。本文件把「非空 strategy_ref
// 必须先过人工 promote 且留痕」做成回测入口的前置检查：
//
//  1. `GET {asset}/api/strategies/{id}/resolve?ref=` → 审批态与两个 hash；
//  2. `GET {asset}/api/strategies/{id}/promotions?version_hash=` → 审批留痕；
//  3. `status != promoted` 或缺一条 `outcome=promoted` 的同 artifact 审计 ⇒ 拒绝。
//
// 空 `strategy_ref` 的内置策略路径**逐字节不变**（不解析、不联网）。
//
// 配置（`strategy_asset.*`）：
//   - `resolve_enabled`：显式开关。false = 本部署不接资产服务 ⇒ 非空
//     `strategy_ref` 一律拒绝（fail-closed），内置策略不受影响。
//   - `resolve_url`：资产服务基址（`tellurion-strategy` 默认 :8090）。
//   - `resolve_token`：服务间凭证（Bearer）。读面今天端口隔离、不校验；
//     预留以便网关统一鉴权。
//   - `resolve_timeout`：单次调用超时，缺省 10s。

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
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/spf13/viper"

	"tellurion/pkg/backtest"
)

const (
	// strategyAssetPromotedStatus 是唯一放行的审批态（冻结枚举值）。
	strategyAssetPromotedStatus = "promoted"
	// strategyAssetCarrierWASM 是唯一需要 core 取回字节的载体（dsl / builtin
	// 由运行时按名字解析，没有制品）。
	strategyAssetCarrierWASM = "wasm"

	defaultStrategyAssetTimeout = 10 * time.Second
	strategyAssetMaxBody        = 1 << 20 // 1 MiB：元数据 / 审计行不该比这更大
	// strategyAssetMaxArtifact 是单个 wasm 制品的取件上限（64 MiB）。
	// 制品会跨整个 run 生命周期常驻内存，没有上限的取件等于让资产服务
	// 单方面决定引擎的常驻内存。
	strategyAssetMaxArtifact = 64 << 20
)

// GateError 是资产闸的拒绝原因。带 HTTP 状态是为了让 analysis 入口原样映射
// （400 引用形状 / 404 资产不存在 / 409 未过审批 / 502 资产服务异常 / 503 未配置）。
type GateError struct {
	Status  int
	Code    string
	Message string
}

func (e *GateError) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

// StrategyAssetGate 是资产服务的只读客户端（resolve + promotions）。
type StrategyAssetGate struct {
	baseURL string
	token   string
	client  *http.Client
}

// NewStrategyAssetGate 构造闸门。baseURL 只允许 http/https。
func NewStrategyAssetGate(baseURL, token string, timeout time.Duration) (*StrategyAssetGate, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("strategy asset gate: invalid base URL %q (want http(s)://host[:port])", baseURL)
	}
	if timeout <= 0 {
		timeout = defaultStrategyAssetTimeout
	}
	return &StrategyAssetGate{
		baseURL: base,
		token:   strings.TrimSpace(token),
		client:  &http.Client{Timeout: timeout},
	}, nil
}

// StrategyAssetResolution 是 resolve 的完整读侧视图：过闸所需的身份，加上
// 取件所需的元数据（载体 / abi / scope / toolchain）。
//
// 导出的理由：HTTP 层要拿它去 FetchWASMArtifact，而闸门已经请求过一次
// resolve —— 让调用方再解析一次就是把「同一个结论」请求两遍。
type StrategyAssetResolution struct {
	StrategyID   string `json:"strategy_id"`
	VersionHash  string `json:"version_hash"`
	ArtifactHash string `json:"artifact_hash"`
	Carrier      string `json:"carrier"`
	ABIVersion   string `json:"abi_version"`
	Scope        string `json:"scope"`
	Entry        string `json:"entry"`
	Toolchain    string `json:"toolchain"`
	SizeBytes    int64  `json:"size_bytes"`
	Status       string `json:"status"`
}

type strategyPromotionEvent struct {
	StrategyID   string    `json:"strategy_id"`
	VersionHash  string    `json:"version_hash"`
	ArtifactHash string    `json:"artifact_hash"`
	Actor        string    `json:"actor"`
	Outcome      string    `json:"outcome"`
	DecidedAt    time.Time `json:"decided_at"`
}

// LoadStrategyAssetGate 从配置装配闸门。
//
// `resolve_enabled=false` 返回 (nil, nil)：调用方把它当成「本部署未接入资产
// 服务」，非空 strategy_ref 在 CheckStrategyRef 里被拒（503），而不是放行。
func LoadStrategyAssetGate(v *viper.Viper, logger zerolog.Logger) (*StrategyAssetGate, error) {
	if v == nil || !v.GetBool("strategy_asset.resolve_enabled") {
		logger.Warn().
			Bool("strategy_asset_resolve_enabled", false).
			Msg("strategy asset gate is NOT enabled — runs carrying a non-empty strategy_ref will be rejected (fail-closed); " +
				"builtin strategies are unaffected")
		return nil, nil
	}
	base := strings.TrimSpace(v.GetString("strategy_asset.resolve_url"))
	if base == "" {
		return nil, fmt.Errorf("strategy_asset.resolve_enabled=true 但 strategy_asset.resolve_url 为空" +
			"（tellurion-strategy 的默认地址是 http://localhost:8090）")
	}
	timeout := v.GetDuration("strategy_asset.resolve_timeout")
	if timeout <= 0 {
		timeout = defaultStrategyAssetTimeout
	}
	gate, err := NewStrategyAssetGate(base, v.GetString("strategy_asset.resolve_token"), timeout)
	if err != nil {
		return nil, err
	}
	logger.Info().
		Str("endpoint", base).
		Msg("strategy asset gate enabled (non-empty strategy_ref must be promoted + audited)")
	return gate, nil
}

// CheckStrategyRef 是入口唯一调用点：空引用直接放行；非空引用必须过闸。
//
// 返回的 identity 交给 `backtest.WithStrategyAssetIdentity` 放进 ctx，
// 让 provenance 记下资产服务签发的 version_hash / artifact_hash。
//
// 只需要身份（读了就走的调用方，如 cmd/worker 的异步路径）用这个；
// 还要接着取 wasm 制品的用 CheckStrategyRefResolved。
func CheckStrategyRef(ctx context.Context, gate *StrategyAssetGate, rawRef string) (*backtest.StrategyAssetIdentity, error) {
	identity, _, err := CheckStrategyRefResolved(ctx, gate, rawRef)
	return identity, err
}

// CheckStrategyRefResolved 与 CheckStrategyRef 同口径，但把 resolve 的完整
// 视图一并返回，供 FetchWASMArtifact 直接用（不再请求第二次 resolve）。
func CheckStrategyRefResolved(
	ctx context.Context, gate *StrategyAssetGate, rawRef string,
) (*backtest.StrategyAssetIdentity, StrategyAssetResolution, error) {
	ref := strings.TrimSpace(rawRef)
	if ref == "" {
		return nil, StrategyAssetResolution{}, nil
	}
	if gate == nil {
		return nil, StrategyAssetResolution{}, &GateError{
			Status:  http.StatusServiceUnavailable,
			Code:    "strategy_asset_not_configured",
			Message: "a non-empty strategy_ref requires the strategy asset service (strategy_asset.resolve_url is not configured)",
		}
	}
	return gate.GateResolved(ctx, ref)
}

// Gate 解析并校验一个非空 strategy_ref（只要身份）。
func (g *StrategyAssetGate) Gate(ctx context.Context, rawRef string) (*backtest.StrategyAssetIdentity, error) {
	identity, _, err := g.GateResolved(ctx, rawRef)
	return identity, err
}

// GateResolved 解析并校验一个非空 strategy_ref，同时返回 resolve 视图。
func (g *StrategyAssetGate) GateResolved(
	ctx context.Context, rawRef string,
) (*backtest.StrategyAssetIdentity, StrategyAssetResolution, error) {
	ref, err := contracts.ParseStrategyRef(rawRef)
	if err != nil {
		return nil, StrategyAssetResolution{}, &GateError{Status: http.StatusBadRequest, Code: "strategy_ref_malformed", Message: err.Error()}
	}

	query := "latest"
	if !ref.IsLatest() {
		query = ref.Hash
	}
	resolved, err := g.resolve(ctx, ref.ID, query)
	if err != nil {
		return nil, StrategyAssetResolution{}, err
	}
	if resolved.StrategyID != ref.ID {
		return nil, StrategyAssetResolution{}, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_resolve_mismatch",
			Message: fmt.Sprintf("asset service resolved %q for requested id %q", resolved.StrategyID, ref.ID),
		}
	}
	if !isLowerHex64(resolved.ArtifactHash) || !isLowerHex64(resolved.VersionHash) {
		return nil, StrategyAssetResolution{}, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_resolve_malformed",
			Message: fmt.Sprintf("asset service returned version_hash=%q artifact_hash=%q (want 64 lowercase hex)", resolved.VersionHash, resolved.ArtifactHash),
		}
	}
	if resolved.Status != strategyAssetPromotedStatus {
		return nil, StrategyAssetResolution{}, &GateError{
			Status: http.StatusConflict,
			Code:   "strategy_not_promoted",
			Message: fmt.Sprintf("strategy %s version %s artifact %s is %q, want promoted",
				resolved.StrategyID, resolved.VersionHash, resolved.ArtifactHash, resolved.Status),
		}
	}

	// 状态位必须与留痕互相自证：没有 promote 审计行的 promoted 行仍然拒绝
	// （审批人 / 时间 / 结论是 QT-32 ③ 的硬要求，不是一个布尔位能替代的）。
	if err := g.requirePromotionAudit(ctx, ref.ID, resolved); err != nil {
		return nil, StrategyAssetResolution{}, err
	}

	return &backtest.StrategyAssetIdentity{
		RefInput:     rawRef,
		StrategyID:   resolved.StrategyID,
		VersionHash:  resolved.VersionHash,
		ArtifactHash: resolved.ArtifactHash,
	}, resolved, nil
}

func (g *StrategyAssetGate) requirePromotionAudit(ctx context.Context, strategyID string, resolved StrategyAssetResolution) error {
	endpoint := fmt.Sprintf("%s/api/strategies/%s/promotions?version_hash=%s",
		g.baseURL, url.PathEscape(strategyID), url.QueryEscape(resolved.VersionHash))
	body, status, err := g.get(ctx, endpoint)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_promotion_audit_unavailable",
			Message: fmt.Sprintf("promotion audit read failed: status %d: %s", status, errorDetail(body)),
		}
	}
	var events []strategyPromotionEvent
	if err := json.Unmarshal(body, &events); err != nil {
		return &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_promotion_audit_malformed",
			Message: fmt.Sprintf("promotion audit read: decode response: %v", err),
		}
	}
	for _, ev := range events {
		if ev.Outcome != strategyAssetPromotedStatus {
			continue
		}
		if ev.VersionHash != resolved.VersionHash || ev.ArtifactHash != resolved.ArtifactHash {
			continue
		}
		if strings.TrimSpace(ev.Actor) == "" || ev.DecidedAt.IsZero() {
			break // 半截留痕不算账
		}
		return nil
	}
	return &GateError{
		Status: http.StatusConflict,
		Code:   "strategy_promotion_audit_missing",
		Message: fmt.Sprintf("strategy %s version %s artifact %s has no promote audit trail (actor/decided_at)",
			resolved.StrategyID, resolved.VersionHash, resolved.ArtifactHash),
	}
}

func (g *StrategyAssetGate) resolve(ctx context.Context, strategyID, ref string) (StrategyAssetResolution, error) {
	endpoint := fmt.Sprintf("%s/api/strategies/%s/resolve?ref=%s",
		g.baseURL, url.PathEscape(strategyID), url.QueryEscape(ref))
	body, status, err := g.get(ctx, endpoint)
	if err != nil {
		return StrategyAssetResolution{}, err
	}
	if status != http.StatusOK {
		code := "strategy_resolve_failed"
		httpStatus := http.StatusBadGateway
		if status == http.StatusNotFound {
			code = "strategy_not_found"
			httpStatus = http.StatusNotFound
		}
		return StrategyAssetResolution{}, &GateError{
			Status:  httpStatus,
			Code:    code,
			Message: fmt.Sprintf("resolve %s/%s failed: status %d: %s", strategyID, ref, status, errorDetail(body)),
		}
	}
	var out StrategyAssetResolution
	if err := json.Unmarshal(body, &out); err != nil {
		return StrategyAssetResolution{}, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_resolve_malformed",
			Message: fmt.Sprintf("resolve response: %v", err),
		}
	}
	return out, nil
}

// FetchWASMArtifact 在过闸后取回 wasm 制品；非 wasm 载体返回 (nil, nil)。
//
// 取件是**请求级**的：制品随 ctx 进引擎（backtest.WithWASMArtifact），
// 不写引擎级映射，也不在本层缓存（重复 run 重新取件 —— 缓存涉及内存预算
// 与淘汰策略，另立单）。
//
// 全部失败都是 fail-closed 的 GateError：
//   - 载体 / 工具链 / hash / Content-Type / 大小 / abi_version / scope 任一
//     不自洽 ⇒ 502（资产服务给了不可执行的记录）；
//   - 网络不可达 ⇒ 503（与元数据读取同口径）。
//
// 返回的制品**不带 Name**：由调用方按本次请求的策略名填（引擎入口会再校验
// 一次名字，双保险）。
func (g *StrategyAssetGate) FetchWASMArtifact(
	ctx context.Context, id backtest.StrategyAssetIdentity, resolved StrategyAssetResolution,
) (*backtest.WASMArtifact, error) {
	if resolved.Carrier != strategyAssetCarrierWASM {
		return nil, nil
	}
	if resolved.ArtifactHash != id.ArtifactHash {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_mismatch",
			Message: fmt.Sprintf("resolve artifact_hash %s != gate identity %s", resolved.ArtifactHash, id.ArtifactHash),
		}
	}
	toolchain := strings.TrimSpace(resolved.Toolchain)
	if toolchain == "" {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_unavailable",
			Message: "resolve returned no toolchain for a wasm artifact; cannot address the artifact endpoint",
		}
	}
	abi, err := contracts.HostAbiVersionFromName(strings.TrimSpace(resolved.ABIVersion))
	if err != nil {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_abi_invalid",
			Message: fmt.Sprintf("resolve abi_version: %v", err),
		}
	}
	scope, err := contracts.ResolveScope(abi, contracts.StrategyScope(strings.TrimSpace(resolved.Scope)))
	if err != nil {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_scope_invalid",
			Message: fmt.Sprintf("resolve scope: %v", err),
		}
	}

	endpoint := fmt.Sprintf("%s/api/strategies/%s/versions/%s/artifact?toolchain=%s",
		g.baseURL, url.PathEscape(id.StrategyID), url.PathEscape(id.VersionHash), url.QueryEscape(toolchain))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, &GateError{Status: http.StatusBadGateway, Code: "strategy_asset_request_failed", Message: err.Error()}
	}
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, &GateError{
			Status:  http.StatusServiceUnavailable,
			Code:    "strategy_asset_unavailable",
			Message: fmt.Sprintf("GET %s: %v", endpoint, err),
		}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_fetch_failed",
			Message: fmt.Sprintf("GET %s: status %d", endpoint, resp.StatusCode),
		}
	}
	if resp.ContentLength > strategyAssetMaxArtifact {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_too_large",
			Message: fmt.Sprintf("artifact content-length %d exceeds the %d byte limit", resp.ContentLength, strategyAssetMaxArtifact),
		}
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/wasm" && contentType != "application/octet-stream" {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_content_type",
			Message: fmt.Sprintf("artifact content-type %q, want application/wasm or application/octet-stream", contentType),
		}
	}
	// hash 以资产服务回写的响应头为准（下载端点的 ETag/X-Artifact-Hash）。
	// 不符 = 取到的不是过闸时审批的那份制品，宁可拒也不能跑。
	if got := strings.TrimSpace(resp.Header.Get("X-Artifact-Hash")); got != id.ArtifactHash {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_hash_mismatch",
			Message: fmt.Sprintf("artifact X-Artifact-Hash %q != gated artifact_hash %q", got, id.ArtifactHash),
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, strategyAssetMaxArtifact+1))
	if err != nil {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_asset_read_failed",
			Message: fmt.Sprintf("GET %s: read artifact: %v", endpoint, err),
		}
	}
	if int64(len(body)) > strategyAssetMaxArtifact {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_too_large",
			Message: fmt.Sprintf("artifact body exceeds the %d byte limit", strategyAssetMaxArtifact),
		}
	}
	if len(body) == 0 {
		return nil, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_artifact_empty",
			Message: "artifact endpoint returned an empty body",
		}
	}
	return &backtest.WASMArtifact{Bytes: body, ABI: abi, Scope: scope}, nil
}

func (g *StrategyAssetGate) get(ctx context.Context, endpoint string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, &GateError{Status: http.StatusBadGateway, Code: "strategy_asset_request_failed", Message: err.Error()}
	}
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, 0, &GateError{
			Status:  http.StatusServiceUnavailable,
			Code:    "strategy_asset_unavailable",
			Message: fmt.Sprintf("GET %s: %v", endpoint, err),
		}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, strategyAssetMaxBody))
	if err != nil {
		return nil, 0, &GateError{
			Status:  http.StatusBadGateway,
			Code:    "strategy_asset_read_failed",
			Message: fmt.Sprintf("GET %s: read response: %v", endpoint, err),
		}
	}
	return body, resp.StatusCode, nil
}

// isLowerHex64 判断是否是 64 位小写 hex（与 contracts.ParseStrategyRef 同口径）。
func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return false
	}
	return true
}
