package decision

// V-01.P1（E-V01-1）：决策记录。
//
// 设计 §1 V-01 的落点：`pkg/decision/model.go`（`DecisionRecord` +
// `InfoSetHash`）。一条决策记录必须回答五件事：
//
//	谁（Actor）· 何时（CreatedAt / AsOf）· 基于什么输入（InputSummary）·
//	依据什么证据（EvidenceRefs）· 结论是什么（Hypothesis / ParamPackage /
//	EffectiveParams / State）
//
// 其中 `InputSummary.InfoSetHash` 是**不可省**的一项：它锁定「决策当时能看到
// 什么信息集」。没有它，同一份参数在不同时点重跑会得到不同结论，而复盘时
// 无法判断差异来自「数据变了」还是「代码变了」——这就是决策不可证的根源。
//
// 校验放在构造入口（`NewDecisionRecord`）而不是散在调用方：记录一旦落账就
// 不能再改，所以「不合法」必须挡在写入之前。

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// ErrDecisionInvalid 是决策记录不合法（缺项 / 越界 / 形状不符）的统一哨兵。
var ErrDecisionInvalid = errors.New("decision: 决策记录不合法")

// DecisionState 是决策记录的显式状态集。
type DecisionState string

const (
	// DecisionStateProposed 已提出，尚未批准。
	DecisionStateProposed DecisionState = "proposed"
	// DecisionStateApproved 已批准，等待执行面生成订单。
	DecisionStateApproved DecisionState = "approved"
	// DecisionStateExecuted 已被执行面消费（订单已生成）。
	DecisionStateExecuted DecisionState = "executed"
	// DecisionStateRejected 已被否决。
	DecisionStateRejected DecisionState = "rejected"
	// DecisionStateAbandoned 已放弃（过期 / 环境变化）。
	DecisionStateAbandoned DecisionState = "abandoned"
)

var knownDecisionStates = []DecisionState{
	DecisionStateProposed, DecisionStateApproved, DecisionStateExecuted,
	DecisionStateRejected, DecisionStateAbandoned,
}

// Valid 报告决策状态是否在词表内。
func (s DecisionState) Valid() bool {
	for _, known := range knownDecisionStates {
		if s == known {
			return true
		}
	}
	return false
}

// String 让 DecisionState 可直接进日志/错误信息。
func (s DecisionState) String() string { return string(s) }

// InputSummary 是「这次决策基于什么输入」的身份摘要。
type InputSummary struct {
	// DatasetSnapshotHash 是数据集快照身份（必填）。
	DatasetSnapshotHash string `json:"dataset_snapshot_hash"`
	// FactorSetHash 是因子集合身份（可为空：纯规则策略没有因子集）。
	FactorSetHash string `json:"factor_set_hash,omitempty"`
	// InfoSetHash 是信息集身份（必填：锁定「当时能看到什么」）。
	InfoSetHash string `json:"info_set_hash"`
}

// Validate 校验输入摘要：数据集与信息集身份都必须是 64 位小写 hex。
func (s InputSummary) Validate() error {
	if s.DatasetSnapshotHash == "" {
		return fmt.Errorf("%w: 缺少 dataset_snapshot_hash（输入摘要必须有数据集身份）", ErrDecisionInvalid)
	}
	if !isLowerHex64(s.DatasetSnapshotHash) {
		return fmt.Errorf("%w: dataset_snapshot_hash 不是 64 位小写 hex", ErrDecisionInvalid)
	}
	if s.InfoSetHash == "" {
		return fmt.Errorf("%w: 缺少 info_set_hash（没有信息集身份，决策不可复现）", ErrDecisionInvalid)
	}
	if !isLowerHex64(s.InfoSetHash) {
		return fmt.Errorf("%w: info_set_hash 不是 64 位小写 hex", ErrDecisionInvalid)
	}
	if s.FactorSetHash != "" && !isLowerHex64(s.FactorSetHash) {
		return fmt.Errorf("%w: factor_set_hash 不是 64 位小写 hex", ErrDecisionInvalid)
	}
	return nil
}

// DecisionRecord 是一条决策的不可变记录（落账后只能追加新记录，不改旧记录）。
type DecisionRecord struct {
	// ID 是决策身份（32 位小写 hex，见 NewDecisionID）。
	ID string `json:"id"`
	// CreatedAt 是记录生成时间。
	CreatedAt time.Time `json:"created_at"`
	// AsOf 是决策时点（信息截止时刻；CreatedAt 不得早于它）。
	AsOf time.Time `json:"as_of"`
	// Actor 是决策者（人 / 服务 / agent）。
	Actor string `json:"actor"`
	// Input 是输入摘要。
	Input InputSummary `json:"input"`
	// Hypothesis 是本次决策的假设（人读）。
	Hypothesis string `json:"hypothesis"`
	// Rationale 是可选推理说明。
	Rationale string `json:"rationale,omitempty"`
	// ParamPackage 是版本化参数包引用。
	ParamPackage cdom.ParamPackageRef `json:"param_package"`
	// EffectiveParams 是本次生效的参数（只允许标量，与 strategy_params 同纪律）。
	EffectiveParams map[string]any `json:"effective_params"`
	// EvidenceRefs 是支撑本次决策的证据坐标（至少一条）。
	EvidenceRefs []cdom.EvidenceRef `json:"evidence_refs"`
	// State 是决策状态。
	State DecisionState `json:"state"`
}

