package wiring

// event_kernel.go —— 事件内核的生产装配（K3 注册，ADR-044 K1/K2 已完成）。
//
// 两件事，各自只有一处实现：
//
//  1. **取数**：`event.BarSource` 的生产实现——按 `BacktestRequest.Signals` 的
//     标的集合，从进程内唯一的规范层 Router 取日线并装配成 `market.MarketBar`。
//     口径声明走 `marketdata.BarAssembler`（单位 / 频率 / 复权 / 交易状态由源
//     声明，装配层不猜）。
//  2. **指标补齐**：事件内核只产权益曲线与成交；绩效指标按 ADR-039 由
//     `pkg/backtest/metrics` 这**唯一实现**计算后填进 `BacktestResponse`。
//     不在这里另写一套公式——两套公式就会有两套 Sharpe。
//
// 权威归属不在本文件：K3 的权威切换要求事件内核覆盖全部策略执行路径，而它今天
// 只消费目标权重信号流。它的产物在 `k3_before` 阶段只能作 reference（见
// `pkg/backtest/metric_authority.go`）。注册 ≠ 权威，两件事分开算。

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/pkg/backtest"
	"tellurion/pkg/backtest/metrics"
	"tellurion/pkg/event"
	"tellurion/pkg/marketdata"
)

// routeDateLayout 是 RunSpec 的日期形状（wire 上一直是 YYYY-MM-DD）。
const routeDateLayout = "2006-01-02"

// eventBarSource 从规范层 Router 取日线，装配成事件内核的输入。
//
// 取数面声明为 `marketdata.BarReader`（`*marketdata.Router` 天然满足）：
// 生产注入 Router，测试注入内存源，两者走同一段装配逻辑。
type eventBarSource struct {
	router marketdata.BarReader
	asm    *marketdata.BarAssembler
}

// DailyBars 实现 `event.BarSource`。
//
// 标的集合：`signals` 非空时取信号的标的（weight_replay）；否则取
// `stock_pool`（策略宿主路径，K3 切片 C）——两条输入通道在 `event.Kernel`
// 入口已被判定互斥，这里只按序取第一个非空来源。某个标的在窗口内**一条 bar
// 都没有**即拒绝——静默跳过会让「取不到行情」与「权重就是 0」在结果里无法区分。
func (s *eventBarSource) DailyBars(ctx context.Context, req cengine.BacktestRequest) ([]market.MarketBar, error) {
	start, end, err := routeWindow(req)
	if err != nil {
		return nil, err
	}

	symbols, err := barSymbols(req)
	if err != nil {
		return nil, err
	}
	var out []market.MarketBar
	for _, sym := range symbols {
		bars, err := s.asm.Load(ctx, s.router, sym, start, end)
		if err != nil {
			return nil, fmt.Errorf("event_kernel: 取 %s 的日线失败: %w", sym, err)
		}
		if len(bars) == 0 {
			return nil, fmt.Errorf("event_kernel: 标的 %s 在 %s..%s 内没有任何日线 bar —— 缺行情拒绝推进（缺失 ≠ 权重 0）",
				sym, req.StartDate, req.EndDate)
		}
		out = append(out, bars...)
	}
	return out, nil
}

// DailyRows 返回与 DailyBars 同一窗口、同一标的集合的规范层原始日线行。
//
// 为什么需要它：`market.MarketBar` 是冻结形状，不携带 Turnover / TradeDays，
// 而策略可见的 `domain.OHLCV` 需要这两列（表达式 DSL 的 turnover 等字段）。
// 原始行从同一 Router、同一窗口取，不引入第二套取数口径；代价是策略 run
// 的启动期多一轮按 symbol 的日线读（一次性，非逐日）。
func (s *eventBarSource) DailyRows(ctx context.Context, req cengine.BacktestRequest) ([]market.OHLCV, error) {
	start, end, err := routeWindow(req)
	if err != nil {
		return nil, err
	}
	symbols, err := barSymbols(req)
	if err != nil {
		return nil, err
	}
	var out []market.OHLCV
	for _, sym := range symbols {
		rows, err := s.router.Bars(ctx, market.Freq1d, sym, start, end)
		if err != nil {
			return nil, fmt.Errorf("event_kernel: 取 %s 的原始日线失败: %w", sym, err)
		}
		out = append(out, rows...)
	}
	return out, nil
}

