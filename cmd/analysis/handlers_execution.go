package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	apperrors "github.com/ruoxizhnya/tellurion-kit/errors"
	"tellurion/pkg/auth"
	"tellurion/pkg/risk"
	"tellurion/pkg/trading"
)

import "tellurion/pkg/domain"

// P1-15 (Sprint 6, ODR-021): execution service merged into analysis
// service. The endpoints below mirror the original
// cmd/execution/main.go routes (HTTP method, path, request body,
// response shape) so existing clients only need to retarget at
// `analysis-service:8085/api/execution/*` instead of
// `execution-service:8084/*`. Path prefix `/api` is added; the
// rest of the surface is byte-compatible.
//
// The handler wraps a trading.LiveTrader (生产 = pkg/brokerhttp 的 broker
// HTTP 通道；测试注入替身) so the HTTP layer stays a thin shim — the
// same instance the backtest engine bridges to via `WithLiveTrader` is
// also exposed over HTTP for operator-driven paper trading.

type ExecutionHandler struct {
	trader trading.LiveTrader
	logger zerolog.Logger

	// emergencyToken is the bearer token required to invoke
	// EmergencyFlatten via the HTTP endpoint. Empty token means
	// the endpoint is disabled. P2-3 (ODR-026): the token is
	// configured via `trading.emergency_token` in the analysis
	// service config; see config/analysis-service.yaml.
	emergencyToken string

	// authSvc, when non-nil and enabled, gates the order-mutating
	// endpoints behind RequireRole(trader, admin). AUD-02 (ODR-065 H5).
	//
	// Note this is NOT applied to /emergency-flatten — see
	// RegisterRoutes for why that endpoint keeps its token-only gate.
	authSvc *auth.Service

	// riskGate 是订单报送前的同步裁决闸门（P1a④，ODR-075 D1）：
	// `risk.RiskEngine.CheckOrder`。nil = 未装配 ⇒ createOrder **拒绝**
	// （503），不做「没闸门就直接发」的静默旁路。
	riskGate risk.RiskEngine

	// orderChain 是 V-42.P4 的闸门链（顺序单点在 pkg/risk）。
	//
	// 手工单按 `risk.SourceManualOrder` 声明适用集：今天六道门都没有输入腿，
	// 全部落第三态（not_evaluated）并逐条写原因 —— 未评估**不得**显示成通过，
	// 也不因缺输入把整单拒掉（2026-12-01 裁决）。补触发源的 P0 前置单：
	// CORE-V2-W5-V42-MANUAL-ORDER-SOURCES。
	//
	// 类型是接口而非 `*risk.OrderChain`：入口必须能被证明「未知状态映射成 503」，
	// 而真实链不会产出词表外状态（它自己就守着），所以留一个可在测试里注入的缝。
	orderChain OrderChainEvaluator

	// quoteReader 是「带 as-of 的参考价」取数口（V-42.P4 输入新鲜度，E-V42-7）。
	//
	// nil = 未接线：新鲜度门在装配层就不会被声明成适用（见 main.go 的装配判据），
	// 而不是在请求期悄悄跳过。接线后取数失败/零 as-of 一律交给门判 not_evaluated。
	quoteReader risk.ReferenceQuoteReader

	mu     sync.RWMutex
	orders map[string]*trading.OrderResult
	// orderQueue 维护 orders 的插入顺序（REV-23(2)）：封顶驱逐时按它
	// 弹最旧。与 orders 同一把 mu 保护。
	orderQueue []string
}

// maxCachedOrders 是 handler 内存缓存的订单上限（REV-23(2)）。与同仓
// 既有先例对齐（backtest jobs cap 100 / alerts cap 1000）——这里缓存
// 的是慢查询旁路结果而非权威账本，1000 单足够 listOrders 的展示窗口。
const maxCachedOrders = 1000

// ExecutionHandlerOption configures an ExecutionHandler.
type ExecutionHandlerOption func(*ExecutionHandler)

