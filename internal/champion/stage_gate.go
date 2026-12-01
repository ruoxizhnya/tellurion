package champion

// I-V43.P1 core 腿：策略制品的**晋级/回退阶段闸门**。
//
// 为什么需要这一层：strategy 仓的 V-43（分级准入）把「谁能上线、谁能回退」
// 挂在 core 的阶段判定上，但 core 之前只有身份（`champion.go` 的七项），
// 没有阶段与阶段之间的准入规则 —— 于是两个仓各自解释「什么算晋级」，第二份
// 真相就是这么长出来的。
//
// 四条纪律写进代码：
//
//  1. **不重算任何指标**。闸门只消费账本与登记面里**已经判定过**的结论
//     （身份、影子/基线对照、OOS 结论）；指标值、阈值、显著性都归判定的
//     上游。重算等于允许「换一套算法把同一条证据算成通过」。
//  2. **一张阶段表，晋级与回退同源**。阶段序只从 `stageLadder` 取相邻关系，
//     晋级只能「下一级」，回退也只能「上一级」—— 所以
//     `production → draft` 在结构上不可能发生（必须经过 shadow）。
//  3. **缺证据 = 拒绝**，并把缺的名字逐项点名；不存在「默认允许」。
//  4. **版本必须对得上**：身份、影子对照的候选、OOS 结论三处 `version_hash`
//     不一致即拒绝 —— 版本不符的证据不是这条身份的（拿别人的报告给自己
//     晋级，是最容易混过去的伪造）。
//
// 本文件是纯判定（无 IO、无状态）：证据坐标由调用方从账本/登记面读出后传入，
// 闸门只回答「这条迁移允不允许、缺什么」。写入审计、更新状态都不在这里。

import (
	"fmt"
	"strings"
)

// Stage 是策略制品的阶段。
type Stage string

const (
	// StageDraft 是登记但未验证的阶段（最低级，不可再回退）。
	StageDraft Stage = "draft"
	// StageShadow 是影子运行阶段（有样本外影子/基线对照证据才可进入）。
	StageShadow Stage = "shadow"
	// StageProduction 是生产阶段（影子对照 + OOS 结论 + 可复现身份齐备才可进入）。
	StageProduction Stage = "production"
)

// stageLadder 是**唯一**的阶段序。晋级与回退都从这张表取相邻关系，
// 不允许任何调用方自带一套顺序（自带顺序 = 自带跳级豁免）。
var stageLadder = []Stage{StageDraft, StageShadow, StageProduction}

// stageRank 返回阶段在阶梯上的位置；不在词表内返回 -1。
func stageRank(stage Stage) int {
	for i, candidate := range stageLadder {
		if candidate == stage {
			return i
		}
	}
	return -1
}

// nextStage 返回阶梯上相对 delta 的相邻阶段（越界返回空串）。
func nextStage(stage Stage, delta int) Stage {
	rank := stageRank(stage)
	if rank < 0 {
		return ""
	}
	target := rank + delta
	if target < 0 || target >= len(stageLadder) {
		return ""
	}
	return stageLadder[target]
}

// EvidenceKind 是准入证据的种类（点名「缺什么」时用同一套词）。
type EvidenceKind string

const (
	// EvidenceIdentity 是策略身份（`champion.Identity` 七项 + 与对象一致）。
	EvidenceIdentity EvidenceKind = "strategy_identity"
	// EvidenceShadow 是影子/基线对照（样本外、已做完、指标全部达标）。
	EvidenceShadow EvidenceKind = "shadow_comparison"
	// EvidenceOOS 是样本外结论（已评估、通过、口径为样本外）。
	EvidenceOOS EvidenceKind = "oos_conclusion"
	// EvidenceReproducibility 是可复现身份（run_spec / dataset_snapshot / data_version）。
	EvidenceReproducibility EvidenceKind = "reproducibility"
	// EvidenceDemotion 是回退记录（人、原因、证据坐标）——回退也要有据可查。
	EvidenceDemotion EvidenceKind = "demotion_record"
	// EvidenceV1Elements 是 V1 五要素的验收证据（I-V43.P1 的「五要素逐项」）。
	EvidenceV1Elements EvidenceKind = "v1_elements"
)

