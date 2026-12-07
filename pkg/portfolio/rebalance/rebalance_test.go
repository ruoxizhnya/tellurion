// 三跳链的行为判据：身份 / fail-closed / 排序 / 原因一致 / 意图身份 / 账本只追加。
//
// 本文件全部通过**导出 API**（`Build` / `Record` / `WithRejections`）验证，
// 不碰内部实现——判据要能钉住「行为」，不是钉住「写法」。
package rebalance_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"

	"tellurion/pkg/decision"
	"tellurion/pkg/domain"
	"tellurion/pkg/portfolio/rebalance"
	"tellurion/pkg/risk"
)

// mustBuild 断言 Build 成功并返回产物。
func mustBuild(t *testing.T, in rebalance.Input) (cport.RebalanceDecision, []risk.OrderIntent) {
	t.Helper()
	d, intents, err := rebalance.Build(in)
	if err != nil {
		t.Fatalf("Build 失败：%v", err)
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("决策不合法：%v", err)
	}
	return d, intents
}

// mustFailClosed 断言 Build 产出「带指定 failure_reason、无任何可执行腿」的决策。
func mustFailClosed(t *testing.T, in rebalance.Input, want cport.FailureReason) cport.RebalanceDecision {
	t.Helper()
	d, intents, err := rebalance.Build(in)
	if err != nil {
		t.Fatalf("fail-closed 不该返回 error，得到：%v", err)
	}
	// 「失败决策不得带可执行腿」先判：它是三态边界的第一条，红的时候必须
	// 直接说「多出了腿」，而不是被 failure_reason 的取值挡在前面。
	if d.Orders == nil {
		t.Fatalf("orders 必须是空数组而不是 nil（canonical 规则 6）")
	}
	if len(d.Orders) != 0 {
		t.Fatalf("失败决策不得带可执行腿，得到 %d 条：%+v", len(d.Orders), d.Orders)
	}
	if len(intents) != 0 {
		t.Fatalf("失败决策不得产订单意图，得到 %d 条：%+v", len(intents), intents)
	}
	if d.FailureReason != want {
		t.Fatalf("failure_reason = %q，期望 %q", d.FailureReason, want)
	}
	// 契约 `RebalanceDecision.Validate` 要求 definition_hash / policy_hash **恒**为
	// 64 hex，因此 `missing_definition` / `missing_policy` 这两类失败决策在契约侧
	// 本身就「不合法」——这是契约与设计 §4.2 #1/#2 的既定冲突（登记在报告里）。
	// 其余失败原因必须同时满足契约。
	if isLowerHex(in.DefinitionHash, 64) && isLowerHex(in.PolicyHash, 64) {
		if err := d.Validate(); err != nil {
			t.Fatalf("失败决策本身仍必须合法：%v", err)
		}
	}
	if d.ContentHash == "" {
		t.Fatalf("失败决策也必须有 content_hash（否则账本无法判定字节）")
	}
	return d
}

func isLowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// TestRebalanceIdentity 钉住：32 位小写 hex、同输入两次同 ID、不同 run 不同 ID。
func TestRebalanceIdentity(t *testing.T) {
	first, firstIntents := mustBuild(t, goldenInput())
	if !isLowerHex(first.DecisionID, 32) {
		t.Fatalf("decision_id=%q 不是 32 位小写 hex", first.DecisionID)
	}
	if !isLowerHex(first.ContentHash, 64) {
		t.Fatalf("content_hash=%q 不是 64 位小写 hex", first.ContentHash)
	}

	second, secondIntents := mustBuild(t, goldenInput())
	if first.DecisionID != second.DecisionID {
		t.Fatalf("同输入两次得到不同 decision_id：%q vs %q", first.DecisionID, second.DecisionID)
	}
	if first.ContentHash != second.ContentHash {
		t.Fatalf("同输入两次得到不同 content_hash：%q vs %q", first.ContentHash, second.ContentHash)
	}
	if len(firstIntents) != len(secondIntents) {
		t.Fatalf("同输入两次的订单意图条数不同：%d vs %d", len(firstIntents), len(secondIntents))
	}
	for i := range firstIntents {
		if firstIntents[i].OrderID != secondIntents[i].OrderID {
			t.Fatalf("intents[%d].OrderID 同输入两次不同：%q vs %q",
				i, firstIntents[i].OrderID, secondIntents[i].OrderID)
		}
	}

	other := goldenInput()
	other.RunID = "run-golden-0002"
	third, _ := mustBuild(t, other)
	if third.DecisionID == first.DecisionID {
		t.Fatalf("不同 run 得到同一个 decision_id=%q（run 必须在身份里）", first.DecisionID)
	}
	if third.ContentHash == first.ContentHash {
		t.Fatalf("不同 run 得到同一个 content_hash=%q", first.ContentHash)
	}
}

