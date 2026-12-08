package backtest

// 权重回放执行路径 —— `strategy=weight_replay` 在 **Go 内核（日频引擎）** 里的执行入口。
//
// 背景（CORE-V3-K3-AUTHORITY-SWITCH，2026-12-09 口径裁定）：`batch_event_diff`
// 要拿同一份 `RunSpec.signals`（目标权重信号流）分别喂给两条执行机制 ——
// 事件腿走 `kernel:"event_kernel"`（`pkg/event`），batch 腿此前**没有**能消费
// `signals` 的入口（Go 内核只走策略注册表路径），于是 diff 的「batch 侧」缺失。
// 本文件补的就是这条缺口：把同一份目标权重流交给 Go 内核既有的 `tracker`
// （撮合 / 现金 / T+1 / 费率）去执行，与事件内核形成「同输入、两机制」的可比对拍。
//
// 口径（与事件内核逐条对齐，见 pkg/event/adapter_daily.go）：
//   - 目标仓位 = **组合级** `weight × 组合总权益`（不是 `本金/N` 分摊：分摊会让
//     目标仓位整体放大 N 倍，与事件内核从公式层就不可比）；
//   - 成交价 = 当日 `bar.Close`（`same_close`），滑点 0（事件内核 CostModel 默认
//     滑点即 0；两侧必须同参）；
//   - 费率 = 监管默认口径（`fees.DefaultCommissionRate` + `contracts.DefaultTradingConfig()`
//     + 滑点 0），与事件内核 `fees.ApplyDefaults()` 解析出的费率表逐参一致；
//   - 制度规则（整手 / 涨跌停 / 参与率）走**唯一规则集** `pkg/tradingrule`，
//     与事件内核 `Matcher` 取同一套判据（上市天数缺失按「成熟股」处理，避免把
//     未知当新股放宽档位）；
//   - 先卖后买：卖出释放的现金供买入腿使用（与事件内核 `planOrders` 同序）。
//
// 非目标：本文件**不 import `pkg/backtest/metrics`**（`internal/repoguard` 冻结了
// 允许 import metrics 的文件面）——它只把权益曲线与成交交回去，绩效指标由
// engine.go 的 `runWeightReplay` 用唯一实现 `metrics.GenerateBacktestResult` 补齐。
// 本路径也不做 ST 风险警示日常买入限额（事件内核同样不做），两条腿的制度口径一致。

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/rs/zerolog"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/fees"
	apperrors "github.com/ruoxizhnya/tellurion-kit/errors"

	"tellurion/pkg/backtest/tracker"
	"tellurion/pkg/domain"
	"tellurion/pkg/execution"
	"tellurion/pkg/tradingrule"
)

// WeightReplayStrategy 是 Go 内核里「目标权重回放」的 RunSpec.strategy 名。
//
// 必须与 `pkg/event.WeightReplayStrategy` 逐字一致：batch 腿与 event 腿吃的是
// 同一份 signals，只是执行机制不同；把两处的策略名各写一个值，会让「同一输入」
// 在路由层就分叉。
const WeightReplayStrategy = "weight_replay"

// weightReplayLiquidityFactor 是参与率上限（占当日成交量比例），与 tracker 默认
// 0.1、事件内核 `Matcher` 默认 0.1 同值。
const weightReplayLiquidityFactor = 0.1

// weightReplayStockPool 校验 weight_replay 的输入边界并返回信号标的集合。
//
// 三条 fail-closed（与事件内核 `Kernel.RunBacktest` 同口径）：
//   - signals 为空 ⇒ 拒绝（否则只会跑出一条现金曲线，把「没跑」写成「跑完了」）；
//   - fill_timing 非 same_close ⇒ 拒绝（本路径按当日收盘成交，声明别的口径就是
//     「以为在测 X 其实在测 Y」）；
//   - 空 symbol ⇒ 拒绝。
func weightReplayStockPool(req BacktestRequest) ([]string, error) {
	if len(req.Signals) == 0 {
		return nil, apperrors.New(apperrors.ErrCodeInvalidInput,
			"weight_replay 需要非空 signals（目标权重信号流）；没有信号时它只会产出一条现金曲线（拒绝，不冒充一次回测）").
			WithOperation("RunBacktest")
	}
	if timing := req.EffectiveFillTiming(); timing != FillTimingSameClose {
		return nil, apperrors.New(apperrors.ErrCodeInvalidInput,
			fmt.Sprintf("weight_replay 只支持 fill_timing=%q（按当日收盘成交），得到 %q —— 别的成交时点会让两侧不可比",
				FillTimingSameClose, timing)).
			WithOperation("RunBacktest")
	}
	seen := make(map[string]struct{}, len(req.Signals))
	out := make([]string, 0, len(req.Signals))
	for _, s := range req.Signals {
		if s.Symbol == "" {
			return nil, apperrors.New(apperrors.ErrCodeInvalidInput,
				"weight_replay: signals 里存在空 symbol").WithOperation("RunBacktest")
		}
		if _, ok := seen[s.Symbol]; ok {
			continue
		}
		seen[s.Symbol] = struct{}{}
		out = append(out, s.Symbol)
	}
	sort.Strings(out)
	return out, nil
}

