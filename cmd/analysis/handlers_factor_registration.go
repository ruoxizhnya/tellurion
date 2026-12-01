package main

// handlers_factor_registration.go —— 因子登记写入门（QT-50 ②/③ 的第 6 类
// 粗粒度动作）。
//
// 为什么需要这个端点：D24 允许 agent「因子登记」，而在此之前这条能力只有
// `cmd/data` 的挖矿 CLI 在用（`storage.SaveFactorRegistration`），wire 面上
// 没有门。agent 若绕到 data-service 或直连库，就越过了「agent→core 只走
// HTTP 粗粒度」的边界（ADR-D24 / QT-50）。
//
// 口径（与 D4 治理账本同源，不另起一套）：
//   - **四样齐全**由 `domain.FactorRegistration.Validate()` 在校验一次后
//     fail-closed 拒收（公式 / 哈希 / 登记人 / 生效日）；
//   - `version_hash` **由服务端从定义派生**（`Definition.VersionHash()`），
//     客户端不能自带哈希——自带就是让「哈希与内容不一致」有机会进库；
//   - 登记人取自 JWT（`auth.CtxUsername`），**不接受**已认证客户端自报；
//     只有鉴权关闭的本地开发态才回落到请求体的 `registrar`，且仍非空才收；
//   - 幂等：同一 `(factor_name, version_hash)` 重复登记是 no-op（由存储层
//     `ON CONFLICT DO NOTHING` 保证），客户端可安全重试；
//   - **登记产出 draft**（ADR-045 D3）：进库不等于可用。参与计算必须先经
//     生命周期迁移到 approved（带证据包与审批）/ production；本端点不提供
//     转正路径——「登记即生效」的旧语义已随 ADR-045 退役。
//
// 敏感写：管理员档（`route_policy.go` 的 Admin），因为它改变所有后续回测
// 能引用到的因子定义集合。

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"

	"github.com/ruoxizhnya/tellurion-kit/httpserver"
	"tellurion/pkg/auth"
)

import "tellurion/pkg/domain"

// factorRegistrationStore 是写入门所需的最小存储能力（*storage.PostgresStore
// 满足）。窄接口让 handler 单测不必拖真库。
type factorRegistrationStore interface {
	SaveFactorRegistration(ctx context.Context, reg domain.FactorRegistration) error
}

// FactorRegistrationHandler serves POST /api/factor/registrations.
type FactorRegistrationHandler struct {
	store  factorRegistrationStore
	auth   *auth.Service
	logger zerolog.Logger
}

// NewFactorRegistrationHandler 构造写入门。store 可为 nil（零值 ServerDeps
// 下路由照常注册，请求时 503）——与 signals / industry 等 handler 同款约束。
func NewFactorRegistrationHandler(store factorRegistrationStore, authSvc *auth.Service, logger zerolog.Logger) *FactorRegistrationHandler {
	return &FactorRegistrationHandler{
		store:  store,
		auth:   authSvc,
		logger: logger.With().Str("component", "factor_registration_handler").Logger(),
	}
}

// RegisterRoutes wires the factor-registration write door.
func (h *FactorRegistrationHandler) RegisterRoutes(router *gin.Engine) {
	router.POST("/api/factor/registrations", h.register)
}

// registerFactorRequest 是请求体：
//
//	{"definition": {...domain.FactorDefinition...}, "registrar": "local-dev",
//	 "run_identity": {"run_spec": {...}, "seed": 0, "dataset_snapshot_hash": "...",
//	                  "data_version": "...", "comparison": {"segment": "test",
//	                  "start_date": "...", "end_date": "..."}}}
//
// `registrar` 只在鉴权关闭时被采纳（见文件头）；鉴权开启时一律取 JWT 身份。
//
// `run_identity` 是可选块（B5）：给了就必须处处填满（缺项 400），不给 = 这一版
// 没绑定 run —— 读面据此如实报 `strategy_identity` 缺席，不补半截身份。
type registerFactorRequest struct {
	Definition  domain.FactorDefinition   `json:"definition"`
	Registrar   string                    `json:"registrar"`
	RunIdentity *registerRunIdentityInput `json:"run_identity"`
}

