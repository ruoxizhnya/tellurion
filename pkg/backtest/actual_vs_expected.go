package backtest

// actual_vs_expected.go 是五维「实际 vs 预期」的**成对计算器**（CORE-V3-M3B-ACTUAL-EXPECTED）。
//
// 设计依据：`tellurion-docs:docs/design/v3-0-m3-implementation-design.md` §4.2（monitor 字段）、
// §5（canonical / 域标签）、§6（三态 fail-closed）、§9.2 T8；裁决 D-4（五维由 core 算，
// actual = paper 执行账，expected = ForwardPaper spec / 基线，缺输入 `unavailable` 不折 0）。
//
// ─── 本文件回答什么、不回答什么 ───────────────────────────────────────
//
// 回答：把调用方**显式给的两侧数据**（逐维的采样值 + 可寻址 ref + 64 hex 内容指纹）
// 收敛成契约 `monitor.ActualVsExpected`，并做 `Validate`。五维固定、每维可有多条指标对；
// 两侧都有值 ⇒ `delta = actual - expected` + 容差判定；任一侧缺 ⇒ 该维 `unavailable`
// + 具体 reason，相关指标登记进 `unresolved`。
//
// 不回答：不读库、不读时钟、不读文件、不算 TCA / 归因（analytics T9），也不猜「这一维
// 该不该有」。actual / expected 的取数口径归调用方（生产 = `cmd/paperday` 的只读端点），
// 这样「计算」与「取数」各自可单测，也不会把执行算法复制到第二处。
//
// ─── 三条不可越过的纪律 ───────────────────────────────────────────────
//
//  1. **缺输入不折 0**：某侧读不到（`ObservedSide.Reason` 非空）却仍带着取值，直接报错
//     —— 那是「把缺成交写成 0」的入口，形状上就该被拒（破坏验证 M1 的对端）。
//  2. **容差判定只有一份**：判 within / exceeded 一律走 `dualrun.WithinTolerance`
//     （M3a 逐日对比同一个函数），本文件不复制第二套「绝对或相对取宽」。
//  3. **v1 不产 `absent`**：`absent` 的语义是「这一维确为 0 / 不该有」，core 目前没有
//     「确认该维不该有」的判据；`last_gap_days = 0`、`fill_count = 0` 这类**确为 0 的事实**
//     走 `present` + 数值 0，不借 `absent` 表达。将来若上游能显式声明「该维不该有」，
//     再由调用方扩展本计算器，不在 v1 里替上游推断。
//
// 数值口径：契约只收 ≤6 位小数、不四舍五入（`canonical.Number`）。采样值在这里按
// **canonical 量化**（`QuantizeCanonical`，就近取 6 位小数）后进对象与 delta —— 这是
// canonical 字节口径的要求，不是把读数「抹平」：量化后的值、delta 与容差判定三者
// 用同一份量化结果，读侧看到的数与判据完全一致。

import (
	"fmt"
	"math"
	"sort"
	"strings"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
	cmonitor "github.com/ruoxizhnya/tellurion-contracts/monitor"

	btdualrun "tellurion/pkg/backtest/dualrun"
)

// canonicalDecimals 是契约数值口径的小数位（`canonical.Number` 的 6 位上限）。
const canonicalDecimals = 1e6

// dimensionOrder 是五维的冻结集合（书写顺序另按名字升序，与契约 `Validate` 一致）。
// 这里用遍历断言「五维齐全」，不用于编码顺序。
var dimensionOrder = []cdualrun.Dimension{
	cdualrun.DimensionExposure,
	cdualrun.DimensionFills,
	cdualrun.DimensionReturns,
	cdualrun.DimensionRisk,
	cdualrun.DimensionStability,
}

// ObservedSide 是一侧的取数坐标与可用性。
//
// 三态由**字段本身**表达：`Reason` 非空 = 这一侧读不到（此时 ref / hash 必须为空，
// 且该侧的任何取值都必须为 nil）；`Reason` 为空 = 这一侧读到了（ref / hash 必填）。
type ObservedSide struct {
	// Ref 是该侧的可寻址坐标（`scheme://...`；present 维必填）。
	Ref string
	// Hash 是该侧内容指纹（64 位小写 hex；present 维必填）。
	Hash string
	// Reason 是读不到的原因（非空 ⇒ 该侧不可用；不得用 0 / 上一日 / 基线值顶替）。
	Reason string
}

