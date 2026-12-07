// Package policy 是 V3 M1 的**确定性组合构建**：`PortfolioPolicy` → `TargetPortfolio`。
//
// 边界（V3 M1 设计 §2.2 / §2.3 / §3.4，ADR-053 D4 裁定）：
//   - 契约只出形状：`cport.PortfolioPolicy` 的字段集与 `Validate` 在 contracts；
//     `policy_hash` / 组合快照 hash 的**字段序、域标签与派生时机**全部归本仓。
//   - 字节原语只有一份（contracts `canonical/`）：本包不手写任何 JSON 字节规则。
//   - 本包是**纯函数**：不读库、不取时间、不用随机、不做 I/O；`as_of` 由调用方给，
//     费率由调用方从 `pkg/execution.CostModel` / contracts `fees` 折算后**注入**
//     （`CostRates`）。因此本包不 import `pkg/execution` / `pkg/execalgo` /
//     `pkg/backtest` / `pkg/risk` / `pkg/storage`——那几条边已经反向 import 了
//     `pkg/portfolio`，再指回去就是环。
//   - 输出**必须显式排序**：任何 map 迭代序都不得决定 `Holdings` / `Reasons` / hash。
//
// 兜底语义（任务 11）：`Fallback` 触发时**不写 `Reasons`**。兜底不是「排除」，
// 而是一次整笔的确定性替换；结论只由返回值本身表达（`Holdings` 为空 = 全现金，
// `Holdings == Current` = 保持现状，等权 = 等权）。设计文档没有 `Warnings` 字段，
// 因此也不得自造一条原因值去冒充。
package policy

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"
)

// 域标签，逐字节冻结（V3 M1 设计 §3.3）。
const (
	// DomainPortfolioPolicy 是 `PortfolioPolicy` 的域标签。
	DomainPortfolioPolicy = "tellurion.portfolio.policy/v1"
	// DomainPortfolioSnapshot 是组合身份（现金 + 持仓）的域标签。
	DomainPortfolioSnapshot = "tellurion.portfolio.snapshot/v1"
)

const (
	// weightScale 是 10^6：权重冻结为 6 位小数（设计 §3.2 规则 2）。
	weightScale = 1e6
	// weightEpsilon 是权重比较的容差。上限判定、收敛判定与「是否真的需要调仓」
	// 都用它：1e-17 的浮点残差不该把一轮收敛拖成「不可行」。
	weightEpsilon = 1e-12
)

// 哨兵错误：全部可用 `errors.Is` 判定（fail-closed 分级见设计 §4）。
var (
	// ErrPolicyHashMissing：`Input.PolicyHash` 缺失或不是 64 位小写 hex。
	// 组合身份链不许回退到「最新 policy」，缺失即整笔不成立。
	ErrPolicyHashMissing = errors.New("portfolio/policy: policy_hash 缺失或不是 64 位小写 hex")
	// ErrPolicyInvalid：policy 形状/取值域非法（含 `Input` 形状非法）。
	ErrPolicyInvalid = errors.New("portfolio/policy: policy 形状非法")
	// ErrCandidateInvalid：候选标的非法（空 symbol / 非有限分数 / 负 sigma）。
	ErrCandidateInvalid = errors.New("portfolio/policy: 候选标的非法")
	// ErrRiskBudgetRequiresSigma：`risk_budget` 规则要求被选中的标的 `sigma > 0`。
	ErrRiskBudgetRequiresSigma = errors.New("portfolio/policy: risk_budget 要求 sigma > 0")
	// ErrPolicyInfeasible：约束在确定性迭代内不可行，且兜底也无法表达
	// （例如 `hold_current` 的当前权重和 > 1，现金占比会变成负数）。
	// 注意：**可表达的兜底不是错误**，它照常返回 `Target`（见包文档）。
	ErrPolicyInfeasible = errors.New("portfolio/policy: 约束不可行")
)

// errScoreSumZero 是内部信号：`score_proportional` 的 `Σmax(v,0) == 0`，
// 归一化不可定义 ⇒ 交给 `Fallback`。它不是对外契约，故不导出。
var errScoreSumZero = errors.New("portfolio/policy: score_proportional 的分数和为 0")