// registerRunIdentityInput 是 run 身份的登记输入。
//
// 关键纪律：**不收 `run_spec_hash`**。hash 是 run spec 的函数，客户端自带的
// hash 与 spec 对不上时证明的就不是这次 run；服务端一律从 `run_spec` 派生
// （`domain.FactorRunIdentity.BindRunSpec`）。客户端显式传该字段直接 400，
// 不静默忽略 —— 静默忽略会让「我传了 hash」变成一种错觉。
type registerRunIdentityInput struct {
	// RunSpecHash 只为**拒收**而存在：非空即 400。
	RunSpecHash string `json:"run_spec_hash"`
	// RunSpec 是这次 run 的决定性输入（与 provenance 同一份 RunSpecInput）。
	RunSpec *contracts.RunSpecInput `json:"run_spec"`
	// Seed 是显式随机源（指针：缺键 = 没给，≠ 0）。
	Seed *int64 `json:"seed"`
	// DatasetSnapshotHash / DataVersion 由数据服务签发，core 无法本地复算。
	DatasetSnapshotHash string `json:"dataset_snapshot_hash"`
	DataVersion         string `json:"data_version"`
	// Comparison 是比较窗口：段别（train / test）+ 起止。
	Comparison struct {
		Segment   string `json:"segment"`
		StartDate string `json:"start_date"`
		EndDate   string `json:"end_date"`
	} `json:"comparison"`
}

// registerFactorResponse 是成功应答（摘要，不回整份定义快照——快照在库里）。
//
// 登记产出 draft 之后，「登记成功」与「能被引用」不再是一回事。响应必须
// 把这两件事分开说清楚：当前状态、能不能参与计算、转正需要谁与什么凭证——
// 否则调用方只会看到「登记成功但用不了」。
type registerFactorResponse struct {
	Factor       cdom.FactorType           `json:"factor"`
	VersionHash  string                    `json:"version_hash"`
	Registrar    string                    `json:"registrar"`
	Status       domain.RegistrationStatus `json:"status"`
	RegisteredAt time.Time                 `json:"registered_at"`
	// Resolvable 明确回答「现在能不能被按名引用」：draft 恒为 false。
	Resolvable bool `json:"resolvable"`
	// RunIdentity 回显登记下来的 run 身份（未绑定 run 时省略键，不是空对象）。
	RunIdentity *domain.FactorRunIdentity `json:"run_identity,omitempty"`
	// NextAction 是下一步动作（走生命周期迁移到什么状态、谁能审批）。
	NextAction string `json:"next_action"`
	// RequiredEvidence 是 approved 迁移必须携带的证据种类（ADR-045 D5）。
	RequiredEvidence []string `json:"required_evidence"`
}

// draftNextAction / approvalEvidence 是「登记之后怎么办」的单一说明源。
const draftNextAction = "screened → validated → approved（海选/精验约 2 步，各自需要不同的执行人）；" +
	"approved 后无需发版即可被回测/生产按名引用。本端点不提供转正路径。"

var approvalEvidence = []string{
	"精验报告（orchestration 证据坐标）",
	"5+1 验证结果",
	"样本外（OOS）指标",
	"数据快照身份（dataset_snapshot_hash）",
	"定义/表达式 hash",
	"审批人（不得与提出人、验证人同一人，除非登记有限期例外）",
}

