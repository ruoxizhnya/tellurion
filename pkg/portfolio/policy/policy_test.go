package policy

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"
)

// testPolicyHash 是测试用的合法 policy_hash（64 位小写 hex）。
func testPolicyHash() string { return strings.Repeat("0123456789abcdef", 4) }

// basePolicy 是一份全部取合法值的中性 policy。
func basePolicy() cport.PortfolioPolicy {
	return cport.PortfolioPolicy{
		PolicyID:        "pol-v3-m1",
		Version:         "v1",
		WeightRule:      cport.WeightRuleEqual,
		ScoreTransform:  cport.ScoreTransformNone,
		MaxPositions:    0,
		MinCashRatio:    0,
		MaxSingleWeight: 1,
		TopN:            0,
		MaxTopNWeight:   0,
		BufferBand:      0,
		MaxTurnover:     0.5,
		CostAware:       false,
		Fallback:        cport.FallbackHoldCash,
	}
}

// buildInput 用给定 policy 与候选造一份 Input（其余取中性值）。
func buildInput(p cport.PortfolioPolicy, cands []Candidate) Input {
	return Input{PolicyHash: testPolicyHash(), Policy: p, Candidates: cands, CashRatio: 1}
}

// mustBuild 断言 Build 成功。
func mustBuild(t *testing.T, in Input) Target {
	t.Helper()
	got, err := Build(in)
	if err != nil {
		t.Fatalf("Build 期望成功，得到错误：%v", err)
	}
	return got
}

// weightOfSymbol 从 Target 里取某标的的权重（不存在则 0）。
func weightOfSymbol(target Target, symbol string) float64 {
	for _, h := range target.Holdings {
		if h.Symbol == symbol {
			return h.Weight
		}
	}
	return 0
}

// reasonOfSymbol 从 Target 里取某标的的原因（不存在则空串）。
func reasonOfSymbol(target Target, symbol string) cport.LegReasonCode {
	for _, r := range target.Reasons {
		if r.Symbol == symbol {
			return r.Reason
		}
	}
	return ""
}

// sumWeights 是 Target 的权重和。
func sumWeights(target Target) float64 {
	sum := 0.0
	for _, h := range target.Holdings {
		sum += h.Weight
	}
	return sum
}

func TestWeightRuleEqual(t *testing.T) {
	p := basePolicy()
	in := buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 0.03, Sector: "s1", Sigma: 0.2},
		{Symbol: "BBB", Score: 0.02, Sector: "s1", Sigma: 0.2},
		{Symbol: "CCC", Score: 0.01, Sector: "s2", Sigma: 0.2},
	})
	got := mustBuild(t, in)

	if len(got.Holdings) != 3 {
		t.Fatalf("等权应选出 3 个标的，得到 %d：%+v", len(got.Holdings), got.Holdings)
	}
	for _, h := range got.Holdings {
		if math.Abs(h.Weight-1.0/3.0) > 2e-6 {
			t.Errorf("symbol=%s 权重=%v，等权期望 1/3（±2e-6）", h.Symbol, h.Weight)
		}
	}
	// 量化残差（1e-6）落到权重最大者；三等权并列 ⇒ 按 symbol 升序取 AAA。
	if math.Abs(weightOfSymbol(got, "AAA")-0.333334) > 1e-12 {
		t.Errorf("量化残差应补到 symbol 最小的并列最大权重者 AAA，得到 %v", weightOfSymbol(got, "AAA"))
	}
	if got.CashRatio != 0 {
		t.Errorf("MinCashRatio=0 时等权应满仓，cash=%v", got.CashRatio)
	}
	if math.Abs(sumWeights(got)+got.CashRatio-1) > 1e-9 {
		t.Errorf("Σweight + cash 应等于 1，得到 %v + %v", sumWeights(got), got.CashRatio)
	}
	for _, h := range got.Holdings {
		if r := reasonOfSymbol(got, h.Symbol); r != cport.LegReasonOpen {
			t.Errorf("symbol=%s 当前无仓 ⇒ 原因应为 open，得到 %q", h.Symbol, r)
		}
	}
}

