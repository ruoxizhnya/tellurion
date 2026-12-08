// Package dualrun 是 V3.0 M3a（CORE-V3-M3A-DUAL-RUN-EXEC）的双跑执行器：用**同一条**
// 日循环 runner 各跑一遍候选链与权威链，按冻结容差表逐日判结论，并把结论交给证据 sink。
//
// 边界（设计 `tellurion-docs:docs/design/v3-0-m3-implementation-design.md` D-1 / D-2 / D-3）：
//
//   - **控制面归 orchestration**：spec、日账、停止 / 回退状态都在编排仓。本包不写账、
//     不碰存储，只把逐日 `DailyRecord` 与窗口结论交回调用方；
//   - **不自动切换权威**：本包没有任何「切换」出口。一轮双跑跑完只会产出
//     `dual_run_diff` 证据；「差异在容差内」不得被读成「可以切换」（D-2）；
//   - **不复制执行算法**：一天的推进只经 `Runner` 端口（生产实现 = `cmd/paperday`
//     的日循环 `runDay`，与 `POST /api/paper/run-day` 同一条代码路径）；
//   - **不引用 `pkg/storage`**：`internal/repoguard` 的 backtest↔storage 解耦护栏
//     对 `pkg/backtest/**` 全量生效，本包只用窄接口。
//
// 口径先拒（D-3）：两链的日历 / 股票池 / 成本 / 风险 / 基线 / 口径锁任一与 spec 不一致
// ⇒ **不比较**，结论记 `unavailable` 并点名是哪一项。「跑得起来但比错了口径」比「没跑」
// 危险得多 —— 前者会产出看起来合法的差异数字。
package dualrun

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ruoxizhnya/tellurion-contracts/canonical"
	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
)

// EvidenceKind 是本轮双跑在证据账本里的 kind（设计 §4.4 / D-7：不扩 EvidenceBundle v1，
// 走 `run_evidence` 的新 kind）。
const EvidenceKind = "dual_run_diff"

// digestDomain 是「一轮双跑日账汇总」的域标签。
//
// 它不是 contracts/dualrun §5 表里的对象：那张表的逐日行指纹（`tellurion.dualrun.daily/v1`）
// 才是落账与幂等的权威。这里的汇总是**窗口级复核锚** —— 把逐日指纹按日序收成一条，
// 用于「同一输入两次执行产出同一份证据」这条判据；编排侧随时可用逐日行重算它来对账，
// 因此不构成第二本账。算法与 §5 同一套（`sha256(domain + "\n" + canonical)`），不另造。
const digestDomain = "tellurion.dualrun.diff_digest/v1"

// Chain 是双跑的两条链（闭集）。
type Chain string

const (
	// ChainCandidate 是候选链（新策略）。候选链的当日事实带 `chain_id=candidate` ——
	// D-1 要求候选链输出以「对照者」身份出现，不得与权威混在同一读面。
	ChainCandidate Chain = "candidate"
	// ChainAuthority 是当前权威链（切换前唯一权威）。它只产对照，不因对照结果被替换。
	ChainAuthority Chain = "authority"
)

// ChainRequest 是执行器交给 runner 的一天请求。
type ChainRequest struct {
	// Chain 是这条链的身份（candidate / authority）。
	Chain Chain
	// PaperID 是这条链的 ForwardPaper 标识（日账按它落到各自的权益状态）。
	PaperID string
	// TradingDay 是要推进的交易日（`YYYY-MM-DD`）。
	TradingDay string
}

// MetricSample 是某链某日某指标的一个取值。
//
// `Samples` 是支撑该取值的样本数（日频指标 = 1；成交均滑点 = 当日成交笔数）。
// 容差项的 `min_samples` 比它大时该指标不可判 —— 样本不足只能 `unavailable`，
// 不许拿 0 条样本判一致（契约 `ToleranceItem` 的口径）。
type MetricSample struct {
	Dimension cdualrun.Dimension
	Metric    string
	Value     float64
	Samples   int
}

