package main

// monitor.go —— POST /api/paper/actual-vs-expected（V3 M3b T8 的**只读**端点）。
//
// 设计：`tellurion-docs:docs/design/v3-0-m3-implementation-design.md` §4.2 / §6 / §9.2 T8；
// 裁决 D-4（actual = paper 执行账，expected = ForwardPaper spec / 基线；五维由 core 算，
// 缺输入 `unavailable` 不折 0；TCA / 归因归 analytics T9）。
//
// ─── wire ───────────────────────────────────────────────────────────
//
//	POST /api/paper/actual-vs-expected
//	body {"spec": {…contracts forwardpaper.Spec 原文…}, "tolerance": {…contracts dualrun.Tolerance…},
//	      "period_start": "YYYY-MM-DD", "period_end": "YYYY-MM-DD"}
//	200  = contracts monitor.ActualVsExpected（五维 + coverage + unresolved + 两个派生指纹）
//
// **只读语义**：本端点不落任何表、不调 `SavePaperEquity`、不推进日循环、不跑 `runDay`。
// 它只读 `quant.paper_equity`（实际侧）与 `run.backtest_results`（预期侧），把两侧拼成
// `backtest.BuildActualVsExpected` 的显式输入。写面仍只有 `/api/paper/run-day`。
//
// ─── 两侧取数口径（v1，诚实、有界）──────────────────────────────────
//
// actual（paper 执行账，`quant.paper_equity` 一行 = 最新态）：
//
//	returns/equity_ratio      当前权益 / 种子权益（initial_equity，= baseline 期末权益）
//	exposure/position_count   持仓票数（positions 的 symbol 数）
//	fills/fill_count          0 —— **v1 buy-and-hold 不调仓，成交确为 0**；这是事实不是
//	                          「缺成交折 0」：如果权益状态本身读不到，本维是 `unavailable`
//	                          而不是 0（破坏验证 M1 的对端）
//	risk/max_drawdown         (peak_equity − equity) / peak_equity；峰值 ≤ 0 ⇒ 该指标缺
//	                          （没有峰值就没有回撤口径）
//	stability/data_gap_days   last_gap_days（最近一次推进日的缺失 bar 数）
//
// expected（基线 run 的结论载荷，`run.backtest_results` 一行）：
//
//	returns/equity_ratio      期内期末 / 期初总权益（portfolio_values 两端；< 2 行 ⇒ 缺）
//	exposure/position_count   trades 逐 symbol 净多头计数（与 run-day 的期末持仓同一条净量规则）
//	fills/fill_count          trades 条数
//	risk/max_drawdown         portfolio_values 的峰谷最大回撤（< 2 行 ⇒ 缺）
//	stability/data_gap_days   结果 `invalid_reasons` 里**没有** `data_gap_skipped` ⇒ 0
//	                          （引擎跳天会写这个 Code，所以 0 是「这份结果没有登记缺口跳过」
//	                          这一登记事实）；带该 Code ⇒ 条数没被记录 ⇒ 该指标缺
//
// 两侧的周期口径不同（实际侧 = paper 从种子权益到最新权益，预期侧 = 基线 run 自己的窗口）：
// 这是 forward paper 的固有形状（paper 从基线的期末开始往前跑），不是把窗口对齐的近似。
//
// ─── 三态与错误码 ───────────────────────────────────────────────────
//
// 基线缺失 / 未完成 / 明细已清理 / paper 尚未推进 ⇒ 对应侧的取数结果是「读不到」，
// 该侧五维全部 `unavailable` + reason（**不得**当成「实际=预期」）。库/行情读失败才是
// 503 `paper_store_unavailable`（与 run-day 同一先例）；基线载荷解析不了 ⇒ 409
// `baseline_result_unusable`（completed 却推不出指标，是结果坏了，不是「还没数据」）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ruoxizhnya/tellurion-contracts/canonical"
	"github.com/ruoxizhnya/tellurion-contracts/domain"
	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/forwardpaper"
	cmonitor "github.com/ruoxizhnya/tellurion-contracts/monitor"

	"tellurion/pkg/backtest"
	"tellurion/pkg/storage"
)

