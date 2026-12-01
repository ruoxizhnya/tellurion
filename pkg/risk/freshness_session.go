package risk

// V-42.P4 否决类第一道「输入新鲜度」的**判据**（E-V42-7）。
//
// `freshness.go` 判的是「两个时戳之间差多少墙钟」；它回答不了手工单真正的问题：
// **这个价是多少个交易小时之前的**。同一句话在周末与盘中含义完全不同 —— 周五 15:00 的
// 收盘价，周六上午看只「过了一夜」，周一 10:00 看却已经过了四个交易小时。按墙钟算，
// 前者 18 小时、后者 67 小时，两条都判错。本文件把判据换成**交易时钟**。
//
// ─── 三个必答项（2026-12-01 裁决）────────────────────────────────────
//
//	① 多旧算陈旧 —— **两条上界，同时满足才算新鲜**：
//	     `MaxTradingAge`（交易龄）+ `MaxWallAge`（墙钟龄）。**都不给默认值**：零值不是
//	     「用默认」，是配置错，`Validate` 直接拒。理由与本金/滑点同源：默认值一旦存在，
//	     就没人再想「这条链路该用多旧的数据」。
//	② 按交易日还是按墙钟 —— **两个都判，各拦一类**。交易时钟拦「盘中拿了个上午的价」；
//	   墙钟拦「跨休市拿了个节前的价」。只判前者会把「节前收盘价在节后开市那一刻」判成
//	   新鲜（那时交易龄恰为 0，因为休市期间不流动）—— 那正是这道门要防的事。
//	③ 非交易时段怎么算 —— 对**交易龄**不流动：周五收盘价到周六上午交易龄是 0（那已经
//	   是最近可得的价格），到周一 10:00 才是 1 小时。但**墙钟照走**，于是「长假前的价」
//	   由 `MaxWallAge` 兜住，不会被「交易龄 0」洗成新鲜。
//
// ─── 时戳来源与冲突仲裁 ────────────────────────────────────────────
//
// 时戳只来自**产出被采纳价格的那个源**（`ReferenceQuote` 的同源纪律）：持仓行的现价 →
// 结构上无时戳（`SourceBrokerPosition`）；行情快照 → `Quote.Timestamp`；K 线 → `VisibleAt`。
// **两个来源不一致时，以产出被采纳价格的那个源为准**，另一个源不参与判定 —— 不做事后
// 「取更晚的那个」折中：那等于用一个从未与价格同时成立的事实去给这份价背书。
//
// 时钟纪律：只接受调用方给的显式时刻，不读 `time.Now`（ADR-044 D3）。

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

// 错误哨兵。三种「不可判」都拒绝执行，**都不等于新鲜**：调用方用 `errors.Is` 区分
// 「日历读不到」「日历不认识这一天」「日历与行情源互相矛盾」，读面据此如实点名。
var (
	// ErrFreshnessUndecidable：缺 as-of / 缺决策时刻 —— 没有这两个时刻就没有交易龄可算。
	ErrFreshnessUndecidable = errors.New("risk: 输入新鲜度不可判 —— 不可判不等于新鲜，拒绝执行")
	// ErrCalendarUnavailable：交易日历取数失败。缺日历就无法把墙钟折成交易时钟。
	ErrCalendarUnavailable = errors.New("risk: 交易日历取数失败 —— 缺日历不能按自然日计龄，拒绝执行")
	// ErrCalendarDayUnknown：决策日是工作日，但日历里没有它。
	//
	// 取数口只返回窗口内**存在**的交易日，「当天休市」与「日历还没同步到当天」在它上面
	// 长得一样。两者都不可判：后者若放行，会把一个本该按交易日计龄的窗口折成 0。
	ErrCalendarDayUnknown = errors.New("risk: 交易日历不含决策日 —— 无法区分「休市」与「日历未同步」，拒绝执行")
	// ErrCalendarContradiction：as-of 落在某工作日的盘中，日历却说那天不交易。
	//
	// 这是**日历与行情源互相矛盾**：不可能既有一笔盘中价、又当天休市。此时无论按哪边算
	// 都是在猜，故不可判。
	ErrCalendarContradiction = errors.New("risk: 日历与行情源矛盾 —— 时戳落在工作日盘中、日历却说不交易，拒绝执行")
)

// TradingCalendar 只回答「给我这段窗口里真实存在的交易日」。
//
// 结构化满足 `marketdata.Provider` / `marketdata.DataAdapter`（二者都有
// `GetTradingDays(ctx, start, end)`），装配层直接传现有取数口即可，不为新鲜度另建日历。
//
// 刻意**不用** `CheckCalendarExists`：那个口子只回答「窗口内有任意一行吗」，周末窗口返回
// false，无法区分「休市」与「日历缺失」，拿它当覆盖判定会把周末判成不可判。
type TradingCalendar interface {
	GetTradingDays(ctx context.Context, start, end time.Time) ([]time.Time, error)
}

