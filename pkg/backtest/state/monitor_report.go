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
	Unavailable []string           `json:"unavailable,omitempty"`
}
