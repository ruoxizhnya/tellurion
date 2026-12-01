package risk

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	kiterrors "github.com/ruoxizhnya/tellurion-kit/errors"
)

import "tellurion/pkg/domain"

// RiskManagerConfig holds all configuration for the risk manager.
type RiskManagerConfig struct {
	TargetVolatility    float64
	MaxPositionWeight   float64
	MinPositionWeight   float64
	ATRPeriod           int
	BaseMultiplier      float64
	BullMultiplier      float64
	BearMultiplier      float64
	SidewaysMultiplier  float64
	TakeProfitMult      float64
	VolLookbackDays     int
	AnnualizationFactor float64
	FastMAPeriod        int
	SlowMAPeriod        int
	RegimeVolLookback   int
}

// RiskManager implements the domain.RiskManager interface.
type RiskManager struct {
	volatilitySizer *VolatilitySizer
	regimeDetector  *RegimeDetector
	stopLossChecker *StopLossChecker
	logger          zerolog.Logger
	config          RiskManagerConfig
	freeze          freezeState
	// breaker 是装配期注入的熔断状态机（nil = 本 run 未接熔断闸）。
	breaker *BreakerState
}

// 趋势档对仓位基准的乘数。
//
// bull 乘数在上限之前施加（截断时记 cap_binding）；bear 乘数在上限之后施加
// （减仓不得被单票上限吞掉）。见 calculateBaseWeightFromRegime。
const (
	bullTrendWeightFactor = 1.1
	bearTrendWeightFactor = 0.7
)

// NewRiskManager creates a new RiskManager with all components.
func NewRiskManager(cfg RiskManagerConfig, logger zerolog.Logger) (*RiskManager, error) {
	// Initialize volatility sizer
	volConfig := VolatilityConfig{
		TargetVolatility:    cfg.TargetVolatility,
		MaxPositionWeight:   cfg.MaxPositionWeight,
		MinPositionWeight:   cfg.MinPositionWeight,
		LookbackDays:        cfg.VolLookbackDays,
		AnnualizationFactor: cfg.AnnualizationFactor,
	}
	volSizer := NewVolatilitySizer(volConfig, logger)

	// Initialize regime detector
	regimeConfig := RegimeConfig{
		FastMAPeriod: cfg.FastMAPeriod,
		SlowMAPeriod: cfg.SlowMAPeriod,
		VolLookback:  cfg.RegimeVolLookback,
	}
	regimeDetector := NewRegimeDetector(regimeConfig, logger)

	// Initialize stop loss checker
	stopLossConfig := StopLossConfig{
		ATRPeriod:          cfg.ATRPeriod,
		BaseMultiplier:     cfg.BaseMultiplier,
		BullMultiplier:     cfg.BullMultiplier,
		BearMultiplier:     cfg.BearMultiplier,
		SidewaysMultiplier: cfg.SidewaysMultiplier,
		TakeProfitMult:     cfg.TakeProfitMult,
	}
	stopLossChecker := NewStopLossChecker(stopLossConfig, logger)

	logger.Info().
		Float64("target_volatility", cfg.TargetVolatility).
		Float64("max_position_weight", cfg.MaxPositionWeight).
		Int("atr_period", cfg.ATRPeriod).
		Msg("risk manager initialized")

	return &RiskManager{
		volatilitySizer: volSizer,
		regimeDetector:  regimeDetector,
		stopLossChecker: stopLossChecker,
		logger:          logger.With().Str("component", "risk_manager").Logger(),
		config:          cfg,
	}, nil
}