// Candidate 是一个候选标的。
//
// `Score` 是预期收益/打分；`CostAware` 时本包会按往返成本扣减它（只做排序与加权，
// 不改写回调用方）。`Sigma` 是年化波动，`weight_rule == risk_budget` 时必须 > 0。
// `Sector` 是板块；空串表示「未知板块」，它**单独成组**（不与任何真实板块合并）。
type Candidate struct {
	Symbol string
	Score  float64
	Sector string
	Sigma  float64
}

// CostRates 是调用方折算后的费率（本包不 import `pkg/execution` / contracts `fees`）。
//
// 费率的唯一真相仍在 `pkg/execution.CostModel` 与 contracts `fees/ashare.go`；
// 这里只收**已经折算好**的比率，避免在本包再造一份费率表。
type CostRates struct {
	CommissionRate float64
	SlippageRate   float64
	StampTaxRate   float64
}

// BuyRate 是买入腿的费率（佣金 + 滑点；印花税只在卖出侧收）。
func (c CostRates) BuyRate() float64 { return c.CommissionRate + c.SlippageRate }

// SellRate 是卖出腿的费率（佣金 + 滑点 + 印花税）。
func (c CostRates) SellRate() float64 {
	return c.CommissionRate + c.SlippageRate + c.StampTaxRate
}

// Input 是组合构建的全部输入（无 I/O）。
type Input struct {
	// PolicyHash 必填，64 位小写 hex；缺失即 fail-closed。
	PolicyHash string
	// Policy 是 contracts/portfolio 的形状（字段集冻结）。
	Policy cport.PortfolioPolicy
	// Candidates 是候选标的（顺序无关：本包自带确定性排序）。
	Candidates []Candidate
	// Current 是当前持仓权重（contracts/domain 的 `TargetHolding`）。
	Current []cdom.TargetHolding
	// CashRatio 是当前现金占比，∈ [0,1]。
	CashRatio float64
	// Cost 是调用方折算后的费率（`CostAware` 时用于排序扣减）。
	Cost CostRates
}

// Target 是组合构建产物。
type Target struct {
	// Holdings 按 symbol 升序；权重已归一到 6 位小数。
	Holdings []cdom.TargetHolding
	// CashRatio = 1 − Σweight（同样 6 位小数归一）。
	CashRatio float64
	// Reasons 按 symbol 升序；覆盖被选中 / 被排除 / 被清仓 / 缓冲带不动四类。
	// 兜底路径不写 Reasons（见包文档）。
	Reasons []cport.LegReason
}

// scored 是清洗后的候选（内部形状）：`score` 是成本扣减后的排序键，
// `value` 是分数变换后的加权键。
type scored struct {
	symbol string
	sector string
	sigma  float64
	score  float64
	value  float64
}

// Build 按设计 §2.2 的规则把 policy 落成确定性目标组合。
//
// 步骤顺序（设计 §8.1 T3 行 / 任务 1–14，不许重排）：
//  1. 前置校验（fail-closed）；2. 候选清洗与三级去重；3. 成本扣减；4. 排序；
//  5. 分数变换；6. `max_positions` 截取；7. 原始权重；8. 投资比例；
//  9. 上限迭代收敛；10. 缓冲带；11. 兜底；12. 量化与残差；13. 输出；
//  14. 快照身份由 `SnapshotHash` 承担。
func Build(in Input) (Target, error) {
	// 1. 前置校验
	if err := validatePolicyHash(in.PolicyHash); err != nil {
		return Target{}, err
	}
	if err := in.Policy.Validate(); err != nil {
		// 形状已拒绝 `equal + 非 none 的分数变换`，这里只负责把错误归到正确哨兵。
		return Target{}, fmt.Errorf("%w: %v", ErrPolicyInvalid, err)
	}
	if err := validateCashRatio(in.CashRatio); err != nil {
		return Target{}, err
	}
	cur, err := currentWeights(in.Current)
	if err != nil {
		return Target{}, err
	}

	// 2. 候选清洗（空 symbol / 负 sigma / 重复 symbol 的三级 tie-break）
	cands, err := cleanCandidates(in.Candidates)
	if err != nil {
		return Target{}, err
	}
	// 3. cost_aware 扣减（长仓单次往返口径）
	applyCost(cands, in.Policy.CostAware, in.Cost)
	// 4. 排序：adjusted 降序，并列按 symbol 升序——这就是唯一的 tie-break
	sortByAdjusted(cands)
	// 5. 分数变换（排序后、加权前）
	applyScoreTransform(cands, in.Policy.ScoreTransform)
	// 6. max_positions 截取
	sel, excluded := selectTop(cands, in.Policy.MaxPositions)

	invest := 1 - in.Policy.MinCashRatio

	// 7. 原始权重
	weights, err := rawWeights(sel, in.Policy.WeightRule)
	if err != nil {
		if !errors.Is(err, errScoreSumZero) {
			return Target{}, err
		}
		// score_proportional 全零 ⇒ 归一化不可定义，走确定性兜底
		return fallbackTarget(in, sel, invest)
	}
	// 8. 投资比例：总权重 = 1 − MinCashRatio
	for i := range weights {
		weights[i] *= invest
	}
	// 9. 上限（确定性迭代收敛，最多 len+1 轮）
	if err := enforceCaps(weights, sel, in.Policy, invest); err != nil {
		return fallbackTarget(in, sel, invest)
	}
	// vol_target：确定性线性缩放，只缩仓不加杠杆（设计 §2.2 允许的确定性运算）。
	// 放在上限之后：缩放只降不升，不会重新推破第 9 步的约束。
	applyVolTarget(weights, sel, in.Policy.VolTarget)
	// 10. 缓冲带
	held := applyBufferBand(weights, sel, cur, in.Policy, invest)
	// 12. 量化（6 位小数）与残差修正
	weights = quantize(weights, sel, in.Policy)
	// 13. 输出
	return assemble(sel, excluded, weights, cur, held), nil
}