// DayOutcome 是 runner 回报的当日事实（不含链身份：`chain_id` 由执行器填，避免
// runner 自报身份导致两条链的日账串线）。
type DayOutcome struct {
	// RunID 是当日运行标识（`status=ok` 必填；非 ok 允许空）。
	RunID string
	// DecisionIDs 是当日决策号（可空；去重由契约校验）。
	DecisionIDs []string
	// Equity 是当日净值（`status=ok` 必须非 nil；非 ok 必须为 nil，不得用 0 冒充）。
	Equity *float64
	// FillCount 是当日成交笔数（>= 0）。
	FillCount int
	// Status 是当日状态（ok / failed / unavailable）。
	Status cdualrun.ChainStatus
	// Reason 是状态原因（非 ok 必填）。
	Reason string
	// Metrics 是当日逐指标取值（容差表的对照输入）。缺项不是 0，是「读不到」。
	Metrics []MetricSample
}

// Runner 是「跑一条链的一天」的端口。
//
// 返回 error 表示**这一天的运行失败**（环境 / 存储 / 上游不可用）：执行器会把该链当日
// 记 `failed` 并按设计 §8.1 停轮，而不是把失败折成 0 继续比较。
type Runner interface {
	RunDay(ctx context.Context, req ChainRequest) (DayOutcome, error)
}

// Caliber 是一条链**实际生效**的口径。
//
// 它与 `dualrun.Spec` 的同名字段逐字比对：spec 说「两链同口径」，但真正的判据是两条链
// 跑起来时用的那份值。任何一项不同 ⇒ 拒绝比较。
type Caliber struct {
	CalendarRef    string
	UniverseRef    string
	CostModelRef   string
	RiskPolicyRef  string
	BaselineRef    string
	ShadowSpecHash string
}

// ChainInput 是一条链的身份与实际口径（生产 = 由 ForwardPaper spec 映射出来）。
type ChainInput struct {
	// Chain 必须与调用位一致（候选位只收 candidate，权威位只收 authority）。
	Chain Chain
	// PaperID 是这条链的 ForwardPaper 标识（候选链必须等于 `spec.candidate_paper_id`）。
	PaperID string
	// DefinitionHash 是这条链的策略定义身份（必须等于 spec 里对应的定义 hash）。
	DefinitionHash string
	// Caliber 是这条链实际生效的口径。
	Caliber Caliber
}

// Input 是一轮双跑的全部输入。
type Input struct {
	// Spec 是编排侧预注册并下发的双跑 spec（`run.dual_run_specs` 的原文形状）。
	Spec cdualrun.Spec
	// Tolerance 是冻结容差表（五维、逐指标；`spec.tolerance_ref` 必须点名它）。
	Tolerance cdualrun.Tolerance
	// Days 是窗口内的交易日序列（`YYYY-MM-DD`，严格升序、去重、落在窗口闭区间内）。
	// 交易日历的展开归 orchestration（core 只跑被点名的日子）。
	Days []string
	// Candidate / Authority 是两条链的身份与口径。
	Candidate ChainInput
	Authority ChainInput
	// DiffRef 是差异报告的内容寻址坐标（analytics 报告域）。为空表示报告尚未物化
	// （T4 未落地）—— 执行器**不发明**报告地址，只保证 `report_hash` 可复核。
	DiffRef string
}

// RunStatus 是一轮双跑的状态（设计 §8.1 的四个终态去掉 registered / running：
// 那两态归控制面）。
type RunStatus string

const (
	// RunCompleted：窗口内每个交易日都有日账行。
	RunCompleted RunStatus = "completed"
	// RunStopped：候选链失败 / 人工停止 —— 旧链继续按自己的调度跑，不受影响。
	RunStopped RunStatus = "stopped"
	// RunAborted：旧链不可用 —— 不得继续产出对照（设计 §8.1）。
	RunAborted RunStatus = "aborted"
)