func TestWeightRuleScoreProportional(t *testing.T) {
	p := basePolicy()
	p.WeightRule = cport.WeightRuleScoreProportional
	in := buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 2, Sigma: 0.2},
		{Symbol: "BBB", Score: 1, Sigma: 0.2},
		{Symbol: "CCC", Score: 1, Sigma: 0.2},
	})
	got := mustBuild(t, in)

	want := map[string]float64{"AAA": 0.5, "BBB": 0.25, "CCC": 0.25}
	for symbol, w := range want {
		if math.Abs(weightOfSymbol(got, symbol)-w) > 1e-9 {
			t.Errorf("symbol=%s 权重=%v，按分数比例期望 %v", symbol, weightOfSymbol(got, symbol), w)
		}
	}
	if math.Abs(sumWeights(got)+got.CashRatio-1) > 1e-9 {
		t.Errorf("Σweight + cash 应等于 1，得到 %v + %v", sumWeights(got), got.CashRatio)
	}

	// rank 变换：按秩给出 n-i，仍按比例分配（分数全正，不会退化成兜底）。
	p.ScoreTransform = cport.ScoreTransformRank
	gotRank := mustBuild(t, buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 2, Sigma: 0.2},
		{Symbol: "BBB", Score: 1, Sigma: 0.2},
		{Symbol: "CCC", Score: 1, Sigma: 0.2},
	}))
	// 秩权重 3:2:1 ⇒ 0.5 / 1/3 / 1/6
	rankWant := map[string]float64{"AAA": 0.5, "BBB": 1.0 / 3, "CCC": 1.0 / 6}
	for symbol, w := range rankWant {
		if math.Abs(weightOfSymbol(gotRank, symbol)-w) > 2e-6 {
			t.Errorf("rank 变换后 symbol=%s 权重=%v，期望 %v", symbol, weightOfSymbol(gotRank, symbol), w)
		}
	}

	// zscore 变换：分数全相同 ⇒ std=0 ⇒ 全 0 ⇒ 归一化不可定义 ⇒ 走兜底（hold_cash）。
	p.ScoreTransform = cport.ScoreTransformZScore
	p.Fallback = cport.FallbackHoldCash
	flat := mustBuild(t, buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 1, Sigma: 0.2},
		{Symbol: "BBB", Score: 1, Sigma: 0.2},
	}))
	if len(flat.Holdings) != 0 || flat.CashRatio != 1 {
		t.Errorf("zscore 全零应触发 hold_cash 兜底，得到 %+v", flat)
	}
}

func TestWeightRuleRiskBudget(t *testing.T) {
	p := basePolicy()
	p.WeightRule = cport.WeightRuleRiskBudget
	in := buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 0.01, Sigma: 0.10},
		{Symbol: "BBB", Score: 0.01, Sigma: 0.20},
		{Symbol: "CCC", Score: 0.01, Sigma: 0.40},
	})
	got := mustBuild(t, in)

	// (1/σ) 归一：10 : 5 : 2.5 ⇒ 0.571428… / 0.285714… / 0.142857…
	want := map[string]float64{"AAA": 4.0 / 7, "BBB": 2.0 / 7, "CCC": 1.0 / 7}
	for symbol, w := range want {
		if math.Abs(weightOfSymbol(got, symbol)-w) > 2e-6 {
			t.Errorf("symbol=%s 权重=%v，风险预算期望 %v", symbol, weightOfSymbol(got, symbol), w)
		}
	}
	if math.Abs(sumWeights(got)+got.CashRatio-1) > 1e-9 {
		t.Errorf("Σweight + cash 应等于 1，得到 %v + %v", sumWeights(got), got.CashRatio)
	}

	// 任一被选中标的 σ ≤ 0 ⇒ ErrRiskBudgetRequiresSigma（不是静默跳过）。
	bad := buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 0.01, Sigma: 0.0},
		{Symbol: "BBB", Score: 0.01, Sigma: 0.2},
	})
	if _, err := Build(bad); !errors.Is(err, ErrRiskBudgetRequiresSigma) {
		t.Fatalf("sigma=0 应返回 ErrRiskBudgetRequiresSigma，得到 %v", err)
	}
}

