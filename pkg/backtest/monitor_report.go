package backtest

import (
	"math"
	"strconv"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/canonical"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-kit/statistics"

	st "tellurion/pkg/backtest/state"
	"tellurion/pkg/strategy/monitor"
)

// driftEvidenceDomain 是漂移证据内容指纹的域标签（逐字节冻结：换标签 = 换 hash 语义）。
const driftEvidenceDomain = "tellurion.monitor.drift_evidence/v1"

// CORE-V2-P2A-A-MONITOR-SKELETON（ODR-076 D3）：run 收尾的监控汇总。
//
// 调用点定死在 run 收尾（`runBacktestInternal` 的日循环之后、返回前）：
// 日循环里已经有 regime 判定（`engine.go:1289`），指标与漂移只有拿**整条**
// 权益曲线才算得出来，放在收尾是唯一不重复计算的时点。
//
// **失败口径**：任何一环没算出来都进 `Unavailable`，顶层状态随即变成
// `monitor_unavailable`。绝不回落成「一切正常」的空对象 —— 那会把
// 「没测」冒充成「测了没事」，正是 §6 P2a ③ 要堵的静默。

// monitorAnnualization 与 monitor 包的 TradingDaysPerYear 同值；
// 这里单独写常量是为了避免在每次调用里再取一次包级变量（两个值由
// pkg/strategy/monitor 的用例钉住一致）。
const monitorAnnualization = 252.0

// buildRunMonitorReport 汇总一次 run 的 regime 分布、漂移结论与滚动指标。
//
// detector 为 nil 表示装配层没接漂移检测器 —— 如实记 `drift_detector_not_configured`，
// 不跳过、不伪造。runID / now 只用于给漂移结论派生可寻址证据坐标（P0-C），
// 不参与三态判定。
func buildRunMonitorReport(
	runID string,
	regimeObs []st.RegimeObservation,
	values []cdom.PortfolioValue,
	detector monitor.DriftDetector,
	now time.Time,
) *st.RunMonitorReport {
	report := &st.RunMonitorReport{ComputedAt: now.UTC()}

	report.Regime = summarizeRegime(regimeObs)
	if len(regimeObs) == 0 {
		report.Unavailable = append(report.Unavailable, "regime_observations_missing")
	}
	report.Process = summarizeProcessEstimates(regimeObs)

	returns := dailyReturns(values)
	report.Performance = summarizePerformance(values, returns)
	if len(returns) == 0 {
		report.Unavailable = append(report.Unavailable, "portfolio_values_insufficient")
	}

	switch {
	case detector == nil:
		report.Unavailable = append(report.Unavailable, "drift_detector_not_configured")
	default:
		results, err := detector.DetectAll(returns)
		if err != nil {
			// 计算失败必须响亮：带上原因，不返回旧值、不返回空结构当没事。
			report.Unavailable = append(report.Unavailable, "drift_detector_error: "+err.Error())
			break
		}
		report.Drift.Available = true
		for _, r := range results {
			if r == nil || !r.DriftDetected || r.DriftType == "improvement" {
				continue
			}
			report.Drift.Detected = true
			report.Drift.DriftType = r.DriftType
			report.Drift.Severity = r.Severity
			report.Drift.Statistic = r.Statistic
			report.Drift.Message = r.Message
			break // 一次收尾只报一条：多条会让读面难以判断「主因」
		}
	}

	// P0-C（V3 M3 收口）：给漂移结论派生可寻址证据坐标（core 计算、analytics 只渲染）。
	// Available=false（没测 / 报错）时不留坐标；指纹算不出来必须响亮，不伪造 hash。
	if report.Drift.Available {
		ref, hash, err := driftEvidenceCoordinates(runID, now, report.Drift)
		if err != nil {
			report.Unavailable = append(report.Unavailable, "drift_evidence_hash_error: "+err.Error())
		} else {
			report.Drift.Ref = ref
			report.Drift.Hash = hash
		}
	}

	// V-06.P3/P4：过程估计的缺口排在监控自身的三段之后 ——
	// 漂移/regime 是「本 run 的结论」，估计身份是「结论用的是什么」，
	// 读面先看结论再看口径。
	//
	// 只把「身份不合法」升级成 run 级缺口：估计不可用是**被如实记录的结论**
	// （`Process.Status=unavailable` + 原因 + 计数），它不该改写监控的总状态 ——
	// 否则「OU 没估出来」会让一次漂移与指标都正常的 run 看起来像监控没接上。
	// 而 provenance 缺版本/参数非法等于「不知道这些数是什么口径算的」，
	// 那是身份缺失，必须响亮（V-06.P4 缺版本拒绝晋级）。
	if report.Process.ProvenanceError != "" {
		report.Unavailable = append(report.Unavailable, "process_provenance_invalid: "+report.Process.ProvenanceError)
	}

	report.Status = monitorStatus(report)
	return report
}

