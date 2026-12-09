package backtest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	apperrors "github.com/ruoxizhnya/tellurion-kit/errors"
	"github.com/spf13/viper"
	"tellurion/pkg/backtest/cache"
	"tellurion/pkg/backtest/metrics"
	btstate "tellurion/pkg/backtest/state"
	"tellurion/pkg/execalgo"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	"tellurion/pkg/sandbox"
	"tellurion/pkg/sandbox/wasm"
	"tellurion/pkg/strategy"
	"tellurion/pkg/strategy/monitor"
	"tellurion/pkg/turnover"
)

import "tellurion/pkg/domain"

// Config holds backtest engine configuration.
type Config struct {
	InitialCapital float64  `mapstructure:"initial_capital"`
	CommissionRate float64  `mapstructure:"commission_rate"`
	SlippageRate   float64  `mapstructure:"slippage_rate"`
	RiskFreeRate   *float64 `mapstructure:"risk_free_rate"` // 三态：nil = 未配置（取 DefaultRiskFreeRate），显式 0 = 0%
	Seed           int64    `mapstructure:"seed"`           // 显式随机种子；缺省 0 = 固定确定性流（不得回退到墙钟）

	// LiquidityFactor（REV-09）：单笔委托量上限 = 当日成交量 × 本系数。
	// 零值回落 0.1（与 tracker 的默认一致，保持既有默认行为不变）；
	// 取值 > 1 会被 clamp 到 1（见 (*Engine).liquidityFactor）。
	LiquidityFactor float64 `mapstructure:"liquidity_factor"`

	// Trading rules.
	//
	// AUD-37: populated from the **top-level** `trading` key (see NewEngine),
	// NOT from `backtest.trading`. The `-` tag is what keeps this field out
	// of the `backtest:` unmarshal: leaving both paths open would make
	// `backtest.trading` a silently-shadowed second entry for the same
	// knobs, because the yaml's top-level block is always present. Go
	// callers of NewEngineWithOptions still set it directly.
	Trading TradingConfig `mapstructure:"-"`
}

// S7-P2-1: TradingConfig, PriceLimitConfig, and defaultTradingConfig()
// moved to pkg/backtest/contracts/contracts.go. They are re-exported
// here via type aliases in aliases.go so all callers
// (backtest.TradingConfig / backtest.defaultTradingConfig()) keep
// working unchanged.

// Engine is the backtesting engine that simulates trading strategies.
type Engine struct {
	mu sync.RWMutex

	// Configuration
	config Config

	// Market data provider (abstracted for testability)
	provider marketdata.Provider

	// riskServiceURL / httpClient 已随 CORE-RISK-REMOTE-FALLBACK-DEAD 删除：
	// engine 原先只在「没有进程内 RiskManager」时回落 HTTP risk-service，而两个
	// 生产入口（cmd/analysis、cmd/worker）都无条件注入 RiskManager，回落不可达。

	// Active backtest states — P1-18 (ADR-020):
	// 旧字段 `backtests map[string]*BacktestState` + `btMu sync.RWMutex` 已
	// 删除。状态现在通过 `StateStore` 接口管理，LRUStateStore 默认
	// capacity = 1000，防止长跑场景下无界增长导致 OOM。外部代码
	// 通过 Engine.StateStore() 访问；旧 API (`GetBacktestResult` 等)
	// 行为完全保留,内部委托到 store.Get。
	//
	// 工作流程：
	//   - RunBacktest  : store.Put(id, state)
	//   - Get*         : store.Get(id)
	//   - 周期性 GC    : store.Evict(keepN)  (可由 caller 调用)
	//   - LRU 自动驱逐 : Put 超过 capacity 时旧条目自动丢弃
	stateStore StateStore

	// monitorDetector 是 run 收尾监控用的漂移检测器（CORE-V2-P2A-A）。
	//
	// 默认是确定性的两窗对拍（`monitor.NewTwoWindowDriftDetector`）——
	// `pkg/ai/drift` 退役后 `DriftDetector` 一直没有生产实现，不在这里补上
	// 就等于「读面永远 monitor_unavailable」。装配层可用 SetMonitorDriftDetector
	// 替换；测试用它注入失败实现来驱动「失败必须响亮」那条腿。
	monitorDetector monitor.DriftDetector

	// Logger
	logger zerolog.Logger

	// L1 in-memory OHLCV cache —— **装配期种子**（QT-12 语义变更）。
	//
	// P1-16 (ADR-020) 拆分为 CacheManager 子组件；QT-12 之前 run 直接 warm
	// 这份，于是并发 run 互相覆盖、且跨 run 单调合并不清理（A7/A10）。
	// 现在每个 run 在 newRunContext 里拷一份自己的，**run 期间没人写这里**。
	// 留下它的理由只有两个：① LoadOHLCVInMemory / CacheManager() 是对外
	// API（测试与 bench 用它注入起点数据）；② 装配期注入的种子正是
	// 「每个 run 从同一份数据出发」的锚。
	//
	// Key: symbol, Value: all OHLCV bars for that symbol (sorted by date).
	// Populated via CacheManager.Warm() or CacheManager.Load().
	// CacheManager.Get() checks this first — zero-latency hit, falls back
	// to provider on miss. Eliminates N×D HTTP calls (N=stocks, D=trading
	// days) during a backtest run.
	cache *CacheManager

	// L1 factor cache —— 同 e.cache，**装配期种子**（QT-12）。run 用的是
	// runContext 里的副本（FactorCacheAccessor.Copy）。
	factor *FactorCacheAccessor

	// In-process risk manager — when set, position sizing, stop-loss, and
	// regime detection are computed locally without HTTP calls to risk-service.
	// Pass nil (default) to fall back to HTTP-based risk service calls.
	riskManager *risk.RiskManager

	// portfolioChainMode / portfolioChain 是 V3 组合链的生产入口（V3A-01 / R1-1）。
	//
	// 零值 = 未接线（等价 off），行为与接线前逐位一致。`shadow` 只计算目标组合
	// 并留痕，不改下单量；`authoritative` 在 R1-3 之前 fail-closed。装配点在
	// pkg/bootstrap.BuildBacktestEngine（见 portfolio_chain.go 的口径说明）。
	portfolioChainMode PortfolioChainMode
	portfolioChain     PortfolioChain

	// cooldownCfg 是 V-35.P5（E-V35-3）的冷静期配置：**非 nil 即接线**，每个
	// run 用 `risk.NewCooldownState` 造一份私有状态（runContext.cooldown）。
	//
	// 为什么不把状态直接挂在 Engine 上：同一台 Engine 会被并发 run 共享，
	// 冷却状态挂在引擎级字段上会让 A run 的止损把 B run 的开仓挡掉（那是
	// 一次假的「回测与实盘一致」）。这里只存不可变配置。
	//
	// nil = 本部署未接线（行为与接线前逐字节一致）。生产装配点在
	// pkg/bootstrap.BuildBacktestEngine。
	cooldownCfg *risk.CooldownConfig

	// cooldownPolicy 是止损成交的触发判据（I-V35.P1）。nil = 未接线：本 run 的
	// 止损仍按旧口径无条件触发，并逐次 Warn（不再静默「看起来有判据」）。
	//
	// 与 cooldownCfg 分开存：窗口是状态机的事，阈值是判据的事，两者版本化节奏不同。
	cooldownPolicy *risk.CooldownTriggerPolicy

	// cooldownObserver 是冷静期观察点（V-35.P6 审计 / E-V35-3 对拍）。
	// nil = 不观察。每个 run 造出的状态机都会装上它，于是「这条路径到底有没有
	// 调到 pkg/risk」可以被计数证明，而不是靠读代码。
	cooldownObserver risk.CooldownObserver

	// ParallelWorkers controls how many goroutines fetch data concurrently
	// inside each trading day. A value <= 0 means sequential (1 worker).
	parallelWorkers int

	// Optional DataAdapter for event-driven data pipeline with multi-source
	// fallback and runtime source switching. When set, provider reads are
	// routed through the adapter; when nil, the raw provider is used directly.
	dataAdapter *marketdata.DataAdapter

	// Optional Storage 端口（因子缓存 / 基本面 PIT / 复权基准 / run 留痕）。
	// When set, the engine pre-loads factor z-scores from DB before backtest,
	// eliminating per-symbol-per-day HTTP/DB queries for multi-factor strategies.
	// 具体实现由装配层注入（生产 = storage.PostgresStore），本包不依赖存储包。
	store Storage

	// adjStore 是 REV-18 复权基准快照的持久化端口。nil = 未注入（无库 /
	// 既有测试路径），快照完全直通。由 WithAdjustmentAnchorStore 注入；
	// 未注入但 e.store 在位时直接复用它的 anchor 端口（同一接口）。
	adjStore AdjustmentAnchorStore

	// provWriter 是 QT-63 的 provenance 写入端口。nil = 跟随 e.store
	// （生产路径：有库就落 quant.run_provenance）；测试可经
	// WithRunProvenanceWriter 注入替身。
	provWriter RunProvenanceWriter

	// provenanceOff = true 时完全不写 provenance（只读 / 演示装配）。
	provenanceOff bool

	// riskRulesProvider 是 QT-66 的规则快照 hash 取数口（裁-10）。
	// nil = 未接线：每次要写 provenance 的 run 都会失败（不再写空串）；
	// 非 nil 时每次 run 提交调用一次，取不到 hash 即 run 失败（裁-11）。
	riskRulesProvider RiskRulesProvider

	// datasetVersionResolver 是数据版本号的取数口（CORE-V2-P1A）。
	// nil = 本部署未接线（provenance 的 data_version 记空串 + not_configured）；
	// 非 nil 时每次 run 取一次，取不到只记 unregistered 缺口，不阻断 run
	// —— 版本号不改变回测结果，理由见 dataset_version.go。
	datasetVersionResolver DatasetVersionResolver

	// L1 基本面缓存（P2-12）：symbol → 按可用日升序的财报序列。
	//
	// 只在策略声明需要（strategy.FundamentalAware）时预热一次，回测期间只读。
	// 前视偏差不由这里挡 —— 由 OHLCVDataProvider 按每根 K 线的日期切，
	// 所以缓存里存着 asOf 之后的期数也不会泄漏未来。
	//
	// 受 e.mu 保护：Engine 实例是共享的，多个回测可以并发跑。
	fundamentals map[string]strategy.FundamentalSeries

	// L1 逐日估值快照（CORE-STRATEGY-SCREEN-LOCAL-VALUE）：symbol →
	// 按 trade_date 升序的 market.daily_basic 行。
	//
	// 只在策略声明 strategy.ValuationAware 时预热一次；回测期间按回放日做
	// PIT 截取（trade_date <= 决策日），不做运行时查询。
	// 受 e.mu 保护：Engine 实例是共享的，多个回测可以并发跑。
	// **装配期种子**（QT-12）：run 期间读写的是 runContext 里那份副本。
	dailyBasic map[string][]domain.DailyBasicValuation

	// L1 上市日历（P2-4）：symbol → 在市区间（上市日 / 摘牌日）。
	//
	// 空 map = 没有这份数据，引擎**不过滤**并如实上报（偏差维会带
	// PoolSourceCurrent 的 blocking）。绝不能反过来假设「没记录 = 一直在市」
	// —— 那正是幸存者偏差本身。
	//
	// **装配期种子**（QT-12）：run 期间读写的是 runContext 里那份副本。
	listing map[string]ListingWindow

	// liveBridge 桥接 backtest 信号到出站执行通道 (P1-17 ADR-020 / QT-51)。
	// 持有的是 execution.ExecutionPort（不是 trading.LiveTrader）——回测包
	// 不 import pkg/trading；实盘/paper 的适配由装配层注入。
	// 旧 SetLiveTrader / GetLiveTrader / ExecuteSignalViaLiveTrader 等方法名
	// 保留为 shim 委托到 bridge；QT-51 起参数/返回类型是 ExecutionPort。
	liveBridge *LiveBridge

	// executionBridge 桥接 ExecutionService (slippage / commission /
	// 限价单)。取代旧 `executionService ExecutionService` 字段；
	// 旧 SetExecutionService / GetExecutionService 保留为 shim。
	// ExecutionService 接口见 execution.go。
	executionBridge *ExecutionBridge

	// rng is the per-engine *rand.Rand, initialized from config.Seed in
	// NewEngine. Always retained (never discarded) so that any code path
	// needing deterministic randomness — e.g. per-backtest trade IDs,
	// bootstrap sampling in walk-forward, or future stochastic order-filling
	// models — can call e.RNG() to get a stable, replayable stream.
	// When config.Seed is 0 the engine falls back to a time-based seed and
	// the stream is non-replayable (intentional, for production runs).
	rng *rand.Rand

	// signalObserver 是 K5 切片 2 的信号对账钩子（可选）。非 nil 时每个
	// 交易日 getSignals 产出 domain.Signal 后、撮合前回调——把回测侧信号
	// 序列导出来，与 paper 侧（PaperSession.SignalCollector）的信号做
	// ReconcileSignals 比对。nil = 不观察（零行为变化）。
	signalObserver func(date time.Time, signals []domain.Signal)

	// signalProvider 是 K8 · SignalSpec 的可插拔信号供给（可选）。
	// nil = 用 strategy.LocalSignalProvider 默认本地实现（注册表 + 批式/
	// 流式双模式，行为与旧 getSignalsFromLocalStrategy 逐字节一致）。
	// 经 WithSignalProvider 注入远程/自定义实现（阶段 2 起）。
	signalProvider strategy.SignalProvider

	// authorityPhase 是 ADR-044 §6 的部署级权威阶段（K3 权威切换开关）。
	// 空串按 k3_before 处理（日频引擎权威，与既有生产行为一致）。切到
	// k3_after 后，只有事件内核产物能写权威 run 账本；日频引擎 run 在
	// recordRunProvenance 处被明确拒绝（fail-closed，不悄悄降级为 reference）。
	// 切换前提是事件内核覆盖全部策略执行路径（docs/TASKS.md 挂起条件）。
	authorityPhase AuthorityPhase

	// router 是规范层透明路由（D1 产物，pkg/marketdata）。
	//
	// D6 日内快照预加载的唯一取数通道：warmIntradayIfNeeded 在回测
	// 启动前经它按频率声明取 1m bar；回测期间策略只读快照，运行时
	// 禁止直接查 provider（红线，结构执法见 intraday.go 与
	// internal/repoguard 的 import 隔离护栏）。nil = 未接，
	// IntradayAware 策略用到日内特征时明确失败（不静默当 0）。
	router *marketdata.Router

	// L1 日内分钟快照（D6）：symbol → 按 ts 升序的 1m bar
	// （规范层类型，Frequency/VisibleAt 已由 Router 填好）。
	//
	// 回测启动前填充（warmIntradayIfNeeded 经 Router，或
	// SetIntradaySnapshot 直接注入），回测期间只读；nil = 没有这份
	// 数据，日内特征 provider 恒不可得（缺失≠0，不是 0）。
	//
	// 受 e.mu 保护：Engine 实例是共享的，多个回测可以并发跑。
	// **装配期种子**（QT-12）：run 读写的是 runContext 里的副本。
	intraday map[string][]domain.OHLCV

	// admission 是 run 准入闸（QT-12 ④）：并发上限 + 有界队列 + 内存预算
	// 与降级顺序都在 pkg/backtest/admission.go。nil = 显式关闭
	// （WithRunAdmissionDisabled）——生产路径不该有这种取值。
	admission *runAdmission

	// wasmBytesAccounting 上报 wasm 会话占用的线性内存字节
	// （QT-12 ⑤ 的 backtest_wasm_bytes 生产者）。nil = 装配方没有注入取数
	// 闭包；QT-26 起 WASM SignalProvider 已接线，但按 run 的字节聚合仍由
	// 装配方决定（WithWasmMemoryAccounting）。
	wasmBytesAccounting func() int64

	// wasmArtifacts 是策略名 → WASM 制品的装配期映射（QT-26）。
	// 只读；nil = 本进程没有手工/资产服务取回的制品，所有策略走本地注册表。
	// 经 WithWASMArtifacts 注入；runContext 在 newSignalProvider 里按名字选。
	wasmArtifacts map[string]WASMArtifact

	// wasmShardBudget 是 symbol scope 的分片预算（QT-25）。零值 =
	// 引擎默认：W 取本 run 的 parallelWorkers，预算 512 MiB，每实例 64 MiB。
	// 经 WithWASMShardBudget 注入。
	wasmShardBudget wasm.ShardBudget

	// wasmShardObserver 是分片三项指标的观察面（QT-25 ③）。
	// 装配期只读；nil = 不上报（日志仍有）。
	wasmShardObserver WASMShardObserver

	// pitAuditSink 是 PIT 越权审计的落地面（CORE-V2-W5-V30-P6）。
	//
	// 装配期一次性注入（SetPITAuditSink），run 内只读 —— 与 wasmArtifacts /
	// riskRulesProvider 同型，不是 run 私有的可变态。这里存的是**接口**：
	// 生产装配方传 sandbox.PGAuditSink，pkg/backtest 不认识 pgxpool。
	// nil = 未注入：沙箱退回 UnavailableAuditSink（越权照旧拒绝，但库里无痕），
	// 该状态必须在日志与就绪态里可见，不当作「一切正常」。
	pitAuditSink sandbox.AuditSink

	// breakerCfg 是 V-36 阈值熔断的**装配期**阈值声明；nil = 本部署未接
	// 权益观测生产者（阈值维不可判，绝不能读成「未超限」）。
	//
	// 状态机本身按 run 在 runContext 里构造（观测日期要求严格递增，挂共享
	// Engine 上会让并发 run 互相拒绝观测），所以 Engine 只留不可变配置。
	breakerCfg *risk.BreakerConfig

	// breakerTakeoverStore 是接管态的持久化端口（生产实现由装配层注入，
	// 本包不认识 pgxpool）。nil = 未接线：`SetBreakerObserver` 直接拒绝 ——
	// 触发必须落库，内存翻标志不算接管。
	breakerTakeoverStore risk.TakeoverStore

	// turnoverLedger 是本部署的换手记账**存储端口**（V-35.P3；生产实现
	// 由装配层注入，本包不认识 pgxpool）。nil = 未接线：回测成交不记换手账，
	// 行为与接线前逐字节一致。
	//
	// 记账源（turnover.Source）按 run 构造：日历取本 run 的交易日集合，
	// 账户作用域 `backtest:<runID>`，绝不写实盘账户。
	turnoverLedger turnover.Ledger

	// turnoverCfg 是换手记账的装配期不可变配置（日比例 / 开账留痕）。
	// 与 turnoverLedger 同时为 nil 或同时非 nil（SetTurnoverRecorder 一起写）。
	turnoverCfg *TurnoverRecorderConfig

	// modelDecider 是可选模型推理端口（V3 M4 T4）。装配期一次性注入
	// （WithModelDecider），run 内只读、只在 run 起点判一次「模型路径可用不可用」。
	//
	// nil = 本部署未接模型（M4 T4 只落骨架，族内推理由闸门选族后另单落地），
	// 行为与接线前逐字节一致。它不是 run 私有的可变态 —— 与 riskRulesProvider /
	// monitorDetector 同型，故不进 engineSeedFields（见 internal/repoguard）。
	modelDecider ModelDecider
}

