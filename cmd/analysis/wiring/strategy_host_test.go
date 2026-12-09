package wiring

// K3 切片 B/C 的装配判据：事件内核的策略宿主。
//
// 判据：`go test ./cmd/analysis/wiring -run TestStrategyHost -v`。
//
// 覆盖：
//   - 取数标的：signals 优先，stock_pool 兜底，两者皆空即拒绝；
//   - 纯行情策略经宿主驱动事件内核跑完，目标权重持久（策略某天不发声 ≠ 清仓）；
//   - 能力缺口（基本面等）与「无 target_weight 的买入」一律 fail-closed 点名；
//   - 缺 stock_pool 的 run 在入口就拒绝。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	"tellurion/pkg/domain"
	"tellurion/pkg/event"
	"tellurion/pkg/strategy"
	_ "tellurion/pkg/strategy/plugins" // 内置策略注册（真实插件端到端用例）
)

// hostTestStrategy 是宿主用例的纯行情策略基座。
type hostTestStrategy struct {
	*strategy.BaseStrategy
	gen    func(ctx context.Context, bars map[string][]domain.OHLCV, portfolio *domain.Portfolio) ([]strategy.Signal, error)
	weight func(sig strategy.Signal, portfolioValue float64) float64
}

func (s *hostTestStrategy) GenerateSignals(ctx context.Context, bars map[string][]domain.OHLCV, portfolio *domain.Portfolio) ([]strategy.Signal, error) {
	return s.gen(ctx, bars, portfolio)
}

func (s *hostTestStrategy) Weight(sig strategy.Signal, portfolioValue float64) float64 {
	if s.weight != nil {
		return s.weight(sig, portfolioValue)
	}
	return 0
}

// hostIntradayStrategy 声明 IntradayAware 并记录收到的供给（切片 E 日内判据）。
type hostIntradayStrategy struct {
	*hostTestStrategy
	features strategy.IntradayFeatureProvider
}

func (s *hostIntradayStrategy) SetIntradayFeatures(p strategy.IntradayFeatureProvider) {
	s.features = p
}

// registerHostStrategy 把测试策略注册进 DefaultRegistry（每用例唯一名字）。
func registerHostStrategy(t *testing.T, name string, gen func(context.Context, map[string][]domain.OHLCV, *domain.Portfolio) ([]strategy.Signal, error)) {
	t.Helper()
	registerHostStrategyWithWeight(t, name, gen, nil)
}

// registerHostStrategyWithWeight 同上，并注入策略自己的 Weight()。
func registerHostStrategyWithWeight(t *testing.T, name string, gen func(context.Context, map[string][]domain.OHLCV, *domain.Portfolio) ([]strategy.Signal, error), weight func(strategy.Signal, float64) float64) {
	t.Helper()
	err := strategy.DefaultRegistry.RegisterFactory(func() strategy.Strategy {
		return &hostTestStrategy{
			BaseStrategy: strategy.NewBaseStrategy(name, "wiring host test strategy"),
			gen:          gen,
			weight:       weight,
		}
	})
	require.NoError(t, err, "注册测试策略 %q", name)
}

// runHostKernel 用生产同款装配（barSource + 策略宿主）跑一次事件内核 run。
// store 传 nil = 纯行情策略用例（需要数据面的策略会在探测处 fail-closed）。
// reader 同时作为日线与日内取数面（fakeReader 按频率过滤）。
func runHostKernel(t *testing.T, reader fakeReader, store StrategyHostStore, req cengine.BacktestRequest) (*cengine.BacktestResponse, error) {
	t.Helper()
	barSource := &eventBarSource{router: reader, asm: testAssembler(t)}
	kernel := event.NewKernel(barSource, event.KernelConfig{}).
		WithStrategySource(newStrategySourceFactory(barSource, reader, store, zerolog.Nop()))
	return kernel.RunBacktest(context.Background(), req)
}