func TestScoreTransformMismatchRejected(t *testing.T) {
	p := basePolicy()
	p.ScoreTransform = cport.ScoreTransformRank // equal + rank 是形状级违规
	in := buildInput(p, []Candidate{{Symbol: "AAA", Score: 1, Sigma: 0.2}})
	_, err := Build(in)
	if !errors.Is(err, ErrPolicyInvalid) {
		t.Fatalf("equal + rank 应返回 ErrPolicyInvalid，得到 %v", err)
	}

	// policy_hash 缺失必须是独立的哨兵（身份链不许回退）。
	noHash := in
	noHash.PolicyHash = ""
	noHash.Policy = basePolicy()
	if _, err := Build(noHash); !errors.Is(err, ErrPolicyHashMissing) {
		t.Fatalf("空 policy_hash 应返回 ErrPolicyHashMissing，得到 %v", err)
	}
	badHash := noHash
	badHash.PolicyHash = strings.Repeat("AB", 32) // 大写不是小写 hex
	if _, err := Build(badHash); !errors.Is(err, ErrPolicyHashMissing) {
		t.Fatalf("非小写 hex 的 policy_hash 应返回 ErrPolicyHashMissing，得到 %v", err)
	}
}

func TestMaxPositionsAndTopN(t *testing.T) {
	p := basePolicy()
	p.MaxPositions = 3
	p.TopN = 2
	p.MaxTopNWeight = 0.4
	in := buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 0.04, Sigma: 0.2},
		{Symbol: "BBB", Score: 0.03, Sigma: 0.2},
		{Symbol: "CCC", Score: 0.02, Sigma: 0.2},
		{Symbol: "DDD", Score: 0.01, Sigma: 0.2},
	})
	got := mustBuild(t, in)

	if len(got.Holdings) != 3 {
		t.Fatalf("max_positions=3 应留下 3 个标的，得到 %+v", got.Holdings)
	}
	if w := weightOfSymbol(got, "DDD"); w != 0 {
		t.Errorf("DDD 应被 max_positions 排除，得到权重 %v", w)
	}
	if r := reasonOfSymbol(got, "DDD"); r != cport.LegReasonExcludedRank {
		t.Errorf("DDD 的原因应为 excluded_rank，得到 %q", r)
	}
	top2 := weightOfSymbol(got, "AAA") + weightOfSymbol(got, "BBB")
	if math.Abs(top2-0.4) > 1e-9 {
		t.Errorf("前 2 名权重和应为 max_top_n_weight=0.4，得到 %v", top2)
	}
	if w := weightOfSymbol(got, "CCC"); math.Abs(w-0.6) > 1e-9 {
		t.Errorf("被压掉的额度应全部回流到 CCC，得到 %v", w)
	}
	if math.Abs(sumWeights(got)+got.CashRatio-1) > 1e-9 {
		t.Errorf("Σweight + cash 应等于 1，得到 %v + %v", sumWeights(got), got.CashRatio)
	}
}

