package event

// V-12.P4 / V-22.P5：撮合适配——成交判定只调用**唯一规则集**（ADR-044 D1/D2）。
//
// 三条纪律：
//   - 制度规则（涨跌停 / tick 取整 / 整手 / 参与率）只经 `pkg/tradingrule` 取，
//     本文件**不得**再写第二份判定逻辑——否则制度对拍（K2）永远对不齐；
//   - 成本（滑点 / 佣金）只经 `pkg/execution`（费用唯一实现，V-22.P3）；
//   - T+1 不在本层：它属于组合状态机（`pkg/backtest/tracker`），撮合层只决定
//     「这一根 bar 上这单能不能成交、成交多少」。
//
// 本文件是事件内核与日频引擎共享的成交判定入口；日频引擎的旧成交模型在 K3
// 权威切换前仍是生产权威（ADR-044 D6），本层**不接管**权威。

import (
	"fmt"
	"math"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"tellurion/pkg/domain"
	"tellurion/pkg/execution"
	"tellurion/pkg/tradingrule"
)

// FillConfig 是撮合层需要的制度参数与外部依赖。
//
// Names / PrevClose / TradeDays 都按标的取值：涨跌停档位依赖 ST 名称、板块
// （由 symbol 派生）与前一交易日收盘价；缺失即视为「无法判定涨跌停」，此时
// 只做 tick/整手/参与率，不臆造涨跌停。
type FillConfig struct {
	// PriceLimit 是涨跌停档位配置（默认取 contracts/engine 的立法默认值）。
	PriceLimit tradingrule.PriceLimitConfig
	// Names 是 symbol -> 股票简称（用于 ST 识别）。
	Names map[string]string
	// PrevClose 是 symbol -> 前一交易日收盘价（用于涨跌停价）。
	PrevClose map[string]float64
	// TradeDays 是 symbol -> 上市交易日数（用于新股档位）。
	TradeDays map[string]int
	// NewStockDays 是「上市多少个交易日内算新股」的窗口；<=0 时取
	// contracts 的立法默认值（60）。TradeDays 缺失时也用它当「成熟股」下限。
	NewStockDays int
	// AsOf 是当前交易日（用于 ST 分档）。
	AsOf time.Time
	// LiquidityFactor 是参与率上限（占当日成交量的比例）；<=0 时回升 0.1。
	LiquidityFactor float64
	// Cost 是执行成本核（滑点 + 佣金）；nil 时取默认配置。
	Cost *execution.CostModel
}

// Matcher 是事件内核的成交判定器。
type Matcher struct {
	cfg FillConfig
}

// NewMatcher 构造成交判定器并补全零值默认。
func NewMatcher(cfg FillConfig) *Matcher {
	if cfg.Cost == nil {
		cfg.Cost = execution.NewCostModel(domain.DefaultExecutionConfig())
	}
	if cfg.LiquidityFactor <= 0 {
		cfg.LiquidityFactor = 0.1
	}
	if cfg.PriceLimit == (tradingrule.PriceLimitConfig{}) {
		cfg.PriceLimit = tradingrule.DefaultPriceLimitConfig()
	}
	if cfg.NewStockDays <= 0 {
		cfg.NewStockDays = tradingrule.DefaultNewStockDays
	}
	return &Matcher{cfg: cfg}
}

// Fill 决定订单在 bar 上是否成交，返回成交事件与是否成交。
//
// 判定顺序（与制度一致）：
//  1. 标的/可交易性：不可交易（停牌/摘牌）不成交；
//  2. 涨跌停：买遇涨停、卖遇跌停不成交（有收盘价与昨收才判定）；
//  3. 整手：委托量先按板别归一；
//  4. 参与率：成交上限 = 当日成交量 × 参与率，向下取整到整股；
//  5. 成交价：参考收盘价 + 成本核滑点，按 tick 取整；
//  6. 费用：成本核佣金（印花税/过户费由组合状态机按完整口径补足）。
func (m *Matcher) Fill(order market.OrderEvent, bar market.MarketBar) (market.FillEvent, bool, error) {
	if order.Symbol() != bar.Symbol() {
		return market.FillEvent{}, false, fmt.Errorf("event: 订单标的 %q 与 bar 标的 %q 不一致", order.Symbol(), bar.Symbol())
	}

	// 1. 可交易性。
	if !bar.IsTradable() || !bar.TradingStatus().Tradable() {
		return market.FillEvent{}, false, nil
	}

	// 2. 涨跌停（仅在有昨收且能定位交易日时判定）。
	if prevClose, ok := m.cfg.PrevClose[order.Symbol()]; ok && prevClose > 0 {
		// 未知上市天数按「成熟股」处理：只有显式给出且确属新股时才套用新股档位，
		// 否则缺失的 TradeDays=0 会被误判成「上市 0 天的新股」而放宽到 20%。
		tradeDays := m.cfg.NewStockDays
		if v, ok := m.cfg.TradeDays[order.Symbol()]; ok {
			tradeDays = v
		}
		rate := tradingrule.ResolvePriceLimit(tradingrule.PriceLimitInput{
			Symbol:       order.Symbol(),
			Name:         m.cfg.Names[order.Symbol()],
			TradeDays:    tradeDays,
			NewStockDays: m.cfg.NewStockDays,
			AsOf:         m.cfg.AsOf,
		}, m.cfg.PriceLimit)
		upper, lower := tradingrule.LimitPrices(prevClose, rate)
		switch order.Side() {
		case cdom.DirectionLong:
			if bar.Close() >= upper {
				return market.FillEvent{}, false, nil // 涨停买不进
			}
		case cdom.DirectionShort, cdom.DirectionClose:
			if bar.Close() <= lower {
				return market.FillEvent{}, false, nil // 跌停卖不出
			}
		}
	}

	// 3. 整手归一（唯一实现在 pkg/risk，经 pkg/tradingrule 转发）。
	qty := tradingrule.NormalizeQuantity(order.Quantity(), order.Symbol())
	if qty <= 0 {
		return market.FillEvent{}, false, nil
	}

	// 4. 参与率截断：成交上限 = 当日成交量 × 参与率，向下取整到整股。
	if bar.Volume() > 0 {
		if cap := bar.Volume() * m.cfg.LiquidityFactor; qty > cap {
			qty = math.Floor(cap)
		}
	}
	if qty <= 0 {
		return market.FillEvent{}, false, nil
	}

	// 5. 成交价：参考收盘价 + 滑点，按 tick 取整。
	fillPrice := m.cfg.Cost.SlippagePrice(bar.Close(), order.Side(), qty, bar.Volume(), bar.High(), bar.Low())
	fillPrice = tradingrule.RoundToTick(fillPrice)
	if fillPrice <= 0 {
		return market.FillEvent{}, false, nil
	}

	// 6. 费用（执行佣金；非负）。
	fee := m.cfg.Cost.Commission(fillPrice * qty)

	fill, err := market.NewFillEvent(
		order.OrderID(), order.DecisionID(), order.Symbol(), order.Side(),
		qty, fillPrice, fee, bar.TimestampUTCms(), bar.VisibleAt(), order.Sequence(),
	)
	if err != nil {
		return market.FillEvent{}, false, err
	}
	return fill, true, nil
}
