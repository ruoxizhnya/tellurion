package risk

// DD-10 联动缺口：`regime` 缺失时不许「按 sideways 默认」或直接崩溃。
//
// 旧世界假设：Trend 恒为 sideways，于是「缺 regime 就补 {sideways, medium}」看起来
// 无害；批量路径连这个补丁都没有，nil 会直接在 calculateBaseWeightFromRegime 里
// 解引用崩掉（`POST /api/risk/calculate_position` 省略 regime 即可触发）。
// DD-10 让 trend 变成三值之后，这两种处理都不可接受：前者把「输入缺失」伪装成
// 「震荡市」，后者是崩溃。口径统一为 fail-closed。

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
)

func TestCalculatePositionRejectsMissingRegime(t *testing.T) {
	rm, err := NewRiskManager(DefaultRiskManagerConfig(), zerolog.Nop())
	require.NoError(t, err)

	portfolio := &domain.Portfolio{TotalValue: 1_000_000, Cash: 1_000_000}
	signal := domain.Signal{Symbol: "600000.SH", Strength: 1.0}

	_, err = rm.CalculatePosition(context.Background(), signal, portfolio, nil, 10.0, sizingBars(signal.Symbol))
	require.Error(t, err, "缺 regime 必须拒绝，不得静默补 sideways/medium 默认档")
	assert.Contains(t, err.Error(), "regime")
}

func TestCalculatePositionsBatchRejectsMissingRegime(t *testing.T) {
	rm, err := NewRiskManager(DefaultRiskManagerConfig(), zerolog.Nop())
	require.NoError(t, err)

	portfolio := &domain.Portfolio{TotalValue: 1_000_000, Cash: 1_000_000}
	signal := domain.Signal{Symbol: "600000.SH", Strength: 1.0}

	_, err = rm.CalculatePositionsBatch(context.Background(), []domain.Signal{signal}, portfolio, nil,
		map[string]float64{signal.Symbol: 10.0},
		map[string][]domain.OHLCV{signal.Symbol: sizingBars(signal.Symbol)})
	require.Error(t, err, "批量路径此前会 nil 解引用崩溃，必须改为明确拒绝")
	assert.Contains(t, err.Error(), "regime")
}
