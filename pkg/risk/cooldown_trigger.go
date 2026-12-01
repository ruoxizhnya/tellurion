package risk

// I-V35.P1 的**触发源**：什么事件该让某个键进入冷静期。
//
// ─── 判据（不是清单）──────────────────────────────────────────────
//
// 触发条件只有一条：
//
//	同一冷却键上，「已实现亏损」在最近 LossWindowDays 个**交易日**内累计
//	达到 LossThresholdBps（相对触发日权益，bps）⇒ 触发冷却 WindowDays 个交易日。
//
// 一条判据同时覆盖了「单笔大亏」与「连续小亏」两种直觉：一笔亏到阈值照样越线，
// 多笔小额亏损累加也会越线。它们不是两个维度，是同一个量的两个极端；拆成两个
// 维度只会让「谁先触发」在审计上无法归因（同一时刻两条规则都成立时记哪一条？）。
//
// ─── 为什么是它，而不是另外三种 ─────────────────────────────────
//
//   - **不用回撤越线**：回撤是**账户级**观测量，唯一口径归 `pkg/backtest/metrics`
//     与熔断接管（V-36，`breaker.go` 明确不重算净值）。拿同一个观测量去触发冷却，
//     两道门就绑在同一根指针上：熔断解除而冷却还在，或冷却先到期而熔断看起来
//     「没事」——互相掩盖，审计上分不清是哪道门在拦。
//   - **不用风控拒绝率异常**：拒绝率是「门在拦」的**结果**，不是「策略在亏」的
//     原因。用它触发冷却会让拒绝延长拒绝（自激）：参数配得越紧 → 拒得越多 →
//     冷却越久 → 越容易在解冻后挤单一笔再被拒。而且拒绝率随上游重试、下单重放
//     抖动，不是策略行为的函数。
//   - **不用未实现盈亏**：未实现亏损随收盘价抖动，同一天不同时点会触发/不触发，
//     「触发」这件事必须锚在成交（既成事实）上，否则重启后无法复核。
//
// ─── 数据从哪来 ─────────────────────────────────────────────────
//
// `RealizedPnL` 的每一行 = 一笔**已实现**平仓（卖出/减仓成交，带已实现盈亏）。
// 今天两条链路都有这份数据：回测 `pkg/backtest` 的组合状态机在成交回调里算已实现
// 盈亏，实盘 `pkg/trading` 的持仓管理同样在成交回报里算。本文件只消费它，
// 不重算盈亏（与「唯一净值口径」同一条纪律）。
//
// ─── 今天有没有这条判定 ─────────────────────────────────────────
//
// **没有**。`pkg/backtest/run_context.go` 与 `pkg/trading/engine.go` 在止损成交后
// 直接调 `CooldownState.Trigger(key)`：**任何一笔止损都触发**，没有阈值、没有窗口、
// 不落库（重启即丢）、也没有读面；`pkg/trading` 一侧还用 `_ =` 吞掉错误。
// 本文件把「该不该触发」从「谁调用了 Trigger」里拆出来，接线（把两处调用点改成
// `PersistentCooldown.TriggerIfWarranted`）留到单独一单。

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CooldownTriggerPolicy 是触发判据的参数（全部显式登记，缺版本即拒绝）。
type CooldownTriggerPolicy struct {
	// Version 是**判据公式**的版本（如 `cooldown-loss-window-v1`）。
	//
	// V-35.P6 起口径订正：窗口 / 统计窗 / 阈值 / 权益口径都成了可配置项，并且
	// 每一项都进 `Identity()`（→ `run_spec_hash`），所以不再要求「换一个数就换
	// 一个版本」；Version 只标识**判据怎么算**（累计已实现亏损相对权益越线）。
	// 一条冷却记录的归因 = Version（公式）+ Identity（参数），缺一不可。
	Version string
	// WindowDays 是冷却窗口（交易日，>=1）。
	WindowDays int
	// LossWindowDays 是统计窗口（交易日，>=1）：在最近这么多个交易日里累计亏损。
	LossWindowDays int
	// LossThresholdBps 是触发阈值（bps of equity，>0）。
	//
	// 取 bps 而不是金额：同一个策略在 1 亿和 10 亿权益上，「亏 50 万」的含义不同；
	// 相对权益也让它与硬边界的其它阈值（单票权重、回撤）同一量纲。
	LossThresholdBps float64
	// EquityBasis 是权益口径 —— bps 阈值折成金额时按哪一份权益算（V-35.P6）。
	//
	// 必填：没有口径的 bps 阈值不是一个数，是「随便拿一个数当分母」。今天只有
	// 一种实现（`CooldownEquityBasisMarkToMarket`：现金 + 持仓按当日收盘价重估），
	// 所以 Validate 拒绝未登记的值 —— 口径是「引擎真算得出来的东西」，不是标签。
	EquityBasis string
}

