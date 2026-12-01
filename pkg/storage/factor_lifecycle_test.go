package storage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion/pkg/testenv"
)

import "tellurion/pkg/domain"

// 因子治理签核的库侧写入口（I-V13.P6 / ADR-045 D5/D6）：validated / approved
// 必须能经持久化路径推进，且「被拒」既不改状态、也留痕。判定本身在
// `domain.SignOff`（与 pkg/mining 共用），本文件只钉库侧的事务/审计语义。

// signOffReg 造一条指定生命周期的登记（提出人 = registrar；非 approved 不带证据）。
func signOffReg(status domain.RegistrationStatus, registrar string, lookback int, at time.Time) domain.FactorRegistration {
	reg := govReg(lookback, registrar, at)
	reg.Status = status
	if status != domain.RegistrationApproved {
		reg.Evidence = nil
	}
	return reg
}

// signOffEvidenceFor 造一份绑定该版本的六项齐全证据包。
func signOffEvidenceFor(reg domain.FactorRegistration) *domain.FactorPromotionEvidence {
	return &domain.FactorPromotionEvidence{
		RefinementReportRef: "orch://evidence/refine/9",
		FivePlusOneRef:      "orch://evidence/five-plus-one/9",
		OOSReportRef:        "orch://evidence/oos/9",
		SnapshotHash:        strings.Repeat("c", 64),
		DefinitionHash:      reg.VersionHash,
	}
}

// loadRegistration 读回一条登记（按版本哈希过滤）。
func loadRegistration(t *testing.T, store *PostgresStore, versionHash string) domain.FactorRegistration {
	t.Helper()
	regs, err := store.LoadFactorRegistrations(context.Background())
	if err != nil {
		t.Fatalf("load registrations: %v", err)
	}
	for _, reg := range regs {
		if reg.VersionHash == versionHash {
			return reg
		}
	}
	t.Fatalf("registration %s not found after write", versionHash)
	return domain.FactorRegistration{}
}

// auditsFor 返回某版本的审计流（按写入序）。
func auditsFor(t *testing.T, store *PostgresStore, versionHash string) []domain.RegistrationAuditEntry {
	t.Helper()
	all, err := store.LoadFactorRegistrationAudit(context.Background())
	if err != nil {
		t.Fatalf("load audit: %v", err)
	}
	var out []domain.RegistrationAuditEntry
	for _, e := range all {
		if e.VersionHash == versionHash {
			out = append(out, e)
		}
	}
	return out
}

// ─── 正路：screened → validated → approved 全程可持久化推进 ───

func TestFactorSignOff_MarkValidatedPersists(t *testing.T) {
	store := newFactorRegistrationTestStore(t)
	ctx := context.Background()

	reg := signOffReg(domain.RegistrationDraft, "alice", 30, regAt(14))
	if err := store.SaveFactorRegistration(ctx, reg); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := store.TransitionFactorRegistration(ctx, cdom.FactorMomentum, reg.VersionHash,
		domain.RegistrationDraft, domain.RegistrationScreened, "screener", "海选通过", regAt(15)); err != nil {
		t.Fatalf("draft → screened: %v", err)
	}
	if err := store.MarkFactorRegistrationValidated(ctx, cdom.FactorMomentum, reg.VersionHash,
		"bob", "精验通过", nil, regAt(16)); err != nil {
		t.Fatalf("screened → validated 必须能写进库: %v", err)
	}

	got := loadRegistration(t, store, reg.VersionHash)
	if got.Status != domain.RegistrationValidated {
		t.Fatalf("status 必须是 validated，got %q", got.Status)
	}
	if got.ValidatedBy != "bob" {
		t.Fatalf("validated_by 必须落库，got %q", got.ValidatedBy)
	}
	if got.ApprovedBy != "" || got.Evidence != nil {
		t.Fatalf("validated 阶段不得带批准人或证据：%+v", got)
	}

	audit := auditsFor(t, store, reg.VersionHash)
	if len(audit) != 3 {
		t.Fatalf("登记 + 海选 + 签核各一条审计，got %d: %+v", len(audit), audit)
	}
	last := audit[len(audit)-1]
	if last.Action != domain.ActionTransition || last.Actor != "bob" || last.Detail != "screened → validated" {
		t.Fatalf("签核审计不完整：%+v", last)
	}
}

