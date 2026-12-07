package risk

import (
	"context"
	"errors"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
)

// P1a④（CORE-V2-P1A-CHECKORDER-ZERO-BROKER，ODR-075 D1）的行为腿：
// 五条裁决各一条用例（数量 / 停牌 / 权重 / 零值 fail-closed / 放行），
// 外加「查不到事实 ⇒ 拒绝」的 fail-closed 变形。

// fakePortfolio 是 PortfolioReader 的测试替身：显式给出权益、持仓市值与参考价，
// 任何缺失都按「查不到」报错（而不是零值）。
type fakePortfolio struct {
	view    AccountView
	viewErr error

	prices    map[string]float64
	priceErr  error
	priceCall int
}

func (f *fakePortfolio) AccountView(context.Context) (AccountView, error) {
	if f.viewErr != nil {
		return AccountView{}, f.viewErr
	}
	return f.view, nil
}

func (f *fakePortfolio) ReferencePrice(_ context.Context, symbol string) (float64, error) {
	f.priceCall++
	if f.priceErr != nil {
		return 0, f.priceErr
	}
	price, ok := f.prices[symbol]
	if !ok {
		return 0, errors.New("no quote for " + symbol)
	}
	return price, nil
}

// fakeTradability 是 TradabilityReader 的测试替身。
type fakeTradability struct {
	tradable bool
	reason   string
	err      error
	seenAt   time.Time
}

func (f *fakeTradability) IsTradable(_ context.Context, _ string, at time.Time) (bool, string, error) {
	f.seenAt = at
	if f.err != nil {
		return false, "", f.err
	}
	return f.tradable, f.reason, nil
}

// gatePolicy 是裁决测试的基准限额：单票 10%（与出厂值同量级）。
func gatePolicy() Policy {
	return Policy{Config: DefaultRiskManagerConfig(), Source: "builtin_default"}
}

func newGate(t *testing.T, pf PortfolioReader, trad TradabilityReader) *StandardRiskEngine {
	t.Helper()
	engine, err := NewStandardRiskEngine(gatePolicy(), pf, trad)
	require.NoError(t, err)
	return engine
}

// buyIntent 构造一笔主板买单（100 股整手）。
//
// V3 M1 T5 起意图必须携带 decision_id（空即拒），所以替身固定给一个测试决策身份；
// 需要验「空即拒」的用例自己把它清空。
func buyIntent(symbol string, qty, price float64) OrderIntent {
	return OrderIntent{
		OrderID:    "ord-1",
		RunID:      "run-1",
		DecisionID: "6f1b0c2d3e4f5a6b7c8d9e0f1a2b3c4d",
		Symbol:     symbol,
		Side:       cdom.DirectionLong,
		OrderType:  domain.OrderTypeLimit,
		Qty:        qty,
		Price:      price,
		Ts:         time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC),
	}
}

// TestCheckOrder_QuantityReject：150 股不是整手 ⇒ 数量规则拒绝。
func TestCheckOrder_QuantityReject(t *testing.T) {
	t.Parallel()

	engine := newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil)
	verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 150, 10))
	require.NoError(t, err)

	assert.False(t, verdict.Allowed, "非整手数量必须拒绝")
	assert.Contains(t, verdict.Reason, "quantity", "拒绝原因必须点名数量规则")

	rej := VerdictError(verdict)
	require.Error(t, rej)
	assert.True(t, errors.Is(rej, ErrOrderRejected), "拒绝必须可被 errors.Is 识别")
	var typed *RejectionError
	require.ErrorAs(t, rej, &typed)
	assert.Equal(t, "quantity", typed.Rule)
}

// TestCheckOrder_WeightReject：1 万股 × 100 元 = 100 万，占 100 万权益的 100%
// ⇒ 超过 10% 单票上限，拒绝。
func TestCheckOrder_WeightReject(t *testing.T) {
	t.Parallel()

	engine := newGate(t, &fakePortfolio{
		view:   AccountView{Equity: 1_000_000},
		prices: map[string]float64{"000001.SZ": 100},
	}, nil)
	verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 10_000, 100))
	require.NoError(t, err)

	assert.False(t, verdict.Allowed, "超单票权重上限必须拒绝")
	assert.Contains(t, verdict.Reason, "position_weight")
	assert.Contains(t, verdict.Reason, "max 10.0000%", "拒绝原因必须给出实际与上限两个数")
}