// monitorStatus 把三段结论收敛成三态。
//
// 顺序即优先级：没算出来（unavailable）> 不利漂移 > 指标越界 > ok。
// 「没算出来」压过一切：组件缺失时给出 ok/degraded 都等于对缺失的观测
// 下结论。
func monitorStatus(report *st.RunMonitorReport) string {
	if len(report.Unavailable) > 0 {
		return st.MonitorStatusUnavailable
	}
	if report.Drift.Detected {
		return st.MonitorStatusDegraded
	}
	if report.Performance.Observations >= monitor.MinSamplesForSharpe &&
		report.Performance.RollingSharpe < monitor.DefaultMinSharpe {
		return st.MonitorStatusDegraded
	}
	if report.Performance.MaxDrawdown > monitor.DefaultMaxDrawdown {
		return st.MonitorStatusDegraded
	}
	return st.MonitorStatusOK
}

// summarizeRegime 统计 regime 分布，并给出占优趋势 / 波动档。
//
// 平票时取字典序最小的那个：结论必须可复算，不能取决于 map 遍历顺序。
func summarizeRegime(obs []st.RegimeObservation) st.RegimeSummary {
	summary := st.RegimeSummary{
		TrendCounts:      make(map[string]int, 3),
		VolatilityCounts: make(map[string]int, 3),
	}
	if len(obs) == 0 {
		return summary
	}
	summary.Observations = len(obs)
	for _, o := range obs {
		summary.TrendCounts[o.Trend]++
		summary.VolatilityCounts[o.Volatility]++
		if o.Fallback {
			summary.Fallbacks++
		}
	}
	summary.DominantTrend = dominantKey(summary.TrendCounts)
	summary.DominantVolatility = dominantKey(summary.VolatilityCounts)
	summary.FirstDate = obs[0].Date.Format("2006-01-02")
	summary.LastDate = obs[len(obs)-1].Date.Format("2006-01-02")
	return summary
}

// summarizeProcessEstimates 汇总日观测里的 OU 估计可用性，并产出参数快照身份（V-06.P3/P4）。
//
// 口径：
//   - 状态只认 `ok` / `unavailable` 两种日观测；两者都没有 ⇒ not_recorded（未接线），
//     不冒充「不可用」也不冒充「健康」。
//   - 参数取「每日中位数」的中位数；只在至少有一天可用时有值。
//   - provenance 缺版本 / 参数非法 ⇒ `ProvenanceError` 非空，调用方据此把 run 的
//     监控态降为 unavailable（缺身份的估计不得晋级为结论）。
func summarizeProcessEstimates(obs []st.RegimeObservation) st.ProcessEstimateSummary {
	summary := st.ProcessEstimateSummary{Status: st.ProcessStatusNotRecorded}

	reversions := make([]float64, 0, len(obs))
	halfLives := make([]float64, 0, len(obs))
	window, dt := 0, 0.0

	for _, o := range obs {
		mr := o.MeanReversion
		if mr.Window <= 0 {
			// 没有窗口的观测不算「估过」：估计必须先有窗口才有口径可言。
			// 这条防线保证「没产生估计」（判定没跑）不会被记成一条无窗的不可用，
			// 进而把 run 级 provenance 弄成非法。
			continue
		}
		switch mr.Status {
		case st.ProcessStatusOK:
			summary.DaysAvailable++
			reversions = append(reversions, mr.MeanReversion)
			halfLives = append(halfLives, mr.HalfLifeDays)
		case st.ProcessStatusUnavailable:
			summary.DaysUnavailable++
			if len(mr.Reasons) > 0 {
				summary.LastReasons = append([]string(nil), mr.Reasons...)
			}
		default:
			continue
		}
		if mr.Filtered {
			summary.FilteredDays++
		}
		if mr.Window > 0 {
			window = mr.Window
		}
		if mr.Dt > 0 {
			dt = mr.Dt
		}
	}

	if summary.DaysAvailable == 0 && summary.DaysUnavailable == 0 {
		return summary // 未接线：状态保持 not_recorded，provenance 留空
	}
	if len(reversions) == 0 {
		summary.Status = st.ProcessStatusUnavailable
	} else {
		summary.Status = st.ProcessStatusOK
		summary.MeanReversion = statistics.Median(reversions)
		summary.HalfLifeDays = statistics.Median(halfLives)
	}

	provenance, err := NewProcessEstimateProvenance(ProcessEstimateInput{
		Estimator:        ProcessEstimatorOU,
		EstimatorVersion: ProcessEstimatorVersionOU,
		Window:           window,
		Dt:               dt,
		Status:           summary.Status,
		SymbolsEvaluated: summary.DaysAvailable + summary.DaysUnavailable,
		SymbolsUsable:    summary.DaysAvailable,
		MeanReversion:    summary.MeanReversion,
		HalfLifeDays:     summary.HalfLifeDays,
		Reasons:          summary.LastReasons,
	})
	if err != nil {
		summary.ProvenanceError = err.Error()
		return summary
	}
	summary.Provenance = provenance.Fingerprint()
	return summary
}

