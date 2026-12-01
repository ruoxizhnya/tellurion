package state

import "time"

// CORE-V2-P2A-A-MONITOR-SKELETON（ODR-076 D3）：run 收尾的监控结论载体。
//
// 为什么放在 state 包而不是 contracts：`BacktestResponse` 是跨仓冻结契约
// （字段集改了要过 parity），监控结论属于**运行时观测**，不该挤进结果 DTO。
// 这里只新增 memory 态字段 + 一个独立读面，契约零改动、数据库零新增列。
const (
	// MonitorStatusOK 表示 regime 与 drift 都算出来了，且没有触发阈值。
	MonitorStatusOK = "ok"
	// MonitorStatusDegraded 表示监控算完了，但结论是不利的（漂移 / 指标越界）。
	MonitorStatusDegraded = "degraded"
	// MonitorStatusUnavailable 表示**没算出来**（组件缺失 / 计算失败 / 样本不足）。
	// 它不是「健康」的同义词，读面必须连同 Unavailable 原因一起暴露。
	MonitorStatusUnavailable = "monitor_unavailable"
)

// RegimeObservation 是日循环里的一次 regime 判定（每天一条）。
//
// Fallback=true 表示当天检测失败、引擎用了默认值（sideways/medium）——
// 这个标记必须带出来：否则「一整年都是 sideways」看不出是市场如此还是
// 检测一直失败。
type RegimeObservation struct {
	Date       time.Time
	Trend      string
	Volatility string
	Sentiment  float64
	Fallback   bool
	// MeanReversion 是当日 OU 均值回归估计的可用性快照（V-06.P3/P5）。
	//
	// 为什么逐日留：估计不可用是「没估出来」，不是「参数为 0」。只留 Trend 的话，
	// 一整年的侧向行情分不清是市场如此、检测失败、还是估计一直没通过诊断。
	MeanReversion MeanReversionObservation
}

// MeanReversionObservation 是 OU 估计在某一日的可用性快照（只留读面要的字段）。
//
// 与 `pkg/risk.MeanReversionEstimate` 同口径但不引用它：state 包是纯读面载荷，
// 不把风控包的类型带进状态层（避免读面被估算实现的字段变更牵着走）。
type MeanReversionObservation struct {
	Status           string   `json:"status"`
	Reasons          []string `json:"reasons,omitempty"`
	Window           int      `json:"window"`
	Dt               float64  `json:"dt"`
	SymbolsEvaluated int      `json:"symbols_evaluated"`
	SymbolsUsable    int      `json:"symbols_usable"`
	MeanReversion    float64  `json:"mean_reversion"`
	HalfLifeDays     float64  `json:"half_life_days"`
	Filtered         bool     `json:"filtered"`
}

// 过程估计汇总的三态（与 `pkg/risk.RegimeEstimate*` 逐字同值，由
// `pkg/backtest` 的用例钉住一致）。
const (
	// ProcessStatusOK 表示至少有一天给出了通过诊断的估计。
	ProcessStatusOK = "ok"
	// ProcessStatusUnavailable 表示接了估计但没有任何一天可用。
	ProcessStatusUnavailable = "unavailable"
	// ProcessStatusNotRecorded 表示整段 run 没有任何日观测携带估计状态
	// （未接线 / 读面夹具）。它与 unavailable 分开：前者是「没接」，
	// 后者是「接了没估出来」，读面的处置不同。
	ProcessStatusNotRecorded = "not_recorded"
)

// ProcessEstimateSummary 是一次 run 的随机过程估计汇总（V-06.P3/P4 的读面）。
// DaysAvailable/DaysUnavailable 分开计：只报中位数会把「250 天里只有 3 天估出来」
// 伪装成「估得挺好」。Provenance 是版本/窗口/参数的身份串，构造失败时
// ProvenanceError 非空且 Status 必为 unavailable —— 「跑完了但不知道用哪版估计器」
// 不是可接受的 provenance（V-06.P4）。
type ProcessEstimateSummary struct {
	Status          string   `json:"status"`
	DaysAvailable   int      `json:"days_available"`
	DaysUnavailable int      `json:"days_unavailable"`
	FilteredDays    int      `json:"filtered_days"`
	MeanReversion   float64  `json:"mean_reversion"`
	HalfLifeDays    float64  `json:"half_life_days"`
	Provenance      string   `json:"provenance,omitempty"`
	ProvenanceError string   `json:"provenance_error,omitempty"`
	LastReasons     []string `json:"last_reasons,omitempty"`
}

// RegimeSummary 是 run 级 regime 分布。
type RegimeSummary struct {
	Observations       int            `json:"observations"`
	Fallbacks          int            `json:"fallbacks"`
	TrendCounts        map[string]int `json:"trend_counts"`
	VolatilityCounts   map[string]int `json:"volatility_counts"`
	DominantTrend      string         `json:"dominant_trend,omitempty"`
	DominantVolatility string         `json:"dominant_volatility,omitempty"`
	FirstDate          string         `json:"first_date,omitempty"`
	LastDate           string         `json:"last_date,omitempty"`
}

// DriftSummary 是一次两窗对拍的结论。
//
// Available=false 表示检测器没跑成（未装配 / 报错），此时 Detected 恒 false：
// 「没测」与「测了没漂移」是两种状态，读面不许把它们混成一个 false。
type DriftSummary struct {
	Available bool    `json:"available"`
	Detected  bool    `json:"detected"`
	DriftType string  `json:"drift_type,omitempty"`
	Severity  string  `json:"severity,omitempty"`
	Statistic float64 `json:"statistic"`
	Message   string  `json:"message,omitempty"`
}

// PerformanceSummary 是 run 级滚动指标（与 monitor 包的阈值口径一致）。
type PerformanceSummary struct {
	Observations      int     `json:"observations"`
	RollingSharpe     float64 `json:"rolling_sharpe"`
	MaxDrawdown       float64 `json:"max_drawdown"`
	WinRate           float64 `json:"win_rate"`
	ConsecutiveLosses int     `json:"consecutive_losses"`
}

// RunMonitorReport 是一次 run 的监控结论（P2a-a 的读面载荷）。
//
// Status 三态见上方常量；Unavailable 非空时 Status 必为
// MonitorStatusUnavailable —— 读面据此区分「健康」与「没算出来」。
type RunMonitorReport struct {
	Status      string             `json:"status"`
	ComputedAt  time.Time          `json:"computed_at"`
	Regime      RegimeSummary      `json:"regime"`
	Drift       DriftSummary       `json:"drift"`
	Performance PerformanceSummary `json:"performance"`
	// Process 是 OU 估计的 run 级汇总（V-06.P3/P4）。零值 = 本 run 的日循环
	// 没有产生任何估计观测，读面据此报 unavailable，而不是「估计很好」。
	Process     ProcessEstimateSummary `json:"process"`
	Unavailable []string               `json:"unavailable,omitempty"`
}
