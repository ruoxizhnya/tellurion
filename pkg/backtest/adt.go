package backtest

// I-V34.P1（V2.0 W2）：ADT（日均成交量）的**单一口径**。
//
// ─── 为什么要一个类型 ──────────────────────────────────────────────
//
// 改动前，「这笔单能吃掉多少量」在 core 里至少有三套各算各的口径：
//
//   - `pkg/backtest/execution` 把**当日** `quote.Volume` 当 ADV 代理交给冲击模型；
//   - `pkg/backtest/tracker` 用**当日** `dayBar.Volume × liquidityFactor` 做部分成交截断；
//   - `cmd/dualrun/wrreplay.go` 的 `participationCap(bar.Volume, dmax)` 又是当日量。
//
// 当日量是**噪声**：一根放量/缩量的 bar 就能让同一笔委托在三个地方得到三个容量，
// 且缩量日会被读成「这只票突然没有流动性」。V-34 要的是可复现的容量口径，故新增
// 本文件作为唯一算法入口，其余各处改为消费它的结果（消费者改造见 I-V34.P2~P4）。
//
// ─── 口径（四项，缺一不可）────────────────────────────────────────
//
//  1. **20 日中位**，不是均值：中位对单日异常量不敏感（均值会被一根天量 bar 拉高，
//     进而系统性高估容量、低估冲击）。窗口内有效观测为偶数时取中间两个的算术平均。
//  2. **as-of 语义**：只使用 `Date <= asOf` 的 bar。用未来 bar 算 ADT 等于把当天
//     收盘后才出现的成交量泄漏进当日下单决策（前视偏差），且同日重跑不再可复现。
//  3. **停牌剔除**：`Volume <= 0`（或非有限）的 bar 是「当日无成交」（停牌 / 一字板
//     全天零成交 / 占位行），**不计入样本**。把停牌当 0 会直接把中位拉到 0 附近，
//     等价于「停牌越多越没流动性」——方向对但量级荒谬，且无法与「真的没量」区分。
//     剔除后有效观测 < `ADTMinObservations`（半个窗口）⇒ 不可用：样本太稀时中位
//     不具代表性，此时**拒绝**比给一个看起来精确的数字安全。
//  4. **新股不足即不可用**：截至 `asOf` 的有 bar 交易日 < `ADTWindow` ⇒ 不可用。
//     不做「有几天算几天」的降级：上市前几天的样本只能反映首日炒作/锁定期解禁，
//     用它算 20 日容量等于把噪声当基准。
//
// ─── 量纲裁决（2026-12-01）────────────────────────────────────────
//
// ADT 按**成交量（股）**收敛，不按成交额（元）。理由：core 里既有参与率链路
// （`pkg/backtest/tracker` 的 liquidityFactor、`cmd/dualrun` 的 participationCap、
// `pkg/execalgo` 的切片、`pkg/risk` 裁剪器的 ADT 闸）全部是「股数」量纲；引入
// 成交额口径等于再造第二套量纲，正是本条要治的病。成交额口径留给容量-成本曲线
// （I-V34.P5，`reports/v2/E-V34-3/capacity.md`），那里本来就要和价格/成本模型耦合。
//
// ─── 缺失不得伪装成零 ────────────────────────────────────────────
//
// 本文件**没有**「算不出来就返回 0」的路径：`ComputeADT` 只有 `(ADT, error)`，
// 失败时 ADT 为零值且 error 非 nil。零值 ADT 不是「流动性为零」，而是「没有结果」。
// 消费侧的落点见 `pkg/risk/clipper.go` 的流动性闸（ADT 非正 ⇒ 拒绝执行），
// 与 V-22 的「Sigma==0 不是零冲击」是同一个不变量：未知不得被读成「无约束/无成本」。

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"tellurion/pkg/domain"
)

const (
	// ADTWindow 是 ADT 的取数窗口（交易日数）。改这个值等于改容量口径，
	// 必须连带升模型的参数版本（与 V-34.P6 的参数治理同一条纪律）。
	ADTWindow = 20
	// ADTMinObservations 是剔除停牌后仍可算中位的最少有效观测（半个窗口）。
	// 低于此值说明该标的近 20 个交易日多数无成交，容量不可判定。
	ADTMinObservations = ADTWindow / 2
)

