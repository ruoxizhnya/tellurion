package walkforward

// V-27.P3 · 锁定运行的执法测试（E-V27-1「泄漏测试」的第二条腿）。
//
// 钉住的是「测试期开始后不许再动口径」这条纪律，具体四条：
//  1. 锁定后同参数、同历、同隔离带 ⇒ 放行；
//  2. 改 train/test/step/min_train 任一参数 ⇒ 拒绝，错误里点名被改的字段；
//  3. 改隔离带（purge/embargo）或换交易日历 ⇒ 拒绝（它们同样移动测试窗边界）；
//  4. 锁定对象被就地改写（折日期与 Digest 不符）⇒ 拒绝，不靠调用方自觉。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/engine"
)

// TestLockedOOS 是 E-V27-1 的锁定运行主用例。
func TestLockedOOS(t *testing.T) {
	days := purgeTestDays(400)
	params := purgeTestParams()
	gap := PurgeEmbargoSpec{PurgeDays: 5, EmbargoDays: 3}

	lock, err := LockTestWindows(days, params, gap)
	require.NoError(t, err)
	require.NotEmpty(t, lock.Folds)
	require.NotEmpty(t, lock.Digest)

	t.Run("锁定后同口径放行", func(t *testing.T) {
		require.NoError(t, lock.Verify(days, params, gap))
	})

	t.Run("未填 min_train_days 不算改参（默认值口径统一）", func(t *testing.T) {
		raw := params
		// 三态：nil = 未提供，按 train/2 解析；显式 0 是非法参数（见下一条）。
		raw.MinTrainDays = nil
		require.NoError(t, lock.Verify(days, raw, gap))
	})

	t.Run("显式 0 的 min_train_days 是非法参数而不是「未填」", func(t *testing.T) {
		raw := params
		raw.MinTrainDays = ptrInt(0)
		require.ErrorContains(t, lock.Verify(days, raw, gap), "min_train_days")
	})

	t.Run("改 test_days 拒绝并点名", func(t *testing.T) {
		changed := params
		changed.TestDays = ptrInt(20 * 2)
		err := lock.Verify(days, changed, gap)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "test_days")
		assert.Contains(t, err.Error(), "拒绝")
	})

	t.Run("改 train_days 拒绝", func(t *testing.T) {
		changed := params
		changed.TrainDays = ptrInt(*params.TrainDays + 10)
		require.ErrorContains(t, lock.Verify(days, changed, gap), "train_days")
	})

	t.Run("改 step_days 拒绝", func(t *testing.T) {
		changed := params
		changed.StepDays = ptrInt(*params.StepDays / 2)
		require.ErrorContains(t, lock.Verify(days, changed, gap), "step_days")
	})

	t.Run("改 min_train_days 拒绝", func(t *testing.T) {
		changed := params
		changed.MinTrainDays = ptrInt(*params.MinTrainDays + 5)
		require.ErrorContains(t, lock.Verify(days, changed, gap), "min_train_days")
	})

	t.Run("改隔离带拒绝（它同样挪测试窗边界）", func(t *testing.T) {
		changed := gap
		changed.EmbargoDays = gap.EmbargoDays + 1
		err := lock.Verify(days, params, changed)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "embargo_days")
	})

	t.Run("换交易日历拒绝", func(t *testing.T) {
		shortened := days[:len(days)-30]
		err := lock.Verify(shortened, params, gap)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "折")
	})

	t.Run("锁定对象被就地改写拒绝", func(t *testing.T) {
		tampered := *lock
		tampered.Folds = append([]LockedFold{}, lock.Folds...)
		tampered.Folds[0].TestEnd = "2099-12-31"
		err := tampered.Verify(days, params, gap)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "改写")
	})

	t.Run("JSON 往返后锁定仍可校验", func(t *testing.T) {
		raw, err := json.Marshal(lock)
		require.NoError(t, err)
		var restored OOSLock
		require.NoError(t, json.Unmarshal(raw, &restored))
		require.NoError(t, restored.Verify(days, params, gap))
	})

	t.Run("空计划不可锁定", func(t *testing.T) {
		_, err := LockTestWindows(days[:20], params, gap)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "没有可锁定的折")
	})
}

