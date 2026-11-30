package mining

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

// ErrSandboxNotRun：登记前必须有沙箱凭证。流水线的登记入口据此把关，
// 「跳过沙箱直接入库」不可绕过（D8 ⑤3 破坏腿之一）。
var ErrSandboxNotRun = errors.New("mining: sandbox attestation required before registration")

// ErrAttestationMismatch：凭证没绑定这条定义（内容改过=哈希变，凭证失效）。
var ErrAttestationMismatch = errors.New("mining: sandbox attestation does not bind this definition")

// Metrics 是一条候选在快照上的研究验证结果（IC 分段）。
//
// IC 是「研究验证」侧的事（蓝图 §5.4）：引擎对拍给不了，只有分组收益 /
// IC 能给。样本内 / 样本外两段是治理层样本外验证的输入。
type Metrics struct {
	InSampleIC  float64
	OutSampleIC float64
	NumPeriods  int
}

// Proposer 产出候选。LLM / MCTS / 基因池都是实现细节，躲在本接口之后
// （D8 ④：不调挖掘算法本体）。
type Proposer interface {
	Propose(ctx context.Context) ([]Candidate, error)
}

// Evaluator 在**只读快照**上评估候选（防偷看：不给运行时查询入口）。
type Evaluator interface {
	Evaluate(ctx context.Context, c Candidate, snap *Snapshot) (Metrics, error)
}

// ScreenVerdict 是一条候选过海选后的三种结局（I-V11.P1）。
//
// 三分类是硬的：把「测不了」混进「淘汰」，海选统计就会把数据缺口投成策略
// 不行；把「淘汰」混进「进精验」，海选就失去淘汰权（ADR-045 D8）。
type ScreenVerdict string

const (
	// VerdictAdvanced：过了海选，进精验（账本里只到 screened）。
	VerdictAdvanced ScreenVerdict = "advanced"
	// VerdictEliminated：被海选淘汰（沙箱/治理不过）。
	VerdictEliminated ScreenVerdict = "eliminated"
	// VerdictUnevaluable：这份快照上测不了（数据缺列），不记淘汰。
	VerdictUnevaluable ScreenVerdict = "unevaluable"
)

// ScreenSurface 是海选对上层暴露的**唯一**面（I-V11.P3 / ADR-045 D8）。
//
// 只有 Screen：海选只有淘汰权。转正（MarkValidated / Approve）不在这张面上
// ——那是治理签核，入口在 RegistrationBook，且必须带角色分离与证据包。
// 上层（cmd/analysis、编排、agent 工具）依赖这个接口就**够不到**转正路径，
// 「海选直接转正」不是靠约定禁止，而是这条路径上没有那个方法可调。
type ScreenSurface interface {
	Screen(ctx context.Context) ([]Record, error)
}

// 编译期断言：*Pipeline 提供海选面（登记权仍在 book 上，不在面里）。
var _ ScreenSurface = (*Pipeline)(nil)

// Screen 是海选面的实现：跑一轮「淘汰/进精验」，不提供任何转正动作。
func (p *Pipeline) Screen(ctx context.Context) ([]Record, error) { return p.Run(ctx) }

// Record 是「挖一条 → 测一条 → 用一条」的完整留痕。
type Record struct {
	// Candidate 是候选原文（产物是公式文本，不是代码）。
	Candidate   Candidate
	VersionHash string
	// Attestation 通过沙箱才有值；它是登记的前置凭证。
	Attestation  *Attestation
	Metrics      Metrics
	Overfit      OverfitResult
	OOS          OOSResult
	Admitted     bool
	RejectReason string
	// RunHash 是本轮海选的指纹（规则 + 快照身份 + 候选集合，I-V11.P6）。
	// 淘汰理由与它绑在一起才能回答「哪一轮、按什么规则、在哪份数据上淘汰的」。
	RunHash string
	// Unevaluable 置位表示「快照缺列、测不了」：既不进库，也不计淘汰。
	Unevaluable bool
	// MissingFields 是快照缺的列（Unevaluable 时非空，供补齐数据后重跑）。
	MissingFields []string
	At            time.Time
}

// Verdict 把记录投影成海选结局（三分类互斥）。
func (r Record) Verdict() ScreenVerdict {
	switch {
	case r.Admitted:
		return VerdictAdvanced
	case r.Unevaluable:
		return VerdictUnevaluable
	default:
		return VerdictEliminated
	}
}