// ObservedMetric 是一个指标在两侧的采样值（nil = 该侧没有产出，不是 0）。
type ObservedMetric struct {
	// Name 是指标名（非空、只含小写字母 / 数字 / 下划线；同一维内不得重复）。
	Name string
	// Actual 是实际侧取值（nil = 缺）。
	Actual *float64
	// Expected 是预期侧取值（nil = 缺）。
	Expected *float64
}

// ObservedDimension 是一维的两侧输入。
type ObservedDimension struct {
	// Name 是维度名（五值闭集，与 `dualrun.Dimension` 共用同一张词表）。
	Name cdualrun.Dimension
	// Actual / Expected 是两侧的取数坐标与可用性。
	Actual   ObservedSide
	Expected ObservedSide
	// Metrics 是逐指标采样（每维可多条；空 ⇒ 该维没有可比的指标对 ⇒ unavailable）。
	Metrics []ObservedMetric
}

// ActualVsExpectedInput 是成对计算的全部显式输入。
//
// `Tolerance` 是冻结容差表（`dualrun.Tolerance`，五维每维至少一条）：本计算器不发明
// 容差，也不在容差表缺条目时「默认宽松」——那会把「没声明」读成「没超差」。
type ActualVsExpectedInput struct {
	// DefinitionHash 是被监控策略的定义身份（64 位小写 hex）。
	DefinitionHash string
	// DualRunID 是来源双跑标识（可空；非空时 32 位小写 hex）。
	DualRunID string
	// PeriodStart / PeriodEnd 是监控周期（`YYYY-MM-DD`，闭区间）。
	PeriodStart string
	PeriodEnd   string
	// Tolerance 是冻结容差表。
	Tolerance cdualrun.Tolerance
	// Dimensions 是五维输入（必须恰好五条，各维不得重复）。
	Dimensions []ObservedDimension
}

// QuantizeCanonical 把读数按契约数值口径量化到 ≤6 位小数（就近）。
//
// 为什么不是「不量化」：契约 `Validate` 用 `canonical.Number` 判数值，超过 6 位小数
// 直接拒（不四舍五入）。量化只发生一次，且量化后的值同时进入指标对、delta 与容差判定，
// 因此读侧拿到的数就是判据用的数。NaN / Inf 报错（不得混进快照）。
func QuantizeCanonical(value float64) (float64, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, fmt.Errorf("读数必须是有限数，得到 %v（NaN / Inf 不得进快照）", value)
	}
	rounded := math.Round(value*canonicalDecimals) / canonicalDecimals
	if math.IsInf(rounded, 0) {
		return 0, fmt.Errorf("读数 %v 超出可量化范围", value)
	}
	if rounded == 0 {
		return 0, nil // 归一 -0：+0 与 -0 是同一个冻结值
	}
	return rounded, nil
}

