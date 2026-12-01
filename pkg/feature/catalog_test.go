package feature

import (
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
)

// fakeSource 是账本视图的测试替身（pkg/feature 不反向依赖 pkg/mining）。
type fakeSource struct{ states []FactorState }

func (f fakeSource) FactorStates() []FactorState { return f.states }

// baseCatalog 造一份三个特征的形状目录（dtype/unit/owner 齐全）。
func baseCatalog(t *testing.T) *cdom.FeatureCatalog {
	t.Helper()
	cat := cdom.NewFeatureCatalog()
	for _, e := range []cdom.FeatureCatalogEntry{
		{Name: "momentum_score", DType: cdom.DTypeFloat64, Unit: "ratio", Owner: "quant", VisibleAtRule: "after_close", Version: 1, Lifecycle: cdom.FeatureLifecycleActive},
		{Name: "pe_ttm", DType: cdom.DTypeFloat64, Unit: "x", Owner: "fundamental", VisibleAtRule: "after_close", Version: 1, Lifecycle: cdom.FeatureLifecycleActive},
		{Name: "is_suspended", DType: cdom.DTypeBool, Unit: "bool", Owner: "market", VisibleAtRule: "intraday", Version: 1, Lifecycle: cdom.FeatureLifecycleActive},
	} {
		if err := cat.Register(e); err != nil {
			t.Fatalf("register %s: %v", e.Name, err)
		}
	}
	return cat
}

// TestFeatureLifecycle 钉住 I-V19.P3 的判据（E-V19-1）：目录生命周期只读
// 解析自账本——已弃用因子键读得到但必须告警；未批准/退役不可读；未登记不可发现。
func TestFeatureLifecycle(t *testing.T) {
	src := fakeSource{states: []FactorState{
		{Name: "momentum_score", VersionHash: "a", Status: domain.RegistrationProduction},
		{Name: "pe_ttm", VersionHash: "b", Status: domain.RegistrationRolledBack},
		{Name: "is_suspended", VersionHash: "c", Status: domain.RegistrationRetired},
	}}
	cat, err := Open(baseCatalog(t), src)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	t.Run("approved/production 即 active 且无告警", func(t *testing.T) {
		entry, warnings, err := cat.Read("momentum_score")
		if err != nil {
			t.Fatalf("active 必须可读，got %v", err)
		}
		if entry.Lifecycle != cdom.FeatureLifecycleActive {
			t.Fatalf("want active, got %s", entry.Lifecycle)
		}
		if len(warnings) != 0 {
			t.Fatalf("active 不该有告警，got %v", warnings)
		}
	})

	t.Run("已弃用因子键可读但必须告警", func(t *testing.T) {
		entry, warnings, err := cat.Read("pe_ttm")
		if err != nil {
			t.Fatalf("弃用（兼容期）必须可读，got %v", err)
		}
		if entry.Lifecycle != cdom.FeatureLifecycleDeprecated {
			t.Fatalf("want deprecated, got %s", entry.Lifecycle)
		}
		if len(warnings) == 0 {
			t.Fatal("弃用键读取必须告警（否则兼容期静默通过）")
		}
	})

	t.Run("退役不可读", func(t *testing.T) {
		if _, _, err := cat.Read("is_suspended"); err == nil {
			t.Fatal("退役特征必须拒绝读取")
		}
	})

	t.Run("未登记不可发现", func(t *testing.T) {
		if _, _, ok := cat.Lookup("not_registered"); ok {
			t.Fatal("未登记特征不得出现在目录视图里")
		}
	})

	t.Run("目录有账本无按未批准处理", func(t *testing.T) {
		extra := baseCatalog(t)
		if err := extra.Register(cdom.FeatureCatalogEntry{
			Name: "volume_z", DType: cdom.DTypeFloat64, Unit: "z", Owner: "market",
			VisibleAtRule: "after_close", Version: 1, Lifecycle: cdom.FeatureLifecycleActive,
		}); err != nil {
			t.Fatalf("register: %v", err)
		}
		view, err := Open(extra, fakeSource{})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		entry, warnings, ok := view.Lookup("volume_z")
		if !ok {
			t.Fatal("形状目录里的条目仍应可查")
		}
		if entry.Lifecycle != cdom.FeatureLifecycleRegistered {
			t.Fatalf("账本无记录必须按未批准处理，got %s", entry.Lifecycle)
		}
		if len(warnings) == 0 {
			t.Fatal("账本无记录必须告警（不能默认放行）")
		}
		if _, _, err := view.Read("volume_z"); err == nil {
			t.Fatal("未批准的条目不可读")
		}
	})

	t.Run("未批准（六态前段）不可读", func(t *testing.T) {
		view, err := Open(baseCatalog(t), fakeSource{states: []FactorState{
			{Name: "momentum_score", VersionHash: "d", Status: domain.RegistrationScreened},
		}})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, _, err := view.Read("momentum_score"); err == nil {
			t.Fatal("screened 不参与计算，必须拒绝读取")
		}
	})

	t.Run("nil 参数拒绝", func(t *testing.T) {
		if _, err := Open(nil, fakeSource{}); err == nil {
			t.Fatal("nil 目录必须被拒")
		}
		if _, err := Open(baseCatalog(t), nil); err == nil {
			t.Fatal("nil 账本视图必须被拒")
		}
	})
}
