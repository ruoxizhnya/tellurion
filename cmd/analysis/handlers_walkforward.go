package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"
	"tellurion/pkg/backtest"
	"tellurion/pkg/backtest/walkforward"
)

// registerWalkForwardRoutes 注册 walk-forward 计算端点。
//
// SVC-CORE-RUN-RETIRE（2026-11-09）：walk_forward_reports 持久化退役后，
// 原先的两个读端点（GET /api/walkforward、GET /api/walkforward/:strategy_id）
// 随表一起删除；POST 保留为**纯计算**端点 —— 执行分段回测并直接返回报告，
// 不写库。agent 的 walk-forward 工具走的正是这条 POST。
//
// tradingDays 与 wfEngine 的 SetTradingDaysSource 必须是同一份日历：测试窗锁
// 在此签发、在引擎里复判，两边看不同的日历会把同一份口径误判成改参。
// 锁记录属于本 router（registerRoutes 只调一次），测试各自建 router 即各自隔离。
func registerWalkForwardRoutes(
	router *gin.Engine,
	wfEngine *backtest.WalkForwardEngine,
	tradingDays tradingDaysSource,
	logger zerolog.Logger,
) {
	locks := newOOSLockRegistry()
	wf := router.Group("/api/walkforward")
	{
		wf.POST("", runWalkForwardHandler(wfEngine, locks, tradingDays, logger))
	}
}

// walkForwardRequestPayload 是本端点**线上形状**的请求体。
//
// 为什么不直接绑 backtest.WalkForwardRequest：它的 WalkForwardParams 是
// contracts 的 domain.WalkForwardParams，**没有 json tag**。encoding/json 只做
// 大小写不敏感匹配，不认识下划线 ⇒ 客户端按 openapi（前端/agent 都是这么发）
// 传 {"train_days":60,...} 会被静默忽略、按默认 250/60/60 跑。这里显式声明一次
// 线上字段名，让「请求里写的窗口参数」真的生效（否则锁记录的也是默认值，
// 改参检测形同虚设）。
type walkForwardRequestPayload struct {
	Strategy          string                        `json:"strategy" binding:"required"`
	StockPool         []string                      `json:"stock_pool" binding:"required"`
	StartDate         string                        `json:"start_date" binding:"required"`
	EndDate           string                        `json:"end_date" binding:"required"`
	InitialCapital    float64                       `json:"initial_capital"`
	RiskFreeRate      float64                       `json:"risk_free_rate"`
	StrategyParams    map[string]any                `json:"strategy_params,omitempty"`
	WalkForwardParams walkForwardParamsPayload      `json:"walk_forward_params"`
	PurgeEmbargo      *walkforward.PurgeEmbargoSpec `json:"purge_embargo,omitempty"`
	TestWindowLock    *walkforward.OOSLock          `json:"test_window_lock,omitempty"`
}

// walkForwardParamsPayload 用 snake_case 对齐 openapi / 前端 / agent 的线上口径。
type walkForwardParamsPayload struct {
	TrainDays    int `json:"train_days"`
	TestDays     int `json:"test_days"`
	StepDays     int `json:"step_days"`
	MinTrainDays int `json:"min_train_days"`
}

// engineRequest 转成引擎请求。
func (p walkForwardRequestPayload) engineRequest() backtest.WalkForwardRequest {
	return backtest.WalkForwardRequest{
		Strategy:          p.Strategy,
		StockPool:         p.StockPool,
		StartDate:         p.StartDate,
		EndDate:           p.EndDate,
		InitialCapital:    p.InitialCapital,
		RiskFreeRate:      p.RiskFreeRate,
		StrategyParams:    p.StrategyParams,
		WalkForwardParams: domain.WalkForwardParams(p.WalkForwardParams),
		PurgeEmbargo:      p.PurgeEmbargo,
		TestWindowLock:    p.TestWindowLock,
	}
}

