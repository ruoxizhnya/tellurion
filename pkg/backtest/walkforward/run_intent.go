package walkforward

// CORE-V2-OOS-GAP-ZERO-DIRECT-CALL · 运行口径的显式表态（2026-12-01）。
//
// 缺陷现场：两条 HTTP 入口都强制显式 `purge_embargo`（缺字段 400、合计 0 400），
// 锁层也拒 gap 全零；但**进程内直调** `RunWalkForward` 仍可传 gap=0 跑出一份
// 没有隔离带的 walk-forward 报告，而这份报告与「有隔离带」的报告**同形**——
// `domain.WalkForwardReport` 在 contracts 仓，不带任何样本外标记，OOS 有效性
// 只存在于入口层的 `leakage_control` 自证块（`cmd/analysis/walkforward_leakage.go`、
// `pkg/backtest/batch/leakage.go`）。于是脚本 / 将来的批量入口只要绕过 HTTP
// 自建请求，就能拿到一份「看起来正常」的样本外结论。
//
// 裁决：零在这两条路径上不是同一个语义，不能一刀切。
//   - **运行路径的零** = 「没配隔离带，照样能跑」——历史相邻切分是研究批的
//     正当用法，禁掉它会把研究批误伤（V-27.P2 的失败条件只针对「当样本外
//     证据」，不是「不许跑」）；
//   - **证据路径的零** = 「gap=0 却签发样本外结论」——必须拒，且要点名
//     `purge_days`/`embargo_days`。
//
// 落地方式：把「本次运行会不会被当成样本外证据」做成**调用方必须显式表态**的
// 参数，而不是让零值默认成任意一边。`RunIntent` 的字段不导出，只能由
// `ResearchRun()` / `OOSevidenceRun()` 构造，零值（未表态）在入口即报错 ——
// 与 `NewTurnoverBudget` 拒 nil、`GateOrderIdentity` 强制表态同一条纪律：
// 缺了却长得像有，是这一轮反复在杀的失败模式。
//
// 证据批的 gap 判定只在这里一处：`OOSevidenceRun()` + 未配置/合计 0 ⇒ 报错。
// **不代填默认 gap**（默认值不知道策略的标签跨度，等于凭空虚造一个隔离带），
// 也不把研究批的「未配置」改写成某个数字。

import "fmt"

// RunIntent 是「这次运行会不会被用来签发样本外结论」的显式表态。
//
// 零值不成立：`RunIntent{}`（以及从 JSON 反序列化得到的零值）在入口直接报错。
// 字段不导出 ⇒ 进程外无法伪造，也没有「默认成某一边」的空间。
type RunIntent struct {
	stated   bool
	evidence bool
}

// ResearchRun 声明「研究批」：允许 gap=0（未配置 ⇒ 历史相邻切分），
// 本次报告**不得**当作样本外证据。
func ResearchRun() RunIntent { return RunIntent{stated: true} }

// OOSevidenceRun 声明「证据批」：本次运行会签发/复判测试窗锁并对外给出样本外
// 结论，因此必须带隔离带（purge+embargo 合计 ≥1 个交易日）。
func OOSevidenceRun() RunIntent { return RunIntent{stated: true, evidence: true} }

// Evidence 报告本次表态是否为证据批（入口层据此决定是否签发锁 / 写 oos_valid）。
func (i RunIntent) Evidence() bool { return i.evidence }

// String 用于日志与错误信息，三种状态各有名字（未表态不落成空串）。
func (i RunIntent) String() string {
	switch {
	case !i.stated:
		return "unstated"
	case i.evidence:
		return "oos_evidence"
	default:
		return "research"
	}
}

// validate 在取数与切窗之前判口径。
//
// 证据批的两条拒绝都点名到字段，并且明说「不代填默认 gap」——否则下一个人
// 会把「补个 5 就行」当成修法，而那正是又造了一个凭空默认。
func (i RunIntent) validate(gap *PurgeEmbargoSpec) error {
	if !i.stated {
		return fmt.Errorf("walk-forward: 必须显式声明本次运行口径（research 或 oos_evidence），不得依赖零值默认 —— " +
			"报告本身不带样本外标记，不表态的直调会与证据报告同形；" +
			"研究批请用 walkforward.ResearchRun()，会签发样本外结论的请用 walkforward.OOSevidenceRun()")
	}
	if !i.evidence {
		return nil
	}
	if gap == nil {
		return fmt.Errorf("walk-forward: 本次运行声明为样本外证据（oos_evidence），但没有隔离带（purge_embargo 未配置）—— " +
			"purge_days/embargo_days 合计必须 ≥1 个交易日；没有隔离带的报告不能当样本外证据（V-27.P2）。" +
			"本层不代填默认 gap：隔离带取决于策略的标签跨度，默认值无法自证")
	}
	if gap.Gap() < 1 {
		return fmt.Errorf("walk-forward: 本次运行声明为样本外证据（oos_evidence），但 purge_days=%d embargo_days=%d 合计为 0 —— "+
			"gap=0 的证据批不允许（训练末尾紧贴测试开头 = 没有隔离带）；请给出合计 ≥1 的交易日数。"+
			"本层不代填默认 gap", gap.PurgeDays, gap.EmbargoDays)
	}
	return nil
}