// loadWeightReplayBars 逐标的取日频 bar（窗口 [start, end]）。
//
// 某标的在窗口内**一条 bar 都没有**即失败：静默跳过会让「取不到行情」与
// 「权重就是 0」在结果里无法区分（与事件内核取数同一纪律）。
func (e *Engine) loadWeightReplayBars(
	ctx context.Context, symbols []string, start, end time.Time,
) (map[string][]domain.OHLCV, error) {
	provider := e.effectiveProvider()
	if provider == nil {
		return nil, fmt.Errorf("weight_replay: 未装配行情 provider")
	}
	out := make(map[string][]domain.OHLCV, len(symbols))
	for _, sym := range symbols {
		bars, err := provider.GetOHLCV(ctx, sym, start, end)
		if err != nil {
			return nil, fmt.Errorf("weight_replay: 取 %s 的日线失败: %w", sym, err)
		}
		if len(bars) == 0 {
			return nil, fmt.Errorf("weight_replay: 信号标的 %s 在 %s..%s 内没有任何日线 bar —— 缺行情拒绝推进（缺失 ≠ 权重 0）",
				sym, start.Format("2006-01-02"), end.Format("2006-01-02"))
		}
		out[sym] = bars
	}
	return out, nil
}

// wrWeightPoint 是单标的一条目标权重（生效日 asOf）。
type wrWeightPoint struct {
	asOf   time.Time
	weight float64
}

// wrOrder 是一条待发委托（数量为绝对值，方向由所在 sells/buys 组决定）。
type wrOrder struct {
	symbol string
	qty    float64
}