// 停止原因（设计 §8.1 的 `stopped(原因)` 词表；manual 由控制面直接记，不经本包）。
const (
	// StopCandidateFailed 是候选链当日失败。
	StopCandidateFailed = "candidate_failed"
	// StopAuthorityLost 是旧链当日不可用（整轮 aborted）。
	StopAuthorityLost = "authority_lost"
)

// Result 是一轮双跑的结果：日账 + 窗口结论 + 已上报的证据。
//
// 日账与结论的**持久化归 orchestration**（D-1）。调用方拿到 Result 后自行落
// `run.dual_run_days`，本包不写任何存储。
type Result struct {
	// DualRunID 是本轮双跑标识。
	DualRunID string
	// Status 是终态（completed / stopped / aborted）。
	Status RunStatus
	// StopKind 是 stopped / aborted 的原因（completed 时为空）。
	StopKind string
	// Reason 是终态的人读原因（非 completed 必填）。
	Reason string
	// Days 是逐日记录（按输入日序；候选链失败当日仍保留权威链的可读事实）。
	Days []cdualrun.DailyRecord
	// Conclusion 是窗口级结论（逐日结论按「最坏优先」汇总；未跑完时直接 unavailable）。
	Conclusion cdualrun.DiffConclusion
	// Evidence 是已交给 sink 的证据（口径拒比时为空 —— 没跑就没有差异报告）。
	Evidence *Evidence
}

// Evidence 是 `run_evidence(kind=dual_run_diff)` 的载荷（设计 §4.4 / D-7）。
type Evidence struct {
	// Kind 恒为 EvidenceKind。
	Kind string
	// DualRunID 是本轮双跑标识。
	DualRunID string
	// Conclusion 是窗口级结论（四值闭集，与 Result.Conclusion 逐字一致）。
	Conclusion cdualrun.DiffConclusion
	// DiffRef 是差异报告坐标（来自 Input.DiffRef；未物化时为空）。
	DiffRef string
	// ReportHash 是本次日账汇总的复核锚（见 digestDomain 注释）。
	ReportHash string
	// DailyHashes 是逐日 `DailyRecord.ComputeHash()`（按日序；编排侧可逐行重算对账）。
	DailyHashes []string
}

// EvidenceSink 接收一轮双跑的差异证据。
//
// 生产实现 = 上报 orchestration `run.run_evidence` 的客户端（落账归编排仓）。
// **没有 sink 时执行器 fail-loud**：静默丢证据会让「差异在容差内」这条结论无处复核。
type EvidenceSink interface {
	ReportDualRunDiff(ctx context.Context, ev Evidence) error
}

// Attributor 把某日的超差条目归因到四类闭集（成本 / 时点 / 约束 / 近似）。
//
// 归因本身来自 analytics / 人工裁决，本执行器**不猜**：没有 attributor、归因端口报错、
// 或返回空集合，都按「无法归因」记 `inconclusive`（D-3：未归因不得宣称一致）。
type Attributor interface {
	Attribute(ctx context.Context, req AttributeRequest) ([]cdualrun.Attribution, error)
}

// AttributeRequest 是一次归因请求（一日、一组超差条目）。
type AttributeRequest struct {
	DualRunID   string
	TradingDay  string
	ExceedItems []cdualrun.ExceedItem
}

// Executor 是双跑执行器。三个字段都由装配层注入（`cmd/paperday`）。
type Executor struct {
	// Runner 是两条链共用的日循环端口（必填）。
	Runner Runner
	// Sink 是证据上报端口（必填：无 sink 即 fail-loud）。
	Sink EvidenceSink
	// Attributor 是归因端口（可选；nil ⇒ 超差一律 inconclusive）。
	Attributor Attributor
}