func TestFactorSignOff_ApprovePersistsRolesEvidenceAndAudit(t *testing.T) {
	store := newFactorRegistrationTestStore(t)
	ctx := context.Background()

	reg := signOffReg(domain.RegistrationValidated, "alice", 30, regAt(14))
	reg.ValidatedBy = "bob"
	if err := store.SaveFactorRegistration(ctx, reg); err != nil {
		t.Fatalf("save: %v", err)
	}
	ev := signOffEvidenceFor(reg)
	if err := store.ApproveFactorRegistration(ctx, cdom.FactorMomentum, reg.VersionHash,
		"carol", "审批通过", ev, nil, regAt(18)); err != nil {
		t.Fatalf("validated → approved 必须能写进库: %v", err)
	}

	got := loadRegistration(t, store, reg.VersionHash)
	if got.Status != domain.RegistrationApproved {
		t.Fatalf("status 必须是 approved，got %q", got.Status)
	}
	if got.ApprovedBy != "carol" || got.ValidatedBy != "bob" {
		t.Fatalf("三角色必须各自留名：approved_by=%q validated_by=%q", got.ApprovedBy, got.ValidatedBy)
	}
	if got.Evidence == nil || got.Evidence.Hash() != ev.Hash() {
		t.Fatalf("证据包引用必须落库且指纹一致：%+v", got.Evidence)
	}

	audit := auditsFor(t, store, reg.VersionHash)
	last := audit[len(audit)-1]
	if last.Action != domain.ActionTransition || last.Actor != "carol" {
		t.Fatalf("审批审计不完整：%+v", last)
	}
	if !strings.Contains(last.Detail, ev.Hash()) {
		t.Fatalf("审批审计必须记下证据包指纹，got %q", last.Detail)
	}
}

// ─── 拒绝：状态不动，但 transition_rejected 必须落库（拒绝不能把留痕回滚掉）──

func TestFactorSignOff_RejectionPersistsAuditAndKeepsState(t *testing.T) {
	store := newFactorRegistrationTestStore(t)
	ctx := context.Background()

	cases := []struct {
		name       string
		status     domain.RegistrationStatus
		lookback   int
		registrar  string
		validated  string
		actor      string
		evidence   func(domain.FactorRegistration) *domain.FactorPromotionEvidence
		exception  *domain.RoleException
		approve    bool
		wantErr    error
		wantStatus domain.RegistrationStatus
	}{
		{
			name: "提出人自验", status: domain.RegistrationScreened, lookback: 31,
			registrar: "alice", actor: "alice", wantErr: domain.ErrRoleSeparation,
			wantStatus: domain.RegistrationScreened,
		},
		{
			name: "验证人自批", status: domain.RegistrationValidated, lookback: 32,
			registrar: "alice", validated: "bob", actor: "bob", approve: true,
			evidence: func(reg domain.FactorRegistration) *domain.FactorPromotionEvidence {
				return signOffEvidenceFor(reg)
			},
			wantErr:    domain.ErrRoleSeparation,
			wantStatus: domain.RegistrationValidated,
		},
		{
			name: "例外已过期", status: domain.RegistrationScreened, lookback: 33,
			registrar: "alice", actor: "alice",
			exception: &domain.RoleException{Reason: "限期破例", ExpiresAt: regAt(10)},
			wantErr:   domain.ErrRoleSeparation, wantStatus: domain.RegistrationScreened,
		},
		{
			name: "证据缺失", status: domain.RegistrationValidated, lookback: 34,
			registrar: "alice", validated: "bob", actor: "carol", approve: true,
			wantErr: domain.ErrMissingEvidence, wantStatus: domain.RegistrationValidated,
		},
		{
			name: "证据指向别的版本", status: domain.RegistrationValidated, lookback: 35,
			registrar: "alice", validated: "bob", actor: "carol", approve: true,
			evidence: func(reg domain.FactorRegistration) *domain.FactorPromotionEvidence {
				ev := signOffEvidenceFor(reg)
				ev.DefinitionHash = strings.Repeat("d", 64)
				return ev
			},
			wantErr: domain.ErrMissingEvidence, wantStatus: domain.RegistrationValidated,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := signOffReg(tc.status, tc.registrar, tc.lookback, regAt(14))
			reg.ValidatedBy = tc.validated
			if err := store.SaveFactorRegistration(ctx, reg); err != nil {
				t.Fatalf("save: %v", err)
			}
			var evidence *domain.FactorPromotionEvidence
			if tc.evidence != nil {
				evidence = tc.evidence(reg)
			}

			var err error
			if tc.approve {
				err = store.ApproveFactorRegistration(ctx, cdom.FactorMomentum, reg.VersionHash,
					tc.actor, "尝试越线", evidence, tc.exception, regAt(18))
			} else {
				err = store.MarkFactorRegistrationValidated(ctx, cdom.FactorMomentum, reg.VersionHash,
					tc.actor, "尝试越线", tc.exception, regAt(18))
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("期望 %v，got %v", tc.wantErr, err)
			}

			// 状态一行不动：被拒不是「半成功」。
			if got := loadRegistration(t, store, reg.VersionHash); got.Status != tc.wantStatus {
				t.Fatalf("被拒后状态必须停在 %q，got %q", tc.wantStatus, got.Status)
			}
			// 留痕必须落库：拒绝不能把自己的审计一起回滚。
			audit := auditsFor(t, store, reg.VersionHash)
			last := audit[len(audit)-1]
			if last.Action != domain.ActionTransitionRejected {
				t.Fatalf("被拒必须留下 transition_rejected，got %+v", last)
			}
			if last.Actor != tc.actor || last.Reason == "" {
				t.Fatalf("拒绝留痕必须带 actor 与原因，got %+v", last)
			}
			if !strings.Contains(last.Detail, "attempted") {
				t.Fatalf("拒绝留痕应写明尝试的目标态，got %q", last.Detail)
			}
		})
	}
}