// CalculatePosition calculates the appropriate position size for a signal.
//
// **它不是订单路径上的闸门链**（2026-12-01 裁决，ADR-046 补篇）：本方法只做
// 「仓位需要多大」，闸门链（新鲜度/熔断/冷静期/换手/边界/流动性）的唯一执行入口是
// `OrderChain.Evaluate`。签名由 `domain.RiskManager` 冻结，故保留；调用方不得把
// 本方法的返回值当作「已经过闸门」的可执行指令 —— 它没有 ADT、没有换手预算、
// 也没有输入时戳。
func (rm *RiskManager) CalculatePosition(ctx context.Context, signal domain.Signal, portfolio *domain.Portfolio, regime *cdom.MarketRegime, currentPrice float64, ohlcv []domain.OHLCV) (domain.PositionSize, error) {
	rm.logger.Debug().
		Str("symbol", signal.Symbol).
		Str("direction", string(signal.Direction)).
		Float64("strength", signal.Strength).
		Float64("composite_score", signal.CompositeScore).
		Float64("current_price", currentPrice).
		Msg("calculating position size")

	if signal.Symbol == "" {
		return domain.PositionSize{}, kiterrors.InvalidInput("symbol is required", "CalculatePosition")
	}
	// V-35.P2：冻结期间不产出新仓位（新开仓 / 加仓）。放在参数校验之后，
	// 坏参数仍然先报参数错 —— 冻结不该掩盖调用方的 bug。
	// V-36.P3：熔断接管态走同一条闸（`AdmitIntent`），开仓路径与动作分级共用判定。
	if err := rm.AdmitIntent(ActionOpen); err != nil {
		return domain.PositionSize{}, err
	}
	if portfolio == nil || portfolio.TotalValue <= 0 {
		return domain.PositionSize{}, kiterrors.InvalidInput("portfolio must be non-nil with positive total value", "CalculatePosition")
	}
	if regime == nil {
		// 不补默认值：仓位基准 = 目标波动 × 波动档系数 × 趋势档系数，缺 regime 就没有
		// 口径。历史上这里静默补 `{sideways, medium}`，等于把「调用方没给输入」伪装成
		// 「市场是震荡市」；DD-10 之后 trend 从常量变三值，这个默认更会掩盖真实缺失。
		return domain.PositionSize{}, kiterrors.InvalidInput(
			"regime is required (trend/volatility drive base weight)", "CalculatePosition")
	}

	baseWeight, capBinding := rm.calculateBaseWeightFromRegime(regime)
	weight := baseWeight * signal.Strength

	if weight < rm.config.MinPositionWeight {
		weight = rm.config.MinPositionWeight
	}
	if weight > rm.config.MaxPositionWeight {
		weight = rm.config.MaxPositionWeight
		capBinding = true
	}

	positionValue := portfolio.TotalValue * weight
	if currentPrice <= 0 {
		currentPrice = 100.0
	}
	// AUD-09: normalize to a quantity the exchange will accept.
	// The raw quotient is a fractional share count (e.g. 5013.7) or
	// a non-lot count (e.g. 5013), neither of which is orderable on
	// the main board.
	size := NormalizeOrderQuantity(positionValue/currentPrice, signal.Symbol)

	riskScore := 1.0 - signal.CompositeScore

	var stopLoss, takeProfit float64

	if len(ohlcv) >= rm.config.ATRPeriod {
		atr, err := rm.stopLossChecker.CalculateATR(ohlcv)
		if err == nil && atr > 0 {
			stopLoss = rm.stopLossChecker.CalculateStopLossPrice(currentPrice, atr, regime)
			takeProfit = rm.stopLossChecker.CalculateTakeProfitPrice(currentPrice, atr, regime)

			rm.logger.Debug().
				Str("symbol", signal.Symbol).
				Float64("atr", atr).
				Float64("stop_loss", stopLoss).
				Float64("take_profit", takeProfit).
				Msg("ATR-based stop loss/take profit calculated")
		} else {
			defaultATR := currentPrice * 0.02
			stopLoss = rm.stopLossChecker.CalculateStopLossPrice(currentPrice, defaultATR, regime)
			takeProfit = rm.stopLossChecker.CalculateTakeProfitPrice(currentPrice, defaultATR, regime)

			rm.logger.Warn().
				Err(err).
				Str("symbol", signal.Symbol).
				Msg("ATR calculation failed, using default 2%")
		}
	} else {
		defaultATR := currentPrice * 0.02
		stopLoss = rm.stopLossChecker.CalculateStopLossPrice(currentPrice, defaultATR, regime)
		takeProfit = rm.stopLossChecker.CalculateTakeProfitPrice(currentPrice, defaultATR, regime)

		rm.logger.Debug().
			Str("symbol", signal.Symbol).
			Int("ohlcv_len", len(ohlcv)).
			Int("atr_period", rm.config.ATRPeriod).
			Msg("insufficient data for ATR, using default 2%")
	}

	rm.logger.Debug().
		Str("symbol", signal.Symbol).
		Float64("weight", weight).
		Float64("size", size).
		Float64("risk_score", riskScore).
		Float64("stop_loss", stopLoss).
		Float64("take_profit", takeProfit).
		Msg("position size calculated")

	return domain.PositionSize{
		Size:       size,
		Weight:     weight,
		StopLoss:   stopLoss,
		TakeProfit: takeProfit,
		RiskScore:  riskScore,
		CapBinding: capBinding,
	}, nil
}