// BacktestState is defined in state.go (P1-20) with internal locking
// (mu RWMutex) and a frozen flag. See state.go for the concurrency
// contract and accessor methods (GetStatus / SetStatus / Freeze /
// Snapshot / ...).

// S7-P2-1: BacktestRequest and BacktestResponse moved to
// pkg/backtest/contracts/contracts.go. Re-exported via aliases.go.

// MarketDataProvider 返回构造引擎时注入的取数面。
//
// B-05 的因子分析计算需要同一条取数通道（bulk 日线 + 股票列表）；再往
// ServerDeps 里加一个字段会被 deps_test.go 的字段总数断言拦住，因此从引擎
// 暴露既有依赖，而不是复制一份。
func (e *Engine) MarketDataProvider() marketdata.Provider {
	if e == nil {
		return nil
	}
	return e.provider
}

// NewEngine creates a new backtest engine.
func NewEngine(v *viper.Viper, provider marketdata.Provider, logger zerolog.Logger) (*Engine, error) {
	config := Config{}
	// AUD-40: viper's Sub returns a **nil** *viper.Viper when the key is
	// absent, and Unmarshal on it panics — the stack bottoms out in
	// viper.(*Viper).AllKeys dereferencing 0x0 — instead of returning an
	// error. A config with no `backtest:` block is legitimate: it should boot
	// on the defaults applied below, not crash the process. UnmarshalKey would
	// also do (it returns nil for a missing key), but Sub is kept because the
	// whole `backtest.*` subtree is one section and reading it as one unit is
	// what makes the intent obvious.
	if sub := v.Sub("backtest"); sub != nil {
		if err := sub.Unmarshal(&config); err != nil {
			return nil, apperrors.Wrap(err, apperrors.ErrCodeInvalidInput, "failed to unmarshal backtest config", "NewEngine")
		}
	}
	// AUD-37: the A-share trading rules live at the TOP LEVEL of the service
	// config (`trading:`), which is also the block cmd/analysis reads for the
	// live execution path. Reading the same block here is what makes the
	// engine and live trading share one source of truth instead of two sets
	// of fee assumptions that happen to agree today.
	//
	// UnmarshalKey returns nil when the key is absent, so a config without a
	// `trading:` block still boots on the defaults below.
	if err := v.UnmarshalKey("trading", &config.Trading); err != nil {
		return nil, apperrors.Wrap(err, apperrors.ErrCodeInvalidInput, "failed to unmarshal trading config", "NewEngine")
	}

	// strategy_service.url 已随 OBS-11 删除（策略信号只走本地注册表）。
	// risk_service.url 已随 CORE-RISK-REMOTE-FALLBACK-DEAD 删除（回落不可达）。

	// V-40 收口（2026-12-01）：滑点默认值只剩一个真相。
	//
	// 历史（REV-19）：这里曾先抓住「用户显式配置的滑点」，再给 config 填
	// DefaultSlippageRate（0.0001，tracker/paper 口径），执行服务拿到的是
	// 原始值（未配置时 0 ⇒ 回落 fees.FixedSlippageRate 0.001）。于是同一个
	// run 里两条成交路径有两种滑点：进场走执行服务付 0.1%，止损/止盈出场走
	// tracker.ExecuteTrade 只付 0.01%（见 engine_daily.go 的 stop-loss 分支）。
	//
	// 现在 DefaultSlippageRate 本身就是 fees.FixedSlippageRate（0.1%），
	// 默认值填进 config 之后直接交给执行服务：未配置 ⇒ 0.1%（与 REV-19 的
	// 生产行为一致），显式配 0.0001 ⇒ 两条路径同为 0.01%（此前只有执行服务
	// 跟随，tracker 那条仍是 0.01% 纯属巧合）。

	// Set defaults
	//
	// AD-3：initial_capital 必填在请求层，配置层的「0 ⇒ 1e6」兜底已删 —— 它只会
	// 让一个没写本金的部署看起来跑得通，而实际用的是调用方没指定的数值。
	if config.CommissionRate == 0 {
		config.CommissionRate = DefaultCommissionRate
	}
	if config.SlippageRate == 0 {
		config.SlippageRate = DefaultSlippageRate
	}
	// AD-4：risk_free_rate 在配置层也是三态 —— nil（未配置）才取默认，
	// 显式 `risk_free_rate: 0` 就是 0%。此前 `== 0 ⇒ 0.03` 让「无风险利率为 0」
	// 这个合法配置在配置文件里根本无法表达。
	if config.RiskFreeRate == nil {
		defaultRate := DefaultRiskFreeRate
		config.RiskFreeRate = &defaultRate
	}

	// AUD-37: fill each unset trading rule from its default — field by
	// field, NOT all-or-nothing. The old guard keyed the whole struct off
	// StampTaxRate, so a partial `trading:` block silently zeroed the rest
	// (and zero is not "unset" for the fee knobs). See
	// TradingConfig.WithDefaults.
	config.Trading = config.Trading.WithDefaults()

	// Initialize the engine-owned RNG.
	//
	// Sprint 6 P0-5 (ODR-013): the previous code called
	//     rand.New(rand.NewSource(config.Seed))
	// and threw the *rand.Rand return value away. The global state was
	// re-seeded but nothing in the engine held a handle to the source, so
	// any code that wanted to replay a backtest bit-for-bit had no way to
	// fork off a per-backtest RNG and no test could assert determinism.
	//
	// P1A 之后（2026-11-30 修订）：**随机性必须是显式输入，不能来自墙钟**。
	// 旧实现在 Seed == 0 时用 time.Now().UnixNano() 播种——同一个请求换个
	// 时刻重跑就会换一条随机流，与「同输入同输出」的可复现承诺正面对撞。
	// 现在 Seed 缺省固定为 0（确定性流），需要多样性就显式配 seed。
	//
	// 现状登记：引擎当前**没有**随机撮合环节，没有任何生产路径消费 RNG()，
	// 因此 seed 只参与 run 身份（provenance.seed / run_spec_hash），不参与
	// 数值。将来若有随机成分（成交抖动、bootstrap 抽样等），必须走
	// e.RNG() 并沿用这里的显式 seed，不得再引入墙钟。
	rng := rand.New(rand.NewSource(config.Seed))

	// Initialize default execution service
	execConfig := domain.ExecutionConfig{
		OrderType:      domain.OrderTypeMarket,
		SlippageModel:  "fixed",
		CommissionRate: config.CommissionRate,
		MinCommission:  config.Trading.MinCommission,
		InitialCapital: config.InitialCapital,
		// V-40：交给执行服务的就是 config 里的生效值（默认已由
		// DefaultSlippageRate 填好），不再走「传 0 让执行服务回落」的第二套默认。
		SlippageRate: config.SlippageRate,
	}
	executionService := NewBacktestExecutionService(execConfig)
	componentLogger := logger.With().Str("component", "backtest_engine").Logger()

	executionBridge := NewExecutionBridge(componentLogger)
	executionBridge.Set(executionService)

	// K3 权威阶段：默认 k3_before（既有生产行为）。非法取值直接拒起，
	// 不回落到默认 —— 回落等于悄悄决定「谁权威」。
	authorityPhase, err := AuthorityPhaseFromConfig(v)
	if err != nil {
		return nil, err
	}

	// P1-18 (ADR-020): 默认 LRU 1000 容量,防止长跑场景下无界增长 OOM。
	// 测试或生产可用 WithStateStore(NoopStateStore) 注入自定义实现。
	stateStore := NewLRUStateStore(DefaultStateStoreCapacity)

	eng := &Engine{
		config:          config,
		provider:        provider,
		logger:          componentLogger,
		cache:           cache.NewCacheManager(componentLogger),
		factor:          cache.NewFactorCacheAccessor(componentLogger),
		stateStore:      stateStore,
		liveBridge:      NewLiveBridge(componentLogger),
		executionBridge: executionBridge,
		rng:             rng,
		monitorDetector: monitor.NewTwoWindowDriftDetector(),
		authorityPhase:  authorityPhase,
	}
	componentLogger.Info().
		Str("authority_phase", string(authorityPhase)).
		Str("authoritative_engine", string(authorityPhase.AuthoritativeEngine())).
		Msg("engine authority phase resolved")
	// QT-12：准入闸默认开（并发上限 min(GOMAXPROCS,4) + 内存预算）。
	eng.admission = newRunAdmission(admissionFromViper(v), nil)
	return eng, nil
}

// NewEngineWithOptions creates a new Engine from a parsed Config + Provider,
// then applies a list of EngineOption (functional injection).
//
// P1-19 (ADR-020): the new construction path. Preferred for new code:
//
//	eng, err := NewEngineWithOptions(cfg, provider,
//	    WithRiskManager(rm),
//	    WithDataAdapter(adapter),
//	    WithLiveTrader(port),
//	)
//
// Backward compat: NewEngine(v, provider, logger) remains as a thin
// wrapper that parses config from viper and calls NewEngineWithOptions
// (no EngineOptions). Caller-controlled options should use this new path.
func NewEngineWithOptions(cfg Config, provider marketdata.Provider, opts ...EngineOption) (*Engine, error) {
	if provider == nil {
		return nil, apperrors.New(apperrors.ErrCodeInvalidInput, "provider is required").WithOperation("NewEngineWithOptions")
	}

	// Apply defaults identical to NewEngine so callers passing a partial
	// Config get the same behavior.
	if cfg.CommissionRate == 0 {
		cfg.CommissionRate = DefaultCommissionRate
	}
	if cfg.SlippageRate == 0 {
		cfg.SlippageRate = DefaultSlippageRate
	}
	// AD-4：配置层三态，nil 才取默认；显式 0 保持 0%。
	if cfg.RiskFreeRate == nil {
		defaultRate := DefaultRiskFreeRate
		cfg.RiskFreeRate = &defaultRate
	}
	// AUD-37: field-by-field defaults, mirroring NewEngine.
	cfg.Trading = cfg.Trading.WithDefaults()

	// Initialize random seed (mirrors NewEngine; P0-5).
	// 随机性只来自显式配置：缺省 0 即确定性流，绝不回退到墙钟
	// （2026-11-30 修订，见 NewEngine 的同类注释）。
	rng := rand.New(rand.NewSource(cfg.Seed))

	componentLogger := zerolog.New(nil).With().Str("component", "backtest_engine").Logger()

	// Default ExecutionService (mirrors NewEngine).
	execConfig := domain.ExecutionConfig{
		OrderType:      domain.OrderTypeMarket,
		SlippageModel:  "fixed",
		CommissionRate: cfg.CommissionRate,
		MinCommission:  cfg.Trading.MinCommission,
		InitialCapital: cfg.InitialCapital,
		// V-40：此前这里**没有**传 SlippageRate，执行服务拿 0 后回落到
		// fees.FixedSlippageRate —— 与 cfg.SlippageRate（当时 0.0001）分叉。
		// 现在两条路径同取一个值。
		SlippageRate: cfg.SlippageRate,
	}
	executionBridge := NewExecutionBridge(componentLogger)
	executionBridge.Set(NewBacktestExecutionService(execConfig))

	// P1-18 (ADR-020): 默认 LRU StateStore;通过 WithStateStore 可覆盖
	// (例如测试用 NoopStateStore,生产用 PersistentStateStore)。
	stateStore := NewLRUStateStore(DefaultStateStoreCapacity)

	eng := &Engine{
		config:          cfg,
		provider:        provider,
		logger:          componentLogger,
		cache:           cache.NewCacheManager(componentLogger),
		factor:          cache.NewFactorCacheAccessor(componentLogger),
		stateStore:      stateStore,
		liveBridge:      NewLiveBridge(componentLogger),
		executionBridge: executionBridge,
		rng:             rng,
		monitorDetector: monitor.NewTwoWindowDriftDetector(),
	}
	// QT-12：默认档准入；WithRunObserver / WithRunAdmissionDisabled 覆盖。
	eng.admission = newRunAdmission(defaultAdmissionConfig(), nil)
	applyOptions(eng, opts)
	// QT-14 装配期门：有状态 provider 必须实现 SessionLifecycle，否则当场
	// 拒绝构造 ——「跑起来才发现串状态」就晚了。bootstrap（BuildBacktestEngine）
	// 对这里的错误直接 Fatal，生产路径没有静默降级的出口。
	if err := strategy.ValidateSessionLifecycle(eng.signalProvider); err != nil {
		return nil, apperrors.Wrap(err, apperrors.ErrCodeInvalidInput,
			"signal provider rejected at assembly (QT-14)", "NewEngineWithOptions")
	}
	return eng, nil
}

func (e *Engine) SetDataAdapter(adapter *marketdata.DataAdapter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dataAdapter = adapter
	if adapter != nil {
		e.logger.Info().Str("source", adapter.Primary()).Msg("DataAdapter attached to engine")
	}
}

// RNG returns the engine's *rand.Rand. The stream is fully deterministic
// when NewEngine was called with a non-zero Config.Seed; otherwise it is
// seeded from time.Now() and is non-replayable.
//
// Callers that need a stable, byte-equal stream across processes
// (regression tests, golden fixtures, property tests) MUST construct the
// engine with a fixed seed. Callers that need a per-backtest sub-stream
// should fork from this one with rand.New(rand.NewSource(e.RNG().Int63()))
// — that way the top-level seed is the only thing that needs to be
// recorded in test fixtures.
//
// Concurrency: *rand.Rand methods are safe for concurrent use (Go std
// documents this since 1.0), so callers may share e.RNG() across
// goroutines without extra synchronization.
func (e *Engine) RNG() *rand.Rand {
	return e.rng
}

// SetSignalObserver 注册 K5 切片 2 的信号对账观察钩子（可选）。传 nil 取消。
//
// 观察点在 runBacktestInternal 的日循环内：getSignals 产出 domain.Signal 后、
// **QT-21 规范化（排序 + 重复合并）之后**、processSignalsAndExecuteTrades
// 之前。此刻信号尚未受风控/持仓抵扣/资金约束影响，是与 paper 侧
// PaperSession.SignalCollector 同构的那一层——正是信号对账（ReconcileSignals）
// 要比对的输入。默认 nil，生产路径零行为变化。
func (e *Engine) SetSignalObserver(observer func(date time.Time, signals []domain.Signal)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.signalObserver = observer
}

// SetStore 注入持久化端口（因子缓存 / 基本面 PIT / 复权基准 / run 留痕）。
// 传 nil 表示本部署没有库：四项能力全部退化为直通。
func (e *Engine) SetStore(store Storage) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.store = store
	if store != nil {
		e.logger.Info().Msg("storage ports attached to engine — factor cache warming enabled")
	}
}

// SetPITAuditSink 注入 PIT 越权审计的落地面（CORE-V2-W5-V30-P6）。
//
// 装配期一次，run 内只读：runContext 在 newSignalProvider 里取出它，随
// wasmSignalProvider 进 BeginRun，最终落到 wasm.WASMSandbox.SetPITAuditSink。
//
// 传 nil = 本引擎没有审计落地面。**这不是"照常运行"**：沙箱退回
// UnavailableAuditSink（越权照样拒绝、Frame.Close 报审计失败），但库里不会
// 有行。所以这里打 Warn，把"审计不可用"这句话留在日志里；就绪态由装配方
// 经 PITAuditSink() 读出并暴露，同样不静默。
func (e *Engine) SetPITAuditSink(sink sandbox.AuditSink) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pitAuditSink = sink
	if IsPITAuditSinkUnavailable(sink) {
		e.logger.Warn().Msg("PIT audit sink is unavailable — overreach is still rejected, " +
			"but sandbox.pit_audit_log will have no row (audit unavailable, not 'business as usual')")
		return
	}
	e.logger.Info().Msg("PIT audit sink attached to engine — wasm overreach will land in sandbox.pit_audit_log")
}

// IsPITAuditSinkUnavailable 判断落地面是否"名义上有、实际写不进去"。
//
// nil 与 sandbox.UnavailableAuditSink 都算不可用：后者是沙箱的默认占位，
// 越权会让帧失败，但库里永远不会有行。装配方若显式塞了它，就绪态不能报 ok。
func IsPITAuditSinkUnavailable(sink sandbox.AuditSink) bool {
	if sink == nil {
		return true
	}
	_, placeholder := sink.(sandbox.UnavailableAuditSink)
	return placeholder
}

// PITAuditSink 返回当前注入的审计落地面；nil = 未注入（审计不可用）。
//
// 只给装配方/就绪态读，不用于写入 —— 写入发生在沙箱内部。
func (e *Engine) PITAuditSink() sandbox.AuditSink {
	if e == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.pitAuditSink
}

// SetRunObserver 把准入/缓存账的观察面挂到本引擎的准入闸（QT-12 ⑤）。
//
// 为什么是 setter 不是 option：装配方（cmd/analysis）先建引擎、再建
// metrics，顺序反过来的话 option 路径拿不到 m。行为与 WithRunObserver
// 完全一致，共用同一条闸内落点（runAdmission.attachObserver）。
//
// ⚠️ 一个如实登记的口径限制：**闸是按引擎算的**。一个进程里有两个引擎
// （walk-forward 的每窗口工厂就是第二个），runs_active 会被后发布者覆盖、
// 内存预算也各算各的 —— 进程总账比单看数字宽松。多引擎共享一份进程级
// 准入账是 QT-12 的遗留项，见 docs/TASKS.md。
func (e *Engine) SetRunObserver(ob RunObserver) {
	e.mu.Lock()
	gate := e.admission
	e.mu.Unlock()
	if gate == nil {
		e.logger.Warn().Msg("SetRunObserver 被忽略：准入闸已通过 WithRunAdmissionDisabled 关闭")
		return
	}
	gate.attachObserver(ob)
}

