package main

// CORE-V2-P1C-DELISTED-UNIVERSE：回测票池必须「按当天在市」过滤 —— 退市票在
// 退市**之前**要一直留在池子里，退市之后必须从池子里消失。
//
// 这条不变式是幸存者偏差唯一的解药。只做「剔除已退市」不算修好：回测 2020 年
// 时看到的是 2026 年的上市名单，期间退市的票连同它们最惨的那段行情一起消失，
// 收益被系统性高估，而且**高估多少从结果里看不出来**。所以这里要的是双向的
// 真实运行证据：退市前「在池子里且真的买得到」，退市后「不在池子里、也开不出
// 新仓位」。
//
// 门控：**常态跑**，不设开关。这条用例只依赖内存行情 + 进程内引擎（0.04s 级），
// 没有进不了 CI 的理由；而「未设开关即 SKIP」等于没人守 —— 将来有人把
// `SetListingWindows` 的接线摘掉，CI 也不会红。`V2_DELISTED_IT` 已移除，
// 需要临时排除时用 `-run` 选择器。

import (
	"context"
	"fmt"
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/fees"

	"tellurion/pkg/backtest"
	"tellurion/pkg/domain"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	"tellurion/pkg/strategy"
)

const (
	// p1cAliveSymbol 全程在市，用作「票池非空」的对照 —— 退市票被剔掉之后
	// 池子不能靠它一起塌成空集，否则第二段就只能证明「没数据」而不是「被过滤」。
	p1cAliveSymbol = "600001.SH"
	// p1cDelistedSymbol 在回测区间中途退市。
	p1cDelistedSymbol = "600009.SH"

	p1cDelistDate      = "2021-06-01"
	p1cAfterDelistDate = "2021-06-02"

	p1cRunStart = "2021-04-01"
	p1cRunEnd   = "2021-06-11"
	// 第二段的起点严格晚于退市日：同一只票、同一份行情，只让上市日历换掉结论。
	p1cPostDelistRunStart = "2021-07-01"
	p1cPostDelistRunEnd   = "2021-07-30"
)

