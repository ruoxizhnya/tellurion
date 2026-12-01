package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"

	"tellurion/internal/factoranalytics"
	"tellurion/pkg/domain"
	"tellurion/pkg/mining"
	"tellurion/pkg/storage"
)

// B-05：因子分析读面 + 计算触发。
//
// 为什么新增 /api/factor-analytics/* 而不是复活 /api/factor/returns/:factor：
// ADR-041 D1 明确「不提供 per-symbol 的因子求值面」，e2e 也钉住
// `POST /api/factors/compute` 必须 404、`GET /api/factors/:factor_name` 必须
// 410。本组端点只暴露**横截面聚合结果**（分位收益 / IC / 因子列表），
// 不提供任何单票因子值，因此与那条裁决不冲突；路径独立也避免 e2e 误判。
const (
	factorAnalyticsDefaultWindow = 90 * 24 * time.Hour
	factorAnalyticsMaxWindow     = 730 * 24 * time.Hour
	factorAnalyticsComputeBudget = 10 * time.Minute
)

type factorAnalyticsStore interface {
	ListFactorAnalyticsSummaries(ctx context.Context) ([]storage.FactorAnalyticsSummary, error)
	GetFactorReturns(ctx context.Context, factor cdom.FactorType, startDate, endDate time.Time) ([]*domain.FactorReturn, error)
	GetICEntries(ctx context.Context, factor cdom.FactorType, startDate, endDate time.Time) ([]*domain.ICEntry, error)
}

// FactorAnalyticsHandler serves the B-05 factor analytics read surface and the
// computation trigger.
type FactorAnalyticsHandler struct {
	store    factorAnalyticsStore
	computer *factoranalytics.Computer
	// ledger 是因子登记/签核账本的只读入口（I-V13.P3）。发现与计算都必须
	// 经过它：未登记不可发现、未批准不对外、草稿参与计算硬失败。
	ledger *factorLedger
	logger zerolog.Logger
}

// NewFactorAnalyticsHandler 构造读面。store 可为 nil（零值 ServerDeps 下路由
// 照常注册、请求时 503）；computer 可为 nil（只读模式，触发计算返回 503）；
// ledger 可为 nil（未接账本，发现/计算/按名读面返回 503 —— fail-closed，
// 不以「内置种子」冒充「已批准登记」）。
func NewFactorAnalyticsHandler(store factorAnalyticsStore, computer *factoranalytics.Computer, ledger *factorLedger, logger zerolog.Logger) *FactorAnalyticsHandler {
	return &FactorAnalyticsHandler{
		store:    store,
		computer: computer,
		ledger:   ledger,
		logger:   logger.With().Str("component", "factor_analytics_handler").Logger(),
	}
}

// RegisterRoutes wires the factor analytics surface.
func (h *FactorAnalyticsHandler) RegisterRoutes(router *gin.Engine) {
	router.GET("/api/factor-analytics/factors", h.listFactors)
	router.GET("/api/factor-analytics/factors/:factor/returns", h.factorReturns)
	router.GET("/api/factor-analytics/factors/:factor/ic", h.factorIC)
	router.POST("/api/factor-analytics/compute", h.compute)
}

type factorAnalyticsSummaryResponse struct {
	FactorName   cdom.FactorType `json:"factor_name"`
	Observations int             `json:"observations"`
	StartDate    string          `json:"start_date"`
	EndDate      string          `json:"end_date"`
	MeanIC       float64         `json:"mean_ic"`
	LatestIC     float64         `json:"latest_ic"`
}