// V1Elements 是 V1 五要素的验收证据坐标（设计 §2.3 时间线表）。
//
// 五要素是 **V1 的系统级验收**：文件湖、宽表、事件引擎、风控防火墙、OOS+身份。
// 闸门不判断这些证据本身是否充分（那是 E-V44-1/2/3 的判定），只要求它们在场且
// 逐项可点名 —— 缺任何一项，V1 就不成立，制品不得进入 production。
type V1Elements struct {
	// FileLake 是文件湖的证据坐标（Parquet 往返 + 身份，I-V44.P1 / E-V44-1）。
	FileLake string
	// WideTable 是宽表的证据坐标（hypertable 扩展校验 + EXPLAIN，I-V44.P2 / E-V44-1）。
	WideTable string
	// EventEngine 是事件引擎的证据坐标（K1 两次 run 逐位一致，I-V44.P3 / E-V44-1）。
	EventEngine string
	// RiskFirewall 是风控防火墙的证据坐标（四闸门可失败用例，I-V44.P4 / E-V44-1）。
	RiskFirewall string
	// OOSAndIdentity 是 OOS + 身份的证据坐标（报告 + 门禁 + 冻结，I-V44.P5/P6 / E-V44-2/3）。
	OOSAndIdentity string
}

// 影子/OOS 对照的比较口径词表（与 strategy 的 ShadowBasis 同一口径）。
const (
	// ShadowBasisOutOfSample 是唯一可用于晋级的比较口径。
	ShadowBasisOutOfSample = "out_of_sample"
	// ShadowBasisInSample 是样本内比较：出现即拒绝晋级。
	ShadowBasisInSample = "in_sample"
)

// ShadowComparison 是影子/基线对照的**引用 + 已判定结论**。
//
// 它不携带指标值本身（那会把账本变成第二份指标库），只带「几条指标、几条
// 未达标」与报告坐标；闸门不重算、不定义阈值。
type ShadowComparison struct {
	// ReportRef 是对照报告在证据账本里的坐标（必填）。
	ReportRef string
	// Completed 报告对照是否已做完（未做完 ≠ 没有差异，不能当通过）。
	Completed bool
	// Basis 是比较口径（out_of_sample / in_sample）。
	Basis string
	// BaselineVersionHash / CandidateVersionHash 是被对照双方的身份版本。
	BaselineVersionHash  string
	CandidateVersionHash string
	// ShadowSpecHash 是被对照双方**评估口径的指纹**（来自 core
	// `walkforward.ShadowSpec.Hash`：时间窗/标的池/成本/撮合/换手五项）。
	//
	// 与上面两个 version_hash 不是一回事：版本说明「比的是谁」，口径说明
	// 「用什么尺子量的」。两者都会漂：策略换了人是合法对照，口径换了人
	// Δ 就不再归因于策略（V-25.P2「口径变更任务失败」）。没有这枚指纹，
	// 闸门只知道「有对照」，无从证明两侧同一把尺子——所以它必填，但闸门
	// 只判**在场**、不重算：口径内容与指纹的生产者不在这里（见台账
	// CORE-V2-V25-P2-SHADOW-CALIBER-WIRING 第二段）。
	ShadowSpecHash string
	// MetricsTotal / MetricsFailed 是预注册指标的条数与其中未达标的条数。
	MetricsTotal  int
	MetricsFailed int
}

// OOSConclusion 是样本外结论的**引用 + 已判定结果**。
type OOSConclusion struct {
	// ReportRef 是 OOS 报告在证据账本里的坐标（必填）。
	ReportRef string
	// Completed 报告 OOS 评估是否已执行。
	Completed bool
	// Passed 是上游依据预注册阈值给出的结论（闸门不重算）。
	Passed bool
	// Basis 必须为样本外：样本内的「OOS 结论」自相矛盾。
	Basis string
	// CandidateVersionHash 是该结论对应的候选身份版本。
	CandidateVersionHash string
}