// routeWindow 解析 RunSpec 的 [start, end]（UTC 零点交易日）。
func routeWindow(req cengine.BacktestRequest) (time.Time, time.Time, error) {
	start, err := time.Parse(routeDateLayout, req.StartDate)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("event_kernel: start_date=%q 不是 %s: %w", req.StartDate, routeDateLayout, err)
	}
	end, err := time.Parse(routeDateLayout, req.EndDate)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("event_kernel: end_date=%q 不是 %s: %w", req.EndDate, routeDateLayout, err)
	}
	return start, end, nil
}

// barSymbols 按「signals 优先、stock_pool 兜底」给出取数标的集合。
//
// 两者都为空即拒绝：事件内核不猜宇宙；`index_code` 的成分展开在
// SVC-CORE-DATA-RETIRE（2026-11-08）后归数据服务仓，与批式引擎同口径 fail-loud
// （`pkg/backtest.resolveStockPool`），不在 core 重建已退役的直读。
func barSymbols(req cengine.BacktestRequest) ([]string, error) {
	if len(req.Signals) > 0 {
		return signalSymbols(req.Signals), nil
	}
	seen := make(map[string]struct{}, len(req.StockPool))
	out := make([]string, 0, len(req.StockPool))
	for _, sym := range req.StockPool {
		if sym == "" {
			return nil, fmt.Errorf("event_kernel: stock_pool 里存在空 symbol")
		}
		if _, ok := seen[sym]; ok {
			continue
		}
		seen[sym] = struct{}{}
		out = append(out, sym)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("event_kernel: signals 与 stock_pool 都为空，无法确定取数标的"+
			"（index_code=%q 的成分展开归数据服务仓，请显式给 stock_pool）", req.IndexCode)
	}
	sort.Strings(out)
	return out, nil
}

// signalSymbols 返回 signals 里出现过的标的（去重并按字典序，取数序确定）。
func signalSymbols(signals []cengine.SignalWeight) []string {
	seen := make(map[string]struct{}, len(signals))
	out := make([]string, 0, len(signals))
	for _, s := range signals {
		if _, ok := seen[s.Symbol]; ok {
			continue
		}
		seen[s.Symbol] = struct{}{}
		out = append(out, s.Symbol)
	}
	sort.Strings(out)
	return out
}

// eventMetricsRunner 在事件内核的权益曲线 / 成交之上补齐绩效指标，并把
// reference 产物写进 `quant.reference_runs`（K3 切片 D）。
//
// 事件内核按**当日 bar 收盘**成交，所以回报口径是 `same_close`，并如实带上
// `same_close_fill` 偏差（口径名与偏差名都走 contracts 的单一实现，不手拼）。
type eventMetricsRunner struct {
	kernel   *event.Kernel
	recorder ReferenceRunRecorder
	phase    backtest.AuthorityPhase
}

var _ cengine.EngineRunner = (*eventMetricsRunner)(nil)

