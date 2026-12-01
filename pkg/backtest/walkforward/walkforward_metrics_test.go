package walkforward

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewWalkForwardEngine(t *testing.T) {
	wf := NewWalkForwardEngine(nil, zerolog.Nop())
	assert.NotNil(t, wf)
}

func TestComputeAggregateMetrics(t *testing.T) {
	wf := &WalkForwardEngine{}
	report := &domain.WalkForwardReport{
		Windows: []*domain.WalkForwardResult{
			{TestSharpe: 1.5, TestReturn: 0.2, TestMaxDrawdown: -0.1, OOSvsTrain: 0.8},
			{TestSharpe: 1.0, TestReturn: 0.15, TestMaxDrawdown: -0.15, OOSvsTrain: 0.7},
			{TestSharpe: 0.5, TestReturn: 0.05, TestMaxDrawdown: -0.2, OOSvsTrain: 0.6},
		},
	}

	wf.computeAggregateMetrics(report)

	assert.InDelta(t, 1.0, report.AvgTestSharpe, 0.01)
	assert.InDelta(t, 0.133, report.AvgTestReturn, 0.01)
	assert.InDelta(t, -0.15, report.AvgTestMaxDD, 0.01)
	assert.InDelta(t, 0.7, report.AvgDegradation, 0.01)
	assert.InDelta(t, 1.0, report.PassRate, 0.01)
	assert.Greater(t, report.StdTestSharpe, 0.0)
	assert.Greater(t, report.StdDegradation, 0.0)
	assert.False(t, report.OverallPass)
}

func TestComputeAggregateMetrics_Empty(t *testing.T) {
	wf := &WalkForwardEngine{}
	report := &domain.WalkForwardReport{Windows: []*domain.WalkForwardResult{}}

	wf.computeAggregateMetrics(report)
	assert.InDelta(t, 0.0, report.AvgTestSharpe, 0.01)
}

func TestComputeAggregateMetrics_AllNegativeSharpe(t *testing.T) {
	wf := &WalkForwardEngine{}
	report := &domain.WalkForwardReport{
		Windows: []*domain.WalkForwardResult{
			{TestSharpe: -0.5, TestReturn: -0.1, TestMaxDrawdown: -0.3, OOSvsTrain: 0.2},
			{TestSharpe: -1.0, TestReturn: -0.2, TestMaxDrawdown: -0.4, OOSvsTrain: 0.1},
		},
	}

	wf.computeAggregateMetrics(report)
	assert.Negative(t, report.AvgTestSharpe)
	assert.Equal(t, 0.0, report.PassRate)
	assert.False(t, report.OverallPass)
}

func TestComputeAggregateMetrics_NaNDeogradation(t *testing.T) {
	wf := &WalkForwardEngine{}
	report := &domain.WalkForwardReport{
		Windows: []*domain.WalkForwardResult{
			{TestSharpe: 1.0, TestReturn: 0.1, TestMaxDrawdown: -0.1, OOSvsTrain: math.NaN()},
			{TestSharpe: 0.8, TestReturn: 0.08, TestMaxDrawdown: -0.12, OOSvsTrain: 0.9},
		},
	}

	wf.computeAggregateMetrics(report)
	assert.True(t, math.IsNaN(report.AvgDegradation))
	assert.InDelta(t, 0.0, report.StdDegradation, 0.01)
}

func TestBuildWindows_Rolling(t *testing.T) {
	wf := &WalkForwardEngine{}
	days := make([]time.Time, 300)
	base := time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
	for i := range days {
		days[i] = base.AddDate(0, 0, i)
	}

	params := WindowParams{
		TrainDays:    60,
		TestDays:     20,
		StepDays:     20,
		MinTrainDays: 30,
	}

	windows := wf.buildWindows(days, params)
	require.NotEmpty(t, windows)

	for i, w := range windows {
		assert.True(t, w.trainStart.Before(w.trainEnd), "window %d: trainStart < trainEnd", i)
		assert.True(t, w.testStart.Before(w.testEnd) || w.testStart.Equal(w.testEnd), "window %d: testStart <= testEnd", i)
		assert.True(t, w.trainEnd.Before(w.testStart), "window %d: trainEnd < testStart", i)
	}
}