// WithExecutionAuth enables RBAC on the order-mutating execution
// endpoints (POST /orders, POST /orders/:id/cancel).
//
// Requires trader or admin; viewer tokens get 403. Read endpoints
// (GET orders/positions/account) stay open to any authenticated role.
//
// When svc is nil or disabled this is a no-op (open-access mode).
func WithExecutionAuth(svc *auth.Service) ExecutionHandlerOption {
	return func(h *ExecutionHandler) { h.authSvc = svc }
}

// WithExecutionRiskGate 注入订单报送前的同步裁决闸门（P1a④，ODR-075 D1）。
//
// 这是**必填**装配项：生产由 `assembleKernel` 构造（限额来自 risk 快照或
// 出厂默认，持仓事实来自 broker 通道）。未注入时 createOrder 一律 503 ——
// 宁可拒绝，也不让订单绕过 `risk.CheckOrder` 直达 broker（那正是 P1a④
// 要钉住的边界）。handler 单测可用真实的 `*risk.StandardRiskEngine` 注入。
func WithExecutionRiskGate(gate risk.RiskEngine) ExecutionHandlerOption {
	return func(h *ExecutionHandler) { h.riskGate = gate }
}

// OrderChainEvaluator 是闸门链的执行面（生产实现是 `*risk.OrderChain`）。
//
// 抽成接口只为一件事：让「入口把未知闸门状态映射成 503」这条路径可以从 HTTP 入口
// 验到（真实链不会产出词表外状态，它自己就守着）。
type OrderChainEvaluator interface {
	// EvaluateContext 是链的唯一执行入口：ctx 供需要外部取数的门（交易时钟新鲜度）
	// 使用，取不到就判「不可判」，不因超时/取消记 pass。
	EvaluateContext(context.Context, risk.OrderChainRequest) (risk.OrderChainDecision, error)
}

// WithExecutionOrderChain 注入 V-42.P4 闸门链（顺序单点在 `pkg/risk`）。
//
// 与 `WithExecutionRiskGate` 是两个层次：`CheckOrder` 裁**订单**（数量/停牌/单票
// 权重），闸门链裁**参数包意图的整链顺序**（新鲜度/熔断/冷静期/换手/边界/流动性）。
// 二者不得互相替代（ADR-046 §5.4）。
//
// nil = 未接线：行为与接线前一致，但启动日志必须点名（不静默）。
func WithExecutionOrderChain(chain OrderChainEvaluator) ExecutionHandlerOption {
	return func(h *ExecutionHandler) { h.orderChain = chain }
}

// WithExecutionReferenceQuote 注入带 as-of 的参考价取数口（V-42.P4 输入新鲜度）。
//
// 它只服务新鲜度门，不替换 `CheckOrder` 的 `PortfolioReader`：权重折算仍走
// `ReferencePrice`，这里只补「这个价对应哪一刻」。
func WithExecutionReferenceQuote(reader risk.ReferenceQuoteReader) ExecutionHandlerOption {
	return func(h *ExecutionHandler) { h.quoteReader = reader }
}

// riskChainReport 是闸门链在本次订单上的结论：**总体结论 + 逐门明细**。
//
// 为什么必须两样都有：六道门全 `not_evaluated` 时，只给明细读起来仍然像「过了」。
// 总体结论由 `risk.OrderChainDecision.Verdict/Summary` 派生（唯一口径），
// 空集必须显式标成「本次订单未经任何风控闸门裁决」，不许让调用方自己从六个字段推。
type riskChainReport struct {
	Preset           risk.OrderSource      `json:"preset"`
	Verdict          risk.ChainVerdict     `json:"verdict"`
	Summary          string                `json:"summary"`
	GateOrderVersion string                `json:"gate_order_version"`
	GateOrderHash    string                `json:"gate_order_hash"`
	Evaluated        int                   `json:"evaluated"`
	NotEvaluated     int                   `json:"not_evaluated"`
	Gates            []risk.GateAssessment `json:"gates"`
}

// createOrderResponse 保持与 `trading.OrderResult` 的既有字段一致（嵌入展平），
// 只多一个 `risk_chain`：老客户端解到同名 struct 时忽略未知字段，不破坏兼容。
type createOrderResponse struct {
	*trading.OrderResult
	RiskChain *riskChainReport `json:"risk_chain,omitempty"`
}