// Session 是一个交易时段，用「距当日零点的偏移」表达（不含日期，日期由交易日给出）。
//
// 用偏移而不是 `time.Time`：时段是**市场制度**（09:30–11:30 / 13:00–15:00），不该带日期，
// 也不该带时区；时区由 `SessionFreshnessConfig.Location` 统一提供。
type Session struct {
	Start time.Duration
	End   time.Duration
}

// DefaultSessions 返回 A 股连续竞价的两个时段：09:30–11:30、13:00–15:00。
//
// 它只是**推荐值**，不是隐式默认：`SessionFreshnessConfig.Sessions` 为空时 `Validate`
// 拒绝装配，调用方必须显式选择（集合竞价、盘后固定价格交易要不要算，是制度问题，
// 不该由库替使用者拍板）。
func DefaultSessions() []Session {
	return []Session{
		{Start: 9*time.Hour + 30*time.Minute, End: 11*time.Hour + 30*time.Minute},
		{Start: 13 * time.Hour, End: 15 * time.Hour},
	}
}

// MarketLocation 返回 A 股的墙钟时区（Asia/Shanghai = UTC+08:00，1991 年后无夏令时）。
//
// 用固定偏移而不是 `time.LoadLocation("Asia/Shanghai")`：后者依赖宿主 tzdata，
// 在精简容器里会失败，而失败的处置只剩「退化成 UTC」——那会把 09:30 读成 17:30。
func MarketLocation() *time.Location {
	return time.FixedZone("CST", 8*60*60)
}

// SessionFreshnessConfig 是交易时钟新鲜度的装配输入。
//
// 四个字段全部必填（`Validate` 逐项拒绝）：阈值、日历、时段、时区。少任何一项都无法
// 把墙钟折成交易时钟，而「折不出来」的唯一安全结论是拒绝。
type SessionFreshnessConfig struct {
	// MaxTradingAge 是允许的最大**交易龄**（只累计交易时段内的时长）。
	//
	// 没有默认值：0 或负数 ⇒ `Validate` 失败（配置没配 ≠ 拒绝一切，也不等于放行一切）。
	// 推荐值（按策略频率给，写进装配处的配置注释，不写进代码）：
	//   - 单日策略 / 盘中决策：30 交易分钟；
	//   - 日线策略：1 个交易日（4 交易小时）。
	//
	// 它**不是**唯一的陈旧判据：休市期间交易时钟不流动，节前收盘价在节后开市那一刻
	// 交易龄恰为 0。那一档由 `MaxWallAge` 兜住，见 `Check`。
	MaxTradingAge time.Duration
	// MaxWallAge 是允许的最大**墙钟龄**（`decision - asOf` 的真实时长，不看开不开市）。
	//
	// 为什么必须有第二条：交易时钟只累计开市时间，于是「节前收盘价在节后开市那一刻」
	// 的交易龄是 0 —— 按交易龄判它最「新鲜」，而这正是本门要拦的东西。墙钟龄不看
	// 交易所开不开门：过了多久就是多久，于是「长假/停牌期间根本没有新价」不再被洗成新鲜。
	//
	// 两条都必填、都不给默认值；同一份价必须**同时**满足 `交易龄 ≤ MaxTradingAge`
	// 与 `墙钟龄 ≤ MaxWallAge` 才算新鲜。
	//
	// 推荐值（写进装配处配置，不写进代码）：
	//   - 日线：`MaxTradingAge: 4h` + `MaxWallAge: 72h`。72h 不是拍的：周五 15:00 收盘价到
	//     周一 09:30 开盘已经 66.5 小时，上界若小于它，**每个周一开盘都会被判陈旧**
	//     （那是「拦周一」而不是「拦陈旧」）。3 天容得下常规周末，容不下「周末 + 额外休市日」
	//     与国庆/春节这类长假 —— 后者正是要拦的。
	//   - 单日策略：`MaxTradingAge: 30m` + `MaxWallAge: 8h`（隔夜即陈旧）。
	MaxWallAge time.Duration
	// Calendar 是交易日历取数口（必填）。
	Calendar TradingCalendar
	// Sessions 是交易时段（必填，通常用 `DefaultSessions()`）。
	Sessions []Session
	// Location 是市场墙钟时区（必填，通常用 `MarketLocation()`）。
	Location *time.Location
}