func TestMinCashAndMaxSingleWeight(t *testing.T) {
	// ① 现金下限：投资比例 = 1 − MinCashRatio，单标的上限不参与。
	p := basePolicy()
	p.MinCashRatio = 0.2
	p.MaxSingleWeight = 0.6
	in := buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 0.03, Sigma: 0.2},
		{Symbol: "BBB", Score: 0.02, Sigma: 0.2},
	})
	got := mustBuild(t, in)
	for _, h := range got.Holdings {
		if math.Abs(h.Weight-0.4) > 1e-9 {
			t.Errorf("symbol=%s 权重=%v，投资比例 0.8 等分应为 0.4", h.Symbol, h.Weight)
		}
	}
	if math.Abs(got.CashRatio-0.2) > 1e-9 {
		t.Errorf("现金占比应等于 min_cash_ratio=0.2，得到 %v", got.CashRatio)
	}

	// ② 单标的上限：三个标的都被 0.2 卡住 ⇒ 只投出 0.6，剩 0.2 进现金。
	p = basePolicy()
	p.MinCashRatio = 0.2
	p.MaxSingleWeight = 0.2
	in = buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 0.03, Sigma: 0.2},
		{Symbol: "BBB", Score: 0.02, Sigma: 0.2},
		{Symbol: "CCC", Score: 0.01, Sigma: 0.2},
	})
	got = mustBuild(t, in)

	for _, h := range got.Holdings {
		if math.Abs(h.Weight-0.2) > 1e-9 {
			t.Errorf("symbol=%s 权重=%v，应被压到 max_single_weight=0.2", h.Symbol, h.Weight)
		}
	}
	if math.Abs(got.CashRatio-0.4) > 1e-9 {
		t.Errorf("现金占比应为 0.4（投资比例 0.8 − 可投 0.6），得到 %v", got.CashRatio)
	}
	if got.CashRatio < p.MinCashRatio {
		t.Errorf("现金占比 %v 不得低于 min_cash_ratio=%v", got.CashRatio, p.MinCashRatio)
	}
	if math.Abs(sumWeights(got)+got.CashRatio-1) > 1e-9 {
		t.Errorf("Σweight + cash 应等于 1，得到 %v + %v", sumWeights(got), got.CashRatio)
	}
}

func TestBufferBandNoTrade(t *testing.T) {
	p := basePolicy()
	p.BufferBand = 0.05
	in := buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 0.03, Sigma: 0.2},
		{Symbol: "BBB", Score: 0.02, Sigma: 0.2},
		{Symbol: "CCC", Score: 0.01, Sigma: 0.2},
	})
	in.Current = []cdom.TargetHolding{
		{Symbol: "AAA", Weight: 0.35}, // 目标 0.3333：Δ=-0.0167（减仓方向）⇒ 落在带内不动
		{Symbol: "BBB", Weight: 0.30}, // 目标 0.3333：Δ=+0.0333 ⇒ 落在带内不动
	}
	in.CashRatio = 0.35
	got := mustBuild(t, in)

	if w := weightOfSymbol(got, "AAA"); math.Abs(w-0.35) > 1e-9 {
		t.Errorf("AAA 应保持 0.35（缓冲带内不调仓），得到 %v", w)
	}
	if w := weightOfSymbol(got, "BBB"); math.Abs(w-0.30) > 1e-9 {
		t.Errorf("BBB 应保持 0.30（缓冲带内不调仓），得到 %v", w)
	}
	if r := reasonOfSymbol(got, "AAA"); r != cport.LegReasonHoldInBand {
		t.Errorf("AAA 的原因应为 hold_in_band，得到 %q", r)
	}
	if r := reasonOfSymbol(got, "BBB"); r != cport.LegReasonHoldInBand {
		t.Errorf("BBB 的原因应为 hold_in_band，得到 %q", r)
	}
	if r := reasonOfSymbol(got, "CCC"); r != cport.LegReasonOpen {
		t.Errorf("CCC 当前无仓 ⇒ open，得到 %q", r)
	}

	// 带外必须真的调仓：把 band 收到 0.01，AAA 的 Δ=-0.0167 就该减仓。
	p.BufferBand = 0.01
	stricter := mustBuild(t, Input{
		PolicyHash: in.PolicyHash, Policy: p, Candidates: in.Candidates,
		Current: in.Current, CashRatio: in.CashRatio,
	})
	if r := reasonOfSymbol(stricter, "AAA"); r != cport.LegReasonReduce {
		t.Errorf("收窄 band 后 AAA 应 reduce，得到 %q", r)
	}
	if w := weightOfSymbol(stricter, "AAA"); math.Abs(w-0.333333) > 2e-6 {
		t.Errorf("收窄 band 后 AAA 应回到目标权重，得到 %v", w)
	}
}