// accountFacts 暴露 CheckOrder 的账户事实读取面（权重与参考价的**单一来源**）。
//
// 生产实现是 `*risk.StandardRiskEngine`；拿不到就返回 nil，由调用方按
// 「硬边界门无法裁决」拒绝（503），绝不退化成「权重 0 合法」。
func (h *ExecutionHandler) accountFacts() risk.AccountFacts {
	provider, ok := h.riskGate.(interface{ AccountFacts() risk.AccountFacts })
	if !ok {
		return nil
	}
	return provider.AccountFacts()
}

// evaluateOrderChain 用**当前来源的适用集**跑一次闸门链。
//
// 返回 (report, verdict, err)：`verdict.Allowed=false` = 业务拒绝（`Gate` 点名
// 哪道门、`DecisionID` 回链请求的决策身份——转换时**不许把 Gate 丢掉**）；
// err 非 nil = 装配错误（503）。
//
// 未接线闸门链时返回 Allowed=true 的 verdict：本层次没有拒绝，但仍携带身份 ——
// 「没装链」不等于「没身份」，两件事不能互相掩盖。
func (h *ExecutionHandler) evaluateOrderChain(ctx context.Context, req createOrderRequest) (*riskChainReport, risk.Verdict, error) {
	if h.orderChain == nil {
		return nil, risk.Verdict{Allowed: true, DecisionID: req.DecisionID}, nil
	}
	// 手工单只提供它能证明的事实：标的、价格，以及**硬边界门**需要的目标权重。
	// 权重用 `quantity × 参考价 / 权益`，权益与参考价来自 `CheckOrder` 同一个
	// `PortfolioReader`（单一来源，不在 handler 里另算市值）。ADT 留零：本链没有
	// ADT 取数口 —— 流动性门若适用（`participation_cap` 已登记）会按「不可判」记
	// `not_evaluated` 并点名缺读数，不拿零去算容量；一旦有人把某道门改成适用而链上
	// 没有配置，`OrderChain.Evaluate` 会以装配错误拒绝（503），而不是拿零去算。
	chainReq := risk.OrderChainRequest{
		Source:   risk.SourceManualOrder,
		Symbol:   req.Symbol,
		Leverage: risk.ManualOrderLeverage,
		Price:    req.Price,
	}
	// 手工单的适用集里有硬边界门：没有账户事实就判不了，不许拿零权重通过。
	facts := h.accountFacts()
	if facts == nil {
		return nil, risk.Verdict{}, errors.New(
			"风险: 账户事实读取面不可用（riskGate 不提供 AccountFacts）—— 硬边界门无法裁决，拒绝上报（不把未知当成权重 0）")
	}
	weight, refPrice, equity, err := risk.OrderTargetWeight(ctx, facts, req.Symbol, req.Quantity, req.Price)
	if err != nil {
		// 折不出权重 ⇒ 硬边界门无法裁决。这不是「权重 0 合法」，按依赖不可用
		// 拒绝（503），不回 201。
		return nil, risk.Verdict{}, err
	}
	chainReq.TargetWeight = weight
	chainReq.Price = refPrice
	chainReq.Equity = equity

	// 决策时刻只在这里取一次（链内不读钟，ADR-044 D3）：它既是新鲜度的右端点，
	// 也是「as-of 不得在未来」的上界。
	decisionTime := time.Now()
	chainReq.Freshness = risk.FreshnessObservation{DecisionTime: decisionTime}
	if h.quoteReader != nil {
		quote, quoteErr := h.quoteReader.ReferenceQuote(ctx, req.Symbol, decisionTime)
		if quoteErr != nil {
			// 取不到带 as-of 的价不是「新鲜」也不是「过期」：留零值交给门判不可判，
			// 并把取数失败如实记进日志（响应里的 reason 只点名「取数口没有给出」）。
			h.logger.Warn().Err(quoteErr).Str("symbol", req.Symbol).
				Msg("reference quote with as-of unavailable — freshness gate will report not_evaluated, never pass")
		} else {
			chainReq.Quote = quote
		}
	}

	decision, err := h.orderChain.EvaluateContext(ctx, chainReq)
	if err != nil {
		return nil, risk.Verdict{}, err
	}
	report := &riskChainReport{
		Preset:           decision.Preset,
		Verdict:          decision.Verdict(),
		Summary:          decision.Summary(),
		GateOrderVersion: decision.GateOrderVersion,
		GateOrderHash:    decision.GateOrderHash,
		Gates:            decision.Gates,
	}
	evaluated, notEvaluated, err := countGateAssessments(decision.Gates)
	if err != nil {
		return nil, risk.Verdict{}, err
	}
	report.Evaluated = evaluated
	report.NotEvaluated = notEvaluated
	// 转换点：Gate 与 DecisionID 一并带出（`ToOrderVerdict` 是唯一转换实现，
	// 拒绝时 Gate 非空；放行时留空）。丢掉 Gate 等于让调用方去猜。
	verdict := decision.ToOrderVerdict(req.DecisionID)
	return report, verdict, nil
}

