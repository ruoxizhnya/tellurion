package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// 治理签核的纯判定（I-V13.P6 / ADR-045 D5/D6）：库写路径与进程内账本共用
// 这一份规则，本文件钉住「哪条硬规则、在哪种输入下拦人」。

func signOffAt(d int) time.Time { return time.Date(2026, 12, d, 9, 0, 0, 0, time.UTC) }

// screenedReg 造一条走到 screened 的登记（提出人 alice）。
func screenedReg(proposer string) FactorRegistration {
	r := validRegistration()
	r.Registrar, r.ProposedBy = proposer, proposer
	r.Status = RegistrationScreened
	r.Evidence = nil
	return r
}

func signOffEvidence(reg FactorRegistration) *FactorPromotionEvidence {
	return &FactorPromotionEvidence{
		RefinementReportRef: "orch://evidence/refine/1",
		FivePlusOneRef:      "orch://evidence/five-plus-one/1",
		OOSReportRef:        "orch://evidence/oos/1",
		SnapshotHash:        strings.Repeat("a", 64),
		DefinitionHash:      reg.VersionHash,
	}
}

func TestSignOff_ValidatedAndApproved(t *testing.T) {
	reg := screenedReg("alice")

	out, err := SignOff(reg, RegistrationValidated, "bob", nil, nil, signOffAt(2))
	if err != nil {
		t.Fatalf("screened → validated with a distinct validator must pass: %v", err)
	}
	if out.From != RegistrationScreened || out.Registration.Status != RegistrationValidated {
		t.Fatalf("状态边不对：from=%s to=%s", out.From, out.Registration.Status)
	}
	if out.Registration.ValidatedBy != "bob" {
		t.Fatalf("validated_by 必须落到签核人，got %q", out.Registration.ValidatedBy)
	}
	// 纯函数：入参不被改写（值语义），落库/落账本由调用方决定。
	if reg.Status != RegistrationScreened || reg.ValidatedBy != "" {
		t.Fatalf("SignOff 不得就地改写入参：%+v", reg)
	}

	ev := signOffEvidence(out.Registration)
	approved, err := SignOff(out.Registration, RegistrationApproved, "carol", ev, nil, signOffAt(3))
	if err != nil {
		t.Fatalf("validated → approved with complete evidence must pass: %v", err)
	}
	if approved.Registration.ApprovedBy != "carol" || approved.Registration.Evidence == nil {
		t.Fatalf("approve 必须落批准人与证据包：%+v", approved.Registration)
	}
	if approved.From != RegistrationValidated {
		t.Fatalf("from 必须是 validated，got %s", approved.From)
	}
	if approved.Registration.ValidatedBy != "bob" {
		t.Fatalf("批准不得抹掉验证人，got %q", approved.Registration.ValidatedBy)
	}
}

func TestSignOff_RejectsNonSignOffTargets(t *testing.T) {
	reg := screenedReg("alice")
	for _, to := range []RegistrationStatus{RegistrationDraft, RegistrationScreened, RegistrationProduction, RegistrationRetired, RegistrationRolledBack} {
		if _, err := SignOff(reg, to, "bob", nil, nil, signOffAt(2)); !errors.Is(err, ErrIllegalTransition) {
			t.Fatalf("签核入口不接受目标态 %q，got %v", to, err)
		}
	}
	// 跳步（draft → validated）同样拒绝。
	draft := screenedReg("alice")
	draft.Status = RegistrationDraft
	if _, err := SignOff(draft, RegistrationValidated, "bob", nil, nil, signOffAt(2)); !errors.Is(err, ErrIllegalTransition) {
		t.Fatalf("跳步必须被拒，got %v", err)
	}
}

func TestSignOff_RequiresActor(t *testing.T) {
	reg := screenedReg("alice")
	if _, err := SignOff(reg, RegistrationValidated, "  ", nil, nil, signOffAt(2)); !errors.Is(err, ErrRoleSeparation) {
		t.Fatalf("缺签核人必须被拒，got %v", err)
	}
}