// TestStrategyHostBarSymbolsUsesStockPool 钉住取数标的的第二来源。
func TestStrategyHostBarSymbolsUsesStockPool(t *testing.T) {
	day1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	rows := map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", day1, 10)},
		"000001.SZ": {dailyRow("000001.SZ", day1, 12)},
		"999999.SH": {dailyRow("999999.SH", day1, 1)},
	}
	src := &eventBarSource{router: fakeReader{rows: rows}, asm: testAssembler(t)}

	bars, err := src.DailyBars(context.Background(), cengine.BacktestRequest{
		StartDate: "2026-09-01",
		EndDate:   "2026-09-01",
		StockPool: []string{"600000.SH", "000001.SZ"},
	})
	require.NoError(t, err)
	require.Len(t, bars, 2, "signals 为空时按 stock_pool 取数")
	for _, bar := range bars {
		assert.NotEqual(t, "999999.SH", bar.Symbol(), "不在 stock_pool 里的标的不得进入事件内核")
	}

	_, err = src.DailyBars(context.Background(), cengine.BacktestRequest{
		StartDate: "2026-09-01",
		EndDate:   "2026-09-01",
		IndexCode: "000300.SH",
	})
	require.Error(t, err, "signals / stock_pool 都为空必须拒绝（index_code 展开未接线）")
	assert.Contains(t, err.Error(), "stock_pool")
}

// TestStrategyHostPinsTargetWeightsAcrossSilentDays 钉住「策略不发声 ≠ 清仓」：
// 策略只在第 1 日给权重，之后两天无信号，持仓必须延续并随价格升值。
func TestStrategyHostPinsTargetWeightsAcrossSilentDays(t *testing.T) {
	const name = "host_test_first_day_only"
	registerHostStrategy(t, name, func(_ context.Context, bars map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
		sym := "600000.SH"
		if len(bars[sym]) != 1 {
			return nil, nil
		}
		return []strategy.Signal{{
			Symbol:   sym,
			Action:   "buy",
			Metadata: map[string]any{targetWeightKey: 0.5},
		}}, nil
	})

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	d3 := time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {
			dailyRow("600000.SH", d1, 10),
			dailyRow("600000.SH", d2, 11),
			dailyRow("600000.SH", d3, 12),
		},
	}}

	resp, err := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
		RunID:          "host-test-silent-days",
	})
	require.NoError(t, err)
	require.Len(t, resp.PortfolioValues, 3)

	// 「不发声 ≠ 清仓」：若第 2 日起目标被当成 0，仓位会在第 2 日被清掉，
	// 末日权益回落到 ~5 万现金；权重持久时末日权益 ≈ 5 万现金 + 5000 股 × 12 元。
	first := resp.PortfolioValues[0].TotalValue
	last := resp.PortfolioValues[2].TotalValue
	assert.Greater(t, last, 105000.0,
		"策略无信号的日子必须延续目标权重（若被当成清仓，末日权益只剩现金）")
	assert.Greater(t, last, first*1.05, "持仓延续后应随 10→12 的价格升值")
}

