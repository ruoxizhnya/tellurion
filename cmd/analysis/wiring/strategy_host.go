package wiring

// K3 切片 B/C：事件内核的策略宿主（装配层）。
//
// 事件内核（`pkg/event`）的输入是**按日目标权重**；策略（`pkg/strategy`）的输出
// 是**信号**。本文件把两者接起来，且只做这一件事：
//
//   - 每个 run 新建一份 `strategy.LocalSignalProvider` 会话（QT-11/QT-14），
//     run 结束时 `EndRun` 释放（release 钩子由内核在 defer 里调用）；
//   - 每个交易日按事件内核的快照构造 `strategy.Scope`：`MarketData` = 截至当日
//     的累积行情（与批式引擎 `marketDataCache` 同语义：当日停牌标的整天不出现），
//     `Universe` = 当日有可交易 bar 的标的，`RunUniverse` = run 级稳定票池，
//     `Portfolio` = 事件内核的组合快照；
//   - 把策略信号折成**持久的目标权重表**：带 `target_weight` 的信号覆盖该标的
//     的目标；`sell`/close 置 0；其余买入信号用策略自己的 `Weight()` 折算
//     （方向 + Strength 类策略，宿主不另写一套仓位公式）；三条都拿不到合法
//     权重即 fail-closed。未出现的标的不改变目标 —— 与静态 `SignalWeight` 的
//     「一直生效直到被覆盖」同语义，避免「策略今天没说话」被读成「清仓」。
//
// 覆盖范围（K3 切片 B/E + C4b）：纯行情策略（只读 OHLCV + Portfolio）与需要
// 基本面 / 估值 / 因子 / 日内数据面的策略（快照从同一 store 与同一 Router
// 预热，口径对齐批式引擎）。WASM 供给按**请求级制品**接入（ctx 里的
// `backtest.WASMArtifact`，由回测入口过资产闸后注入）：同名时跳过注册表
// 探测，直接跑制品字节；其余缺口仍在装配期 fail-closed 点名。
//
// 另两条如实登记的口径：
//   - `IndexCode` 的区间成分展开与批式引擎同口径 fail-loud（成分读面归数据
//     服务仓，core 不重建已退役的 `index_constituents` 直读）；
//   - `market.MarketBar` 不带 Turnover / TradeDays：宿主从同一 Router 的原始
//     日线行按 (symbol, 日期) 补上这两列（缺失保持 nil，不写 0）。

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/rs/zerolog"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/pkg/backtest"
	"tellurion/pkg/domain"
	"tellurion/pkg/event"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/strategy"
)

// targetWeightKey 是策略信号里目标权重的元数据键，与引擎侧
// `pkg/backtest.signalMetaTargetWeight` 逐字一致（两处是同一 wire 约定的读写面）。
const targetWeightKey = "target_weight"

// StrategyHostStore 是策略宿主的数据面（K3 切片 E）：基本面 PIT 快照与逐日估值。
//
// 生产实现是 `*storage.PostgresStore`（与分析引擎同一个 store）；抽成接口是为了
// 让宿主用例能注入内存替身，也为了在装配期显式检查「策略要的数据面在不在」。
type StrategyHostStore interface {
	GetFundamentalsPITBulk(ctx context.Context, symbols []string, asOf time.Time) (map[string][]domain.Fundamental, error)
	GetDailyBasicValuations(ctx context.Context, symbols []string, asOf time.Time) (map[string]domain.DailyBasicValuation, error)
	GetDailyBasicHistory(ctx context.Context, symbols []string, start, end time.Time) (map[string][]domain.DailyBasicValuation, error)
}

// dailyRowSource 是策略宿主富化 MarketData 的可选取数面：在 DailyBars 之外
// 给出规范层原始日线行（保留 MarketBar 不携带的 Turnover / TradeDays）。
//
// 生产实现是 *eventBarSource（同一 Router、同一窗口）。测试替身或未知实现
// 不满足该接口时按「未披露」处理（保持 nil），不把缺失写成 0。
type dailyRowSource interface {
	DailyRows(ctx context.Context, req cengine.BacktestRequest) ([]market.OHLCV, error)
}

// hostStrategyNeeds 是策略对数据面的需求（装配期探测，fail-closed 依据）。
type hostStrategyNeeds struct {
	fundamentals bool
	valuations   bool
	intraday     bool
	// factors 是策略声明的必需因子（非空即需要在宿主内现场派生）。
	factors []cdom.FactorType
}

