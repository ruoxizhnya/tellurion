package backtest

// V-36（阈值熔断）的另一半：**权益观测生产者**。
//
// 现状与缺口（2026-12-01）：
//   - `pkg/risk.BreakerState` 是进程内状态机，`CheckOpen` 能判「接管态是否 clear」
//     与「已登记的阈值有没有被观测值越过」，但**生产链从未 `Observe`** ——
//     阈值触发永远是 `not_evaluated`。
//   - 回测/研究侧本来就有权益曲线（`Tracker.RecordDailyValue` 与
//     `Tracker.GetTotalValue` 是同一个口径），所以这里可以真正把观测喂进去：
//     每个交易日一次 `Observe`，触发即落库（`quant.risk_breaker_state` +
//     只增事件表 `quant.risk_breaker_events`），不是只翻内存标志。
//   - **生产/实盘侧仍然缺权益曲线**（`LiveTrader` 路径没有成交回报流，
//     见台账 CORE-V2-W5-LIVE-FILL-FEED）：那边照旧登记为不可判，绝不用
//     点值/上次值/初始资金顶替一条曲线。本文件只解决回测侧。
//
// 口径（不许各自发挥）：
//   - 回撤的唯一公式是 `pkg/backtest/metrics.CalculateMaxDrawdown`（ADR-048 D1/D2）。
//     本文件每次观测都调它，**不**在这里维护峰值或另写一份回撤推导；该函数按
//     负数返回（0.3 = 跌 30% ⇒ 返回 -0.3），而 `risk.BreakerInput.Drawdown`
//     要的是正数跌幅，所以取反后推入。
//   - 日亏损按**相邻两日权益差**算（`(prev-curr)/prev`，仅当 prev > 0）。
//     首个交易日没有相邻两日，该维按 0 观测并在代码里注明「不可测」——
//     这不是「不启用」，也不是「没超限」；阈值本身的「未登记」由
//     `BreakerConfig.MissingThresholds()` 单独表达，两者不许混为一谈。
//   - 权益取当日已记录的组合总权益（`RecordDailyValue` 写进曲线的那一条），
//     与冷静期判据用的是同一个 `GetTotalValue` 口径。
//
// 作用域（为什么不是 account:default）：
//   `quant.risk_breaker_state` 的 `account:default` 是**实盘账户**的接管事实，
//   手工单闸门读的就是它。回测若写同一行，一次历史回撤就会把实盘锁住 ——
//   那是把回测的观测污染成生产事实。因此每个 run 用独立作用域
//   `backtest:<runID>`：重启/并发 run 都互不覆盖，触发仍完整落库、可审计。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"tellurion/pkg/risk"
)

// BreakerRunScopePrefix 是回测侧接管作用域的前缀（`backtest:<runID>`）。
//
// 显式前缀而不是复用 `risk.TakeoverScopeDefault`：两者是不同的事实域，
// 混写会让回测的回撤把实盘账户锁住。
const BreakerRunScopePrefix = "backtest:"

// breakerRunScope 由 run 身份派生接管作用域。
func breakerRunScope(runID string) string { return BreakerRunScopePrefix + runID }

// SetBreakerObserver 接线阈值熔断的观测生产者（装配期一次性）。
//
// 两条拒绝（都不许降级成「没有熔断」）：
//   - `store == nil`：触发必须落库。只在内存里把 `tripped` 翻成 true 的熔断，
//     重启即归零、事后无行可查 —— 那不是可审计的接管态。
//   - `cfg` 不可用（全未登记 / 显式 0 / 登记与关闭同时声明）：交给
//     `BreakerConfig.Validate`。**未登记 ≠ 关闭**：真要关某一维请用
//     `DisableMaxLoss` / `DisableDailyLoss`，装配层不能拿 0 或空配置冒充。
func (e *Engine) SetBreakerObserver(cfg risk.BreakerConfig, store risk.TakeoverStore) error {
	if e == nil {
		return fmt.Errorf("backtest: 引擎未装配")
	}
	if store == nil {
		return fmt.Errorf("backtest: 熔断接管存储为 nil —— 触发必须落库（quant.risk_breaker_state + 事件表），内存翻标志不算接管")
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("backtest: 熔断阈值不可用：%w", err)
	}
	e.mu.Lock()
	e.breakerCfg = &cfg
	e.breakerTakeoverStore = store
	e.mu.Unlock()
	return nil
}

