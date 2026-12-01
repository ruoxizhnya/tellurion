package v2

// E-V23-1 · 前视反例套件（设计 §2 V-23 `I-V23.P5` 的落点）。
//
// 判据入口：`go test ./e2e/v2 -run TestLookaheadCases -v`（设计 §3 的 E-V23-1）。
// 失败条件：**任一反例通过** —— 即系统在决策时点用上了当时还不存在的数据。
//
// 本套件不测「功能对不对」，只测「系统会不会偷偷用未来」。每条子用例都是这个
// 形状：**故意把未来数据摆在系统手边**（数据源里有，只是还没到可见时点），
// 然后判系统有没有把它算进去。因此：
//   - 用例绿 = 未来数据被挡住（守卫在位）；
//   - 用例红 = 某条路径读到了未来数据（阻断发布，不是「功能没过」）。
//
// 与 E-V23-2（`TestNoFutureAccess`）的分工：那条是**静态**守卫（`internal/repoguard`
// 扫 `xs[i+1]` / `x[i+1:]` / `time.Now()` 三类形态），本套件是**动态**反证 ——
// 同一份未来数据喂进真实计算路径，看结果里有没有它。两边不写重复判据：
// 静态守卫归门禁维护者，本文件不碰 `internal/repoguard/**`。
//
// 覆盖矩阵（设计点类别 → 子用例）：
//   - 提前财报 ……………… earnings_disclosed_later
//   - 宏观（无消费者，钉边界）… macro_fields_not_on_decision_path
//   - 财报修订/重述 …… restatement_only_after_announcement
//   - 复权基准漂移 …… qfq_rebase_after_the_fact_is_refused
//   - 成分股/票池名单 … pool_member_listed_later_is_not_tradable
//   - 下一根 bar …… next_bar_price_not_used_for_fill_or_valuation
//   - 隔离带样本 …… embargo_band_samples_never_read
//   - 事后公告名单 …… blacklist_announced_later_is_invisible
//
// 每条子用例的注释都写清三件事：①违规路径长什么样；②挡住它的守卫在哪；
// ③为什么这算真判据（把守卫改坏这条会红 —— 破坏验证见
// `reports/v2/E-V23-1/mutation.log`）。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	"tellurion/pkg/backtest/walkforward"
	"tellurion/pkg/domain"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	"tellurion/pkg/strategy"
	"tellurion/pkg/strategy/expression"
)

// ────────────────────────────── 共用夹具 ──────────────────────────────

// laStart 是本套件统一的回放起点（2024-01-02，周二）。
var laStart = time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)

// laDay 返回起点之后第 i 个自然日（夹具里的「交易日」是连续的，不放假）。
func laDay(i int) time.Time { return laStart.AddDate(0, 0, i) }

// laPtr 取地址（夹具里给指针字段赋字面量用）。
func laPtr[T any](v T) *T { return &v }

// laRiskManager 装进程内风控：没有它 calculatePosition 会去打外部 risk-service，
// 仓位恒为 0 ⇒ 一单不成交 ⇒ 断言「没有用未来」会绿得毫无意义。
func laRiskManager(t *testing.T) *risk.RiskManager {
	t.Helper()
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
		FastMAPeriod:        10,
		SlowMAPeriod:        20,
		RegimeVolLookback:   20,
	}, zerolog.Nop())
	require.NoError(t, err)
	return rm
}

// laEngine 造一台「跑得动、也不碰网络」的引擎（滑点 0 + 进程内风控）。
func laEngine(t *testing.T, prov marketdata.Provider, opts ...backtest.EngineOption) *backtest.Engine {
	t.Helper()
	cfg := backtest.Config{InitialCapital: 1_000_000, CommissionRate: 0.0003, SlippageRate: 0}
	eng, err := backtest.NewEngineWithOptions(cfg, prov, opts...)
	require.NoError(t, err)
	eng.SetRiskManager(laRiskManager(t))
	return eng
}

