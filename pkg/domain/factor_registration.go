package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// ─── D4 因子注册表治理细则：登记记录 + 四样 fail-closed ────────────────────
//
// D3 把因子定义从 Go 代码搬进库（「库里公式」），D4 定「进库之后的纪律」：
//
//   - 每条**登记**必须四样齐全——公式、哈希、登记人、生效日——缺一拒收
//     （fail-closed，见 FactorRegistration.Validate）；
//   - 回滚 = 新引用不再命中该版本，历史回测仍能引到老版本（可复现性红线，
//     解析语义见 `tellurion:pkg/data` 的 RegistrationBook）。
//
// 与 FactorDefinition 的分工：定义是「算什么」（内容），登记是「谁在什么
// 时候把它接进来的」（治理）。一条登记 = 一份**定义快照** + 登记人 ——
// 快照让「老版本可复现」自包含（不必依赖别处还留着旧定义对象）。

// RegistrationStatus 是因子版本在账本上的生命周期态（ADR-045 D2）。
//
// 六态迁移：draft → screened → validated → approved → production → retired。
// `rolled_back` 不是第七个「阶段」，而是账本上的回滚标记：任何**可解析**
// 状态（approved / production）都能被回滚，回滚后新引用不再命中。
//
// 旧的 `active`（登记即生效）已随 ADR-045 退役：登记只产出 draft，参与计算
// 必须有走完证据链的 approved/production（D3「未批准不参与计算」）。
type RegistrationStatus string

const (
	// RegistrationDraft：候选刚进账本，不参与任何回测/生产计算。
	RegistrationDraft RegistrationStatus = "draft"
	// RegistrationScreened：过了海选（沙箱 + 治理两件），只取得「可进精验」
	// 的资格，仍不参与计算（海选只有淘汰权，ADR-045 D8）。
	RegistrationScreened RegistrationStatus = "screened"
	// RegistrationValidated：精验通过（OOS/5+1 等验证结果已产出），待审批。
	RegistrationValidated RegistrationStatus = "validated"
	// RegistrationApproved：审批通过并带齐证据包（ADR-045 D5）。此后无需
	// 发版即可被回测/生产按名解析到。
	RegistrationApproved RegistrationStatus = "approved"
	// RegistrationProduction：已上线（回填/调度完成）。与 approved 同为可解析态。
	RegistrationProduction RegistrationStatus = "production"
	// RegistrationRetired：退役。新引用不再命中；历史钉住引用仍可解析。
	RegistrationRetired RegistrationStatus = "retired"
	// RegistrationRolledBack：已回滚。新引用不再命中该版本；**历史引用**
	// （按版本哈希锁定）仍能引到——回滚不破坏历史回测复现。
	RegistrationRolledBack RegistrationStatus = "rolled_back"
)

// lifecycleOrder 是六态的推进序（rolled_back 不在其中，它是回滚标记）。
var lifecycleOrder = []RegistrationStatus{
	RegistrationDraft,
	RegistrationScreened,
	RegistrationValidated,
	RegistrationApproved,
	RegistrationProduction,
	RegistrationRetired,
}

// LifecycleStates 返回六态迁移序（不含 rolled_back 回滚标记）。
func LifecycleStates() []RegistrationStatus {
	out := make([]RegistrationStatus, len(lifecycleOrder))
	copy(out, lifecycleOrder)
	return out
}

// Valid reports whether the status is one of the declared kinds.
// An unknown status fails closed rather than defaulting to anything.
func (s RegistrationStatus) Valid() bool {
	switch s {
	case RegistrationDraft, RegistrationScreened, RegistrationValidated,
		RegistrationApproved, RegistrationProduction, RegistrationRetired,
		RegistrationRolledBack:
		return true
	default:
		return false
	}
}

// Resolvable 报告该状态的版本能否被「新引用」解析到（ADR-045 D3）。
//
// 只有 approved / production 可解析：draft / screened / validated 是「还没
// 走完证据链」，retired / rolled_back 是「不再对外」。一个状态在任一时刻只有
// 一个值，因此「能不能参与计算」只有这一处判定，不在调用方各写一份。
func (s RegistrationStatus) Resolvable() bool {
	return s == RegistrationApproved || s == RegistrationProduction
}