// TestStrategyHostInjectsIntraday 钉住切片 E 的日内覆盖：声明 IntradayAware
// 的策略必须拿到按回放日绑定的分钟特征供给，且特征值与分钟 bar 一致
// （open_momentum_30m = 09:59 收 / 09:30 开 - 1）。
func TestStrategyHostInjectsIntraday(t *testing.T) {
	const name = "host_test_intraday"
	const symbol = "600000.SH"
	err := strategy.DefaultRegistry.RegisterFactory(func() strategy.Strategy {
		s := &hostIntradayStrategy{hostTestStrategy: &hostTestStrategy{
			BaseStrategy: strategy.NewBaseStrategy(name, "intraday strategy"),
		}}
		s.gen = func(_ context.Context, bars map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
			if s.features == nil {
				return nil, errors.New("日内供给未注入")
			}
			series := bars[symbol]
			if len(series) == 0 {
				return nil, errors.New("当日行情缺失")
			}
			day := series[len(series)-1].Date
			asOf := time.Date(day.Year(), day.Month(), day.Day(), 10, 30, 0, 0, market.AsiaShanghai)
			v, ok := s.features.IntradayFeature(context.Background(), symbol, "open_momentum_30m", asOf)
			if !ok {
				return nil, errors.New("开盘半小时动量特征不可得")
			}
			if math.Abs(v-0.02) > 1e-9 {
				return nil, fmt.Errorf("开盘半小时动量 = %v，期望 0.02", v)
			}
			return []strategy.Signal{{
				Symbol:   symbol,
				Action:   "buy",
				Metadata: map[string]any{targetWeightKey: 0.5},
			}}, nil
		}
		return s
	})
	require.NoError(t, err)

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	rows := []market.OHLCV{dailyRow(symbol, d1, 10)}
	rows = append(rows,
		intradayRow(symbol, d1, 9, 30, 10.0, 10.0),
		intradayRow(symbol, d1, 9, 40, 10.1, 10.1),
		intradayRow(symbol, d1, 9, 59, 10.2, 10.2),
	)
	reader := fakeReader{rows: map[string][]market.OHLCV{symbol: rows}}

	resp, err := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{symbol},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.NoError(t, err)
	assert.Greater(t, resp.TotalTrades, 0, "策略读到日内特征后应产生成交")
}

// TestStrategyHostFailClosedWhenIntradayMissing 钉住日内 fail-closed：声明
// IntradayAware 但区间内没有任何分钟 bar 时拒绝，不带着空供给跑出一份结果。
func TestStrategyHostFailClosedWhenIntradayMissing(t *testing.T) {
	const name = "host_test_needs_intraday"
	err := strategy.DefaultRegistry.RegisterFactory(func() strategy.Strategy {
		return &hostIntradayStrategy{hostTestStrategy: &hostTestStrategy{
			BaseStrategy: strategy.NewBaseStrategy(name, "needs intraday"),
			gen: func(context.Context, map[string][]domain.OHLCV, *domain.Portfolio) ([]strategy.Signal, error) {
				return nil, nil
			},
		}}
	})
	require.NoError(t, err)

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", d1, 10)},
	}}

	_, runErr := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.Error(t, runErr, "需要日内供给却没有分钟数据的策略必须 fail-closed")
	assert.Contains(t, runErr.Error(), "日内")
	assert.Contains(t, runErr.Error(), name)
}

// TestStrategyHostFoldsStrengthViaStrategyWeight 钉住「方向 + Strength」类信号的
// 折算口径：没有 target_weight 的买入必须走策略自己的 Weight()，宿主不另写一套。
func TestStrategyHostFoldsStrengthViaStrategyWeight(t *testing.T) {
	const name = "host_test_strength_buy"
	registerHostStrategyWithWeight(t, name,
		func(_ context.Context, _ map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
			return []strategy.Signal{{Symbol: "600000.SH", Action: "buy", Strength: 1.0}}, nil
		},
		func(strategy.Signal, float64) float64 { return 0.5 },
	)

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", d1, 10)},
	}}

	resp, err := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.NoError(t, err)
	require.NotEmpty(t, resp.Trades)
	assert.Equal(t, cdom.DirectionLong, resp.Trades[0].Direction)
	assert.InDelta(t, 5000, resp.Trades[0].Quantity, 1e-9,
		"Weight()=0.5 ⇒ 目标 5 万 / 10 元 = 5000 股（若宿主把 Strength 直接当权重，会是 10000 股）")
}