// TestRebalanceMissingDefinition 钉住 definition_hash 缺失/非法 ⇒ missing_definition，
// 且它**先于** missing_policy 报出（表序从上到下）。
func TestRebalanceMissingDefinition(t *testing.T) {
	in := goldenInput()
	in.DefinitionHash = ""
	in.PolicyHash = "" // 两个都缺：先报 definition
	d := mustFailClosed(t, in, cport.FailureReasonMissingDefinition)

	malformed := goldenInput()
	malformed.DefinitionHash = "not-a-hash"
	mustFailClosed(t, malformed, cport.FailureReasonMissingDefinition)

	if !d.FailureReason.Valid() {
		t.Fatalf("missing_definition 不在冻结词表里")
	}
}

// TestRebalanceMissingPolicy 钉住 policy_hash 缺失 ⇒ missing_policy。
func TestRebalanceMissingPolicy(t *testing.T) {
	in := goldenInput()
	in.PolicyHash = ""
	mustFailClosed(t, in, cport.FailureReasonMissingPolicy)

	malformed := goldenInput()
	malformed.PolicyHash = strings.Repeat("Z", 64) // 大写不是小写 hex
	mustFailClosed(t, malformed, cport.FailureReasonMissingPolicy)
}

// TestRebalanceWeightSumExceedsOne 钉住 Σ 目标/当前 > 1 ⇒ weight_sum_exceeds_one，
// 且它先于 universe_empty 报出。
func TestRebalanceWeightSumExceedsOne(t *testing.T) {
	overTarget := goldenInput()
	overTarget.Target = []cdom.TargetHolding{
		{Symbol: "600000", Weight: 0.5},
		{Symbol: "000001", Weight: 0.55},
	}
	overTarget.TargetCashRatio = 0
	mustFailClosed(t, overTarget, cport.FailureReasonWeightSumExceedsOne)

	overCurrent := goldenInput()
	overCurrent.Current = []cdom.TargetHolding{
		{Symbol: "600000", Weight: 0.6},
		{Symbol: "000001", Weight: 0.5},
	}
	overCurrent.CurrentCashRatio = 0
	mustFailClosed(t, overCurrent, cport.FailureReasonWeightSumExceedsOne)

	// 目标为空 + 现金 0（单看是 universe_empty），但当前权重和已 > 1 ⇒ 先报权重和。
	precedence := goldenInput()
	precedence.Target = nil
	precedence.TargetCashRatio = 0
	precedence.Current = []cdom.TargetHolding{
		{Symbol: "600000", Weight: 0.6},
		{Symbol: "000001", Weight: 0.5},
	}
	precedence.CurrentCashRatio = 0
	precedence.PolicyReasons = nil
	mustFailClosed(t, precedence, cport.FailureReasonWeightSumExceedsOne)

	// 边界：Σ 恰好 = 1（满仓，现金 0）不算超——「> 1+1e-9」才报。
	exactlyOne := goldenInput()
	exactlyOne.Target = []cdom.TargetHolding{
		{Symbol: "600000", Weight: 0.5},
		{Symbol: "000001", Weight: 0.5},
	}
	exactlyOne.TargetCashRatio = 0
	exactlyOne.PolicyReasons = []cport.LegReason{
		{Symbol: "000001", Reason: cport.LegReasonIncrease},
		{Symbol: "002594", Reason: cport.LegReasonClose},
		{Symbol: "600000", Reason: cport.LegReasonIncrease},
	}
	d, _ := mustBuild(t, exactlyOne)
	if d.FailureReason != cport.FailureReasonNone {
		t.Fatalf("Σ = 1 却报 failure_reason=%q", d.FailureReason)
	}
}