var (
	// ErrADTNoHistory 表示截至 asOf 没有任何日线（未上市 / 长期停牌 / 序列不含该标的）。
	ErrADTNoHistory = errors.New("backtest: ADT 不可用（截至 asOf 无任何日线）")
	// ErrADTShortHistory 表示有 bar 的交易日不足一个窗口（新股）。
	ErrADTShortHistory = errors.New("backtest: ADT 不可用（上市交易日不足 20 日）")
	// ErrADTTooFewObservations 表示剔除停牌后有效观测不足半个窗口。
	ErrADTTooFewObservations = errors.New("backtest: ADT 不可用（近 20 个交易日过半无成交，中位不具代表性）")
	// ErrADTAsOfMissing 表示调用方没给基准日（零值）。
	ErrADTAsOfMissing = errors.New("backtest: ADT 需要显式的基准日 asOf（零值会被读成 0001-01-01）")
)

// ADT 是一次 ADT 计算的结果快照。
//
// 字段全部是**事实**，不含推导：`Volume` 是样本中位，`Observations`/`Window` 是
// 样本构成，`LastDate` 是最后一根入样 bar 的日期。审计时用它们判断「这个容量是
// 几根 bar、截止哪天算出来的」，而不是只能看一个孤零零的数值。
type ADT struct {
	Symbol string
	// AsOf 是本次计算的基准日（含当日）。
	AsOf time.Time
	// LastDate 是窗口内最后一根 bar 的日期（停牌剔除前）；AsOf 当日无 bar 时它 < AsOf。
	LastDate time.Time
	// Window 是参与窗口判定的 bar 数（含停牌 bar），上限 ADTWindow。
	Window int
	// Observations 是通过停牌剔除、实际进入中位计算的 bar 数。
	Observations int
	// Volume 是 20 日成交量中位（股）。仅在 error == nil 时有意义。
	Volume float64
}

// String 给出可直接进日志/报告的一行口径。
func (a ADT) String() string {
	return fmt.Sprintf("ADT{%s as_of=%s last=%s volume=%.0f obs=%d/%d}",
		a.Symbol, a.AsOf.Format("2006-01-02"), a.LastDate.Format("2006-01-02"),
		a.Volume, a.Observations, a.Window)
}

// ComputeADT 按本文件头部的四项口径算 ADT。
//
// 输入 `series` 是该标的的日线（顺序不限，内部按日期排序后取窗口）。`asOf` 必须显式，
// 用来落实 as-of 语义——它同时是「同一天重跑结果一致」的锚点。
//
// 失败时返回**零值 ADT + 错误**：调用方拿不到任何可当容量用的数字。
func ComputeADT(series []domain.OHLCV, asOf time.Time) (ADT, error) {
	if asOf.IsZero() {
		return ADT{}, ErrADTAsOfMissing
	}

	// as-of 过滤：只要 Date <= asOf 的 bar。原切片不动（调用方可能仍持有它）。
	eligible := make([]domain.OHLCV, 0, len(series))
	for _, bar := range series {
		if bar.Date.After(asOf) {
			continue
		}
		eligible = append(eligible, bar)
	}
	if len(eligible) == 0 {
		return ADT{}, fmt.Errorf("%w: as_of=%s", ErrADTNoHistory, asOf.Format("2006-01-02"))
	}
	// 稳定排序：同日重复 bar 的先后保持输入序，结果与输入顺序无关、与输入内容强相关。
	sort.SliceStable(eligible, func(i, j int) bool { return eligible[i].Date.Before(eligible[j].Date) })

	// ① 新股不足即不可用：窗口按「有 bar 的交易日」计，不足一个窗口就拒。
	if len(eligible) < ADTWindow {
		return ADT{}, fmt.Errorf("%w: 仅有 %d 个交易日（需要 %d）",
			ErrADTShortHistory, len(eligible), ADTWindow)
	}

	window := eligible[len(eligible)-ADTWindow:]
	result := ADT{
		Symbol:   window[len(window)-1].Symbol,
		AsOf:     asOf,
		LastDate: window[len(window)-1].Date,
		Window:   len(window),
	}

	// ② 停牌剔除：零量/非有限量的 bar 不进样本（也不补 0——补 0 会把中位拉向 0）。
	samples := make([]float64, 0, len(window))
	for _, bar := range window {
		if !positive(bar.Volume) {
			continue
		}
		samples = append(samples, bar.Volume)
	}
	result.Observations = len(samples)
	if len(samples) < ADTMinObservations {
		return ADT{}, fmt.Errorf("%w: %d/%d 个交易日有成交",
			ErrADTTooFewObservations, len(samples), ADTWindow)
	}

	// ③ 中位（偶数个取中间两个的均值）。
	sort.Float64s(samples)
	mid := len(samples) / 2
	if len(samples)%2 == 1 {
		result.Volume = samples[mid]
	} else {
		result.Volume = (samples[mid-1] + samples[mid]) / 2
	}
	return result, nil
}

// positive 报告 v 是有限正数（本包里 risk 侧同名函数的语义一致：0 与负数不算有量）。
func positive(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }
