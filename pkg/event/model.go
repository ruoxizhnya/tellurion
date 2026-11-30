package event

// V-12.P1 / V-12.P2：事件内核骨架的事件模型（ADR-044 D2/D3）。
//
// 事件词汇**只有一套**，在跨仓纯形状层 `contracts/domain/market`：
// `MarketEvent / SignalEvent / OrderEvent / FillEvent`。本包不重复定义事件
// 类型，只定义事件内核需要的**排序语义**——这样「一套词汇」不会被内核包
// 再分叉出一套。
//
// 排序键（ADR-044 D3）：
//   - 第一键：事件时间 `timestamp_utc_ms`，严格非降；
//   - 第二键：事件类型优先级（market → signal → order → fill）；
//   - 第三键：同类型内序号 `sequence`。
//
// (timestamp, type, sequence) 三元组在同一内核 run 内唯一：命中重复即视为
// 「同一事件被投递两次」，直接拒绝——否则队列出队序会依赖投递次序，破坏
// 逐位可复现。

import (
	"fmt"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// EventRank 返回事件类型在同时间戳内的排序优先级（越小越先出队）。
//
// 优先级不是随意定的：行情先到，策略才能基于可见行情产生信号；信号先于
// 订单、订单先于成交。未知类型返回一个最大的秩（但仍可入队并计入摘要，
// 让「多出来的类型」在测试里显形，而不是被静默丢弃）。
func EventRank(t cdom.EventType) int {
	switch t {
	case cdom.EventTypeMarket:
		return 0
	case cdom.EventTypeSignal:
		return 1
	case cdom.EventTypeOrder:
		return 2
	case cdom.EventTypeFill:
		return 3
	default:
		return 4
	}
}

// eventKey 是事件在内核 run 内的唯一排序键。
type eventKey struct {
	ts   int64
	rank int
	seq  uint64
}

// keyOf 抽取一个事件的三元排序键。
func keyOf(ev cdom.Event) eventKey {
	return eventKey{ts: ev.EventTimestampUTCms(), rank: EventRank(ev.EventType()), seq: ev.Sequence()}
}

// ValidateKey 校验事件三元键合法（时间戳为正、类型已知）。
func ValidateKey(ev cdom.Event) error {
	if ev.EventTimestampUTCms() <= 0 {
		return fmt.Errorf("event: 事件时间必须为正，得到 %d", ev.EventTimestampUTCms())
	}
	if !ev.EventType().Valid() {
		return fmt.Errorf("event: 未知事件类型 %q", ev.EventType())
	}
	return ev.Validate()
}