// DemotionRecord 是一次回退的留痕（回退不是「撤销」，是另一条有据的动作）。
type DemotionRecord struct {
	// Actor 是决策人（来自受信鉴权转发）。
	Actor string
	// Reason 是回退原因（人可读）。
	Reason string
	// Reference 是触发回退的证据坐标（事故单 / 报告 / 指标越界记录）。
	Reference string
}

// StageRequest 是一次阶段迁移的全部输入（证据只引用、不重算）。
type StageRequest struct {
	// StrategyID 是被迁移的策略身份（必须与 `Identity.StrategyRef` 一致）。
	StrategyID string
	// From / To 是迁移的首末阶段。
	From Stage
	To   Stage
	// Identity 是登记面里的策略身份（晋级必填；回退只用于版本比对，可为零值）。
	Identity Identity
	// Shadow / OOS 是对照与结论的引用（晋级按目标阶段要求齐备）。
	Shadow *ShadowComparison
	// OOS 是样本外结论（进入 production 必填）。
	OOS *OOSConclusion
	// V1 是 V1 五要素的验收证据坐标（进入 production 必填，逐项点名）。
	V1 V1Elements
	// Demotion 是回退记录（任何回退必填）。
	Demotion *DemotionRecord
}

// StageDirection 是本次迁移的方向。
type StageDirection string

const (
	// DirectionPromote 是晋级（向阶梯上方一级）。
	DirectionPromote StageDirection = "promote"
	// DirectionDemote 是回退（向阶梯下方一级）。
	DirectionDemote StageDirection = "demote"
	// DirectionNone 是既不晋级也不回退（拒绝或非法请求）。
	DirectionNone StageDirection = "none"
)

// 拒绝码：调用方用 code 分支，人读 detail。
const (
	// RejectInvalidRequest 是请求形状不合法（缺策略身份、阶段不在词表内）。
	RejectInvalidRequest = "invalid_request"
	// RejectInvalidStage 是阶段名不在 `stageLadder` 内。
	RejectInvalidStage = "invalid_stage"
	// RejectSameStage 是首末阶段相同（没有迁移可判）。
	RejectSameStage = "same_stage"
	// RejectSkipLevel 是跳级（晋级跨多级，或回退绕过中间态）。
	RejectSkipLevel = "skip_level"
	// RejectMissingEvidence 是证据缺失或形状不完整。
	RejectMissingEvidence = "missing_evidence"
	// RejectVersionMismatch 是证据与身份版本/对象不一致。
	RejectVersionMismatch = "version_mismatch"
	// RejectComparisonUndone 是对照/OOS 尚未做完。
	RejectComparisonUndone = "comparison_not_done"
	// RejectInSampleBasis 是拿样本内比较当晋级依据。
	RejectInSampleBasis = "in_sample_basis"
	// RejectMetricsNotMet 是预注册指标存在未达标项。
	RejectMetricsNotMet = "metrics_not_met"
	// RejectOOSNotPassed 是 OOS 结论为未通过。
	RejectOOSNotPassed = "oos_not_passed"
)

// StageRejection 是一条拒绝理由（机器可判的 code + 人可读的 detail）。
type StageRejection struct {
	Code   string
	Detail string
}

// StageDecision 是闸门结论。
//
// `Allowed=false` 时 `Missing` 逐项列出缺的证据、`Rejections` 说明为什么；
// 两者都不为空才算「点名到位」，调用方不需要自己猜。
type StageDecision struct {
	// Allowed 报告本次迁移是否放行。
	Allowed bool
	// From / To / Direction 是本次迁移的形状。
	From      Stage
	To        Stage
	Direction StageDirection
	// Missing 是缺失/不完整的证据名（如 shadow_comparison.metrics）。
	Missing []string
	// Rejections 是全部拒绝理由（不早退：一次把问题列全）。
	Rejections []StageRejection
}

// MissingEvidenceNames 是决策里缺失证据名的拷贝（便于断言/日志）。
func (d StageDecision) MissingEvidenceNames() []string {
	out := make([]string, len(d.Missing))
	copy(out, d.Missing)
	return out
}

// StageGate 是阶段闸门（无状态、可并发调用、不做 IO）。
type StageGate struct{}

// NewStageGate 构造闸门。
func NewStageGate() *StageGate { return &StageGate{} }

