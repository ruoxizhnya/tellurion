package main

// P1a③（CORE-V2-P1A-VISIBLE-AT-CROSS-REPO，v2 目标 §6 P1a③）：
// 「data 侧存在一条 visible_at 晚于 as_of 的行情行，core 回测看不见它」的跨仓反例。
//
// ─── 这条用例在证明什么 ────────────────────────────────────────────
// core 自己不判 `visible_at`：它把「这行数据此刻可不可见」完全托付给 data 的
// 读面（`tellurion-data:internal/schema/visible_at.go`）。因此「PIT 不可见」
// 是一个**跨仓性质**：只有把 core 的整链（HTTP 取数 → 日循环 → 信号 → 撮合）
// 接在一个会过滤的 data 桩上，才能证明它成立。单侧单测（core 的内存 provider、
// data 的 SQL 过滤）各证一半，都证不了这条缝。
//
// 本文件的桩因此**照抄 data 的过滤规则**（`bar.VisibleBy(asOf)`，
// asOf = 请求 end_date 的日线可见时刻 `market.DailyVisibleAt`），返回的是
// **过滤前的原始行集**里通过过滤的那部分 —— 不是测试里先剪好再喂给 core。
// 这也是破坏验证的着力点：把桩的过滤置为恒真，core 就会把未来行当真（用例红）。
//
// 三向断言（缺一条都不算过）：
//  ① 夹具行（visible_at > as_of）不出现在任何成交里（按 trade_date 与
//     visible_at 双查：既没有该 trade_date 的成交，桩也没有把这行发给 core）；
//  ② 把该行的 visible_at 改到 as_of 之前重跑，结果**变化**（成交集合严格增加）
//     —— 证明夹具真能影响结果，不是空跑；
//  ③ 过滤发生在桩（data 侧）而不是测试的断言里：桩记录「实际发出的行」，
//     同一个桩、同一份原始行集，只改 visible_at 一个字段。
//
// 这条用例是**常态 CI 护栏**，不是手工证据：httptest 桩 + 纯内存，无外部依赖，
// 单次 0.1 秒级，因此进 `go test ./...` 默认套件（CI 的 Test 步骤会跑到它）。
// 早先的 `V2_PIT_IT=1` 开关已移除 —— 「未设开关即 SKIP」等于「没人在守」：
// 将来有人改坏 data 侧 visible_at 过滤，CI 不会红。需要临时跳过时用
// `go test -run` 选择器排除本用例，而不是焊一个静默放行的开关。
//
// 它跑起的是整轮回测日循环（HTTP 取数 → 日循环 → 信号 → 撮合），所以归 e2e 层；
// 但 e2e 不等于「要外部环境」——这里的外部环境只有一个 in-process 的 data 桩。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	market "github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion/pkg/backtest"
	"tellurion/pkg/domain"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	"tellurion/pkg/strategy"
)

// pitFixtureSymbol 是夹具唯一标的。
const pitFixtureSymbol = "600000.SH"

// pitRow 是 data 侧原始行：trade_date 是 bar 的交易日，visible_at 是它
// 「什么时候才允许被看到」。两列分开正是本反例的支点。
type pitRow struct {
	tradeDate time.Time
	visibleAt time.Time
	close     float64
}

// pitDataStub 是 tellurion-data 的读面替身（只实现回测用到的三个端点）。
//
// 关键设计：`filterVisibleAt` 开关默认打开，打开时按 data 的真实规则
// （`VisibleBy`）过滤；关掉它 = 模拟「data 侧过滤失效」—— 破坏验证用。
type pitDataStub struct {
	mu              sync.Mutex
	rows            []pitRow
	days            []time.Time
	filterVisibleAt bool
	served          []pitRow // 实际发出去的行（断言 ③ 的证据）
	requests        []string
}

func (s *pitDataStub) recordServed(row pitRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.served = append(s.served, row)
}

func (s *pitDataStub) servedRows() []pitRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]pitRow, len(s.served))
	copy(out, s.served)
	return out
}

func (s *pitDataStub) servedOn(day time.Time) []pitRow {
	var out []pitRow
	for _, r := range s.servedRows() {
		if sameDay(r.tradeDate, day) {
			out = append(out, r)
		}
	}
	return out
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.UTC().Date()
	by, bm, bd := b.UTC().Date()
	return ay == by && am == bm && ad == bd
}