// CooldownEquityBasisMarkToMarket 是今天唯一实现的权益口径：总市值
// （现金 + 持仓按当日收盘价重估），与净值 / 回撤同一个观察量。
//
// 为什么与净值同源：bps 阈值要把亏损折算成权益的百分比，如果这里另取一个「成本口径」
// 的权益，同一个 3% 在两处指的是不同东西，冷却与熔断就会各按各的分母判断。
// 换口径 = 换判据 ⇒ 换 run 身份（`Identity()` 已登记），不是换一个字段注释。
const CooldownEquityBasisMarkToMarket = "mark_to_market_total_value"

// Validate 校验判据可用；不可用的判据不得装配（判定入口缺失 ≠ 永不冷却）。
func (p CooldownTriggerPolicy) Validate() error {
	if strings.TrimSpace(p.Version) == "" {
		return fmt.Errorf("risk: 冷静期触发判据缺版本 —— 改阈值/窗口必须换版本，否则冷却无法归因")
	}
	if p.WindowDays < 1 {
		return fmt.Errorf("risk: 冷却窗口必须 >=1 个交易日，得到 %d", p.WindowDays)
	}
	if p.LossWindowDays < 1 {
		return fmt.Errorf("risk: 统计窗口必须 >=1 个交易日，得到 %d", p.LossWindowDays)
	}
	if math.IsNaN(p.LossThresholdBps) || math.IsInf(p.LossThresholdBps, 0) || p.LossThresholdBps <= 0 {
		return fmt.Errorf("risk: 亏损阈值必须是正的有限 bps，得到 %v（0 会退化成「任何亏损都冷却」）", p.LossThresholdBps)
	}
	if strings.TrimSpace(p.EquityBasis) == "" {
		return fmt.Errorf("risk: 冷静期判据缺权益口径 —— bps 阈值折成金额必须说清按哪一份权益（今天只登记了 %q）", CooldownEquityBasisMarkToMarket)
	}
	if p.EquityBasis != CooldownEquityBasisMarkToMarket {
		// 不是「以后再说」的宽松校验：登记一个没有计算实现的口径，等于让 bps
		// 阈值除以一个不存在的量。新增口径必须先有实现与用例，再加常量。
		return fmt.Errorf("risk: 冷静期判据的权益口径 %q 没有实现 —— 已登记口径只有 %q",
			p.EquityBasis, CooldownEquityBasisMarkToMarket)
	}
	return nil
}

