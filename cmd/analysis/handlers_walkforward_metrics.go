package main

// 逐窗指标 / 汇总指标的**读面端点**：`POST /api/walkforward/metrics`（V-27.P3）。
//
// 它解决的是「父作业跑完要出逐窗指标」这条链上的最后一环：编排把 WFA 拆成
// train / test 子 run 自己跑，跑完只剩 `run.backtest_results` 里的逐 run 指标；
// 而这份报告口径（`avg_test_sharpe` / `pass_rate` / `overfit_score` / `oos_vs_train`
// …）在本仓已经有了（见 pkg/backtest/walkforward/metrics.go 的文件头）。
//
// 所以本端点**只搬运**：把调用方递来的逐窗指标喂给同一对未导出函数，不复制任何公式、
// 不重算回撤、不碰数据库。它不跑回测（与 `/api/walkforward` 的区别就在这），
// 也不签发任何凭证（与 `/api/walkforward/window-lock` 的区别在这）。
//
// 没有这个端点，analytics 就只能自己写一份 `overfit_score` —— 那正是两套口径的开端。

import (
	"math"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"
	"tellurion/pkg/backtest/walkforward"
)

// windowMetricsPayload 是单窗输入：四个**必填**数值（三态纪律：nil 即拒，不按 0 兜底）。
//
// 为什么必填而不是省略即 0：`train_sharpe` 缺省成 0 会让 `oos_vs_train` 变成
// 「无定义」，`test_sharpe` 缺省成 0 会让这一窗被算成「失败窗」——两种都会静默
// 改写 `pass_rate` 与 `overfit_score`。缺字段是调用方漏填，不是「这一窗没指标」。
type windowMetricsPayload struct {
	TrainSharpe     *float64 `json:"train_sharpe"`
	TestSharpe      *float64 `json:"test_sharpe"`
	TestReturn      *float64 `json:"test_return"`
	TestMaxDrawdown *float64 `json:"test_max_drawdown"`
}

// windowMetricsRequest 是请求体：逐窗指标（窗号按顺序从 1 起，与锁档的 fold 编号同口径）。
type windowMetricsRequest struct {
	Windows []windowMetricsPayload `json:"windows"`
}

// foldMetricsView 是逐窗输出：只有 `oos_vs_train` 是**派生**值（其余指标就是调用方
// 递进来的原始数），它由 `walkforward.OOSvsTrainRatio` 算，`train_sharpe≈0` 时为 null。
type foldMetricsView struct {
	Index      int      `json:"index"`
	OOSvsTrain *float64 `json:"oos_vs_train"`
}

// windowMetricsResponse 是汇总输出。
//
// 聚合口径与 `/api/walkforward` 的报告**同源**（`walkforward.MetricsFor`），字段名也
// 与报告一致，读的人不必分辨「端点给的」和「报告里的」。可无定义的聚合项写成 null
// 并在 `undefined_metrics` 里给理由（与 core 导出报告的做法一致：字段保留、值为 null，
// 不拿 0 冒充「没有衰减」）。
type windowMetricsResponse struct {
	Windows          int               `json:"windows"`
	AvgTestSharpe    float64           `json:"avg_test_sharpe"`
	AvgTestReturn    float64           `json:"avg_test_return"`
	AvgTestMaxDD     float64           `json:"avg_test_max_drawdown"`
	AvgDegradation   *float64          `json:"avg_degradation"`
	PassRate         float64           `json:"pass_rate"`
	StdTestSharpe    float64           `json:"std_test_sharpe"`
	StdDegradation   *float64          `json:"std_degradation"`
	OverallPass      bool              `json:"overall_pass"`
	OverfitScore     float64           `json:"overfit_score"`
	ProbNoOverfit    float64           `json:"prob_no_overfit"`
	StabilityScore   float64           `json:"stability_score"`
	Folds            []foldMetricsView `json:"folds"`
	UndefinedMetrics []string          `json:"undefined_metrics,omitempty"`
}

