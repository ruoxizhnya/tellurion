// Package wiring 是 analysis 应用的装配层（composition root 的实现部分）：
// 业务模块包装 + 取数通道接线。它住在 cmd 下而不是 pkg/kernel ——
// **装配属应用层，不属库**（QT-50 ①）：kernel 只留 Module/BootOrder/
// 生命周期/槽位，不许 import 业务族。
package wiring

// modules_analysis.go —— analysis 服务的 7 个业务模块包装（K1 切片 3：
// 接管 setup.go 装配；QT-50 ① 自 pkg/kernel 迁入，代码逐字）。
//
// ─── 映射裁决（模块名 ↔ 现有组件，BootOrder 冻结序）─────────────────
//
//	3. data-engine       ← marketdata 层：HTTP provider + DataAdapter（多源回退）
//	4. portfolio         ← 【无实体，Noop】现有 portfolio 状态活在
//	                       trading 通道与 engine 内部，无独立可接线组件；
//	                       蓝图「恢复持仓」语义待实盘线（D1）才有载体。
//	5. risk-engine       ← risk.RiskManager
//	6. exec-engine       ← trading.LiveTrader（broker HTTP 通道）
//	7. strategy-runtime  ← backtest.Engine 构造 + Set*(全部依赖注入)
//	8. indicators        ← 【无实体，Noop】K3 的 L2 有状态算子是
//	                       per-run 实例化（SaveState/LoadState），
//	                       服务级无常驻组件。
//	9. exec-algo         ← 【无实体，Noop】K4 执行算法是 per-run
//	                       挂点（蓝图 UC4），服务级无常驻组件。
//
// 三个 Noop 槽位**不是偷懒**：BootOrder 是宪法级冻结（改序 = 改契约），
// 槽位必须占住以保住「Shutdown 逆序完整」；每个 Noop 的理由写在装配处
// （cmd/analysis/kernel_wiring.go），接管 TASKS 条目有登记。
//
// ─── 构造逻辑为什么经闭包注入，而不写死在本包 ────────────────────────
// 本包只管「怎么装配」；「拿什么装配」仍由 cmd/analysis 的闭包决定。
// bootstrap（builder 库）import 业务包与 viper，若本包直接调 builder，
// 会把 composition root 的职责也吸进来。故模块持有 cmd 注入的构造闭包，
// Init 执行；产物经导出字段暴露，main 从模块检索装 ServerDeps ——
// 装配顺序的控制权由此移交 BootOrder（本切片的验收核心）。
//
// ─── 顺序依赖的保证方式 ─────────────────────────────────────────────
// StrategyRuntimeModule 的 Init 读前序模块（data-engine / risk-engine /
// exec-engine）的**产物字段**：若 BootOrder 被打乱（宪法变更评审失控），
// 闭包会拿到 nil 并返回 error —— 顺序错误在 Boot 期 fail-fast，而不是
// 带着未注入的引擎静默运行。配套测试见 modules_analysis_test.go。

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"tellurion/pkg/backtest"
	"tellurion/pkg/kernel"
	"tellurion/pkg/marketdata"
	coremodel "tellurion/pkg/model"
	"tellurion/pkg/risk"
	"tellurion/pkg/sandbox"
	"tellurion/pkg/storage"
	"tellurion/pkg/trading"
)

// ─── data-engine（BootOrder 第 3 位）────────────────────────────────

// DataEngineModule 持有行情数据能力：HTTP provider（行情经 data-service）
// 与 DataAdapter（PG 快照为主、HTTP 回退）。
type DataEngineModule struct {
	// build 由 cmd 注入：构造 provider + adapter（store 依赖由闭包捕获）。
	build func() (marketdata.Provider, *marketdata.DataAdapter, error)

	Provider marketdata.Provider
	Adapter  *marketdata.DataAdapter
}

// NewDataEngineModule 构造 data-engine 模块。
func NewDataEngineModule(build func() (marketdata.Provider, *marketdata.DataAdapter, error)) *DataEngineModule {
	return &DataEngineModule{build: build}
}

// Name 恒为 "data-engine"。
func (m *DataEngineModule) Name() string { return "data-engine" }

// Init 执行构造闭包（本地构造 + 配置校验，无副作用）。
func (m *DataEngineModule) Init(context.Context) error {
	provider, adapter, err := m.build()
	if err != nil {
		return fmt.Errorf("kernel: data-engine 构造失败: %w", err)
	}
	m.Provider, m.Adapter = provider, adapter
	return nil
}

// Start no-op：DataAdapter 无常驻连接（请求期懒连）。
func (m *DataEngineModule) Start(context.Context) error { return nil }

