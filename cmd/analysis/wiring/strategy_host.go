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
//     的目标；`sell`/close 置 0；没有 `target_weight` 的 buy 类信号 fail-closed
//     （事件内核没有 RiskManager / Strength 折算，凭空换算就是「以为在测 X 其实
//     在测 Y」）。未出现的标的不改变目标 —— 与静态 `SignalWeight` 的「一直生效
//     直到被覆盖」同语义，避免「策略今天没说话」被读成「清仓」。
//
// 覆盖范围（K3 切片 B）：**纯行情策略**（只读 OHLCV + Portfolio）。因子 /
// 基本面 / 估值 / 日内 / WASM 供给未接入，装配期按接口能力探测并 fail-closed
// 点名缺口 —— 不把「缺数据」跑成一份看起来正常的结果。补齐见 TASKS 的
// `CORE-V3-K3-AUTHORITY-SWITCH` 切片 E。
//
// 另两条如实登记的缺口（切片 E 处理）：
//   - `IndexCode` 的区间成分展开未接线：策略 run 必须给 `stock_pool`；
//   - `market.MarketBar` 不带 Turnover / TradeDays，宿主转出的 `domain.OHLCV`
//     这两个字段为 nil（缺失 ≠ 0）；依赖它们的策略不在切片 B 覆盖范围内。

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rs/zerolog"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/pkg/backtest"
	"tellurion/pkg/domain"
	"tellurion/pkg/event"
	"tellurion/pkg/strategy"
)

// targetWeightKey 是策略信号里目标权重的元数据键，与引擎侧
// `pkg/backtest.signalMetaTargetWeight` 逐字一致（两处是同一 wire 约定的读写面）。
const targetWeightKey = "target_weight"

// strategySignalSource 是事件内核的策略信号源（一次 run 一份）。
type strategySignalSource struct {
	provider     *strategy.LocalSignalProvider
	strategyName string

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

	logger zerolog.Logger
}

var _ event.SignalSource = (*strategySignalSource)(nil)

// newStrategySourceFactory 返回事件内核的策略宿主工厂。
//
// 装配期只做「把函数接上」；真正的策略解析 / 能力探测在每次 run 的工厂调用里
// 完成 —— 未注册策略或能力缺口在 run 入口就失败，而不是跑一半才发现。
func newStrategySourceFactory(logger zerolog.Logger) event.StrategySourceFactory {
	return func(ctx context.Context, req cengine.BacktestRequest, bars []market.MarketBar) (event.SignalSource, func(), error) {
		return newStrategySignalSource(ctx, req, bars, logger)
	}
}

// newStrategySignalSource 构造一次 run 的策略信号源并打开会话。
func newStrategySignalSource(ctx context.Context, req cengine.BacktestRequest, bars []market.MarketBar, logger zerolog.Logger) (event.SignalSource, func(), error) {
	if len(req.StockPool) == 0 {
		return nil, nil, fmt.Errorf(
			"event_kernel: 策略 %q 的 run 缺少 stock_pool —— 事件内核不猜宇宙"+
				"（index_code=%q 的区间成分展开尚未接线，见 CORE-V3-K3-AUTHORITY-SWITCH 切片 E）",
			req.Strategy, req.IndexCode)
	}
	if len(bars) == 0 {
		return nil, nil, fmt.Errorf("event_kernel: 策略 %q 在 %s..%s 没有可取行情",
			req.Strategy, req.StartDate, req.EndDate)
	}
	if err := ensureStrategyHostSupported(req.Strategy); err != nil {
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

	grouped, runUniverse, axis := groupBarsBySymbol(bars)
	if len(runUniverse) == 0 {
		return nil, nil, fmt.Errorf("event_kernel: 策略 %q 的 bar 流为空，无法构造票池", req.Strategy)
	}

	runID := req.RunID
	if runID == "" {
		runID = fmt.Sprintf("eventref-%s-%s-%s", req.Strategy, req.StartDate, req.EndDate)
	}

	provider := strategy.NewLocalSignalProvider(nil)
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
		provider:     provider,
		strategyName: req.Strategy,
		axis:         axis,
		runUniverse:  runUniverse,
		bars:         grouped,
		cursor:       make(map[string]int, len(grouped)),
		history:      make(map[string][]domain.OHLCV, len(grouped)),
		targets:      make(map[string]float64),
		logger:       logger,
	}
	release := func() {
		if err := provider.EndRun(context.Background(), runID); err != nil {
			logger.Warn().Err(err).Str("strategy", req.Strategy).Str("run_id", runID).
				Msg("event_kernel: 策略宿主会话关闭失败（实例状态可能未被清理）")
		}
	}
	return src, release, nil
}