// SetWASMShardObserver 把 symbol scope 分片指标（QT-25 ③）的观察面挂到
// 本引擎。与 SetRunObserver 同理是 setter：装配方先建引擎、再建 metrics。
// nil = 不上报（日志仍有）。
func (e *Engine) SetWASMShardObserver(ob WASMShardObserver) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.wasmShardObserver = ob
}

// SetMonitorDriftDetector 替换 run 收尾监控用的漂移检测器（CORE-V2-P2A-A）。
//
// 传 nil 是合法装配：收尾会把结论记成 `drift_detector_not_configured`
// 并让读面显式 `monitor_unavailable` —— 「没接」不能看起来像「测了没事」。
func (e *Engine) SetMonitorDriftDetector(d monitor.DriftDetector) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.monitorDetector = d
}

// monitorDriftDetector 是 run 内部读取检测器的唯一入口（受 e.mu 保护）。
func (e *Engine) monitorDriftDetector() monitor.DriftDetector {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.monitorDetector
}

// GetBacktestMonitorReport 返回一次 run 的监控结论（P2a-a 读面）。
//
// stateFound=false 表示内存态里没有这次 run（已被 LRU 驱逐，或在别的进程里跑）；
// stateFound=true 且 report=nil 表示状态在、但这份观测不存在（运行中 / 旧 run）。
// 两种「没有」在 HTTP 读面上必须分开措辞，不能都当成「健康」。
func (e *Engine) GetBacktestMonitorReport(backtestID string) (report *btstate.RunMonitorReport, stateFound bool) {
	st, ok := e.stateStore.Get(backtestID)
	if !ok || st == nil {
		return nil, false
	}
	return st.MonitorReport(), true
}

func (e *Engine) DataAdapter() *marketdata.DataAdapter {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.dataAdapter
}

func (e *Engine) SwitchDataSource(ctx context.Context, name string, p marketdata.Provider) error {
	e.mu.RLock()
	adapter := e.dataAdapter
	e.mu.RUnlock()

	if adapter == nil {
		return fmt.Errorf("no DataAdapter set — call SetDataAdapter first")
	}
	if err := adapter.SetPrimary(name, p); err != nil {
		return err
	}
	e.logger.Info().Str("new_source", name).Msg("Data source switched via engine")
	return nil
}

func (e *Engine) effectiveProvider() marketdata.Provider {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.dataAdapter != nil {
		return e.dataAdapter
	}
	return e.provider
}

// RunBacktest executes a backtest with the given parameters.
//
// 等价于 `RunBacktestWithIdentity(ctx, req, RunIdentity{})`：不带 V3 策略定义
// 身份的调用保持原样，provenance 落 `definition_binding=unbound`。
func (e *Engine) RunBacktest(ctx context.Context, req BacktestRequest) (*BacktestResponse, error) {
	return e.RunBacktestWithIdentity(ctx, req, RunIdentity{})
}

// RunBacktestWithIdentity 是 RunBacktest 的**带身份**版本（V3A-03 / R2-2）。
//
// 身份是**单次 run 的输入**，不是引擎级配置：同一台 Engine 会被并发 run 共享，
// 把 definition_hash 挂在引擎上会让 A run 的身份写到 B run 的 provenance
// （与冷静期状态机同一条教训：状态必须按 run 构造）。
//
// 未给 identity 时行为与 RunBacktest 逐字节一致。
func (e *Engine) RunBacktestWithIdentity(
	ctx context.Context, req BacktestRequest, identity RunIdentity,
) (*BacktestResponse, error) {
	if err := ValidateRunIdentity(identity); err != nil {
		return nil, err
	}

	// CORE-AI-GEN-WASM-CARRIER C4：请求级 wasm 制品的名字必须与本次策略一致。
	// 装配层已按 req.Strategy 设置 Name（双保险）；这里拒绝程序化调用方把
	// A 的制品塞给 B 的 run —— 拿错字节跑出来的结果看起来完全正常，正是
	// 最危险的那类静默。
	if a, ok := WASMArtifactFrom(ctx); ok && a.Name != req.Strategy {
		return nil, apperrors.New(apperrors.ErrCodeInvalidInput,
			fmt.Sprintf("run-scoped wasm artifact is for strategy %q but this run runs %q", a.Name, req.Strategy)).
			WithOperation("RunBacktest")
	}

	// K3 权威闸（预检）：k3_after 下日频引擎 run 在入口就拒绝，不等跑完再拒。
	// 与 recordRunProvenance 的写入口闸形成双保险（无 sink 的部署同样拦得住）。
	if err := e.validateRunAuthority(req.EffectiveKernel()); err != nil {
		return nil, err
	}
	startDate, endDate, err := e.parseBacktestDateRange(ctx, req)
	if err != nil {
		return nil, err
	}

	// AD-3：initial_capital 必填 —— 不再回落到 config.InitialCapital。
	// 「未填」与「显式 0」在值类型上同形，两者都拒；静默补 1e6 会让调用方拿到
	// 一份本金不是自己意图、却看起来完全正常的回执。
	initialCapital := req.InitialCapital
	if initialCapital <= 0 {
		return nil, apperrors.New(apperrors.ErrCodeInvalidInput,
			fmt.Sprintf("initial_capital 必填且必须为正有限值（未填与 0 都拒，不再默认 1e6），得到 %v", initialCapital)).
			WithOperation("RunBacktest")
	}
	// AD-4：risk_free_rate 是三态，两侧都按 nil 判。
	//	请求非 nil ⇒ 用请求值（显式 0 就是 0%）；
	//	请求 nil  ⇒ 用配置值（配置层同样三态，显式 0 就是 0%）；
	//	配置 nil  ⇒ 只有「两层都没给」才落到 DefaultRiskFreeRate。
	riskFreeRate := DefaultRiskFreeRate
	if e.config.RiskFreeRate != nil {
		riskFreeRate = *e.config.RiskFreeRate
	}
	if req.RiskFreeRate != nil {
		riskFreeRate = *req.RiskFreeRate
	}

	// weight_replay 的票池来自信号标的集合（不是 resolveStockPool 的索引/显式池）：
	// 它是目标权重回放，能成交的标的只可能是被给了权重的那些。
	var stockPool []string
	if req.Strategy == WeightReplayStrategy {
		stockPool, err = weightReplayStockPool(req)
	} else {
		stockPool, err = e.resolveStockPool(ctx, req, startDate)
	}
	if err != nil {
		return nil, err
	}

	// QT-20：参数投递第一层在这里落地 —— 生效值 = 策略清单默认 ⊕ run
	// 覆写。未知键 / 类型 / 范围在这里当场拒绝（ErrCodeInvalidInput ⇒
	// HTTP 400），不把「拼错的参数名」带进日循环后才由策略静默忽略。
	// 没有覆写时不做解析（保持既有路径零变化）：生效值仍由 provenance
	// 按 manifest 默认值记录，provider 的 RunMeta.Params 留空。
	var effParams map[string]any
	if len(req.StrategyParams) > 0 {
		effParams, err = ResolveStrategyParams(req.Strategy, req.StrategyParams)
		if err != nil {
			return nil, apperrors.New(apperrors.ErrCodeInvalidInput, err.Error()).WithOperation("RunBacktest")
		}
	}

	// QT-63：进程内调用方（job 服务）可以用 RunID 把身份对齐到编排的 run id；
	// 没给就自己生成。对外 HTTP 请求无法设置它（DTO 上是 json:"-"）。
	backtestID := req.RunID
	if backtestID == "" {
		backtestID = uuid.New().String()
	}
	state := e.newBacktestState(backtestID, req, stockPool, startDate, endDate, initialCapital, riskFreeRate)
	// V3A-03 / R2-2：把本 run 的策略定义身份写进 run 私有状态（不是引擎字段）。
	// provenance 从 state.Params 读它，落到 definition_hash / definition_binding。
	state.Params.DefinitionHash = identity.DefinitionHash
	// V3A-05 / R2-3：研究协议身份同样按 run 构造，落到 protocol_hash /
	// protocol_binding 与 universe_ref / label_ref。
	state.Params.ProtocolHash = identity.ProtocolHash
	state.Params.UniverseRef = identity.UniverseRef
	state.Params.LabelRef = identity.LabelRef
	// QT-20：把生效参数写进本 run 的 params（domain.BacktestParams.Params 的
	// 契约语义就是「实际生效值」）。provider 的 RunMeta.Params 与
	// provenance 的 params_json / params_hash 都从这里取，三处同源。
	state.Params.Params = effParams
	e.stateStore.Put(backtestID, state)

	// weight_replay 走独立的组合级回放路径（见 weight_replay.go）；其余策略走既有日循环。
	var result *cdom.BacktestResult
	if req.Strategy == WeightReplayStrategy {
		result, err = e.runWeightReplay(ctx, state, req)
	} else {
		result, err = e.runBacktestInternal(ctx, state)
	}
	if err != nil {
		state.SetStatus(StatusFailed)
		state.SetError(err)
		state.Freeze()
		return &BacktestResponse{
			ID:        backtestID,
			Status:    StatusFailed,
			Error:     err.Error(),
			StartedAt: state.StartedAt.Format(time.RFC3339),
		}, err
	}

	state.SetResult(result)
	state.SetCompletedAt(time.Now())

	// OBS-01（切片 2）：无效运行在 state store 里同样不得被写成「成功」。
	// result.InvalidReasons 由 runBacktestInternal 在返回前算好并挂上（见
	// 本函数下方返回前的裁定段），这里据它决定状态：无效 → "invalid"，
	// 有效 → "completed"（正常路径行为一字不变）。读路径
	// （GetBacktestResult / 两个 GET 端点）据此才能不再把同一份结果说成
	// completed —— 那正是 OBS-01 读路径的另一半。
	stateStatus := StatusCompleted
	if len(result.InvalidReasons) > 0 {
		stateStatus = StatusInvalid
	}
	state.SetStatus(stateStatus)
	state.Freeze()

	return e.buildBacktestResponse(backtestID, req, state, result, initialCapital), nil
}

// runWeightReplay 执行 weight_replay 分支：按信号标的取日线 → 组合级权重回放 →
// 用唯一指标实现补齐绩效。
//
// 指标调用放在本文件（而非 weight_replay.go）：`internal/repoguard` 冻结了允许
// import `pkg/backtest/metrics` 的文件面，engine.go 已在快照内，weight_replay.go
// 不在。绩效公式只能有一份实现（ADR-039），这里不另写一套 Sharpe。
func (e *Engine) runWeightReplay(ctx context.Context, state *BacktestState, req BacktestRequest) (*cdom.BacktestResult, error) {
	params := state.Params
	bars, err := e.loadWeightReplayBars(ctx, params.StockPool, params.StartDate, params.EndDate)
	if err != nil {
		return nil, apperrors.Wrap(err, apperrors.ErrCodeDataQuality, "weight_replay 取数失败", "RunBacktest")
	}
	values, trades, err := weightReplay(params.InitialCapital, req.Signals, bars, e.logger)
	if err != nil {
		return nil, apperrors.Wrap(err, apperrors.ErrCodeInvalidInput, "weight_replay 回放失败", "RunBacktest")
	}

	res := metrics.GenerateBacktestResult(values, trades, params.RiskFreeRate, params.StartDate, params.EndDate, params.InitialCapital)
	// OBS-01：票池规模 = 信号标的数（weight_replay 的 eligibleUniverse 就是信号
	// 覆盖的标的）；无效裁定与其余路径同一实现（CheckValidity）。
	n := len(params.StockPool)
	res.UniverseMaxSize = &n
	res.InvalidReasons = InvalidReasonCodes(CheckValidity(&res))
	return &res, nil
}

// parseBacktestDateRange parses and validates the request date range and
// verifies the trading calendar has data for it.
func (e *Engine) parseBacktestDateRange(ctx context.Context, req BacktestRequest) (time.Time, time.Time, error) {
	startDate, err := time.Parse("2006-01-02", req.StartDate)
	if err != nil {
		return time.Time{}, time.Time{}, apperrors.Wrap(err, apperrors.ErrCodeInvalidInput, "invalid start_date format: "+req.StartDate, "RunBacktest")
	}
	endDate, err := time.Parse("2006-01-02", req.EndDate)
	if err != nil {
		return time.Time{}, time.Time{}, apperrors.Wrap(err, apperrors.ErrCodeInvalidInput, "invalid end_date format: "+req.EndDate, "RunBacktest")
	}

	hasCalendar, err := e.checkCalendarExists(ctx, startDate, endDate)
	if err != nil {
		e.logger.Warn().Err(err).Msg("Calendar check error, proceeding anyway")
	} else if !hasCalendar {
		return time.Time{}, time.Time{}, errTradingCalendarNotSynced()
	}
	return startDate, endDate, nil
}

// errTradingCalendarNotSynced 是「库里没有交易日历」这个前置失败的**唯一构造点**。
//
// 分类是 DATA_QUALITY 而不是 INVALID_INPUT：请求本身没有任何问题，缺的是
// **库里的数据**。定成 INVALID_INPUT 等于对调用方说「你传错了」，而它该收到的是
// 「当前数据状态不满足前置」—— 两者的 HTTP 状态也不同（409 vs 400），
// 映射见 internal/httpserver.StatusForAppError（AUD-60：这条原先被拍平成 500）。
//
// 收敛成函数是为了让它**可被单测钉住**：Engine 的持久化端口是接口，
// 「走到这个分支」需要一份没有日历的真数据实现；但「这个分支给出的分类
// 是什么」不需要 —— 见 errTradingCalendarNotSynced_test.go 与真环境 A/B
// （请求一个库里没有日历的区间应得 409）。
func errTradingCalendarNotSynced() error {
	return apperrors.New(apperrors.ErrCodeDataQuality,
		"trading calendar not synced, please run POST /api/sync/jobs with job_type=trading_calendar first (with exchange 'SSE' or 'both')").
		WithOperation("RunBacktest")
}

// errRequiredFactorsUnavailable 是「策略必需因子整体无缓存」的唯一构造点。
//
// 分类与 errTradingCalendarNotSynced 一致：DATA_QUALITY（缺的是库里的数据，
// 不是请求参数），HTTP 409。收敛成函数是为了让「这条分支给什么分类」能被
// 单测钉住 —— 见 factor_coverage_test.go。
func errRequiredFactorsUnavailable(strategyName string, missing []cdom.FactorType, start, end time.Time) error {
	names := make([]string, 0, len(missing))
	for _, f := range missing {
		names = append(names, string(f))
	}
	sort.Strings(names)
	return apperrors.New(apperrors.ErrCodeDataQuality, fmt.Sprintf(
		"strategy %q requires factors [%s], but none could be materialized for %s..%s. "+
			"public.factor_cache is a retired legacy table (no writer, and the coverage gate no longer reads it); "+
			"on-demand evaluation (ADR-037 D2) also produced no valid cross-section — the input fields are missing, "+
			"or the factor kernel is code/pending and cannot be derived. The run would silently produce zero signals. "+
			"Refusing to run.",
		strategyName, strings.Join(names, " "), start.Format("2006-01-02"), end.Format("2006-01-02"))).
		WithOperation("RunBacktest")
}

// resolveStockPool returns the stock pool from the request, expanding index
// constituents when an IndexCode is supplied and StockPool is empty.
func (e *Engine) resolveStockPool(ctx context.Context, req BacktestRequest, startDate time.Time) ([]string, error) {
	stockPool := req.StockPool
	// DATA-01：调用方可能传 `csi300` 这类人类写法，库里存的是 `000300.SH`。
	// 口径翻译在这里做（见 index_alias.go），未命中的原样透传 ⇒ 查不到 ⇒ 空票池 ⇒
	// 既有 fail-loud 语义接管。
	indexCode := normalizeIndexCode(req.IndexCode)
	if len(stockPool) == 0 && indexCode != "" {
		// SVC-CORE-DATA-RETIRE（2026-11-08）：index_constituents 随数据面退役，
		// core 不再直查成分股。指数成分展开改由调用方给出 StockPool（数据服务
		// 面的成分读面归 G3）——这里 fail-loud 而不是静默返回空票池。
		return nil, apperrors.New(apperrors.ErrCodeInvalidInput,
			"index_code expansion is retired with the data plane; provide stock_pool explicitly").
			WithOperation("RunBacktest")
	}
	if len(stockPool) == 0 {
		return nil, apperrors.New(apperrors.ErrCodeInvalidInput, "stock_pool or index_code is required").WithOperation("RunBacktest")
	}
	return stockPool, nil
}

// resolveRunUniverse 在 run 前一次性解析**稳定票池**（QT-23 · §2.6）：
//
//	RunUniverse := sort(dedup(P0 ∪ P1 ∪ P2))
//	P0 = 期初持仓（resume 来自检查点；新建 run 为空）
//	P1 = StockPool（请求直接给定时，不做时点过滤）
//	P2 = IndexCode 给定时的区间成分历史并集（含已调出）
//
// 关键约束：**run 期间只增不减**，且必须在 dataset_snapshot_hash 之前算完。
// 运行中的成交不得反向扩张它（否则 symbol_idx 又会在中途变化）。
//
// P2 的取数代价是「每个交易日一次成分查询」——只在请求带 IndexCode 时发生；
// 单次读失败**不阻断** run，但会如实告警「该日成分未并入」，避免把
// 「读不到」静默当成「没有成分」。
func (e *Engine) resolveRunUniverse(
	ctx context.Context,
	params domain.BacktestParams,
	tradingDays []time.Time,
	logger zerolog.Logger,
) []string {
	// SVC-CORE-DATA-RETIRE（2026-11-08）：区间成分历史（P2）的取数面随
	// index_constituents 退役；这里传 nil reader，unionRunUniverse 会如实
	// 告警「该日成分未并入」，而不是把「读不到」静默当成「没有成分」。
	return unionRunUniverse(ctx, params.StockPool, params.IndexCode, tradingDays, nil, logger)
}

