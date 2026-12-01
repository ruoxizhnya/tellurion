package backtest

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/strategy"
)

import "tellurion/pkg/domain"

type mockProvider struct {
	name string
}

func (m *mockProvider) Name() string                                { return m.name }
func (m *mockProvider) CheckConnectivity(ctx context.Context) error { return nil }
func (m *mockProvider) GetOHLCV(ctx context.Context, symbol string, start, end time.Time) ([]domain.OHLCV, error) {
	return nil, nil
}
func (m *mockProvider) GetFundamental(ctx context.Context, symbol string, date time.Time) (*domain.Fundamental, error) {
	return nil, nil
}
func (m *mockProvider) GetStocks(ctx context.Context, exchange string) ([]domain.Stock, error) {
	return nil, nil
}
func (m *mockProvider) GetLatestPrice(ctx context.Context, symbol string) (float64, error) {
	return 0, nil
}
func (m *mockProvider) GetIndexConstituents(ctx context.Context, indexCode string) ([]string, error) {
	return nil, nil
}
func (m *mockProvider) GetTradingDays(ctx context.Context, start, end time.Time) ([]time.Time, error) {
	return nil, nil
}
func (m *mockProvider) GetStock(ctx context.Context, symbol string) (domain.Stock, error) {
	return domain.Stock{}, nil
}
func (m *mockProvider) BulkLoadOHLCV(ctx context.Context, symbols []string, start, end time.Time) (map[string][]domain.OHLCV, error) {
	return nil, nil
}
func (m *mockProvider) CheckCalendarExists(ctx context.Context, start, end time.Time) (bool, error) {
	return true, nil
}

func newTestEngine(t *testing.T) *Engine {
	t.Helper()
	v := viper.New()
	v.Set("backtest.initial_capital", 1000000.0)
	v.Set("backtest.commission_rate", 0.0003)
	v.Set("backtest.slippage_rate", 0.0001)
	v.Set("backtest.risk_free_rate", 0.03)
	// AUD-37: the trading rules are read from the TOP-LEVEL `trading` key,
	// not `backtest.trading` (that key never existed in config/*.yaml).
	v.Set("trading.stamp_tax_rate", 0.001)
	v.Set("trading.min_commission", 5.0)
	v.Set("trading.transfer_fee_rate", 0.00001)
	v.Set("trading.price_limit.normal", 0.10)
	v.Set("trading.price_limit.st", 0.05)
	v.Set("trading.price_limit.new", 0.20)
	v.Set("trading.new_stock_days", 60)

	eng, err := NewEngine(v, nil, zerolog.Nop())
	require.NoError(t, err)
	// 夹具默认给一个规则身份：引擎现在拒绝「写 provenance 但没有规则 hash」。
	eng.SetRiskRulesProvider(qt66DefaultProvider())
	return eng
}

func TestEngine_SetDataAdapter(t *testing.T) {
	eng := newTestEngine(t)
	assert.Nil(t, eng.DataAdapter())
	eng.SetDataAdapter(nil)
	assert.Nil(t, eng.DataAdapter())
}

func TestEngine_SetStore(t *testing.T) {
	eng := newTestEngine(t)
	eng.SetStore(nil)
	assert.Nil(t, eng.store)
}

func TestEngine_SwitchDataSource_NoAdapter(t *testing.T) {
	eng := newTestEngine(t)
	err := eng.SwitchDataSource(context.Background(), "test", nil)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "no DataAdapter set")
}

func TestEngine_SwitchDataSource_WithAdapter(t *testing.T) {
	eng := newTestEngine(t)

	// Create a mock provider for initial adapter
	initialProvider := &mockProvider{name: "postgres"}
	bus := marketdata.NewEventBus(1)
	adapter := marketdata.NewDataAdapter(bus, initialProvider, nil, zerolog.Nop())
	eng.SetDataAdapter(adapter)
	assert.NotNil(t, eng.DataAdapter())
	assert.Equal(t, "postgres", eng.DataAdapter().Primary())

	// Switch to a new provider
	newProvider := &mockProvider{name: "http"}
	err := eng.SwitchDataSource(context.Background(), "http", newProvider)
	assert.NoError(t, err)
	assert.Equal(t, "http", eng.DataAdapter().Primary())
}