// ─── 过期状态：库里的状态已经前进 → 拒绝（不做「基于旧投影的重放」）──

func TestFactorSignOff_StaleStateRejected(t *testing.T) {
	store := newFactorRegistrationTestStore(t)
	ctx := context.Background()

	reg := signOffReg(domain.RegistrationValidated, "alice", 36, regAt(14))
	reg.ValidatedBy = "bob"
	if err := store.SaveFactorRegistration(ctx, reg); err != nil {
		t.Fatalf("save: %v", err)
	}
	ev := signOffEvidenceFor(reg)
	if err := store.ApproveFactorRegistration(ctx, cdom.FactorMomentum, reg.VersionHash,
		"carol", "第一次审批", ev, nil, regAt(18)); err != nil {
		t.Fatalf("first approve: %v", err)
	}
	// 第二次审批：库里已经是 approved，validated → approved 的边不再成立。
	err := store.ApproveFactorRegistration(ctx, cdom.FactorMomentum, reg.VersionHash,
		"dave", "重复审批", ev, nil, regAt(19))
	if !errors.Is(err, domain.ErrIllegalTransition) {
		t.Fatalf("过期状态必须按非法迁移拒绝，got %v", err)
	}
	if got := loadRegistration(t, store, reg.VersionHash); got.ApprovedBy != "carol" {
		t.Fatalf("被拒的重复审批不得改写批准人，got %q", got.ApprovedBy)
	}
	audit := auditsFor(t, store, reg.VersionHash)
	last := audit[len(audit)-1]
	if last.Action != domain.ActionTransitionRejected || last.Actor != "dave" {
		t.Fatalf("重复审批被拒也要留痕，got %+v", last)
	}
}

// ─── 库不可用：签核必须 fail-closed（不能在「没写进库」时报成功）──