// indexConstituentReader 是 resolveRunUniverse 需要的最小取数面。
// 抽成接口只为让「区间成分并集」可以脱离真库被单测；生产侧在
// SVC-CORE-DATA-RETIRE（2026-11-08）后传 nil（成分读面归数据服务仓）。
type indexConstituentReader interface {
	GetIndexConstituentsByDate(ctx context.Context, indexCode string, date time.Time) ([]string, error)
}

// unionRunUniverse 是 RunUniverse 冻结公式的唯一实现（见 resolveRunUniverse）。
func unionRunUniverse(
	ctx context.Context,
	pool []string,
	indexCode string,
	tradingDays []time.Time,
	reader indexConstituentReader,
	logger zerolog.Logger,
) []string {
	set := make(map[string]struct{}, len(pool))
	for _, sym := range pool {
		if sym != "" {
			set[sym] = struct{}{}
		}
	}

	if indexCode != "" {
		if reader == nil {
			logger.Warn().
				Str("index_code", indexCode).
				Msg("index_code 给定但无 store：RunUniverse 只能包含 StockPool，区间成分并集不可得")
		} else {
			for _, day := range tradingDays {
				symbols, err := reader.GetIndexConstituentsByDate(ctx, indexCode, day)
				if err != nil {
					logger.Warn().Err(err).
						Str("index_code", indexCode).
						Time("date", day).
						Msg("index constituents read failed — 该日成分未并入 RunUniverse")
					continue
				}
				for _, sym := range symbols {
					if sym != "" {
						set[sym] = struct{}{}
					}
				}
			}
		}
	}

	out := make([]string, 0, len(set))
	for sym := range set {
		out = append(out, sym)
	}
	sort.Strings(out)
	return out
}

// newBacktestState constructs the initial BacktestState for a run.
func (e *Engine) newBacktestState(backtestID string, req BacktestRequest, stockPool []string, startDate, endDate time.Time, initialCapital, riskFreeRate float64) *BacktestState {
	return &BacktestState{
		ID:     backtestID,
		Status: "running",
		Params: domain.BacktestParams{
			StrategyName:   req.Strategy,
			StockPool:      stockPool,
			StartDate:      startDate,
			EndDate:        endDate,
			InitialCapital: initialCapital,
			RiskFreeRate:   riskFreeRate,
			// FillTiming 在这**唯一**一处把请求声明折成生效值（默认语义见
			// contracts.EffectiveFillTiming）；日循环入口再严格校验它拿到的是
			// 已知口径。野值在这里原样透传，好让入口报出「你声明的那个不认识」，
			// 而不是在这里被静默换成默认。
			FillTiming: req.EffectiveFillTiming().String(),
			// Kernel 同理取生效值：provenance 记的是**实际执行核**（N6-5），
			// 不是请求里那一串字。
			Kernel: req.EffectiveKernel(),
			// 归一化后的指数代码（票池已由它展开进 StockPool）；provenance
			// 用它记「票池从哪来」。
			IndexCode: normalizeIndexCode(req.IndexCode),
		},
		StartedAt: time.Now(),
		Tracker: NewTracker(
			initialCapital,
			e.config.CommissionRate,
			e.config.SlippageRate,
			e.config.Trading,
			e.logger,
		),
		TargetPositions: make(map[string]*domain.TargetPosition),
	}
}

// breakerDrawdownOf 把权益曲线折成熔断观测要的**正数跌幅**（0.3 = 跌 30%）。
//
// 唯一公式仍是 `metrics.CalculateMaxDrawdown`（ADR-048 D1/D2；该函数按负数返回，
// 0 = 从未跌破峰值）。放在 engine.go 而不是 breaker_observer.go：repoguard 的
// `TestAnalyticsImplementationStaysFrozenInCore` 冻结了 core 里允许 import
// `pkg/backtest/metrics` 的文件面，本文件已在快照内，新文件不在 —— 这不是
// 口径变更，只是把调用放在已登记的文件里。
func breakerDrawdownOf(values []cdom.PortfolioValue) float64 {
	dd, _ := metrics.CalculateMaxDrawdown(values)
	return -dd
}

// formatDrawdownDate 把「最深回撤日」格式化成 API 的 YYYY-MM-DD。
//
// nil（或零值）表示**全期无回撤**（metrics.CalculateMaxDrawdown 的口径）⇒ 输出空串，
// 而不是 0001-01-01：后者会被读成「0001 年发生过回撤」，且与
// `zero_start_date` 的无效判定语义撞车。contracts v0.17.0（AD-8）之后
// `BacktestResult.MaxDrawdownDate` 本身就是 `*time.Time`，nil 即「无回撤」。
func formatDrawdownDate(d *time.Time) string {
	if d == nil || d.IsZero() {
		return ""
	}
	return d.Format("2006-01-02")
}

// buildBacktestResponse assembles the success BacktestResponse from the
// completed state and result.
func (e *Engine) buildBacktestResponse(backtestID string, req BacktestRequest, state *BacktestState, result *cdom.BacktestResult, initialCapital float64) *BacktestResponse {
	resp := &BacktestResponse{
		ID:              backtestID,
		Status:          StatusCompleted,
		Strategy:        req.Strategy,
		StrategyGitHash: lookupStrategyGitHash(req.Strategy),
		StartDate:       req.StartDate,
		EndDate:         req.EndDate,
		TotalReturn:     result.TotalReturn,
		AnnualReturn:    result.AnnualReturn,
		SharpeRatio:     result.SharpeRatio,
		SortinoRatio:    result.SortinoRatio,
		MaxDrawdown:     result.MaxDrawdown,
		MaxDrawdownDate: formatDrawdownDate(result.MaxDrawdownDate),
		WinRate:         result.WinRate,
		TotalTrades:     result.TotalTrades,
		WinTrades:       result.WinTrades,
		LoseTrades:      result.LoseTrades,
		AvgHoldingDays:  result.AvgHoldingDays,
		CalmarRatio:     result.CalmarRatio,
		StartedAt:       state.StartedAt.Format(time.RFC3339),
		CompletedAt:     state.GetCompletedAt().Format(time.RFC3339),
		// 边界防御拷贝：BacktestState/Result 是内部热数据结构，GetResult 只
		// 承诺只读；一旦进入响应对象（会被 JSON 编码、可能被调用方改写），
		// 必须切断与内部结果的切片共享。
		PortfolioValues: slices.Clone(result.PortfolioValues),
		Trades:          slices.Clone(result.Trades),
		StockPool:       req.StockPool,
		InitialCapital:  initialCapital,
		UniverseMaxSize: result.UniverseMaxSize,
		// QT-02：口径与偏差都取**实际跑的那次**（state.Params 由 newBacktestState
		// 写入、日循环入口校验过），不取 req.FillTiming 原值 —— 后者可能是空串
		// （没声明），把「没声明」写成「没口径」会和实际发生的收盘成交矛盾。
		FillTiming: state.Params.FillTiming,
		KnownBias:  FillTiming(state.Params.FillTiming).KnownBiases(),
	}

	// OBS-01：无效运行在响应里显式区别于「完成」—— Status=invalid 且带上
	// 原因 Code。调用方（报告层 / 自动化层 / API）据此走失败或无效路径，
	// 而不是把它当成一次成功观测。Error 保持只给真实错误（不装无效）。
	if len(result.InvalidReasons) > 0 {
		resp.Status = StatusInvalid
		resp.InvalidReasons = slices.Clone(result.InvalidReasons)
	}

	return resp
}

// ResponseFromState reconstructs the canonical BacktestResponse（ResultSpec）
// for a backtest whose state is still resident in the in-memory StateStore.
//
// K9 —— 为什么这是**唯一一处** state→response 透传点：
// GET /:id/report、lookupBacktestResponse（GET /:id/export/:format）与多策略
// 对比（reporting.NewCompareResolver）原先各自内联一份逐字段重建，且都把
// 闸门写成 `status == "completed"`、把 Status 硬编码成 "completed"。写路径
// （buildBacktestResponse）学会说 "invalid" 之后，读路径仍会把同一份结果说成
// completed（或把无效运行挡在门外、UI 读不到原因）。上提到 Engine 上是
// 因为 reporting 包 import 不了 cmd/analysis —— 收敛后状态与 InvalidReasons
// 的透传只有一处实现，读路径不可能再各自漂移。
//
// 返回 (resp, true) 表示内存里有可读结果（"completed" 或 "invalid"）；
// (zero, false) 表示内存里没有 / 状态不可读，调用方应退回 DB job 路径。
// "invalid" 必须放行 —— 否则「为什么无效」对 UI 不可见（与
// GetBacktestResult 的闸门是同一裁决）。
func (e *Engine) ResponseFromState(backtestID string) (BacktestResponse, bool) {
	status, err := e.GetBacktestStatus(backtestID)
	if err != nil || (status != StatusCompleted && status != StatusInvalid) {
		return BacktestResponse{}, false
	}
	result, err := e.GetBacktestResult(backtestID)
	if err != nil || result == nil {
		return BacktestResponse{}, false
	}
	params, _ := e.GetBacktestParams(backtestID)
	return BacktestResponse{
		ID:              backtestID,
		Status:          status,
		Strategy:        params.StrategyName,
		StartDate:       result.StartDate.Format("2006-01-02"),
		EndDate:         result.EndDate.Format("2006-01-02"),
		TotalReturn:     result.TotalReturn,
		AnnualReturn:    result.AnnualReturn,
		SharpeRatio:     result.SharpeRatio,
		SortinoRatio:    result.SortinoRatio,
		MaxDrawdown:     result.MaxDrawdown,
		MaxDrawdownDate: formatDrawdownDate(result.MaxDrawdownDate),
		WinRate:         result.WinRate,
		TotalTrades:     result.TotalTrades,
		WinTrades:       result.WinTrades,
		LoseTrades:      result.LoseTrades,
		AvgHoldingDays:  result.AvgHoldingDays,
		CalmarRatio:     result.CalmarRatio,
		StockPool:       params.StockPool,
		InitialCapital:  params.InitialCapital,
		// 边界防御拷贝：同 buildBacktestResponse —— response 一旦离开进程
		// 语义（JSON/导出/compare），就不能再与 state 内部结果共享切片。
		PortfolioValues: slices.Clone(result.PortfolioValues),
		Trades:          slices.Clone(result.Trades),
		InvalidReasons:  slices.Clone(result.InvalidReasons),
		UniverseMaxSize: result.UniverseMaxSize,
		// QT-02：与写路径同源（都读 params），读路径不许自己再推断一次口径。
		// 历史 run 的 params 没有这个键 ⇒ 空 ⇒ JSON 里不出现 fill_timing ⇒
		// 读方看到的是「未知」，而不是被补出来的 same_close。
		FillTiming: params.FillTiming,
		KnownBias:  FillTiming(params.FillTiming).KnownBiases(),
	}, true
}

// lookupStrategyGitHash returns the short git hash of the currently-loaded
// strategy plugin with the given name, or "" if the plugin loader is not
// initialized or the strategy is not loaded as a plugin.
//
// REV-16：曾提到的「由外部 strategy-service 提供策略」这条路径已随该服务删除
// 而消失（ADR-012 关闭）——现在策略只有「本地注册表 / 插件」两种来源。
//
// This supports the VISION.md requirement "Track which strategy version
// ran which backtest": the hash is stamped onto every BacktestResponse
// so that downstream tooling can correlate a backtest result with the
// exact source code that produced it.
func lookupStrategyGitHash(strategyName string) string {
	if strategy.GlobalPluginLoader == nil {
		return ""
	}
	info, err := strategy.GlobalPluginLoader.Get(strategyName)
	if err != nil || info == nil {
		return ""
	}
	return info.GitHash
}

