package mining

import (
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
)

// TestCatalogDiscoverability 钉住 I-V19.P5 core 腿：目录查询只读投影账本，
// 未登记不可发现、未批准不对外可见、弃用可发现但标记 deprecated、退役不可发现。
func TestCatalogDiscoverability(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	book := NewRegistrationBook()

	// 未登记：查不到（不可发现）。
	if _, ok := book.Lookup(cdom.FactorMomentum); ok {
		t.Fatal("未登记因子不得出现在目录里")
	}
	if got := book.Discoverable(); len(got) != 0 {
		t.Fatalf("空账本的发现列表必须为空，got %+v", got)
	}

	def, err := goodCandidate().Definition()
	if err != nil {
		t.Fatalf("definition: %v", err)
	}
	hash := def.VersionHash()
	if _, err := book.Register(def, "alice", "draft only", at); err != nil {
		t.Fatalf("register: %v", err)
	}

	t.Run("登记未批准：全量目录有、发现列表无", func(t *testing.T) {
		entry, ok := book.Lookup(cdom.FactorMomentum)
		if !ok {
			t.Fatal("已登记因子必须能按名查到（治理可见）")
		}
		if entry.Discoverable || entry.Lifecycle != cdom.FeatureLifecycleRegistered {
			t.Fatalf("未批准不得对外发现，got %+v", entry)
		}
		if got := book.Discoverable(); len(got) != 0 {
			t.Fatalf("未批准不得进发现列表，got %+v", got)
		}
	})

	// 走到 approved：可发现，且目录带出版本哈希与依赖字段。
	if _, err := book.Transition(cdom.FactorMomentum, hash, domain.RegistrationScreened, "screener", "海选", at); err != nil {
		t.Fatalf("screened: %v", err)
	}
	if _, err := book.MarkValidated(cdom.FactorMomentum, hash, "bob", "精验", nil, at); err != nil {
		t.Fatalf("validated: %v", err)
	}
	if _, err := book.Approve(cdom.FactorMomentum, hash, "carol", "审批", testEvidence(def), nil, at); err != nil {
		t.Fatalf("approved: %v", err)
	}

	t.Run("approved 可发现", func(t *testing.T) {
		got := book.Discoverable()
		if len(got) != 1 {
			t.Fatalf("want 1 discoverable, got %+v", got)
		}
		if got[0].Lifecycle != cdom.FeatureLifecycleActive || !got[0].Discoverable {
			t.Fatalf("approved 必须可发现，got %+v", got[0])
		}
		if got[0].VersionHash != hash || len(got[0].InputFields) == 0 || got[0].EffectiveFrom == "" {
			t.Fatalf("目录必须带版本哈希/依赖字段/生效起点，got %+v", got[0])
		}
	})

	t.Run("回滚后仍可发现但标 deprecated", func(t *testing.T) {
		if err := book.Rollback(cdom.FactorMomentum, hash, "dave", "口径修正", at); err != nil {
			t.Fatalf("rollback: %v", err)
		}
		entry, ok := book.Lookup(cdom.FactorMomentum)
		if !ok {
			t.Fatal("回滚后仍应能在全量目录查到（治理可见）")
		}
		if entry.Lifecycle != cdom.FeatureLifecycleDeprecated || !entry.Discoverable {
			t.Fatalf("回滚 = 弃用（兼容期可发现），got %+v", entry)
		}
	})

	t.Run("退役不可发现", func(t *testing.T) {
		// 另起一本账：approved → production → retired。
		other := NewRegistrationBook()
		_, otherHash := approvedFactor(t, other)
		if _, err := other.Transition(cdom.FactorMomentum, otherHash, domain.RegistrationProduction, "ops", "上线", at); err != nil {
			t.Fatalf("production: %v", err)
		}
		if _, err := other.Transition(cdom.FactorMomentum, otherHash, domain.RegistrationRetired, "owner", "退役", at); err != nil {
			t.Fatalf("retired: %v", err)
		}
		entry, ok := other.Lookup(cdom.FactorMomentum)
		if !ok {
			t.Fatal("退役项仍应在全量目录里（审计用）")
		}
		if entry.Lifecycle != cdom.FeatureLifecycleRetired || entry.Discoverable {
			t.Fatalf("退役不得对外发现，got %+v", entry)
		}
		if got := other.Discoverable(); len(got) != 0 {
			t.Fatalf("退役后发现列表必须为空，got %+v", got)
		}
	})
}