// handler 实现桩的 HTTP 面。
func (s *pitDataStub) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.URL.String())
		s.mu.Unlock()

		switch {
		case r.URL.Path == "/api/v1/trading/calendar":
			start, end := r.URL.Query().Get("start"), r.URL.Query().Get("end")
			var days []string
			for _, d := range s.days {
				key := d.Format("2006-01-02")
				if key >= start && key <= end {
					days = append(days, key)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"trading_days": days})

		case r.URL.Path == "/api/v1/cache/warm":
			w.WriteHeader(http.StatusOK)

		case r.URL.Path == "/stocks":
			_ = json.NewEncoder(w).Encode(map[string]any{"stocks": []domain.Stock{{
				Symbol: pitFixtureSymbol, Name: "PIT 夹具", ListDate: s.days[0],
			}}})

		case strings.HasPrefix(r.URL.Path, "/api/v1/stocks/"):
			symbol := strings.TrimPrefix(r.URL.Path, "/api/v1/stocks/")
			_ = json.NewEncoder(w).Encode(map[string]any{"stock": domain.Stock{
				Symbol: symbol, Name: "PIT 夹具", ListDate: s.days[0],
			}})

		case strings.HasPrefix(r.URL.Path, "/ohlcv/"):
			s.serveOHLCV(t, w, r)

		default:
			http.NotFound(w, r)
		}
	}
}

