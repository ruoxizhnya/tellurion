package batch

// V-27 对抗复核（H1/H2）在批量入口的常驻判据：
//   - 要跑 walk-forward 就必须配隔离带，gap=0 整批拒绝（不许静默出「无隔离带」报告）；
//   - walk-forward 的任何失败都是**任务失败**，不是「少一份报告」；
//   - 批量不签发测试窗锁 ⇒ 结果显式 oos_valid=false / unlocked + 警告，
//     不冒充样本外证据。

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion/pkg/backtest/walkforward"
)

// batchStubRunner 是最小 EngineRunner：立即返回 completed。
type batchStubRunner struct{}

func (batchStubRunner) RunBacktest(_ context.Context, _ contracts.BacktestRequest) (*contracts.BacktestResponse, error) {
	return &contracts.BacktestResponse{
		Status:       contracts.StatusCompleted,
		SharpeRatio:  1.2,
		AnnualReturn: 0.1,
		MaxDrawdown:  -0.08,
		WinRate:      0.5,
		TotalTrades:  12,
	}, nil
}

func batchTestDays(n int) []time.Time {
	days := make([]time.Time, 0, n)
	d := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for len(days) < n {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			days = append(days, d)
		}
		d = d.AddDate(0, 0, 1)
	}
	return days
}

func batchTestTask() BatchTask {
	return BatchTask{
		ID:           "task_1_momentum",
		Strategy:     "momentum",
		StockPool:    []string{"600000.SH"},
		StartDate:    "2020-01-01",
		EndDate:      "2022-12-31",
		Capital:      1000000,
		RiskFreeRate: ptrF64(0.03),
	}
}

func batchWFConfig() BatchConfig {
	return BatchConfig{
		Concurrency:   1,
		RunWF:         true,
		WFTrainDays:   ptrInt(60),
		WFTestDays:    ptrInt(20),
		WFStepDays:    ptrInt(20),
		WFPurgeDays:   5,
		WFEmbargoDays: 3,
	}
}

func batchWFEngine(calendar func(ctx context.Context, start, end time.Time) ([]time.Time, error)) *walkforward.WalkForwardEngine {
	eng := walkforward.NewWalkForwardEngine(
		func() (contracts.EngineRunner, error) { return batchStubRunner{}, nil }, zerolog.Nop())
	eng.SetTradingDaysSource(calendar)
	return eng
}

// TestADV_BatchWalkForwardRequiresBand 钉住 H1：RunWF 缺隔离带 ⇒ 整批拒绝。
func TestADV_BatchWalkForwardRequiresBand(t *testing.T) {
	cases := []struct {
		name string
		cfg  func(c *BatchConfig)
		want string
	}{
		{"两项都是 0", func(c *BatchConfig) { c.WFPurgeDays = 0; c.WFEmbargoDays = 0 }, "隔离带"},
		{"purge 为负", func(c *BatchConfig) { c.WFPurgeDays = -1; c.WFEmbargoDays = 3 }, "不能为负"},
		{"embargo 为负", func(c *BatchConfig) { c.WFPurgeDays = 5; c.WFEmbargoDays = -3 }, "不能为负"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := batchWFConfig()
			tc.cfg(&cfg)
			be := NewBatchEngine(batchStubRunner{}, nil, DefaultBatchConfig(), zerolog.Nop())

			report, err := be.Run(context.Background(), []BatchTask{batchTestTask()}, cfg)
			requireErrContains(t, err, tc.want)
			if report != nil {
				t.Fatalf("缺隔离带时不得返回报告，got %+v", report)
			}
		})
	}
}

// TestADV_BatchWalkForwardFailureFailsTask 钉住 H2：WFA 失败必须是任务失败。
//
// 这里用「交易日历取不到」制造失败 —— 它正是此前只写一条 Debug、任务照常
// completed 的路径。
func TestADV_BatchWalkForwardFailureFailsTask(t *testing.T) {
	calendarErr := errors.New("calendar unavailable")
	be := NewBatchEngine(batchStubRunner{}, batchWFEngine(
		func(_ context.Context, _, _ time.Time) ([]time.Time, error) { return nil, calendarErr },
	), DefaultBatchConfig(), zerolog.Nop())

	report, err := be.Run(context.Background(), []BatchTask{batchTestTask()}, batchWFConfig())
	if err != nil {
		t.Fatalf("批量本身不该失败（失败的是任务）：%v", err)
	}
	if len(report.Results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(report.Results))
	}

	r := report.Results[0]
	if r.Status != "failed" {
		t.Fatalf("walk-forward 失败必须让任务 failed，got %q", r.Status)
	}
	if !strings.Contains(r.Error, "walk-forward validation failed") {
		t.Fatalf("失败原因必须点名 walk-forward，got %q", r.Error)
	}
	if !strings.Contains(r.Error, calendarErr.Error()) {
		t.Fatalf("失败原因必须带上底层错误，got %q", r.Error)
	}
	if r.WalkForward != nil {
		t.Fatal("失败的任务不该带一份 walk-forward 报告")
	}
	if r.LeakageControl != nil {
		t.Fatal("失败的任务不该带自证块")
	}
	if report.Failed != 1 || report.Completed != 0 {
		t.Fatalf("批量计数必须反映任务失败：failed=%d completed=%d", report.Failed, report.Completed)
	}
}

