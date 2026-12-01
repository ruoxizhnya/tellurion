package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion/pkg/risk"
	"tellurion/pkg/router"
)

import "tellurion/pkg/domain"

// P1-15 (Sprint 6, ODR-021): risk service merged into analysis
// service. The endpoints below are 1:1 byte-compatible with the
// original cmd/risk/main.go routes (HTTP method, path, request body
// shape, response shape). Any existing client that talks to
// `risk-service:8083/{calculate_position,detect_regime,check_stoploss,risk_metrics}`
// can be retargeted at `analysis-service:8085/api/risk/*` with zero
// code change on the client side (paths add an `/api` prefix and
// the path is the same).

// RiskHandler serves risk-related HTTP endpoints from the analysis
// service, backed by an in-process *risk.RiskManager. The risk
// manager is also injected into the backtest engine via
// WithRiskManager (see cmd/analysis/main.go) so the engine never
// makes an HTTP call to itself.
type RiskHandler struct {
	manager *risk.RiskManager
	logger  zerolog.Logger
	// ohlcv 是 detect_regime 粗粒度形状（symbol + 日期区间）的取数面。
	// nil = 未接线：请求该形状时 503 fail-closed，不回退到「没有数据」。
	ohlcv riskOHLCVStore
	// takeover 是熔断接管态的持久化读面。nil = 未接线：GET /api/risk/breaker
	// 返回 503，绝不把「读不到」渲染成「未接管」。
	takeover      breakerTakeoverStore
	takeoverScope string
	// routerEngine 是 V-42 的生产启用管线（`I-V42.P1` / `I-V42.P6`）。
	// nil = 未配置模型工件：决策端点 503，不返回候选权重，更不返回分配。
	routerEngine routerDecisionEngine
}

// routerDecisionEngine 是 `*router.Pipeline` 的窄接口（便于 handler 单测）。
type routerDecisionEngine interface {
	Decide(req router.DecideRequest) (router.Decision, error)
}

// breakerTakeoverStore 是熔断接管只读面的最小依赖（*wiring.BreakerTakeoverStore
// 与 *storage.PostgresStore 的适配实现满足）。
type breakerTakeoverStore interface {
	LoadBreakerTakeover(ctx context.Context, scope string) (risk.TakeoverRecord, error)
}

// riskOHLCVStore 是 detect_regime 粗粒度形状的最小取数接口
// （*storage.PostgresStore 满足）。窄接口让 handler 单测不必拖真库。
type riskOHLCVStore interface {
	GetOHLCV(ctx context.Context, symbol string, startDate, endDate time.Time) ([]domain.OHLCV, error)
}

// NewRiskHandler constructs a RiskHandler. The manager MUST be the
// same instance that was injected into the backtest engine so the
// HTTP layer and the engine layer stay in lockstep.
func NewRiskHandler(manager *risk.RiskManager, logger zerolog.Logger) *RiskHandler {
	return &RiskHandler{
		manager: manager,
		logger:  logger.With().Str("component", "risk_handler").Logger(),
	}
}

// WithOHLCVStore 注入 detect_regime 粗粒度形状的取数面（QT-70）。
// 返回 h 便于链式装配；store 为 nil 时保持「未接线 ⇒ 503」。
func (h *RiskHandler) WithOHLCVStore(store riskOHLCVStore) *RiskHandler {
	h.ohlcv = store
	return h
}

// WithBreakerTakeover 注入熔断接管态的持久化读面（V-36.P3）。
// store 为 nil 时保持「未接线 ⇒ 503」；scope 为空时取默认作用域。
func (h *RiskHandler) WithBreakerTakeover(store breakerTakeoverStore, scope string) *RiskHandler {
	h.takeover = store
	if strings.TrimSpace(scope) == "" {
		scope = risk.TakeoverScopeDefault
	}
	h.takeoverScope = scope
	return h
}

// WithRouterEngine 注入 V-42 的生产启用管线（`I-V42.P1` / `I-V42.P6`）。
// engine 为 nil 时保持「未装配 ⇒ 503」，绝不返回「未启用但可执行」的权重。
func (h *RiskHandler) WithRouterEngine(engine routerDecisionEngine) *RiskHandler {
	h.routerEngine = engine
	return h
}

