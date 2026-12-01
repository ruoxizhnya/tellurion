package backtest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	_ "tellurion/pkg/strategy/plugins" // registers momentum strategy via init()
)

import "tellurion/pkg/domain"

// fixtureData holds the loaded momentum-5stock-1yr.json fixture.
type fixtureData struct {
	Metadata struct {
		Name        string   `json:"name"`
		Symbols     []string `json:"symbols"`
		TradingDays int      `json:"trading_days"`
		StartDate   string   `json:"start_date"`
		EndDate     string   `json:"end_date"`
	} `json:"metadata"`
	OHLCV []struct {
		TradeDate string  `json:"trade_date"`
		Symbol    string  `json:"symbol"`
		Open      float64 `json:"open"`
		High      float64 `json:"high"`
		Low       float64 `json:"low"`
		Close     float64 `json:"close"`
		Volume    float64 `json:"volume"`
		PrevClose float64 `json:"prev_close"`
		LimitUp   bool    `json:"limit_up"`
		LimitDown bool    `json:"limit_down"`
	} `json:"ohlcv"`
}

// loadBenchmarkFixture loads the 5stock-1yr fixture.
func loadBenchmarkFixture() *fixtureData {
	paths := []string{
		"../../testdata/momentum-5stock-1yr.json",
		"/Users/ruoxi/longshaosWorld/tellurion/testdata/momentum-5stock-1yr.json",
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err == nil {
			var fd fixtureData
			if err := json.Unmarshal(data, &fd); err == nil {
				return &fd
			}
		}
	}
	return nil
}

// ohlcvBar is the type served by the mock data service.
type ohlcvBar struct {
	TradeDate string  `json:"trade_date"`
	Symbol    string  `json:"symbol"`
	Open      float64 `json:"open"`
	High      float64 `json:"high"`
	Low       float64 `json:"low"`
	Close     float64 `json:"close"`
	Volume    float64 `json:"volume"`
	PrevClose float64 `json:"prev_close"`
	LimitUp   bool    `json:"limit_up"`
	LimitDown bool    `json:"limit_down"`
}

// buildFixtureHandler returns an HTTP handler that serves fixture data.
func buildFixtureHandler(f *fixtureData) http.HandlerFunc {
	ohlcvBySymbol := make(map[string][]ohlcvBar)
	for _, b := range f.OHLCV {
		ohlcvBySymbol[b.Symbol] = append(ohlcvBySymbol[b.Symbol], ohlcvBar{
			TradeDate: b.TradeDate, Symbol: b.Symbol,
			Open: b.Open, High: b.High, Low: b.Low,
			Close: b.Close, Volume: b.Volume, PrevClose: b.PrevClose,
			LimitUp: b.LimitUp, LimitDown: b.LimitDown,
		})
	}
	dateSet := make(map[string]bool)
	for _, b := range f.OHLCV {
		dateSet[b.TradeDate] = true
	}
	var dates []string
	for d := range dateSet {
		dates = append(dates, d)
	}

	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/trading/calendar":
			start := r.URL.Query().Get("start")
			end := r.URL.Query().Get("end")
			var filtered []string
			for _, d := range dates {
				if d >= start && d <= end {
					filtered = append(filtered, d)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"trading_days": filtered})

		case "/api/v1/cache/warm":
			w.WriteHeader(http.StatusOK)

		default:
			switch {
			case len(r.URL.Path) > 6 && r.URL.Path[:6] == "/ohlcv/":
				symbol := r.URL.Path[6:]
				if bars, ok := ohlcvBySymbol[symbol]; ok {
					_ = json.NewEncoder(w).Encode(map[string]any{"ohlcv": bars})
					return
				}
				http.NotFound(w, r)

			case len(r.URL.Path) > 18 && r.URL.Path[:18] == "/api/v1/stocks/":
				symbol := r.URL.Path[18:]
				_ = json.NewEncoder(w).Encode(map[string]any{"stock": domain.Stock{
					Symbol:   symbol,
					Name:     "测试股票",
					ListDate: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
				}})

			default:
				http.NotFound(w, r)
			}
		}
	}
}