// TestADV_BatchWalkForwardConfigMissingIsTaskFailure 装配缺失（wfEng 为 nil）或
// 股票池为空同样必须是任务失败，不许静默跳过 WFA。
func TestADV_BatchWalkForwardConfigMissingIsTaskFailure(t *testing.T) {
	t.Run("wfEng 未装配", func(t *testing.T) {
		be := NewBatchEngine(batchStubRunner{}, nil, DefaultBatchConfig(), zerolog.Nop())
		report, err := be.Run(context.Background(), []BatchTask{batchTestTask()}, batchWFConfig())
		if err != nil {
			t.Fatalf("批量本身不该失败：%v", err)
		}
		r := report.Results[0]
		if r.Status != "failed" {
			t.Fatalf("expected failed, got %q", r.Status)
		}
		requireErrContains(t, errors.New(r.Error), "walk-forward engine is not configured")
	})

	t.Run("股票池为空", func(t *testing.T) {
		be := NewBatchEngine(batchStubRunner{}, batchWFEngine(
			func(_ context.Context, _, _ time.Time) ([]time.Time, error) { return batchTestDays(400), nil },
		), DefaultBatchConfig(), zerolog.Nop())
		task := batchTestTask()
		task.StockPool = nil
		report, err := be.Run(context.Background(), []BatchTask{task}, batchWFConfig())
		if err != nil {
			t.Fatalf("批量本身不该失败：%v", err)
		}
		r := report.Results[0]
		if r.Status != "failed" {
			t.Fatalf("expected failed, got %q", r.Status)
		}
		requireErrContains(t, errors.New(r.Error), "non-empty stock_pool")
	})
}

// TestADV_BatchWalkForwardBandIsAppliedAndUnlocked 钉住成功路径的两件事：
//   - 隔离带真的进了请求（每折训练末与测试初之间空出 purge+embargo 个交易日）；
//   - 自证块如实写「已配隔离带、未锁定」——不得声称 OOS 有效。
func TestADV_BatchWalkForwardBandIsAppliedAndUnlocked(t *testing.T) {
	days := batchTestDays(400)
	idx := make(map[string]int, len(days))
	for i, d := range days {
		idx[d.Format("2006-01-02")] = i
	}

	be := NewBatchEngine(batchStubRunner{}, batchWFEngine(
		func(_ context.Context, _, _ time.Time) ([]time.Time, error) { return days, nil },
	), DefaultBatchConfig(), zerolog.Nop())

	cfg := batchWFConfig()
	report, err := be.Run(context.Background(), []BatchTask{batchTestTask()}, cfg)
	if err != nil {
		t.Fatalf("批量不该失败：%v", err)
	}
	r := report.Results[0]
	if r.Status != "completed" {
		t.Fatalf("expected completed, got %q (%s)", r.Status, r.Error)
	}
	if r.WalkForward == nil || len(r.WalkForward.Windows) == 0 {
		t.Fatal("completed 任务必须带 walk-forward 报告")
	}

	// 隔离带实际生效：每折 gap 必须等于 purge+embargo。
	wantGap := cfg.WFPurgeDays + cfg.WFEmbargoDays
	for i, w := range r.WalkForward.Windows {
		trainEnd, ok := idx[w.TrainEnd]
		if !ok {
			t.Fatalf("第 %d 折训练结束日 %s 不在日历里", i+1, w.TrainEnd)
		}
		testStart, ok := idx[w.TestStart]
		if !ok {
			t.Fatalf("第 %d 折测试开始日 %s 不在日历里", i+1, w.TestStart)
		}
		if got := testStart - trainEnd - 1; got != wantGap {
			t.Fatalf("第 %d 折 gap=%d，want %d（隔离带没生效）", i+1, got, wantGap)
		}
	}

	lc := r.LeakageControl
	if lc == nil {
		t.Fatal("完成任务必须带 leakage_control 自证块")
	}
	if lc.OOSValid {
		t.Fatal("批量不签发测试窗锁，不得声称 OOS 有效")
	}
	if lc.OOSStatus != "unlocked" {
		t.Fatalf("oos_status 必须是 unlocked，got %q", lc.OOSStatus)
	}
	if lc.TestWindowLock.Locked {
		t.Fatal("批量侧不该出现 locked")
	}
	if lc.PurgeEmbargo.GapDays != wantGap || lc.PurgeEmbargo.PurgeDays != cfg.WFPurgeDays {
		t.Fatalf("自证块必须写出生效的隔离带，got %+v", lc.PurgeEmbargo)
	}
	if lc.PurgeEmbargo.Source != batchBandSource {
		t.Fatalf("隔离带来源必须标注为批量配置，got %q", lc.PurgeEmbargo.Source)
	}
	if len(lc.Warnings) == 0 {
		t.Fatal("未锁定的 WFA 必须带警告")
	}
}

func requireErrContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q must contain %q", err.Error(), want)
	}
}
