// Command paperday 是前瞻 Paper 的最小日循环 runner（V3 M2 T8）。
//
// 裁决与设计：`tellurion-docs:docs/design/v3-0-m2-implementation-design.md`
// §2 C-5（M2 建**最小日循环 runner**；不接真钱、不接 XTP）；对端 wire 冻结在
// `tellurion-orchestration:docs/api-schema.md` §13 —— orchestration 的 T7 控制
// 面经 `POST {CORE_PAPER_URL}/api/paper/run-day` 调本服务，body 是预注册 Spec
// 原文 + trading_day，200 响应 = contracts RunRecord 字段 + metrics 对象
// （停止条件的唯一输入）。core 不持有 spec store：spec 原文由控制面下发。
//
// v1 执行语义（诚实、有界）——详见 docs/SPEC.md「Forward Paper Day Runner」：
//   - 组合来源：spec.baseline_ref 必须是 `core://runs/{run_id}`，且该 run 在
//     run.backtest_results 中 result_status='completed'；组合 = 该 run 结果的
//     期末持仓（buy-and-hold，v1 不调仓 ⇒ filled=0、decision_id/run_id 空）。
//   - 当日推进：逐 symbol 取 trading_day 当日 bar（pkg/marketdata 既有读入口，
//     本单不新增直读表）；bar 缺失计入 metrics.data_gap_days（当日值）；全部
//     bar 可得 ⇒ 收盘价 mark-to-market。权益状态落 quant.paper_equity，
//     按日幂等（last_day == trading_day 读回）、乱序拒绝（409）。
//   - 三态诚实：当日行情全缺 ⇒ 照常 200，state=running 不变，缺口由编排侧
//     停止条件判；bar 表不可用（DB 错误）⇒ 503 paper_store_unavailable。
//
// 装配（fail-loud）：
//   - DSN 必配（-dsn 或 DATABASE_URL），缺失即拒绝启动；
//   - 鉴权照 core 三态口径（JWT_SECRET / AUTH_INSECURE / AUTH_INSECURE_EXPOSURE），
//     无 secret 且未显式声明、绑定非回环 ⇒ 拒绝启动（fail-closed）。
//
// 默认监听 :8086（-addr 覆盖）。⚠️ 跨仓端口表里 8086 也是 ai-service
// （ADR-036 G0，agent 仓）——本地并行起栈时用 -addr 错开；正式接线由
// T9/运维单经 CORE_PAPER_URL 指到本服务，届时端口冲突在部署单裁决
// （本单不动 deploy/docker-compose.yml）。
package main

import (
	"context"
	"errors"
	"flag"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/spf13/viper"

	"tellurion/pkg/auth"
	"tellurion/pkg/bootstrap"
	"tellurion/pkg/marketdata"
	coremodel "tellurion/pkg/model"
	"tellurion/pkg/storage"
)

func main() {
	addr := flag.String("addr", envOr("PAPERDAY_ADDR", ":8086"), "HTTP 监听地址（也可 PAPERDAY_ADDR）")
	dsn := flag.String("dsn", strings.TrimSpace(os.Getenv("DATABASE_URL")),
		"PostgreSQL DSN（必配：-dsn 或 DATABASE_URL）")
	flag.Parse()

	logger := zerolog.New(os.Stderr).With().Timestamp().Str("service", "paperday").Logger()

	if *dsn == "" {
		logger.Fatal().Msg("paperday: DSN 必配 —— 用 -dsn 或 DATABASE_URL 指向本仓的 PG；" +
			"没有存储就没有日循环，拒绝启动（fail-closed）")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, err := newStore(ctx, *dsn)
	if err != nil {
		logger.Fatal().Err(err).Msg("paperday: 初始化 Postgres store 失败（迁移一并在此执行）")
	}
	defer store.Close()

	// V3 M4 T4：模型推理宿主（env-only：`MODEL_*`）。未启用（`MODEL_ENABLED`
	// 缺省 false）⇒ nil；启用但配置不成立 ⇒ 拒绝启动（fail-closed）。
	modelViper := viper.New()
	bootstrap.BindModelEnv(modelViper)
	modelHost, err := bootstrap.LoadModelHost(modelViper, logger)
	if err != nil {
		logger.Fatal().Err(err).Msg("paperday: 模型推理宿主配置不成立（不带半套配置跑日循环）")
	}

	svc, err := buildServer(store, *addr, logger, modelHost)
	if err != nil {
		logger.Fatal().Err(err).Msg("paperday: 装配失败")
	}

	srv := &http.Server{Addr: *addr, Handler: svc}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	logger.Info().Str("addr", *addr).Msg("paperday: listening — POST /api/paper/run-day（V3 M2 T8，buy-and-hold v1）")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		logger.Fatal().Err(err).Msg("paperday: HTTP server 失败退出")
	case sig := <-stop:
		logger.Info().Str("signal", sig.String()).Msg("paperday: shutting down")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error().Err(err).Msg("paperday: graceful shutdown 失败")
		}
	}
}