// CalculatePositionsBatch calculates position sizes for multiple signals in one pass.
// This is more efficient than calling CalculatePosition for each signal individually
// because it shares the regime-based weight calculation and avoids redundant lookups.
func (rm *RiskManager) CalculatePositionsBatch(
	ctx context.Context,
	signals []domain.Signal,
	portfolio *domain.Portfolio,
	regime *cdom.MarketRegime,
	currentPrices map[string]float64,
	ohlcvData map[string][]domain.OHLCV,
) (map[string]domain.PositionSize, error) {
	if len(signals) == 0 {
		return nil, nil
	}
	if portfolio == nil || portfolio.TotalValue <= 0 {
		return nil, kiterrors.InvalidInput("portfolio must be non-nil with positive total value", "CalculatePositionsBatch")
	}

	if regime == nil {
		// 批量路径此前没有这个守卫，nil regime 会直接在 calculateBaseWeightFromRegime
		// 里解引用崩掉（`/api/risk/calculate_position` 省略 regime 即可触发）。
		return nil, kiterrors.InvalidInput(
			"regime is required (trend/volatility drive base weight)", "CalculatePositionsBatch")
	}

	baseWeight, capBinding := rm.calculateBaseWeightFromRegime(regime)
	precomputedATR, _ := rm.stopLossChecker.ATRFromOHLCV(ohlcvData)

	results := make(map[string]domain.PositionSize, len(signals))

	for _, signal := range signals {
		if signal.Symbol == "" {
			continue
		}

		weight := baseWeight * signal.Strength
		if weight < rm.config.MinPositionWeight {
			weight = rm.config.MinPositionWeight
		}
		signalCapBinding := capBinding
		if weight > rm.config.MaxPositionWeight {
			weight = rm.config.MaxPositionWeight
			signalCapBinding = true
		}

		currentPrice := currentPrices[signal.Symbol]
		if currentPrice <= 0 {
			currentPrice = 100.0
		}
		positionValue := portfolio.TotalValue * weight
		// AUD-09: same board-aware normalization as the single-signal
		// path above — the two must not drift apart.
		size := NormalizeOrderQuantity(positionValue/currentPrice, signal.Symbol)

		riskScore := 1.0 - signal.CompositeScore

		var stopLoss, takeProfit float64
		ohlcv := ohlcvData[signal.Symbol]
		atr := precomputedATR[signal.Symbol]
		if atr > 0 {
			stopLoss = rm.stopLossChecker.CalculateStopLossPrice(currentPrice, atr, regime)
			takeProfit = rm.stopLossChecker.CalculateTakeProfitPrice(currentPrice, atr, regime)
		} else if len(ohlcv) >= rm.config.ATRPeriod {
			calculatedATR, err := rm.stopLossChecker.CalculateATR(ohlcv)
			if err == nil && calculatedATR > 0 {
				stopLoss = rm.stopLossChecker.CalculateStopLossPrice(currentPrice, calculatedATR, regime)
				takeProfit = rm.stopLossChecker.CalculateTakeProfitPrice(currentPrice, calculatedATR, regime)
			} else {
				defaultATR := currentPrice * 0.02
				stopLoss = rm.stopLossChecker.CalculateStopLossPrice(currentPrice, defaultATR, regime)
				takeProfit = rm.stopLossChecker.CalculateTakeProfitPrice(currentPrice, defaultATR, regime)
			}
		} else {
			defaultATR := currentPrice * 0.02
			stopLoss = rm.stopLossChecker.CalculateStopLossPrice(currentPrice, defaultATR, regime)
			takeProfit = rm.stopLossChecker.CalculateTakeProfitPrice(currentPrice, defaultATR, regime)
		}

		results[signal.Symbol] = domain.PositionSize{
			Size:       size,
			Weight:     weight,
			StopLoss:   stopLoss,
			TakeProfit: takeProfit,
			RiskScore:  riskScore,
			CapBinding: signalCapBinding,
		}
	}

	rm.logger.Debug().
		Int("signals_processed", len(results)).
		Msg("batch position sizing completed")

	return results, nil
}