// strategySignalSource 是事件内核的策略信号源（一次 run 一份）。
type strategySignalSource struct {
	provider     *strategy.LocalSignalProvider
	strategyName string

	// wasm 非 nil = 本 run 由请求级 wasm 制品供给信号（C4b）。此时 provider
	// 为 nil：wasm 没有 Weight() 换算路径，信号必须自带 target_weight
	// （ABI v2 的 emit_target2 恒带），缺了就是 fail-closed。
	wasm strategy.SignalProvider

	axis        []time.Time
	runUniverse []string

	// bars 是 run 级完整 bar 流（按 symbol 分组、按日升序）。
	bars map[string][]market.MarketBar
	// cursor 是每个标的已处理到的 bar 下标（逐日推进，不回退）。
	cursor map[string]int
	// history 是每个标的截至当前交易日的可交易 OHLCV 累积。
	history map[string][]domain.OHLCV
	// targets 是持久的目标权重表（未出现的标的不变）。
	targets map[string]float64

	// intradaySnapshot 是本 run 的分钟 bar 快照（symbol → 按 ts 升序）。
	// 仅在策略声明 IntradayAware 时预热；nil = 未接入（策略拿不到供给时
	// 用到日内特征会明确失败）。
	intradaySnapshot map[string][]domain.OHLCV

	// extras 是原始日线行的按日索引（symbol → yyyy-mm-dd → 行），用于补上
	// MarketBar 不携带的 Turnover / TradeDays。nil = 取数面未提供（保持缺失）。
	extras map[string]map[string]market.OHLCV

	logger zerolog.Logger
}

var _ event.SignalSource = (*strategySignalSource)(nil)

// newStrategySourceFactory 返回事件内核的策略宿主工厂。
//
// 装配期只做「把函数接上」；真正的策略解析 / 能力探测在每次 run 的工厂调用里
// 完成 —— 未注册策略或能力缺口在 run 入口就失败，而不是跑一半才发现。
func newStrategySourceFactory(bars event.BarSource, intraday marketdata.BarReader, store StrategyHostStore, logger zerolog.Logger) event.StrategySourceFactory {
	return func(ctx context.Context, req cengine.BacktestRequest, runBars []market.MarketBar) (event.SignalSource, func(), error) {
		return newStrategySignalSource(ctx, bars, intraday, store, req, runBars, logger)
	}
}

// newStrategySignalSource 构造一次 run 的策略信号源并打开会话。
func newStrategySignalSource(ctx context.Context, bars event.BarSource, intraday marketdata.BarReader, store StrategyHostStore, req cengine.BacktestRequest, runBars []market.MarketBar, logger zerolog.Logger) (event.SignalSource, func(), error) {
	if len(req.StockPool) == 0 {
		return nil, nil, fmt.Errorf(
			"event_kernel: 策略 %q 的 run 缺少 stock_pool —— 事件内核不猜宇宙"+
				"（index_code=%q 的成分展开归数据服务仓，与批式引擎同口径 fail-loud）",
			req.Strategy, req.IndexCode)
	}
	if len(runBars) == 0 {
		return nil, nil, fmt.Errorf("event_kernel: 策略 %q 在 %s..%s 没有可取行情",
			req.Strategy, req.StartDate, req.EndDate)
	}
	// CORE-AI-GEN-WASM-CARRIER C4b：请求级 wasm 制品同名 ⇒ 走 wasm 宿主。
	// 不探测注册表原型：AI 生成的策略没有本地 Go 实现，探测只会把它拒掉。
	if artifact, ok := backtest.WASMArtifactFrom(ctx); ok && artifact.Name == req.Strategy {
		return newWASMStrategySignalSource(ctx, req, runBars, artifact, logger)
	}
	needs, err := probeStrategyHost(req.Strategy)
	if err != nil {
		return nil, nil, err
	}

	start, err := time.Parse(routeDateLayout, req.StartDate)
	if err != nil {
		return nil, nil, fmt.Errorf("event_kernel: start_date=%q 不是 %s: %w", req.StartDate, routeDateLayout, err)
	}
	end, err := time.Parse(routeDateLayout, req.EndDate)
	if err != nil {
		return nil, nil, fmt.Errorf("event_kernel: end_date=%q 不是 %s: %w", req.EndDate, routeDateLayout, err)
	}

	params, err := backtest.ResolveStrategyParams(req.Strategy, req.StrategyParams)
	if err != nil {
		return nil, nil, fmt.Errorf("event_kernel: 策略 %q 的生效参数解析失败: %w", req.Strategy, err)
	}

	grouped, runUniverse, axis := groupBarsBySymbol(runBars)
	if len(runUniverse) == 0 {
		return nil, nil, fmt.Errorf("event_kernel: 策略 %q 的 bar 流为空，无法构造票池", req.Strategy)
	}
	extras, err := loadDailyExtras(ctx, bars, req)
	if err != nil {
		return nil, nil, err
	}

	runID := req.RunID
	if runID == "" {
		runID = fmt.Sprintf("eventref-%s-%s-%s", req.Strategy, req.StartDate, req.EndDate)
	}

	provider := strategy.NewLocalSignalProvider(nil)
	intradaySnapshot, err := injectStrategyHostData(ctx, store, provider, bars, intraday, req, runBars, axis, start, end, needs, logger)
	if err != nil {
		return nil, nil, err
	}
	if err := provider.BeginRun(ctx, strategy.RunMeta{
		RunID:       runID,
		Strategy:    req.Strategy,
		Params:      params,
		Start:       start,
		End:         end,
		Universe:    runUniverse,
		RunUniverse: runUniverse,
		Axis:        axis,
	}); err != nil {
		return nil, nil, fmt.Errorf("event_kernel: 策略 %q 会话开启失败: %w", req.Strategy, err)
	}

	src := &strategySignalSource{
		provider:         provider,
		strategyName:     req.Strategy,
		axis:             axis,
		runUniverse:      runUniverse,
		bars:             grouped,
		cursor:           make(map[string]int, len(grouped)),
		history:          make(map[string][]domain.OHLCV, len(grouped)),
		targets:          make(map[string]float64),
		intradaySnapshot: intradaySnapshot,
		extras:           extras,
		logger:           logger,
	}
	release := func() {
		if err := provider.EndRun(context.Background(), runID); err != nil {
			logger.Warn().Err(err).Str("strategy", req.Strategy).Str("run_id", runID).
				Msg("event_kernel: 策略宿主会话关闭失败（实例状态可能未被清理）")
		}
	}
	return src, release, nil
}

