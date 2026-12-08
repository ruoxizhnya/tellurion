package main

// handlers_paper.go —— POST /api/paper/run-day（V3 M2 T8 的日循环本体）。
//
// 对端 wire 冻结（`tellurion-orchestration:docs/api-schema.md` §13）：
//
//	POST /api/paper/run-day
//	body {"spec": {…contracts forwardpaper.Spec 原文…}, "trading_day": "YYYY-MM-DD"}
//	200 响应 = contracts RunRecord 字段 + "metrics" 对象（停止条件的唯一输入）
//
// 编排侧的映射纪律（T7）：本服务 5xx ⇒ forward_paper_runner_unavailable(503)、
// 4xx/解析失败 ⇒ forward_paper_runner_rejected(502)，均不落行。
//
// ─── v1 执行语义（诚实、有界）────────────────────────────────────────
//
// 1. 组合来源：spec.baseline_ref 必须是 `core://runs/{run_id}`，且该 run 在
//    run.backtest_results 中存在且 result_status='completed'（否则 409
//    baseline_run_not_completed）。组合 = 该 run 结果的**期末持仓**：从结果
//    载荷的 trades 逐 symbol 净量（long filled − short filled）汇总得出，
//    只保留净多头（v1 无做空、无调仓 ⇒ filled=0、decision_id/run_id 空）。
//    结果载荷只有持仓净量这一张 per-symbol 面（PortfolioValues.Positions 是
//    聚合市值、分析产物只有权重），这是 v1 能拿到的最诚实口径，边界登记在
//    docs/SPEC.md。
// 2. 当日推进：对持仓每个 symbol 取 trading_day 当日 bar（marketdata.Router
//    既有读入口，本单不新增直读表）。bar 缺失计入 metrics.data_gap_days
//    （当日缺口按 1 计，per-run 累计由编排侧合并 —— core 只报当日值）；
//    全部 bar 可得 ⇒ 用收盘价 mark-to-market：equity = Σ 净持仓量 × 当日收盘。
//    部分 bar 缺失 ⇒ 权益不动（全部或没有，缺一根就重估 = 伪造精度）。
// 3. 三态诚实：当日行情全缺 ⇒ 照常 200，metrics.data_gap_days = len(positions)，
//    error_code=""、state="running" 不变 —— 缺口由编排侧停止条件判；
//    bar 表不可用（DB 错误）⇒ 503 paper_store_unavailable。
// 4. metrics（当日值）：max_drawdown（基于 quant.paper_equity 历史权益的累计
//    回撤，峰值存状态信封 peak_equity）、data_gap_days（当日缺失 bar 数）、
//    initial_equity（baseline 期末权益，首次推进的种子）。tracking_error /
//    cost_drift **不返回**（v1 缺测；编排侧如实不触发）。
// 5. 按日幂等：last_day == trading_day ⇒ 读回既有状态（不重复推进）；
//    trading_day 早于 last_day ⇒ 409 paper_day_out_of_order；更晚 ⇒ 推进。
//
// ─── v1 明确不做（缺测就是缺测，不冒充）──────────────────────────────
//
// 无成交、无调仓、无现金腿（权益 = 持仓市值；与 baseline 期末权益的差额
// 只进种子与峰值口径）、不评 tracking_error / cost_drift。真栈行情端到端 =
// T9；调仓 / 成交 / 对照口径 = M3+。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/forwardpaper"

	"tellurion/pkg/auth"
	coremodel "tellurion/pkg/model"
	"tellurion/pkg/storage"
)

// dateLayout 是 trading_day 的日期口径（YYYY-MM-DD，与 contracts 一致）。
const dateLayout = "2006-01-02"

// baselineRefPrefix 是 core 仓 baseline 引用的唯一合法形态。
const baselineRefPrefix = "core://runs/"

