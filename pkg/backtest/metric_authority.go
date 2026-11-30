package backtest

// V-12.P5：出数引擎的权威归属与口径戳（ADR-044 D1/D6）。
//
// ADR-044 D6 的硬约束：**同一时间只有一个权威引擎**。K3 之前日频引擎是生产
// 权威，事件内核只能以「显式双跑对照」出数，不得悄悄接管；K3 之后反过来。
// 本文件把这个约束编码成可校验的类型，而不是散落在各处的注释：
//
//   - `EngineStamp` 标识出数引擎（legacy 日频 / event 事件内核）；
//   - `AuthorityPhase` 决定「谁权威」；
//   - `MetricAuthority.Validate` 拒绝「非权威引擎未声明双跑就出数」；
//   - `Labels` 给指标补 `engine` / `metric_caliber_id` 两个标签，使「这组数
//     是哪个引擎、用哪版口径算的」随指标一起可追溯。
//
// 这里只提供「权威判定 + 标签」这一层，不侵入既有指标计算（metrics 仍只消费
// 组合权益，V-10.P5）；序列化侧把 `Labels()` 并进指标元数据即可。

import "fmt"

// EngineStamp 是出数引擎标识。
type EngineStamp string

const (
	// EngineLegacyDailyBar 是日频 bar 引擎（K3 前的生产权威）。
	EngineLegacyDailyBar EngineStamp = "legacy_daily_bar"
	// EngineEventKernel 是事件内核（K3 后的目标权威）。
	EngineEventKernel EngineStamp = "event_kernel"
)

// MetricCaliberID 是出数指标口径的版本标识。
//
// 口径（指标定义、费用口径联动、年化基数等）一改必须换号；跨口径指标不可直接
// 比较。它与 `pkg/execution.FeeCaliberID` 联动：指标内含费用时，两者都要记。
const MetricCaliberID = "ashare-metric-v1"

// AuthorityPhase 是权威归属阶段。
type AuthorityPhase string

const (
	// PhaseBeforeK3：K3 权威切换之前，日频引擎权威，事件内核只能对照。
	PhaseBeforeK3 AuthorityPhase = "k3_before"
	// PhaseAfterK3：K3 之后，事件内核权威。
	PhaseAfterK3 AuthorityPhase = "k3_after"
)

// Valid 报告阶段取值是否合法。
func (p AuthorityPhase) Valid() bool { return p == PhaseBeforeK3 || p == PhaseAfterK3 }

// AuthoritativeEngine 返回该阶段唯一的权威引擎。
func (p AuthorityPhase) AuthoritativeEngine() EngineStamp {
	if p == PhaseAfterK3 {
		return EngineEventKernel
	}
	return EngineLegacyDailyBar
}

// IsAuthoritative 报告 engine 在 phase 下是否为权威；未知阶段恒为 false。
func (p AuthorityPhase) IsAuthoritative(engine EngineStamp) bool {
	return p.Valid() && engine == p.AuthoritativeEngine()
}

// MetricAuthority 描述一次 run 的出数引擎、口径与双跑声明。
type MetricAuthority struct {
	// Engine 是本次出数的引擎。
	Engine EngineStamp
	// CaliberID 是出数口径版本。
	CaliberID string
	// DualRun 表示本次是非权威引擎的显式双跑对照（K3 前事件内核必须置 true）。
	DualRun bool
}

// NewMetricAuthority 构造一个带默认口径的出数归属声明。
func NewMetricAuthority(engine EngineStamp, dualRun bool) MetricAuthority {
	return MetricAuthority{Engine: engine, CaliberID: MetricCaliberID, DualRun: dualRun}
}

