package trading_test

// P1a④ 的行为腿（CORE-V2-P1A-CHECKORDER-ZERO-BROKER，ODR-075 D1）：
// ExecEngine.Submit 被风控拒绝时**不碰 broker**，且返回专用拒绝错误码。
//
// 与 exec_submit_risk_check_test.go 的分工：那份是 AST 结构护栏（存在 / 先后 /
// 实义），盯的是「以后改坏了代码形状」；本文件是行为腿，盯的是「今天真的拦住了」。
// 两条都要，缺一条都会留出「结构对但裁决被吞」或「行为对但结构可以绕过」的口子。

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/risk"
	"tellurion/pkg/trading"
)

// countingBroker 记录 SubmitOrder 的调用次数：拒绝路径的核心判据是「0 次」。
type countingBroker struct {
	mu      sync.Mutex
	submits int
	orders  []domain.Order
	err     error
}

func (b *countingBroker) Connect() error    { return nil }
func (b *countingBroker) Disconnect() error { return nil }

func (b *countingBroker) SubmitOrder(order domain.Order) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.submits++
	b.orders = append(b.orders, order)
	if b.err != nil {
		return "", b.err
	}
	return "broker-order-1", nil
}

func (b *countingBroker) CancelOrder(string) error                 { return nil }
func (b *countingBroker) GetOrderStatus(string) (string, error)    { return "pending", nil }
func (b *countingBroker) GetPositions() ([]domain.Position, error) { return nil, nil }
func (b *countingBroker) GetAccountBalance() (float64, error)      { return 1_000_000, nil }

func (b *countingBroker) calls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.submits
}

// tradingPortfolio 是 risk.PortfolioReader 的最小实现（只用权益）。
type tradingPortfolio struct{ equity float64 }

func (p tradingPortfolio) AccountView(context.Context) (risk.AccountView, error) {
	return risk.AccountView{Equity: p.equity}, nil
}

func (tradingPortfolio) ReferencePrice(context.Context, string) (float64, error) {
	return 10, nil
}

func newTradingGate(t *testing.T) *risk.StandardRiskEngine {
	t.Helper()
	gate, err := risk.NewStandardRiskEngine(risk.BuiltinPolicy(), tradingPortfolio{equity: 1_000_000}, nil)
	require.NoError(t, err)
	return gate
}

// execIntent 构造一笔经执行引擎报送的订单意图。
//
// V3 M1 T5：意图必须携带 decision_id（CheckOrder 空即拒），执行引擎只透传。
// `execDecisionID` 是这里固定的测试决策身份。
const execDecisionID = "9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d"

func execIntent(qty, price float64) risk.OrderIntent {
	return risk.OrderIntent{
		OrderID:    "ord-exec-1",
		RunID:      "run-exec-1",
		DecisionID: execDecisionID,
		Symbol:     "000001.SZ",
		Side:       cdom.DirectionLong,
		OrderType:  domain.OrderTypeLimit,
		Qty:        qty,
		Price:      price,
		Ts:         time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC),
	}
}

// TestExecSubmitRiskCheck_RejectedOrderNeverReachesBroker：被拒 ⇒ broker 0 次调用，
// 错误可被 errors.Is(err, risk.ErrOrderRejected) 识别且带 risk_rejected 码。
func TestExecSubmitRiskCheck_RejectedOrderNeverReachesBroker(t *testing.T) {
	t.Parallel()

	broker := &countingBroker{}
	engine, err := trading.NewStandardExecEngine(newTradingGate(t), broker)
	require.NoError(t, err)

	// 150 股不是主板整手 ⇒ 数量规则拒绝，且不会走到权重/停牌。
	_, err = engine.Submit(context.Background(), execIntent(150, 10))
	require.Error(t, err)

	assert.Equal(t, 0, broker.calls(), "被拒订单不得报送 broker（broker 调用次数必须为 0）")
	assert.True(t, errors.Is(err, risk.ErrOrderRejected), "必须是风控拒绝专用错误：%v", err)
	assert.Contains(t, err.Error(), risk.ErrCodeRiskRejected)

	var rejected *risk.RejectionError
	require.ErrorAs(t, err, &rejected)
	assert.Equal(t, "quantity", rejected.Rule)
}