func TestP1C_DelistedUniverse(t *testing.T) {
	tradingDays, barsA := p1cFixture(p1cDate(p1cDelistDate))
	// 第二段的行情**刻意保留退市之后的行**：若不给这些行，用例会因为「退市后
	// 根本没有数据」而变绿 —— 那证明的是数据缺失，不是上市日历参与了筛选。
	// 剔除必须来自日历，这是本段唯一的自变量。
	_, barsB := p1cFixture(p1cDate(p1cPostDelistRunEnd))

	delist := p1cDate(p1cDelistDate)
	listing := map[string]backtest.ListingWindow{
		p1cAliveSymbol:    {List: p1cDate("2015-01-01")},
		p1cDelistedSymbol: {List: p1cDate("2010-01-01"), Delist: &delist},
	}
	pool := []string{p1cAliveSymbol, p1cDelistedSymbol}

	// ─── 第一段：退市日落在区间内 ───────────────────────────────────────
	probeA := p1cNewProbe()
	engA := p1cNewEngine(t, barsA, tradingDays, listing)
	respA := p1cRun(t, engA, p1cRegisterProbe(t, probeA), pool, p1cRunStart, p1cRunEnd)
	requireCompleted(t, respA, "第一段（退市日落在区间内）")

	// (a) 退市票在退市前必须出现在票池里。UniverseMaxSize 只说明「池子不空」，
	// 证明不了退市票在不在，所以真正的判据是逐日名单。
	require.NotNil(t, respA.UniverseMaxSize,
		"UniverseMaxSize 是 nil —— 引擎没把票池统计带出日循环，本用例无法判断池子规模")
	assert.Greater(t, *respA.UniverseMaxSize, 0,
		"整轮回测没有任何一个交易日的票池非空：票池解析失效，退市票在不在池子里无从谈起")

	snapA := probeA.snapshot()
	preDays := p1cDaysInRange(snapA, "0000-01-01", p1cDelistDate)
	require.NotEmpty(t, preDays, "第一段没有观测到任何退市前的交易日 —— 用例的观测面本身没生效")
	missing := p1cDaysWithout(snapA, preDays, p1cDelistedSymbol)
	assert.Empty(t, missing,
		"退市票在退市**之前**必须每一个交易日都在票池里，缺了这些天：%v —— "+
			"漏掉任何一天，回测看到的就不是当时的市况，正是要修的幸存者偏差本身", missing)

	// 在池子里还不算数：还得真买得到，否则「可交易」只是名单上的一个字符串。
	tradesBefore := p1cTradesOn(respA, p1cDelistedSymbol, true, "0000-01-01", p1cDelistDate)
	assert.NotEmpty(t, tradesBefore,
		"退市票在退市前没有任何买入成交 —— 在池子里买不到，等于没证明它当时是可交易的")

	// (b) 退市之后不能再开出新仓位。强平退市持仓是另一条腿（走的是 Close
	// 方向），不在这里的统计口径内。
	tradesAfter := p1cTradesOn(respA, p1cDelistedSymbol, true, p1cAfterDelistDate, "9999-12-31")
	assert.Empty(t, tradesAfter,
		"退市票在退市之后仍有 %d 笔买入成交 —— 已摘牌的票还能开新仓，回测会凭空造出退市后的收益", len(tradesAfter))

	// ─── 第二段：区间整体落在退市日之后 ────────────────────────────────
	// 同一个票池、同一条行情轴，差别只有「上市日历参不参与筛选」。这一段是 (b)
	// 最干净的形式：池子非空（对照票仍在）、成交照常有，但退市票一天都不该出现。
	probeB := p1cNewProbe()
	engB := p1cNewEngine(t, barsB, tradingDays, listing)
	respB := p1cRun(t, engB, p1cRegisterProbe(t, probeB), pool, p1cPostDelistRunStart, p1cPostDelistRunEnd)
	requireCompleted(t, respB, "第二段（区间整体在退市之后）")

	snapB := probeB.snapshot()
	postDays := p1cDaysInRange(snapB, "0000-01-01", "9999-12-31")
	require.NotEmpty(t, postDays, "第二段没有观测到任何交易日 —— 用例的观测面本身没生效")
	appearedB := p1cDaysWith(snapB, postDays, p1cDelistedSymbol)
	assert.Empty(t, appearedB,
		"区间整体落在退市之后，退市票却仍在票池里出现了 %d 个交易日（例：%v）—— 上市日历没参与筛选",
		len(appearedB), firstN(appearedB, 3))

	tradesB := p1cTradesOn(respB, p1cDelistedSymbol, false, "0000-01-01", "9999-12-31")
	assert.Empty(t, tradesB,
		"区间整体在退市之后，退市票仍有 %d 笔成交 —— 票池过滤没生效", len(tradesB))

	require.NotNil(t, respB.UniverseMaxSize, "第二段的 UniverseMaxSize 是 nil —— 无法核对池子规模")
	assert.Equal(t, 1, *respB.UniverseMaxSize,
		"第二段票池规模应为 1（只剩对照票），实际 %d —— 退市票没被剔除，或对照票被误剔",
		*respB.UniverseMaxSize)

	// (c) 证据只记录在测试输出里：本仓没有 docs/evidence 一类生成物约定，
	// 往仓里写运行产物会把「跑过一次」变成需要清理的脏文件。
	inUniverseBefore := len(preDays) - len(missing)
	inUniverseAfter := len(p1cDaysWith(snapA, p1cDaysInRange(snapA, p1cAfterDelistDate, "9999-12-31"), p1cDelistedSymbol)) +
		len(appearedB)
	evidence := fmt.Sprintf(
		"delisted_evidence run_id=%s in_universe_before=%d in_universe_after=%d trades_before=%d trades_after=%d post_delist_run_id=%s",
		respA.ID, inUniverseBefore, inUniverseAfter, len(tradesBefore), len(tradesAfter)+len(tradesB), respB.ID)
	t.Logf("%s", evidence)
	require.NotEmpty(t, evidence, "证据行不能为空")
}

