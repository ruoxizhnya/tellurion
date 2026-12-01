package main

// handlers_factor_ledger.go —— 因子登记/签核的只读入口（I-V13.P3）。
//
// `POST /api/factor/registrations` 是写入门（登记产出 draft）；本文件的
// `GET /api/factor/registrations` 是它的读面，回答「现在有哪些因子可以被
// 引用、各自走到哪一步」。
//
// 口径只有一条：目录来自账本的 `Discoverable()`（发现规则只在 pkg/mining
// 一处实现），本文件不自己过滤：
//   - 未登记 → 根本不在账本里，查不到（不可发现）；
//   - draft / screened / validated → 进了全量目录但不在发现列表里，
//     对外不可见（未批准不对外）；
//   - approved / production → 可发现（active）；
//   - rolled_back → 可发现但标 deprecated（兼容期可读，消费方必须告警）；
//   - retired → 不可发现（仅治理审计在账本全量目录里可见）。
//
// 读面 fail-closed：账本未接线或库不可读时返回 503，不返回空列表 ——
// 「查不到」与「一个都没有」是两件事，后者会让调用方以为治理面是空的。

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/ruoxizhnya/tellurion-kit/httpserver"

	"tellurion/pkg/mining"
)

// FactorLedgerHandler serves GET /api/factor/registrations.
type FactorLedgerHandler struct {
	ledger *factorLedger
	logger zerolog.Logger
}

// NewFactorLedgerHandler 构造读入口。ledger 可为 nil（未接库）：路由照常
// 注册、请求时 503，与 factor registration 写入门同款约束。
func NewFactorLedgerHandler(ledger *factorLedger, logger zerolog.Logger) *FactorLedgerHandler {
	return &FactorLedgerHandler{
		ledger: ledger,
		logger: logger.With().Str("component", "factor_ledger_handler").Logger(),
	}
}

// RegisterRoutes wires the factor-ledger read entry.
func (h *FactorLedgerHandler) RegisterRoutes(router *gin.Engine) {
	router.GET("/api/factor/registrations", h.list)
}

type factorLedgerResponse struct {
	Factors []mining.CatalogEntry `json:"factors"`
	Count   int                   `json:"count"`
}

func (h *FactorLedgerHandler) list(c *gin.Context) {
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

	entries := book.Discoverable()
	if entries == nil {
		entries = []mining.CatalogEntry{}
	}
	c.JSON(http.StatusOK, factorLedgerResponse{Factors: entries, Count: len(entries)})
}