func TestEngine_LoadFactorCache(t *testing.T) {
	eng := newTestEngine(t)

	cache := map[cdom.FactorType]map[time.Time]map[string]float64{
		cdom.FactorMomentum: {
			time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC): {
				"600000.SH": 1.5,
			},
		},
	}
	eng.LoadFactorCache(cache)

	z, ok := eng.GetFactorZScore(cdom.FactorMomentum, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), "600000.SH")
	assert.True(t, ok)
	assert.InDelta(t, 1.5, z, 0.001)
}

func TestEngine_GetFactorZScore_Miss(t *testing.T) {
	eng := newTestEngine(t)

	z, ok := eng.GetFactorZScore(cdom.FactorMomentum, time.Now(), "NOTEXIST.SH")
	assert.False(t, ok)
	assert.Equal(t, 0.0, z)
}

func TestEngine_GetFactorZScore_NoCache(t *testing.T) {
	eng := newTestEngine(t)
	eng.LoadFactorCache(nil)

	z, ok := eng.GetFactorZScore(cdom.FactorMomentum, time.Now(), "600000.SH")
	assert.False(t, ok)
	assert.Equal(t, 0.0, z)
}

func TestEngine_GetFactorZScore_WrongFactor(t *testing.T) {
	eng := newTestEngine(t)
	cache := map[cdom.FactorType]map[time.Time]map[string]float64{
		cdom.FactorMomentum: {
			time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC): {
				"600000.SH": 1.5,
			},
		},
	}
	eng.LoadFactorCache(cache)

	z, ok := eng.GetFactorZScore(cdom.FactorValue, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), "600000.SH")
	assert.False(t, ok)
	assert.Equal(t, 0.0, z)
}

func TestEngine_GetFactorZScore_WrongDate(t *testing.T) {
	eng := newTestEngine(t)
	cache := map[cdom.FactorType]map[time.Time]map[string]float64{
		cdom.FactorMomentum: {
			time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC): {
				"600000.SH": 1.5,
			},
		},
	}
	eng.LoadFactorCache(cache)

	z, ok := eng.GetFactorZScore(cdom.FactorMomentum, time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC), "600000.SH")
	assert.False(t, ok)
	assert.Equal(t, 0.0, z)
}

func TestEngine_SetRiskManager(t *testing.T) {
	eng := newTestEngine(t)
	eng.SetRiskManager(nil)
	assert.Nil(t, eng.riskManager)
}

// 护栏：GetResult 只是只读视图；真正的对外边界（ResponseFromState）必须做
// 防御拷贝，响应里的切片不能与 state 内部结果共享。
func TestResponseFromState_CopiesResultSlices(t *testing.T) {
	eng := newTestEngine(t)
	eng.stateStore.Put("bt-copy", &BacktestState{
		ID:     "bt-copy",
		Status: StatusCompleted,
		Result: &cdom.BacktestResult{
			StartDate:       date("2024-01-02"),
			EndDate:         date("2024-01-31"),
			PortfolioValues: []cdom.PortfolioValue{{TotalValue: 1.0}, {TotalValue: 1.1}},
			Trades:          []cdom.Trade{{Symbol: "600000.SH"}},
		},
	})

	resp, ok := eng.ResponseFromState("bt-copy")
	require.True(t, ok)
	require.Len(t, resp.PortfolioValues, 2)
	require.Len(t, resp.Trades, 1)

	resp.PortfolioValues[0].TotalValue = 99
	resp.Trades[0].Symbol = "TAMPERED"

	internal, err := eng.GetBacktestResult("bt-copy")
	require.NoError(t, err)
	require.NotNil(t, internal)
	assert.InDelta(t, 1.0, internal.PortfolioValues[0].TotalValue, 1e-9,
		"改响应里的权益曲线不能写回 state")
	assert.Equal(t, "600000.SH", internal.Trades[0].Symbol,
		"改响应里的成交不能写回 state")
}

func TestEngine_GetBacktestResult_NotFound(t *testing.T) {
	eng := newTestEngine(t)
	_, err := eng.GetBacktestResult("nonexistent")
	assert.Error(t, err)
}

