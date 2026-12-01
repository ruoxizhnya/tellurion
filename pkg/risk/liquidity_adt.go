package risk

// I-V34.P5（E-V34-3 的输入面）：**流动性门的 ADT 取数口**。
//
// ─── 为什么需要这个文件 ────────────────────────────────────────────
//
// V-34 的裁剪器（`clipper.go` / `order_chain.go`）只消费一个 `ADT float64`，
// 而 ADT 的计算（20 日中位、停牌剔除、as-of 过滤）住在 `pkg/backtest/adt.go`：
// core 的 risk 侧不直查 ohlcv（ADR-046 §5.3），于是流动性门在**没有输入**的状态下
// 只能拿一个调用方随便填的数字。本文件把「这个数字从哪来、按什么口径、缺了算不算」
// 三件事钉成接口与判定，接线（把结论喂给 `ClipRequest.ADT`）留到单独一单。
//
// ─── 三道判定（缺一不可）──────────────────────────────────────────
//
//  1. **口径有版本**：`ADTCaliber` 必须带版本号、基（股数）、窗口、最少有效观测、
//     最大陈旧天数。空版本 / 成交额基 / 窗口或阈值非正 ⇒ 拒（`ErrADTCaliberUnregistered`）。
//     没有版本的「20 日中位」无法与某次容量结论对上是哪一版算出来的。
//  2. **读数按口径校验**：取数口返回的读数必须与口径逐项相符（窗口、基、版本、
//     基准日），窗口里不得含未来 bar，最后一根 bar 不得陈旧超过 `MaxStaleDays`。
//     任何一项不符 ⇒ 不可判（不是截断、不是用旧值、不是拿 0 顶上）。
//  3. **缺数据 = 不可判**：`LiquidityInput.Known == false`，`ADT` 恒为 0 且
//     同时返回 error。0 在这里不是「没有流动性」，是「没有结论」——消费方只能拒绝
//     执行（与 V-22「Sigma==0 不是零冲击」同一不变量）。本文件不存在
//     「算不出来就返回 0 且 Known=true」的路径。

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ADTBasisVolumeShares 是流动性门**唯一**接受的 ADT 基：成交量（股）。
//
// 成交额基（元）是另一套量纲：core 的参与率链路（`pkg/backtest/tracker` 的
// liquidityFactor、`cmd/dualrun` 的 participationCap、`pkg/execalgo` 切片、
// 本包裁剪器的 ADT 闸）全部按股数收敛。把成交额读数接进来，同一笔单会得到两个
// 容量，而两者只差一个当日价格——这正是 V-34 要治的病。
const ADTBasisVolumeShares = "volume_shares"

var (
	// ErrADTAsOfMissing 表示调用方没给基准日（零值会被读成 0001-01-01）。
	ErrADTAsOfMissing = errors.New("risk: ADT 取数需要显式的基准日 asOf（零值不是「取最新」）")
	// ErrADTCaliberUnregistered 表示口径本身不可用（缺版本 / 基不符 / 窗口或阈值非正）。
	ErrADTCaliberUnregistered = errors.New("risk: ADT 口径未登记或不可用")
	// ErrADTSourceMissing 表示没接取数口（接口为 nil）。
	ErrADTSourceMissing = errors.New("risk: 未接 ADT 取数口 —— 流动性门没有输入，不得默认放行")
	// ErrADTCaliberMismatch 表示取数口返回的读数与声明口径不符（口径漂移）。
	ErrADTCaliberMismatch = errors.New("risk: ADT 读数与声明口径不符")
	// ErrADTUnavailable 表示本次不可判定（源失败 / 样本不足 / 读数非正 / 数据陈旧）。
	ErrADTUnavailable = errors.New("risk: ADT 不可判定")
)