// NewDecisionRecord 校验并返回一条可落账的决策记录。
func NewDecisionRecord(rec DecisionRecord) (DecisionRecord, error) {
	if err := rec.Validate(); err != nil {
		return DecisionRecord{}, err
	}
	return rec.Clone(), nil
}

// Validate 校验决策记录的全部必填项与取值域。
func (r DecisionRecord) Validate() error {
	if strings.TrimSpace(r.ID) == "" {
		return fmt.Errorf("%w: 缺少 id", ErrDecisionInvalid)
	}
	if len(r.ID) > 64 {
		return fmt.Errorf("%w: id 超过 64 字符（无法入账）", ErrDecisionInvalid)
	}
	if r.CreatedAt.IsZero() {
		return fmt.Errorf("%w: 缺少 created_at", ErrDecisionInvalid)
	}
	if r.AsOf.IsZero() {
		return fmt.Errorf("%w: 缺少 as_of（决策时点）", ErrDecisionInvalid)
	}
	if r.CreatedAt.Before(r.AsOf) {
		return fmt.Errorf("%w: created_at(%s) 早于 as_of(%s)：决策不可能早于它的信息截止时刻",
			ErrDecisionInvalid,
			r.CreatedAt.UTC().Format(time.RFC3339Nano),
			r.AsOf.UTC().Format(time.RFC3339Nano))
	}
	if strings.TrimSpace(r.Actor) == "" {
		return fmt.Errorf("%w: 缺少 actor（谁做的决策必须可查）", ErrDecisionInvalid)
	}
	if err := r.Input.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(r.Hypothesis) == "" {
		return fmt.Errorf("%w: 缺少 hypothesis（没有假设的决策不是决策）", ErrDecisionInvalid)
	}
	if strings.TrimSpace(r.ParamPackage.ID) == "" {
		return fmt.Errorf("%w: 缺少 param_package.id", ErrDecisionInvalid)
	}
	if r.ParamPackage.VersionHash == "" {
		return fmt.Errorf("%w: 缺少 param_package.version_hash（无版本 = 不可复现）", ErrDecisionInvalid)
	}
	for key, value := range r.EffectiveParams {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("%w: effective_params 含空键", ErrDecisionInvalid)
		}
		if value == nil {
			continue
		}
		switch value.(type) {
		case bool, string, int, int32, int64, float32, float64:
			// 标量：允许。
		default:
			return fmt.Errorf("%w: effective_params[%q] 是 %T（只允许标量，嵌套结构会成为载荷通道）",
				ErrDecisionInvalid, key, value)
		}
	}
	if len(r.EvidenceRefs) == 0 {
		return fmt.Errorf("%w: 缺少 evidence_refs（无证据的决策不可执行）", ErrDecisionInvalid)
	}
	for i, ref := range r.EvidenceRefs {
		if err := ref.Validate(); err != nil {
			return fmt.Errorf("%w: evidence_refs[%d]: %v", ErrDecisionInvalid, i, err)
		}
	}
	if !r.State.Valid() {
		return fmt.Errorf("%w: 决策状态 %q 不在词表内", ErrDecisionInvalid, r.State)
	}
	return nil
}

// Clone 深拷贝记录（map / slice 必须复制：账本里存的是历史，不能被调用方改）。
func (r DecisionRecord) Clone() DecisionRecord {
	if r.EffectiveParams != nil {
		params := make(map[string]any, len(r.EffectiveParams))
		for k, v := range r.EffectiveParams {
			params[k] = v
		}
		r.EffectiveParams = params
	}
	if r.EvidenceRefs != nil {
		refs := make([]cdom.EvidenceRef, len(r.EvidenceRefs))
		copy(refs, r.EvidenceRefs)
		r.EvidenceRefs = refs
	}
	return r
}

// NewDecisionID 生成决策身份：16 字节密码学随机数的 32 位小写 hex。
func NewDecisionID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("decision: 生成决策 id 失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// RecordFromIntent 把「假设 → 意图」的成果落到决策记录上：
// 假设 / 参数包 / 证据一律取自**已校验的意图**，不接受调用方各写一份。
func RecordFromIntent(intent Intent, rec DecisionRecord) (DecisionRecord, error) {
	env := intent.Envelope()
	rec.Hypothesis = env.Hypothesis
	rec.Rationale = env.Rationale
	rec.ParamPackage = env.ParamPackage
	rec.EvidenceRefs = append([]cdom.EvidenceRef(nil), env.EvidenceRefs...)
	return NewDecisionRecord(rec)
}

// isLowerHex64 报告 s 是否为 64 位小写 hex（内容寻址 hash 的形状）。
func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}