func TestCostAwareOrderingDeterministic(t *testing.T) {
	cost := CostRates{CommissionRate: 0.00025, SlippageRate: 0.001, StampTaxRate: 0.001}
	if math.Abs(cost.BuyRate()-0.00125) > 1e-15 {
		t.Errorf("BuyRate 应为 commission+slippage=0.00125，得到 %v", cost.BuyRate())
	}
	if math.Abs(cost.SellRate()-0.00225) > 1e-15 {
		t.Errorf("SellRate 应为 commission+slippage+stamp=0.00225，得到 %v", cost.SellRate())
	}

	p := basePolicy()
	p.CostAware = true
	p.MaxPositions = 1
	cands := []Candidate{
		{Symbol: "AAA", Score: 0.0100, Sector: "s1", Sigma: 0.2},
		{Symbol: "BBB", Score: 0.0090, Sector: "s1", Sigma: 0.2},
		{Symbol: "CCC", Score: 0.0080, Sector: "s2", Sigma: 0.2},
	}
	in := buildInput(p, cands)
	in.Cost = cost

	first := mustBuild(t, in)
	if w := weightOfSymbol(first, "AAA"); math.Abs(w-1) > 1e-9 {
		t.Fatalf("成本感知排序应仍按净分数选中 AAA，得到 %+v", first.Holdings)
	}

	// 连跑 200 次，逐字节一致；候选输入顺序反转也不得改变结果
	// （成本对每个候选扣的是同一常数，因此不改变相对次序）。
	want := fmt.Sprintf("%#v", first)
	for i := 0; i < 200; i++ {
		rev := Input{
			PolicyHash: in.PolicyHash, Policy: in.Policy,
			Candidates: []Candidate{cands[2], cands[1], cands[0]},
			CashRatio:  in.CashRatio, Cost: in.Cost,
		}
		got := mustBuild(t, rev)
		if fmt.Sprintf("%#v", got) != want {
			t.Fatalf("第 %d 次运行结果与前一次不一致：\nwant=%s\ngot =%s", i, want, fmt.Sprintf("%#v", got))
		}
	}
}

func TestFallbackHoldCashOnInfeasible(t *testing.T) {
	// score_proportional 的分数全为 0 ⇒ 归一化不可定义 ⇒ 走确定性兜底。
	p := basePolicy()
	p.WeightRule = cport.WeightRuleScoreProportional
	p.Fallback = cport.FallbackHoldCash
	in := buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 0, Sigma: 0.2},
		{Symbol: "BBB", Score: -0.01, Sigma: 0.2},
	})
	got := mustBuild(t, in)

	if len(got.Holdings) != 0 {
		t.Errorf("hold_cash 兜底应给出空持仓，得到 %+v", got.Holdings)
	}
	if got.CashRatio != 1 {
		t.Errorf("hold_cash 兜底的现金占比应为 1，得到 %v", got.CashRatio)
	}
	if len(got.Reasons) != 0 {
		t.Errorf("兜底不写 Reasons（结论由返回值表达），得到 %+v", got.Reasons)
	}

	// equal_weight 兜底：对第 6 步选中的标的等权、按投资比例缩放。
	p.Fallback = cport.FallbackEqualWeight
	p.MinCashRatio = 0.25
	got = mustBuild(t, buildInput(p, in.Candidates))
	if len(got.Holdings) != 2 {
		t.Fatalf("equal_weight 兜底应给出 2 个标的，得到 %+v", got.Holdings)
	}
	for _, h := range got.Holdings {
		if math.Abs(h.Weight-0.375) > 1e-9 {
			t.Errorf("symbol=%s 权重=%v，等权兜底期望 0.75/2=0.375", h.Symbol, h.Weight)
		}
	}

	// hold_current 兜底：当前权重和 > 1 ⇒ 现金占比不可表达 ⇒ ErrPolicyInfeasible。
	p.Fallback = cport.FallbackHoldCurrent
	over := buildInput(p, []Candidate{{Symbol: "AAA", Score: 0, Sigma: 0.2}})
	over.Current = []cdom.TargetHolding{{Symbol: "AAA", Weight: 0.7}, {Symbol: "BBB", Weight: 0.6}}
	if _, err := Build(over); !errors.Is(err, ErrPolicyInfeasible) {
		t.Fatalf("hold_current 的当前权重和 > 1 应返回 ErrPolicyInfeasible，得到 %v", err)
	}
}

