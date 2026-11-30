package backtest

import (
	"fmt"

	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion/pkg/backtest/batch"
	"tellurion/pkg/backtest/cache"
	"tellurion/pkg/backtest/execution"
	"tellurion/pkg/backtest/job"
	"tellurion/pkg/backtest/state"
	"tellurion/pkg/backtest/tracker"
	"tellurion/pkg/backtest/walkforward"
)

import "tellurion/pkg/domain"

// S7-P2-1 (ODR-043): this file re-exports the canonical types,
// constants, and the EngineRunner interface from the leaf package
// `tellurion-contracts:engine`（QT-05 B1 起契约住在契约仓；目录叫 engine，
// package 名仍叫 contracts，所以下面的 `contracts.X` 一个字没改）so that
// every existing caller of
// `backtest.BacktestRequest` / `backtest.TradingConfig` / etc. keeps
// compiling unchanged after the DTOs move into contracts/.
//
// Type aliases (`type X = contracts.X`) are zero-cost (the compiler
// inlines them to the canonical type), so there is no wrapper overhead
// and no behavior change. Constants are re-exported with `const X =
// contracts.X`, which is likewise a compile-time operation.
//
// Go has no function alias, so the constructor helpers below are thin
// wrappers that delegate to the subpackage constructors. Callers stay
// unchanged.

// Type aliases (zero-cost, backward compatible).
type (
	TradingConfig    = contracts.TradingConfig
	PriceLimitConfig = contracts.PriceLimitConfig
	BacktestRequest  = contracts.BacktestRequest
	BacktestResponse = contracts.BacktestResponse
	// InvalidReason (OBS-01) re-exported so parent-package callers and tests
	// can reference the validity verdict type without importing contracts.
	InvalidReason = contracts.InvalidReason
)

// OBS-01 「无效运行」裁定的 Code 常量，re-export 自 contracts（单一实现）。
const (
	InvalidEmptyUniverse = contracts.InvalidEmptyUniverse
	InvalidZeroTrades    = contracts.InvalidZeroTrades
	InvalidZeroStartDate = contracts.InvalidZeroStartDate
	InvalidGarbageMetric = contracts.InvalidGarbageMetric
)

// ResultSpec status 三值语义（K9），re-export 自 contracts（单一实现）。
// 生产者（RunBacktest / ResponseFromState）与消费者（compare / API 读路径）
// 统一引用这三个名字，禁止再散布字面量。
const (
	StatusCompleted = contracts.StatusCompleted
	StatusInvalid   = contracts.StatusInvalid
	StatusFailed    = contracts.StatusFailed
)

// FillTiming（QT-02 成交时点口径）re-export 自 contracts —— 枚举、默认值、
// 偏差 Code 与三个哨兵都只有 contracts 那一份定义，包内不许再写字面量。
// domain.BacktestParams 承载的是 string（contracts→domain 的依赖方向锁死了
// 这一点），跨界中点由这里的 ResolveFillTiming 收紧成命名类型。
type FillTiming = contracts.FillTiming

const (
	FillTimingNextOpen     = contracts.FillTimingNextOpen
	FillTimingSameClose    = contracts.FillTimingSameClose
	DefaultFillTiming      = contracts.DefaultFillTiming
	KnownBiasSameCloseFill = contracts.KnownBiasSameCloseFill
)

var (
	ErrFillTimingMissing  = contracts.ErrFillTimingMissing
	ErrFillTimingUnknown  = contracts.ErrFillTimingUnknown
	ErrFillTimingMismatch = contracts.ErrFillTimingMismatch
)

// ResolveFillTiming re-exports contracts.ResolveFillTiming (no func aliases in Go).
func ResolveFillTiming(raw string) (FillTiming, error) {
	return contracts.ResolveFillTiming(raw)
}

// CheckValidity (OBS-01) 是 contracts.CheckValidity 的薄包装 —— Go 没有函数
// 别名，包内调用点（engine.go）与包内测试统一走这个名字。
func CheckValidity(res *cdom.BacktestResult) []InvalidReason {
	return contracts.CheckValidity(res)
}

// InvalidReasonCodes re-exports contracts.InvalidReasonCodes.
func InvalidReasonCodes(reasons []InvalidReason) []string {
	return contracts.InvalidReasonCodes(reasons)
}

// Const aliases. The fee-rate constants are double-aliased
// (contracts -> fees), preserving the single-source-of-truth invariant
// from S7-P1-4. DefaultStampTaxRateBefore joined them with AUD-20: the
// stamp tax is date-segmented, so the "current" rate alone is not a
// complete description of the fee schedule.
const (
	DefaultStampTaxRate       = contracts.DefaultStampTaxRate
	DefaultStampTaxRateBefore = contracts.DefaultStampTaxRateBefore
	DefaultMinCommission      = contracts.DefaultMinCommission
	DefaultTransferFeeRate    = contracts.DefaultTransferFeeRate
	DefaultPriceLimitNormal   = contracts.DefaultPriceLimitNormal
	DefaultPriceLimitST       = contracts.DefaultPriceLimitST
	DefaultPriceLimitSTBefore = contracts.DefaultPriceLimitSTBefore
	DefaultPriceLimitNew      = contracts.DefaultPriceLimitNew
	DefaultNewStockDays       = contracts.DefaultNewStockDays
	DefaultShortSellingRate   = contracts.DefaultShortSellingRate
	TradingDaysPerYear        = contracts.TradingDaysPerYear
)

