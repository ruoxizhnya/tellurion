package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion/cmd/analysis/wiring"
	"tellurion/internal/orchestrationworker"
	"tellurion/pkg/backtest"
	"tellurion/pkg/backtest/reporting"
	"tellurion/pkg/persistence"
)

// maxBacktestJobBodyBytes 与 data 服务的 ingest 双门同值（32 MiB，
// REV-23(5)）：异步 job 的 payload 是策略+标的列表，正常远小于此；
// 上限只兜「恶意/畸形超大 body」的底。
const maxBacktestJobBodyBytes = 32 << 20

// CORE-BACKTEST-ASYNC-WRITETIMEOUT（2026-11-30）：两条路里选了 **A（异步 202 +
// job 轮询）** 作为长任务的载体 —— 长区间回测的证据在 run 账本（`run.backtest_jobs`
// / `run.backtest_results` + 三 hash），不该由一次 HTTP 响应的时长决定成败，
// 这与 v2.0「可复现、证据优先」一致；异步作业由 worker 在进程内跑，不经过本
// 进程的 HTTP 写超时。B（全局放宽 `WriteTimeout`）被否：它会同时放宽所有路由，
// 且仍让 HTTP 写超时成为长任务的判据。
//
// 兼容腿：存量同步客户端（legacy 信封）今天按 200 + 完整 body 消费，不能改契约。
// 服务级 `WriteTimeout=60s`（pkg/bootstrap/server.go）对 300 只 × 20 个交易日
// （实测 >120s）必然截断成 EOF，因此**只对这一个路由**把单请求写截止时间放宽到
// 运行预算之外 —— 不算 B，因为作用域是单请求、上限由既有 run 预算决定。
const (
	syncBacktestRunBudget  = 10 * time.Minute
	syncBacktestWriteSlack = 2 * time.Minute
)

// extendWriteDeadline 把当前响应的写截止时间推到 now+budget。
// 失败时只返回错误让调用方记日志：写不进去比「拒绝请求」更接近现状
// （服务级 WriteTimeout 仍然生效），且部分 ResponseWriter 包装器不支持。
func extendWriteDeadline(w http.ResponseWriter, budget time.Duration) error {
	return http.NewResponseController(w).SetWriteDeadline(time.Now().Add(budget))
}

// backtestRequestEnvelope 是同步回测端点的 **API 层** DTO（D7）。
//
// 它比冻结的 contracts.BacktestRequest 多一个 `market` 字段，这就是市场名
// 的入口。**为什么 market 不进 RunSpec**：RunSpec 是四契约之一，字段集是
// 冻结面（D7 ④ 明文「只用既有 kernel 字段」）。市场在 API 边界解析成内核名
// 后写进既有的 kernel 字段，路由侧照旧只认 kernel —— 四契约零改动。
//
// 空 market 的请求走原路径（`kernel` 照旧，或空 → 默认内核），因此存量请求
// 行为逐字节不变。
type backtestRequestEnvelope struct {
	contracts.BacktestRequest
	Market string `json:"market"`

	// LockedParams 是 V-40.P2 的参数锁定块（E-V40-1 的入口闸门输入）。
	//
	// 为什么放在 API 层 DTO 而不是 RunSpec：与 market 同一条理由 ——
	// `contracts.BacktestRequest` 是冻结的四契约之一，锁定块是**入口的
	// 前置声明**（声明值必须等于这次 run 实际要用的口径），不是 run 的输入
	// 维度；它不进 run_spec_hash，也不改变任何存量请求的序列化。
	LockedParams json.RawMessage `json:"locked_params"`

	// DefinitionHash 是 V3A-03 / R2-2 的策略定义身份（64 位小写 hex，可空）。
	//
	// 与 market / locked_params 同一条理由：`contracts.BacktestRequest` 是冻结的
	// 四契约，这里是**入口的前置身份声明**，不是 run 的输入维度。空 = 未绑定，
	// 落库为 `definition_binding=unbound`（不是「绑定到空版本」）。
	DefinitionHash string `json:"definition_hash"`

	// ProtocolHash 是本 run 所属研究协议的哈希（V3A-05 / R2-3，64 位小写 hex，可空）。
	//
	// 与 definition_hash 同一条理由：冻结的四契约不收该字段，这里是**入口的
	// 协议身份声明**。空 = 未绑定，落库为 `protocol_binding=unbound`。
	ProtocolHash string `json:"protocol_hash"`

	// UniverseRef / LabelRef 是协议里的宇宙 / 标签引用（不透明字符串，可空）。
	// 空 = 未提供；落库为 `universe_ref` / `label_ref`（空串）。
	UniverseRef string `json:"universe_ref"`
	LabelRef    string `json:"label_ref"`
}