// 错误码闭集（对端 4xx ⇒ forward_paper_runner_rejected、5xx ⇒ unavailable）。
const (
	codeInvalidParams          = "invalid_params"             // 400：body / spec 形状 / 日期
	codeSpecHashMismatch       = "spec_hash_mismatch"         // 400：spec_hash 复算不符
	codeBaselineNotCompleted   = "baseline_run_not_completed" // 409：run 缺席 / 未完成
	codeBaselineResultUnusable = "baseline_result_unusable"   // 409：completed 但期末持仓/权益推不出来
	codePaperDayOutOfOrder     = "paper_day_out_of_order"     // 409：trading_day 早于 last_day
	codePaperStoreUnavailable  = "paper_store_unavailable"    // 503：存储 / 行情表不可用（DB 错误）
	// codeModelUnavailable 是「模型路径不可交付」：回退策略要求拒绝 / 版本锚缺失 /
	// 推理输入无法从持仓派生（V3 M4 T4，设计 D-5）。503 而不是 4xx：这一天的输入本身
	// 成立，缺的是模型路径的可交付性 —— 与「行情表不可用」同一类环境状态。
	codeModelUnavailable = "paper_model_unavailable"
)

// BaselineReader 是 baseline 结论面的最小读口（生产 = *storage.PostgresStore，
// 直读 run.backtest_results —— 它本来就是 core 的结论面）。
type BaselineReader interface {
	GetBacktestResult(ctx context.Context, runID string) (*storage.BacktestResultRecord, error)
}

// EquityStore 是权益状态面的最小读写口（生产 = *storage.PostgresStore，
// quant.paper_equity）。
type EquityStore interface {
	LoadPaperEquity(ctx context.Context, paperID string) (*storage.PaperEquityState, error)
	SavePaperEquity(ctx context.Context, st *storage.PaperEquityState) (*storage.PaperEquityState, error)
}

// BarSource 是行情读取的最小面（生产 = *marketdata.Router 的 Bars ——
// pkg/marketdata 既有读入口；本单不新增直读表）。
type BarSource interface {
	Bars(ctx context.Context, freq market.Frequency, symbol string, start, end time.Time) ([]market.OHLCV, error)
}

// ModelDecider 是模型推理的最小面（生产 = `*model.Host`，V3 M4 T4）。
//
// 只收窄到 Decide：日循环不需要知道回退策略怎么配、基线怎么算、制品怎么校验。
// nil = 本部署未接模型（M4 T4 只落宿主骨架，族内推理由闸门选族后另单落地）。
type ModelDecider interface {
	Decide(ctx context.Context, in coremodel.Input) (coremodel.Decision, error)
}

// RunnerDeps 是 handler 的依赖面（全部窄接口，测试用替身逐字实现）。
type RunnerDeps struct {
	Baseline BaselineReader
	Equity   EquityStore
	Bars     BarSource
	// Provenance / Activity 是再验证观测面的两个**只读**取数口（见 revalidation.go）；
	// nil = 未接线 ⇒ 对应用户看到的结论是 unavailable + reason，不是 not_fired。
	Provenance ProvenanceSource
	Activity   ActivitySource
	// Model 是可选模型推理端口（V3 M4 T4）：nil = 未接线，日循环行为与接线前逐字节一致。
	Model  ModelDecider
	Logger zerolog.Logger
}

// runDayRequest 是 wire 的 body 形状。
type runDayRequest struct {
	Spec       forwardpaper.Spec `json:"spec"`
	TradingDay string            `json:"trading_day"`
}

// runDayMetrics 是停止条件的唯一输入（当日值）。
type runDayMetrics struct {
	MaxDrawdown   float64 `json:"max_drawdown"`
	DataGapDays   int     `json:"data_gap_days"`
	InitialEquity float64 `json:"initial_equity"`
}

// runDayResponse = contracts RunRecord 字段 + metrics。
type runDayResponse struct {
	PaperID      string             `json:"paper_id"`
	TradingDay   string             `json:"trading_day"`
	State        forwardpaper.State `json:"state"`
	RunID        string             `json:"run_id"`
	DecisionID   string             `json:"decision_id"`
	Filled       int                `json:"filled"`
	ErrorCode    string             `json:"error_code,omitempty"`
	ErrorMessage string             `json:"error_message,omitempty"`
	Metrics      runDayMetrics      `json:"metrics"`
}