// weightReplay 用目标权重信号流驱动 Go 内核的 tracker，产出权益曲线与成交。
//
// 返回的 values / trades 与事件内核 wire 同形，交给 engine.go 用唯一指标实现
// 补齐绩效。生命周期与事件内核 `RunDaily` 同构：逐交易日推进（多标的日历并集），
// 日初 T+1 滚动 → 组合权益估值 → 组合级目标手数 → 先卖后买 → 日终记权益。
func weightReplay(
	initialCapital float64,
	signals []contracts.SignalWeight,
	bars map[string][]domain.OHLCV,
	logger zerolog.Logger,
) ([]cdom.PortfolioValue, []cdom.Trade, error) {
	if initialCapital <= 0 {
		return nil, nil, fmt.Errorf("weight_replay: initial_capital 必须 > 0，得到 %v", initialCapital)
	}
	if len(bars) == 0 {
		return nil, nil, fmt.Errorf("weight_replay: 没有行情 bar")
	}
	series, err := parseWeightSeries(signals)
	if err != nil {
		return nil, nil, err
	}

	// 费率与事件内核逐参一致：监管默认佣金 + 默认交易成本表 + 滑点 0。
	// 成交价另由**同一个**执行成本核（pkg/execution 的唯一实现，配置同事件内核
	// 的 `domain.DefaultExecutionConfig()`）推出，见 wrApplySells/Buys —— 两条腿
	// 因此共用同一套滑点与 tick 规则，diff 只剩「记账机制」这一维差异。
	tr := tracker.NewTracker(initialCapital, fees.DefaultCommissionRate, 0, contracts.DefaultTradingConfig(), logger)
	costModel := execution.NewCostModel(domain.DefaultExecutionConfig())

	// 稳定排序每标的 bar，并给 tracker 灌一份占位简称表：weight_replay 不做 ST
	// 风险警示限额（事件内核也不做），用 symbol 自身作简称避免每笔买入逐条 Warn
	// 「名称未知」，但不改变「不做限额」这一事实。
	names := make(map[string]string, len(bars))
	symbols := make([]string, 0, len(bars))
	for sym, s := range bars {
		names[sym] = sym
		symbols = append(symbols, sym)
		sort.SliceStable(s, func(i, j int) bool { return s[i].Date.Before(s[j].Date) })
		bars[sym] = s
	}
	tr.SetStockNames(names)
	sort.Strings(symbols)

	prevClose := make(map[string]float64)

	for _, day := range wrSortedCalendar(bars) {
		// T+1 滚动先于任何撮合（日初把「昨日买入」变成「今日可卖」）。
		tr.SetAsOf(day)
		tr.AdvanceDay(day)

		// 当日收盘价 + 持仓缺价兜底用的 lastPrice（carry-forward，与事件内核同口径）。
		dayClose := make(map[string]float64, len(bars))
		for sym, s := range bars {
			if bar := wrBarOn(s, day); bar != nil {
				dayClose[sym] = bar.Close
			}
		}
		// 组合权益按「截至今日的已知价」估值（含停牌标的的最近价），先于调仓。
		totalValue := tr.GetPortfolioValue(wrLastPrices(dayClose, prevClose))

		active := wrActiveWeights(series, day)
		sells, buys := wrPlanOrders(tr, active, dayClose, totalValue)

		// 当日每标的的参与率预算（单标的单日只朝一个方向，无需分买卖两本账）。
		tradedToday := make(map[string]float64, len(sells)+len(buys))

		if err := wrApplySells(tr, costModel, day, prevClose, bars, sells, tradedToday); err != nil {
			return nil, nil, err
		}
		if err := wrApplyBuys(tr, costModel, day, prevClose, bars, buys, tradedToday); err != nil {
			return nil, nil, err
		}

		// 日终记权益（持仓缺价按 tracker 的 last-known 兜底）。
		tr.RecordDailyValue(day, wrLastPrices(dayClose, prevClose))

		// 昨收更新：供次日涨跌停判定。
		for sym, c := range dayClose {
			prevClose[sym] = c
		}
	}

	return tr.GetPortfolioValues(), tr.GetTrades(), nil
}

// wrApplySells 执行「卖出腿」：跌停不追卖、T+1 只卖日初可卖、参与率截断。
func wrApplySells(
	tr *tracker.Tracker, cost *execution.CostModel, day time.Time, prevClose map[string]float64,
	bars map[string][]domain.OHLCV,
	sells []wrOrder, tradedToday map[string]float64,
) error {
	for _, pl := range sells {
		bar := wrBarOn(bars[pl.symbol], day)
		if bar == nil {
			continue // 停牌日：该标的无 bar，不交易
		}
		price := bar.Close
		if wrHitLimitDown(prevClose, pl.symbol, price, bar, day) {
			continue // 跌停不追卖
		}
		qty := wrCapParticipation(pl.qty, bar.Volume, tradedToday[pl.symbol])
		if qty <= 0 {
			continue
		}
		// T+1：卖出不超过日初可卖（昨日及以前持仓）。
		pos, _ := tr.GetPosition(pl.symbol)
		var sellable float64
		if pos != nil {
			sellable = pos.QuantityYesterday
		}
		qty = math.Min(qty, sellable)
		if qty <= 0 {
			continue
		}
		// 成交价 = 与事件内核同一成本核算出的滑点价，再按 tick 取整（tracker
		// 侧滑点 0，不重复施加）。
		fillPrice := tradingrule.RoundToTick(cost.SlippagePrice(price, cdom.DirectionClose, qty, bar.Volume, bar.High, bar.Low))
		fill, err := tr.ExecuteTrade(pl.symbol, cdom.DirectionClose, qty, fillPrice, day, nil)
		if err != nil {
			// 与事件内核「约束拒绝则本笔不落账、继续」同语义：一条被拒的委托
			// 不该让整轮回测失败（tracker 内部已按 WARN 记录约束原因）。
			continue
		}
		tradedToday[pl.symbol] += fill.FilledQty
	}
	return nil
}