// BuildActualVsExpected 把显式两侧输入收敛成契约快照（含两个派生指纹），并做 `Validate`。
//
// 返回 error 只表示**输入不可构造**（维度缺 / 重、某侧缺了却带着取值、容差表没声明
// 某个两侧都有值的指标、数值非有限……）：这些都不是可读进快照的「结论」。
// 「某一维读不到」是**正常结论**，走 `unavailable` + reason，不折成 error。
func BuildActualVsExpected(in ActualVsExpectedInput) (cmonitor.ActualVsExpected, error) {
	if err := in.Tolerance.Validate(); err != nil {
		return cmonitor.ActualVsExpected{}, fmt.Errorf("actual-vs-expected: 容差表未通过契约校验：%w", err)
	}
	if len(in.Dimensions) != len(dimensionOrder) {
		return cmonitor.ActualVsExpected{}, fmt.Errorf(
			"actual-vs-expected: 维度必须恰好 %d 条（%s），得到 %d 条 —— 缺维是组装腿 bug，不是 absent",
			len(dimensionOrder), strings.Join(dimensionStrings(), " / "), len(in.Dimensions))
	}

	tolerance := indexTolerance(in.Tolerance)
	dimensions := make([]cmonitor.Dimension, 0, len(in.Dimensions))
	unresolved := make([]string, 0, len(in.Dimensions))
	seen := make(map[cdualrun.Dimension]bool, len(in.Dimensions))
	for _, observed := range in.Dimensions {
		if seen[observed.Name] {
			return cmonitor.ActualVsExpected{}, fmt.Errorf("actual-vs-expected: 维度 %q 被登记了两次（五维各只有一份输入）", observed.Name)
		}
		seen[observed.Name] = true
		dimension, keys, err := buildDimension(observed, tolerance)
		if err != nil {
			return cmonitor.ActualVsExpected{}, err
		}
		dimensions = append(dimensions, dimension)
		unresolved = append(unresolved, keys...)
	}
	for _, name := range dimensionOrder {
		if !seen[name] {
			return cmonitor.ActualVsExpected{}, fmt.Errorf("actual-vs-expected: 缺维度 %q（五维必须齐全，缺维不是 absent）", name)
		}
	}

	sort.Slice(dimensions, func(i, j int) bool { return dimensions[i].Name < dimensions[j].Name })
	sort.Strings(unresolved)

	snapshot := cmonitor.ActualVsExpected{
		DefinitionHash: in.DefinitionHash,
		DualRunID:      in.DualRunID,
		PeriodStart:    in.PeriodStart,
		PeriodEnd:      in.PeriodEnd,
		Dimensions:     dimensions,
		Coverage:       coverageOf(dimensions, unresolved),
		Unresolved:     dedupeSorted(unresolved),
	}
	snapshotID, err := snapshot.ComputeSnapshotID()
	if err != nil {
		return cmonitor.ActualVsExpected{}, fmt.Errorf("actual-vs-expected: snapshot_id 无法派生：%w", err)
	}
	snapshot.SnapshotID = snapshotID
	contentHash, err := snapshot.ComputeContentHash()
	if err != nil {
		return cmonitor.ActualVsExpected{}, fmt.Errorf("actual-vs-expected: content_hash 无法派生：%w", err)
	}
	snapshot.ContentHash = contentHash

	if err := snapshot.Validate(); err != nil {
		return cmonitor.ActualVsExpected{}, fmt.Errorf("actual-vs-expected: 快照未通过契约校验：%w", err)
	}
	return snapshot, nil
}

// buildDimension 收敛一维：两侧可用性 → 指标对完整性 → 容差声明 → 指标对。
//
// 返回的第二个值是这一维登记进 `unresolved` 的键（`维度名.指标名`，已排序）。
// 任一前提不成立 ⇒ `unavailable` + 具体 reason，且**不带任何数值**（契约的形状判据）。
func buildDimension(observed ObservedDimension, tolerance map[metricKey]cdualrun.ToleranceItem) (cmonitor.Dimension, []string, error) {
	if !observed.Name.Valid() {
		return cmonitor.Dimension{}, nil, fmt.Errorf("actual-vs-expected: 维度名 %q 不在五维内（%s）",
			observed.Name, strings.Join(dimensionStrings(), " / "))
	}
	prefix := "actual-vs-expected: 维度 " + string(observed.Name)
	if err := checkSide(prefix+".actual", observed.Actual); err != nil {
		return cmonitor.Dimension{}, nil, err
	}
	if err := checkSide(prefix+".expected", observed.Expected); err != nil {
		return cmonitor.Dimension{}, nil, err
	}
	metrics, err := normalizeMetrics(prefix, observed.Metrics, observed.Actual, observed.Expected)
	if err != nil {
		return cmonitor.Dimension{}, nil, err
	}

	unavailable := func(reason string, keys []string) (cmonitor.Dimension, []string, error) {
		return cmonitor.Dimension{
			Name:    string(observed.Name),
			Status:  cmonitor.DimensionUnavailable,
			Metrics: []cmonitor.MetricPair{},
			Reason:  reason,
		}, keys, nil
	}

	switch {
	case observed.Actual.Reason != "":
		// 实际侧读不到：整维不可判。指标点名进 unresolved，读侧才知道缺的是哪几个。
		return unavailable("实际侧读不到："+observed.Actual.Reason, metricKeys(observed.Name, metrics))
	case observed.Expected.Reason != "":
		return unavailable("预期侧读不到："+observed.Expected.Reason, metricKeys(observed.Name, metrics))
	case len(metrics) == 0:
		return unavailable("该维没有任何可比的指标对（没有输入就没有成对结论）", nil)
	}

	var missing []string
	var untoleranced []string
	for _, metric := range metrics {
		if metric.Actual == nil || metric.Expected == nil {
			missing = append(missing, metric.Name)
			continue
		}
		if _, ok := tolerance[metricKey{dimension: observed.Name, metric: metric.Name}]; !ok {
			untoleranced = append(untoleranced, metric.Name)
		}
	}
	if len(missing) > 0 {
		return unavailable("缺取值（不得用 0 / 上一日 / 基线值顶替）："+strings.Join(missing, "、"),
			metricKeys(observed.Name, filterByName(metrics, missing)))
	}
	if len(untoleranced) > 0 {
		// 两侧都有值却没有声明容差：判 within / exceeded 都等于替上游发明阈值。
		return unavailable("容差表未声明这些指标（没有声明就没有「在容差内」可言）："+strings.Join(untoleranced, "、"),
			metricKeys(observed.Name, filterByName(metrics, untoleranced)))
	}

	pairs := make([]cmonitor.MetricPair, 0, len(metrics))
	for _, metric := range metrics {
		pair, err := buildMetricPair(observed.Name, metric, tolerance)
		if err != nil {
			return cmonitor.Dimension{}, nil, err
		}
		pairs = append(pairs, pair)
	}
	return cmonitor.Dimension{
		Name:         string(observed.Name),
		Status:       cmonitor.DimensionPresent,
		ActualRef:    observed.Actual.Ref,
		ActualHash:   observed.Actual.Hash,
		ExpectedRef:  observed.Expected.Ref,
		ExpectedHash: observed.Expected.Hash,
		Metrics:      pairs,
		Reason:       "",
	}, nil, nil
}