func TestEngine_GetBacktestResult_Completed(t *testing.T) {
	eng := newTestEngine(t)
	eng.stateStore.Put("test-123", &BacktestState{ID: "test-123", Status: "completed", Result: &cdom.BacktestResult{TotalReturn: 0.15}})

	result, err := eng.GetBacktestResult("test-123")
	require.NoError(t, err)
	assert.InDelta(t, 0.15, result.TotalReturn, 0.001)
}

func TestEngine_GetBacktestResult_NotCompleted(t *testing.T) {
	eng := newTestEngine(t)
	eng.stateStore.Put("test-456", &BacktestState{ID: "test-456", Status: "running"})

	_, err := eng.GetBacktestResult("test-456")
	assert.Error(t, err)
}

// OBS-01（切片 2）：无效运行（Status="invalid"）同样已经有结果可读，
// GetBacktestResult 必须放行 —— 否则「为什么无效」（InvalidReasons）在
// 报告层 / UI 上不可见。running / failed 仍拒绝（见上一条）。
func TestEngine_GetBacktestResult_InvalidIsReadable(t *testing.T) {
	eng := newTestEngine(t)
	eng.stateStore.Put("test-invalid", &BacktestState{
		ID:     "test-invalid",
		Status: "invalid",
		Result: &cdom.BacktestResult{InvalidReasons: []string{"empty_universe", "zero_trades"}},
	})

	result, err := eng.GetBacktestResult("test-invalid")
	require.NoError(t, err, "无效运行的结果必须可读")
	require.NotNil(t, result)
	assert.Equal(t, []string{"empty_universe", "zero_trades"}, result.InvalidReasons)

	status, err := eng.GetBacktestStatus("test-invalid")
	require.NoError(t, err)
	assert.Equal(t, "invalid", status)
}

func TestEngine_GetBacktestTrades_NotFound(t *testing.T) {
	eng := newTestEngine(t)
	_, err := eng.GetBacktestTrades("nonexistent")
	assert.Error(t, err)
}

func TestEngine_GetBacktestTrades_Found(t *testing.T) {
	eng := newTestEngine(t)
	tracker := NewTracker(1000000, 0.0003, 0.001, defaultTradingConfig(), zerolog.Nop())
	day := time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC)
	tracker.ExecuteTrade("600000.SH", cdom.DirectionLong, 100, 10.0, day, nil)

	eng.stateStore.Put("test-trades", &BacktestState{ID: "test-trades", Status: "completed", Tracker: tracker})

	trades, err := eng.GetBacktestTrades("test-trades")
	require.NoError(t, err)
	assert.Len(t, trades, 1)
}

// QT-78：期末持仓访问器与 GetBacktestTrades 同一条路径（state.Tracker）。
func TestEngine_GetBacktestPositions_NotFound(t *testing.T) {
	eng := newTestEngine(t)
	_, err := eng.GetBacktestPositions("nonexistent")
	assert.Error(t, err)
}

func TestEngine_GetBacktestPositions_Found(t *testing.T) {
	eng := newTestEngine(t)
	tracker := NewTracker(1000000, 0.0003, 0.001, defaultTradingConfig(), zerolog.Nop())
	day := time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC)
	tracker.ExecuteTrade("600000.SH", cdom.DirectionLong, 100, 10.0, day, nil)

	eng.stateStore.Put("test-positions", &BacktestState{ID: "test-positions", Status: "completed", Tracker: tracker})

	positions, err := eng.GetBacktestPositions("test-positions")
	require.NoError(t, err)
	require.Len(t, positions, 1)
	assert.Equal(t, "600000.SH", positions[0].Symbol)
}