// newStore 是迁移的显式执行点（启动 / 部署路径）：连库 + 跑 migrate()。
// 抽成独立函数也是测试的通道 —— DATA-09 护栏禁止默认构建的测试直接调
// storage.NewPostgresStore，经本函数（生产入口）到达则不在其判定范围内。
func newStore(ctx context.Context, dsn string) (*storage.PostgresStore, error) {
	return storage.NewPostgresStore(ctx, dsn)
}

// buildServer 装配 gin 引擎：探针 + 鉴权姿态 + /api/paper/run-day。
// 鉴权三态裁决照 core 统一口径（bootstrap.DecideAuthStartup）：有 JWT_SECRET
// 全闸；无 secret 且未显式声明时，只有回环绑定才允许以降级态启动
// （受保护端点 503 auth_unavailable），非回环绑定直接拒绝启动。
func buildServer(store *storage.PostgresStore, addr string, logger zerolog.Logger, modelHost *coremodel.Host) (*gin.Engine, error) {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())

	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "healthy", "service": "paperday"})
	})
	// 就绪探针：/healthz 只看进程活着，/readyz 还要看库能连（含 quant.paper_equity
	// 是否随启动迁移建到位）。库断开时这里 503、/healthz 仍 200。
	router.GET("/readyz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		if err := store.Ready(ctx); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unready", "error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready", "service": "paperday"})
	})

	authSvc := buildAuth(store, addr, logger)
	deps := &RunnerDeps{
		Baseline:   store,
		Equity:     store,
		Bars:       marketdata.NewRouter(store.DB()),
		Provenance: store,
		Activity:   store,
		Logger:     logger,
	}
	// V3 M4 T4：模型宿主未启用时保持 nil —— 直接把 typed-nil 装进接口会让
	// 「未接线」变成「接了但每次 Decide 报错」，日循环语义从这里开始分叉。
	if modelHost != nil {
		deps.Model = modelHost
	}
	registerPaperRoutes(router, authSvc, deps)

	return router, nil
}

// buildAuth 构造 JWT/service 鉴权姿态（与 analysis 同风格，密钥来源逐字一致）。
func buildAuth(store *storage.PostgresStore, addr string, logger zerolog.Logger) *auth.Service {
	secret := firstNonEmpty(os.Getenv("JWT_SECRET"), os.Getenv("AUTH_JWT_SECRET"))
	decision := bootstrap.DecideAuthStartup(
		secret,
		os.Getenv("AUTH_INSECURE") == "true",
		bindHostOf(addr),
		os.Getenv("AUTH_INSECURE_EXPOSURE"),
	)
	if decision.Refuse {
		logger.Fatal().Msg(decision.Reason)
	}
	svc := auth.NewService(store.DB(), auth.Config{
		JWTSecret:  decision.Secret,
		OpenAccess: decision.Insecure,
		Issuer:     "tellurion-paperday",
	})
	// Posture 日志逐字复用 core 的口径：三态（全闸 / 显式放开 / 降级 503）
	// 必须在启动日志里可指认。viper 只承载 env 键与本进程的绑定 host
	//（与 bootstrap.InitAuth 的键名一致，只是来源换成 env 直读）。
	v := viper.New()
	_ = v.BindEnv("auth.allow_insecure", "AUTH_INSECURE")
	_ = v.BindEnv("auth.insecure_exposure", "AUTH_INSECURE_EXPOSURE")
	v.Set("server.host", bindHostOf(addr))
	bootstrap.LogAuthPosture(logger, svc, v)
	return svc
}

// bindHostOf 从监听地址拆出 host（":8086" ⇒ ""，按非回环判 fail-closed）。
func bindHostOf(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// 编译期守卫：store 必须同时满足 runner 的两个存储面（缺方法 = go build 失败）。
var (
	_ BaselineReader = (*storage.PostgresStore)(nil)
	_ EquityStore    = (*storage.PostgresStore)(nil)
)
