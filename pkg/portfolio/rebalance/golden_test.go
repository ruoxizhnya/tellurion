// golden_test.go 钉死固定输入 → 固定 `content_hash` / `orders` 字面量。
//
// 任何人改字段序、域标签、浮点归一或换手/成本口径，这里必须先红——
// 这正是「两份实现 = 第二权威」的护栏（设计 §3.4）。
package rebalance_test

import (
	"strings"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"

	"tellurion/pkg/domain"
	"tellurion/pkg/portfolio/policy"
	"tellurion/pkg/portfolio/rebalance"
)

// goldenInput 是 golden 用的固定输入（覆盖：开/加/减/清 四类腿 + 一条不足一手
// 的腿 + 一条落入缓冲带的腿）。
//
// `Target` / `Current` 故意**不按 symbol 排序**给出：输出顺序只能由本包的排序
// 决定，不能继承输入的先后。
func goldenInput() rebalance.Input {
	return rebalance.Input{
		RunID:               "run-golden-0001",
		AsOf:                time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		DefinitionHash:      strings.Repeat("1", 64),
		PolicyHash:          strings.Repeat("2", 64),
		DatasetSnapshotHash: strings.Repeat("3", 64),
		InfoSetHash:         strings.Repeat("4", 64),
		Current: []cdom.TargetHolding{
			{Symbol: "002594", Weight: 0.10},
			{Symbol: "600000", Weight: 0.30},
			{Symbol: "000001", Weight: 0.20},
		},
		CurrentCashRatio: 0.40,
		Target: []cdom.TargetHolding{
			{Symbol: "300750", Weight: 0.10},
			{Symbol: "600000", Weight: 0.30},
			{Symbol: "601318", Weight: 0.0004},
			{Symbol: "000001", Weight: 0.25},
		},
		TargetCashRatio: 0.3496,
		PolicyReasons: []cport.LegReason{
			{Symbol: "000001", Reason: cport.LegReasonIncrease},
			{Symbol: "002594", Reason: cport.LegReasonClose},
			{Symbol: "300750", Reason: cport.LegReasonOpen},
			{Symbol: "600000", Reason: cport.LegReasonHoldInBand},
			{Symbol: "601318", Reason: cport.LegReasonOpen},
		},
		Prices: map[string]float64{
			"000001": 8,
			"002594": 20,
			"300750": 100,
			"600000": 12,
			"601318": 50,
		},
		Nav:         1_000_000,
		Cost:        policy.CostRates{CommissionRate: 0.00025, SlippageRate: 0.001, StampTaxRate: 0.001},
		MaxTurnover: 0.5,
	}
}

// goldenContentHash 是 goldenInput 的 `content_hash` 字面量。
//
// V3 M1 T4 修（contracts v0.26.1）：`dataset_snapshot_hash` / `info_set_hash` 两字段
// 按声明序插在 `policy_hash` 与 `as_of` 之间，canonical 随之变长 ⇒ hash 必须重算。
// 改前 8d9d5dfd…42dbed70 → 改后 09f77496…0635b345（变更来源只有这两字段）。
const goldenContentHash = "09f774961c064e41e278fb4d9316c86b4a17296f162f70c24805da7d0635b345"

// goldenDecisionID 是 goldenInput（run-golden-0001）的 `decision_id` 字面量。
//
// 同上：输入身份进 `decision_id` 的 canonical（同一 run/definition/policy/as_of/
// 组合身份、不同数据快照必是两条决策），改前 69f65f87…ec0395fc → 改后
// 7287834ecd4807c822ed0ad51c088e93。
const goldenDecisionID = "7287834ecd4807c822ed0ad51c088e93"