// Validate 校验装配是否可用。
func (c SessionFreshnessConfig) Validate() error {
	if c.MaxTradingAge <= 0 {
		return fmt.Errorf(
			"risk: 新鲜度阈值 MaxTradingAge 必须为正，得到 %v —— 0 不是「用默认」而是没配（默认值一存在，就没人再问「这条链路该用多旧的数据」）",
			c.MaxTradingAge)
	}
	if c.MaxWallAge <= 0 {
		return fmt.Errorf(
			"risk: 墙钟上界 MaxWallAge 必须为正，得到 %v —— 只判交易龄会放过「节前收盘价在节后开市」这类输入（那一刻交易龄恰为 0），这条上界不是可选项",
			c.MaxWallAge)
	}
	if c.Calendar == nil {
		return fmt.Errorf("risk: 新鲜度判据需要交易日历 —— 缺日历只能按墙钟计龄，周末/隔夜会把新鲜价判成陈旧")
	}
	if c.Location == nil {
		return fmt.Errorf("risk: 新鲜度判据需要市场时区 —— 缺时区会把 09:30 读成别的时刻")
	}
	if len(c.Sessions) == 0 {
		return fmt.Errorf("risk: 新鲜度判据需要显式交易时段（例如 DefaultSessions()）—— 空集合会让任何窗口的交易龄都算成 0")
	}
	ordered := c.sessions()
	for i, s := range ordered {
		if s.Start < 0 || s.End > 24*time.Hour || s.Start >= s.End {
			return fmt.Errorf("risk: 交易时段非法 [%v, %v) —— 必须落在 [0, 24h) 且 Start < End", s.Start, s.End)
		}
		if i > 0 && ordered[i-1].End > s.Start {
			return fmt.Errorf("risk: 交易时段重叠 [%v, %v) 与 [%v, %v) —— 重叠会把同一段时间计龄两次",
				ordered[i-1].Start, ordered[i-1].End, s.Start, s.End)
		}
	}
	return nil
}

