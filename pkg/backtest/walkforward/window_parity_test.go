package walkforward

// 跨仓切窗对拍（2026-12-01）。
//
// 本仓是窗锁与证据的裁定方：orchestration 收单时用**它自己**的 SplitWindows
// 切折，再拿本仓 `LockTestWindows` 签发的锁逐折对照。两份实现必须同口径，
// 否则 purge>0 时父作业会被 `window_lock_mismatch` 拒（2026-12-01 实测）。
//
// 两仓各持一份逐字节相同的 `testdata/window_parity.json`，各自对本仓实现断言
// 同一组折边界：任一侧改口径而没同步改基准，本仓用例立刻红。改动基准必须
// 同批改两仓副本（对照 orchestration `internal/plan/window_parity_test.go`）。

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
)

type parityFixture struct {
	Note     string              `json:"note"`
	Calendar []string            `json:"calendar"`
	Cases    []parityFixtureCase `json:"cases"`
}

type parityFixtureCase struct {
	Name        string              `json:"name"`
	TrainDays   int                 `json:"train_days"`
	TestDays    int                 `json:"test_days"`
	StepDays    int                 `json:"step_days"`
	PurgeDays   int                 `json:"purge_days"`
	EmbargoDays int                 `json:"embargo_days"`
	Folds       []parityFixtureFold `json:"folds"`
}

type parityFixtureFold struct {
	Fold       int    `json:"fold"`
	TrainStart string `json:"train_start"`
	TrainEnd   string `json:"train_end"`
	TestStart  string `json:"test_start"`
	TestEnd    string `json:"test_end"`
}

func TestWindowParityWithOrchestration(t *testing.T) {
	raw, err := os.ReadFile("testdata/window_parity.json")
	if err != nil {
		t.Fatalf("读对拍基准: %v", err)
	}
	var fx parityFixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatalf("解析对拍基准: %v", err)
	}
	if len(fx.Calendar) == 0 || len(fx.Cases) == 0 {
		t.Fatal("对拍基准不能为空（空基准会让用例永远通过）")
	}
	days := make([]time.Time, len(fx.Calendar))
	for i, raw := range fx.Calendar {
		d, err := time.Parse("2006-01-02", raw)
		if err != nil {
			t.Fatalf("日历第 %d 项 %q: %v", i, raw, err)
		}
		days[i] = d
	}

	for _, c := range fx.Cases {
		t.Run(c.Name, func(t *testing.T) {
			train, test, step := c.TrainDays, c.TestDays, c.StepDays
			params := domain.WalkForwardParams{TrainDays: &train, TestDays: &test, StepDays: &step}
			lock, err := LockTestWindows(days, params, PurgeEmbargoSpec{PurgeDays: c.PurgeDays, EmbargoDays: c.EmbargoDays})
			if err != nil {
				t.Fatalf("LockTestWindows: %v", err)
			}
			if len(lock.Folds) != len(c.Folds) {
				t.Fatalf("折数 = %d, want %d（与 orchestration 基准不一致）", len(lock.Folds), len(c.Folds))
			}
			for i, want := range c.Folds {
				got := lock.Folds[i]
				if got.Fold != want.Fold || got.TrainStart != want.TrainStart || got.TrainEnd != want.TrainEnd ||
					got.TestStart != want.TestStart || got.TestEnd != want.TestEnd {
					t.Fatalf("第 %d 折与 orchestration 基准不一致:\n got %+v\nwant %+v", i+1, got, want)
				}
			}
		})
	}
}
