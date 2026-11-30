// Package tradingrule 是 A 股撮合**制度规则集的唯一实现**（V2.0 V-22.P1 /
// I-V22.P1）。
//
// ─── 为什么要有这个包 ────────────────────────────────────────────────
//
// 设计 §1 V-22 取证：涨跌停、tick 取整、整手规则此前分散在三处——日频引擎
// 的撮合循环、`pkg/backtest/pricelimit.go`、`pkg/risk/lot.go` 各写一段。
// 「规则第二实现」正是制度对拍（K2）永远对不齐的根因：两条出数路径各按自己
// 的边界判，差异既可能是引擎错，也可能是规则漂移。
//
// 因此把**纯制度规则**（不含引擎状态、不含取数）收敛到一个叶子包：
//
//   - tick / 涨跌停 / ST 分档 / 新股 / 整手：本包；
//   - 板别分类与 ST 名称识别：复用 `pkg/marketdata`（叶子）；
//   - 整手归一 / 校验：复用 `pkg/risk`（叶子）。
//
// 依赖方向：`pkg/backtest` 与 `pkg/event` 都依赖本包，本包只依赖叶子包与
// `contracts/engine`（默认值）。**本包不得反向依赖任何引擎**，否则事件内核
// （权威）与日频引擎（reference）之间会出现环（ADR-044 D1/D2）。
package tradingrule

import (
	"math"
	"time"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
)

// TickSize 是 A 股股票的最小报价变动单位（元）。ita 显式常量化，
// 不再让各撮合点各自写 `*100` / `/100`（I-V22.P1「tick 取整显式化」）。
const TickSize = 0.01

// tickScale 是 tick 的倒数，仅用于取整运算。
const tickScale = 1.0 / TickSize

// RoundToTick 把价格按最小变动单位四舍五入（half away from zero）。
//
// A 股交易所发布的涨跌停价按分取整；未取整的边界与报价最多差半分，足以让
// 「恰好在涨跌停收盘」这一撮合判定翻转。价格恒为正，故 half-away-from-zero
// 与交易所口径一致。
func RoundToTick(price float64) float64 {
	return math.Round(price*tickScale) / tickScale
}

// STLimitChangeDate 是主板风险警示（ST/*ST）日涨跌幅由 ±5% 调为 ±10% 的
// 生效日（沪深北 2026-04 修订、2026-07-06 起施行）。比较按交易日进行。
var STLimitChangeDate = time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)

// 主板 ST 档位在 STLimitChangeDate 前后的取值。
const (
	// STLimitBeforeChange 是 2026-07-06 之前的主板 ST 档位。
	STLimitBeforeChange = 0.05
	// STLimitAfterChange 是 2026-07-06 起的主板 ST 档位。
	STLimitAfterChange = 0.10
)

// PriceLimitInput 是涨跌停判定所需的全部输入。
type PriceLimitInput struct {
	// Symbol 是规范 ts_code（"000001.SZ"），用于板别分类。
	Symbol string
	// Name 是股票简称，用于 ST 族识别（"*ST某某"）。
	Name string
	// TradeDays 是上市以来的交易日数（调用方估计），仅与 NewStockDays 比较。
	TradeDays int
	// NewStockDays 是「上市多少个交易日内算新股」的窗口；<=0 表示关闭新股档位。
	// 该维度在 contracts 里属于 TradingConfig 而不是 PriceLimitConfig，所以放在
	// 判定输入侧，涨跌停档位本身仍直接使用契约类型。
	NewStockDays int
	// AsOf 是被评估的交易日，驱动 ST 分档。零值按「所有已知规则变更之后」处理。
	AsOf time.Time
}

// PriceLimitConfig 直接复用 contracts/engine 的契约类型。
//
// 契约是唯一形状来源：本仓不得再定义一份同名结构（repoguard 的
// TestNoUnlistedShadowContractTypeDeclarations 正是挡「同名两份形状」）。
// 与涨跌停档位耦合的 `NewStockDays` 在契约里挂在 TradingConfig 上，故改由
// PriceLimitInput 承载（见上）。
type PriceLimitConfig = contracts.PriceLimitConfig

// DefaultNewStockDays 是 contracts 的新股窗口默认值（60 个交易日）。
const DefaultNewStockDays = contracts.DefaultNewStockDays

// ResolvePriceLimit 返回给定股票在给定交易日的日涨跌幅档位（0.10 = ±10%）。
//
// 优先级（与历史实现逐行一致，避免行为漂移）：
//  1. 新股优先于一切（含 ST）；
//  2. ST：由**板别**决定档位（主板按日分档；创业板/科创板保持板别 20%；
//     北交所保持 30%）；
//  3. 普通板别档位（创业板/科创板 20%、北交所 30%、其余 10%，经 marketdata）。
func ResolvePriceLimit(in PriceLimitInput, cfg PriceLimitConfig) float64 {
	// 1. 新股：保留历史（不精确）语义，仅钉住优先级。
	if in.NewStockDays > 0 && in.TradeDays < in.NewStockDays && cfg.New > 0 {
		return cfg.New
	}

	board := marketdata.ClassifySymbol(in.Symbol)
	boardLimit := board.DailyPriceLimit()

	// 2. ST。
	if IsRiskWarningName(in.Name) {
		switch board {
		case marketdata.BoardChiNext, marketdata.BoardSTAR:
			return boardLimit
		case marketdata.BoardBSE:
			return boardLimit
		default:
			before := cfg.STBefore
			if before <= 0 {
				before = STLimitBeforeChange
			}
			after := cfg.ST
			if after <= 0 {
				after = STLimitAfterChange
			}
			if !in.AsOf.IsZero() && in.AsOf.Before(STLimitChangeDate) {
				return before
			}
			return after
		}
	}

	// 3. 普通板别档位。
	if board == marketdata.BoardUnknown && cfg.Normal > 0 {
		return cfg.Normal
	}
	return boardLimit
}

// LimitPrices 返回按 tick 取整后的涨停价与跌停价。
func LimitPrices(prevClose, rate float64) (upper, lower float64) {
	return RoundToTick(prevClose * (1 + rate)), RoundToTick(prevClose * (1 - rate))
}

// IsRiskWarningName 报告股票简称是否带 ST 族（风险警示）前缀。
//
// 实现只有一份，在 pkg/marketdata（叶子）；本函数只做转发，让规则集自成一体，
// 调用方不必同时知道 marketdata 的存在。
func IsRiskWarningName(name string) bool {
	return marketdata.IsRiskWarningName(name)
}

// NormalizeQuantity 把目标股数归一到该板别交易所接受的申报数量。
// 实现只有一份，在 pkg/risk（叶子）。
func NormalizeQuantity(shares float64, symbol string) float64 {
	return risk.NormalizeOrderQuantity(shares, symbol)
}

// ValidateQuantity 校验股数是否是交易所接受的申报数量。
func ValidateQuantity(shares float64, symbol string, isSell bool) error {
	return risk.ValidateOrderQuantity(shares, symbol, isSell)
}

// DefaultPriceLimitConfig 返回 contracts/engine 的默认涨跌停配置。
//
// 供事件内核在没有显式 TradingConfig 时取「立法默认值」，而不是散落的
// 字面量——默认值真相在 contracts/engine。
func DefaultPriceLimitConfig() PriceLimitConfig {
	return PriceLimitConfig{
		Normal:   contracts.DefaultPriceLimitNormal,
		ST:       contracts.DefaultPriceLimitST,
		STBefore: contracts.DefaultPriceLimitSTBefore,
		New:      contracts.DefaultPriceLimitNew,
	}
}