// countGateAssessments 按**穷举三态**统计逐门结论。
//
// 为什么不能写成 `if not_evaluated {…} else {…}`：空字符串/未来新增的状态会掉进
// else 被算成「已评估」，产出「evaluated=6 且 verdict=not_adjudicated」这种自相
// 矛盾的响应 —— 恰恰是把「未评估」洗成「评估过」。未知状态一律报错（调用方 503），
// 既不算已评估也不算未评估。
func countGateAssessments(gates []risk.GateAssessment) (evaluated, notEvaluated int, err error) {
	for _, gate := range gates {
		switch gate.Status {
		case risk.GateStatusPass, risk.GateStatusReject:
			evaluated++
		case risk.GateStatusNotEvaluated:
			notEvaluated++
		default:
			return 0, 0, fmt.Errorf(
				"闸门 %s 的状态 %q 不在三态词表内 —— 未知状态既不算已评估也不算未评估，拒绝产出可能被读成「已裁决」的响应",
				gate.Gate, gate.Status)
		}
	}
	return evaluated, notEvaluated, nil
}

// NewExecutionHandler constructs an ExecutionHandler. The trader is
// the process's execution channel (生产 = broker HTTP); the same
// instance should also be passed to the backtest engine via
// WithLiveTrader so HTTP-driven paper orders are visible to backtest
// bridge (and vice versa).
//
// emergencyToken is the bearer token required for the
// emergency-flatten endpoint. Pass "" to disable the endpoint
// entirely (returns 404). Tokens are compared using
// crypto/subtle.ConstantTimeCompare to prevent timing attacks.
func NewExecutionHandler(trader trading.LiveTrader, logger zerolog.Logger, emergencyToken string, opts ...ExecutionHandlerOption) *ExecutionHandler {
	h := &ExecutionHandler{
		trader:         trader,
		logger:         logger.With().Str("component", "execution_handler").Logger(),
		emergencyToken: emergencyToken,
		orders:         make(map[string]*trading.OrderResult),
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// RegisterRoutes wires the execution endpoints under /api/execution
// on the supplied router. Legacy root-level paths
// (/orders, /orders/:id, /orders/:id/cancel, /positions, /account)
// are also registered for backward compat.
//
// RBAC (AUD-02, ODR-065 H5): the order-mutating endpoints are gated
// behind RequireRole(trader, admin) — on BOTH the /api/execution
// group and the legacy root paths. Guarding only the prefixed group
// would leave /orders as an unauthenticated side door to the same
// handler, which is exactly the kind of half-covered surface this
// audit was about.
//
// The legacy paths are gated identically rather than more loosely:
// same handler, same resource, same authority required. There is no
// caller for which the legacy path should be a privilege escalation.
//
// /emergency-flatten is deliberately NOT gated by role. It already
// requires a server-configured bearer token (constant-time compared)
// plus a matching confirmation_token. Adding a JWT dependency would
// make the kill switch unusable precisely when the auth service is
// the thing that is broken — which is when an operator most needs to
// flatten. Two independent gates, but the surviving one is the one
// that does not depend on a working auth path.
func (h *ExecutionHandler) RegisterRoutes(router *gin.Engine) {
	execGroup := router.Group("/api/execution")
	{
		// Mutating: trader or admin.
		execGroup.POST("/orders", h.requireTrader(), h.createOrder)
		execGroup.POST("/orders/:id/cancel", h.requireTrader(), h.cancelOrder)

		// Read-only: any authenticated role (viewer included).
		execGroup.GET("/orders", h.listOrders)
		execGroup.GET("/orders/:id", h.getOrder)
		execGroup.GET("/positions", h.getPositions)
		execGroup.GET("/account", h.getAccount)

		// P2-3 (ODR-026): kill-switch endpoint. The token is
		// checked inline (see emergencyFlattenHandler); the route
		// is registered even when the token is empty so a
		// misconfigured token returns 503 instead of 404.
		execGroup.POST("/emergency-flatten", h.emergencyFlattenHandler)
	}

	// Legacy compatibility routes (no /api/execution prefix).
	// Same authority as their /api/execution counterparts.
	router.POST("/orders", h.requireTrader(), h.createOrder)
	router.POST("/orders/:id/cancel", h.requireTrader(), h.cancelOrder)
	router.GET("/orders", h.listOrders)
	router.GET("/orders/:id", h.getOrder)
	router.GET("/positions", h.getPositions)
	router.GET("/account", h.getAccount)
}

// requireTrader returns the RBAC middleware for order-mutating
// endpoints, or a no-op middleware when auth is not wired/enabled.
//
// Returning a handler (rather than passing nil) keeps the gin handler
// chain shape identical across configurations, so a route registered
// in dev mode has the same arity as one in prod mode.
func (h *ExecutionHandler) requireTrader() gin.HandlerFunc {
	if h.authSvc == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return h.authSvc.RequireRole(auth.RoleTrader, auth.RoleAdmin)
}

// createOrderRequest mirrors the original cmd/execution request body.
//
// 2026-12-07（V3 M1 §5.3）：新增**必填** `decision_id` —— 手工单必须引用一条
// 已存在的决策（`risk.OrderIntent.DecisionID` 空即拒是 fail-closed 不变量）。
// 这里是**有意的 API 收紧**：服务端不生成、不派生、不放行空串（uuid / 时间 /
// 订单号顶替都不许），缺字段 ⇒ 400 `decision_id_required`。
type createOrderRequest struct {
	Symbol    string           `json:"symbol" binding:"required"`
	Direction cdom.Direction   `json:"side" binding:"required"`
	OrderType domain.OrderType `json:"type"`
	Quantity  float64          `json:"quantity" binding:"required,gt=0"`
	Price     float64          `json:"price"`
	// DecisionID 是生成本单的决策身份（32 位小写 hex，由产出 RebalanceDecision 的
	// 那一处生成一次）。字段无 binding tag：缺失/空白要回**专用错误码**，
	// 而不是 gin 的通用 binding 文案。
	DecisionID string `json:"decision_id"`
}

// errCodeDecisionIDRequired 是「手工单请求缺 decision_id」的错误码。
//
// 与 `risk.ErrCodeRiskRejected`（422，订单被风控拒绝）区分开：这是**请求不合法**
// （400），调用方应当补上决策引用后重试，而不是改参数。
const errCodeDecisionIDRequired = "decision_id_required"

func (h *ExecutionHandler) createOrder(c *gin.Context) {
	var req createOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpserver.Error(c, http.StatusBadRequest, err)
		return
	}
	if req.OrderType == "" {
		req.OrderType = domain.OrderTypeMarket
	}
	if req.Direction == "" {
		req.Direction = cdom.DirectionLong
	}
	// V3 M1 §5.3：决策身份必填，且**只能由调用方给真值**。
	//
	// 为什么不能留空放过：`risk.CheckOrder` 对空 `decision_id` 一律拒绝（fail-closed
	// 不变量），留空等于让那张单在闸门处 422、且错误信息指向「决策缺失」而不是
	// 「你漏填了字段」；为什么不能生成：生成点唯一在产出 `RebalanceDecision` 时，
	// 服务端在这里造一个 uuid 会得到一个**指向不存在决策**的订单号，比空串更坏
	// （它能骗过所有非空校验）。
	if strings.TrimSpace(req.DecisionID) == "" {
		h.logger.Warn().Str("symbol", req.Symbol).
			Msg("manual order rejected: decision_id missing — 手工单必须引用一条已存在的决策")
		c.JSON(http.StatusBadRequest, gin.H{
			"error":  "decision_id is required: 手工单必须引用一条已存在的决策（空串会让订单→决策的身份链断裂，fail-closed 失效）",
			"status": "invalid_request",
			"code":   errCodeDecisionIDRequired,
			"field":  "decision_id",
		})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	// P1a④（ODR-075 D1）：报送前必须先过 core 进程内的同步裁决。
	// 三条出口都要分清：未装配（503，不静默放行）、裁决失败（503，闸门故障）、
	// 裁决拒绝（422 + code=risk_rejected，专用错误码而不是模糊 400）。
	if h.riskGate == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable,
			"pre-trade risk gate not configured — refusing to submit an unchecked order")
		return
	}
	intent := risk.OrderIntent{
		Symbol:     req.Symbol,
		DecisionID: req.DecisionID,
		Side:       req.Direction,
		OrderType:  req.OrderType,
		Qty:        req.Quantity,
		Price:      req.Price,
		Ts:         time.Now().UTC(),
	}
	verdict, riskErr := h.riskGate.CheckOrder(ctx, intent)
	if riskErr != nil {
		h.logger.Error().Err(riskErr).Str("symbol", req.Symbol).
			Msg("pre-trade risk check failed — order NOT submitted")
		httpserver.FailCause(c, http.StatusServiceUnavailable, "pre-trade risk check failed", riskErr)
		return
	}
	if !verdict.Allowed {
		rejection := risk.NewRejectionError(verdict.Reason)
		h.logger.Warn().
			Str("symbol", req.Symbol).
			Str("rule", rejection.Rule).
			Str("reason", rejection.Reason).
			Str("gate", verdict.Gate).
			Str("decision_id", verdict.DecisionID).
			Msg("order rejected by pre-trade risk gate — NOT submitted to broker")
		c.JSON(http.StatusUnprocessableEntity, gin.H{
			"error":       rejection.Reason,
			"status":      "rejected",
			"code":        risk.ErrCodeRiskRejected,
			"rule":        rejection.Rule,
			"gate":        verdict.Gate,
			"decision_id": verdict.DecisionID,
		})
		return
	}

	// V-42.P4：整链裁决（手工单按自己的适用集：未评估的门如实报告，不冒充通过）。
	// 位置在 CheckOrder 之后：订单级硬规则（数量/停牌/单票权重）最便宜，先拒掉
	// 明确的坏单；整链结论随响应返回，供审计与前端展示「哪几道评估了」。
	chainReport, chainVerdict, chainErr := h.evaluateOrderChain(ctx, req)
	if chainErr != nil {
		h.logger.Error().Err(chainErr).Str("symbol", req.Symbol).
			Msg("order gate chain failed to evaluate — order NOT submitted")
		httpserver.FailCause(c, http.StatusServiceUnavailable, "order gate chain unavailable", chainErr)
		return
	}
	if !chainVerdict.Allowed {
		rejection := risk.NewRejectionError(chainVerdict.Reason)
		h.logger.Warn().Str("symbol", req.Symbol).
			Str("gate", chainVerdict.Gate).
			Str("decision_id", chainVerdict.DecisionID).
			Msg("order rejected by gate chain — NOT submitted to broker")
		c.JSON(http.StatusUnprocessableEntity, gin.H{
			"error":       rejection.Reason,
			"status":      "rejected",
			"code":        risk.ErrCodeRiskRejected,
			"rule":        rejection.Rule,
			"gate":        chainVerdict.Gate,
			"decision_id": chainVerdict.DecisionID,
			"risk_chain":  chainReport,
		})
		return
	}

	result, err := h.trader.SubmitOrder(ctx, req.Symbol, req.Direction, req.OrderType, req.Quantity, req.Price)
	if err != nil {
		// 错误分类（AUD-58 口径的延伸）：broker 不可达 / 超时 / 5xx 是
		// **上游不可用**，必须回 503/504；把它拍成 400「rejected」等于
		// 告诉调用方"你的参数不对"，而真正的问题是通道挂了。
		// 分类标签由 brokerhttp 在边界打（apperrors.Unavailable/Timeout）；
		// 这里只做 HTTP 映射，且 5xx 不回传上游原文（只进日志）。
		var appErr *apperrors.AppError
		if errors.As(err, &appErr) &&
			(appErr.Code == apperrors.ErrCodeUnavailable || appErr.Code == apperrors.ErrCodeTimeout) {
			h.logger.Warn().Err(err).Str("symbol", req.Symbol).Msg("submit order failed: broker unavailable")
			httpserver.FailCause(c, httpserver.StatusForAppError(err), "broker unavailable", err)
			return
		}
		h.logger.Warn().Err(err).Str("symbol", req.Symbol).Msg("submit order rejected")
		c.JSON(http.StatusBadRequest, gin.H{
			"error":  err.Error(),
			"status": "rejected",
		})
		return
	}

	h.mu.Lock()
	// REV-23(2)：orders 缓存此前只增不消——服务进程存活期内的每一笔订单
	// 永久滞留（每单一个 *trading.OrderResult），是慢速内存泄漏。容量封顶：
	// 超限按插入顺序逐出最旧的一单（FIFO）。这里的缓存只服务 listOrders /
	// getOrder 的只读查询，被逐出的单仍在 trader 侧可查（getOrder 未命中
	// 会回落到 h.trader.GetOrder），丢缓存不丢账。
	if _, exists := h.orders[result.OrderID]; !exists {
		for len(h.orders) >= maxCachedOrders && len(h.orderQueue) > 0 {
			oldest := h.orderQueue[0]
			h.orderQueue = h.orderQueue[1:]
			delete(h.orders, oldest)
		}
		h.orderQueue = append(h.orderQueue, result.OrderID)
	}
	h.orders[result.OrderID] = result
	h.mu.Unlock()

	c.JSON(http.StatusCreated, createOrderResponse{OrderResult: result, RiskChain: chainReport})
}