// calculateBaseWeightFromRegime 计算仓位基准权重，并报告是否被单票上限截断。
//
// 语义（裁决口径）：
//   - bull 乘数在上限**之前**施加：被上限截断时返回 capBinding=true，由监控/报告记账，
//     不允许静默消失；
//   - bear 乘数在上限**之后**施加：减仓是风险约束，绝不能被单票上限吞掉
//     （先按风险预算定上限、再减仓，两者不是同一量纲的对抗）。
func (rm *RiskManager) calculateBaseWeightFromRegime(regime *cdom.MarketRegime) (weight float64, capBinding bool) {
	base := rm.config.TargetVolatility

	switch regime.Volatility {
	case "high":
		base *= 0.5
	case "low":
		base *= 1.2
	}

	reduceForBear := false
	switch regime.Trend {
	case "bull":
		base *= bullTrendWeightFactor
	case "bear":
		reduceForBear = true
	}

	weight = base
	if weight > rm.config.MaxPositionWeight {
		weight = rm.config.MaxPositionWeight
		capBinding = true
	}
	if reduceForBear {
		weight *= bearTrendWeightFactor
		// 减仓之后最终权重必然离开上限（0.7 × 上限 < 上限）：趋势乘数在结果里
		// 可观测，不能再标 cap_binding —— 否则读面分不清「被上限吃掉」与
		// 「减仓正常生效」，记账本身就成了新的静默。
		capBinding = false
	}
	return weight, capBinding
}

// DetectRegime detects the current market regime from OHLCV data.
func (rm *RiskManager) DetectRegime(ctx context.Context, ohlcv []domain.OHLCV) (*cdom.MarketRegime, error) {
	rm.logger.Debug().
		Int("data_points", len(ohlcv)).
		Msg("detecting market regime")

	if len(ohlcv) < rm.config.SlowMAPeriod {
		rm.logger.Error().
			Int("required", rm.config.SlowMAPeriod).
			Int("available", len(ohlcv)).
			Msg("insufficient data for regime detection")
		return nil, kiterrors.DataQuality(
			fmt.Sprintf("insufficient data for regime detection: need %d, got %d", rm.config.SlowMAPeriod, len(ohlcv)),
			"DetectRegime",
		)
	}

	regime, err := rm.regimeDetector.DetectRegime(ctx, ohlcv)
	if err != nil {
		rm.logger.Error().Err(err).Msg("regime detection failed")
		return nil, err
	}

	event := rm.logger.Debug().
		Str("trend", regime.Trend).
		Str("volatility", regime.Volatility)
	// AD-9：Sentiment 三态 —— nil 表示未计算，日志里就不写这个字段，
	// 而不是记一条 sentiment=0（0 的含义是「中性」）。
	if regime.Sentiment != nil {
		event = event.Float64("sentiment", *regime.Sentiment)
	}
	event.Msg("market regime detected")

	return regime, nil
}

// AssessRegime 在 regime 判定之外，把 OU 均值回归估计的可用性一并给出（V-06.P3/P5）。
//
// `DetectRegime` 的签名是冻结契约（`domain.RiskManager`），只能给 `*MarketRegime`；
// 需要「这次估计到没估出来」的调用方（回测的 run 收尾监控、provenance 快照）走这里，
// 而不是从三个字符串反推。
func (rm *RiskManager) AssessRegime(ctx context.Context, ohlcv []domain.OHLCV) (*RegimeAssessment, error) {
	if len(ohlcv) < rm.config.SlowMAPeriod {
		rm.logger.Error().
			Int("required", rm.config.SlowMAPeriod).
			Int("available", len(ohlcv)).
			Msg("insufficient data for regime detection")
		return nil, kiterrors.DataQuality(
			fmt.Sprintf("insufficient data for regime detection: need %d, got %d", rm.config.SlowMAPeriod, len(ohlcv)),
			"AssessRegime",
		)
	}
	return rm.regimeDetector.AssessRegime(ctx, ohlcv)
}

