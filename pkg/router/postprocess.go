package router

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// 权重的后处理（设计 §V-42 `I-V42.P4` 的权重段）：归一 → 上限 → 取整 → 再归一。
//
// # 顺序是钉死的，不是实现细节
//
// 这四步**不可交换**：上限作用在取整前，取整作用在再归一前，每一步都把上一步的输出
// 当成唯一输入。换顺序不是「换个写法」，而是换了一套权重（`postprocess_test.go` 里的
// 对调用例用同一组输入算出不同的数，把这件事钉住）。
//
// 钉顺序的理由不是洁癖：并行的另一条腿（`pkg/risk/manager.go` 的后处理链）只要有人
// 「顺手」调整一步，报告里的权重就再也复算不出来 —— 而 E-V42-4 的全部结论都建立在
// 「同一输入逐位一致」上。
//
// # 两条如实登记的后果（不许在别处偷偷补回）
//
//   - **取整会把小于半格的权重归零**：`math.Round(w/grid)*grid` 对 0.004、grid=0.01
//     得 0。想让它活着就调小 grid，别在取整后面偷偷保底。
//   - **上限作用在「取整前、再归一前」的中间向量上**：再归一会把被压掉的那部分份额按
//     比例放回其余策略，所以最终向量里原本被压过的策略仍可能高于上限。本函数不替调用方
//     做这个决定 —— 它会把这些策略点名放进 `Breaches`，要不要因超限拒绝由 `Gate` /
//     调用方裁决。单趟压缩能压住「独大」，压不到「硬上限」，这是这套顺序的性质。
var (
	// ErrEmptyWeights 表示后处理收到空权重。
	ErrEmptyWeights = errors.New("router: 后处理收到空权重")
	// ErrInvalidMaxWeight 表示上限配置越界（[0,1]，0 表示不设上限）。
	ErrInvalidMaxWeight = errors.New("router: 权重上限必须在 [0,1] 内（0 表示不设上限）")
	// ErrInvalidGrid 表示取整粒度越界（[0,1]，0 表示不取整）。
	ErrInvalidGrid = errors.New("router: 取整粒度必须在 [0,1] 内（0 表示不取整）")
	// ErrZeroWeight 表示某一步之后权重质量全为零（取整粒度太粗会把全部权重归零）。
	ErrZeroWeight = errors.New("router: 后处理后权重质量为零")
	// ErrUnknownStep 表示管线里出现了未实现的步骤（顺序列表被改错时的兜底）。
	ErrUnknownStep = errors.New("router: 后处理管线出现未知步骤")
)

// Step 是后处理管线的一步（只用于把顺序写进测试与报告，不参与计算）。
type Step string

const (
	// StepNormalize 是第一步：按权重合计归一。
	StepNormalize Step = "normalize"
	// StepCap 是第二步：把超过上限的权重视为上限。
	StepCap Step = "cap"
	// StepRound 是第三步：按粒度取整。
	StepRound Step = "round"
	// StepRenormalize 是第四步：取整后再次归一。
	StepRenormalize Step = "renormalize"
)

// PostProcessSteps 返回后处理管线的**固定顺序**。
//
// 它是给测试与报告用的：`postprocess_test.go` 直接断言这个切片，所以「把 cap 挪到 round
// 后面」这种改动会先挂在顺序断言上，而不是碰巧因为某组数字相同而蒙混过关。
func PostProcessSteps() []Step {
	return []Step{StepNormalize, StepCap, StepRound, StepRenormalize}
}

// PostProcessConfig 是后处理参数。两个零值都表示「这一步不施加约束」。
type PostProcessConfig struct {
	MaxWeight float64 `json:"max_weight"` // 上限；0 表示不设上限
	Grid      float64 `json:"grid"`       // 取整粒度；0 表示不取整
}

