package feature

// V-19.P2（E-V19-3）：FeatureMap —— 强类型特征读写与显式缺失。
//
// 设计 §1 V-19 的落点：`pkg/feature/map.go`（`FeatureMap` + 显式 `Missing`）。
//
// 三条纪律：
//   - 键是 contracts 的 `domain.FeatureKey[T]`：名字不能手写，类型由 T 推导；
//   - 目录是唯一「登记真相」的投影：未登记的名字不可写、读出来也只是缺失；
//   - 缺失返回 `(零值, false)` / `ErrFeatureMissing`，**绝不**用零值冒充
//     「值是 0」——否则停牌标记（false）与「没有数据」在消费端无法区分。
//
// 具体目录（因子登记簿）在 pkg/mining 的账本里，本文件只做只读投影，
// 不复制目录真相（V-19.P3）。

import (
	"errors"
	"fmt"
	"sync"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

var (
	// ErrFeatureUnregistered 表示该特征键的名字没有登记在目录里。
	ErrFeatureUnregistered = errors.New("feature: 特征键未在目录登记")
	// ErrFeatureMissing 表示该键在本特征图里没有值（显式缺失，不是 0）。
	ErrFeatureMissing = errors.New("feature: 特征值缺失")
	// ErrFeatureTypeMismatch 表示键的取值类型与目录登记的类型不一致。
	ErrFeatureTypeMismatch = errors.New("feature: 特征键与目录登记的类型不一致")
)

// FeatureMap 是一组特征值的只读投影（写入只在装配/计算阶段发生）。
//
// 并发安全：计算阶段常见的形态是「多协程按标的填、单协程读」，用 RWMutex
// 而不是无锁 map；读写都走同一把锁，避免 -race 下偶发红。
type FeatureMap struct {
	catalog *cdom.FeatureCatalog

	mu     sync.RWMutex
	values map[string]any
}

// NewMap 用目录构造空特征图。目录为 nil 时拒绝：没有目录就无法判断
// 「这个键登记过没有」，FeatureMap 会退化成一张无类型的 map。
func NewMap(catalog *cdom.FeatureCatalog) (*FeatureMap, error) {
	if catalog == nil {
		return nil, fmt.Errorf("feature: NewMap 需要特征目录（nil 目录无法判定登记状态）")
	}
	return &FeatureMap{catalog: catalog, values: make(map[string]any)}, nil
}

// ensureRegistered 校验键非零、已登记、类型一致且未退役。
func (m *FeatureMap) ensureRegistered(name string, dtype cdom.DType) error {
	entry, ok := m.catalog.Lookup(name)
	if !ok {
		return fmt.Errorf("%w: %q（未登记特征不可发现、不可读写）", ErrFeatureUnregistered, name)
	}
	if entry.DType != dtype {
		return fmt.Errorf("%w: %q 登记为 %s，键的类型是 %s", ErrFeatureTypeMismatch, name, entry.DType, dtype)
	}
	if entry.Lifecycle == cdom.FeatureLifecycleRetired {
		return fmt.Errorf("%w: %q 已退役", ErrFeatureUnregistered, name)
	}
	return nil
}

// Set 写入一个特征值。
//
// 拒绝项：零值键、未登记名、同名不同类型、已退役特征。
//
// 写成包级泛型函数而不是方法：Go 的方法不允许自带类型参数，而「键的类型
// 决定值的类型」必须由编译器检查（与 contracts 的 `RegisterKey` / `Resolve`
// 同型）。这也让「魔术字符串 + any」的写法在调用点就不成立。
func Set[T any](m *FeatureMap, key cdom.FeatureKey[T], value T) error {
	if m == nil {
		return fmt.Errorf("feature: FeatureMap 为 nil")
	}
	if key.IsZero() {
		return fmt.Errorf("%w: 不能写入零值特征键", ErrFeatureUnregistered)
	}
	if err := m.ensureRegistered(key.Name(), key.DType()); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[key.Name()] = value
	return nil
}

// Get 返回值与「是否存在」。第二个返回值为 false 即**缺失**：
// 调用方不得把零值当成实际观测（缺失不是 0）。
func Get[T any](m *FeatureMap, key cdom.FeatureKey[T]) (T, bool) {
	var zero T
	if m == nil || key.IsZero() {
		return zero, false
	}

	m.mu.RLock()
	raw, has := m.values[key.Name()]
	m.mu.RUnlock()
	if !has {
		return zero, false
	}
	value, ok := raw.(T)
	if !ok {
		return zero, false
	}
	return value, true
}

// Require 读取一个必须存在的特征值，缺失即错误（fail-closed 的消费点用它）。
//
// 与 Get 的分工：Get 用于「缺失可接受」的探索路径，Require 用于「缺了就不该
// 继续算」的路径。两者对缺失的判定完全一致，只是失败的表达方式不同。
func Require[T any](m *FeatureMap, key cdom.FeatureKey[T]) (T, error) {
	var zero T
	if m == nil {
		return zero, fmt.Errorf("feature: FeatureMap 为 nil")
	}
	if key.IsZero() {
		return zero, fmt.Errorf("%w: 零值特征键", ErrFeatureUnregistered)
	}
	if err := m.ensureRegistered(key.Name(), key.DType()); err != nil {
		return zero, err
	}

	m.mu.RLock()
	raw, has := m.values[key.Name()]
	m.mu.RUnlock()
	if !has {
		return zero, fmt.Errorf("%w: %q", ErrFeatureMissing, key.Name())
	}
	value, ok := raw.(T)
	if !ok {
		return zero, fmt.Errorf("%w: %q 的值类型是 %T", ErrFeatureTypeMismatch, key.Name(), raw)
	}
	return value, nil
}

// Len 返回已写入的特征个数（缺失的键不计数）。
func (m *FeatureMap) Len() int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.values)
}