// serveOHLCV 返回「data 过滤后」的原始行。
//
// as_of 取请求的 end_date：引擎按日推进，`end_date` 就是该次取数的观察时刻，
// 日线的可见时刻是当日 15:00（`market.DailyVisibleAt`，与 data 落库口径同源）。
func (s *pitDataStub) serveOHLCV(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	endRaw := r.URL.Query().Get("end_date")
	end, err := time.Parse("20060102", endRaw)
	if err != nil {
		http.Error(w, "bad end_date", http.StatusBadRequest)
		return
	}
	asOf := market.DailyVisibleAt(end)

	type rowJSON struct {
		Symbol    string    `json:"symbol"`
		Date      time.Time `json:"date"`
		TradeDate string    `json:"trade_date"`
		Open      float64   `json:"open"`
		High      float64   `json:"high"`
		Low       float64   `json:"low"`
		Close     float64   `json:"close"`
		Volume    float64   `json:"volume"`
		Frequency string    `json:"frequency"`
		VisibleAt time.Time `json:"visible_at"`
	}

	s.mu.Lock()
	rows := make([]pitRow, len(s.rows))
	copy(rows, s.rows)
	filter := s.filterVisibleAt
	s.mu.Unlock()

	var out []rowJSON
	for _, row := range rows {
		if row.tradeDate.After(end) {
			continue // 请求区间之外：与 visible_at 无关，data 也不会返回
		}
		bar := market.OHLCV{
			Symbol:    pitFixtureSymbol,
			Date:      row.tradeDate,
			Close:     row.close,
			Frequency: market.Freq1d,
			VisibleAt: row.visibleAt,
		}
		// data 的真实过滤：可见时才发。关掉 filter = data 侧过滤失效。
		if filter && !bar.VisibleBy(asOf) {
			continue
		}
		s.recordServed(row)
		out = append(out, rowJSON{
			Symbol:    pitFixtureSymbol,
			Date:      row.tradeDate,
			TradeDate: row.tradeDate.Format("2006-01-02"),
			Open:      row.close,
			High:      row.close,
			Low:       row.close,
			Close:     row.close,
			Volume:    1_000_000,
			Frequency: string(market.Freq1d),
			VisibleAt: row.visibleAt,
		})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ohlcv": out})
}

// pitSignalProvider 是策略侧的确定性替身：**只在「当日有 bar」时买**。
//
// 用替身而不是内置策略，是因为本用例的因变量是「当日这根 bar 有没有到 core」，
// 不是某种选股逻辑；把信号条件写成「有 bar 就买」，夹具行缺席/在场会直接
// 反映为成交流水里的差异（断言 ② 才有意义）。
type pitSignalProvider struct {
	mu   sync.Mutex
	seen map[string][]string // 每次调用看到的 bar 日期（证据）
}

func (p *pitSignalProvider) Signals(_ context.Context, scope strategy.Scope, asOf time.Time) ([]strategy.Signal, error) {
	p.mu.Lock()
	if p.seen == nil {
		p.seen = make(map[string][]string)
	}
	var out []strategy.Signal
	for _, symbol := range scope.Universe {
		bars := scope.MarketData[symbol]
		if len(bars) == 0 {
			continue
		}
		last := bars[len(bars)-1]
		p.seen[symbol] = append(p.seen[symbol], last.Date.Format("2006-01-02"))
		// 只有「最后一根 bar 就是今天」才认为今天有行情可交易。
		if !sameDay(last.Date, asOf) {
			continue
		}
		out = append(out, strategy.Signal{
			Symbol:   symbol,
			Action:   "buy",
			Strength: 1,
			Price:    last.Close,
			Date:     asOf,
		})
	}
	p.mu.Unlock()
	return out, nil
}

// pitRun 是一次 run 的可断言产物。
type pitRun struct {
	resp  *backtest.BacktestResponse
	rows  []pitRow
	dates []string
}

// runPITBacktest 用给定的夹具跑一次真实回测。
func runPITBacktest(t *testing.T, stub *pitDataStub) pitRun {
	t.Helper()

	srv := httptest.NewServer(stub.handler(t))
	t.Cleanup(srv.Close)

	v := backtest.Config{
		InitialCapital: 1_000_000,
		CommissionRate: 0.0003,
		SlippageRate:   0.0001,
		RiskFreeRate:   ptrF64(0.03),
		Seed:           42,
	}

	logger := zerolog.Nop()
	provider := marketdata.NewHTTPProvider(srv.URL, logger)

	// 信号供给用确定性替身：本用例的因变量是「当日 bar 有没有到 core」，
	// 不是选股逻辑。走 NewEngineWithOptions 是为了拿到注入口（不与生产入口分叉）。
	eng, err := backtest.NewEngineWithOptions(v, provider,
		backtest.WithSignalProvider(&pitSignalProvider{}))
	require.NoError(t, err)

	// 进程内风控：没有 RiskManager 引擎按 fail-closed 拒绝运行（与两个生产入口一致）。
	rm, err := risk.NewRiskManager(risk.BuiltinPolicy().Config, logger)
	require.NoError(t, err)
	eng.SetRiskManager(rm)

	resp, err := eng.RunBacktest(context.Background(), backtest.BacktestRequest{
		Strategy:       "p1a_pit_fixture",
		StockPool:      []string{pitFixtureSymbol},
		StartDate:      stub.days[0].Format("2006-01-02"),
		EndDate:        stub.days[len(stub.days)-1].Format("2006-01-02"),
		InitialCapital: 1_000_000,
		RiskFreeRate:   ptrF64(0.03),
	})
	require.NoError(t, err)
	require.NotNil(t, resp)

	var dates []string
	for _, row := range stub.servedRows() {
		dates = append(dates, row.tradeDate.Format("2006-01-02"))
	}
	sort.Strings(dates)
	return pitRun{resp: resp, rows: stub.servedRows(), dates: dates}
}

// pitTradesOn 返回某一交易日的成交（按 Trade.Timestamp 的日历日判定）。
func pitTradesOn(resp *backtest.BacktestResponse, day time.Time) []cdom.Trade {
	var out []cdom.Trade
	for _, tr := range resp.Trades {
		if sameDay(tr.Timestamp, day) {
			out = append(out, tr)
		}
	}
	return out
}

// TestP1A_VisibleAtFutureRowInvisible 是 P1a③ 的证据用例（常态跑，不设开关）。
func TestP1A_VisibleAtFutureRowInvisible(t *testing.T) {
	t.Parallel()

	// 交易日：D1..D5 连续五个工作日。
	d1 := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	days := []time.Time{d1}
	for i := 1; i < 5; i++ {
		days = append(days, d1.AddDate(0, 0, i))
	}
	d3 := days[2]
	d5 := days[4]

	// 基础行：D1、D2、D4 有正常行情（收盘 10）。
	// 夹具行：D3 这根 bar 的 visible_at 被登记到 D5 之后（晚于 as_of）——
	// 典型形态是「迟到补录 / 回填」的日线。
	baseRows := func(futureVisibleAt time.Time) []pitRow {
		return []pitRow{
			{tradeDate: days[0], visibleAt: market.DailyVisibleAt(days[0]), close: 10},
			{tradeDate: days[1], visibleAt: market.DailyVisibleAt(days[1]), close: 10},
			{tradeDate: d3, visibleAt: futureVisibleAt, close: 30},
			{tradeDate: days[3], visibleAt: market.DailyVisibleAt(days[3]), close: 10},
		}
	}

	// ── run A：夹具行的 visible_at 晚于整个区间（as_of 之后）───────────────
	future := market.DailyVisibleAt(d5).AddDate(0, 0, 3)
	stubA := &pitDataStub{rows: baseRows(future), days: days, filterVisibleAt: true}
	runA := runPITBacktest(t, stubA)

	// 断言 ①-a：D3 没有任何成交（按 trade_date 查）。
	assert.Empty(t, pitTradesOn(runA.resp, d3),
		"visible_at=%s 晚于 as_of 的 D3 行不得产生任何成交", future.Format(time.RFC3339))
	// 断言 ①-b：按 visible_at 双查 —— 桩从没把这行发给 core。
	assert.Empty(t, stubA.servedOn(d3),
		"D3 行的 visible_at 晚于 as_of，data 侧不应发出它（实际发出了 %d 行）", len(stubA.servedOn(d3)))
	for _, row := range runA.rows {
		assert.False(t, row.visibleAt.After(market.DailyVisibleAt(d5)),
			"core 收到的每一行都必须已可见：trade_date=%s visible_at=%s",
			row.tradeDate.Format("2006-01-02"), row.visibleAt.Format(time.RFC3339))
	}
	// 反向护栏：run A 并不是「什么都没跑」——正常行情的成交必须在，
	// 且这些成交没有一笔落在 D3（缺席是**这一行**缺席，不是整轮空跑）。
	require.NotEmpty(t, runA.resp.Trades, "run A 必须真的跑出成交，否则断言 ① 是空跑")
	for _, tr := range runA.resp.Trades {
		assert.False(t, sameDay(tr.Timestamp, d3),
			"D3 的成交只可能来自那条未来行：%s@%s", tr.Symbol, tr.Timestamp.Format(time.RFC3339))
	}

	// ── run B：同一份原始行集，只把夹具行的 visible_at 改到 as_of 之前 ─────
	stubB := &pitDataStub{
		rows:            baseRows(market.DailyVisibleAt(d3)),
		days:            days,
		filterVisibleAt: true,
	}
	runB := runPITBacktest(t, stubB)

	// 断言 ②：结果集合严格增加（D3 那笔成交只能在 run B 出现），且 run A 的
	// 成交日集合是 run B 的子集 —— 差异只来自夹具行，不是两次跑的噪声。
	assert.NotEmpty(t, pitTradesOn(runB.resp, d3),
		"把 visible_at 移到 as_of 之前后，D3 行应当参与回测并产生成交")
	assert.Greater(t, len(runB.resp.Trades), len(runA.resp.Trades),
		"改 visible_at 必须让成交集合增加（证明夹具真能影响结果），run A=%d run B=%d",
		len(runA.resp.Trades), len(runB.resp.Trades))
	tradeDaysB := map[string]bool{}
	for _, tr := range runB.resp.Trades {
		tradeDaysB[tr.Timestamp.UTC().Format("2006-01-02")] = true
	}
	for _, tr := range runA.resp.Trades {
		assert.True(t, tradeDaysB[tr.Timestamp.UTC().Format("2006-01-02")],
			"run A 的成交日 %s 应当仍在 run B 的成交日集合里（差异只应来自 D3）",
			tr.Timestamp.UTC().Format("2006-01-02"))
	}

	// 断言 ③：过滤确实发生在桩（data 侧）—— 同一个桩实现、同一份原始行集，
	// 唯一变化是 visible_at；D3 行只在 run B 被发出（run A 从未见到它）。
	assert.NotEmpty(t, stubB.servedOn(d3), "run B 应当收到 D3 行（visible_at 已早于 as_of）")
	assert.NotEqual(t, len(runA.dates), len(runB.dates),
		"两次 run 收到的行集必须不同（差异只来自 visible_at）")

	t.Logf("P1a③ evidence: future_visible_at=%s run_a_trades=%d run_a_rows=%d run_b_trades=%d run_b_rows=%d d3_trades_a=%d d3_trades_b=%d",
		future.Format(time.RFC3339), len(runA.resp.Trades), len(runA.rows),
		len(runB.resp.Trades), len(runB.rows),
		len(pitTradesOn(runA.resp, d3)), len(pitTradesOn(runB.resp, d3)))
}
