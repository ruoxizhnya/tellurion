package risk

// V-35.P3（E-V35-2）：**日度换手预算**（ADR-046 D5）。
//
// 要解决的问题：策略信号是「想持有什么」，它不知道今天已经成交了多少。没有预算时，
// 一天之内反复调仓会把换手推到远超设计上限的水平 —— 成本被摊进净值，事后只能看到
// 「这版策略比那版差」，看不到差在换手。
//
// 四条纪律：
//   - **按日记账，不按墙钟**：`Reset(day, equity)` 显式开启新交易日并给出当日权益，
//     不用 `time.Now`（同一份输入两次跑必须逐位一致，ADR-044 D3）；
//   - **重启不归零**：已用额度来自账本（`Restore` 回填、`Reconcile` 对照），
//     不是进程内存里的一个计数器从 0 起算；
//   - **与裁剪器同一入口**：`ClipToBudget` 走 `OrderChain.EvaluateClip`（换手 →
//     边界 → 流动性，顺序来自 `GateOrderSteps()`），调用方不需要自己把两套约束
//     拼起来，也就不会拼错；
//   - **预算不足不是「悄悄缩小」**：降级必须出现在 `ClipResult.Reasons` 里；连 1 股
//     都放不下时返回错误（`ErrTurnoverBudgetExceeded`），绝不静默丢单。
//
// 预算金额 = 当日权益 × DailyFraction。用权益比例而不是绝对金额：同一套参数在不同
// 规模的账户上都表达同一个换手强度。

import (
	"context"
	"fmt"
	"math"
	"time"
)

// ErrTurnoverBudgetExceeded 表示剩余预算连 1 股都放不下（拒绝而不是静默丢单）。
var ErrTurnoverBudgetExceeded = fmt.Errorf("risk: 当日换手预算已用尽 —— 该笔参数包不可执行（V-35.P3）")

// ErrTurnoverBudgetMismatch 表示账本读回的当日账与预算的**身份**不一致
// （交易日 / 当日权益 / 日度比例）。
//
// 允许写进去等于允许「重启时换一份权益（或一份新口径）把当日额度变大」：
// 当日额度在开账时冻结，之后的读回只能**原样**落到预算上。
var ErrTurnoverBudgetMismatch = fmt.Errorf("risk: 账本读回与预算身份不一致 —— 拒绝回填（重启不得改变当日额度）")

// ErrTurnoverBudgetDrift 表示内存已用额度与账本已用额度对不上。
//
// 两侧本是同一串成交的累加：差出一分钱就说明有一侧漏记或多记（成交没记账、
// 记账没落库、或者预算被别的路径改过）。不得各信一个，也不得自行挑大的。
var ErrTurnoverBudgetDrift = fmt.Errorf("risk: 内存已用额度与账本已用额度不一致（V-35.P3）")

// turnoverUsedEpsilon 是「已用额度」两侧对照的容差。
//
// 只吸收求和顺序带来的尾差（两侧各自把同一串 float64 相加）；一分钱的差异必须红，
// 所以取 1e-6，而不是把容差放成「一个最小价格变动」那种能吞掉真实缺口的量级。
const turnoverUsedEpsilon = 1e-6

// TurnoverBudget 是账户级日度换手预算。
type TurnoverBudget struct {
	dailyFraction float64
	day           time.Time
	equity        float64
	used          float64
	initialized   bool
}

// NewTurnoverBudget 构造预算；`dailyFraction` 是日度换手上限（权益比例，(0,1]）。
func NewTurnoverBudget(dailyFraction float64) (*TurnoverBudget, error) {
	if !positive(dailyFraction) || dailyFraction > 1 {
		return nil, fmt.Errorf("risk: 日度换手比例必须落在 (0,1]，得到 %v", dailyFraction)
	}
	return &TurnoverBudget{dailyFraction: dailyFraction}, nil
}

// DailyFraction 返回生效比例。
func (b *TurnoverBudget) DailyFraction() float64 { return b.dailyFraction }

// Reset 开启一个新的交易日：清空已用额度并记录当日权益。
//
// 权益必须为正 —— 预算算不出来时不能退化成「无预算」（与 ADT 未知同理）。
func (b *TurnoverBudget) Reset(day time.Time, equity float64) error {
	if day.IsZero() {
		return fmt.Errorf("risk: 换手预算需要显式的交易日（零值会被读成 0001-01-01）")
	}
	if !positive(equity) || !finite(equity) {
		return fmt.Errorf("risk: 换手预算需要正权益，得到 %v", equity)
	}
	b.day = day
	b.equity = equity
	b.used = 0
	b.initialized = true
	return nil
}

// Limit 返回当日预算上限（金额）；未初始化返回 0。
func (b *TurnoverBudget) Limit() float64 {
	if !b.initialized {
		return 0
	}
	return b.equity * b.dailyFraction
}

// Used 返回当日已用金额。
func (b *TurnoverBudget) Used() float64 { return b.used }

