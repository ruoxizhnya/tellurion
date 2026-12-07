package policy

import (
	"fmt"
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"
)

// goldenPolicy 是 golden 用的固定 policy（覆盖：分数比例 + 集中度 + 板块上限 +
// 现金下限 + 缓冲带 + 成本感知 + 可空字段 nil）。
func goldenPolicy() cport.PortfolioPolicy {
	sectorCap := 0.45
	return cport.PortfolioPolicy{
		PolicyID:        "v3-m1-golden",
		Version:         "v1",
		WeightRule:      cport.WeightRuleScoreProportional,
		ScoreTransform:  cport.ScoreTransformNone,
		MaxPositions:    3,
		MinCashRatio:    0.1,
		MaxSingleWeight: 0.5,
		TopN:            2,
		MaxTopNWeight:   0.6,
		SectorCap:       &sectorCap,
		VolTarget:       nil,
		BufferBand:      0.02,
		MaxTurnover:     0.5,
		CostAware:       true,
		Fallback:        cport.FallbackHoldCash,
	}
}

// goldenInput 是 golden 用的固定输入（含一条会被去重的重复候选）。
func goldenInput() Input {
	in := buildInput(goldenPolicy(), []Candidate{
		{Symbol: "600000", Score: 0.030, Sector: "bank", Sigma: 0.20},
		{Symbol: "000001", Score: 0.045, Sector: "bank", Sigma: 0.25},
		{Symbol: "300750", Score: 0.020, Sector: "battery", Sigma: 0.35},
		{Symbol: "601318", Score: 0.015, Sector: "insurance", Sigma: 0.30},
		{Symbol: "600000", Score: 0.010, Sector: "bank", Sigma: 0.10}, // 分数更低 ⇒ 被去重掉
	})
	in.Current = []cdom.TargetHolding{
		{Symbol: "600000", Weight: 0.30},
		{Symbol: "000001", Weight: 0.25},
		{Symbol: "002594", Weight: 0.05},
	}
	in.CashRatio = 0.40
	in.Cost = CostRates{CommissionRate: 0.00025, SlippageRate: 0.001, StampTaxRate: 0.001}
	return in
}

// goldenPolicyHash 是 goldenPolicy 的 `policy_hash` 字面量（改字段序/域标签即变）。
const goldenPolicyHash = "3ae937c81c0c170e4fd8382608f53d38468522cde0cdd110549d12f5ff79cb03"

// goldenPolicyCanonical 是 goldenPolicy 的 canonical 字节字面量（字段序逐字节钉死）。
const goldenPolicyCanonical = `{"policy_id":"v3-m1-golden","version":"v1","weight_rule":"score_proportional","score_transform":"none","max_positions":3,"min_cash_ratio":0.1,"max_single_weight":0.5,"top_n":2,"max_top_n_weight":0.6,"sector_cap":0.45,"vol_target":null,"buffer_band":0.02,"max_turnover":0.5,"cost_aware":true,"fallback":"hold_cash"}`

// goldenSnapshotHash 是 goldenInput 产出组合的组合身份字面量。
const goldenSnapshotHash = "ce4670ee2ab439a9301c2361da5b82b4278abe05530b4befed9db6af52e18e63"

// goldenEmptySnapshotHash 是空组合（全现金）的组合身份字面量。
const goldenEmptySnapshotHash = "41ca4d05dfcec0ef1c4b46fcd9e8075e989a3256bf95d28be6b6f361ac1d442b"

func TestPolicyGolden(t *testing.T) {
	in := goldenInput()

	hash, err := HashPolicy(in.Policy)
	if err != nil {
		t.Fatalf("HashPolicy 失败：%v", err)
	}
	body, err := CanonicalBytes(in.Policy)
	if err != nil {
		t.Fatalf("CanonicalBytes 失败：%v", err)
	}
	got := mustBuild(t, in)

	t.Logf("goldenPolicyCanonical = %q", string(body))
	t.Logf("goldenPolicyHash = %q", hash)
	t.Logf("goldenSnapshotHash = %q", mustHash(t, got.CashRatio, got.Holdings))
	t.Logf("goldenEmptySnapshotHash = %q", mustHash(t, 1, nil))
	for _, h := range got.Holdings {
		t.Logf("holding {%q, %v}", h.Symbol, h.Weight)
	}
	t.Logf("cash=%v", got.CashRatio)
	for _, r := range got.Reasons {
		t.Logf("reason {%q, %q}", r.Symbol, r.Reason)
	}

	if string(body) != goldenPolicyCanonical {
		t.Errorf("canonical 字节与本仓冻结的字段序不一致：\nwant=%q\ngot =%q", goldenPolicyCanonical, string(body))
	}
	if hash != goldenPolicyHash {
		t.Errorf("policy_hash 字面量变了：want=%q got=%q", goldenPolicyHash, hash)
	}

	wantHoldings := []cdom.TargetHolding{
		{Symbol: "000001", Weight: 0.274632},
		{Symbol: "300750", Weight: 0.45},
		{Symbol: "600000", Weight: 0.175368},
	}
	if fmt.Sprintf("%#v", got.Holdings) != fmt.Sprintf("%#v", wantHoldings) {
		t.Errorf("目标权重与本仓 golden 不一致：\nwant=%#v\ngot =%#v", wantHoldings, got.Holdings)
	}
	if got.CashRatio != 0.1 {
		t.Errorf("golden 现金占比应为 0.1，得到 %v", got.CashRatio)
	}
	wantReasons := []cport.LegReason{
		{Symbol: "000001", Reason: cport.LegReasonIncrease},
		{Symbol: "002594", Reason: cport.LegReasonClose},
		{Symbol: "300750", Reason: cport.LegReasonOpen},
		{Symbol: "600000", Reason: cport.LegReasonReduce},
		{Symbol: "601318", Reason: cport.LegReasonExcludedRank},
	}
	if fmt.Sprintf("%#v", got.Reasons) != fmt.Sprintf("%#v", wantReasons) {
		t.Errorf("原因列表与本仓 golden 不一致：\nwant=%#v\ngot =%#v", wantReasons, got.Reasons)
	}
}

func TestSnapshotHashGolden(t *testing.T) {
	if got := mustHash(t, 1, nil); got != goldenEmptySnapshotHash {
		t.Errorf("空组合组合身份变了：want=%q got=%q", goldenEmptySnapshotHash, got)
	}
	in := goldenInput()
	target := mustBuild(t, in)
	if got := mustHash(t, target.CashRatio, target.Holdings); got != goldenSnapshotHash {
		t.Errorf("目标组合身份变了：want=%q got=%q", goldenSnapshotHash, got)
	}

	// 顺序无关（holdings 按 symbol 升序入 canonical），且空组合写 [] 而不是 null。
	reversed := make([]cdom.TargetHolding, 0, len(target.Holdings))
	for i := len(target.Holdings) - 1; i >= 0; i-- {
		reversed = append(reversed, target.Holdings[i])
	}
	if got := mustHash(t, target.CashRatio, reversed); got != goldenSnapshotHash {
		t.Errorf("组合身份不应依赖 holdings 输入顺序：want=%q got=%q", goldenSnapshotHash, got)
	}
}

// mustHash 是 SnapshotHash 的测试包装。
func mustHash(t *testing.T, cash float64, holdings []cdom.TargetHolding) string {
	t.Helper()
	got, err := SnapshotHash(cash, holdings)
	if err != nil {
		t.Fatalf("SnapshotHash 失败：%v", err)
	}
	return got
}