// TestRebalanceUniverseEmpty 是 universe_empty 行（目标为空 + 现金 0）。
func TestRebalanceUniverseEmpty(t *testing.T) {
	in := goldenInput()
	in.Target = nil
	in.TargetCashRatio = 0
	in.PolicyReasons = nil
	mustFailClosed(t, in, cport.FailureReasonUniverseEmpty)
}

// TestRebalanceEmptyTarget 是 empty_target 行（目标为空 + 现金 < 1）。
func TestRebalanceEmptyTarget(t *testing.T) {
	in := goldenInput()
	in.Target = nil
	in.TargetCashRatio = 0.5
	in.PolicyReasons = nil
	mustFailClosed(t, in, cport.FailureReasonEmptyTarget)
}

// TestRebalanceNoPrice 钉住「需调整的标的无正价格」⇒ no_price，整笔不产出。
func TestRebalanceNoPrice(t *testing.T) {
	missing := goldenInput()
	delete(missing.Prices, "300750")
	mustFailClosed(t, missing, cport.FailureReasonNoPrice)

	zero := goldenInput()
	zero.Prices["300750"] = 0
	mustFailClosed(t, zero, cport.FailureReasonNoPrice)

	// 无价判定只针对**需调整**的标的：不调仓的标的没有价格也不影响决策。
	untouched := goldenInput()
	delete(untouched.Prices, "600000") // 600000 的 Δ = 0
	d, _ := mustBuild(t, untouched)
	if d.FailureReason != cport.FailureReasonNone {
		t.Fatalf("不调仓标的无价却报 failure_reason=%q", d.FailureReason)
	}
}

// TestRebalanceTurnoverExceededNoPartial 钉住换手超限 ⇒ 整笔不执行，
// **不许只截断部分腿**。
func TestRebalanceTurnoverExceededNoPartial(t *testing.T) {
	in := goldenInput()
	in.MaxTurnover = 0.05 // est_turnover = 0.1252 > 0.05
	d := mustFailClosed(t, in, cport.FailureReasonTurnoverExceeded)

	// 失败决策把估计值留在案上（事实），但绝不带腿。
	if d.EstTurnover != 0.1252 {
		t.Fatalf("est_turnover = %v，期望 0.1252（失败原因要可审计）", d.EstTurnover)
	}
	if len(d.Orders) != 0 {
		t.Fatalf("换手超限必须整笔不执行，得到 %d 条腿：%+v", len(d.Orders), d.Orders)
	}
	if len(d.Reasons) != 0 {
		t.Fatalf("换手超限的决策不产出逐标的腿原因（原因由 failure_reason 承载），得到：%+v", d.Reasons)
	}
}

// TestRebalanceOrdersSorted 钉住 `orders` 按 symbol 升序，且**不依赖 map 遍历序**。
func TestRebalanceOrdersSorted(t *testing.T) {
	// 输入顺序故意反着给：输出顺序只能来自排序。
	in := goldenInput()
	reversed := make([]cdom.TargetHolding, 0, len(in.Target))
	for i := len(in.Target) - 1; i >= 0; i-- {
		reversed = append(reversed, in.Target[i])
	}
	in.Target = reversed

	var previous []cport.OrderLeg
	for round := 0; round < 20; round++ {
		d, _ := mustBuild(t, in)
		for i := 1; i < len(d.Orders); i++ {
			if d.Orders[i].Symbol <= d.Orders[i-1].Symbol {
				t.Fatalf("第 %d 轮：orders 未按 symbol 升序：%q 不大于 %q（%+v）",
					round, d.Orders[i].Symbol, d.Orders[i-1].Symbol, d.Orders)
			}
		}
		if previous != nil {
			if len(d.Orders) != len(previous) {
				t.Fatalf("第 %d 轮：orders 条数漂移 %d → %d", round, len(previous), len(d.Orders))
			}
			for i := range previous {
				if d.Orders[i] != previous[i] {
					t.Fatalf("第 %d 轮：orders[%d] 漂移 %+v → %+v（顺序不许来自 map 遍历）",
						round, i, previous[i], d.Orders[i])
				}
			}
		}
		previous = d.Orders
	}
}

