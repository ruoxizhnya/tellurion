package wiring

// V-35.P3 换手记账的**成交侧装配**（E-V35-4）：把回测/研究路径的真实成交
// 记进换手日账，让 `SUM(fills.notional)`（= 当日已用）从真实成交累计而来。
//
// 为什么只在回测/研究路径上：实盘侧没有成交回报流（`XTPTrader.QueryFills`
// 是恒失败桩、broker 装配的是 Mock），那里没有「真实成交」可记。本装配
// **不造数据源、不拿合成成交凑数** —— 实盘缺口仍挂在
// `CORE-V2-W5-LIVE-FILL-FEED`，不因这条接线而关闭。
//
// 三个口径（与 pkg/turnover 的契约一致，不在装配层另立一套）：
//   - 账户作用域由引擎按 run 派生（`backtest:<runID>`），这里**不读**
//     `risk.turnover.account_id`：研究成交记进实盘账户日账，会让实盘换手门
//     按回测的成交额放行/拒绝真实订单。
//   - 当日比例取部署事实 `risk.turnover.daily_fraction`，账本契约要求 (0,1]。
//     未配置 ⇒ 不接线并 Warn（没有当日额度口径就不开日账；未配置 ≠ 无约束，
//     更不等于可以拿一个猜出来的比例开账）；已配置但非法 ⇒ 装配期直接失败。
//   - 账本 = `storage.PostgresTurnoverLedger`（`quant.turnover_budget_days` /
//     `quant.turnover_budget_fills`）。没有库就拒绝接线：内存里自己累加的
//     换手不是「当日已用」。

import (
	"fmt"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"tellurion/pkg/backtest"
	"tellurion/pkg/storage"
)

// 换手日账的配置键（部署事实，与手工单闸门的读面共用同一个键）。
const (
	turnoverDailyFractionKey = "risk.turnover.daily_fraction"
	turnoverBacktestOpenedBy = "analysis-service:backtest-run"
)

// AttachTurnoverRecorder 把换手记账接到回测引擎上（主引擎与 walk-forward
// 窗口引擎共用这一条装配）。
//
// 返回值只表达**装配失败**（配置非法 / 缺端口）；「未配置」是显式的不接线，
// 不是错误 —— 调用方据此区分「没开」与「开了但坏了」。
func AttachTurnoverRecorder(engine *backtest.Engine, v *viper.Viper, store *storage.PostgresStore, logger zerolog.Logger) error {
	if engine == nil {
		return fmt.Errorf("analysis wiring: 换手记账接线时引擎为 nil")
	}
	if v == nil {
		return fmt.Errorf("analysis wiring: 换手记账接线时配置为 nil（读不到 %s）", turnoverDailyFractionKey)
	}
	if store == nil {
		return fmt.Errorf("analysis wiring: 换手记账需要账本落库端口，store 为 nil —— 拒绝装配一个只在内存里累计的换手")
	}

	if !v.IsSet(turnoverDailyFractionKey) {
		logger.Warn().
			Str("config_key", turnoverDailyFractionKey).
			Msg("换手记账不接线：未配置当日换手比例 —— 没有当日额度口径就不开日账、也不记成交（未配置 ≠ 无约束）")
		return nil
	}
	fraction := v.GetFloat64(turnoverDailyFractionKey)
	if !(fraction > 0 && fraction <= 1) {
		return fmt.Errorf("analysis wiring: %s 必须落在 (0,1]，得到 %v —— 配置非法直接拒绝启动（不静默截断）",
			turnoverDailyFractionKey, fraction)
	}

	if err := engine.SetTurnoverRecorder(storage.NewPostgresTurnoverLedger(store), backtest.TurnoverRecorderConfig{
		DailyFraction: fraction,
		OpenedBy:      turnoverBacktestOpenedBy,
	}); err != nil {
		return fmt.Errorf("analysis wiring: 换手记账接线失败: %w", err)
	}

	logger.Info().
		Str("account_scope", backtest.TurnoverRunAccountPrefix+"<run_id>").
		Float64("daily_fraction", fraction).
		Str("tables", "quant.turnover_budget_days / quant.turnover_budget_fills").
		Str("opened_by", turnoverBacktestOpenedBy).
		Msg("换手记账已接入回测引擎：每交易日开账、每笔真实成交记 SUM(notional)；实盘侧仍缺成交回报流（CORE-V2-W5-LIVE-FILL-FEED）")
	return nil
}