// QT-78：强平会把 Tracker 清空，读面必须返回强平前的快照。
func TestEngine_GetBacktestPositions_PrefersTerminalSnapshot(t *testing.T) {
	eng := newTestEngine(t)
	tracker := NewTracker(1000000, 0.0003, 0.001, defaultTradingConfig(), zerolog.Nop())

	st := &BacktestState{ID: "test-terminal", Status: "completed", Tracker: tracker}
	require.True(t, st.SetTerminalPositions([]domain.Position{
		{Symbol: "600519.SH", Quantity: 100, MarketValue: 150000},
	}))
	// 模拟收尾强平：Tracker 里已无持仓，快照仍在。
	eng.stateStore.Put("test-terminal", st)

	positions, err := eng.GetBacktestPositions("test-terminal")
	require.NoError(t, err)
	require.Len(t, positions, 1)
	assert.Equal(t, "600519.SH", positions[0].Symbol)
	assert.InDelta(t, 150000.0, positions[0].MarketValue, 1e-9)
}

// QT-78：空快照是一次真实观测（策略末日空仓），不能退回 Tracker 的残行。
func TestEngine_GetBacktestPositions_EmptySnapshotIsAuthoritative(t *testing.T) {
	eng := newTestEngine(t)
	tracker := NewTracker(1000000, 0.0003, 0.001, defaultTradingConfig(), zerolog.Nop())
	day := time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC)
	tracker.ExecuteTrade("600000.SH", cdom.DirectionLong, 100, 10.0, day, nil)

	st := &BacktestState{ID: "test-terminal-empty", Status: "completed", Tracker: tracker}
	require.True(t, st.SetTerminalPositions(nil))
	eng.stateStore.Put("test-terminal-empty", st)

	positions, err := eng.GetBacktestPositions("test-terminal-empty")
	require.NoError(t, err)
	assert.Empty(t, positions)
}

// QT-78：整轮 run —— 收尾强平后 Tracker 必为空，读面仍给出末日收盘持仓。
func TestEngine_GetBacktestPositions_SurvivesForceClose(t *testing.T) {
	eng := qt02Engine(t)
	const name = "qt78-terminal-positions"
	require.NoError(t, strategy.GlobalRegisterFactory(func() strategy.Strategy {
		return &qt02Probe{name: name, wantIdx: qt02LastIdx}
	}))

	resp, err := eng.RunBacktest(context.Background(), BacktestRequest{
		Strategy:       name,
		StockPool:      []string{qt02Symbol},
		StartDate:      qt02Day(0).Format("2006-01-02"),
		EndDate:        qt02Day(qt02LastIdx).Format("2006-01-02"),
		InitialCapital: 1_000_000,
		FillTiming:     string(FillTimingSameClose),
	})
	require.NoError(t, err)
	require.Len(t, qt02OpeningTrades(resp), 1,
		"本用例的前提是末日仍有持仓（status=%s invalid=%v trades=%+v）", resp.Status, resp.InvalidReasons, resp.Trades)

	// 前提：强平真的发生了 —— 否则本用例证明不了快照路径。
	state, ok := eng.stateStore.Get(resp.ID)
	require.True(t, ok)
	assert.Empty(t, state.Tracker.GetAllPositions(), "收尾强平后 Tracker 应为空")

	positions, err := eng.GetBacktestPositions(resp.ID)
	require.NoError(t, err)
	require.Len(t, positions, 1)
	assert.Equal(t, qt02Symbol, positions[0].Symbol)
	assert.Greater(t, positions[0].Quantity, 0.0)
	assert.Greater(t, positions[0].MarketValue, 0.0, "快照需带末日收盘市值（权重口径）")
}

func TestEngine_GetBacktestEquity_NotFound(t *testing.T) {
	eng := newTestEngine(t)
	_, err := eng.GetBacktestEquity("nonexistent")
	assert.Error(t, err)
}
func TestEngine_GetBacktestEquity_Found(t *testing.T) {
	eng := newTestEngine(t)
	tracker := NewTracker(1000000, 0.0003, 0.001, defaultTradingConfig(), zerolog.Nop())
	day := time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC)
	tracker.RecordDailyValue(day, map[string]float64{})

	eng.stateStore.Put("test-equity", &BacktestState{ID: "test-equity", Status: "completed", Tracker: tracker})

	curve, err := eng.GetBacktestEquity("test-equity")
	require.NoError(t, err)
	assert.Len(t, curve, 1)
}

func TestEngine_GetBacktestStatus_NotFound(t *testing.T) {
	eng := newTestEngine(t)
	_, err := eng.GetBacktestStatus("nonexistent")
	assert.Error(t, err)
}