// TestStrategyHostFailClosedOnInvalidWeight 钉住「Weight() 越界」fail-closed：
// 策略给出 1.5 的目标权重时拒绝，不截断成 1.0。
func TestStrategyHostFailClosedOnInvalidWeight(t *testing.T) {
	const name = "host_test_invalid_weight"
	registerHostStrategyWithWeight(t, name,
		func(_ context.Context, _ map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
			return []strategy.Signal{{Symbol: "600000.SH", Action: "buy", Strength: 0.5}}, nil
		},
		func(strategy.Signal, float64) float64 { return 1.5 },
	)

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", d1, 10)},
	}}

	_, err := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.Error(t, err, "越界权重必须拒绝")
	assert.Contains(t, err.Error(), "Weight()")
	assert.Contains(t, err.Error(), "[0,1]")
}

// TestStrategyHostRequiresStockPool 钉住缺票池的 run 在入口拒绝。
func TestStrategyHostRequiresStockPool(t *testing.T) {
	const name = "host_test_requires_pool"
	registerHostStrategy(t, name, func(context.Context, map[string][]domain.OHLCV, *domain.Portfolio) ([]strategy.Signal, error) {
		return nil, nil
	})

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", d1, 10)},
	}}
	_, err := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       name,
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "stock_pool"), "错误必须点名 stock_pool，得到: %v", err)
}

// TestStrategyHostRunsRealMomentumPlugin 钉住真实内置插件（纯行情 + Weight 折算）
// 经宿主在事件内核里跑通：一条上涨、一条下跌，动量策略应只买上涨的那条。
func TestStrategyHostRunsRealMomentumPlugin(t *testing.T) {
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var rising, falling []market.OHLCV
	for i := 0; i < 8; i++ {
		day := base.AddDate(0, 0, i)
		rising = append(rising, dailyRow("600000.SH", day, 10+float64(i)*0.5))
		falling = append(falling, dailyRow("000001.SZ", day, 12-float64(i)*0.5))
	}
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": rising,
		"000001.SZ": falling,
	}}

	resp, err := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       "momentum",
		StockPool:      []string{"600000.SH", "000001.SZ"},
		StrategyParams: map[string]any{"lookback_days": 5, "top_n": 1, "rebalance_frequency": "daily"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-08",
	})
	require.NoError(t, err)
	require.NotEmpty(t, resp.Trades, "动量策略应买入上涨标的")

	boughtFalling := false
	for _, tr := range resp.Trades {
		if tr.Symbol == "000001.SZ" && tr.Direction == cdom.DirectionLong {
			boughtFalling = true
		}
	}
	assert.False(t, boughtFalling, "下跌标的动量为负，不应被买入")
}

// TestStrategyHostEventRunRecordsReference 钉住切片 D 与 E 的接合：策略宿主
// 路径经生产同款 `eventMetricsRunner` 跑完后，reference 坐标（quant.reference_runs）
// 必须落账——策略路径没有静态 signals，signals_hash 为空串，定义身份仍覆盖
// 策略 / 参数 / 窗口。
func TestStrategyHostEventRunRecordsReference(t *testing.T) {
	const name = "host_test_reference"
	registerHostStrategy(t, name, func(_ context.Context, _ map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
		return []strategy.Signal{{
			Symbol:   "600000.SH",
			Action:   "buy",
			Metadata: map[string]any{targetWeightKey: 0.5},
		}}, nil
	})

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", d1, 10)},
	}}
	barSource := &eventBarSource{router: reader, asm: testAssembler(t)}
	rec := &captureReferenceRecorder{}
	runner := &eventMetricsRunner{
		kernel: event.NewKernel(barSource, event.KernelConfig{}).
			WithStrategySource(newStrategySourceFactory(barSource, reader, nil, zerolog.Nop())),
		recorder: rec,
		phase:    backtest.PhaseBeforeK3,
	}

	resp, err := runner.RunBacktest(context.Background(), cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.NoError(t, err)
	require.NotNil(t, rec.rec, "策略宿主路径的 reference 产物必须落账")
	assert.Equal(t, event.KernelName, rec.rec.Engine)
	assert.Equal(t, string(backtest.PhaseBeforeK3), rec.rec.AuthorityPhase)
	assert.Len(t, rec.rec.DefinitionHash, 64, "definition_hash 必须是 64 hex")
	assert.Empty(t, rec.rec.SignalsHash, "策略路径没有静态 signals，signals_hash 必须为空串")
	assert.NotEmpty(t, rec.rec.RunID)
	assert.Equal(t, rec.rec.RunID, resp.ID, "无调用方 run_id 时坐标回填进响应")
	assert.NotEmpty(t, rec.rec.MetricsJSON)
}