// validatePolicyHash 校验 64 位小写 hex。
func validatePolicyHash(hash string) error {
	if strings.TrimSpace(hash) == "" {
		return fmt.Errorf("%w: policy_hash 为空", ErrPolicyHashMissing)
	}
	if !isLowerHex64(hash) {
		return fmt.Errorf("%w: policy_hash=%q 不是 64 位小写 hex", ErrPolicyHashMissing, hash)
	}
	return nil
}

// validateCashRatio 校验当前现金占比。
func validateCashRatio(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%w: cash_ratio 必须是有限数，得到 %v", ErrPolicyInvalid, v)
	}
	if v < 0 || v > 1 {
		return fmt.Errorf("%w: cash_ratio 必须在 [0,1]，得到 %v", ErrPolicyInvalid, v)
	}
	return nil
}

// currentWeights 把当前持仓变成 symbol → 权重，并做 fail-closed 形状校验。
//
// 返回 map 只用于**查值**（`cur[symbol]`），从不用于遍历决定顺序。
func currentWeights(current []cdom.TargetHolding) (map[string]float64, error) {
	out := make(map[string]float64, len(current))
	sum := 0.0
	for i, h := range current {
		if strings.TrimSpace(h.Symbol) == "" {
			return nil, fmt.Errorf("%w: current[%d].symbol 为空", ErrPolicyInvalid, i)
		}
		if math.IsNaN(h.Weight) || math.IsInf(h.Weight, 0) {
			return nil, fmt.Errorf("%w: current[%d].weight 必须是有限数，得到 %v", ErrPolicyInvalid, i, h.Weight)
		}
		if h.Weight < 0 {
			return nil, fmt.Errorf("%w: current[%d].weight 必须 ≥ 0，得到 %v", ErrPolicyInvalid, i, h.Weight)
		}
		if _, dup := out[h.Symbol]; dup {
			return nil, fmt.Errorf("%w: current 重复出现 symbol=%q", ErrPolicyInvalid, h.Symbol)
		}
		out[h.Symbol] = h.Weight
		sum += h.Weight
	}
	if sum > 1+1e-9 {
		// 权重和 > 1 的目标组合不可表达（现金占比会是负数）。
		return nil, fmt.Errorf("%w: current 权重和 %v > 1", ErrPolicyInfeasible, sum)
	}
	return out, nil
}