// registerPaperRoutes 挂载 /api/paper 下的三个端点（service 角色闸门，与
// orchestration 的服务间凭证姿态一致）：
//   - `POST /run-day` —— 日循环（写面，唯一写 `quant.paper_equity` 的入口）；
//   - `POST /actual-vs-expected` —— 五维实际 vs 预期（**只读**面，见 monitor.go）；
//   - `POST /revalidation-sources` —— 再验证八类可观测源（**只读**面，见 revalidation.go）。
func registerPaperRoutes(router *gin.Engine, authSvc *auth.Service, deps *RunnerDeps) {
	api := router.Group("/api/paper")
	api.Use(authSvc.Middleware())
	api.Use(authSvc.RequireRole(auth.RoleService, auth.RoleAdmin, auth.RoleTrader))
	api.POST("/run-day", func(c *gin.Context) {
		handleRunDay(c, deps)
	})
	api.POST("/actual-vs-expected", func(c *gin.Context) {
		handleActualVsExpected(c, deps)
	})
	registerRevalidationRoute(api, deps)
}

// respondError 是统一错误体（编排侧 4xx ⇒ rejected / 5xx ⇒ unavailable 的
// 判别依据就是状态码；error_code 是机器可读原因）。
func respondError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"error_code": code, "error": message})
}

func handleRunDay(c *gin.Context, deps *RunnerDeps) {
	var req runDayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, codeInvalidParams,
			"body 无法解析为 {spec, trading_day}："+err.Error())
		return
	}

	resp, failure := runDay(c.Request.Context(), deps, req.Spec, req.TradingDay)
	if failure != nil {
		respondError(c, failure.Status, failure.Code, failure.Message)
		return
	}
	c.JSON(http.StatusOK, resp)
}

// dayFailure 是「这一天没推进成功」的结构化原因：HTTP 层据此渲染状态码与
// error_code，双跑执行器据此判该链当日是 `failed` 还是 `unavailable`
// （503 = 环境读不到，其余 = 这一天的输入本身不成立）。
type dayFailure struct {
	Status  int
	Code    string
	Message string
}

// checkSpec 是 spec 的入口闸门：`run-day` 与 `actual-vs-expected` 共用同一份校验
// （两份各写一遍，篡改指纹的专属错误码就会在两条路径上分叉）。
func checkSpec(spec forwardpaper.Spec) *dayFailure {
	// spec_hash 复算先行：篡改指纹必须得到专属错误码（破坏验证③的对端），
	// 不能淹没在 invalid_params 里。
	computed, err := spec.ComputeSpecHash()
	if err != nil {
		return &dayFailure{http.StatusBadRequest, codeInvalidParams,
			"spec_hash 无法复算（spec 内容不可编码）：" + err.Error()}
	}
	if spec.SpecHash != computed {
		return &dayFailure{http.StatusBadRequest, codeSpecHashMismatch,
			"spec_hash 与复算值不符（调用方传值 = " + spec.SpecHash + "，复算 = " + computed +
				"）—— 预注册指纹必须由内容派生，篡改即拒"}
	}
	// 契约校验（形状 / 停止条件闭集 / 指纹一致性 —— Validate 内部也会复算一遍，
	// 这里显式先比是为了给篡改发专属码）。
	if err := spec.Validate(); err != nil {
		return &dayFailure{http.StatusBadRequest, codeInvalidParams,
			"spec 未通过契约校验：" + err.Error()}
	}
	return nil
}

