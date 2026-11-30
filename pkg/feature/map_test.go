package feature

// I-V19.P2（E-V19-3）判据：FeatureMap 的强类型键读写与**显式缺失**。
//
// 核心断言只有一句：**缺失不是 0**。读一个没写过的键，必须能区分
// 「这里没有值」与「值是 0」（停牌标记 false、收益率 0、因子值 0 都是
// 合法值），否则缺失态会被当成信号参与计算。
//
// 第二条：未登记键拒绝。键的类型由 contracts 的 `FeatureKey[T]` 决定，
// 但「登记在目录里」是另一个问题 —— 一个从未登记的名字读出来永远是缺失，
// 写进去则是配置错误，必须当场报错。

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// newTestCatalog 造一个只登记了 pe_ttm(float64) / halted(bool) 的目录。
func newTestCatalog(t *testing.T) *cdom.FeatureCatalog {
	t.Helper()
	catalog := cdom.NewFeatureCatalog()

	pe, err := cdom.NewFeatureKey[float64](cdom.FeatureKeySpec{
		Name: "pe_ttm", Unit: "ratio", Owner: "feature-catalog",
		VisibleAtRule: "after_close", Version: 1,
	})
	require.NoError(t, err)
	require.NoError(t, cdom.RegisterKey(catalog, pe, cdom.FeatureLifecycleActive))

	halted, err := cdom.NewFeatureKey[bool](cdom.FeatureKeySpec{
		Name: "halted", Unit: "dimensionless", Owner: "feature-catalog",
		VisibleAtRule: "same_day", Version: 1,
	})
	require.NoError(t, err)
	require.NoError(t, cdom.RegisterKey(catalog, halted, cdom.FeatureLifecycleActive))

	return catalog
}

func mustFloatKey(t *testing.T, name string) cdom.FeatureKey[float64] {
	t.Helper()
	key, err := cdom.NewFeatureKey[float64](cdom.FeatureKeySpec{
		Name: name, Unit: "ratio", Owner: "feature-catalog",
		VisibleAtRule: "after_close", Version: 1,
	})
	require.NoError(t, err)
	return key
}

func mustBoolKey(t *testing.T, name string) cdom.FeatureKey[bool] {
	t.Helper()
	key, err := cdom.NewFeatureKey[bool](cdom.FeatureKeySpec{
		Name: name, Unit: "dimensionless", Owner: "feature-catalog",
		VisibleAtRule: "same_day", Version: 1,
	})
	require.NoError(t, err)
	return key
}