func (h *ExecutionHandler) listOrders(c *gin.Context) {
	h.mu.RLock()
	orders := make([]*trading.OrderResult, 0, len(h.orders))
	for _, o := range h.orders {
		orders = append(orders, o)
	}
	h.mu.RUnlock()
	c.JSON(http.StatusOK, gin.H{
		"orders": orders,
		"count":  len(orders),
	})
}

func (h *ExecutionHandler) getOrder(c *gin.Context) {
	id := c.Param("id")

	h.mu.RLock()
	cached, ok := h.orders[id]
	h.mu.RUnlock()

	if ok {
		c.JSON(http.StatusOK, cached)
		return
	}

	// Fallback: ask the trader directly. Useful for orders
	// that arrived through another path (e.g. engine bridge) and
	// weren't cached by the handler.
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	result, err := h.trader.GetOrder(ctx, id)
	if err != nil {
		httpserver.Fail(c, http.StatusNotFound, "order not found")
		return
	}
	c.JSON(http.StatusOK, result)
}

func (h *ExecutionHandler) cancelOrder(c *gin.Context) {
	id := c.Param("id")

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	if err := h.trader.CancelOrder(ctx, id); err != nil {
		httpserver.Error(c, http.StatusBadRequest, err)
		return
	}

	h.mu.Lock()
	if o, ok := h.orders[id]; ok {
		o.Status = "cancelled"
	}
	h.mu.Unlock()

	c.JSON(http.StatusOK, gin.H{
		"order_id": id,
		"status":   "cancelled",
	})
}

