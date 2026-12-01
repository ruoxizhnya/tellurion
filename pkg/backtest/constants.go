package backtest

import (
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/fees"
)

// S7-P2-1: A-share trading-rule constants (DefaultStampTaxRate,
// DefaultMinCommission, DefaultTransferFeeRate, DefaultPriceLimitNormal/ST/New,
// DefaultNewStockDays, DefaultShortSellingRate, TradingDaysPerYear) moved to
// pkg/backtest/contracts/contracts.go. Re-exported here via aliases.go.
// The drift guard test in constants_drift_test.go still passes because the
// aliases resolve to the same fees.Default* values.

// Backtest engine operational constants
const (
	// DefaultInitialCapital is the default starting capital for backtests (¥1M)
	DefaultInitialCapital = 1_000_000.0

	// DefaultCommissionRate is the default broker commission rate (0.03%)
	DefaultCommissionRate = fees.DefaultCommissionRate

	// DefaultSlippageRate is the engine's default slippage assumption (0.1%).
	//
	// V-40 收口（2026-12-01）：这里**不再**用 fees.DefaultSlippageRate（0.01%）。
	// 修的是一个「两套默认值并存」的缺陷：撮合（执行服务 fixed 模型）在未显式
	// 配置时用 fees.FixedSlippageRate（0.1%），而 backtest.Config 的默认却是
	// 0.01% —— 于是同一个 run 里进场走执行服务付 0.1%、止损/止盈出场走
	// tracker.ExecuteTrade 只付 0.01%，且配置里写 0.0001 既不等于「不配置」，
	// 也不等于任何人以为的默认值。
	//
	// 现在默认值只有一个来源：撮合用的 fees.FixedSlippageRate；引擎配置默认
	// 从它派生，并且 NewEngine / NewEngineWithOptions 都把这个值显式交给执行
	// 服务（未配置 ⇒ 0.1%，显式配 0.0001 ⇒ 0.01%，两条路径同值）。
	// fees.DefaultSlippageRate（0.01%）仍留在 contracts 作为模拟盘/paper 的建议值
	// —— 这份「回测 0.1% / 模拟盘 0.01%」的差异已登记为缺陷
	// CORE-V2-V40-SLIPPAGE-DEFAULT-SPLIT，外发单 CONTRACTS-V2-V40-SLIPPAGE-DEFAULT-SINGLE-TRUTH
	// （要求单一默认或分域命名，判据见 docs/TASKS.md）。
	DefaultSlippageRate = fees.FixedSlippageRate

	// DefaultRiskFreeRate is the annual risk-free rate (3%, approx. Chinese bond yield)
	DefaultRiskFreeRate = 0.03
)

// Polling and timeout constants
const (
	// JobPollInterval is how often to poll for async job status updates
	JobPollInterval = 2 * time.Second

	// JobPollTimeout is the maximum time to wait for a job to complete
	JobPollTimeout = 5 * time.Minute

	// MaxJobPollAttempts is the maximum number of polling attempts before giving up
	MaxJobPollAttempts = 150 // 5min / 2s ≈ 150 attempts
)