// runBacktestInternal contains the core backtest loop.
//
// 返回值具名（res / runErr）：QT-14 的会话收尾挂在 defer 里，EndRun 失败
// 且本 run 尚无更早错误时接管 runErr —— finalize/Close 没做成的结果不可信，
// 不能当成功返回。
func (e *Engine) runBacktestInternal(ctx context.Context, state *BacktestState) (res *cdom.BacktestResult, runErr error) {
	params := state.Params

	// QT-02：成交口径是「这份结果能不能和别的比」的判据，引擎不猜。
	// params.FillTiming 正常由请求解析点写入（newBacktestState ← EffectiveFillTiming）。
	// 走到这里还是空值或野值，说明调用方绕过了那道解析（自己构造 params 的
	// 内部路径、或 QT-02 之前落盘的历史快照被续跑）—— 当场失败，不回落默认：
	// 悄悄按收盘成交一份「没声明口径」的回测，正是 §8.1 要把 ErrFillTimingMissing
	// 立成必填的原因。
	// QT-12：本 run 的可变状态（L1 缓存 / 因子 / 财报 / 上市日历 / 日内快照 /
	// 信号供给 / 准入档位）全在 runContext 里，Engine 上的同名字段只是装配期
	// 种子。run 期间没有任何一条路径写引擎级字段。
	rc := newRunContext(ctx, e, params)
	// 收尾一律挂上，不等准入分支：lease 为 nil（闸关闭 / 还没抢到）时
	// Release 是 no-op，而台账撤账（retireRun）必须无条件发生 ——
	// 把它写在 if 里面，等于「闸关着的时候 run 的缓存账永远留在看板上」。
	defer rc.close()

	// V-36：阈值熔断的观测生产者按 run 构造（状态机的日期必须严格递增）。
	// 已声明接线却构造失败 ⇒ run 失败：跑一份「看起来有熔断、实际不观测」的
	// 结果，比不跑更糟。
	if err := rc.attachBreaker(state.ID); err != nil {
		return nil, err
	}

	// QT-14：provider 会话的 Begin/End 在 RunUniverse 冻结之后（QT-26 的 WASM
	// provider 需要 Axis + RunUniverse 才能建立 symbol_idx）。收尾 defer 见下。

	if e.admission != nil {
		lease, err := e.admission.acquire(ctx)
		if err != nil {
			return nil, err
		}
		rc.lease = lease
		if err := rc.applyAdmission(params.StockPool); err != nil {
			return nil, err
		}
	}

	fillTiming, err := ResolveFillTiming(params.FillTiming)
	if err != nil {
		return nil, apperrors.Wrap(err, apperrors.ErrCodeInvalidInput,
			"fill_timing is required before the run can execute (known: next_open | same_close)", "RunBacktest")
	}

	logger := e.logger.With().
		Str("backtest_id", state.ID).
		Str("strategy", params.StrategyName).
		Str("fill_timing", fillTiming.String()).
		Time("start_date", params.StartDate).
		Time("end_date", params.EndDate).
		Logger()

	logger.Info().Msg("Starting backtest")

	// V3 M4 T4：模型路径在 run 起点定论（可用 → 跑模型；不可用 → 回确定性基线并留痕；
	// 拒绝 → 本次 run 失败，不产出结果）。未接线时本调用是 no-op。
	if err := rc.decideModelAtRunStart(ctx, state.ID, params); err != nil {
		return nil, err
	}

	warmCtx, warmCancel := context.WithTimeout(ctx, 2*time.Minute)
	if err := rc.warmCache(warmCtx, params.StockPool); err != nil {
		warmCancel()
		logger.Warn().Err(err).Msg("Cache warm-up failed — continuing without pre-cached data")
	} else {
		warmCancel()
		logger.Info().Msg("Cache warm-up completed")
	}

	// P2-12：只有声明了要财报的策略（或必需因子用到财报字段）才会真的去查。
	// 必须早于因子派生：value(1/pe) 与 quality(roe) 靠这份数据现场求值。
	if err := rc.warmFundamentalsIfNeeded(ctx, params.StrategyName, params.StockPool, params.EndDate); err != nil {
		logger.Warn().Err(err).Msg("Fundamentals warm-up failed — 用了 pe/pb/roe 的表达式会明确失败（不会静默当 0）")
	}

	// CORE-STRATEGY-SCREEN-LOCAL-VALUE：只有声明 ValuationAware 的策略才会
	// 预热 market.daily_basic 逐日估值。窗口 [start, end] + start 前一条；
	// 回测期间只读快照，按回放日做 PIT 截取。
	if err := rc.warmValuationsIfNeeded(ctx, params.StrategyName, params.StockPool, params.StartDate, params.EndDate); err != nil {
		logger.Warn().Err(err).Msg("DailyBasic valuation warm-up failed — 价值筛选会明确报数据缺口（不会静默空选）")
	}

	// D6：只有声明了要日内特征的策略才会真的去预热（同财报范式）。
	// 快照在启动前一次取完全区间；回测期间策略只读快照 —— 运行时
	// 查询 provider 是红线（蓝图 §4.3）。
	if err := rc.warmIntradayIfNeeded(ctx, params.StrategyName, params.StockPool, params.StartDate, params.EndDate); err != nil {
		logger.Warn().Err(err).Msg("Intraday snapshot warm-up failed — 日内特征策略会明确失败（不会静默当 0）")
	}

	// QT-12 ⑤：预热收尾时报一次缓存账（backtest_cache_bytes{kind}）。
	rc.publishCacheMetrics()

	// REV-18：qfq 复权基准快照 —— 起跑时读回本区间已冻结的基准（没有则本次
	// 首建并落库）。必须**先于**任何取数发生，否则第一次取数就会以「当前刻度」
	// 自建基准，重跑无从对齐。defer flush 把本次新采集的基准落库（首写者胜），
	// 失败路径也照常冻结：基准是数据的客观属性，与这次策略跑得如何无关。
	adj, err := e.newAdjustmentRunForRun(ctx, rc, params)
	if err != nil {
		return nil, apperrors.Wrap(err, apperrors.ErrCodeInternal, "failed to load adjustment anchors", "RunBacktest")
	}
	defer adj.flush(ctx, logger)

	// P2-4：上市日历由装配层注入种子（SetListingWindows）。SVC-CORE-DATA-RETIRE
	// （2026-11-08）后 core 不再从 stocks 表回读——拿不到种子就放弃按日在市
	// 过滤，并由偏差维如实记上。

	tradingDays, err := e.getTradingDays(ctx, params.StartDate, params.EndDate)
	if err != nil {
		return nil, apperrors.Wrap(err, apperrors.ErrCodeInternal, "failed to get trading days", "RunBacktest")
	}

	if len(tradingDays) == 0 {
		return nil, apperrors.New(apperrors.ErrCodeDataQuality, "no trading days found in range").WithOperation("RunBacktest")
	}

	// 区间首尾覆盖校验：`GetTradingDays` 只返回「窗口内**存在**的交易日」，
	// 无法自证日历覆盖到请求边界。日历只同步到 2024-01-31 而请求到 2024-03-29
	// 时，引擎会拿 22 天跑完、却把 end_date 报成 03-29 —— 权益曲线与 end_date
	// 不一致且无任何提示。这里在日循环之前把它变成显式的 DATA_QUALITY 拒绝，
	// 而不是静默改口径（(a) 裁决：end_date 必须与权益曲线一致）。
	if err := e.verifyCalendarCoverage(ctx, params.StartDate, params.EndDate, tradingDays); err != nil {
		var appErr *apperrors.AppError
		if !errors.As(err, &appErr) {
			return nil, apperrors.Wrap(err, apperrors.ErrCodeInternal,
				"failed to verify trading calendar coverage", "RunBacktest")
		}
		return nil, err
	}

	logger.Info().Int("trading_days", len(tradingDays)).Msg("Retrieved trading days")

	// V-35.P3：换手记账的成交侧接线。日历 = 本 run 的交易日集合（数据面给出，
	// 不新造）；账户 = `backtest:<runID>`（研究成交不写实盘账户）。未接线 ⇒ nil，
	// 行为与接线前逐字节一致。
	if err := rc.attachTurnover(ctx, state, tradingDays); err != nil {
		return nil, err
	}

	// QT-23：RunUniverse 必须在任何 hash 与任何信号之前定死（§2.6）。
	// 票池按「期初持仓 ∪ StockPool ∪ IndexCode 区间成分并集」一次算完，
	// 排序 + 去重后写进 runContext；日循环只读它做索引来源。
	runUniverse := e.resolveRunUniverse(ctx, params, tradingDays, logger)
	rc.setRunUniverse(runUniverse)
	logger.Info().
		Int("run_universe", len(runUniverse)).
		Msg("RunUniverse frozen — symbol indexing is stable for the whole run (QT-23)")

	// ADR-037 D2：按需求值 —— 必需因子在 run 级缓存里仍缺时，用本 run 的
	// 行情 + 财报现场算横截面 z-score，物化到 run 私有缓存（不写库）。
	// 放在 RunUniverse 冻结之后：截面就是本 run 的票池超集，日期轴与日循环
	// 读到的 tradingDays 逐字一致。
	if derived, derr := rc.deriveMissingFactors(ctx, params.StrategyName, runUniverse, tradingDays); derr != nil {
		logger.Warn().Err(derr).Msg("On-demand factor derivation failed — coverage gate will fail closed if factors are still missing")
	} else if derived > 0 {
		logger.Info().Int("factors", derived).
			Msg("On-demand factor derivation completed (ADR-037 D2, run-scoped memory only)")
	}

	// 因子覆盖度闸（2026-11-11，2026-11-12 改口径）：只读 run 级物化结果。
	// 必须放在按需求值之后、任何结果行之前 —— 放前面会把「能算出来」当成
	// 「没有因子」；放过去则得到一份看起来像「策略不赚钱」的零成交回测。
	if err := rc.ensureRequiredFactors(params.StrategyName); err != nil {
		return nil, err
	}

	// QT-25：symbol scope 的分片调度需要整段行情（按标的跑完再换下一批）。
	// 预热 RunUniverse（此前只预热了 StockPool；指数成分可能更多）。预热失败
	// 不在这里吞掉——BeginRun 会按缺失标的 fail-closed，错误点更近。
	if fp, ok := rc.provider.(strategy.FullMarketDataProvider); ok && fp.NeedsFullMarketData() {
		if err := rc.warmCache(ctx, runUniverse); err != nil {
			logger.Warn().Err(err).Int("run_universe", len(runUniverse)).
				Msg("symbol-scope warm-up failed — BeginRun will fail closed on missing OHLCV")
		}
	}

	// QT-14/QT-26：provider 会话随 run 创建与销毁 —— 此刻 Axis 与 RunUniverse
	// 都已就位（WASM 的 symbol_idx/T 需要它们），且仍在任何取信号之前。
	// 顺序 run 也走 Begin/End，不做「复用会话」优化（A1 规则 5）。
	endSession, err := rc.beginProviderSession(ctx, state, tradingDays)
	if err != nil {
		return nil, err
	}
	defer func() {
		if serr := endSession(); serr != nil && runErr == nil {
			runErr = apperrors.Wrap(serr, apperrors.ErrCodeInternal,
				"provider EndRun failed — 会话收尾（finalize/Close）没做成，本 run 的结果不可信（QT-14 fail-closed）", "runBacktestInternal")
		}
	}()

	// QT-63（③-②）：日历与复权锚点都就位后、日循环之前，一次性算出生效输入的
	// 身份并落库。留痕的是**输入**，所以失败/无效 run 同样落（status 的权威
	// 是编排的 run.backtest_jobs 与结果面 run.backtest_results，provenance
	// 表不存状态）。没有 sink 时是 no-op。
	if err := e.recordRunProvenance(ctx, state, tradingDays, runUniverse, adj, rc, logger); err != nil {
		return nil, apperrors.Wrap(err, apperrors.ErrCodeInternal,
			"failed to record run provenance", "RunBacktest")
	}

	ca := e.loadCorporateActions(ctx, params.StartDate, params.EndDate, logger)
	prevCloseCache := make(map[string]float64)
	var pricesCache map[string]float64

	// OBS-01：记录整轮回测里「票池规模」的最大值（逐日）。它不参与任何
	// 交易逻辑，只是把「票池是不是一直为空」如实带出日循环 —— 引擎不新增
	// 跨服务的解析逻辑，空票池的裁定交给 contracts.CheckValidity。
	maxUniverseSize := 0

	// QT-10 ③-④：被跳过的数据缺口天数（跳天次数 > 0 ⇒ 终态 invalid +
	// invalid_reasons 里的 data_gap_skipped）。终止类失败另走 runFailDiag。
	dataGapDays := 0
	runFailDiag := &runFailures{}

	// K17：exec-algo 派发器（本 run 私有——Engine 实例可被多个回测并发
	// 共享，父单运行态绝不能跨 run 串。零算法单时它是空转的，默认路径
	// 数值零变化）。见 pkg/backtest/exec_algo.go。
	algoDispatch := execalgo.NewDispatcher()
	// K17-R1：挂载失败运行诊断（本 run 私有，与派发器同生命周期）。
	execAlgoDiag := newExecAlgoRunDiag()
	fillDiag := newFillRunDiag() // REV-09：停牌跳过 / 流动性截断的 run 级计数

	// QT-02 · next_open：T 日收盘决策的信号在 T+1 开盘成交，所以「待成交」
	// 要跨一天活着。same_close 分支不读它（下面的 else 就是既有调用）。
	var pendingSignals []domain.Signal

	// CORE-V2-P2A-A：run 级 regime 观测（每 run 一份，不写引擎级字段）。
	// 日循环里本来每天都算 regime 却只用于当日下单，收尾后没人看得到结论；
	// 这里把它留成可汇总的序列，供收尾报告回答「这段时间市场是什么状态」。
	regimeObservations := make([]btstate.RegimeObservation, 0, len(tradingDays))

	for i, date := range tradingDays {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		if i%20 == 0 {
			logger.Debug().
				Int("day", i).
				Int("total", len(tradingDays)).
				Str("date", date.Format("2006-01-02")).
				Msg("Processing day")
		}

		// V-35.P5（E-V35-3）：冷静期的逻辑时钟 = 交易日。每个交易日开头推进
		// 一格，与实盘侧调用方在同一位置调用 AdvanceCooldown 的口径一致
		// （两侧都按「交易日开头」对齐，到期边界才对得上）。
		rc.advanceCooldown()

		// V-35.P3：换手日账按交易日开（权益 = 上一交易日收盘权益，首日 =
		// initial_capital）。必须在当日任何成交之前 —— 未开账时 RecordFill 会
		// 拒绝，而「拒绝」不该变成静默的少记。
		if err := rc.openTurnoverDay(ctx, state, date, logger); err != nil {
			return nil, err
		}

		// P2-4：池子按当天在市名单过滤，外加「还持仓的」（含已退市待平仓）。
		// QT-23：过滤的输入是 **RunUniverse**，输出保持其顺序 ⇒ 当日名单
		// 永远是 RunUniverse 的子序列，停牌/调出不会让别人的序号前移。
		held := heldSymbols(state.Tracker)
		universe := rc.eligibleUniverse(rc.stableUniverse(params.StockPool), date, held)

		// OBS-01：票池规模统计 —— 见 maxUniverseSize 声明处。
		if n := len(universe); n > maxUniverseSize {
			maxUniverseSize = n
		}

		marketDataCache, pricesCache, stockCache, updatedPrevClose, suspended := e.fetchMarketDataForDay(
			ctx, rc, universe, params, date, prevCloseCache, fillDiag, adj, logger,
		)
		prevCloseCache = updatedPrevClose

		// AUD-22: hand the day's stock metadata to the tracker so it can
		// apply the risk-warning (ST-family) daily buy cap.
		//
		// Refreshed every day, not set once at construction: a stock can be
		// placed under or released from a risk warning at any time, so a
		// one-shot table would apply today's ST list to a 2015 backtest.
		//
		// This is the ONLY population point for that table. If it is ever
		// removed, Tracker.enforceRiskWarningDailyBuy degrades to a no-op
		// that only logs a warning — see its doc comment, and
		// TestEngine_DayLoopPopulatesTrackerStockNames (riskwarning_wiring_test.go),
		// the structural guard that goes red when this Tracker.SetStockNames
		// call disappears. (That guard parses the AST on purpose: a text
		// grep for "SetStockNames" would also match this sentence and the
		// one above it, so a text-based "exactly one" assertion would fail
		// even in the correct state.)
		state.Tracker.SetStockNames(stockNamesFor(stockCache))

		// 摘牌之后还留在账上的持仓，趁这天处理掉。退市当天的价格通常还在
		// （退市整理期），取不到就退回最后一次已知价 —— 与回测末尾的强平
		// 同一套兜底逻辑，但发生在真正摘牌的时候而不是最后一天。
		//
		// K18：摘牌强平是「引擎外改仓」——对每个真被平掉的 symbol 取消其
		// 活跃 exec-algo 父单（剩余未报送子单丢弃），否则后续天的子单会把
		// 已平的仓位买回。
		for _, sym := range rc.forceCloseDelisted(state, pricesCache, date, logger) {
			cancelExecAlgoParentsForSymbol(algoDispatch, sym, cancelReasonDelisted, logger)
		}

		// P1-12：把「回测的今天」交给 tracker，必须在生成信号之前。
		// 策略据此判断今天是不是调仓日 —— 没有它，策略只能退回墙钟，
		// weekly / monthly 的成交就取决于你周几跑（详见 TASKS.md P1-12）。
		state.Tracker.SetAsOf(date)

		assessment, assessErr := e.assessRegime(ctx, marketDataCache)
		regimeFallback := false
		var regime *cdom.MarketRegime
		var processEstimate btstate.MeanReversionObservation
		if assessErr != nil {
			logger.Warn().Err(assessErr).Msg("Failed to detect market regime, using default")
			regimeFallback = true
			regime = &cdom.MarketRegime{
				Trend:      "sideways",
				Volatility: "medium",
				// AD-9：Sentiment 三态。检测失败当天**没有算过**情绪分 ⇒ nil
				//（未计算），不能写 0 —— 0 的确切含义是「中性」，会把「没算」
				// 伪装成一个结论。
				Sentiment: nil,
				Timestamp: date,
			}
			// 整天检测失败时**没有产生估计**：不记一条空的 unavailable（那会把
			// 「检测挂了」和「估计不可用」混成同一件事，还会让估计面重复记账）。
			// 这条缺口由 `Fallback` 记录；估计面的 unavailable 只表示
			// 「regime 判定成功、但 OU 没估出来」（V-06.P5）。
		} else {
			regime = assessment.Regime
			processEstimate = btstate.MeanReversionObservation{
				Status:           assessment.MeanReversion.Status,
				Reasons:          assessment.MeanReversion.Reasons,
				Window:           assessment.MeanReversion.Window,
				Dt:               risk.RegimeProcessDt,
				SymbolsEvaluated: assessment.MeanReversion.SymbolsEvaluated,
				SymbolsUsable:    assessment.MeanReversion.SymbolsUsable,
				MeanReversion:    assessment.MeanReversion.MeanReversion,
				HalfLifeDays:     assessment.MeanReversion.HalfLifeDays,
				Filtered:         assessment.MeanReversion.Filtered,
			}
		}
		// CORE-V2-P2A-A：把当日观测连同「是否回落默认值」一起留下 ——
		// 只留 Trend/Volatility 的话，「一整年 sideways」分不清是市场如此
		// 还是检测一直失败。
		regimeObservations = append(regimeObservations, btstate.RegimeObservation{
			Date:          date,
			Trend:         regime.Trend,
			Volatility:    regime.Volatility,
			Sentiment:     regime.Sentiment,
			Fallback:      regimeFallback,
			MeanReversion: processEstimate,
		})

		// QT-23：当日可交易名单 = 在市名单 − 停牌。它只用于「今天能做什么」，
		// 不用于索引；索引来源始终是 RunUniverse（上面的稀疏减法不会重排）。
		tradable := tradableUniverse(universe, suspended)

		signals, err := e.getSignals(ctx, rc, params.StrategyName, tradable, marketDataCache, date, state.Tracker)
		if err != nil {
			// QT-10 ③-③：错误必须被分类消费，**禁止只 log**。
			//   - ErrDataGap：唯一的可跳天类 —— 跳过当天、留 invalid_reasons
			//     （data_gap_skipped），run 继续跑完、终态 invalid；
			//   - ErrStrategyFault / ErrContractBreach（含无法归类的兜底）：
			//     立刻终止 run（status=failed），并把日期/类/原因点名进
			//     Failures 诊断与返回的 error。
			if errors.Is(err, contracts.ErrDataGap) {
				dataGapDays++
				execAlgoDiag.recordSignalFailure(date, err)
				logger.Warn().
					Time("date", date).
					Err(err).
					Msg("Data gap — skipping day and recording data_gap_skipped (QT-10)")
			} else {
				class := classifyFatal(err)
				rec := runFailDiag.record(date, class, err)
				logger.Error().
					Time("date", date).
					Str("failure_class", string(class)).
					Str("failures", runFailDiag.logLine()).
					Err(err).
					Msg("Strategy execution failure — terminating run (status=failed, QT-10)")
				return nil, terminateError(rec, err)
			}
		}

		// QT-21：应用信号前先做顺序规范化 + 重复合并（唯一入口）。
		// 放在观察钩子之前：K5 对账看到的就是规范化后的序列，paper 侧
		// 不必再复制一份排序/合并规则；next_open 的待成交队列同样只存
		// 规范化结果。
		signals = normalizeSignalSequence(signals, fillDiag)

		// K5 切片 2：信号对账观察钩子（撮合前，信号尚未受风控/持仓抵扣
		// 影响，与 paper 侧 PaperSession.SignalCollector 同构）。
		if e.signalObserver != nil {
			e.signalObserver(date, signals)
		}

		// QT-02 · 两条口径在同一个调用点上分叉，其余环节共用：
		//   - same_close（既有行为）：今天的信号 + 今天的收盘可成交价 + 只认今天
		//     决策的信号 —— 与改动前逐字节相同；
		//   - next_open（§8.1 终态）：**昨天收盘**决策的信号今天按开盘价成交，
		//     新鲜度门随之挪到上一个回放日（fillPlan.minSignalDate），今天的
		//     信号进待成交队列等明天。
		// 估值与仓位仍读 pricesCache（当日收盘可成交价）—— 本单只改「哪一天、
		// 什么价成交」。涨跌停/停牌拦截读的是成交那一天的 bar（下面的
		// marketDataCache 就是今天），所以 REV-09 那套判定作用在实际成交日。
		plan := sameClosePlan(pricesCache, date)
		fillSignals := signals
		if fillTiming == FillTimingNextOpen {
			earliestDecision := date
			if i > 0 {
				earliestDecision = tradingDays[i-1]
			}
			fillSignals = pendingSignals
			plan = fillPlan{
				prices:        openPricesForSignals(fillSignals, marketDataCache, fillDiag),
				minSignalDate: earliestDecision,
			}
			pendingSignals = signals
		}
		e.processSignalsAndExecuteTrades(ctx, rc, state, fillSignals, marketDataCache, pricesCache, plan, regime, date, algoDispatch, execAlgoDiag, suspended, fillDiag, logger)

		// K17：exec-algo 到点子单送撮合（在信号处理之后：新挂父单的首片
		// SubmitAt = 信号当日，当日到点即发）。无活跃父单时零开销返回。
		e.processExecAlgoChildren(ctx, state, algoDispatch, marketDataCache, date, logger)

		// K18：止损/止盈走 processStopLosses 的成交分支内联取消（见该函数）；
		// 拆股改仓在这里按其返回的受影响 symbol 取消活跃父单。
		// V-35.P5 / I-V35.P1（E-V35-3）：止损成交 ⇒ 喂判据（越线才冷却）。
		// 触发点放在日循环而不是 processStopLosses 内部：那里只负责平仓，冷却属于
		// 「这一次 run 的择时约束」，由 run 级状态机 + 判据接线承担（rc.cooldownCtl）。
		// 权益取当日 mark-to-market 总价值（与 RecordDailyValue 同一口径）。
		equity := state.Tracker.GetTotalValue(pricesCache)
		for _, fill := range e.processStopLosses(ctx, state, algoDispatch, pricesCache, marketDataCache, suspended, regime, date, logger) {
			rc.triggerCooldown(ctx, fill.Symbol, date, fill.RealizedPnL, equity, logger)
		}

		// V-35.P3：当日成交（信号开平仓 / exec-algo 子单 / 止损 / 摘牌强平）都
		// 已落账并记账完毕。任何一笔记账失败 ⇒ 本 run 的 Used 少记，结果不可信
		// —— 当场失败，不带着假账继续跑。
		if err := rc.turnoverFailure(); err != nil {
			return nil, err
		}

		for _, sym := range e.processCorporateActions(state, ca, date, logger) {
			cancelExecAlgoParentsForSymbol(algoDispatch, sym, cancelReasonSplit, logger)
		}

		state.Tracker.RecordDailyValue(date, pricesCache)

		// V-36：阈值熔断的权益观测生产者 —— 每交易日一次（权益取上面刚记录的
		// 那条曲线点；回撤走 metrics.CalculateMaxDrawdown 唯一口径，日亏按相邻
		// 两日权益差）。触发会同步落库；落库失败 = run 失败，不许吞。
		if err := rc.observeBreaker(ctx, state, date, logger); err != nil {
			return nil, err
		}

		state.Tracker.AdvanceDay(date)

		for _, symbol := range universe {
			if ohlcvData, ok := marketDataCache[symbol]; ok && len(ohlcvData) > 0 {
				todayBar := ohlcvData[len(ohlcvData)-1]
				if todayBar.LimitUp {
					prevCloseCache[symbol] = todayBar.Close
				} else if todayBar.Close > 0 {
					prevCloseCache[symbol] = todayBar.Close
				}
			}
		}
	}

	lastTradingDay := tradingDays[len(tradingDays)-1]

	// QT-02 · next_open 的收尾账：区间最后一天收盘决策的信号，**没有明天**
	// 可以按开盘成交了。这里是如实计数，不是把它们折到最后一天的收盘价上
	// ——那会让一份 next_open 的结果里混进一笔 same_close 的成交。
	if fillTiming == FillTimingNextOpen {
		fillDiag.recordPendingAtRunEnd(pendingSignals)
	}

	// K17：会话结束裁决 —— 撤销未报完父单的剩余子单（显式裁决与理由见
	// pkg/backtest/exec_algo.go 的 finalizeExecAlgo）。必须在日循环之后、
	// forceCloseAllPositions 之前：撤销只是记账告警，不产生新成交。
	finalizeExecAlgo(algoDispatch, logger)

	// QT-78：强平会把 Tracker 清空，而分析产物（Brinson / 因子归因）要的是
	// 「最后一个交易日收盘时仍持有的仓位」。在强平**之前**留一份快照——
	// 快照里的 MarketValue 已由最后一天的 RecordDailyValue 按收盘价盯市，
	// 正是权重口径要用的数。
	e.snapshotTerminalPositions(state)

	e.forceCloseAllPositions(state, pricesCache, lastTradingDay, logger)

	// V-35.P3：尾部强平同样产生真实成交（它们也进 trades / 指标），记账失败
	// 必须让 run 失败，不许等到报告里才发现 Used 少了最后一笔。
	if err := rc.turnoverFailure(); err != nil {
		return nil, err
	}

	// REV-22-(2)：日循环本身包含最后一天（已在循环内 RecordDailyValue 过），
	// 强平又会改变组合价值——重记前必须先丢掉同日期的旧条目，否则权益曲线
	// 末日出现两个观测，Sharpe / 波动率被多计一个点，前端出现重复点。
	state.Tracker.DropLastRecordedOn(lastTradingDay)
	state.Tracker.RecordDailyValue(lastTradingDay, pricesCache)

	portfolioValues := state.Tracker.GetPortfolioValues()
	trades := state.Tracker.GetTrades()

	result := metrics.GenerateBacktestResult(
		portfolioValues,
		trades,
		params.RiskFreeRate,
		params.StartDate,
		params.EndDate,
		params.InitialCapital,
	)

	// OBS-01：把票池统计挂到结果上（供验证器 / 报告层读取），并跑一次
	// 「有效运行」裁定。裁定只挂在结果上，**不改变正常路径** —— 有效的
	// 回测依旧 Status=completed、nil error；无效的也只是多一组 Code。
	// 指针：nil = 未评估。引擎一定填值（哪怕是 0 = 明确为空），
	// 所以这里取地址即可 —— 见 domain.BacktestResult.UniverseMaxSize 注记。
	result.UniverseMaxSize = &maxUniverseSize
	result.InvalidReasons = InvalidReasonCodes(CheckValidity(&result))

	// K17-R1：exec-algo 挂载失败 —— 信号被拒不是「忽略」。四类失败已在
	// 日循环里分类计数，这里把计数汇总进日志、并把两条稳定 Code 挂进
	// **既有** invalid_reasons 通道（不新增 ResultSpec 字段），run 状态
	// 随之为 invalid。两条 Code 见 contracts/validity.go。
	result.InvalidReasons = append(result.InvalidReasons, execAlgoDiag.invalidReasonCodes()...)
	// QT-10 ③-④：有交易日因 ErrDataGap 被跳过 ⇒ 挂稳定 Code
	// data_gap_skipped（与上面两条同一通道，不是第四种状态）。run 跑完了，
	// 但「被跳过过交易日的运行不是一次干净的观测」⇒ 终态 invalid。
	if dataGapDays > 0 {
		result.InvalidReasons = append(result.InvalidReasons, contracts.CodeDataGapSkipped)
	}
	execAlgoDiag.logSummary(logger)
	fillDiag.logSummary(logger) // REV-09：停牌/截断计数（正常行为，不进 invalid_reasons）

	if len(result.InvalidReasons) > 0 {
		// 无效运行：不再无条件报「Backtest completed」。原因如实带出，
		// 让日志读者一眼看出「这次不算成功，不算观测」。
		logger.Warn().
			Float64("total_return", result.TotalReturn).
			Float64("sharpe_ratio", result.SharpeRatio).
			Float64("max_drawdown", result.MaxDrawdown).
			Int("total_trades", result.TotalTrades).
			Int("universe_max_size", maxUniverseSize).
			Strs("invalid_reasons", result.InvalidReasons).
			Msg("Backtest produced an invalid run — result marked Status=invalid")
	} else {
		logger.Info().
			Float64("total_return", result.TotalReturn).
			Float64("sharpe_ratio", result.SharpeRatio).
			Float64("max_drawdown", result.MaxDrawdown).
			Int("total_trades", result.TotalTrades).
			Msg("Backtest completed")
	}

	// CORE-V2-P2A-A：run 收尾的监控汇总。挂在 state 上（此时尚未冻结，
	// 随后由 RunBacktest 统一 Freeze），并打一条结构化日志 —— 失败也照挂，
	// 状态是 monitor_unavailable；不阻断 run，也不静默。
	monitorReport := buildRunMonitorReport(state.ID, regimeObservations, portfolioValues, e.monitorDriftDetector(), time.Now())
	// 仓位裁剪记账在这一行并入监控面：趋势乘数被单票上限截断不许静默消失
	// （裁决 CORE-RISK-TREND-MULTIPLIER-CAP-ORDER）。放在 build 之后赋值
	// 而不是当参数传：buildRunMonitorReport 只回答「观测算出了什么」，
	// 记账是本 run 自己的累计量。
	monitorReport.Sizing = rc.sizing
	state.SetMonitorReport(monitorReport)
	logger.Info().
		Str("monitor_status", monitorReport.Status).
		Int("monitor_regime_days", monitorReport.Regime.Observations).
		Int("monitor_regime_fallbacks", monitorReport.Regime.Fallbacks).
		Str("monitor_dominant_regime", monitorReport.Regime.DominantTrend+"/"+monitorReport.Regime.DominantVolatility).
		Bool("monitor_drift_available", monitorReport.Drift.Available).
		Bool("monitor_drift_detected", monitorReport.Drift.Detected).
		Float64("monitor_rolling_sharpe", monitorReport.Performance.RollingSharpe).
		Float64("monitor_max_drawdown", monitorReport.Performance.MaxDrawdown).
		Int("monitor_sizing_orders", monitorReport.Sizing.Orders).
		Int("monitor_sizing_cap_binding", monitorReport.Sizing.CapBinding).
		Int("monitor_sizing_bear_reduced", monitorReport.Sizing.BearReduced).
		Strs("monitor_unavailable", monitorReport.Unavailable).
		Msg("run monitor summary")

	return &result, nil
}