// Identity 给出判据的**规范身份串**（V-35.P6：进 `run_spec_hash`，执行前就固定）。
//
// 三条规矩：
//   - 每一个决定「该不该冷却」的参数都必须出现在串里（漏一个 = 换了判据而 run
//     身份不变，那正是这单要治的病）；
//   - 阈值用最短往返表示（`FormatFloat(-1)`），不用 `%.2f`：300.001 与 300.002
//     被四舍五入成同一个串，就是两个判据一个身份；
//   - 字符串项用 `%q` 引起来，避免「版本里塞分号」把后面的字段顶掉。
//
// 前缀 `cooldown-trigger/v1` 是**编码域版本**：改串格式 = 所有历史身份作废，
// 必须升版本并走双标签过渡（与 `DomainRunSpecHash` 同一条纪律）。
func (p CooldownTriggerPolicy) Identity() (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	return fmt.Sprintf("cooldown-trigger/v1;version=%q;window=%d;loss_window=%d;threshold_bps=%s;equity_basis=%q",
		p.Version, p.WindowDays, p.LossWindowDays,
		strconv.FormatFloat(p.LossThresholdBps, 'f', -1, 64), p.EquityBasis), nil
}

// String 给出一行可进日志/审计的判据身份。
func (p CooldownTriggerPolicy) String() string {
	return fmt.Sprintf("CooldownTriggerPolicy{%s window=%dd loss_window=%dd threshold=%.2fbps equity_basis=%s}",
		p.Version, p.WindowDays, p.LossWindowDays, p.LossThresholdBps, p.EquityBasis)
}

// RealizedPnL 是一笔**已实现**平仓（触发判定的唯一输入）。
type RealizedPnL struct {
	// Key 是冷却键（`CooldownState.Key` 折出来的标的/策略/全局键）。
	Key string
	// Day 是该笔成交所属交易日（零值行会被跳过并在 Reason 里点名）。
	Day time.Time
	// PnL 是已实现盈亏（元；负数 = 亏）。
	PnL float64
	// Reason 是平仓原因（stop_loss / take_profit / rebalance…），只进审计与摘要。
	Reason string
}

// CooldownDecision 是一次触发判定的结论（事实 + 判据身份，不是副作用）。
type CooldownDecision struct {
	Trigger bool
	Key     string
	// LossBps 是窗口内已实现亏损（bps，正数 = 亏）。盈利时为负。
	LossBps float64
	// Samples 是窗口内该键的平仓笔数。
	Samples int
	// WindowStart / WindowEnd 是**实际**统计到的交易日区间（交易日口径，见下）。
	WindowStart time.Time
	WindowEnd   time.Time
	// Reason 解释「为什么触发 / 为什么不触发」，直接进审计与读面。
	Reason string
	// PolicyVersion / ThresholdBps 是判定所用的判据身份。
	PolicyVersion string
	ThresholdBps  float64
}

// String 给出一行可进日志的判定摘要。
func (d CooldownDecision) String() string {
	return fmt.Sprintf("CooldownDecision{%s trigger=%v loss=%.2fbps threshold=%.2fbps samples=%d window=[%s,%s] reason=%q}",
		d.Key, d.Trigger, d.LossBps, d.ThresholdBps, d.Samples,
		d.WindowStart.Format("2006-01-02"), d.WindowEnd.Format("2006-01-02"), d.Reason)
}