func (h *FactorAnalyticsHandler) listFactors(c *gin.Context) {
	if h.store == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor analytics store is not configured")
		return
	}
	if h.ledger == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor registration ledger is not wired")
		return
	}
	book, err := h.ledger.snapshot(c.Request.Context())
	if err != nil {
		h.logger.Error().Err(err).Msg("load factor registration ledger failed")
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor registration ledger unavailable")
		return
	}

	// 未批准不对外：目录与观测覆盖都只保留账本当前可发现的因子。
	// 发现规则不在这里复制（唯一实现在 pkg/mining：approved/production
	// 可发现、rolled_back 标 deprecated、其余不可见）。
	discoverable := make(map[cdom.FactorType]bool)
	for _, e := range book.Discoverable() {
		discoverable[e.Name] = true
	}

	rows, err := h.store.ListFactorAnalyticsSummaries(c.Request.Context())
	if err != nil {
		h.logger.Error().Err(err).Msg("list factor analytics summaries")
		httpserver.Fail(c, http.StatusInternalServerError, "failed to list factor analytics")
		return
	}
	out := make([]factorAnalyticsSummaryResponse, 0, len(rows))
	for _, r := range rows {
		if !discoverable[r.FactorName] {
			continue
		}
		out = append(out, factorAnalyticsSummaryResponse{
			FactorName:   r.FactorName,
			Observations: r.Observations,
			StartDate:    r.StartDate.Format("2006-01-02"),
			EndDate:      r.EndDate.Format("2006-01-02"),
			MeanIC:       r.MeanIC,
			LatestIC:     r.LatestIC,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"factors": out,
		// supported 是「本部署能算且账本已批准」的交集：只列本计算器实现了
		// 口径、且当前可解析的因子名（未登记/未批准一律不广告）。
		"supported": supportedDiscoverableFactors(discoverable),
	})
}

func (h *FactorAnalyticsHandler) factorReturns(c *gin.Context) {
	factor, ok := h.parseFactor(c)
	if !ok {
		return
	}
	start, end, ok := parseAnalyticsWindow(c)
	if !ok {
		return
	}
	rows, err := h.store.GetFactorReturns(c.Request.Context(), factor, start, end)
	if err != nil {
		h.logger.Error().Err(err).Str("factor", string(factor)).Msg("get factor returns")
		httpserver.Fail(c, http.StatusInternalServerError, "failed to read factor returns")
		return
	}
	if rows == nil {
		rows = []*domain.FactorReturn{}
	}
	c.JSON(http.StatusOK, gin.H{
		"factor_name": factor,
		"start_date":  start.Format("2006-01-02"),
		"end_date":    end.Format("2006-01-02"),
		"points":      rows,
	})
}

func (h *FactorAnalyticsHandler) factorIC(c *gin.Context) {
	factor, ok := h.parseFactor(c)
	if !ok {
		return
	}
	start, end, ok := parseAnalyticsWindow(c)
	if !ok {
		return
	}
	rows, err := h.store.GetICEntries(c.Request.Context(), factor, start, end)
	if err != nil {
		h.logger.Error().Err(err).Str("factor", string(factor)).Msg("get factor ic")
		httpserver.Fail(c, http.StatusInternalServerError, "failed to read factor ic")
		return
	}
	if rows == nil {
		rows = []*domain.ICEntry{}
	}
	c.JSON(http.StatusOK, gin.H{
		"factor_name": factor,
		"start_date":  start.Format("2006-01-02"),
		"end_date":    end.Format("2006-01-02"),
		"points":      rows,
	})
}

type factorAnalyticsComputeRequest struct {
	Start           string   `json:"start"`
	End             string   `json:"end"`
	Symbols         []string `json:"symbols"`
	Factors         []string `json:"factors"`
	LookbackDays    int      `json:"lookback_days"`
	HorizonDays     int      `json:"horizon_days"`
	RebalanceDays   int      `json:"rebalance_days"`
	MinCrossSection int      `json:"min_cross_section"`
}

func (h *FactorAnalyticsHandler) compute(c *gin.Context) {
	if h.computer == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor analytics computation is not configured")
		return
	}
	var req factorAnalyticsComputeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpserver.Fail(c, http.StatusBadRequest, "invalid request body")
		return
	}

	now := time.Now().UTC()
	end, err := parseDateOr(req.End, now)
	if err != nil {
		httpserver.Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	start, err := parseDateOr(req.Start, end.Add(-factorAnalyticsDefaultWindow))
	if err != nil {
		httpserver.Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if end.Before(start) || end.Sub(start) > factorAnalyticsMaxWindow {
		httpserver.Fail(c, http.StatusBadRequest, "invalid date window")
		return
	}

	factors, ok := h.resolveComputeFactors(c, req.Factors)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), factorAnalyticsComputeBudget)
	defer cancel()

	res, err := h.computer.Compute(ctx, factoranalytics.Request{
		Start:           start,
		End:             end,
		Symbols:         req.Symbols,
		Factors:         factors,
		LookbackDays:    req.LookbackDays,
		HorizonDays:     req.HorizonDays,
		RebalanceDays:   req.RebalanceDays,
		MinCrossSection: req.MinCrossSection,
	})
	if err != nil {
		switch {
		case errors.Is(err, factoranalytics.ErrNoData):
			httpserver.Fail(c, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, context.DeadlineExceeded):
			httpserver.Fail(c, http.StatusGatewayTimeout, "factor computation timed out")
		default:
			h.logger.Error().Err(err).Msg("compute factor analytics")
			httpserver.Fail(c, http.StatusBadRequest, err.Error())
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"written":         res.Written,
		"universe":        res.Universe,
		"factor_count":    res.FactorCount,
		"rebalance_dates": len(res.RebalanceDates),
		"factor_returns":  len(res.FactorReturns),
		"ic_entries":      len(res.ICEntries),
		"skipped":         res.Skipped,
		"start_date":      start.Format("2006-01-02"),
		"end_date":        end.Format("2006-01-02"),
		"last_trade_date": lastDate(res.RebalanceDates),
	})
}

