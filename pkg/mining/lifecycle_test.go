package mining

import (
	"errors"
	"strings"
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

	// 沿链走完：screened 走通用迁移，validated/approved 走治理签核入口
	// （角色分离与证据包在专用入口校验），之后到 production。
	if _, err := book.Transition(cdom.FactorMomentum, reg.VersionHash, domain.RegistrationScreened, "screener", "海选通过", at(4)); err != nil {
		t.Fatalf("draft → screened: %v", err)
	}
	if _, err := book.MarkValidated(cdom.FactorMomentum, reg.VersionHash, "validator", "精验通过", nil, at(5)); err != nil {
		t.Fatalf("screened → validated: %v", err)
	}
	if _, err := book.Approve(cdom.FactorMomentum, reg.VersionHash, "approver", "审批通过", testEvidence(def), nil, at(6)); err != nil {
		t.Fatalf("validated → approved: %v", err)
	}
	if _, err := book.Transition(cdom.FactorMomentum, reg.VersionHash, domain.RegistrationProduction, "ops", "上线", at(7)); err != nil {
		t.Fatalf("approved → production: %v", err)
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

// testEvidence 造一份六项齐全、且绑定指定定义的转正证据包。
func testEvidence(def domain.FactorDefinition) *domain.FactorPromotionEvidence {
	return &domain.FactorPromotionEvidence{
		RefinementReportRef: "orch://evidence/refine/1",
		FivePlusOneRef:      "orch://evidence/five-plus-one/1",
		OOSReportRef:        "orch://evidence/oos/1",
		SnapshotHash:        strings.Repeat("a", 64),
		DefinitionHash:      def.VersionHash(),
	}
}

// TestPromotionEvidence 钉住 I-V13.P2 的判据（E-V13-1）：证据缺失/不完整/
// 指向别的定义都不能 approved；齐全时可批准，账本只落引用与派生哈希。
func TestPromotionEvidence(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2026, 11, d, 9, 0, 0, 0, time.UTC) }
	prepare := func(t *testing.T) (*RegistrationBook, domain.FactorDefinition) {
		t.Helper()
		book := NewRegistrationBook()
		def, err := goodCandidate().Definition()
		if err != nil {
			t.Fatalf("definition: %v", err)
		}
		if _, err := book.Register(def, "alice", "proposed", at(1)); err != nil {
			t.Fatalf("register: %v", err)
		}
		if _, err := book.Transition(cdom.FactorMomentum, def.VersionHash(), domain.RegistrationScreened, "screener", "海选", at(2)); err != nil {
			t.Fatalf("screened: %v", err)
		}
		if _, err := book.MarkValidated(cdom.FactorMomentum, def.VersionHash(), "bob", "精验", nil, at(3)); err != nil {
			t.Fatalf("validated: %v", err)
		}
		return book, def
	}

	t.Run("缺证据包被拒", func(t *testing.T) {
		book, def := prepare(t)
		if _, err := book.Approve(cdom.FactorMomentum, def.VersionHash(), "carol", "无证据", nil, nil, at(4)); !errors.Is(err, ErrMissingEvidence) {
			t.Fatalf("缺证据必须被拒，got %v", err)
		}
		if st, _ := book.Status(cdom.FactorMomentum, def.VersionHash()); st != domain.RegistrationValidated {
			t.Fatalf("拒绝后状态不得前进，got %q", st)
		}
	})

	t.Run("证据不完整被拒", func(t *testing.T) {
		book, def := prepare(t)
		ev := testEvidence(def)
		ev.OOSReportRef = ""
		if _, err := book.Approve(cdom.FactorMomentum, def.VersionHash(), "carol", "缺 OOS", ev, nil, at(4)); err == nil {
			t.Fatal("证据缺项必须被拒（缺任一项都不得折算为通过）")
		}
	})

	t.Run("证据指向别的定义被拒", func(t *testing.T) {
		book, def := prepare(t)
		ev := testEvidence(def)
		ev.DefinitionHash = strings.Repeat("b", 64)
		if _, err := book.Approve(cdom.FactorMomentum, def.VersionHash(), "carol", "借用旧版报告", ev, nil, at(4)); !errors.Is(err, ErrMissingEvidence) {
			t.Fatalf("证据必须绑定这一版，got %v", err)
		}
	})

	t.Run("齐全时可批准且账本只落引用与派生哈希", func(t *testing.T) {
		book, def := prepare(t)
		ev := testEvidence(def)
		reg, err := book.Approve(cdom.FactorMomentum, def.VersionHash(), "carol", "审批通过", ev, nil, at(4))
		if err != nil {
			t.Fatalf("齐全证据必须放行，got %v", err)
		}
		if reg.Evidence == nil || reg.Evidence.Hash() != ev.Hash() {
			t.Fatalf("账本必须落下证据引用与环境指纹，got %+v", reg.Evidence)
		}
		// 账本不搬正文：结构里只有坐标与哈希，没有报告内容字段。
		if reg.Evidence.SnapshotHash == "" || reg.Evidence.DefinitionHash != def.VersionHash() {
			t.Fatalf("证据必须是「快照身份 + 定义 hash」的引用，got %+v", reg.Evidence)
		}
		// 审计流里记下证据包指纹，事后可按哈希回查。
		found := false
		for _, e := range book.Audit() {
			if e.Action == domain.ActionTransition && strings.Contains(e.Detail, ev.Hash()) {
				found = true
			}
		}
		if !found {
			t.Fatal("审批审计必须记下证据包指纹")
		}
	})
}