// EngineRunner is re-exported so parent-package callers (and future
// subpackage wrappers in this same file) can reference it as
// `backtest.EngineRunner` without importing contracts directly.
type EngineRunner = contracts.EngineRunner

// --- cache/ subpackage re-exports (S7-P2-1 Commit 2) ---

type (
	CacheManager        = cache.CacheManager
	FactorCacheAccessor = cache.FactorCacheAccessor
)

// ErrQuintileNotFound re-exported from cache/.
var ErrQuintileNotFound = cache.ErrQuintileNotFound

// --- execution/ subpackage re-exports (S7-P2-1 Commit 3) ---

type (
	ExecutionService         = execution.ExecutionService
	Quote                    = execution.Quote
	BacktestExecutionService = execution.BacktestExecutionService
	ExecutionBridge          = execution.ExecutionBridge
	LiveBridge               = execution.LiveBridge

	// QT-51（BE-02）：引擎的出站执行契约与两侧共用的 DTO。
	// 父包（engine.go / options.go）与外部调用方只认这三个名字，
	// 不 import pkg/trading（结构护栏见 internal/repoguard）。
	ExecutionPort = execution.ExecutionPort
	OrderRequest  = execution.OrderRequest
	OrderResult   = execution.OrderResult
)

// Constructor wrappers (Go has no function alias, so we delegate).
// Callers that used backtest.NewBacktestExecutionService / NewExecutionBridge
// / NewLiveBridge keep working unchanged.

func NewBacktestExecutionService(config domain.ExecutionConfig) *BacktestExecutionService {
	return execution.NewBacktestExecutionService(config)
}

func NewExecutionBridge(logger zerolog.Logger) *ExecutionBridge {
	return execution.NewExecutionBridge(logger)
}

func NewLiveBridge(logger zerolog.Logger) *LiveBridge {
	return execution.NewLiveBridge(logger)
}

// --- tracker/ subpackage re-exports (S7-P2-1 Commit 4) ---

type (
	Tracker            = tracker.Tracker
	OrderLog           = tracker.OrderLog
	OrderExecutionOpts = tracker.OrderExecutionOpts
)

// NewTracker wrapper — delegates to tracker.NewTracker. The trading
// param resolves through the TradingConfig alias (= contracts.TradingConfig).
func NewTracker(initialCapital, commissionRate, slippageRate float64, trading TradingConfig, logger zerolog.Logger) *Tracker {
	return tracker.NewTracker(initialCapital, commissionRate, slippageRate, trading, logger)
}

// --- state/ subpackage re-exports (S7-P2-1 Commit 5) ---

type (
	BacktestState         = state.BacktestState
	BacktestStateSnapshot = state.BacktestStateSnapshot
	StateStore            = state.StateStore
	LRUStateStore         = state.LRUStateStore
	NoopStateStore        = state.NoopStateStore
	DiskStateStore        = state.DiskStateStore
	// RunMonitorReport 是 P2a-a 监控读面的载荷（CORE-V2-P2A-A）。
	// 只做别名：读面与测试都从父包引用，不直接 import 子包。
	RunMonitorReport = state.RunMonitorReport
)

// P2a-a 三态状态常量，re-export 自 state（单一实现）。
const (
	MonitorStatusOK          = state.MonitorStatusOK
	MonitorStatusDegraded    = state.MonitorStatusDegraded
	MonitorStatusUnavailable = state.MonitorStatusUnavailable
)

// DefaultStateStoreCapacity re-exported from state/.
const DefaultStateStoreCapacity = state.DefaultStateStoreCapacity

var (
	ErrStateNotFound  = state.ErrStateNotFound
	ErrInvalidStateID = state.ErrInvalidStateID
)

// Constructor wrappers (Go has no function alias, so we delegate).
func NewLRUStateStore(capacity int) *LRUStateStore { return state.NewLRUStateStore(capacity) }
func NewNoopStateStore() *NoopStateStore           { return state.NewNoopStateStore() }
func NewDiskStateStore(dir string) (*DiskStateStore, error) {
	return state.NewDiskStateStore(dir)
}

// --- walkforward/ subpackage re-exports (S7-P2-1 Commit 6) ---

type (
	WalkForwardEngine  = walkforward.WalkForwardEngine
	WalkForwardRequest = walkforward.WalkForwardRequest
)