func TestEngine_GetBacktestStatus_Found(t *testing.T) {
	eng := newTestEngine(t)
	eng.stateStore.Put("test-status", &BacktestState{ID: "test-status", Status: "running"})

	status, err := eng.GetBacktestStatus("test-status")
	require.NoError(t, err)
	assert.Equal(t, "running", status)
}

func TestEngine_LoadOHLCVInMemory(t *testing.T) {
	eng := newTestEngine(t)
	data := map[string][]domain.OHLCV{
		"600000.SH": {
			{Symbol: "600000.SH", Date: time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC), Open: 10.0, Close: 10.5},
		},
	}
	eng.LoadOHLCVInMemory(data)
	// P1-16 (ADR-020): access via CacheManager sub-component.
	// S7-P2-1: use Snapshot() — direct field access to
	// inMemoryOHLCVAtomic is no longer possible from the parent package
	// after CacheManager moved to the cache/ subpackage.
	assert.Equal(t, data, eng.CacheManager().Snapshot())

	// Passing nil clears the cache. To keep the L1 atomic snapshot valid
	// (lock-free readers never observe a nil pointer), the cache is reset to
	// an empty map rather than left as nil. Symbol lookups still fall through
	// to the provider, matching the documented "L1 miss → provider fallback"
	// contract.
	eng.LoadOHLCVInMemory(nil)
	snap := eng.CacheManager().Snapshot()
	assert.NotNil(t, snap)
	assert.Empty(t, snap)
}

func TestEngine_hasSTPrefix(t *testing.T) {
	// AUD-08 (ODR-065 H4): this table previously asserted
	// {"*STXYZ.SH", false} — i.e. it encoded the name[:2] bug as the
	// specification. Fixing AUD-08 reddens that assertion, which is
	// exactly the trap the audit called out ("would be mistaken for a
	// regression and rolled back"). The expectations are corrected
	// here, in the same commit as the fix.
	//
	// Note the inputs are stock NAMES, not ts_codes — the production
	// call site passes stockName ("*ST某某"), and the old table's use
	// of symbol-shaped strings ("*STXYZ.SH") obscured that.
	tests := []struct {
		name string
		isST bool
	}{
		{"ST某某", true},
		{"*ST某某", true},  // was false — the bug
		{"SST某某", true},  // was absent — also never matched
		{"S*ST某某", true}, // was absent — also never matched
		{"平安银行", false},
		{"600000.SH", false}, // a ts_code is not a name; not ST
		{"stabc", false},     // lowercase is not the exchange convention
		{"ST", true},         // bare prefix
		{"S", false},         // too short
		{"", false},          // empty
		{" ST某某", true},      // leading whitespace tolerated
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.isST, hasSTPrefix(tc.name))
		})
	}
}

