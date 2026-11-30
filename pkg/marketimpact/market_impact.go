// Package marketimpact — 平方根市场冲击模型。
//
// K5 切片 1：本包从 pkg/backtest/marketimpact **上提到顶层**（与 pkg/fees
// 平级）。归位理由：冲击是「执行/成本」子域的共享概念，不是回测的内部细节。
//
//   - K4 之前它只被 pkg/backtest/execution 的 "impact" 滑点分支消费，住在
//     backtest 下尚可自圆其说；
//   - K5 起 paper 侧（pkg/trading 的回放会话与撮合替身）也要用它，与回测**同构**地
//     给大单算冲击成本。若仍留在 pkg/backtest 下，paper 就要反向依赖回测，
//     依赖方向错乱（成本模型是两者的**共同前置**，不是回测的下游）。
//
// 先例是 pkg/fees：同为「被多个平级域共用的成本模型」，被
// backtest / live / portfolio / domain / ai 共用，故独立成顶层包。本包同理。
// 包名不变（marketimpact），仅 import path 从
// `.../pkg/backtest/marketimpact` 变为 `.../pkg/marketimpact`。
//
// ─── I-V22.P4（V2.0 W3）：缺失不再伪装成「零冲击」 ───────────────────
//
// 旧 API `CalculateImpact` 在 `adv <= 0`（流动性未知）时返回 0，而 0 会被
// 下游读成「没有冲击 = 这笔大单免费」。这与 ADR-048 D5 的「缺失不得伪装成
// 零」正面冲突，也是 E-V22-3 的失败条件（「缺失默认零冲击」）。
//
// 现在只有一种算法入口 `EstimateImpact`：拿不到流动性就返回
// `ErrLiquidityUnknown`，参数没校准就返回 `ErrParameterMissing`，
// **不再存在返回 0 表示缺失的路径**。调用方必须显式决定缺数据怎么办
// （见 `pkg/execution/cost.go` 的保守回退：退到 fixed haircut，而不是零）。
package marketimpact

import (
	"errors"
	"fmt"
	"math"
)

// 模型哨兵错误：调用方用 errors.Is 判定，不解析字符串。
var (
	// ErrLiquidityUnknown 表示 ADV 缺失/非正（无法算参与率）。
	ErrLiquidityUnknown = errors.New("marketimpact: 流动性未知（ADV ≤ 0 或非有限数），冲击不可判定")
	// ErrParameterMissing 表示模型参数未校准（Sigma ≤ 0 或参数非法）。
	ErrParameterMissing = errors.New("marketimpact: 模型参数缺失/非法（Sigma 必须 > 0 且有限），冲击不可判定")
	// ErrInvalidOrderQty 表示委托量非法（负数或非有限数）。
	ErrInvalidOrderQty = errors.New("marketimpact: 委托量非法")
	// ErrInvalidPrice 表示价格非法（负数或非有限数）。
	ErrInvalidPrice = errors.New("marketimpact: 价格非法")
)

// MarketImpactModel calculates volume-based slippage using the
// square-root impact model.
//
//	impact = sigma * sqrt(orderQty / ADV) * liquidityFactor
//
// where sigma is the daily volatility (e.g. 0.02 for 2%), ADV is the
// average daily volume of the instrument, and liquidityFactor is a
// tunable scaling constant (default 1.0).
type MarketImpactModel struct {
	Sigma           float64 // daily volatility (e.g. 0.02 for 2%)
	LiquidityFactor float64 // scaling factor (default 1.0)
}

// EstimateImpact 返回价格冲击（占价格的比率），拿不到输入就报错。
//
// 参数语义：
//   - orderQty == 0：没有委托就没有冲击，返回 (0, nil) —— 这是「真零」，
//     与「缺数据」是两件事；
//   - orderQty < 0 或非有限：`ErrInvalidOrderQty`；
//   - adv ≤ 0 或非有限：`ErrLiquidityUnknown`（**不返回 0**，这是设计点名的缺陷）；
//   - Sigma ≤ 0 / 非有限：`ErrParameterMissing`。
//
// **Sigma == 0 不是「零冲击」**（2026-12-01 收紧）：Sigma 是校准出来的日波动率，
// 0 只可能表示「没校准 / 配置没填」，而不是「这只票没有冲击」。把它当零处理会
// 系统性低估大单成本，且下游无法把「没校准」和「没成本」区分开 —— 与 V-34
// 「未知流动性不得返回零冲击」是同一个不变量。需要「不用冲击模型」的调用方
// 应该走 fixed 滑点（`pkg/execution/cost.go` 在模型拒绝时就是这样回退的），
// 而不是靠把 Sigma 填 0 让模型静默失效。
func (m *MarketImpactModel) EstimateImpact(orderQty, adv float64) (float64, error) {
	if math.IsNaN(orderQty) || math.IsInf(orderQty, 0) || orderQty < 0 {
		return 0, fmt.Errorf("%w: %v", ErrInvalidOrderQty, orderQty)
	}
	if math.IsNaN(adv) || math.IsInf(adv, 0) || adv <= 0 {
		return 0, fmt.Errorf("%w: ADV=%v", ErrLiquidityUnknown, adv)
	}
	if math.IsNaN(m.Sigma) || math.IsInf(m.Sigma, 0) || m.Sigma <= 0 {
		return 0, fmt.Errorf("%w: Sigma=%v（0 = 未校准，不是「零冲击」）", ErrParameterMissing, m.Sigma)
	}
	lf := m.LiquidityFactor
	if lf == 0 {
		lf = 1.0
	}
	if math.IsNaN(lf) || math.IsInf(lf, 0) || lf < 0 {
		return 0, fmt.Errorf("%w: LiquidityFactor=%v", ErrParameterMissing, lf)
	}
	if orderQty == 0 {
		return 0, nil
	}
	return m.Sigma * math.Sqrt(orderQty/adv) * lf, nil
}

// EstimateSlippageCost 返回绝对滑点成本（元）。
//
//	cost = impact * orderQty * price
func (m *MarketImpactModel) EstimateSlippageCost(orderQty, adv, price float64) (float64, error) {
	impact, err := m.EstimateImpact(orderQty, adv)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(price) || math.IsInf(price, 0) || price < 0 {
		return 0, fmt.Errorf("%w: price=%v", ErrInvalidPrice, price)
	}
	return impact * orderQty * price, nil
}
