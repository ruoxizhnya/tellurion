package walkforward

// V-27.P2 · purge/embargo 的执法测试（E-V27-1「泄漏测试」）。
//
// 钉住的是四条事实：
//  1. purge 从训练段**尾部**扣除、embargo 让测试段**后移**，两者合计就是折
//     间隔（不是「少取几天」这种模糊说法）；
//  2. 未配置隔离带时切窗与历史行为逐位一致（历史 run 的窗口不能漂）；
//  3. 折不满足隔离带（重叠 / 间隔不足）时**整次运行作废**，而不是跳过该折；
//  4. 配置非法（负数、配了却两项为 0、purge 吃掉全部训练窗）在切窗处明确失败。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
)

// purgeTestDays 造一段连续交易日（日期本身不重要，重要的是下标与顺序）。
func purgeTestDays(n int) []time.Time {
	days := make([]time.Time, n)
	base := time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
	for i := range days {
		days[i] = base.AddDate(0, 0, i)
	}
	return days
}

// purgeTestParams 是**线上形状**的参数（三态指针）。
func purgeTestParams() domain.WalkForwardParams {
	return domain.WalkForwardParams{
		TrainDays:    ptrInt(60),
		TestDays:     ptrInt(20),
		StepDays:     ptrInt(20),
		MinTrainDays: ptrInt(30),
	}
}

// purgeTestWindowParams 是同一组参数的解析结果（切窗/隔离带用例直接用值类型）。
func purgeTestWindowParams(t *testing.T) WindowParams {
	t.Helper()
	resolved, err := ResolveWindowParams(purgeTestParams())
	require.NoError(t, err)
	return resolved
}

// TestPurgeEmbargo 是 E-V27-1 的主用例：隔离带把训练尾部切掉、把测试后移。
func TestPurgeEmbargo(t *testing.T) {
	wf := &WalkForwardEngine{}
	days := purgeTestDays(400)
	params := purgeTestWindowParams(t)

	baseline := wf.buildWindows(days, params)
	require.NotEmpty(t, baseline)

	gap := PurgeEmbargoSpec{PurgeDays: 5, EmbargoDays: 3}
	gapped, err := wf.buildWindowsWithGap(days, params, gap)
	require.NoError(t, err)
	require.NotEmpty(t, gapped)

	// 下标索引，便于把「日期差」翻成「交易日差」。
	idx := make(map[time.Time]int, len(days))
	for i, d := range days {
		idx[d] = i
	}

	first := gapped[0]
	trainStart := idx[first.trainStart]
	trainEnd := idx[first.trainEnd]
	testStart := idx[first.testStart]
	testEnd := idx[first.testEnd]

	assert.Equal(t, 0, trainStart, "第一个折仍从第 0 个交易日开始")
	assert.Equal(t, params.TrainDays-1-gap.PurgeDays, trainEnd,
		"purge 必须从训练段尾部扣除：trainEnd = TrainDays-1-PurgeDays")
	assert.Equal(t, params.TrainDays+gap.EmbargoDays, testStart,
		"embargo 让测试段后移：testStart = TrainDays+EmbargoDays（purge 只切训练尾部，不挪测试）")
	assert.Equal(t, params.TestDays, testEnd-testStart+1, "测试段长度不因隔离带变化")
	assert.Equal(t, gap.Gap(), testStart-trainEnd-1, "折间隔 = purge+embargo")

	// 历史上「第一折测试起点 = TrainDays」；加了隔离带以后必须更晚。
	assert.Equal(t, params.TrainDays, idx[baseline[0].testStart],
		"未配置隔离带时测试起点仍是 TrainDays（历史切分不变）")
	assert.Greater(t, testStart, idx[baseline[0].testStart])

	// 每一折都满足隔离带，且训练段完整落在测试段之前。
	for i, w := range gapped {
		gapDays := idx[w.testStart] - idx[w.trainEnd] - 1
		assert.Equal(t, gap.Gap(), gapDays, "第 %d 折间隔应为 purge+embargo", i+1)
		assert.Less(t, idx[w.trainEnd], idx[w.testStart], "第 %d 折训练必须早于测试结束", i+1)
		assert.LessOrEqual(t, idx[w.testStart], idx[w.testEnd], "第 %d 折测试区间方向", i+1)
	}

	// 零配置与历史切分逐位一致（窗口一一相同）。
	zeroGap, err := wf.buildWindowsWithGap(days, params, PurgeEmbargoSpec{})
	require.NoError(t, err)
	require.Len(t, zeroGap, len(baseline))
	for i := range baseline {
		assert.Equal(t, baseline[i], zeroGap[i], "gap 零值时切窗必须与历史逐位一致（第 %d 折）", i+1)
	}
}