// v1 五维映射里本服务能算的指标名（与 docs/SPEC.md 的表逐项对应；容差表点名别的指标
// ⇒ 该维 `unavailable`，不替上游发明阈值）。
const (
	metricEquityRatio   = "equity_ratio"
	metricPositionCount = "position_count"
	metricFillCount     = "fill_count"
	metricMaxDrawdown   = "max_drawdown"
	metricDataGapDays   = "data_gap_days"
)

// 两侧坐标指纹的域标签（core 自有对象；与 `monitor` 包的
// `tellurion.monitor.actual_expected{,_id}/v1` 一样走 `sha256(tag + "\n" + canonical)`，
// 只是看的是「这一侧的取数信封」而不是快照本身）。设计 §5 的表只列了快照两个标签，
// 这两个侧信封标签在 SPEC 的 T8 节登记。
const (
	paperEquityStateDomain = "tellurion.monitor.paper_equity_state/v1"
	baselineResultDomain   = "tellurion.monitor.baseline_result/v1"
	baselinePayloadDomain  = "tellurion.monitor.baseline_result_payload/v1"
)

// codeInternalError 是「输入形状都对、但快照构造不出来」的服务端错误（数据损坏：
// 非有限权益等）。它与 4xx（请求本身不成立）和 503（读不到）都不同。
const codeInternalError = "internal_error"

// actualVsExpectedRequest 是 wire 的 body 形状。
type actualVsExpectedRequest struct {
	Spec        forwardpaper.Spec  `json:"spec"`
	Tolerance   cdualrun.Tolerance `json:"tolerance"`
	PeriodStart string             `json:"period_start"`
	PeriodEnd   string             `json:"period_end"`
}

// sideValues 是一侧五维的取数结果（nil = 该指标没有产出，不是 0）。
type sideValues struct {
	side      backtest.ObservedSide
	returns   *float64
	exposure  *float64
	fills     *float64
	risk      *float64
	stability *float64
}

// handleActualVsExpected 是只读端点的 HTTP 入口（鉴权照 `registerPaperRoutes` 的既有姿态）。
func handleActualVsExpected(c *gin.Context, deps *RunnerDeps) {
	var req actualVsExpectedRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, codeInvalidParams,
			"body 无法解析为 {spec, tolerance, period_start, period_end}："+err.Error())
		return
	}
	snapshot, failure := actualVsExpected(c.Request.Context(), deps, req)
	if failure != nil {
		respondError(c, failure.Status, failure.Code, failure.Message)
		return
	}
	c.JSON(http.StatusOK, snapshot)
}

// actualVsExpected 装配五维快照：请求校验 → 两侧取数 → 成对计算 → 契约 Validate。
func actualVsExpected(ctx context.Context, deps *RunnerDeps, req actualVsExpectedRequest) (cmonitor.ActualVsExpected, *dayFailure) {
	if failure := checkSpec(req.Spec); failure != nil {
		return cmonitor.ActualVsExpected{}, failure
	}
	if err := req.Tolerance.Validate(); err != nil {
		return cmonitor.ActualVsExpected{}, &dayFailure{http.StatusBadRequest, codeInvalidParams,
			"tolerance 未通过契约校验：" + err.Error()}
	}
	start, end, failure := parsePeriod(req.PeriodStart, req.PeriodEnd)
	if failure != nil {
		return cmonitor.ActualVsExpected{}, failure
	}
	runID, ok := strings.CutPrefix(req.Spec.BaselineRef, baselineRefPrefix)
	if !ok || strings.TrimSpace(runID) == "" {
		return cmonitor.ActualVsExpected{}, &dayFailure{http.StatusBadRequest, codeInvalidParams,
			"baseline_ref=" + req.Spec.BaselineRef + " 必须是 core://runs/{run_id}（预期侧只从 core 结论面取数）"}
	}

	actual, failure := actualSide(ctx, deps, req.Spec.PaperID, start, end)
	if failure != nil {
		return cmonitor.ActualVsExpected{}, failure
	}
	expected, failure := expectedSide(ctx, deps, runID)
	if failure != nil {
		return cmonitor.ActualVsExpected{}, failure
	}

	snapshot, err := backtest.BuildActualVsExpected(backtest.ActualVsExpectedInput{
		DefinitionHash: req.Spec.DefinitionHash,
		PeriodStart:    req.PeriodStart,
		PeriodEnd:      req.PeriodEnd,
		Tolerance:      req.Tolerance,
		Dimensions:     mergeSides(actual, expected),
	})
	if err != nil {
		deps.Logger.Error().Err(err).Str("paper_id", req.Spec.PaperID).Msg("actual-vs-expected: 快照构造失败")
		return cmonitor.ActualVsExpected{}, &dayFailure{http.StatusInternalServerError, codeInternalError,
			"五维快照构造失败：" + err.Error()}
	}
	return snapshot, nil
}

