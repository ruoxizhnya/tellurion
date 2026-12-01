package main

// V-27.P3 的算法面端点：按窗口计划**签发 / 复判**测试窗锁（`POST /api/walkforward/window-lock`）。
//
// 为什么不复用 `POST /api/walkforward`：
//   - 那个端点会**真的跑**一次 WFA（折数 × 窗口次回测），它的锁绑在 run 身份上
//     （`walkForwardIdentity`），语义是「这次运行的口径我签过字」，锁记录还住在
//     本进程内存里（`oosLockRegistry`）；
//   - 编排（`tellurion-orchestration`）把父作业拆成 train / test 子 run 自己跑，
//     它需要的是一份**窗计划凭证**：给定日历 + 参数 + 隔离带，折边界是什么、
//     digest 是多少。它不该为了拿这把锁再跑一遍回测，也不该自己造一份切窗实现
//     然后自己给自己开证明。
//
// 本端点因此是纯算法面：**不落库、不记身份、不执行任何 run**。同一请求总是得到
// 同一把锁（`LockTestWindows` 是确定性的），调用方自己保管它。
//
// 约束力来自「签发方用同一份日历重算并逐折比对」，**不来自 Digest**：Digest 是
// 无密钥的自算指纹，任何人改完折日期都能重算自洽（见
// `pkg/backtest/walkforward/oos_lock.go` 的注释）。所以复判走 `(*OOSLock).Verify`：
// 先比 digest（发现「锁被就地改写」），再用请求里的日历重算窗口逐折比对。
//
// 复判不符即 **400**，而不是回 `oos_valid=false`：那是「请求被拒」，不是一份可以
// 继续往下用的凭证。把拒绝写进布尔值，调用方漏读就会把改过参的计划当成已锁定 ——
// 这正是 H1/H3 复核查出来的那类静默失真。

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/run"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"
	"tellurion/pkg/backtest/walkforward"
)

// windowLockDateLayout 是请求里交易日历的日期形状（与编排侧 `plan.DateLayout` 同形）。
const windowLockDateLayout = "2006-01-02"

// issueWindowLockHandler 签发或复判测试窗锁。
//
// 两态由 `test_window_lock` 决定（契约 `run.WindowLockRequest`）：
//   - 省略：按 `trading_days` + `walk_forward_params` + `purge_embargo` 切窗并签发；
//   - 给出：用同一份日历与参数**复判**既有锁，不符即拒。
func issueWindowLockHandler(logger zerolog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req run.WindowLockRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			httpserver.Wrap(c, http.StatusBadRequest, err, "invalid request: ")
			return
		}
		// 契约的 Validate 是唯一判据（日历非空、AD-5 切窗口径、隔离带必填且合计 ≥1）。
		// 这里不再补一层「缺了就按 0」的兜底：零隔离带的计划不是样本外证据。
		if err := req.Validate(); err != nil {
			httpserver.Fail(c, http.StatusBadRequest, err.Error())
			return
		}

		days, err := parseWindowLockCalendar(req.TradingDays)
		if err != nil {
			httpserver.Fail(c, http.StatusBadRequest, err.Error())
			return
		}
		gap := walkforward.PurgeEmbargoSpec{
			PurgeDays:   req.PurgeEmbargo.PurgeDays,
			EmbargoDays: req.PurgeEmbargo.EmbargoDays,
		}

		var lock *walkforward.OOSLock
		if req.TestWindowLock != nil {
			existing := coreOOSLock(*req.TestWindowLock)
			if err := existing.Verify(days, req.WalkForwardParams, gap); err != nil {
				logger.Warn().Err(err).Int("days", len(days)).
					Msg("window-lock: 复判拒绝（折边界/参数/隔离带不一致）")
				httpserver.Fail(c, http.StatusBadRequest, "window lock rejected: "+err.Error())
				return
			}
			lock = &existing
		} else {
			lock, err = walkforward.LockTestWindows(days, req.WalkForwardParams, gap)
			if err != nil {
				// 切不出折 / 参数非法都是**请求**的问题（日历太短、purge 吃掉训练窗），
				// 不是服务故障：500 会让调用方重试同一个必然失败的计划。
				httpserver.Fail(c, http.StatusBadRequest, "window lock cannot be issued: "+err.Error())
				return
			}
		}

		c.JSON(http.StatusOK, run.WindowLockResponse{
			TestWindowLock: contractOOSLock(*lock),
			OOSStatus:      oosStatusLocked,
			OOSValid:       true,
			IssuedAt:       time.Now().UTC().Format(time.RFC3339),
		})
	}
}