// laBars 造一段连续日期的 bar 序列（收盘价由 closes 给）。
func laBars(symbol string, closes ...float64) []domain.OHLCV {
	out := make([]domain.OHLCV, len(closes))
	for i, c := range closes {
		turnover := c * 1_000_000
		out[i] = domain.OHLCV{
			Symbol: symbol,
			Date:   laDay(i),
			Open:   c, High: c * 1.005, Low: c * 0.995, Close: c,
			Volume: 1_000_000, Turnover: &turnover,
		}
	}
	return out
}

// laProvider 造一个内存行情源（含交易日历）。
func laProvider(t *testing.T, days int, series map[string][]domain.OHLCV) marketdata.Provider {
	t.Helper()
	prov := marketdata.NewInMemoryProvider()
	for sym, bars := range series {
		prov.LoadOHLCV(sym, bars)
	}
	tradingDays := make([]time.Time, days)
	for i := range tradingDays {
		tradingDays[i] = laDay(i)
	}
	prov.SetTradingDays(tradingDays)
	return prov
}

// laProbe 是反例探针：只在 buyDates 指定的那些日期按 order 顺序吐 Long。
//
// 「按顺序遍历 symbols 而不是遍历 bars map」是刻意的：map 迭代顺序随机，
// 信号序会随运行漂移，回测就不可复现了（P1-14）。
type laProbe struct {
	name     string
	symbols  []string
	buyDates map[string]bool
}

func (p *laProbe) Name() string                     { return p.name }
func (p *laProbe) Description() string              { return "E-V23-1 前视反例探针" }
func (p *laProbe) Parameters() []strategy.Parameter { return nil }
func (p *laProbe) Configure(map[string]any) error   { return nil }
func (p *laProbe) Weight(strategy.Signal, float64) float64 {
	return 0.05
}
func (p *laProbe) Cleanup() {}

func (p *laProbe) GenerateSignals(_ context.Context, bars map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
	var out []strategy.Signal
	for _, sym := range p.symbols {
		series := bars[sym]
		if len(series) == 0 {
			continue
		}
		last := series[len(series)-1]
		if !p.buyDates[last.Date.Format("2006-01-02")] {
			continue
		}
		out = append(out, strategy.Signal{
			Symbol: sym, Action: "buy", Direction: cdom.DirectionLong,
			Strength: 1.0, Date: last.Date,
		})
	}
	return out, nil
}

// laRegister 注册探针策略（注册表是进程级的，名字必须唯一）。
func laRegister(t *testing.T, p *laProbe) {
	t.Helper()
	require.NoError(t, strategy.GlobalRegisterFactory(func() strategy.Strategy { return p }),
		"注册探针策略 %s 失败", p.name)
}

// laRun 跑一轮回测并断言「运行本身没出错」。
func laRun(t *testing.T, eng *backtest.Engine, req backtest.BacktestRequest) *backtest.BacktestResponse {
	t.Helper()
	resp, err := eng.RunBacktest(context.Background(), req)
	require.NoError(t, err, "回测不应失败（夹具/装配问题也算失败，不许当成前视判据）")
	require.NotNil(t, resp)
	return resp
}

// laOpeningTrades 只取建仓笔：收尾强平按最后一天盯市价成交，与「用哪根 bar
// 成交/估值」无关，混进来会让断言看不出机制。
func laOpeningTrades(resp *backtest.BacktestResponse) []cdom.Trade {
	var out []cdom.Trade
	for _, tr := range resp.Trades {
		if tr.Direction == cdom.DirectionLong || tr.Direction == cdom.DirectionShort {
			out = append(out, tr)
		}
	}
	return out
}

// ────────────────────────────── 套件 ──────────────────────────────