// Remaining 返回当日剩余金额（不小于 0）。
func (b *TurnoverBudget) Remaining() float64 {
	remaining := b.Limit() - b.used
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Consume 记一笔成交金额；超预算返回错误且**不记账**（拒绝不是部分记账）。
func (b *TurnoverBudget) Consume(notional float64) error {
	if !b.initialized {
		return fmt.Errorf("risk: 换手预算未初始化（缺当日权益）—— 无预算不等于无约束")
	}
	if !finite(notional) || notional < 0 {
		return fmt.Errorf("risk: 换手金额非法：%v", notional)
	}
	if notional > b.Remaining() {
		return fmt.Errorf("%w（剩余 %.2f，本次 %.2f）", ErrTurnoverBudgetExceeded, b.Remaining(), notional)
	}
	b.used += notional
	return nil
}

// ClipToBudget 走**裁剪类同一条链**（换手 → 边界 → 流动性），成功即记账。
//
// 顺序由 `GateOrderSteps()` 决定，本函数不再自己拼「先 Clip 再降级」：那正是
// 第二套顺序源（2026-12-01 裁决，ADR-046 补篇）。换手先于边界是**行为变化**：
// 同一笔请求同时超预算又超权重时，`Reasons` 首条现在是 `turnover_budget→…`。
//
// 降级是**可见的**：被预算削掉的量会在 `Reasons` 里留痕。预算连 1 股都放不下 ⇒
// `ErrTurnoverBudgetExceeded`（拒绝，不返回 0 股）。
func ClipToBudget(req ClipRequest, bounds Bounds, budget *TurnoverBudget) (ClipResult, error) {
	if budget == nil {
		return ClipResult{}, fmt.Errorf("risk: 缺换手预算 —— 未装配不等于无约束")
	}
	if !budget.initialized {
		return ClipResult{}, fmt.Errorf("risk: 换手预算未初始化（缺当日权益）—— 无预算不等于无约束")
	}
	chain := &OrderChain{
		bounds: bounds,
		budget: budget,
		configured: map[Gate]bool{
			GateTurnover: true, GateBounds: true, GateLiquidity: true,
		},
	}
	return chain.EvaluateClip(req, budget)
}

// LedgerDay 是账本里某一天的读回（与 `turnover.DayState` 同口径，字段一一对应）。
//
// `pkg/risk` 不 import `pkg/turnover`：预算是闸门侧的对象，账本是数据面的读面，
// 由装配层把 `DayState` 搬成这一份。两侧因此也不会把错误哨兵打通 —— 「账本没开账」
// 与「预算未初始化」是两句话，各自拒各自的。
type LedgerDay struct {
	Day           time.Time
	Equity        float64
	DailyFraction float64
	Used          float64
}

// TurnoverDayRequest 是「取当日换手账」的请求（读面端口入参）。
//
// `Equity` 是**当日额度的基数**：新交易日或本进程还没开过账时用请求权益；同日必须用
// 开账时冻结的那一份 —— 账本的契约是「同日开账只在权益与口径逐位一致时成功」，
// 换一份权益去读会被判成改写当日账（`ErrDayAlreadyOpened`）。
type TurnoverDayRequest struct {
	AccountID     string
	TradeDate     time.Time
	Equity        float64
	DailyFraction float64
}

// TurnoverDayReading 是当日账的读回（与 `turnover.DayState` 同口径，字段一一对应）。
//
// `Used` 必须是**库里 `SUM(notional)` 的实际值**，不是进程内存里的计数器；读不到就
// 返回错误，不得返回零值 + nil（零值会被读成「额度还没动」）。
type TurnoverDayReading struct {
	Day           time.Time
	Equity        float64
	DailyFraction float64
	Used          float64
}

// TurnoverLedger 是换手账的**读面**（真相在库，不在内存）。
//
// `EnsureDay` 是惰性开账：当日没开就先开，已开就原样读回。实现方必须保证
// 「未开账 / 读不到 / 日历不含当日」三种情形**各自返回错误**，不得折成零已用；
// 三种情形的区分（以及开账是否落库）属数据面口径，闸门只负责如实拒绝并点名。
//
// 为什么 `pkg/risk` 只声明端口、不 import `pkg/turnover`：预算是闸门侧的对象，
// 账本是数据面的读面，两侧错误哨兵不打通 —— 「账本没开账」与「预算未初始化」
// 是两句话，各自拒各自的。适配层在 `cmd/analysis/wiring`。
type TurnoverLedger interface {
	EnsureDay(ctx context.Context, req TurnoverDayRequest) (TurnoverDayReading, error)
}

// Restore 用账本读回**回填**当日预算：重启后的已用额度从库里的成交额之和起算，
// 而不是从 0 起算 —— 归零等于当日额度凭空恢复。
//
// 四条纪律：
//   - 未初始化时直接建立当日预算（这是重启的正常路径）；
//   - 已初始化且是**同一天**：权益必须与已冻结的逐位一致（`ErrTurnoverBudgetMismatch`），
//     换一份权益回填就是把当日额度悄悄变大；
//   - 已初始化且是**更早的交易日**：拒绝 —— 额度不得倒回已经用掉的那一天；
//   - 日度比例与预算自身口径不一致：拒绝 —— 比例也是开账时冻结的事实，配置漂移
//     同样会放大当日额度。
//
// `Used` 超过当日上限**照收**：超限成交已是既成事实（与账本「超限照记」同口径），
// 由 `Remaining()==0` / `Consume` 在下单前拒绝下一笔，而不是在回填时把事实改小。
func (b *TurnoverBudget) Restore(reading LedgerDay) error {
	if b == nil {
		return fmt.Errorf("risk: 缺换手预算 —— 未装配不等于无约束")
	}
	day, err := reading.normalized()
	if err != nil {
		return err
	}
	if reading.DailyFraction != b.dailyFraction {
		return fmt.Errorf("%w（当日口径已冻结为 %.10g，本次预算口径 %.10g）",
			ErrTurnoverBudgetMismatch, reading.DailyFraction, b.dailyFraction)
	}
	if b.initialized {
		switch {
		case sameBudgetDay(b.day, day):
			if b.equity != reading.Equity {
				return fmt.Errorf("%w（当日权益已冻结为 %.10g，本次回填 %.10g）",
					ErrTurnoverBudgetMismatch, b.equity, reading.Equity)
			}
		case day.Before(budgetDate(b.day)):
			return fmt.Errorf("%w（当前预算是 %s，回填的是更早的 %s）",
				ErrTurnoverBudgetMismatch,
				budgetDate(b.day).Format("2006-01-02"), day.Format("2006-01-02"))
		}
	}
	b.day = day
	b.equity = reading.Equity
	b.used = reading.Used
	b.initialized = true
	return nil
}

// Reconcile 用账本读回**核对**当前预算：交易日 / 权益 / 比例 / 已用四项都要对得上。
//
// 这是「内存里的已用与库内 `SUM(notional)` 不一致要红」的落点：成交记了账却没落库、
// 落了库却没记账、或预算被别的路径改过，都表现为 `ErrTurnoverBudgetDrift`。
// 核对**不改写**任何一侧 —— 改哪侧都要人裁决（库是成交事实，内存是闸门正在用的额度）。
func (b *TurnoverBudget) Reconcile(reading LedgerDay) error {
	if b == nil || !b.initialized {
		return fmt.Errorf("risk: 换手预算未初始化 —— 没有可核对的已用额度（无预算不等于无约束）")
	}
	day, err := reading.normalized()
	if err != nil {
		return err
	}
	if reading.DailyFraction != b.dailyFraction {
		return fmt.Errorf("%w（当日口径已冻结为 %.10g，本次预算口径 %.10g）",
			ErrTurnoverBudgetMismatch, reading.DailyFraction, b.dailyFraction)
	}
	if !sameBudgetDay(b.day, day) {
		return fmt.Errorf("%w（预算是 %s，账本是 %s）",
			ErrTurnoverBudgetMismatch, budgetDate(b.day).Format("2006-01-02"), day.Format("2006-01-02"))
	}
	if b.equity != reading.Equity {
		return fmt.Errorf("%w（预算权益 %.10g，账本权益 %.10g）",
			ErrTurnoverBudgetMismatch, b.equity, reading.Equity)
	}
	if math.Abs(b.used-reading.Used) > turnoverUsedEpsilon {
		return fmt.Errorf("%w（内存 %.6f，账本 %.6f，差 %.6f）",
			ErrTurnoverBudgetDrift, b.used, reading.Used, b.used-reading.Used)
	}
	return nil
}

// normalized 校验一份账本读回，并把交易日折成 UTC 零点（与 PG 的 DATE 对齐）。
func (r LedgerDay) normalized() (time.Time, error) {
	if r.Day.IsZero() {
		return time.Time{}, fmt.Errorf("risk: 账本读回缺交易日（零值会被读成 0001-01-01）")
	}
	if !positive(r.Equity) {
		return time.Time{}, fmt.Errorf("risk: 账本读回的当日权益必须为正的有限值，得到 %v", r.Equity)
	}
	if !finite(r.DailyFraction) || !(r.DailyFraction > 0 && r.DailyFraction <= 1) {
		return time.Time{}, fmt.Errorf("risk: 账本读回的日度比例必须落在 (0,1]，得到 %v", r.DailyFraction)
	}
	if !finite(r.Used) || r.Used < 0 {
		return time.Time{}, fmt.Errorf("risk: 账本读回的当日已用必须是非负有限值，得到 %v", r.Used)
	}
	return budgetDate(r.Day), nil
}

// budgetDate 把任意时刻折成「该时刻所在日历日的 UTC 零点」，只看调用方时区里的年月日。
func budgetDate(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func sameBudgetDay(a, b time.Time) bool { return budgetDate(a).Equal(budgetDate(b)) }