// parsePeriod 解析监控周期（闭区间；规范写法的 YYYY-MM-DD）。
func parsePeriod(startRaw, endRaw string) (string, string, *dayFailure) {
	start, err := time.Parse(dateLayout, startRaw)
	if err != nil || startRaw != start.Format(dateLayout) {
		return "", "", &dayFailure{http.StatusBadRequest, codeInvalidParams,
			"period_start=" + startRaw + " 必须是规范写法的 YYYY-MM-DD 日期"}
	}
	end, err := time.Parse(dateLayout, endRaw)
	if err != nil || endRaw != end.Format(dateLayout) {
		return "", "", &dayFailure{http.StatusBadRequest, codeInvalidParams,
			"period_end=" + endRaw + " 必须是规范写法的 YYYY-MM-DD 日期"}
	}
	if end.Before(start) {
		return "", "", &dayFailure{http.StatusBadRequest, codeInvalidParams,
			"period_end=" + endRaw + " 早于 period_start=" + startRaw}
	}
	return startRaw, endRaw, nil
}

// actualSide 读 paper 的权益状态（**只读**）并映射成五维取值。
//
// 三态：读不到（行不存在 / 没有 last_day / last_day 不在监控周期内）⇒ 五个指标全 nil +
// reason；存储错误 ⇒ 503（「读不到」不得折成「缺数据」继续算）。权益状态里的数值若是
// 非有限值（数据损坏）⇒ 500：那是库里的坏行，不是「这一刻没有值」。
func actualSide(ctx context.Context, deps *RunnerDeps, paperID, periodStart, periodEnd string) (sideValues, *dayFailure) {
	state, err := deps.Equity.LoadPaperEquity(ctx, paperID)
	if err != nil {
		if errors.Is(err, storage.ErrPaperEquityNotFound) {
			return unavailableSide("quant.paper_equity 里没有 paper " + paperID + " 的权益状态（尚未推进任何交易日）"), nil
		}
		deps.Logger.Error().Err(err).Str("paper_id", paperID).Msg("actual-vs-expected: 读权益状态失败")
		return sideValues{}, &dayFailure{http.StatusServiceUnavailable, codePaperStoreUnavailable,
			"读 quant.paper_equity 失败：" + err.Error()}
	}
	if strings.TrimSpace(state.LastDay) == "" {
		return unavailableSide("paper " + paperID + " 的权益状态没有 last_day（还没有推进过任何交易日）"), nil
	}
	if state.LastDay < periodStart || state.LastDay > periodEnd {
		return unavailableSide("paper " + paperID + " 的权益状态停在 " + state.LastDay +
			"，不在监控周期 [" + periodStart + ", " + periodEnd + "] 内（不得拿周期外的权益充当本期实际值）"), nil
	}

	hash, err := paperEquityHash(state)
	if err != nil {
		deps.Logger.Error().Err(err).Str("paper_id", paperID).Msg("actual-vs-expected: 权益状态指纹无法派生")
		return sideValues{}, &dayFailure{http.StatusInternalServerError, codeInternalError,
			"权益状态指纹无法派生（状态里有非 canonical 的数值）：" + err.Error()}
	}
	values := sideValues{side: backtest.ObservedSide{
		Ref:  "core://paper/" + state.PaperID + "/equity@" + state.LastDay,
		Hash: hash,
	}}

	if state.InitialEquity > 0 {
		if ratio, err := backtest.QuantizeCanonical(state.Equity / state.InitialEquity); err == nil {
			values.returns = &ratio
		}
	}
	exposure := float64(len(state.Positions))
	values.exposure = &exposure
	// v1 buy-and-hold 不调仓 ⇒ 成交确为 0。这是事实；若权益状态本身读不到，上面已经
	// 返回 unavailable 侧，本分支不会把「缺成交」写成 0。
	fills := 0.0
	values.fills = &fills
	if state.PeakEquity > 0 {
		if drawdown, err := backtest.QuantizeCanonical(maxDrawdownOf(state)); err == nil {
			values.risk = &drawdown
		}
	}
	gaps := float64(state.LastGapDays)
	values.stability = &gaps
	return values, nil
}

