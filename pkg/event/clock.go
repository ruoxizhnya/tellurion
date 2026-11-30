package event

// V-12.P2：严格单调的逻辑时钟（ADR-044 D3 第 1 条）。
//
// 事件内核里没有墙钟：一切时间来自被回放的事件流。时钟只许前进或原地
// （同一时间戳的多条事件共享一个 tick），**绝不回退**——事件时间倒退意味着
// 数据乱序或内核用错了顺序，继续跑等于把未来数据塞进过去。

import (
	"errors"
	"fmt"
)

// ErrTimeRegression 表示试图把逻辑时钟拨回过去。
var ErrTimeRegression = errors.New("event: 逻辑时钟不得回退")

// Clock 是逻辑时钟：记录已推进到的最大事件时间（UTC 毫秒）。
//
// 零值可用；`Now()` 在未推进前返回 0。时间戳恒为正，故 0 天然表示「尚未开始」。
type Clock struct {
	now     int64
	started bool
}

// NewClock 返回一个未开始的逻辑时钟。
func NewClock() *Clock { return &Clock{} }

// Now 返回当前逻辑时间（UTC 毫秒，未开始时为 0）。
func (c *Clock) Now() int64 { return c.now }

// Started 报告时钟是否已推进过。
func (c *Clock) Started() bool { return c.started }

// Advance 把逻辑时钟推进到 ts。
//
// 规则：
//   - ts 必须为正；
//   - 允许 ts == 当前（同一时间戳的多事件）；
//   - 拒绝 ts < 当前（时间倒退）。
func (c *Clock) Advance(ts int64) error {
	if ts <= 0 {
		return fmt.Errorf("event: 逻辑时钟推进到非正时间 %d", ts)
	}
	if c.started && ts < c.now {
		return fmt.Errorf("%w: 当前 %d，试图推进到 %d", ErrTimeRegression, c.now, ts)
	}
	c.now = ts
	c.started = true
	return nil
}