// buildMetricPair 造一对指标：两侧值 canonical 量化 → delta → 容差判定。
func buildMetricPair(dimension cdualrun.Dimension, metric ObservedMetric, tolerance map[metricKey]cdualrun.ToleranceItem) (cmonitor.MetricPair, error) {
	actual, err := QuantizeCanonical(*metric.Actual)
	if err != nil {
		return cmonitor.MetricPair{}, fmt.Errorf("actual-vs-expected: %s/%s 的 actual %v", dimension, metric.Name, err)
	}
	expected, err := QuantizeCanonical(*metric.Expected)
	if err != nil {
		return cmonitor.MetricPair{}, fmt.Errorf("actual-vs-expected: %s/%s 的 expected %v", dimension, metric.Name, err)
	}
	delta, err := QuantizeCanonical(actual - expected)
	if err != nil {
		return cmonitor.MetricPair{}, fmt.Errorf("actual-vs-expected: %s/%s 的 delta %v", dimension, metric.Name, err)
	}
	item, ok := tolerance[metricKey{dimension: dimension, metric: metric.Name}]
	if !ok {
		// buildDimension 已先判过；这里兜底是为了「没有容差条目就绝不判 within」。
		return cmonitor.MetricPair{}, fmt.Errorf("actual-vs-expected: %s/%s 没有容差条目（不得默认判一致）", dimension, metric.Name)
	}
	status := cmonitor.ToleranceWithin
	if !btdualrun.WithinTolerance(item, delta, expected) {
		status = cmonitor.ToleranceExceeded
	}
	actualValue, expectedValue, deltaValue := actual, expected, delta
	return cmonitor.MetricPair{
		Name:            metric.Name,
		Actual:          &actualValue,
		Expected:        &expectedValue,
		Delta:           &deltaValue,
		ToleranceStatus: status,
	}, nil
}

// metricKey 是容差条目与指标采样的对齐键（与 dualrun 包同构）。
type metricKey struct {
	dimension cdualrun.Dimension
	metric    string
}

// indexTolerance 建（维度, 指标）→ 容差条目索引（唯一性已由 `Tolerance.Validate` 保证）。
func indexTolerance(tolerance cdualrun.Tolerance) map[metricKey]cdualrun.ToleranceItem {
	index := make(map[metricKey]cdualrun.ToleranceItem, len(tolerance.Items))
	for _, item := range tolerance.Items {
		index[metricKey{dimension: item.Dimension, metric: item.Metric}] = item
	}
	return index
}

// checkSide 校验一侧的「读不到 / 读到了」三态自洽。
func checkSide(prefix string, side ObservedSide) error {
	if strings.TrimSpace(side.Reason) != "" {
		if side.Ref != "" || side.Hash != "" {
			return fmt.Errorf("actual-vs-expected: %s 已声明读不到（reason=%q）却带着坐标 / 指纹 —— 读不到就没有坐标",
				prefix, side.Reason)
		}
		return nil
	}
	if strings.TrimSpace(side.Ref) == "" || strings.TrimSpace(side.Hash) == "" {
		return fmt.Errorf("actual-vs-expected: %s 读到了却缺 ref / hash（present 维必须两侧都可寻址）", prefix)
	}
	if !strings.Contains(side.Ref, "://") {
		return fmt.Errorf("actual-vs-expected: %s.ref=%q 必须是可寻址坐标（scheme://...）", prefix, side.Ref)
	}
	if !isLowerHex(side.Hash, 64) {
		return fmt.Errorf("actual-vs-expected: %s.hash 必须是 64 位小写 hex，得到 %q", prefix, side.Hash)
	}
	return nil
}