// RegisterRoutes wires the risk endpoints under /api/risk on the
// supplied router group. The legacy root-level paths
// (/calculate_position, /detect_regime, /check_stoploss, /risk_metrics)
// are also registered for backward compat — a client retargeted to
// the analysis service at the same port but with the old paths will
// still work.
func (h *RiskHandler) RegisterRoutes(router *gin.Engine) {
	riskGroup := router.Group("/api/risk")
	{
		riskGroup.POST("/calculate_position", h.calculatePosition)
		riskGroup.POST("/detect_regime", h.detectRegime)
		riskGroup.POST("/check_stoploss", h.checkStopLoss)
		riskGroup.GET("/metrics", h.riskMetrics)
		// V-36.P3：接管态只读面（没有 legacy 根路径 —— 这是新增事实面）。
		riskGroup.GET("/breaker", h.breakerTakeover)
		// V-42.P1/P6：路由决策只读面（模型工件 → 后处理 → 门禁 → Activate → Route）。
		// 没有 legacy 根路径：这是新的生产事实面，不是旧 risk 服务的兼容别名。
		riskGroup.POST("/router_decision", h.routerDecision)
	}

	// Legacy compatibility routes — original cmd/risk/main.go
	// registered them at the root, not under /api/risk.
	router.POST("/calculate_position", h.calculatePosition)
	router.POST("/detect_regime", h.detectRegime)
	router.POST("/check_stoploss", h.checkStopLoss)
	router.GET("/risk_metrics", h.riskMetrics)
}

// calculatePositionRequest mirrors the original cmd/risk request
// shape. Signal / Portfolio / Regime / OHLCV are passed through
// to risk.RiskManager.CalculatePosition unchanged.
type calculatePositionRequest struct {
	Signal    domain.Signal    `json:"signal"`
	Portfolio domain.Portfolio `json:"portfolio"`
	// Regime 必填：趋势/波动档共同决定仓位基准，缺它没有可解释的权重。
	// 边界上直接 400（而不是让 RiskManager 拒、再被映射成 500）。
	Regime       *cdom.MarketRegime `json:"regime" binding:"required"`
	CurrentPrice float64            `json:"current_price"`
	OHLCV        []domain.OHLCV     `json:"ohlcv,omitempty"`
}

type calculatePositionResponse struct {
	Size       float64 `json:"size"`
	Weight     float64 `json:"weight"`
	StopLoss   float64 `json:"stop_loss"`
	TakeProfit float64 `json:"take_profit"`
	RiskScore  float64 `json:"risk_score"`
}