// dominantKey 返回计数最大的键；平票取字典序最小。
func dominantKey(counts map[string]int) string {
	best := ""
	bestCount := -1
	for key, count := range counts {
		if count > bestCount || (count == bestCount && key < best) {
			best, bestCount = key, count
		}
	}
	return best
}

// dailyReturns 把权益曲线换成日收益（首日没有前值，不产出样本）。
//
// 前值 <= 0 时记 0 收益而不是 Inf/NaN：权益曲线出现非正点是数据问题的
// 上游症状，不该在这里被放大成指标爆炸。
func dailyReturns(values []cdom.PortfolioValue) []float64 {
	if len(values) < 2 {
		return nil
	}
	returns := make([]float64, 0, len(values)-1)
	for i := 1; i < len(values); i++ {
		prev, cur := values[i-1].TotalValue, values[i].TotalValue
		if prev <= 0 {
			returns = append(returns, 0)
			continue
		}
		returns = append(returns, cur/prev-1)
	}
	return returns
}

// summarizePerformance 算滚动 Sharpe / 最大回撤 / 胜率 / 期末连亏。
//
// 口径与 `pkg/strategy/monitor` 一致（同一组默认阈值参与三态判定）。
func summarizePerformance(values []cdom.PortfolioValue, returns []float64) st.PerformanceSummary {
	summary := st.PerformanceSummary{Observations: len(returns)}

	if len(returns) >= 2 {
		mean := statistics.Mean(returns)
		std := statistics.SampleStdDev(returns)
		if std > 0 {
			summary.RollingSharpe = mean * math.Sqrt(monitorAnnualization) / std
		}
	}

	peak := 0.0
	for _, v := range values {
		if v.TotalValue > peak {
			peak = v.TotalValue
		}
		if peak > 0 {
			if dd := (peak - v.TotalValue) / peak; dd > summary.MaxDrawdown {
				summary.MaxDrawdown = dd
			}
		}
	}

	wins := 0
	for _, r := range returns {
		if r > 0 {
			wins++
		}
		if r < 0 {
			summary.ConsecutiveLosses++
		} else {
			summary.ConsecutiveLosses = 0
		}
	}
	if len(returns) > 0 {
		summary.WinRate = float64(wins) / float64(len(returns))
	}
	return summary
}

// driftEvidenceCoordinates 用漂移结论派生「内容指纹 + 可寻址坐标」。
//
// Hash 只覆盖结论本身（available / detected / type / severity / statistic / message），
// 不覆盖 runID / 时间：同一段收益两次对拍必须得到同一个 hash。Ref 只是坐标，
// 不进 hash —— 否则 runID 一换，同结论就有了第二个身份。
func driftEvidenceCoordinates(runID string, asOf time.Time, drift st.DriftSummary) (ref, hash string, err error) {
	body, err := driftEvidenceBody(drift)
	if err != nil {
		return "", "", err
	}
	hash = canonical.Hash(driftEvidenceDomain, []byte(body))
	ref = "core://runs/" + runID + "/monitor/drift@" + asOf.UTC().Format(time.RFC3339)
	return ref, hash, nil
}

// driftEvidenceBody 把漂移结论编码成 canonical 对象（字段序固定，bool 用 "true"/"false"）。
func driftEvidenceBody(drift st.DriftSummary) (string, error) {
	available, err := canonical.String(strconv.FormatBool(drift.Available))
	if err != nil {
		return "", err
	}
	detected, err := canonical.String(strconv.FormatBool(drift.Detected))
	if err != nil {
		return "", err
	}
	driftType, err := canonical.String(drift.DriftType)
	if err != nil {
		return "", err
	}
	severity, err := canonical.String(drift.Severity)
	if err != nil {
		return "", err
	}
	statistic, err := canonical.Number(drift.Statistic)
	if err != nil {
		return "", err
	}
	message, err := canonical.String(drift.Message)
	if err != nil {
		return "", err
	}
	return canonical.Object([]canonical.Field{
		{Key: "available", Value: available},
		{Key: "detected", Value: detected},
		{Key: "drift_type", Value: driftType},
		{Key: "severity", Value: severity},
		{Key: "statistic", Value: statistic},
		{Key: "message", Value: message},
	}), nil
}