// CheckStopLoss checks positions for stop loss and take profit triggers.
//
// regime 必须是市场 regime 且必填：止损宽度是风险参数，不能由持仓浮盈亏反推
// （亏 → 判 bear → 放宽止损 → 亏更多，是自我强化回路）。
func (rm *RiskManager) CheckStopLoss(ctx context.Context, positions []domain.Position, prices map[string]float64, regime *cdom.MarketRegime) ([]domain.StopLossEvent, error) {
	rm.logger.Debug().
		Int("positions", len(positions)).
		Int("prices", len(prices)).
		Msg("checking stop losses")

	if len(positions) == 0 {
		return nil, nil
	}
	if len(prices) == 0 {
		return nil, kiterrors.InvalidInput("prices map cannot be empty", "CheckStopLoss")
	}

	if regime == nil {
		return nil, kiterrors.InvalidInput(
			"market regime is required for stop loss width (no P&L-derived fallback)", "CheckStopLoss")
	}

	// Calculate ATR for each symbol
	// In production, this would come from cached market data
	atrData := make(map[string]float64)
	for _, pos := range positions {
		// Using a simplified ATR estimation
		// In production, this would be calculated from actual OHLCV data
		currentPrice, exists := prices[pos.Symbol]
		if !exists {
			continue
		}
		// Estimate ATR as 2% of price (rough approximation)
		atrData[pos.Symbol] = currentPrice * 0.02
	}

	events, err := rm.stopLossChecker.CheckStopLoss(ctx, positions, prices, atrData, regime)
	if err != nil {
		rm.logger.Error().Err(err).Msg("stop loss check failed")
		return nil, err
	}

	rm.logger.Debug().
		Int("events", len(events)).
		Msg("stop loss check completed")

	return events, nil
}

// CheckStopLossWithATR 与 CheckStopLoss 同语义，但用调用方给的 ATR（由真实
// OHLCV 算出），不在这里用「现价 × 2%」的粗估。
//
// 回测主路径必须走这条：引擎手上就有当日行情可算 ATR，退回粗估等于把止损宽度
// 换成另一个价格口径 —— 这会让「统一 regime 来源」看起来生效、实际宽度仍被
// 另一条隐式通道改写（这正是 2026-12-01 分解出的真实缺陷）。
func (rm *RiskManager) CheckStopLossWithATR(ctx context.Context, positions []domain.Position, prices map[string]float64, atrData map[string]float64, regime *cdom.MarketRegime) ([]domain.StopLossEvent, error) {
	if regime == nil {
		return nil, kiterrors.InvalidInput(
			"market regime is required for stop loss width (no P&L-derived fallback)", "CheckStopLossWithATR")
	}
	events, err := rm.stopLossChecker.CheckStopLoss(ctx, positions, prices, atrData, regime)
	if err != nil {
		rm.logger.Error().Err(err).Msg("stop loss check failed")
		return nil, err
	}
	return events, nil
}

// GetVolatilitySizer returns the volatility sizer for direct access.
func (rm *RiskManager) GetVolatilitySizer() *VolatilitySizer {
	return rm.volatilitySizer
}

// GetRegimeDetector returns the regime detector for direct access.
func (rm *RiskManager) GetRegimeDetector() *RegimeDetector {
	return rm.regimeDetector
}

// GetStopLossChecker returns the stop loss checker for direct access.
func (rm *RiskManager) GetStopLossChecker() *StopLossChecker {
	return rm.stopLossChecker
}

// GetConfig returns the current risk manager configuration.
func (rm *RiskManager) GetConfig() RiskManagerConfig {
	return rm.config
}

// ── V-35.P2（E-V35-1）：账户级冻结的范围 ────────────────────────────
//
// 冻结只挡**新开仓 / 加仓**，不挡**保护性减仓**（止损、止盈、退市强平）。
// 为什么必须这样切：把减仓也锁住等于风控自己在制造风险 —— 冻结期间行情继续走，
// 该止损的仓位被迫持有到解冻，损失由风控造成，而不是由策略造成。
//
// 状态挂在 RiskManager 上（与「账户级」语义一致），用互斥锁保护：同一个 manager
// 会被多个执行协程共用。`Freeze` 重复调用保留**首个**原因 —— 审计要的是「最先
// 触发冻结的事件」，后来者的原因覆盖掉它就丢了真正的现场。

// ErrFrozen 是冻结期间拒绝新开仓/加仓的哨兵错误。
var ErrFrozen = errors.New("risk: 账户处于冻结态 —— 禁止新开仓/加仓，减仓不受限（V-35.P2）")

// Freeze 冻结新开仓/加仓；reason 必填（无原因的冻结在审计上等于没有冻结）。
func (rm *RiskManager) Freeze(reason string) error {
	if reason == "" {
		return errors.New("risk: 冻结必须给出原因（审计要求）")
	}
	rm.freeze.mu.Lock()
	defer rm.freeze.mu.Unlock()
	if rm.freeze.frozen {
		return nil // 幂等：保留首个原因
	}
	rm.freeze.frozen = true
	rm.freeze.reason = reason
	rm.logger.Warn().Str("reason", reason).Msg("risk: account frozen — new opens/adds rejected, protective reduces allowed")
	return nil
}