// TestPurgeEmbargo_LeakageVoidsRun 钉住「泄漏 ⇒ 结果作废」：不满足隔离带的折使整个切窗失败。
func TestPurgeEmbargo_LeakageVoidsRun(t *testing.T) {
	gap := PurgeEmbargoSpec{PurgeDays: 5, EmbargoDays: 3}

	t.Run("训练与测试重叠", func(t *testing.T) {
		err := checkFoldLeakage(foldSpan{trainFrom: 0, trainTo: 20, testFrom: 20, testTo: 39}, gap)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "泄漏")
		assert.Contains(t, err.Error(), "结果作废")
	})

	t.Run("间隔小于 purge+embargo", func(t *testing.T) {
		err := checkFoldLeakage(foldSpan{trainFrom: 0, trainTo: 20, testFrom: 22, testTo: 41}, gap)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "泄漏")
		assert.Contains(t, err.Error(), "purge+embargo=8")
	})

	t.Run("恰好满足隔离带", func(t *testing.T) {
		require.NoError(t, checkFoldLeakage(foldSpan{trainFrom: 0, trainTo: 20, testFrom: 29, testTo: 48}, gap))
	})

	t.Run("按日期复判：训练结束等于测试开始也算泄漏", func(t *testing.T) {
		days := purgeTestDays(60)
		leaky := []wfWindow{{
			trainStart: days[0], trainEnd: days[20],
			testStart: days[20], testEnd: days[39],
		}}
		err := checkFoldLeakageByDate(leaky)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "泄漏")
	})

	t.Run("按日期复判：缺少日期", func(t *testing.T) {
		err := checkFoldLeakageByDate([]wfWindow{{}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "缺少")
	})
}

// TestPurgeEmbargo_Validation 钉住配置口径：负数、配了却为 0、purge 吃掉训练窗。
func TestPurgeEmbargo_Validation(t *testing.T) {
	wf := &WalkForwardEngine{}
	days := purgeTestDays(400)
	params := purgeTestWindowParams(t)

	t.Run("负数拒绝", func(t *testing.T) {
		require.Error(t, PurgeEmbargoSpec{PurgeDays: -1, EmbargoDays: 1}.Validate())
		require.Error(t, PurgeEmbargoSpec{PurgeDays: 1, EmbargoDays: -1}.Validate())
	})

	t.Run("配置了却两项为 0 拒绝", func(t *testing.T) {
		err := PurgeEmbargoSpec{}.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "等于没有隔离带")
	})

	t.Run("nil 配置视为未配置", func(t *testing.T) {
		got, err := resolvePurgeEmbargo(nil)
		require.NoError(t, err)
		assert.Equal(t, 0, got.Gap())
	})

	t.Run("非 nil 配置非法时上抛", func(t *testing.T) {
		_, err := resolvePurgeEmbargo(&PurgeEmbargoSpec{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "隔离带配置非法")
	})

	t.Run("purge 吃掉全部训练窗时拒绝切窗", func(t *testing.T) {
		_, err := wf.buildWindowsWithGap(days, params, PurgeEmbargoSpec{PurgeDays: params.TrainDays, EmbargoDays: 1})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "吃掉全部训练窗")
	})

	t.Run("隔离带太长导致无折可切时窗口为空", func(t *testing.T) {
		windows, err := wf.buildWindowsWithGap(days, params, PurgeEmbargoSpec{PurgeDays: 30, EmbargoDays: 500})
		require.NoError(t, err)
		assert.Empty(t, windows)
	})
}

// purgeFakeRunner 是最小 runner：RunBacktest 永不被用到（本例在切窗阶段就该失败）。
type purgeFakeRunner struct{}

func (r *purgeFakeRunner) RunBacktest(_ context.Context, _ contracts.BacktestRequest) (*contracts.BacktestResponse, error) {
	return nil, assert.AnError
}

// TestPurgeEmbargo_RunWalkForwardRejectsIllegalSpec 钉住运行入口：非法隔离带在切窗前就失败。
func TestPurgeEmbargo_RunWalkForwardRejectsIllegalSpec(t *testing.T) {
	days := purgeTestDays(400)
	wf := NewWalkForwardEngine(func() (contracts.EngineRunner, error) {
		return &purgeFakeRunner{}, nil
	}, zerolog.Nop())
	wf.SetTradingDaysSource(func(_ context.Context, _, _ time.Time) ([]time.Time, error) {
		return days, nil
	})

	req := WalkForwardRequest{
		Strategy:          "momentum",
		StockPool:         []string{"600000.SH"},
		StartDate:         "2020-01-01",
		EndDate:           "2022-12-31",
		InitialCapital:    1_000_000,
		WalkForwardParams: purgeTestParams(),
		PurgeEmbargo:      &PurgeEmbargoSpec{},
	}

	_, err := wf.RunWalkForward(context.Background(), ResearchRun(), req)
	require.Error(t, err)
	assert.True(t,
		strings.Contains(err.Error(), "隔离带配置非法"),
		"配置了却两项为 0 必须在运行入口响亮失败，实际：%v", err)
}

// contracts v0.17.0 tri-state helpers (test-only).
func ptrInt(v int) *int { return &v }

func ptrF64(v float64) *float64 { return &v }