// sessions 返回按开始时刻排序的时段副本（不改调用方的切片）。
func (c SessionFreshnessConfig) sessions() []Session {
	out := make([]Session, len(c.Sessions))
	copy(out, c.Sessions)
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// TradingAge 计算 `[asOf, decision]` 之间的**交易龄**：只累计落在交易日交易时段内的时长。
//
// 三种情况返回错误（全部「不可判」，不是「新鲜」）：
//   - 缺 as-of 或缺决策时刻（`ErrFreshnessUndecidable`）；
//   - 日历取数失败（`ErrCalendarUnavailable`）；
//   - 决策日是工作日却不在日历里（`ErrCalendarDayUnknown`）、或 as-of 落在工作日盘中而
//     该日不在日历里（`ErrCalendarContradiction`）。
//
// 未来时戳同样拒绝（前视泄漏不是「更新鲜」）。窗口内的非交易日**不加龄**：周末与节假日
// 没有价格可以更新，把这段时间算成「陈旧」等于惩罚休市。
//
// **它只算交易龄，本身不构成新鲜判定**：休市期间不流动 ⇒ 节前收盘价在节后开市那一刻
// 交易龄是 0。判据入口是 `Check`（同时比墙钟龄 `MaxWallAge`）。
func (c SessionFreshnessConfig) TradingAge(ctx context.Context, asOf, decision time.Time) (time.Duration, error) {
	if err := c.Validate(); err != nil {
		return 0, err
	}
	if asOf.IsZero() {
		return 0, fmt.Errorf("risk: 参考价缺 as-of —— 缺时戳不等于新鲜，交易龄无从起算（%w）", ErrFreshnessUndecidable)
	}
	if decision.IsZero() {
		return 0, fmt.Errorf("risk: 新鲜度判定缺少决策时刻 —— 零值会被读成 0001-01-01（%w）", ErrFreshnessUndecidable)
	}

	loc := c.Location
	a, d := asOf.In(loc), decision.In(loc)
	if a.After(d) {
		return 0, fmt.Errorf(
			"risk: 参考价 as-of %s 晚于决策时刻 %s —— 未来时戳是口径错位（前视泄漏），不是「更新鲜」",
			a.Format(time.RFC3339), d.Format(time.RFC3339))
	}

	firstDay, lastDay := calDate(a), calDate(d)
	days, err := c.Calendar.GetTradingDays(ctx, firstDay, lastDay)
	if err != nil {
		return 0, fmt.Errorf("risk: 查交易日历 [%s, %s] 失败（%w）：%v",
			firstDay.Format("2006-01-02"), lastDay.Format("2006-01-02"), ErrCalendarUnavailable, err)
	}
	open := make(map[string]bool, len(days))
	for _, day := range days {
		open[day.In(loc).Format("2006-01-02")] = true
	}

	// 决策日是工作日却不在日历里：无法区分「休市」与「日历未同步」（见 ErrCalendarDayUnknown）。
	decisionKey := d.Format("2006-01-02")
	if isWeekday(d) && !open[decisionKey] {
		return 0, fmt.Errorf("%w（决策日 %s 是工作日，日历却没有这一天；窗口内共 %d 个交易日）",
			ErrCalendarDayUnknown, decisionKey, len(days))
	}
	// as-of 落在工作日盘中却不在日历里：日历与行情源互相矛盾（见 ErrCalendarContradiction）。
	asOfKey := a.Format("2006-01-02")
	if isWeekday(a) && !open[asOfKey] && c.inSession(a) {
		return 0, fmt.Errorf("%w（as-of %s 落在盘中，日历却说 %s 不交易；窗口内共 %d 个交易日）",
			ErrCalendarContradiction, a.Format(time.RFC3339), asOfKey, len(days))
	}

	var age time.Duration
	for key := range open {
		// 日历取数口已经按窗口过滤；这里再夹一次，挡「返回全量日历」的实现。
		if key < asOfKey || key > decisionKey {
			continue
		}
		dayStart := dayStartOf(key, loc)
		for _, s := range c.sessions() {
			age += overlap(dayStart.Add(s.Start), dayStart.Add(s.End), a, d)
		}
	}
	return age, nil
}

// Check 是新鲜度的**唯一判据入口**：先校验这份价可判，再算交易龄比阈值，最后比墙钟龄。
//
// 两条上界缺一不可（`MaxTradingAge` 拦「盘中拿了上午的价」，`MaxWallAge` 拦「跨休市
// 拿了节前的价」）。顺序刻意如此：时戳缺失/未来时不进入计龄 —— 「不可判」不该被任何
// 后续步骤改写成「新鲜」或「过期」（那是两种截然不同的结论，且都能被读面当成硬事实）。
//
// 顺序刻意如此：时戳缺失/未来时不进入计龄 —— 「不可判」不该被任何后续步骤改写成
// 「新鲜」或「过期」（那是两种截然不同的结论，且都能被读面当成硬事实）。
func (c SessionFreshnessConfig) Check(ctx context.Context, q ReferenceQuote, decision time.Time) error {
	if err := q.Validate(decision); err != nil {
		return err
	}
	age, err := c.TradingAge(ctx, q.AsOf, decision)
	if err != nil {
		return err
	}
	if age > c.MaxTradingAge {
		return fmt.Errorf(
			"risk: 参考价过期（来源 %q，as-of %s，决策 %s，交易时钟已过 %s > 上限 %s）—— 拒绝执行（V-42.P4 输入新鲜度，E-V42-7）",
			q.Source, q.AsOf.In(c.Location).Format(time.RFC3339), decision.In(c.Location).Format(time.RFC3339),
			age, c.MaxTradingAge)
	}
	// 墙钟腿：休市期间交易时钟不流动，所以「节前的价」只能由这一条抓到。
	// 两条都满足才算新鲜 —— 交易龄小不等于新鲜（长假后第一笔就是这种形状）。
	if wall := decision.In(c.Location).Sub(q.AsOf.In(c.Location)); wall > c.MaxWallAge {
		return fmt.Errorf(
			"risk: 参考价墙钟过期（来源 %q，as-of %s，决策 %s，墙钟已过 %s > 上限 %s）—— 跨休市仍然算龄，交易龄小不等于新鲜，拒绝执行（V-42.P4 输入新鲜度，E-V42-7）",
			q.Source, q.AsOf.In(c.Location).Format(time.RFC3339), decision.In(c.Location).Format(time.RFC3339),
			wall, c.MaxWallAge)
	}
	return nil
}

// inSession 报告某时刻是否严格落在某个交易时段内（左闭右开：收盘那一刻不算盘中）。
func (c SessionFreshnessConfig) inSession(t time.Time) bool {
	dayStart := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	for _, s := range c.sessions() {
		if !t.Before(dayStart.Add(s.Start)) && t.Before(dayStart.Add(s.End)) {
			return true
		}
	}
	return false
}

// calDate 把任意时刻折成「它所在市场日历日的 UTC 零点」—— 与 PG `DATE` 的扫描形态
// （以及 `turnover.NormalizeDate` 的口径）一致，避免把 CST 零点当成 UTC 零点查询。
func calDate(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// dayStartOf 把 `2006-01-02` 还原成该日在市场时区的零点。
func dayStartOf(key string, loc *time.Location) time.Time {
	parsed, err := time.ParseInLocation("2006-01-02", key, loc)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

// isWeekday 报告是否周一至周五（节假日仍算工作日：它与「休市」的区别要靠日历证实）。
func isWeekday(t time.Time) bool {
	switch t.Weekday() {
	case time.Saturday, time.Sunday:
		return false
	default:
		return true
	}
}

// overlap 返回 `[start, end)` 与 `[lo, hi]` 的交集时长（无交集为 0）。
func overlap(start, end, lo, hi time.Time) time.Duration {
	if start.Before(lo) {
		start = lo
	}
	if end.After(hi) {
		end = hi
	}
	if !end.After(start) {
		return 0
	}
	return end.Sub(start)
}