func (h *FactorAnalyticsHandler) parseFactor(c *gin.Context) (cdom.FactorType, bool) {
	if h.store == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor analytics store is not configured")
		return "", false
	}
	factor := cdom.FactorType(c.Param("factor"))
	if !isSupportedAnalyticsFactor(factor) {
		httpserver.Fail(c, http.StatusBadRequest, "unsupported factor: "+string(factor))
		return "", false
	}
	if h.ledger == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor registration ledger is not wired")
		return "", false
	}
	book, err := h.ledger.snapshot(c.Request.Context())
	if err != nil {
		h.logger.Error().Err(err).Str("factor", string(factor)).Msg("load factor registration ledger failed")
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor registration ledger unavailable")
		return "", false
	}
	entry, ok := book.Lookup(factor)
	if !ok || !entry.Discoverable {
		// 未登记不可发现 / 未批准不对外：对外读面按「不存在」处理，
		// 不回显「它正卡在 draft」——那会把未批准因子的存在性泄露出去。
		httpserver.Fail(c, http.StatusNotFound, "factor not discoverable: "+string(factor))
		return "", false
	}
	return factor, true
}

// resolveComputeFactors 把请求里的因子名解析成「本次实际参与计算」的列表，
// 并按登记账本做 fail-closed 裁决（I-V13.P3）。
//
// 三条不可退让的口径：
//   - 未登记 → 拒（未登记不可发现，不拿内置种子顶上）；
//   - 已登记但当前没有可解析版本（draft/screened/validated/rolled_back/
//     retired）→ 整单拒，**不跳过该因子继续算其它因子**；
//   - 不回退到 `pkg/domain.BuiltinFactorDefinitions`：登记了草稿就说明这一版
//     还没过签核，旧定义不是「等价替代」，拿它算等于绕过审批。
//
// 请求不带 factors 时，默认集合 = 账本可发现 ∩ 本计算器实现了口径的因子；
// 交集为空即 422 + code=factor_not_ready（说明是哪一种空：未登记 / 未签核 /
// 口径未实现），不回落到硬编码的三条名字 —— 那正是「未批准也对外」。
func (h *FactorAnalyticsHandler) resolveComputeFactors(c *gin.Context, requested []string) ([]cdom.FactorType, bool) {
	if h.ledger == nil {
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor registration ledger is not wired")
		return nil, false
	}
	book, err := h.ledger.snapshot(c.Request.Context())
	if err != nil {
		h.logger.Error().Err(err).Msg("load factor registration ledger failed")
		httpserver.Fail(c, http.StatusServiceUnavailable, "factor registration ledger unavailable")
		return nil, false
	}

	if len(requested) == 0 {
		out := discoverableAnalyticsFactors(book)
		if len(out) == 0 {
			// 422 的适用面只有这一种：**当前没有任何「已登记、已批准、且本计算器
			// 实现了口径」的因子**。迁移过的库把存量 active 映射成 production
			// （docs/migrations/069），因此除非库本来就没有登记行、或登记都卡在
			// 签核前、或已批准的名字不在本计算器口径内，否则不会走到这里。
			// 用稳定错误码 factor_not_ready 与「区间内无再平衡日」的 422 区分，
			// 前端不必把它当通用错误。
			httpserver.FailCode(c, http.StatusUnprocessableEntity, "factor_not_ready", noEligibleFactorMessage(book))
			return nil, false
		}
		return out, true
	}

	out := make([]cdom.FactorType, 0, len(requested))
	for _, raw := range requested {
		factor := cdom.FactorType(raw)
		if !isSupportedAnalyticsFactor(factor) {
			httpserver.Fail(c, http.StatusBadRequest, "unsupported factor: "+string(factor))
			return nil, false
		}
		entry, ok := book.Lookup(factor)
		if !ok {
			httpserver.Fail(c, http.StatusBadRequest,
				fmt.Sprintf("factor %q is not registered (未登记不可发现); refusing to compute", factor))
			return nil, false
		}
		if _, _, resolvable := book.ResolveEffective(factor); !resolvable {
			httpserver.Fail(c, http.StatusBadRequest,
				fmt.Sprintf("factor %q status=%s: 未批准版本不得参与计算（不跳过、不回退到内置定义）", factor, entry.Status))
			return nil, false
		}
		out = append(out, factor)
	}
	return out, true
}