// Execute 跑一轮双跑。
//
// 返回 error 只表示**调用方 / 装配错误**（spec 不合形状、日序不合法、契约编码失败）：
// 那些情况一条日账都不该落。真实的运行结论（候选失败、旧链不可用、超差、无法归因、
// 口径不一致）都走 Result，不折成 error —— 它们是需要落账的事实。
func (e *Executor) Execute(ctx context.Context, in Input) (Result, error) {
	if e.Runner == nil {
		return Result{}, errors.New("dualrun: 没有 runner —— 双跑必须复用同一条日循环，不得在对比器里重实现执行")
	}
	if e.Sink == nil {
		return Result{}, fmt.Errorf("dualrun: 没有证据 sink —— %q 必须上报（无 sink 时 fail-loud，不静默丢证据）", EvidenceKind)
	}
	if err := in.Spec.Validate(); err != nil {
		return Result{}, fmt.Errorf("dualrun: spec 未通过契约校验：%w", err)
	}
	if err := in.Tolerance.Validate(); err != nil {
		return Result{}, fmt.Errorf("dualrun: 容差表未通过契约校验：%w", err)
	}
	if err := checkToleranceRef(in.Spec, in.Tolerance); err != nil {
		return Result{}, err
	}
	if err := checkDays(in.Spec, in.Days); err != nil {
		return Result{}, err
	}
	if err := checkChainInputs(in); err != nil {
		return Result{}, err
	}

	// 口径先拒：不一致就不跑（连一天都不跑），原因逐项点名。
	if problems := caliberProblems(in); len(problems) > 0 {
		reason := "口径不一致，拒绝比较：" + strings.Join(problems, "；")
		return Result{
			DualRunID: in.Spec.DualRunID,
			Status:    RunAborted,
			Reason:    reason,
			Conclusion: cdualrun.DiffConclusion{
				Conclusion: cdualrun.ConclusionUnavailable,
				Reason:     reason,
			},
		}, nil
	}

	res := Result{DualRunID: in.Spec.DualRunID, Status: RunCompleted}
	for _, day := range in.Days {
		authority, authorityMetrics := e.runChain(ctx, ChainAuthority, in.Authority.PaperID, day)
		if authority.Status != cdualrun.ChainStatusOK {
			// 旧链不可用：按 §8.1「不得继续产出对照」，候选链当日不跑。
			// 日账仍记一行（如实说出旧链为什么不可用），而不是把这一天吞掉。
			record := cdualrun.DailyRecord{
				DualRunID:  in.Spec.DualRunID,
				TradingDay: day,
				Candidate: cdualrun.ChainDay{
					ChainID: string(ChainCandidate),
					Status:  cdualrun.ChainStatusUnavailable,
					Reason:  "权威链当日不可用（" + authority.Reason + "），按设计 §8.1 不产出对照",
				},
				Authority: authority,
				Diff: cdualrun.DiffConclusion{
					Conclusion: cdualrun.ConclusionUnavailable,
					Reason:     "权威链 " + day + " 不可用：" + authority.Reason,
				},
			}
			if err := appendDay(&res, record); err != nil {
				return Result{}, err
			}
			res.Status = RunAborted
			res.StopKind = StopAuthorityLost
			res.Reason = "权威链 " + day + " 不可用：" + authority.Reason
			break
		}

		candidate, candidateMetrics := e.runChain(ctx, ChainCandidate, in.Candidate.PaperID, day)
		record := cdualrun.DailyRecord{
			DualRunID:  in.Spec.DualRunID,
			TradingDay: day,
			Candidate:  candidate,
			Authority:  authority,
		}
		if candidate.Status != cdualrun.ChainStatusOK {
			// 候选失败只停候选：权威链当日事实已经拿到且随行落账（旧链日账保持可读）。
			record.Diff = cdualrun.DiffConclusion{
				Conclusion: cdualrun.ConclusionUnavailable,
				Reason:     "候选链 " + day + " 失败：" + candidate.Reason,
			}
			if err := appendDay(&res, record); err != nil {
				return Result{}, err
			}
			res.Status = RunStopped
			res.StopKind = StopCandidateFailed
			res.Reason = "候选链 " + day + " 失败：" + candidate.Reason
			break
		}

		record.Diff = e.compareDay(ctx, in, day, candidateMetrics, authorityMetrics)
		if err := appendDay(&res, record); err != nil {
			return Result{}, err
		}
	}

	if res.Status == RunCompleted {
		res.Conclusion = aggregate(res.Days)
	} else {
		res.Conclusion = cdualrun.DiffConclusion{
			Conclusion: cdualrun.ConclusionUnavailable,
			Reason:     res.Reason,
		}
	}

	evidence, err := e.report(ctx, in, &res)
	if err != nil {
		return Result{}, err
	}
	res.Evidence = evidence
	return res, nil
}