// Unfreeze 解除冻结。
func (rm *RiskManager) Unfreeze() {
	rm.freeze.mu.Lock()
	defer rm.freeze.mu.Unlock()
	if !rm.freeze.frozen {
		return
	}
	rm.freeze.frozen = false
	rm.freeze.reason = ""
	rm.logger.Info().Msg("risk: account unfrozen")
}

// Frozen 返回当前是否冻结与（首个）冻结原因。
func (rm *RiskManager) Frozen() (bool, string) {
	rm.freeze.mu.RLock()
	defer rm.freeze.mu.RUnlock()
	return rm.freeze.frozen, rm.freeze.reason
}

// CheckOpen 判定当前是否允许新开仓/加仓；冻结中返回 `ErrFrozen`。
func (rm *RiskManager) CheckOpen() error {
	if frozen, reason := rm.Frozen(); frozen {
		return fmt.Errorf("%w（原因：%s）", ErrFrozen, reason)
	}
	return nil
}

// AdmitReduce 判定减仓/平仓是否放行：**恒放行**（保护性减仓不受冻结约束）。
//
// 显式留这个方法是给装配层看的：冻结分支必须调用它而不是 CheckOpen，
// 让「减仓不走冻结闸」成为代码里可读的事实，而不是靠调用方记得。
func (rm *RiskManager) AdmitReduce() error { return nil }

// freezeState 是账户级冻结状态（零值 = 未冻结）。
type freezeState struct {
	mu     sync.RWMutex
	frozen bool
	reason string
}

// ── V-36.P3（E-V36-1 core 腿）：熔断接管后的动作分级 ─────────────────
//
// 接管态下**确定性执掌**：动作按类别判，不按调用方口头描述判。
//   - `open` / `add`：拒绝（接管态与冻结态都拒）；
//   - `reduce` / `flatten`：放行 —— 保护性减仓是接管态唯一该鼓励的动作；
//   - 未知类别：报错（写错字符串不得静默变成放行）。
//
// 熔断状态机由装配层注入（`SetBreaker`）；未注入 = 本 run 没接熔断闸，
// 但「缺闸门 = 放行」的口径由 `NewFirewall` 挡在装配期（那里 Breaker 必填），
// 本方法只负责「已注入时必定判」。

// ActionKind 是动作类别（接管态判定的输入）。
type ActionKind string

const (
	// ActionOpen 是新开仓。
	ActionOpen ActionKind = "open"
	// ActionAdd 是加仓（已有仓位上继续买入）。
	ActionAdd ActionKind = "add"
	// ActionReduce 是部分减仓。
	ActionReduce ActionKind = "reduce"
	// ActionFlatten 是清仓/保护性平仓。
	ActionFlatten ActionKind = "flatten"
)

// SetBreaker 注入熔断状态机（装配期调用；并发期改注入会让两笔单看到不同闸门）。
func (rm *RiskManager) SetBreaker(breaker *BreakerState) { rm.breaker = breaker }

// Breaker 返回注入的熔断状态机（未注入返回 nil）。
func (rm *RiskManager) Breaker() *BreakerState { return rm.breaker }