// wrApplyBuys 执行「买入腿」：涨停不追买、整手、现金约束（tracker 兜底）、参与率截断。
func wrApplyBuys(
	tr *tracker.Tracker, cost *execution.CostModel, day time.Time, prevClose map[string]float64,
	bars map[string][]domain.OHLCV,
	buys []wrOrder, tradedToday map[string]float64,
) error {
	for _, pl := range buys {
		bar := wrBarOn(bars[pl.symbol], day)
		if bar == nil {
			continue
		}
		price := bar.Close
		if wrHitLimitUp(prevClose, pl.symbol, price, bar, day) {
			continue // 涨停不追买
		}
		qty := wrCapParticipation(pl.qty, bar.Volume, tradedToday[pl.symbol])
		if qty <= 0 {
			continue
		}
		// 成交价 = 与事件内核同一成本核算出的滑点价，再按 tick 取整（tracker
		// 侧滑点 0，不重复施加）。
		fillPrice := tradingrule.RoundToTick(cost.SlippagePrice(price, cdom.DirectionLong, qty, bar.Volume, bar.High, bar.Low))
		fill, err := tr.ExecuteTrade(pl.symbol, cdom.DirectionLong, qty, fillPrice, day, nil)
		if err != nil {
			// 现金/制度约束拒绝：本笔不落账、继续（同事件内核 ApplyFill 拒绝语义）。
			continue
		}
		tradedToday[pl.symbol] += fill.FilledQty
	}
	return nil
}

// wrPlanOrders 按「组合级」目标权重算目标手数，返回先卖后买两组委托。
//
// 与事件内核 `planOrders` 同口径：目标市值 = `weight × 组合总权益`；买入量受
// **调仓前**现金约束（与事件内核一致，避免把尚未释放的卖出回款当成已到手）。
func wrPlanOrders(
	tr *tracker.Tracker, active map[string]float64, prices map[string]float64, totalValue float64,
) (sells, buys []wrOrder) {
	held := tr.GetAllPositions()
	symbols := make([]string, 0, len(active)+len(held))
	seen := make(map[string]struct{}, len(active))
	for sym := range active {
		symbols = append(symbols, sym)
		seen[sym] = struct{}{}
	}
	for sym := range held {
		if _, ok := seen[sym]; !ok {
			symbols = append(symbols, sym)
		}
	}
	sort.Strings(symbols)

	cash := tr.GetCash()
	for _, sym := range symbols {
		price, ok := prices[sym]
		if !ok || price <= 0 {
			continue // 当日无 bar：不交易
		}
		var targetQty float64
		if weight, has := active[sym]; has {
			targetQty = tradingrule.NormalizeQuantity(math.Floor(weight*totalValue/price), sym)
		}
		delta := targetQty - wrCurrentQty(tr, sym)
		switch {
		case delta < 0:
			sells = append(sells, wrOrder{symbol: sym, qty: -delta})
		case delta > 0:
			afford := tradingrule.NormalizeQuantity(math.Floor(cash/price), sym)
			if delta > afford {
				delta = afford
			}
			if delta > 0 {
				buys = append(buys, wrOrder{symbol: sym, qty: delta})
			}
		}
	}
	return sells, buys
}

// wrActiveWeights 返回在 day 生效的目标权重（每标的一条，as_of ≤ day 的最新一条）。
func wrActiveWeights(series map[string][]wrWeightPoint, day time.Time) map[string]float64 {
	out := make(map[string]float64, len(series))
	day = wrDayOf(day)
	for sym, pts := range series {
		best := -1
		var bestAsOf time.Time
		for i, p := range pts {
			asOf := wrDayOf(p.asOf)
			if asOf.After(day) {
				continue
			}
			if best < 0 || !asOf.Before(bestAsOf) {
				best = i
				bestAsOf = asOf
			}
		}
		if best >= 0 {
			out[sym] = pts[best].weight
		}
	}
	return out
}

// parseWeightSeries 把 wire 形状解析为「标的 → 按 as_of 升序的权重序列」并校验。
func parseWeightSeries(signals []contracts.SignalWeight) (map[string][]wrWeightPoint, error) {
	series := make(map[string][]wrWeightPoint)
	for i, s := range signals {
		if s.Symbol == "" {
			return nil, fmt.Errorf("weight_replay: signals[%d].symbol 为空", i)
		}
		if math.IsNaN(s.Weight) || math.IsInf(s.Weight, 0) || s.Weight < 0 || s.Weight > 1 {
			return nil, fmt.Errorf("weight_replay: signals[%d] symbol=%q 的 weight=%v 不在 [0,1]", i, s.Symbol, s.Weight)
		}
		asOf, err := time.Parse("2006-01-02", s.AsOf)
		if err != nil {
			return nil, fmt.Errorf("weight_replay: signals[%d] symbol=%q 的 as_of=%q 不是 ISO 日期: %w", i, s.Symbol, s.AsOf, err)
		}
		series[s.Symbol] = append(series[s.Symbol], wrWeightPoint{asOf: asOf, weight: s.Weight})
	}
	for sym := range series {
		pts := series[sym]
		sort.SliceStable(pts, func(a, b int) bool { return pts[a].asOf.Before(pts[b].asOf) })
		series[sym] = pts
	}
	return series, nil
}

