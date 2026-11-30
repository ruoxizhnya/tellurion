package settlement

// E-V22-2（I-V22.P2）：T+1 交收不变量。
//
// 判据入口：`go test ./pkg/settlement -run TestT1 -v`（设计 §3 钉定）。
//
// T+1 的实现**已具备**（`RollOver` / `SellableQty`），V-22.P2 是 `[复用]` 不是
// 新建；本用例只钉住不变量本身，防止将来「顺手优化」把当日买入弄成可卖：
//
//   - 当日买入（QuantityToday）不可卖：QuantityYesterday == 0 ⇒ 可卖 0；
//   - 收盘滚动（RollOver）后，当日买入转为昨日持仓 ⇒ 次日可卖；
//   - 昨日持仓为负（异常）时，可卖量夹到 0，不产生负可卖。

import "testing"

func TestT1(t *testing.T) {
	t.Parallel()

	// 1. 当日买入全部锁仓：没有昨日持仓 ⇒ 可卖 0。
	if got := SellableQty(0); got != 0 {
		t.Fatalf("当日买入不可卖：SellableQty(0) 应为 0，得到 %v", got)
	}

	// 2. 昨日持仓全额可卖。
	if got := SellableQty(300); got != 300 {
		t.Fatalf("昨日持仓 300 股应全额可卖，得到 %v", got)
	}

	// 3. 事件序：第 1 天买入 → 收盘滚动 → 第 2 天可卖。
	//    RollOver(yesterday, today) = (today, 0)：今天的量转成明天的「昨日」。
	yesterday, today := RollOver(0, 500)
	if today != 0 {
		t.Fatalf("收盘滚动后当日持仓必须清零，得到 %v", today)
	}
	if got := SellableQty(yesterday); got != 500 {
		t.Fatalf("次日可卖应等于前一交易日买入量 500，得到 %v", got)
	}

	// 4. 负的昨日持仓（数据异常）夹到 0，不允许负可卖。
	if got := SellableQty(-100); got != 0 {
		t.Fatalf("负持仓的可卖量必须夹到 0，得到 %v", got)
	}

	// 5. 平仓阈值：低于 FlatThreshold 视为已平。
	if !IsFlat(0) {
		t.Fatal("0 持仓必须判为已平")
	}
	if IsFlat(100) {
		t.Fatal("100 股持仓不得判为已平")
	}
}