// checkCalendarExists verifies the trading calendar has entries for the given range.
func (e *Engine) checkCalendarExists(ctx context.Context, start, end time.Time) (bool, error) {
	// SVC-CORE-DATA-RETIRE（2026-11-08）：不再回退到 store 直查 trading_calendar
	// （该表已随数据面退役）。交易日历一律经 Provider（HTTP 数据服务面）。
	ok, err := e.effectiveProvider().CheckCalendarExists(ctx, start, end)
	if err != nil {
		e.logger.Warn().Err(err).Msg("Provider calendar check failed")
		return false, nil
	}
	return ok, nil
}

// calendarCoverageProbeDays 是判定「交易日历是否覆盖请求边界」的前后探测窗口。
//
// `GetTradingDays` 只返回窗口内**存在**的交易日，无法直接回答「日历覆盖到哪
// 一天」。若日历只同步到 2024-01-31、请求到 2024-03-29，返回的轴只有 22 天，
// 引擎会把 end_date 报成 03-29，与权益曲线不一致 —— 这正是本条要挡住的静默
// 截断。A 股最长连续休市约 9 天，任何 30 个自然日窗口内必至少有一个交易日，
// 因此用「[end, end+30] 为空」判定尾部未覆盖、「[start-30, start] 为空」判定
// 头部未覆盖。用窗口而非固定天数差，是为了不对节假日前后的合法请求误报。
const calendarCoverageProbeDays = 30

// verifyCalendarCoverage 确认交易日历的覆盖范围包含请求的 start / end 边界。
//
// axis 是 [start, end] 内已取到的交易日轴；空轴由调用方按「日历未同步」处理，
// 这里只处理「轴非空但边界没盖住」的情形。头部 / 尾部各自向要求的方向探测
// 一个 calendarCoverageProbeDays 窗口：探测为空即说明日历覆盖不到该边界，
// 返回 DATA_QUALITY（HTTP 409），错误里点名缺失的那一段。
func (e *Engine) verifyCalendarCoverage(ctx context.Context, start, end time.Time, axis []time.Time) error {
	if len(axis) == 0 {
		return nil
	}
	p := e.effectiveProvider()
	if p == nil {
		return nil
	}

	headFrom := start.AddDate(0, 0, -calendarCoverageProbeDays)
	headProbe, err := p.GetTradingDays(ctx, headFrom, start)
	if err != nil {
		return err
	}
	if len(headProbe) == 0 {
		return errBacktestRangeUncovered(true, start, axis[0])
	}

	tailTo := end.AddDate(0, 0, calendarCoverageProbeDays)
	tailProbe, err := p.GetTradingDays(ctx, end, tailTo)
	if err != nil {
		return err
	}
	if len(tailProbe) == 0 {
		return errBacktestRangeUncovered(false, end, axis[len(axis)-1])
	}
	return nil
}

// errBacktestRangeUncovered 是「交易日历覆盖不到请求边界」的唯一构造点。
//
// 与 errTradingCalendarNotSynced 同为 DATA_QUALITY（缺的是数据不是请求），
// HTTP 409。收敛成函数是为了让分类与「点名缺失段」的文案能被单测钉住。
func errBacktestRangeUncovered(head bool, boundary, actual time.Time) error {
	side := "end_date"
	missingFrom, missingTo := actual.AddDate(0, 0, 1), boundary
	actualDesc := "last"
	if head {
		side = "start_date"
		missingFrom, missingTo = boundary, actual.AddDate(0, 0, -1)
		actualDesc = "first"
	}
	return apperrors.New(apperrors.ErrCodeDataQuality, fmt.Sprintf(
		"trading calendar does not cover %s %s: the %s covered trading day in the requested window is %s, "+
			"so the range %s..%s has no calendar. Refusing to run — end_date and the equity curve must agree "+
			"(re-run POST /api/sync/jobs with job_type=trading_calendar to cover the full range).",
		side, boundary.Format("2006-01-02"), actualDesc, actual.Format("2006-01-02"),
		missingFrom.Format("2006-01-02"), missingTo.Format("2006-01-02"))).
		WithOperation("RunBacktest")
}

// SetFundamentals 让调用方直接注入财报数据，跳过预热（P2-12）。
//
// 给测试和「没有 Postgres 也想跑估值策略」的场景留的门：数据从哪来由调用
// 方负责，格式要求见 strategy.FundamentalSeries（Date 必须是可用日）。
func (e *Engine) SetFundamentals(records map[string]strategy.FundamentalSeries) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.fundamentals = records
}

// SetDailyBasicValuations 让调用方直接注入逐日估值快照，跳过预热。
//
// 给测试与「没有 Postgres 也想跑价值策略」的场景留的门。格式要求：
// symbol → 按 trade_date 升序的 domain.DailyBasicValuation（PIT 截取由
// 引擎按回放日做；金额单位必须是元，存储层负责万元换算）。
func (e *Engine) SetDailyBasicValuations(snapshot map[string][]domain.DailyBasicValuation) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dailyBasic = snapshot
}

// SetListingWindows 让调用方直接注入上市日历（P2-4），跳过预热。
//
// 给测试和「stocks 表在别处」的场景留的门。传 nil = 没有这份数据，
// 引擎会放弃过滤并如实上报（见 listing 字段注释）。
func (e *Engine) SetListingWindows(windows map[string]ListingWindow) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.listing = windows
}

// ListingWindows 返回当前使用的上市日历（并发安全）。
//
// 返回深拷贝：map 与 Delist 指针都是新的，调用方可以自由修改；
// 引擎内部种子变量不受影响。
func (e *Engine) ListingWindows() map[string]ListingWindow {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.listing) == 0 {
		return nil
	}
	out := make(map[string]ListingWindow, len(e.listing))
	for symbol, w := range e.listing {
		if w.Delist != nil {
			delist := *w.Delist
			w.Delist = &delist
		}
		out[symbol] = w
	}
	return out
}

// heldSymbols 取出当前还持仓的股票。
//
// universe 过滤要用到它：已退市但还持仓的票不能从池子里消失，否则永远
// 平不掉仓。只统计数量非零的 —— 数量为 0 的残留条目不该撑开 universe。
func heldSymbols(tracker *Tracker) map[string]bool {
	out := make(map[string]bool)
	for symbol, pos := range tracker.GetAllPositions() {
		if abs(pos.Quantity) > 1e-8 {
			out[symbol] = true
		}
	}
	return out
}

// getTradingDays retrieves trading days from data service.
func (e *Engine) getTradingDays(ctx context.Context, start, end time.Time) ([]time.Time, error) {
	days, err := e.effectiveProvider().GetTradingDays(ctx, start, end)
	if err != nil {
		return nil, err
	}

	sort.Slice(days, func(i, j int) bool {
		return days[i].Before(days[j])
	})

	return days, nil
}

// dateRangeBounds was promoted to DateRangeBounds (exported) in
// pkg/backtest/cache.go (P1-16 ADR-020). The unexported alias below is
// kept for any in-package callers that still reference the old name.
func dateRangeBounds(bars []domain.OHLCV, start, end time.Time) (int, int) {
	return cache.DateRangeBounds(bars, start, end)
}

// detectRegime detects market regime in-process. Requires a RiskManager
// (injected by both production entrypoints); the remote HTTP fallback was
// removed in CORE-RISK-REMOTE-FALLBACK-DEAD.
func (e *Engine) detectRegime(ctx context.Context, marketData map[string][]domain.OHLCV) (*cdom.MarketRegime, error) {
	assessment, err := e.assessRegime(ctx, marketData)
	if err != nil {
		return nil, err
	}
	return assessment.Regime, nil
}

// assessRegime 是 detectRegime 的 V-06 版本：除 regime 外一并给出 OU 估计的可用性
// （V-06.P3 的消费点 + V-06.P5 的失败口径）。
//
// 保留 detectRegime 是给只关心 `*MarketRegime` 的调用方与既有用例；两者走同一条
// 装配路径，不允许出现「一个带估计、一个不带」的两套实现。
func (e *Engine) assessRegime(ctx context.Context, marketData map[string][]domain.OHLCV) (*risk.RegimeAssessment, error) {
	// 拼接顺序必须确定：allData 的顺序会进到 DetectRegime 的统计里
	// （浮点求和、均线），进而改变仓位倍数的判断 —— 顺序一变，同一天
	// 买卖的数量就不同，回测不可复现（P1-14）。
	var allData []domain.OHLCV
	for _, sym := range sortedKeys(marketData) {
		allData = append(allData, marketData[sym]...)
	}

	if len(allData) < 20 {
		// 行情不足以做任何判定：regime 回默认，**不产生估计观测**（估计窗口径都
		// 还没有，记一条无窗的 unavailable 会让 run 级 provenance 变成非法）。
		return &risk.RegimeAssessment{
			Regime: &cdom.MarketRegime{
				Trend:      "sideways",
				Volatility: "medium",
				// AD-9：行情不足以判定 ⇒ 情绪分未计算（nil），不是中性 0。
				Sentiment: nil,
				// 同上：不用墙钟。取不到就留零值 —— 假日期比没日期更危险。
				Timestamp: strategy.LatestBarDate(marketData),
			},
		}, nil
	}

	e.mu.RLock()
	rm := e.riskManager
	e.mu.RUnlock()

	if rm != nil {
		assessment, err := rm.AssessRegime(ctx, allData)
		if err != nil {
			return nil, apperrors.Wrap(err, apperrors.ErrCodeInternal, "in-process regime detection failed", "assessRegime")
		}
		return assessment, nil
	}

	return nil, apperrors.Wrap(errors.New("in-process RiskManager is not configured"), apperrors.ErrCodeInternal,
		"detectRegime has no remote fallback (CORE-RISK-REMOTE-FALLBACK-DEAD); inject RiskManager via SetRiskManager", "detectRegime")
}

