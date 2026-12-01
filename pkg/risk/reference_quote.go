package risk

// V-42.P4 否决类第一道「输入新鲜度」的**取数端口扩展**：参考价必须带 as-of（E-V42-7）。
//
// 缺陷现场（2026-12-01 实测）：`PortfolioReader.ReferencePrice(ctx, symbol) (float64, error)`
// 只给价格、**不给时戳**。于是「这个价是多少分钟前的」在整条链上无从判断 —— 新鲜度门
// 不是缺接线，是缺输入。本文件补的正是这条输入腿，**不裁决**（裁决见 `freshness_session.go`），
// 也不改既有 `PortfolioReader` / `AccountFacts`（改它们会连带改掉裁决侧所有替身与调用点）。
//
// 三条纪律：
//   - **`AsOf` 零值 = 该源无法证明新鲜**，不是「当前」。旧实现（持仓现价、无时戳的
//     `GetLatestPrice`）拿不到时戳时，唯一诚实的产出就是零 `AsOf`，由 `Validate` 拒绝。
//     「拿不到时戳就当现在」是把「不知道」洗成「没问题」，也是本单三条反证之一。
//   - **价与时戳必须同源**（`SameSourceRule`）：`AsOf` 只能来自**产出被采纳价格的同一次取数**
//     —— 同一个 `marketdata.Quote`、同一根 bar、同一行持仓。绝不允许「A 源定价 + B 源配时戳」：
//     那会让两处各自正确的事实拼出一个从未存在过的结论。注释里写死不够，装配侧用例
//     （`cmd/analysis/wiring/risk_gate_quote_test.go`）用「两源价格不同」的替身把它钉住 ——
//     实现一旦改成跨源拼接，价格就对不上。
//   - **未来时戳即拒**：`AsOf` 晚于决策时刻是口径错位（用了未来的 bar），不是「更新鲜」。

import (
	"context"
	"fmt"
	"time"
)

// ReferencePriceSource 标识一份参考价由**哪个源**产出。它的用途有两个：
// 判据里如实点名（「不可判是因为持仓价没时戳」），以及挡住「拿不认识的源当有源」。
type ReferencePriceSource string

const (
	// SourceBrokerPosition 是 broker 持仓行里的现价（`trading.PositionInfo.CurrentPrice`）。
	//
	// 今天它**结构上无法给 as-of**：`PositionInfo` 没有任何时间字段。所以本源产出的
	// `ReferenceQuote.AsOf` 恒为零值，新鲜度判定必然落到「不可判」——这是如实登记，
	// 不是缺陷待补的默认值（给它编一个时戳等于伪造市场事实）。
	SourceBrokerPosition ReferencePriceSource = "broker_position"
	// SourceRealtimeQuote 是行情面的实时快照（`marketdata.Quote`）。
	//
	// 它是今天**唯一自带时戳**的源：`Quote.Timestamp` 与 `Quote.Close` 出自同一次快照，
	// 天然同源。
	SourceRealtimeQuote ReferencePriceSource = "realtime_quote"
	// SourceMarketBar 是行情面的 K 线（`domain.OHLCV`），as-of 取 `VisibleAt`（PIT 可见时刻）。
	//
	// `VisibleAt` 零值 = 该取数路径**没有声明**可见时刻（`OHLCV.Frequency` 同为「未声明」
	// 的遗留路径即是此形），此时同样只能给零 `AsOf`。
	SourceMarketBar ReferencePriceSource = "market_bar"
)

// Known 报告该来源是否在登记表内。未知来源 ⇒ 不可判（不认识的源不能自称给了时戳）。
func (s ReferencePriceSource) Known() bool {
	switch s {
	case SourceBrokerPosition, SourceRealtimeQuote, SourceMarketBar:
		return true
	default:
		return false
	}
}

// Timed 报告该来源在今天的实现里**是否可能**给出 as-of。
//
// 它与 `Known` 分开：`SourceBrokerPosition` 是认识的源，但结构上不可能定时（见其注释）。
// 报告/读面用它区分「源不认识」与「源认识了但这条渠道没有时戳」。
func (s ReferencePriceSource) Timed() bool {
	switch s {
	case SourceRealtimeQuote, SourceMarketBar:
		return true
	default:
		return false
	}
}