// Evaluate 判定一次阶段迁移。
//
// 判定顺序是刻意的：先查形状与阶梯（跳级必须在证据之前被拦下——否则一条
// 跳级请求可能因为「证据齐全」而被误放行），再按目标阶段的准入行逐项查证据。
func (g *StageGate) Evaluate(req StageRequest) StageDecision {
	decision := StageDecision{From: req.From, To: req.To, Direction: DirectionNone}

	if strings.TrimSpace(req.StrategyID) == "" {
		decision.reject(RejectInvalidRequest, "缺少策略身份 strategy_id：没有对象的阶段迁移不可判定")
	}
	if stageRank(req.From) < 0 {
		decision.reject(RejectInvalidStage, fmt.Sprintf("阶段 %q 不在阶段表内（合法值：draft / shadow / production）", req.From))
	}
	if stageRank(req.To) < 0 {
		decision.reject(RejectInvalidStage, fmt.Sprintf("阶段 %q 不在阶段表内（合法值：draft / shadow / production）", req.To))
	}
	if len(decision.Rejections) > 0 {
		return decision
	}
	if req.From == req.To {
		decision.reject(RejectSameStage, fmt.Sprintf("首末阶段都是 %s：没有迁移可判定", req.From))
		return decision
	}

	if stageRank(req.To) > stageRank(req.From) {
		decision.Direction = DirectionPromote
		if stageRank(req.To) != stageRank(req.From)+1 {
			// 跳级：点名被跳过的那一级，而不是笼统说「不允许」。
			decision.reject(RejectSkipLevel, fmt.Sprintf(
				"从 %s 晋级到 %s 跳过了 %s：晋级只能逐级（每一级都要有自己的证据）",
				req.From, req.To, nextStage(req.From, 1)))
			return decision
		}
		checkPromotionEvidence(req, &decision)
		return decision
	}

	decision.Direction = DirectionDemote
	if stageRank(req.From) != stageRank(req.To)+1 {
		decision.reject(RejectSkipLevel, fmt.Sprintf(
			"从 %s 回退到 %s 跳过了 %s：回退也必须逐级（先退到 %s，再退到 %s）",
			req.From, req.To, nextStage(req.From, -1), nextStage(req.From, -1), req.To))
		return decision
	}
	checkDemotionEvidence(req, &decision)
	return decision
}

// reject 追加一条拒绝理由并把 Allowed 置否。
func (d *StageDecision) reject(code, detail string) {
	d.Allowed = false
	d.Rejections = append(d.Rejections, StageRejection{Code: code, Detail: detail})
}

// missing 记一项缺失证据并附一条拒绝理由。
func (d *StageDecision) missing(kind EvidenceKind, suffix, detail string) {
	name := string(kind)
	if suffix != "" {
		name += "." + suffix
	}
	d.Missing = append(d.Missing, name)
	d.reject(RejectMissingEvidence, detail)
}

// checkPromotionEvidence 按目标阶段的准入行逐项查证据。
//
// 准入行是「进入该阶段必须有什么」，与回退无关：回退不要求重新证明自己够格
// 进入目标阶段（它本来就是从那一级上来的），但必须有回退记录。
func checkPromotionEvidence(req StageRequest, decision *StageDecision) {
	switch req.To {
	case StageShadow:
		checkIdentity(req, decision)
		checkShadow(req, decision)
	case StageProduction:
		checkIdentity(req, decision)
		checkShadow(req, decision)
		checkOOS(req, decision)
		checkReproducibility(req, decision)
		checkV1Elements(req, decision)
	}
	decision.Allowed = len(decision.Rejections) == 0
}

// checkIdentity 校验登记面身份完整、且就是本次迁移的对象。
func checkIdentity(req StageRequest, decision *StageDecision) {
	if err := req.Identity.Validate(); err != nil {
		decision.missing(EvidenceIdentity, "", "策略身份不完整："+err.Error())
		return
	}
	if req.Identity.StrategyRef != req.StrategyID {
		decision.reject(RejectVersionMismatch, fmt.Sprintf(
			"证据身份的策略 %q 不是本次迁移对象 %q", req.Identity.StrategyRef, req.StrategyID))
	}
}

