package turnover

// V-35.P3 的**记账源**：日度换手预算的「今日已用多少」从哪来（E-V35-4）。
//
// 缺陷现场（2026-12-01 实测）：`risk.TurnoverBudget` 在生产链路里从未
// `Reset` 也从未 `Consume`，所以换手门对每一笔真实下单一律以「未初始化」
// 拒绝（`risk/turnover_budget.go` 的 `Consume` / `ClipToBudget`）。缺的不是
// 接线，是**账**：没有任何地方回答「这个账户、这个交易日，已经成交了多少」。
//
// 本包只做记账源与读面，**不做闸门裁决**，也不往 `pkg/risk` 的订单链上接
// （接线统一另立一单，避免与 `pkg/risk` 的并行改动撞车）。四个必答项：
//
//	① 交易日历从哪来 —— **已有，不新建**。core 的 `public.trading_calendar`
//	   已随 SVC-CORE-DATA-RETIRE 退役（owner = 数据服务），core 侧既有取数口
//	   是 `marketdata.Provider.GetTradingDays(ctx,start,end)`（装配点
//	   `cmd/analysis/setup.go` 的 `dataAdapter.GetTradingDays`）。本包只声明
//	   一个**结构化**窄接口 `TradingCalendar`，由装配层注入；`marketdata.Provider`
//	   / `marketdata.DataAdapter` 无需改动即满足它。**不建第二份日历，也不拿
//	   工作日冒充交易日**。
//	② 记账粒度 —— **成交（fill）级、账户作用域、只增**。不是订单意图：订单
//	   会撤、会部分成交，而换手是**已成交名义额**。幂等键 = `(账户, 交易日,
//	   FillRef)`，同一笔成交被回执/重试重复上报时只记一次。
//	③ 重启恢复 —— 已用额度从**存储**读（`SUM(fills.notional)`），不由内存
//	   恢复。日账行冻结当日权益与口径，重启不会把额度改成 0（归零等于额度
//	   凭空恢复），也不会因配置漂移把当日额度变大。
//	④ 读不到账 —— **拒绝（fail-closed）**，且区分「未开账」与「读失败」。
//	   放行等于「数据库抖一下就静默摘掉当天唯一的换手约束」，与
//	   `TurnoverBudget` 自身「未初始化 ⇒ 拒绝、无预算 ≠ 无约束」同一条纪律；
//	   也与「读不到 ≠ 没有」一致：`ErrDayNotOpened` 表示**没记**，不是**用了 0**。
//
// 记账源不替闸门做「超预算即拒」：成交发生之后才记账，拒绝入账只会让一笔
// 真实的换手在重启后消失（少记比多记更危险）。超限的事实由读面如实给出
// （`Used > Limit`、`Remaining() == 0`、`Exhausted()`），由闸门在**下单前**
// 拒绝下一笔。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// 错误哨兵。装配与读面各一组，调用方用 errors.Is 区分「没配」「没记」「没这一天」。
var (
	// ErrLedgerNotConfigured：记账源未装配。没有账本就没有当日已用额度 ——
	// 与「nil 换手预算 ⇒ 装配失败」同口径，必须 fail-closed。
	ErrLedgerNotConfigured = errors.New("turnover: 记账源未装配 —— 没有账本就没有当日已用额度，拒绝放行")
	// ErrCalendarNotConfigured：交易日历未装配。缺日历就无法判定交易日，
	// 不得退化成「每个自然日都是交易日」。
	ErrCalendarNotConfigured = errors.New("turnover: 交易日历未装配 —— 拒绝开账（不得把自然日当交易日）")
	// ErrTradeDateNotOnCalendar：日历不含该日期。
	//
	// 这个错误**刻意不区分**「当日休市」与「日历还没同步到当日」：两者在
	// 取数口上长得一样（`GetTradingDays` 只返回窗口内**存在**的交易日），
	// 而两者的正确处置都是拒绝开账 —— 后者若放行，会用一个本不该存在的
	// 交易日开出一份新额度。
	ErrTradeDateNotOnCalendar = errors.New("turnover: 交易日历不含该日期 —— 拒绝开账（无法区分「当日休市」与「日历未覆盖当日」，两者都不放行）")
	// ErrDayNotOpened：当日账未开。**读不到账 ≠ 当日已用为 0**：前者是「没记」，
	// 后者是一个会被当成「额度还没动」的结论。
	ErrDayNotOpened = errors.New("turnover: 当日换手账未开 —— 读不到账不等于额度为 0，拒绝放行")
	// ErrDayAlreadyOpened：当日账已开，但本次开账给的权益或口径与已记的不一致。
	// 允许改写等于允许「重启时用一份新权益把当日额度变大」。
	ErrDayAlreadyOpened = errors.New("turnover: 当日换手账已开且权益/口径与本次不一致 —— 拒绝改写（重启不得改变当日额度）")
)

