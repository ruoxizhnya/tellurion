package main

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/spf13/viper"
	"tellurion/cmd/analysis/wiring"
	"tellurion/internal/champion"
	"tellurion/internal/factoranalytics"
	"tellurion/internal/listingseed"
	"tellurion/pkg/backtest"
	"tellurion/pkg/bootstrap"
	"tellurion/pkg/compliance"
	"tellurion/pkg/domain"
	"tellurion/pkg/observability"
	"tellurion/pkg/risk"
	"tellurion/pkg/strategy"
	"tellurion/pkg/trading/reconciliation"
	// 注册内置表达式策略 expression_template。agent 侧 HTTP 化后无法再在
	// 自己进程里注册策略（QT-17 S3-c-3），只能提交 strategy=expression_template
	// + strategy_params；不导入本包时该名字在注册表里不存在，请求必然
	// strategy not found。
	_ "tellurion/pkg/strategy/expression"
	_ "tellurion/pkg/strategy/plugins"
)

// httpClient wraps the outbound data-service / ai-service calls.
// （原先还列了 ai-service，该服务于 2026-09-18 删除，见 TASKS P2-5。） Sprint 6 P0-3: HTTPTransport propagates the
// per-request X-Request-ID from the inbound request context to
// downstream calls AND records an observation in
// http_client_requests_total{service="data",status=...}.
//
// AI 拆仓阶段 1：client 本体上收 internal/bootstrap（cmd/ai 共享同一份）。
var httpClient = bootstrap.HTTPClient

