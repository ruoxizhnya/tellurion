package wiring

// V-36：把风控快照的 `parameter_bounds`（熔断阈值）接到回测引擎的
// **权益观测生产者**上。
//
// 为什么装配层做这件事：阈值是风控口径（`risk.Policy.ParameterBounds`，
// 指针三态：nil = 未登记、非 nil = 生效、显式 0 非法），而 `pkg/backtest`
// 不认识风控快照、也不认识 pgxpool。本文件是唯一的翻译层：阈值 → BreakerConfig，
// Postgres → risk.TakeoverStore。
//
// 三种装配结局，必须分得开（不许用「不注入」冒充「判过了」）：
//   - 两维都登记 ⇒ 注入观察者：每个交易日喂一次 Observe，触发落库；
//   - 部分登记 ⇒ 仍然注入（已登记那维照判），未登记维在启动日志与 run 日志里
//     点名「不可判」——它永不触发，也不等于「未超限」；
//   - 全未登记 / 未下发 parameter_bounds ⇒ **不注入**并 Warn「阈值熔断不可判」。
//     这不是「关闭熔断」，是「这道门今天没有判据」，读面必须看得到。
//
// `consecutive_loss_limit` 今天在回测侧没有判据实现：只有它被下发时点名，
// 不拿别的维度替代，也不静默忽略。

import (
	"fmt"

	"github.com/rs/zerolog"
	"tellurion/pkg/backtest"
	"tellurion/pkg/risk"
	"tellurion/pkg/storage"
)

func AttachBreakerObserver(engine *backtest.Engine, policy risk.Policy, store *storage.PostgresStore, logger zerolog.Logger) error {
	if engine == nil {
		return fmt.Errorf("analysis wiring: 熔断观测接线时引擎为 nil")
	}
	if store == nil {
		return fmt.Errorf("analysis wiring: 熔断观测需要落库端口，store 为 nil —— 拒绝装配一个「触发只翻内存标志」的熔断")
	}
	pb := policy.ParameterBounds
	if pb == nil {
		logger.Warn().
			Msg("阈值熔断不可判：本次风控策略没有下发 parameter_bounds —— 不注入权益观测生产者（这不是「未超限」，也不是「已关闭」）")
		return nil
	}

	cfg := risk.BreakerConfig{
		MaxDrawdown:    pb.MaxDrawdownLimit,
		DailyLossLimit: pb.DailyLossLimit,
	}
	if cfg.MaxDrawdown == nil && cfg.DailyLossLimit == nil {
		logger.Warn().
			Strs("missing_thresholds", pb.MissingCircuitThresholds()).
			Msg("阈值熔断不可判：parameter_bounds 已下发但两个可判维度都未登记 —— 不注入观察者（未登记 ≠ 关闭）")
		return nil
	}
	if pb.ConsecutiveLossLimit != nil {
		logger.Warn().Int("consecutive_loss_limit", *pb.ConsecutiveLossLimit).
			Msg("consecutive_loss_limit 已下发，但回测侧没有该判据实现 —— 本维不参与判定（点名，不静默忽略，也不拿别的维度替代）")
	}
	if missing := cfg.MissingThresholds(); len(missing) > 0 {
		logger.Warn().Strs("missing_thresholds", missing).
			Msg("阈值熔断部分不可判：这些维度未登记 ⇒ 永不触发；run 日志会逐 run 重申")
	}

	if err := engine.SetBreakerObserver(cfg, NewBreakerTakeoverStore(store)); err != nil {
		return fmt.Errorf("analysis wiring: 熔断观测接线失败（阈值已登记，装配不得降级）: %w", err)
	}

	ev := logger.Info().
		Bool("persisted", true).
		Str("state_table", "quant.risk_breaker_state").
		Str("event_table", "quant.risk_breaker_events").
		Str("scope", "backtest:<run_id>").
		Str("drawdown_basis", "metrics.CalculateMaxDrawdown").
		Str("daily_loss_basis", "相邻两日权益差").
		Str("mounted_by", "backtest engine")
	if cfg.MaxDrawdown != nil {
		ev = ev.Float64("max_drawdown", *cfg.MaxDrawdown)
	}
	if cfg.DailyLossLimit != nil {
		ev = ev.Float64("daily_loss_limit", *cfg.DailyLossLimit)
	}
	ev.Msg("阈值熔断已接入回测引擎（V-36）：每交易日喂一次 Observe，触发落库（实盘侧仍缺权益曲线，另见台账）")
	return nil
}