// cleanCandidates 清洗候选并做三级去重：Score 高者胜 → Sigma 小者胜 → 先出现者胜。
//
// 去重收集用 map，但**收集顺序不构成输出顺序**：随后的 sortByAdjusted 用
// `(adjusted 降序, symbol 升序)` 完全决定次序，而 symbol 去重后唯一，
// 因此 map 迭代序不可能泄漏到结果里。
func cleanCandidates(raw []Candidate) ([]scored, error) {
	best := make(map[string]scored, len(raw))
	for i, c := range raw {
		if strings.TrimSpace(c.Symbol) == "" {
			return nil, fmt.Errorf("%w: candidates[%d].symbol 为空", ErrCandidateInvalid, i)
		}
		if math.IsNaN(c.Score) || math.IsInf(c.Score, 0) {
			return nil, fmt.Errorf("%w: candidates[%d] symbol=%q 的 score 必须是有限数，得到 %v",
				ErrCandidateInvalid, i, c.Symbol, c.Score)
		}
		if math.IsNaN(c.Sigma) || math.IsInf(c.Sigma, 0) || c.Sigma < 0 {
			return nil, fmt.Errorf("%w: candidates[%d] symbol=%q 的 sigma 必须是有限且 ≥ 0，得到 %v",
				ErrCandidateInvalid, i, c.Symbol, c.Sigma)
		}
		prev, ok := best[c.Symbol]
		if !ok {
			best[c.Symbol] = scored{symbol: c.Symbol, sector: c.Sector, sigma: c.Sigma, score: c.Score}
			continue
		}
		if betterCandidate(c.Score, c.Sigma, prev) {
			best[c.Symbol] = scored{symbol: c.Symbol, sector: c.Sector, sigma: c.Sigma, score: c.Score}
		}
	}

	out := make([]scored, 0, len(best))
	for _, v := range best {
		out = append(out, v)
	}
	return out, nil
}

// betterCandidate 实现三级 tie-break 的前两级（第三级「先出现者」由调用方
// 「只在严格更优时替换」保证：并列时不覆盖，先出现的那个留下）。
func betterCandidate(score, sigma float64, prev scored) bool {
	if score != prev.score {
		return score > prev.score
	}
	return sigma < prev.sigma
}

// applyCost 把长仓单次往返成本从分数里扣掉（`CostAware` 时）。
//
// 往返口径：买入腿付 `BuyRate`，卖出腿付 `SellRate`；同一标的各扣一次。
// 对每个候选扣的是同一个常数，因此它**不改变相对次序**——它的作用是让
// 「分数」与「净收益」同尺度，排序结果必须仍然由 `(adjusted, symbol)` 唯一决定。
func applyCost(cands []scored, aware bool, cost CostRates) {
	if !aware {
		return
	}
	roundTrip := cost.BuyRate() + cost.SellRate()
	for i := range cands {
		cands[i].score -= roundTrip
	}
}

// sortByAdjusted 按 adjusted 降序、并列按 symbol 升序排序（唯一 tie-break）。
func sortByAdjusted(cands []scored) {
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].symbol < cands[j].symbol
	})
}

// applyScoreTransform 在排序后、加权前做分数变换。
func applyScoreTransform(cands []scored, transform cport.ScoreTransform) {
	n := len(cands)
	switch transform {
	case cport.ScoreTransformRank:
		// 秩：第 i 名（0 基）取值 n-i，恒为正，因此 score_proportional 不会因它退化。
		for i := range cands {
			cands[i].value = float64(n - i)
		}
	case cport.ScoreTransformZScore:
		if n == 0 {
			return
		}
		mean := 0.0
		for _, c := range cands {
			mean += c.score
		}
		mean /= float64(n)
		variance := 0.0
		for _, c := range cands {
			d := c.score - mean
			variance += d * d
		}
		variance /= float64(n)
		std := math.Sqrt(variance)
		if std == 0 {
			// std == 0 ⇒ 全部取 0（不许 NaN）。这会把 score_proportional 推向兜底。
			for i := range cands {
				cands[i].value = 0
			}
			return
		}
		for i := range cands {
			cands[i].value = (cands[i].score - mean) / std
		}
	default: // ScoreTransformNone 及其零值
		for i := range cands {
			cands[i].value = cands[i].score
		}
	}
}

// selectTop 按 `max_positions` 截取（0 = 不限）。被排除的进 `excluded_rank`。
func selectTop(cands []scored, maxPositions int) (selected, excluded []scored) {
	if maxPositions > 0 && len(cands) > maxPositions {
		selected = append([]scored(nil), cands[:maxPositions]...)
		excluded = append([]scored(nil), cands[maxPositions:]...)
		return selected, excluded
	}
	return append([]scored(nil), cands...), nil
}