// ─── 夹具 ──────────────────────────────────────────────────────────────

func p1cDate(s string) time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return d
}

// p1cFixture 造一段全域行情轴（2021-04-01 .. 2021-07-30）。delistedUntil 是
// 退市票最后一根 K 线的日期：第一段传摘牌日（真实数据的形状 —— 退市后就没有
// 行情了），第二段传区间末（刻意留着退市后的行，见调用处的理由）。
//
// 价格刻意涨跌交替：单调上涨的合成行情会让权益曲线没有下跌日，Sortino 的分母
// 退化成 0 后被判成 garbage_metric，回测状态变成 invalid —— 那样本用例验证的
// 就是指标数值卫生，而不是票池口径。
func p1cFixture(delistedUntil time.Time) ([]time.Time, map[string][]domain.OHLCV) {
	start := p1cDate("2021-04-01")
	const totalDays = 121 // 2021-04-01 .. 2021-07-30

	tradingDays := make([]time.Time, 0, totalDays)
	for i := 0; i < totalDays; i++ {
		tradingDays = append(tradingDays, start.AddDate(0, 0, i))
	}

	bars := map[string][]domain.OHLCV{
		p1cAliveSymbol:    p1cBars(p1cAliveSymbol, tradingDays, p1cDate(p1cPostDelistRunEnd)),
		p1cDelistedSymbol: p1cBars(p1cDelistedSymbol, tradingDays, delistedUntil),
	}
	return tradingDays, bars
}

func p1cBars(symbol string, tradingDays []time.Time, until time.Time) []domain.OHLCV {
	out := make([]domain.OHLCV, 0, len(tradingDays))
	prevClose := 10.0
	for i, d := range tradingDays {
		if d.After(until) {
			break
		}
		open := prevClose
		closePx := 10.0 + 0.4*math.Sin(float64(i)/6.0) + 0.001*float64(i)
		high := math.Max(open, closePx) * 1.004
		low := math.Min(open, closePx) * 0.996
		out = append(out, domain.OHLCV{
			Symbol:   symbol,
			Date:     d,
			Open:     open,
			High:     high,
			Low:      low,
			Close:    closePx,
			Volume:   1_000_000,
			Turnover: ptrF64((open + closePx) / 2 * 1_000_000),
		})
		prevClose = closePx
	}
	return out
}

// p1cNewEngine 装配一份最小但真实的回测引擎：内存行情 + 风控管理器 + 上市日历。
//
// 风控必须显式装配：缺省时引擎会回退到外部 risk-service，测试环境里那是一次
// 连接超时，结果是 0 成交 —— 「退市前买得到」这条正证据会以「没有成交」的
// 形式假失败，而失败原因看起来像是票池的问题。
func p1cNewEngine(t *testing.T, bars map[string][]domain.OHLCV, tradingDays []time.Time,
	listing map[string]backtest.ListingWindow) *backtest.Engine {
	t.Helper()

	prov := marketdata.NewInMemoryProvider()
	for sym, series := range bars {
		prov.LoadOHLCV(sym, series)
	}
	prov.SetTradingDays(tradingDays)
	prov.LoadStocks([]domain.Stock{
		{Symbol: p1cAliveSymbol, Name: "STK-" + p1cAliveSymbol, ListDate: p1cDate("2015-01-01")},
		{Symbol: p1cDelistedSymbol, Name: "STK-" + p1cDelistedSymbol, ListDate: p1cDate("2010-01-01")},
	})

	v := viper.New()
	v.Set("backtest.initial_capital", 1_000_000.0)
	v.Set("backtest.commission_rate", fees.DefaultCommissionRate)
	v.Set("backtest.slippage_rate", fees.DefaultSlippageRate)
	v.Set("backtest.risk_free_rate", 0.03)
	v.Set("backtest.seed", 42)

	eng, err := backtest.NewEngine(v, prov, zerolog.Nop())
	if err != nil {
		t.Fatalf("NewEngine 失败：%v", err)
	}
	eng.LoadOHLCVInMemory(bars)

	rm, err := risk.NewRiskManager(risk.RiskManagerConfig{
		TargetVolatility:    0.15,
		MaxPositionWeight:   0.10,
		MinPositionWeight:   0.01,
		ATRPeriod:           14,
		BaseMultiplier:      2.0,
		BullMultiplier:      1.5,
		BearMultiplier:      3.0,
		SidewaysMultiplier:  2.0,
		TakeProfitMult:      3.0,
		VolLookbackDays:     60,
		AnnualizationFactor: math.Sqrt(252),
		FastMAPeriod:        50,
		SlowMAPeriod:        200,
		RegimeVolLookback:   120,
	}, zerolog.Nop())
	if err != nil {
		t.Fatalf("risk.NewRiskManager 失败：%v", err)
	}
	eng.SetRiskManager(rm)

	eng.SetListingWindows(listing)
	return eng
}

