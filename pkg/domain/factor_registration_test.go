package domain

import (
	"strings"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

func validRegistration() FactorRegistration {
	def := validFormulaDef() // momentum 公式型（factor_def_test.go 同包复用）
	return FactorRegistration{
		Definition:   def,
		VersionHash:  def.VersionHash(),
		Registrar:    "alice",
		ProposedBy:   "alice",
		Status:       RegistrationApproved,
		RegisteredAt: time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC),
		Evidence: &FactorPromotionEvidence{
			RefinementReportRef: "orch://evidence/refine/1",
			FivePlusOneRef:      "orch://evidence/five-plus-one/1",
			OOSReportRef:        "orch://evidence/oos/1",
			SnapshotHash:        strings.Repeat("a", 64),
			DefinitionHash:      def.VersionHash(),
		},
	}
}

// ─── 四样齐全（D4 ③2）：公式 / 哈希 / 登记人 / 生效日，缺一拒收 ───

func TestFactorRegistration_Validate_FourRequiredOK(t *testing.T) {
	if err := validRegistration().Validate(); err != nil {
		t.Fatalf("complete registration must validate, got: %v", err)
	}
}

func TestFactorRegistration_Validate_MissingFour(t *testing.T) {
	cases := []struct {
		name    string // 缺哪一样
		mutate  func(r *FactorRegistration)
		wantErr string
	}{
		{
			name: "缺公式（pending 无内核体）",
			mutate: func(r *FactorRegistration) {
				r.Definition = FactorDefinition{
					Name:          cdom.FactorSize,
					Kernel:        KernelPending,
					Caliber:       CaliberZScore,
					EffectiveFrom: "2026-10-14",
					Lookahead:     "trade_date",
				}
				r.VersionHash = r.Definition.VersionHash()
			},
			wantErr: "four-required: formula",
		},
		{
			name:    "缺公式（公式型空公式）",
			mutate:  func(r *FactorRegistration) { r.Definition.Formula = ""; r.VersionHash = r.Definition.VersionHash() },
			wantErr: "requires formula",
		},
		{
			name:    "缺哈希（空哈希）",
			mutate:  func(r *FactorRegistration) { r.VersionHash = "" },
			wantErr: "four-required: hash",
		},
		{
			name:    "哈希与内容不符",
			mutate:  func(r *FactorRegistration) { r.VersionHash = strings.Repeat("a", 64) },
			wantErr: "four-required: hash",
		},
		{
			name:    "缺登记人（空）",
			mutate:  func(r *FactorRegistration) { r.Registrar = "" },
			wantErr: "four-required: registrar",
		},
		{
			name:    "缺登记人（纯空白）",
			mutate:  func(r *FactorRegistration) { r.Registrar = "   " },
			wantErr: "four-required: registrar",
		},
		{
			name: "缺生效日（空）",
			mutate: func(r *FactorRegistration) {
				r.Definition.EffectiveFrom = ""
				r.VersionHash = r.Definition.VersionHash()
			},
			wantErr: "effective_from must be YYYY-MM-DD",
		},
		{
			name: "生效日格式错",
			mutate: func(r *FactorRegistration) {
				r.Definition.EffectiveFrom = "14/10/2026"
				r.VersionHash = r.Definition.VersionHash()
			},
			wantErr: "effective_from must be YYYY-MM-DD",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := validRegistration()
			tc.mutate(&r)
			err := r.Validate()
			if err == nil {
				t.Fatalf("expected rejection containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestFactorRegistration_Validate_UnknownStatus(t *testing.T) {
	r := validRegistration()
	r.Status = "limbo"
	if err := r.Validate(); err == nil {
		t.Fatal("unknown registration status must fail closed")
	}
	// 旧 `active` 已退役：它不能当「差不多」的状态混进来（否则存量写入
	// 路径可以绕过六态治理）。
	r.Status = "active"
	if err := r.Validate(); err == nil {
		t.Fatal("retired 'active' status must fail closed after ADR-045 D2")
	}
}

// 三角色（提出/验证/批准）同人兼任必须被拒，除非带有限期例外（ADR-045 D6）。
func TestFactorRegistration_Validate_RoleSeparation(t *testing.T) {
	withRoles := func(proposer, validator, approver string) FactorRegistration {
		r := validRegistration()
		r.ProposedBy, r.ValidatedBy, r.ApprovedBy = proposer, validator, approver
		return r
	}

	if err := withRoles("alice", "bob", "carol").Validate(); err != nil {
		t.Fatalf("三角色各异必须通过，got %v", err)
	}

	cases := map[string]FactorRegistration{
		"提出=验证": withRoles("alice", "alice", "carol"),
		"提出=批准": withRoles("alice", "bob", "alice"),
		"验证=批准": withRoles("alice", "bob", "bob"),
	}
	for name, reg := range cases {
		if err := reg.Validate(); err == nil {
			t.Fatalf("%s：同人兼任必须被拒", name)
		}
	}

	// 有限期例外：到期时刻 + 原因齐全才放行。
	expires := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	exception := withRoles("alice", "alice", "carol")
	exception.ExceptionExpiresAt = &expires
	exception.ExceptionReason = "小团队无第三名审批人，限期破例"
	if err := exception.Validate(); err != nil {
		t.Fatalf("带有限期例外必须通过，got %v", err)
	}
	// 只有到期时刻、没有原因 → 拒（破例必须说明为什么）。
	noReason := withRoles("alice", "alice", "carol")
	noReason.ExceptionExpiresAt = &expires
	if err := noReason.Validate(); err == nil {
		t.Fatal("例外缺原因必须被拒")
	}
}

// 回滚留痕与状态必须一致（回滚是账本操作，不是随手填的文本）。
func TestFactorRegistration_Validate_RollbackTrailCoherent(t *testing.T) {
	at := time.Date(2026, 10, 16, 9, 0, 0, 0, time.UTC)

	rolled := validRegistration()
	rolled.Status = RegistrationRolledBack
	if err := rolled.Validate(); err == nil {
		t.Fatal("rolled_back without who/when must fail closed")
	}
	rolled.RolledBackAt = &at
	rolled.RolledBackBy = "alice"
	rolled.RollbackReason = "window too short"
	if err := rolled.Validate(); err != nil {
		t.Fatalf("complete rollback trail must validate, got %v", err)
	}

	stray := validRegistration()
	stray.RollbackReason = "leftover"
	if err := stray.Validate(); err == nil {
		t.Fatal("rollback trail on a non-rolled_back status must fail closed")
	}
}

// 哈希是内容指纹：改内容不改哈希（重放老哈希）必须被认作「哈希与内容不符」。
func TestFactorRegistration_Validate_StaleHashRejected(t *testing.T) {
	r := validRegistration()
	stale := r.VersionHash
	r.Definition.Formula = "close / ts_delay(close, 10) - 1" // 改了公式
	r.VersionHash = stale                                    // 却没换版本指纹
	err := r.Validate()
	if err == nil || !strings.Contains(err.Error(), "four-required: hash") {
		t.Fatalf("stale hash after content change must be rejected as hash mismatch, got: %v", err)
	}
}