// Stop no-op：provider/adapter 无需释放的资源（连接归 engine/pool）。
func (m *DataEngineModule) Stop(context.Context) error { return nil }

// ─── risk-engine（BootOrder 第 5 位）────────────────────────────────

// RiskEngineModule 持有进程内风控管理器（P1-15 合并形态）与它的限额来源。
type RiskEngineModule struct {
	// build 返回（限额, 管理器）：限额要留给同批装配的同步裁决闸门
	// （P1a④ CheckOrder），管理器给引擎的仓位计算 / regime 用。
	build func() (risk.Policy, *risk.RiskManager, error)

	// Policy 是本次进程实际采用的限额（Policy.Source 进启动日志）。
	Policy risk.Policy
	// RiskManager 产出。engine 的 SetRiskManager 注入发生在
	// strategy-runtime（第 7 位），本模块只负责「风控就位」。
	RiskManager *risk.RiskManager
}

// NewRiskEngineModule 构造 risk-engine 模块。
func NewRiskEngineModule(build func() (risk.Policy, *risk.RiskManager, error)) *RiskEngineModule {
	return &RiskEngineModule{build: build}
}

// Name 恒为 "risk-engine"。
func (m *RiskEngineModule) Name() string { return "risk-engine" }

// Init 执行构造闭包。
func (m *RiskEngineModule) Init(context.Context) error {
	policy, rm, err := m.build()
	if err != nil {
		return fmt.Errorf("kernel: risk-engine 构造失败: %w", err)
	}
	m.Policy, m.RiskManager = policy, rm
	return nil
}

// Start no-op：风控管理器无常驻资源。
func (m *RiskEngineModule) Start(context.Context) error { return nil }

// Stop no-op：同上。
func (m *RiskEngineModule) Stop(context.Context) error { return nil }

// ─── exec-engine（BootOrder 第 6 位）────────────────────────────────

// ExecEngineModule 持有执行端（生产 = broker HTTP LiveTrader；
// 测试可注入替身 —— 这正是「回测-实盘同构」的换件点）。
type ExecEngineModule struct {
	build func() (trading.LiveTrader, error)

	Trader trading.LiveTrader
}

// NewExecEngineModule 构造 exec-engine 模块。
func NewExecEngineModule(build func() (trading.LiveTrader, error)) *ExecEngineModule {
	return &ExecEngineModule{build: build}
}

// Name 恒为 "exec-engine"。
func (m *ExecEngineModule) Name() string { return "exec-engine" }

// Init 执行构造闭包。
func (m *ExecEngineModule) Init(context.Context) error {
	t, err := m.build()
	if err != nil {
		return fmt.Errorf("kernel: exec-engine 构造失败: %w", err)
	}
	m.Trader = t
	return nil
}

// Start no-op：broker HTTP 通道无长连接（每个请求自带超时）。
func (m *ExecEngineModule) Start(context.Context) error { return nil }

// Stop no-op：同上。
func (m *ExecEngineModule) Stop(context.Context) error { return nil }

// ─── strategy-runtime（BootOrder 第 7 位）───────────────────────────

// StrategyRuntimeDeps 聚合 strategy-runtime 构建所需的前序模块与共享件。
type StrategyRuntimeDeps struct {
	// Store 由 main 在 Boot 前构造（eventstore 模块复用它的 pool ——
	// 一个进程一个连接池），engine 经 SetStore 拿到落库能力。
	Store *storage.PostgresStore
	// DataEngine / RiskEngine / ExecEngine 是前序模块指针；产物在各自
	// Init（BootOrder 3/5/6）时填充，本模块 Init（第 7 位）读取。
	DataEngine *DataEngineModule
	RiskEngine *RiskEngineModule
	ExecEngine *ExecEngineModule

	// Router 是进程内唯一的规范层取数路由（D6 日内预热的唯一通道）。
	// 由 cmd/analysis 经 NewMarketDataRouter 构造一次后传进来；main 的
	// walk-forward 窗口工厂拿的是同一个实例（QT-64）。
	Router *marketdata.Router

	// DataServiceURL 是 data 服务基址（CORE-V2-P1A：数据版本取数口用）。
	// 由 cmd/analysis 在 Boot 前经 bootstrap.DataServiceURL 解析一次后注入：
	// 本包不 import bootstrap（那是 builder 库，见文件头），也不持有第二份
	// 默认值。空串 = 装配没传（与 data-engine 的取数面同址，正常不会为空）。
	DataServiceURL string

	// PITAuditSink 是沙箱 PIT 越权审计的落地面（CORE-V2-W5-V30-P6），由
	// cmd/analysis 用 store 的连接池**构造好**后传进来（本包与 pkg/backtest
	// 都不认识 pgxpool）。nil = 装配没传：引擎按"审计不可用"处理并打 Warn，
	// 越权仍拒绝、但库中无痕 —— 该状态经就绪态 checks.sandbox_pit_audit 可见。
	PITAuditSink sandbox.AuditSink

	// Model 是可选模型推理宿主（V3 M4 T4），由 cmd/analysis 经
	// `bootstrap.LoadModelHost` 构造后传进来。nil = 未启用（引擎不产生推理调用）；
	// 非 nil 时 run 起点判一次「模型路径可用不可用」，回退/拒绝语义见 pkg/model。
	//
	// 用具体类型而不是 `backtest.ModelDecider` 接口：typed-nil 装进接口会变成
	// 「已接线但每次 Decide 报错」，把「未启用」悄悄改写成「启用且失败」。
	Model *coremodel.Host
}