// runDay 推进一条 Paper 链的一天 —— **HTTP 处理与双跑执行器共用这同一条代码路径**
// （V3 M3a T3：双跑不得复制执行算法，只许换调用方）。
//
// 语义与 T8 逐字一致（见文件头）：spec_hash 复算先行 → 契约校验 → baseline 结论面
// → 权益状态幂等 / 乱序 / 推进 → 当日 mark-to-market → 落状态。
func runDay(ctx context.Context, deps *RunnerDeps, spec forwardpaper.Spec, tradingDayRaw string) (runDayResponse, *dayFailure) {
	if failure := checkSpec(spec); failure != nil {
		return runDayResponse{}, failure
	}

	tradingDay, err := time.Parse(dateLayout, tradingDayRaw)
	if err != nil || tradingDayRaw != tradingDay.Format(dateLayout) {
		return runDayResponse{}, &dayFailure{http.StatusBadRequest, codeInvalidParams,
			"trading_day=" + tradingDayRaw + " 必须是规范写法的 YYYY-MM-DD 日期"}
	}

	runID, ok := strings.CutPrefix(spec.BaselineRef, baselineRefPrefix)
	if !ok || strings.TrimSpace(runID) == "" {
		return runDayResponse{}, &dayFailure{http.StatusBadRequest, codeInvalidParams,
			"baseline_ref=" + spec.BaselineRef + " 必须是 core://runs/{run_id}（v1 组合只来自 core 结论面的期末持仓）"}
	}

	// baseline 结论面：run 缺席 / 未完成 ⇒ 409（环境缺数据 ≠ 策略失败，也不
	// 静默当空仓跑 —— 没有基线的 FP 无从比较，fail-closed）。
	baseline, err := deps.Baseline.GetBacktestResult(ctx, runID)
	if err != nil {
		if errors.Is(err, storage.ErrBacktestResultNotFound) {
			return runDayResponse{}, &dayFailure{http.StatusConflict, codeBaselineNotCompleted,
				"baseline_ref 指向的 run " + runID + " 在 run.backtest_results 中不存在"}
		}
		deps.Logger.Error().Err(err).Str("run_id", runID).Msg("run-day: 读 baseline 结论失败")
		return runDayResponse{}, &dayFailure{http.StatusServiceUnavailable, codePaperStoreUnavailable,
			"读 run.backtest_results 失败：" + err.Error()}
	}
	if baseline.ResultStatus != "completed" {
		return runDayResponse{}, &dayFailure{http.StatusConflict, codeBaselineNotCompleted,
			"baseline run " + runID + " 的 result_status=" + baseline.ResultStatus + "（要求 completed）"}
	}
	positions, initialEquity, err := deriveBaselineHoldings(baseline.Result)
	if err != nil {
		return runDayResponse{}, &dayFailure{http.StatusConflict, codeBaselineResultUnusable,
			"baseline run " + runID + " 的结果载荷推不出期末持仓/权益：" + err.Error()}
	}

	// 权益状态：幂等 / 乱序 / 推进。
	state, err := deps.Equity.LoadPaperEquity(ctx, spec.PaperID)
	if err != nil {
		if !errors.Is(err, storage.ErrPaperEquityNotFound) {
			deps.Logger.Error().Err(err).Str("paper_id", spec.PaperID).Msg("run-day: 读权益状态失败")
			return runDayResponse{}, &dayFailure{http.StatusServiceUnavailable, codePaperStoreUnavailable,
				"读 quant.paper_equity 失败：" + err.Error()}
		}
		// 首次推进：种子权益 = baseline 期末权益，持仓 = 期末持仓快照。
		state = &storage.PaperEquityState{
			PaperID:       spec.PaperID,
			Equity:        initialEquity,
			Positions:     positions,
			PeakEquity:    initialEquity,
			InitialEquity: initialEquity,
			LastDay:       "",
		}
	}

	switch {
	case state.LastDay == tradingDayRaw:
		// 同日幂等：读回既有状态，不重复推进（同日重推两次权益翻倍 = 破坏验证①的红）。
		return stateResponse(state, state.LastGapDays), nil
	case state.LastDay != "" && tradingDay.Format(dateLayout) < state.LastDay:
		return runDayResponse{}, &dayFailure{http.StatusConflict, codePaperDayOutOfOrder,
			"trading_day=" + tradingDayRaw + " 早于已推进的 last_day=" + state.LastDay +
				"（按日幂等只认同日，回退拒绝）"}
	}

	// V3 M4 T4：模型路径在本日推进前定论。未接线（deps.Model == nil）时是 no-op；
	// 回退（模型不可用 / 推理失败 / 超差）⇒ 照常按确定性基线推进；拒绝 / 版本锚缺失
	// ⇒ 503，且**这一天的状态一行都没写**（门在 markToMarket / SavePaperEquity 之前）。
	if failure := applyModelDecision(ctx, deps, spec.PaperID, state, tradingDay); failure != nil {
		return runDayResponse{}, failure
	}

	gapDays, err := markToMarket(ctx, deps.Bars, state, tradingDay)
	if err != nil {
		deps.Logger.Error().Err(err).Str("paper_id", spec.PaperID).Msg("run-day: 行情表不可用")
		return runDayResponse{}, &dayFailure{http.StatusServiceUnavailable, codePaperStoreUnavailable,
			"读当日 bar 失败（行情表不可用，与「当日缺口」是两件事）：" + err.Error()}
	}
	state.LastGapDays = gapDays
	state.LastDay = tradingDayRaw

	saved, err := deps.Equity.SavePaperEquity(ctx, state)
	if err != nil {
		if errors.Is(err, storage.ErrPaperEquityStale) {
			// 并发写者已推进到同一日或更晚：按幂等口径读回（诚实重报既有态）。
			deps.Logger.Warn().Str("paper_id", spec.PaperID).Msg("run-day: 状态已被并发推进，读回既有态")
			latest, loadErr := deps.Equity.LoadPaperEquity(ctx, spec.PaperID)
			if loadErr != nil {
				return runDayResponse{}, &dayFailure{http.StatusServiceUnavailable, codePaperStoreUnavailable,
					"读回 quant.paper_equity 失败：" + loadErr.Error()}
			}
			return stateResponse(latest, latest.LastGapDays), nil
		}
		deps.Logger.Error().Err(err).Str("paper_id", spec.PaperID).Msg("run-day: 写权益状态失败")
		return runDayResponse{}, &dayFailure{http.StatusServiceUnavailable, codePaperStoreUnavailable,
			"写 quant.paper_equity 失败：" + err.Error()}
	}
	return stateResponse(saved, gapDays), nil
}