func TestSignOff_EvidenceRules(t *testing.T) {
	validated := screenedReg("alice")
	validated.Status = RegistrationValidated
	validated.ValidatedBy = "bob"

	if _, err := SignOff(validated, RegistrationApproved, "carol", nil, nil, signOffAt(3)); !errors.Is(err, ErrMissingEvidence) {
		t.Fatalf("缺证据包必须被拒，got %v", err)
	}

	incomplete := signOffEvidence(validated)
	incomplete.OOSReportRef = ""
	if _, err := SignOff(validated, RegistrationApproved, "carol", incomplete, nil, signOffAt(3)); err == nil {
		t.Fatal("证据缺项必须被拒")
	}

	shortHash := signOffEvidence(validated)
	shortHash.DefinitionHash = "deadbeef"
	if _, err := SignOff(validated, RegistrationApproved, "carol", shortHash, nil, signOffAt(3)); err == nil {
		t.Fatal("definition_hash 非 64 位 sha-256 必须被拒")
	}

	otherVersion := signOffEvidence(validated)
	otherVersion.DefinitionHash = strings.Repeat("b", 64)
	if _, err := SignOff(validated, RegistrationApproved, "carol", otherVersion, nil, signOffAt(3)); !errors.Is(err, ErrMissingEvidence) {
		t.Fatalf("证据指向别的版本必须被拒，got %v", err)
	}
}

func TestSignOff_RoleSeparationAndException(t *testing.T) {
	// 提出人自验 → 拒。
	if _, err := SignOff(screenedReg("alice"), RegistrationValidated, "alice", nil, nil, signOffAt(2)); !errors.Is(err, ErrRoleSeparation) {
		t.Fatalf("提出人自验必须被拒，got %v", err)
	}

	validated := screenedReg("alice")
	validated.Status = RegistrationValidated
	validated.ValidatedBy = "bob"
	ev := signOffEvidence(validated)

	// 验证人自批 / 提出人自批 → 拒。
	if _, err := SignOff(validated, RegistrationApproved, "bob", ev, nil, signOffAt(3)); !errors.Is(err, ErrRoleSeparation) {
		t.Fatalf("验证人自批必须被拒，got %v", err)
	}
	if _, err := SignOff(validated, RegistrationApproved, "alice", ev, nil, signOffAt(3)); !errors.Is(err, ErrRoleSeparation) {
		t.Fatalf("提出人自批必须被拒，got %v", err)
	}

	// 有限期例外：放行并落到记录上。
	ex := &RoleException{Reason: "小团队无第三名审批人，限期破例", ExpiresAt: signOffAt(31)}
	out, err := SignOff(validated, RegistrationApproved, "bob", ev, ex, signOffAt(3))
	if err != nil {
		t.Fatalf("有限期例外必须放行，got %v", err)
	}
	if !out.ExceptionApplied {
		t.Fatal("走了例外必须标记 ExceptionApplied（审计要记破例）")
	}
	if out.Registration.ExceptionReason != ex.Reason || out.Registration.ExceptionExpiresAt == nil {
		t.Fatalf("例外必须落到登记记录：%+v", out.Registration)
	}

	// 例外到期 / 缺原因 → 拒。
	expired := &RoleException{Reason: "已过期", ExpiresAt: signOffAt(2)}
	if _, err := SignOff(validated, RegistrationApproved, "bob", ev, expired, signOffAt(3)); !errors.Is(err, ErrRoleSeparation) {
		t.Fatalf("过期例外必须被拒，got %v", err)
	}
	noReason := &RoleException{ExpiresAt: signOffAt(31)}
	if _, err := SignOff(validated, RegistrationApproved, "bob", ev, noReason, signOffAt(3)); !errors.Is(err, ErrRoleSeparation) {
		t.Fatalf("例外缺原因必须被拒，got %v", err)
	}

	// 无冲突时传了例外：不标记、不落字段（例外只在同人兼任时才成立）。
	clean := screenedReg("alice")
	out, err = SignOff(clean, RegistrationValidated, "bob", nil, ex, signOffAt(2))
	if err != nil {
		t.Fatalf("无冲突时传例外不应报错，got %v", err)
	}
	if out.ExceptionApplied || out.Registration.ExceptionExpiresAt != nil {
		t.Fatalf("无冲突时不得把例外写进记录：%+v", out)
	}
}