// normalizeMetrics 校验指标名（非空 / 字符集 / 同维不重复）并按名字升序排副本，
// 同时把「某侧读不到却带着该侧取值」的输入直接拒掉（缺输入折 0 的入口）。
func normalizeMetrics(prefix string, metrics []ObservedMetric, actual, expected ObservedSide) ([]ObservedMetric, error) {
	sorted := make([]ObservedMetric, len(metrics))
	copy(sorted, metrics)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	seen := make(map[string]bool, len(sorted))
	for _, metric := range sorted {
		if !isMetricName(metric.Name) {
			return nil, fmt.Errorf("%s 的指标名 %q 必须非空、且只含小写字母 / 数字 / 下划线", prefix, metric.Name)
		}
		if seen[metric.Name] {
			return nil, fmt.Errorf("%s 的指标 %q 重复（同一指标只能有一对，两对无法裁决差异）", prefix, metric.Name)
		}
		seen[metric.Name] = true
		if actual.Reason != "" && metric.Actual != nil {
			return nil, fmt.Errorf("%s/%s 已声明实际侧读不到却带着 actual 取值 —— 缺输入不得折 0 顶替",
				prefix, metric.Name)
		}
		if expected.Reason != "" && metric.Expected != nil {
			return nil, fmt.Errorf("%s/%s 已声明预期侧读不到却带着 expected 取值 —— 缺输入不得用基线值顶替",
				prefix, metric.Name)
		}
	}
	return sorted, nil
}

// metricKeys 把指标名渲染成 `维度名.指标名`（升序，与 unresolved 口径一致）。
func metricKeys(dimension cdualrun.Dimension, metrics []ObservedMetric) []string {
	keys := make([]string, 0, len(metrics))
	for _, metric := range metrics {
		keys = append(keys, string(dimension)+"."+metric.Name)
	}
	sort.Strings(keys)
	return keys
}

// filterByName 按名字挑出指标（保持入参顺序无关：调用方只用它渲染 unresolved）。
func filterByName(metrics []ObservedMetric, names []string) []ObservedMetric {
	want := make(map[string]bool, len(names))
	for _, name := range names {
		want[name] = true
	}
	out := make([]ObservedMetric, 0, len(names))
	for _, metric := range metrics {
		if want[metric.Name] {
			out = append(out, metric)
		}
	}
	return out
}

// coverageOf 按契约口径收敛顶层覆盖状态：
// 任一维 unavailable ⇒ unavailable；五维全 present 且 unresolved 为空 ⇒ complete；其余 incomplete。
func coverageOf(dimensions []cmonitor.Dimension, unresolved []string) cmonitor.Coverage {
	present := 0
	for _, dimension := range dimensions {
		switch dimension.Status {
		case cmonitor.DimensionUnavailable:
			return cmonitor.CoverageUnavailable
		case cmonitor.DimensionPresent:
			present++
		}
	}
	if present == len(dimensionOrder) && len(unresolved) == 0 {
		return cmonitor.CoverageComplete
	}
	return cmonitor.CoverageIncomplete
}

// dedupeSorted 去重（入参已排序）。
func dedupeSorted(values []string) []string {
	out := make([]string, 0, len(values))
	for i, value := range values {
		if i > 0 && values[i-1] == value {
			continue
		}
		out = append(out, value)
	}
	return out
}

// dimensionStrings 把五维渲染成点名串。
func dimensionStrings() []string {
	names := make([]string, len(dimensionOrder))
	for i, dimension := range dimensionOrder {
		names[i] = string(dimension)
	}
	return names
}

// isMetricName 报告指标名是否只含小写字母 / 数字 / 下划线且非空（与契约 unresolved 同口径）。
func isMetricName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			continue
		}
		return false
	}
	return true
}

// isLowerHex 报告 s 是否是定长小写 hex 串。
func isLowerHex(s string, length int) bool {
	if len(s) != length {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