// checkShadow 校验影子/基线对照：做完、样本外、基线在场、指标全达标、候选对得上。
func checkShadow(req StageRequest, decision *StageDecision) {
	shadow := req.Shadow
	if shadow == nil {
		decision.missing(EvidenceShadow, "", "缺少影子/基线对照：晋级 shadow 必须有点名报告的对照结论")
		return
	}
	if strings.TrimSpace(shadow.ReportRef) == "" {
		decision.missing(EvidenceShadow, "report_ref", "影子对照缺少报告坐标 report_ref：无法回溯是哪份对照")
	}
	if !shadow.Completed {
		decision.Missing = append(decision.Missing, string(EvidenceShadow)+".completed")
		decision.reject(RejectComparisonUndone, "影子/基线对照尚未做完：未做完不等于没有差异")
	}
	if strings.TrimSpace(shadow.BaselineVersionHash) == "" {
		decision.missing(EvidenceShadow, "baseline_version_hash", "影子对照缺少基线身份：没有基线的对照无法证明「比谁好」")
	}
	// 口径指纹只判在场（V-25.P2）：缺它时「两侧同口径」无从证明，Δ 可能只是
	// 一把尺子换了。格式不在这里校验——指纹的生产者不在 core 闸门。
	if strings.TrimSpace(shadow.ShadowSpecHash) == "" {
		decision.missing(EvidenceShadow, "shadow_spec_hash",
			"影子对照缺少口径指纹 shadow_spec_hash：没有口径锁的对照无法证明两侧同一把尺子（V-25.P2）")
	}
	switch shadow.Basis {
	case ShadowBasisOutOfSample:
	case ShadowBasisInSample:
		decision.reject(RejectInSampleBasis, "影子对照是样本内比较：样本内比较不得作为晋级依据")
	default:
		decision.missing(EvidenceShadow, "basis", fmt.Sprintf("影子对照的比较口径 %q 不在词表内（应为本外样本 out_of_sample）", shadow.Basis))
	}
	if strings.TrimSpace(shadow.CandidateVersionHash) == "" {
		decision.missing(EvidenceShadow, "candidate_version_hash", "影子对照缺少候选身份版本")
	} else if shadow.CandidateVersionHash != req.Identity.VersionHash {
		decision.reject(RejectVersionMismatch, fmt.Sprintf(
			"影子对照的候选版本 %s 不是登记身份版本 %s", shadow.CandidateVersionHash, req.Identity.VersionHash))
	}
	if shadow.MetricsTotal <= 0 {
		decision.missing(EvidenceShadow, "metrics", "影子对照没有预注册指标：没有指标的对照不构成证据")
	} else if shadow.MetricsFailed > 0 {
		decision.reject(RejectMetricsNotMet, fmt.Sprintf(
			"影子对照有 %d/%d 条预注册指标未达标：闸门只消费结论，不改判", shadow.MetricsFailed, shadow.MetricsTotal))
	}
}

// checkOOS 校验样本外结论：做完、样本外口径、通过、候选对得上。
func checkOOS(req StageRequest, decision *StageDecision) {
	oos := req.OOS
	if oos == nil {
		decision.missing(EvidenceOOS, "", "缺少 OOS 结论：进入 production 必须有样本外结论")
		return
	}
	if strings.TrimSpace(oos.ReportRef) == "" {
		decision.missing(EvidenceOOS, "report_ref", "OOS 结论缺少报告坐标 report_ref")
	}
	if !oos.Completed {
		decision.Missing = append(decision.Missing, string(EvidenceOOS)+".completed")
		decision.reject(RejectComparisonUndone, "OOS 评估尚未执行：没有结论不是「默认通过」")
	}
	switch oos.Basis {
	case ShadowBasisOutOfSample:
	case ShadowBasisInSample:
		decision.reject(RejectInSampleBasis, "OOS 结论声称样本外但口径是样本内：自相矛盾")
	default:
		decision.missing(EvidenceOOS, "basis", fmt.Sprintf("OOS 结论的口径 %q 不在词表内（应为 out_of_sample）", oos.Basis))
	}
	if !oos.Passed {
		decision.reject(RejectOOSNotPassed, "OOS 结论为未通过：不得晋级 production")
	}
	if strings.TrimSpace(oos.CandidateVersionHash) == "" {
		decision.missing(EvidenceOOS, "candidate_version_hash", "OOS 结论缺少候选身份版本")
	} else if oos.CandidateVersionHash != req.Identity.VersionHash {
		decision.reject(RejectVersionMismatch, fmt.Sprintf(
			"OOS 结论的候选版本 %s 不是登记身份版本 %s", oos.CandidateVersionHash, req.Identity.VersionHash))
	}
}