func TestCandidateDedupTieBreak(t *testing.T) {
	// 第一级：同 symbol 保留 Score 更高者。
	p := basePolicy()
	p.MaxPositions = 1
	in := buildInput(p, []Candidate{
		{Symbol: "XXX", Score: 0.50, Sector: "g1", Sigma: 0.2},
		{Symbol: "YYY", Score: 0.75, Sector: "g1", Sigma: 0.2},
		{Symbol: "XXX", Score: 1.00, Sector: "g2", Sigma: 0.2},
	})
	got := mustBuild(t, in)
	if w := weightOfSymbol(got, "XXX"); math.Abs(w-1) > 1e-9 {
		t.Fatalf("同 symbol 应保留 Score 更高的候选（XXX=1.0 击败 YYY=0.75），得到 %+v", got.Holdings)
	}

	// 第二级：Score 并列时保留 Sigma 更小者（风险预算下权重可区分）。
	pr := basePolicy()
	pr.WeightRule = cport.WeightRuleRiskBudget
	in = buildInput(pr, []Candidate{
		{Symbol: "XXX", Score: 1, Sector: "g1", Sigma: 0.40},
		{Symbol: "XXX", Score: 1, Sector: "g1", Sigma: 0.10},
		{Symbol: "YYY", Score: 0.9, Sector: "g1", Sigma: 0.20},
	})
	got = mustBuild(t, in)
	// 保留 σ=0.10 ⇒ 1/σ = 10 vs 5 ⇒ XXX=2/3。
	if w := weightOfSymbol(got, "XXX"); math.Abs(w-2.0/3) > 2e-6 {
		t.Fatalf("Score 并列时应保留 Sigma 更小的候选（期望 XXX=2/3），得到 %v", w)
	}

	// 第三级：Score 与 Sigma 都并列时保留先出现者（板块可区分）。
	ps := basePolicy()
	capSector := 0.5
	ps.SectorCap = &capSector
	in = buildInput(ps, []Candidate{
		{Symbol: "XXX", Score: 1, Sector: "g1", Sigma: 0.2}, // 先出现，应保留（g1）
		{Symbol: "XXX", Score: 1, Sector: "g2", Sigma: 0.2},
		{Symbol: "YYY", Score: 0.5, Sector: "g2", Sigma: 0.2},
	})
	got = mustBuild(t, in)
	// 保留 g1 版本 ⇒ 两个板块各 0.5，不触发 sector_cap。
	// 若误保 g2 版本 ⇒ g2 合计 1.0 > 0.5 被压缩到各 0.25（cash=0.5）。
	if w := weightOfSymbol(got, "XXX"); math.Abs(w-0.5) > 1e-9 {
		t.Fatalf("三级并列应保留先出现者（XXX 属 g1，权重 0.5），得到 %v", w)
	}
	if got.CashRatio != 0 {
		t.Fatalf("保留先出现者时不应触发板块压缩，cash=%v", got.CashRatio)
	}
}

