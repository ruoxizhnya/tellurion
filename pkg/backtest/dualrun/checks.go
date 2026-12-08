package dualrun

// checks.go 是「开跑之前」的拒入判据：spec / 容差表 / 日序 / 两链身份与口径。
//
// 这里的每一条都返回 error（不落任何日账）：它们是**调用方或装配**的问题，
// 不是运行结论。运行结论（口径不一致也算）走 Result —— 区别在于：口径不一致时
// 我们连一天都不跑，但要把「为什么拒比」原样交回控制面落账。

import (
	"fmt"
	"strings"
	"time"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
)

// dateLayout 是窗口与日序的日期口径（与 contracts 一致：`YYYY-MM-DD`，不带时区）。
const dateLayout = "2006-01-02"

// checkToleranceRef 断言 `spec.tolerance_ref` 真的点名了这张容差表（id + content_hash）。
//
// 容差表是「差异在声明容差内」的唯一依据（D-3）：spec 指到别的表（或只指到 id 不指
// hash）时，比较用的阈值与注册时冻结的不是同一份 —— 那种差异结论不可复核。
func checkToleranceRef(spec cdualrun.Spec, tolerance cdualrun.Tolerance) error {
	ref := spec.ToleranceRef
	if !strings.Contains(ref, tolerance.ToleranceID) {
		return fmt.Errorf("dualrun: spec.tolerance_ref=%q 没有点名容差表 id %q（比较阈值必须与注册时冻结的是同一份）", ref, tolerance.ToleranceID)
	}
	if !strings.Contains(ref, tolerance.ContentHash) {
		return fmt.Errorf("dualrun: spec.tolerance_ref=%q 没有带上容差表的 content_hash %q（容差表改值必换 hash，ref 不换就是比了另一张表）", ref, tolerance.ContentHash)
	}
	return nil
}

// checkDays 断言日序落在窗口闭区间内、严格升序、无重复。
//
// 日序由调用方按交易日历展开（日历在 orchestration / data 侧）；core 只拒绝
// 「窗口外的日子」与「乱序重复的日子」—— 乱序会产出回退的日账，重复会产出两行
// 同一天（`(dual_run_id, trading_day)` 唯一是控制面的约束，本包先在地挡住）。
func checkDays(spec cdualrun.Spec, days []string) error {
	if len(days) == 0 {
		return fmt.Errorf("dualrun: days 为空 —— 一轮双跑至少要有一个交易日（不按周窗口自己扩日历）")
	}
	start, err := time.Parse(dateLayout, spec.WindowStart)
	if err != nil {
		return fmt.Errorf("dualrun: window_start=%q 无法解析：%w", spec.WindowStart, err)
	}
	end, err := time.Parse(dateLayout, spec.WindowEnd)
	if err != nil {
		return fmt.Errorf("dualrun: window_end=%q 无法解析：%w", spec.WindowEnd, err)
	}
	var previous time.Time
	for i, day := range days {
		parsed, err := time.Parse(dateLayout, day)
		if err != nil || parsed.Format(dateLayout) != day {
			return fmt.Errorf("dualrun: days[%d]=%q 必须是规范写法的 YYYY-MM-DD 日期", i, day)
		}
		if parsed.Before(start) || parsed.After(end) {
			return fmt.Errorf("dualrun: days[%d]=%s 落在窗口 [%s, %s] 之外", i, day, spec.WindowStart, spec.WindowEnd)
		}
		if i > 0 && !parsed.After(previous) {
			return fmt.Errorf("dualrun: days 必须严格升序且不重复（days[%d]=%s 不晚于前一日 %s）", i, day, days[i-1])
		}
		previous = parsed
	}
	return nil
}

// checkChainInputs 断言两条链填在各自的位上（候选位只收 candidate，权威位只收 authority）。
func checkChainInputs(in Input) error {
	if in.Candidate.Chain != ChainCandidate {
		return fmt.Errorf("dualrun: candidate 位的 chain=%q（要求 %q）—— 两条链的身份不得互换", in.Candidate.Chain, ChainCandidate)
	}
	if in.Authority.Chain != ChainAuthority {
		return fmt.Errorf("dualrun: authority 位的 chain=%q（要求 %q）—— 两条链的身份不得互换", in.Authority.Chain, ChainAuthority)
	}
	return nil
}

// caliberProblems 逐项比对「两条链实际生效的口径」与 spec 里注册的那一份。
//
// 比对是**双向**的：每条链都要等于 spec（因此两条链之间也自动相等）。只比两条链之间
// 是否互等是不够的 —— 两链一起跑偏（例如都用了旧成本表）时互等成立，但那不是 spec
// 注册的口径。
func caliberProblems(in Input) []string {
	var problems []string
	add := func(chain Chain, field, specValue, actual string) {
		if actual != specValue {
			problems = append(problems, fmt.Sprintf("%s.%s（spec=%q，%s 链实际=%q）", field, chain, specValue, chain, actual))
		}
	}
	compare := func(chain Chain, input ChainInput) {
		add(chain, "calendar_ref", in.Spec.CalendarRef, input.Caliber.CalendarRef)
		add(chain, "universe_ref", in.Spec.UniverseRef, input.Caliber.UniverseRef)
		add(chain, "cost_model_ref", in.Spec.CostModelRef, input.Caliber.CostModelRef)
		add(chain, "risk_policy_ref", in.Spec.RiskPolicyRef, input.Caliber.RiskPolicyRef)
		add(chain, "baseline_ref", in.Spec.BaselineRef, input.Caliber.BaselineRef)
		add(chain, "shadow_spec_hash", in.Spec.ShadowSpecHash, input.Caliber.ShadowSpecHash)
	}
	compare(ChainCandidate, in.Candidate)
	compare(ChainAuthority, in.Authority)

	// 链身份本身：候选策略定义 / 候选 paper / 权威定义 —— 与口径同一批拒比。
	if in.Candidate.DefinitionHash != in.Spec.CandidateDefinitionHash {
		problems = append(problems, fmt.Sprintf(
			"candidate_definition_hash（spec=%q，candidate 链实际=%q）",
			in.Spec.CandidateDefinitionHash, in.Candidate.DefinitionHash))
	}
	if in.Candidate.PaperID != in.Spec.CandidatePaperID {
		problems = append(problems, fmt.Sprintf(
			"candidate_paper_id（spec=%q，candidate 链实际=%q）",
			in.Spec.CandidatePaperID, in.Candidate.PaperID))
	}
	if in.Authority.DefinitionHash != in.Spec.AuthorityDefinitionHash {
		problems = append(problems, fmt.Sprintf(
			"authority_definition_hash（spec=%q，authority 链实际=%q）",
			in.Spec.AuthorityDefinitionHash, in.Authority.DefinitionHash))
	}
	return problems
}