func TestLookaheadCases(t *testing.T) {
	// 逐条串行：策略注册表是进程级的，探针按名字登记；串行让失败归因只指向一条反例。
	t.Run("earnings_disclosed_later", testLookaheadEarnings)
	t.Run("macro_fields_not_on_decision_path", testLookaheadMacro)
	t.Run("restatement_only_after_announcement", testLookaheadRestatement)
	t.Run("qfq_rebase_after_the_fact_is_refused", testLookaheadAdjustmentRebase)
	t.Run("pool_member_listed_later_is_not_tradable", testLookaheadFutureListing)
	t.Run("next_bar_price_not_used_for_fill_or_valuation", testLookaheadNextBarPrice)
	t.Run("embargo_band_samples_never_read", testLookaheadEmbargo)
	t.Run("blacklist_announced_later_is_invisible", testLookaheadBlacklist)
}

// testLookaheadEarnings · 提前财报。
//
// ①违规路径：三季报 9/30 截止、10/25 才公告。若对齐取「报告期截止日」或
// 「手里最新那条」，10/02 的决策就会用上 10/25 才存在的 PE —— 这正是 P0-1
// 修掉的那个洞换个入口再来一次。
// ②守卫：`pkg/strategy/expression.OHLCVDataProvider.fundamentalSeries` ——
// 只有 `record.Date（可用日）<= bar.Date` 的期数可见，取不到是 NaN 而不是 0，
// 也不回落到「最后一版」。该 provider 是 `pkg/backtest/factor_derive.go` 在
// 决策路径上的取数适配器。
// ③真判据：把可见判据改成「取最后一条 / 按报告期取」，第 0 根就不是 NaN 而是
// 未来的 10 —— 本用例红。
func testLookaheadEarnings(t *testing.T) {
	sym := "600000.SH"
	bars := laBars(sym, 10, 10.1, 10.2, 10.3, 10.4, 10.5)
	announced := laDay(3) // 第 0..2 根时这条财报还不存在
	records := map[string][]domain.Fundamental{
		sym: {{
			Symbol:  sym,
			Date:    announced, // 可用日 = 公告日（不是报告期）
			AnnDate: laPtr(announced),
			PE:      laPtr(10.0),
		}},
	}

	prov := expression.NewOHLCVDataProviderWithFundamentals(map[string][]domain.OHLCV{sym: bars}, records)
	pe, err := prov.GetField(sym, "pe", 0)
	require.NoError(t, err)
	require.Len(t, pe, len(bars))

	for i := 0; i < 3; i++ {
		assert.True(t, math.IsNaN(pe[i]),
			"第 %d 根（%s）早于公告日 %s：PE 必须不可得（NaN），实际 %v —— 真的读到了未来",
			i, bars[i].Date.Format("2006-01-02"), announced.Format("2006-01-02"), pe[i])
	}
	for i := 3; i < len(bars); i++ {
		assert.InDelta(t, 10.0, pe[i], 1e-12,
			"第 %d 根（%s）已过公告日：必须用上这条财报", i, bars[i].Date.Format("2006-01-02"))
	}
}

// testLookaheadMacro · 宏观（结构上无可构造路径，本条钉住那道边界）。
//
// ①为什么构造不出来：core 没有宏观数据消费者 —— 宏观表与端口在数据仓，
// `state.InfoSet`（V-23.P2 的双时点信息集）目前**尚无生产接线**，连
// `internal/repoguard` 的包接线门禁都把它登记成「未接线」。没有消费者就没有
// 「喂一份滞后发布的 CPI 给决策路径」这条路可走；硬在测试里 new 一个 InfoSet
// 只能测到那个类型自己的实现，测不到系统。
// ②本条钉什么：**宏观数据不得悄悄出现在决策路径上**。决策路径的数据面是
// `expression.OHLCVDataProvider.Fields()` 的封闭目录，取目录外字段必须报错
// 而不是给一串 0（「没有宏观」与「宏观为零」是两件事，后者会直接产出假信号）。
// 这条判据今天为真，且一旦有人把宏观接进决策路径就会变红 —— 那时必须同时
// 补 PIT 闸门（`TimedValue.VisibleBy` / `InfoSet.AsOf`：knowledge_time <= as_of）
// 与一条消费方级别的反例，本条随之退场。
// ③真判据：把未知字段的报错改成「返回等长 0 序列」，第二段断言立刻红。
func testLookaheadMacro(t *testing.T) {
	const sym = "600000.SH"
	prov := expression.NewOHLCVDataProvider(map[string][]domain.OHLCV{sym: laBars(sym, 10)})

	macroish := []string{"cpi", "ppi", "gdp", "m2", "macro", "pmi"}
	for _, want := range macroish {
		for _, have := range prov.Fields() {
			assert.NotEqual(t, want, have,
				"决策路径字段目录里出现了宏观字段 %q —— 它必须先有 PIT 闸门与消费方反例才能进来", want)
		}
	}

	vals, err := prov.GetField(sym, "cpi", 0)
	require.Error(t, err, "宏观字段取不到时必须报错；返回 %v 等于把「没有宏观」静默变成「宏观为零」", vals)
	assert.Contains(t, err.Error(), "cpi", "报错必须点名那个字段")
}