// PostProcessResult 是后处理的结果与账。
//
// 账要能回答「哪条被压过、哪条压完还超」：只给一个权重数组回来，报告就没法解释
// 为什么 alpha 从 0.62 变成 0.4648。
type PostProcessResult struct {
	Blend    Blend             `json:"blend"`
	Config   PostProcessConfig `json:"config"`
	Capped   []string          `json:"capped"`   // 被上限压过的策略（同序）
	Breaches []string          `json:"breaches"` // 再归一后仍高于上限的策略（同序）
	Rounded  int               `json:"rounded"`  // 被取整改动过（不等）的策略数
}

// PostProcess 按 归一 → 上限 → 取整 → 再归一 处理权重。
//
// 输入必须是一份可复算的 Blend（`Verify` 通过）：后处理的产物要接着进路由与报告，
// 进来的时候就已经被改过的权重不该被「加工成看起来可复算」的样子。
func PostProcess(b Blend, cfg PostProcessConfig) (PostProcessResult, error) {
	if err := b.Verify(); err != nil {
		return PostProcessResult{}, err
	}
	if len(b.Weights) == 0 {
		return PostProcessResult{}, ErrEmptyWeights
	}
	if math.IsNaN(cfg.MaxWeight) || cfg.MaxWeight < 0 || cfg.MaxWeight > 1 {
		return PostProcessResult{}, fmt.Errorf("%w: %v", ErrInvalidMaxWeight, cfg.MaxWeight)
	}
	if math.IsNaN(cfg.Grid) || cfg.Grid < 0 || cfg.Grid > 1 {
		return PostProcessResult{}, fmt.Errorf("%w: %v", ErrInvalidGrid, cfg.Grid)
	}

	weights := make([]Weight, len(b.Weights))
	copy(weights, b.Weights)
	sort.Slice(weights, func(i, j int) bool { return weights[i].Strategy < weights[j].Strategy })

	result := PostProcessResult{Config: cfg}

	// 顺序只有一个来源：PostProcessSteps()。这里不写死四段代码，是为了让「换顺序」
	// 必须改那一个列表 —— 改了它，顺序断言与数字断言会一起红，不会出现「列表写着 A、
	// 代码跑着 B」的错位。
	for _, step := range PostProcessSteps() {
		if err := applyStep(step, weights, cfg, &result); err != nil {
			return PostProcessResult{}, fmt.Errorf("%w（%s）", err, step)
		}
	}

	// 如实点名：再归一后仍高于上限的策略（不静默放行、也不私自强改回去）。
	if cfg.MaxWeight > 0 {
		for i := range weights {
			if weights[i].Weight > cfg.MaxWeight {
				result.Breaches = append(result.Breaches, weights[i].Strategy)
			}
		}
	}

	processed := Blend{Lambda: b.Lambda, Weights: weights}
	processed.Digest = blendDigest(processed)
	result.Blend = processed
	return result, nil
}

// applyStep 执行管线里的一步。
func applyStep(step Step, weights []Weight, cfg PostProcessConfig, result *PostProcessResult) error {
	switch step {
	case StepNormalize, StepRenormalize:
		return normalizeWeights(weights)
	case StepCap:
		if cfg.MaxWeight <= 0 {
			return nil
		}
		for i := range weights {
			if weights[i].Weight > cfg.MaxWeight {
				weights[i].Weight = cfg.MaxWeight
				result.Capped = append(result.Capped, weights[i].Strategy)
			}
		}
		return nil
	case StepRound:
		if cfg.Grid <= 0 {
			return nil
		}
		for i := range weights {
			before := weights[i].Weight
			weights[i].Weight = math.Round(weights[i].Weight/cfg.Grid) * cfg.Grid
			if weights[i].Weight != before {
				result.Rounded++
			}
		}
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrUnknownStep, step)
	}
}

// normalizeWeights 按切片顺序把权重除以合计（固定顺序，逐位可复算）。
func normalizeWeights(weights []Weight) error {
	var total float64
	for i := range weights {
		total += weights[i].Weight
	}
	if total <= 0 {
		return fmt.Errorf("%w: Σ=%v", ErrZeroWeight, total)
	}
	for i := range weights {
		weights[i].Weight /= total
	}
	return nil
}