func (h *FactorRegistrationHandler) register(c *gin.Context) {
	if h.store == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor registration store unavailable")
		return
	}

	var req registerFactorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpserver.Fail(c, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	registrar := h.registrarOf(c, req.Registrar)
	if registrar == "" {
		httpserver.Fail(c, http.StatusBadRequest,
			"registrar missing: send it in the body only when auth is disabled (open-access dev mode)")
		return
	}

	runIdentity, err := runIdentityOf(req.RunIdentity)
	if err != nil {
		httpserver.Fail(c, http.StatusBadRequest, err.Error())
		return
	}

	reg := domain.FactorRegistration{
		Definition:   req.Definition,
		VersionHash:  req.Definition.VersionHash(),
		Registrar:    registrar,
		ProposedBy:   registrar,
		RunIdentity:  runIdentity,
		Status:       domain.RegistrationDraft,
		RegisteredAt: time.Now().UTC(),
	}
	// 先校验再落库：四样缺任一样是**客户端**问题（400），不是 500。
	if err := reg.Validate(); err != nil {
		httpserver.Fail(c, http.StatusBadRequest, err.Error())
		return
	}

	if err := h.store.SaveFactorRegistration(c.Request.Context(), reg); err != nil {
		h.logger.Error().Err(err).Str("factor", string(reg.Definition.Name)).Msg("save factor registration failed")
		httpserver.Error(c, http.StatusInternalServerError, err)
		return
	}

	h.logger.Info().
		Str("factor", string(reg.Definition.Name)).
		Str("version_hash", reg.VersionHash).
		Str("registrar", reg.Registrar).
		Msg("factor registration accepted")

	c.JSON(http.StatusOK, registerFactorResponse{
		Factor:           reg.Definition.Name,
		VersionHash:      reg.VersionHash,
		Registrar:        reg.Registrar,
		Status:           reg.Status,
		RegisteredAt:     reg.RegisteredAt,
		Resolvable:       reg.Status.Resolvable(),
		RunIdentity:      reg.RunIdentity,
		NextAction:       draftNextAction,
		RequiredEvidence: approvalEvidence,
	})
}

// runIdentityOf 把请求里的 run 身份块折成领域记录（nil = 这一版不绑定 run）。
//
// 缺项在**登记时**就拒收（400），不落成「已登记但字段空」：那种行在治理面上
// 与「有身份」长得一样，读面要么误报 present，要么只能靠再猜一次。
func runIdentityOf(in *registerRunIdentityInput) (*domain.FactorRunIdentity, error) {
	if in == nil {
		return nil, nil
	}
	if strings.TrimSpace(in.RunSpecHash) != "" {
		return nil, fmt.Errorf("run_identity.run_spec_hash 不接受外部传入（%s）：它必须由 run 自己的 spec 派生", in.RunSpecHash)
	}
	if in.RunSpec == nil {
		return nil, fmt.Errorf("run_identity.run_spec missing：run_spec_hash 由 spec 派生，没有 spec 就没有身份")
	}
	identity := &domain.FactorRunIdentity{
		DatasetSnapshotHash: strings.TrimSpace(in.DatasetSnapshotHash),
		DataVersion:         strings.TrimSpace(in.DataVersion),
		Comparison: domain.RegistrationComparison{
			Segment:   domain.RegistrationSegment(strings.TrimSpace(in.Comparison.Segment)),
			StartDate: strings.TrimSpace(in.Comparison.StartDate),
			EndDate:   strings.TrimSpace(in.Comparison.EndDate),
		},
	}
	if err := identity.BindRunSpec(*in.RunSpec, in.Seed); err != nil {
		return nil, err
	}
	return identity, nil
}

// registrarOf 解析登记人：鉴权开启时**只信 JWT**；关闭时才采纳请求体，
// 且仍要求非空（匿名登记一律拒收）。
func (h *FactorRegistrationHandler) registrarOf(c *gin.Context, bodyRegistrar string) string {
	if h.auth != nil && h.auth.Enabled() {
		if username := strings.TrimSpace(c.GetString(auth.CtxUsername)); username != "" {
			return username
		}
		return ""
	}
	return strings.TrimSpace(bodyRegistrar)
}