// rawWeights 计算原始权重（尚未乘投资比例、尚未受上限约束）。
func rawWeights(sel []scored, rule cport.WeightRule) ([]float64, error) {
	n := len(sel)
	weights := make([]float64, n)
	if n == 0 {
		return weights, nil
	}
	switch rule {
	case cport.WeightRuleEqual:
		for i := range weights {
			weights[i] = 1 / float64(n)
		}
	case cport.WeightRuleRiskBudget:
		sum := 0.0
		for i, c := range sel {
			if c.sigma <= 0 {
				return nil, fmt.Errorf("%w: symbol=%q 的 sigma=%v", ErrRiskBudgetRequiresSigma, c.symbol, c.sigma)
			}
			weights[i] = 1 / c.sigma
			sum += weights[i]
		}
		for i := range weights {
			weights[i] /= sum
		}
	default: // WeightRuleScoreProportional
		sum := 0.0
		for i, c := range sel {
			if c.value > 0 {
				weights[i] = c.value
				sum += c.value
			}
		}
		if sum == 0 {
			return nil, errScoreSumZero
		}
		for i := range weights {
			weights[i] /= sum
		}
	}
	return weights, nil
}

// enforceCaps 用确定性迭代把权重压进三个上限（单标的 / 前 N 名 / 板块）。
//
// 每轮：① 逐个压到上限；② 把被压掉的总量按当前权重比例分给**未触顶**者；
// ③ 若仍有违反就再来一轮。最多 `len+1` 轮；仍不可行 ⇒ 返回 `ErrPolicyInfeasible`
// （由 `Build` 转成确定的兜底）。全程无随机、无时间、无 map 迭代序。
func enforceCaps(w []float64, sel []scored, p cport.PortfolioPolicy, budget float64) error {
	if len(w) == 0 {
		return nil
	}
	rounds := len(w) + 1
	for round := 0; round < rounds; round++ {
		freed := clampToCaps(w, sel, p)
		room := budget - totalWeight(w)
		if room < 0 {
			room = 0
		}
		amount := freed
		if amount > room {
			amount = room
		}
		distribute(w, sel, p, amount)
		if capsSatisfied(w, sel, p) {
			return nil
		}
	}
	if capsSatisfied(w, sel, p) {
		return nil
	}
	return fmt.Errorf("%w: 上限约束在 %d 轮迭代内未收敛", ErrPolicyInfeasible, rounds)
}

// clampToCaps 把所有超限的权重压回上限，返回被压掉的总量。
//
// 压缩顺序固定：单标的 → 前 N 名 → 板块（板块组按板块名升序处理）。
func clampToCaps(w []float64, sel []scored, p cport.PortfolioPolicy) float64 {
	freed := 0.0
	for i := range w {
		if w[i] > p.MaxSingleWeight {
			freed += w[i] - p.MaxSingleWeight
			w[i] = p.MaxSingleWeight
		}
	}
	if p.TopN > 0 {
		k := min(p.TopN, len(w))
		sum := 0.0
		for i := 0; i < k; i++ {
			sum += w[i]
		}
		if sum > p.MaxTopNWeight+weightEpsilon && sum > 0 {
			scale := p.MaxTopNWeight / sum
			for i := 0; i < k; i++ {
				w[i] *= scale
			}
			freed += sum - p.MaxTopNWeight
		}
	}
	if p.SectorCap != nil {
		cap := *p.SectorCap
		for _, g := range sectorGroups(sel) {
			sum := 0.0
			for _, i := range g.idx {
				sum += w[i]
			}
			if sum > cap+weightEpsilon && sum > 0 {
				scale := cap / sum
				for _, i := range g.idx {
					w[i] *= scale
				}
				freed += sum - cap
			}
		}
	}
	return freed
}

// distribute 把 amount 按当前权重比例分给**未触顶**者（触顶者的额度留给现金）。
//
// 比例分的份额会被单标的余量裁掉；裁掉的部分在下一轮继续尝试，
// 因此循环上界是 len+1 次（不会无限）。
func distribute(w []float64, sel []scored, p cport.PortfolioPolicy, amount float64) {
	remaining := amount
	for iter := 0; iter < len(w)+1 && remaining > weightEpsilon; iter++ {
		eligible := eligibleIdx(w, sel, p)
		if len(eligible) == 0 {
			return
		}
		base := 0.0
		for _, i := range eligible {
			base += w[i]
		}
		given := 0.0
		for _, i := range eligible {
			share := remaining / float64(len(eligible))
			if base > 0 {
				share = remaining * w[i] / base
			}
			headroom := p.MaxSingleWeight - w[i]
			if share > headroom {
				share = headroom
			}
			if share <= 0 {
				continue
			}
			w[i] += share
			given += share
		}
		remaining -= given
		if given <= weightEpsilon {
			return
		}
	}
}