// TestRebalanceReasonsConsistent 钉住「policy 的逐标的原因只作校验」：
// 缺 / 多 / 编码不符 / `hold_in_band` 与 Δ 矛盾一律 ErrReasonsInconsistent。
func TestRebalanceReasonsConsistent(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(in *rebalance.Input)
	}{
		{
			name: "hold_in_band 与 Δ 矛盾",
			mutate: func(in *rebalance.Input) {
				// 000001 的实际 Δ = +0.05，policy 却说「在缓冲带内不动」。
				in.PolicyReasons[0] = cport.LegReason{Symbol: "000001", Reason: cport.LegReasonHoldInBand}
			},
		},
		{
			name: "编码不符",
			mutate: func(in *rebalance.Input) {
				in.PolicyReasons[0] = cport.LegReason{Symbol: "000001", Reason: cport.LegReasonReduce}
			},
		},
		{
			name: "缺 symbol",
			mutate: func(in *rebalance.Input) {
				in.PolicyReasons = in.PolicyReasons[1:] // 丢掉 000001
			},
		},
		{
			name: "多 symbol",
			mutate: func(in *rebalance.Input) {
				in.PolicyReasons = append(in.PolicyReasons,
					cport.LegReason{Symbol: "999999", Reason: cport.LegReasonOpen})
			},
		},
		{
			name: "重复 symbol",
			mutate: func(in *rebalance.Input) {
				in.PolicyReasons = append(in.PolicyReasons,
					cport.LegReason{Symbol: "000001", Reason: cport.LegReasonIncrease})
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := goldenInput()
			tc.mutate(&in)
			_, intents, err := rebalance.Build(in)
			if !errors.Is(err, rebalance.ErrReasonsInconsistent) {
				t.Fatalf("err = %v，期望 ErrReasonsInconsistent", err)
			}
			if intents != nil {
				t.Fatalf("原因不一致时不得产订单意图，得到 %+v", intents)
			}
		})
	}
}

// TestRebalanceAsOfRejectsNonUTCAndNanos 钉住 as_of 的时区与秒级纪律。
func TestRebalanceAsOfRejectsNonUTCAndNanos(t *testing.T) {
	cases := []struct {
		name string
		asOf time.Time
	}{
		{name: "本地时区", asOf: time.Date(2026, 12, 7, 8, 0, 0, 0, time.FixedZone("CST", 8*3600))},
		{name: "带纳秒", asOf: time.Date(2026, 12, 7, 0, 0, 0, 500, time.UTC)},
		{name: "零值", asOf: time.Time{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := goldenInput()
			in.AsOf = tc.asOf
			_, _, err := rebalance.Build(in)
			if !errors.Is(err, rebalance.ErrAsOfInvalid) {
				t.Fatalf("err = %v，期望 ErrAsOfInvalid", err)
			}
		})
	}
}

// TestRebalanceRequiresPositiveNav 钉住「Nav 非正/非有限」是请求级拒绝。
func TestRebalanceRequiresPositiveNav(t *testing.T) {
	for _, nav := range []float64{0, -1} {
		in := goldenInput()
		in.Nav = nav
		if _, _, err := rebalance.Build(in); !errors.Is(err, rebalance.ErrInputInvalid) {
			t.Fatalf("nav=%v 的 err = %v，期望 ErrInputInvalid", nav, err)
		}
	}
}