// newWASMProvider 是可替换的 wasm 供给工厂：生产即
// `backtest.NewWASMSignalProvider`，测试替换成 stub 以便在不构造真 wasm
// 字节的前提下验证宿主接线（BeginRun/EndRun 成对、ctx 制品交给工厂）。
var newWASMProvider = backtest.NewWASMSignalProvider

// newWASMStrategySignalSource 构造一次 wasm run 的策略信号源并打开会话。
//
// 与注册表路径共用同一份「按日累积行情 + 持久目标权重」语义，差别只有两点：
//   - 策略定义来自制品本身（ABI v2 market scope），不查注册表、不探测数据面；
//   - 分片预算用默认值（事件内核按日推进，不并行分片）。
func newWASMStrategySignalSource(
	ctx context.Context, req cengine.BacktestRequest, runBars []market.MarketBar,
	artifact backtest.WASMArtifact, logger zerolog.Logger,
) (event.SignalSource, func(), error) {
	start, err := time.Parse(routeDateLayout, req.StartDate)
	if err != nil {
		return nil, nil, fmt.Errorf("event_kernel: start_date=%q 不是 %s: %w", req.StartDate, routeDateLayout, err)
	}
	end, err := time.Parse(routeDateLayout, req.EndDate)
	if err != nil {
		return nil, nil, fmt.Errorf("event_kernel: end_date=%q 不是 %s: %w", req.EndDate, routeDateLayout, err)
	}
	params, err := backtest.ResolveStrategyParams(req.Strategy, req.StrategyParams)
	if err != nil {
		return nil, nil, fmt.Errorf("event_kernel: 策略 %q 的生效参数解析失败: %w", req.Strategy, err)
	}
	grouped, runUniverse, axis := groupBarsBySymbol(runBars)
	if len(runUniverse) == 0 {
		return nil, nil, fmt.Errorf("event_kernel: 策略 %q 的 bar 流为空，无法构造票池", req.Strategy)
	}
	// wasm 路径没有 event.BarSource（行情已在 runBars 里），Turnover /
	// TradeDays 保持 nil（缺失 ≠ 0）。
	extras := map[string]map[string]market.OHLCV(nil)

	runID := req.RunID
	if runID == "" {
		runID = fmt.Sprintf("eventref-%s-%s-%s", req.Strategy, req.StartDate, req.EndDate)
	}

	provider := newWASMProvider(artifact, logger, nil)
	lifecycle, ok := provider.(strategy.SessionLifecycle)
	if !ok {
		return nil, nil, fmt.Errorf("event_kernel: wasm 供给未实现 SessionLifecycle，拒绝在没有会话边界的情况下执行策略 %q", req.Strategy)
	}
	// symbol scope（ABI v1 / 声明 symbol）在 BeginRun 里一次性跑完全部分片，
	// 需要整段行情；market scope 忽略该字段。
	if err := lifecycle.BeginRun(ctx, strategy.RunMeta{
		RunID:       runID,
		Strategy:    req.Strategy,
		Params:      params,
		Start:       start,
		End:         end,
		Universe:    runUniverse,
		RunUniverse: runUniverse,
		Axis:        axis,
		MarketData:  ohlcvBySymbol(runBars),
	}); err != nil {
		return nil, nil, fmt.Errorf("event_kernel: wasm 策略 %q 会话开启失败: %w", req.Strategy, err)
	}

	src := &strategySignalSource{
		wasm:         provider,
		strategyName: req.Strategy,
		axis:         axis,
		runUniverse:  runUniverse,
		bars:         grouped,
		cursor:       make(map[string]int, len(grouped)),
		history:      make(map[string][]domain.OHLCV, len(grouped)),
		targets:      make(map[string]float64),
		extras:       extras,
		logger:       logger,
	}
	release := func() {
		if err := lifecycle.EndRun(context.Background(), runID); err != nil {
			logger.Warn().Err(err).Str("strategy", req.Strategy).Str("run_id", runID).
				Msg("event_kernel: wasm 策略宿主会话关闭失败（实例状态可能未被清理）")
		}
	}
	return src, release, nil
}