// RunBacktest 执行事件内核并补齐指标。
func (r *eventMetricsRunner) RunBacktest(ctx context.Context, req cengine.BacktestRequest) (*cengine.BacktestResponse, error) {
	resp, err := r.kernel.RunBacktest(ctx, req)
	if err != nil {
		return nil, err
	}
	start, err := time.Parse(routeDateLayout, req.StartDate)
	if err != nil {
		return nil, fmt.Errorf("event_kernel: start_date=%q 不是 %s: %w", req.StartDate, routeDateLayout, err)
	}
	end, err := time.Parse(routeDateLayout, req.EndDate)
	if err != nil {
		return nil, fmt.Errorf("event_kernel: end_date=%q 不是 %s: %w", req.EndDate, routeDateLayout, err)
	}

	// 三态：nil = 未提供 ⇒ 进程默认（与 go 内核同一常量）；显式 0 = 0%。
	riskFree := backtest.DefaultRiskFreeRate
	if req.RiskFreeRate != nil {
		riskFree = *req.RiskFreeRate
	}
	res := metrics.GenerateBacktestResult(resp.PortfolioValues, resp.Trades, riskFree, start, end, req.InitialCapital)

	resp.TotalReturn = res.TotalReturn
	resp.AnnualReturn = res.AnnualReturn
	resp.SharpeRatio = res.SharpeRatio
	resp.SortinoRatio = res.SortinoRatio
	resp.MaxDrawdown = res.MaxDrawdown
	if res.MaxDrawdownDate != nil {
		resp.MaxDrawdownDate = res.MaxDrawdownDate.Format(routeDateLayout)
	}
	resp.WinRate = res.WinRate
	resp.TotalTrades = res.TotalTrades
	resp.WinTrades = res.WinTrades
	resp.LoseTrades = res.LoseTrades
	resp.AvgHoldingDays = res.AvgHoldingDays
	resp.CalmarRatio = res.CalmarRatio

	// 成交时点口径：事件内核按当日 bar 收盘成交。声明口径与偏差都由
	// contracts 的 FillTiming 给出，不在这里写字符串。
	resp.FillTiming = string(cengine.FillTimingSameClose)
	resp.KnownBias = append(resp.KnownBias, cengine.FillTimingSameClose.KnownBiases()...)

	// K3 切片 D：reference 产物落坐标账本。写失败即 run 失败——没有账的
	// reference 产物对拍读不到，等于没算过。
	if err := r.recordReferenceRun(ctx, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// NewEventKernelRunner 用进程内的规范层 Router 构造事件内核执行器。
//
// router 为 nil 即拒绝：静默返回一个「取不到任何行情」的内核，会让每次
// event run 都变成一条空曲线。recorder 为 nil 同样拒绝：reference 产物
// 必须有坐标（K3 切片 D），没有账本的 runner 不该被装配进生产。
func NewEventKernelRunner(router *marketdata.Router, recorder ReferenceRunRecorder, phase backtest.AuthorityPhase, logger zerolog.Logger) (cengine.EngineRunner, error) {
	if router == nil {
		return nil, fmt.Errorf("event_kernel: marketdata.Router 未装配 —— 事件内核没有取数通道")
	}
	if recorder == nil {
		return nil, fmt.Errorf("event_kernel: reference run 记账未装配 —— reference 产物必须有坐标（quant.reference_runs）")
	}
	if !phase.Valid() {
		return nil, fmt.Errorf("event_kernel: 未知权威阶段 %q（只接受 k3_before / k3_after）", phase)
	}
	asm, err := newEventBarAssembler()
	if err != nil {
		return nil, fmt.Errorf("event_kernel: 行情源口径装配失败: %w", err)
	}
	// 策略宿主的数据面（基本面 / 估值 / 因子 store + 日内分钟取数面）与
	// reference 账本共用同一个 store / Router：生产装配传 *storage.PostgresStore
	// 与进程内唯一的 Router，测试替身可以不实现数据面（纯行情策略不需要；
	// 需要的策略会在 probeStrategyHost 处 fail-closed）。
	hostStore, _ := recorder.(StrategyHostStore)
	barSource := &eventBarSource{router: router, asm: asm}
	kernel := event.NewKernel(barSource, event.KernelConfig{}).
		WithStrategySource(newStrategySourceFactory(barSource, router, hostStore, logger))
	return &eventMetricsRunner{kernel: kernel, recorder: recorder, phase: phase}, nil
}

// newEventBarAssembler 声明事件内核的行情源口径（日线前复权，CNY/share + share）。
// 抽成函数只为让测试用同一份声明构造装配器 —— 测试和生产各写一份口径就是两份真相。
func newEventBarAssembler() (*marketdata.BarAssembler, error) {
	return marketdata.NewBarAssembler(marketdata.BarSourceSpec{
		// 取数路径是 Router（规范层），源名不写物理表名：直读物理表另有护栏，
		// 这里写 "ohlcv_daily_qfq" 会被 canonical_layer 探针误判为绕过规范层。
		Name:          "canonical_daily_qfq",
		Frequency:     market.Freq1d,
		PriceUnit:     market.PriceUnitCNYPerShare,
		VolumeUnit:    market.VolumeUnitShare,
		AdjustFactor:  1.0,
		TradingStatus: market.TradingStatusTrading,
	})
}

// RegisterEventKernel 把事件内核登记进内核路由注册表（装配期一次）。
//
// 登记的是「可路由」，不是「权威」：K3 权威切换未完成前，事件内核的产物只
// 能作 reference（ADR-044 D6）。日志把这两件事分开写，避免读者把注册读成切换。
func RegisterEventKernel(reg *cengine.EngineRegistry, router *marketdata.Router, recorder ReferenceRunRecorder, phase backtest.AuthorityPhase, logger zerolog.Logger) error {
	runner, err := NewEventKernelRunner(router, recorder, phase, logger)
	if err != nil {
		return err
	}
	reg.Register(event.KernelName, runner)
	logger.Info().
		Str("kernel", event.KernelName).
		Str("strategy", event.WeightReplayStrategy).
		Str("authority", "reference").
		Str("authority_phase", string(phase)).
		Msg("event_kernel registered (K1/K2 complete, strategy host wired for OHLCV strategies, " +
			"reference runs persisted) — authority stays with the legacy daily-bar engine until the " +
			"K3 authority switch (ADR-044 D6)")
	return nil
}