func TestFeatureMap(t *testing.T) {
	t.Parallel()

	catalog := newTestCatalog(t)
	pe := mustFloatKey(t, "pe_ttm")
	halted := mustBoolKey(t, "halted")

	t.Run("没有目录就没有特征图", func(t *testing.T) {
		t.Parallel()
		_, err := NewMap(nil)
		assert.Error(t, err, "无目录的 FeatureMap 无法判定「是否登记」，必须拒绝构造")
	})

	t.Run("强类型读写往返", func(t *testing.T) {
		t.Parallel()
		m, err := NewMap(catalog)
		require.NoError(t, err)

		require.NoError(t, Set(m, pe, 18.5))
		require.NoError(t, Set(m, halted, true))

		gotFloat, ok := Get(m, pe)
		require.True(t, ok)
		assert.Equal(t, 18.5, gotFloat)

		gotBool, ok := Get(m, halted)
		require.True(t, ok)
		assert.True(t, gotBool)

		assert.Equal(t, 2, m.Len())
	})

	t.Run("缺失是显式的，不是零值", func(t *testing.T) {
		t.Parallel()
		m, err := NewMap(catalog)
		require.NoError(t, err)

		value, present := Get(m, pe)
		assert.False(t, present, "读未写入的键必须返回「缺失」")
		assert.Zero(t, value)

		_, err = Require(m, pe)
		assert.True(t, errors.Is(err, ErrFeatureMissing), "Require 缺失必须报 ErrFeatureMissing，得到 %v", err)

		// 反证腿：真的写入了 0 之后，present 必须为 true ——
		// 否则「缺失不返 0」会退化成「0 一律当缺失」，那是另一个 bug。
		require.NoError(t, Set(m, pe, 0))
		value, present = Get(m, pe)
		assert.True(t, present, "写入的 0 被当成了缺失")
		assert.Zero(t, value)
		got, err := Require(m, pe)
		require.NoError(t, err)
		assert.Zero(t, got)
	})

	t.Run("未登记键拒绝写入与读取", func(t *testing.T) {
		t.Parallel()
		m, err := NewMap(catalog)
		require.NoError(t, err)

		unknown := mustFloatKey(t, "never_registered")
		err = Set(m, unknown, 1)
		assert.True(t, errors.Is(err, ErrFeatureUnregistered), "未登记键写入了（%v）", err)
		assert.Equal(t, 0, m.Len())

		_, err = Require(m, unknown)
		assert.True(t, errors.Is(err, ErrFeatureUnregistered), "得到 %v", err)

		_, present := Get(m, unknown)
		assert.False(t, present, "未登记键不得被当成「有值」")
	})

	t.Run("同名不同类型拒绝", func(t *testing.T) {
		t.Parallel()
		m, err := NewMap(catalog)
		require.NoError(t, err)

		// 目录里 pe_ttm 登记为 float64；这里用同一个名字造一个 int64 键。
		mismatch, keyErr := cdom.NewFeatureKey[int64](cdom.FeatureKeySpec{
			Name: "pe_ttm", Unit: "ratio", Owner: "feature-catalog",
			VisibleAtRule: "after_close", Version: 1,
		})
		require.NoError(t, keyErr)

		err = Set(m, mismatch, 18)
		assert.True(t, errors.Is(err, ErrFeatureTypeMismatch), "同名不同类型的写入必须拒绝（%v）", err)
	})

	t.Run("已退役特征拒绝写入", func(t *testing.T) {
		t.Parallel()
		retiredCatalog := cdom.NewFeatureCatalog()
		key := mustFloatKey(t, "legacy_factor")
		require.NoError(t, cdom.RegisterKey(retiredCatalog, key, cdom.FeatureLifecycleRetired))

		m, err := NewMap(retiredCatalog)
		require.NoError(t, err)
		err = Set(m, key, 1)
		assert.True(t, errors.Is(err, ErrFeatureUnregistered), "已退役特征不得再写（%v）", err)
	})

	t.Run("并发读写安全", func(t *testing.T) {
		t.Parallel()
		m, err := NewMap(catalog)
		require.NoError(t, err)

		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(n int) {
				defer wg.Done()
				_ = Set(m, pe, float64(n))
				_, _ = Get(m, pe)
				_ = Set(m, halted, n%2 == 0)
				_, _ = Require(m, halted)
			}(i)
		}
		wg.Wait()

		_, ok := Get(m, pe)
		assert.True(t, ok)
	})

	t.Run("时间型特征也能往返", func(t *testing.T) {
		t.Parallel()
		tsCatalog := cdom.NewFeatureCatalog()
		asOf, err := cdom.NewFeatureKey[time.Time](cdom.FeatureKeySpec{
			Name: "last_disclosure", Unit: "timestamp", Owner: "feature-catalog",
			VisibleAtRule: "announcement_day", Version: 1,
		})
		require.NoError(t, err)
		require.NoError(t, cdom.RegisterKey(tsCatalog, asOf, cdom.FeatureLifecycleActive))

		m, err := NewMap(tsCatalog)
		require.NoError(t, err)
		want := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
		require.NoError(t, Set(m, asOf, want))
		got, err := Require(m, asOf)
		require.NoError(t, err)
		assert.True(t, want.Equal(got))
	})
}
