package backtest

// A-share daily price-limit resolution — 委托给唯一实现（V-22.P1 / ADR-044 D1）。
//
// 历史沿革：AUD-07（ODR-065 H2）+ AUD-08（ODR-065 H3/H4）修好了三处缺陷——
// 无板别维度、ST 用 name[:2] 永远匹配不到 3~4 字前缀、涨跌停价未按分取整。
// 修好之后，涨跌停判定仍只服务日频引擎这一条路径。
//
// V2.0 W2 起，制度规则集的**唯一实现**收敛到叶子包 `pkg/tradingrule`：
// 事件内核（`pkg/event`，权威）与日频引擎（reference）都调用它，避免「规则
// 第二实现」让制度对拍（K2）永远对不齐。本文件只保留 `pkg/backtest` 既有的
// 导出面与类型，内部全部转发到叶子包，保证历史调用点与既有测试零改动。
//
// 依赖纪律：本文件不得再内联任何规则逻辑；改规则只改 `pkg/tradingrule`。

import (
	"time"

	"tellurion/pkg/tradingrule"
)

// stLimitChangeDate / stLimitBeforeChange / stLimitAfterChange 保留为转发别名：
// 既有包内测试（pricelimit_test.go）与潜在的历史引用仍按这几个名字取档。
var stLimitChangeDate = tradingrule.STLimitChangeDate

const (
	stLimitBeforeChange = tradingrule.STLimitBeforeChange
	stLimitAfterChange  = tradingrule.STLimitAfterChange
)

// PriceLimitInput carries everything the limit decision depends on.
//
// Kept as a struct rather than a long parameter list so that adding a
// dimension later does not churn every call site.
type PriceLimitInput struct {
	Symbol    string
	Name      string
	TradeDays int
	AsOf      time.Time
}

// PriceLimitConfigValues is the subset of the engine's TradingConfig
// that resolvePriceLimit needs.
type PriceLimitConfigValues struct {
	Normal       float64
	ST           float64
	STBefore     float64
	New          float64
	NewStockDays int
}

// toRule 映射到叶子包的配置形状（涨跌停档位直接用 contracts 契约类型；
// `NewStockDays` 在契约里挂 TradingConfig，故随判定输入一起传）。
func (cfg PriceLimitConfigValues) toRule() tradingrule.PriceLimitConfig {
	return tradingrule.PriceLimitConfig{
		Normal:   cfg.Normal,
		ST:       cfg.ST,
		STBefore: cfg.STBefore,
		New:      cfg.New,
	}
}

// resolvePriceLimit returns the daily price-limit fraction for the given
// stock on the given day. 唯一实现在 pkg/tradingrule.ResolvePriceLimit。
func resolvePriceLimit(in PriceLimitInput, cfg PriceLimitConfigValues) float64 {
	return tradingrule.ResolvePriceLimit(tradingrule.PriceLimitInput{
		Symbol:       in.Symbol,
		Name:         in.Name,
		TradeDays:    in.TradeDays,
		NewStockDays: cfg.NewStockDays,
		AsOf:         in.AsOf,
	}, cfg.toRule())
}

// IsRiskWarningName reports whether a stock's display name carries a
// risk-warning (ST-family) prefix. 唯一实现在 pkg/marketdata（经叶子包转发）。
func IsRiskWarningName(name string) bool {
	return tradingrule.IsRiskWarningName(name)
}

// roundToCent rounds a price to the nearest 0.01 CNY tick. 唯一实现在
// pkg/tradingrule.RoundToTick。
func roundToCent(price float64) float64 {
	return tradingrule.RoundToTick(price)
}

// LimitPrices computes the rounded upper and lower limit prices for a
// previous close and a rate. 唯一实现在 pkg/tradingrule.LimitPrices。
func LimitPrices(prevClose, rate float64) (upper, lower float64) {
	return tradingrule.LimitPrices(prevClose, rate)
}
