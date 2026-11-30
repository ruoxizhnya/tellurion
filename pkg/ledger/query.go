package ledger

// I-V17.P5（E-V17-2）：账本查询与保留策略。
//
// 查询只做**账本侧的聚合**：按标的 / 时段 / 算法 / 规模切片，给出的每一项
// 都能回到具体成交流（`Fills` 笔数 + 数量 + 成交额 + 费用 + 平均滑点）。
// 图表与报告章节归 analytics 仓的 TCA（V-37）；这里不重复出图。
//
// 两个「不许静默」的点：
//   - 滑点：`arrival_price` 未覆盖的成交计入 `Undetermined`，不参与均值
//     （把它当 0 会让均值朝着「成本更低」偏）；
//   - 超时：给了时间预算而查询没跑完时，降级到**只读日聚合**并置
//     `Degraded=true`（设计 §1 V-17 的失败语义「超时降级只读日聚合」），
//     调用方看到降级就必须自己决定要不要重跑，而不是把部分结果当全量。
//
// 保留策略只**分类**不删除：热数据留下、超出保留窗的进 `Archive`，
// 由调用方（data 仓文件湖 / 归档作业）执行搬运；账本自身没有 Delete。

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

// 默认规模分档（按成交额，元）。
//
// 阈值是「A 股单笔常见成交额」的经验切分，**不是**校准参数：它只用于
// 报告分桶，不进入任何成本公式；要改阈值就该换一版报告口径，而不是改
// 这几个数就完事。
var DefaultSizeBuckets = []SizeBucket{
	{Name: "small", MinNotional: 0, MaxNotional: 50_000},
	{Name: "mid", MinNotional: 50_000, MaxNotional: 500_000},
	{Name: "large", MinNotional: 500_000, MaxNotional: 0},
}

// SizeBucket 是一个规模分档：`MinNotional <= notional < MaxNotional`，
// `MaxNotional <= 0` 表示无上界。
type SizeBucket struct {
	Name        string
	MinNotional float64
	MaxNotional float64
}

// Contains 报告某成交额是否落在本档。
func (b SizeBucket) Contains(notional float64) bool {
	if notional < b.MinNotional {
		return false
	}
	if b.MaxNotional > 0 && notional >= b.MaxNotional {
		return false
	}
	return true
}

// QueryOptions 是一次账本查询的过滤条件与预算。
type QueryOptions struct {
	// From 是成交时间下界（含）；零值表示不限。
	From time.Time
	// To 是成交时间上界（不含）；零值表示不限。
	To time.Time
	// Symbols 是标的白名单（空 = 全部）。
	Symbols []string
	// Algorithms 是算法白名单（空 = 全部；无算法单的空串可显式写入 ""）。
	Algorithms []string
	// Buckets 是规模分档（空 = DefaultSizeBuckets）。
	Buckets []SizeBucket
	// TimeBudget 是查询预算（0 = 不限）。超出预算即降级为日聚合。
	TimeBudget time.Duration
}

// SlippageStat 是一组成交的滑点统计。
type SlippageStat struct {
	// Known 表示至少有一条成交可算滑点。
	Known bool
	// Count 是参与均值的成交笔数。
	Count int
	// AvgBps 是算术平均（方向取号，正 = 成本）。
	AvgBps float64
	// Undetermined 是 arrival_price 未覆盖、无法算滑点的笔数。
	Undetermined int
}

// QueryRow 是一行查询结果（一个标的 / 一个算法 / 一个规模档 / 一个交易日）。
type QueryRow struct {
	// Key 是该行的分组键。
	Key string
	// Fills 是成交笔数。
	Fills int
	// Quantity / Notional / Fee 是数量合计、成交额合计、费用合计。
	Quantity float64
	Notional float64
	Fee      float64
	// Slippage 是相对 arrival_price 的滑点统计。
	Slippage SlippageStat
}