// EvaluateCooldownTrigger 按判据判定「这个键现在该不该进冷却」。
//
// `fills` 是**平仓成交**（可含其它键，函数自己按键过滤），`equity` 是触发日权益。
//
// 统计窗口的实现：从 `fills` 里取 `Day <= asOf` 的**出现过的日期**去重降序，
// 取前 `LossWindowDays` 个 —— 不引入交易日历依赖，也不会把周末算进窗口。
// 代价（明说）：窗口是「最近 N 个**有平仓**的交易日」。若样本日之间有长空档
// （策略停手一个月），窗口会向前拉到有成交的那天；这是刻意选择的诚实——没有
// 交易日历就不假装知道空档里哪些天算交易日。窗口起止日会写进判定的 Reason，
// 复核时一眼能看出这段窗口取自哪几天。
//
// 返回错误只用于**装配/数据不可用**（判据未登记、asOf 零值、权益非正）；
// 「没有样本」「未越线」是正常结论（`Trigger=false` + 明确 Reason），不是错误：
// 冷却约束的是策略行为，没有平仓就谈不上「刚亏过」。
func EvaluateCooldownTrigger(
	policy CooldownTriggerPolicy,
	key string,
	fills []RealizedPnL,
	asOf time.Time,
	equity float64,
) (CooldownDecision, error) {
	if err := policy.Validate(); err != nil {
		return CooldownDecision{}, err
	}
	if strings.TrimSpace(key) == "" {
		return CooldownDecision{}, fmt.Errorf("risk: 冷静期触发判定缺少键")
	}
	if asOf.IsZero() {
		return CooldownDecision{}, fmt.Errorf("risk: 冷静期触发判定需要显式基准日 asOf（零值会被读成 0001-01-01）")
	}
	if math.IsNaN(equity) || math.IsInf(equity, 0) || equity <= 0 {
		return CooldownDecision{}, fmt.Errorf("risk: 冷静期触发判定的权益必须为正的有限值，得到 %v（0 会让 bps 发散，不能退化成「无限亏损」）", equity)
	}

	decision := CooldownDecision{
		Key:           key,
		WindowEnd:     asOf,
		PolicyVersion: policy.Version,
		ThresholdBps:  policy.LossThresholdBps,
	}

	// ① 取窗口：出现过的交易日去重降序，取最近 LossWindowDays 个。
	daySet := map[string]time.Time{}
	for _, fill := range fills {
		if fill.Day.IsZero() || fill.Day.After(asOf) {
			continue
		}
		daySet[fill.Day.Format("2006-01-02")] = truncateToDay(fill.Day)
	}
	days := make([]time.Time, 0, len(daySet))
	for _, day := range daySet {
		days = append(days, day)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].After(days[j]) })
	if len(days) > policy.LossWindowDays {
		days = days[:policy.LossWindowDays]
	}
	if len(days) == 0 {
		decision.Reason = fmt.Sprintf("截至 %s 没有任何平仓成交日，窗口内无样本 —— 不触发",
			asOf.Format("2006-01-02"))
		return decision, nil
	}
	windowStart := days[len(days)-1]
	decision.WindowStart = windowStart

	// ② 累计该键在窗口内的已实现盈亏。
	var sum float64
	reasons := map[string]int{}
	for _, fill := range fills {
		if fill.Key != key || fill.Day.IsZero() {
			continue
		}
		day := truncateToDay(fill.Day)
		if day.Before(windowStart) || day.After(asOf) {
			continue
		}
		sum += fill.PnL
		decision.Samples++
		if fill.Reason != "" {
			reasons[fill.Reason]++
		}
	}
	if decision.Samples == 0 {
		decision.Reason = fmt.Sprintf("窗口 [%s,%s] 内该键没有平仓样本 —— 不触发",
			windowStart.Format("2006-01-02"), asOf.Format("2006-01-02"))
		return decision, nil
	}

	decision.LossBps = -sum / equity * 1e4
	decision.Trigger = decision.LossBps >= policy.LossThresholdBps
	verdict := "未越线，不触发"
	if decision.Trigger {
		verdict = fmt.Sprintf("越线 ⇒ 触发冷却 %d 个交易日", policy.WindowDays)
	}
	decision.Reason = fmt.Sprintf("窗口[%s,%s] %d 笔已实现合计 %.2f 元 = %.2f bps（阈值 %.2f bps），%s",
		windowStart.Format("2006-01-02"), asOf.Format("2006-01-02"),
		decision.Samples, sum, decision.LossBps, policy.LossThresholdBps, verdict)
	if len(reasons) > 0 {
		decision.Reason += fmt.Sprintf("；平仓原因 %v", reasons)
	}
	return decision, nil
}

// truncateToDay 把时间截成 UTC 的日（窗口比较按自然日，避免时分秒/时区把同一天拆开）。
func truncateToDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