// eligibleIdx 返回「还能继续加仓而不立刻推破某个已触顶约束」的下标（升序）。
func eligibleIdx(w []float64, sel []scored, p cport.PortfolioPolicy) []int {
	topN := 0
	topNClosed := false
	if p.TopN > 0 {
		topN = min(p.TopN, len(w))
		sum := 0.0
		for i := 0; i < topN; i++ {
			sum += w[i]
		}
		topNClosed = sum >= p.MaxTopNWeight-weightEpsilon
	}
	closedSectors := make(map[string]bool)
	if p.SectorCap != nil {
		for _, g := range sectorGroups(sel) {
			sum := 0.0
			for _, i := range g.idx {
				sum += w[i]
			}
			closedSectors[g.key] = sum >= *p.SectorCap-weightEpsilon
		}
	}
	out := make([]int, 0, len(w))
	for i, c := range sel {
		if w[i] >= p.MaxSingleWeight-weightEpsilon {
			continue
		}
		if topNClosed && i < topN {
			continue
		}
		if closedSectors[c.sector] {
			continue
		}
		out = append(out, i)
	}
	return out
}

// capsSatisfied 报告三个上限是否全部满足（带容差）。
func capsSatisfied(w []float64, sel []scored, p cport.PortfolioPolicy) bool {
	for i := range w {
		if w[i] > p.MaxSingleWeight+weightEpsilon || w[i] < -weightEpsilon {
			return false
		}
	}
	if p.TopN > 0 {
		k := min(p.TopN, len(w))
		sum := 0.0
		for i := 0; i < k; i++ {
			sum += w[i]
		}
		if sum > p.MaxTopNWeight+weightEpsilon {
			return false
		}
	}
	if p.SectorCap != nil {
		for _, g := range sectorGroups(sel) {
			sum := 0.0
			for _, i := range g.idx {
				sum += w[i]
			}
			if sum > *p.SectorCap+weightEpsilon {
				return false
			}
		}
	}
	return true
}

// sectorGroup 是一个板块分组（成员按 rank 下标升序）。
type sectorGroup struct {
	key string
	idx []int
}

// sectorGroups 按板块分组；组按板块名升序（空串「未知板块」单独成组）。
func sectorGroups(sel []scored) []sectorGroup {
	byKey := make(map[string][]int, len(sel))
	for i, c := range sel {
		byKey[c.sector] = append(byKey[c.sector], i)
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]sectorGroup, 0, len(keys))
	for _, k := range keys {
		out = append(out, sectorGroup{key: k, idx: byKey[k]})
	}
	return out
}

// applyVolTarget 按年化波动目标做确定性线性缩放（对角近似，M1 不做相关性）。
//
// 只在组合波动**高于**目标时缩仓：加杠杆不在 M1 的范围（设计 §1.2 禁止任何
// 拟合/搜索式放大）。缩放只降不升，因此不会推破第 9 步的上限。
func applyVolTarget(w []float64, sel []scored, target *float64) {
	if target == nil || *target <= 0 {
		return
	}
	variance := 0.0
	for i, c := range sel {
		if c.sigma <= 0 {
			continue
		}
		x := w[i] * c.sigma
		variance += x * x
	}
	vol := math.Sqrt(variance)
	if vol <= 0 || vol <= *target {
		return
	}
	scale := *target / vol
	for i := range w {
		w[i] *= scale
	}
}