// SignalsFor 实现 `event.SignalSource`：当日累积行情 → 策略信号 → 持久目标权重。
func (s *strategySignalSource) SignalsFor(ctx context.Context, snap event.PortfolioSnapshot) (map[string]float64, error) {
	day := dayOf(snap.Date)

	marketData, universe := s.accumulate(day)
	scope := strategy.Scope{
		Strategy:    s.strategyName,
		RunUniverse: s.runUniverse,
		Universe:    universe,
		MarketData:  marketData,
		Portfolio:   portfolioFromSnapshot(snap),
	}

	var signals []strategy.Signal
	var err error
	if s.wasm != nil {
		// wasm 视角：ABI 自带「不动」语义（权重 -1 不发声），未发声的标的
		// 保持原目标（与注册表路径的持久目标一致）。
		signals, err = s.wasm.Signals(ctx, scope, day)
	} else {
		// 日内供给按回放日绑定：策略只能看到当日分钟 bar（与批式引擎
		// setIntradayProvider 同节奏）。快照为空表示本 run 没接日内数据，
		// 策略用到特征时会明确失败，不塞一个空 provider 假装有数据。
		if s.intradaySnapshot != nil {
			s.provider.SetIntradayProvider(backtest.NewSnapshotIntradayProvider(s.intradaySnapshot, day))
		}
		signals, err = s.provider.Signals(ctx, scope, day)
	}
	if err != nil {
		return nil, err
	}
	if err := s.applySignals(signals, snap.TotalValue); err != nil {
		return nil, err
	}

	out := make(map[string]float64, len(s.targets))
	for sym, w := range s.targets {
		out[sym] = w
	}
	return out, nil
}

// accumulate 把 bar 流推进到 day，返回当日可用的累积行情与可交易名单。
//
// 语义与批式引擎 `fetchMarketDataForDay` 对齐：当日没有可交易 bar 的标的
// （停牌 / 数据缺口）**整天不出现**在 MarketData 里；其余标的携带截至當日的
// 全部历史。
func (s *strategySignalSource) accumulate(day time.Time) (map[string][]domain.OHLCV, []string) {
	out := make(map[string][]domain.OHLCV, len(s.runUniverse))
	universe := make([]string, 0, len(s.runUniverse))
	for _, sym := range s.runUniverse {
		series := s.bars[sym]
		i := s.cursor[sym]
		for i < len(series) && dayOf(time.UnixMilli(series[i].TimestampUTCms())).Before(day) {
			if series[i].IsTradable() {
				s.history[sym] = append(s.history[sym], s.toOHLCV(series[i]))
			}
			i++
		}
		if i < len(series) && dayOf(time.UnixMilli(series[i].TimestampUTCms())).Equal(day) && series[i].IsTradable() {
			s.history[sym] = append(s.history[sym], s.toOHLCV(series[i]))
			i++
		}
		s.cursor[sym] = i

		hist := s.history[sym]
		if len(hist) > 0 && dayOf(hist[len(hist)-1].Date).Equal(day) {
			out[sym] = hist
			universe = append(universe, sym)
		}
	}
	sort.Strings(universe)
	return out, universe
}