// TestOrderIntentCarriesDecisionID 钉住「订单 → 决策」这条边的唯一生成点。
func TestOrderIntentCarriesDecisionID(t *testing.T) {
	d, intents := mustBuild(t, goldenInput())
	if len(intents) == 0 {
		t.Fatalf("golden 输入必须产订单意图")
	}
	seen := map[string]struct{}{}
	for i, intent := range intents {
		if intent.DecisionID != d.DecisionID {
			t.Fatalf("intents[%d].DecisionID = %q，期望 %q", i, intent.DecisionID, d.DecisionID)
		}
		if intent.RunID != d.RunID {
			t.Fatalf("intents[%d].RunID = %q，期望 %q", i, intent.RunID, d.RunID)
		}
		if !isLowerHex(intent.OrderID, 32) {
			t.Fatalf("intents[%d].OrderID=%q 不是 32 位小写 hex（幂等键必须内容派生）", i, intent.OrderID)
		}
		if _, dup := seen[intent.OrderID]; dup {
			t.Fatalf("intents[%d].OrderID=%q 重复（一标的一腿，幂等键必须唯一）", i, intent.OrderID)
		}
		seen[intent.OrderID] = struct{}{}
		if !intent.Ts.Equal(goldenInput().AsOf) {
			t.Fatalf("intents[%d].Ts = %s，期望 as_of", i, intent.Ts)
		}
		if intent.OrderType != domain.OrderTypeMarket {
			t.Fatalf("intents[%d].OrderType = %q，期望 %q", i, intent.OrderType, domain.OrderTypeMarket)
		}
		if intent.Price != 0 {
			t.Fatalf("市价单的 Price 必须是 0，得到 %v", intent.Price)
		}
		if intent.Symbol == "" {
			t.Fatalf("intents[%d].Symbol 为空", i)
		}
	}
	// side 映射：买 → long，卖 → close。
	for _, intent := range intents {
		switch intent.Symbol {
		case "002594": // 清仓腿
			if intent.Side != cdom.DirectionClose {
				t.Fatalf("卖出腿的 Side = %q，期望 %q", intent.Side, cdom.DirectionClose)
			}
		default:
			if intent.Side != cdom.DirectionLong {
				t.Fatalf("买入腿 %s 的 Side = %q，期望 %q", intent.Symbol, intent.Side, cdom.DirectionLong)
			}
		}
	}
}

// TestOrderIntentLotsRoundedTo100 钉住 A 股整手：向下取整到 100 的倍数，
// 不足一手（0 股）不产意图。
func TestOrderIntentLotsRoundedTo100(t *testing.T) {
	d, intents := mustBuild(t, goldenInput())

	wantQty := map[string]float64{"000001": 6200, "002594": 5000, "300750": 1000}
	for _, intent := range intents {
		want, ok := wantQty[intent.Symbol]
		if !ok {
			t.Fatalf("多出预期之外的订单意图：%+v", intent)
		}
		if intent.Qty != want {
			t.Fatalf("%s 的 Qty = %v，期望 %v", intent.Symbol, intent.Qty, want)
		}
		if int(intent.Qty)%100 != 0 {
			t.Fatalf("%s 的 Qty = %v 不是 100 的整数倍", intent.Symbol, intent.Qty)
		}
	}
	if len(intents) != len(wantQty) {
		t.Fatalf("订单意图 %d 条，期望 %d 条", len(intents), len(wantQty))
	}
	for _, intent := range intents {
		if intent.Symbol == "601318" {
			t.Fatalf("601318 的 |Δw|*Nav/price = 8 股，不足一手，不得产订单意图")
		}
	}
	// 腿还在决策里（决策说「要调」，只是这一腿凑不满一手——记录在报告里，不记 rejected）。
	found := false
	for _, leg := range d.Orders {
		if leg.Symbol == "601318" {
			found = true
		}
	}
	if !found {
		t.Fatalf("601318 的腿不应从决策里消失（它只是不产订单意图）")
	}
}