func TestOrderTieBreakIsSymbolAscending(t *testing.T) {
	// 分数并列时唯一的 tie-break 是 symbol 升序：不许回落到「输入出现序」。
	p := basePolicy()
	p.MaxPositions = 1
	forwards := []Candidate{
		{Symbol: "BBB", Score: 0.5, Sector: "s1", Sigma: 0.2},
		{Symbol: "AAA", Score: 0.5, Sector: "s1", Sigma: 0.2},
		{Symbol: "CCC", Score: 0.4, Sector: "s1", Sigma: 0.2},
	}
	got := mustBuild(t, buildInput(p, forwards))
	if w := weightOfSymbol(got, "AAA"); math.Abs(w-1) > 1e-9 {
		t.Fatalf("分数并列时应按 symbol 升序取 AAA，得到 %+v", got.Holdings)
	}
	// 反转输入顺序不得改变输出。
	reversed := []Candidate{forwards[2], forwards[1], forwards[0]}
	other := mustBuild(t, buildInput(p, reversed))
	if fmt.Sprintf("%#v", other) != fmt.Sprintf("%#v", got) {
		t.Fatalf("反转输入顺序改变了输出：\nwant=%#v\ngot =%#v", got, other)
	}
}

func TestPolicyQuantizeKeepsSumWithinBudget(t *testing.T) {
	p := basePolicy()
	p.WeightRule = cport.WeightRuleScoreProportional
	p.MinCashRatio = 0.05
	p.MaxSingleWeight = 0.3
	p.BufferBand = 0.03
	cands := []Candidate{
		{Symbol: "AAA", Score: 0.11, Sector: "s1", Sigma: 0.2},
		{Symbol: "BBB", Score: 0.09, Sector: "s1", Sigma: 0.2},
		{Symbol: "CCC", Score: 0.07, Sector: "s2", Sigma: 0.2},
		{Symbol: "DDD", Score: 0.05, Sector: "s2", Sigma: 0.2},
		{Symbol: "EEE", Score: 0.03, Sector: "s3", Sigma: 0.2},
		{Symbol: "FFF", Score: 0.01, Sector: "s3", Sigma: 0.2},
		{Symbol: "GGG", Score: 0.001, Sector: "s4", Sigma: 0.2},
	}
	in := buildInput(p, cands)
	in.Current = []cdom.TargetHolding{
		{Symbol: "AAA", Weight: 0.14},
		{Symbol: "CCC", Weight: 0.11},
	}
	in.CashRatio = 0.75
	got := mustBuild(t, in)

	if math.Abs(sumWeights(got)+got.CashRatio-1) > 1e-9 {
		t.Errorf("Σweight + cash 必须等于 1（误差 ≤ 1e-9），得到 %v + %v", sumWeights(got), got.CashRatio)
	}
	// 该夹具里没有任何上限/缓冲/波动约束真正生效 ⇒ 投资比例必须被完整投出，
	// 量化残差修正后 Σweight 与 1−MinCashRatio 的差也必须 ≤ 1e-9。
	if math.Abs(sumWeights(got)-(1-p.MinCashRatio)) > 1e-9 {
		t.Errorf("Σweight = %v，应等于 1−min_cash_ratio=%v", sumWeights(got), 1-p.MinCashRatio)
	}
	if got.CashRatio < p.MinCashRatio-1e-9 {
		t.Errorf("现金占比 %v 不得低于 min_cash_ratio=%v", got.CashRatio, p.MinCashRatio)
	}
	for _, h := range got.Holdings {
		if h.Weight > p.MaxSingleWeight+1e-12 {
			t.Errorf("symbol=%s 权重=%v 超过 max_single_weight=%v", h.Symbol, h.Weight, p.MaxSingleWeight)
		}
		scaled := h.Weight * 1e6
		if math.Abs(scaled-math.Round(scaled)) > 1e-9 {
			t.Errorf("symbol=%s 权重=%v 不是 6 位小数", h.Symbol, h.Weight)
		}
		if h.Weight <= 0 {
			t.Errorf("symbol=%s 权重=%v 应为正数（零权重不该出现在 Holdings）", h.Symbol, h.Weight)
		}
	}
}