// asyncBacktestRequest 是异步回测端点的 **API 层** DTO。
//
// SVC-ORCH-G3 收尾腿（2026-11-09）：本地异步队列退役后，异步创建一律翻成
// 编排的 run_spec（任务面在 orchestration），本类型只是 HTTP 入参形状，
// 不再是 pkg/backtest/job 的请求类型。
type asyncBacktestRequest struct {
	StrategyID     string         `json:"strategy_id" binding:"required"`
	Params         map[string]any `json:"params"`
	Universe       string         `json:"universe" binding:"required"`
	StartDate      string         `json:"start_date" binding:"required"`
	EndDate        string         `json:"end_date" binding:"required"`
	InitialCapital float64        `json:"initial_capital"`
	CommissionRate float64        `json:"commission_rate"`
	SlippageRate   float64        `json:"slippage_rate"`

	// Kernel 是内核路由键；Market 是市场路由键（创建期经
	// contracts.ResolveRunTarget 解析成内核名后进 run_spec["kernel"]）。
	Kernel string `json:"kernel,omitempty"`
	Market string `json:"market,omitempty"`

	// EngineParams 是引擎特有参数块（K10 透传，ValidateRunSpec 闸门）。
	EngineParams map[string]any `json:"engine_params,omitempty"`

	// LockedParams 是 V-40.P2 的参数锁定块（与同步信封同一道闸门）。
	// 异步入口不接收 fill_timing（run_spec 没有这个字段），所以锁定声明的
	// 成交时点只能是部署默认口径 —— 声明值与它对不上同样拒绝。
	LockedParams json.RawMessage `json:"locked_params"`
}

// asyncSubmitAccepted 是异步创建成功的响应体（202）。
//
// `idempotent_replay` 是 CORE-V2-V40-BACKTEST-IDEMPOTENCY 加的**唯一**新字段：
// true = 这个 job_id 是上次提交的结论，不是这次新跑的。没有它，调用方无法区分
// 「新起了一次」与「拿到了上次的结果」，幂等就只对服务端有效、对调用方不可见。
type asyncSubmitAccepted struct {
	JobID            string `json:"job_id"`
	Status           string `json:"status"`
	Queued           bool   `json:"queued"`
	IdempotentReplay bool   `json:"idempotent_replay"`
	// LockedParamsVerification 是这条 run 的锁定参数结论，恒为 unverifiable
	// （V-40 · LOCKED-PARAMS-RECORD）：异步车道的执行在 worker 进程，创建期
	// 比对过的锁定值到不了那里。回执里就写明，调用方不必等跑完才知道。
	LockedParamsVerification string `json:"locked_params_verification"`
}

// monitorReportSource 是监控读面对引擎的最小依赖（单测可注入假实现）。
type monitorReportSource interface {
	GetBacktestMonitorReport(backtestID string) (*backtest.RunMonitorReport, bool)
}

// newBacktestMonitorHandler 构造 GET /api/backtest/:id/monitor（CORE-V2-P2A-A）。
//
// 三种回答，一种也不许合并：
//  1. 内存态里有结论 → 200 + 完整结论（status 为 ok / degraded）；
//  2. 内存态在、结论没有 → 200 + monitor_unavailable + `monitor_report_missing`
//     （运行中 / 早于本单的 run）；
//  3. 内存态没有（异步 run 由别的进程跑 / LRU 已驱逐）→ 若 run 存在，
//     200 + monitor_unavailable + `persisted_run_has_no_monitor_evidence`。
//
// 契约 DTO（BacktestResponse）不新增字段、数据库不新增列 —— 监控结论只在
// 这个独立读面上，避免跨仓 parity 被一份运行时观测带偏。
func newBacktestMonitorHandler(
	source monitorReportSource,
	lookupJob func(context.Context, string) (*backtest.Job, error),
	now func() time.Time,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		backtestID := c.Param("id")
		report, stateFound := source.GetBacktestMonitorReport(backtestID)

		if stateFound && report != nil {
			c.JSON(http.StatusOK, gin.H{
				"backtest_id": backtestID,
				"status":      report.Status,
				"computed_at": report.ComputedAt,
				"regime":      report.Regime,
				"drift":       report.Drift,
				"performance": report.Performance,
				"unavailable": report.Unavailable,
			})
			return
		}

		reason := "monitor_report_missing"
		if !stateFound {
			reason = "persisted_run_has_no_monitor_evidence"
			job, err := lookupJob(c.Request.Context(), backtestID)
			if err != nil {
				httpserver.Error(c, http.StatusInternalServerError, err)
				return
			}
			if job == nil {
				httpserver.Fail(c, http.StatusNotFound, "backtest not found")
				return
			}
		}

		// 不编造结论：没算出来就说没算出来，并点名是哪一种「没有」。
		c.JSON(http.StatusOK, gin.H{
			"backtest_id": backtestID,
			"status":      backtest.MonitorStatusUnavailable,
			"computed_at": now().UTC(),
			"reason":      reason,
			"unavailable": []string{reason},
		})
	}
}

