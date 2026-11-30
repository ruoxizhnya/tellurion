package wiring

// P1a④ 装配腿：`LivePortfolioReader` 把 broker 通道 + 行情面翻成裁决需要的
// 账户事实。这里钉的是「事实口径」本身 —— 权益取谁、持仓市值怎么退、参考价
// 从哪来、查不到时是否报错（而不是悄悄给 0 让权重裁决失效）。

import (
	"context"
	"errors"
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/trading"
)

// gateTrader 是 LiveTrader 的最小替身：显式给出账户 / 持仓 / 各自的错误。
type gateTrader struct {
	account    *trading.AccountInfo
	accountErr error
	positions  []trading.PositionInfo
	posErr     error
}

func (g *gateTrader) SubmitOrder(context.Context, string, cdom.Direction, domain.OrderType, float64, float64) (*trading.OrderResult, error) {
	return nil, errors.New("not used")
}
func (g *gateTrader) CancelOrder(context.Context, string) error                      { return nil }
func (g *gateTrader) GetOrder(context.Context, string) (*trading.OrderResult, error) { return nil, nil }
func (g *gateTrader) GetPositions(context.Context) ([]trading.PositionInfo, error) {
	return g.positions, g.posErr
}
func (g *gateTrader) GetAccount(context.Context) (*trading.AccountInfo, error) {
	return g.account, g.accountErr
}
func (g *gateTrader) Name() string                      { return "gate_trader" }
func (g *gateTrader) HealthCheck(context.Context) error { return nil }
func (g *gateTrader) EmergencyFlatten(context.Context, string) (*trading.EmergencyFlattenResult, error) {
	return &trading.EmergencyFlattenResult{}, nil
}

var _ trading.LiveTrader = (*gateTrader)(nil)

func TestLivePortfolioReader_AccountView(t *testing.T) {
	t.Parallel()

	trader := &gateTrader{
		account: &trading.AccountInfo{TotalAssets: 1_000_000},
		positions: []trading.PositionInfo{
			{Symbol: "600000.SH", Quantity: 1000, CurrentPrice: 10, MarketValue: 10_000},
			// MarketValue 缺省（0）：按 Quantity × CurrentPrice 退算，不丢这一行。
			{Symbol: "000001.SZ", Quantity: 200, CurrentPrice: 5},
			{Symbol: "", Quantity: 100, CurrentPrice: 1}, // 脏行：跳过
		},
	}
	reader := NewLivePortfolioReader(trader, nil)

	view, err := reader.AccountView(context.Background())
	require.NoError(t, err)
	assert.InDelta(t, 1_000_000, view.Equity, 1e-9)
	assert.InDelta(t, 10_000, view.PositionValue["600000.SH"], 1e-9)
	assert.InDelta(t, 1_000, view.PositionValue["000001.SZ"], 1e-9, "MarketValue 缺省时必须按 数量×现价 退算")
	assert.NotContains(t, view.PositionValue, "", "空 symbol 的脏行不得进权重表")
}

func TestLivePortfolioReader_AccountViewErrors(t *testing.T) {
	t.Parallel()

	_, err := NewLivePortfolioReader(nil, nil).AccountView(context.Background())
	require.Error(t, err, "未接 broker 通道必须报错（裁决侧据此拒绝）")
	assert.Contains(t, err.Error(), "not attached")

	_, err = NewLivePortfolioReader(&gateTrader{accountErr: errors.New("broker 502")}, nil).
		AccountView(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "broker 502")

	_, err = NewLivePortfolioReader(&gateTrader{}, nil).AccountView(context.Background())
	require.Error(t, err, "broker 返回空账户快照必须报错，不能当 0 权益")
	assert.Contains(t, err.Error(), "no account snapshot")

	_, err = NewLivePortfolioReader(&gateTrader{
		account: &trading.AccountInfo{TotalAssets: 1},
		posErr:  errors.New("positions timeout"),
	}, nil).AccountView(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "positions timeout")
}

func TestLivePortfolioReader_ReferencePrice(t *testing.T) {
	t.Parallel()

	// 持仓里有该票：直接用持仓现价，不问行情面。
	provider := marketdata.NewInMemoryProvider()
	provider.SetPrice("600000.SH", 99) // 行情面的值不应被选中
	trader := &gateTrader{
		positions: []trading.PositionInfo{{Symbol: "600000.SH", Quantity: 100, CurrentPrice: 11}},
	}
	price, err := NewLivePortfolioReader(trader, provider).ReferencePrice(context.Background(), "600000.SH")
	require.NoError(t, err)
	assert.InDelta(t, 11, price, 1e-9, "持仓现价优先于行情面")

	// 无持仓：问行情 provider。
	price, err = NewLivePortfolioReader(&gateTrader{}, provider).ReferencePrice(context.Background(), "600000.SH")
	require.NoError(t, err)
	assert.InDelta(t, 99, price, 1e-9)

	// 两边都没有：报错（裁决侧据此拒绝市价单，而不是跳过权重）。
	_, err = NewLivePortfolioReader(&gateTrader{}, nil).ReferencePrice(context.Background(), "000001.SZ")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no market data provider")

	_, err = NewLivePortfolioReader(&gateTrader{}, marketdata.NewInMemoryProvider()).
		ReferencePrice(context.Background(), "000001.SZ")
	require.Error(t, err, "行情面没有该票时必须报错")
}
