package main

// V-27.P3 读面端点的判据：`POST /api/walkforward/metrics` 把逐窗指标算成汇总。
//
// 钉四件事：
//  1. **口径只有一份**：响应与直调 `walkforward.MetricsFor` 逐字段一致 —— 端点
//     只是搬运，不得自带第二份 overfit_score / pass_rate 实现；
//  2. 可无定义的聚合项写成 null 并在 `undefined_metrics` 里给理由，不拿 0 冒充
//     「没有衰减」；
//  3. 缺字段 / 空列表 / 超上限一律 400（缺字段按 0 兜底会静默改写 pass_rate）；
//  4. 策略与能力档位：它是读面纯计算（readonly-post + run:read），不是运行触发。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion/pkg/backtest/walkforward"
)

const windowMetricsPath = "/api/walkforward/metrics"

// windowMetricsRouter 只挂 walk-forward 那一组路由（端点无状态、无外部依赖）。
func windowMetricsRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	wfEng := walkforward.NewWalkForwardEngine(nil, zerolog.Nop())
	r := gin.New()
	registerWalkForwardRoutes(r, wfEng, nil, zerolog.Nop())
	return r
}

func windowMetricsPost(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, windowMetricsPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	windowMetricsRouter().ServeHTTP(w, req)
	return w
}

// metricsWindow 是一窗输入（指针字段与端点 DTO 同形，nil 即缺字段）。
type metricsWindow struct {
	TrainSharpe     *float64 `json:"train_sharpe"`
	TestSharpe      *float64 `json:"test_sharpe"`
	TestReturn      *float64 `json:"test_return"`
	TestMaxDrawdown *float64 `json:"test_max_drawdown"`
}

func floatPtr(v float64) *float64 { return &v }

// metricsWindowFrom 用四个值造一窗（全给，不缺字段）。
func metricsWindowFrom(trainSharpe, testSharpe, testReturn, maxDD float64) metricsWindow {
	return metricsWindow{
		TrainSharpe:     floatPtr(trainSharpe),
		TestSharpe:      floatPtr(testSharpe),
		TestReturn:      floatPtr(testReturn),
		TestMaxDrawdown: floatPtr(maxDD),
	}
}

// windowMetricsBody 把逐窗输入封成请求体。
func windowMetricsBody(t *testing.T, windows []metricsWindow) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"windows": windows})
	require.NoError(t, err)
	return string(raw)
}