// wrHitLimitUp 报告当日是否触及涨停（买不进）。无昨收（首根 bar）不判定。
func wrHitLimitUp(prevClose map[string]float64, sym string, price float64, bar *domain.OHLCV, day time.Time) bool {
	pc, seen := prevClose[sym]
	if !seen || pc <= 0 {
		return false
	}
	upper, _ := tradingrule.LimitPrices(pc, wrLimitRate(sym, bar, day))
	return price >= upper
}

// wrHitLimitDown 报告当日是否触及跌停（卖不出）。无昨收（首根 bar）不判定。
func wrHitLimitDown(prevClose map[string]float64, sym string, price float64, bar *domain.OHLCV, day time.Time) bool {
	pc, seen := prevClose[sym]
	if !seen || pc <= 0 {
		return false
	}
	_, lower := tradingrule.LimitPrices(pc, wrLimitRate(sym, bar, day))
	return price <= lower
}

// wrLimitRate 解析当日涨跌停档位（与事件内核 `Matcher` 同一判据）。
//
// 上市天数缺失按「成熟股」处理（默认 = 新股窗口上限），绝不把「不知道」当成
// 「上市 0 天的新股」而放宽到新股档位。
func wrLimitRate(sym string, bar *domain.OHLCV, day time.Time) float64 {
	tradeDays := tradingrule.DefaultNewStockDays
	if bar != nil && bar.TradeDays != nil {
		tradeDays = *bar.TradeDays
	}
	return tradingrule.ResolvePriceLimit(tradingrule.PriceLimitInput{
		Symbol:       sym,
		TradeDays:    tradeDays,
		NewStockDays: tradingrule.DefaultNewStockDays,
		AsOf:         day,
	}, tradingrule.DefaultPriceLimitConfig())
}

// wrCapParticipation 把委托量截到当日剩余参与率预算（floor(volume × 0.1) − 已成交）。
func wrCapParticipation(qty, volume, used float64) float64 {
	if qty <= 0 {
		return 0
	}
	if volume <= 0 {
		return qty // 无量数据时不截断（与「无法判定」一致，交由上层撮合）
	}
	budget := math.Floor(volume*weightReplayLiquidityFactor) - used
	if budget <= 0 {
		return 0
	}
	if qty > budget {
		return budget
	}
	return qty
}

// wrLastPrices 合并「当日收盘价」与「此前最近价」，供估值与日终记账使用停牌标的
// 的 carry-forward 价（避免持仓在被取值那天无痕消失）。
func wrLastPrices(dayClose, prevClose map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(prevClose)+len(dayClose))
	for sym, p := range prevClose {
		out[sym] = p
	}
	for sym, p := range dayClose {
		out[sym] = p
	}
	return out
}

// wrCurrentQty 返回当前持仓数量（无持仓为 0）。
func wrCurrentQty(tr *tracker.Tracker, sym string) float64 {
	pos, exists := tr.GetPosition(sym)
	if !exists || pos == nil {
		return 0
	}
	return pos.Quantity
}

// wrBarOn 返回某标的在给定交易日的 bar。
func wrBarOn(series []domain.OHLCV, day time.Time) *domain.OHLCV {
	want := wrDayOf(day)
	for i := range series {
		if wrDayOf(series[i].Date).Equal(want) {
			return &series[i]
		}
	}
	return nil
}

// wrSortedCalendar 返回多标的交易日并集（升序）。
func wrSortedCalendar(bars map[string][]domain.OHLCV) []time.Time {
	seen := make(map[time.Time]struct{})
	for _, series := range bars {
		for _, bar := range series {
			seen[wrDayOf(bar.Date)] = struct{}{}
		}
	}
	days := make([]time.Time, 0, len(seen))
	for d := range seen {
		days = append(days, d)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	return days
}

// wrDayOf 把时间折成 UTC 当日零点（bar.Date 与 signal.as_of 都是这个刻度）。
func wrDayOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