// applySignals 把策略信号折进持久目标权重表。
//
// 权重来源按优先级：
//  1. 信号自带 `target_weight`（如 risk_parity）——直接用；
//  2. 卖出 / close —— 目标 0（清仓，与批式引擎同语义）；
//  3. 其余买入信号 —— 调策略自己的 `Weight()`（宿主不另写一套仓位公式）。
//
// 三条都拿不到合法权重即 fail-closed 点名，不做「猜一个仓位」。
func (s *strategySignalSource) applySignals(signals []strategy.Signal, totalValue float64) error {
	for _, sig := range signals {
		if sig.Action == "hold" {
			continue
		}
		if sig.Symbol == "" {
			return fmt.Errorf("event_kernel: 策略 %q 产出了空 symbol 信号", s.strategyName)
		}
		w, ok, err := s.targetWeightFor(sig, totalValue)
		if err != nil {
			return fmt.Errorf("event_kernel: 策略 %q 的信号 %s 权重非法: %w", s.strategyName, sig.Symbol, err)
		}
		if !ok {
			return fmt.Errorf(
				"event_kernel: 策略 %q 的信号 %s（action=%q direction=%q）既没有 %q 元数据，也没有可用的 Weight() —— "+
					"事件内核没有 RiskManager / Strength 折算路径（拒绝把无权重买入跑成一次猜出来的仓位）",
				s.strategyName, sig.Symbol, sig.Action, sig.Direction, targetWeightKey)
		}
		s.targets[sig.Symbol] = w
	}
	return nil
}

// targetWeightFor 返回信号的持久目标权重。
func (s *strategySignalSource) targetWeightFor(sig strategy.Signal, totalValue float64) (float64, bool, error) {
	if raw, has := sig.Metadata[targetWeightKey]; has {
		w, ok := numericValue(raw)
		if !ok {
			return 0, false, fmt.Errorf("%s=%v 不是数值", targetWeightKey, raw)
		}
		if err := validateTargetWeight(w); err != nil {
			return 0, false, fmt.Errorf("%s=%v %w", targetWeightKey, w, err)
		}
		return w, true, nil
	}
	if sig.Direction == cdom.DirectionClose || sig.Action == "sell" {
		return 0, true, nil
	}
	// 方向 + Strength 类信号（momentum / mean_reversion / expression 等）：
	// 权重公式来自策略实例自己（`Weight`），宿主只负责边界校验。
	//
	// wasm 供给（C4b）没有 Weight() 换算路径：ABI v2 的 emit_target2 恒带
	// target_weight，走到这里说明信号违反 ABI —— fail-closed，不猜仓位。
	if s.provider == nil {
		return 0, false, fmt.Errorf("wasm 供给没有 Weight() 换算路径：信号必须自带 %q（ABI v2 emit_target2）", targetWeightKey)
	}
	w, err := s.provider.WeightFor(s.strategyName, sig, totalValue)
	if err != nil {
		return 0, false, err
	}
	if err := validateTargetWeight(w); err != nil {
		return 0, false, fmt.Errorf("Weight()=%v %w", w, err)
	}
	return w, true, nil
}

// validateTargetWeight 校验目标权重 ∈ [0,1] 且非 NaN/Inf（事件内核只支持多头）。
func validateTargetWeight(w float64) error {
	if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 || w > 1 {
		return fmt.Errorf("不在 [0,1]（事件内核只支持多头目标权重）")
	}
	return nil
}

// portfolioFromSnapshot 把事件内核的组合快照转成策略可见的 `domain.Portfolio`。
func portfolioFromSnapshot(snap event.PortfolioSnapshot) *domain.Portfolio {
	positions := make(map[string]domain.Position, len(snap.Positions))
	for sym, qty := range snap.Positions {
		if qty <= 0 {
			continue
		}
		price := snap.Prices[sym]
		p := domain.Position{Symbol: sym, Quantity: qty, CurrentPrice: price}
		p.MarketValue = qty * price
		if snap.TotalValue > 0 {
			p.Weight = p.MarketValue / snap.TotalValue
		}
		positions[sym] = p
	}
	return &domain.Portfolio{
		Cash:       snap.Cash,
		Positions:  positions,
		TotalValue: snap.TotalValue,
		UpdatedAt:  snap.Date,
	}
}

