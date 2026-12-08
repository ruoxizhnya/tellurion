package dualrun

// compare.go 是逐日容差判定与窗口汇总。
//
// 三条判据必须同时成立才算「一致」（D-3 / 契约 `DiffConclusion.Validate`）：
//
//  1. 两条链当日都 `ok`（不是 ok 就不比 —— 日账行级的耦合在 `DailyRecord.Validate`）；
//  2. 容差表里**每个**指标两侧都有值、且样本数都达到 `min_samples`（缺一个就
//     `unavailable`：没查的指标与查了没超差不是同一个结论）；
//  3. 每个指标的差异都在 absolute **或** relative 容差之内（两者取其宽：
//     绝对容差管小量级指标，相对容差管大量级指标）。
//
// 超差之后才谈归因：有归因 ⇒ `inconsistent_attributed`，无归因 / 归因端口读不到 /
// 归因端口返回闭集外的值 ⇒ `inconclusive`（未归因不得宣称一致）。

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
)

// metricKey 是容差条目与指标样本的对齐键。
type metricKey struct {
	dimension cdualrun.Dimension
	metric    string
}

// String 渲染成 `dimension/metric`（报错与原因里点名用）。
func (k metricKey) String() string {
	return string(k.dimension) + "/" + k.metric
}

// compareDay 判一个交易日的差异结论。
//
// 只返回结论，不返回 error：这一天的「不可判」也是一种结论（`unavailable` / `inconclusive`），
// 折成 error 会让整轮日账丢行 —— 那正是「读不到」被写成「没跑」的形态。
func (e *Executor) compareDay(ctx context.Context, in Input, day string, candidate, authority []MetricSample) cdualrun.DiffConclusion {
	candidateIndex, candidateDup := indexSamples(candidate)
	authorityIndex, authorityDup := indexSamples(authority)
	if len(candidateDup) > 0 || len(authorityDup) > 0 {
		return cdualrun.DiffConclusion{
			Conclusion: cdualrun.ConclusionUnavailable,
			Reason: fmt.Sprintf("%s 当日指标重复（candidate=%s，authority=%s）—— 同一指标一天只能有一个取值",
				day, strings.Join(candidateDup, "、"), strings.Join(authorityDup, "、")),
		}
	}

	items := sortedToleranceItems(in.Tolerance.Items)
	var (
		exceed  []cdualrun.ExceedItem
		missing []string
	)
	for _, item := range items {
		key := metricKey{dimension: item.Dimension, metric: item.Metric}
		candidateSample, hasCandidate := candidateIndex[key]
		authoritySample, hasAuthority := authorityIndex[key]
		if !hasCandidate || !hasAuthority {
			missing = append(missing, key.String()+"（缺样本）")
			continue
		}
		if candidateSample.Samples < item.MinSamples || authoritySample.Samples < item.MinSamples {
			// 样本不足不许判一致：拿 0 条样本比出来的「一样」不是事实。
			missing = append(missing, fmt.Sprintf("%s（样本 %d/%d < min_samples=%d）",
				key, candidateSample.Samples, authoritySample.Samples, item.MinSamples))
			continue
		}
		delta := candidateSample.Value - authoritySample.Value
		if WithinTolerance(item, delta, authoritySample.Value) {
			continue
		}
		exceed = append(exceed, cdualrun.ExceedItem{
			Dimension: item.Dimension,
			Metric:    item.Metric,
			Actual:    candidateSample.Value,
			Expected:  authoritySample.Value,
			Delta:     delta,
		})
	}

	if len(missing) > 0 {
		// 有一个指标不可判，整日就不能判一致（五维表是完整性判据，不是「查到的那些」）。
		return cdualrun.DiffConclusion{
			Conclusion: cdualrun.ConclusionUnavailable,
			Reason:     fmt.Sprintf("%s 当日有指标不可判：%s", day, strings.Join(missing, "；")),
		}
	}
	if len(exceed) == 0 {
		return cdualrun.DiffConclusion{Conclusion: cdualrun.ConclusionConsistent}
	}

	unattributed := fmt.Sprintf("%s 当日 %d 项超出容差（%s）且无法归因", day, len(exceed), exceedKeys(exceed))
	if e.Attributor == nil {
		return cdualrun.DiffConclusion{
			Conclusion:  cdualrun.ConclusionInconclusive,
			ExceedItems: exceed,
			Reason:      unattributed + "：未接归因端口",
		}
	}
	attributions, err := e.Attributor.Attribute(ctx, AttributeRequest{
		DualRunID:   in.Spec.DualRunID,
		TradingDay:  day,
		ExceedItems: exceed,
	})
	if err != nil {
		return cdualrun.DiffConclusion{
			Conclusion:  cdualrun.ConclusionInconclusive,
			ExceedItems: exceed,
			Reason:      unattributed + "：归因端口读不到（" + err.Error() + "）",
		}
	}
	cleaned, invalid := normalizeAttributions(attributions)
	if len(invalid) > 0 {
		return cdualrun.DiffConclusion{
			Conclusion:  cdualrun.ConclusionInconclusive,
			ExceedItems: exceed,
			Reason:      unattributed + "：归因端口返回闭集外的值（" + strings.Join(invalid, "、") + "）",
		}
	}
	if len(cleaned) == 0 {
		return cdualrun.DiffConclusion{
			Conclusion:  cdualrun.ConclusionInconclusive,
			ExceedItems: exceed,
			Reason:      unattributed,
		}
	}
	return cdualrun.DiffConclusion{
		Conclusion:   cdualrun.ConclusionInconsistentAttributed,
		ExceedItems:  exceed,
		AttributedTo: cleaned,
	}
}

