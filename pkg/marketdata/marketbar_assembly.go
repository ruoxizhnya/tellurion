package marketdata

// I-V28.P4 / E-V28-1：事件内核输入的**统一装配**（源 → MarketBar）。
//
// 为什么要有这一层：事件内核只消费 `contracts/domain/market.MarketBar`
// （ADR-044 D2），而本仓现存的取数面产出的是**可变**的 `market.OHLCV`：
// 它没有价格/成交量单位、频率与 visible_at 允许为零值（遗留路径就是这么用的）。
// 直接把这些行喂给内核，等于让「元 vs 点」「股 vs 手」「未来数据」三条
// 全部失去判定依据 —— 而且事后没人能证明内核看到的是哪一条。
//
// 本文件只做一件事：把「源声明的装配口径」+ 一条 OHLCV 折成一条已冻结的
// MarketBar，任何一项缺失都不夹紧、不补默认值，一律拒绝（fail-closed）。
// 「源是什么」不在这里判断 —— BarReader 是 Router / 快照源 / 回放源共同的
// 形状，装配层不知道也不关心背后是表、是文件还是流。
//
// 适配器缺失 = 装配期失败（设计 §1 I-V28.P4 的失败口径）：`NewBarAssembler`
// 拿不到完整的源声明就返回错误，调用方（装配层）拒绝启动，而不是让回测在
// 第一条 bar 上才发现单位没声明。

