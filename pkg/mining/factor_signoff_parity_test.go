package mining

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"tellurion/pkg/domain"
	"tellurion/pkg/storage"
	"tellurion/pkg/testenv"
)

// 两条写路径同一张规则表（I-V13.P6）：同一组输入分别走进程内账本
// （pkg/mining.RegistrationBook）与库写路径（pkg/storage 的签核入口），
// 结论必须一致——拒绝的错误语义一致、放行后的状态一致。
//
// 为什么这条判据必须存在：判定下沉到 `domain.SignOff` 之后，「两边共用一份」
// 是设计意图，但意图不等于事实。只要有人在任一侧加一条「这边的特殊照顾」，
// 这里就会红。覆盖四条硬规则：角色分离、例外到期、证据五项、definition_hash。
//
// DB 未配置（TEST_DATABASE_DSN 未设置）时显式跳过并登记——不是静默通过。
func TestSignOffParityMiningVsStorage(t *testing.T) {
	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		testenv.SkipNoDB(t)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := storage.NewPostgresStoreConnected(ctx, dsn)
	if err != nil {
		t.Fatalf("[testdb] TEST_DATABASE_DSN 已设置但连不上（fail-loud）: %v", err)
	}
	t.Cleanup(store.Close)

	// 与 pkg/storage 里同格式用例用不同版本（lookback=41），减少关键字碰撞；
	// 清理只删自己这条版本，不动别人的行。
	c := goodCandidate()
	c.Formula = "close / ts_delay(close, 41) - 1"
	c.Validity = "close > 0 and ts_delay(close, 41) > 0"
	c.Lookback = 41
	def, err := c.Definition()
	if err != nil {
		t.Fatalf("definition: %v", err)
	}
	versionHash := def.VersionHash()
	clean := func(ctx context.Context) {
		_, _ = store.DB().Exec(ctx, `DELETE FROM factor_registration_audit WHERE factor_name = $1 AND version_hash = $2`, string(def.Name), versionHash)
		_, _ = store.DB().Exec(ctx, `DELETE FROM factor_registrations WHERE factor_name = $1 AND version_hash = $2`, string(def.Name), versionHash)
	}
	clean(ctx)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		clean(cleanupCtx)
	})

	at := func(d int) time.Time { return time.Date(2026, 12, d, 9, 0, 0, 0, time.UTC) }
	base := func(status domain.RegistrationStatus, proposer, validatedBy string) domain.FactorRegistration {
		return domain.FactorRegistration{
			Definition:   def,
			VersionHash:  versionHash,
			Registrar:    proposer,
			ProposedBy:   proposer,
			ValidatedBy:  validatedBy,
			Status:       status,
			RegisteredAt: at(1),
		}
	}
	evidence := func() *domain.FactorPromotionEvidence {
		return &domain.FactorPromotionEvidence{
			RefinementReportRef: "orch://evidence/refine/parity",
			FivePlusOneRef:      "orch://evidence/five-plus-one/parity",
			OOSReportRef:        "orch://evidence/oos/parity",
			SnapshotHash:        strings.Repeat("e", 64),
			DefinitionHash:      versionHash,
		}
	}

	// classify 把错误归到同一套语义桶，两侧用同一个判据比较。
	classify := func(err error) string {
		switch {
		case err == nil:
			return "ok"
		case errors.Is(err, domain.ErrIllegalTransition):
			return "illegal_transition"
		case errors.Is(err, domain.ErrRoleSeparation):
			return "role_separation"
		case errors.Is(err, domain.ErrMissingEvidence):
			return "missing_evidence"
		default:
			return "other"
		}
	}

	type parityCase struct {
		name       string
		start      domain.FactorRegistration
		approve    bool
		actor      string
		evidence   *domain.FactorPromotionEvidence
		exception  *domain.RoleException
		wantClass  string
		wantStatus domain.RegistrationStatus
	}

	cases := []parityCase{
		{
			name:       "角色分离：提出人自验",
			start:      base(domain.RegistrationScreened, "alice", ""),
			actor:      "alice",
			wantClass:  "role_separation",
			wantStatus: domain.RegistrationScreened,
		},
		{
			name:       "角色分离：验证人自批",
			start:      base(domain.RegistrationValidated, "alice", "bob"),
			approve:    true,
			actor:      "bob",
			evidence:   evidence(),
			wantClass:  "role_separation",
			wantStatus: domain.RegistrationValidated,
		},
		{
			name:      "例外到期即失效",
			start:     base(domain.RegistrationScreened, "alice", ""),
			actor:     "alice",
			exception: &domain.RoleException{Reason: "限期破例", ExpiresAt: at(2)},
			wantClass: "role_separation", wantStatus: domain.RegistrationScreened,
		},
		{
			name:       "证据五项：缺项",
			start:      base(domain.RegistrationValidated, "alice", "bob"),
			approve:    true,
			actor:      "carol",
			evidence:   &domain.FactorPromotionEvidence{DefinitionHash: versionHash},
			wantClass:  "other",
			wantStatus: domain.RegistrationValidated,
		},
		{
			name:      "证据约束：definition_hash 不是本版",
			start:     base(domain.RegistrationValidated, "alice", "bob"),
			approve:   true,
			actor:     "carol",
			evidence:  &domain.FactorPromotionEvidence{
				RefinementReportRef: "orch://evidence/refine/parity",
				FivePlusOneRef:      "orch://evidence/five-plus-one/parity",
				OOSReportRef:        "orch://evidence/oos/parity",
				SnapshotHash:        strings.Repeat("e", 64),
				DefinitionHash:      strings.Repeat("f", 64),
			},
			wantClass: "missing_evidence", wantStatus: domain.RegistrationValidated,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// ① 进程内账本（pkg/mining）。
			book, err := NewRegistrationBookFrom([]domain.FactorRegistration{tc.start})
			if err != nil {
				t.Fatalf("rebuild book: %v", err)
			}
			var bookErr error
			if tc.approve {
				_, bookErr = book.Approve(def.Name, versionHash, tc.actor, "parity", tc.evidence, tc.exception, at(5))
			} else {
				_, bookErr = book.MarkValidated(def.Name, versionHash, tc.actor, "parity", tc.exception, at(5))
			}
			bookStatus, _ := book.Status(def.Name, versionHash)

			// ② 库写路径（pkg/storage）。
			if err := store.SaveFactorRegistration(ctx, tc.start); err != nil {
				t.Fatalf("seed registration: %v", err)
			}
			var storeErr error
			if tc.approve {
				storeErr = store.ApproveFactorRegistration(ctx, def.Name, versionHash, tc.actor, "parity", tc.evidence, tc.exception, at(5))
			} else {
				storeErr = store.MarkFactorRegistrationValidated(ctx, def.Name, versionHash, tc.actor, "parity", tc.exception, at(5))
			}
			storeStatus := loadedRegistrationStatus(t, store, versionHash)

			if got := classify(bookErr); got != tc.wantClass {
				t.Fatalf("mining 侧归类 %q，期望 %q（err=%v）", got, tc.wantClass, bookErr)
			}
			if got := classify(storeErr); got != tc.wantClass {
				t.Fatalf("storage 侧归类 %q，期望 %q（err=%v）", got, tc.wantClass, storeErr)
			}
			if classify(bookErr) != classify(storeErr) {
				t.Fatalf("两侧结论不一致：mining=%v storage=%v", bookErr, storeErr)
			}
			if bookStatus != tc.wantStatus {
				t.Fatalf("mining 侧状态 %q，期望 %q", bookStatus, tc.wantStatus)
			}
			if storeStatus != tc.wantStatus {
				t.Fatalf("storage 侧状态 %q，期望 %q", storeStatus, tc.wantStatus)
			}

			// 清理本条版本，下一个用例从干净行开始。
			clean(ctx)
		})
	}

	// 放行腿：同一份齐全证据在两侧都推进到 approved（否则「一致拒绝」也可能是
	// 两侧都坏掉了——必须有一条正路证明两侧都真的能批）。
	t.Run("齐全证据两侧都放行", func(t *testing.T) {
		start := base(domain.RegistrationValidated, "alice", "bob")

		book, err := NewRegistrationBookFrom([]domain.FactorRegistration{start})
		if err != nil {
			t.Fatalf("rebuild book: %v", err)
		}
		if _, err := book.Approve(def.Name, versionHash, "carol", "parity", evidence(), nil, at(6)); err != nil {
			t.Fatalf("mining 侧齐全证据必须放行: %v", err)
		}
		if st, _ := book.Status(def.Name, versionHash); st != domain.RegistrationApproved {
			t.Fatalf("mining 侧状态 %q，期望 approved", st)
		}

		if err := store.SaveFactorRegistration(ctx, start); err != nil {
			t.Fatalf("seed registration: %v", err)
		}
		if err := store.ApproveFactorRegistration(ctx, def.Name, versionHash, "carol", "parity", evidence(), nil, at(6)); err != nil {
			t.Fatalf("storage 侧齐全证据必须放行: %v", err)
		}
		if st := loadedRegistrationStatus(t, store, versionHash); st != domain.RegistrationApproved {
			t.Fatalf("storage 侧状态 %q，期望 approved", st)
		}
	})
}

// loadedRegistrationStatus 读回库里某版本的当前状态。
func loadedRegistrationStatus(t *testing.T, store *storage.PostgresStore, versionHash string) domain.RegistrationStatus {
	t.Helper()
	regs, err := store.LoadFactorRegistrations(context.Background())
	if err != nil {
		t.Fatalf("load registrations: %v", err)
	}
	for _, reg := range regs {
		if reg.VersionHash == versionHash {
			return reg.Status
		}
	}
	t.Fatalf("registration %s not found", versionHash)
	return ""
}