// 成交方向（记账口径，不参与裁决）。
const (
	SideBuy  = "buy"
	SideSell = "sell"
)

// DayKey 是一条日账的身份：账户 + **交易日**。
//
// 交易日必须是日历裁决过的日期，不是自然日：周末/节假日不开账（见
// `Source.Open`）。跨日重置不靠「发现日期变了就清空」，而是**换一把键** ——
// 新交易日是一行新账，旧账原样留在库里可审计。
type DayKey struct {
	AccountID string
	TradeDate time.Time
}

// OpenRequest 是「按交易日开账」的请求：当日权益 + 当日口径。
//
// `Equity` 是**账户事实**（组合状态机给出），不是从成交额反推的；`DailyFraction`
// 是当日生效的换手上限比例。两者在开账时冻结进行，之后的重启只能读回，
// 不能改写（`ErrDayAlreadyOpened`）。
type OpenRequest struct {
	Day           DayKey
	Equity        float64
	DailyFraction float64
	OpenedBy      string
}

// FillRequest 是一笔已成交的换手（成交后记账）。
type FillRequest struct {
	Day      DayKey
	FillRef  string
	Symbol   string
	Side     string
	Notional float64
	FilledAt time.Time
}

// DayState 是读面：某一账户某一交易日的账。
//
// `Used` 是**存储里实际记下的成交额之和**，不是内存计数；进程重启后读回同一值。
type DayState struct {
	Day           DayKey
	Equity        float64
	DailyFraction float64
	OpenedAt      time.Time
	Used          float64
}

// Limit 返回当日额度（权益 × 当日口径）。
func (s DayState) Limit() float64 {
	if s.Equity <= 0 || s.DailyFraction <= 0 {
		return 0
	}
	return s.Equity * s.DailyFraction
}