func TestVolTargetScalesDownOnly(t *testing.T) {
	p := basePolicy()
	p.MaxSingleWeight = 0.6
	in := buildInput(p, []Candidate{
		{Symbol: "AAA", Score: 0.03, Sector: "s1", Sigma: 0.5},
		{Symbol: "BBB", Score: 0.02, Sector: "s2", Sigma: 0.5},
	})
	// 无目标：各 0.5，组合波动 = sqrt(0.25*(0.25+0.25)) ≈ 0.3536。
	free := mustBuild(t, in)
	if math.Abs(sumWeights(free)-1) > 1e-9 {
		t.Fatalf("无 vol_target 时应满仓，得到 %v", sumWeights(free))
	}
	// 目标 0.1768 ≈ 一半 ⇒ 按比例缩到各 0.25，现金 0.5。
	target := 0.17677669529663687
	p.VolTarget = &target
	scaled := mustBuild(t, buildInput(p, in.Candidates))
	if math.Abs(weightOfSymbol(scaled, "AAA")-0.25) > 1e-6 {
		t.Errorf("vol_target 缩放后 AAA 应约 0.25，得到 %v", weightOfSymbol(scaled, "AAA"))
	}
	if scaled.CashRatio <= p.MinCashRatio {
		t.Errorf("缩放后现金占比 %v 应高于 min_cash_ratio=%v", scaled.CashRatio, p.MinCashRatio)
	}
	// 目标高于当前波动 ⇒ 不加杠杆（只缩不放）。
	high := 1.0
	p.VolTarget = &high
	unchanged := mustBuild(t, buildInput(p, in.Candidates))
	if math.Abs(sumWeights(unchanged)-1) > 1e-9 {
		t.Errorf("vol_target 高于组合波动时不得加杠杆，Σweight=%v", sumWeights(unchanged))
	}
}

func TestInputValidationFailClosed(t *testing.T) {
	p := basePolicy()
	in := buildInput(p, []Candidate{{Symbol: "", Score: 1, Sigma: 0.2}})
	if _, err := Build(in); !errors.Is(err, ErrCandidateInvalid) {
		t.Errorf("空 symbol 应返回 ErrCandidateInvalid，得到 %v", err)
	}

	in = buildInput(p, []Candidate{{Symbol: "AAA", Score: 1, Sigma: -0.1}})
	if _, err := Build(in); !errors.Is(err, ErrCandidateInvalid) {
		t.Errorf("负 sigma 应返回 ErrCandidateInvalid，得到 %v", err)
	}

	in = buildInput(p, []Candidate{{Symbol: "AAA", Score: math.NaN(), Sigma: 0.2}})
	if _, err := Build(in); !errors.Is(err, ErrCandidateInvalid) {
		t.Errorf("NaN 分数应返回 ErrCandidateInvalid，得到 %v", err)
	}

	in = buildInput(p, []Candidate{{Symbol: "AAA", Score: 1, Sigma: 0.2}})
	in.CashRatio = 1.5
	if _, err := Build(in); !errors.Is(err, ErrPolicyInvalid) {
		t.Errorf("cash_ratio 越界应返回 ErrPolicyInvalid，得到 %v", err)
	}

	in = buildInput(p, []Candidate{{Symbol: "AAA", Score: 1, Sigma: 0.2}})
	in.Current = []cdom.TargetHolding{{Symbol: "AAA", Weight: -0.1}}
	if _, err := Build(in); !errors.Is(err, ErrPolicyInvalid) {
		t.Errorf("负的当前权重应返回 ErrPolicyInvalid，得到 %v", err)
	}
}
