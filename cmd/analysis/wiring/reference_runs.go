package wiring

// K3 切片 D：reference run 的坐标与摘要计算（装配层）。
//
// 事件内核在 `k3_before` 阶段的产物是 reference（ADR-044 D6）：它们不进
// `run_provenance`（权威输入身份）也不进 `run.backtest_results`（权威结论面）。
// 但 `batch_event_diff` 的 `event_run_id` 需要一个**真实落库**的坐标，否则
// 「对拍过」只是一张内存截图。本文件负责：
//
//   - 定义身份的规范化哈希（策略 + 参数 + 窗口 + 本金 + 票池 + 无风险利率）；
//   - 信号流的顺序无关哈希（同一组信号换调用顺序仍是同一份输入）；
//   - 调用方没给 run_id 时的确定性坐标（同输入 → 同坐标，重跑幂等）；
//   - 指标摘要（只存对拍需要的数，不复制权益曲线 / 成交明细）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/pkg/backtest"
	"tellurion/pkg/event"
	"tellurion/pkg/storage"
)

// ReferenceRunRecorder 写 quant.reference_runs（生产实现 = *storage.PostgresStore）。
type ReferenceRunRecorder interface {
	SaveReferenceRun(ctx context.Context, rec *storage.ReferenceRunRecord) error
}

// referenceRunID 在调用方没给 run_id 时派生确定性坐标：
// sha256(engine|phase|definition_hash|signals_hash)。同输入重跑得到同一坐标，
// 账本写入天然幂等；换输入即换坐标，不会把两份输入挤进同一个 run_id。
func referenceRunID(engine, phase, definitionHash, signalsHash string) string {
	sum := sha256.Sum256([]byte(engine + "|" + phase + "|" + definitionHash + "|" + signalsHash))
	return hex.EncodeToString(sum[:])
}

// referenceDefinitionHash 计算一次 reference run 的定义身份。
//
// 只含**决定结果形状**的输入：策略名、生效参数、窗口、本金、票池、指数码、
// 无风险利率。与执行无关的字段（run_id、kernel 名）不进哈希 —— 同一个定义
// 用不同 kernel 跑出来的是两份产物，但定义身份相同，对拍才有意义。
func referenceDefinitionHash(req cengine.BacktestRequest) (string, error) {
	pool := append([]string(nil), req.StockPool...)
	sort.Strings(pool)

	payload := struct {
		Strategy       string         `json:"strategy"`
		StrategyParams map[string]any `json:"strategy_params,omitempty"`
		StartDate      string         `json:"start_date"`
		EndDate        string         `json:"end_date"`
		InitialCapital float64        `json:"initial_capital"`
		StockPool      []string       `json:"stock_pool,omitempty"`
		IndexCode      string         `json:"index_code,omitempty"`
		RiskFreeRate   *float64       `json:"risk_free_rate,omitempty"`
	}{
		Strategy:       req.Strategy,
		StrategyParams: req.StrategyParams,
		StartDate:      req.StartDate,
		EndDate:        req.EndDate,
		InitialCapital: req.InitialCapital,
		StockPool:      pool,
		IndexCode:      req.IndexCode,
		RiskFreeRate:   req.RiskFreeRate,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("definition payload 序列化失败: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// referenceSignalsHash 计算信号流的顺序无关哈希；无信号（策略路径）返回空串。
func referenceSignalsHash(signals []cengine.SignalWeight) (string, error) {
	if len(signals) == 0 {
		return "", nil
	}
	cp := append([]cengine.SignalWeight(nil), signals...)
	sort.SliceStable(cp, func(i, j int) bool {
		if cp[i].Symbol != cp[j].Symbol {
			return cp[i].Symbol < cp[j].Symbol
		}
		return cp[i].AsOf < cp[j].AsOf
	})
	b, err := json.Marshal(cp)
	if err != nil {
		return "", fmt.Errorf("signals 序列化失败: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// referenceMetrics 是 reference_runs.metrics_json 的形状（对拍读的摘要）。
type referenceMetrics struct {
	Status          string  `json:"status"`
	TotalReturn     float64 `json:"total_return"`
	AnnualReturn    float64 `json:"annual_return"`
	SharpeRatio     float64 `json:"sharpe_ratio"`
	SortinoRatio    float64 `json:"sortino_ratio"`
	MaxDrawdown     float64 `json:"max_drawdown"`
	MaxDrawdownDate string  `json:"max_drawdown_date,omitempty"`
	WinRate         float64 `json:"win_rate"`
	TotalTrades     int     `json:"total_trades"`
	WinTrades       int     `json:"win_trades"`
	LoseTrades      int     `json:"lose_trades"`
	AvgHoldingDays  float64 `json:"avg_holding_days"`
	CalmarRatio     float64 `json:"calmar_ratio"`
	FillTiming      string  `json:"fill_timing"`
}

// referenceMetricsJSON 把响应里的指标摘要序列化（不复制权益曲线与成交明细）。
func referenceMetricsJSON(resp *cengine.BacktestResponse) ([]byte, error) {
	return json.Marshal(referenceMetrics{
		Status:          resp.Status,
		TotalReturn:     resp.TotalReturn,
		AnnualReturn:    resp.AnnualReturn,
		SharpeRatio:     resp.SharpeRatio,
		SortinoRatio:    resp.SortinoRatio,
		MaxDrawdown:     resp.MaxDrawdown,
		MaxDrawdownDate: resp.MaxDrawdownDate,
		WinRate:         resp.WinRate,
		TotalTrades:     resp.TotalTrades,
		WinTrades:       resp.WinTrades,
		LoseTrades:      resp.LoseTrades,
		AvgHoldingDays:  resp.AvgHoldingDays,
		CalmarRatio:     resp.CalmarRatio,
		FillTiming:      resp.FillTiming,
	})
}

// recordReferenceRun 把一次事件内核 run 的坐标与摘要写进 quant.reference_runs。
//
// 写失败即 run 失败：reference 产物没有坐标就等于没算过（对拍读不到），
// 不能返回一份「看起来完成」但没有账的响应。
func (r *eventMetricsRunner) recordReferenceRun(ctx context.Context, req cengine.BacktestRequest, resp *cengine.BacktestResponse) error {
	if r.recorder == nil {
		return fmt.Errorf("event_kernel: reference run 记账未装配（recorder=nil）—— reference 产物必须有坐标")
	}
	phase := r.phase
	if phase == "" {
		phase = backtest.PhaseBeforeK3
	}
	defHash, err := referenceDefinitionHash(req)
	if err != nil {
		return fmt.Errorf("event_kernel: 计算 definition_hash 失败: %w", err)
	}
	sigHash, err := referenceSignalsHash(req.Signals)
	if err != nil {
		return fmt.Errorf("event_kernel: 计算 signals_hash 失败: %w", err)
	}
	if resp.ID == "" {
		resp.ID = referenceRunID(event.KernelName, string(phase), defHash, sigHash)
	}
	metricsJSON, err := referenceMetricsJSON(resp)
	if err != nil {
		return fmt.Errorf("event_kernel: 计算 metrics_json 失败: %w", err)
	}
	rec := &storage.ReferenceRunRecord{
		RunID:          resp.ID,
		Engine:         event.KernelName,
		AuthorityPhase: string(phase),
		DefinitionHash: defHash,
		SignalsHash:    sigHash,
		MetricsJSON:    metricsJSON,
	}
	if err := r.recorder.SaveReferenceRun(ctx, rec); err != nil {
		return fmt.Errorf("event_kernel: reference run %s 记账失败: %w", resp.ID, err)
	}
	return nil
}