type fakeHostStore struct {
	fundamentals    map[string][]domain.Fundamental
	prior           map[string]domain.DailyBasicValuation
	history         map[string][]domain.DailyBasicValuation
	fundamentalsHit int
	valuationHit    int
}

func (s *fakeHostStore) GetFundamentalsPITBulk(_ context.Context, symbols []string, _ time.Time) (map[string][]domain.Fundamental, error) {
	s.fundamentalsHit++
	return s.fundamentals, nil
}

func (s *fakeHostStore) GetDailyBasicValuations(_ context.Context, symbols []string, _ time.Time) (map[string]domain.DailyBasicValuation, error) {
	s.valuationHit++
	return s.prior, nil
}

func (s *fakeHostStore) GetDailyBasicHistory(_ context.Context, symbols []string, _, _ time.Time) (map[string][]domain.DailyBasicValuation, error) {
	return s.history, nil
}

// hostDataStrategy 同时声明 FundamentalAware + ValuationAware，记录收到的数据面。
type hostDataStrategy struct {
	*hostTestStrategy
	fundamentals map[string]strategy.FundamentalSeries
	valuation    strategy.ValuationReader
}

func (s *hostDataStrategy) SetFundamentals(records map[string]strategy.FundamentalSeries) {
	s.fundamentals = records
}

func (s *hostDataStrategy) SetValuationReader(reader strategy.ValuationReader) {
	s.valuation = reader
}

// TestStrategyHostInjectsFundamentalsAndValuations 钉住切片 E 的数据面注入：
// 声明 FundamentalAware / ValuationAware 的策略必须拿到与批式引擎同口径的快照。
func TestStrategyHostInjectsFundamentalsAndValuations(t *testing.T) {
	const name = "host_test_data_plane"
	err := strategy.DefaultRegistry.RegisterFactory(func() strategy.Strategy {
		s := &hostDataStrategy{hostTestStrategy: &hostTestStrategy{
			BaseStrategy: strategy.NewBaseStrategy(name, "data plane strategy"),
		}}
		s.gen = func(_ context.Context, _ map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
			if len(s.fundamentals) == 0 {
				return nil, errors.New("基本面快照未注入")
			}
			if s.valuation == nil {
				return nil, errors.New("估值读取器未注入")
			}
			rows := s.valuation([]string{"600000.SH"})
			if _, ok := rows["600000.SH"]; !ok {
				return nil, errors.New("估值读取器拿不到当日快照")
			}
			return []strategy.Signal{{
				Symbol:   "600000.SH",
				Action:   "buy",
				Metadata: map[string]any{targetWeightKey: 0.5},
			}}, nil
		}
		return s
	})
	require.NoError(t, err)

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", d1, 10)},
	}}
	store := &fakeHostStore{
		fundamentals: map[string][]domain.Fundamental{
			"600000.SH": {{}},
		},
		history: map[string][]domain.DailyBasicValuation{
			"600000.SH": {{TradeDate: d1}},
		},
	}

	resp, err := runHostKernel(t, reader, store, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.NoError(t, err)
	assert.Greater(t, resp.TotalTrades, 0)
	assert.Equal(t, 1, store.fundamentalsHit, "基本面快照每次 run 只取一次")
	assert.Equal(t, 1, store.valuationHit, "估值先验快照每次 run 只取一次")
}

