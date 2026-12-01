package backtest

// I-V38.P5（E-V38-3 core 腿）的行为判据：
// 休眠期影子单只记录、不落真单 —— 用真账为 0 与影子满额两件事同时成立来证明。

import (
	"errors"
	"testing"
)

func TestDormancyShadow(t *testing.T) {
	shadow := NewDormancyShadow()

	// ① 无原因不得进入休眠；未休眠不得唤醒。
	if err := shadow.Enter(""); !errors.Is(err, ErrDormancyReasonRequired) {
		t.Fatalf("无原因进入休眠必须拒绝：%v", err)
	}
	if err := shadow.Wake("测试提前唤醒"); !errors.Is(err, ErrNotDormant) {
		t.Fatalf("未休眠时唤醒必须拒绝：%v", err)
	}

	// ② 休眠期：5 笔本该下的单全部只记影子，真账一条不落。
	if err := shadow.Enter("volatility>=0.02 连续 3 期确认（failure.cn.fixture.v1）"); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if dormant, reason := shadow.Dormant(); !dormant || reason == "" {
		t.Fatalf("应处于休眠且带原因：dormant=%v reason=%q", dormant, reason)
	}
	ledger := make([]ShadowTrade, 0, 5)
	for period := 0; period < 5; period++ {
		trade := ShadowTrade{Period: period, Symbol: "600000", Side: "buy", Quantity: 100, Price: 10, Reason: "signal"}
		err := shadow.Execute(trade, func(ShadowTrade) {
			ledger = append(ledger, trade)
		})
		if !errors.Is(err, ErrDormant) {
			t.Fatalf("第 %d 笔应收 ErrDormant：%v", period, err)
		}
	}
	if len(ledger) != 0 {
		t.Fatalf("休眠期真账必须为空，得到 %d 笔", len(ledger))
	}
	records := shadow.Records()
	if len(records) != 5 {
		t.Fatalf("影子记录 = %d, want 5", len(records))
	}
	for i, record := range records {
		if record.Period != i || record.Symbol != "600000" {
			t.Fatalf("第 %d 条影子记录不对：%+v", i, record)
		}
	}

	// ③ 记录副本不可反写内部账（防止调用方靠改返回值伪造影子）。
	records[0].Price = 999
	if shadow.Records()[0].Price == 999 {
		t.Fatal("Records() 必须返回副本")
	}

	// ④ 唤醒后同一入口照常落真单，且不新增影子。
	if err := shadow.Wake("连续 2 期不再识别为失败环境"); err != nil {
		t.Fatalf("Wake: %v", err)
	}
	for period := 5; period < 8; period++ {
		trade := ShadowTrade{Period: period, Symbol: "600000", Side: "buy", Quantity: 100, Price: 10, Reason: "signal"}
		if err := shadow.Execute(trade, func(ShadowTrade) {
			ledger = append(ledger, trade)
		}); err != nil {
			t.Fatalf("唤醒后第 %d 笔不应被拒：%v", period, err)
		}
	}
	if len(ledger) != 3 {
		t.Fatalf("唤醒后真账 = %d 笔, want 3", len(ledger))
	}
	if len(shadow.Records()) != 5 {
		t.Fatalf("唤醒后影子记录不应增加：%d", len(shadow.Records()))
	}
}