// TestWindowMetrics_SameImplementationAsReport 是本单的核心判据：
// 端点的每个聚合字段都必须等于直调 `walkforward.MetricsFor` 的结果。
//
// 若有人在这里另写一份公式（哪怕「等价」），这条就会在分母/口径上先红一次。
func TestWindowMetrics_SameImplementationAsReport(t *testing.T) {
	rows := []metricsWindow{
		metricsWindowFrom(1.0, 0.6, 0.10, 0.15),
		metricsWindowFrom(0.8, 0.4, -0.05, 0.25),
		metricsWindowFrom(1.2, 0.9, 0.20, 0.10),
	}
	w := windowMetricsPost(t, windowMetricsBody(t, rows))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var got windowMetricsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))

	// 直调同一份实现作对照（端点的入参构造见 handler：窗号 1..n，比值走
	// OOSvsTrainRatio —— 这里照抄那三条，不引入别的口径）。
	direct := make([]*domain.WalkForwardResult, len(rows))
	for i, r := range rows {
		direct[i] = &domain.WalkForwardResult{
			WindowIndex:     i + 1,
			TrainSharpe:     *r.TrainSharpe,
			TestSharpe:      *r.TestSharpe,
			TestReturn:      *r.TestReturn,
			TestMaxDrawdown: *r.TestMaxDrawdown,
			OOSvsTrain:      walkforward.OOSvsTrainRatio(*r.TrainSharpe, *r.TestSharpe),
		}
	}
	want, err := walkforward.MetricsFor(direct)
	require.NoError(t, err)

	assert.Equal(t, len(rows), got.Windows)
	assert.InDelta(t, want.AvgTestSharpe, got.AvgTestSharpe, 1e-12)
	assert.InDelta(t, want.AvgTestReturn, got.AvgTestReturn, 1e-12)
	assert.InDelta(t, want.AvgTestMaxDD, got.AvgTestMaxDD, 1e-12)
	assert.InDelta(t, want.PassRate, got.PassRate, 1e-12)
	assert.InDelta(t, want.StdTestSharpe, got.StdTestSharpe, 1e-12)
	assert.InDelta(t, want.OverfitScore, got.OverfitScore, 1e-12)
	assert.InDelta(t, want.ProbNoOverfit, got.ProbNoOverfit, 1e-12)
	assert.InDelta(t, want.StabilityScore, got.StabilityScore, 1e-12)
	assert.Equal(t, want.OverallPass, got.OverallPass)
	require.NotNil(t, got.AvgDegradation)
	assert.InDelta(t, want.AvgDegradation, *got.AvgDegradation, 1e-12)
	require.NotNil(t, got.StdDegradation)
	assert.InDelta(t, want.StdDegradation, *got.StdDegradation, 1e-12)
	assert.Empty(t, got.UndefinedMetrics)

	// 手算锚点（防止「两端都错成一样」）：三窗测试 sharpe 均值 0.6333…，
	// 比值均值 0.6166…（<0.7 ⇒ overfit 0.5），pass_rate 3/3，prob_no_overfit
	// 因 pass_rate>0.8 加 0.10 ⇒ 0.6。
	assert.InDelta(t, (0.6+0.4+0.9)/3, got.AvgTestSharpe, 1e-12)
	assert.InDelta(t, (0.6+0.5+0.75)/3, *got.AvgDegradation, 1e-12)
	assert.InDelta(t, 1.0, got.PassRate, 1e-12)
	assert.InDelta(t, 0.5, got.OverfitScore, 1e-12)
	assert.InDelta(t, 0.6, got.ProbNoOverfit, 1e-12)
	assert.True(t, got.OverallPass)

	require.Len(t, got.Folds, 3)
	for i, fold := range got.Folds {
		assert.Equal(t, i+1, fold.Index, "窗号必须按顺序从 1 起（与锁档的 fold 编号同口径）")
		require.NotNil(t, fold.OOSvsTrain)
		assert.InDelta(t, direct[i].OOSvsTrain, *fold.OOSvsTrain, 1e-12)
	}
}

// TestWindowMetrics_SingleWindowIsNeutral 钉「不足两窗 ⇒ 三个启发式分数同为 0.5」：
// 一窗算不出衰减的离散度，端点不得把它算成「完全没衰减」。
func TestWindowMetrics_SingleWindowIsNeutral(t *testing.T) {
	w := windowMetricsPost(t, windowMetricsBody(t, []metricsWindow{
		metricsWindowFrom(1.0, 0.6, 0.10, 0.15),
	}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var got windowMetricsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, 1, got.Windows)
	assert.InDelta(t, 0.5, got.OverfitScore, 1e-12)
	assert.InDelta(t, 0.5, got.ProbNoOverfit, 1e-12)
	assert.InDelta(t, 0.5, got.StabilityScore, 1e-12)
	assert.Empty(t, got.UndefinedMetrics)
}

// TestWindowMetrics_UndefinedDegradationIsNull 钉「无定义」的表达：
// train_sharpe 落在 0 附近 ⇒ 比值无定义 ⇒ null + 理由，绝不写成 0。
func TestWindowMetrics_UndefinedDegradationIsNull(t *testing.T) {
	w := windowMetricsPost(t, windowMetricsBody(t, []metricsWindow{
		metricsWindowFrom(0, 0.6, 0.10, 0.15),
		metricsWindowFrom(0, 0.4, -0.05, 0.25),
	}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var got windowMetricsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))

	assert.Nil(t, got.AvgDegradation, "分母全为 0 ⇒ 均值无定义，必须是 null 而不是 0")
	assert.Nil(t, got.StdDegradation)
	for _, fold := range got.Folds {
		assert.Nil(t, fold.OOSvsTrain, "train_sharpe=0 的窗，比值必须是 null")
	}
	require.NotEmpty(t, got.UndefinedMetrics)
	assert.Contains(t, got.UndefinedMetrics[0], "avg_degradation")

	// 反过来：null 必须真的出现在 wire 上（omitempty 把 nil 字段整个删掉会让
	// 调用方分不清「无定义」与「这版没有该字段」）。
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &raw))
	assert.JSONEq(t, "null", string(raw["avg_degradation"]))
}