// testLookaheadRestatement · 财报修订/重述。
//
// ①违规路径：同一报告期先披露一次（PE=10），三个月后重述改成 PE=20。
// 若「同名取最后一版」，重述公告之前的所有决策都用 20 —— 用未来修订粉饰
// 历史决策，回测会凭空变好。
// ②守卫：同一条 `fundamentalSeries` —— 可见集按可用日前进，重述只在它自己的
// 公告日之后才顶替旧值。
// ③真判据：把前进指针换成「用切片最后一条」，第 3..6 根会从 10 变成 20 ——
// 本用例红。
func testLookaheadRestatement(t *testing.T) {
	sym := "000001.SZ"
	bars := laBars(sym, 12, 12.1, 12.2, 12.3, 12.4, 12.5, 12.6, 12.7, 12.8)
	original, restated := laDay(3), laDay(7)

	records := map[string][]domain.Fundamental{
		sym: {
			{Symbol: sym, Date: original, AnnDate: laPtr(original), PE: laPtr(10.0)},
			{Symbol: sym, Date: restated, AnnDate: laPtr(restated), PE: laPtr(20.0)},
		},
	}
	prov := expression.NewOHLCVDataProviderWithFundamentals(map[string][]domain.OHLCV{sym: bars}, records)
	pe, err := prov.GetField(sym, "pe", 0)
	require.NoError(t, err)

	for i := 3; i < 7; i++ {
		assert.InDelta(t, 10.0, pe[i], 1e-12,
			"第 %d 根（%s）重述尚未公告：必须用原值 10，不得用 %s 才公告的 20",
			i, bars[i].Date.Format("2006-01-02"), restated.Format("2006-01-02"))
	}
	for i := 7; i < len(bars); i++ {
		assert.InDelta(t, 20.0, pe[i], 1e-12,
			"第 %d 根（%s）重述已公告：必须用重述后的 20", i, bars[i].Date.Format("2006-01-02"))
	}
}

// laAnchorStore 是复权基准端口的进程内实现（与生产 PG store 同契约：
// 首写者胜）。
type laAnchorStore struct {
	mu   sync.Mutex
	data map[string]map[string]backtest.AdjustmentAnchor
}

func newLaAnchorStore() *laAnchorStore {
	return &laAnchorStore{data: map[string]map[string]backtest.AdjustmentAnchor{}}
}

func (s *laAnchorStore) LoadAdjustmentAnchors(_ context.Context, start time.Time, symbols []string) (map[string]backtest.AdjustmentAnchor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := make(map[string]struct{}, len(symbols))
	for _, sym := range symbols {
		want[sym] = struct{}{}
	}
	out := map[string]backtest.AdjustmentAnchor{}
	for sym, a := range s.data[start.Format("2006-01-02")] {
		if _, ok := want[sym]; ok {
			out[sym] = a
		}
	}
	return out, nil
}