import (
	"context"
	"fmt"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// BarReader 是装配层认识的**唯一**取数源形状。
//
// `*Router` 天然满足它（`Bars(ctx, freq, symbol, start, end)`）；测试与
// 快照/回放源按同一签名实现即可，不需要新接口层。
type BarReader interface {
	Bars(ctx context.Context, freq market.Frequency, symbol string, start, end time.Time) ([]market.OHLCV, error)
}

// 编译期自证：进程内唯一的规范层取数路由就是合法的装配源。
var _ BarReader = (*Router)(nil)

// BarSourceSpec 是一条行情源的**装配口径声明**。
//
// 单位、频率、交易状态必须由源声明，而不是由装配层猜：猜错的单位不会报错，
// 只会让回测按错的数量级成交。`AdjustFactor` 同理 —— 0 不是「不调整」，
// 是「没声明」（前复权口径下当日因子恒 > 0）。
type BarSourceSpec struct {
	// Name 是源名（日志/错误信息里点名用）。
	Name string
	// Frequency 是该源产出的频率口径；与行自带频率不一致即拒绝。
	Frequency market.Frequency
	// PriceUnit 是 OHLC 的单位（A 股日线 = CNY/share）。
	PriceUnit market.PriceUnit
	// VolumeUnit 是成交量的单位（规范层唯一入库口径 = share）。
	VolumeUnit market.VolumeUnit
	// AdjustFactor 是该源的复权因子（前复权口径下当日因子，> 0）。
	AdjustFactor float64
	// TradingStatus 是源侧默认交易状态（行自带涨跌停标记时按行覆盖）。
	TradingStatus market.TradingStatus
}

// BarAssembler 把一条源声明固化下来，供内核输入装配复用。
type BarAssembler struct {
	spec BarSourceSpec
}

// NewBarAssembler 校验源声明。任何一项未声明/非法都返回错误 ——
// 「适配器缺失/口径缺失」必须在装配期暴露，而不是在跑数时。
func NewBarAssembler(spec BarSourceSpec) (*BarAssembler, error) {
	if spec.Name == "" {
		return nil, fmt.Errorf("marketdata: 行情源缺少名称 —— 装配失败（无法在错误里点名）")
	}
	if !spec.Frequency.Valid() {
		return nil, fmt.Errorf("marketdata: 行情源 %q 的频率未声明或非法：%q", spec.Name, spec.Frequency)
	}
	if !spec.PriceUnit.Valid() {
		return nil, fmt.Errorf("marketdata: 行情源 %q 的价格单位未声明或非法：%q（元 vs 点必须由源声明）", spec.Name, spec.PriceUnit)
	}
	if !spec.VolumeUnit.Valid() {
		return nil, fmt.Errorf("marketdata: 行情源 %q 的成交量单位未声明或非法：%q（股 vs 手必须由源声明）", spec.Name, spec.VolumeUnit)
	}
	if spec.AdjustFactor <= 0 {
		return nil, fmt.Errorf("marketdata: 行情源 %q 的 adjust_factor 必须是正数，得到 %v（0 是未声明，不是「不调整」）", spec.Name, spec.AdjustFactor)
	}
	if !spec.TradingStatus.Valid() {
		return nil, fmt.Errorf("marketdata: 行情源 %q 的交易状态未声明或非法：%q", spec.Name, spec.TradingStatus)
	}
	return &BarAssembler{spec: spec}, nil
}

// Spec 返回装配口径（只读快照）。
func (a *BarAssembler) Spec() BarSourceSpec { return a.spec }

// Assemble 把一条 OHLCV 折成已冻结的 MarketBar。
//
// 拒绝项（缺一项就拒绝，不补默认值）：
//   - visible_at 为零值（缺时点的数据一律不可用，ADR-049 D4）；
//   - 行自带频率未声明，或与源声明不一致（「这条是什么频率」必须唯一）；
//   - 源声明的单位/状态非法（构造期已判，这里是纵深兜底）。
//
// 交易状态：行自带 `LimitUp` / `LimitDown` 时按行覆盖源侧默认值；成交量 0
// 的 bar 声明为不可成交（当日无成交 = 无法按该 bar 成交，这不是缺失）。
func (a *BarAssembler) Assemble(row market.OHLCV) (market.MarketBar, error) {
	if a == nil {
		return market.MarketBar{}, fmt.Errorf("marketdata: BarAssembler 为 nil —— 装配器缺失")
	}
	if row.VisibleAt.IsZero() {
		return market.MarketBar{}, fmt.Errorf("marketdata: 行情源 %q 的 %s 行缺少 visible_at —— 缺时点拒绝装配", a.spec.Name, row.Symbol)
	}
	if !row.Frequency.Valid() {
		return market.MarketBar{}, fmt.Errorf("marketdata: 行情源 %q 的 %s 行缺少频率（遗留取数路径未声明频率）", a.spec.Name, row.Symbol)
	}
	if row.Frequency != a.spec.Frequency {
		return market.MarketBar{}, fmt.Errorf("marketdata: 行情源 %q 声明频率 %q，但 %s 行自带频率 %q —— 拒绝按源口径改写行数据",
			a.spec.Name, a.spec.Frequency, row.Symbol, row.Frequency)
	}

	status := a.spec.TradingStatus
	switch {
	case row.LimitUp && row.LimitDown:
		return market.MarketBar{}, fmt.Errorf("marketdata: 行情源 %q 的 %s 行同时声明涨停与跌停", a.spec.Name, row.Symbol)
	case row.LimitUp:
		status = market.TradingStatusLimitUp
	case row.LimitDown:
		status = market.TradingStatusLimitDown
	}

	return market.NewMarketBar(market.MarketBarFields{
		TimestampUTCms: row.Date.UTC().UnixMilli(),
		Symbol:         row.Symbol,
		Open:           row.Open,
		High:           row.High,
		Low:            row.Low,
		Close:          row.Close,
		Volume:         row.Volume,
		IsTradable:     status.Tradable() && row.Volume > 0,
		AdjustFactor:   a.spec.AdjustFactor,
		TradingStatus:  status,
		Frequency:      a.spec.Frequency,
		VisibleAt:      row.VisibleAt,
		PriceUnit:      a.spec.PriceUnit,
		VolumeUnit:     a.spec.VolumeUnit,
	})
}

// AssembleBars 批量装配。错误点名第几条（0 基）与 symbol，方便直接定位源行。
func (a *BarAssembler) AssembleBars(rows []market.OHLCV) ([]market.MarketBar, error) {
	out := make([]market.MarketBar, 0, len(rows))
	for i, row := range rows {
		bar, err := a.Assemble(row)
		if err != nil {
			return nil, fmt.Errorf("marketdata: 装配第 %d 条 bar 失败（symbol=%q）: %w", i, row.Symbol, err)
		}
		out = append(out, bar)
	}
	return out, nil
}

// Load 从源取数并装配成事件内核的输入序列。
//
// nil 源 = 适配器缺失 ⇒ 错误（装配期就该失败，而不是返回空序列让内核
// 「安静地没有行情」）。
func (a *BarAssembler) Load(ctx context.Context, src BarReader, symbol string, start, end time.Time) ([]market.MarketBar, error) {
	if a == nil {
		return nil, fmt.Errorf("marketdata: BarAssembler 为 nil —— 装配器缺失")
	}
	if src == nil {
		return nil, fmt.Errorf("marketdata: 行情源 %q 没有装配取数适配器（nil BarReader）", a.spec.Name)
	}
	rows, err := src.Bars(ctx, a.spec.Frequency, symbol, start, end)
	if err != nil {
		return nil, fmt.Errorf("marketdata: 行情源 %q 取数失败（%s）: %w", a.spec.Name, symbol, err)
	}
	return a.AssembleBars(rows)
}
