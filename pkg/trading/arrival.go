package trading

// I-V17.P7（E-V17-4）：决策时点价捕获。
//
// 到达价不是可有可无的元数据：滑点分解的 arrival 基准、TCA 的决策质量归因
// 全部以它为起点。没有捕获点，真实路径上的分解永远是「不可判定」。但捕获
// 必须满足三个条件，否则那个值比没有更糟：
//
//  1. **带来源**：哪一路行情（feed / 适配器名）。不同源的价格不可比，
//     事后无法复核的观测不能进 TCA；
//  2. **带时戳**：哪个时刻的价（行情自身时戳，不是落账时刻）。到达价是
//     「决策→下单那一刻」的价，晚一分钟就是另一个观测；
//  3. **拿不到就未覆盖**：源未装配 / 读失败 / 非正价 / 缺来源 / 缺时戳，
//     一律 `uncovered` 且原因必填。绝不填 0，绝不拿成交价或收盘价顶替 ——
//     那是把成本缺口洗成「成本为零」。
//
// 本文件只做捕获，不写账本：实盘订单 → 账本的写点按裁决挂起（见
// docs/TASKS.md 的 CORE-V2-V17-ARRIVAL-LEDGER-WRITE），重开条件 = X6c
// 真钱通道验收时一并落地。

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/ledger"
)

// ArrivalQuote 是决策时点的一条行情观测（值 + 来源 + 时戳）。
type ArrivalQuote struct {
	// Price 是按订单方向选定的**对手价**（买→卖一，卖→买一）。
	Price float64
	// Source 是行情来源（哪一路）。空串视为捕获失败。
	Source string
	// ObservedAt 是行情自身的时戳（哪个时刻）。零值视为捕获失败。
	ObservedAt time.Time
}

// ArrivalSource 是决策→下单路径上取得到达价的唯一入口。
//
// 实现必须**只**返回真实行情观测：没有报价时返回 error，不得回退到成交价、
// 收盘价或 0（那三样都不是到达价）。`Name` 用于在未覆盖原因里写明是哪一路
// 行情失效，便于事后定位是哪个源的问题。
type ArrivalSource interface {
	Name() string
	ObserveArrival(ctx context.Context, symbol string, side cdom.Direction) (ArrivalQuote, error)
}

// CaptureArrival 在决策时点捕获到达价；任何一步失败都降级成 uncovered + 原因。
//
// 返回值**恒为合法观测**（captured 或带原因的 uncovered），调用方可以直接
// 写账本或编码上 wire；不需要（也不允许）再自行填默认值。
func CaptureArrival(ctx context.Context, src ArrivalSource, symbol string, side cdom.Direction) ledger.PriceObservation {
	if src == nil {
		return ledger.UncoveredPrice(
			"决策时点行情源未装配：没有可用行情，到达价记未覆盖（不得用成交价/收盘价/0 顶替）")
	}
	name := strings.TrimSpace(src.Name())
	if name == "" {
		name = "unknown"
	}
	quote, err := src.ObserveArrival(ctx, symbol, side)
	if err != nil {
		return ledger.UncoveredPrice(fmt.Sprintf(
			"决策时点行情源 %s 读取 %s 失败：%v（到达价未捕获，不得用成交价/收盘价/0 顶替）", name, symbol, err))
	}
	if math.IsNaN(quote.Price) || math.IsInf(quote.Price, 0) || quote.Price <= 0 {
		return ledger.UncoveredPrice(fmt.Sprintf(
			"决策时点行情源 %s 对 %s 返回非法价格 %v：到达价未捕获", name, symbol, quote.Price))
	}
	obs, err := ledger.CapturePriceAt(quote.Price, quote.Source, quote.ObservedAt)
	if err != nil {
		return ledger.UncoveredPrice(fmt.Sprintf(
			"决策时点行情源 %s 对 %s 的观测不可用（%v）：到达价未捕获", name, symbol, err))
	}
	return obs
}

// QuoteFeedArrivalSource 把「按 symbol 取实时行情」的 feed 适配成 ArrivalSource。
//
// 对手价口径：买取卖一（Ask），卖取买一（Bid）。缺对应一侧时返回 error，
// **不回退 Close** —— 收盘价不是决策时点的可成交价，用它顶替到达价会把
// 冲击滑点系统性地算进到达滑点里。
type QuoteFeedArrivalSource struct {
	name  string
	quote func(symbol string) (Quote, error)
}

// NewQuoteFeedArrivalSource 构造行情源适配器；name 与 quote 都必填。
func NewQuoteFeedArrivalSource(name string, quote func(symbol string) (Quote, error)) (*QuoteFeedArrivalSource, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, fmt.Errorf("arrival: 行情源必须有名（无法归因到哪一路行情的观测不可入账）")
	}
	if quote == nil {
		return nil, fmt.Errorf("arrival: 行情读取函数必填")
	}
	return &QuoteFeedArrivalSource{name: trimmed, quote: quote}, nil
}

// Name 返回行情源名称。
func (s *QuoteFeedArrivalSource) Name() string { return s.name }

// ObserveArrival 取当前报价的对手价；缺时戳或缺对应一侧即报错。
func (s *QuoteFeedArrivalSource) ObserveArrival(_ context.Context, symbol string, side cdom.Direction) (ArrivalQuote, error) {
	quote, err := s.quote(symbol)
	if err != nil {
		return ArrivalQuote{}, err
	}
	if quote.Timestamp.IsZero() {
		return ArrivalQuote{}, fmt.Errorf("行情 %s 缺时戳：无法确定到达价对应的时刻", symbol)
	}
	price, sideName := quote.Bid, "买一"
	if side == cdom.DirectionLong {
		price, sideName = quote.Ask, "卖一"
	}
	if price <= 0 {
		return ArrivalQuote{}, fmt.Errorf("行情 %s 无%s（不得用收盘价 %.4f 顶替到达价）", symbol, sideName, quote.Close)
	}
	return ArrivalQuote{Price: price, Source: s.name, ObservedAt: quote.Timestamp}, nil
}