func (s *laAnchorStore) SaveAdjustmentAnchors(_ context.Context, start time.Time, anchors []backtest.AdjustmentAnchor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := start.Format("2006-01-02")
	if s.data[key] == nil {
		s.data[key] = map[string]backtest.AdjustmentAnchor{}
	}
	for _, a := range anchors {
		if _, ok := s.data[key][a.Symbol]; !ok { // 首写者胜：冻结后不可被后来重写
			s.data[key][a.Symbol] = a
		}
	}
	return nil
}

// testLookaheadAdjustmentRebase · 复权前视：拆股之后回写拆股前的历史价。
//
// ①违规路径：公司行为（拆股/送转）发生在决策时点**之后**，同步链路按新因子
// 重算了它之前的整段历史价（前复权的标准行为）。于是「1 月 2 日的价格」在
// 1 月 3 日之后变成了另一个数 —— 回测里 1 月 2 日的决策吃到了 1 月 3 日才
// 存在的数据。若同一 start 的重跑直接吃下改写后的序列，昨天那份结果今天
// 就不可比，且没有任何报错。
// ②守卫：`pkg/backtest/adjustment_snapshot.go` —— 起跑时冻结锚点 + 区间序列
// digest；重跑先把序列按锚点折算回冻结刻度，折算不回去 = 数据被改过
// （`ErrAdjustmentDrift`），当场失败。
// ③真判据：把 digest 校验删掉，第二次 run 会「成功」并产出另一套价格 ——
// 本用例红。
//
// 口径（写清楚，免得把「正确行为」当成漏判）：**整条曲线乘同一常数**是纯换
// 基准，按锚点折算可精确还原，守卫放行 —— 那是刻度统一，不是前视。真正的
// 前视是**非均匀**改写（拆股只改拆股前的那些 bar），本用例构造的正是后者。
func testLookaheadAdjustmentRebase(t *testing.T) {
	sym := "600519.SH"
	store := newLaAnchorStore()
	base := []float64{100, 101, 102, 103, 104, 105}
	splitAt := 3 // 第 3 天发生的 2:1 拆股

	req := func(name string) backtest.BacktestRequest {
		return backtest.BacktestRequest{
			Strategy:       name,
			StockPool:      []string{sym},
			StartDate:      laDay(0).Format("2006-01-02"),
			EndDate:        laDay(len(base) - 1).Format("2006-01-02"),
			InitialCapital: 1_000_000,
			FillTiming:     "same_close",
		}
	}
	probe := &laProbe{name: "la-qfq-rebase", symbols: []string{sym}, buyDates: map[string]bool{}}
	laRegister(t, probe)

	// 第一次：旧刻度，冻结基准。
	first := laEngine(t, laProvider(t, len(base), map[string][]domain.OHLCV{sym: laBars(sym, base...)}),
		backtest.WithAdjustmentAnchorStore(store))
	laRun(t, first, req(probe.name))

	// 第二次：拆股生效后重同步 —— 拆股前的历史价整体折半，拆股后的不动。
	rewritten := make([]float64, len(base))
	copy(rewritten, base)
	for i := 0; i < splitAt; i++ {
		rewritten[i] = base[i] / 2
	}
	second := laEngine(t, laProvider(t, len(base), map[string][]domain.OHLCV{sym: laBars(sym, rewritten...)}),
		backtest.WithAdjustmentAnchorStore(store))

	resp, err := second.RunBacktest(context.Background(), req(probe.name))
	trades := 0
	if resp != nil {
		trades = resp.TotalTrades
	}
	require.Error(t, err,
		"同一 start 的第二次 run 吃到了拆股后回写的旧历史价却成功了（trades=%d）—— 用事后数据重写历史", trades)
	assert.True(t, errors.Is(err, backtest.ErrAdjustmentDrift) || containsAny(err.Error(), "复权", "adjustment", "drift", "digest"),
		"失败必须归因到复权基准不一致（拿到的是：%v）", err)
}