// main is the composition root for the analysis service. It wires
// together all services via the builder functions in setup.go and
// orchestrates startup + graceful shutdown. S7-P2-3 (ODR-043): the
// 381-line main() was split into focused builders so this function is
// now a thin orchestrator (~35 lines).
func main() {
	logger := initLogger()
	m := initMetrics(logger)
	v := loadConfig(logger)

	// 出站地址启动期体检：宿主机上若还留着容器 DNS（data-service 等），
	// 在这里点名该注入的 env 并退出，而不是等第一条业务请求远处报错。
	// ai_service.url 是可选下游，不在此列（首次反代调用时解析并报错）。
	if err := validateOutboundEndpoints(v, logger); err != nil {
		logger.Fatal().Err(err).Msg("outbound endpoint configuration invalid")
	}

	// store 在 Boot 前构造：eventstore 模块复用它的 pool（一个进程一个池）。
	store := initStore(v, logger)

	// D3 因子定义库投影：启动时把内置种子定义幂等 upsert 进
	// factor_definitions（库与内存同源）。该表是治理/审计的持久投影，
	// 读路径在内存注册表——投影失败不阻断启动（kill-switch 同款降级），
	// 但必须吵：投影缺失会让 D4 治理/审计拿到空库。
	syncCtx, syncCancel := context.WithTimeout(context.Background(), 15*time.Second)
	if err := store.SyncFactorDefinitions(syncCtx, domain.BuiltinFactorDefinitions); err != nil {
		logger.Error().Err(err).Msg("factor definitions sync failed; factor_definitions projection may be missing/stale")
	}
	syncCancel()

	// ─── 内核接管装配（K1 切片 3）─────────────────────────────────────
	// engine / riskManager / executionTrader / dataAdapter 的构造与注入
	// 顺序由 BootOrder 决定（eventstore→clock→data-engine→portfolio→
	// risk-engine→exec-engine→strategy-runtime→indicators→exec-algo→msgbus，
	// 见 pkg/kernel/interfaces.go 的冻结契约）；接管前的硬编码顺序
	// （buildBacktestEngine → buildRiskManager → buildExecutionTrader →
	// initStore → Set* 散装注入）就此退役。失败 fail-fast：内核是承重
	// 组件，装配不起来就不该对外提供服务。
	ak, err := assembleKernel(v, store, logger)
	if err != nil {
		logger.Fatal().Err(err).Msg("kernel assembly failed")
	}
	engine := ak.Wiring.Engine
	httpProvider := ak.Wiring.Provider
	riskManager := ak.Wiring.RiskManager
	executionTrader := ak.Wiring.ExecutionTrader

	// CORE-V2-P1A-ENGINE-VERSION-STAMP：启动日志说清「这个进程的执行核标签」
	// 与它从哪来。退化时点名「三个来源都缺」—— 只报一个 devel 会让人以为
	// 数据没跑对，而真正的问题是构建没注入。
	engineVersion, engineVersionSource := backtest.EngineVersionStamp()
	if err := backtest.ValidateEngineVersionStamp(engineVersion); err != nil {
		logger.Warn().
			Str("engine_version", engineVersion).
			Str("engine_version_source", engineVersionSource).
			Msg("engine version stamp is degenerate — 留痕无法反查到构建；" +
				"发行构建须注入 -X tellurion/pkg/backtest.versionOverride=<commit>，" +
				"缺的来源：versionOverride / vcs.revision / 模块版本")
	} else {
		logger.Info().
			Str("engine_version", engineVersion).
			Str("engine_version_source", engineVersionSource).
			Msg("engine version stamp resolved")
	}

	// CORE-LISTING-SEED-UNWIRED：上市/退市日历的生产接线（data 服务
	// `GET /api/v1/stocks/listing-windows`，见 internal/listingseed）。
	//
	// 失败不阻断启动：取数不可用时**不合成**任何窗口，引擎保持既有空日历
	// 行为（不过滤票池），状态读面 /api/listing-windows/status 如实报
	// degraded=true + pool_source=current。绝不能把「没取到」翻译成
	// 「整批股票都在市」—— 那正是幸存者偏差本身。
	// CORE-DATA-URL-SINGLE-DEFAULT：地址与装配腿同源。启动前
	// validateOutboundEndpoints 已硬校验该键，这里的错误只可能来自
	// 程序内部误用（例如测试直接调 main 路径）——如实记错并跳过种子，
	// 不拿空/猜的地址去发请求。
	listingBase, listingBaseErr := dataServiceURL(v)
	if listingBaseErr != nil {
		logger.Error().Err(listingBaseErr).Msg("listing windows seed skipped: data_service.url unresolved")
	}

	// CORE-V2-P1A-RESOLVE-AUTH：配了 data_service.token 时启动期探一次
	// /datasets/resolve。401/403 ⇒ 拒绝启动（fail-fast），不让配错凭证的
	// 部署跑到第一批 run 才表现为「数据版本未登记」。只拦鉴权失败：连不上
	// 或其它状态码不拦（启动顺序归编排）。
	if token := strings.TrimSpace(v.GetString("data_service.token")); token != "" && listingBaseErr == nil {
		probeCtx, cancelProbe := context.WithTimeout(context.Background(), 10*time.Second)
		probeErr := probeDataServiceToken(probeCtx, listingBase, token, httpClient, logger)
		cancelProbe()
		if probeErr != nil {
			logger.Fatal().Err(probeErr).Msg("data service token rejected at startup (/datasets/resolve)")
		}
	}
	listingLoader := listingseed.NewLoader(listingBase, v.GetString("data_service.token"), logger)
	if listingBaseErr == nil && listingLoader != nil {
		// 启动期硬上限：Refresh 内部 20s 超时 + 2 次重试，最坏会拖到
		// 一分钟；启动路径只等一个上限，拿不到就按 degraded 起服务。
		listingCtx, cancelListing := context.WithTimeout(context.Background(), 20*time.Second)
		listingSnap, listingErr := listingLoader.Refresh(listingCtx)
		cancelListing()
		if listingErr != nil {
			logger.Error().Err(listingErr).
				Msg("listing windows seed unavailable at startup; backtest universe stays unfiltered (pool_source=current)")
		} else {
			engine.SetListingWindows(listingSnap.Windows)
		}
	}

	alertManager, alertLoop, err := buildAlertSystem(v, store, executionTrader, riskManager, logger)
	if err != nil {
		logger.Fatal().Err(err).Msg("alert system wiring failed")
	}

	authSvc := initAuth(v, store, logger)

	// walk-forward 的每个窗口拿一个**独立装配**的 Engine 实例。
	//
	// 这条**不是**缓存隔离的要求（QT-12 已把引擎级可变运行态搬进 per-run 的
	// runContext，共享单例不再串扰 —— 原来写在这里的理由已经修掉了，别再
	// 把它读成约束）。保留工厂是因为窗口要一份干净的 state store 与桥接组件。
	//
	// 装配面实测（2026-10-23，QT-13 自审时逐 setter 对过）：这份工厂 +
	// setup.go 那层的 SetDataAdapter/SetStore/SetRunObserver，与主引擎在
	// `cmd/analysis/wiring/modules_analysis.go` 里拿到的**是同一组**（NewEngine +
	// Store + DataAdapter + RiskManager + LiveTrader + RunObserver）。
	// 曾经记在这里的「窗口引擎没有 provenance writer / adjStore」是错的：
	// 那两个端口都从 `e.store` 自动派生（`provenanceSink()` /
	// `adjustmentStore()`），而工厂设了 store —— 窗口的 run 今天既写留痕也
	// 冻结复权基准。真正缺的日内取数通道（`SetRouter` / D6 预热）已由
	// QT-64 补齐：主引擎与窗口引擎都经 `wiring.AttachMarketDataRouter`
	// 这同一个装配函数拿到进程内唯一的 Router（`ak.Wiring.Router`）。
	newEngine := func() (*backtest.Engine, error) {
		eng, err := backtest.NewEngine(v, httpProvider, logger)
		if err != nil {
			return nil, err
		}
		eng.SetRiskManager(riskManager)
		// V3 M4 T4：与主引擎同一个模型推理宿主实例（nil = 未启用 ⇒ 不接线）。
		// 漏掉这一条，walk-forward 每个窗口的 run 起点都不会判模型路径。
		if ak.Wiring.Model != nil {
			eng.SetModelDecider(ak.Wiring.Model)
		}
		// QT-51：实盘通道经装配层适配成 execution.ExecutionPort 再注入；
		// 回测包不再认识 pkg/trading。
		// SVC-CORE-BROKER-RETIRE：core 只有 broker HTTP 一条通道，主引擎与
		// 窗口引擎共用同一个 Trader 适配结果。
		wiring.AttachLiveTrader(eng, executionTrader)
		eng.SetStore(store)
		// V-36：与主引擎同一条熔断观测接线（阈值 → 每交易日 Observe → 触发落库）。
		// 只接主引擎的话，walk-forward / 批量那条路仍会「阈值不可判」，而批量
		// 恰恰是最容易跑出大回撤的路径。
		if err := wiring.AttachBreakerObserver(eng, ak.Wiring.RiskPolicy, store, logger); err != nil {
			return nil, err
		}
		// V-35.P3：换手记账与主引擎同一条接线。walk-forward / 批量每个窗口
		// 都有自己的成交，漏掉这一条会让窗口 run 的换手账一行没有。
		if err := wiring.AttachTurnoverRecorder(eng, v, store, logger); err != nil {
			return nil, err
		}
		// CORE-LISTING-SEED-UNWIRED：窗口引擎与主引擎共用同一份上市日历
		// 快照。漏掉这一条，walk-forward 的每个窗口都会退回「按今天名单
		// 回测历史」—— 而主引擎看起来已经修好了偏差，更难发现。
		if listingLoader != nil {
			eng.SetListingWindows(listingLoader.Windows())
		}
		// QT-64：与主引擎同一条取数通道（D6）。nil Router 由装配函数
		// 显式 Warn，不允许窗口引擎静默退化成「无日内数据」。
		wiring.AttachMarketDataRouter(eng, ak.Wiring.Router, logger)
		// CORE-V2-W5-V30-P6：窗口引擎与主引擎同一个审计落地面。只给主引擎
		// 注入的话，walk-forward（批量）那条路的越权仍然"拒绝发生、库里无痕"。
		eng.SetPITAuditSink(ak.Wiring.PITAuditSink)
		// QT-66：与主引擎同一条规则 hash 取数接线（裁-10）。未接 = 窗口 run 也失败，
		// 不再退化成「provenance 里的 risk_rules_hash 恒空」。
		if err := wiring.AttachRiskRulesFromConfig(eng, v, logger); err != nil {
			return nil, err
		}
		return eng, nil
	}

	// DataAdapter 由 data-engine 模块构造（Boot 第 3 位）—— 传进来复用，
	// 不在此重建（否则同一进程两条 adapter 实例 = 双真相）。m 传入用于
	// NT 侧车 round-trip 观测接线（K16 ②）。
	// D7 市场路由表：配置驱动（`kernel_routing.markets`，如 CN: go / US: nautilus），
	// 新市场接入 = 加一条配置，不改路由代码（蓝图 §2.1 热转换语义第 2 条）。
	// 配置节缺失 ⇒ 空表（合法）：不带 market 的存量请求行为不变，带 market 的
	// 请求在请求处理时被拒（400）。畸形配置（空内核名 / 归一后冲突）在装配期
	// 直接 Fatal —— 带病配置不该对外提供服务。
	// DBT-06：这份路由表同时喂同步端点（registerBacktestRoutes）与异步
	// run_spec 创建（buildAsyncRunSpec）——两条路径共用同一映射实现。
	marketRouter, err := contracts.NewMarketRouter(
		v.GetStringMapString("kernel_routing.markets"))
	if err != nil {
		logger.Fatal().Err(err).Msg("invalid kernel_routing.markets config")
	}
	logger.Info().Strs("markets", marketRouter.Markets()).
		Msg("market routing table assembled (D7) — unregistered markets are refused, never fallen back")

	ds := buildDataServices(store, engine, ak.Wiring.Adapter, logger, newEngine, m, marketRouter)

	// K3 注册（2026-12-09）：事件内核进入路由表，`kernel:"event_kernel"` 不再 400。
	// 权威归属不变（K3 权威切换另立）；reference 产物落 quant.reference_runs
	// （切片 D），阶段来自 engine.authority_phase（默认 k3_before）。
	authorityPhase, err := backtest.AuthorityPhaseFromConfig(v)
	if err != nil {
		logger.Fatal().Err(err).Msg("invalid engine.authority_phase config")
	}
	if err := wiring.RegisterEventKernel(ds.EngineRegistry, ak.Wiring.Router, store, authorityPhase, logger); err != nil {
		logger.Fatal().Err(err).Msg("event_kernel registration failed")
	}
	pluginLoader := initStrategyAndPlugins(v, logger)

	// V-42.P1（E-V42-5）：生产模型工件的装配。`router.model_path` 为空 =
	// 未配置（决策端点 503）；配置了但工件不合法 = 启动失败（不带坏工件跑）。
	// 参数包目录当前没有生产来源，传 nil：P6 第四条件保持 false，Activate 拒绝。
	routerEngine, err := wiring.BuildRouterRuntime(v, logger, nil)
	if err != nil {
		logger.Fatal().Err(err).Msg("invalid router.model_path config")
	}

	// AI 拆仓阶段 1（ADR-027 §5 第 8 步前置切片）：Copilot / pipeline /
	// explore / tools 四族 handler 随 ai-service 迁出，本服务对这四族
	// 路由改 HTTP 反代（见 handlers_ai_proxy.go），前端零改动。装配侧
	// 相应移除 buildCopilot / buildToolsRegistry / 各 adapter 与
	// gene_pool pools —— 它们现在住在 cmd/ai。

	deps := &ServerDeps{
		Engine:          engine,
		EngineRegistry:  ds.EngineRegistry,
		MarketRouter:    marketRouter,
		JobService:      ds.JobService,
		TaskClient:      ds.TaskClient,
		WFEngine:        ds.WFEngine,
		WFTradingDays:   ds.WFTradingDays,
		BatchEngine:     ds.BatchEngine,
		PluginLoader:    pluginLoader,
		AuthSvc:         authSvc,
		RiskManager:     riskManager,
		RouterEngine:    routerEngine,
		RiskGate:        ak.Wiring.RiskGate,
		QuoteReader:     ak.Wiring.PortfolioReader,
		TradingCalendar: ak.Wiring.Adapter,
		ExecutionTrader: executionTrader,
		EmergencyToken:  v.GetString("trading.emergency_token"),
		Metrics:         m,
		Logger:          logger,
		Viper:           v,
		Store:           store,
	}

	// AUD-29: gin's run mode comes from server.gin_mode and is applied
	// exactly once, here, before the router exists.
	applyGinMode(v, logger)

	// 内核已在上方 Boot（接管装配）——影子启动随切片 3 删除。

	router := buildRouter(authSvc, v, logger)
	registerRoutes(router, deps)
	// REV-23(11)：alertLoop 此前是唯一没有 cancel 路径的后台组件——
	// Start 收 Background ctx，优雅关停停不掉它（loop 只在进程退出时
	// 随之消亡）。对齐 reconWorker 的局部不变量：每个后台组件都有
	// cancel 路径。stopAlert 在 shutdown 段与 stopRecon 相邻调用。
	alertCtx, stopAlert := context.WithCancel(context.Background())
	go alertLoop.Start(alertCtx)

	// CORE-RESULT-RETENTION：结果面保留期清理（明细 90 天 / 汇总与
	// provenance 365 天）。默认启用，可用 result_retention.enabled=false
	// 或 RESULT_RETENTION_ENABLED=false 临时停；dry_run 只输出候选不写库。
	retentionLoop := buildResultRetention(v, store, logger)
	var stopRetention context.CancelFunc
	if retentionLoop != nil {
		var retentionCtx context.Context
		retentionCtx, stopRetention = context.WithCancel(context.Background())
		go retentionLoop.Start(retentionCtx)
	}

	// K16 ⑤：资金对账 worker 的生产接线（此前 ReconciliationWorker /
	// AlertDispatcher 零生产构造点）。enabled 未配置 → worker 为 nil，
	// /api/reconciliation 路由照常注册、请求 503（与 alerts 路由同一姿态）；
	// 启用时差异逐条经 alert.ReconciliationDispatcher 进告警通道集
	// （log + webhook，与风控告警同通道）。
	reconWorker := buildReconciliation(v, alertManager, executionTrader, logger)
	registerAuxRoutes(router, alertLoop, reconWorker, listingLoader, logger)
	var stopRecon context.CancelFunc
	if reconWorker != nil {
		var reconCtx context.Context
		reconCtx, stopRecon = context.WithCancel(context.Background())
		go reconWorker.Start(reconCtx)
	}

	srv := startHTTPServer(router, v, logger)

	sig := waitForShutdown()
	logger.Info().Str("signal", sig.String()).Msg("Shutdown signal received; beginning graceful drain")

	// 对账 worker 先于内核关停停止：worker tick 可能正持一笔对账，别让它
	// 撞上后面的 store.Close()。
	if stopRecon != nil {
		stopRecon()
	}
	// 保留期清理先停：一个在途 pass 最多处理 batch_size 个 run，每个 run
	// 一个短事务；cancel 后不再开始新 pass，避免撞上 store.Close()。
	if stopRetention != nil {
		stopRetention()
	}
	// alertLoop 同理（REV-23(11)）：评估 tick 可能正写历史/派发 webhook，
	// 先停再关连接池。Start 对 cancel 的响应是 select ctx.Done，最多
	// 一个在途评估完成后退出。
	stopAlert()

	// ─── 内核关停（K1 切片 3；时序裁决继承切片 2）─────────────────────
	// 必须早于 gracefulShutdown：后者 phase 4 会 store.Close() 关掉连接池，
	// 而 kernel.shutdown 要落 audit.message_log —— 落库时 pool 必须还活着。
	// 内核内部顺序：先发 kernel.shutdown（msgbus/eventstore 仍运行），再按
	// BootOrder 逆序停（msgbus 最先停、eventstore 最后停）。见 kernel.go 的
	// 「时序裁决」注释与其单测 TestShutdownPublishesBeforeStoppingMsgBus。
	shutdownKernel(ak.Kernel, logger)

	gracefulShutdown(srv, alertManager, store, logger)
}

