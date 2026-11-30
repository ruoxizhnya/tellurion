package tracker

// E-V22-2（I-V22.P2）：T+1 不变量在**事件序**中的落地。
//
// 判据入口之一：`go test ./pkg/backtest/tracker -run TestT1 -v`
//（设计 I-V22.P2 验收列给出的第二条命令）。
//
// 本用例走**生产路径** `ApplyTrade`（NewEngine 恒装执行服务，买入经此落账），
// 按事件序推进：第 1 天买入 → 当日卖出必须被拒（T+1）→ `AdvanceDay` 滚动
// → 第 2 天卖出成功。它钉住的是「事件推进驱动 T+1 交收」这一接线，而不是
// settlement 原语本身（后者见 `./pkg/settlement -run TestT1`）。

import (
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
)

func TestT1(t *testing.T) {
	tr := newTestTracker(1_000_000.0)
	const sym = "600000.SH"
	day1 := time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2023, 1, 3, 0, 0, 0, 0, time.UTC)

	// 事件 1：第 1 天买入 1000 股。
	if _, err := tr.ApplyTrade(domain.Trade{
		Symbol: sym, Direction: domain.DirectionLong, Quantity: 1000, Price: 10, Timestamp: day1,
	}); err != nil {
		t.Fatalf("第 1 天买入失败: %v", err)
	}

	// 事件 2：同一交易日卖出必须被 T+1 拒绝。
	if _, err := tr.ApplyTrade(domain.Trade{
		Symbol: sym, Direction: domain.DirectionClose, Quantity: 1000, Price: 10, Timestamp: day1,
	}); err == nil {
		t.Fatal("当日买入不可卖：同日卖出应被 T+1 拒绝，但未报错")
	}

	// 事件 3：收盘滚动（事件序推进到下一交易日）。
	tr.AdvanceDay(day1)

	// 事件 4：第 2 天卖出成功。
	if _, err := tr.ApplyTrade(domain.Trade{
		Symbol: sym, Direction: domain.DirectionClose, Quantity: 1000, Price: 10, Timestamp: day2,
	}); err != nil {
		t.Fatalf("次日卖出应成功（T+1 已解锁），得到错误: %v", err)
	}
}