// TestWindowMetrics_RejectsBadPayload 钉三类 400：缺字段（点名到窗）、空列表、超上限。
func TestWindowMetrics_RejectsBadPayload(t *testing.T) {
	missing := metricsWindowFrom(1.0, 0.6, 0.10, 0.15)
	missing.TestMaxDrawdown = nil

	t.Run("缺字段点名到窗", func(t *testing.T) {
		w := windowMetricsPost(t, windowMetricsBody(t, []metricsWindow{
			metricsWindowFrom(1.0, 0.6, 0.10, 0.15),
			missing,
		}))
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), "windows[1]")
		assert.Contains(t, w.Body.String(), "test_max_drawdown")
	})

	t.Run("空列表", func(t *testing.T) {
		for name, body := range map[string]string{
			"windows 缺失": `{}`,
			"windows 为空": `{"windows":[]}`,
		} {
			w := windowMetricsPost(t, body)
			assert.Equal(t, http.StatusBadRequest, w.Code, "%s: %s", name, w.Body.String())
		}
	})

	t.Run("超过窗口上限", func(t *testing.T) {
		rows := make([]metricsWindow, 2001)
		for i := range rows {
			rows[i] = metricsWindowFrom(1.0, 0.6, 0.10, 0.15)
		}
		w := windowMetricsPost(t, windowMetricsBody(t, rows))
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), "too many windows")
	})

	t.Run("请求体不是 JSON", func(t *testing.T) {
		w := windowMetricsPost(t, `not json`)
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	})
}

// TestWindowMetrics_RouteIsReadFace 钉档位与能力：读面纯计算，不是运行触发。
//
// 理由写在 route_policy.go 的 ReadOnlyPOST 段：往里塞一条「能起运行」的端点会让
// Service 档（无人干预出网腿）的白名单语义糊掉。
func TestWindowMetrics_RouteIsReadFace(t *testing.T) {
	tier, ok := analysisRoutePolicy.Entries()["POST /api/walkforward/metrics"]
	require.True(t, ok, "新端点必须在 route_policy.go 里表态")
	assert.Equal(t, "readonly-post", tier,
		"逐窗指标聚合不跑回测、不落库，属读面纯计算")

	required, declared := analysisRouteCapabilities["POST /api/walkforward/metrics"]
	assert.True(t, declared)
	assert.Equal(t, CapabilityAnalysisRead, required, "不得拿 run:execute 当通用放行券")

	// 响应必须是合法 JSON：JSON 表达不了 NaN，若 handler 漏掉 finiteOrNil，
	// gin 的 c.JSON 会在序列化时失败并回 200 + 空 body（本仓踩过的老坑）。
	w := windowMetricsPost(t, windowMetricsBody(t, []metricsWindow{
		metricsWindowFrom(1.0, 0.6, 0.10, 0.15),
		metricsWindowFrom(1.0, 0.4, 0.05, 0.20),
	}))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "NaN")
	assert.True(t, json.Valid(w.Body.Bytes()), "响应必须是合法 JSON：%s", w.Body.String())
	assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))
}