// QueryReport 是一次查询的完整结果。
type QueryReport struct {
	// Degraded 表示查询因超预算降级为「只读日聚合」。
	Degraded bool
	// Days 是降级时给出的日聚合（非降级时为空）。
	Days []DailyAggregate
	// Symbols / Algorithms / Buckets 是按三种维度切出的行（降级时只填 Buckets 之外的全量合计）。
	Symbols    []QueryRow
	Algorithms []QueryRow
	Buckets    []QueryRow
	// Total 是过滤后的全量合计。
	Total QueryRow
}

// Query 在账本上执行一次切片查询。
func (b *Book) Query(ctx context.Context, opts QueryOptions) (QueryReport, error) {
	started := time.Now()
	buckets := opts.Buckets
	if len(buckets) == 0 {
		buckets = DefaultSizeBuckets
	}

	fills := b.Fills()
	orders := make(map[string]OrderLedgerEntry, len(fills))
	b.mu.RLock()
	for _, fill := range fills {
		if order, ok := b.orders[fill.OrderID]; ok {
			orders[fill.OrderID] = order
		}
	}
	b.mu.RUnlock()

	filtered := make([]FillLedgerEntry, 0, len(fills))
	for _, fill := range fills {
		if !matchTime(fill.FilledAt, opts.From, opts.To) {
			continue
		}
		if !matchList(fill.Symbol, opts.Symbols) {
			continue
		}
		if !matchList(orders[fill.OrderID].Algorithm, opts.Algorithms) {
			continue
		}
		filtered = append(filtered, fill)
	}

	// 预算是「跑不完就降级」，所以每 256 条检查一次时钟（逐条检查会让
	// 一次 1ms 预算的查询把时间全花在时钟上）。ctx 的截止时间同样按降级处理：
	// 「到点了没跑完」是宁可少给，不是出错。
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return degradedReport(filtered), nil
	}
	if opts.TimeBudget > 0 {
		for i := range filtered {
			if i%256 == 0 && time.Since(started) > opts.TimeBudget {
				return degradedReport(filtered), nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return degradedReport(filtered), nil
		}
		return QueryReport{}, fmt.Errorf("ledger: 查询被取消: %w", err)
	}

	report := QueryReport{
		Symbols:    []QueryRow{},
		Algorithms: []QueryRow{},
		Buckets:    []QueryRow{},
	}
	symbolRows := map[string]*QueryRow{}
	algoRows := map[string]*QueryRow{}
	bucketRows := make([]*QueryRow, len(buckets))
	for i, bucket := range buckets {
		bucketRows[i] = &QueryRow{Key: bucket.Name}
	}

	for _, fill := range filtered {
		order := orders[fill.OrderID]
		notional := fill.Price * fill.Quantity
		bps, slipOK := fillSlippageBps(fill, order.ArrivalPrice)
		addFill(&report.Total, fill, notional, bps, slipOK)
		addFill(ensureRow(symbolRows, fill.Symbol), fill, notional, bps, slipOK)
		addFill(ensureRow(algoRows, order.Algorithm), fill, notional, bps, slipOK)
		for i, bucket := range buckets {
			if bucket.Contains(notional) {
				addFill(bucketRows[i], fill, notional, bps, slipOK)
			}
		}
	}

	report.Symbols = sortedRows(symbolRows)
	report.Algorithms = sortedRows(algoRows)
	for _, row := range bucketRows {
		report.Buckets = append(report.Buckets, *row)
	}
	return report, nil
}

// RetentionPolicy 是账本热/冷分界。
type RetentionPolicy struct {
	// KeepDays 是热数据保留天数（成交时间在 `now - KeepDays` 之后为热）。
	KeepDays int
}

// RetentionSplit 是保留策略的分类结果（只分类，不删除）。
type RetentionSplit struct {
	// Hot 是保留窗内的成交。
	Hot []FillLedgerEntry
	// Archive 是超出保留窗、应由归档作业搬运的成交。
	Archive []FillLedgerEntry
}