// expectedSide 读基线 run 的结论载荷（**只读**）并映射成五维取值。
func expectedSide(ctx context.Context, deps *RunnerDeps, runID string) (sideValues, *dayFailure) {
	rec, err := deps.Baseline.GetBacktestResult(ctx, runID)
	if err != nil {
		if errors.Is(err, storage.ErrBacktestResultNotFound) {
			return unavailableSide("基线 run " + runID + " 在 run.backtest_results 中不存在"), nil
		}
		deps.Logger.Error().Err(err).Str("run_id", runID).Msg("actual-vs-expected: 读基线结论失败")
		return sideValues{}, &dayFailure{http.StatusServiceUnavailable, codePaperStoreUnavailable,
			"读 run.backtest_results 失败：" + err.Error()}
	}
	if rec.ResultStatus != "completed" {
		return unavailableSide("基线 run " + runID + " 的 result_status=" + rec.ResultStatus + "（要求 completed）"), nil
	}
	if rec.DetailPurgedAt != nil {
		return unavailableSide("基线 run " + runID + " 的结果明细已按保留期清理（没有逐日权益 / 成交，预期侧推不出来）"), nil
	}

	var resp contracts.BacktestResponse
	if len(rec.Result) > 0 {
		if err := json.Unmarshal(rec.Result, &resp); err != nil {
			deps.Logger.Error().Err(err).Str("run_id", runID).Msg("actual-vs-expected: 基线载荷无法解析")
			return sideValues{}, &dayFailure{http.StatusConflict, codeBaselineResultUnusable,
				"基线 run " + runID + " 的结果载荷无法解析为 BacktestResponse：" + err.Error()}
		}
	}

	asOf := baselineAsOf(rec, resp)
	hash, err := baselineResultHash(rec, asOf)
	if err != nil {
		deps.Logger.Error().Err(err).Str("run_id", runID).Msg("actual-vs-expected: 基线指纹无法派生")
		return sideValues{}, &dayFailure{http.StatusInternalServerError, codeInternalError,
			"基线结果指纹无法派生：" + err.Error()}
	}
	values := sideValues{side: backtest.ObservedSide{
		Ref:  "core://runs/" + rec.RunID + "/result@" + asOf,
		Hash: hash,
	}}

	curve := sortedPortfolioValues(resp.PortfolioValues)
	if len(curve) >= 2 && curve[0].TotalValue > 0 {
		if ratio, err := backtest.QuantizeCanonical(curve[len(curve)-1].TotalValue / curve[0].TotalValue); err == nil {
			values.returns = &ratio
		}
	}
	positions := netLongPositions(resp.Trades)
	exposure := float64(len(positions))
	values.exposure = &exposure
	fills := float64(len(resp.Trades))
	values.fills = &fills
	if len(curve) >= 2 {
		if drawdown, err := backtest.QuantizeCanonical(maxDrawdown(curve)); err == nil {
			values.risk = &drawdown
		}
	}
	if !recordsDataGapSkip(resp.InvalidReasons) {
		// 引擎跳天会写 data_gap_skipped；结果里没有它 ⇒ 这份结果没有登记缺口跳过。
		gaps := 0.0
		values.stability = &gaps
	}
	return values, nil
}