// applyBufferBand 实现缓冲带（|Δw| < band 且当前有仓 ⇒ 不动）。
//
// 若「取当前权重」会推破第 9 步的任一上限，则**放弃该标的的缓冲**（保留目标
// 权重），此时它的原因由 `increase` / `reduce` 覆盖——这是设计允许的撤销，
// 不是第二个原因字段。
func applyBufferBand(w []float64, sel []scored, cur map[string]float64, p cport.PortfolioPolicy, budget float64) map[string]bool {
	held := make(map[string]bool, len(sel))
	if p.BufferBand <= 0 {
		return held
	}
	for i, c := range sel {
		current, ok := cur[c.symbol]
		if !ok || current <= 0 {
			continue
		}
		if math.Abs(w[i]-current) >= p.BufferBand {
			continue
		}
		trial := w[i]
		w[i] = current
		if capsSatisfied(w, sel, p) {
			held[c.symbol] = true
			continue
		}
		w[i] = trial // 缓冲会越界 ⇒ 放弃缓冲，按目标权重走
	}
	// 缓冲后总和可能超投资比例 ⇒ 按比例回收
	if total := totalWeight(w); total > budget+weightEpsilon {
		scale := budget / total
		for i := range w {
			w[i] *= scale
		}
	}
	return held
}

// quantize 把权重归一到 6 位小数，并把量化残差补到权重最大者（并列取 symbol 最小者）。
//
// 补位不得让该标的超过 `MaxSingleWeight`；补不进去就让现金吸收（现金只增不减）。
// 反之若量化后总和偏大（残差为负），从权重最小者开始扣减，直到不再超——
// 否则现金占比会掉到 `MinCashRatio` 之下。
func quantize(weights []float64, sel []scored, p cport.PortfolioPolicy) []float64 {
	q := make([]float64, len(weights))
	target := 0.0
	quantizedSum := 0.0
	for i, w := range weights {
		target += w
		q[i] = roundWeight(w)
		quantizedSum += q[i]
	}
	diff := target - quantizedSum
	switch {
	case diff > weightEpsilon:
		for _, i := range orderByWeight(q, sel, true) {
			if q[i]+diff <= p.MaxSingleWeight+weightEpsilon {
				q[i] = roundWeight(q[i] + diff)
				break
			}
		}
	case diff < -weightEpsilon:
		excess := -diff
		for _, i := range orderByWeight(q, sel, false) {
			if excess <= weightEpsilon {
				break
			}
			take := math.Min(excess, q[i])
			if take <= 0 {
				continue
			}
			q[i] = roundWeight(q[i] - take)
			excess -= take
		}
	}
	return q
}

// orderByWeight 返回按权重排序的下标（并列按 symbol 升序）；desc 控制方向。
func orderByWeight(q []float64, sel []scored, desc bool) []int {
	idx := make([]int, len(q))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		ia, ib := idx[a], idx[b]
		if q[ia] != q[ib] {
			if desc {
				return q[ia] > q[ib]
			}
			return q[ia] < q[ib]
		}
		return sel[ia].symbol < sel[ib].symbol
	})
	return idx
}

// assemble 产出最终 `Target`：持仓按 symbol 升序、现金吸收余额、原因按 symbol 升序。
func assemble(sel, excluded []scored, weights []float64, cur map[string]float64, held map[string]bool) Target {
	holdings := make([]cdom.TargetHolding, 0, len(sel))
	reasons := make([]cport.LegReason, 0, len(sel)+len(excluded))
	reacted := make(map[string]bool, len(sel)+len(excluded))
	sum := 0.0
	for i, c := range sel {
		w := weights[i]
		current := cur[c.symbol]
		if w > 0 {
			holdings = append(holdings, cdom.TargetHolding{Symbol: c.symbol, Weight: w})
			sum += w
		}
		if code := legReasonFor(w, current, held[c.symbol]); code != "" {
			reasons = append(reasons, cport.LegReason{Symbol: c.symbol, Reason: code})
			reacted[c.symbol] = true
		}
	}
	for _, c := range excluded {
		// 被排序规则淘汰：即使当前有仓也记 `excluded_rank`（它解释了「为什么目标里没有它」）。
		reasons = append(reasons, cport.LegReason{Symbol: c.symbol, Reason: cport.LegReasonExcludedRank})
		reacted[c.symbol] = true
	}
	// 当前有、目标无 ⇒ close
	closing := make([]string, 0, len(cur))
	for symbol, weight := range cur {
		if weight <= 0 || reacted[symbol] {
			continue
		}
		if _, inTarget := weightOf(holdings, symbol); !inTarget {
			closing = append(closing, symbol)
		}
	}
	sort.Strings(closing)
	for _, symbol := range closing {
		reasons = append(reasons, cport.LegReason{Symbol: symbol, Reason: cport.LegReasonClose})
	}

	sort.Slice(holdings, func(i, j int) bool { return holdings[i].Symbol < holdings[j].Symbol })
	sort.Slice(reasons, func(i, j int) bool { return reasons[i].Symbol < reasons[j].Symbol })

	cash := roundWeight(1 - sum)
	if cash < 0 {
		cash = 0
	}
	return Target{Holdings: holdings, CashRatio: cash, Reasons: reasons}
}