// AdmitIntent 按动作类别判定能否进入执行。
//
// **本方法不是闸门链**（2026-12-01 裁决）：它只判两件事 —— 账户冻结（不属于六道
// 闸门，按定义在一切之前）与熔断（单道闸，没有「排序」可言）。它拿不到权重/ADT/
// 价格/输入时戳，因此跑不了 `OrderChain.Evaluate`；把整链接在这里只会得到一个
// 缺输入就拒的假入口。
//
// 调用者（唯二，新增须同步本文与 ADR）：
//   - `CalculatePosition`（manager.go）：冻结签名，不是订单路径，见其注释；
//   - `pkg/risk` 的熔断接管用例（`breaker_takeover_test.go`）。
//
// 订单路径的闸门链在 `OrderChain.Evaluate`（`Firewall.Admit` 委派）。
func (rm *RiskManager) AdmitIntent(action ActionKind) error {
	switch action {
	case ActionReduce, ActionFlatten:
		// 保护性减仓/平仓不受冻结与熔断约束（V-35.P2 / V-36.P3）。
		return nil
	case ActionOpen, ActionAdd:
		if err := rm.CheckOpen(); err != nil {
			return err
		}
		if rm.breaker != nil {
			if err := rm.breaker.CheckOpen(); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("risk: 未知动作类别 %q（只接受 open/add/reduce/flatten）—— 认不出的动作不得默认放行", action)
	}
}

// ── V-38.P4（E-V38-3 core 腿）：regime 切换的滞后确认 ─────────────────
//
// 问题：regime 判定是逐期的，单期噪声就能把趋势翻面。若判定直接驱动仓位，
// 一次抖动就是一次调仓（真实成本立刻发生），而「这次抖动是不是真的换档」
// 要等后面几期才知道。所以切换必须**连续 N 期确认**后生效。
//
// 两条纪律（判据见 `TestRegimeConfirmation`）：
//   - 生效值 `Effective()` 只会变成「连续 N 期一致的那个候选」；确认期内它不动。
//   - 确认期内的每一期都进 `Shadow()` **只做记录**：它既不改写生效值，也不被
//     决策路径读取（决策只读 `Effective()`）。这不是注释声明——测试逐期比对
//     「生效值未变 + 影子有记录」两件事同时成立。

// ErrRegimeConfirmationRequired 是确认期数缺省的拒绝（没有确认期 = 单期即切）。
var ErrRegimeConfirmationRequired = errors.New(
	"risk: regime 确认期数必须 >= 1（没有确认期就等于单期即切，V-38.P4）")

// ErrRegimeInitialRequired 是初始状态缺省的拒绝（没有初始状态就没有可比的基准）。
var ErrRegimeInitialRequired = errors.New("risk: regime 滞后确认需要显式初始状态（不补 sideways 默认值）")

// RegimeShadowRecord 是确认期内的一期记录。
//
// `Effective` 是**该期结束时**的生效值（与记录前一致）：影子记录里存一份生效值，
// 是为了事后能证明「那一期确实没生效」，而不是靠时间顺序推断。
type RegimeShadowRecord struct {
	Period    int    `json:"period"`
	Observed  string `json:"observed"`
	Candidate string `json:"candidate"`
	Streak    int    `json:"streak"`
	Required  int    `json:"required"`
	Effective string `json:"effective"`
}

// RegimeConfirmation 是 regime 的滞后确认状态机（并发安全）。
type RegimeConfirmation struct {
	mu        sync.Mutex
	required  int
	effective string
	candidate string
	streak    int
	shadow    []RegimeShadowRecord
}

// NewRegimeConfirmation 构造滞后确认；required < 1 或初始状态为空一律拒绝（不补默认）。
func NewRegimeConfirmation(required int, initial string) (*RegimeConfirmation, error) {
	if required < 1 {
		return nil, ErrRegimeConfirmationRequired
	}
	if initial == "" {
		return nil, ErrRegimeInitialRequired
	}
	return &RegimeConfirmation{required: required, effective: initial}, nil
}

// Observe 观察一期判定，返回**生效**状态与本期是否发生切换。
//
// 语义：与生效值相同 ⇒ 候选清零；与候选相同 ⇒ 连续计数 +1；否则换候选、计数归 1。
// 计数达到 required 才改写生效值。确认期内的每期都进影子记录（只记录，不生效）。
func (c *RegimeConfirmation) Observe(period int, observed string) (effective string, switched bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if observed == c.effective {
		c.candidate = ""
		c.streak = 0
		return c.effective, false
	}
	if observed == c.candidate {
		c.streak++
	} else {
		c.candidate = observed
		c.streak = 1
	}
	if c.streak >= c.required {
		c.effective = c.candidate
		c.candidate = ""
		c.streak = 0
		return c.effective, true
	}
	c.shadow = append(c.shadow, RegimeShadowRecord{
		Period:    period,
		Observed:  observed,
		Candidate: c.candidate,
		Streak:    c.streak,
		Required:  c.required,
		Effective: c.effective,
	})
	return c.effective, false
}

// Effective 是决策路径读取的唯一值（确认期内不随观测变化）。
func (c *RegimeConfirmation) Effective() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.effective
}

// Shadow 返回确认期影子记录副本（只用于复核，不进决策）。
func (c *RegimeConfirmation) Shadow() []RegimeShadowRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]RegimeShadowRecord, len(c.shadow))
	copy(out, c.shadow)
	return out
}