// mergeSides 把两侧五维取值拼成计算器的显式输入（每维一条指标对，指标名与 SPEC 表一致）。
func mergeSides(actual, expected sideValues) []backtest.ObservedDimension {
	plan := []struct {
		name           cdualrun.Dimension
		metric         string
		actual, expect *float64
	}{
		{cdualrun.DimensionReturns, metricEquityRatio, actual.returns, expected.returns},
		{cdualrun.DimensionExposure, metricPositionCount, actual.exposure, expected.exposure},
		{cdualrun.DimensionFills, metricFillCount, actual.fills, expected.fills},
		{cdualrun.DimensionRisk, metricMaxDrawdown, actual.risk, expected.risk},
		{cdualrun.DimensionStability, metricDataGapDays, actual.stability, expected.stability},
	}
	dimensions := make([]backtest.ObservedDimension, 0, len(plan))
	for _, entry := range plan {
		dimensions = append(dimensions, backtest.ObservedDimension{
			Name:     entry.name,
			Actual:   actual.side,
			Expected: expected.side,
			Metrics: []backtest.ObservedMetric{{
				Name:     entry.metric,
				Actual:   entry.actual,
				Expected: entry.expect,
			}},
		})
	}
	return dimensions
}

// unavailableSide 造一个「这一侧读不到」的取值集合（五个指标全 nil，不得折 0）。
func unavailableSide(reason string) sideValues {
	return sideValues{side: backtest.ObservedSide{Reason: reason}}
}

// paperEquityHash 取权益状态信封的 canonical sha256（paper_id / last_day / 三个派生量 /
// 持仓；持仓按 symbol 升序，数值按 canonical 6 位小数量化）。
func paperEquityHash(state *storage.PaperEquityState) (string, error) {
	paperID, err := canonical.String(state.PaperID)
	if err != nil {
		return "", err
	}
	lastDay, err := canonical.String(state.LastDay)
	if err != nil {
		return "", err
	}
	equity, err := canonicalValue(state.Equity)
	if err != nil {
		return "", fmt.Errorf("equity：%v", err)
	}
	initialEquity, err := canonicalValue(state.InitialEquity)
	if err != nil {
		return "", fmt.Errorf("initial_equity：%v", err)
	}
	peakEquity, err := canonicalValue(state.PeakEquity)
	if err != nil {
		return "", fmt.Errorf("peak_equity：%v", err)
	}
	lastGapDays, err := canonical.Number(float64(state.LastGapDays))
	if err != nil {
		return "", fmt.Errorf("last_gap_days：%v", err)
	}
	positions, err := canonicalPositions(state.Positions)
	if err != nil {
		return "", err
	}
	body := canonical.Object([]canonical.Field{
		{Key: "paper_id", Value: paperID},
		{Key: "last_day", Value: lastDay},
		{Key: "equity", Value: equity},
		{Key: "initial_equity", Value: initialEquity},
		{Key: "peak_equity", Value: peakEquity},
		{Key: "last_gap_days", Value: lastGapDays},
		{Key: "positions", Value: positions},
	})
	return canonical.Hash(paperEquityStateDomain, []byte(body)), nil
}