// ReferenceQuote 是一份**带 as-of 的参考价**：价格、它对应哪个时刻、由谁产出。
//
// 同源纪律（`SameSourceRule`）：三个字段必须来自同一次取数。装配侧只允许这样构造 ——
// 拿到 `marketdata.Quote` 就同时取 `Close` 与 `Timestamp`；拿到 bar 就同时取 `Close` 与
// `VisibleAt`；拿到持仓行就只能给 `CurrentPrice` + **零** `AsOf`。禁止跨对象拼装。
type ReferenceQuote struct {
	// Price 是本次决策可采用的价格。必须为正的有限值（0/负/NaN 都不是价格）。
	Price float64
	// AsOf 是这份价格**对应的时刻**（bar 的可见时刻 / 快照时戳）。
	//
	// 零值 = 该源无法证明新鲜。它**不是**「当前」，也不是「很久以前」——调用方不得
	// 用它做任何时间算术，`Validate` 会直接拒绝。
	AsOf time.Time
	// Source 是产出该价格的源（见上）。
	Source ReferencePriceSource
}

// HasAsOf 报告这份价是否带了可判的时戳（零值 ⇒ false）。
func (q ReferenceQuote) HasAsOf() bool { return !q.AsOf.IsZero() }

// Validate 校验一份参考价是否**可判**。
//
// 四种情况全拒：价格非法、来源不认识、缺 as-of、as-of 在未来。前两种是「这份数不可用」，
// 后两种是「这份数的新鲜度不可判」—— 两者都不能当成「新鲜」继续往下走。
//
// `decision` 零值时不判未来（调用方还没给决策时刻，`freshness_session` 的自检会拒绝）；
// 除此之外不读任何墙钟（ADR-044 D3）。
func (q ReferenceQuote) Validate(decision time.Time) error {
	if !positive(q.Price) || !finite(q.Price) {
		return fmt.Errorf("risk: 参考价 %v 非法（来源 %q）—— 非正/非有限的值不是价格，无法判新鲜度", q.Price, q.Source)
	}
	if !q.Source.Known() {
		// 不认识的源不能自称给出了时戳：这是「不可判」，由新鲜度门记 not_evaluated。
		return fmt.Errorf("risk: 参考价来源 %q 未登记 —— 不认识的源不能自称给出了时戳，按不可判拒绝（%w）",
			q.Source, ErrFreshnessUndecidable)
	}
	if q.AsOf.IsZero() {
		return fmt.Errorf(
			"risk: 参考价（来源 %q，价 %v）没有 as-of —— 缺时戳不等于新鲜，按不可判拒绝（V-42.P4 输入新鲜度；不把「不知道」洗成「当前」；%w）",
			q.Source, q.Price, ErrFreshnessUndecidable)
	}
	if !decision.IsZero() && q.AsOf.After(decision) {
		return fmt.Errorf(
			"risk: 参考价 as-of %s 晚于决策时刻 %s（来源 %q）—— 未来时戳是口径错位（前视泄漏），不是「更新鲜」",
			q.AsOf.Format(time.RFC3339), decision.Format(time.RFC3339), q.Source)
	}
	return nil
}

// ReferenceQuoteReader 是「带 as-of 的参考价」取数口。
//
// 它刻意**不替换** `PortfolioReader`：`ReferencePrice` 仍服务于权重折算（那条路只要价格），
// 本端口只服务于新鲜度判定（要价格 + 时戳 + 来源）。两个端口共享同一套优先级，但用途不同。
//
// `decision` 由调用方显式给出（不读墙钟）：它既是「as-of 不得在未来」的上界，也是
// 「以哪一时刻为终点取最近一根 bar」的窗口右端。
type ReferenceQuoteReader interface {
	ReferenceQuote(ctx context.Context, symbol string, decision time.Time) (ReferenceQuote, error)
}