// NewWalkForwardEngine 构造 walk-forward 引擎。
//
// engineFactory 为每个窗口返回一个 Engine。**QT-12 之后它不再是正确性要求**：
// 缓存串扰（并发窗口的 Warm 覆盖彼此正在读的 OHLCV / 因子 / 基本面 /
// 上市日历）修在了引擎内部 —— 那些可变运行态现在住在一个 run 一个的
// runContext 里，共享 Engine 只是共享装配（见 pkg/backtest/run_context.go）。
//
// 工厂签名保留的原因换成了一条更窄的：窗口各自拿到一份**干净的装配**
// （state store / 桥接组件），而装配本身有成本与副作用（连接池、留痕写入）。
// 传 nil 或返回同一实例都是合法装配 —— 不再构成跨窗口污染。
//
// ⚠️ 实测订正（2026-10-23，QT-13 自审）：这里曾登记「cmd/analysis 那份工厂
// 绕过 bootstrap ⇒ 窗口引擎没有 provenance writer / Router / adjStore」，
// 三句里两句是假的 —— `provenanceSink()` 与 `adjustmentStore()` 都从
// `e.store` 自动派生，而工厂确实 `SetStore(store)`，所以窗口的 run 今天
// 既写 `quant.run_provenance` 也冻结/核对复权基准。真缺的只有
// `SetRouter`（D6 日内预热），而**主引擎同样没接**（全仓唯一生产构造点在
// `cmd/data/mining_cmd.go` 的 CLI）⇒ 缺口单立 QT-64，不属本签名。
//
// 旧签名 `(engine *Engine, store)` 注入共享实例与数据库句柄，均已废弃：
// SVC-CORE-RUN-RETIRE（2026-11-09）起 walk-forward 报告不再落库，本构造器
// 不再接收任何存储依赖。
func NewWalkForwardEngine(
	engineFactory func() (*Engine, error),
	logger zerolog.Logger,
) *WalkForwardEngine {
	return walkforward.NewWalkForwardEngine(func() (contracts.EngineRunner, error) {
		eng, err := engineFactory()
		if err != nil {
			return nil, err
		}
		// typed-nil 陷阱：*Engine(nil) 转成接口后 != nil，会让下游以为拿到了
		// 一个可用的 runner 而 panic。必须显式挡掉。
		if eng == nil {
			return nil, fmt.Errorf("walk-forward: engine factory returned a nil engine")
		}
		return eng, nil
	}, logger)
}

// --- batch/ subpackage re-exports (S7-P2-1 Commit 7) ---

type (
	BatchEngine  = batch.BatchEngine
	BatchConfig  = batch.BatchConfig
	BatchTask    = batch.BatchTask
	BatchResult  = batch.BatchResult
	BatchScore   = batch.BatchScore
	BatchReport  = batch.BatchReport
	BatchSummary = batch.BatchSummary
	Scorer       = batch.Scorer
)

// NewBatchEngine wrapper — runner accepts *Engine (satisfies EngineRunner)
// or any contracts.EngineRunner impl. wfEng passes through via the
// WalkForwardEngine alias (= *walkforward.WalkForwardEngine).
func NewBatchEngine(runner contracts.EngineRunner, wfEng *WalkForwardEngine, config BatchConfig, logger zerolog.Logger) *BatchEngine {
	return batch.NewBatchEngine(runner, wfEng, config, logger)
}

// NewScorer wrapper — delegates to batch.NewScorer.
func NewScorer() *Scorer { return batch.NewScorer() }

// DefaultBatchConfig wrapper — delegates to batch.DefaultBatchConfig.
func DefaultBatchConfig() BatchConfig { return batch.DefaultBatchConfig() }

// --- job/ subpackage re-exports (S7-P2-1 Commit 8) ---
//
// SVC-ORCH-G3 收尾腿（2026-11-09）：本地异步队列已退役，`CreateJobRequest`
// 与 `WithMarketRouter` 不再是本包的概念（异步创建 DTO 归 cmd/analysis 的
// API 层；市场路由在创建期解析后进 run_spec）。

type (
	JobService = job.JobService
	JobStore   = job.JobStore
	JobRecord  = job.JobRecord
	Job        = job.Job
)

// NewJobService wrapper — SVC-ORCH-G3 收尾腿后 JobService 只剩读面 +
// 同步结果写面：签名由 (store, registry, logger) 收为 (store, logger)，
// 结果面经 WithResultFace 注入。
func NewJobService(store JobStore, logger zerolog.Logger, opts ...job.JobServiceOption) *JobService {
	return job.NewJobService(store, logger, opts...)
}

// WithResultFace 别名 — SVC-ORCH-G3：同步回测结论写 core 结果面
// run.backtest_results（见 job 包 ResultFaceWriter）。
var WithResultFace = job.WithResultFace

// Compile-time assertion: *Engine satisfies contracts.EngineRunner.
// If the RunBacktest signature ever drifts from the interface, the
// build fails here rather than at a distant call site.
var _ contracts.EngineRunner = (*Engine)(nil)

// defaultTradingConfig wraps the exported contracts.DefaultTradingConfig
// to keep the two existing call sites in engine.go (NewEngine and
// NewEngineWithOptions) unchanged. Kept unexported because only the
// parent package should call it; sibling subpackages reach for
// contracts.DefaultTradingConfig() directly.
func defaultTradingConfig() TradingConfig {
	return contracts.DefaultTradingConfig()
}
