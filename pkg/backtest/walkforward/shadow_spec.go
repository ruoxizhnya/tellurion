package walkforward

// V-25.P2 · 影子对照的「同口径」锁。
//
// 影子对照要回答的是「候选策略比基线好多少」，这个 Δ 只有在两侧**评估口径
// 完全一致**时才归因于策略本身。设计 §2.2 V-25.P2 把口径钉成五项：时间窗、
// 标的池、成本、撮合、换手；这五项任一被改，Δ 就不再有意义，本次影子任务
// 必须失败（失败条件「口径变更任务失败」）。
//
// 与本包其它锁的分工：
//   - `OOSLock`（V-27.P3）锁的是滚动前向测试的折边界；
//   - 本锁锁的是两次 run 之间的评估口径——它**不**比较策略身份与策略参数：
//     影子对照的候选与基线本就该有不同策略版本/参数，那不是「口径漂移」。
//
// 口径字段只认这五项，不把 run_spec_hash 当判据：hash 里含策略制品与参数，
// 拿它判「同口径」会把合法的影子对照全部判红（候选策略必然不同 hash）。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/engine"
)

// ShadowCaliber 是影子对照的评估口径输入。
//
// RunSpec 用 contracts.RunSpecInput（core 唯一的 run 口径载体），换手上限不在
// run_spec 里，单独给字段（V-25.P2 要求锁换手）。
type ShadowCaliber struct {
	RunSpec contracts.RunSpecInput
	// TurnoverCap 是换手上限（相对组合净值），三态口径与 contracts v0.17.0 的
	// `risk.ParameterBounds.DailyTurnoverCap`（AD-10）**同族**，不另立一套语义：
	//   - nil = **未配置** ⇒ 口径未定义，拒绝锁定/拒跑（未配置 ≠ 不限）；
	//   - > 0 = 生效上限；
	//   - `0` / 负数 / NaN / Inf = **非法**。
	//
	// **禁止用 0 表示「不限」**：那等于把换手这道闸悄悄关掉，而影子对照的 Δ 恰恰
	// 对换手敏感 —— 两侧换手闸一松一紧，Δ 就不再归因于策略本身。
	TurnoverCap *float64
}

// ShadowSpec 是锁定的五项口径（值语义，发出后改不动）。
type ShadowSpec struct {
	TimeWindow string `json:"time_window"`
	Universe   string `json:"universe"`
	Cost       string `json:"cost"`
	Matching   string `json:"matching"`
	// TurnoverCap 与 ShadowCaliber.TurnoverCap 同为三态（AD-10 同族）：锁档里
	// 出现 nil 只可能是「未锁定」或「锁档被改写」，两种都不构成同口径证明。
	TurnoverCap *float64 `json:"turnover_cap,omitempty"`
	// Hash 是上面五项内容指纹，用于快速判等与留痕（不替代逐项点名）。
	Hash string `json:"hash"`
}

// LockShadowCaliber 把一次 run 的口径锁成 ShadowSpec。
//
// 拒绝两种「锁了也没意义」的输入：时间窗缺失、标的池为空——那不是「口径相同」，
// 而是「口径未定义」。
func LockShadowCaliber(c ShadowCaliber) (ShadowSpec, error) {
	spec := ShadowSpec{
		TimeWindow: caliberTimeWindow(c.RunSpec.Start, c.RunSpec.End),
		Universe:   caliberUniverse(c.RunSpec),
		Cost:       caliberCost(c.RunSpec),
		Matching:   caliberMatching(c.RunSpec),
	}
	if spec.TimeWindow == "" {
		return ShadowSpec{}, fmt.Errorf("影子对照口径缺时间窗（start/end 未设置）—— 口径未定义，拒绝锁定")
	}
	if spec.Universe == "" {
		return ShadowSpec{}, fmt.Errorf("影子对照口径缺标的池（stock_pool/universe/index_code 全空）—— 口径未定义，拒绝锁定")
	}
	// 换手上限走 AD-10 三态：未配置即拒跑，不是「不限」。
	cap, err := caliberTurnoverCap(c.TurnoverCap)
	if err != nil {
		return ShadowSpec{}, err
	}
	// 存副本而不是调用方的指针：口径「发出后改不动」必须由本包保证，不能靠调用方
	// 之后不再改自己那份指针（那会让锁档在不知不觉中跟着漂）。
	spec.TurnoverCap = &cap
	spec.Hash = spec.computeHash()
	return spec, nil
}

// caliberTurnoverCap 校验换手上限三态并返回值（AD-10 / contracts v0.17.0 同族口径）。
//
// 三个分支一一对应契约的裁决：
//   - nil ⇒ 未配置：口径未定义，必须拒跑（读成「不限」= 关掉换手闸）；
//   - `0` / 负数 / NaN / Inf ⇒ 非法：`0` 不是「不限」的另一种写法；
//   - > 0 ⇒ 生效上限。
func caliberTurnoverCap(v *float64) (float64, error) {
	if v == nil {
		return 0, fmt.Errorf("影子对照口径的换手上限未配置（nil）—— 未配置不等于「不限」（AD-10），必须显式给出 > 0 的上限")
	}
	if math.IsNaN(*v) || math.IsInf(*v, 0) || *v <= 0 {
		return 0, fmt.Errorf("影子对照口径的换手上限必须为正有限值，得到 %v —— 0 / 负数都不是「不限」（AD-10）", *v)
	}
	return *v, nil
}