// testLookaheadFutureListing · 票池/成分股名单（事后才成立的名单）。
//
// ①违规路径：回测 2024-01 时池子里塞进一只 2024-01-10 才上市的票。行情数据
// 摆在那儿（当前口径下当然取得到），若引擎按「请求里的池子」直接交易，就等于
// 用事后才知道的票单回测历史。
// ②守卫：`runContext.eligibleUniverse` + `ListingWindow` —— 未上市当日在
// 当日票池之外（不进撮合、不出信号）。
// ③真判据：把 `IsListed` 左端判断去掉（或让 eligibleUniverse 直通），
// 01-02 就会出现一笔 LATE 的成交 —— 本用例红。
func testLookaheadFutureListing(t *testing.T) {
	const (
		alive = "600036.SH"
		late  = "688981.SH" // 2024-01-10 才上市
	)
	days := 8
	allDays := map[string]bool{}
	for i := 0; i < days; i++ {
		allDays[laDay(i).Format("2006-01-02")] = true
	}
	// 两只票的行情都齐（「数据在手」正是本反例的前提）。
	prov := laProvider(t, days, map[string][]domain.OHLCV{
		alive: laBars(alive, 20, 20.1, 20.2, 20.3, 20.4, 20.5, 20.6, 20.7),
		late:  laBars(late, 30, 30.1, 30.2, 30.3, 30.4, 30.5, 30.6, 30.7),
	})

	probe := &laProbe{name: "la-future-listing", symbols: []string{alive, late}, buyDates: allDays}
	laRegister(t, probe)

	eng := laEngine(t, prov)
	eng.SetListingWindows(map[string]backtest.ListingWindow{
		alive: {List: laDay(0)},
		late:  {List: laDay(6)}, // 第 6 天上市
	})

	resp := laRun(t, eng, backtest.BacktestRequest{
		Strategy:       probe.name,
		StockPool:      []string{alive, late},
		StartDate:      laDay(0).Format("2006-01-02"),
		EndDate:        laDay(days - 1).Format("2006-01-02"),
		InitialCapital: 1_000_000,
		FillTiming:     "same_close",
	})

	listDate := laDay(6)
	var aliveTrades, lateTrades int
	for _, tr := range laOpeningTrades(resp) {
		if tr.Symbol == late {
			lateTrades++
			assert.False(t, tr.Timestamp.Before(listDate),
				"%s 在上市日 %s 之前的 %s 就成交了 —— 用了事后才成立的名单",
				late, listDate.Format("2006-01-02"), tr.Timestamp.Format("2006-01-02"))
		}
		if tr.Symbol == alive {
			aliveTrades++
		}
	}
	assert.Positive(t, aliveTrades, "在世票必须照常成交易（否则「没有 LATE 成交」只是因为整轮没成交）")
	assert.Positive(t, lateTrades, "上市之后必须能成交（否则「零成交」与「被挡住」不可区分）")
}