// Evidence 把记录投影成可落库的治理留痕。
//
// VersionHash 为空（公式连解析都没过）时返回 false——那不是一个「定义
// 版本」，不进以版本为键的留痕表；这类候选只留在 Run 的返回里。
func (r Record) Evidence() (domain.FactorMiningRecord, bool) {
	if r.VersionHash == "" {
		return domain.FactorMiningRecord{}, false
	}
	rec := domain.FactorMiningRecord{
		FactorName:   r.Candidate.Name,
		VersionHash:  r.VersionHash,
		SourceKind:   r.Candidate.Provenance.SourceKind,
		Generator:    r.Candidate.Provenance.Generator,
		Generation:   r.Candidate.Provenance.Generation,
		Rationale:    r.Candidate.Provenance.Rationale,
		NumTrials:    r.Candidate.Provenance.NumTrials,
		FailedTrials: r.Candidate.Provenance.FailedTrials,
		Admitted:     r.Admitted,
		RejectReason: r.RejectReason,
		RunHash:      r.RunHash,
		OverfitRawP:  r.Overfit.RawPValue,
		OverfitAdjP:  r.Overfit.AdjustedPValue,
		OverfitFlag:  r.Overfit.Overfit,
		OOSInSample:  r.Metrics.InSampleIC,
		OOSOutSample: r.Metrics.OutSampleIC,
		OOSPass:      r.OOS.Pass,
		CreatedAt:    r.At,
	}
	if r.Attestation != nil {
		rec.SandboxHash = r.Attestation.ContentHash
	}
	return rec, true
}

// Pipeline 是挖掘流水线：候选 → 沙箱 → 治理 → D4 登记。
type Pipeline struct {
	sandbox   *Sandbox
	book      *RegistrationBook
	proposer  Proposer
	evaluator Evaluator
	// snapshot 是预加载数据，流水线全程只读它（防偷看）。
	snapshot  *Snapshot
	registrar string
	// rules 是本轮判定规则（预注册后锁定，I-V11.P2）。
	rules       GovernanceRules
	rulesHash   string
	rulesLocked bool
	now         func() time.Time
}

// NewPipeline 装配流水线。registrar 是有权登记的人（D4 四样之一，非空）。
func NewPipeline(proposer Proposer, evaluator Evaluator, snap *Snapshot, book *RegistrationBook, registrar string) *Pipeline {
	rules := DefaultGovernanceRules()
	return &Pipeline{
		sandbox:   NewSandbox(),
		book:      book,
		proposer:  proposer,
		evaluator: evaluator,
		snapshot:  snap,
		registrar: registrar,
		rules:     rules,
		rulesHash: rules.Hash(),
		now:       time.Now,
	}
}

// Run 跑一轮挖掘：逐条候选过 沙箱 → 治理 → 登记，返回完整留痕。
//
// 单条候选的任一环节不过只拒收该条（记录 reject_reason），不中断整轮——
// 「挖一批、坏的挡在外面、好的进库」是流水线的正常形态。
func (p *Pipeline) Run(ctx context.Context) ([]Record, error) {
	if p.proposer == nil {
		return nil, fmt.Errorf("mining: proposer is required")
	}
	if p.book == nil {
		return nil, fmt.Errorf("mining: registration book is required")
	}
	if p.evaluator == nil {
		return nil, fmt.Errorf("mining: evaluator is required (governance reads IC on the snapshot)")
	}
	if strings.TrimSpace(p.registrar) == "" {
		return nil, fmt.Errorf("mining: registrar is required (four-required: registrar)")
	}
	// 规则在开跑这一刻锁定：本轮用哪套门槛，跑完不能再改（I-V11.P2）。
	p.rulesLocked = true
	cands, err := p.proposer.Propose(ctx)
	if err != nil {
		return nil, fmt.Errorf("mining: proposer failed: %w", err)
	}
	records := make([]Record, 0, len(cands))
	for _, c := range cands {
		records = append(records, p.runOne(ctx, c))
	}
	// 本轮指纹在候选集合确定后算出，并回填到每条留痕上（淘汰与进精验同源）。
	runHash := p.runFingerprint(records)
	for i := range records {
		records[i].RunHash = runHash
	}
	return records, nil
}