// probeStrategyHost 装配期能力探测：返回策略需要的数据面，并对尚未接入的
// 能力 fail-closed 点名缺口。
//
// 探测对象是注册表里的原型实例（`Registry.Get` 的元数据用途，不是执行路径）。
// 切片 E 已接入基本面（FundamentalAware）、估值（ValuationAware）、因子
// （FactorAware + FactorDependent 必需清单）与日内（IntradayAware）。
func probeStrategyHost(name string) (hostStrategyNeeds, error) {
	var needs hostStrategyNeeds
	proto, err := strategy.DefaultRegistry.Get(name)
	if err != nil {
		return needs, fmt.Errorf("event_kernel: 策略 %q 未注册（事件内核策略宿主查不到定义）: %w", name, err)
	}
	if fd, ok := proto.(strategy.FactorDependent); ok {
		needs.factors = fd.RequiredFactors()
	}
	if _, ok := proto.(strategy.FactorAware); ok && len(needs.factors) == 0 {
		return needs, fmt.Errorf(
			"event_kernel: 策略 %q 声明 FactorAware 但未给出 RequiredFactors —— 无法确定派生清单，拒绝带着空因子供给跑出一份结果",
			name)
	}
	_, needs.fundamentals = proto.(strategy.FundamentalAware)
	_, needs.valuations = proto.(strategy.ValuationAware)
	_, needs.intraday = proto.(strategy.IntradayAware)
	return needs, nil
}

// injectStrategyHostData 按探测结果把基本面 / 估值 / 因子注入 provider，并
// 加载本 run 的日内分钟快照（返回给信号源按日绑定）。
//
// 口径与批式引擎逐项对齐：基本面一次取到 EndDate 的 PIT 全量；估值取
// start 之前最近一条 + [start, end] 逐日行，经同一份 MergeDailyBasicSnapshot
// 拼接；因子用「run 起点前 FactorDeriveWarmupDays 的暖机行情 + run 行情」经
// 同一份 DeriveFactorCrossSections 现场派生；日内经同一份 LoadIntradaySnapshot
// 一次性预热（半开区间 [start, end+1d)，分片口径只有那一份）。
// 需要数据面但 store / 取数面未装配、或取到的快照为空 → fail-closed（不静默空选）。
func injectStrategyHostData(
	ctx context.Context,
	store StrategyHostStore,
	provider *strategy.LocalSignalProvider,
	barSource event.BarSource,
	intraday marketdata.BarReader,
	req cengine.BacktestRequest,
	runBars []market.MarketBar,
	axis []time.Time,
	start, end time.Time,
	needs hostStrategyNeeds,
	logger zerolog.Logger,
) (map[string][]domain.OHLCV, error) {
	needStore := needs.fundamentals || needs.valuations ||
		len(backtest.FactorsNeedFundamentals(needs.factors)) > 0
	if needStore && store == nil {
		return nil, fmt.Errorf(
			"event_kernel: 策略 %q 需要基本面 / 估值 / 因子数据面，但策略宿主未装配 store —— 拒绝带着空供给跑出一份结果",
			req.Strategy)
	}

	var fundamentals map[string][]domain.Fundamental
	if needs.fundamentals || len(backtest.FactorsNeedFundamentals(needs.factors)) > 0 {
		records, err := store.GetFundamentalsPITBulk(ctx, req.StockPool, end)
		if err != nil {
			return nil, fmt.Errorf("event_kernel: 策略 %q 取基本面快照失败: %w", req.Strategy, err)
		}
		fundamentals = records
		if needs.fundamentals {
			provider.SetFundamentalsProvider(func() map[string]strategy.FundamentalSeries { return records })
		}
	}

	if needs.valuations {
		prior, err := store.GetDailyBasicValuations(ctx, req.StockPool, start.AddDate(0, 0, -1))
		if err != nil {
			return nil, fmt.Errorf("event_kernel: 策略 %q 取估值先验快照失败: %w", req.Strategy, err)
		}
		history, err := store.GetDailyBasicHistory(ctx, req.StockPool, start, end)
		if err != nil {
			return nil, fmt.Errorf("event_kernel: 策略 %q 取估值区间快照失败: %w", req.Strategy, err)
		}
		merged := backtest.MergeDailyBasicSnapshot(prior, history)
		provider.SetValuationProvider(func() map[string][]domain.DailyBasicValuation { return merged })
	}

	var intradaySnapshot map[string][]domain.OHLCV
	if needs.intraday {
		if intraday == nil {
			return nil, fmt.Errorf(
				"event_kernel: 策略 %q 声明 IntradayAware，但宿主未装配日内取数面 —— 拒绝带着空供给跑出一份结果",
				req.Strategy)
		}
		snap, total, err := backtest.LoadIntradaySnapshot(
			ctx, intraday, req.StockPool, start, end.AddDate(0, 0, 1))
		if err != nil {
			return nil, fmt.Errorf("event_kernel: 策略 %q 取日内分钟快照失败: %w", req.Strategy, err)
		}
		if total == 0 {
			return nil, fmt.Errorf(
				"event_kernel: 策略 %q 声明 IntradayAware，但 %s..%s 内没有任何日内分钟 bar —— 拒绝带着空供给跑出一份结果",
				req.Strategy, req.StartDate, req.EndDate)
		}
		intradaySnapshot = snap
		logger.Info().Str("strategy", req.Strategy).Int("symbols", len(snap)).Int("minute_bars", total).
			Msg("event_kernel: 日内分钟快照已预热（K3 切片 E）")
	}

	if len(needs.factors) == 0 {
		return intradaySnapshot, nil
	}
	// 暖机窗口：ts_delay / ts_mean 要跨过 run 起点（同引擎口径）。
	warmReq := req
	warmReq.StartDate = start.AddDate(0, 0, -backtest.FactorDeriveWarmupDays).Format(routeDateLayout)
	warmBars, err := barSource.DailyBars(ctx, warmReq)
	if err != nil {
		return nil, fmt.Errorf("event_kernel: 策略 %q 取因子暖机行情失败: %w", req.Strategy, err)
	}
	warmOHLCV := ohlcvBySymbol(warmBars)
	if rs, ok := barSource.(dailyRowSource); ok {
		warmRows, err := rs.DailyRows(ctx, warmReq)
		if err != nil {
			return nil, fmt.Errorf("event_kernel: 策略 %q 取因子暖机原始日线失败: %w", req.Strategy, err)
		}
		applyDailyExtras(warmOHLCV, indexDailyRows(warmRows))
	}
	cross, names, err := backtest.DeriveFactorCrossSections(
		req.Strategy, needs.factors, warmOHLCV, axis, fundamentals, logger)
	if err != nil {
		return nil, fmt.Errorf("event_kernel: 策略 %q 派生因子失败: %w", req.Strategy, err)
	}
	if len(cross) == 0 {
		return nil, fmt.Errorf(
			"event_kernel: 策略 %q 声明的必需因子 %v 全部派生失败（输入缺失或定义不可派生）"+
				"—— 拒绝让策略在空因子供给上跑出一份结果", req.Strategy, needs.factors)
	}
	if len(cross) < len(needs.factors) {
		logger.Warn().Str("strategy", req.Strategy).Strs("derived", names).
			Msg("event_kernel: 部分必需因子未能派生（与批式引擎同口径：策略按可用因子加权）")
	}
	index := factorIndex(cross)
	provider.SetFactorReader(func(f cdom.FactorType, date time.Time, symbol string) (float64, bool) {
		byDay, ok := index[f]
		if !ok {
			return 0, false
		}
		values, ok := byDay[dayOf(date).Format("2006-01-02")]
		if !ok {
			return 0, false
		}
		v, ok := values[symbol]
		return v, ok
	})
	return intradaySnapshot, nil
}