func p1cRun(t *testing.T, eng *backtest.Engine, strategyName string, pool []string, start, end string) backtest.BacktestResponse {
	t.Helper()

	resp, err := eng.RunBacktest(context.Background(), backtest.BacktestRequest{
		Strategy:       strategyName,
		StockPool:      pool,
		StartDate:      start,
		EndDate:        end,
		InitialCapital: 1_000_000,
		RiskFreeRate:   ptrF64(0.03),
	})
	if err != nil {
		t.Fatalf("回测失败（%s .. %s）：%v", start, end, err)
	}
	return *resp
}

// requireCompleted 把「没跑完」和「跑完但无效」都挡在前面：票池口径的结论
// 只有在回测真的跑成一次观测时才有意义。
func requireCompleted(t *testing.T, resp backtest.BacktestResponse, stage string) {
	t.Helper()
	if resp.Status != backtest.StatusCompleted {
		t.Fatalf("%s回测不成立：status=%s invalid_reasons=%v err=%s",
			stage, resp.Status, resp.InvalidReasons, resp.Error)
	}
}

// ─── 逐日票池观测面 ────────────────────────────────────────────────────

// p1cUniverseProbe 记录「引擎每个交易日交给策略的票名单」。
//
// 引擎不对外暴露 eligibleUniverse 的逐日结果，而策略拿到的行情恰好是从当日
// 票池裁出来的 —— 记下这份名单，等于直接观测「今天谁在池子里」，不必从成交
// 倒推（成交受风控、资金约束，退市票没成交并不等于它不在池子里）。
type p1cUniverseProbe struct {
	mu   sync.Mutex
	days map[string]map[string]bool
}

func p1cNewProbe() *p1cUniverseProbe {
	return &p1cUniverseProbe{days: make(map[string]map[string]bool)}
}

func (p *p1cUniverseProbe) record(day time.Time, symbols []string) {
	key := day.Format("2006-01-02")
	p.mu.Lock()
	defer p.mu.Unlock()

	set := p.days[key]
	if set == nil {
		set = make(map[string]bool, len(symbols))
		p.days[key] = set
	}
	for _, s := range symbols {
		set[s] = true
	}
}

func (p *p1cUniverseProbe) snapshot() map[string]map[string]bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	out := make(map[string]map[string]bool, len(p.days))
	for day, set := range p.days {
		cp := make(map[string]bool, len(set))
		for s := range set {
			cp[s] = true
		}
		out[day] = cp
	}
	return out
}

// p1cDaysInRange 取落在 [from, to] 的观测日。键都是 YYYY-MM-DD，字典序即时间序。
func p1cDaysInRange(snap map[string]map[string]bool, from, to string) []string {
	out := make([]string, 0, len(snap))
	for day := range snap {
		if day >= from && day <= to {
			out = append(out, day)
		}
	}
	sort.Strings(out)
	return out
}

// p1cDaysWithout 返回给定日期里**没有**出现该票的那些天。
func p1cDaysWithout(snap map[string]map[string]bool, days []string, symbol string) []string {
	out := make([]string, 0, len(days))
	for _, day := range days {
		if !snap[day][symbol] {
			out = append(out, day)
		}
	}
	return out
}