// lifecycleEdges 是六态迁移的**唯一**允许边表（进程内账本与库写路径共用）。
//
// 只允许沿链前进（draft→screened→validated→approved→production→retired），
// 外加 approved/production 可提前 retired（批了但没上线的版本可以退役）。
// 跳步（draft→approved）被拒绝：审批不能绕过海选与精验——「海选直接转正」
// 正是 V-11 要堵的那条路。rolled_back 是回滚标记，不走本表（见 Rollback）。
var lifecycleEdges = map[RegistrationStatus][]RegistrationStatus{
	RegistrationDraft:      {RegistrationScreened},
	RegistrationScreened:   {RegistrationValidated},
	RegistrationValidated:  {RegistrationApproved},
	RegistrationApproved:   {RegistrationProduction, RegistrationRetired},
	RegistrationProduction: {RegistrationRetired},
	RegistrationRetired:    nil,
}

// CanTransition 报告 from → to 是否是一条允许的生命周期迁移。
func CanTransition(from, to RegistrationStatus) bool {
	for _, allowed := range lifecycleEdges[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// FactorRegistration 是一条登记记录。
//
// 四样（登记生效的充分必要条件）在本类型的落法：
//
//   - 公式：Definition 携带内核体（leaf/formula 的 Formula、code 的 CodeRef），
//     由 Definition.Validate() 逐型校验；pending 态无内核体，不得登记为生效；
//   - 哈希：VersionHash 是登记时记录的版本指纹，必须等于 Definition.VersionHash()
//     （与 D3 同一算法：canonical JSON 的 SHA-256）；
//   - 登记人：Registrar 非空（纯空白不算）；
//   - 生效日：Definition.EffectiveFrom（YYYY-MM-DD，字符串契约）。
type FactorRegistration struct {
	// Definition 是登记时的定义快照。改公式必须新登记一份（新哈希），
	// 老快照原样留存——这正是「回滚后老版本仍可复现」的载体。
	Definition FactorDefinition `json:"definition"`

	// VersionHash 是登记的版本指纹（四样之「哈希」）。它是**记录**而非
	// 权威——写入/加载都以 Definition.VersionHash() 为准重新 derive 比对，
	// 不符即拒收（与 D3 的 factor_definitions.version_hash 同款纪律）。
	VersionHash string `json:"version_hash"`

	// Registrar 是登记人（四样之「登记人」）：谁把这一版定义接进来的。
	Registrar string `json:"registrar"`

	// 提出 / 验证 / 批准三角色（ADR-045 D6 治理角色分离）。
	//
	// 三个角色必须是三个不同的人：同一个人既当提出人又当批准人，等于自己
	// 给自己发许可证。确有例外时（小团队/紧急），必须显式登记**有限期**的
	// 破例（ExceptionExpiresAt + 原因），到期即失效——不允许无限期例外。
	ProposedBy  string `json:"proposed_by"`
	ValidatedBy string `json:"validated_by,omitempty"`
	ApprovedBy  string `json:"approved_by,omitempty"`

	// 角色例外：同人兼任的显式登记（原因 + 到期时刻）。
	ExceptionExpiresAt *time.Time `json:"exception_expires_at,omitempty"`
	ExceptionReason    string     `json:"exception_reason,omitempty"`

	// Evidence 是 approved 迁移必须携带的证据包（ADR-045 D5）。
	//
	// 账本只存**引用与哈希**，报告正文落 orchestration 的证据坐标（core 不
	// 搬存量报告）；定义/表达式 hash 必须等于本登记的版本哈希——证据包只能
	// 证明「这一版」，拿旧版的报告给新版背书在批准入口就被拒。
	Evidence *FactorPromotionEvidence `json:"promotion_evidence,omitempty"`

	// RunIdentity 是这一版绑定的 run 身份（run_spec_hash / dataset_snapshot_hash /
	// data_version / seed / 比较窗口），见 factor_run_identity.go。
	//
	// nil = 这一版**没有**绑定 run（例如只在进程内做公式闸门的草稿）：读面据
	// 此如实报 `strategy_identity` 缺席。非 nil 必须处处填满 —— 「登记了但字段
	// 空」不是身份，是缺了长得像有。
	RunIdentity *FactorRunIdentity `json:"run_identity,omitempty"`

	Status       RegistrationStatus `json:"status"`
	RegisteredAt time.Time          `json:"registered_at"`

	// 回滚留痕（谁/何时/为什么）：三条只在 Status=rolled_back 时有值。
	RolledBackAt   *time.Time `json:"rolled_back_at,omitempty"`
	RolledBackBy   string     `json:"rolled_back_by,omitempty"`
	RollbackReason string     `json:"rollback_reason,omitempty"`
}

// Validate 对登记做四样齐全校验（fail-closed）。
//
// 缺任一样即返回带「four-required」点名的错误——调用方（存储写入路径、
// 治理解析层）据此拒收，不允许「差不多的登记」进库。
func (r FactorRegistration) Validate() error {
	// 公式（四样之一）：定义结构自洽 + 内核体存在。
	if err := r.Definition.Validate(); err != nil {
		return fmt.Errorf("registration %q: definition invalid: %w", r.Definition.Name, err)
	}
	if r.Definition.Kernel == KernelPending {
		return fmt.Errorf("registration %q: pending kernel carries no formula/code_ref; not registrable as effective (four-required: formula)", r.Definition.Name)
	}

	// 哈希（四样之二）：非空且与内容派生值一致。
	derived := r.Definition.VersionHash()
	if r.VersionHash == "" {
		return fmt.Errorf("registration %q: version_hash missing (four-required: hash)", r.Definition.Name)
	}
	if r.VersionHash != derived {
		return fmt.Errorf("registration %q: version_hash %s does not match derived %s (four-required: hash)", r.Definition.Name, r.VersionHash, derived)
	}

	// 登记人（四样之三）：非空（纯空白不算）。
	if strings.TrimSpace(r.Registrar) == "" {
		return fmt.Errorf("registration %q: registrar missing (four-required: registrar)", r.Definition.Name)
	}

	// 治理角色（ADR-045 D6）：提出人必填；三角色同人只在有**有限期**例外时放行。
	if strings.TrimSpace(r.ProposedBy) == "" {
		return fmt.Errorf("registration %q: proposed_by missing (governance roles require 'who proposed')", r.Definition.Name)
	}
	if conflicting := r.roleConflict(); conflicting != "" {
		if !r.hasValidException() {
			return fmt.Errorf("registration %q: role separation violated (%s) —— 同人兼任必须登记有限期例外（exception_expires_at + 原因）", r.Definition.Name, conflicting)
		}
	}

	// 证据包（ADR-045 D5）：approved 必须带证据；历史 production 行
	// （映射自旧 active）允许缺——那是升级前的既成事实，不伪造证据。
	if r.Status == RegistrationApproved && r.Evidence == nil {
		return fmt.Errorf("registration %q: approved without promotion evidence（证据缺失不得折算为通过）", r.Definition.Name)
	}
	if r.Evidence != nil {
		if err := r.Evidence.Validate(); err != nil {
			return fmt.Errorf("registration %q: %w", r.Definition.Name, err)
		}
		if r.Evidence.DefinitionHash != r.VersionHash {
			return fmt.Errorf("registration %q: promotion evidence was produced for definition %s, not this version %s",
				r.Definition.Name, r.Evidence.DefinitionHash, r.VersionHash)
		}
	}

	// run 身份（可选但全有全无）：给了就必须处处填满，缺项拒收。
	if r.RunIdentity != nil {
		if err := r.RunIdentity.Validate(); err != nil {
			return fmt.Errorf("registration %q: %w", r.Definition.Name, err)
		}
	}

	// 生效日（四样之四）：Definition.Validate 已校验格式与非空
	// （"effective_from must be YYYY-MM-DD"），此处不再重复解析。

	// 状态：只认六态 + rolled_back；未知状态 fail-closed。
	if !r.Status.Valid() {
		return fmt.Errorf("registration %q: unknown status %q", r.Definition.Name, r.Status)
	}
	// 回滚留痕与状态一致：rolled_back 必须带「谁/何时」，其余状态不得带。
	if r.Status == RegistrationRolledBack {
		if r.RolledBackAt == nil || strings.TrimSpace(r.RolledBackBy) == "" {
			return fmt.Errorf("registration %q: rolled_back requires rolled_back_at and rolled_back_by (audit trail requires 'who/when')", r.Definition.Name)
		}
	} else if r.RolledBackAt != nil || r.RolledBackBy != "" || r.RollbackReason != "" {
		return fmt.Errorf("registration %q: rollback trail present on status %q (rollback is a ledger operation, not a text field)", r.Definition.Name, r.Status)
	}
	return nil
}

// FactorPromotionEvidence 是因子转正的证据包（ADR-045 D5）。
//
// 六项齐全才叫「有证据」：精验报告、5+1 验证、样本外指标、数据快照身份、
// 定义/表达式 hash、审批人（审批人记在 ApprovalRoles 上，不重复）。前四项
// 都是**坐标**（orchestration 证据引用），core 只持有引用——报告正文不进
// 账本，账本只回答「凭哪份证据、哪一版、在哪个快照上」。
type FactorPromotionEvidence struct {
	// RefinementReportRef 是精验报告的证据坐标（orchestration）。
	RefinementReportRef string `json:"refinement_report_ref"`
	// FivePlusOneRef 是 5+1 验证结果的证据坐标。
	FivePlusOneRef string `json:"five_plus_one_ref"`
	// OOSReportRef 是样本外指标的证据坐标。
	OOSReportRef string `json:"oos_report_ref"`
	// SnapshotHash 是数据快照身份（dataset_snapshot_hash）。
	SnapshotHash string `json:"snapshot_hash"`
	// DefinitionHash 是定义/表达式 hash，必须等于登记的版本哈希。
	DefinitionHash string `json:"definition_hash"`
}

// Validate 校验证据包六项齐全（fail-closed）：任何一项缺失都不得折算为通过。
func (e FactorPromotionEvidence) Validate() error {
	for name, value := range map[string]string{
		"refinement_report_ref": e.RefinementReportRef,
		"five_plus_one_ref":     e.FivePlusOneRef,
		"oos_report_ref":        e.OOSReportRef,
		"snapshot_hash":         e.SnapshotHash,
		"definition_hash":       e.DefinitionHash,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("promotion evidence: %s missing（缺任一项都不得 approved）", name)
		}
	}
	if len(e.DefinitionHash) != 64 {
		return fmt.Errorf("promotion evidence: definition_hash must be a 64-char sha-256 hex, got %d chars", len(e.DefinitionHash))
	}
	return nil
}

// Hash 返回证据包的引用指纹（由引用内容派生，不接受调用方自报）。
//
// 账本存这个哈希就够回答「批准的到底是哪一份证据」；正文改动会改哈希，
// 事后核对只要重算一次。
func (e FactorPromotionEvidence) Hash() string {
	canonical := strings.Join([]string{
		"factor-promotion-evidence",
		e.RefinementReportRef,
		e.FivePlusOneRef,
		e.OOSReportRef,
		e.SnapshotHash,
		e.DefinitionHash,
	}, "\x00")
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// roleConflict 返回第一处「同一个人占两个治理角色」的描述；无冲突返回空串。
func (r FactorRegistration) roleConflict() string {
	conflict := func(a, b string) bool {
		return strings.TrimSpace(a) != "" && strings.TrimSpace(a) == strings.TrimSpace(b)
	}
	switch {
	case conflict(r.ProposedBy, r.ValidatedBy):
		return fmt.Sprintf("proposed_by=%s 同时是 validated_by", r.ProposedBy)
	case conflict(r.ProposedBy, r.ApprovedBy):
		return fmt.Sprintf("proposed_by=%s 同时是 approved_by", r.ProposedBy)
	case conflict(r.ValidatedBy, r.ApprovedBy):
		return fmt.Sprintf("validated_by=%s 同时是 approved_by", r.ValidatedBy)
	}
	return ""
}

// hasValidException 报告角色例外是否登记齐全（到期时刻 + 原因）。
func (r FactorRegistration) hasValidException() bool {
	return r.ExceptionExpiresAt != nil && strings.TrimSpace(r.ExceptionReason) != ""
}

// ─── 审计留痕（谁 / 何时 / 改了什么 / 为什么） ────────────────────────────

// RegistrationAction 是审计条目记录的动作。
type RegistrationAction string

const (
	// ActionRegister：登记（把一版定义接进库，产出 draft）。
	ActionRegister RegistrationAction = "register"
	// ActionRollback：回滚（让新引用不再命中该版本）。
	ActionRollback RegistrationAction = "rollback"
	// ActionTransition：生命周期迁移（六态推进，谁/何时/为什么/依据哪份证据）。
	ActionTransition RegistrationAction = "transition"
	// ActionTransitionRejected：非法迁移被拒绝也要留痕——「试过但被挡」同样是
	// 审计信息（哪一种越权/跳步发生过，事后能数得出来）。
	ActionTransitionRejected RegistrationAction = "transition_rejected"
)

// RegistrationAuditEntry 是一条审计留痕。
//
// 「谁」= Actor，「何时」= At，「改了什么」= VersionHash（版本指纹即内容
// 指纹）+ Detail，「为什么」= Reason。
type RegistrationAuditEntry struct {
	Name        cdom.FactorType    `json:"factor_name"`
	VersionHash string             `json:"version_hash"`
	Action      RegistrationAction `json:"action"`
	Actor       string             `json:"actor"`
	Reason      string             `json:"reason"`
	Detail      string             `json:"detail,omitempty"`
	At          time.Time          `json:"at"`
}