// runFingerprint 计算本轮海选指纹：规则版本 + 快照身份 + 候选版本哈希集合。
//
// 三个输入缺一不可——换规则、换数据、换候选集合，任何一项都该让「这一轮」
// 成为另一轮；否则淘汰理由挂在一个不可重放的名义上。
func (p *Pipeline) runFingerprint(records []Record) string {
	hashes := make([]string, 0, len(records))
	for _, rec := range records {
		hashes = append(hashes, rec.VersionHash)
	}
	sort.Strings(hashes)
	h := sha256.New()
	fmt.Fprintf(h, "mining-run\x00rules=%s\x00snapshot=%s\x00", p.rulesHash, p.snapshot.Fingerprint())
	for _, v := range hashes {
		fmt.Fprintf(h, "%s\x00", v)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// runOne 是一条候选的完整流水（沙箱 → 治理 → 登记）。
func (p *Pipeline) runOne(ctx context.Context, c Candidate) Record {
	at := p.now()
	rec := Record{Candidate: c, At: at}

	// 先取定义拿版本哈希；解析不过 = 连「定义」都不是，到此为止。
	def, err := c.Definition()
	if err != nil {
		rec.RejectReason = err.Error()
		return rec
	}
	rec.VersionHash = def.VersionHash()

	// (1) 沙箱：没凭证不放行。数据缺口（ErrUnevaluable）单独归类。
	att, err := p.sandbox.Validate(c, p.snapshot)
	if err != nil {
		if errors.Is(err, ErrUnevaluable) {
			rec.Unevaluable = true
			rec.MissingFields = p.snapshot.MissingFields(def.InputFields)
			rec.RejectReason = err.Error()
			return rec
		}
		rec.RejectReason = err.Error()
		return rec
	}
	rec.Attestation = att

	// (2) 治理：过拟合检测 + 样本外验证。
	m, err := p.evaluator.Evaluate(ctx, c, p.snapshot)
	if err != nil {
		rec.RejectReason = fmt.Sprintf("governance: evaluation failed: %v", err)
		return rec
	}
	rec.Metrics = m
	rec.Overfit = DetectOverfit(OverfitInput{
		IC:           m.InSampleIC,
		NumPeriods:   m.NumPeriods,
		NumTrials:    c.Provenance.NumTrials,
		FailedTrials: c.Provenance.FailedTrials,
		Alpha:        p.rules.Alpha,
	})
	rec.OOS = ValidateOutOfSample(OOSInput{
		InSampleIC:   m.InSampleIC,
		OutSampleIC:  m.OutSampleIC,
		MinRetention: p.rules.MinRetention,
	})
	if rec.Overfit.Overfit {
		rec.RejectReason = "governance: " + strings.Join(rec.Overfit.Reasons, "; ")
		return rec
	}
	if !rec.OOS.Pass {
		rec.RejectReason = "governance: " + strings.Join(rec.OOS.Reasons, "; ")
		return rec
	}

	// (3) 登记：必须带凭证（admit 内校验）。登记产出 draft。
	if _, err := p.admit(c, att, at); err != nil {
		rec.RejectReason = fmt.Sprintf("registration failed: %v", err)
		return rec
	}
	// 海选通过只把版本推到 screened —— 取得「可进精验」的资格，不是转正
	// （ADR-045 D8：海选只有淘汰权；approved 需要证据包与审批）。
	if _, err := p.book.Transition(c.Name, rec.VersionHash, domain.RegistrationScreened,
		p.registrar, "海选通过：沙箱 + 过拟合 + 样本外", at); err != nil {
		rec.RejectReason = fmt.Sprintf("lifecycle: %v", err)
		return rec
	}
	rec.Admitted = true
	return rec
}

// admit 是登记入口：**必须**带沙箱凭证，且凭证要绑定这条定义。
//
// 这是「跳过沙箱直接入库」的拦截点——凭证缺失或哈希不符即拒收，绝不因为
// 「反正调用方说验过了」就放行（D8 ⑤3 破坏腿）。
func (p *Pipeline) admit(c Candidate, att *Attestation, at time.Time) (*domain.FactorRegistration, error) {
	if att == nil {
		return nil, ErrSandboxNotRun
	}
	def, err := c.Definition()
	if err != nil {
		return nil, err
	}
	if att.ContentHash != def.VersionHash() {
		return nil, fmt.Errorf("%w: attestation %s vs definition %s", ErrAttestationMismatch, att.ContentHash, def.VersionHash())
	}
	reason := fmt.Sprintf("mined: source=%s generator=%s gen=%d trials=%d/%d",
		c.Provenance.SourceKind, c.Provenance.Generator, c.Provenance.Generation,
		c.Provenance.NumTrials, c.Provenance.FailedTrials)
	return p.book.Register(def, p.registrar, reason, at)
}

// Effective 解析某因子名当前应命中的版本（「用一条」的接线点）：新引用取
// 最新 active 版本，返回 (定义, 版本哈希, ok)。回滚语义继承 D4。
func (p *Pipeline) Effective(name cdom.FactorType) (domain.FactorDefinition, string, bool) {
	return p.book.ResolveEffective(name)
}