// TestCheckOrder_HaltReject：注入了停牌事实源且判定不可交易 ⇒ 拒绝，
// 且裁决用的是 intent.Ts（不是墙钟）。
func TestCheckOrder_HaltReject(t *testing.T) {
	t.Parallel()

	trad := &fakeTradability{tradable: false, reason: "suspended 2026-03-02"}
	engine := newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, trad)
	intent := buyIntent("000001.SZ", 100, 10)

	verdict, err := engine.CheckOrder(context.Background(), intent)
	require.NoError(t, err)

	assert.False(t, verdict.Allowed, "停牌标的下单必须拒绝")
	assert.Contains(t, verdict.Reason, "not_tradable")
	assert.Contains(t, verdict.Reason, "suspended 2026-03-02")
	assert.True(t, intent.Ts.Equal(trad.seenAt), "停牌裁决必须以订单时刻为基准，不是墙钟")
}

// TestCheckOrder_ZeroVerdictReject：零值 Verdict 即拒绝（冻结语义）；
// 缺 symbol 这类「根本没法裁决」的意图也必须落在拒绝侧。
func TestCheckOrder_ZeroVerdictReject(t *testing.T) {
	t.Parallel()

	var zero Verdict
	assert.False(t, zero.Allowed, "零值 Verdict 必须是拒绝（fail-closed 冻结语义）")

	engine := newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil)

	verdict, err := engine.CheckOrder(context.Background(), OrderIntent{
		DecisionID: "6f1b0c2d3e4f5a6b7c8d9e0f1a2b3c4d", Qty: 100, Price: 10,
	})
	require.NoError(t, err)
	assert.False(t, verdict.Allowed, "无 symbol 的意图不得放行")
	assert.Contains(t, verdict.Reason, "symbol")

	// 事实源只说「不可交易」但没给原因：仍必须拒绝，且给出可读原因。
	tradNoReason := &fakeTradability{tradable: false}
	engine = newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, tradNoReason)
	verdict, err = engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
	require.NoError(t, err)
	assert.False(t, verdict.Allowed)
	assert.Contains(t, verdict.Reason, "no tradable quote")

	// nil 接收者同样落在拒绝侧，而不是 panic 或隐式放行。
	var nilEngine *StandardRiskEngine
	verdict, err = nilEngine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
	require.NoError(t, err)
	assert.False(t, verdict.Allowed, "nil 引擎不得放行")
}

// TestCheckOrder_Allow：合法整手 + 权重在限内 ⇒ 唯一放行路径。
func TestCheckOrder_Allow(t *testing.T) {
	t.Parallel()

	engine := newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, &fakeTradability{tradable: true})
	verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
	require.NoError(t, err)

	assert.True(t, verdict.Allowed, "合规订单必须放行")
	assert.Empty(t, verdict.Reason, "放行时 Reason 必须为空")
	assert.NoError(t, VerdictError(verdict))
}

// ─── fail-closed 的变形（查不到事实 ⇒ 拒绝，不是放行） ──────────────

func TestCheckOrder_MarketOrderUsesReferencePrice(t *testing.T) {
	t.Parallel()

	pf := &fakePortfolio{
		view:   AccountView{Equity: 1_000_000},
		prices: map[string]float64{"000001.SZ": 20},
	}
	engine := newGate(t, pf, nil)

	// 市价单 intent.Price=0：按 20 元参考价折算 100 股 = 2000 元 ⇒ 0.2% < 10% 放行。
	intent := buyIntent("000001.SZ", 100, 0)
	intent.OrderType = domain.OrderTypeMarket
	verdict, err := engine.CheckOrder(context.Background(), intent)
	require.NoError(t, err)
	assert.True(t, verdict.Allowed, "市价单应能经参考价折算后放行")
	assert.Equal(t, 1, pf.priceCall, "市价单必须取一次参考价")
}

func TestCheckOrder_UnknownReferencePriceRejects(t *testing.T) {
	t.Parallel()

	engine := newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil)

	intent := buyIntent("999999.SZ", 100, 0)
	intent.OrderType = domain.OrderTypeMarket
	verdict, err := engine.CheckOrder(context.Background(), intent)
	require.NoError(t, err)

	assert.False(t, verdict.Allowed, "参考价拿不到时不得跳过权重上限")
	assert.Contains(t, verdict.Reason, "reference price")
}