// ohlcvBySymbol 把 bar 流转成按 symbol 分组、按日升序的 OHLCV 序列（因子派生输入）。
func ohlcvBySymbol(bars []market.MarketBar) map[string][]domain.OHLCV {
	out := make(map[string][]domain.OHLCV)
	for _, bar := range bars {
		sym := bar.Symbol()
		out[sym] = append(out[sym], barToOHLCV(bar))
	}
	for sym := range out {
		sort.SliceStable(out[sym], func(i, j int) bool {
			return out[sym][i].Date.Before(out[sym][j].Date)
		})
	}
	return out
}

// factorIndex 把派生结果改键为「因子 → 日期字符串 → 标的」，供逐日 O(1) 读取。
func factorIndex(
	cross map[cdom.FactorType]map[time.Time]map[string]float64,
) map[cdom.FactorType]map[string]map[string]float64 {
	out := make(map[cdom.FactorType]map[string]map[string]float64, len(cross))
	for f, byDay := range cross {
		days := make(map[string]map[string]float64, len(byDay))
		for day, values := range byDay {
			days[dayOf(day).Format("2006-01-02")] = values
		}
		out[f] = days
	}
	return out
}

// groupBarsBySymbol 把 bar 流按 symbol 分组（组内按日升序），并给出稳定的
// run 宇宙与交易日轴。
func groupBarsBySymbol(bars []market.MarketBar) (map[string][]market.MarketBar, []string, []time.Time) {
	grouped := make(map[string][]market.MarketBar)
	daySet := make(map[time.Time]struct{})
	for _, bar := range bars {
		sym := bar.Symbol()
		grouped[sym] = append(grouped[sym], bar)
		daySet[dayOf(time.UnixMilli(bar.TimestampUTCms()))] = struct{}{}
	}
	symbols := make([]string, 0, len(grouped))
	for sym := range grouped {
		sort.SliceStable(grouped[sym], func(i, j int) bool {
			return grouped[sym][i].TimestampUTCms() < grouped[sym][j].TimestampUTCms()
		})
		symbols = append(symbols, sym)
	}
	sort.Strings(symbols)

	axis := make([]time.Time, 0, len(daySet))
	for d := range daySet {
		axis = append(axis, d)
	}
	sort.Slice(axis, func(i, j int) bool { return axis[i].Before(axis[j]) })
	return grouped, symbols, axis
}