// benchmarkTradingDays 从 fixture 的 trade_date 去重合成交易日历。
//
// 为什么不新增一份日历 fixture：OHLCV fixture 本身已是交易日全集（同一份
// 文件既喂行情也喂日历），另造一份日历等于同一事实两个来源，迟早漂移。
// `RunBacktest` 的「日历缺失即 DATA_QUALITY fail-closed」保持不变 —— 它
// 保护的是生产路径；测试侧要做的是如实提供这份日历，而不是绕过检查。
//
// 返回按日期升序，保证同一 fixture 下的日历顺序确定。
func benchmarkTradingDays(fixture *fixtureData) []time.Time {
	dateSet := make(map[string]time.Time, len(fixture.OHLCV))
	for _, bar := range fixture.OHLCV {
		parsed, err := time.Parse("2006-01-02", bar.TradeDate)
		if err != nil {
			continue
		}
		dateSet[bar.TradeDate] = parsed
	}
	days := make([]time.Time, 0, len(dateSet))
	for _, day := range dateSet {
		days = append(days, day)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	return days
}

// TestBenchmarkTradingDaysMatchFixture 钉住合成日历与 fixture 的一致性：
// 日历覆盖全部交易日期、无重复、升序。基准与 smoke 共用它，任一侧改口径
// 都会在这里先红（CORE-BENCH-CALENDAR-FIXTURE）。
func TestBenchmarkTradingDaysMatchFixture(t *testing.T) {
	fixture := loadBenchmarkFixture()
	require.NotNil(t, fixture, "fixture must load")

	days := benchmarkTradingDays(fixture)
	require.Len(t, days, fixture.Metadata.TradingDays,
		"合成日历必须恰好覆盖 fixture 声明的交易日数")
	require.NotEmpty(t, days)
	for i := 1; i < len(days); i++ {
		require.True(t, days[i-1].Before(days[i]),
			"合成日历必须严格升序：第 %d 天 %s 不早于第 %d 天 %s",
			i-1, days[i-1], i, days[i])
	}
}

// BenchmarkBacktest measures the 5-stock, 1-year backtest performance.
//
// Per-backtest cost (baseline without in-memory cache):
//   - warmCache: 1 HTTP POST
//   - getTradingDays: 1 HTTP GET
//   - Per trading day (252 days):
//     a. getOHLCV × 5 stocks  (5 HTTP GETs per day → 1,260 total)
//     b. detectRegime × 1/day  (252 HTTP POSTs)
//     c. getSignals (local registry → 0 HTTP)
//     d. calculatePosition × M signals (M HTTP POSTs per day)
//     e. checkStopLosses × 1/day (252 HTTP POSTs)
//
// With in-memory cache + parallel workers: all getOHLCV calls are instant.
func BenchmarkBacktest(b *testing.B) {
	fixture := loadBenchmarkFixture()
	if fixture == nil {
		b.Fatal("failed to load momentum-5stock-1yr fixture")
	}
	b.Logf("Fixture: %s, symbols=%v, days=%d",
		fixture.Metadata.Name, fixture.Metadata.Symbols, fixture.Metadata.TradingDays)

	// Pre-load OHLCV into the engine's in-memory cache.
	// This makes getOHLCV serve from memory instead of making HTTP calls.
	inMemoryOHLCV := make(map[string][]domain.OHLCV, len(fixture.Metadata.Symbols))
	for _, b := range fixture.OHLCV {
		t, _ := time.Parse("2006-01-02", b.TradeDate)
		inMemoryOHLCV[b.Symbol] = append(inMemoryOHLCV[b.Symbol], domain.OHLCV{
			Symbol:    b.Symbol,
			Date:      t,
			Open:      b.Open,
			High:      b.High,
			Low:       b.Low,
			Close:     b.Close,
			Volume:    b.Volume,
			LimitUp:   b.LimitUp,
			LimitDown: b.LimitDown,
		})
	}

	dataServer := httptest.NewServer(buildFixtureHandler(fixture))
	defer dataServer.Close()

	stratServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"signals": []domain.Signal{}})
	}))
	defer stratServer.Close()

	v := viper.New()
	v.Set("backtest.initial_capital", 1000000.0)
	v.Set("backtest.commission_rate", 0.0003)
	v.Set("backtest.slippage_rate", 0.0001)
	v.Set("backtest.risk_free_rate", 0.03)
	v.Set("backtest.seed", 42)
	v.Set("data_service.url", dataServer.URL)
	v.Set("strategy_service.url", stratServer.URL)

	logger := zerolog.New(zerolog.NewTestWriter(b))
	provider := marketdata.NewInMemoryProvider()
	// CORE-BENCH-CALENDAR-FIXTURE：与 TestBenchmarkSmoke 同一口径合成日历，
	// 否则 RunBacktest 会按 fail-closed 报 DATA_QUALITY 而拿不到 ns/op。
	provider.SetTradingDays(benchmarkTradingDays(fixture))
	eng, err := NewEngine(v, provider, logger)
	if err != nil {
		b.Fatalf("failed to create engine: %v", err)
	}

	// 进程内风控：CORE-RISK-REMOTE-FALLBACK-DEAD 之后 engine 不再回落 HTTP
	// risk-service，没有 RiskManager 就 fail-closed（与两个生产入口一致）。
	rm, err := risk.NewRiskManager(risk.BuiltinPolicy().Config, logger)
	if err != nil {
		b.Fatalf("failed to create risk manager: %v", err)
	}
	eng.SetRiskManager(rm)

	// Populate in-memory cache: getOHLCV now returns instantly.
	eng.LoadOHLCVInMemory(inMemoryOHLCV)
	// 8 parallel workers for per-stock data fetching within each day.
	eng.SetParallelWorkers(8)

	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := eng.RunBacktest(ctx, BacktestRequest{
			Strategy:       "momentum",
			StockPool:      fixture.Metadata.Symbols,
			StartDate:      fixture.Metadata.StartDate,
			EndDate:        fixture.Metadata.EndDate,
			InitialCapital: 1000000.0,
			RiskFreeRate:   ptrF64(0.03),
		})
		if err != nil {
			b.Fatalf("backtest failed: %v", err)
		}
	}
}