// weightOf 报告 symbol 是否在目标持仓里（holdings 已按 symbol 升序）。
func weightOf(holdings []cdom.TargetHolding, symbol string) (float64, bool) {
	i := sort.Search(len(holdings), func(i int) bool { return holdings[i].Symbol >= symbol })
	if i < len(holdings) && holdings[i].Symbol == symbol {
		return holdings[i].Weight, true
	}
	return 0, false
}

// legReasonFor 按目标/当前的对比给出原因（空串 = 无需记录）。
func legReasonFor(target, current float64, held bool) cport.LegReasonCode {
	if held {
		return cport.LegReasonHoldInBand
	}
	if target <= 0 {
		if current > 0 {
			return cport.LegReasonClose
		}
		return ""
	}
	if current <= 0 {
		return cport.LegReasonOpen
	}
	if math.Abs(target-current) < weightEpsilon {
		return cport.LegReasonHoldInBand
	}
	if target > current {
		return cport.LegReasonIncrease
	}
	return cport.LegReasonReduce
}

// fallbackTarget 是确定性兜底（可表达的兜底**不是错误**）。
func fallbackTarget(in Input, sel []scored, invest float64) (Target, error) {
	switch in.Policy.Fallback {
	case cport.FallbackHoldCash:
		// 全现金：Holdings 为空、CashRatio = 1。兜底不写 Reasons。
		return Target{Holdings: []cdom.TargetHolding{}, CashRatio: 1}, nil
	case cport.FallbackHoldCurrent:
		holdings := make([]cdom.TargetHolding, 0, len(in.Current))
		sum := 0.0
		for _, h := range in.Current {
			w := roundWeight(h.Weight)
			if w <= 0 {
				continue
			}
			holdings = append(holdings, cdom.TargetHolding{Symbol: h.Symbol, Weight: w})
			sum += w
		}
		sort.Slice(holdings, func(i, j int) bool { return holdings[i].Symbol < holdings[j].Symbol })
		cash := roundWeight(1 - sum)
		if cash < -weightEpsilon {
			return Target{}, fmt.Errorf("%w: hold_current 的当前权重和 %v > 1，现金占比不可表达",
				ErrPolicyInfeasible, sum)
		}
		if cash < 0 {
			cash = 0
		}
		return Target{Holdings: holdings, CashRatio: cash}, nil
	default: // FallbackEqualWeight
		n := len(sel)
		if n == 0 {
			return Target{}, fmt.Errorf("%w: equal_weight 兜底没有可选标的", ErrPolicyInfeasible)
		}
		weights := make([]float64, n)
		for i := range weights {
			weights[i] = invest / float64(n)
		}
		weights = quantize(weights, sel, in.Policy)
		holdings := make([]cdom.TargetHolding, 0, n)
		sum := 0.0
		for i, c := range sel {
			if weights[i] <= 0 {
				continue
			}
			holdings = append(holdings, cdom.TargetHolding{Symbol: c.symbol, Weight: weights[i]})
			sum += weights[i]
		}
		sort.Slice(holdings, func(i, j int) bool { return holdings[i].Symbol < holdings[j].Symbol })
		cash := roundWeight(1 - sum)
		if cash < 0 {
			cash = 0
		}
		return Target{Holdings: holdings, CashRatio: cash}, nil
	}
}

// totalWeight 是权重和。
func totalWeight(w []float64) float64 {
	sum := 0.0
	for _, v := range w {
		sum += v
	}
	return sum
}

// roundWeight 把权重归一到 6 位小数（`math.Round` 半值远离零，确定性）。
func roundWeight(w float64) float64 {
	if math.IsNaN(w) || math.IsInf(w, 0) {
		return 0
	}
	scaled := w * weightScale
	rounded := math.Round(scaled)
	// 避免 -0 与浮点噪声（-0.0000001 → 0）
	if rounded == 0 {
		return 0
	}
	return rounded / weightScale
}

// isLowerHex64 报告 s 是否恰好 64 位 [0-9a-f]。
func isLowerHex64(s string) bool {
	if len(s) != 64 {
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
