package risk

// I-V38.P1（E-V38-1 的 core 腿）：必亏环境识别的**特征面**。
//
// 只做一件事：把行情与成本输入变成五个可判定的特征值 —— 波动 / 相关性 / 流动性 /
// 趋势 / 成本门槛。识别规则在 risk 服务（`I-V38.P2`），研究在 analytics（`I-V38.P3`）。
//
// 失败语义（设计 §V-38「特征缺失标不可用」）：任何一个特征算不出来就标
// `unavailable` 并写明原因，**不补 0、不沿用上一期、不用「看起来差不多」的代理值**。
// 原因很直接：0 波动会被读成「极安全」，0 相关性会被读成「充分分散」——那是把
// 数据缺口伪装成利好，比不给值危险得多。

import (
	"fmt"
	"math"
	"strconv"

	"github.com/ruoxizhnya/tellurion-kit/statistics"
)

import "tellurion/pkg/domain"

// 特征名（冻结顺序：审计与报告按这个顺序渲染，漂移即对不上）。
const (
	FailureFeatureVolatility  = "volatility"
	FailureFeatureCorrelation = "correlation"
	FailureFeatureLiquidity   = "liquidity"
	FailureFeatureTrend       = "trend"
	FailureFeatureCost        = "cost"
)

// 特征可用性词表。
const (
	FailureFeatureStatusOK          = "ok"
	FailureFeatureStatusUnavailable = "unavailable"
)

const (
	// MinFailureFeatureBars 是单只标的可算波动/趋势的最小 bar 数（20 个日收益）。
	MinFailureFeatureBars = 21
	// DefaultFailureLiquidityWindow 是流动性均值窗口（交易日）。
	DefaultFailureLiquidityWindow = 20
	// failureFeatureAnnualization 与 regime 的波动口径一致（√252 ≈ 16）。
	failureFeatureAnnualization = 16.0
)

// FailureFeatureValue 是一个特征的计算结果（含可用性）。
//
// Value 在 Status=unavailable 时**没有意义**（保持零值），消费方必须先看 Status。
type FailureFeatureValue struct {
	Name   string  `json:"name"`
	Status string  `json:"status"`
	Value  float64 `json:"value"`
	Reason string  `json:"reason,omitempty"`
}

// FailureFeatureInput 是特征计算的输入。
type FailureFeatureInput struct {
	// OHLCV 是多标的日线（同一 symbol 内按时间正序）。
	OHLCV []domain.OHLCV
	// CostBps 是单边综合成本（bps，含佣金与滑点）。nil = 未提供 ⇒ cost 标不可用。
	CostBps *float64
	// LiquidityWindow 是成交额均值窗口；0 取默认值。
	LiquidityWindow int
}

// FailureFeatureSet 是一次特征计算的完整结果。
type FailureFeatureSet struct {
	Features []FailureFeatureValue `json:"features"`
	Symbols  int                   `json:"symbols"`
	// Bars 是参与计算的标的中最短的 bar 数（读的人据此判断样本厚薄）。
	Bars int `json:"bars"`
}

// Available 报告是否五个特征全部可用。
func (s FailureFeatureSet) Available() bool {
	for _, feature := range s.Features {
		if feature.Status != FailureFeatureStatusOK {
			return false
		}
	}
	return len(s.Features) == 5
}

// Get 按名取特征（找不到返回 false）。
func (s FailureFeatureSet) Get(name string) (FailureFeatureValue, bool) {
	for _, feature := range s.Features {
		if feature.Name == name {
			return feature, true
		}
	}
	return FailureFeatureValue{}, false
}

// ExtractFailureFeatures 计算五个特征；算不出来的逐个标不可用（不补默认值）。
func ExtractFailureFeatures(in FailureFeatureInput) FailureFeatureSet {
	groups := groupClosesBySymbol(in.OHLCV)
	set := FailureFeatureSet{Symbols: len(groups), Features: make([]FailureFeatureValue, 0, 5)}
	if len(groups) > 0 {
		set.Bars = len(groups[0])
		for _, closes := range groups {
			if len(closes) < set.Bars {
				set.Bars = len(closes)
			}
		}
	}
	set.Features = append(set.Features,
		volatilityFeature(groups),
		correlationFeature(groups),
		liquidityFeature(in),
		trendFeature(groups),
		costFeature(in.CostBps),
	)
	return set
}

func volatilityFeature(groups [][]float64) FailureFeatureValue {
	feature := FailureFeatureValue{Name: FailureFeatureVolatility, Status: FailureFeatureStatusUnavailable}
	returns := pooledLogReturns(groups)
	if len(returns) < MinFailureFeatureBars-1 {
		feature.Reason = "样本不足：日收益 " + strconv.Itoa(len(returns)) + " 个，需要至少 " +
			strconv.Itoa(MinFailureFeatureBars-1) + " 个"
		return feature
	}
	feature.Status = FailureFeatureStatusOK
	feature.Value = statistics.SampleStdDev(returns) * failureFeatureAnnualization
	return feature
}

