package wiring

// 切片 E5：策略可见 OHLCV 的 Turnover / TradeDays 富化。
//
// 判据：`go test ./cmd/analysis/wiring -run TestStrategyHostCarriesTurnoverAndTradeDays -v`。

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/strategy"
)

// dailyRowWithExtras 在 dailyRow 之上补 Turnover / TradeDays（原始日线行口径）。
func dailyRowWithExtras(symbol string, day time.Time, close, turnover float64, tradeDays int) market.OHLCV {
	row := dailyRow(symbol, day, close)
	row.Turnover = &turnover
	row.TradeDays = &tradeDays
	return row
}

// hostExtrasStrategy 校验策略可见的 OHLCV 带上了原始日线的 Turnover / TradeDays。
type hostExtrasStrategy struct {
	*hostTestStrategy
	seen bool
}

// TestStrategyHostCarriesTurnoverAndTradeDays 钉住：事件内核策略宿主给出的
// `domain.OHLCV` 必须带原始日线的 Turnover / TradeDays（MarketBar 不携带这两列）；
// 原始行未披露时保持 nil，不写 0。
func TestStrategyHostCarriesTurnoverAndTradeDays(t *testing.T) {
	const name = "host_test_turnover"
	const rich, sparse = "600000.SH", "000001.SZ"
	err := strategy.DefaultRegistry.RegisterFactory(func() strategy.Strategy {
		s := &hostExtrasStrategy{hostTestStrategy: &hostTestStrategy{
			BaseStrategy: strategy.NewBaseStrategy(name, "turnover visibility"),
		}}
		s.gen = func(_ context.Context, bars map[string][]domain.OHLCV, _ *domain.Portfolio) ([]strategy.Signal, error) {
			hits := bars[rich]
			if len(hits) == 0 {
				return nil, errors.New("富化标的的行情缺失")
			}
			bar := hits[len(hits)-1]
			if bar.Turnover == nil || *bar.Turnover != 1234567.5 {
				return nil, fmt.Errorf("turnover = %v，期望 1234567.5", bar.Turnover)
			}
			if bar.TradeDays == nil || *bar.TradeDays != 42 {
				return nil, fmt.Errorf("trade_days = %v，期望 42", bar.TradeDays)
			}
			sparseBars := bars[sparse]
			if len(sparseBars) == 0 {
				return nil, errors.New("未披露标的的行情缺失")
			}
			if last := sparseBars[len(sparseBars)-1]; last.Turnover != nil || last.TradeDays != nil {
				return nil, errors.New("原始行未披露 Turnover/TradeDays 时必须保持 nil（缺失 ≠ 0）")
			}
			s.seen = true
			return []strategy.Signal{{
				Symbol:   rich,
				Action:   "buy",
				Metadata: map[string]any{targetWeightKey: 0.5},
			}}, nil
		}
		return s
	})
	require.NoError(t, err)

	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	reader := fakeReader{rows: map[string][]market.OHLCV{
		rich:   {dailyRowWithExtras(rich, d1, 10, 1234567.5, 42)},
		sparse: {dailyRow(sparse, d1, 12)},
	}}

	resp, err := runHostKernel(t, reader, nil, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{rich, sparse},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-01",
	})
	require.NoError(t, err)
	assert.Greater(t, resp.TotalTrades, 0, "策略读到合法 OHLCV 后应产生成交")
}

// TestDailyExtrasMissingReaderIsNil 钉住：取数面不提供原始行时宿主不失败，
// 策略看到的是 nil（未披露），而不是 0。
func TestDailyExtrasMissingReaderIsNil(t *testing.T) {
	var extras map[string]map[string]market.OHLCV
	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	rows := []market.OHLCV{dailyRowWithExtras("600000.SH", d1, 10, 1, 1)}
	extras = indexDailyRows(rows)
	require.Len(t, extras, 1)
	require.Contains(t, extras["600000.SH"], "2026-09-01")

	// 无原始行：nil 索引 → toOHLCV 保持 nil。
	src := &strategySignalSource{extras: nil}
	out := src.toOHLCV(market.MarketBar{})
	assert.Nil(t, out.Turnover)
	assert.Nil(t, out.TradeDays)
}

// 防「eventBarSource 不再实现 dailyRowSource」的静默退化：接口断言。
var _ dailyRowSource = (*eventBarSource)(nil)
