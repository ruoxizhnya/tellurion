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
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/event"
	"tellurion/pkg/strategy"
)

// hostTestStrategy 是宿主用例的纯行情策略基座。
type hostTestStrategy struct {
	*strategy.BaseStrategy
	gen func(ctx context.Context, bars map[string][]domain.OHLCV, portfolio *domain.Portfolio) ([]strategy.Signal, error)
}

func (s *hostTestStrategy) GenerateSignals(ctx context.Context, bars map[string][]domain.OHLCV, portfolio *domain.Portfolio) ([]strategy.Signal, error) {
	return s.gen(ctx, bars, portfolio)
}

func (s *hostTestStrategy) Weight(strategy.Signal, float64) float64 { return 0 }

// hostFundamentalStrategy 额外声明 FundamentalAware，用于钉住能力缺口。
type hostFundamentalStrategy struct {
	*hostTestStrategy
}

func (s *hostFundamentalStrategy) SetFundamentals(map[string]strategy.FundamentalSeries) {}

// registerHostStrategy 把测试策略注册进 DefaultRegistry（每用例唯一名字）。
func registerHostStrategy(t *testing.T, name string, gen func(context.Context, map[string][]domain.OHLCV, *domain.Portfolio) ([]strategy.Signal, error)) {
	t.Helper()
	err := strategy.DefaultRegistry.RegisterFactory(func() strategy.Strategy {
		return &hostTestStrategy{
			BaseStrategy: strategy.NewBaseStrategy(name, "wiring host test strategy"),
			gen:          gen,
		}
	})
	require.NoError(t, err, "注册测试策略 %q", name)
}

// runHostKernel 用生产同款装配（barSource + 策略宿主）跑一次事件内核 run。
func runHostKernel(t *testing.T, reader fakeReader, req cengine.BacktestRequest) (*cengine.BacktestResponse, error) {
	t.Helper()
	kernel := event.NewKernel(&eventBarSource{router: reader, asm: testAssembler(t)}, event.KernelConfig{}).
		WithStrategySource(newStrategySourceFactory(zerolog.Nop()))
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

	resp, err := runHostKernel(t, reader, cengine.BacktestRequest{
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

// TestStrategyHostFailClosedOnCapabilityGap 钉住能力缺口 fail-closed。
func TestStrategyHostFailClosedOnCapabilityGap(t *testing.T) {
	const name = "host_test_needs_fundamentals"
	err := strategy.DefaultRegistry.RegisterFactory(func() strategy.Strategy {
		return &hostFundamentalStrategy{hostTestStrategy: &hostTestStrategy{
			BaseStrategy: strategy.NewBaseStrategy(name, "needs fundamentals"),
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

	_, runErr := runHostKernel(t, reader, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.Error(t, runErr, "需要基本面供给的策略必须 fail-closed")
	assert.Contains(t, runErr.Error(), "基本面")
	assert.Contains(t, runErr.Error(), name)
}

// TestStrategyHostFailClosedOnWeightlessBuy 钉住「无 target_weight 的买入」拒绝。
func TestStrategyHostFailClosedOnWeightlessBuy(t *testing.T) {
	const name = "host_test_plain_buy"
	registerHostStrategy(t, name, func(_ context.Context, _ map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
		return []strategy.Signal{{Symbol: "600000.SH", Action: "buy", Strength: 0.5}}, nil
	})

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {dailyRow("600000.SH", d1, 10)},
	}}

	_, err := runHostKernel(t, reader, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.Error(t, err, "没有目标权重的买入无法在事件内核里复现仓位，必须拒绝")
	assert.Contains(t, err.Error(), targetWeightKey)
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
	_, err := runHostKernel(t, reader, cengine.BacktestRequest{
		Strategy:       name,
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "stock_pool"), "错误必须点名 stock_pool，得到: %v", err)
}