func registerBacktestRoutes(router *gin.Engine, engine *backtest.Engine, engineRegistry *contracts.EngineRegistry, jobService *backtest.JobService, marketRouter *contracts.MarketRouter, tasks *orchestrationworker.Client, provenanceReader backtestProvenanceReader, logger zerolog.Logger, strategyAssetGate *wiring.StrategyAssetGate) {
	// CORE-V2-V40-BACKTEST-IDEMPOTENCY：`Idempotency-Key` 的进程内记录表。
	// 每条路由一棵（= 每个服务实例一份）；能力边界见 backtest_idempotency.go 文件头。
	idemStore := newIdempotencyStore(defaultIdempotencyTTL, time.Now)

	api := router.Group("/api/backtest")
	{
		// QT-72：X0 三 hash 对外读面（读 quant.run_provenance ⋈ run.backtest_results）。
		registerBacktestProvenanceRoute(api, provenanceReader, logger)
		api.GET("", func(c *gin.Context) {
			limit := 20
			if l, err := strconv.Atoi(c.Query("limit")); err == nil && l > 0 && l <= 100 {
				limit = l
			}
			jobs, err := jobService.ListJobs(c.Request.Context(), limit)
			if err != nil {
				httpserver.Error(c, http.StatusInternalServerError, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"jobs": jobs, "total": len(jobs)})
		})

		api.POST("", func(c *gin.Context) {
			// REV-23(5)：请求体上限与 ingest 双门同值（32 MiB）——此前
			// 这里是裸 io.ReadAll，一个超大 body 会被全量读进内存。
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBacktestJobBodyBytes)
			bodyBytes, err := io.ReadAll(c.Request.Body)
			if err != nil || len(bodyBytes) == 0 {
				httpserver.Fail(c, http.StatusBadRequest, "empty request body")
				return
			}

			// CORE-V2-V40-BACKTEST-IDEMPOTENCY：键的形状在**任何执行之前**定死。
			// 超长键不截断、不改写 —— 悄悄改写等于让幂等失效。
			idemKey, keyErr := requestIdempotencyKey(c)
			if keyErr != "" {
				httpserver.FailCode(c, http.StatusBadRequest, invalidIdempotencyKeyCode, keyErr)
				return
			}

			// CORE-BACKTEST-REQUEST-UNION（2026-11-13）：显式判别取代字段探测。
			// 混用 sync/async 字段、半套异步体、mode 与形状冲突都在这里 400，
			// 不再静默走异步或落到 legacy 分支报错不搭的 "strategy required"。
			mode, modeErr := classifyBacktestRequest(bodyBytes)
			if modeErr != nil {
				httpserver.Fail(c, http.StatusBadRequest, modeErr.Error())
				return
			}

			if mode == backtestModeAsync {
				var jobReq asyncBacktestRequest
				if err := json.Unmarshal(bodyBytes, &jobReq); err != nil {
					httpserver.Fail(c, http.StatusBadRequest, "invalid async request body: "+err.Error())
					return
				}
				// K10：异步端点接入内核路由。engine_params 过与同步路径
				// **同一道** ValidateRunSpec 闸门（未知名 → 400 点名，
				// "rejected, not ignored" 原则不变）。
				runSpec := backtest.BacktestRequest{Kernel: jobReq.Kernel, EngineParams: jobReq.EngineParams}
				if err := runSpec.ValidateRunSpec(); err != nil {
					httpserver.Fail(c, http.StatusBadRequest, err.Error())
					return
				}

				// SVC-ORCH-G3 收尾腿：异步任务只有一条创建路径 —— 编排服务
				// 的任务面（run.backtest_jobs）。core 的本地队列已退役，没配
				// ORCHESTRATION_URL 时**没有**可回退的第二真相：直接 503，
				// 而不是把作业塞进一个不存在的队列。
				if tasks == nil {
					httpserver.Fail(c, http.StatusServiceUnavailable,
						"async backtest creation requires the orchestration service (ORCHESTRATION_URL is not configured)")
					return
				}

				logger.Info().
					Str("strategy", jobReq.StrategyID).
					Str("start_date", jobReq.StartDate).
					Str("end_date", jobReq.EndDate).
					Str("universe", jobReq.Universe).
					Msg("Creating backtest job")

				// AD-3：initial_capital 必填。异步入口也必须在这里拒（400），
				// 否则请求会先被提交给编排、再由 worker 在跑的时候失败 ——
				// 调用方拿到的是一条「已受理」的假回执。
				if err := (contracts.BacktestRequest{InitialCapital: jobReq.InitialCapital}).Validate(); err != nil {
					httpserver.Fail(c, http.StatusBadRequest, err.Error())
					return
				}

				spec, specErr := buildAsyncRunSpec(jobReq, marketRouter)
				if specErr != nil {
					if errors.Is(specErr, contracts.ErrMarketNotRegistered) ||
						errors.Is(specErr, contracts.ErrKernelNotRegistered) {
						httpserver.Fail(c, http.StatusBadRequest, specErr.Error())
						return
					}
					httpserver.FailCause(c, http.StatusInternalServerError, "failed to build run spec", specErr)
					return
				}
				// V-40.P2（E-V40-1）：异步腿在**提交之前**过同一道参数锁定闸门。
				// 异步入口不接收 fill_timing（run_spec 没有该字段），执行侧拿到的
				// 成交时点就是默认口径 —— 所以这里按默认口径比对；锁定值若写了
				// 另一个口径，正是「锁定但改过」，必须拒绝而不是静默按默认跑。
				lockCaliber := newBacktestRunCaliber(contracts.DefaultFillTiming, engine)
				if lockErr := enforceLockedParams(jobReq.LockedParams, lockCaliber); lockErr != nil {
					httpserver.FailCode(c, lockErr.Status, lockErr.Code, lockErr.Message)
					return
				}
				logger.Info().
					Str("fill_timing", lockCaliber.FillTiming).
					Float64("slippage_rate", lockCaliber.SlippageRate).
					Float64("commission_rate", lockCaliber.CommissionRate).
					Msg("async backtest params lock verified")

				// CORE-V2-V40-BACKTEST-IDEMPOTENCY（异步腿）：口径 = 这次提交的
				// 全部输入（DTO 每个字段 + locked_params）。同键同口径只提交一次；
				// 转给编排的键由我们命名空间化，跨重启/多副本的判重落在它自己的
				// `run.backtest_jobs.idempotency_key` 唯一索引 + request_hash 上。
				caliber, caliberErr := caliberOf(backtestModeAsync, jobReq, jobReq.LockedParams)
				if caliberErr != nil {
					httpserver.FailCause(c, http.StatusInternalServerError, "failed to build idempotency caliber", caliberErr)
					return
				}
				idemStore.run(c, idemKey, backtestModeAsync, caliber, func() *idempotencyOutcome {
					// 无键 ⇒ 建一个新键（今天的 uuid 行为不变）；有键 ⇒ 同一个键
					// 永远转成同一个编排键，编排侧才能把重放认成同一次。
					orchKey := uuid.New().String()
					if idemKey != "" {
						orchKey = orchIdempotencyPrefix + idemKey
					}
					submitted, submitErr := tasks.Submit(c.Request.Context(), orchKey, 0, spec)
					if submitErr != nil {
						if isOrchestrationIdempotencyConflict(submitErr) {
							// 跨重启/多副本的那一层判重生效：同键、不同 run_spec。
							httpserver.FailCode(c, http.StatusConflict, idempotencyConflictCode,
								fmt.Sprintf("%s %q was already used by a different run_spec "+
									"(rejected by orchestration); not submitting it a second time",
									idempotencyKeyHeader, idemKey))
							return nil
						}
						logger.Error().Err(submitErr).Msg("Failed to submit run to orchestration")
						httpserver.FailCause(c, http.StatusBadGateway, "failed to submit run", submitErr)
						return nil
					}
					// queued 是「排队中」的可读标记：编排侧在 worker 领取前把作业记为
					// pending。默认栈不含 worker（要另开 --profile orchestration-worker），
					// 没有它时作业会一直停在 pending —— 这个字段让调用方一眼分出
					// 「已排队、等 worker」与「已被领取、在跑」，而不是把 pending 误读成失败。
					//
					// idempotent_replay 是「这次不是新跑、是上次的结论」的唯一标记：
					// 内存重放与编排侧重放都置 true，两个读面（body + 响应头）同源。
					accepted := asyncSubmitAccepted{
						JobID:                    submitted.JobID,
						Status:                   submitted.Status,
						Queued:                   submitted.Status == "pending",
						IdempotentReplay:         submitted.IdempotentReplay,
						LockedParamsVerification: persistence.LockedParamsUnverifiable,
					}
					body, marshalErr := json.Marshal(accepted)
					if marshalErr != nil {
						httpserver.FailCause(c, http.StatusInternalServerError, "failed to encode response", marshalErr)
						return nil
					}
					return &idempotencyOutcome{
						status: http.StatusAccepted,
						runID:  accepted.JobID,
						render: func(replay bool) []byte {
							if !replay || accepted.IdempotentReplay {
								return body
							}
							accepted.IdempotentReplay = true
							replayed, reErr := json.Marshal(accepted)
							if reErr != nil {
								return body
							}
							return replayed
						},
					}
				})
				return
			}

			// legacy 同步信封保留一个兼容周期（CORE-BACKTEST-REQUEST-UNION）。
			// 标注只走响应头，body 逐字节不变 —— 已有调用方按 body 校验，
			// 这里不能为了「提醒」改坏它们。
			c.Header("Deprecation", "true")
			c.Header("Warning", `299 - "legacy sync envelope is deprecated; pass mode=async with strategy_id+universe for job runs"`)

			var env backtestRequestEnvelope
			if json.Unmarshal(bodyBytes, &env) == nil && env.Strategy != "" {
				req := env.BacktestRequest
				// D7（市场热转换）：market 字段在**路由之前**解析成内核名，
				// 写进既有的 kernel 字段。未登记市场 → 400 点名（含已登记
				// 集合），**零静默回退** —— 回退的代价不是报错，而是一份用
				// 错内核算出来的、看起来完全正常的回执（FR-1.3）。
				// 未指定 market 的请求原样透传（存量行为不变）。
				target, routeErr := contracts.ResolveRunTarget(marketRouter, env.Market, req.Kernel)
				if routeErr != nil {
					httpserver.Fail(c, http.StatusBadRequest, routeErr.Error())
					return
				}
				req.Kernel = target
				// K9（RunSpec fail-closed）：engine_params 未知名拒绝而非忽略，
				// 校验口径在 contracts.ValidateRunSpec（唯一实现）。
				if err := req.ValidateRunSpec(); err != nil {
					httpserver.Fail(c, http.StatusBadRequest, err.Error())
					return
				}
				// AD-3 / AD-4：initial_capital 必填、risk_free_rate 三态
				//（显式 0 = 0%，负 / ≥1 / NaN 拒）。判据只在契约里，本层不重写。
				// 放在 RunSpec 形状校验之后：未知参数这类「请求本身长错了」的
				// 错误优先于「本金没写」，与迁移前的错误优先级一致。
				if err := req.Validate(); err != nil {
					httpserver.Fail(c, http.StatusBadRequest, err.Error())
					return
				}
				// K10：经 EngineRegistry 按 RunSpec.kernel 路由执行器。未注册
				// 内核 fail-closed —— 400 且 message 点名内核名（含已注册集合），
				// **零静默回退**（FR-1.3）：调用方必须知道自己点名的内核没跑，
				// 而不是拿到一份默认内核偷偷算出来的结果。解析发生在任何执行
				// 与落库之前，被拒时响应与库内都不会有 go 产物。
				runner, err := engineRegistry.Resolve(req.EffectiveKernel())
				if err != nil {
					httpserver.Fail(c, http.StatusBadRequest, err.Error())
					return
				}
				// V3A-03 / R2-2、V3A-05 / R2-3：run 身份（定义 + 研究协议）在
				// **任何执行与幂等键计算之前**校验。内核不支持带身份执行时拒绝，
				// 而不是把身份静默丢掉 ——「绑了但被吞」在 provenance 里与「没绑」
				// 无法区分，审计上不可接受。
				runIdentity := backtest.RunIdentity{
					DefinitionHash: strings.TrimSpace(env.DefinitionHash),
					ProtocolHash:   strings.TrimSpace(env.ProtocolHash),
					UniverseRef:    strings.TrimSpace(env.UniverseRef),
					LabelRef:       strings.TrimSpace(env.LabelRef),
				}
				if idErr := backtest.ValidateRunIdentity(runIdentity); idErr != nil {
					httpserver.Error(c, http.StatusBadRequest, idErr)
					return
				}
				var identityRunner backtest.RunIdentityAware
				if runIdentity.HasIdentity() {
					aware, ok := runner.(backtest.RunIdentityAware)
					if !ok {
						httpserver.Fail(c, http.StatusBadRequest,
							"该内核不支持 run 身份绑定（definition_hash / protocol_hash / universe_ref / label_ref）：请留空，或改用支持的内核")
						return
					}
					identityRunner = aware
				}
				// QT-32 K11：非空 strategy_ref 必须先在资产服务过「promoted +
				// 审批留痕」闸门。空引用（内置策略）不解析、不联网，行为逐字节
				// 不变。闸门拒绝发生在任何执行与落库之前。
				baseCtx := c.Request.Context()
				identity, resolution, gateErr := wiring.CheckStrategyRefResolved(baseCtx, strategyAssetGate, req.StrategyRef)
				if gateErr != nil {
					var ge *wiring.GateError
					if errors.As(gateErr, &ge) {
						httpserver.Fail(c, ge.Status, ge.Message)
					} else {
						httpserver.FailCause(c, http.StatusInternalServerError, "strategy asset gate failed", gateErr)
					}
					return
				}
				if identity != nil {
					logger.Info().
						Str("strategy_id", identity.StrategyID).
						Str("version_hash", identity.VersionHash).
						Str("artifact_hash", identity.ArtifactHash).
						Str("strategy_ref", identity.RefInput).
						Msg("strategy_ref passed the asset promote gate")
					baseCtx = backtest.WithStrategyAssetIdentity(baseCtx, *identity)

					// CORE-AI-GEN-WASM-CARRIER C4：wasm 载体在过闸后取回字节，按
					// **run 作用域**注入（ctx），不写引擎级映射 —— 同一台 Engine
					// 会被并发 run 共享，写引擎等于把 A 的制品给 B 用。
					// 取件失败 ⇒ 原样 502/503，不发生任何执行与落库。
					artifact, fetchErr := strategyAssetGate.FetchWASMArtifact(baseCtx, *identity, resolution)
					if fetchErr != nil {
						var ge *wiring.GateError
						if errors.As(fetchErr, &ge) {
							httpserver.Fail(c, ge.Status, ge.Message)
						} else {
							httpserver.FailCause(c, http.StatusInternalServerError, "strategy artifact fetch failed", fetchErr)
						}
						return
					}
					if artifact != nil {
						// Name 必须等于本次请求的策略名：引擎入口会再校验一次，
						// 名字不符的制品不会被悄悄拿去跑另一个策略。
						artifact.Name = req.Strategy
						baseCtx = backtest.WithWASMArtifact(baseCtx, *artifact)
						logger.Info().
							Str("artifact_hash", identity.ArtifactHash).
							Str("abi_version", resolution.ABIVersion).
							Str("scope", resolution.Scope).
							Str("toolchain", resolution.Toolchain).
							Int("artifact_bytes", len(artifact.Bytes)).
							Msg("wasm artifact fetched and bound to this run")
					}
				}
				// V-40.P2（E-V40-1）：参数锁定闸门。放在**执行之前**（也放在
				// 写截止时间放宽之前）：没锁定 / 锁定但改过的请求连一次撮合都
				// 不该发生 —— 先跑完再判定，等于先造出一份「看着能复现」的产物。
				lockCaliber := newBacktestRunCaliber(req.EffectiveFillTiming(), engine)
				if lockErr := enforceLockedParams(env.LockedParams, lockCaliber); lockErr != nil {
					httpserver.FailCode(c, lockErr.Status, lockErr.Code, lockErr.Message)
					return
				}
				logger.Info().
					Str("fill_timing", lockCaliber.FillTiming).
					Float64("slippage_rate", lockCaliber.SlippageRate).
					Float64("commission_rate", lockCaliber.CommissionRate).
					Msg("backtest params lock verified")

				// 写截止时间必须在**任何等待之前**放宽：同键的重复请求会先等 owner
				// 跑完再重放结论，服务级 60s WriteTimeout 会把等待方截断成 EOF。
				if err := extendWriteDeadline(c.Writer, syncBacktestRunBudget+syncBacktestWriteSlack); err != nil {
					// 不拒绝请求：退回服务级 60s（现状），但把原因留在日志里。
					logger.Warn().Err(err).Msg("failed to extend write deadline for sync backtest; falling back to server WriteTimeout")
				}

				// CORE-V2-V40-BACKTEST-IDEMPOTENCY（同步腿）：口径 = 这次提交的全部
				// 输入（BacktestRequest 每个字段 + locked_params）。同键同口径只跑
				// 一次、只落一次库；同键不同口径 409 并逐项点名。
				caliber, caliberErr := caliberOf(backtestModeSync, req, env.LockedParams)
				if caliberErr != nil {
					httpserver.FailCause(c, http.StatusInternalServerError, "failed to build idempotency caliber", caliberErr)
					return
				}
				// V3A-03 / R2-2、V3A-05 / R2-3：身份进幂等口径 —— 同输入换定义版本
				// 或换研究协议都必须重跑，不能把上一版 / 上一协议的结论重放给这一版。
				caliber["definition_hash"] = runIdentity.DefinitionHash
				caliber["protocol_hash"] = runIdentity.ProtocolHash
				caliber["universe_ref"] = runIdentity.UniverseRef
				caliber["label_ref"] = runIdentity.LabelRef
				idemStore.run(c, idemKey, backtestModeSync, caliber, func() *idempotencyOutcome {
					ctx, cancel := context.WithTimeout(baseCtx, syncBacktestRunBudget)
					defer cancel()
					var result *backtest.BacktestResponse
					if identityRunner != nil {
						result, err = identityRunner.RunBacktestWithIdentity(ctx, req, runIdentity)
					} else {
						result, err = runner.RunBacktest(ctx, req)
					}
					if err != nil {
						// 引擎返回的是**带类别**的错误（pkg/errors），别把它拍平成 500 ——
						// 见 httpserver.StatusForAppError 的注释（AUD-60）。
						// 4xx 走 Error：把原因原样给用户（那本来就是给他看的）；
						// 5xx 走 FailCause：只回静态文案，真实原因只进日志
						// （P1-5 的信息泄露收口 —— DB 报错、连接串、内部路径不能出去）。
						if status := httpserver.StatusForAppError(err); status < http.StatusInternalServerError {
							httpserver.Error(c, status, err)
						} else {
							httpserver.FailCause(c, status, "backtest failed", err)
						}
						return nil
					}
					if saveErr := jobService.SaveSyncResult(c.Request.Context(), result); saveErr != nil {
						logger.Warn().Err(saveErr).Str("backtest_id", result.ID).Msg("Failed to persist backtest result to DB")
					}
					body, marshalErr := json.Marshal(result)
					if marshalErr != nil {
						httpserver.FailCause(c, http.StatusInternalServerError, "failed to encode response", marshalErr)
						return nil
					}
					// 同步 body 是冻结契约（BacktestResponse），不能加
					// `idempotent_replay` 字段；重放标记走 `Idempotent-Replay` 头。
					return &idempotencyOutcome{
						status: http.StatusOK,
						runID:  result.ID,
						render: func(bool) []byte { return body },
					}
				})
				return
			}

			httpserver.Fail(c, http.StatusBadRequest, "invalid request body: must provide strategy+stock_pool (old format) or strategy_id+universe (new format)")
		})

		api.GET("/:id", func(c *gin.Context) {
			jobID := c.Param("id")
			job, err := jobService.GetJob(c.Request.Context(), jobID)
			if err != nil {
				httpserver.Error(c, http.StatusInternalServerError, err)
				return
			}
			if job == nil {
				httpserver.Fail(c, http.StatusNotFound, "job not found")
				return
			}
			c.JSON(http.StatusOK, job)
		})

		// CORE-V2-P2A-A：run 收尾的监控结论读面（regime + drift + 滚动指标）。
		api.GET("/:id/monitor", newBacktestMonitorHandler(engine, jobService.GetJob, time.Now))

		api.GET("/:id/report", func(c *gin.Context) {
			backtestID := c.Param("id")
			// OBS-01（切片 2）：透传引擎内存态里的真实状态（含 "invalid"），
			// 不再硬编码 "completed"。共用 buildResponseFromState 使其与
			// lookupBacktestResponse 口径一致。
			if resp, ok := buildResponseFromState(engine, backtestID); ok {
				c.JSON(http.StatusOK, resp)
				return
			}

			job, err := jobService.GetJob(c.Request.Context(), backtestID)
			if err != nil {
				httpserver.Error(c, http.StatusInternalServerError, err)
				return
			}
			if failRunReadSurface(c, job) {
				return
			}
			var report map[string]any
			if err := json.Unmarshal(job.Result, &report); err != nil {
				httpserver.Fail(c, http.StatusInternalServerError, "failed to parse stored result")
				return
			}
			// B6-3：status 与 result_status 同源（K9 三值）。同步/异步两条写路径
			// 都把结论落在 result_status；迁移前的存量行回落到结果体里的 status。
			// 「跑完但无效」的 status 是 completed + result_status=invalid，不再
			// 被读成 failed、也不再 404。
			status := job.ResultStatus
			if status == "" {
				status, _ = report["status"].(string)
			}
			if status == "" {
				status = backtest.StatusCompleted
			}
			report["status"] = status
			c.JSON(http.StatusOK, report)
		})

		api.GET("/:id/trades", func(c *gin.Context) {
			backtestID := c.Param("id")
			trades, err := engine.GetBacktestTrades(backtestID)
			if err == nil {
				c.JSON(http.StatusOK, gin.H{
					"backtest_id": backtestID,
					"total":       len(trades),
					"trades":      trades,
				})
				return
			}

			job, err := jobService.GetJob(c.Request.Context(), backtestID)
			if err != nil {
				httpserver.Error(c, http.StatusInternalServerError, err)
				return
			}
			if failRunReadSurface(c, job) {
				return
			}
			var stored backtest.BacktestResponse
			if err := json.Unmarshal(job.Result, &stored); err != nil {
				httpserver.Fail(c, http.StatusInternalServerError, "failed to parse stored result")
				return
			}
			resp := gin.H{
				"backtest_id": backtestID,
				"total":       len(stored.Trades),
				"trades":      stored.Trades,
			}
			// 明细按保留期清理后才有该字段：与「从未有过明细」区分开，
			// 避免把策略清理读成数据天生缺失（CORE-RESULT-RETENTION）。
			if job.DetailPurgedAt != nil {
				resp["detail_purged_at"] = job.DetailPurgedAt
			}
			c.JSON(http.StatusOK, resp)
		})

		api.GET("/:id/equity", func(c *gin.Context) {
			backtestID := c.Param("id")
			equity, err := engine.GetBacktestEquity(backtestID)
			if err == nil {
				c.JSON(http.StatusOK, gin.H{
					"backtest_id":  backtestID,
					"total_points": len(equity),
					"equity_curve": equity,
				})
				return
			}

			job, err := jobService.GetJob(c.Request.Context(), backtestID)
			if err != nil {
				httpserver.Error(c, http.StatusInternalServerError, err)
				return
			}
			if failRunReadSurface(c, job) {
				return
			}
			var stored backtest.BacktestResponse
			if err := json.Unmarshal(job.Result, &stored); err != nil {
				httpserver.Fail(c, http.StatusInternalServerError, "failed to parse stored result")
				return
			}
			resp := gin.H{
				"backtest_id":  backtestID,
				"total_points": len(stored.PortfolioValues),
				"equity_curve": stored.PortfolioValues,
			}
			if job.DetailPurgedAt != nil {
				resp["detail_purged_at"] = job.DetailPurgedAt
			}
			c.JSON(http.StatusOK, resp)
		})

		api.GET("/:id/export/:format", func(c *gin.Context) {
			backtestID := c.Param("id")
			format := c.Param("format")
			if format != "html" {
				httpserver.Fail(c, http.StatusBadRequest, "unsupported format, only 'html' is supported (use browser Print → PDF for PDF export)")
				return
			}

			resp, lookupErr := lookupBacktestResponse(c, backtestID, engine, jobService, logger)
			if lookupErr != nil {
				// lookupBacktestResponse already wrote the error response
				return
			}

			opts := reporting.HTMLReportOptions{
				Theme:              c.DefaultQuery("theme", "light"),
				FooterNote:         c.Query("footer"),
				IncludeEquityChart: c.Query("equity") != "0", // default true
				IncludeTrades:      c.Query("trades") != "0", // default true
			}
			body, contentType, err := reporting.RenderHTML(resp, opts)
			if err != nil {
				logger.Error().Err(err).Str("backtest_id", backtestID).Msg("Failed to render HTML report")
				httpserver.Fail(c, http.StatusInternalServerError, "failed to render report")
				return
			}

			filename := fmt.Sprintf("backtest-%s-%s.html", backtestID, time.Now().Format("20060102"))
			c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
			c.Header("X-Backtest-Id", backtestID)
			c.Header("X-Backtest-Strategy", resp.Strategy)
			c.Data(http.StatusOK, contentType, body)
		})

		// P2-2 (ODR-027): multi-strategy comparison endpoint.
		// Query string: ?ids=bt-1,bt-2,bt-3
		// The same in-memory-first / DB-fallback resolver used by
		// `/report` is applied per-ID, so a freshly-completed backtest
		// (still in the Engine's state store) and a historical one
		// (DB only) can be compared on equal footing.
		api.GET("/compare", func(c *gin.Context) {
			rawIDs := c.Query("ids")
			if rawIDs == "" {
				c.JSON(http.StatusBadRequest, gin.H{
					"error": "missing 'ids' query parameter (comma-separated list of 2-8 backtest IDs)",
				})
				return
			}
			ids := strings.Split(rawIDs, ",")
			for i := range ids {
				ids[i] = strings.TrimSpace(ids[i])
			}
			resolver := reporting.NewCompareResolver(engine, jobService, logger)
			report, err := reporting.CompareReports(c.Request.Context(), ids, resolver)
			if err != nil {
				// Min/Max count errors are user-facing (400).
				// Anything else is an internal failure (500).
				if strings.Contains(err.Error(), "at least") || strings.Contains(err.Error(), "at most") || strings.Contains(err.Error(), "distinct") {
					httpserver.Error(c, http.StatusBadRequest, err)
					return
				}
				logger.Error().Err(err).Strs("ids", ids).Msg("Compare failed")
				httpserver.FailCause(c, http.StatusInternalServerError, "compare failed", err)
				return
			}
			// Partial-resolution is not an error — the payload itself
			// carries a `Missing` list so the UI can render the
			// "loaded N of M" banner.
			c.JSON(http.StatusOK, report)
		})
	}

	registerBacktestLegacyRedirects(router)
}

