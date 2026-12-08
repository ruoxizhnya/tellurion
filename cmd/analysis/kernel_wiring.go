package main

// kernel_wiring.go —— 内核接管装配（K1 切片 3）。
//
// ─── 与切片 2（影子启动）的关系 ────────────────────────────────────
// 切片 2 的影子内核在现有装配**之外**跑（非承重、失败不阻断、7 个 Noop
// 顶位）。本切片把业务组件的真实构造搬进模块 Init，装配顺序的控制权移交
// BootOrder；影子启动随之删除，「失败不阻断」按裁决改为 **fail-fast** ——
// 内核已是承重组件，起不来就不该对外提供服务。
//
// ─── 装配全景（谁建什么）────────────────────────────────────────────
//   main()：logger / metrics / config / **store**（Boot 前构造：eventstore
//           模块复用它的 pool，连接池一个进程一个）
//   kernel.Boot（按 BootOrder）：
//     1. eventstore        真模块（adapters.go，Init 建表）
//     2. clock             真模块（LiveClock——服务级内核用墙钟）
//     3. data-engine       真模块（provider + DataAdapter）
//     4. portfolio         Noop（无实体组件，理由见 modules_analysis.go）
//     5. risk-engine       真模块（RiskManager）
//     6. exec-engine       真模块（broker HTTP LiveTrader）
//     7. strategy-runtime  真模块（Engine 构造 + Set* 全部注入）
//     8. indicators        Noop（L2 算子 per-run 实例化）
//     9. exec-algo         Noop（K4 执行算法 per-run 挂点）
//    10. msgbus            真模块（最后开分发）
//   main()（Boot 之后）：从模块检索产物装 ServerDeps；JobService/WF/Batch/
//           FactorAttributor/auth/alert/plugin-loader 等 HTTP 面组件仍由
//           buildDataServices / initStrategyAndPlugins / initAuth 构造
//           —— 它们不在蓝图 10 模块矩阵内（无 BootOrder 槽位；改序列
//           = 改宪法须走变更评审），偏差已在接管 TASKS 条目登记。
//
// ─── 关停时序（继承切片 2 的裁决，不变）──────────────────────────────
// k.Shutdown 必须在 gracefulShutdown **之前**调用：gracefulShutdown 的
// phase 4 会 store.Close() 关连接池，而 kernel.shutdown 要落
// audit.message_log —— 落库时 pool 必须活着。内核内部先发 kernel.shutdown
// 再按 BootOrder 逆序停（msgbus 最先停、eventstore 最后停）。

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-kit/clock"
	"github.com/spf13/viper"
	"tellurion/cmd/analysis/wiring"
	"tellurion/pkg/backtest"
	"tellurion/pkg/backtest/execution"
	"tellurion/pkg/bootstrap"
	"tellurion/pkg/eventstore"
	"tellurion/pkg/kernel"
	"tellurion/pkg/marketdata"
	coremodel "tellurion/pkg/model"
	"tellurion/pkg/msgbus"
	"tellurion/pkg/risk"
	"tellurion/pkg/sandbox"
	"tellurion/pkg/storage"
	"tellurion/pkg/trading"
)

// kernelPublisher 是内核写入 audit.message_log 的 publisher 标识（继承
// 影子期的取值裁决：接管后这条记录仍应可读为「kernel 在何时起停」）。
const kernelPublisher = "kernel"

