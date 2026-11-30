package mining

import (
	"errors"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

// TestFactorLifecycle 钉住 I-V13.P1 的判据（E-V13-1）：六态迁移只能沿链
// 前进，非法迁移既拒绝又留痕；只有 approved/production 参与「新引用」解析。
func TestFactorLifecycle(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2026, 11, d, 9, 0, 0, 0, time.UTC) }
	book := NewRegistrationBook()
	c := goodCandidate()
	def, err := c.Definition()
	if err != nil {
		t.Fatalf("definition: %v", err)
	}
	reg, err := book.Register(def, "alice", "lifecycle test", at(1))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if reg.Status != domain.RegistrationDraft {
		t.Fatalf("登记必须产出 draft（ADR-045 D3），got %q", reg.Status)
	}

	t.Run("跳步被拒绝且留痕", func(t *testing.T) {
		if _, err := book.Transition(cdom.FactorMomentum, reg.VersionHash, domain.RegistrationApproved, "bob", "skip gates", at(2)); !errors.Is(err, ErrIllegalTransition) {
			t.Fatalf("draft → approved 必须被拒绝，got %v", err)
		}
		audit := book.Audit()
		last := audit[len(audit)-1]
		if last.Action != domain.ActionTransitionRejected {
			t.Fatalf("被拒绝的迁移必须留痕（transition_rejected），got %q", last.Action)
		}
		if last.Actor != "bob" || last.Reason == "" {
			t.Fatalf("拒绝留痕必须带 actor 与原因，got %+v", last)
		}
		// 拒绝不改变状态（seen in the next subtest by starting from draft).
		if st, _ := book.Status(cdom.FactorMomentum, reg.VersionHash); st != domain.RegistrationDraft {
			t.Fatalf("拒绝的迁移不得改变状态，got %q", st)
		}
	})

	t.Run("缺 actor 被拒绝", func(t *testing.T) {
		if _, err := book.Transition(cdom.FactorMomentum, reg.VersionHash, domain.RegistrationScreened, "   ", "no actor", at(3)); !errors.Is(err, ErrIllegalTransition) {
			t.Fatalf("缺 actor 必须被拒绝，got %v", err)
		}
	})

	t.Run("未知状态被拒绝", func(t *testing.T) {
		if _, err := book.Transition(cdom.FactorMomentum, reg.VersionHash, domain.RegistrationStatus("limbo"), "bob", "unknown", at(3)); !errors.Is(err, ErrIllegalTransition) {
			t.Fatalf("未知状态必须被拒绝，got %v", err)
		}
	})

	t.Run("回滚标记不能当迁移目标", func(t *testing.T) {
		if _, err := book.Transition(cdom.FactorMomentum, reg.VersionHash, domain.RegistrationRolledBack, "bob", "use rollback", at(3)); !errors.Is(err, ErrIllegalTransition) {
			t.Fatalf("rolled_back 只能走 Rollback，got %v", err)
		}
	})

	// 沿链走完：每一步都在 audit 里留一条 transition。
	for i, to := range []domain.RegistrationStatus{
		domain.RegistrationScreened,
		domain.RegistrationValidated,
		domain.RegistrationApproved,
		domain.RegistrationProduction,
	} {
		if _, err := book.Transition(cdom.FactorMomentum, reg.VersionHash, to, "approver", "chain step", at(4+i)); err != nil {
			t.Fatalf("step %d → %s: %v", i, to, err)
		}
	}

	t.Run("approved 起可解析，retired 后不再解析但钉住命中", func(t *testing.T) {
		if _, hash, ok := book.ResolveEffective(cdom.FactorMomentum); !ok || hash != reg.VersionHash {
			t.Fatalf("production 版本必须可解析，got ok=%v hash=%s", ok, hash)
		}
		if _, err := book.Transition(cdom.FactorMomentum, reg.VersionHash, domain.RegistrationRetired, "owner", "sunset", at(20)); err != nil {
			t.Fatalf("production → retired: %v", err)
		}
		if _, _, ok := book.ResolveEffective(cdom.FactorMomentum); ok {
			t.Fatal("退役版本不得参与新引用解析")
		}
		if _, ok := book.ResolvePinned(cdom.FactorMomentum, reg.VersionHash); !ok {
			t.Fatal("退役版本仍必须按 (名,版本哈希) 钉住命中（历史可复现）")
		}
	})

	t.Run("审计流记全每一次迁移", func(t *testing.T) {
		var transitions int
		for _, e := range book.Audit() {
			if e.Action == domain.ActionTransition {
				transitions++
			}
		}
		if transitions != 5 {
			t.Fatalf("五次合法迁移必须各留一条审计，got %d", transitions)
		}
	})
}

// TestFactorLifecycle_DraftNeverComputes 钉住「草稿因子 fail-closed」的账本面：
// 一条只登记未批准的版本，在 Pipeline 的解析入口拿不到。
func TestFactorLifecycle_DraftNeverComputes(t *testing.T) {
	book := NewRegistrationBook()
	c := goodCandidate()
	def, err := c.Definition()
	if err != nil {
		t.Fatalf("definition: %v", err)
	}
	if _, err := book.Register(def, "alice", "draft only", time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("register: %v", err)
	}
	p := NewPipeline(staticProposer{}, stubEvaluator{}, testSnapshot(), book, "reg")
	if _, _, ok := p.Effective(cdom.FactorMomentum); ok {
		t.Fatal("draft 因子不得被解析（未批准不参与任何计算）")
	}
}