// buildResponseFromState reconstructs the API response for a backtest whose
// state is still resident in the engine's in-memory StateStore.
//
// K9：state→response 的唯一透传点已上提至 Engine.ResponseFromState ——
// 多策略对比（pkg/backtest/reporting）需要同源实现，而 reporting import
// 不了 cmd/analysis。这里保留同名薄包装，调用方与测试的引用不变；语义
// （闸门放行 "invalid"、透传 InvalidReasons）见 Engine.ResponseFromState。
func buildResponseFromState(engine *backtest.Engine, backtestID string) (backtest.BacktestResponse, bool) {
	return engine.ResponseFromState(backtestID)
}

// failRunReadSurface 把「作业存在但还没有结论」从 404 里分出来（裁决 ⑲ / K4）。
//
// 三种情况必须能被调用方区分：
//
//	job == nil                → 404 run_not_found
//	非终态（pending/running/cancelling…）→ 409 run_result_incomplete
//	failed                    → 409 run_result_failed
//	completed（含 result_status=invalid）→ 放行，返回 false
//
// code 与 analytics 既有三态同名（analytics `internal/analysis/errors.go`），
// 不得另造命名。`result_status=invalid` 是**结论**，不是失败，照样 200。
func failRunReadSurface(c *gin.Context, job *backtest.Job) bool {
	if job == nil {
		httpserver.FailCode(c, http.StatusNotFound, "run_not_found", "backtest not found")
		return true
	}
	if job.Status == "failed" || (job.Status == backtest.StatusCompleted && job.ResultStatus == backtest.StatusFailed) {
		httpserver.FailCode(c, http.StatusConflict, "run_result_failed", "backtest run failed; no result is available")
		return true
	}
	if job.Status != backtest.StatusCompleted {
		httpserver.FailCode(c, http.StatusConflict, "run_result_incomplete", "backtest run is not finished yet")
		return true
	}
	return false
}

