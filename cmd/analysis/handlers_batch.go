package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"
	"tellurion/pkg/backtest"
)

// REV-11 资源上界（SPEC 批量接口节同步了这三个值）：
const (
	// maxBatchConcurrency：单请求并发上限。再大也不会更快（瓶颈是回测本身
	// 与 DB），只会让一个客户端请求独占共享进程的 goroutine 预算。
	maxBatchConcurrency = 16
	// maxBatchTasks：单请求任务数上限。
	maxBatchTasks = 100
	// batchRunTimeout：整批的 ctx 预算（单个回测的同步预算是 10min）。
	batchRunTimeout = 30 * time.Minute
)

func registerBatchRoutes(router *gin.Engine, batchEngine *backtest.BatchEngine, logger zerolog.Logger) {
	api := router.Group("/api/batch")
	{
		api.POST("", runBatchHandler(batchEngine, logger))
		api.GET("/:batch_id", getBatchReportHandler(batchEngine))
		api.GET("/:batch_id/export/:format", exportBatchReportHandler(batchEngine, logger))
	}
}

func runBatchHandler(batchEngine *backtest.BatchEngine, logger zerolog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req batchRunRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			httpserver.Wrap(c, http.StatusBadRequest, err, "invalid request: ")
			return
		}

		if len(req.Tasks) == 0 {
			httpserver.Fail(c, http.StatusBadRequest, "no tasks provided")
			return
		}

		// REV-11：资源上界（客户端可控的值必须有天花板）。
		// 并发封顶 16：单请求最多 16 个 worker，防「一个 batch 请求把共享
		// 引擎的 goroutine 预算吃光」；任务封顶 100：一次批量最多 100 个
		// 回测（远超真实用法：多策略 × 多周期通常是十几个）。
		if len(req.Tasks) > maxBatchTasks {
			httpserver.Fail(c, http.StatusBadRequest,
				fmt.Sprintf("too many tasks: %d > %d", len(req.Tasks), maxBatchTasks))
			return
		}
		if req.Config.Concurrency > maxBatchConcurrency {
			httpserver.Fail(c, http.StatusBadRequest,
				fmt.Sprintf("concurrency too high: %d > %d", req.Config.Concurrency, maxBatchConcurrency))
			return
		}

		config := backtest.DefaultBatchConfig()
		if req.Config.Concurrency > 0 {
			config.Concurrency = req.Config.Concurrency
		}
		if req.Config.RunWF {
			config.RunWF = req.Config.RunWF
		}
		// AD-5：窗口参数三态 —— 显式 0 不再被 `> 0` 吞成默认 252。给了就原样
		// 下传，下面统一按合约判 400 并点名字段。
		if req.Config.WFTrainDays != nil {
			config.WFTrainDays = req.Config.WFTrainDays
		}
		if req.Config.WFTestDays != nil {
			config.WFTestDays = req.Config.WFTestDays
		}
		if req.Config.WFStepDays != nil {
			config.WFStepDays = req.Config.WFStepDays
		}
		// V-27：隔离带原样透传（负数不吞掉，交给下面统一判 400）。
		config.WFPurgeDays = req.Config.WFPurgeDays
		config.WFEmbargoDays = req.Config.WFEmbargoDays
		if config.RunWF {
			// 窗口参数与隔离带同一个守卫位置：显式 0/负数的 train/test/step 在
			// 这里就 400 并点名字段，不留给批量引擎在跑的时候 500。
			if err := (cdom.WalkForwardParams{
				TrainDays: config.WFTrainDays,
				TestDays:  config.WFTestDays,
				StepDays:  config.WFStepDays,
			}).Validate(); err != nil {
				httpserver.Fail(c, http.StatusBadRequest, err.Error())
				return
			}
			// 与批量引擎的守卫同口径（引擎侧那条是给直接调用方的）：缺隔离带的
			// 批量 WFA 在这里就 400，不留一份 gap=0 却被当成样本外的报告。
			if config.WFPurgeDays < 0 || config.WFEmbargoDays < 0 {
				httpserver.Failf(c, http.StatusBadRequest,
					"wf_purge_days / wf_embargo_days must be non-negative (purge=%d embargo=%d)",
					config.WFPurgeDays, config.WFEmbargoDays)
				return
			}
			if config.WFPurgeDays+config.WFEmbargoDays == 0 {
				httpserver.Fail(c, http.StatusBadRequest,
					"run_walk_forward requires a purge/embargo band: wf_purge_days + wf_embargo_days must be >= 1 "+
						"(gap=0 的 walk-forward 报告不能作为样本外证据)")
				return
			}
		}
		// REV-11：ctx 加超时。批量语义 = 最多 100 个单回测，故不套用同步
		// 回测的 10min（那是**单个**回测的预算），按 30min 上限成文；到点
		// 由 ctx 取消，workers 停止取新任务、在跑的随 ctx 退出。
		ctx, cancel := context.WithTimeout(c.Request.Context(), batchRunTimeout)
		defer cancel()
		report, err := batchEngine.Run(ctx, req.Tasks, config)
		if err != nil {
			logger.Error().Err(err).Int("tasks", len(req.Tasks)).Msg("Batch backtest failed")
			httpserver.Error(c, http.StatusInternalServerError, err)
			return
		}

		c.JSON(http.StatusOK, report)
	}
}

func getBatchReportHandler(batchEngine *backtest.BatchEngine) gin.HandlerFunc {
	return func(c *gin.Context) {
		batchID := c.Param("batch_id")
		report, err := batchEngine.GetReport(batchID)
		if err != nil {
			httpserver.Fail(c, http.StatusNotFound, "batch report not found")
			return
		}
		c.JSON(http.StatusOK, report)
	}
}

func exportBatchReportHandler(batchEngine *backtest.BatchEngine, logger zerolog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		batchID := c.Param("batch_id")
		format := c.Param("format")

		report, err := batchEngine.GetReport(batchID)
		if err != nil {
			httpserver.Fail(c, http.StatusNotFound, "batch report not found")
			return
		}

		switch format {
		case "json":
			c.Header("Content-Type", "application/json")
			c.Header("Content-Disposition", "attachment; filename=batch_"+batchID+".json")
			c.JSON(http.StatusOK, report)
		case "csv":
			// REV-23(8)：此分支原来头报 text/csv、体回 JSON——谎报
			// content-type。CSV 序列化尚未实现，如实回 501（Not
			// Implemented）并把可用出口指给客户端，不再伪造响应头。
			httpserver.Fail(c, http.StatusNotImplemented,
				"CSV export not implemented; use format=json")
		default:
			httpserver.Failf(c, http.StatusBadRequest, "unsupported format: %s", format)
		}
	}
}

type batchRunRequest struct {
	Tasks  []backtest.BatchTask `json:"tasks" binding:"required,min=1"`
	Config batchConfigRequest   `json:"config"`
}

type batchConfigRequest struct {
	Concurrency int  `json:"concurrency"`
	RunWF       bool `json:"run_walk_forward"`
	// 窗口参数三态（AD-5）：缺键 = nil ⇒ 走批量默认 252/63/63；
	// 显式 0 是非法参数（400 并点名字段），不是「没配」。
	WFTrainDays *int `json:"wf_train_days"`
	WFTestDays  *int `json:"wf_test_days"`
	WFStepDays  *int `json:"wf_step_days"`
	// V-27.P2：walk-forward 的训练/测试隔离带（run_walk_forward=true 时必填，
	// 合计 ≥1 个交易日）。
	WFPurgeDays   int `json:"wf_purge_days"`
	WFEmbargoDays int `json:"wf_embargo_days"`
}