func (h *ExecutionHandler) getPositions(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	positions, err := h.trader.GetPositions(ctx)
	if err != nil {
		httpserver.Error(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"positions": positions,
		"count":     len(positions),
	})
}

func (h *ExecutionHandler) getAccount(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	account, err := h.trader.GetAccount(ctx)
	if err != nil {
		httpserver.Error(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, account)
}

// emergencyFlattenRequest is the body of POST /api/execution/emergency-flatten.
// Reason is mandatory for audit (the operator must type a justification).
// ConfirmationToken must match the server-side configured token — the
// second factor is to prevent accidental button-presses from killing
// the portfolio.
type emergencyFlattenRequest struct {
	Reason            string `json:"reason" binding:"required"`
	ConfirmationToken string `json:"confirmation_token" binding:"required"`
}

// emergencyFlattenResponse mirrors trading.EmergencyFlattenResult with
// the audit fields added.
type emergencyFlattenResponse struct {
	Sold        []trading.EmergencyFlattenOrder `json:"sold"`
	Skipped     []trading.EmergencyFlattenSkip  `json:"skipped"`
	SoldTotal   float64                         `json:"sold_total"`
	StartedAt   time.Time                       `json:"started_at"`
	CompletedAt time.Time                       `json:"completed_at"`
	Reason      string                          `json:"reason"`
	LatencyMS   int64                           `json:"latency_ms"`
}

// emergencyFlattenHandler implements the kill-switch endpoint
// (P2-3, ODR-026). It requires:
//
//  1. A non-empty server-side `emergencyToken` (configured via
//     `trading.emergency_token`); otherwise the endpoint is
//     disabled and returns 503.
//  2. A bearer token in the `Authorization: Bearer <token>` header
//     that matches the server-side token (constant-time compare
//     via crypto/subtle).
//  3. A JSON body with `reason` (audit) and `confirmation_token`
//     (the operator must type the same token again — defence in
//     depth against accidental button presses).
//
// On success, returns 200 with the result. On auth failure,
// returns 401/403. On trader failure, returns 500.
//
// The handler is intentionally permissive about the trader's
// per-symbol failures: the trader returns a structured
// EmergencyFlattenResult that already separates Sold from Skipped;
// the handler just relays it.
func (h *ExecutionHandler) emergencyFlattenHandler(c *gin.Context) {
	if h.emergencyToken == "" {
		// Endpoint disabled by configuration. Return 503 (not
		// 404) so the operator knows the server is up but the
		// kill switch is intentionally not wired.
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error":  "emergency flatten endpoint disabled (trading.emergency_token not configured)",
			"detail": "set trading.emergency_token in config/analysis-service.yaml to enable",
		})
		return
	}

	// Header bearer check.
	authHeader := c.GetHeader("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(authHeader, prefix) {
		c.Header("WWW-Authenticate", `Bearer realm="emergency-flatten"`)
		httpserver.Fail(c, http.StatusUnauthorized, "missing or malformed Authorization header")
		return
	}
	gotToken := strings.TrimPrefix(authHeader, prefix)
	if subtle.ConstantTimeCompare([]byte(gotToken), []byte(h.emergencyToken)) != 1 {
		httpserver.Fail(c, http.StatusForbidden, "invalid bearer token")
		return
	}

	// Body parse.
	var req emergencyFlattenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpserver.Error(c, http.StatusBadRequest, err)
		return
	}

	// Confirmation token check (defence in depth — operator must
	// re-type the token to prevent accidental triggers).
	if subtle.ConstantTimeCompare([]byte(req.ConfirmationToken), []byte(h.emergencyToken)) != 1 {
		httpserver.Fail(c, http.StatusForbidden, "confirmation_token mismatch")
		return
	}

	if req.Reason == "" {
		httpserver.Fail(c, http.StatusBadRequest, "reason is required for audit")
		return
	}

	// Hard cap on the call duration. Emergency flatten itself
	// should complete in < 1s for a typical portfolio; 30s is a
	// safety net for pathological cases (large portfolio, slow
	// broker).
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	result, err := h.trader.EmergencyFlatten(ctx, req.Reason)
	if err != nil {
		// REV-23(1)：5xx 一律走统一出口——客户端拿到静态文案，trader 的
		// 内部错误原文（可能带 broker 连接串/订单细节）只进日志。
		httpserver.FailCause(c, http.StatusInternalServerError, "trader failed to flatten", err)
		return
	}

	resp := emergencyFlattenResponse{
		Sold:        result.Sold,
		Skipped:     result.Skipped,
		SoldTotal:   result.SoldTotal,
		StartedAt:   result.StartedAt,
		CompletedAt: result.CompletedAt,
		Reason:      result.Reason,
		LatencyMS:   result.CompletedAt.Sub(result.StartedAt).Milliseconds(),
	}
	c.JSON(http.StatusOK, resp)
}