// sortedKeys 返回 map 的键，按字典序排好。
//
// 持仓、价格这类 map 的遍历顺序是随机的，而下游（止损检查、风险管理器
// 内部的求和）对顺序敏感：同一天先平 A 还是先平 B，成交序列就不同。
// 要复现一份回测，就得先定序（P1-14，与 tracker 包里的同名 helper 同理）。
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// getSignals retrieves trading signals via the SignalProvider 契约（K8 ·
// SignalSpec）。默认供给是 strategy.LocalSignalProvider——注册表 miss 时
// fail-loud 的 OBS-11 口径与批式/流式双模式逻辑都在那边，行为与旧实现
// 逐字节一致。
//
// sigProvider 来自本 run 的状态包（见 newRunContext）：本方法自己不新建，
// 否则每交易日换一份策略实例、流式状态当天就丢。rc 在 run 流程里恒非 nil
// —— 它是 RunBacktest 第一件事建出来的那个对象。
func (e *Engine) getSignals(ctx context.Context, rc *runContext, strategyName string, stockPool []string, marketData map[string][]domain.OHLCV, date time.Time, tracker *Tracker) ([]domain.Signal, error) {
	// 组合快照提前到调用方计算（GetPortfolio 纯读、可提前调用）。tracker
	// 为 nil（如注册表 miss 的装配错误路径）时 Portfolio 留 nil，流式路径
	// 本就不用它。
	var portfolio *domain.Portfolio
	if tracker != nil {
		portfolio = tracker.GetPortfolio(extractLatestPrices(marketData))
	}

	// 信号供给是本 run 的（QT-11），日内特征按当日绑定（D6）：
	// 逐日改写一个跨 run 共享的 provider 会把上一笔的窗口带进这一笔。
	// 注入过自定义 provider（QT-14 的会话对象）时**不动它** —— 那个对象
	// 不属于本 run，逐日 Set 回去正是 QT-11 当初要堵的形状。
	sigProvider := rc.provider
	if rc.e.signalProvider == nil {
		if local, ok := sigProvider.(*strategy.LocalSignalProvider); ok {
			local.SetIntradayProvider(rc.intradayFeatureProvider(date))
		}
	}

	signals, err := sigProvider.Signals(ctx, strategy.Scope{
		Strategy: strategyName,
		// QT-23：索引来源（稳定）。stockPool 是当日可交易名单，只能用于
		// 当日筛选；两者混用会让 symbol_idx 随停牌/调出漂移（B4）。
		RunUniverse: rc.stableUniverse(stockPool),
		Universe:    stockPool,
		MarketData:  marketData,
		Portfolio:   portfolio,
	}, date)
	if err != nil {
		return nil, err
	}
	domainSignals := convertStrategySignals(signals, date)

	e.logger.Debug().
		Str("strategy", strategyName).
		Int("signals", len(domainSignals)).
		Msg("Generated signals from local registry")
	return domainSignals, nil
}

// extractLatestPrices builds a symbol → latest close price map from market data.
func extractLatestPrices(marketData map[string][]domain.OHLCV) map[string]float64 {
	prices := make(map[string]float64)
	for sym, bars := range marketData {
		if len(bars) > 0 {
			prices[sym] = bars[len(bars)-1].Close
		}
	}
	return prices
}

// convertStrategySignals converts strategy plugin signals into domain Signals,
// filtering out hold actions and normalizing direction / order type / price.
func convertStrategySignals(signals []strategy.Signal, defaultDate time.Time) []domain.Signal {
	domainSignals := make([]domain.Signal, 0, len(signals))
	for _, s := range signals {
		if s.Action == "hold" {
			continue
		}
		dir := resolveDirection(s)
		if dir == "" {
			continue
		}

		sigDate := defaultDate
		if d, ok := s.Date.(time.Time); ok && !d.IsZero() {
			sigDate = d
		}

		factors := s.Factors
		if factors == nil {
			factors = make(map[string]float64)
		}
		metadata := s.Metadata
		if metadata == nil {
			metadata = make(map[string]interface{})
		}

		limitPrice := s.LimitPrice
		if limitPrice == 0 {
			limitPrice = s.Price
		}
		orderType := s.OrderType
		if orderType == "" {
			orderType = domain.OrderTypeMarket
		}

		domainSignals = append(domainSignals, domain.Signal{
			Symbol:         s.Symbol,
			Date:           sigDate,
			Direction:      dir,
			Strength:       s.Strength,
			Factors:        factors,
			Metadata:       metadata,
			LimitPrice:     limitPrice,
			OrderType:      orderType,
			CompositeScore: s.Strength,
			// K17：执行算法指定原样透传（零值 = 未指定 = 默认路径不变）。
			ExecAlgo:    s.ExecAlgo,
			ExecSlices:  s.ExecSlices,
			ExecProfile: s.ExecProfile,
		})
	}
	return domainSignals
}

// resolveDirection maps a strategy signal's Action/Direction to a domain Direction.
// Returns empty string when the signal should be skipped.
func resolveDirection(s strategy.Signal) cdom.Direction {
	dir := s.Direction
	if dir != "" && dir != cdom.DirectionHold {
		return dir
	}
	if s.Action == "buy" {
		return cdom.DirectionLong
	}
	if s.Action == "sell" {
		return cdom.DirectionClose
	}
	return ""
}

// ─── QT-21 · 信号顺序规范化与重复语义 ───────────────────────────────
//
// 执行侧唯一入口：**应用信号之前**（撮合、信号对账观察、next_open 待成交
// 队列之前）调用 normalizeSignalSequence。排序口径冻结为
// `(Symbol asc, Direction 固定序, Strength desc, CompositeScore desc)`，
// 用稳定排序 —— 四键全等的信号保留来源顺序（spec 的「稳定」含义）。
//
// Direction 固定序 = close(0) < long(1) < short(2) < 其它(3)：
// close 排最前不是审美，而是「重复语义里 close 优先」在排序层的同一条
// 规则；把优先级写在排序里，合并时第一眼看到的就是该保留的那条。
//
// 重复语义（QT-04 结论 branch=merge，见 docs/test-cases/QT04_DUPLICATE_SIGNAL_SCAN.md）：
//   - 同 bar（同 symbol + 同日期）内若存在 close ⇒ 只保留一条 close，
//     同向多条 close 的 strength 求和并 clamp 到 [0,1]，long/short 被丢弃；
//   - 无 close ⇒ 同方向合并成一条（strength 求和 clamp），不同方向不合并；
//   - 合并保留**规范化顺序里第一条**的其余字段（LimitPrice / OrderType /
//     ExecAlgo / Factors / Metadata），CompositeScore 取组内最大值。
//     不把两个 limit price 或两份 metadata 拼在一起 —— 那会造出一个
//     没有任何策略声明过的订单。
//   - 不同 bar 的信号绝不合并（Date 进分组键）。
//
// 被合并掉的条数记进 run 级诊断 `duplicate_signals_merged`（fillRunDiag），
// 不静默少单。
func normalizeSignalSequence(signals []domain.Signal, diag *fillRunDiag) []domain.Signal {
	if len(signals) == 0 {
		return signals
	}

	sorted := make([]domain.Signal, len(signals))
	copy(sorted, signals)
	sort.SliceStable(sorted, func(i, j int) bool {
		return signalOrderLess(sorted[i], sorted[j])
	})

	out := make([]domain.Signal, 0, len(sorted))
	for i := 0; i < len(sorted); {
		j := i
		for j < len(sorted) && sorted[j].Symbol == sorted[i].Symbol {
			j++
		}

		// 同一 symbol 内再按 bar 分组；bar 的先后按「首次出现」保留，
		// 这样「不合并不同 bar」与「输出顺序确定」同时成立。
		var bars []int64
		buckets := make(map[int64][]domain.Signal, 1)
		for _, sig := range sorted[i:j] {
			key := signalBarKey(sig.Date)
			if _, ok := buckets[key]; !ok {
				bars = append(bars, key)
			}
			buckets[key] = append(buckets[key], sig)
		}
		for _, key := range bars {
			out = append(out, mergeSameBarSignals(buckets[key], diag)...)
		}
		i = j
	}
	return out
}

// signalOrderLess 是冻结排序口径的唯一实现。
func signalOrderLess(a, b domain.Signal) bool {
	if a.Symbol != b.Symbol {
		return a.Symbol < b.Symbol
	}
	ar, br := signalDirectionRank(a.Direction), signalDirectionRank(b.Direction)
	if ar != br {
		return ar < br
	}
	if a.Strength != b.Strength {
		return a.Strength > b.Strength
	}
	if a.CompositeScore != b.CompositeScore {
		return a.CompositeScore > b.CompositeScore
	}
	return false
}

// signalDirectionRank 是 Direction 的固定序（close 优先）。
func signalDirectionRank(d cdom.Direction) int {
	switch d {
	case cdom.DirectionClose:
		return 0
	case cdom.DirectionLong:
		return 1
	case cdom.DirectionShort:
		return 2
	default:
		return 3
	}
}

// signalBarKey 把信号日期折成「bar 身份」：UTC 日粒度。
// 不同时区同一瞬间的 Date 必须落进同一个桶，否则「同一 bar」会按机器
// 时区分裂成两组。
func signalBarKey(date time.Time) int64 {
	return date.UTC().Truncate(24 * time.Hour).Unix()
}

// mergeSameBarSignals 对同一 symbol + 同一 bar 的信号执行 QT-21 合并。
// group 已按规范化顺序排好（close 在最前，其后 long/short，各自强度降序）。
func mergeSameBarSignals(group []domain.Signal, diag *fillRunDiag) []domain.Signal {
	if len(group) <= 1 {
		return group
	}

	closeSum := 0.0
	var closeBase *domain.Signal
	for i := range group {
		if group[i].Direction != cdom.DirectionClose {
			continue
		}
		if closeBase == nil {
			sig := group[i]
			closeBase = &sig
		}
		closeSum += group[i].Strength
	}
	if closeBase != nil {
		merged := *closeBase
		merged.Strength = clampSignalStrength(closeSum)
		merged.CompositeScore = maxSignalComposite(group, cdom.DirectionClose)
		diag.recordDuplicateSignalsMerged(len(group) - 1)
		return []domain.Signal{merged}
	}

	out := make([]domain.Signal, 0, len(group))
	seen := make(map[cdom.Direction]int, len(group))
	for _, sig := range group {
		if at, ok := seen[sig.Direction]; ok {
			out[at].Strength = clampSignalStrength(out[at].Strength + sig.Strength)
			if sig.CompositeScore > out[at].CompositeScore {
				out[at].CompositeScore = sig.CompositeScore
			}
			continue
		}
		seen[sig.Direction] = len(out)
		out = append(out, sig)
	}
	diag.recordDuplicateSignalsMerged(len(group) - len(out))
	return out
}