func runWalkForwardHandler(
	wfEngine *backtest.WalkForwardEngine,
	locks *oosLockRegistry,
	tradingDays tradingDaysSource,
	logger zerolog.Logger,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		var payload walkForwardRequestPayload
		if err := c.ShouldBindJSON(&payload); err != nil {
			httpserver.Wrap(c, http.StatusBadRequest, err, "invalid request: ")
			return
		}
		req := payload.engineRequest()

		// QT-68：strategy_params 与同步回测共用 QT-20 的两层校验。
		//   ① 形状（嵌套对象/数组拒绝）由 contracts 的 ValidateRunSpec 判；
		//   ② 未知键 / 类型 / 范围由策略清单（manifest.params[]）判。
		// 必须在启动窗口之前拒绝：runSingleWindow 对单个窗口的失败是
		// Warn + 跳过，否则非法参数会伪装成「所有窗口都失败」（500）。
		if err := (contracts.BacktestRequest{
			Strategy:       req.Strategy,
			StrategyParams: req.StrategyParams,
		}).ValidateRunSpec(); err != nil {
			httpserver.Fail(c, http.StatusBadRequest, "invalid strategy_params: "+err.Error())
			return
		}
		if _, err := backtest.ResolveStrategyParams(req.Strategy, req.StrategyParams); err != nil {
			httpserver.Fail(c, http.StatusBadRequest, err.Error())
			return
		}

		if req.WalkForwardParams.TrainDays <= 0 {
			req.WalkForwardParams.TrainDays = 250
		}
		if req.WalkForwardParams.TestDays <= 0 {
			req.WalkForwardParams.TestDays = 60
		}
		if req.WalkForwardParams.StepDays <= 0 {
			req.WalkForwardParams.StepDays = 60
		}
		if req.WalkForwardParams.MinTrainDays <= 0 {
			req.WalkForwardParams.MinTrainDays = req.WalkForwardParams.TrainDays / 2
		}

		// H1：隔离带必须由请求显式给出。缺参数直接拒 —— 「不传就按 0 跑」正是
		// 今天所有真实 WFA 报告 gap=0 的成因；这里不代填默认值（默认值无法自证
		// 「测试前就定死」，也不知道策略的标签跨度）。
		if req.PurgeEmbargo == nil {
			httpserver.Fail(c, http.StatusBadRequest,
				"purge_embargo is required: 未配置隔离带的 walk-forward 报告 gap=0，不得作为样本外证据；"+
					"请给出 purge_days / embargo_days（合计 ≥1 个交易日）")
			return
		}
		if err := req.PurgeEmbargo.Validate(); err != nil {
			httpserver.Fail(c, http.StatusBadRequest, err.Error())
			return
		}

		// H3：不接受客户端递交的测试窗锁。OOSLock.Digest 是无密钥的自算指纹，
		// 客户端把 test_days 改大后重铸一把自洽的锁照样 Verify 通过；锁的约束力
		// 必须来自服务端记录（见 oosLockRegistry），不是来自请求里的那段 JSON。
		if req.TestWindowLock != nil {
			httpserver.Fail(c, http.StatusBadRequest,
				"test_window_lock is not accepted: 测试窗锁由服务端按交易日历签发并记录，"+
					"客户端自铸的锁（Digest 为无密钥自算指纹，可重铸）不具备约束力；请去掉该字段")
			return
		}

		if tradingDays == nil {
			httpserver.Fail(c, http.StatusServiceUnavailable,
				"walk-forward: trading calendar source not configured")
			return
		}
		startDate, err := time.Parse("2006-01-02", req.StartDate)
		if err != nil {
			httpserver.Fail(c, http.StatusBadRequest, "invalid start_date: "+err.Error())
			return
		}
		endDate, err := time.Parse("2006-01-02", req.EndDate)
		if err != nil {
			httpserver.Fail(c, http.StatusBadRequest, "invalid end_date: "+err.Error())
			return
		}
		days, err := tradingDays(c.Request.Context(), startDate, endDate)
		if err != nil {
			logger.Error().Err(err).Str("strategy", req.Strategy).
				Msg("walk-forward: failed to load trading calendar")
			httpserver.Error(c, http.StatusInternalServerError, err)
			return
		}

		// 服务端签发/复判锁：同一身份改参会在这一步被拒（不产出报告）。
		identity := walkForwardIdentity(req.Strategy, req.StockPool, req.StartDate, req.EndDate)
		issued, err := locks.enforce(identity, days, req.WalkForwardParams, *req.PurgeEmbargo)
		if err != nil {
			logger.Warn().Err(err).Str("identity", identity).
				Msg("walk-forward rejected by revalidated test-window lock")
			httpserver.Fail(c, http.StatusBadRequest, err.Error())
			return
		}
		// 把服务端签发的锁交给引擎再复判一次：折边界必须与签发时一致这条约束
		// 落在引擎侧，而不只是本层自查。
		req.TestWindowLock = issued.lock

		report, err := wfEngine.RunWalkForward(c.Request.Context(), req)
		if err != nil {
			// 本次没有产出报告 ⇒ 撤销刚签发的锁，否则「参数本身不合法」的
			// 失败会把该身份钉死，连修正后的重试都跑不了。
			locks.rollback(identity, issued)
			logger.Error().Err(err).Str("strategy", req.Strategy).Msg("Walk-forward validation failed")
			httpserver.Error(c, http.StatusInternalServerError, err)
			return
		}

		control := newLeakageControl(*req.PurgeEmbargo, issued)

		// 不用 c.JSON 的原因：gin 的 Context.Render 在 json.Marshal 出错时只把错误
		// 记进 c.Errors 然后 Abort，等请求收尾时再 WriteHeaderNow —— 客户端拿到的
		// 是 **200 + 空 body**，错误被吞掉。2026-12-01 真鉴权隔离栈上 3 次真实调用
		// （1 窗 / 5 窗 / 300 只票）全部命中过这条路径。
		//
		// 现在 NaN/Inf 由 contracts 的 WalkForwardReport.MarshalJSON 负责（写 null +
		// undefined_metrics，见 CORE-WALKFORWARD-REPORT-NONFINITE 裁决），所以这里
		// 正常不会再因为「指标未定义」失败；500 只留给**真正畸形**的报告（结构本身
		// 无法序列化）。失败时也不能写半截响应，故交给调用方回完整错误体。
		if err := writeWalkForwardReport(c, report, &control); err != nil {
			logger.Error().Err(err).Str("strategy", req.Strategy).
				Msg("walk-forward report is structurally un-encodable")
			httpserver.Fail(c, http.StatusInternalServerError,
				"walk-forward report is structurally un-encodable (500 is reserved for malformed reports, not for undefined metrics): "+err.Error())
			return
		}
	}
}

