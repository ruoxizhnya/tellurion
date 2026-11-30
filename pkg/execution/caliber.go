package execution

// V-22.P3 / I-V22.P3：费用口径版本化。
//
// 成本公式只有一份，在 pkg/execution（ADR-048 D4）。为了让「改公式」变成
// 「换口径版本」而不是「成本悄悄漂移」，这里给费用核一个显式口径标识：
//
//   - 口径一改，`FeeCaliberID` 必须换新号；
//   - 不同口径的指标不可直接比较（ADR-048 D3）；
//   - 调用方（run provenance / run_spec）应把 `Caliber().ID` 记进本次 run 的
//     身份，使「这组费用是用哪版口径算的」可追溯。
//
// 版本号字符串是**契约**：不得为了省事复用旧号覆盖新公式。

import "github.com/ruoxizhnya/tellurion-contracts/fees"

// FeeCaliberID 是当前佣金/费用口径的版本标识（ashare-commission-v1）。
const FeeCaliberID = "ashare-commission-v1"

// FeeCaliber 是一次费用核算口径的快照（带版本号与生效参数）。
type FeeCaliber struct {
	// ID 是口径版本号（FeeCaliberID）。
	ID string
	// CommissionRate 是生效的佣金费率。
	CommissionRate float64
	// MinCommission 是生效的最低佣金。
	MinCommission float64
	// SlippageModel 是滑点模型名。
	SlippageModel string
	// SlippageRate 是生效的 fixed 滑点费率（零值回落 fees.FixedSlippageRate）。
	SlippageRate float64
}

// Caliber 返回成本核当前生效的费用口径快照。
//
// 滑点费率取「生效值」而非配置原文（零值回落 fees.FixedSlippageRate），
// 与 SlippagePrice 的分支保持一致——否则会出现「跑的是 A、记的是 B」。
func (m *CostModel) Caliber() FeeCaliber {
	rate := m.config.SlippageRate
	if rate <= 0 {
		rate = fees.FixedSlippageRate
	}
	return FeeCaliber{
		ID:             FeeCaliberID,
		CommissionRate: m.config.CommissionRate,
		MinCommission:  m.config.MinCommission,
		SlippageModel:  m.config.SlippageModel,
		SlippageRate:   rate,
	}
}