func TestDateRangeBounds(t *testing.T) {
	mkBars := func(dates ...string) []domain.OHLCV {
		out := make([]domain.OHLCV, 0, len(dates))
		for _, s := range dates {
			d, _ := time.Parse("2006-01-02", s)
			out = append(out, domain.OHLCV{Symbol: "X", Date: d, Close: 1.0})
		}
		return out
	}

	t.Run("empty slice", func(t *testing.T) {
		lo, hi := dateRangeBounds(nil, time.Now(), time.Now())
		assert.Equal(t, 0, lo)
		assert.Equal(t, -1, hi)
	})

	t.Run("single bar", func(t *testing.T) {
		bars := mkBars("2024-01-02")
		lo, hi := dateRangeBounds(bars,
			time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC))
		assert.Equal(t, 0, lo)
		assert.Equal(t, 0, hi)
	})

	t.Run("range fully inside", func(t *testing.T) {
		bars := mkBars("2024-01-02", "2024-01-03", "2024-01-04", "2024-01-05")
		lo, hi := dateRangeBounds(bars,
			time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC),
			time.Date(2024, 1, 4, 0, 0, 0, 0, time.UTC))
		assert.Equal(t, 1, lo)
		assert.Equal(t, 2, hi)
	})

	t.Run("range entirely before data (no match)", func(t *testing.T) {
		bars := mkBars("2024-01-10", "2024-01-11")
		lo, hi := dateRangeBounds(bars,
			time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2024, 1, 5, 0, 0, 0, 0, time.UTC))
		// All bars are after `end`, so lo is the index of the first bar > end
		// and hi is one less. lo=0, hi=-1 → lo > hi → empty range.
		assert.Equal(t, 0, lo)
		assert.Equal(t, -1, hi)
		assert.True(t, lo > hi, "expected lo>hi for empty match: lo=%d hi=%d", lo, hi)
	})

	t.Run("range entirely after data (no match)", func(t *testing.T) {
		bars := mkBars("2024-01-02", "2024-01-03")
		lo, hi := dateRangeBounds(bars,
			time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2024, 6, 30, 0, 0, 0, 0, time.UTC))
		// No bar >= start, lo returns n (==2) and hi is one before.
		assert.Equal(t, 2, lo)
		assert.True(t, hi < lo, "expected hi<lo when no bars match: lo=%d hi=%d", lo, hi)
	})

	t.Run("range covers all", func(t *testing.T) {
		bars := mkBars("2024-01-02", "2024-01-03", "2024-01-04")
		lo, hi := dateRangeBounds(bars,
			time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC))
		assert.Equal(t, 0, lo)
		assert.Equal(t, len(bars)-1, hi)
	})

	t.Run("end equals last bar date (inclusive)", func(t *testing.T) {
		bars := mkBars("2024-01-02", "2024-01-03", "2024-01-04")
		end := time.Date(2024, 1, 4, 0, 0, 0, 0, time.UTC)
		lo, hi := dateRangeBounds(bars, end, end)
		assert.Equal(t, 2, lo)
		assert.Equal(t, 2, hi)
	})
}

// riskFreeProbeEngine 按给定的**配置层** risk_free_rate 建一台引擎
// （nil = 配置里不写这个键）。
func riskFreeProbeEngine(t *testing.T, cfgRate *float64) *Engine {
	t.Helper()
	registerQT20Probe(t)
	v := viper.New()
	v.Set("backtest.initial_capital", 1_000_000.0)
	v.Set("backtest.commission_rate", 0.0003)
	v.Set("backtest.slippage_rate", 0.0001)
	v.Set("trading.stamp_tax_rate", 0.001)
	v.Set("trading.min_commission", 5.0)
	if cfgRate != nil {
		// 显式写进配置：这条用例要区分「没配」与「配了 0」。
		v.Set("backtest.risk_free_rate", *cfgRate)
	}
	eng, err := NewEngine(v, provenanceProvider(t, []string{"600000.SH"}, 260), zerolog.Nop())
	require.NoError(t, err)
	applyOptions(eng, provenanceBaseOptions(t))
	return eng
}

// runRiskFreeProbe 跑一笔确定成交的探针，返回这次 run 的 Sharpe。
func runRiskFreeProbe(t *testing.T, eng *Engine, reqRate *float64) float64 {
	t.Helper()
	const days = 260
	resp, err := eng.RunBacktest(context.Background(), BacktestRequest{
		Strategy:       qt20ProbeName,
		StockPool:      []string{"600000.SH"},
		StartDate:      provenanceTestStart.Format("2006-01-02"),
		EndDate:        provenanceTestStart.AddDate(0, 0, days-1).Format("2006-01-02"),
		InitialCapital: 1_000_000,
		RiskFreeRate:   reqRate,
		FillTiming:     FillTimingSameClose.String(),
		StrategyParams: map[string]any{"fire_idx": float64(5), "weight": 0.1},
	})
	require.NoError(t, err)
	return resp.SharpeRatio
}