// errRunReadSurface 是「错误响应已经写过，调用方别再写」的信号。
// export 端点据此提前返回，避免在 404/409 之后又渲染一份 200 的 HTML。
var errRunReadSurface = errors.New("run read surface: response already written")

// lookupBacktestResponse fetches a backtest result by ID, falling back from
// in-memory (Engine) to stored job (JobService) when the in-memory copy
// has been evicted. On error, writes the error response to the gin context
// and returns the error to the caller (which should just `return`).
func lookupBacktestResponse(c *gin.Context, backtestID string, engine *backtest.Engine, jobService *backtest.JobService, logger zerolog.Logger) (backtest.BacktestResponse, error) {
	if resp, ok := buildResponseFromState(engine, backtestID); ok {
		return resp, nil
	}

	job, err := jobService.GetJob(c.Request.Context(), backtestID)
	if err != nil {
		logger.Error().Err(err).Str("backtest_id", backtestID).Msg("Failed to load backtest job")
		httpserver.Error(c, http.StatusInternalServerError, err)
		return backtest.BacktestResponse{}, err
	}
	if failRunReadSurface(c, job) {
		return backtest.BacktestResponse{}, errRunReadSurface
	}
	var stored backtest.BacktestResponse
	if err := json.Unmarshal(job.Result, &stored); err != nil {
		httpserver.Fail(c, http.StatusInternalServerError, "failed to parse stored result")
		return backtest.BacktestResponse{}, err
	}
	if stored.ID == "" {
		stored.ID = backtestID
	}
	// B6-3：status 以持久列的 result_status 为权威（与 report 端点同源）；
	// 迁移前的存量行回落到结果体，结果体也缺时视为 completed。
	if job.ResultStatus != "" {
		stored.Status = job.ResultStatus
	} else if stored.Status == "" {
		stored.Status = backtest.StatusCompleted
	}
	return stored, nil
}

func registerBacktestLegacyRedirects(router *gin.Engine) {
	legacy := router.Group("/backtest")
	{
		legacy.GET("", func(c *gin.Context) {
			c.Request.URL.Path = "/api/backtest"
			router.HandleContext(c)
		})
		legacy.POST("", func(c *gin.Context) {
			c.Request.URL.Path = "/api/backtest"
			router.HandleContext(c)
		})
		legacy.GET("/:id", func(c *gin.Context) {
			c.Request.URL.Path = "/api/backtest/" + c.Param("id")
			router.HandleContext(c)
		})
		legacy.GET("/:id/report", func(c *gin.Context) {
			c.Request.URL.Path = "/api/backtest/" + c.Param("id") + "/report"
			router.HandleContext(c)
		})
		legacy.GET("/:id/trades", func(c *gin.Context) {
			c.Request.URL.Path = "/api/backtest/" + c.Param("id") + "/trades"
			router.HandleContext(c)
		})
		legacy.GET("/:id/equity", func(c *gin.Context) {
			c.Request.URL.Path = "/api/backtest/" + c.Param("id") + "/equity"
			router.HandleContext(c)
		})
	}
}
