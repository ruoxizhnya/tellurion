package router

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// 路由：把组合权重切成各策略的可执行预算。
//
// 这一段只做「权重 → 预算」的确定性换算，不关心预算怎么变成订单（那是执行面）。
// 两条硬要求：
//   - 结果与输入顺序无关（输出恒按策略名字典序）；
//   - Σ预算 == 预算，且取整余数按固定规则分配，不允许「谁先算谁多拿一格」。
var (
	// ErrInvalidBudget 表示预算非正、非有限，或不是 tick 的整数倍。
	ErrInvalidBudget = errors.New("router: 预算必须为正且是 tick 的整数倍")
	// ErrInvalidTick 表示最小变动单位非正。
	ErrInvalidTick = errors.New("router: tick（最小变动单位）必须为正")
)

// Allocation 是一条路由结果。
type Allocation struct {
	Strategy string  `json:"strategy"`
	Weight   float64 `json:"weight"`
	Budget   float64 `json:"budget"`
}

// Route 按组合权重把预算切给各策略。
//
// 取整规则（固定、可复算）：先按「权重 × 总格数」向下取整，剩下的格数按
// 「权重大者优先、同权按策略名字典序」逐格补齐 —— 保证 ΣBudget 恰好等于 budget，
// 且同样的输入无论以什么顺序传进来，分配结果逐位一致。
//
// budget 必须是 tick 的整数倍（浮点用 1e-9 的相对容差判定），否则拒绝：本包不替
// 调用方决定「剩下的零头去哪儿」，那会变成一条隐形的口径。
func Route(b Blend, budget, tick float64) ([]Allocation, error) {
	if err := b.Verify(); err != nil {
		return nil, err
	}
	if err := validateBudgetTick(budget, tick); err != nil {
		return nil, err
	}
	raw := budget / tick
	units := math.Round(raw)
	total := int64(units)
	if total <= 0 {
		return nil, fmt.Errorf("%w: budget=%v 不足一个 tick", ErrInvalidBudget, budget)
	}

	// 权重按策略名字典序（Blend.Weights 本来就是，但这里不依赖上游的顺序）。
	ordered := make([]Weight, len(b.Weights))
	copy(ordered, b.Weights)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Strategy < ordered[j].Strategy })

	alloc := make([]Allocation, len(ordered))
	var assigned int64
	for i, w := range ordered {
		u := int64(math.Floor(w.Weight * float64(total)))
		if u < 0 {
			return nil, fmt.Errorf("%w: %s 的权重 %v 取整为负", ErrInvalidBudget, w.Strategy, w.Weight)
		}
		alloc[i] = Allocation{Strategy: w.Strategy, Weight: w.Weight, Budget: float64(u) * tick}
		assigned += u
	}
	remainder := total - assigned
	if remainder < 0 {
		return nil, fmt.Errorf("%w: 权重合计 %v 超过 1，取整后已超发", ErrInvalidBudget, b.Sum())
	}

	// 余数补齐顺序：权重大 → 小，同权按策略名升序。全部是切片排序，不碰 map。
	order := make([]int, len(ordered))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		wa, wb := ordered[order[a]].Weight, ordered[order[b]].Weight
		if wa != wb {
			return wa > wb
		}
		return ordered[order[a]].Strategy < ordered[order[b]].Strategy
	})
	for k := int64(0); k < remainder; k++ {
		alloc[order[int(k)%len(order)]].Budget += tick
	}
	return alloc, nil
}

// Total 返回分配结果的预算合计（用于自检与报告）。
func Total(alloc []Allocation) float64 {
	var sum float64
	for _, a := range alloc {
		sum += a.Budget
	}
	return sum
}

// validateBudgetTick 是预算/步长的唯一校验口。
//
// `Route` 与 `Pipeline.Decide` 共用它：决策管线在**未启用**时也要对非法预算返回
// 400，而不是因为「反正不路由」就把错误输入放过去。
func validateBudgetTick(budget, tick float64) error {
	if math.IsNaN(tick) || math.IsInf(tick, 0) || tick <= 0 {
		return fmt.Errorf("%w: %v", ErrInvalidTick, tick)
	}
	if math.IsNaN(budget) || math.IsInf(budget, 0) || budget <= 0 {
		return fmt.Errorf("%w: %v", ErrInvalidBudget, budget)
	}
	raw := budget / tick
	units := math.Round(raw)
	if math.Abs(raw-units) > 1e-9*math.Max(1, math.Abs(raw)) {
		return fmt.Errorf("%w: budget=%v tick=%v 不是整数倍", ErrInvalidBudget, budget, tick)
	}
	if int64(units) <= 0 {
		return fmt.Errorf("%w: budget=%v 不足一个 tick", ErrInvalidBudget, budget)
	}
	return nil
}