// ADTCaliber 是 ADT 口径的身份与阈值。
//
// 字段全是**配置**，不含事实；一次取数的结果在 `ADTReading`。两者分开是因为
// 「口径被改过」与「这次读数变了」在审计上是两件事：前者要换版本，后者是正常波动。
type ADTCaliber struct {
	// Version 是口径版本（如 `adt-20d-median-v1`）。改窗口/改基/改阈值都必须换版本，
	// 否则「同一版本两次算出不同容量」在审计上无法区分。空 = 未登记。
	Version string
	// Basis 是量纲，本包只接受 ADTBasisVolumeShares。
	Basis string
	// Window 是取数窗口（交易日数）。流动性门要求读数窗口**恰好**等于它。
	Window int
	// MinObservations 是剔除停牌后最少有效观测（中位才有代表性）。
	MinObservations int
	// MaxStaleDays 是窗口最后一根 bar 距 asOf 的最大自然日数；超过即视为数据未更新。
	MaxStaleDays int
}

// Validate 校验口径整体可用；不可用时返回包裹 ErrADTCaliberUnregistered 的错误。
func (c ADTCaliber) Validate() error {
	if strings.TrimSpace(c.Version) == "" {
		return fmt.Errorf("%w: 缺口径版本 —— 改窗口/基/阈值必须换版本，否则容量结论无法归因到某一版", ErrADTCaliberUnregistered)
	}
	if c.Basis != ADTBasisVolumeShares {
		return fmt.Errorf("%w: 基 = %q，流动性门只接受 %q（成交额基是另一套量纲，见文件头）",
			ErrADTCaliberUnregistered, c.Basis, ADTBasisVolumeShares)
	}
	if c.Window <= 0 {
		return fmt.Errorf("%w: 窗口必须为正交易日数，得到 %d", ErrADTCaliberUnregistered, c.Window)
	}
	if c.MinObservations <= 0 || c.MinObservations > c.Window {
		return fmt.Errorf("%w: 最少有效观测必须落在 (0,%d]，得到 %d",
			ErrADTCaliberUnregistered, c.Window, c.MinObservations)
	}
	if c.MaxStaleDays <= 0 {
		return fmt.Errorf("%w: 最大陈旧天数必须为正，得到 %d（0 会让「停牌中」永远算新鲜）",
			ErrADTCaliberUnregistered, c.MaxStaleDays)
	}
	return nil
}

// String 给出一行可进日志/报告的口径身份。
func (c ADTCaliber) String() string {
	return fmt.Sprintf("ADTCaliber{%s basis=%s window=%d min_obs=%d max_stale=%dd}",
		c.Version, c.Basis, c.Window, c.MinObservations, c.MaxStaleDays)
}

// ADTReading 是取数口的一次读数（事实，不是结论）。
//
// `Window` / `Observations` / `LastDate` 必须由取数口如实填：只给一个 `Volume`
// 时，调用方无法判断这是「20 个交易日的中位」还是「一根 bar 的量」。
type ADTReading struct {
	Symbol string
	// AsOf 是这次读数对应的基准日（含当日）。
	AsOf time.Time
	// LastDate 是窗口内最后一根 bar 的日期（停牌剔除前）；零值表示没有任何 bar。
	LastDate time.Time
	// Window 是参与窗口判定的 bar 数（含停牌 bar），应等于口径窗口。
	Window int
	// Observations 是通过停牌剔除、实际进入中位的 bar 数。
	Observations int
	// Volume 是成交量中位（股）。非正 / 非有限 ⇒ 本次不可判。
	Volume float64
	// Basis 是量纲；CaliberVersion 是产生本次读数的口径版本。
	Basis          string
	CaliberVersion string
}

// ADTSource 是流动性门的 **ADT 取数口**（唯一输入面）。
//
// 实现方负责「取哪段窗口」：返回的读数必须截止到 `asOf`（含当日），并如实声明
// 窗口构成与口径版本。实现不得在算不出来时返回 `(ADTReading{}, nil)` —— 那等于
// 把「没有数据」伪装成「成交量为 0」；必须返回非 nil error（本包第 3 节的
// 不可判判定会再兜一层，但取数口是第一道）。
type ADTSource interface {
	ADT(symbol string, asOf time.Time) (ADTReading, error)
}

