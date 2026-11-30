package execution

// I-V03.P2 / E-V03-2（core 侧切片）：执行面的**三个注入点**。
//
// 现状（取证）：本包只有 `ExecutionPort`（出站执行），时间与行情仍由调用方
// 直接拿墙钟 / 直接摸数据源 —— 于是「同一份策略在回测与实盘里是不是走同一条
// 执行路径」只能靠读代码回答。本文件把执行面依赖的外部世界收成三个口：
//
//	Clock          — 唯一时间来源（回测 = 虚拟时钟，实盘 = 墙钟）
//	MarketFeed     — 行情输入（回测 = 快照/回放，实盘 = 订阅）
//	ExecutionAdapter — 执行端（与 ExecutionPort 同一能力面）
//
// 装配口径（设计 §1 I-V03.P2 的失败口径）：**任一注入点缺失 ⇒ 装配失败**。
// 缺 Clock 就退到 `time.Now()`、缺 Feed 就退回直连 provider 的实现，都会让
// 「回测与实盘同构」这句设计承诺变成一句注释。

import (
	"context"
	"fmt"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// Clock 是执行面唯一的**时间来源**。
//
// 回测注入虚拟时钟（事件内核推进），实盘注入墙钟；同一段执行代码只认这个
// 接口，因此不会出现「回测里某处偷偷 time.Now()」的路径。
type Clock interface {
	// Now 返回当前逻辑时刻（UTC）。
	Now() time.Time
}

// MarketFeed 是执行面消费的行情输入。
//
// 形状与 `pkg/marketdata.BarReader` / `marketdata.Router.Bars` 一致：回测的
// 快照源、实盘的推送适配器都能直接实现它，不需要新的一层包装。
type MarketFeed interface {
	Bars(ctx context.Context, freq market.Frequency, symbol string, start, end time.Time) ([]market.OHLCV, error)
}

// ExecutionAdapter 是执行端适配器。
//
// 刻意用别名而不是新接口：注入点与引擎出站契约必须是**同一张能力面**，
// 多一个形状就会多一条「这个适配器和那个 port 不是一回事」的分叉。
type ExecutionAdapter = ExecutionPort

// Adapters 是一次执行面装配的结果（三个注入点同时到位）。
type Adapters struct {
	clock Clock
	feed  MarketFeed
	exec  ExecutionAdapter
}

// NewAdapters 装配三个注入点。任一为 nil ⇒ 错误并点名缺的是哪个。
func NewAdapters(clk Clock, feed MarketFeed, exec ExecutionAdapter) (*Adapters, error) {
	if clk == nil {
		return nil, fmt.Errorf("execution: 缺少 Clock 适配器 —— 执行面不得回退到墙钟（回测/实盘的时间来源必须显式）")
	}
	if feed == nil {
		return nil, fmt.Errorf("execution: 缺少 MarketFeed 适配器 —— 执行面不得直连数据源")
	}
	if exec == nil {
		return nil, fmt.Errorf("execution: 缺少 ExecutionAdapter —— 没有执行端就没有执行面")
	}
	return &Adapters{clock: clk, feed: feed, exec: exec}, nil
}

// Clock 返回注入的时钟。
func (a *Adapters) Clock() Clock { return a.clock }

// Feed 返回注入的行情源。
func (a *Adapters) Feed() MarketFeed { return a.feed }

// Exec 返回注入的执行端。
func (a *Adapters) Exec() ExecutionAdapter { return a.exec }