// WithinTolerance 报告一个指标差异是否在声明容差内。
//
// 绝对与相对容差取**宽**（任一成立即算在容差内）：absolute 管小量级指标（相对值会
// 爆炸），relative 管大量级指标（绝对值会失真）。两侧都为 0 的条目过不了契约校验，
// 所以这里不会出现「必然超差」的静默语义。
//
// 导出的原因是**容差判定只有这一份**：M3a 的逐日双跑对比与本包外
// 的五维「实际 vs 预期」（`pkg/backtest/actual_vs_expected.go`）必须判出同一个
// within / exceeded；各写一份就会在「绝对或相对取宽」这条边界上分叉。
func WithinTolerance(item cdualrun.ToleranceItem, delta, expected float64) bool {
	if math.Abs(delta) <= item.AbsTolerance {
		return true
	}
	if item.RelTolerance > 0 {
		return math.Abs(delta) <= item.RelTolerance*math.Abs(expected)
	}
	return false
}

// indexSamples 建（维度, 指标）→ 样本索引，并回报重复键（重复 = 当日取值有歧义）。
func indexSamples(samples []MetricSample) (map[metricKey]MetricSample, []string) {
	index := make(map[metricKey]MetricSample, len(samples))
	var duplicates []string
	for _, sample := range samples {
		key := metricKey{dimension: sample.Dimension, metric: sample.Metric}
		if _, exists := index[key]; exists {
			duplicates = append(duplicates, key.String())
			continue
		}
		index[key] = sample
	}
	sort.Strings(duplicates)
	return index, duplicates
}

// sortedToleranceItems 返回按 (dimension, metric) 升序的容差条目副本。
//
// 遍历顺序必须与书写顺序无关：同输入两次执行要产出逐字相同的超差列表
// （契约 canonical 也会排，但 Result 是给人读的，顺序同样不能漂）。
func sortedToleranceItems(items []cdualrun.ToleranceItem) []cdualrun.ToleranceItem {
	sorted := make([]cdualrun.ToleranceItem, len(items))
	copy(sorted, items)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Dimension != sorted[j].Dimension {
			return sorted[i].Dimension < sorted[j].Dimension
		}
		return sorted[i].Metric < sorted[j].Metric
	})
	return sorted
}

// normalizeAttributions 去重 + 升序，并把闭集外的值挑出来（不静默丢）。
func normalizeAttributions(attributions []cdualrun.Attribution) ([]cdualrun.Attribution, []string) {
	seen := make(map[cdualrun.Attribution]bool, len(attributions))
	var (
		cleaned []cdualrun.Attribution
		invalid []string
	)
	for _, attribution := range attributions {
		if !attribution.Valid() {
			invalid = append(invalid, string(attribution))
			continue
		}
		if seen[attribution] {
			continue
		}
		seen[attribution] = true
		cleaned = append(cleaned, attribution)
	}
	sort.Slice(cleaned, func(i, j int) bool { return cleaned[i] < cleaned[j] })
	sort.Strings(invalid)
	return cleaned, invalid
}