// TestRunBacktest_RiskFreeRateTriState 钉住 contracts v0.17.0 AD-4 的请求层三态：
//
//   - 省略（nil）⇒ 进程配置的默认口径（0.03，NewEngine 填的 DefaultRiskFreeRate）；
//   - 显式 0 ⇒ 就是 0%，不得被 `> 0` / `== 0` 兜底成 3%；
//   - 正常值 ⇒ 原样参与风险调整后的收益。
//
// 观测点是 Sharpe：它在引擎里按 (mean - risk_free) 计算，rf 被吞成默认值时
// 「显式 0」与「省略」的结果会一模一样 —— 那正是这条用例要抓的退化。
func TestRunBacktest_RiskFreeRateTriState(t *testing.T) {
	def := runRiskFreeProbe(t, riskFreeProbeEngine(t, nil), nil)
	explicitDefault := runRiskFreeProbe(t, riskFreeProbeEngine(t, nil), ptrF64(DefaultRiskFreeRate))
	zero := runRiskFreeProbe(t, riskFreeProbeEngine(t, nil), ptrF64(0))

	require.NotZero(t, def, "夹具自检：探针必须成交，否则 rf 差异不可观测")
	assert.InDelta(t, def, explicitDefault, 1e-9,
		"省略与显式 0.03 必须同结果（省略走的就是这个默认值）")
	assert.Greater(t, zero, def,
		"显式 0%% 必须真的按 0%% 计算，不能与省略（0.03）同值")
}

// TestRunBacktest_ConfigRiskFreeRateZeroIsZero 钉住 AD-4 的**配置层**：
// 配置文件里写 `risk_free_rate: 0` 必须表达 0%，而请求省略时生效值就是它。
//
// 此前 `config.RiskFreeRate == 0 ⇒ 0.03` 在活路径上，配置只能表达「不写」，
// 写 0 等于写 3% —— 这一层三态没落地的缺口由这条用例封住。
func TestRunBacktest_ConfigRiskFreeRateZeroIsZero(t *testing.T) {
	baseline := runRiskFreeProbe(t, riskFreeProbeEngine(t, nil), nil)
	cfgZero := runRiskFreeProbe(t, riskFreeProbeEngine(t, ptrF64(0)), nil)
	cfgZeroWithRequestZero := runRiskFreeProbe(t, riskFreeProbeEngine(t, ptrF64(0)), ptrF64(0))

	require.NotZero(t, baseline, "夹具自检：探针必须成交")
	assert.Greater(t, cfgZero, baseline,
		"配置 risk_free_rate: 0 必须生效为 0%%（高于默认 3%%），不能被 `== 0` 兜成 3%%")
	assert.InDelta(t, cfgZero, cfgZeroWithRequestZero, 1e-12,
		"请求省略时用配置的 0%%；请求再写一次 0%% 结果必须相同")

	// 配置给非零值时仍然是「配置值参与计算」，而不是恒等于默认值。
	assert.Less(t, runRiskFreeProbe(t, riskFreeProbeEngine(t, ptrF64(0.5)), nil), baseline,
		"配置 50%% 必须让 Sharpe 低于默认 3%%，证明配置值真的进了公式")
}

// TestRunBacktest_InitialCapitalIsRequired 钉住 AD-3：未填（0）与显式 0 都拒，
// 不再回落到 config / DefaultInitialCapital。
func TestRunBacktest_InitialCapitalIsRequired(t *testing.T) {
	eng := newTestEngineWithProvider(t, provenanceProvider(t, []string{"600000.SH"}, 60))
	applyOptions(eng, provenanceBaseOptions(t))

	_, err := eng.RunBacktest(context.Background(), BacktestRequest{
		Strategy:  qt20ProbeName,
		StockPool: []string{"600000.SH"},
		StartDate: provenanceTestStart.Format("2006-01-02"),
		EndDate:   provenanceTestStart.AddDate(0, 0, 59).Format("2006-01-02"),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "initial_capital", "错误必须点名字段")
}

// TestFormatDrawdownDate 钉住响应层的空串口径：零值 = 全期无回撤，
// 不得格式化成 0001-01-01（那会被读成「0001 年发生过回撤」）。
func TestFormatDrawdownDate(t *testing.T) {
	assert.Equal(t, "", formatDrawdownDate(nil))
	zero := time.Time{}
	assert.Equal(t, "", formatDrawdownDate(&zero), "零时刻同样是无回撤，不得输出 0001-01-01")
	maxDDDate := time.Date(2024, 5, 6, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, "2024-05-06", formatDrawdownDate(&maxDDDate))
}
