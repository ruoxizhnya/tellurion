package main

// ServerDeps bundles all service dependencies that registerRoutes
// (and the HTTP handlers it wires) need. Replacing 16 positional
// parameters with a struct makes the dependency graph explicit,
// keeps call sites readable, and lets new dependencies be added
// without changing every caller (S7-P2-4, ODR-043).
//
// Construction happens in main() via the builder functions in
// setup.go; the struct is then passed by pointer to registerRoutes.

import (
	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/spf13/viper"
	"tellurion/internal/orchestrationworker"
	"tellurion/pkg/auth"
	"tellurion/pkg/backtest"
	"tellurion/pkg/observability"
	"tellurion/pkg/risk"
	"tellurion/pkg/storage"
	"tellurion/pkg/strategy"
	"tellurion/pkg/trading"
)

type ServerDeps struct {
	// Core backtest engine — serves /backtest, /backtest/:id/report, etc.
	Engine *backtest.Engine

	// EngineRegistry — K10 内核路由注册表（装配期注册 go 内核，
	// 同步 / 异步 job / batch 经 Resolve 按 RunSpec.kernel 取 runner）。
	// 未注册内核 fail-closed，无静默回退（FR-1.3）。
	EngineRegistry *contracts.EngineRegistry

	// MarketRouter — D7 市场 → 内核 路由表（配置 key `kernel_routing.markets`，
	// 如 `CN: go` / `US: nautilus`）。同步回测端点在**路由之前**把请求里的
	// `market` 解析成内核名写进既有的 `kernel` 字段；未登记市场 fail-closed
	// （400 点名 + 已登记集合），不静默回退 go 内核。
	//
	// 允许为 nil（= 未装配路由表）：此时**不带 market** 的存量请求行为不变，
	// 带 market 的请求在 ResolveRunTarget 处被拒 —— 「删掉映射配置」的效果是
	// 带市场的请求变红，而不是服务起不来。
	MarketRouter *contracts.MarketRouter

	// JobService — async backtest job management (POST /backtest).
	JobService *backtest.JobService

	// TaskClient — 编排任务面客户端（SVC-ORCH-G3）。非 nil 时异步入口把
	// 创建请求提交给编排服务；nil = 未配置 ORCHESTRATION_URL，走本地旧路径。
	TaskClient *orchestrationworker.Client

	// WFEngine — walk-forward analysis (POST /walkforward).
	WFEngine *backtest.WalkForwardEngine

	// WFTradingDays — walk-forward 的交易日历来源（与 WFEngine 的
	// SetTradingDaysSource 是同一份）。POST /api/walkforward 用它签发/复判
	// 测试窗锁（V-27.P3）：锁必须和引擎的切窗看同一份日历。nil = 未装配，
	// 该端点 fail-closed 503，而不是跳过锁定照常出报告。
	WFTradingDays tradingDaysSource

	// BatchEngine — batch backtests (POST /batch/backtest).
	BatchEngine *backtest.BatchEngine

	// PluginLoader — strategy plugin hot-swap (GET /plugins, POST /plugins/reload).
	PluginLoader *strategy.PluginLoader

	// AuthSvc — JWT + RBAC (POST /api/auth/*). nil-safe: when JWT is
	// not configured, the service runs in "disabled" mode.
	AuthSvc *auth.Service

	// RiskManager — in-process risk manager (P1-15, /api/risk/*).
	RiskManager *risk.RiskManager

	// RouterEngine — V-42 `I-V42.P1` 的生产启用管线（模型工件 → 后处理 → 门禁 →
	// Activate → Route）。nil = 未配置 `router.model_path`：决策端点 503，
	// 不返回候选权重，更不返回分配。
	RouterEngine routerDecisionEngine

	// RiskGate — 订单报送前的同步裁决闸门（P1a④，ODR-075 D1）。
	// 手工下单（POST /api/execution/orders）在调用 trader 之前必须过它；
	// nil = 未装配 —— 该端点 fail-closed 返回 503，不做无闸门报送。
	RiskGate risk.RiskEngine

	// QuoteReader — 带 as-of 的参考价取数口（V-42.P4 输入新鲜度，E-V42-7）。
	// nil = 未接线：装配层不把新鲜度门声明成适用（并在启动日志点名缺哪一段），
	// 而不是让请求期悄悄跳过。
	QuoteReader risk.ReferenceQuoteReader

	// TradingCalendar — 交易日历取数口（交易时钟新鲜度用它把墙钟折成交易龄）。
	// nil = 未接线：新鲜度门同样不声明适用（缺日历只能按自然日计龄，那是另一套口径）。
	TradingCalendar risk.TradingCalendar

	// ExecutionTrader — broker HTTP 通道（P1-15, /api/execution/*）。
	ExecutionTrader trading.LiveTrader

	// EmergencyToken — bearer token for the kill-switch endpoint
	// (POST /api/execution/emergency-flatten). Empty disables the endpoint.
	EmergencyToken string

	// Metrics — the four ADR-017 §1 core metrics, exposed at /metrics.
	Metrics *observability.Metrics

	// Logger — structured logger shared across all handlers.
	Logger zerolog.Logger

	// Viper — config reader, used by registerRoutes to load the
	// default suitability profile and large-trade reporter config.
	Viper *viper.Viper

	// Store — L0-3 (ADR-022 §5): the Postgres store backs the read-only
	// Evidence API (GET /api/evidence/:content_hash), which resolves a
	// citation's content_hash to its unique archived source response in
	// `ingest.raw`. Work faces read data through this door instead of
	// keeping their own copy.
	Store *storage.PostgresStore
}