// AnalysisWiring 是 Boot 后从模块检索出的产物包，main 用它装 ServerDeps。
// 字段与接管前 main() 的局部变量一一对应 —— 装配产物没变，变的只是
// 「谁决定构造顺序」。
type AnalysisWiring struct {
	Engine   *backtest.Engine
	Provider marketdata.Provider
	Adapter  *marketdata.DataAdapter
	// Router 是进程内唯一的规范层取数路由（D6 日内预热，QT-64）。
	// walk-forward 的窗口引擎与主引擎共用这一个实例。
	Router *marketdata.Router

	RiskManager *risk.RiskManager
	// RiskPolicy 是本次进程采用的限额（= risk 快照或出厂默认）。
	RiskPolicy risk.Policy
	// RiskGate 是订单报送前的同步裁决闸门（P1a④）：手工下单与
	// ExecEngine.Submit 共用。nil = 未装配（消费点必须 fail-closed 拒绝）。
	RiskGate *risk.StandardRiskEngine
	// PortfolioReader 是 RiskGate 与闸门链**共用的那一个**账户/参考价读取器
	// （V-42.P4 新鲜度取数口）：两个消费点各建一个会让「同一个价」出现两份
	// 取数结果（ADR-048 D1 的同源纪律）。
	PortfolioReader *wiring.LivePortfolioReader
	ExecutionTrader trading.LiveTrader
	// ExecutionPort 是引擎实际使用的出站执行端口：由 ExecutionTrader
	// （broker HTTP 通道）经装配层适配，walk-forward 窗口工厂用它保证
	// 与主引擎走同一条执行通道。
	ExecutionPort execution.ExecutionPort
	// PITAuditSink 是沙箱 PIT 越权审计的落地面（CORE-V2-W5-V30-P6）。
	//
	// 在这里构造一次（store 的连接池），主引擎经 StrategyRuntimeDeps 拿到它，
	// walk-forward 的窗口引擎经本字段拿到**同一个实例** —— 只在主引擎注入
	// 会让批量回测那条路继续"拒绝发生、库里无痕"。
	PITAuditSink sandbox.AuditSink

	// Model 是可选模型推理宿主（V3 M4 T4）。nil = 未启用。
	//
	// 主引擎已在 strategy-runtime Init 注入；walk-forward 的窗口工厂经本字段
	// 拿到**同一个实例** —— 只给主引擎注入，批量那条路的 run 起点就没有模型
	// 路径判定（又一处「零件在、没通电」）。
	Model *coremodel.Host
}

// AnalysisKernel 聚合 Boot 成功后的内核与产物检索结果。
type AnalysisKernel struct {
	Kernel *kernel.StandardKernel
	Wiring *AnalysisWiring
}