func TestFactorSignOff_ClosedStoreFailsClosed(t *testing.T) {
	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		testenv.SkipNoDB(t)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := NewPostgresStoreConnected(ctx, dsn)
	if err != nil {
		t.Fatalf("[testdb] TEST_DATABASE_DSN 已设置但连不上（fail-loud）: %v", err)
	}
	store.Close()

	// 事务开不出来：必须报错，绝不能把「没落库」当成落库成功。
	if err := store.ApproveFactorRegistration(ctx, cdom.FactorMomentum, strings.Repeat("a", 64),
		"carol", "库已关闭", nil, nil, regAt(18)); err == nil {
		t.Fatal("库不可用时签核必须报错，不得静默成功")
	}
}

// ─── 未登记版本：签核必须有对象，不存在就报错（不 upsert、不留痕）──

func TestFactorSignOff_UnknownVersionFailsClosed(t *testing.T) {
	store := newFactorRegistrationTestStore(t)
	ctx := context.Background()

	err := store.MarkFactorRegistrationValidated(ctx, cdom.FactorMomentum,
		strings.Repeat("a", 64), "bob", "签核一个不在册的版本", nil, regAt(16))
	if err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("未登记版本必须明确报错，got %v", err)
	}
	audit, loadErr := store.LoadFactorRegistrationAudit(ctx)
	if loadErr != nil {
		t.Fatalf("load audit: %v", loadErr)
	}
	if len(audit) != 0 {
		t.Fatalf("对象都不存在时写不出有意义的审计，got %+v", audit)
	}
}

// ─── 行被绕过写入路径改坏：锁读时同样重新 derive 哈希，不符即拒 ───

func TestFactorSignOff_TamperedRowFailsClosed(t *testing.T) {
	store := newFactorRegistrationTestStore(t)
	ctx := context.Background()

	reg := signOffReg(domain.RegistrationScreened, "alice", 38, regAt(14))
	if err := store.SaveFactorRegistration(ctx, reg); err != nil {
		t.Fatalf("save: %v", err)
	}
	tampered := `{"name":"momentum","kernel":"formula","formula":"close / ts_delay(close, 7) - 1",` +
		`"caliber":"z_score","input_fields":["close"],"effective_from":"2026-10-14","lookahead":"trade_date","lookback":38}`
	if _, err := store.pool.Exec(ctx, `UPDATE factor_registrations SET definition = $1::jsonb WHERE factor_name = 'momentum'`, tampered); err != nil {
		t.Fatalf("tamper setup: %v", err)
	}
	err := store.MarkFactorRegistrationValidated(ctx, cdom.FactorMomentum, reg.VersionHash, "bob", "签核", nil, regAt(16))
	if err == nil || !strings.Contains(err.Error(), "does not match derived") {
		t.Fatalf("被改坏的行必须在锁读时拒载（fail-closed），got %v", err)
	}
}

// ─── 角色例外：有限期破例必须落库并写进审计（否则事后无法回答「凭什么」）──

func TestFactorSignOff_ExceptionApprovedPersistsAndAudits(t *testing.T) {
	store := newFactorRegistrationTestStore(t)
	ctx := context.Background()

	reg := signOffReg(domain.RegistrationValidated, "alice", 39, regAt(14))
	if err := store.SaveFactorRegistration(ctx, reg); err != nil {
		t.Fatalf("save: %v", err)
	}
	ev := signOffEvidenceFor(reg)
	ex := &domain.RoleException{Reason: "小团队无第三名审批人，限期破例", ExpiresAt: regAt(30)}
	if err := store.ApproveFactorRegistration(ctx, cdom.FactorMomentum, reg.VersionHash,
		"alice", "提出人自批（有限期例外）", ev, ex, regAt(18)); err != nil {
		t.Fatalf("有限期例外必须放行: %v", err)
	}

	got := loadRegistration(t, store, reg.VersionHash)
	if got.Status != domain.RegistrationApproved {
		t.Fatalf("status 必须是 approved，got %q", got.Status)
	}
	if got.ExceptionReason != ex.Reason || got.ExceptionExpiresAt == nil {
		t.Fatalf("例外必须随行落库：%+v", got)
	}
	audit := auditsFor(t, store, reg.VersionHash)
	last := audit[len(audit)-1]
	if !strings.Contains(last.Detail, "角色例外") || !strings.Contains(last.Detail, ex.Reason) {
		t.Fatalf("审计必须记下破例原因与到期，got %q", last.Detail)
	}
}
