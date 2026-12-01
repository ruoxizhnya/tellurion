package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ─── 治理签核判定（I-V13.P6 / ADR-045 D6，证据包见 D5）──────────────────
//
// validated / approved 不是「普通迁移」：它们代表有人以个人名义为这一版背书。
// 判定有四条硬规则——提出/验证/批准三角色不得同人（破例必须有限期）、证据包
// 五项齐全、证据的 definition_hash 必须等于本版版本哈希、签核必须记「谁」。
//
// 为什么判定住这里而不是只住在 pkg/mining：同一套规则要同时服务**进程内账本**
// （pkg/mining.RegistrationBook，重启前的投影）与**库写路径**
// （pkg/storage，持久化真相）。两处各写一份，就会出现「内存里批得过、库里批
// 不过」这类靠运行环境才能发现的分裂——与 CanTransition 的边表住本包同理
// （见 factor_registration.go 的 lifecycleEdges 注释）。
//
// 纯函数：入参登记记录按值传入、按值返回，不碰存储也不写审计。审计（谁/何时/
// 为什么）由调用方在各自的事务/锁内落：库路径同一事务写 factor_registration_audit，
// 账本路径写进程内 audit 流。

// ErrIllegalTransition 是非法迁移的哨兵：跳过中间态、倒退、从终态再出发
// 一律拒绝（fail-closed），且拒绝本身也要留痕。
var ErrIllegalTransition = errors.New("factor lifecycle: illegal transition")

// ErrRoleSeparation 是治理角色冲突的哨兵：同一个人不得同时占提出/验证/批准
// 中的两个角色——除非带一份**有限期**的显式例外（ADR-045 D6）。
var ErrRoleSeparation = errors.New("factor lifecycle: governance role separation violated")

// ErrMissingEvidence 是证据包缺失/不匹配的哨兵（ADR-045 D5）。
var ErrMissingEvidence = errors.New("factor lifecycle: promotion evidence missing or mismatched")

// RoleException 是同人兼任的显式破例：原因 + 到期时刻。
//
// 破例必须有限期：到期即失效，下一次迁移一律重判。不允许「先例已经破了」
// 这种无限期借口——否则角色分离会在第一次例外之后永久失效。
type RoleException struct {
	Reason    string
	ExpiresAt time.Time
}

// Validate 校验例外本身可用（原因非空 + 尚未到期）。
func (e RoleException) Validate(at time.Time) error {
	if strings.TrimSpace(e.Reason) == "" {
		return fmt.Errorf("%w: 例外必须写明原因", ErrRoleSeparation)
	}
	if !e.ExpiresAt.After(at) {
		return fmt.Errorf("%w: 例外已于 %s 到期（破例有限期，到期即失效）", ErrRoleSeparation, e.ExpiresAt.Format(time.RFC3339))
	}
	return nil
}

// SignOffOutcome 是一次签核的判定结果。
type SignOffOutcome struct {
	// Registration 是签核后的登记记录（角色/例外/证据/状态已落到对应字段）。
	Registration FactorRegistration
	// From 是签核前的生命周期态（调用方写审计要回答「从哪一步走到哪一步」）。
	From RegistrationStatus
	// ExceptionApplied 表示本次签核走了角色例外（调用方写审计要记破例原因与到期）。
	ExceptionApplied bool
}

// SignOff 计算一次治理签核后的登记记录（to 只能是 validated / approved）。
//
// 判定顺序即纪律：先确认目标态属于签核（不做普通迁移），再确认签核人非空，
// 再确认状态边合法，再验证据包，最后判角色冲突。任一不满足按值返回零结果与
// 带哨兵的错误——调用方据此拒收并留痕，不得「差不多」放行。
func SignOff(reg FactorRegistration, to RegistrationStatus, actor string, evidence *FactorPromotionEvidence, exception *RoleException, at time.Time) (SignOffOutcome, error) {
	name, versionHash := reg.Definition.Name, reg.VersionHash
	if to != RegistrationValidated && to != RegistrationApproved {
		return SignOffOutcome{}, fmt.Errorf("%w: factor %q version %s: 签核入口只推进到 validated / approved（got %q）",
			ErrIllegalTransition, name, versionHash, to)
	}
	if strings.TrimSpace(actor) == "" {
		return SignOffOutcome{}, fmt.Errorf("%w: factor %q version %s → %q: actor missing（签核必须记「谁」）",
			ErrRoleSeparation, name, versionHash, to)
	}
	from := reg.Status
	if !CanTransition(from, to) {
		return SignOffOutcome{}, fmt.Errorf("%w: factor %q version %s: %s → %s 不是允许的迁移",
			ErrIllegalTransition, name, versionHash, from, to)
	}

	// 证据包：只有 approved 需要，且是硬前置（缺了不放行、不「差不多」）。
	if to == RegistrationApproved {
		if evidence == nil {
			return SignOffOutcome{}, fmt.Errorf("%w: factor %q version %s: 证据包缺失（精验报告/5+1/OOS/快照身份/定义 hash 五项齐全才能 approved）",
				ErrMissingEvidence, name, versionHash)
		}
		if err := evidence.Validate(); err != nil {
			return SignOffOutcome{}, fmt.Errorf("factor %q version %s: %w", name, versionHash, err)
		}
		if evidence.DefinitionHash != versionHash {
			return SignOffOutcome{}, fmt.Errorf("%w: factor %q version %s: 证据包指向定义 %s（拿别的版本给这一版背书）",
				ErrMissingEvidence, name, versionHash, evidence.DefinitionHash)
		}
	}

	// 角色冲突：新签核人与已有角色同人 → 必须有限期例外。
	conflict := ""
	switch to {
	case RegistrationValidated:
		if actor == reg.ProposedBy {
			conflict = fmt.Sprintf("validated_by=%s 同时是 proposed_by", actor)
		}
	case RegistrationApproved:
		if actor == reg.ProposedBy {
			conflict = fmt.Sprintf("approved_by=%s 同时是 proposed_by", actor)
		} else if actor == reg.ValidatedBy {
			conflict = fmt.Sprintf("approved_by=%s 同时是 validated_by", actor)
		}
	}
	exceptionApplied := false
	if conflict != "" {
		if exception == nil {
			return SignOffOutcome{}, fmt.Errorf("%w: factor %q version %s: %s（同人兼任必须登记有限期例外）",
				ErrRoleSeparation, name, versionHash, conflict)
		}
		if err := exception.Validate(at); err != nil {
			return SignOffOutcome{}, fmt.Errorf("factor %q version %s: %w（%s）", name, versionHash, err, conflict)
		}
		expires := exception.ExpiresAt
		reg.ExceptionExpiresAt = &expires
		reg.ExceptionReason = exception.Reason
		exceptionApplied = true
	}

	switch to {
	case RegistrationValidated:
		reg.ValidatedBy = actor
	case RegistrationApproved:
		reg.ApprovedBy = actor
		reg.Evidence = evidence
	}
	reg.Status = to
	return SignOffOutcome{Registration: reg, From: from, ExceptionApplied: exceptionApplied}, nil
}