// SignalsFor 实现 `event.SignalSource`：当日累积行情 → 策略信号 → 持久目标权重。
func (s *strategySignalSource) SignalsFor(ctx context.Context, snap event.PortfolioSnapshot) (map[string]float64, error) {
	day := dayOf(snap.Date)

	marketData, universe := s.accumulate(day)
	signals, err := s.provider.Signals(ctx, strategy.Scope{
		Strategy:    s.strategyName,
		RunUniverse: s.runUniverse,
		Universe:    universe,
		MarketData:  marketData,
		Portfolio:   portfolioFromSnapshot(snap),
	}, day)
	if err != nil {
		return nil, err
	}
	if err := s.applySignals(signals); err != nil {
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
				s.history[sym] = append(s.history[sym], barToOHLCV(series[i]))
			}
			i++
		}
		if i < len(series) && dayOf(time.UnixMilli(series[i].TimestampUTCms())).Equal(day) && series[i].IsTradable() {
			s.history[sym] = append(s.history[sym], barToOHLCV(series[i]))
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
func (s *strategySignalSource) applySignals(signals []strategy.Signal) error {
	for _, sig := range signals {
		if sig.Action == "hold" {
			continue
		}
		if sig.Symbol == "" {
			return fmt.Errorf("event_kernel: 策略 %q 产出了空 symbol 信号", s.strategyName)
		}
		w, ok, err := signalTargetWeight(sig)
		if err != nil {
			return fmt.Errorf("event_kernel: 策略 %q 的信号 %s 权重非法: %w", s.strategyName, sig.Symbol, err)
		}
		if !ok {
			return fmt.Errorf(
				"event_kernel: 策略 %q 的信号 %s（action=%q direction=%q）没有 %q 元数据 —— "+
					"事件内核只消费目标权重，没有 RiskManager / Strength 折算路径（拒绝把无权重买入跑成一次猜出来的仓位）",
				s.strategyName, sig.Symbol, sig.Action, sig.Direction, targetWeightKey)
		}
		s.targets[sig.Symbol] = w
	}
	return nil
}

// signalTargetWeight 返回信号的持久目标权重。
//
//   - 有 `target_weight`：必须是 [0,1] 的有限数（负权重 = 做空，事件内核不支持）；
//   - 无 `target_weight` 但是卖出 / close：目标 = 0（清仓，与批式引擎同语义）；
//   - 其它（buy 类、无权重）：ok=false，调用方 fail-closed 点名缺口。
func signalTargetWeight(sig strategy.Signal) (float64, bool, error) {
	raw, has := sig.Metadata[targetWeightKey]
	if has {
		w, ok := numericValue(raw)
		if !ok {
			return 0, false, fmt.Errorf("%s=%v 不是数值", targetWeightKey, raw)
		}
		if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 || w > 1 {
			return 0, false, fmt.Errorf("%s=%v 不在 [0,1]（事件内核只支持多头目标权重）", targetWeightKey, w)
		}
		return w, true, nil
	}
	if sig.Direction == cdom.DirectionClose || sig.Action == "sell" {
		return 0, true, nil
	}
	return 0, false, nil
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

// ensureStrategyHostSupported 装配期能力探测：切片 B 只覆盖纯行情策略。
//
// 探测对象是注册表里的原型实例（`Registry.Get` 的元数据用途，不是执行路径）。
// 命中任何一个「需要外部供给」的接口就 fail-closed 点名缺口 —— 让策略带着 nil
// 供给跑下去，等于把数据缺失伪装成策略结论。
func ensureStrategyHostSupported(name string) error {
	proto, err := strategy.DefaultRegistry.Get(name)
	if err != nil {
		return fmt.Errorf("event_kernel: 策略 %q 未注册（事件内核策略宿主查不到定义）: %w", name, err)
	}
	var gaps []string
	if _, ok := proto.(strategy.FactorAware); ok {
		gaps = append(gaps, "因子（FactorAware）")
	}
	if _, ok := proto.(strategy.FundamentalAware); ok {
		gaps = append(gaps, "基本面（FundamentalAware）")
	}
	if _, ok := proto.(strategy.ValuationAware); ok {
		gaps = append(gaps, "估值（ValuationAware）")
	}
	if _, ok := proto.(strategy.IntradayAware); ok {
		gaps = append(gaps, "日内特征（IntradayAware）")
	}
	if len(gaps) > 0 {
		return fmt.Errorf(
			"event_kernel: 策略 %q 需要 %s 供给，事件内核策略宿主尚未接入这些数据面"+
				"（切片 B 只覆盖纯行情策略；缺口见 CORE-V3-K3-AUTHORITY-SWITCH 切片 E）—— "+
				"拒绝带着空供给跑出一份结果",
			name, strings.Join(gaps, " / "))
	}
	return nil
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

// barToOHLCV 把规范层 `MarketBar` 转成策略可见的 `domain.OHLCV`。
//
// Turnover / TradeDays 留 nil：`MarketBar` 不携带这两列，缺失 ≠ 0。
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
