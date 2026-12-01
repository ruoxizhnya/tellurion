package risk

// I-V38.P4（E-V38-3 core 腿）的行为判据：
// 连续 N 期确认才切换；确认期只记录、不生效（不是靠注释声明，而是逐期比对）。

import (
	"errors"
	"testing"
)

func TestRegimeConfirmation(t *testing.T) {
	// ① 不补默认值：确认期数 < 1 / 初始状态为空一律拒绝。
	if _, err := NewRegimeConfirmation(0, "sideways"); !errors.Is(err, ErrRegimeConfirmationRequired) {
		t.Fatalf("确认期数 0 必须拒绝：%v", err)
	}
	if _, err := NewRegimeConfirmation(1, ""); !errors.Is(err, ErrRegimeInitialRequired) {
		t.Fatalf("缺初始状态必须拒绝：%v", err)
	}

	// ② 连续 3 期才生效：前两期生效值不动，但影子逐期有记录。
	confirmation, err := NewRegimeConfirmation(3, "sideways")
	if err != nil {
		t.Fatalf("NewRegimeConfirmation: %v", err)
	}
	for period := 0; period < 2; period++ {
		effective, switched := confirmation.Observe(period, "bear")
		if switched {
			t.Fatalf("第 %d 期不得切换（确认期未满）", period)
		}
		if effective != "sideways" {
			t.Fatalf("第 %d 期生效值 = %q, want sideways（确认期内不生效）", period, effective)
		}
		shadow := confirmation.Shadow()
		if len(shadow) != period+1 {
			t.Fatalf("第 %d 期影子记录 = %d, want %d", period, len(shadow), period+1)
		}
		last := shadow[len(shadow)-1]
		if last.Effective != "sideways" || last.Candidate != "bear" || last.Streak != period+1 {
			t.Fatalf("第 %d 期影子记录不对：%+v", period, last)
		}
	}
	effective, switched := confirmation.Observe(2, "bear")
	if !switched || effective != "bear" {
		t.Fatalf("第 3 期必须切换到 bear：effective=%q switched=%v", effective, switched)
	}
	if confirmation.Effective() != "bear" {
		t.Fatalf("Effective() = %q, want bear", confirmation.Effective())
	}

	// ③ 单期抖动不切换：bear 生效后，sideways/bear/sideways 交替不得改写生效值。
	jitter, err := NewRegimeConfirmation(2, "bear")
	if err != nil {
		t.Fatalf("NewRegimeConfirmation: %v", err)
	}
	for _, observed := range []string{"sideways", "bear", "sideways", "bear"} {
		got, switched := jitter.Observe(10, observed)
		if switched {
			t.Fatalf("抖动序列 %q 触发了切换", observed)
		}
		if got != "bear" {
			t.Fatalf("抖动期生效值 = %q, want bear", got)
		}
	}
	if jitter.Effective() != "bear" {
		t.Fatalf("抖动后生效值 = %q, want bear", jitter.Effective())
	}

	// ④ 回切同样要连续确认：连续 2 期 sideways 才回到 sideways。
	if _, switched := jitter.Observe(20, "sideways"); switched {
		t.Fatal("回切第 1 期不得生效")
	}
	back, switched := jitter.Observe(21, "sideways")
	if !switched || back != "sideways" {
		t.Fatalf("回切第 2 期必须生效：effective=%q switched=%v", back, switched)
	}

	// ⑤ 影子记录只增不改：确认期记录不会因为后来切换而被回写。
	shadow := confirmation.Shadow()
	if len(shadow) != 2 {
		t.Fatalf("切换成功那期不产生影子记录（已生效）：len=%d", len(shadow))
	}
	for _, record := range shadow {
		if record.Effective != "sideways" {
			t.Fatalf("影子记录的生效值被回写：%+v", record)
		}
	}
}
