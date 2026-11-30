package expression

import (
	"fmt"
	"sort"

	"tellurion/pkg/domain"
)

// RiskConfig configures a RiskController.
//
// MaxDrawdown is accepted but NOT enforced in v1: the backtest engine
// owns the equity curve and is the right place for drawdown-based halt
// logic. v2 will wire it when the engine exposes a CurrentDrawdown()
// hook. The field is kept here so configs can carry the intent forward.
type RiskConfig struct {
	MaxPositionPct   float64 // max weight per single stock (default 0.10)
	MaxDrawdown      float64 // accepted but NOT enforced in v1 (see doc)
	MaxOpenPositions int     // max concurrent positions (default 20)
	MinCashBuffer    float64 // keep at least this fraction in cash (default 0.05)
}

// RiskController applies pre-trade risk checks to proposed weights.
//
// Config-driven (no DSL). The controller clamps per-position weights,
// enforces a maximum number of open positions (keeping the top-N by
// weight), and ensures a minimum cash buffer is preserved.
type RiskController struct {
	cfg RiskConfig
}

// NewRiskController validates the config and applies defaults.
//
// Defaults: MaxPositionPct=0.10, MaxOpenPositions=20, MinCashBuffer=0.05.
// Returns an error if any cap is negative.
func NewRiskController(cfg RiskConfig) (*RiskController, error) {
	if cfg.MaxPositionPct <= 0 {
		cfg.MaxPositionPct = 0.10
	}
	if cfg.MaxOpenPositions <= 0 {
		cfg.MaxOpenPositions = 20
	}
	if cfg.MinCashBuffer < 0 {
		cfg.MinCashBuffer = 0.05
	}
	if cfg.MaxPositionPct < 0 || cfg.MaxOpenPositions < 0 || cfg.MinCashBuffer < 0 {
		return nil, fmt.Errorf("risk: caps cannot be negative")
	}
	return &RiskController{cfg: cfg}, nil
}

// Check applies risk limits to a weights map and returns the filtered
// result.
//
//   - Each weight is clamped to [0, MaxPositionPct].
//   - If the number of non-zero weights exceeds MaxOpenPositions, only
//     the top-N by weight are kept; the rest are set to 0 (and removed
//     from the returned map).
//   - If the sum of weights exceeds (1 - MinCashBuffer), all weights
//     are scaled down proportionally to fit.
//
// The portfolio parameter is accepted for future use (e.g. counting
// existing positions toward MaxOpenPositions); it may be nil.
func (r *RiskController) Check(weights map[string]float64, portfolio *domain.Portfolio) (map[string]float64, error) {
	_ = portfolio // reserved for future position-aware checks

	if len(weights) == 0 {
		return map[string]float64{}, nil
	}

	// Step 1: clamp each weight to [0, MaxPositionPct].
	clamped := make(map[string]float64, len(weights))
	for symbol, w := range weights {
		if w < 0 {
			w = 0
		}
		if w > r.cfg.MaxPositionPct {
			w = r.cfg.MaxPositionPct
		}
		if w > 0 {
			clamped[symbol] = w
		}
	}

	// Step 2: enforce MaxOpenPositions (keep top-N by weight).
	if len(clamped) > r.cfg.MaxOpenPositions {
		type entry struct {
			symbol string
			weight float64
		}
		// 遍历顺序必须定序（sortedSymbols）：Go 的 map 迭代顺序随机，而
		// sort.Slice 是不稳定排序 —— 等权 sizing 下大量 weight 完全相同，
		// 「谁进 top-N」若由 map 序决定，同一请求重跑就会选中不同的 N 只
		// （实测 114 笔 vs 108 笔）。排序键补 symbol 升序作为平手裁决，
		// 让 top-N 的取舍只由输入决定。
		entries := make([]entry, 0, len(clamped))
		for _, s := range sortedSymbols(clamped) {
			entries = append(entries, entry{s, clamped[s]})
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].weight != entries[j].weight {
				return entries[i].weight > entries[j].weight
			}
			return entries[i].symbol < entries[j].symbol
		})
		// Keep only the top MaxOpenPositions.
		kept := make(map[string]float64, r.cfg.MaxOpenPositions)
		for i := 0; i < r.cfg.MaxOpenPositions && i < len(entries); i++ {
			kept[entries[i].symbol] = entries[i].weight
		}
		clamped = kept
	}

	// Step 3: enforce MinCashBuffer (sum ≤ 1 - MinCashBuffer).
	maxTotal := 1.0 - r.cfg.MinCashBuffer
	// 求和同样按定序遍历：浮点加法不满足结合律，换一种顺序尾数就不同
	// （tracker 包对同一个坑有过实测记录 P1-14）。顺序一旦漂移，缩放比
	// 就漂移，最后变成不同的股数。
	sum := 0.0
	for _, s := range sortedSymbols(clamped) {
		sum += clamped[s]
	}
	if sum > maxTotal && sum > 0 {
		scale := maxTotal / sum
		for s := range clamped {
			clamped[s] *= scale
		}
	}

	return clamped, nil
}

// sortedSymbols 返回 map 的键，按字典序排好。
//
// 与 pkg/backtest 的 sortedKeys 同一个理由：任何「遍历 map 后做取舍 /
// 做浮点累加」的路径，不先定序就等于把结果交给运行时的随机迭代顺序。
func sortedSymbols[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