// LiquidityInput 是流动性门拿到的 ADT 输入。
//
// **唯一合法读法**：先看 `Known`。`Known == false` 时 `ADT` 恒为 0，且此时
// 调用方手里必有一个 error（`ResolveADT` 不会静默返回不可判）——0 不是容量，
// 是「没有结论」。把 `ADT` 直接塞进 `ClipRequest.ADT` 而不看 `Known`，会在
// 流动性门上把「未知」洗成「零成交」，再由 `applyLiquidity` 拒掉（安全侧）；
// 但若下游有人把 0 读成「不约束」，那就是 V-34 要防的那类事故。
type LiquidityInput struct {
	Symbol string
	AsOf   time.Time
	// ADT 是成交量中位（股），仅在 Known 为真时有意义。
	ADT float64
	// Known 表示本次是否得到可用的 ADT。
	Known bool
	// Reason 在 Known 为假时点名缺什么（源失败 / 样本不足 / 读数非正 / 数据陈旧 / 口径不符）。
	Reason string
	// Source 是取数口实现名（provenance，写进报告与审计）。
	Source string
	// CaliberVersion 是产生本次读数的口径版本；Known 为假时仍填声明口径，便于定位。
	CaliberVersion string
	// Window / Observations / LastDate 透传读数构成（Known 为假时为零值）。
	Window       int
	Observations int
	LastDate     time.Time
}

// String 给出一行可进日志的输入摘要。
func (in LiquidityInput) String() string {
	if !in.Known {
		return fmt.Sprintf("LiquidityInput{%s as_of=%s known=false reason=%q caliber=%s}",
			in.Symbol, in.AsOf.Format("2006-01-02"), in.Reason, in.CaliberVersion)
	}
	return fmt.Sprintf("LiquidityInput{%s as_of=%s adt=%.0f last=%s obs=%d/%d caliber=%s source=%s}",
		in.Symbol, in.AsOf.Format("2006-01-02"), in.ADT, in.LastDate.Format("2006-01-02"),
		in.Observations, in.Window, in.CaliberVersion, in.Source)
}