// p1cDaysWith 返回给定日期里**出现**了该票的那些天。
func p1cDaysWith(snap map[string]map[string]bool, days []string, symbol string) []string {
	out := make([]string, 0, len(days))
	for _, day := range days {
		if snap[day][symbol] {
			out = append(out, day)
		}
	}
	return out
}

// firstN 只用于把失败信息里的样例日期截短（全量日期列表没人读）。
func firstN(days []string, n int) []string {
	if len(days) <= n {
		return days
	}
	return days[:n]
}

// p1cTradesOn 按标的、方向与日期区间筛成交。
func p1cTradesOn(resp backtest.BacktestResponse, symbol string, longOnly bool, from, to string) []cdom.Trade {
	out := make([]cdom.Trade, 0, len(resp.Trades))
	for _, tr := range resp.Trades {
		if tr.Symbol != symbol {
			continue
		}
		if longOnly && tr.Direction != cdom.DirectionLong {
			continue
		}
		day := tr.Timestamp.Format("2006-01-02")
		if day < from || day > to {
			continue
		}
		out = append(out, tr)
	}
	return out
}

// ─── 探测策略 ──────────────────────────────────────────────────────────

// p1cProbeStrategy 只做两件事：把当日票名单记下来，并对尚未持仓的标的发买入
// 信号。发信号是必要的 —— 只有真的尝试过买入，才能区分「不在池子里」和
// 「在池子里但没买」。
type p1cProbeStrategy struct {
	name  string
	probe *p1cUniverseProbe
}

var p1cStrategySeq int64

// p1cRegisterProbe 注册一份探测策略并返回它的名字。
//
// 名字带进程内自增序号：注册表是全局的，同名二次注册会报错，而 -count=2
// 之类的重复执行不该因为「名字已存在」这种脚手架原因变红。
func p1cRegisterProbe(t *testing.T, probe *p1cUniverseProbe) string {
	t.Helper()

	name := fmt.Sprintf("p1c_delisted_universe_probe_%d", atomic.AddInt64(&p1cStrategySeq, 1))
	err := strategy.GlobalRegisterFactory(func() strategy.Strategy {
		return &p1cProbeStrategy{name: name, probe: probe}
	})
	if err != nil {
		t.Fatalf("注册票池探测策略失败：%v", err)
	}
	return name
}

func (s *p1cProbeStrategy) Name() string { return s.name }

func (s *p1cProbeStrategy) Description() string {
	return "CORE-V2-P1C 票池探测：记录每日票池名单，并对未持仓标的发买入信号"
}

func (s *p1cProbeStrategy) Parameters() []strategy.Parameter { return nil }

func (s *p1cProbeStrategy) Configure(map[string]interface{}) error { return nil }

func (s *p1cProbeStrategy) Weight(strategy.Signal, float64) float64 { return 0.1 }

func (s *p1cProbeStrategy) Cleanup() {}

func (s *p1cProbeStrategy) GenerateSignals(
	_ context.Context, bars map[string][]domain.OHLCV, portfolio *domain.Portfolio,
) ([]strategy.Signal, error) {
	day := time.Time{}
	symbols := make([]string, 0, len(bars))
	for sym, series := range bars {
		if len(series) == 0 {
			continue
		}
		symbols = append(symbols, sym)
		if last := series[len(series)-1].Date; last.After(day) {
			day = last
		}
	}
	sort.Strings(symbols)
	if !day.IsZero() {
		s.probe.record(day, symbols)
	}

	signals := make([]strategy.Signal, 0, len(symbols))
	for _, sym := range symbols {
		if p1cHeld(portfolio, sym) {
			continue
		}
		signals = append(signals, strategy.Signal{Symbol: sym, Action: "buy", Strength: 0.5})
	}
	return signals, nil
}

func p1cHeld(portfolio *domain.Portfolio, symbol string) bool {
	if portfolio == nil || portfolio.Positions == nil {
		return false
	}
	pos, ok := portfolio.Positions[symbol]
	return ok && pos.Quantity > 0
}