// calculatePosition computes position size for a single signal.
// Equivalent to POST /calculate_position on the legacy risk service.
func (h *RiskHandler) calculatePosition(c *gin.Context) {
	var req calculatePositionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpserver.Error(c, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	ps, err := h.manager.CalculatePosition(ctx, req.Signal, &req.Portfolio, req.Regime, req.CurrentPrice, req.OHLCV)
	if err != nil {
		h.logger.Warn().Err(err).Str("symbol", req.Signal.Symbol).Msg("calculate_position failed")
		httpserver.Error(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, calculatePositionResponse{
		Size:       ps.Size,
		Weight:     ps.Weight,
		StopLoss:   ps.StopLoss,
		TakeProfit: ps.TakeProfit,
		RiskScore:  ps.RiskScore,
	})
}

// detectRegimeRequest accepts two shapes:
//
//  1. inline `{"data": [OHLCV...]}` — the backtest engine path, unchanged;
//  2. coarse `{"symbol": "...", "start_date": "...", "end_date": "..."}` —
//     QT-70: the handler fetches the bars server-side (qfq daily), so agent
//     callers do not have to round-trip 200+ rows through the prompt.
//
// Inline wins when both are present (it is the pre-existing contract).
type detectRegimeRequest struct {
	Data      []domain.OHLCV `json:"data"`
	Symbol    string         `json:"symbol"`
	StartDate string         `json:"start_date"`
	EndDate   string         `json:"end_date"`
}

func (h *RiskHandler) detectRegime(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	var req detectRegimeRequest
	bindErr := c.ShouldBindJSON(&req)

	// ① 存量形状：内联 OHLCV（回测引擎与旧客户端）。
	if bindErr == nil && len(req.Data) > 0 {
		regime, err := h.manager.DetectRegime(ctx, req.Data)
		if err != nil {
			httpserver.Error(c, http.StatusInternalServerError, err)
			return
		}
		c.JSON(http.StatusOK, regime)
		return
	}

	// ② QT-70 粗粒度形状：symbol + 日期区间，服务端取数。
	if bindErr == nil && (strings.TrimSpace(req.Symbol) != "" || req.StartDate != "" || req.EndDate != "") {
		h.detectRegimeByRange(c, ctx, req)
		return
	}

	if bindErr != nil && !errors.Is(bindErr, io.EOF) {
		httpserver.Fail(c, http.StatusBadRequest, "invalid request body: "+bindErr.Error())
		return
	}

	// 两种形状都没给全：明确点名可选形状，不猜。
	c.JSON(http.StatusBadRequest, gin.H{
		"error": "provide either data (inline OHLCV) or symbol + start_date + end_date (YYYY-MM-DD)",
	})
}

// detectRegimeByRange 实现 QT-70 的粗粒度形状：服务端按 symbol + 区间取
// 前复权日线，再交给进程内 RiskManager 判定 regime。取数面未接线 ⇒ 503
// （fail-closed）；区间内无行 ⇒ 404（「没有数据」不是一份看似合理的 regime）。
func (h *RiskHandler) detectRegimeByRange(c *gin.Context, ctx context.Context, req detectRegimeRequest) {
	symbol := strings.TrimSpace(req.Symbol)
	if symbol == "" || req.StartDate == "" || req.EndDate == "" {
		httpserver.Fail(c, http.StatusBadRequest,
			"symbol, start_date and end_date are all required for the coarse shape (YYYY-MM-DD)")
		return
	}
	startDate, err := time.Parse("2006-01-02", req.StartDate)
	if err != nil {
		httpserver.Fail(c, http.StatusBadRequest, "invalid start_date: use YYYY-MM-DD")
		return
	}
	endDate, err := time.Parse("2006-01-02", req.EndDate)
	if err != nil {
		httpserver.Fail(c, http.StatusBadRequest, "invalid end_date: use YYYY-MM-DD")
		return
	}
	if startDate.After(endDate) {
		httpserver.Fail(c, http.StatusBadRequest, "start_date must not be after end_date")
		return
	}
	if h.ohlcv == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable,
			"OHLCV store unavailable for detect_regime range shape; send inline data instead")
		return
	}

	rows, err := h.ohlcv.GetOHLCV(ctx, symbol, startDate, endDate)
	if err != nil {
		h.logger.Error().Err(err).Str("symbol", symbol).
			Str("start_date", req.StartDate).Str("end_date", req.EndDate).
			Msg("detect_regime range query failed")
		httpserver.FailCause(c, http.StatusInternalServerError, "failed to load OHLCV for detect_regime", err)
		return
	}
	if len(rows) == 0 {
		httpserver.Failf(c, http.StatusNotFound,
			"no OHLCV rows for symbol %q between %s and %s", symbol, req.StartDate, req.EndDate)
		return
	}

	regime, err := h.manager.DetectRegime(ctx, rows)
	if err != nil {
		httpserver.Error(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, regime)
}

// routerDecisionRequest 是 V-42 路由决策的线上形状。
//
// 它刻意不接受外部 `StatePayload`（设计：外部状态默认禁止）。状态由服务端在
// 真实行情区间上用同一个 `RiskManager.DetectRegime` 算出来；调用方只给标的、
// 区间、预算与最小变动单位。
type routerDecisionRequest struct {
	Symbol    string  `json:"symbol" binding:"required"`
	StartDate string  `json:"start_date" binding:"required"`
	EndDate   string  `json:"end_date" binding:"required"`
	Budget    float64 `json:"budget" binding:"required"`
	Tick      float64 `json:"tick" binding:"required"`
}

// routerDecision 是 V-42 的生产启用链读面。
//
// 失败口径（不伪装成「没有决策」）：
//   - 模型工件未装配 ⇒ 503；
//   - 取数面未接线 ⇒ 503；区间无行 ⇒ 404；
//   - 状态不可判 / 模型未覆盖该状态 ⇒ 422；
//   - 预算/步长非法 ⇒ 400；
//   - 任一启用条件不成立 ⇒ 200 + enabled=false + blockers 逐条点名，
//     allocations 缺席（没有通过四条件的权重不得变成预算）。
func (h *RiskHandler) routerDecision(c *gin.Context) {
	if h.routerEngine == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable,
			"V-42 router model not configured (router.model_path is empty); no routing decision is produced")
		return
	}
	if h.manager == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable,
			"risk manager not wired; market state cannot be determined")
		return
	}
	if h.ohlcv == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable,
			"OHLCV store unavailable for router_decision; cannot determine market state")
		return
	}

	var req routerDecisionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpserver.Fail(c, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	startDate, err := time.Parse("2006-01-02", req.StartDate)
	if err != nil {
		httpserver.Fail(c, http.StatusBadRequest, "invalid start_date: use YYYY-MM-DD")
		return
	}
	endDate, err := time.Parse("2006-01-02", req.EndDate)
	if err != nil {
		httpserver.Fail(c, http.StatusBadRequest, "invalid end_date: use YYYY-MM-DD")
		return
	}
	if startDate.After(endDate) {
		httpserver.Fail(c, http.StatusBadRequest, "start_date must not be after end_date")
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	rows, err := h.ohlcv.GetOHLCV(ctx, req.Symbol, startDate, endDate)
	if err != nil {
		h.logger.Error().Err(err).Str("symbol", req.Symbol).
			Str("start_date", req.StartDate).Str("end_date", req.EndDate).
			Msg("router_decision range query failed")
		httpserver.FailCause(c, http.StatusInternalServerError, "failed to load OHLCV for router_decision", err)
		return
	}
	if len(rows) == 0 {
		httpserver.Failf(c, http.StatusNotFound,
			"no OHLCV rows for symbol %q between %s and %s", req.Symbol, req.StartDate, req.EndDate)
		return
	}

	regime, err := h.manager.DetectRegime(ctx, rows)
	if err != nil {
		httpserver.Error(c, http.StatusInternalServerError, err)
		return
	}
	trend := strings.TrimSpace(regime.Trend)
	volatility := strings.TrimSpace(regime.Volatility)
	if trend == "" || volatility == "" {
		httpserver.Fail(c, http.StatusUnprocessableEntity,
			"market state is not determinable (trend/volatility is empty); router does not fall back to a default state")
		return
	}
	state := trend + "|" + volatility

	decision, err := h.routerEngine.Decide(router.DecideRequest{
		State:  state,
		Budget: req.Budget,
		Tick:   req.Tick,
	})
	switch {
	case err == nil:
	case errors.Is(err, router.ErrUnknownState):
		httpserver.Fail(c, http.StatusUnprocessableEntity, err.Error())
		return
	case errors.Is(err, router.ErrInvalidBudget), errors.Is(err, router.ErrInvalidTick):
		httpserver.Fail(c, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, router.ErrModelNotConfigured):
		httpserver.Fail(c, http.StatusServiceUnavailable, err.Error())
		return
	default:
		httpserver.Error(c, http.StatusInternalServerError, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"symbol": req.Symbol,
		"regime": regime,
		"router": decision,
	})
}

// checkStopLossRequest mirrors the original cmd/risk request shape.
//
// regime 必填（裁决口径）：止损宽度是风险参数，只能由**市场 regime** 决定；
// 服务端不再按持仓浮盈亏反推 regime（那是自我强化回路），缺它就 400。
type checkStopLossRequest struct {
	Positions []domain.Position  `json:"positions"`
	Prices    map[string]float64 `json:"prices"`
	Regime    *cdom.MarketRegime `json:"regime" binding:"required"`
}

func (h *RiskHandler) checkStopLoss(c *gin.Context) {
	var req checkStopLossRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpserver.Error(c, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	events, err := h.manager.CheckStopLoss(ctx, req.Positions, req.Prices, req.Regime)
	if err != nil {
		httpserver.Error(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"events": events,
		"count":  len(events),
	})
}

type riskMetricsResponse struct {
	PortfolioVolatility float64   `json:"portfolio_volatility"`
	TargetVolatility    float64   `json:"target_volatility"`
	MaxPositionWeight   float64   `json:"max_position_weight"`
	MinPositionWeight   float64   `json:"min_position_weight"`
	Timestamp           time.Time `json:"timestamp"`
}

func (h *RiskHandler) riskMetrics(c *gin.Context) {
	cfg := h.manager.GetConfig()
	c.JSON(http.StatusOK, riskMetricsResponse{
		PortfolioVolatility: cfg.TargetVolatility,
		TargetVolatility:    cfg.TargetVolatility,
		MaxPositionWeight:   cfg.MaxPositionWeight,
		MinPositionWeight:   cfg.MinPositionWeight,
		Timestamp:           time.Now().UTC(),
	})
}

// breakerTakeoverResponse 是 `GET /api/risk/breaker` 的响应（V-36.P3 读面）。
//
// `Active` 刻意是指针：unknown / unwired 时**连键都不出现**，避免调用方把
// 「读不到」读成 `active=false`（未接管）。
type breakerTakeoverResponse struct {
	Scope         string     `json:"scope"`
	Status        string     `json:"status"`
	Active        *bool      `json:"active,omitempty"`
	TrippedAt     *time.Time `json:"tripped_at,omitempty"`
	TrippedBy     string     `json:"tripped_by,omitempty"`
	ReleasedAt    *time.Time `json:"released_at,omitempty"`
	ReleasedBy    string     `json:"released_by,omitempty"`
	ReleaseReason string     `json:"release_reason,omitempty"`
	Persisted     bool       `json:"persisted"`
}

// breakerTakeover 返回熔断接管态。
//
// 三态必须分得开：200 active / 200 clear / 503（unwired 或 unknown）。后两种
// 都不带 `active` 键 —— 读不到绝不冒充「未接管」。
func (h *RiskHandler) breakerTakeover(c *gin.Context) {
	scope := h.takeoverScope
	if strings.TrimSpace(scope) == "" {
		scope = risk.TakeoverScopeDefault
	}
	if h.takeover == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"scope":     scope,
			"status":    "unwired",
			"persisted": false,
			"error":     "熔断接管状态未接线（没有接管存储）—— 未接线不等于未接管",
		})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	rec, err := h.takeover.LoadBreakerTakeover(ctx, scope)
	if err != nil {
		h.logger.Error().Err(err).Str("scope", scope).Msg("breaker takeover state unreadable")
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"scope":     scope,
			"status":    string(risk.TakeoverUnknown),
			"persisted": false,
			"error":     fmt.Sprintf("熔断接管状态不可读：%v —— 未知不等于未接管", err),
		})
		return
	}

	if strings.TrimSpace(rec.Scope) != "" {
		scope = rec.Scope
	}
	active := rec.Active
	status := risk.TakeoverClear
	if rec.Active {
		status = risk.TakeoverActive
	}
	resp := breakerTakeoverResponse{
		Scope:         scope,
		Status:        string(status),
		Active:        &active,
		TrippedBy:     rec.TrippedBy,
		ReleasedBy:    rec.ReleasedBy,
		ReleaseReason: rec.ReleaseReason,
		Persisted:     true,
	}
	if !rec.TrippedAt.IsZero() {
		at := rec.TrippedAt
		resp.TrippedAt = &at
	}
	if !rec.ReleasedAt.IsZero() {
		at := rec.ReleasedAt
		resp.ReleasedAt = &at
	}
	c.JSON(http.StatusOK, resp)
}