// TestDecisionLedgerAppendOnly 钉住账本只追加：同 ID 第二次 ⇒ ErrLedgerDuplicate，
// 账本仍只有一条。
func TestDecisionLedgerAppendOnly(t *testing.T) {
	d, _ := mustBuild(t, goldenInput())
	ledger := decision.NewMemoryLedger()
	ctx := context.Background()

	if err := rebalance.Record(ctx, ledger, d, "把主动基金换成等权目标"); err != nil {
		t.Fatalf("第一次 Record 失败：%v", err)
	}
	err := rebalance.Record(ctx, ledger, d, "第二次（应被拒）")
	if !errors.Is(err, decision.ErrLedgerDuplicate) {
		t.Fatalf("第二次 Record 的 err = %v，期望 ErrLedgerDuplicate", err)
	}
	if ids := ledger.IDs(); len(ids) != 1 {
		t.Fatalf("账本有 %d 条记录，期望 1 条：%v", len(ids), ids)
	}
	rec, ok, err := ledger.Get(ctx, d.DecisionID)
	if err != nil {
		t.Fatalf("Get 失败：%v", err)
	}
	if !ok {
		t.Fatalf("账本里找不到 decision_id=%q", d.DecisionID)
	}
	if rec.Hypothesis != "把主动基金换成等权目标" {
		t.Fatalf("账本里存的 hypothesis = %q，期望第一次写入的原值（只追加，不覆盖）", rec.Hypothesis)
	}
	if rec.AsOf.Format(time.RFC3339) != d.AsOf {
		t.Fatalf("账本 as_of = %s，期望 %s", rec.AsOf.Format(time.RFC3339), d.AsOf)
	}

	// 失败决策同样可入账（「哪笔被拒、为什么」也是决策）。
	// 换一个 run：`decision_id` 的字段集是 (run, definition, policy, as_of, from, target)，
	// 只改 MaxTurnover 得到的仍是同一个决策身份（设计 §5.5 不变量 3：同 ID 幂等）。
	failed := goldenInput()
	failed.RunID = "run-golden-0001-fail"
	failed.MaxTurnover = 0.05
	failedDecision := mustFailClosed(t, failed, cport.FailureReasonTurnoverExceeded)
	if err := rebalance.Record(ctx, ledger, failedDecision, "换手超限，整笔不执行"); err != nil {
		t.Fatalf("失败决策入账失败：%v", err)
	}
	if ids := ledger.IDs(); len(ids) != 2 {
		t.Fatalf("账本有 %d 条记录，期望 2 条（成功 + 失败）：%v", len(ids), ids)
	}
}

// TestWithRejectionsImmutable 钉住风控回写：不改入参、`rejected` 按 leg_index 升序、
// 回写后 `content_hash` 重算。
func TestWithRejectionsImmutable(t *testing.T) {
	d, _ := mustBuild(t, goldenInput())
	before := d
	beforeHash := d.ContentHash

	rejected := []cport.RiskRejection{
		{LegIndex: 2, Gate: "gate-liquidity", Reason: "当日成交量不足"},
		{LegIndex: 0, Gate: "gate-price-limit", Reason: "涨停不可买"},
	}
	out, err := rebalance.WithRejections(d, rejected)
	if err != nil {
		t.Fatalf("WithRejections 失败：%v", err)
	}
	if out.ContentHash == beforeHash {
		t.Fatalf("回写后 content_hash 未重算（rejected 在 canonical 里）")
	}
	if len(out.Rejected) != 2 || out.Rejected[0].LegIndex != 0 || out.Rejected[1].LegIndex != 2 {
		t.Fatalf("rejected 未按 leg_index 升序：%+v", out.Rejected)
	}
	if out.Rejected[0].Gate != "gate-price-limit" {
		t.Fatalf("同一 leg_index 之外的次序被打乱：%+v", out.Rejected)
	}
	// 入参不许被改。
	if len(d.Rejected) != 0 || d.ContentHash != beforeHash {
		t.Fatalf("入参被改写：rejected=%+v content_hash=%q", d.Rejected, d.ContentHash)
	}
	for i := range before.Orders {
		if d.Orders[i] != before.Orders[i] {
			t.Fatalf("入参 orders 被改写：%+v", d.Orders)
		}
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("回写后的决策不合法：%v", err)
	}

	// 指向不存在的腿 ⇒ 拒绝（fail-closed，不做「越界当忽略」）。
	if _, err := rebalance.WithRejections(d, []cport.RiskRejection{{LegIndex: 9, Gate: "g", Reason: "r"}}); !errors.Is(err, rebalance.ErrRejectionInvalid) {
		t.Fatalf("越界 leg_index 的 err = %v，期望 ErrRejectionInvalid", err)
	}
	// 空 gate / 空 reason 同样拒绝。
	if _, err := rebalance.WithRejections(d, []cport.RiskRejection{{LegIndex: 0, Gate: " ", Reason: "r"}}); !errors.Is(err, rebalance.ErrRejectionInvalid) {
		t.Fatalf("空 gate 的 err = %v，期望 ErrRejectionInvalid", err)
	}
}
