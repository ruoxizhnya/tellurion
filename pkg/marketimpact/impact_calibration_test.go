package marketimpact

// I-V22.P4（E-V22-3）判据：平方根冲击模型的**可校准性自检**与缺失语义。
//
// 这里做的不是「用真实成交校准参数」——那需要账本成交 + 行情分时段回归，
// 归 analytics 仓的 V-37 TCA 链（core 只出逐笔分解与账本）。本用例证明两件事，
// 也是 E-V22-3 失败条件「缺失默认零冲击」的直接反证：
//
//  1. 模型对「参与率」的函数形式是 sqrt 律：`impact / sqrt(qty/ADV)` 在
//     任意参与率上恒等于 `Sigma × LiquidityFactor`（可校准的前提）；
//  2. 给定一组由已知 Sigma 生成的观测（模拟 analytics 从账本算出的
//     参与率 → 实现冲击），最小二乘能**恢复**该 Sigma —— 校准链路在数学上闭合。
//
// 报告里的数字全部来自本测试的真实输出（`t.Logf`），不是手写期望值。

import (
	"math"
	"testing"
)

// fitSigma 是测试内的最小二乘逆解：给定 (participation, impactFraction) 观测，
// 解 `impact = sigma * sqrt(participation) * lf` 里的 sigma（lf 固定为 1）。
//
// 刻意放在测试里而不是包内 API：真实校准（分标的分时段、带噪声与异常剔除）
// 归 analytics；core 只保证模型形式可逆。
func fitSigma(participation, impact []float64) float64 {
	var num, den float64
	for i := range participation {
		x := math.Sqrt(participation[i])
		num += x * impact[i]
		den += x * x
	}
	if den == 0 {
		return 0
	}
	return num / den
}

func TestImpactCalibration(t *testing.T) {
	t.Run("sqrt 律：impact / sqrt(参与率) 恒等于 Sigma×lf", func(t *testing.T) {
		m := MarketImpactModel{Sigma: 0.02, LiquidityFactor: 1.0}
		const adv = 1_000_000
		for _, qty := range []float64{10_000, 50_000, 100_000, 500_000} {
			impact, err := m.EstimateImpact(qty, adv)
			if err != nil {
				t.Fatalf("qty=%v: %v", qty, err)
			}
			participation := qty / adv
			ratio := impact / math.Sqrt(participation)
			if math.Abs(ratio-0.02) > 1e-12 {
				t.Errorf("qty=%.0f 参与率 %.2f%%：impact/sqrt(p)=%.12f，期望 0.02（sqrt 律不成立）",
					qty, participation*100, ratio)
			}
			t.Logf("参与率 %.1f%% → impact %.2fbps（%.6f）", participation*100, impact*10_000, impact)
		}
	})

	t.Run("校准回环：最小二乘能从观测恢复 Sigma", func(t *testing.T) {
		const truth = 0.018
		m := MarketImpactModel{Sigma: truth, LiquidityFactor: 1.0}
		const adv = 2_000_000.0
		quantities := []float64{20_000, 60_000, 120_000, 400_000, 800_000}

		participation := make([]float64, 0, len(quantities))
		observed := make([]float64, 0, len(quantities))
		for _, qty := range quantities {
			impact, err := m.EstimateImpact(qty, adv)
			if err != nil {
				t.Fatalf("qty=%v: %v", qty, err)
			}
			participation = append(participation, qty/adv)
			observed = append(observed, impact)
		}

		recovered := fitSigma(participation, observed)
		if math.Abs(recovered-truth) > 1e-12 {
			t.Errorf("恢复 Sigma=%.12f，真值 %.12f（校准链路不闭合）", recovered, truth)
		}
		t.Logf("校准回环：真值 Sigma=%.4f → 恢复 %.6f（5 个观测点，ADV=%.0f）",
			truth, recovered, adv)
	})

	t.Run("缺失语义：缺流动性拒绝；非法参数拒绝（不返回 0 冲击）", func(t *testing.T) {
		m := MarketImpactModel{Sigma: 0.02}
		if got, err := m.EstimateImpact(100_000, 0); err == nil {
			t.Errorf("ADV=0 必须拒绝（旧 API 在此返回 0，正是 E-V22-3 的失败条件），实际 got=%v", got)
		}
		illegal := MarketImpactModel{Sigma: -1}
		if got, err := illegal.EstimateImpact(100_000, 1_000_000); err == nil {
			t.Errorf("负 Sigma 必须拒绝，实际 got=%v", got)
		}
	})
}
