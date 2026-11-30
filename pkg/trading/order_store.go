package trading

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

type OrderStatus string

const (
	OrderStatusPending   OrderStatus = "pending"
	OrderStatusFilled    OrderStatus = "filled"
	OrderStatusCancelled OrderStatus = "cancelled"
	OrderStatusRejected  OrderStatus = "rejected"
	OrderStatusPartial   OrderStatus = "partial"
)

// ErrOrderWithoutDecision 表示订单没有引用决策（I-V01.P2 的失败语义）。
//
// 「无决策引用的订单」不是格式错误，而是**证据链断裂**：这条订单无法回答
// 「为什么下」。因此它是 Sentinel 错误，任何人都能用 errors.Is 取证。
var ErrOrderWithoutDecision = errors.New("trading: 订单缺少 decision_id（无决策引用的订单不得写入）")

type OrderRecord struct {
	OrderID      string      `json:"order_id" db:"order_id"`
	Symbol       string      `json:"symbol" db:"symbol"`
	Direction    string      `json:"direction" db:"direction"`
	OrderType    string      `json:"order_type" db:"order_type"`
	Quantity     float64     `json:"quantity" db:"quantity"`
	FilledQty    float64     `json:"filled_qty" db:"filled_qty"`
	Price        float64     `json:"price" db:"price"`
	AvgFillPrice float64     `json:"avg_fill_price" db:"avg_fill_price"`
	Status       OrderStatus `json:"status" db:"status"`
	SubmittedAt  int64       `json:"submitted_at" db:"submitted_at"`
	UpdatedAt    int64       `json:"updated_at" db:"updated_at"`
	Message      string      `json:"message,omitempty" db:"message"`
	// DecisionID 是生成本订单的决策身份（I-V01.P2：每个订单必须引用一条决策）。
	//
	// 它是「假设 → 意图 → 决策 → 订单」这条链的最后一环：缺了它，订单就
	// 无法回溯到任何假设与证据，事后只能解释成「系统自己下的」。
	DecisionID string `json:"decision_id" db:"decision_id"`
}

// ValidateForWrite 是写入前的强制校验（fail-closed）。
//
// 所有 OrderStore 实现都应在落库前调用它；GuardedOrderStore 把这件事变成
// 装饰器，防止某个实现忘记。
func (o *OrderRecord) ValidateForWrite() error {
	if o == nil {
		return fmt.Errorf("trading: nil 订单不得写入")
	}
	if strings.TrimSpace(o.DecisionID) == "" {
		return fmt.Errorf("%w: order_id=%q symbol=%q", ErrOrderWithoutDecision, o.OrderID, o.Symbol)
	}
	return nil
}

type OrderStore interface {
	Save(ctx context.Context, order *OrderRecord) error
	Get(ctx context.Context, orderID string) (*OrderRecord, error)
	List(ctx context.Context, symbol string, status OrderStatus) ([]*OrderRecord, error)
	Update(ctx context.Context, orderID string, updates map[string]interface{}) error
	Delete(ctx context.Context, orderID string) error
}

// GuardedOrderStore 是 OrderStore 的 fail-closed 装饰器：
//   - Save 前校验 decision_id 非空；
//   - Update 不允许把 decision_id 清空（否则等于事后抹掉决策引用）。
//
// 装饰器而不是改接口：既有的五个 OrderStore 实现（以及未来的实现）不必
// 逐个记得这件事，`NewGuardedOrderStore(inner)` 一包就有。
type GuardedOrderStore struct {
	inner OrderStore
}

var _ OrderStore = (*GuardedOrderStore)(nil)

// NewGuardedOrderStore 包装一个底层实现。inner 为 nil 时所有写入都会报错。
func NewGuardedOrderStore(inner OrderStore) *GuardedOrderStore {
	return &GuardedOrderStore{inner: inner}
}

// Save 校验后转交底层实现。
func (g *GuardedOrderStore) Save(ctx context.Context, order *OrderRecord) error {
	if err := order.ValidateForWrite(); err != nil {
		return err
	}
	if g == nil || g.inner == nil {
		return fmt.Errorf("trading: GuardedOrderStore 缺少底层实现")
	}
	return g.inner.Save(ctx, order)
}

// Get 直接转交。
func (g *GuardedOrderStore) Get(ctx context.Context, orderID string) (*OrderRecord, error) {
	if g == nil || g.inner == nil {
		return nil, fmt.Errorf("trading: GuardedOrderStore 缺少底层实现")
	}
	return g.inner.Get(ctx, orderID)
}

// List 直接转交。
func (g *GuardedOrderStore) List(ctx context.Context, symbol string, status OrderStatus) ([]*OrderRecord, error) {
	if g == nil || g.inner == nil {
		return nil, fmt.Errorf("trading: GuardedOrderStore 缺少底层实现")
	}
	return g.inner.List(ctx, symbol, status)
}

// Update 拒绝把 decision_id 清空/改成非字符串的更新。
func (g *GuardedOrderStore) Update(ctx context.Context, orderID string, updates map[string]interface{}) error {
	if g == nil || g.inner == nil {
		return fmt.Errorf("trading: GuardedOrderStore 缺少底层实现")
	}
	if raw, ok := updates["decision_id"]; ok {
		value, isString := raw.(string)
		if !isString || strings.TrimSpace(value) == "" {
			return fmt.Errorf("%w: update 试图清空 decision_id（order_id=%q）", ErrOrderWithoutDecision, orderID)
		}
	}
	return g.inner.Update(ctx, orderID, updates)
}

// Delete 直接转交。
func (g *GuardedOrderStore) Delete(ctx context.Context, orderID string) error {
	if g == nil || g.inner == nil {
		return fmt.Errorf("trading: GuardedOrderStore 缺少底层实现")
	}
	return g.inner.Delete(ctx, orderID)
}

// convertToOrderResult converts a persistence OrderRecord to the in-memory
// OrderResult type used by the HTTP API.
//
// Moved here from the now-deleted `persistent_mock_trader.go` (Sprint 6
// P1-26, ODR-022) so both `order_store_test.go` and any future adapter
// can reuse the conversion without depending on the mock trader.
func convertToOrderResult(record *OrderRecord) *OrderResult {
	return &OrderResult{
		OrderID:     record.OrderID,
		Symbol:      record.Symbol,
		Direction:   cdom.Direction(record.Direction),
		OrderType:   domain.OrderType(record.OrderType),
		Quantity:    record.Quantity,
		FilledQty:   record.FilledQty,
		Price:       record.Price,
		Status:      string(record.Status),
		SubmittedAt: time.Unix(record.SubmittedAt, 0),
		Message:     record.Message,
	}
}