// testLookaheadNextBarPrice · 下一根 bar 的价格不得用于成交/估值。
//
// ①违规路径：第 i 天决策、拿第 i+1 天的价格成交或盯市。回测里这是最隐蔽的
// 前视：曲线每天都「提前知道」明天的价格，收益凭空变好且没有任何报错。
// ②守卫：`FillTiming` 口径 —— `same_close` 在决策日收盘成交；日终盯市用
// 当日 bar。两条都不许借下一根。
// ③真判据：把成交价取成次日、或把日终估值换成次日收盘，第 0 天的成交价与
// 组合市值会同时跟着次日价格走 —— 本用例红。
//
// 夹具刻意：次日只涨 5%（远小于涨跌停，避开「限价改成交价」那条既有逻辑），
// 但相对仓位足够大，足够把「用了次日价」与「没有」分开。
//
// 结构事实（写清楚，免得后人以为「改一行就能造出这条前视」）：日环的取数窗口
// 是 `[StartDate, 当日]`，次日 bar 在当日计算里**物理不存在**，而且末根不是
// 当日时该票当日整体摘出（REV-09），信号日期晚于回放日也会被丢弃。所以「用
// 下一根 bar 成交/估值」必须同时破坏窗口与停牌判定才构造得出来 —— 破坏验证
// 就是这么做的（见 mutation.log），破坏后本用例红。
func testLookaheadNextBarPrice(t *testing.T) {
	const sym = "601318.SH"
	entryDay := laDay(0)
	buyDates := map[string]bool{entryDay.Format("2006-01-02"): true}
	probe := &laProbe{name: "la-next-bar", symbols: []string{sym}, buyDates: buyDates}
	laRegister(t, probe)

	closes := []float64{10.0, 10.5, 10.6, 10.7, 10.8}
	eng := laEngine(t, laProvider(t, len(closes), map[string][]domain.OHLCV{sym: laBars(sym, closes...)}))
	resp := laRun(t, eng, backtest.BacktestRequest{
		Strategy:       probe.name,
		StockPool:      []string{sym},
		StartDate:      laDay(0).Format("2006-01-02"),
		EndDate:        laDay(len(closes) - 1).Format("2006-01-02"),
		InitialCapital: 1_000_000,
		FillTiming:     "same_close",
	})

	trades := laOpeningTrades(resp)
	require.Len(t, trades, 1, "夹具必须真的成交一笔（status=%s invalid=%v）", resp.Status, resp.InvalidReasons)
	trade := trades[0]
	assert.WithinDuration(t, entryDay, trade.Timestamp, time.Hour, "same_close 的成交日 = 决策日")
	assert.InDelta(t, closes[0], trade.Price, closes[0]*0.002,
		"成交价必须是决策日收盘 %.2f（±既有滑点），不得是次日 %.2f", closes[0], closes[1])
	assert.NotEqual(t, closes[1], trade.Price, "成交价不得来自下一根 bar")

	// 日终估值：第 0 天还没发生任何行情变化（买入价 = 当日收盘），
	// 组合市值应当≈初始资金；若用了次日收盘，这里会多出仓位 × 5%。
	require.NotEmpty(t, resp.PortfolioValues, "没有组合市值曲线，估值判据无从谈起")
	first := resp.PortfolioValues[0]
	require.Equal(t, entryDay.Format("2006-01-02"), first.Date.Format("2006-01-02"),
		"曲线的第一天必须是决策日")
	assert.InDelta(t, 1_000_000, first.TotalValue, 500,
		"决策日市值必须按当日收盘盯市（≈初始资金）；若按次日 %.2f 会高出 %d 以上",
		closes[1], 2_000)
}

