package execution

// I-V22.P4（E-V22-3）的消费侧：冲击模型「算不出来」时执行服务怎么办。
//
// 关键裁决（与 pkg/marketimpact 的缺失语义配套）：
//   - `adv<=0`（流动性未知）：退到 fixed haircut，**不返回零冲击**；
//   - 模型参数非法或未校准（`Sigma<=0`，含 0）：同样退到 fixed haircut，
//     让「没校准」在成交价上可见；
//
// 三条都是「不把算不出来伪装成 0」的不同侧面，压在不同分支上才看得见。

import (
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/fees"
	"github.com/stretchr/testify/assert"
	"tellurion/pkg/domain"
)

func impactConfig(sigma float64) domain.ExecutionConfig {
	cfg := domain.ExecutionConfig{SlippageModel: "impact", ImpactSigma: sigma, ImpactLiquidityFactor: 1.0}
	return cfg
}

func TestCostModel_ImpactModelErrorFallsBackToFixed(t *testing.T) {
	t.Parallel()

	const price = 100.0
	const fixedRate = 0.001 // fees.FixedSlippageRate

	// 参数非法（Sigma<0）：模型报错 → 退 fixed，不得零冲击。
	illegal := NewCostModel(impactConfig(-1))
	assert.InDelta(t, price*(1+fixedRate),
		illegal.SlippagePrice(price, cdom.DirectionLong, 10_000, 1e6, price, price), 1e-9,
		"模型拒绝时必须退 fixed haircut（买入加价）")
	assert.InDelta(t, price*(1-fixedRate),
		illegal.SlippagePrice(price, cdom.DirectionClose, 10_000, 1e6, price, price), 1e-9)

	// 流动性未知：走既有 adv<=0 分支，同样 fixed。
	noLiquidity := NewCostModel(impactConfig(0.02))
	assert.InDelta(t, price*(1+fixedRate),
		noLiquidity.SlippagePrice(price, cdom.DirectionLong, 10_000, 0, price, price), 1e-9)

	// 正常参数：sqrt 律生效，冲击 = 0.02×sqrt(0.01)×1 = 0.002。
	normal := NewCostModel(impactConfig(0.02))
	assert.InDelta(t, price*(1+0.002),
		normal.SlippagePrice(price, cdom.DirectionLong, 10_000, 1e6, price, price), 1e-9)
	assert.InDelta(t, price*(1-0.002),
		normal.SlippagePrice(price, cdom.DirectionClose, 10_000, 1e6, price, price), 1e-9)

	// Sigma==0（未校准）：按 W3 收紧后的语义同样算「不可判定」→ fixed 回退，
	// 让「参数没填」在执行价上可见，而不是静默零冲击。
	uncalibrated := NewCostModel(impactConfig(0))
	assert.InDelta(t, price*(1+fixedRate),
		uncalibrated.SlippagePrice(price, cdom.DirectionLong, 10_000, 1e6, price, price), 1e-9,
		"Sigma=0 是未校准，必须可见（fixed 回退），不得静默零冲击")
	assert.Equal(t, 0.001, fees.FixedSlippageRate, "回落常量本身是 0.1%")
}