// StrategyRuntimeModule 持有回测引擎，并在 Init 时完成对前序模块产物的
// 全部依赖注入（SetStore / SetDataAdapter / SetRiskManager / SetLiveTrader）。
//
// 放在第 7 位是**顺序裁决**：此刻 data-engine(3) / risk-engine(5) /
// exec-engine(6) 的产物全部就位，Set* 一次注完；engine 的构造需要
// data-engine 的 provider，故它不可能在 data-engine 之前就绪。
type StrategyRuntimeModule struct {
	v      *viper.Viper
	logger zerolog.Logger
	deps   *StrategyRuntimeDeps

	// Engine 产出。ServerDeps.Engine 与 walk-forward 工厂都从它来。
	Engine *backtest.Engine
}

// NewStrategyRuntimeModule 构造 strategy-runtime 模块。
func NewStrategyRuntimeModule(v *viper.Viper, logger zerolog.Logger, deps *StrategyRuntimeDeps) *StrategyRuntimeModule {
	return &StrategyRuntimeModule{v: v, logger: logger, deps: deps}
}

// Name 恒为 "strategy-runtime"。
func (m *StrategyRuntimeModule) Name() string { return "strategy-runtime" }

// Init 构造引擎并完成依赖注入；前序产物缺失即 fail-fast。
func (m *StrategyRuntimeModule) Init(context.Context) error {
	d := m.deps
	if d.DataEngine == nil || d.DataEngine.Provider == nil {
		return fmt.Errorf("kernel: strategy-runtime 依赖 data-engine 产物，但其为 nil" +
			"（BootOrder 被打乱？strategy-runtime 在第 7 位，data-engine 在第 3 位）")
	}
	if d.RiskEngine == nil || d.RiskEngine.RiskManager == nil {
		return fmt.Errorf("kernel: strategy-runtime 依赖 risk-engine 产物，但其为 nil" +
			"（BootOrder 被打乱？risk-engine 在第 5 位）")
	}
	if d.ExecEngine == nil || d.ExecEngine.Trader == nil {
		return fmt.Errorf("kernel: strategy-runtime 依赖 exec-engine 产物，但其为 nil" +
			"（BootOrder 被打乱？exec-engine 在第 6 位）")
	}
	if d.Store == nil {
		return fmt.Errorf("kernel: strategy-runtime 依赖 store，但其为 nil（装配传参缺失）")
	}

	engine, err := backtest.NewEngine(m.v, d.DataEngine.Provider, m.logger)
	if err != nil {
		return fmt.Errorf("kernel: strategy-runtime 构造引擎失败: %w", err)
	}
	engine.SetStore(d.Store)
	// CORE-V2-W5-V30-P6：PIT 越权审计的落地面。落地面由 cmd/analysis 用 store
	// 的连接池构造（本包不认识 pgxpool），这里只负责交给引擎。
	//
	// nil 不是"照常运行"：沙箱会退回 UnavailableAuditSink —— 越权照样拒绝、
	// 帧带着"没留痕"失败，但 sandbox.pit_audit_log 不会有行。这句后果必须
	// 留在日志里，并由就绪态 checks.sandbox_pit_audit 一并暴露。
	if d.PITAuditSink == nil {
		m.logger.Error().Msg("strategy-runtime: PIT 审计落地面缺失 —— wasm 越权会拒绝但 " +
			"sandbox.pit_audit_log 不会写行（就绪态 sandbox_pit_audit=unavailable）")
	} else {
		m.logger.Info().Str("table", "sandbox.pit_audit_log").
			Msg("PIT 越权审计已接线（CORE-V2-W5-V30-P6）—— 越权拒绝会落库")
	}
	engine.SetPITAuditSink(d.PITAuditSink)
	engine.SetDataAdapter(d.DataEngine.Adapter)
	engine.SetRiskManager(d.RiskEngine.RiskManager)
	// V3 M4 T4：模型推理宿主。未启用 ⇒ 不调用（引擎行为与接线前逐字节一致）；
	// 启用后 run 起点判一次模型路径，回退/拒绝语义在 pkg/model + pkg/backtest。
	if d.Model != nil {
		engine.SetModelDecider(d.Model)
		m.logger.Info().
			Str("artifact_hash", d.Model.Artifact().ArtifactHash).
			Str("serving_id", d.Model.Serving().ServingID).
			Msg("模型推理宿主已接入回测引擎（V3 M4 T4）—— run 起点判一次模型路径可用性")
	}
	// V-36：阈值熔断的**权益观测生产者**。回测/研究侧本来就有权益曲线
	// （Tracker.RecordDailyValue / GetTotalValue），所以阈值触发可以真的判、
	// 真的落库；未登记维度在启动与每个 run 的日志里点名「不可判」。
	if err := AttachBreakerObserver(engine, d.RiskEngine.Policy, d.Store, m.logger); err != nil {
		return fmt.Errorf("kernel: 熔断观测接线失败: %w", err)
	}
	// V-35.P3：换手记账的成交侧接线。回测/研究路径有真实成交（tracker 落账），
	// 每笔记进 `backtest:<runID>` 的当日换手账；实盘侧没有成交回报流，不在此列。
	if err := AttachTurnoverRecorder(engine, m.v, d.Store, m.logger); err != nil {
		return fmt.Errorf("kernel: 换手记账接线失败: %w", err)
	}
	// QT-51：trading.LiveTrader → execution.ExecutionPort 的适配只在装配层做。
	// SVC-CORE-BROKER-RETIRE 之后 Trader 就是 broker HTTP 通道本身，
	// 没有第二实现，也没有内存撮合回退。
	AttachLiveTrader(engine, d.ExecEngine.Trader)
	// D6：日内预热的取数通道（QT-64）。与 walk-forward 窗口工厂走
	// 同一个装配函数；nil 时该函数显式 Warn，不留静默出口。
	AttachMarketDataRouter(engine, d.Router, m.logger)
	// QT-66：规则快照 hash 的取数口。未接 = 每个写 provenance 的 run 都以
	// `risk_rules_unavailable` 失败（不再落空值）；启用但取不到同样失败（裁-11）。
	if err := AttachRiskRulesFromConfig(engine, m.v, m.logger); err != nil {
		return fmt.Errorf("kernel: risk rules resolve 装配失败: %w", err)
	}
	// CORE-V2-P1A：数据版本号的取数口。地址与取数面同源（`data_service.url`
	// 由 cmd/analysis 在 Boot 前解析一次后注入，本包不持有默认值）；token 复用
	// 同一个 `data_service.token`（CORE-V2-P1A-RESOLVE-AUTH），不新增配置键。
	// 取到空版本只记 unregistered；鉴权/网络失败让 run 失败。
	// walk-forward 的窗口引擎不走这里（本次范围只到主引擎）。
	engine.SetDatasetVersionResolver(NewDatasetVersionResolver(
		d.DataServiceURL, m.v.GetString("data_service.token"), m.logger))

	m.Engine = engine
	return nil
}

// Start no-op：引擎无常驻连接（回测运行期才拉数）。
func (m *StrategyRuntimeModule) Start(context.Context) error { return nil }

// Stop no-op：引擎无独立资源（store 的 pool 由 storage 统一 Close）。
func (m *StrategyRuntimeModule) Stop(context.Context) error { return nil }

// ─── 编译期合规检查 ────────────────────────────────────────────────
var (
	_ kernel.Module = (*DataEngineModule)(nil)
	_ kernel.Module = (*RiskEngineModule)(nil)
	_ kernel.Module = (*ExecEngineModule)(nil)
	_ kernel.Module = (*StrategyRuntimeModule)(nil)

	// SVC-CORE-RUN-RETIRE ③（2026-11-10）：`pkg/backtest` 的持久化端口是
	// 接口，这里自证生产实现仍满足它。断言放在装配层而不是 `pkg/backtest`
	// 或 `pkg/storage`：前者禁 import storage，后者 import backtest 会成环
	// （backtest → strategy → storage）。
	_ backtest.Storage = (*storage.PostgresStore)(nil)
)