// stateResponse 渲染 200 响应体：RunRecord 字段 + metrics（当日值）。v1 无成交：
// state 恒 running、filled=0、run_id/decision_id 空、error_code 空 —— 缺口日
// 也照常 200（三态诚实：缺口由编排侧停止条件判）。
func stateResponse(st *storage.PaperEquityState, gapDays int) runDayResponse {
	return runDayResponse{
		PaperID:    st.PaperID,
		TradingDay: st.LastDay,
		State:      forwardpaper.StateRunning,
		Metrics: runDayMetrics{
			MaxDrawdown:   maxDrawdownOf(st),
			DataGapDays:   gapDays,
			InitialEquity: st.InitialEquity,
		},
	}
}

// maxDrawdownOf 计算累计回撤（分母 = 历史峰值，含种子权益）。峰值缺失或为零
// 时返回 0（没有峰值就没有回撤可言，不伪造数值）。
func maxDrawdownOf(st *storage.PaperEquityState) float64 {
	if st.PeakEquity <= 0 {
		return 0
	}
	dd := (st.PeakEquity - st.Equity) / st.PeakEquity
	if dd < 0 {
		return 0
	}
	return dd
}

// markToMarket 对当前持仓按 trading_day 收盘价重估。
//
// 全部或没有：任一 symbol 缺当日 bar ⇒ 权益不动（只计缺口）；全部可得 ⇒
// equity = Σ 净持仓量 × 当日收盘，峰值 = max(峰值, 新权益)。空持仓（baseline
// 期末已无净多头）没有可估的东西：权益保持、缺口为 0。
//
// 返回当日缺口数（缺失 bar 的 symbol 数）。DB 错误以 error 返回（⇒ 503），
// 「没有这一天的 bar」不是错误（⇒ 缺口）。
func markToMarket(ctx context.Context, bars BarSource, state *storage.PaperEquityState, tradingDay time.Time) (int, error) {
	if len(state.Positions) == 0 {
		return 0, nil
	}
	symbols := make([]string, 0, len(state.Positions))
	for sym := range state.Positions {
		symbols = append(symbols, sym)
	}
	sort.Strings(symbols) // 确定性：估值顺序不随 map 迭代漂移

	var (
		equity  float64
		gapDays int
	)
	for _, sym := range symbols {
		rows, err := bars.Bars(ctx, market.Freq1d, sym, tradingDay, tradingDay)
		if err != nil {
			return 0, err // DB / 上游错误：调用方 ⇒ 503 paper_store_unavailable
		}
		if len(rows) == 0 {
			gapDays++
			continue
		}
		equity += state.Positions[sym] * rows[len(rows)-1].Close
	}
	if gapDays == 0 {
		state.Equity = equity
		if equity > state.PeakEquity {
			state.PeakEquity = equity
		}
	}
	return gapDays, nil
}

