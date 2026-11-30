package event

// V-12.P2：确定性事件队列（ADR-044 D3 第 2、3 条）。
//
// 队列按 (时间, 类型优先级, 序号) 三元键出队，等价于「逻辑时钟严格非降 +
// 同时间戳按类型与序号排序」。入队顺序**不影响**出队顺序：三元键在 run 内
// 唯一，重复键直接拒绝（否则同一事件被投递两次会让出队序依赖投递次序）。
//
// 为什么用 container/heap 而不是先排序再遍历：事件在推进过程中会**动态产生**
// （行情 → 信号 → 订单 → 成交），不是一次性给定的静态切片；一个按三元键
// 排序的优先队列才能保证「后产生的事件也按同一口径插队」。

import (
	"container/heap"
	"fmt"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// ErrDuplicateEvent 表示同一三元键（时间, 类型, 序号）被投递两次。
var ErrDuplicateEvent = fmt.Errorf("event: 重复事件（时间/类型/序号相同）")

// queueItem 是队列元素。
type queueItem struct {
	ev  cdom.Event
	key eventKey
}

// priorityQueue 是 container/heap 的堆实现，按三元键升序。
type priorityQueue []queueItem

func (q priorityQueue) Len() int { return len(q) }
func (q priorityQueue) Less(i, j int) bool {
	a, b := q[i].key, q[j].key
	if a.ts != b.ts {
		return a.ts < b.ts
	}
	if a.rank != b.rank {
		return a.rank < b.rank
	}
	return a.seq < b.seq
}
func (q priorityQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *priorityQueue) Push(x any)   { *q = append(*q, x.(queueItem)) }
func (q *priorityQueue) Pop() any {
	old := *q
	n := len(old)
	it := old[n-1]
	*q = old[:n-1]
	return it
}

// Queue 是事件内核的确定性事件队列。
//
// 它持有一个逻辑时钟：出队时把时钟推进到该事件的时间，若出队事件时间早于
// 当前时钟（只可能来自「先出队较晚事件、再入队较早事件」的非法投递）则报错。
type Queue struct {
	clock *Clock
	pq    priorityQueue
	seen  map[eventKey]struct{}
}

// NewQueue 基于给定逻辑时钟构造空队列。
func NewQueue(clock *Clock) *Queue {
	if clock == nil {
		clock = NewClock()
	}
	q := &Queue{clock: clock, seen: make(map[eventKey]struct{})}
	heap.Init(&q.pq)
	return q
}

// Clock 返回队列持有的逻辑时钟。
func (q *Queue) Clock() *Clock { return q.clock }

// Len 返回队列当前元素数。
func (q *Queue) Len() int { return q.pq.Len() }

// Push 校验并入队一个事件；三元键重复即拒绝。
func (q *Queue) Push(ev cdom.Event) error {
	if err := ValidateKey(ev); err != nil {
		return err
	}
	k := keyOf(ev)
	if _, dup := q.seen[k]; dup {
		return fmt.Errorf("%w: 时间=%d 类型=%s 序号=%d", ErrDuplicateEvent, k.ts, ev.EventType(), k.seq)
	}
	q.seen[k] = struct{}{}
	heap.Push(&q.pq, queueItem{ev: ev, key: k})
	return nil
}

// Pop 出队时间最早、类型秩最小、序号最小的事件，并把逻辑时钟推进到它。
func (q *Queue) Pop() (cdom.Event, error) {
	if q.pq.Len() == 0 {
		return nil, fmt.Errorf("event: 队列为空")
	}
	it := heap.Pop(&q.pq).(queueItem)
	if err := q.clock.Advance(it.key.ts); err != nil {
		return nil, err
	}
	delete(q.seen, it.key)
	return it.ev, nil
}