// runWindowMetricsHandler 聚合逐窗指标（不跑回测、不落库）。
func runWindowMetricsHandler(logger zerolog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req windowMetricsRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			httpserver.Wrap(c, http.StatusBadRequest, err, "invalid request: ")
			return
		}
		if len(req.Windows) == 0 {
			httpserver.Fail(c, http.StatusBadRequest, "windows 不能为空：没有逐窗指标就没有汇总（空列表会算出一份全 0 的「报告」）")
			return
		}

		rows := make([]*domain.WalkForwardResult, len(req.Windows))
		for i, w := range req.Windows {
			if w.TrainSharpe == nil || w.TestSharpe == nil || w.TestReturn == nil || w.TestMaxDrawdown == nil {
				httpserver.Fail(c, http.StatusBadRequest,
					"windows["+strconv.Itoa(i)+"] 必须同时给出 train_sharpe / test_sharpe / test_return / test_max_drawdown"+
						"（缺字段不按 0 兜底：那会静默改写 pass_rate 与 overfit_score）")
				return
			}
			rows[i] = &domain.WalkForwardResult{
				WindowIndex:     i + 1,
				TrainSharpe:     *w.TrainSharpe,
				TestSharpe:      *w.TestSharpe,
				TestReturn:      *w.TestReturn,
				TestMaxDrawdown: *w.TestMaxDrawdown,
				OOSvsTrain:      walkforward.OOSvsTrainRatio(*w.TrainSharpe, *w.TestSharpe),
			}
		}

		report, err := walkforward.MetricsFor(rows)
		if err != nil {
			httpserver.Fail(c, http.StatusBadRequest, err.Error())
			return
		}

		out := windowMetricsResponse{
			Windows:        len(report.Windows),
			AvgTestSharpe:  report.AvgTestSharpe,
			AvgTestReturn:  report.AvgTestReturn,
			AvgTestMaxDD:   report.AvgTestMaxDD,
			AvgDegradation: finiteOrNil(report.AvgDegradation),
			PassRate:       report.PassRate,
			StdTestSharpe:  report.StdTestSharpe,
			StdDegradation: finiteOrNil(report.StdDegradation),
			OverallPass:    report.OverallPass,
			OverfitScore:   report.OverfitScore,
			ProbNoOverfit:  report.ProbNoOverfit,
			StabilityScore: report.StabilityScore,
			Folds:          make([]foldMetricsView, len(report.Windows)),
		}
		defined := 0
		for i, w := range report.Windows {
			out.Folds[i] = foldMetricsView{Index: w.WindowIndex, OOSvsTrain: finiteOrNil(w.OOSvsTrain)}
			if out.Folds[i].OOSvsTrain != nil {
				defined++
			}
		}
		// 一窗可定义都没有时，离散度也无可定义。契约里 `StdDegradation` 是值类型
		// （没有三态），聚合实现只能留在 0；照搬到 wire 上会读成「比值离散度为 0，
		// 极其稳定」——而事实是这些比值根本不存在。所以这里按「有样本」判：
		// 有样本才给数，没样本给 null。
		if defined == 0 {
			out.StdDegradation = nil
		}
		// 无定义项逐条点名（与报告导出的 `undefined_metrics` 同一口径）：
		// 只把 NaN 变成 null 而不说原因，读的人会把 null 当成「没算」。
		if out.AvgDegradation == nil {
			out.UndefinedMetrics = append(out.UndefinedMetrics,
				"avg_degradation: 每一窗的训练段 sharpe 都落在 0 附近 ⇒ 比值无定义")
		}
		if out.StdDegradation == nil {
			out.UndefinedMetrics = append(out.UndefinedMetrics,
				"std_degradation: 没有任何一窗的 oos_vs_train 有定义 ⇒ 离散度无定义")
		}

		logger.Info().
			Int("windows", out.Windows).
			Float64("avg_test_sharpe", out.AvgTestSharpe).
			Float64("pass_rate", out.PassRate).
			Float64("overfit_score", out.OverfitScore).
			Msg("aggregated walk-forward metrics (no backtest executed)")

		c.JSON(http.StatusOK, out)
	}
}

// finiteOrNil 把「无定义」（NaN / ±Inf）的浮点写成 null。
//
// JSON 表达不了 NaN：直接序列化会 500，而悄悄换成 0 则会让「无定义」伪装成
// 「没有衰减」。两种都不诚实，所以显式 null + 理由。
func finiteOrNil(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	out := v
	return &out
}