// ResolveADT 从取数口取一次 ADT，并按口径逐项校验。
//
// 返回约定：
//   - 成功：`Known == true`，`ADT > 0`，error 为 nil；
//   - 不可判定：`Known == false`，`ADT == 0`，error 非 nil（包一层
//     `ErrADTUnavailable` 或 `ErrADTCaliberMismatch`），`Reason` 点名原因；
//   - 调用方用错：asOf 零值 / 口径未登记 / 取数口为 nil ⇒ error 非 nil，
//     同样 `Known == false`。这三类是装配错误，不是数据问题，必须当场上报。
//
// 没有任何路径返回「Known == true 且 ADT == 0」。
func ResolveADT(caliber ADTCaliber, source ADTSource, symbol string, asOf time.Time) (LiquidityInput, error) {
	if asOf.IsZero() {
		err := fmt.Errorf("%w: symbol=%s", ErrADTAsOfMissing, symbol)
		return LiquidityInput{Symbol: symbol, CaliberVersion: caliber.Version, Reason: err.Error()}, err
	}
	if err := caliber.Validate(); err != nil {
		return LiquidityInput{Symbol: symbol, AsOf: asOf, CaliberVersion: caliber.Version, Reason: err.Error()}, err
	}
	if source == nil {
		err := fmt.Errorf("%w: symbol=%s", ErrADTSourceMissing, symbol)
		return LiquidityInput{Symbol: symbol, AsOf: asOf, CaliberVersion: caliber.Version, Reason: err.Error()}, err
	}

	reading, err := source.ADT(symbol, asOf)
	if err != nil {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("取数口失败：%v", err), ErrADTUnavailable, err)
	}

	// ① 标的与基准日：串标的是取数口 bug，混基准日等于把昨天的流动性用到今天。
	if reading.Symbol != symbol {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("取数口返回标的 %q，与请求 %q 不符", reading.Symbol, symbol), ErrADTCaliberMismatch, nil)
	}
	if !reading.AsOf.Equal(asOf) {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("读数基准日 %s 与请求 %s 不符",
			reading.AsOf.Format("2006-01-02"), asOf.Format("2006-01-02")), ErrADTCaliberMismatch, nil)
	}
	if reading.LastDate.After(asOf) {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("窗口最后一根 bar %s 晚于 asOf —— 前视",
			reading.LastDate.Format("2006-01-02")), ErrADTCaliberMismatch, nil)
	}

	// ② 口径身份：版本 / 基 / 窗口必须逐项相符，否则是两套口径在混用。
	if reading.CaliberVersion != caliber.Version {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("读数口径版本 %q 与声明 %q 不符", reading.CaliberVersion, caliber.Version), ErrADTCaliberMismatch, nil)
	}
	if reading.Basis != caliber.Basis {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("读数基 %q 与声明 %q 不符（成交额基是另一套量纲）", reading.Basis, caliber.Basis), ErrADTCaliberMismatch, nil)
	}
	if reading.Window != caliber.Window {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("读数窗口 %d 个交易日，口径要求 %d", reading.Window, caliber.Window), ErrADTCaliberMismatch, nil)
	}
	if reading.Observations < caliber.MinObservations {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("有效观测 %d < 口径下限 %d（停牌过多，中位不具代表性）",
			reading.Observations, caliber.MinObservations), ErrADTUnavailable, nil)
	}

	// ③ 读数本身：非正 / 非有限 = 没有结果，不得当成「零容量」。
	if !positive(reading.Volume) || !finite(reading.Volume) {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("成交量读数 %v 非正或非有限", reading.Volume), ErrADTUnavailable, nil)
	}

	// ④ 陈旧：最后一根 bar 太旧说明数据没更新（停牌 / 采集断档），用旧量会高估今日容量。
	if reading.LastDate.IsZero() {
		return unknownLiquidity(caliber, symbol, asOf, "窗口内没有任何 bar", ErrADTUnavailable, nil)
	}
	if lag := asOf.Sub(reading.LastDate); lag > time.Duration(caliber.MaxStaleDays)*24*time.Hour {
		return unknownLiquidity(caliber, symbol, asOf, fmt.Sprintf("最后一根 bar %s 距 asOf %d 天，超过上限 %d 天（数据未更新）",
			reading.LastDate.Format("2006-01-02"), int(lag.Hours()/24), caliber.MaxStaleDays), ErrADTUnavailable, nil)
	}

	return LiquidityInput{
		Symbol:         symbol,
		AsOf:           asOf,
		ADT:            reading.Volume,
		Known:          true,
		Source:         fmt.Sprintf("%T", source),
		CaliberVersion: caliber.Version,
		Window:         reading.Window,
		Observations:   reading.Observations,
		LastDate:       reading.LastDate,
	}, nil
}

// unknownLiquidity 组装一条「不可判」结果：ADT 归零、Known=false、error 非 nil。
//
// 所有不可判分支都必须走这里，否则容易出现某条分支「忘了清 0」或「忘了设
// Known=false」的半成品——两者的组合（Known=true + 0）正是要禁止的形态。
func unknownLiquidity(caliber ADTCaliber, symbol string, asOf time.Time, reason string, wrap error, cause error) (LiquidityInput, error) {
	out := LiquidityInput{
		Symbol:         symbol,
		AsOf:           asOf,
		ADT:            0,
		Known:          false,
		Reason:         reason,
		CaliberVersion: caliber.Version,
	}
	if cause != nil {
		return out, fmt.Errorf("%w: %s（%s）: %v", wrap, symbol, reason, cause)
	}
	return out, fmt.Errorf("%w: %s（%s）", wrap, symbol, reason)
}