// noEligibleFactorMessage 把「默认因子集合为空」拆成三种可操作的状态。
// 三者都对应 422 + code=factor_not_ready，但文案必须说清是哪一种，避免
// 把「全新空库」与「签核没做完」混成一句「no factor」。
func noEligibleFactorMessage(book *mining.RegistrationBook) string {
	catalog := book.Catalog()
	if len(catalog) == 0 {
		return "尚未登记任何因子（factor_registrations 为空）：先登记因子并完成签核，再触发计算"
	}
	discoverable := book.Discoverable()
	if len(discoverable) == 0 {
		return fmt.Sprintf("已登记 %d 条因子版本，但没有任何已批准/已上线版本（draft/screened/validated/retired 均不可用）：先完成签核再触发计算",
			len(catalog))
	}
	names := make([]string, 0, len(discoverable))
	for _, e := range discoverable {
		names = append(names, string(e.Name))
	}
	return fmt.Sprintf("已批准因子 %v 均不在本计算器口径（%v）内：当前没有可计算的因子",
		names, factoranalytics.SupportedFactors())
}

// isSupportedAnalyticsFactor 报告本计算器是否实现了该因子的口径。
func isSupportedAnalyticsFactor(f cdom.FactorType) bool {
	for _, s := range factoranalytics.SupportedFactors() {
		if s == f {
			return true
		}
	}
	return false
}

// discoverableAnalyticsFactors 返回「账本可发现 ∩ 本计算器实现了口径」的因子。
func discoverableAnalyticsFactors(book *mining.RegistrationBook) []cdom.FactorType {
	var out []cdom.FactorType
	for _, e := range book.Discoverable() {
		if isSupportedAnalyticsFactor(e.Name) {
			out = append(out, e.Name)
		}
	}
	return out
}

// supportedDiscoverableFactors 是发现列表与观测覆盖的交集投影（保持声明序）。
func supportedDiscoverableFactors(discoverable map[cdom.FactorType]bool) []string {
	out := make([]string, 0, len(discoverable))
	for _, f := range factoranalytics.SupportedFactors() {
		if discoverable[f] {
			out = append(out, string(f))
		}
	}
	return out
}

func parseAnalyticsWindow(c *gin.Context) (time.Time, time.Time, bool) {
	now := time.Now().UTC()
	end, err := parseDateOr(c.Query("end"), now)
	if err != nil {
		httpserver.Fail(c, http.StatusBadRequest, err.Error())
		return time.Time{}, time.Time{}, false
	}
	start, err := parseDateOr(c.Query("start"), end.Add(-factorAnalyticsDefaultWindow))
	if err != nil {
		httpserver.Fail(c, http.StatusBadRequest, err.Error())
		return time.Time{}, time.Time{}, false
	}
	if end.Before(start) || end.Sub(start) > factorAnalyticsMaxWindow {
		httpserver.Fail(c, http.StatusBadRequest, "invalid date window")
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

// parseDateOr 解析 YYYY-MM-DD；空串用默认值，格式错误返回错误（不静默改窗口）。
func parseDateOr(raw string, fallback time.Time) (time.Time, error) {
	if raw == "" {
		return fallback, nil
	}
	t, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q: want YYYY-MM-DD", raw)
	}
	return t, nil
}

func supportedFactorNames() []string {
	factors := factoranalytics.SupportedFactors()
	out := make([]string, 0, len(factors))
	for _, f := range factors {
		out = append(out, string(f))
	}
	return out
}

func lastDate(dates []time.Time) string {
	if len(dates) == 0 {
		return ""
	}
	return dates[len(dates)-1].Format("2006-01-02")
}