// TestApprovalRoles 钉住 I-V13.P6 的判据（E-V13-1）：提出/验证/批准三角色
// 不得同人兼任；破例必须有限期（到期即失效），且例外随登记记录留痕。
func TestApprovalRoles(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2026, 11, d, 9, 0, 0, 0, time.UTC) }
	prepare := func(t *testing.T) (*RegistrationBook, string, domain.FactorDefinition) {
		t.Helper()
		book := NewRegistrationBook()
		c := goodCandidate()
		def, err := c.Definition()
		if err != nil {
			t.Fatalf("definition: %v", err)
		}
		reg, err := book.Register(def, "alice", "proposed by alice", at(1))
		if err != nil {
			t.Fatalf("register: %v", err)
		}
		if reg.ProposedBy != "alice" {
			t.Fatalf("登记即提出：proposed_by 必须落到登记人，got %q", reg.ProposedBy)
		}
		if _, err := book.Transition(cdom.FactorMomentum, reg.VersionHash, domain.RegistrationScreened, "alice", "海选", at(2)); err != nil {
			t.Fatalf("screened: %v", err)
		}
		return book, reg.VersionHash, def
	}

	t.Run("同人验证被拒", func(t *testing.T) {
		book, hash, _ := prepare(t)
		if _, err := book.MarkValidated(cdom.FactorMomentum, hash, "alice", "self-validate", nil, at(3)); !errors.Is(err, ErrRoleSeparation) {
			t.Fatalf("提出人自验必须被拒，got %v", err)
		}
		// 拒绝可见：审计流有 transition_rejected。
		audit := book.Audit()
		if last := audit[len(audit)-1]; last.Action != domain.ActionTransitionRejected {
			t.Fatalf("角色冲突必须留痕，got %q", last.Action)
		}
	})

	t.Run("同人批准被拒（提出人与验证人各一种）", func(t *testing.T) {
		book, hash, def := prepare(t)
		if _, err := book.MarkValidated(cdom.FactorMomentum, hash, "bob", "validated by bob", nil, at(3)); err != nil {
			t.Fatalf("validator bob: %v", err)
		}
		ev := testEvidence(def)
		if _, err := book.Approve(cdom.FactorMomentum, hash, "alice", "proposer approves", ev, nil, at(4)); !errors.Is(err, ErrRoleSeparation) {
			t.Fatalf("提出人自批必须被拒，got %v", err)
		}
		if _, err := book.Approve(cdom.FactorMomentum, hash, "bob", "validator approves", ev, nil, at(4)); !errors.Is(err, ErrRoleSeparation) {
			t.Fatalf("验证人自批必须被拒，got %v", err)
		}
		if _, err := book.Approve(cdom.FactorMomentum, hash, "carol", "approved by carol", ev, nil, at(4)); err != nil {
			t.Fatalf("第三人批准必须通过，got %v", err)
		}
	})

	t.Run("有限期例外放行并留痕", func(t *testing.T) {
		book, hash, _ := prepare(t)
		ex := &RoleException{Reason: "小团队无第三名审批人，限期破例", ExpiresAt: at(30)}
		if _, err := book.MarkValidated(cdom.FactorMomentum, hash, "alice", "例外自验", ex, at(3)); err != nil {
			t.Fatalf("有限期例外必须放行，got %v", err)
		}
		reg, ok := book.Status(cdom.FactorMomentum, hash)
		if !ok || reg != domain.RegistrationValidated {
			t.Fatalf("例外后状态必须是 validated，got %q", reg)
		}
	})

	t.Run("过期例外被拒", func(t *testing.T) {
		book, hash, _ := prepare(t)
		expired := &RoleException{Reason: "已经过期", ExpiresAt: at(2)}
		if _, err := book.MarkValidated(cdom.FactorMomentum, hash, "alice", "过期例外", expired, at(5)); !errors.Is(err, ErrRoleSeparation) {
			t.Fatalf("过期例外必须被拒，got %v", err)
		}
	})

	t.Run("缺 actor 被拒", func(t *testing.T) {
		book, hash, _ := prepare(t)
		if _, err := book.MarkValidated(cdom.FactorMomentum, hash, "  ", "no actor", nil, at(3)); !errors.Is(err, ErrRoleSeparation) {
			t.Fatalf("缺签核人必须被拒，got %v", err)
		}
	})
}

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