// TestStrategyHostDataPlaneRequiresStore 钉住：要数据面但 store 未装配即拒绝。
func TestStrategyHostDataPlaneRequiresStore(t *testing.T) {
	const name = "host_test_data_requires_store"
	err := strategy.DefaultRegistry.RegisterFactory(func() strategy.Strategy {
		return &hostDataStrategy{hostTestStrategy: &hostTestStrategy{
			BaseStrategy: strategy.NewBaseStrategy(name, "data plane strategy"),
			gen: func(context.Context, map[string][]domain.OHLCV, *domain.Portfolio) ([]strategy.Signal, error) {
				return nil, nil
			},
		}}
	})
	require.NoError(t, err)

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", d1, 10)},
	}}
	_, runErr := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.Error(t, runErr)
	assert.Contains(t, runErr.Error(), "store")
}

// hostFactorUserStrategy 声明因子依赖，并在信号生成时读取动量因子。
type hostFactorUserStrategy struct {
	*hostTestStrategy
	factor strategy.FactorZScoreReader
}

func (s *hostFactorUserStrategy) SetFactorCache(r strategy.FactorZScoreReader) { s.factor = r }

func (s *hostFactorUserStrategy) RequiredFactors() []cdom.FactorType {
	return []cdom.FactorType{cdom.FactorMomentum}
}

// TestStrategyHostDerivesFactors 钉住切片 E 的因子覆盖：宿主用暖机行情现场
// 派生策略必需因子（复用批式引擎同一实现），策略在当日读到合法 z-score。
func TestStrategyHostDerivesFactors(t *testing.T) {
	const name = "host_test_factor_user"
	const symbol = "600000.SH"
	err := strategy.DefaultRegistry.RegisterFactory(func() strategy.Strategy {
		s := &hostFactorUserStrategy{hostTestStrategy: &hostTestStrategy{
			BaseStrategy: strategy.NewBaseStrategy(name, "factor user"),
		}}
		s.gen = func(_ context.Context, ohlcv map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
			if s.factor == nil {
				return nil, errors.New("因子读取器未注入")
			}
			series := ohlcv[symbol]
			if len(series) == 0 {
				return nil, errors.New("当日行情缺失")
			}
			z, ok := s.factor(cdom.FactorMomentum, series[len(series)-1].Date, symbol)
			if !ok {
				return nil, errors.New("动量因子在当日不可得")
			}
			if math.IsNaN(z) || math.IsInf(z, 0) {
				return nil, errors.New("动量因子不是有限值")
			}
			return []strategy.Signal{{
				Symbol:   symbol,
				Action:   "buy",
				Metadata: map[string]any{targetWeightKey: 0.5},
			}}, nil
		}
		return s
	})
	require.NoError(t, err)

	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var fast, slow []market.OHLCV
	for i := 0; i < 60; i++ {
		day := base.AddDate(0, 0, i)
		fast = append(fast, dailyRow(symbol, day, 10*math.Pow(1.005, float64(i))))
		slow = append(slow, dailyRow("000001.SZ", day, 10*math.Pow(1.001, float64(i))))
	}
	reader := fakeReader{rows: map[string][]market.OHLCV{symbol: fast, "000001.SZ": slow}}

	// run 窗口 = 第 50..52 天；因子暖机窗口（前 45 天）由宿主自行多取。
	resp, err := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{symbol, "000001.SZ"},
		InitialCapital: 100000,
		StartDate:      base.AddDate(0, 0, 50).Format("2006-01-02"),
		EndDate:        base.AddDate(0, 0, 52).Format("2006-01-02"),
	})
	require.NoError(t, err)
	require.Len(t, resp.PortfolioValues, 3)
	assert.Greater(t, resp.TotalTrades, 0, "策略读到因子后应产生成交")
}