func correlationFeature(groups [][]float64) FailureFeatureValue {
	feature := FailureFeatureValue{Name: FailureFeatureCorrelation, Status: FailureFeatureStatusUnavailable}
	series := make([][]float64, 0, len(groups))
	for _, closes := range groups {
		returns := logReturns(closes)
		if len(returns) < MinFailureFeatureBars-1 {
			continue
		}
		series = append(series, returns)
	}
	if len(series) < 2 {
		feature.Reason = "可用标的 " + strconv.Itoa(len(series)) + " 只：横截面相关性至少要 2 只（单标的无从算相关）"
		return feature
	}
	// 按尾部对齐（同一天的最后 N 个收益）：各标的长度可能不同，头部对齐会拿不同日期配对。
	tail := len(series[0])
	for _, returns := range series {
		if len(returns) < tail {
			tail = len(returns)
		}
	}
	pairs := 0
	sum := 0.0
	for i := 0; i < len(series); i++ {
		for j := i + 1; j < len(series); j++ {
			x := series[i][len(series[i])-tail:]
			y := series[j][len(series[j])-tail:]
			correlation := statistics.Pearson(x, y)
			if math.IsNaN(correlation) || math.IsInf(correlation, 0) {
				feature.Reason = "至少一对标的的收益序列无波动，皮尔逊相关无定义"
				return feature
			}
			sum += correlation
			pairs++
		}
	}
	feature.Status = FailureFeatureStatusOK
	feature.Value = sum / float64(pairs)
	return feature
}

func liquidityFeature(in FailureFeatureInput) FailureFeatureValue {
	feature := FailureFeatureValue{Name: FailureFeatureLiquidity, Status: FailureFeatureStatusUnavailable}
	window := in.LiquidityWindow
	if window <= 0 {
		window = DefaultFailureLiquidityWindow
	}
	turnovers := make([]float64, 0, 8)
	undeterminedSymbols := 0
	bySymbol := make(map[string][]domain.OHLCV, 8)
	order := make([]string, 0, 8)
	for _, bar := range in.OHLCV {
		if _, ok := bySymbol[bar.Symbol]; !ok {
			order = append(order, bar.Symbol)
		}
		bySymbol[bar.Symbol] = append(bySymbol[bar.Symbol], bar)
	}
	for _, symbol := range order {
		bars := bySymbol[symbol]
		if len(bars) < 5 {
			continue
		}
		if len(bars) > window {
			bars = bars[len(bars)-window:]
		}
		sum := 0.0
		undetermined := false
		for _, bar := range bars {
			if bar.Turnover == nil {
				// 缺成交额 = **不可判**（`DATA-OHLCV-NULLABLE-FIELDS`）：这只票
				// 该窗口的流动性均值不能成立 —— 用 `close×volume` 近似或拿部分和
				// 除以整窗长度，都是在拿「不知道」算出一个偏小的确数。
				undetermined = true
				break
			}
			sum += *bar.Turnover
		}
		if undetermined {
			undeterminedSymbols++
			continue
		}
		mean := sum / float64(len(bars))
		if mean > 0 {
			turnovers = append(turnovers, mean)
		}
	}
	if undeterminedSymbols > 0 {
		// 两类「拿不到值」必须能分开：**未披露 = 不可判**，而均值 0 是确为零。
		// 混成一句「没有可用成交额」，事后就无法判断是不是数据缺失导致的降级。
		feature.Reason = fmt.Sprintf("%d 只票的成交额未披露（不可判），不产出流动性结论", undeterminedSymbols)
		return feature
	}
	if len(turnovers) == 0 {
		feature.Reason = "没有可用成交额（均值为 0 或不足 5 根 bar）"
		return feature
	}
	feature.Status = FailureFeatureStatusOK
	feature.Value = statistics.Median(turnovers)
	return feature
}

func trendFeature(groups [][]float64) FailureFeatureValue {
	feature := FailureFeatureValue{Name: FailureFeatureTrend, Status: FailureFeatureStatusUnavailable}
	slopes := make([]float64, 0, len(groups))
	for _, closes := range groups {
		if len(closes) < 5 {
			continue
		}
		average := statistics.Mean(closes)
		if !(average > 0) {
			continue
		}
		slopes = append(slopes, statistics.Slope(closes)/average)
	}
	if len(slopes) == 0 {
		feature.Reason = "样本不足：没有一只标的具备至少 5 根收盘价"
		return feature
	}
	feature.Status = FailureFeatureStatusOK
	feature.Value = statistics.Median(slopes)
	return feature
}

func costFeature(costBps *float64) FailureFeatureValue {
	feature := FailureFeatureValue{Name: FailureFeatureCost, Status: FailureFeatureStatusUnavailable}
	if costBps == nil {
		feature.Reason = "未提供单边成本（CostBps=nil）：不补 0（0 成本会被读成『免费交易』）"
		return feature
	}
	if *costBps < 0 || math.IsNaN(*costBps) || math.IsInf(*costBps, 0) {
		feature.Reason = "单边成本非法（负值或非有限）：" + strconv.FormatFloat(*costBps, 'f', 2, 64) + " bps"
		return feature
	}
	feature.Status = FailureFeatureStatusOK
	feature.Value = *costBps / 10000
	return feature
}

// pooledLogReturns 把各标的的日收益拼在一起（在**单只标的内部**算收益，
// 避免拼接处的价格跳变被当成一天 -50%）。
func pooledLogReturns(groups [][]float64) []float64 {
	out := make([]float64, 0, 256)
	for _, closes := range groups {
		out = append(out, logReturns(closes)...)
	}
	return out
}

func logReturns(closes []float64) []float64 {
	returns := make([]float64, 0, len(closes))
	for i := 1; i < len(closes); i++ {
		if closes[i-1] <= 0 || closes[i] <= 0 {
			continue
		}
		returns = append(returns, math.Log(closes[i]/closes[i-1]))
	}
	return returns
}