// writeWalkForwardReport 把报告写成 200 + JSON body，control 非 nil 时并入自证块。
//
// 序列化失败时**不写任何响应**、只把错误返回给调用方决定状态码：这样失败不会
// 退化成 200 + 空 body。接受 any 而非具体类型是为了不在这里复述 engine 的返回
// 类型，同时便于单测直接喂一个结构上无法序列化的值。
func writeWalkForwardReport(c *gin.Context, report any, control *LeakageControl) error {
	body, err := json.Marshal(report)
	if err != nil {
		return err
	}
	if control != nil {
		body, err = mergeJSONObject(body, control)
		if err != nil {
			return err
		}
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
	return nil
}

// mergeJSONObject 把 extra 整体挂到 body 的 leakage_control 键上。
//
// 为什么不定义一个「报告 + 自证块」的外层 struct：报告类型自带 MarshalJSON
// （NaN/Inf ⇒ null + undefined_metrics），把报告嵌进另一个 struct 会让那几个
// 字段被摊平成普通字段逐个编码，丢掉那层处理（同一个 200 + 空 body 的老坑）。
// 所以先让报告自己序列化，再把自证块挂上去。
//
// 键冲突直接报错：自证块被报告里的同名字段遮住就等于没自证。
func mergeJSONObject(body []byte, extra any) ([]byte, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil, fmt.Errorf("walk-forward report is not a JSON object: %w", err)
	}
	raw, err := json.Marshal(extra)
	if err != nil {
		return nil, fmt.Errorf("leakage control is not encodable: %w", err)
	}
	if _, dup := obj[leakageControlField]; dup {
		return nil, fmt.Errorf("walk-forward report already carries %q — refusing to shadow it", leakageControlField)
	}
	obj[leakageControlField] = raw
	return json.Marshal(obj)
}