// registerAuxRoutes 是 main() 在 registerRoutes 之外的第二批路由接线：
// alerts（K16 告警历史/统计/强制检查）、reconciliation（对账 4 端点）与
// listing-windows 状态（CORE-LISTING-SEED-UNWIRED 的偏差标记读面）。
//
// 为什么单独抽成一个函数：契约护栏（routes_contract_test.go，REV-13）要装配
// **与生产完全一致**的路由表才能和 docs/openapi.yaml 双向对拍。此前这两族
// 直接写在 main() 里，测试路径摸不到 —— 护栏看到的会是一份「少了两个族」的
// 假快照，漂移照样漏。抽出来后 main 与测试调用同一个入口，新增第三族时
// 只要接进这里，护栏自动覆盖。
func registerAuxRoutes(router *gin.Engine, alertLoop *PeriodicAlertLoop, reconWorker *reconciliation.ReconciliationWorker, listingLoader *listingseed.Loader, logger zerolog.Logger) {
	registerAlertRoutes(router, alertLoop)
	NewReconciliationHandler(reconWorker, logger).RegisterRoutes(router)
	NewListingStatusHandler(listingLoader).RegisterRoutes(router)
}

func registerRoutes(router *gin.Engine, deps *ServerDeps) {

	// Legacy HTML UI (cmd/analysis/static/) retired in AUD-33 (2026-09-22,
	// the ③ stage of the AUD-18 staged-retirement ruling). web/ is the only
	// frontend now: nginx serves it on host port 8080 (AUD-32) and it reaches
	// this service only through /api/*.
	//
	// Do NOT re-add a catch-all "/" or a /static mount here. This service is
	// an API; if it also answers "/" with HTML, the two frontends silently
	// diverge again -- and deps_test.go's mustNotHave guard will fire.

	healthHandler := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":    "healthy",
			"service":   "analysis-service",
			"timestamp": time.Now().Format(time.RFC3339),
		})
	}
	// X-PROBE-CANONICAL-HEALTHZ（2026-11-13）：12 仓统一探针名是 /healthz。
	// /health 与 /api/health 保留一个兼容周期作为 deprecated 别名（滚动升级
	// 期间旧编排还在打它们，删早了会整批判 unhealthy），响应体与 /healthz
	// 同构，只多 Deprecation/Warning 头；删除别名另立单。
	deprecatedHealthHandler := func(c *gin.Context) {
		c.Header("Deprecation", "true")
		c.Header("Warning", `299 - "/health is deprecated; use /healthz"`)
		healthHandler(c)
	}
	router.GET("/healthz", healthHandler)
	router.GET("/health", deprecatedHealthHandler)
	// /api/health 是同一个探针的 /api 版本。它必须存在：dev 下前端只代理
	// /api，不挂这个别名前端探不到；同时它也是老镜像 HEALTHCHECK 的路径。
	router.GET("/api/health", deprecatedHealthHandler)

	// 就绪探针：/healthz 只看进程活着，/readyz 还要看「库能连 + 启动建表到位」。
	// 库断开时这里 503、/healthz 仍 200 —— 负载均衡摘流量，但不重启进程。
	registerReadiness(router, deps.Store, deps.Logger, pitAuditAvailability(deps.Engine))

	// Sprint 6 P0-3: /metrics endpoint exposing the four ADR-017 §1
	// core metrics + Go runtime collectors. Unauthenticated by
	// design — the metrics scraper runs on the same network and
	// ADR-017 §2 (P1-2) will add an authn boundary separately.
	router.GET("/metrics", observability.Handler(deps.Metrics))

	// CORE-API-V1-INDEX（2026-11-13）：索引从 router.Routes() 生成，分
	// 「现代 API / legacy 兼容别名（deprecated）」两段。旧实现只写死 5 条
	// 裸路径，机器读到的自描述既缺主面也分不清兼容别名。生成放在请求时，
	// 索引永远等于此刻路由表 —— 后注册的族不会漏。
	router.GET("/api/v1", apiV1IndexHandler(router))

	// P2-17: OpenAPI 3.0 spec + Swagger UI. The spec is embedded
	// from docs/openapi.yaml (via docs/embed.go) and served at
	// /api/openapi.yaml; the Swagger UI is served at /api/docs.
	registerOpenAPIRoutes(router)

	registerProxyRoutes(router, httpClient, deps.Viper, deps.Logger)
	// 市场指数读数：`market.index_daily` 的 owner 是 core（裁决 ⑰），退役时随
	// cmd/data 删掉的读链在这里本地供数，不再反代 data-service（那条路由不存在，
	// 反代只会 404 → 502）。未接库时路由照常注册、请求 503。
	var indexReader indexDailyReader
	if deps.Store != nil && deps.Store.DB() != nil {
		indexReader = deps.Store
	}
	registerMarketIndexRoutes(router, indexReader, deps.Logger)
	// 选股读面（2026-11-12 裁）：分析语义归 core，本地供数，不再反代 data 的
	// `/screen`（那条路由从来不存在）。未接库时路由照常注册、请求 503。
	var screenReader screenFundamentalsReader
	if deps.Store != nil && deps.Store.DB() != nil {
		screenReader = deps.Store
	}
	registerScreenRoutes(router, screenReader, deps.Logger)
	// 基本面读面（归属裁决 2026-11-12）：`stock_fundamentals` 是 core 自己的表，
	// 读回 public；数据服务那条 `market.stock_fundamentals` 读路径已删除。
	// 未接库时路由照常注册、请求 503。
	var fundamentalReader fundamentalReader
	if deps.Store != nil && deps.Store.DB() != nil {
		fundamentalReader = deps.Store
	}
	registerFundamentalRoutes(router, fundamentalReader)
	// QT-72：X0 读面端口。与下面 factorRegistrationStore / referenceDataStore
	// 同一约束 —— nil *PostgresStore 装进接口会变成「非 nil 接口 + nil 指针」，
	// 到 handler 里才 panic；未接库时路由照常注册、请求时 503。
	var provenanceReader backtestProvenanceReader
	if deps.Store != nil && deps.Store.DB() != nil {
		provenanceReader = deps.Store
	}
	// QT-32 K11：AI 产物的回测入口闸门。未启用/未配置 = nil 闸门，非空
	// strategy_ref 在入口被拒（503），内置策略路径不受影响。
	strategyAssetGate, gateErr := wiring.LoadStrategyAssetGate(deps.Viper, deps.Logger)
	if gateErr != nil {
		deps.Logger.Fatal().Err(gateErr).Msg("strategy asset gate wiring failed")
	}
	registerBacktestRoutes(router, deps.Engine, deps.EngineRegistry, deps.JobService, deps.MarketRouter, deps.TaskClient, provenanceReader, deps.Logger, strategyAssetGate)
	// QT-78：R2 分析产物读面（core 自持 quant.run_analysis_artifacts）。
	// 与上面同款：未接库时路由照常注册、请求时 503。
	var artifactReader analysisArtifactReader
	if deps.Store != nil && deps.Store.DB() != nil {
		artifactReader = deps.Store
	}
	registerAnalysisArtifactRoutes(router, artifactReader, deps.Logger)
	registerWalkForwardRoutes(router, deps.WFEngine, deps.WFTradingDays, deps.Logger)
	registerBatchRoutes(router, deps.BatchEngine, deps.Logger)
	registerStrategyRoutes(router)
	registerDatasourceRoutes(router, deps.Engine)
	// SVC-CORE-DATA-RETIRE（2026-11-08）：/api/factors/* 的归因读面依赖
	// dividends / splits / ohlcv 明细，随数据面一并退役；因子登记写入面
	// （下方 factorRegistrationStore）保留。
	// QT-50 ③ 第 6 类粗粒度动作：因子登记写入门。未接库（零值 store）时
	// 路由照常注册、请求时 503（newMinimalDeps 约束）。注意先判 pool 再装
	// 接口——nil *PostgresStore 装进接口会变成「非 nil 接口 + nil 指针」，
	// 到 handler 里才 panic。
	var factorRegStore factorRegistrationStore
	var factorRegLoader factorRegistrationLoader
	if deps.Store != nil && deps.Store.DB() != nil {
		factorRegStore = deps.Store
		factorRegLoader = deps.Store
	}
	NewFactorRegistrationHandler(factorRegStore, deps.AuthSvc, deps.Logger).RegisterRoutes(router)
	// I-V13.P3：登记/签核的只读入口。账本每次请求从库重建（ADR-045 D1），
	// 已批准的版本无需重启即可被发现（ADR-045 D3 / E-V13-2）。
	factorLedger := newFactorLedger(factorRegLoader)
	NewFactorLedgerHandler(factorLedger, deps.Logger).RegisterRoutes(router)
	// B-05（2026-11-12）：因子分析读面（因子列表 / 分位收益 / IC）与计算触发。
	// 读面只依赖 store；计算触发额外需要取数面（沿用引擎的 provider）与
	// PIT 基本面快照（同一个 *PostgresStore）。任一缺失时路由照常注册、
	// 触发端点返回 503，不把「没接线」伪装成「没数据」。
	// I-V13.P3：发现/计算还必须经过登记账本 —— 未登记不可发现、未批准不
	// 对外、草稿参与计算硬失败（不跳过、不回退内置种子定义）。
	var factorAnalyticsStoreImpl factorAnalyticsStore
	var factorComputer *factoranalytics.Computer
	if deps.Store != nil && deps.Store.DB() != nil {
		factorAnalyticsStoreImpl = deps.Store
		if provider := deps.Engine.MarketDataProvider(); provider != nil {
			factorComputer = factoranalytics.NewComputer(provider, deps.Store, deps.Store)
		}
	}
	NewFactorAnalyticsHandler(factorAnalyticsStoreImpl, factorComputer, factorLedger, deps.Logger).RegisterRoutes(router)
	// I-V43.P1 / I-V44.P6：阶段与 V1 冻结的只读面。冻结状态每次请求从库重放
	// （不缓存）；阶段来源归 strategy 登记面，本仓只做投影 —— 未接线时路由
	// 照常注册、请求时 503，不返回「未冻结」或空阶段。
	var championFreeze *champion.V1Freeze
	if deps.Store != nil && deps.Store.DB() != nil {
		if freezeStore, err := champion.NewPGFreezeStore(deps.Store.DB()); err == nil {
			championFreeze, _ = champion.NewV1Freeze(freezeStore)
		}
	}
	NewChampionHandler(championFreeze, newFactorStageSource(factorLedger, newChampionEvidencePackReader(deps.Logger)), deps.Logger).RegisterRoutes(router)
	// SVC-CORE-DATA-RETIRE（2026-11-08）：QT-67 的交易日历 / 上市窗口只读端点
	// 读 trading_calendar / stocks，两表已随数据面退役；该读面回归数据服务的
	// 已登记路由（G3 逐条处置），本进程不再注册。
	// QT-69：表达式静态校验 + 算子/字段目录（agent 的 pkg/expression 依赖
	// 交接件）。可用性探测只在池真装配时注入；否则目录字段报 unknown ——
	// 不把「没探测」冒充成「有数据」。与上面同款：nil store 路由照常注册。
	var exprAvailStore expressionAvailabilityStore
	if deps.Store != nil && deps.Store.DB() != nil {
		exprAvailStore = deps.Store
	}
	NewExpressionHandler(exprAvailStore, deps.Logger).RegisterRoutes(router)
	registerPluginRoutes(router, deps.PluginLoader, deps.AuthSvc)
	// AI 拆仓阶段 1（ADR-027 §5 第 8 步前置切片）：copilot / pipeline /
	// explore / tools 四族路由改反代到 ai-service。原进程内注册（registerCopilotRoutes
	// / registerPipelineRoutes / registerExploreRoutes / NewToolsHandler）
	// 已随 handler 文件迁往 cmd/ai。前端与 openapi 契约不变 —— 路径、
	// 宿主、端口全部维持原样。
	registerAIProxyRoutes(router, deps.Viper, deps.Logger)
	registerAuthRoutes(router, deps.AuthSvc, deps.Logger)

	// P1-15 (Sprint 6, ODR-021): risk + execution endpoints
	// absorbed from cmd/risk/main.go + cmd/execution/main.go.
	// Risk 仍是进程内 risk.RiskManager；执行通道是 broker HTTP
	// （SVC-CORE-BROKER-RETIRE，2026-11-10），HTTP 层仍是 thin shim。
	// QT-70：detect_regime 的粗粒度形状（symbol + 日期区间）需要服务端取数。
	// SVC-CORE-DATA-RETIRE（2026-11-08）：ohlcv 明细已随数据面退役，core 不再
	// 直查；未注入取数端口 ⇒ 该形状请求 503，内联 data 形状不受影响。
	// V-36.P3（E-V36-1）：熔断接管态的持久化读面。装配只在存储可见时发生；
	// 未接线 ⇒ GET /api/risk/breaker 503「未接线」，读失败 ⇒ 503 status=unknown，
	// 两者都不会返回 active=false（读不到绝不冒充未接管）。
	//
	// 启动时也读一次并落日志：重启后进程必须知道自己是否仍在接管态；unknown 要
	// 响亮记录（不是「干净启动」）。
	riskHandler := NewRiskHandler(deps.RiskManager, deps.Logger)
	// V-42.P1/P6：只有装配了模型工件才挂决策引擎；nil 时端点 503，不伪造决策。
	if deps.RouterEngine != nil {
		riskHandler.WithRouterEngine(deps.RouterEngine)
	}
	if deps.Store != nil {
		takeoverStore := wiring.NewBreakerTakeoverStore(deps.Store)
		riskHandler.WithBreakerTakeover(takeoverStore, risk.TakeoverScopeDefault)
		if view, err := risk.ReadTakeover(context.Background(), takeoverStore, risk.TakeoverScopeDefault); err != nil {
			deps.Logger.Error().Err(err).Str("breaker_takeover_status", string(risk.TakeoverUnknown)).
				Msg("breaker takeover state unreadable at startup — unknown 不等于未接管")
		} else {
			deps.Logger.Info().Str("breaker_takeover_status", string(view.Status)).
				Str("scope", view.Scope).
				Bool("active", view.Active).
				Msg("breaker takeover state restored from storage (V-36.P3)")
		}
	} else {
		deps.Logger.Warn().Str("breaker_takeover_status", "unwired").
			Msg("breaker takeover read face not wired (no postgres store) — 503, never reported as clear")
	}
	riskHandler.RegisterRoutes(router)
	// P2-3 (ODR-026): pass the emergency-flatten bearer token
	// through to the execution handler. Empty token disables the
	// kill-switch endpoint (returns 503 instead of 404).
	//
	// AUD-02 (ODR-065 H5): WithExecutionAuth gates the order-mutating
	// endpoints (POST /orders, POST /orders/:id/cancel) behind
	// RequireRole(trader, admin) — on both /api/execution/* and the
	// legacy root paths.
	// P1a④（ODR-075 D1）：手工下单与 ExecEngine.Submit 共用同一个同步裁决
	// 闸门。deps.RiskGate 为 nil 时 createOrder 返回 503（fail-closed），
	// 不留「没闸门就直接报送」的旁路。
	// V-42.P4：闸门链从 HTTP 入口被真的走到（顺序单点在 pkg/risk）。
	//
	// 2026-12-01 起手工单的硬边界门（V-33）与熔断门（V-36，**只裁决接管态**）真判：
	// 前者输入腿是 `CheckOrder` 同一份限额（`ManualOrderBounds`），后者是持久化接管态
	// （`quant.risk_breaker_state` + 读面）。接管态读面未接线（无 PG）的装配下，熔断门
	// 仍报 `not_evaluated` —— 两套适用集按「本链真的装了什么」选，不在运行期猜。
	// 冷静期（V-35.P1）同日接上持久化读面：`quant.risk_cooldown_state` 有 active ⇒ 拒，
	// 读不到 ⇒ 拒（未知不是未冷却），明确 clear ⇒ pass（它不依赖权益曲线，clear 是真结论）。
	// 流动性门（V-34，2026-12-01）的上限来源已由契约 `v0.22.0` 的
	// `parameter_bounds.participation_cap` 给出：登记了 ⇒ 声明适用（本链暂无 ADT
	// 取数口，门记 not_evaluated 点名缺读数）；未登记（nil）⇒ 门不在适用集，
	// 不是 503、也不是「参与率无限」。台账：CORE-V2-W5-V42-MANUAL-ORDER-SOURCES。
	var orderChain *risk.OrderChain
	stdGate, gateOK := deps.RiskGate.(*risk.StandardRiskEngine)
	switch {
	case deps.RiskGate == nil:
		// 无风控依赖的装配（最小装配/测试）：不接线，并在启动日志里说清
		// —— 这种装配下的响应没有 risk_chain，e2e 会如实报「未验证」。
		deps.Logger.Warn().Msg("risk gate not wired: order gate chain skipped (no RiskGate in deps)")
	case !gateOK:
		// 有风控但类型不对 = 装配错误，宁可起不来（缺闸门不等于放行）。
		deps.Logger.Fatal().Msg("manual-order bounds assembly failed: risk gate is not *risk.StandardRiskEngine")
	default:
		// 限额与 `CheckOrder` 同源：从同一个 StandardRiskEngine 的 Policy 取，
		// 不在装配层另读一份配置（否则权重上限会有两个真相）。
		manualBounds, boundsErr := risk.ManualOrderBounds(stdGate.Policy())
		if boundsErr != nil {
			// 拿不到权重上限或版本 ⇒ 不许装配这道门（宁可起不来，也不要悄悄判不了）。
			deps.Logger.Fatal().Err(boundsErr).Msg("manual-order bounds assembly failed")
		}
		chainCfg := risk.OrderChainConfig{Bounds: manualBounds}
		var applicable []risk.Gate
		// 流动性门（V-34）：适用性由治理面决定 —— `parameter_bounds.participation_cap`
		// 登记了才声明适用。本链还没有 ADT 取数口，所以门会记 `not_evaluated` 并点名
		// 缺读数（不阻塞下单）；**未登记（nil）时根本不进适用集**，也不 503 ——
		// 治理面没登记一个值不等于停机。
		if manualBounds.ParticipationCap != 0 {
			applicable = append(applicable, risk.GateLiquidity)
			deps.Logger.Info().
				Float64("participation_cap", manualBounds.ParticipationCap).
				Msg("manual-order liquidity gate declared applicable (participation_cap registered); ADT source not wired ⇒ not_evaluated")
		}
		breakerWired := false
		if deps.Store != nil {
			// 接管态是持久化真相：熔断门只裁决它（阈值触发归上游 Observe，生产暂无
			// 权益观测生产者）。读不到状态 ⇒ CheckOpen 拒绝，不当成「未接管」。
			chainCfg.Breaker = risk.BreakerConfig{TakeoverOnly: true}
			applicable = append(applicable, risk.GateBreaker)
			breakerWired = true
		}
		// 冷静期（V-35.P1）：真相 = 持久化状态行 + 放行记录（`quant.risk_cooldown_state`）。
		// 与熔断的关键差别：它不依赖权益曲线，所以「查清了没在冷却」是真裁决 ——
		// 库里 active ⇒ 拒；读不到 ⇒ 拒（未知不是未冷却）；明确 clear ⇒ pass。
		// 冷启动的内存状态机是空表，拿它判会每次重启清空冷却，所以只挂持久化读面。
		cooldownWired := false
		if deps.Store != nil {
			cooldownPolicy, policyErr := assembleCooldownPolicy(deps)
			if policyErr != nil {
				deps.Logger.Fatal().Err(policyErr).Msg("manual-order cooldown policy assembly failed")
			}
			cooldownState, stateErr := risk.NewCooldownState(risk.CooldownConfig{
				Scope: risk.CooldownScopeSymbol, Window: cooldownPolicy.WindowDays,
			})
			if stateErr != nil {
				deps.Logger.Fatal().Err(stateErr).Msg("manual-order cooldown state assembly failed")
			}
			persistentCooldown, pcErr := risk.NewPersistentCooldown(
				cooldownState, deps.Store, risk.CooldownScopeDefault, cooldownPolicy)
			if pcErr != nil {
				deps.Logger.Fatal().Err(pcErr).Msg("manual-order cooldown persistence assembly failed")
			}
			chainCfg.PersistentCooldown = persistentCooldown
			applicable = append(applicable, risk.GateCooldown)
			cooldownWired = true
			// 启动恢复：把库里 active 的冷却按剩余交易日放回内存，并给已到期的行补
			// expired 留痕。读失败不阻止启动（门按库判，读不到就拒），但必须响亮。
			if report, restoreErr := persistentCooldown.Restore(context.Background(), time.Now()); restoreErr != nil {
				deps.Logger.Error().Err(restoreErr).Str("cooldown_scope", risk.CooldownScopeDefault).
					Msg("manual-order cooldown state unreadable — gate rejects until readable (unknown 不等于未冷却)")
			} else {
				deps.Logger.Info().Str("cooldown_scope", report.Scope).
					Strs("cooldown_restored", report.Restored).
					Strs("cooldown_expired", report.Expired).
					Msg("manual-order cooldown gate wired: state restored from quant.risk_cooldown_state (V-35.P1)")
			}
		}
		// 新鲜度：阈值 + 日历 + 带 as-of 的取数口三者齐了才声明适用。
		// 判不了的唯一诚实结局是 not_evaluated（由门自己给出原因），不是 pass。
		freshnessCfg, freshnessWired := assembleSessionFreshness(deps, deps.Logger)
		if freshnessWired {
			chainCfg.SessionFreshness = freshnessCfg
			applicable = append(applicable, risk.GateFreshness)
		}
		manualPreset, presetErr := risk.ManualOrderPresetWith(applicable...)
		if presetErr != nil {
			deps.Logger.Fatal().Err(presetErr).Msg("manual-order gate preset assembly failed")
		}
		if !freshnessWired && deps.QuoteReader != nil {
			// 取数口已接、但制度参数没配：不适用原因必须点明缺的是阈值。
			// 沿用默认的「没有行情时戳取数口」会让人以为补一条数据面就能开始判。
			manualPreset, presetErr = manualPreset.WithNotEvaluatedReason(risk.GateFreshness,
				"新鲜度阈值未配置（risk.freshness.max_trading_age / risk.freshness.max_wall_age）—— "+
					"未配置不等于新鲜，本门未评估（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES）")
			if presetErr != nil {
				deps.Logger.Fatal().Err(presetErr).Msg("manual-order freshness preset reason failed")
			}
		}
		chainCfg.Presets = []risk.GatePreset{manualPreset}
		chain, chainErr := risk.NewOrderChain(chainCfg)
		if chainErr != nil {
			deps.Logger.Fatal().Err(chainErr).Msg("order gate chain assembly failed")
		}
		if breakerWired {
			store := wiring.NewBreakerTakeoverStore(deps.Store)
			if attachErr := chain.Breaker().AttachTakeoverStore(store, risk.TakeoverScopeDefault); attachErr != nil {
				// 挂不上就别把门声明成适用 —— 否则运行期会以装配错误拒掉每一笔单。
				deps.Logger.Fatal().Err(attachErr).Msg("manual-order breaker takeover assembly failed")
			}
			if loadErr := chain.Breaker().LoadTakeover(context.Background()); loadErr != nil {
				// 读不到不阻止启动（门以 unknown 拒绝并点名），但必须响亮。
				deps.Logger.Error().Err(loadErr).Str("breaker_takeover_status", string(risk.TakeoverUnknown)).
					Msg("manual-order breaker takeover unreadable — gate rejects until readable (unknown 不等于未接管)")
			} else {
				view := chain.Breaker().Takeover()
				deps.Logger.Info().Str("breaker_takeover_status", string(view.Status)).
					Str("scope", view.Scope).
					Msg("manual-order breaker gate wired: takeover state restored (V-36.P3); thresholds are judged by upstream Observe, not here")
			}
		}
		orderChain = chain

		deps.Logger.Info().
			Str("gate_order_version", risk.GateOrderVersion).
			Str("gate_order_hash", risk.GateOrderHash()).
			Str("bounds_version", manualBounds.BoundsVersion).
			Str("bounds_hash", manualBounds.VersionHash()).
			Float64("max_position_weight", manualBounds.MaxPositionWeight).
			Float64("max_leverage", manualBounds.MaxLeverage).
			Bool("breaker_takeover_wired", breakerWired).
			Bool("cooldown_wired", cooldownWired).
			Bool("freshness_wired", freshnessWired).
			Int("gates_evaluated", len(manualPreset.Applicable)).
			Int("gates_not_evaluated", len(manualPreset.NotEvaluated)).
			Str("pending_prerequisite", "CORE-V2-W5-V42-MANUAL-ORDER-SOURCES").
			Msg("order gate chain wired for manual orders (bounds + cooldown adjudicated; breaker adjudicates takeover state only when wired; remaining gates report not_evaluated, never pass)")
	}
	NewExecutionHandler(deps.ExecutionTrader, deps.Logger, deps.EmergencyToken,
		WithExecutionAuth(deps.AuthSvc), WithExecutionRiskGate(deps.RiskGate),
		WithExecutionReferenceQuote(deps.QuoteReader),
		WithExecutionOrderChain(orderChain)).RegisterRoutes(router)

	// P2-4 (ODR-028): investor suitability (compliance) endpoints.
	// The handler is read-only — it does not block order submission
	// in the execution path; the frontend does the precheck before
	// calling POST /api/execution/orders. The default profile is
	// loaded from `trading.default_user_profile.*` in the analysis
	// config; in production this is replaced by a JWT-driven DB
	// lookup (P1-2 + a future `users` table column set).
	defaultProfile := loadDefaultSuitabilityProfile(deps.Viper)
	// P2-6 (ODR-028): large-transaction reporter config from
	// `compliance.reporter.*` viper keys. Defaults are regulatory
	// (2M / 5M) but the operator can override per environment.
	reporterCfg := compliance.LargeTradeConfig{
		SingleThresholdCNY:     deps.Viper.GetFloat64("compliance.reporter.single_threshold_cny"),
		CumulativeThresholdCNY: deps.Viper.GetFloat64("compliance.reporter.cumulative_threshold_cny"),
		OutputPath:             deps.Viper.GetString("compliance.reporter.output_path"),
		AccountWhitelist:       map[string]bool{},
	}
	NewComplianceHandler(deps.Logger, defaultProfile, reporterCfg).RegisterRoutes(router)

	// SVC-CORE-DATA-RETIRE（2026-11-08）/ ADR-0010（2026-11-12）：证据读面
	// `GET /api/evidence/{content_hash}` 的权威实现在数据服务仓的归档面
	//（`ingest.raw` 的唯一写者 = data）；本进程只注册读反代
	//（`handlers_proxy.go`），不持有第二份证据存储，也不提供写入。

	// P2-2 (TASKS.md §五 leftover ruling): industry-chain static data layer
	// read API (SW industry tree / supply-chain edges / industry vitality /
	// ETF constituents). Same read-only posture as Evidence — no RBAC.
	// deps.Store 零值（nil pool，未接库）时路由照常注册、请求时 503，
	// registerRoutes 不因零值 panic（deps_test.newMinimalDeps 约束）。
	NewIndustryHandler(deps.Store, deps.Logger).RegisterRoutes(router)

	// P2-1 (TASKS.md §五 leftover ruling): domestic macro indicator series
	// read API (CPI/PPI/PMI/M2/社融/LPR/汇率, quant.macro_series). Same
	// read-only posture — no RBAC, deps.Store 零值时 503。⚠️ 复用 deps.Store
	// 已有字段，不新增 ServerDeps 字段（deps_test.go 钉住字段总数）。
	NewMacroHandler(deps.Store, deps.Logger).RegisterRoutes(router)

	// K8（TASKS K8 ③.4）：外部模型信号 HTTP 写入门 POST /api/signals。
	// 信号表归属 strategy-runtime（pkg/strategy.PGSignalStore），store 缺失
	// （未接库/零值）时传 nil —— 路由照常注册、请求时 503，registerRoutes
	// 不因 deps.Store 零值 panic（deps_test.newMinimalDeps 约束）。
	var signalStore strategy.SignalStore
	if deps.Store != nil && deps.Store.DB() != nil {
		ss, err := strategy.NewPGSignalStore(deps.Store.DB())
		if err != nil {
			deps.Logger.Error().Err(err).Msg("signal store init failed; POST /api/signals will return 503")
		} else {
			signalStore = ss
		}
	}
	NewSignalsHandler(signalStore, deps.Logger, WithSignalsAuth(deps.AuthSvc)).RegisterRoutes(router)

	// A-04 断言 5（G1）：顶栏「待审阅 N」的聚合读面。审阅对象住在 ai-service，
	// 本仓只做聚合与「不知道 ≠ 0」的编码；未配置 ai_service.url 时源头为空，
	// 路由照常注册、返回 pending:null（UI 显示「—」）。
	NewReviewPendingHandler(reviewPendingSources(aiServiceURL(deps.Viper), deps.Logger), deps.Logger).
		RegisterRoutes(router)
}