// TestExecSubmitRiskCheck_EmptyDecisionIDNeverReachesBroker：V3 M1 T5 的第二个
// 调用点。执行引擎不生成、不派生决策身份 —— 空 `decision_id` 必须在风控挂点被拒，
// broker 零调用，且拒绝原因是身份缺失（不是某道闸门命中）。
func TestExecSubmitRiskCheck_EmptyDecisionIDNeverReachesBroker(t *testing.T) {
	t.Parallel()

	for name, decisionID := range map[string]string{
		"完全空串": "",
		"只有空白": "   ",
	} {
		decisionID := decisionID
		t.Run(name, func(t *testing.T) {
			broker := &countingBroker{}
			engine, err := trading.NewStandardExecEngine(newTradingGate(t), broker)
			require.NoError(t, err)

			intent := execIntent(100, 10)
			intent.DecisionID = decisionID
			_, err = engine.Submit(context.Background(), intent)
			require.Error(t, err, "空 decision_id 的订单不得报送，也不得被静默补一个身份")

			assert.Equal(t, 0, broker.calls(), "身份缺失的订单不得触碰 broker")
			assert.True(t, errors.Is(err, risk.ErrOrderRejected), "必须是风控拒绝专用错误：%v", err)
			var rejected *risk.RejectionError
			require.ErrorAs(t, err, &rejected)
			assert.Equal(t, risk.ErrReasonDecisionIDMissing, rejected.Reason,
				"拒绝原因必须逐字是 identity missing，而不是某道闸门")
		})
	}
}

// TestExecSubmitRiskCheck_AllowedOrderReachesBrokerOnce：放行 ⇒ broker 恰好 1 次，
// 且搬运的订单字段与意图一致（防「过闸门但改单」）。
func TestExecSubmitRiskCheck_AllowedOrderReachesBrokerOnce(t *testing.T) {
	t.Parallel()

	broker := &countingBroker{}
	engine, err := trading.NewStandardExecEngine(newTradingGate(t), broker)
	require.NoError(t, err)

	orderID, err := engine.Submit(context.Background(), execIntent(100, 10))
	require.NoError(t, err)

	assert.Equal(t, "broker-order-1", orderID)
	assert.Equal(t, 1, broker.calls(), "放行订单必须且只能报送一次")

	require.Len(t, broker.orders, 1)
	sent := broker.orders[0]
	assert.Equal(t, "ord-exec-1", sent.ID)
	assert.Equal(t, "000001.SZ", sent.Symbol)
	assert.Equal(t, cdom.DirectionLong, sent.Direction)
	assert.InDelta(t, 100, sent.Quantity, 1e-9)
	assert.InDelta(t, 10, sent.LimitPrice, 1e-9)
}

// TestExecSubmitRiskCheck_RiskErrorDoesNotReachBroker：风控自身报错（不是拒绝裁决）
// 同样不得放行 —— 闸门故障必须落在安全侧。
func TestExecSubmitRiskCheck_RiskErrorDoesNotReachBroker(t *testing.T) {
	t.Parallel()

	broker := &countingBroker{}
	engine, err := trading.NewStandardExecEngine(errRiskEngine{}, broker)
	require.NoError(t, err)

	_, err = engine.Submit(context.Background(), execIntent(100, 10))
	require.Error(t, err)
	assert.Equal(t, 0, broker.calls(), "风控报错时不得报送")
	assert.NotContains(t, err.Error(), risk.ErrCodeRiskRejected, "风控故障与拒绝裁决是两种错误，不能混为一谈")
}

// TestNewStandardExecEngine_RequiresDependencies：缺风控或缺 broker 都在构造期拒绝。
func TestNewStandardExecEngine_RequiresDependencies(t *testing.T) {
	t.Parallel()

	_, err := trading.NewStandardExecEngine(nil, &countingBroker{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "risk engine")

	_, err = trading.NewStandardExecEngine(newTradingGate(t), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "broker")
}

// TestStandardExecEngine_CancelAndBrokerDelegate：Cancel 与 Broker 是薄委派，
// 但必须真的接到注入的 broker 上（否则「cancel 成功」会是假成功）。
func TestStandardExecEngine_CancelAndBrokerDelegate(t *testing.T) {
	t.Parallel()

	broker := &countingBroker{}
	engine, err := trading.NewStandardExecEngine(newTradingGate(t), broker)
	require.NoError(t, err)

	assert.Same(t, broker, engine.Broker(), "Broker() 必须返回注入的那个 broker")
	assert.NoError(t, engine.Cancel(context.Background(), "order-x"))
}

// errRiskEngine 是「风控自己挂了」的替身（裁决不可得 ≠ 拒绝）。
type errRiskEngine struct{}

func (errRiskEngine) CalculatePosition(context.Context, domain.Signal, *domain.Portfolio, *cdom.MarketRegime, float64, []domain.OHLCV) (domain.PositionSize, error) {
	return domain.PositionSize{}, nil
}

func (errRiskEngine) DetectRegime(context.Context, []domain.OHLCV) (*cdom.MarketRegime, error) {
	return nil, nil
}

func (errRiskEngine) CheckStopLoss(context.Context, []domain.Position, map[string]float64, *cdom.MarketRegime) ([]domain.StopLossEvent, error) {
	return nil, nil
}

func (errRiskEngine) CheckOrder(context.Context, risk.OrderIntent) (risk.Verdict, error) {
	return risk.Verdict{}, errors.New("risk: verdict unavailable")
}