// Validate 校验本次出数在给定阶段是否合法：
//   - 阶段与引擎必须已知；
//   - 口径版本不得为空；
//   - 非权威引擎必须以显式双跑对照出数（DualRun=true），否则拒绝——这正是
//     「两套权威并行 / 悄悄接管」的防线。
func (a MetricAuthority) Validate(phase AuthorityPhase) error {
	if !phase.Valid() {
		return fmt.Errorf("backtest: 未知权威阶段 %q", phase)
	}
	switch a.Engine {
	case EngineLegacyDailyBar, EngineEventKernel:
	default:
		return fmt.Errorf("backtest: 未知引擎标识 %q", a.Engine)
	}
	if a.CaliberID == "" {
		return fmt.Errorf("backtest: 缺少 metric_caliber_id")
	}
	if !phase.IsAuthoritative(a.Engine) && !a.DualRun {
		return fmt.Errorf("backtest: 引擎 %q 在阶段 %q 非权威，必须以显式双跑对照(DualRun)出数，禁止悄悄接管权威",
			a.Engine, phase)
	}
	return nil
}

// Labels 返回随指标一起落盘的元数据标签（engine / metric_caliber_id）。
func (a MetricAuthority) Labels() map[string]string {
	return map[string]string{
		"engine":            string(a.Engine),
		"metric_caliber_id": a.CaliberID,
	}
}

// ── V-44.P3（E-V44-1 的事件引擎腿）：产物地位与同一 run 的单引擎约束 ──
//
// ADR-044 D1 的原文是「旧日频引擎产物只能标 reference/screening，不得进
// run_provenance 权威字段」。这句话若只写在文档里，就没人拦得住「把非权威引擎
// 的产物写进权威字段」——K3 切换前后各写一遍标注逻辑，很快就会出现两套口径。
// 这里把它收成两个可判定的函数：`Class` 决定产物地位，`ValidateRunMetrics`
// 拒绝同一 run 混用两个引擎的指标。

// ArtifactClass 是产物在出数体系里的地位。
type ArtifactClass string

const (
	// ArtifactAuthoritative 表示这条产物是该阶段唯一权威引擎算的，可进 V1 证据。
	ArtifactAuthoritative ArtifactClass = "authoritative"
	// ArtifactReference 表示这条产物只能作对照/参考，不得进 run_provenance 权威字段、
	// 不得作为 V1 证据。
	ArtifactReference ArtifactClass = "reference"
)

// Class 返回该出数声明在给定阶段应挂的产物地位。
//
// 地位**由阶段推导**，不由调用方自报：自报就会出现「事件内核在 K3 前声称自己
// 权威」的产物。非权威引擎即使声明了双跑，产物也一律是 reference。
func (a MetricAuthority) Class(phase AuthorityPhase) (ArtifactClass, error) {
	if err := a.Validate(phase); err != nil {
		return "", err
	}
	if phase.IsAuthoritative(a.Engine) {
		return ArtifactAuthoritative, nil
	}
	return ArtifactReference, nil
}

// ValidateRunMetrics 校验一次 run 的全部指标声明，并返回该 run 的引擎。
//
// 三条拒绝理由（ADR-044 D4/D6）：
//   - 一条都没有：没有指标声明的 run 无法回答「这些数是谁算的」；
//   - 任一条声明自身非法（非权威未双跑 / 缺口径 / 未知引擎）；
//   - 出现两个不同引擎：同一 run 混用两引擎指标，等于两套权威并行。
func ValidateRunMetrics(phase AuthorityPhase, items []MetricAuthority) (EngineStamp, error) {
	if len(items) == 0 {
		return "", fmt.Errorf("backtest: 一次 run 至少需要一条指标声明（否则无法回答「这组数是哪个引擎算的」）")
	}
	var engine EngineStamp
	for i, item := range items {
		if err := item.Validate(phase); err != nil {
			return "", fmt.Errorf("backtest: 第 %d 条指标声明非法: %w", i, err)
		}
		if engine == "" {
			engine = item.Engine
			continue
		}
		if item.Engine != engine {
			return "", fmt.Errorf(
				"backtest: 同一 run 不得混用两个引擎的指标（%q 与 %q）—— 混算后无法判断任一条指标出自哪个引擎，两套权威并行正是 ADR-044 D6 禁止的形态",
				engine, item.Engine)
		}
	}
	return engine, nil
}
