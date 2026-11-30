package trading

// I-V01.P2（E-V01-2，core 侧）判据：**订单必须引用 decision_id**。
//
// 设计 §1 V-01 的失败语义：「无 `decision_id` 的订单拒绝；写失败拒绝订单并告警」。
// 强制点放在两层：
//
//  1. 类型层：`OrderRecord.ValidateForWrite` 在缺失时返回 Sentinel
//     `ErrOrderWithoutDecision`——任何写入实现都可以先调它；
//  2. 存储层：`GuardedOrderStore` 装饰任何 `OrderStore` 实现，`Save` 前先校验、
//     `Update` 不允许把已有的 decision_id 清空。
//
// 「可取证的失败」= 错误可被 errors.Is 判定为 ErrOrderWithoutDecision，
// 而不是一句随机的字符串。

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countingOrderStore 记录被调用了多少次（用于证明「拒绝发生在内层之前」）。
type countingOrderStore struct {
	mu        sync.Mutex
	saves     int
	updates   int
	lastSaved *OrderRecord
}

func (s *countingOrderStore) Save(_ context.Context, order *OrderRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves++
	s.lastSaved = order
	return nil
}

func (s *countingOrderStore) Get(_ context.Context, orderID string) (*OrderRecord, error) {
	return &OrderRecord{OrderID: orderID}, nil
}

func (s *countingOrderStore) List(_ context.Context, _ string, _ OrderStatus) ([]*OrderRecord, error) {
	return nil, nil
}

func (s *countingOrderStore) Update(_ context.Context, _ string, _ map[string]interface{}) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates++
	return nil
}

func (s *countingOrderStore) Delete(_ context.Context, _ string) error { return nil }

func (s *countingOrderStore) snapshot() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saves, s.updates
}

// orderWithoutDecision 是一条缺 decision_id 的订单。
func orderWithoutDecision() *OrderRecord {
	return &OrderRecord{
		OrderID:   "ord-0001",
		Symbol:    "600000.SH",
		Direction: "buy",
		OrderType: "market",
		Quantity:  100,
		Status:    OrderStatusPending,
	}
}

func TestOrderRequiresDecision(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("类型层：缺 decision_id 即可取证的失败", func(t *testing.T) {
		t.Parallel()
		order := orderWithoutDecision()
		err := order.ValidateForWrite()
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrOrderWithoutDecision),
			"缺 decision_id 必须归到 ErrOrderWithoutDecision（得到 %v）", err)
		assert.Contains(t, err.Error(), "decision_id")

		order.DecisionID = "dec-0001"
		assert.NoError(t, order.ValidateForWrite())
	})

	t.Run("类型层：字段与存储列名都叫 decision_id", func(t *testing.T) {
		t.Parallel()
		field, ok := reflect.TypeOf(OrderRecord{}).FieldByName("DecisionID")
		require.True(t, ok, "OrderRecord 没有 DecisionID 字段 —— 订单无法引用决策")
		assert.Equal(t, reflect.TypeOf(""), field.Type)
		assert.Equal(t, "decision_id", field.Tag.Get("db"), "存储层列名必须是 decision_id")
		assert.Equal(t, "decision_id", field.Tag.Get("json"))

		raw, err := json.Marshal(OrderRecord{OrderID: "ord-1", DecisionID: "dec-1"})
		require.NoError(t, err)
		assert.True(t, strings.Contains(string(raw), `"decision_id":"dec-1"`),
			"订单 JSON 必须携带 decision_id（%s）", raw)
	})

	t.Run("存储层：Save 前拒绝，内层未被调用", func(t *testing.T) {
		t.Parallel()
		inner := &countingOrderStore{}
		store := NewGuardedOrderStore(inner)
		require.NotNil(t, store)

		err := store.Save(ctx, orderWithoutDecision())
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrOrderWithoutDecision), "得到 %v", err)

		saves, _ := inner.snapshot()
		assert.Equal(t, 0, saves, "拒绝必须发生在写入之前（fail-closed）")

		order := orderWithoutDecision()
		order.DecisionID = "dec-0002"
		require.NoError(t, store.Save(ctx, order))
		saves, _ = inner.snapshot()
		assert.Equal(t, 1, saves, "带决策引用的订单必须放行")
		require.NotNil(t, inner.lastSaved)
		assert.Equal(t, "dec-0002", inner.lastSaved.DecisionID)
	})

	t.Run("存储层：Update 不得清空 decision_id", func(t *testing.T) {
		t.Parallel()
		inner := &countingOrderStore{}
		store := NewGuardedOrderStore(inner)

		err := store.Update(ctx, "ord-0001", map[string]interface{}{"decision_id": ""})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrOrderWithoutDecision), "得到 %v", err)

		_, updates := inner.snapshot()
		assert.Equal(t, 0, updates, "清空决策引用的更新不得下发")

		require.NoError(t, store.Update(ctx, "ord-0001", map[string]interface{}{"status": "filled"}))
		_, updates = inner.snapshot()
		assert.Equal(t, 1, updates)
	})

	t.Run("存储层：nil 订单与 nil 内层都拒绝而不是 panic", func(t *testing.T) {
		t.Parallel()
		store := NewGuardedOrderStore(&countingOrderStore{})
		err := store.Save(ctx, nil)
		assert.Error(t, err)

		bare := NewGuardedOrderStore(nil)
		order := orderWithoutDecision()
		order.DecisionID = "dec-0003"
		assert.Error(t, bare.Save(ctx, order), "没有内层实现时必须报错")
	})
}