// assembleKernel 构造 10 模块内核并 Boot（fail-fast）。
//
// 任一环节失败即返回 error（main 里 logger.Fatal）——接管后内核是承重
// 组件，不再有「失败不阻断」的豁免。
func assembleKernel(v *viper.Viper, store *storage.PostgresStore, logger zerolog.Logger) (*AnalysisKernel, error) {
	if store == nil {
		return nil, fmt.Errorf("kernel: store 为 nil —— Boot 前必须先构造 PostgresStore" +
			"（eventstore 模块复用它的 pool，见 pkg/eventstore 契约）")
	}

	clk := clock.NewLiveClock()
	es, err := eventstore.NewPGEventStore(store.DB(), kernelPublisher, "")
	if err != nil {
		return nil, fmt.Errorf("kernel: 构造 eventstore 失败: %w", err)
	}
	bus := msgbus.NewLiveBus(es)
	k := kernel.NewKernel(clk, bus, es)

	// data-engine（第 3 位）：行情能力。构造逻辑与接管前
	// buildBacktestEngine + buildDataServices 的对应行逐字一致。
	// data-service 地址在装配期解析一次（CORE-DATA-URL-SINGLE-DEFAULT）：
	// 缺失即 Boot 失败，不在取数时回落一个猜的地址。
	dataServiceBase, dsErr := dataServiceURL(v)
	if dsErr != nil {
		return nil, fmt.Errorf("kernel: %w", dsErr)
	}
	dataMod := wiring.NewDataEngineModule(func() (marketdata.Provider, *marketdata.DataAdapter, error) {
		// SVC-CORE-DATA-RETIRE（2026-11-08）：PG 直读 provider 随数据面退役，
		// core 的行情读面只剩 HTTP（数据服务）。fallback 显式为 nil —— 不再
		// 有「HTTP 挂了就回落直查共享库」的暗通道。
		//
		// 归属裁决（2026-11-12）：基本面是 core 自己的表
		// （public.stock_fundamentals），由 NewLocalFundamentalProvider 把
		// GetFundamental 切回本地；其余行情能力仍走 HTTP。
		httpProvider := marketdata.NewHTTPProviderWithToken(dataServiceBase, v.GetString("data_service.token"), logger)
		provider := marketdata.NewLocalFundamentalProvider(httpProvider, store)
		adapter := marketdata.NewDataAdapter(nil, provider, nil, logger)
		return provider, adapter, nil
	})

	// risk-engine（第 5 位）。SVC-CORE-RISK-RETIRE（2026-11-09）：14 个限额
	// 从 risk 服务快照加载（resolve_enabled=false 才回代码内置默认值）；
	// 取不到即 Boot 失败，不拿兜底值假装接入。
	riskMod := wiring.NewRiskEngineModule(func() (risk.Policy, *risk.RiskManager, error) {
		policy, err := wiring.LoadRiskPolicy(v, logger)
		if err != nil {
			return risk.Policy{}, nil, err
		}
		return policy, bootstrap.BuildRiskManager(policy.Config, logger), nil
	})

	// exec-engine（第 6 位）。SVC-CORE-BROKER-RETIRE 之后 core 只有
	// broker HTTP 一条交易通道：BROKER_URL 缺失即装配失败（fail-loud），
	// 不再回退进程内撮合。
	execMod := wiring.NewExecEngineModule(func() (trading.LiveTrader, error) {
		return bootstrap.BuildExecutionTrader(logger)
	})

	// D6 日内预热的取数通道（QT-64）：进程内构造一次 Router（复用 store
	// 的连接池，不新开池）；主引擎经 deps.Router、walk-forward 窗口引擎经
	// Wiring.Router，两处共用同一个实例。
	mdRouter, err := wiring.NewMarketDataRouter(store)
	if err != nil {
		return nil, fmt.Errorf("kernel: 构造 marketdata.Router 失败: %w", err)
	}

	// CORE-V2-W5-V30-P6：PIT 越权审计的落地面，构造一次（复用 store 的连接池）。
	//
	// 构造失败 = 启动失败：审计写不进去的服务等于把"有痕的缺口"搬回来 ——
	// 越权会被拒绝、Frame.Close 报审计失败，但 sandbox.pit_audit_log 永远不会
	// 有行。所以这里 fail-fast，**不**静默退回 UnavailableAuditSink。
	pitAuditSink, auditErr := sandbox.NewPGAuditSink(store.DB())
	if auditErr != nil {
		return nil, fmt.Errorf("kernel: PIT 越权审计落地面不可用（拒绝会留不下痕，服务不启动）: %w", auditErr)
	}

	// V3 M4 T4：可选模型推理宿主。未启用 ⇒ nil（引擎不产生推理调用）；
	// 启用但配置不成立 ⇒ Boot 失败（不带半套配置对外服务）。
	modelHost, modelErr := bootstrap.LoadModelHost(v, logger)
	if modelErr != nil {
		return nil, fmt.Errorf("kernel: %w", modelErr)
	}

	// strategy-runtime（第 7 位）：引擎构造 + 全部 Set* 注入在模块 Init 内
	// 完成（依赖前序产物，缺失即 fail-fast，见 modules_analysis.go）。
	strategyMod := wiring.NewStrategyRuntimeModule(v, logger, &wiring.StrategyRuntimeDeps{
		Store:      store,
		DataEngine: dataMod,
		RiskEngine: riskMod,
		ExecEngine: execMod,
		Router:     mdRouter,
		// CORE-V2-W5-V30-P6：主引擎的审计落地面（已构造好的接口，不传池）。
		PITAuditSink: pitAuditSink,
		// CORE-V2-P1A：数据版本取数口与取数面同址（Boot 前解析的那一个）。
		DataServiceURL: dataServiceBase,
		// V3 M4 T4：模型推理宿主（nil = 未启用）。
		Model: modelHost,
	})

	// 三个 Noop 槽位（4/8/9）—— 理由见 cmd/analysis/wiring/modules_analysis.go 头部
	// 映射裁决表；BootOrder 是宪法，槽位必须占住。
	placeholders := []*kernel.NoopModule{
		kernel.NewNoopModule("portfolio"),
		kernel.NewNoopModule("indicators"),
		kernel.NewNoopModule("exec-algo"),
	}

	for _, m := range []kernel.Module{
		kernel.NewEventStoreModule(es),
		kernel.NewClockModule(clk),
		dataMod,
		placeholders[0],
		riskMod,
		execMod,
		strategyMod,
		placeholders[1],
		placeholders[2],
		kernel.NewMsgBusModule(bus),
	} {
		if err := k.Register(m); err != nil {
			return nil, fmt.Errorf("kernel: 注册模块 %s 失败: %w", m.Name(), err)
		}
	}

	// Boot：按 BootOrder 逐个 Init→Start，失败内部已逆序回滚；此处
	// fail-fast（接管后内核承重）。超时 20s 继承影子期取值。
	//
	// ctx 生命周期（K12 / K1-P2-1 裁决）：这个 ctx **仅限 Boot 期间有效**
	// （返回即 cancel）——这是契约而非疏漏，模块不得留存它（要长寿 ctx
	// 自建，见 pkg/kernel/interfaces.go 的 Module 注释）。保留 20s 超时
	// 的理由：它是挂死 Init/Start 的唯一中断手段；裁决理由与钉住测试
	// TestLifecycleCtxIsCallScoped 同址。
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := k.Boot(ctx); err != nil {
		return nil, fmt.Errorf("kernel: Boot 失败（接管后为承重路径，服务拒绝启动）: %w", err)
	}

	// 产物检索：各模块的导出字段 → wiring（字段与接管前 main 的局部变量
	// 一一对应）。执行端口由 broker HTTP 通道经装配层适配得到
	// （SVC-CORE-BROKER-RETIRE：只剩这一条通道）。
	execPort := wiring.NewLiveTraderPort(execMod.Trader)

	// 账户/参考价读取器只建一个：RiskGate 的 CheckOrder 与闸门链的新鲜度取数口
	// 共用同一份事实源（单一口径，见 AnalysisWiring.PortfolioReader 注释）。
	portfolioReader := wiring.NewLivePortfolioReader(execMod.Trader, dataMod.Provider)

	// P1a④（ODR-075 D1）：同步裁决闸门。手工下单与 ExecEngine.Submit 两个
	// 消费点共用这一个实例（同一份限额、同一个持仓读取依赖）。
	//
	// 构造失败 = 启动失败：裁决闸门拿不到限额或持仓依赖时，唯一诚实的选项是
	// 不提供服务，而不是让订单在无闸门状态下发出去。
	riskGate, gateErr := risk.NewStandardRiskEngine(
		riskMod.Policy,
		portfolioReader,
		nil, // 停牌事实源：core 今天没有该数据面（见 wiring/risk_gate.go 头部）
	)
	if gateErr != nil {
		return nil, fmt.Errorf("kernel: 同步裁决闸门构造失败: %w", gateErr)
	}
	logger.Info().
		Str("risk_policy_source", riskMod.Policy.Source).
		Str("risk_gate_policy", riskMod.Policy.String()).
		Float64("max_position_weight", riskMod.Policy.Config.MaxPositionWeight).
		Str("tradability_check", "not_configured").
		Msg("pre-trade CheckOrder gate assembled (P1a④) — manual orders and ExecEngine.Submit share it; " +
			"halt/suspension facts are not wired in core today, so that rule is skipped (logged, not silent)")

	artifacts := &AnalysisWiring{
		Engine:          strategyMod.Engine,
		Provider:        dataMod.Provider,
		Adapter:         dataMod.Adapter,
		Router:          mdRouter,
		RiskManager:     riskMod.RiskManager,
		RiskPolicy:      riskMod.Policy,
		RiskGate:        riskGate,
		PortfolioReader: portfolioReader,
		ExecutionTrader: execMod.Trader,
		ExecutionPort:   execPort,
		PITAuditSink:    pitAuditSink,
		Model:           modelHost,
	}

	logger.Info().
		Str("publisher", kernelPublisher).
		Int("modules", len(kernel.BootOrder)).
		Msg("kernel booted (K1 切片 3) — 装配顺序由 BootOrder 接管，kernel.boot → audit.message_log")

	return &AnalysisKernel{Kernel: k, Wiring: artifacts}, nil
}

// dataServiceURL 取 data-service 地址。CORE-DATA-URL-SINGLE-DEFAULT（2026-11-13）
// 起与回测取数、网关反代共用 pkg/bootstrap.DataServiceURL —— 本文件不再持有
// 自己的 localhost 回落（那是第二套默认值）。生产启动已由
// validateOutboundEndpoints 硬校验；装配腿拿到的错误应当直接上抛（fail-closed），
// 不在启动期猜一个地址。
func dataServiceURL(v *viper.Viper) (string, error) {
	return bootstrap.DataServiceURL(v)
}

// shutdownKernel 关停内核（继承切片 2 的时序裁决：必须在 gracefulShutdown
// 之前调用，理由见文件头）。接管后失败**不再静默**：关停失败打 error 级
// 日志（kernel.shutdown 是否落库，运维必须知道）。
func shutdownKernel(k *kernel.StandardKernel, logger zerolog.Logger) {
	if k == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := k.Shutdown(ctx); err != nil {
		logger.Error().Err(err).Msg("kernel shutdown failed — kernel.shutdown 事件可能未落 audit.message_log")
		return
	}
	logger.Info().Msg("kernel shut down (K1 切片 3) — kernel.shutdown → audit.message_log")
}
