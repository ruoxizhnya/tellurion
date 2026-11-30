package marketimpact

// I-V22.P4 改写：把「缺失默认零冲击」的旧断言换成「缺失必须报错」。
//
// 旧用例 `TestMarketImpact_ZeroADV` 断言 `CalculateImpact(1000, 0) == 0` ——
// 它把 ADR-048 D5 明令禁止的行为（缺失伪装成零）写成了期望值。现在同一场景
// 必须是 `ErrLiquidityUnknown`。

import (
	"errors"
	"math"
	"testing"
)

func TestMarketImpact_EstimateImpact(t *testing.T) {
	m := MarketImpactModel{Sigma: 0.02, LiquidityFactor: 1.0}
	// frac = 1000/100000 = 0.01, sqrt(0.01) = 0.1
	// impact = 0.02 * 0.1 * 1.0 = 0.002
	got, err := m.EstimateImpact(1000, 100000)
	if err != nil {
		t.Fatalf("EstimateImpact 返回错误: %v", err)
	}
	if math.Abs(got-0.002) > 1e-9 {
		t.Errorf("EstimateImpact = %v, want %v", got, 0.002)
	}
}

func TestMarketImpact_MissingLiquidityRejected(t *testing.T) {
	m := MarketImpactModel{Sigma: 0.02, LiquidityFactor: 1.0}
	for _, adv := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		got, err := m.EstimateImpact(1000, adv)
		if !errors.Is(err, ErrLiquidityUnknown) {
			t.Errorf("ADV=%v 必须返回 ErrLiquidityUnknown（不得静默 0），实际 err=%v got=%v", adv, err, got)
		}
		if got != 0 {
			t.Errorf("ADV=%v 错误路径不得带出冲击值（got=%v）", adv, got)
		}
	}
}

func TestMarketImpact_MissingParameterRejected(t *testing.T) {
	for _, sigma := range []float64{-0.02, math.NaN(), math.Inf(1)} {
		m := MarketImpactModel{Sigma: sigma}
		if _, err := m.EstimateImpact(1000, 100000); !errors.Is(err, ErrParameterMissing) {
			t.Errorf("Sigma=%v 非法必须返回 ErrParameterMissing，实际 %v", sigma, err)
		}
	}
	if _, err := (&MarketImpactModel{Sigma: 0.02, LiquidityFactor: -1}).EstimateImpact(1000, 100000); !errors.Is(err, ErrParameterMissing) {
		t.Errorf("负 LiquidityFactor 必须拒绝，实际 %v", err)
	}
}

// TestMarketImpact_SigmaZeroIsUncalibrated 钉住收紧后的语义（2026-12-01）：
// Sigma==0 是「未校准」而不是「零冲击」——必须报 ErrParameterMissing，让下游
// 走保守回退（fixed haircut），不得静默地把「没校准」当成「没成本」。
//
// 旧口径（Sigma=0 ⇒ 冲击 0）已废弃：它把配置缺失伪装成「这笔大单免费」，
// 与 V-34「未知流动性不得返回零冲击」同源，同样是系统性低估成本。
func TestMarketImpact_SigmaZeroIsUncalibrated(t *testing.T) {
	m := MarketImpactModel{Sigma: 0}
	got, err := m.EstimateImpact(100000, 100000)
	if !errors.Is(err, ErrParameterMissing) {
		t.Fatalf("Sigma=0 必须报 ErrParameterMissing（未校准），实际 err=%v got=%v", err, got)
	}
	if got != 0 {
		t.Errorf("拒绝时不得返回可用冲击值，实际 %v", got)
	}
}

func TestMarketImpact_ZeroOrderIsTrueZero(t *testing.T) {
	m := MarketImpactModel{Sigma: 0.02}
	got, err := m.EstimateImpact(0, 100000)
	if err != nil {
		t.Fatalf("零委托量不是「缺数据」，不应报错: %v", err)
	}
	if got != 0 {
		t.Errorf("零委托量冲击应为 0，实际 %v", got)
	}
	if _, err := m.EstimateImpact(-5, 100000); !errors.Is(err, ErrInvalidOrderQty) {
		t.Errorf("负委托量必须拒绝，实际 %v", err)
	}
}

func TestMarketImpact_LargeOrder(t *testing.T) {
	m := MarketImpactModel{Sigma: 0.02, LiquidityFactor: 1.0}
	const adv = 100000
	small, err := m.EstimateImpact(1000, adv) // 1% of ADV
	if err != nil {
		t.Fatalf("EstimateImpact small: %v", err)
	}
	large, err := m.EstimateImpact(10000, adv) // 10% of ADV
	if err != nil {
		t.Fatalf("EstimateImpact large: %v", err)
	}
	if small <= 0 {
		t.Fatalf("small order impact = %v, want > 0", small)
	}
	if large <= small {
		t.Errorf("large order impact (%v) should exceed small order impact (%v)", large, small)
	}
}

func TestMarketImpact_SlippageCost(t *testing.T) {
	m := MarketImpactModel{Sigma: 0.02, LiquidityFactor: 1.0}
	// impact = 0.002, cost = 0.002 * 1000 * 50 = 100 CNY
	got, err := m.EstimateSlippageCost(1000, 100000, 50)
	if err != nil {
		t.Fatalf("EstimateSlippageCost: %v", err)
	}
	if math.Abs(got-100.0) > 1e-6 {
		t.Errorf("EstimateSlippageCost = %v, want %v", got, 100.0)
	}
	if _, err := m.EstimateSlippageCost(1000, 0, 50); !errors.Is(err, ErrLiquidityUnknown) {
		t.Errorf("成本口径同样不得在缺流动性时静默返回 0，实际 %v", err)
	}
}
