package mining

import (
	"errors"
	"strings"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/expression"
)

import "tellurion/pkg/domain"

// approvedFactor 造一条已走到 approved 的登记（三条签核由三个不同的人完成）。
func approvedFactor(t *testing.T, book *RegistrationBook) (domain.FactorDefinition, string) {
	t.Helper()
	at := func(d int) time.Time { return time.Date(2026, 11, d, 9, 0, 0, 0, time.UTC) }
	def, err := goodCandidate().Definition()
	if err != nil {
		t.Fatalf("definition: %v", err)
	}
	hash := def.VersionHash()
	if _, err := book.Register(def, "alice", "proposed", at(1)); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := book.Transition(cdom.FactorMomentum, hash, domain.RegistrationScreened, "screener", "海选", at(2)); err != nil {
		t.Fatalf("screened: %v", err)
	}
	if _, err := book.MarkValidated(cdom.FactorMomentum, hash, "bob", "精验", nil, at(3)); err != nil {
		t.Fatalf("validated: %v", err)
	}
	if _, err := book.Approve(cdom.FactorMomentum, hash, "carol", "审批", testEvidence(def), nil, at(4)); err != nil {
		t.Fatalf("approved: %v", err)
	}
	return def, hash
}

// TestRegistrationDrivenCompute 钉住 I-V13.P3：按名解析当前可解析版本并编译，
// 草稿/回滚 fail-closed，版本哈希即内容指纹（零代码改动）。
func TestRegistrationDrivenCompute(t *testing.T) {
	at := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	book := NewRegistrationBook()
	def, hash := approvedFactor(t, book)

	compiled, gotHash, err := book.CompileEffective(cdom.FactorMomentum, expression.DefaultLimits())
	if err != nil {
		t.Fatalf("approved 版本必须可编译，got %v", err)
	}
	if gotHash != hash {
		t.Fatalf("必须返回这一版的版本哈希，got %s want %s", gotHash, hash)
	}
	if compiled.Name != string(cdom.FactorMomentum) {
		t.Fatalf("编译产物的名字必须是登记名，got %s", compiled.Name)
	}
	if strings.Join(compiled.InputFields, ",") != strings.Join(def.InputFields, ",") {
		t.Fatalf("输入字段必须与登记一致，got %v want %v", compiled.InputFields, def.InputFields)
	}

	// 新的草稿版本不改变「按名解析」的结果（未批准不参与计算）。
	next := goodCandidate()
	next.Formula = "close / ts_delay(close, 5) - 1"
	nextDef, err := next.Definition()
	if err != nil {
		t.Fatalf("definition: %v", err)
	}
	if _, err := book.Register(nextDef, "alice", "new draft", at); err != nil {
		t.Fatalf("register next: %v", err)
	}
	_, gotHash, err = book.CompileEffective(cdom.FactorMomentum, expression.DefaultLimits())
	if err != nil || gotHash != hash {
		t.Fatalf("草稿版本不得顶掉可解析版本，got hash=%s err=%v", gotHash, err)
	}

	// 回滚后：按名解析不到（fail-closed），但钉住的历史引用仍可取出定义。
	if err := book.Rollback(cdom.FactorMomentum, hash, "dave", "口径修正", at); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if _, _, err := book.CompileEffective(cdom.FactorMomentum, expression.DefaultLimits()); err == nil {
		t.Fatal("回滚版本不得再参与计算")
	}
	if pinned, ok := book.ResolvePinned(cdom.FactorMomentum, hash); !ok || pinned.Formula != def.Formula {
		t.Fatal("钉住的历史引用必须仍可解析（历史可复现）")
	}
}

// TestLedgerRollback 钉住 I-V13.P5：回滚成功时新引用失效、钉住命中；回滚后
// 解析校验失败 = 一致性事故，账本冻结、后续一切写被拒。
func TestLedgerRollback(t *testing.T) {
	at := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)

	t.Run("健康回滚不冻结且后续仍可登记", func(t *testing.T) {
		book := NewRegistrationBook()
		_, hash := approvedFactor(t, book)
		if err := book.Rollback(cdom.FactorMomentum, hash, "dave", "口径修正", at); err != nil {
			t.Fatalf("rollback: %v", err)
		}
		if frozen, reason := book.Frozen(); frozen {
			t.Fatalf("健康回滚不得冻结账本，reason=%q", reason)
		}
		if _, _, ok := book.ResolveEffective(cdom.FactorMomentum); ok {
			t.Fatal("回滚后新引用不得再命中")
		}
		if _, ok := book.ResolvePinned(cdom.FactorMomentum, hash); !ok {
			t.Fatal("回滚后钉住的历史引用必须仍命中")
		}
		// 后续登记照常（冻结的代价太大，不能因为回滚过就不让再登记）。
		def, err := goodCandidate().Definition()
		if err != nil {
			t.Fatalf("definition: %v", err)
		}
		if _, err := book.Register(def, "alice", "same version again", at); err == nil {
			t.Fatal("同版本重复登记必须仍被拒（版本纪律不变）")
		}
	})

	t.Run("回滚后校验失败即冻结", func(t *testing.T) {
		book := NewRegistrationBook()
		_, hash := approvedFactor(t, book)
		book.verifyRollback = func(*RegistrationBook, cdom.FactorType, string) error {
			return errors.New("pinned resolution lost")
		}
		err := book.Rollback(cdom.FactorMomentum, hash, "dave", "口径修正", at)
		if !errors.Is(err, ErrLedgerFrozen) {
			t.Fatalf("校验失败必须以 ErrLedgerFrozen 报出，got %v", err)
		}
		frozen, reason := book.Frozen()
		if !frozen || reason == "" {
			t.Fatalf("必须冻结并写明原因，got frozen=%v reason=%q", frozen, reason)
		}
		// 冻结后一切写被拒，状态不再变化。
		def, derr := goodCandidate().Definition()
		if derr != nil {
			t.Fatalf("definition: %v", derr)
		}
		if _, err := book.Register(def, "alice", "frozen", at); !errors.Is(err, ErrLedgerFrozen) {
			t.Fatalf("冻结后登记必须被拒，got %v", err)
		}
		if _, err := book.Transition(cdom.FactorMomentum, hash, domain.RegistrationScreened, "x", "frozen", at); !errors.Is(err, ErrLedgerFrozen) {
			t.Fatalf("冻结后迁移必须被拒，got %v", err)
		}
		if _, err := book.Approve(cdom.FactorMomentum, hash, "y", "frozen", testEvidence(def), nil, at); !errors.Is(err, ErrLedgerFrozen) {
			t.Fatalf("冻结后签核必须被拒，got %v", err)
		}
		if err := book.Rollback(cdom.FactorMomentum, hash, "z", "frozen", at); !errors.Is(err, ErrLedgerFrozen) {
			t.Fatalf("冻结后回滚必须被拒，got %v", err)
		}
	})
}