// checkReproducibility 校验可复现身份三件：run_spec / dataset_snapshot / data_version。
func checkReproducibility(req StageRequest, decision *StageDecision) {
	fields := []struct {
		name  string
		value string
	}{
		{"run_spec_hash", req.Identity.RunSpecHash},
		{"dataset_snapshot_hash", req.Identity.DatasetSnapshotHash},
		{"data_version", req.Identity.DataVersion},
	}
	for _, field := range fields {
		if strings.TrimSpace(field.value) == "" {
			decision.missing(EvidenceReproducibility, field.name,
				"身份缺少 "+field.name+"：不可复现的策略不得进入 production")
		}
	}
}

// checkV1Elements 校验 V1 五要素逐项在场（I-V43.P1「五要素逐项 + OOS + 可复现」）。
//
// 为什么挂在进入 production 这一行：draft→shadow 是研究阶段，不承担上线风险；
// V1 验收（文件湖/宽表/事件引擎/防火墙/OOS+身份）是**上线前提**，E-V43-1 的失败
// 面写的是「越级」——制品不能在一套尚未验收的系统上进入生产。
//
// 五项各自点名（`v1_elements.<name>`），不折叠成一条「V1 未完成」：折叠之后
// 调用方只知道「缺东西」，不知道缺哪一项，等于让人自己去猜。
func checkV1Elements(req StageRequest, decision *StageDecision) {
	fields := []struct {
		name  string
		label string
		value string
	}{
		{"file_lake", "文件湖（Parquet 往返 + 身份，E-V44-1）", req.V1.FileLake},
		{"wide_table", "宽表（hypertable 扩展 + EXPLAIN，E-V44-1）", req.V1.WideTable},
		{"event_engine", "事件引擎（K1 两次 run 逐位一致，E-V44-1）", req.V1.EventEngine},
		{"risk_firewall", "风控防火墙（四闸门可失败用例，E-V44-1）", req.V1.RiskFirewall},
		{"oos_and_identity", "OOS + 身份（报告 + 门禁 + 冻结，E-V44-2/3）", req.V1.OOSAndIdentity},
	}
	for _, field := range fields {
		if strings.TrimSpace(field.value) == "" {
			_ = field.name
			decision.Missing = append(decision.Missing, "v1_elements."+field.name)
			decision.reject("missing_evidence",
				"V1 五要素缺 "+field.label+"：V1 未验收的制品不得进入 production")
		}
	}
}

// checkDemotionEvidence 校验回退记录：谁、为什么、依据什么。
//
// 回退**不**要求重新提交影子/OOS 证据：它的合法性来自「上级阶段本就不再
// 成立」，而不是「重新证明一次」；但必须留下可追溯的记录。
func checkDemotionEvidence(req StageRequest, decision *StageDecision) {
	record := req.Demotion
	if record == nil {
		decision.missing(EvidenceDemotion, "", "缺少回退记录：回退必须写清决策人与依据，不能匿名退回")
		return
	}
	if strings.TrimSpace(record.Actor) == "" {
		decision.missing(EvidenceDemotion, "actor", "回退记录缺少决策人 actor")
	}
	if strings.TrimSpace(record.Reason) == "" {
		decision.missing(EvidenceDemotion, "reason", "回退记录缺少原因 reason")
	}
	if strings.TrimSpace(record.Reference) == "" {
		decision.missing(EvidenceDemotion, "reference", "回退记录缺少证据坐标 reference：查不到依据的回退无法复核")
	}
	decision.Allowed = len(decision.Rejections) == 0
}