// parseWindowLockCalendar 把 `YYYY-MM-DD` 日历解析成时间戳，并要求**严格递增**。
//
// 为什么必须在这里判：切窗算法按下标切片，乱序或重复的日历不会报错，只会产出
// 一份「看起来自洽、实际毫无意义」的折清单，再被签成一把锁。core 自己的入口拿的是
// `tradingDaysSource`（可信来源，已保证有序），本端点收的是调用方递来的字节，
// 不能假设同样的前提。
//
// 用解析出来的日期自身的年月日比较，不做时区换算：`2026-01-02T00:00:00+08:00`
// 换 UTC 会变成前一天，那是另一套口径（编排侧 `normalizeCalendar` 同一理由）。
func parseWindowLockCalendar(raw []string) ([]time.Time, error) {
	days := make([]time.Time, len(raw))
	for i, s := range raw {
		d, err := time.Parse(windowLockDateLayout, s)
		if err != nil {
			return nil, fmt.Errorf("trading_days[%d] must be YYYY-MM-DD, got %q", i, s)
		}
		days[i] = d
		if i > 0 && !d.After(days[i-1]) {
			return nil, fmt.Errorf("trading_days must be strictly increasing: %s <= %s", s, raw[i-1])
		}
	}
	return days, nil
}

// coreOOSLock 把契约的锁档转成本仓算法类型（复判入口）。
//
// 不能直接用类型别名：`walkforward.OOSLock` 带方法（`Verify` / `computeDigest`），
// 而 Go 不允许在非本包类型的别名上定义方法。所以两个形状各留一份，只在边界转换。
func coreOOSLock(in run.OOSLock) walkforward.OOSLock {
	folds := make([]walkforward.LockedFold, len(in.Folds))
	for i, f := range in.Folds {
		folds[i] = walkforward.LockedFold{
			Fold:       f.Fold,
			TrainStart: f.TrainStart,
			TrainEnd:   f.TrainEnd,
			TestStart:  f.TestStart,
			TestEnd:    f.TestEnd,
		}
	}
	return walkforward.OOSLock{
		Params: walkforward.WindowParams{
			TrainDays:    in.Params.TrainDays,
			TestDays:     in.Params.TestDays,
			StepDays:     in.Params.StepDays,
			MinTrainDays: in.Params.MinTrainDays,
		},
		Gap:    walkforward.PurgeEmbargoSpec{PurgeDays: in.Gap.PurgeDays, EmbargoDays: in.Gap.EmbargoDays},
		Folds:  folds,
		Digest: in.Digest,
	}
}

// contractOOSLock 把本仓的锁档转成契约形状（签发出口）。
func contractOOSLock(in walkforward.OOSLock) run.OOSLock {
	folds := make([]run.LockedFold, len(in.Folds))
	for i, f := range in.Folds {
		folds[i] = run.LockedFold{
			Fold:       f.Fold,
			TrainStart: f.TrainStart,
			TrainEnd:   f.TrainEnd,
			TestStart:  f.TestStart,
			TestEnd:    f.TestEnd,
		}
	}
	return run.OOSLock{
		Params: run.WindowParams{
			TrainDays:    in.Params.TrainDays,
			TestDays:     in.Params.TestDays,
			StepDays:     in.Params.StepDays,
			MinTrainDays: in.Params.MinTrainDays,
		},
		Gap:    run.PurgeEmbargoSpec{PurgeDays: in.Gap.PurgeDays, EmbargoDays: in.Gap.EmbargoDays},
		Folds:  folds,
		Digest: in.Digest,
	}
}