// assembleSessionFreshness 按配置装配交易时钟新鲜度（V-42.P4 / E-V42-7）。
//
// 三条硬规矩：
//   - **阈值没有默认值**：两个都读不到 ⇒ 不声明适用，如实报 not_evaluated（原因由
//     装配处改写为「阈值未配置」），不拿一个「看起来安全」的默认值凑一道 pass；
//   - **只配一半 ⇒ 拒绝启动**：配一半比不配更危险 —— 会让人以为这道门在判；
//   - **取数口/日历缺一段 ⇒ 不声明适用**：缺日历只能按自然日计龄，那是另一套口径。
func assembleSessionFreshness(deps *ServerDeps, logger zerolog.Logger) (*risk.SessionFreshnessConfig, bool) {
	if deps.Viper == nil {
		return nil, false
	}
	maxTradingAge := deps.Viper.GetDuration("risk.freshness.max_trading_age")
	maxWallAge := deps.Viper.GetDuration("risk.freshness.max_wall_age")
	if maxTradingAge == 0 && maxWallAge == 0 {
		logger.Info().
			Str("freshness_status", "not_configured").
			Msg("freshness gate not declared applicable: risk.freshness.max_trading_age / max_wall_age 均未配置（未配置不等于新鲜）")
		return nil, false
	}
	if maxTradingAge <= 0 || maxWallAge <= 0 {
		logger.Fatal().
			Dur("max_trading_age", maxTradingAge).
			Dur("max_wall_age", maxWallAge).
			Msg("risk.freshness 只配了一半 —— 交易龄与墙钟龄两条上界必须同时给出（只判一条会放过「节前价在节后开市」这类输入）")
	}
	if deps.QuoteReader == nil {
		logger.Warn().Str("freshness_status", "quote_reader_unwired").
			Msg("freshness gate not declared applicable: 阈值已配但带 as-of 的参考价取数口未接线")
		return nil, false
	}
	if deps.TradingCalendar == nil {
		logger.Warn().Str("freshness_status", "calendar_unwired").
			Msg("freshness gate not declared applicable: 阈值已配但交易日历取数口未接线（缺日历只能按自然日计龄，那是另一套口径）")
		return nil, false
	}
	cfg := &risk.SessionFreshnessConfig{
		MaxTradingAge: maxTradingAge,
		MaxWallAge:    maxWallAge,
		Calendar:      deps.TradingCalendar,
		Sessions:      risk.DefaultSessions(),
		Location:      risk.MarketLocation(),
	}
	if err := cfg.Validate(); err != nil {
		logger.Fatal().Err(err).Msg("risk.freshness 配置非法")
	}
	logger.Info().
		Str("freshness_status", "wired").
		Dur("max_trading_age", maxTradingAge).
		Dur("max_wall_age", maxWallAge).
		Msg("freshness gate wired (trading clock + wall clock; either bound exceeded ⇒ reject; unreadable as-of/calendar ⇒ not_evaluated)")
	return cfg, true
}