// formatTurnoverCap 把三态换手上限渲染成稳定文本（Hash 与差异点名共用）。
//
// 取值用 %g 与迁移前逐字节一致，锁档 Hash 不因本次三态化而全量换新；nil 渲染成
// 「未配置」而不是 0 —— 把未配置写成 0 正是这次要消灭的「0 = 不限」口子。
func formatTurnoverCap(v *float64) string {
	if v == nil {
		return "未配置"
	}
	return fmt.Sprintf("%g", *v)
}

// equalTurnoverCap 逐值比较（nil 只与 nil 相等；nil 与非 nil 一律不等）。
func equalTurnoverCap(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Verify 用候选口径重算并逐项比对；不一致时点名差异项。
//
// 这是「口径变更任务失败」的执行点：错误里必须写清是哪一项漂了、从什么变成
// 什么，否则执行侧只看到「不一致」，无从判断是 bug 还是有人改了配置。
func (s ShadowSpec) Verify(c ShadowCaliber) error {
	if s.Hash == "" {
		return fmt.Errorf("影子对照口径锁为空（未锁定的基线不能当同口径证明）")
	}
	if want := s.computeHash(); s.Hash != want {
		return fmt.Errorf("影子对照口径锁在锁档后被改写（Hash 不符：记录 %q，实际 %q）—— 本次任务拒绝", s.Hash, want)
	}

	got, err := LockShadowCaliber(c)
	if err != nil {
		return fmt.Errorf("影子对照口径不可用：%w", err)
	}

	var diffs []string
	if got.TimeWindow != s.TimeWindow {
		diffs = append(diffs, "时间窗 "+s.TimeWindow+" → "+got.TimeWindow)
	}
	if got.Universe != s.Universe {
		diffs = append(diffs, "标的池 "+s.Universe+" → "+got.Universe)
	}
	if got.Cost != s.Cost {
		diffs = append(diffs, "成本 "+s.Cost+" → "+got.Cost)
	}
	if got.Matching != s.Matching {
		diffs = append(diffs, "撮合 "+s.Matching+" → "+got.Matching)
	}
	if !equalTurnoverCap(got.TurnoverCap, s.TurnoverCap) {
		diffs = append(diffs, fmt.Sprintf("换手上限 %s → %s", formatTurnoverCap(s.TurnoverCap), formatTurnoverCap(got.TurnoverCap)))
	}
	if len(diffs) > 0 {
		return fmt.Errorf("影子对照口径在锁定后被改动，本次任务失败 —— %s", strings.Join(diffs, "；"))
	}
	return nil
}

// caliberTimeWindow 把区间压成可比的字符串；两端都为零值时返回空串（视为未定义）。
func caliberTimeWindow(start, end time.Time) string {
	if start.IsZero() && end.IsZero() {
		return ""
	}
	return formatCaliberDate(start) + "~" + formatCaliberDate(end)
}

func formatCaliberDate(t time.Time) string {
	if t.IsZero() {
		return "zero"
	}
	return t.UTC().Format("2006-01-02")
}

// caliberUniverse 把票池压成「排序去重后的集合」+ 指数口径。
//
// 排序是刻意的：同一批票换个顺序仍是同口径，不能让请求顺序造成假红。
func caliberUniverse(in contracts.RunSpecInput) string {
	pool := make([]string, 0, len(in.StockPool)+len(in.Universe))
	pool = append(pool, in.StockPool...)
	pool = append(pool, in.Universe...)

	seen := make(map[string]bool, len(pool))
	uniq := make([]string, 0, len(pool))
	for _, s := range pool {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		uniq = append(uniq, s)
	}
	if len(uniq) == 0 && in.IndexCode == "" {
		return ""
	}
	sort.Strings(uniq)
	return fmt.Sprintf("index=%s;pool=%s", in.IndexCode, strings.Join(uniq, ","))
}

// caliberCost 把成本口径压成字符串：费率项按名字排序 + 滑点 + 成本模型。
func caliberCost(in contracts.RunSpecInput) string {
	keys := make([]string, 0, len(in.Fees))
	for k := range in.Fees {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, fmt.Sprintf("%s=%g", k, in.Fees[k]))
	}
	return fmt.Sprintf("model=%s;slippage=%g;fees={%s}", in.CostModel, in.Slippage, strings.Join(pairs, ","))
}

// caliberMatching 把撮合口径压成字符串（成交时点 + 涨跌停规则 + 交收 + 最小单位）。
func caliberMatching(in contracts.RunSpecInput) string {
	return fmt.Sprintf("fill_timing=%s;price_limit=%s;t_plus=%s;lot=%d",
		in.FillTiming, in.PriceLimitRule, in.TPlus, in.LotSize)
}

// computeHash 是五项口径的内容指纹。
func (s ShadowSpec) computeHash() string {
	var b strings.Builder
	fmt.Fprintf(&b, "window:%s;universe:%s;cost:%s;matching:%s;turnover:%s;",
		s.TimeWindow, s.Universe, s.Cost, s.Matching, formatTurnoverCap(s.TurnoverCap))
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}