func TestCheckOrder_PortfolioErrorsReject(t *testing.T) {
	t.Parallel()

	t.Run("账户快照失败", func(t *testing.T) {
		engine := newGate(t, &fakePortfolio{viewErr: errors.New("broker down")}, nil)
		verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
		require.NoError(t, err)
		assert.False(t, verdict.Allowed)
		assert.Contains(t, verdict.Reason, "broker down")
	})

	t.Run("权益非正", func(t *testing.T) {
		engine := newGate(t, &fakePortfolio{view: AccountView{Equity: 0}}, nil)
		verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
		require.NoError(t, err)
		assert.False(t, verdict.Allowed)
		assert.Contains(t, verdict.Reason, "not positive")
	})

	t.Run("停牌查询失败", func(t *testing.T) {
		engine := newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}},
			&fakeTradability{err: errors.New("quote source timeout")})
		verdict, err := engine.CheckOrder(context.Background(), buyIntent("000001.SZ", 100, 10))
		require.NoError(t, err)
		assert.False(t, verdict.Allowed, "查不到可交易性时不得放行")
		assert.Contains(t, verdict.Reason, "quote source timeout")
	})
}

// 卖出/平仓不加仓：奇数股余额卖出不再受整手约束，且不做权重裁决。
func TestCheckOrder_SellSkipsWeightCap(t *testing.T) {
	t.Parallel()

	pf := &fakePortfolio{
		view:   AccountView{Equity: 1_000_000, PositionValue: map[string]float64{"000001.SZ": 5_000}},
		prices: map[string]float64{"000001.SZ": 10},
	}
	engine := newGate(t, pf, nil)

	intent := buyIntent("000001.SZ", 37, 10)
	intent.Side = cdom.DirectionClose
	verdict, err := engine.CheckOrder(context.Background(), intent)
	require.NoError(t, err)

	assert.True(t, verdict.Allowed, "零股卖出是合法申报，且平仓只会降低权重")
	assert.Equal(t, 0, pf.priceCall, "有指定价格的卖出不需要参考价")
}

func TestNewStandardRiskEngine_RequiresPortfolioReader(t *testing.T) {
	t.Parallel()

	_, err := NewStandardRiskEngine(gatePolicy(), nil, nil)
	require.Error(t, err, "没有持仓读取依赖就不能构造裁决引擎（算不出权重 ≠ 权重合规）")
	assert.Contains(t, err.Error(), "持仓读取依赖")
}

func TestNewStandardRiskEngine_RejectsInvalidPolicy(t *testing.T) {
	t.Parallel()

	bad := Policy{Config: RiskManagerConfig{MaxPositionWeight: 0}, Source: "builtin_default"}
	_, err := NewStandardRiskEngine(bad, &fakePortfolio{}, nil)
	require.Error(t, err, "畸形限额必须在装配期就被拒，而不是热路径上静默放过")
}

func TestNewRejectionError_ParsesRule(t *testing.T) {
	t.Parallel()

	rej := NewRejectionError("position_weight: 12% > 10%")
	assert.Equal(t, "position_weight", rej.Rule)
	assert.Equal(t, "12% > 10%", rej.Reason)
	assert.Contains(t, rej.Error(), ErrCodeRiskRejected)

	bare := NewRejectionError("no rule prefix")
	assert.Equal(t, "pre_trade", bare.Rule)
	assert.Equal(t, "no rule prefix", bare.Reason)

	empty := NewRejectionError("")
	assert.Equal(t, "pre_trade", empty.Rule)
	assert.Contains(t, empty.Error(), ErrCodeRiskRejected, "空原因也要给出可读错误（code: rule）")
}

func TestStandardRiskEngine_PolicyIsExposed(t *testing.T) {
	t.Parallel()

	engine := newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil)
	assert.Equal(t, "builtin_default", engine.Policy().Source,
		"装配日志要能点名限额来源，引擎必须把自己的 Policy 交出来")
	assert.InDelta(t, DefaultRiskManagerConfig().MaxPositionWeight,
		engine.Policy().Config.MaxPositionWeight, 1e-12)
}

// 参考价非正（行情面给出 0 / 负数）同样不得跳过权重。
func TestCheckOrder_NonPositiveReferencePriceRejects(t *testing.T) {
	t.Parallel()

	pf := &fakePortfolio{
		view:   AccountView{Equity: 1_000_000},
		prices: map[string]float64{"000001.SZ": 0},
	}
	engine := newGate(t, pf, nil)

	intent := buyIntent("000001.SZ", 100, 0)
	intent.OrderType = domain.OrderTypeMarket
	verdict, err := engine.CheckOrder(context.Background(), intent)
	require.NoError(t, err)
	assert.False(t, verdict.Allowed)
	assert.Contains(t, verdict.Reason, "cannot evaluate weight cap")
}