// assembleCooldownPolicy 解析冷静期判据参数（V-35.P1）。
//
// 默认值与 `pkg/bootstrap` 的 `backtest.cooldown.*` **同源**（3 交易日窗口 / 3 交易日
// 统计窗 / 300bps 阈值），两侧对「一个冷却窗口有多长」不会各说一套。
//
// 为什么本服务需要它：`NewPersistentCooldown` 要求「状态机窗口 = 判据窗口」（读面与
// 写面共用一个窗口定义）。**本服务不触发冷却** —— 触发发生在成交侧；这里只取值用于
// 装配读面与窗口同源校验，不据此判任何阈值、也不据此放行任何订单。
//
// 用 `IsSet` 而不是「读到 0 就用默认」：显式写 0/负数/非有限阈值是**配错**，必须由
// `Validate` 拒掉并让装配失败（「写了 0 结果悄悄按默认跑」正是留痕最怕的假绿）。
func assembleCooldownPolicy(deps *ServerDeps) (risk.CooldownTriggerPolicy, error) {
	policy := risk.CooldownTriggerPolicy{
		Version:          cooldownPolicyVersion,
		WindowDays:       cooldownDefaultWindowTradingDays,
		LossWindowDays:   cooldownDefaultLossWindowTradingDays,
		LossThresholdBps: cooldownDefaultLossThresholdBps,
		EquityBasis:      risk.CooldownEquityBasisMarkToMarket,
	}
	if deps != nil && deps.Viper != nil {
		if deps.Viper.IsSet("risk.cooldown.window_trading_days") {
			policy.WindowDays = deps.Viper.GetInt("risk.cooldown.window_trading_days")
		}
		if deps.Viper.IsSet("risk.cooldown.loss_window_trading_days") {
			policy.LossWindowDays = deps.Viper.GetInt("risk.cooldown.loss_window_trading_days")
		}
		if deps.Viper.IsSet("risk.cooldown.loss_threshold_bps") {
			policy.LossThresholdBps = deps.Viper.GetFloat64("risk.cooldown.loss_threshold_bps")
		}
	}
	if err := policy.Validate(); err != nil {
		return risk.CooldownTriggerPolicy{}, err
	}
	return policy, nil
}