// toOHLCV 把 MarketBar 转成策略可见 OHLCV，并用原始日线行补上 MarketBar
// 不携带的 Turnover / TradeDays（缺失 ≠ 0：查不到就保持 nil，不写 0）。
func (s *strategySignalSource) toOHLCV(bar market.MarketBar) domain.OHLCV {
	out := barToOHLCV(bar)
	if days := s.extras[out.Symbol]; days != nil {
		if raw, ok := days[out.Date.Format(routeDateLayout)]; ok {
			out.Turnover = raw.Turnover
			out.TradeDays = raw.TradeDays
		}
	}
	return out
}

// loadDailyExtras 取本 run 的原始日线行并按 (symbol, 日期) 建索引。
// 取数面不提供原始行时返回 nil（下游按「未披露」处理，不失败）。
func loadDailyExtras(ctx context.Context, bars event.BarSource, req cengine.BacktestRequest) (map[string]map[string]market.OHLCV, error) {
	rs, ok := bars.(dailyRowSource)
	if !ok {
		return nil, nil
	}
	rows, err := rs.DailyRows(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("event_kernel: 策略 %q 取原始日线（Turnover/TradeDays）失败: %w", req.Strategy, err)
	}
	return indexDailyRows(rows), nil
}

// indexDailyRows 把原始日线行按「symbol → yyyy-mm-dd → 行」建索引。
func indexDailyRows(rows []market.OHLCV) map[string]map[string]market.OHLCV {
	out := make(map[string]map[string]market.OHLCV)
	for _, row := range rows {
		days := out[row.Symbol]
		if days == nil {
			days = make(map[string]market.OHLCV)
			out[row.Symbol] = days
		}
		days[dayOf(row.Date).Format(routeDateLayout)] = row
	}
	return out
}

// applyDailyExtras 给 OHLCV 序列补上 Turnover / TradeDays（因子暖机行情用）。
func applyDailyExtras(series map[string][]domain.OHLCV, extras map[string]map[string]market.OHLCV) {
	for sym, bars := range series {
		days := extras[sym]
		if days == nil {
			continue
		}
		for i := range bars {
			if raw, ok := days[bars[i].Date.Format(routeDateLayout)]; ok {
				bars[i].Turnover = raw.Turnover
				bars[i].TradeDays = raw.TradeDays
			}
		}
	}
}

// barToOHLCV 把规范层 `MarketBar` 转成策略可见的 `domain.OHLCV`。
//
// Turnover / TradeDays 留 nil：`MarketBar` 不携带这两列，缺失 ≠ 0。
// 需要这两列时由调用方经 toOHLCV / applyDailyExtras 从原始日线行补上。
func barToOHLCV(bar market.MarketBar) domain.OHLCV {
	return domain.OHLCV{
		Symbol:    bar.Symbol(),
		Date:      dayOf(time.UnixMilli(bar.TimestampUTCms())),
		Open:      bar.Open(),
		High:      bar.High(),
		Low:       bar.Low(),
		Close:     bar.Close(),
		Volume:    bar.Volume(),
		Frequency: bar.Frequency(),
		VisibleAt: bar.VisibleAt(),
	}
}

// numericValue 把信号元数据里的数值折成 float64（策略在进程内构造，主流是
// float64；其余数值类型一并接受，字符串 / 结构体一律判为非数值）。
func numericValue(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	default:
		return 0, false
	}
}

// dayOf 把时间折成 UTC 当日零点（与事件内核 / 批式引擎同一刻度）。
func dayOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