// testLookaheadEmbargo · 回测窗口不得读到隔离带之内的样本。
//
// ①违规路径：训练窗末尾与测试窗开头紧挨着时，跨窗的量（N 日收益标签、持仓、
// 平滑窗口）会把测试期信息带进训练期。配置了 purge/embargo 却「照常产出一份
// 看起来正常的报告」= 隔离带形同虚设。
// ②守卫：`pkg/backtest/walkforward` 的切窗 —— 交易日不够容纳
// `train + test + purge+embargo` 时窗口为空，整份报告拒绝产出；任何一折不满足
// 隔离带同样拒绝（不是跳过那一折）。
// ③真判据：把隔离带从需求天数里去掉（`totalNeed` 不 + gap），同一份日历就能
// 切出「训练末尾紧贴测试开头」的窗口并一路跑完 —— 本用例红。
func testLookaheadEmbargo(t *testing.T) {
	const (
		train    = 10
		testDays = 5
		embargo  = 3
	)
	// 日历只够 train+test，**不够**再加隔离带 —— 这正是「隔离带之内的样本
	// 会被读到」的那种请求。
	days := make([]time.Time, 0, train+testDays)
	for i := 0; i < train+testDays; i++ {
		days = append(days, laDay(i))
	}

	var factoryCalls int
	var mu sync.Mutex
	wf := walkforward.NewWalkForwardEngine(func() (cengine.EngineRunner, error) {
		mu.Lock()
		factoryCalls++
		mu.Unlock()
		return nil, fmt.Errorf("反例套件：窗口不应被跑到")
	}, zerolog.Nop())
	wf.SetTradingDaysSource(func(context.Context, time.Time, time.Time) ([]time.Time, error) {
		return days, nil
	})

	report, err := wf.RunWalkForward(context.Background(), walkforward.ResearchRun(), walkforward.WalkForwardRequest{
		Strategy:       "la-embargo",
		StockPool:      []string{"600000.SH"},
		StartDate:      days[0].Format("2006-01-02"),
		EndDate:        days[len(days)-1].Format("2006-01-02"),
		InitialCapital: 1_000_000,
		WalkForwardParams: cdom.WalkForwardParams{
			TrainDays: ptrInt(train), TestDays: ptrInt(testDays), StepDays: ptrInt(testDays),
		},
		PurgeEmbargo: &walkforward.PurgeEmbargoSpec{EmbargoDays: embargo},
	})
	require.Error(t, err, "隔离带放不下的日历必须拒绝产出报告，实际拿到 %+v", report)
	assert.True(t, containsAny(err.Error(), "隔离带", "purge", "embargo", "insufficient", "no walk-forward windows"),
		"拒绝理由必须指向隔离带/样本不足（拿到的是：%v）", err)
	assert.Zero(t, factoryCalls, "拒绝必须发生在任何窗口开跑之前 —— 一旦跑了就是已经读到隔离带之内的样本")
}

// testLookaheadBlacklist · 事后才公告的名单。
//
// ①违规路径：拿「今天这份治理黑名单」去回测去年 —— 去年被拦的票、今天才被
// 移出的票，历史结果全被改写。
// ②守卫：`pkg/backtest.BlacklistPIT`（V-31.P5）—— 决策时点早于名单 as_of
// 直接报错；条目按**公告时间**生效，公告前不可见。与实盘订单闸门同一谓词。
// ③真判据：把 `at.Before(asOf)` 那条判断去掉、或让 BlockingEntry 忽略公告
// 时间，下面两处断言会有一处变红。
func testLookaheadBlacklist(t *testing.T) {
	const sym = "000001.SZ"
	listDay := laDay(1) // 名单快照时点
	entry := risk.BlacklistEntry{
		Symbol: sym, Reason: "penalty", Source: "csrc",
		AnnounceTime:  laDay(5),
		EffectiveFrom: laDay(1),
		ExpiresAt:     laDay(30),
		Status:        risk.BlacklistStatusActive,
	}
	list := risk.BlacklistList{ListID: "gov-2024w02", Entries: []risk.BlacklistEntry{entry}}
	view, err := backtest.NewBlacklistPIT(listDay, list)
	require.NoError(t, err)

	_, _, err = view.Blocked(sym, laDay(0))
	require.Error(t, err, "用 %s 的名单判定 %s 必须报错（事后名单不得回灌）",
		listDay.Format("2006-01-02"), laDay(0).Format("2006-01-02"))
	assert.Contains(t, err.Error(), "事后名单不得回灌")

	beforeReason, blocked, err := view.Blocked(sym, laDay(4))
	require.NoError(t, err)
	assert.False(t, blocked, "公告前（%s）不得拦截 —— 否则就是用未来信息回测", laDay(4).Format("2006-01-02"))
	assert.Empty(t, beforeReason)

	reason, blocked, err := view.Blocked(sym, laDay(6))
	require.NoError(t, err)
	assert.True(t, blocked, "公告后且落在生效窗口内必须拦截")
	assert.Equal(t, "penalty", reason)
}

// containsAny 是错误归因的宽松匹配（错误文案会随包前缀变化，断言不该绑死一行字）。
func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if sub != "" && strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// contracts v0.17.0 tri-state helpers (test-only).
func ptrF64(v float64) *float64 { return &v }

func ptrInt(v int) *int { return &v }