// clampSignalStrength 把 strength 收敛到 [0,1]。
// NaN / 负值按 0 处理：信号强度契约是 [0,1]，让一个脏值把整组求和变成
// NaN 等于把「一条坏信号」升级成「整组不可读」。
func clampSignalStrength(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// maxSignalComposite 返回组内指定方向的 CompositeScore 最大值。
func maxSignalComposite(group []domain.Signal, dir cdom.Direction) float64 {
	max := math.Inf(-1)
	for _, sig := range group {
		if sig.Direction != dir {
			continue
		}
		if sig.CompositeScore > max {
			max = sig.CompositeScore
		}
	}
	if math.IsInf(max, -1) {
		return 0
	}
	return max
}

// calculatePosition calculates position size.
// Requires an in-process RiskManager (via SetRiskManager); the remote HTTP
// risk-service fallback was removed in CORE-RISK-REMOTE-FALLBACK-DEAD.
func (e *Engine) calculatePosition(ctx context.Context, rc *runContext, signal domain.Signal, portfolio *domain.Portfolio, regime *cdom.MarketRegime, currentPrice float64) (domain.PositionSize, error) {
	e.mu.RLock()
	rm := e.riskManager
	e.mu.RUnlock()

	riskSignal := signalForRiskSizing(signal)

	if rm != nil {
		// P1-16 (ADR-020): read cached snapshot via CacheManager.Peek
		// (peek-only — no provider fallback; calculatePosition is a
		// best-effort read of already-warmed data).
		ohlcv := rc.peekOHLCV(signal.Symbol)
		pos, err := rm.CalculatePosition(ctx, riskSignal, portfolio, regime, currentPrice, ohlcv)
		if err != nil {
			return domain.PositionSize{}, apperrors.Wrap(err, apperrors.ErrCodeInternal, "in-process position calculation failed", "calculatePosition")
		}
		rc.recordSizing(pos, regime)
		return pos, nil
	}

	return domain.PositionSize{}, apperrors.Wrap(errors.New("in-process RiskManager is not configured"), apperrors.ErrCodeInternal,
		"calculatePosition has no remote fallback (CORE-RISK-REMOTE-FALLBACK-DEAD); inject RiskManager via SetRiskManager", "calculatePosition")
}

// calculatePositionsBatch calculates position sizes for multiple signals at once.
// Uses the RiskManager's batch method when available for better performance.
func (e *Engine) calculatePositionsBatch(
	ctx context.Context,
	rc *runContext,
	signals []domain.Signal,
	portfolio *domain.Portfolio,
	regime *cdom.MarketRegime,
	pricesCache map[string]float64,
	marketDataCache map[string][]domain.OHLCV,
) (map[string]domain.PositionSize, error) {
	e.mu.RLock()
	rm := e.riskManager
	e.mu.RUnlock()

	if rm != nil {
		riskSignals := make([]domain.Signal, len(signals))
		for i, sig := range signals {
			riskSignals[i] = signalForRiskSizing(sig)
		}
		sizes, err := rm.CalculatePositionsBatch(ctx, riskSignals, portfolio, regime, pricesCache, marketDataCache)
		if err != nil {
			return nil, err
		}
		// 批量路径的每一条都要进裁剪记账：bull 乘数被上限吞掉时，
		// 读面必须看得到（裁决 CORE-RISK-TREND-MULTIPLIER-CAP-ORDER）。
		for _, ps := range sizes {
			rc.recordSizing(ps, regime)
		}
		return sizes, nil
	}

	results := make(map[string]domain.PositionSize, len(signals))
	for _, sig := range signals {
		ps, err := e.calculatePosition(ctx, rc, sig, portfolio, regime, pricesCache[sig.Symbol])
		if err != nil {
			continue
		}
		results[sig.Symbol] = ps
	}
	return results, nil
}

// targetWeightOf 读 emit_target2 写进 Signal.Metadata 的目标权重（QT-26）。
func targetWeightOf(sig domain.Signal) (float64, bool) {
	if sig.Metadata == nil {
		return 0, false
	}
	raw, ok := sig.Metadata[signalMetaTargetWeight]
	if !ok {
		return 0, false
	}
	w, ok := numericParamValue(raw)
	return w, ok
}

// signalForRiskSizing 把「目标权重」信号折成风险层能正确理解的形态。
//
// emit_target2 的 weight 本身就是目标仓位；风险层还会把 Strength 当置信度
// 再乘一次（RiskManager：weight = baseWeight × Strength）。如果原样传
// Strength=|w|，同一个权重会被折两次，policy cap 变成 0.5%~0.9%，
// 分层加仓永远加不上去。这里把置信度置满（1.0），让风险层只回答
// 「policy 允许多大的仓位」，最终手数由 applyTargetWeightSizing 取 min。
func signalForRiskSizing(sig domain.Signal) domain.Signal {
	if _, ok := targetWeightOf(sig); !ok {
		return sig
	}
	if sig.Direction != cdom.DirectionLong && sig.Direction != cdom.DirectionShort {
		return sig // close 走全平路径，不经目标手数
	}
	out := sig
	out.Strength = 1
	out.CompositeScore = 1
	return out
}

// applyTargetWeightSizing 是 emit_target2 的 sizing 落地（§8.2 / N9）：
//
//	qty = floor(|w| × equity / price / lot) × lot
//
// **RiskPolicy cap 优先**：最终手数 = min(目标手数, policy 给的上限)；被截断
// 计入 sizing_clamped_total。没有目标权重的信号原样返回（零行为变化）。
//
// 只处理 long/short；close 是全平，不走目标手数（与 computeEffectiveTarget
// 的 close 口径一致）。
func (e *Engine) applyTargetWeightSizing(
	ps domain.PositionSize,
	sig domain.Signal,
	portfolio *domain.Portfolio,
	price float64,
	diag *fillRunDiag,
) domain.PositionSize {
	tw, ok := targetWeightOf(sig)
	if !ok {
		return ps
	}
	if sig.Direction != cdom.DirectionLong && sig.Direction != cdom.DirectionShort {
		return ps
	}

	out := ps
	w := math.Abs(tw)
	if w == 0 || price <= 0 || portfolio == nil || portfolio.TotalValue <= 0 {
		out.Size = 0
		diag.recordTargetSizing(false)
		return out
	}
	lot := float64(risk.LotSize)
	target := math.Floor(w*portfolio.TotalValue/price/lot) * lot

	capQty := ps.Size
	if capQty < 0 {
		capQty = 0
	}
	final := math.Min(target, capQty)
	diag.recordTargetSizing(final < target)
	out.Size = final
	out.Weight = w
	return out
}

// checkStopLosses checks and triggers stop losses.
// Requires an in-process RiskManager (via SetRiskManager); the remote HTTP
// risk-service fallback was removed in CORE-RISK-REMOTE-FALLBACK-DEAD.
func (e *Engine) checkStopLosses(ctx context.Context, tracker *Tracker, prices map[string]float64, regime *cdom.MarketRegime) ([]domain.StopLossEvent, error) {
	positions := tracker.GetAllPositions()
	if len(positions) == 0 {
		return nil, nil
	}

	e.mu.RLock()
	rm := e.riskManager
	e.mu.RUnlock()

	if rm != nil {
		// 持仓来自 map，遍历顺序随机 —— 定序后再交给风险管理器（P1-14）。
		var positionsList []domain.Position
		for _, sym := range sortedKeys(positions) {
			positionsList = append(positionsList, positions[sym])
		}
		events, err := rm.CheckStopLoss(ctx, positionsList, prices, regime)
		if err != nil {
			return nil, apperrors.Wrap(err, apperrors.ErrCodeInternal, "in-process stop loss check failed", "checkStopLosses")
		}
		return events, nil
	}

	return nil, apperrors.Wrap(errors.New("in-process RiskManager is not configured"), apperrors.ErrCodeInternal,
		"checkStopLosses has no remote fallback (CORE-RISK-REMOTE-FALLBACK-DEAD); inject RiskManager via SetRiskManager", "checkStopLosses")
}

// checkStopLossesWithATR checks stop losses using pre-computed ATR data.
// This avoids redundant ATR calculation inside the stop loss checker.
func (e *Engine) checkStopLossesWithATR(ctx context.Context, tracker *Tracker, prices map[string]float64, precomputedATR map[string]float64, regime *cdom.MarketRegime) ([]domain.StopLossEvent, error) {
	positions := tracker.GetAllPositions()
	if len(positions) == 0 {
		return nil, nil
	}

	e.mu.RLock()
	rm := e.riskManager
	e.mu.RUnlock()

	if rm != nil {
		// 持仓来自 map，遍历顺序随机 —— 定序后再交给风险管理器（P1-14）。
		var positionsList []domain.Position
		for _, sym := range sortedKeys(positions) {
			positionsList = append(positionsList, positions[sym])
		}
		// 止损宽度必须用**市场 regime**：曾经这里用 InferRegimeFromMarket 按持仓
		// 浮盈亏反推 regime，等于「亏 → 判 bear → 放宽止损 → 亏更多」的自我强化
		// 回路。风险参数不能由结果反推（裁决口径），缺失时 fail-closed。
		//
		// 同时必须走 WithATR：引擎已经用当日行情算好了 ATR，退回 RiskManager 里
		// 「现价 × 2%」的粗估会让止损宽度又被另一个价格口径改写（2026-12-01
		// 分解出的真实缺陷）。
		events, err := rm.CheckStopLossWithATR(ctx, positionsList, prices, precomputedATR, regime)
		if err != nil {
			return nil, apperrors.Wrap(err, apperrors.ErrCodeInternal, "in-process stop loss check with ATR failed", "checkStopLossesWithATR")
		}
		return events, nil
	}

	return e.checkStopLosses(ctx, tracker, prices, regime)
}

// GetBacktestResult retrieves the result of a completed backtest.
func (e *Engine) GetBacktestResult(backtestID string) (*cdom.BacktestResult, error) {
	state, ok := e.stateStore.Get(backtestID)
	if !ok || state == nil {
		return nil, apperrors.NotFound("backtest", backtestID)
	}

	status := state.GetStatus()
	// OBS-01（切片 2）：同时放行 "invalid" —— 无效运行同样已经产出了结果，
	// 必须可读。否则「为什么无效」（result.InvalidReasons）在 UI / 报告层
	// 不可见，调用方只会拿到一个 409，把「跑完了但结果无效」误报成
	// 「还没跑完」。running / failed 仍拒绝（它们没有可读结果）。
	if status != "completed" && status != "invalid" {
		return nil, apperrors.New(apperrors.ErrCodeConflict, fmt.Sprintf("backtest not completed: %s", status)).WithOperation("GetBacktestResult")
	}

	return state.GetResult(), nil
}

// GetBacktestTrades retrieves trades for a backtest.
func (e *Engine) GetBacktestTrades(backtestID string) ([]cdom.Trade, error) {
	state, ok := e.stateStore.Get(backtestID)
	if !ok || state == nil {
		return nil, apperrors.NotFound("backtest", backtestID)
	}

	return state.Tracker.GetTrades(), nil
}

// GetBacktestPositions 读取一次 run 结束时的期末持仓（QT-78）。
//
// 「期末」指最后一个交易日收盘时的持仓，**不是**强平后的 Tracker：引擎
// 收尾会强平全部仓位（forceCloseAllPositions），之后 Tracker 必然为空。
// 因此优先返回强平前的快照（state.SetTerminalPositions）；只有没走过该
// 收尾路径的状态（旧状态 / 运行中 / 失败）才回退到 Tracker 当前持仓。
// 运行中 / 从未存在的 run 一样返回 NotFound——没有终态就没有「期末」。
func (e *Engine) GetBacktestPositions(backtestID string) ([]domain.Position, error) {
	state, ok := e.stateStore.Get(backtestID)
	if !ok || state == nil {
		return nil, apperrors.NotFound("backtest", backtestID)
	}

	if snapshot, ok := state.GetTerminalPositions(); ok {
		return snapshot, nil
	}

	bySymbol := state.Tracker.GetAllPositions()
	out := make([]domain.Position, 0, len(bySymbol))
	for _, pos := range bySymbol {
		out = append(out, pos)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
	return out, nil
}

// snapshotTerminalPositions 在强平前记录期末持仓快照（QT-78）。
//
// 只保留真实持仓（|quantity| > 1e-8）——已清仓的残行不是「期末持仓」，
// 留着会让归因拿到一条权重为 0 的假持仓。排序只为让读面输出稳定。
func (e *Engine) snapshotTerminalPositions(state *BacktestState) {
	bySymbol := state.Tracker.GetAllPositions()
	out := make([]domain.Position, 0, len(bySymbol))
	for _, pos := range bySymbol {
		if abs(pos.Quantity) <= 1e-8 {
			continue
		}
		out = append(out, pos)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
	state.SetTerminalPositions(out)
}

// GetBacktestEquity retrieves equity curve for a backtest.
func (e *Engine) GetBacktestEquity(backtestID string) ([]cdom.PortfolioValue, error) {
	state, ok := e.stateStore.Get(backtestID)
	if !ok || state == nil {
		return nil, apperrors.NotFound("backtest", backtestID)
	}

	return state.Tracker.GetEquityCurve(), nil
}

// GetBacktestStatus returns the status of a backtest.
func (e *Engine) GetBacktestStatus(backtestID string) (string, error) {
	state, ok := e.stateStore.Get(backtestID)
	if !ok || state == nil {
		return "", apperrors.NotFound("backtest", backtestID)
	}

	return state.GetStatus(), nil
}

func (e *Engine) GetBacktestParams(backtestID string) (domain.BacktestParams, error) {
	state, ok := e.stateStore.Get(backtestID)
	if !ok || state == nil {
		return domain.BacktestParams{}, apperrors.NotFound("backtest", backtestID)
	}

	return state.Params, nil
}

// LoadOHLCVInMemory directly populates the L1 in-memory OHLCV cache.
// The map key is symbol; each slice is sorted by date ascending.
// After calling this, getOHLCV returns cached data instantly (L1 hit).
// Pass nil to clear the L1 cache (forces provider fallback on next getOHLCV).
//
// P1-16 (ADR-020): thin shim to cache.Load().
func (e *Engine) LoadOHLCVInMemory(data map[string][]domain.OHLCV) {
	e.cache.Load(data)
}

// CacheManager returns the underlying CacheManager sub-component (P1-16).
// Prefer this accessor in new code over the LoadOHLCVInMemory shim.
func (e *Engine) CacheManager() *CacheManager {
	return e.cache
}

// LoadFactorCache loads pre-computed factor z-scores into the L1 factor cache.
// The input is typically from storage.GetFactorCacheRange() or data.LoadFactorCacheIntoMap().
// After calling this, GetFactorZScore returns cached z-scores instantly (L1 hit).
// Pass nil to clear the factor cache.
//
// P1-16 (ADR-020): thin shim to factor.Load().
func (e *Engine) LoadFactorCache(data map[cdom.FactorType]map[time.Time]map[string]float64) {
	e.factor.Load(data)
}

// FactorCache returns the underlying FactorCacheAccessor sub-component (P1-16).
// Prefer this accessor in new code over the LoadFactorCache shim.
func (e *Engine) FactorCache() *FactorCacheAccessor {
	return e.factor
}

// GetFactorZScore returns the pre-computed z-score for a given factor, date, and symbol.
// Returns (0, false) if the factor cache is not loaded or the entry doesn't exist.
//
// P1-16 (ADR-020): thin shim to factor.Get().
func (e *Engine) GetFactorZScore(factor cdom.FactorType, date time.Time, symbol string) (float64, bool) {
	return e.factor.Get(factor, date, symbol)
}

// SetRiskManager injects an in-process risk manager.
// When set, calculatePosition/checkStopLosses/detectRegime use local computation
// (zero HTTP latency) instead of calling the external risk-service.
// Pass nil to clear and fall back to HTTP-based risk service calls.
//
// 两路径口径（V3A-04，2026-12-09 钉住；详见 docs/SPEC.md 的执行单节）：
//   - **回测 run 的订单不走六门闸门链**（`risk.Firewall` / `risk.OrderChain.Evaluate`）。
//     本引擎只用 RiskManager 的 `calculatePosition` / `checkStopLosses` /
//     `detectRegime`（仓位计算、止损/止盈、状态检测），不跑「新鲜度 / 熔断 / 冷静期 /
//     换手 / 边界 / 流动性」整链；
//   - 六门整链只服务**手工执行单**（`cmd/analysis` 的 `/api/execution/orders`）。
//
// 为什么回测不套六门：六门按「交易时钟新鲜度 / 墙钟时戳」判在途委托，历史回放里
// 没有「现在」，硬套会得出无意义的拒单。这是**被明确接受的差异**，不是遗漏。
// 重开条件：若裁决要求回测订单也受换手/边界/流动性裁剪，只能走 `EvaluateClip`
// （否决类仍由 RiskManager），并在接线时补 `TestBacktestClipGatesDoNotVeto` 对拍。
func (e *Engine) SetRiskManager(rm *risk.RiskManager) {
	e.mu.Lock()
	e.riskManager = rm
	e.mu.Unlock()
}

// GetRiskManager returns the currently attached in-process RiskManager (P1-19).
// Returns nil if not set.
func (e *Engine) GetRiskManager() *risk.RiskManager {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.riskManager
}

// SetCooldownConfig 接线 V-35.P5 的冷静期（E-V35-3）：此后每个 run 都会用
// `risk.NewCooldownState` 造一份私有状态，止损成交后对该标的 `Trigger`，
// 开仓前 `CheckOpen`。
//
// 配置不可用即返回错误（窗口 <1 / 未知范围）—— 接线失败不许退化成「没有冷静期」，
// 那正好是这条能力最容易被悄悄关掉的方式。
//
// 必须在 RunBacktest 之前调用；运行期改它不会影响已在跑的那次 run（每个 run
// 在 newRunContext 里拷贝配置）。
func (e *Engine) SetCooldownConfig(cfg risk.CooldownConfig) error {
	// 用同一构造器试一次：配置校验只有一处（pkg/risk），这里不复制规则。
	if _, err := risk.NewCooldownState(cfg); err != nil {
		return err
	}
	e.mu.Lock()
	e.cooldownCfg = &cfg
	e.mu.Unlock()
	return nil
}

// SetCooldownTriggerPolicy 接线止损成交的**触发判据**（I-V35.P1）。
//
// 未接线时每个止损成交仍会触发冷却，但那不是判据，是「任何一笔都触发」的旧口径：
// run 内会逐次 Warn，说明本次结果不能当作「冷静期判据生效过」。
// 判据不可用即返回错误（缺版本 / 阈值非正 / 窗口与 SetCooldownConfig 不一致）。
func (e *Engine) SetCooldownTriggerPolicy(policy risk.CooldownTriggerPolicy) error {
	if err := policy.Validate(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cooldownCfg != nil && e.cooldownCfg.Window != policy.WindowDays {
		return fmt.Errorf("backtest: 冷静期窗口不一致：SetCooldownConfig 窗口 %d，判据窗口 %d —— 两者必须同源",
			e.cooldownCfg.Window, policy.WindowDays)
	}
	e.cooldownPolicy = &policy
	return nil
}

// CooldownTriggerPolicy 返回已接线的触发判据；第二个返回值 false = 未接线。
func (e *Engine) CooldownTriggerPolicy() (risk.CooldownTriggerPolicy, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.cooldownPolicy == nil {
		return risk.CooldownTriggerPolicy{}, false
	}
	return *e.cooldownPolicy, true
}

// CooldownConfig 返回已接线的冷静期配置；第二个返回值 false = 未接线。
func (e *Engine) CooldownConfig() (risk.CooldownConfig, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.cooldownCfg == nil {
		return risk.CooldownConfig{}, false
	}
	return *e.cooldownCfg, true
}

// SetCooldownObserver 装配冷静期观察点（审计 / E-V35-3 对拍）。
//
// 观察点长在 `pkg/risk.CooldownState` 内部：一条自己抄了一份逻辑、没调
// pkg/risk 的路径不会产生任何事件 —— 对拍因此能分辨「两侧落到同一处判定」
// 与「两侧各写一份、结论碰巧相同」。nil = 不观察（默认）。
func (e *Engine) SetCooldownObserver(o risk.CooldownObserver) {
	e.mu.Lock()
	e.cooldownObserver = o
	e.mu.Unlock()
}

// SetParallelWorkers sets the number of concurrent workers for per-stock data fetching.
// Must be called before RunBacktest. Values <= 0 mean sequential (no parallelism).
func (e *Engine) SetParallelWorkers(n int) {
	e.parallelWorkers = n
}

// getStock retrieves stock info (Name, ListDate) from the data service.
func (e *Engine) getStock(ctx context.Context, symbol string) (domain.Stock, error) {
	return e.effectiveProvider().GetStock(ctx, symbol)
}

// hasSTPrefix returns true if the stock name starts with an ST-family
// risk-warning prefix ("ST", "*ST", "SST", "S*ST").
//
// AUD-08 (ODR-065 H3): this used to be a broken inline check —
//
//	prefix := name[:2]
//	return prefix == "ST" || prefix == "*ST" || prefix == "SST" || prefix == "S*ST"
//
// — where the last three alternatives are 3–4 characters long and can
// never equal a 2-character slice, so only "ST" ever matched. The
// condition looked like it handled all four forms and in fact handled
// one. The logic now lives in IsRiskWarningName (pricelimit.go), which
// the price-limit resolver also uses.
//
// Kept as a thin wrapper because existing call sites and tests refer
// to this name.
func hasSTPrefix(name string) bool {
	return IsRiskWarningName(name)
}

// SetLiveTrader injects an execution port for bridging backtest signals to an
// outbound execution channel (paper / live). When set, the engine can optionally
// execute signals through the port instead of only simulating internally via
// Tracker. This is the primary hook for transitioning from backtest → paper
// trading → live trading.
// Pass nil to disable the outbound channel and use pure simulation.
//
// QT-51（BE-02）：参数类型是 execution.ExecutionPort，不再是 trading.LiveTrader。
// 实盘/paper 的 trading.LiveTrader 先经装配层适配（cmd/analysis/wiring 的
// AttachLiveTrader）再注入；回测包与 pkg/trading 的实现彻底解耦。
//
// P1-17 (ADR-020): thin shim to liveBridge.Set(). Retained for
// backward compatibility (6 months); new code should use
// e.liveBridge().Set() or EngineOption WithLiveTrader (P1-19).
func (e *Engine) SetLiveTrader(port ExecutionPort) {
	e.liveBridge.Set(port)
}

// SetExecutionService injects a custom ExecutionService for order execution.
// When set, the engine uses this service for all trade execution instead of
// Tracker's built-in logic. Pass nil to fall back to Tracker execution.
//
// P1-17 (ADR-020): thin shim to executionBridge.Set(). Retained for
// backward compatibility (6 months); new code should use
// e.executionBridge().Set() or EngineOption WithExecutionService (P1-19).
func (e *Engine) SetExecutionService(svc ExecutionService) {
	e.executionBridge.Set(svc)
}

// GetExecutionService returns the current ExecutionService.
//
// P1-17 (ADR-020): thin shim to executionBridge.Get(). Retained for
// backward compatibility.
func (e *Engine) GetExecutionService() ExecutionService {
	return e.executionBridge.Get()
}

// GetLiveTrader returns the currently attached execution port, or nil if none.
//
// P1-17 (ADR-020): thin shim to liveBridge.Get(). Retained for
// backward compatibility.
func (e *Engine) GetLiveTrader() ExecutionPort {
	return e.liveBridge.Get()
}

// LiveBridge returns the underlying LiveBridge sub-component (P1-17).
// Prefer this accessor in new code over the SetLiveTrader shim; the
// shim is kept for backward compat only.
func (e *Engine) LiveBridge() *LiveBridge {
	return e.liveBridge
}

// ExecutionBridge returns the underlying ExecutionBridge sub-component (P1-17).
// Prefer this accessor in new code over the SetExecutionService shim.
func (e *Engine) ExecutionBridge() *ExecutionBridge {
	return e.executionBridge
}

// StateStore returns the underlying StateStore (P1-18).
// The returned store is safe for concurrent use; callers may invoke
// Get / Put / Delete / Len / Evict directly. Typical use is for
// observability (e.g. "how many backtests are tracked?") or for
// out-of-band GC sweeps.
func (e *Engine) StateStore() StateStore {
	return e.stateStore
}

// EvictStates performs a bulk eviction of older backtest states, keeping
// at most keepN entries. keepN=0 evicts all. Returns the number of
// states removed. Useful for periodic GC under bursty batch load.
func (e *Engine) EvictStates(keepN int) int {
	return e.stateStore.Evict(keepN)
}

// ExecuteSignalViaLiveTrader executes a single trading signal through the attached
// execution port. This is the bridge between backtest signal generation and
// paper/live order execution. Returns the order result or nil if no port is attached.
// The signal's Direction determines buy (DirectionLong) or sell (DirectionClose).
//
// P1-17 (ADR-020): thin shim to liveBridge.ExecuteSignal(). All order
// type / price / quantity logic now lives in LiveBridge; behavior is
// byte-equivalent to the previous in-line implementation.
func (e *Engine) ExecuteSignalViaLiveTrader(ctx context.Context, signal domain.Signal, currentPrice float64) (*OrderResult, error) {
	return e.liveBridge.ExecuteSignal(ctx, signal, currentPrice)
}

// ExecuteSignalsViaLiveTrader executes multiple signals through the attached
// execution port in batch.
// This is useful for daily rebalancing where multiple signals are generated at once.
// Returns a map of symbol → order result for successful executions.
//
// P1-17 (ADR-020): thin shim to liveBridge.ExecuteSignals().
func (e *Engine) ExecuteSignalsViaLiveTrader(ctx context.Context, signals []domain.Signal, prices map[string]float64) map[string]*OrderResult {
	return e.liveBridge.ExecuteSignals(ctx, signals, prices)
}

// HealthCheckLiveTrader checks the health of the attached LiveTrader.
// Returns nil if healthy or no trader attached, error otherwise.
//
// P1-17 (ADR-020): thin shim to liveBridge.HealthCheck().
func (e *Engine) HealthCheckLiveTrader(ctx context.Context) error {
	return e.liveBridge.HealthCheck(ctx)
}