// canonicalPositions 把持仓编码成按 symbol 升序的对象数组（`[{symbol, quantity}]`）。
func canonicalPositions(positions map[string]float64) (string, error) {
	symbols := make([]string, 0, len(positions))
	for symbol := range positions {
		symbols = append(symbols, symbol)
	}
	sort.Strings(symbols)
	objects := make([]string, 0, len(symbols))
	for _, symbol := range symbols {
		encodedSymbol, err := canonical.String(symbol)
		if err != nil {
			return "", err
		}
		quantity, err := canonicalValue(positions[symbol])
		if err != nil {
			return "", fmt.Errorf("positions[%s]：%v", symbol, err)
		}
		objects = append(objects, canonical.Object([]canonical.Field{
			{Key: "symbol", Value: encodedSymbol},
			{Key: "quantity", Value: quantity},
		}))
	}
	return canonical.ObjectArray(objects), nil
}

// baselineResultHash 取基线结果行的内容指纹：run 身份 + 结果状态 + as_of + 载荷 sha256。
//
// 载荷摘要用 canonical.Hash 对结果行原文算（`run.backtest_results.result` 是 JSONB，
// 同一行内容稳定），再嵌进本行的 canonical 对象 —— 这样指纹既覆盖「算的是什么」也
// 覆盖「从哪一行算的」。
func baselineResultHash(rec *storage.BacktestResultRecord, asOf string) (string, error) {
	runID, err := canonical.String(rec.RunID)
	if err != nil {
		return "", err
	}
	status, err := canonical.String(rec.ResultStatus)
	if err != nil {
		return "", err
	}
	encodedAsOf, err := canonical.String(asOf)
	if err != nil {
		return "", err
	}
	payload, err := canonical.String(canonical.Hash(baselinePayloadDomain, rec.Result))
	if err != nil {
		return "", err
	}
	body := canonical.Object([]canonical.Field{
		{Key: "run_id", Value: runID},
		{Key: "result_status", Value: status},
		{Key: "as_of", Value: encodedAsOf},
		{Key: "payload_sha256", Value: payload},
	})
	return canonical.Hash(baselineResultDomain, []byte(body)), nil
}

// baselineAsOf 取结果行的「as of」坐标：完成时刻 > 更新时刻 > 载荷最后一行权益日期。
func baselineAsOf(rec *storage.BacktestResultRecord, resp contracts.BacktestResponse) string {
	switch {
	case rec.FinishedAt != nil && !rec.FinishedAt.IsZero():
		return rec.FinishedAt.UTC().Format(time.RFC3339)
	case !rec.UpdatedAt.IsZero():
		return rec.UpdatedAt.UTC().Format(time.RFC3339)
	}
	curve := sortedPortfolioValues(resp.PortfolioValues)
	if len(curve) > 0 {
		return curve[len(curve)-1].Date.UTC().Format(time.RFC3339)
	}
	return rec.CreatedAt.UTC().Format(time.RFC3339)
}

// sortedPortfolioValues 返回按日期升序的权益曲线副本（结果载荷的书写顺序不可信）。
func sortedPortfolioValues(values []domain.PortfolioValue) []domain.PortfolioValue {
	sorted := make([]domain.PortfolioValue, len(values))
	copy(sorted, values)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Date.Before(sorted[j].Date) })
	return sorted
}

// maxDrawdown 算峰谷最大回撤（分母 = 历史峰值）。
func maxDrawdown(values []domain.PortfolioValue) float64 {
	peak := 0.0
	drawdown := 0.0
	for _, value := range values {
		if value.TotalValue > peak {
			peak = value.TotalValue
		}
		if peak > 0 {
			if dd := (peak - value.TotalValue) / peak; dd > drawdown {
				drawdown = dd
			}
		}
	}
	return drawdown
}

// recordsDataGapSkip 报告结果是否登记过 `data_gap_skipped`。
func recordsDataGapSkip(reasons []string) bool {
	for _, reason := range reasons {
		if reason == contracts.CodeDataGapSkipped {
			return true
		}
	}
	return false
}

// canonicalValue 把读数按 canonical 口径编码（先量化到 ≤6 位小数，再交给 contracts 原语）。
func canonicalValue(value float64) (string, error) {
	quantized, err := backtest.QuantizeCanonical(value)
	if err != nil {
		return "", err
	}
	return canonical.Number(quantized)
}
