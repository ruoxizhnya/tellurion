package ledger

// I-V17.P3（E-V17-2）：逐笔滑点分解（ADR-048 D4 把这件事归 core 权威账本）。
//
// 分解回答的是「这 12 个 bp 里，多少是等出来的、多少是冲击、多少是费用、
// 多少说不清」：
//
//	total     = 成交价相对**决策时点 arrival_price** 的滑点（按方向取号，正=成本）
//	timing    = arrival → benchmark 的价漂（延迟成本：决策到成交之间市场自己走了多少）
//	impact    = 模型预测冲击（来自 pkg/marketimpact 的校准参数，bps 直给）
//	residual  = total - timing - impact（说不清的部分；也包含模型高估/低估）
//	fee       = 费用 / 成交额（独立成本项，不参与价格滑点相加）
//
// 两条失败语义（ADR-048 D5 / 设计 §1 V-17）：
//   - `arrival_price` 未覆盖 → **整条分解不可判定**（它是分母，缺了什么都算不出来）；
//   - benchmark 或模型冲击缺失 → 对应分项与残差标「不可判定」，
//     但 total 与 fee 仍如实给出 —— 不能因为一项缺失就把整条记录丢掉。
//
// 聚合与报告（按标的/时段/算法/规模）归 analytics 仓的 TCA（V-37）；core 只出
// 逐笔分解与可对账的账本，不在这里做图表。

import (
	"fmt"
	"math"
	"strings"
)

// SlippageRequest 是一次逐笔滑点分解的输入。
type SlippageRequest struct {
	// Side 是成交方向。
	Side Side
	// Quantity 是成交数量（股）。
	Quantity float64
	// Arrival 是决策时点价格（必填；未覆盖则整条不可判定）。
	Arrival PriceObservation
	// FillPrice 是实际成交价。
	FillPrice float64
	// Benchmark 是延迟基准价（如决策日 VWAP / 收盘）。未覆盖时 timing 不可判定。
	Benchmark PriceObservation
	// ModeledImpactBps 是模型预测的冲击（bps，正值=成本）。未覆盖时 impact 不可判定。
	ModeledImpactBps PriceObservation
	// Fee 是这笔成交的总费用（佣金 + 过户费 + 印花税）。
	Fee float64
}

// SlippageDecomposition 是一条成交的分解结果。
type SlippageDecomposition struct {
	// ArrivalPrice 是分解基准价（留档：没有它，这些 bps 无法复核）。
	ArrivalPrice float64 `json:"arrival_price"`
	// TotalBps 是实际滑点（方向取号，正=成本）。
	TotalBps float64 `json:"total_bps"`
	// FeeBps 是费用占成交额的 bps。
	FeeBps float64 `json:"fee_bps"`
	// TimingBps 是延迟成本；TimingKnown=false 时该值无意义。
	TimingBps float64 `json:"timing_bps"`
	// ImpactBps 是模型预测冲击；ImpactKnown=false 时该值无意义。
	ImpactBps float64 `json:"impact_bps"`
	// ResidualBps 是残差；ResidualKnown=false 时该值无意义。
	ResidualBps float64 `json:"residual_bps"`
	// TimingKnown / ImpactKnown / ResidualKnown 是「这一项算得出来吗」的显式回答。
	TimingKnown   bool `json:"timing_known"`
	ImpactKnown   bool `json:"impact_known"`
	ResidualKnown bool `json:"residual_known"`
	// Undetermined 列出不可判定的分项名（空 = 全部分项可判定）。
	Undetermined []string `json:"undetermined,omitempty"`
}

// DecomposeSlippage 计算一条成交的滑点分解。
//
// `arrival_price` 未覆盖时返回 `ErrArrivalUncovered`（不是返回一堆 0）：
// 用 0 当 arrival 会让 total 变成 +Inf 或 0，两种都是错答案。
func DecomposeSlippage(req SlippageRequest) (SlippageDecomposition, error) {
	if !req.Side.Valid() {
		return SlippageDecomposition{}, fmt.Errorf("%w: 方向 %q 不在词表内", ErrEntryInvalid, req.Side)
	}
	if !(req.Quantity > 0) || math.IsNaN(req.Quantity) || math.IsInf(req.Quantity, 0) {
		return SlippageDecomposition{}, fmt.Errorf("%w: 数量必须 > 0（当前 %v）", ErrEntryInvalid, req.Quantity)
	}
	if !(req.FillPrice > 0) || math.IsNaN(req.FillPrice) || math.IsInf(req.FillPrice, 0) {
		return SlippageDecomposition{}, fmt.Errorf("%w: 成交价必须 > 0（当前 %v）", ErrEntryInvalid, req.FillPrice)
	}
	if req.Fee < 0 || math.IsNaN(req.Fee) || math.IsInf(req.Fee, 0) {
		return SlippageDecomposition{}, fmt.Errorf("%w: 费用必须 ≥ 0（当前 %v）", ErrEntryInvalid, req.Fee)
	}
	if err := req.Arrival.Validate(); err != nil {
		return SlippageDecomposition{}, fmt.Errorf("%w: arrival_price: %v", ErrArrivalUncovered, err)
	}
	if !req.Arrival.Known() {
		return SlippageDecomposition{}, fmt.Errorf("%w: 原因=%s", ErrArrivalUncovered, req.Arrival.Reason)
	}
	if err := req.Benchmark.Validate(); err != nil {
		return SlippageDecomposition{}, fmt.Errorf("%w: benchmark: %v", ErrEntryInvalid, err)
	}
	if err := req.ModeledImpactBps.Validate(); err != nil {
		return SlippageDecomposition{}, fmt.Errorf("%w: modeled_impact_bps: %v", ErrEntryInvalid, err)
	}

	arrival := req.Arrival.Value
	side := req.Side.sign()
	out := SlippageDecomposition{
		ArrivalPrice: arrival,
		TotalBps:     side * (req.FillPrice - arrival) / arrival * bpsPerUnit,
		FeeBps:       req.Fee / (req.FillPrice * req.Quantity) * bpsPerUnit,
	}
	if req.Benchmark.Known() {
		out.TimingKnown = true
		out.TimingBps = side * (req.Benchmark.Value - arrival) / arrival * bpsPerUnit
	} else {
		out.Undetermined = append(out.Undetermined, "timing")
	}
	if req.ModeledImpactBps.Known() {
		out.ImpactKnown = true
		out.ImpactBps = req.ModeledImpactBps.Value
	} else {
		out.Undetermined = append(out.Undetermined, "impact")
	}
	if out.TimingKnown && out.ImpactKnown {
		out.ResidualKnown = true
		out.ResidualBps = out.TotalBps - out.TimingBps - out.ImpactBps
		if len(out.Undetermined) == 0 {
			out.Undetermined = nil
		}
	} else {
		out.Undetermined = append(out.Undetermined, "residual")
	}
	return out, nil
}

// UndeterminedReason 把不可判定分项拼成可读原因（报告与告警用）。
func (d SlippageDecomposition) UndeterminedReason() string {
	if len(d.Undetermined) == 0 {
		return ""
	}
	return "不可判定分项：" + strings.Join(d.Undetermined, "/")
}

// bpsPerUnit 是「比率 → 基点」的换算系数（1 = 10000 bps）。
const bpsPerUnit = 10000.0