// deriveBaselineHoldings 从 baseline run 的结果载荷推期末持仓与期末权益。
//
//   - 期末权益 = portfolio_values 最后一行（按日期序）的 total_value；
//   - 期末持仓 = trades 逐 symbol 净量（long filled − short filled），只保留
//     净多头（v1 无做空；净空头/零净量的 symbol 丢弃并在日志可见的返回值里
//     不出现 —— v1 边界，登记在 docs/SPEC.md）。
//
// 载荷既无 portfolio_values 也无 trades 的 completed run 推不出任何东西
// ⇒ 错误（调用方 ⇒ 409 baseline_result_unusable）。
func deriveBaselineHoldings(result json.RawMessage) (map[string]float64, float64, error) {
	if len(result) == 0 {
		return nil, 0, errors.New("结果载荷为空")
	}
	var resp contracts.BacktestResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, 0, errors.New("结果载荷无法解析为 BacktestResponse：" + err.Error())
	}
	// 期末权益 = portfolio_values 里日期最晚一行的 total_value（缺序列 = 推不出）。
	var (
		finalEquity float64
		latest      time.Time
	)
	for _, pv := range resp.PortfolioValues {
		if pv.Date.After(latest) {
			latest = pv.Date
			finalEquity = pv.TotalValue
		}
	}
	positions := netLongPositions(resp.Trades)
	if len(resp.PortfolioValues) == 0 {
		// completed 却没有逐日权益序列：种子权益（baseline 期末权益）推不出来，
		// 不拿 0 冒充（fail-closed）。
		return nil, 0, errors.New("载荷里没有 portfolio_values，期末权益推不出（种子权益必须有 baseline 口径）")
	}
	if len(positions) == 0 {
		// baseline 期末已无净多头：合法（全部清仓），v1 组合为空、权益恒定。
		return map[string]float64{}, finalEquity, nil
	}
	return positions, finalEquity, nil
}

// netLongPositions 把成交明细收敛成「逐 symbol 净多头持仓量」。
//
// 规则：净量 = long filled − short filled，只保留净多头（> 1e-9；v1 无做空）。
// 同一份规则被 run-day 的组合推导（`deriveBaselineHoldings`）与五维预期侧的暴露计数
// （`expectedSide`）共用 —— 两处各写一遍，暴露数与实际持仓就会悄悄分叉。
func netLongPositions(trades []domain.Trade) map[string]float64 {
	net := make(map[string]float64)
	for _, tr := range trades {
		qty := tr.FilledQty
		if tr.Direction == domain.DirectionShort {
			qty = -qty
		}
		net[tr.Symbol] += qty
	}
	for sym, qty := range net {
		if qty > 1e-9 {
			continue
		}
		delete(net, sym) // 零净量 / 净空头：v1 不保留
	}
	return net
}