// exceedKeys 渲染超差指标点名串（按 (dimension, metric) 序）。
func exceedKeys(items []cdualrun.ExceedItem) string {
	keys := make([]string, len(items))
	for i, item := range items {
		keys[i] = metricKey{dimension: item.Dimension, metric: item.Metric}.String()
	}
	return strings.Join(keys, "、")
}

// aggregate 把逐日结论汇总成窗口结论（「最坏优先」）。
//
// 优先级 `unavailable > inconclusive > inconsistent_attributed > consistent`：
// 窗口里有一天不可判，整窗口就不能宣称「差异在容差内」——那是拿其余几天的绿去
// 覆盖一天的未知。超差条目与归因只在窗口整体 `inconsistent_attributed` 时携带
// （按 (dimension, metric) 首次出现保留），其余三值不带：混着别的日的数值会让
// 「不可判」看起来像「查清了」。
func aggregate(days []cdualrun.DailyRecord) cdualrun.DiffConclusion {
	if len(days) == 0 {
		return cdualrun.DiffConclusion{
			Conclusion: cdualrun.ConclusionUnavailable,
			Reason:     "窗口内没有任何日账行",
		}
	}

	rank := func(conclusion cdualrun.Conclusion) int {
		switch conclusion {
		case cdualrun.ConclusionUnavailable:
			return 3
		case cdualrun.ConclusionInconclusive:
			return 2
		case cdualrun.ConclusionInconsistentAttributed:
			return 1
		default:
			return 0
		}
	}

	worst := cdualrun.ConclusionConsistent
	var notConsistentDays []string
	seenExceed := make(map[metricKey]bool)
	seenAttribution := make(map[cdualrun.Attribution]bool)
	var (
		exceed       []cdualrun.ExceedItem
		attributions []cdualrun.Attribution
	)
	for _, day := range days {
		if rank(day.Diff.Conclusion) > rank(worst) {
			worst = day.Diff.Conclusion
		}
		if day.Diff.Conclusion != cdualrun.ConclusionConsistent {
			notConsistentDays = append(notConsistentDays, day.TradingDay)
		}
		for _, item := range day.Diff.ExceedItems {
			key := metricKey{dimension: item.Dimension, metric: item.Metric}
			if seenExceed[key] {
				continue
			}
			seenExceed[key] = true
			exceed = append(exceed, item)
		}
		for _, attribution := range day.Diff.AttributedTo {
			if seenAttribution[attribution] {
				continue
			}
			seenAttribution[attribution] = true
			attributions = append(attributions, attribution)
		}
	}
	sort.Slice(attributions, func(i, j int) bool { return attributions[i] < attributions[j] })
	dayList := strings.Join(notConsistentDays, "、")

	switch worst {
	case cdualrun.ConclusionUnavailable:
		return cdualrun.DiffConclusion{
			Conclusion: cdualrun.ConclusionUnavailable,
			Reason:     fmt.Sprintf("窗口内 %d 个交易日不可判（%s）", len(notConsistentDays), dayList),
		}
	case cdualrun.ConclusionInconclusive:
		return cdualrun.DiffConclusion{
			Conclusion: cdualrun.ConclusionInconclusive,
			Reason:     fmt.Sprintf("窗口内 %d 个交易日未能判一致（%s）", len(notConsistentDays), dayList),
		}
	case cdualrun.ConclusionInconsistentAttributed:
		return cdualrun.DiffConclusion{
			Conclusion:   cdualrun.ConclusionInconsistentAttributed,
			ExceedItems:  exceed,
			AttributedTo: attributions,
			Reason:       fmt.Sprintf("窗口内 %d 个交易日超出容差（%s）", len(notConsistentDays), dayList),
		}
	default:
		return cdualrun.DiffConclusion{Conclusion: cdualrun.ConclusionConsistent}
	}
}