func TestRebalanceGolden(t *testing.T) {
	in := goldenInput()
	d, intents, err := rebalance.Build(in)
	if err != nil {
		t.Fatalf("Build 失败：%v", err)
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("决策不合法：%v", err)
	}
	t.Logf("goldenDecisionID = %q", d.DecisionID)
	t.Logf("goldenContentHash = %q", d.ContentHash)
	t.Logf("fromPortfolioHash = %q", d.FromPortfolioHash)
	t.Logf("targetPortfolioHash = %q", d.TargetPortfolioHash)
	t.Logf("orders = %+v", d.Orders)
	t.Logf("reasons = %+v", d.Reasons)
	t.Logf("estCost = %v estTurnover = %v", d.EstCost, d.EstTurnover)
	for _, it := range intents {
		t.Logf("intent = %+v", it)
	}

	if d.ContentHash != goldenContentHash {
		t.Errorf("content_hash = %q，期望字面量 %q", d.ContentHash, goldenContentHash)
	}
	if d.DecisionID != goldenDecisionID {
		t.Errorf("decision_id = %q，期望字面量 %q", d.DecisionID, goldenDecisionID)
	}
	if d.FailureReason != cport.FailureReasonNone {
		t.Errorf("failure_reason = %q，期望空串", d.FailureReason)
	}
	// 成本 6 位归一：0.000413；换手单边口径：(0.05+0.10+0.10+0.0004)/2 = 0.1252
	if d.EstCost != 0.000413 {
		t.Errorf("est_cost = %v，期望 0.000413", d.EstCost)
	}
	if d.EstTurnover != 0.1252 {
		t.Errorf("est_turnover = %v，期望 0.1252", d.EstTurnover)
	}

	wantOrders := []cport.OrderLeg{
		{Symbol: "000001", Side: cport.LegSideBuy, DeltaWeight: 0.05, ToWeight: 0.25},
		{Symbol: "002594", Side: cport.LegSideSell, DeltaWeight: -0.1, ToWeight: 0},
		{Symbol: "300750", Side: cport.LegSideBuy, DeltaWeight: 0.1, ToWeight: 0.1},
		{Symbol: "601318", Side: cport.LegSideBuy, DeltaWeight: 0.0004, ToWeight: 0.0004},
	}
	if len(d.Orders) != len(wantOrders) {
		t.Fatalf("orders 有 %d 条，期望 %d 条：%+v", len(d.Orders), len(wantOrders), d.Orders)
	}
	for i, want := range wantOrders {
		if d.Orders[i] != want {
			t.Errorf("orders[%d] = %+v，期望 %+v", i, d.Orders[i], want)
		}
	}

	wantReasons := []cport.LegReason{
		{Symbol: "000001", Reason: cport.LegReasonIncrease},
		{Symbol: "002594", Reason: cport.LegReasonClose},
		{Symbol: "300750", Reason: cport.LegReasonOpen},
		{Symbol: "600000", Reason: cport.LegReasonHoldInBand},
		{Symbol: "601318", Reason: cport.LegReasonOpen},
	}
	if len(d.Reasons) != len(wantReasons) {
		t.Fatalf("reasons 有 %d 条，期望 %d 条：%+v", len(d.Reasons), len(wantReasons), d.Reasons)
	}
	for i, want := range wantReasons {
		if d.Reasons[i] != want {
			t.Errorf("reasons[%d] = %+v，期望 %+v", i, d.Reasons[i], want)
		}
	}

	// 601318 的目标名义额只有 400 元（50 元 × 8 股），不足一手 ⇒ 不产订单意图。
	if len(intents) != 3 {
		t.Fatalf("订单意图有 %d 条，期望 3 条（601318 不足一手被丢弃）：%+v", len(intents), intents)
	}
	wantIntents := []struct {
		symbol string
		side   cdom.Direction
		qty    float64
	}{
		{symbol: "000001", side: cdom.DirectionLong, qty: 6200},
		{symbol: "002594", side: cdom.DirectionClose, qty: 5000},
		{symbol: "300750", side: cdom.DirectionLong, qty: 1000},
	}
	for i, want := range wantIntents {
		got := intents[i]
		if got.Symbol != want.symbol || got.Side != want.side || got.Qty != want.qty {
			t.Errorf("intents[%d] = {%s %s %v}，期望 {%s %s %v}",
				i, got.Symbol, got.Side, got.Qty, want.symbol, want.side, want.qty)
		}
		if got.OrderType != domain.OrderTypeMarket {
			t.Errorf("intents[%d].OrderType = %q，期望 %q", i, got.OrderType, domain.OrderTypeMarket)
		}
	}
}