// Split 按保留窗把成交流分成热/归档两段。
//
// `KeepDays <= 0` 直接拒绝：零天保留等于「把账本清空」，那不该是配置笔误的
// 后果。归档顺序与输入一致（调用方可以按原序回放）。
func (p RetentionPolicy) Split(now time.Time, fills []FillLedgerEntry) (RetentionSplit, error) {
	if p.KeepDays <= 0 {
		return RetentionSplit{}, fmt.Errorf("%w: 保留天数必须 > 0（当前 %d）", ErrEntryInvalid, p.KeepDays)
	}
	if now.IsZero() {
		return RetentionSplit{}, fmt.Errorf("%w: 保留策略需要显式的 now（不用墙钟隐式取时）", ErrEntryInvalid)
	}
	cutoff := now.AddDate(0, 0, -p.KeepDays)
	var out RetentionSplit
	for _, fill := range fills {
		if fill.FilledAt.Before(cutoff) {
			out.Archive = append(out.Archive, fill)
			continue
		}
		out.Hot = append(out.Hot, fill)
	}
	return out, nil
}

// degradedReport 把已过滤的成交压成日聚合（超预算时的只读出口）。
func degradedReport(fills []FillLedgerEntry) QueryReport {
	report := QueryReport{Degraded: true, Days: AggregateDaily(fills)}
	for _, agg := range report.Days {
		report.Total.Fills += agg.Fills
		report.Total.Quantity += agg.BuyQty + agg.SellQty
		report.Total.Notional += agg.BuyNotional + agg.SellNotional
		report.Total.Fee += agg.Fee
	}
	// 降级结果不宣称滑点：逐笔 arrival_price 没有参与聚合，算不出均值就
	// 如实留空（`Slippage.Known=false`），而不是给一个看起来完整的 0。
	report.Total.Slippage = SlippageStat{Undetermined: report.Total.Fills}
	return report
}

// addFill 把一条成交加进一行统计；`slipOK=false` 表示该笔滑点不可算。
func addFill(row *QueryRow, fill FillLedgerEntry, notional, bps float64, slipOK bool) {
	row.Fills++
	row.Quantity += fill.Quantity
	row.Notional += notional
	row.Fee += fill.Fee
	stat := &row.Slippage
	if !slipOK {
		stat.Undetermined++
		return
	}
	total := stat.AvgBps*float64(stat.Count) + bps
	stat.Count++
	stat.Known = true
	stat.AvgBps = total / float64(stat.Count)
}

// fillSlippageBps 用订单的 arrival_price 与成交价算单笔滑点（bps，正=成本）。
// arrival 未覆盖时返回 ok=false（不得用 0 顶替，ADR-048 D5）。
func fillSlippageBps(fill FillLedgerEntry, arrival PriceObservation) (float64, bool) {
	if !arrival.Known() {
		return 0, false
	}
	return fill.Side.sign() * (fill.Price - arrival.Value) / arrival.Value * bpsPerUnit, true
}

// ensureRow 取（或新建）一个分组行。
func ensureRow(rows map[string]*QueryRow, key string) *QueryRow {
	if row, ok := rows[key]; ok {
		return row
	}
	row := &QueryRow{Key: key}
	rows[key] = row
	return row
}

// sortedRows 按键升序导出分组行（报告必须可 diff）。
func sortedRows(rows map[string]*QueryRow) []QueryRow {
	keys := make([]string, 0, len(rows))
	for key := range rows {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]QueryRow, 0, len(keys))
	for _, key := range keys {
		out = append(out, *rows[key])
	}
	return out
}

// matchTime 判断时间是否落在 [from, to)（零值表示该边界不限）。
func matchTime(at, from, to time.Time) bool {
	if !from.IsZero() && at.Before(from) {
		return false
	}
	if !to.IsZero() && !at.Before(to) {
		return false
	}
	return true
}

// matchList 判断值是否在白名单内（空名单 = 全部）。
func matchList(value string, allow []string) bool {
	if len(allow) == 0 {
		return true
	}
	for _, candidate := range allow {
		if candidate == value {
			return true
		}
	}
	return false
}