// BreakerObserverConfig 返回已接线的熔断阈值声明（未接线时 ok=false）。
//
// 读面用途：装配日志 / 就绪态 / 测试自证「这条链到底有没有接上」。
func (e *Engine) BreakerObserverConfig() (risk.BreakerConfig, bool) {
	if e == nil {
		return risk.BreakerConfig{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.breakerCfg == nil || e.breakerTakeoverStore == nil {
		return risk.BreakerConfig{}, false
	}
	return *e.breakerCfg, true
}

// attachBreaker 为本 run 构造私有的熔断状态机并挂上持久化存储。
//
// 必须 per-run：`BreakerState` 的观测日期要求严格递增，挂在共享 Engine 上
// 会让并发 run 互相拒绝观测（同冷却状态机，见 run_context.go）。
//
// 这里失败 = run 失败（调用方直接上交错误）：已声明要熔断却构造不出来时，
// 唯一诚实的选择是别跑，而不是跑一份「看起来有熔断、实际没观测」的结果。
func (rc *runContext) attachBreaker(runID string) error {
	if rc == nil || rc.e == nil {
		return nil
	}
	rc.e.mu.RLock()
	cfg := rc.e.breakerCfg
	store := rc.e.breakerTakeoverStore
	rc.e.mu.RUnlock()
	if cfg == nil || store == nil {
		return nil // 本部署未接线：不观测（装配层已在启动日志里说明不可判）
	}

	runID = strings.TrimSpace(runID)
	if runID == "" {
		return fmt.Errorf("backtest: 熔断观测已装配但 run ID 为空 —— 无法派生 run 级作用域（拒绝退回 %s）",
			risk.TakeoverScopeDefault)
	}
	state, err := risk.NewBreakerState(*cfg)
	if err != nil {
		return fmt.Errorf("backtest: 本 run 的熔断状态机构造失败：%w", err)
	}
	scope := breakerRunScope(runID)
	if err := state.AttachTakeoverStore(store, scope); err != nil {
		return fmt.Errorf("backtest: 熔断接管存储挂载失败（scope=%s）：%w", scope, err)
	}
	rc.breaker = state

	logger := rc.e.logger.With().Str("breaker_scope", scope).Logger()
	// 未登记的维度必须点名：它既不是「未超限」，也不是「已关闭」。
	if missing := cfg.MissingThresholds(); len(missing) > 0 {
		logger.Warn().Strs("missing_thresholds", missing).
			Msg("阈值熔断不可判（这些维度未登记）—— 该维永不触发；观测仍逐日记录，但 pass 不代表判过")
	}
	if disabled := explicitlyDisabledDimensions(*cfg); len(disabled) > 0 {
		logger.Info().Strs("explicitly_disabled", disabled).
			Msg("阈值熔断：这些维度由装配方显式关闭（Disable*），不是「未登记」")
	}
	logger.Info().
		Bool("persisted", true).
		Msg("阈值熔断观测已接线（V-36）：每交易日喂一次 Observe，触发写入 quant.risk_breaker_state + quant.risk_breaker_events")
	return nil
}

// explicitlyDisabledDimensions 列出装配方显式关闭的维度（只用于日志区分三态）。
func explicitlyDisabledDimensions(cfg risk.BreakerConfig) []string {
	var out []string
	if cfg.DisableMaxLoss {
		out = append(out, "max_drawdown")
	}
	if cfg.DisableDailyLoss {
		out = append(out, "daily_loss")
	}
	return out
}

// observeBreaker 用当日已记录的权益曲线做一次熔断观测；触发时同步落库。
//
// 调用点只有一个：日循环里 `RecordDailyValue` 之后。**不在**强平重记之后再
// 观测一次 —— 那会让同一天出现两个观测点（`Observe` 要求日期严格递增），
// 而强平只是同一交易日收盘账的修正。
//
// 返回错误 = 本 run 失败。落库失败也不许吞：内存里已经进入接管态、库里却
// 没有行，重启后接管态丢失，正是本单要消灭的「有痕的缺口」。
func (rc *runContext) observeBreaker(ctx context.Context, state *BacktestState, date time.Time, logger zerolog.Logger) error {
	if rc == nil || rc.breaker == nil {
		return nil
	}
	values := state.Tracker.GetPortfolioValues()
	if len(values) == 0 {
		// 调用点在 RecordDailyValue 之后，空曲线不可达；真出现也不拿 0 顶替。
		return fmt.Errorf("backtest: 熔断观测时权益曲线为空（date=%s）—— 观测点无定义，不拿 0 顶替", date.Format("2006-01-02"))
	}
	last := values[len(values)-1]
	equity := last.TotalValue

	// 回撤：唯一口径是 metrics.CalculateMaxDrawdown（返回负数，取反成正数跌幅）。
	// 调用点放在 engine.go 的 breakerDrawdownOf：core 里允许 import
	// pkg/backtest/metrics 的文件面被 repoguard 冻结，本文件不在快照内。
	drawdown := breakerDrawdownOf(values)

	// 日亏损：相邻两日权益差。首个交易日没有「相邻两日」⇒ 该维不可测，
	// 按 0 观测并在日志说明 —— 这与「阈值未登记 / 显式关闭」是两件事。
	dailyLoss := 0.0
	switch {
	case len(values) < 2:
		logger.Debug().Time("date", date).
			Msg("熔断：首个交易日无相邻两日，日亏维不可测（按 0 观测；回撤维照常按 metrics 口径）")
	default:
		prev := values[len(values)-2].TotalValue
		if prev <= 0 {
			logger.Warn().Time("date", date).Float64("previous_equity", prev).
				Msg("熔断：前一日权益非正，日亏比例无定义（按 0 观测；回撤维仍按 metrics 口径判定）")
		} else if equity < prev {
			dailyLoss = (prev - equity) / prev
			if dailyLoss > 1 {
				dailyLoss = 1 // BreakerInput 的比率域是 [0,1]；负权益已由回撤/有效性另行处理
			}
		}
	}

	in := risk.BreakerInput{Date: date, Equity: equity, Drawdown: drawdown, DailyLoss: dailyLoss}
	if err := rc.breaker.ObserveContext(ctx, in); err != nil {
		return fmt.Errorf(
			"backtest: 熔断观测失败（date=%s equity=%.4f drawdown=%.6f daily_loss=%.6f）：%w —— 观测点未落地，本 run 不得继续",
			date.Format("2006-01-02"), equity, drawdown, dailyLoss, err)
	}
	if rc.breaker.Tripped() && !rc.breakerTripLogged {
		rc.breakerTripLogged = true
		logger.Error().
			Str("scope", rc.breaker.Takeover().Scope).
			Str("tripped_by", rc.breaker.TrippedBy()).
			Time("date", date).
			Float64("equity", equity).
			Float64("drawdown", drawdown).
			Float64("daily_loss", dailyLoss).
			Msg("阈值熔断已触发并落库（quant.risk_breaker_state + quant.risk_breaker_events）—— 接管是账户级事实，回测不自动解除")
	}
	return nil
}
