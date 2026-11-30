package event

// V-12.P1 / V-12.P6（K1 骨架）：事件内核的最小确定性 run。
//
// 本切片只做一件事：把一批**已冻结的 MarketBar** 经确定性归并与队列，产出一条
// 逐位可复现的事件序（摘要）。它是 K1「同一冻结输入两次 run 逐位一致 / 事件序
// 可重放」的最小可验收形态；信号、撮合与组合状态机在后续切片（`fill.go`、
// tracker 接入）补上，本文件不越界。
//
// 归并纪律（ADR-044 D3）：
//   - 取数可以并发，但**进入事件队列前**按稳定键 (timestamp, symbol) 归并排序，
//     序号取排序后下标——于是出队序只取决于输入集合，与投递/取数完成序无关；
//   - 同一输入的不同到达顺序必须得到同一摘要（`TestDeterministicOrder` 钉住）。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// RunResult 是一次事件内核 run 的摘要与计数。
type RunResult struct {
	// Events 是出队（被消费）的事件数。
	Events int
	// Digest 是事件序的 SHA-256 摘要（类型|时间|序号 逐行拼接）。
	Digest string
}

// Run 消费一批已冻结的 MarketBar，产出确定性的事件序摘要。
//
// 输入为空时返回零事件与空输入摘要（仍确定性）。
func Run(bars []cdom.MarketBar) (RunResult, error) {
	// 稳定归并：拷贝后按 (timestamp, symbol) 排序，杜绝「到达序决定归并序」。
	ordered := append([]cdom.MarketBar(nil), bars...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].TimestampUTCms() != ordered[j].TimestampUTCms() {
			return ordered[i].TimestampUTCms() < ordered[j].TimestampUTCms()
		}
		return ordered[i].Symbol() < ordered[j].Symbol()
	})

	q := NewQueue(NewClock())
	for i, bar := range ordered {
		ev, err := cdom.NewMarketEvent(bar, uint64(i))
		if err != nil {
			return RunResult{}, err
		}
		if err := q.Push(ev); err != nil {
			return RunResult{}, err
		}
	}

	h := sha256.New()
	var res RunResult
	for q.Len() > 0 {
		ev, err := q.Pop()
		if err != nil {
			return RunResult{}, err
		}
		// 摘要字段固定为「类型|时间|序号」，避免把 symbol 等可变文本混进顺序判据。
		fmt.Fprintf(h, "%s|%d|%d\n", ev.EventType(), ev.EventTimestampUTCms(), ev.Sequence())
		res.Events++
	}
	res.Digest = hex.EncodeToString(h.Sum(nil))
	return res, nil
}