// runChain 跑一条链的一天，并把 runner 的返回值收敛成契约的 `ChainDay`。
//
// runner 报 error ⇒ 当日 `failed`（运行失败是事实，不许折成 0 继续比较）。
// runner 报 `ok` 却没有 run_id / equity ⇒ 同样按 `failed` 记，并点名是哪条不变式
// 没被满足：构造一条过不了自己 `Validate` 的日账行只会把问题推到落账侧。
func (e *Executor) runChain(ctx context.Context, chain Chain, paperID, day string) (cdualrun.ChainDay, []MetricSample) {
	outcome, err := e.Runner.RunDay(ctx, ChainRequest{Chain: chain, PaperID: paperID, TradingDay: day})
	if err != nil {
		return cdualrun.ChainDay{
			ChainID: string(chain),
			Status:  cdualrun.ChainStatusFailed,
			Reason:  "runner 运行失败：" + err.Error(),
		}, nil
	}
	if outcome.Status == cdualrun.ChainStatusOK {
		switch {
		case strings.TrimSpace(outcome.RunID) == "":
			return cdualrun.ChainDay{
				ChainID: string(chain),
				Status:  cdualrun.ChainStatusFailed,
				Reason:  "runner 报 ok 但当日没有 run_id（ok 的一天必须对应某次真实运行）",
			}, nil
		case outcome.Equity == nil:
			return cdualrun.ChainDay{
				ChainID: string(chain),
				Status:  cdualrun.ChainStatusFailed,
				Reason:  "runner 报 ok 但当日没有净值（不得用 0 冒充「读不到」）",
			}, nil
		}
	}
	return cdualrun.ChainDay{
		ChainID:     string(chain),
		RunID:       outcome.RunID,
		DecisionIDs: outcome.DecisionIDs,
		Equity:      outcome.Equity,
		FillCount:   outcome.FillCount,
		Status:      outcome.Status,
		Reason:      outcome.Reason,
	}, outcome.Metrics
}

// appendDay 校验并追加一行日账（校验在写回之前，坏行不进入 Result.Days）。
func appendDay(res *Result, record cdualrun.DailyRecord) error {
	if err := record.Validate(); err != nil {
		return fmt.Errorf("dualrun: %s 的日账不合契约：%w", record.TradingDay, err)
	}
	res.Days = append(res.Days, record)
	return nil
}

// report 计算日账汇总指纹并把证据交给 sink。
//
// 逐日指纹按日序收成一条窗口级 `report_hash`：编排侧可以拿自己落的日账行逐行重算，
// 因此它只是复核锚，不是第二份账。
func (e *Executor) report(ctx context.Context, in Input, res *Result) (*Evidence, error) {
	hashes := make([]string, len(res.Days))
	for i, day := range res.Days {
		hash, err := day.ComputeHash()
		if err != nil {
			return nil, fmt.Errorf("dualrun: %s 的日账指纹无法复算：%w", day.TradingDay, err)
		}
		hashes[i] = hash
	}
	evidence := Evidence{
		Kind:        EvidenceKind,
		DualRunID:   res.DualRunID,
		Conclusion:  res.Conclusion,
		DiffRef:     in.DiffRef,
		ReportHash:  canonical.Hash(digestDomain, []byte(canonical.ObjectArray(hashes))),
		DailyHashes: hashes,
	}
	if err := e.Sink.ReportDualRunDiff(ctx, evidence); err != nil {
		return nil, fmt.Errorf("dualrun: 上报 %q 证据失败：%w", EvidenceKind, err)
	}
	return &evidence, nil
}
