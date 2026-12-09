package wiring

// K3 覆盖门禁：事件内核策略宿主必须能跑完注册表里的每一个策略。
//
// 判据：`go test ./cmd/analysis/wiring -run TestStrategyHostCoversAllRegisteredStrategies -v`。
//
// 这条用例的价值：新增一个实现未知能力接口 / 缺数据面接线的策略时，它会在这里
// 变红，而不是等到 K3 权威切换后才发现「有些策略跑不了」。

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/strategy"
)

// TestStrategyHostCoversAllRegisteredStrategies 对注册表里的每个生产策略跑一次
// 事件内核宿主 run（同一份合成行情 + 数据面替身），要求全部完成。
//
// 过滤 `host_test_` 前缀：本包的用例会把测试策略注册进同一个全局 registry，
// 它们不是生产策略，不该被覆盖门禁统计。
func TestStrategyHostCoversAllRegisteredStrategies(t *testing.T) {
	names := make([]string, 0)
	for _, name := range strategy.DefaultRegistry.List() {
		if strings.HasPrefix(name, "host_test_") {
			continue
		}
		names = append(names, name)
	}
	require.NotEmpty(t, names, "注册表里没有生产策略 —— 覆盖门禁没有可测对象")

	const symA, symB = "600000.SH", "000001.SZ"
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var rowsA, rowsB []market.OHLCV
	for i := 0; i < 60; i++ {
		day := base.AddDate(0, 0, i)
		rowsA = append(rowsA, dailyRow(symA, day, 10*math.Pow(1.003, float64(i))))
		rowsB = append(rowsB, dailyRow(symB, day, 10*math.Pow(1.001, float64(i))))
	}
	reader := fakeReader{rows: map[string][]market.OHLCV{symA: rowsA, symB: rowsB}}
	store := &fakeHostStore{
		fundamentals: map[string][]domain.Fundamental{symA: {{}}, symB: {{}}},
		history: map[string][]domain.DailyBasicValuation{
			symA: {{TradeDate: base.AddDate(0, 0, 50)}},
			symB: {{TradeDate: base.AddDate(0, 0, 50)}},
		},
	}

	for _, name := range names {
		name := name
		t.Run(name, func(t *testing.T) {
			// run 窗口取第 50..59 天：留出因子暖机 / 指标回看跨度。
			_, err := runHostKernel(t, reader, store, cengine.BacktestRequest{
				Strategy:       name,
				StockPool:      []string{symA, symB},
				InitialCapital: 100000,
				StartDate:      base.AddDate(0, 0, 50).Format("2006-01-02"),
				EndDate:        base.AddDate(0, 0, 59).Format("2006-01-02"),
			})
			require.NoErrorf(t, err,
				"策略 %q 必须能被事件内核策略宿主跑完（K3 覆盖门禁；缺数据面接线在这里暴露）", name)
		})
	}
}