// Remaining 返回当日剩余额度（不小于 0）。
func (s DayState) Remaining() float64 {
	remaining := s.Limit() - s.Used
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Exhausted 报告当日额度是否已用尽（含超限：超限是事实，不是错误）。
func (s DayState) Exhausted() bool {
	return s.Used >= s.Limit()
}

// Ledger 是记账面的存储端口：开账 / 记账 / 读账。
//
// 实现方必须保证：
//   - 开账幂等且**不接受改写**（同日重复开账只在权益与口径完全一致时成功）；
//   - 记账只在当日已开账时接受，同一 `FillRef` 重复上报只计一次；
//   - 读不到账返回 `ErrDayNotOpened`，**不得**返回零值 + nil。
type Ledger interface {
	OpenDay(ctx context.Context, req OpenRequest) (DayState, error)
	RecordFill(ctx context.Context, req FillRequest) (DayState, error)
	LoadDay(ctx context.Context, key DayKey) (DayState, error)
}

// TradingCalendar 只回答「给我这段窗口里真实存在的交易日」。
//
// 结构化满足 `marketdata.Provider` / `marketdata.DataAdapter`（二者都有
// `GetTradingDays(ctx, start, end)`），所以装配层直接传现有取数口即可，
// 不需要为账本再造一个日历源。
type TradingCalendar interface {
	GetTradingDays(ctx context.Context, start, end time.Time) ([]time.Time, error)
}

// Source 是记账源：在存储端口之上加**交易日历裁决**。
//
// 为什么日历裁决放在这里而不是存储里：存储不该知道「什么算交易日」，
// 那是数据面的口径；而「没有日历就不能开账」是源头的纪律。
type Source struct {
	ledger   Ledger
	calendar TradingCalendar
}

// NewSource 装配记账源。
//
// 缺账本或缺日历都在**装配期**失败，而不是等到第一笔单才失败：
// 与 `Guard`「nil 预算 ⇒ 装配失败，不得当成无约束」同一条取向。
func NewSource(ledger Ledger, calendar TradingCalendar) (*Source, error) {
	if ledger == nil {
		return nil, ErrLedgerNotConfigured
	}
	if calendar == nil {
		return nil, ErrCalendarNotConfigured
	}
	return &Source{ledger: ledger, calendar: calendar}, nil
}

// Open 按交易日开账：先判「这一天是不是交易日」，再落库。
//
// 日历取数失败同样拒绝（fail-closed）：取不到日历不等于「这天不交易」，
// 也不等于「这天随便开」。
func (s *Source) Open(ctx context.Context, req OpenRequest) (DayState, error) {
	if s == nil || s.ledger == nil {
		return DayState{}, ErrLedgerNotConfigured
	}
	if s.calendar == nil {
		return DayState{}, ErrCalendarNotConfigured
	}
	normalized, err := req.Normalized()
	if err != nil {
		return DayState{}, err
	}
	if err := s.requireTradingDay(ctx, normalized.Day.TradeDate); err != nil {
		return DayState{}, err
	}
	return s.ledger.OpenDay(ctx, normalized)
}

// EnsureOpen 是**惰性开账**：当日没开账就先开，已开账就原样读回。
//
// 补的是手工单路径的缺口：`Open` 假定调用方已经知道「今天还没开」，
// 而手工单没有那个调用方 —— 于是当日永远不开账，闸门只能一直以「未初始化」拒单。
// 合成一步但**不降低纪律**：
//   - 先过日历（与 `Open` 同一条路）：取数失败拒、日历不含当日拒，两者都**不落库**；
//   - 已开账 ⇒ 只读回并核对权益/口径，**不重开**：同日拿一份新权益重开会把当日
//     额度变大（`ErrDayAlreadyOpened`，与存储端同一条判据）；
//   - 未开账（`ErrDayNotOpened`）⇒ 才落一次开账；
//   - 读账的**其他**失败 ⇒ 拒，且不得退化成「读不到就当没开、去开一份」：
//     数据库抖一下就会把当日已用清零。
func (s *Source) EnsureOpen(ctx context.Context, req OpenRequest) (DayState, error) {
	if s == nil || s.ledger == nil {
		return DayState{}, ErrLedgerNotConfigured
	}
	if s.calendar == nil {
		return DayState{}, ErrCalendarNotConfigured
	}
	normalized, err := req.Normalized()
	if err != nil {
		return DayState{}, err
	}
	if err := s.requireTradingDay(ctx, normalized.Day.TradeDate); err != nil {
		return DayState{}, err
	}

	state, err := s.ledger.LoadDay(ctx, normalized.Day)
	switch {
	case err == nil:
		if state.Equity != normalized.Equity || state.DailyFraction != normalized.DailyFraction {
			return DayState{}, fmt.Errorf("%w（账户 %s / %s：已记 equity=%.10g fraction=%.10g，本次 equity=%.10g fraction=%.10g）",
				ErrDayAlreadyOpened, normalized.Day.AccountID, FormatDate(normalized.Day.TradeDate),
				state.Equity, state.DailyFraction, normalized.Equity, normalized.DailyFraction)
		}
		return state, nil
	case errors.Is(err, ErrDayNotOpened):
		return s.ledger.OpenDay(ctx, normalized)
	default:
		return DayState{}, fmt.Errorf("turnover: 惰性开账读账失败（%s/%s）：%w",
			normalized.Day.AccountID, FormatDate(normalized.Day.TradeDate), err)
	}
}

// RecordFill 记一笔成交。
//
// 不再查日历：能记账的前提是当日账已开，而开账时已经判过交易日；
// 每条成交都回查一次日历只会把「数据面抖动」引到成交记账路径上。
func (s *Source) RecordFill(ctx context.Context, req FillRequest) (DayState, error) {
	if s == nil || s.ledger == nil {
		return DayState{}, ErrLedgerNotConfigured
	}
	normalized, err := req.Normalized()
	if err != nil {
		return DayState{}, err
	}
	return s.ledger.RecordFill(ctx, normalized)
}

// Load 读当日账（读面）。未开账返回 `ErrDayNotOpened`，调用方必须拒绝而非当作 0。
func (s *Source) Load(ctx context.Context, key DayKey) (DayState, error) {
	if s == nil || s.ledger == nil {
		return DayState{}, ErrLedgerNotConfigured
	}
	normalized, err := key.normalized()
	if err != nil {
		return DayState{}, err
	}
	return s.ledger.LoadDay(ctx, normalized)
}

// requireTradingDay 用日历裁决交易日。
func (s *Source) requireTradingDay(ctx context.Context, day time.Time) error {
	days, err := s.calendar.GetTradingDays(ctx, day, day)
	if err != nil {
		return fmt.Errorf("turnover: 查交易日历失败（%s）：%w", FormatDate(day), err)
	}
	for _, d := range days {
		if sameDate(d, day) {
			return nil
		}
	}
	return fmt.Errorf("%w（%s：日历返回 %d 个交易日，不含当日）",
		ErrTradeDateNotOnCalendar, FormatDate(day), len(days))
}

// Normalized 校验并归一化开账请求（源与存储共用同一份校验，不各写一套）。
func (r OpenRequest) Normalized() (OpenRequest, error) {
	key, err := r.Day.normalized()
	if err != nil {
		return OpenRequest{}, err
	}
	if !positiveFinite(r.Equity) {
		return OpenRequest{}, fmt.Errorf("turnover: 开账必须给正权益（得到 %v）—— 预算算不出来不等于无预算", r.Equity)
	}
	if !(r.DailyFraction > 0 && r.DailyFraction <= 1) || !finite(r.DailyFraction) {
		return OpenRequest{}, fmt.Errorf("turnover: 日度换手比例必须落在 (0,1]，得到 %v", r.DailyFraction)
	}
	if strings.TrimSpace(r.OpenedBy) == "" {
		return OpenRequest{}, fmt.Errorf("turnover: 开账必须留操作人（谁开的当日额度）")
	}
	r.Day = key
	return r, nil
}

// Normalized 校验并归一化成交记账请求。
func (f FillRequest) Normalized() (FillRequest, error) {
	key, err := f.Day.normalized()
	if err != nil {
		return FillRequest{}, err
	}
	if strings.TrimSpace(f.FillRef) == "" {
		return FillRequest{}, fmt.Errorf("turnover: 成交记账必须带幂等键 fill_ref（否则重试会重复计一次换手）")
	}
	if strings.TrimSpace(f.Symbol) == "" {
		return FillRequest{}, fmt.Errorf("turnover: 成交记账必须带 symbol")
	}
	if !positiveFinite(f.Notional) {
		return FillRequest{}, fmt.Errorf("turnover: 成交名义额必须为正的有限值，得到 %v", f.Notional)
	}
	switch f.Side {
	case SideBuy, SideSell:
	default:
		return FillRequest{}, fmt.Errorf("turnover: 成交方向必须是 %q 或 %q，得到 %q", SideBuy, SideSell, f.Side)
	}
	f.Day = key
	return f, nil
}

func (k DayKey) normalized() (DayKey, error) {
	if strings.TrimSpace(k.AccountID) == "" {
		return DayKey{}, fmt.Errorf("turnover: 账户不能为空（换手预算是账户级口径）")
	}
	if k.TradeDate.IsZero() {
		return DayKey{}, fmt.Errorf("turnover: 换手账需要显式的交易日（零值会被读成 0001-01-01）")
	}
	return DayKey{AccountID: k.AccountID, TradeDate: NormalizeDate(k.TradeDate)}, nil
}

// NormalizeDate 把任意时刻折成「该时刻所在日历日的 UTC 零点」，与 PG 的 DATE 对齐。
//
// 取的是调用方时区里的年月日（`t.Date()`），不先把时刻换算成 UTC 再取日：
// 否则 `2026-12-01 00:30 +08:00` 会变成 `11-30`，把开账日记到前一天。
func NormalizeDate(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// FormatDate 是账面上统一的日期写法（日志与错误信息）。
func FormatDate(t time.Time) string {
	return NormalizeDate(t).Format("2006-01-02")
}

func sameDate(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func positiveFinite(v float64) bool {
	return v > 0 && finite(v)
}