const (
	cooldownPolicyVersion = "cooldown-loss-window-v1"
	// 与 `pkg/bootstrap` 的 `backtest.cooldown.*` 默认值一致；改这里必须同批改那边，
	// 否则同一份冷却在触发侧与读面侧会是两个窗口。
	cooldownDefaultWindowTradingDays     = 3
	cooldownDefaultLossWindowTradingDays = 3
	cooldownDefaultLossThresholdBps      = 300
)

// loadDefaultSuitabilityProfile reads the suitability profile from
// the analysis-service viper config under `trading.default_user_profile.*`.
// Missing keys resolve to zero values — a zero-valued profile
// represents the most conservative "default-reject" stance (no asset,
// no experience, no risk level → nothing passes for restricted boards).
func loadDefaultSuitabilityProfile(v *viper.Viper) compliance.SuitabilityProfile {
	p := compliance.SuitabilityProfile{
		UserID:           v.GetString("trading.default_user_profile.user_id"),
		AssetDailyAvgCNY: v.GetFloat64("trading.default_user_profile.asset_daily_avg_cny"),
		RiskLevel:        compliance.RiskLevel(v.GetInt("trading.default_user_profile.risk_level")),
		BoardsEnabled:    v.GetStringSlice("trading.default_user_profile.boards_enabled"),
	}
	if firstTrade := v.GetString("trading.default_user_profile.first_trade_at"); firstTrade != "" {
		if t, err := time.Parse(time.RFC3339, firstTrade); err == nil {
			p.FirstTradeAt = t
		}
	}
	if rte := v.GetString("trading.default_user_profile.risk_test_expired_at"); rte != "" {
		if t, err := time.Parse(time.RFC3339, rte); err == nil {
			p.RiskTestExpiredAt = t
		}
	}
	return p
}