// TestBuildWindows_ExpandingRetired 钉住 AD-5 的退役面：expanding（step_days=0）
// 不再是「0 值即语义」的开关 —— 显式 0 被拒，省略则按默认 60。
func TestBuildWindows_ExpandingRetired(t *testing.T) {
	_, err := ResolveWindowParams(domain.WalkForwardParams{
		TrainDays: ptrInt(60),
		TestDays:  ptrInt(20),
		StepDays:  ptrInt(0),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "step_days")

	got, err := ResolveWindowParams(domain.WalkForwardParams{
		TrainDays: ptrInt(60),
		TestDays:  ptrInt(20),
	})
	require.NoError(t, err)
	assert.Equal(t, 60, got.StepDays, "省略 step_days ⇒ 默认 60，而不是「步长 0」")
}

func TestBuildWindows_InsufficientDays(t *testing.T) {
	wf := &WalkForwardEngine{}
	days := make([]time.Time, 50)
	base := time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
	for i := range days {
		days[i] = base.AddDate(0, 0, i)
	}

	params := WindowParams{
		TrainDays:    60,
		TestDays:     20,
		StepDays:     20,
		MinTrainDays: 30,
	}

	windows := wf.buildWindows(days, params)
	assert.Empty(t, windows)
}

func TestRunWalkForward_InvalidParams(t *testing.T) {
	wf := NewWalkForwardEngine(nil, zerolog.Nop())

	// 每个用例都带合法的 initial_capital：三态用例只让**被点名的那个字段**非法，
	// 否则「先失败的那个字段」会盖住真正要测的那一条。
	base := func(p domain.WalkForwardParams) WalkForwardRequest {
		return WalkForwardRequest{
			StartDate:         "2020-01-01",
			EndDate:           "2023-12-31",
			InitialCapital:    1_000_000,
			WalkForwardParams: p,
		}
	}

	tests := []struct {
		name  string
		req   WalkForwardRequest
		field string
	}{
		{
			"显式 0 的 train_days",
			base(domain.WalkForwardParams{TrainDays: ptrInt(0), TestDays: ptrInt(20), StepDays: ptrInt(10)}),
			"train_days",
		},
		{
			"显式 0 的 test_days",
			base(domain.WalkForwardParams{TrainDays: ptrInt(60), TestDays: ptrInt(0), StepDays: ptrInt(10)}),
			"test_days",
		},
		{
			"显式 0 的 step_days（expanding 已退役）",
			base(domain.WalkForwardParams{TrainDays: ptrInt(60), TestDays: ptrInt(20), StepDays: ptrInt(0)}),
			"step_days",
		},
		{
			"initial_capital 未填",
			WalkForwardRequest{
				StartDate:         "2020-01-01",
				EndDate:           "2023-12-31",
				WalkForwardParams: domain.WalkForwardParams{TrainDays: ptrInt(60), TestDays: ptrInt(20), StepDays: ptrInt(10)},
			},
			"initial_capital",
		},
		{
			"invalid start date",
			WalkForwardRequest{
				StartDate:         "not-a-date",
				EndDate:           "2023-12-31",
				InitialCapital:    1_000_000,
				WalkForwardParams: domain.WalkForwardParams{TrainDays: ptrInt(60), TestDays: ptrInt(20), StepDays: ptrInt(10)},
			},
			"start_date",
		},
		{
			"invalid end date",
			WalkForwardRequest{
				StartDate:         "2020-01-01",
				EndDate:           "bad",
				InitialCapital:    1_000_000,
				WalkForwardParams: domain.WalkForwardParams{TrainDays: ptrInt(60), TestDays: ptrInt(20), StepDays: ptrInt(10)},
			},
			"end_date",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := wf.RunWalkForward(context.Background(), ResearchRun(), tc.req)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.field, "错误必须点名字段")
		})
	}
}

func TestWalkForwardToBacktestResult(t *testing.T) {
	wf := &WalkForwardEngine{}
	resp := &contracts.BacktestResponse{
		TotalReturn:  0.15,
		SharpeRatio:  1.2,
		MaxDrawdown:  -0.1,
		WinRate:      0.6,
		TotalTrades:  30,
		AnnualReturn: 0.08,
	}

	result, err := wf.toBacktestResult(resp)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.InDelta(t, 0.15, result.TotalReturn, 0.001)
	assert.InDelta(t, 1.2, result.SharpeRatio, 0.001)
}

func TestWalkForwardToBacktestResult_Nil(t *testing.T) {
	wf := &WalkForwardEngine{}
	result, err := wf.toBacktestResult(nil)
	require.NoError(t, err)
	assert.Nil(t, result)
}