// TestBenchmarkSmoke verifies the benchmark setup produces a valid completed backtest.
func TestBenchmarkSmoke(t *testing.T) {
	fixture := loadBenchmarkFixture()
	require.NotNil(t, fixture, "fixture must load")
	require.NotEmpty(t, fixture.Metadata.Symbols)
	require.Greater(t, fixture.Metadata.TradingDays, 0)

	// Build in-memory OHLCV cache from fixture.
	inMemoryOHLCV := make(map[string][]domain.OHLCV, len(fixture.Metadata.Symbols))
	for _, b := range fixture.OHLCV {
		tm, _ := time.Parse("2006-01-02", b.TradeDate)
		inMemoryOHLCV[b.Symbol] = append(inMemoryOHLCV[b.Symbol], domain.OHLCV{
			Symbol: b.Symbol, Date: tm,
			Open: b.Open, High: b.High, Low: b.Low,
			Close: b.Close, Volume: b.Volume,
			LimitUp: b.LimitUp, LimitDown: b.LimitDown,
		})
	}
	// 与 BenchmarkBacktest 共用同一份合成日历（CORE-BENCH-CALENDAR-FIXTURE）。
	tradingDays := benchmarkTradingDays(fixture)

	dataServer := httptest.NewServer(buildFixtureHandler(fixture))
	defer dataServer.Close()
	stratServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"signals": []domain.Signal{}})
	}))
	defer stratServer.Close()

	v := viper.New()
	v.Set("backtest.initial_capital", 1000000.0)
	v.Set("backtest.commission_rate", 0.0003)
	v.Set("backtest.slippage_rate", 0.0001)
	v.Set("backtest.risk_free_rate", 0.03)
	v.Set("backtest.seed", 42)
	v.Set("data_service.url", dataServer.URL)
	v.Set("strategy_service.url", stratServer.URL)

	logger := zerolog.New(zerolog.NewTestWriter(t))
	provider := marketdata.NewInMemoryProvider()
	provider.SetTradingDays(tradingDays)
	eng, err := NewEngine(v, provider, logger)
	require.NoError(t, err)

	rm, err := risk.NewRiskManager(risk.BuiltinPolicy().Config, logger)
	require.NoError(t, err)
	eng.SetRiskManager(rm)

	eng.LoadOHLCVInMemory(inMemoryOHLCV)
	eng.SetParallelWorkers(4)

	ctx := context.Background()
	resp, err := eng.RunBacktest(ctx, BacktestRequest{
		Strategy:       "momentum",
		StockPool:      fixture.Metadata.Symbols,
		StartDate:      fixture.Metadata.StartDate,
		EndDate:        fixture.Metadata.EndDate,
		InitialCapital: 1000000.0,
		RiskFreeRate:   ptrF64(0.03),
	})
	require.NoError(t, err)
	assert.Equal(t, "completed", resp.Status)
	t.Logf("Backtest completed: total_return=%.4f, sharpe=%.2f, trades=%d",
		resp.TotalReturn, resp.SharpeRatio, resp.TotalTrades)
}