// TestLockedOOS_GapRequired 钉住 2026-12-01 的零隔离带裁决：**能跑 ≠ 能锁**。
//
// 零值在运行路径上是「未配置（历史相邻切分）」，但锁声称的是「能当样本外证据」。
// 锁层必须自己拒 gap 全零 —— 否则绕过 HTTP 入口（那里强制显式 gap）的调用照样
// 能锁出一份没有隔离带的计划，再凭这把锁跑出「已锁定」的报告。
func TestLockedOOS_GapRequired(t *testing.T) {
	days := purgeTestDays(400)
	params := purgeTestParams()

	t.Run("零值隔离带不许锁", func(t *testing.T) {
		_, err := LockTestWindows(days, params, PurgeEmbargoSpec{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "隔离带")
		assert.Contains(t, err.Error(), "锁定")
	})

	t.Run("显式两项皆 0 同拒（0 不是「不要隔离」的写法）", func(t *testing.T) {
		_, err := LockTestWindows(days, params, PurgeEmbargoSpec{PurgeDays: 0, EmbargoDays: 0})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "purge_days 与 embargo_days 都是 0")
	})

	t.Run("负数隔离带拒绝", func(t *testing.T) {
		_, err := LockTestWindows(days, params, PurgeEmbargoSpec{PurgeDays: -1, EmbargoDays: 3})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "不能为负")
	})

	t.Run("gap=0 的锁即使 Digest 自洽也不得当 OOS 凭证", func(t *testing.T) {
		lock, err := LockTestWindows(days, params, PurgeEmbargoSpec{PurgeDays: 5, EmbargoDays: 3})
		require.NoError(t, err)

		// 模拟「旧口径签出的锁 / 被人改写成 gap=0 又重新自算 Digest」的那一份：
		forged := *lock
		forged.Gap = PurgeEmbargoSpec{}
		forged.Digest = forged.computeDigest()
		require.NotEmpty(t, forged.Digest, "自洽指纹必须造得出来，否则这条用例钉不住 Digest 不是凭证")

		err = forged.Verify(days, params, PurgeEmbargoSpec{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "隔离带")
		assert.Contains(t, err.Error(), "OOS 凭证")
	})

	t.Run("运行路径仍允许未配置隔离带（能跑 ≠ 能锁）", func(t *testing.T) {
		wf := NewWalkForwardEngine(func() (contracts.EngineRunner, error) {
			return &lockFakeRunner{}, nil
		}, zerolog.Nop())
		wf.SetTradingDaysSource(func(_ context.Context, _, _ time.Time) ([]time.Time, error) {
			return days, nil
		})
		report, err := wf.RunWalkForward(context.Background(), WalkForwardRequest{
			Strategy:          "momentum",
			StockPool:         []string{"600000.SH"},
			StartDate:         "2020-01-01",
			EndDate:           "2022-12-31",
			InitialCapital:    1_000_000,
			WalkForwardParams: params,
		})
		require.NoError(t, err)
		require.NotNil(t, report)
		assert.NotEmpty(t, report.Windows, "未配置隔离带的历史跑批口径不得被这次裁决误伤")
	})
}

// lockFakeRunner 每次调用返回一份可用的成功响应（窗口本身无关紧要）。
type lockFakeRunner struct{}

func (r *lockFakeRunner) RunBacktest(_ context.Context, _ contracts.BacktestRequest) (*contracts.BacktestResponse, error) {
	return &contracts.BacktestResponse{
		Status:          contracts.StatusCompleted,
		SharpeRatio:     1.2,
		TotalReturn:     0.1,
		AnnualReturn:    0.1,
		MaxDrawdown:     -0.05,
		MaxDrawdownDate: "2021-06-30",
		StartedAt:       "2021-01-04T09:30:00Z",
		CompletedAt:     "2021-06-30T15:00:00Z",
	}, nil
}

// TestLockedOOS_RunWalkForwardEntry 钉住运行入口：锁定一致则照常出报告，改参则拒绝。
func TestLockedOOS_RunWalkForwardEntry(t *testing.T) {
	days := purgeTestDays(400)
	params := purgeTestParams()
	gap := PurgeEmbargoSpec{PurgeDays: 5, EmbargoDays: 3}

	lock, err := LockTestWindows(days, params, gap)
	require.NoError(t, err)

	newEngine := func() *WalkForwardEngine {
		wf := NewWalkForwardEngine(func() (contracts.EngineRunner, error) {
			return &lockFakeRunner{}, nil
		}, zerolog.Nop())
		wf.SetTradingDaysSource(func(_ context.Context, _, _ time.Time) ([]time.Time, error) {
			return days, nil
		})
		return wf
	}

	baseReq := WalkForwardRequest{
		Strategy:          "momentum",
		StockPool:         []string{"600000.SH"},
		StartDate:         "2020-01-01",
		EndDate:           "2022-12-31",
		InitialCapital:    1_000_000,
		WalkForwardParams: params,
		PurgeEmbargo:      &gap,
		TestWindowLock:    lock,
	}

	t.Run("锁定一致放行", func(t *testing.T) {
		report, err := newEngine().RunWalkForward(context.Background(), baseReq)
		require.NoError(t, err)
		require.NotNil(t, report)
		assert.NotEmpty(t, report.Windows)
	})

	t.Run("锁定后改 test_days 拒绝", func(t *testing.T) {
		bad := baseReq
		badParams := params
		badParams.TestDays = ptrInt(*params.TestDays * 2)
		bad.WalkForwardParams = badParams

		_, err := newEngine().RunWalkForward(context.Background(), bad)
		require.Error(t, err)
		assert.True(t,
			strings.Contains(err.Error(), "锁定后") && strings.Contains(err.Error(), "test_days"),
			"锁定后改参必须拒绝并点名 test_days，实际：%v", err)
	})

	t.Run("锁定后去掉隔离带同样拒绝", func(t *testing.T) {
		bad := baseReq
		bad.PurgeEmbargo = nil

		_, err := newEngine().RunWalkForward(context.Background(), bad)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "purge_days")
	})
}
