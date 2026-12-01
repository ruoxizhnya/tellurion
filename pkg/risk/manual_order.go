package risk

// 手工单（`POST /api/execution/orders`）的**可判闸门**输入面：硬边界（V-33）。
//
// 2026-12-01 判定（ADR-046 补篇 §11）：六道门里只有硬边界的输入腿在今天真的在场 ——
// 账户权益、参考价、单票权重上限都已经被 `CheckOrder` 使用，只差把它们接到链上。
// 其余五道（新鲜度/熔断/冷静期/换手/流动性）各自缺生产者或取数口，仍如实报
// `not_evaluated`，不为凑绿补默认值。
//
// 两条纪律：
//   - **权益与参考价只从 `CheckOrder` 的同一个 `PortfolioReader` 取**（单一口径），
//     不在 handler 里另算一份市值或价格；
//   - 杠杆不是「默认 1」，而是**结构性事实**：本通道的提单接口
//     （`SubmitOrder(symbol, direction, orderType, quantity, price)`）没有融资/杠杆
//     字段，订单在结构上不可能是杠杆单。`ManualOrderLeverage` 与守卫用例
//     `TestManualOrderRequestHasNoLeverageField` 一起把这条事实钉住：谁给请求加了
//     杠杆字段却没同步接上这道门，用例就会红。

import (
	"context"
	"fmt"
)

// ManualOrderLeverage 是手工单的杠杆口径：**结构性 1**（无融资通道），不是配置默认值。
//
// 它送进 `Bounds.MaxLeverage` 比较：只要提单接口没有融资字段，`Leverage > 1`
// 在结构上不可能发生；一旦有人加了融资，这条常量与守卫用例会一起暴露缺口。
const ManualOrderLeverage = 1.0

// ManualOrderBounds 从 `CheckOrder` 的同一份限额派生手工单的硬边界。
//
// 取数口径：
//   - 单票权重上限：`policy.Config.MaxPositionWeight`（与 `CheckOrder` 的权重裁决同源）；
//   - 版本：快照里的 `ParameterBoundsVersionHash`；未接入 risk 服务时（builtin_default）
//     没有快照 hash，用固定标签 `manual-order-builtin-default` —— 数值仍由
//     `Bounds.VersionHash()` 的内容摘要兜底，原地改常数会被发现；
//   - 杠杆：`ManualOrderLeverage`（结构性事实）；
//   - 参与率：`policy.ParameterBounds.ParticipationCap`（契约 `v0.22.0` 的
//     `participation_cap`）。**未登记（nil）就不填**（留 0 = 本链没有流动性门），
//     不拿任何别的上限顶替 —— 换手占的是自己的净值、参与率占的是市场成交量，
//     量纲不同，拿前者当后者就是编上限。显式非法值（0/负/NaN/Inf/>1）在装配期拒。
func ManualOrderBounds(policy Policy) (Bounds, error) {
	if !positive(policy.Config.MaxPositionWeight) || policy.Config.MaxPositionWeight > 1 {
		return Bounds{}, fmt.Errorf(
			"risk: 手工单硬边界需要 (0,1] 内的单票权重上限，得到 %v（来源 %s）—— 拿不到就不许装配这道门",
			policy.Config.MaxPositionWeight, policy.Source)
	}
	version := policy.ParameterBoundsVersionHash
	if version == "" {
		// 未接入 risk 服务：没有快照内容地址。用明确标签而不是空串 —— 空串会被
		// Bounds 校验当成「没有版本号的口径」直接拒。
		version = "manual-order-builtin-default"
	}
	bounds := Bounds{
		MaxPositionWeight: policy.Config.MaxPositionWeight,
		MaxLeverage:       ManualOrderLeverage,
		BoundsVersion:     version,
	}
	// 参与率是可选登记：契约的 `Validate` 已挡非法值，这里再挡一次是因为 `Policy`
	// 也可能被装配层手工构造 —— 显式给的非法上限必须在装配期失败，不得流进门。
	if pb := policy.ParameterBounds; pb != nil && pb.ParticipationCap != nil {
		cap := *pb.ParticipationCap
		if !positive(cap) || !finite(cap) || cap > 1 {
			return Bounds{}, fmt.Errorf(
				"risk: 手工单的参与率上限必须落在 (0,1]，得到 %v（来源 %s；未登记请省略 participation_cap，不要写 0）",
				cap, policy.Source)
		}
		bounds.ParticipationCap = cap
	}
	return bounds, nil
}

// AccountFacts 是把一张订单折成「目标权重」所需的最小事实面。
//
// 它刻意与 `PortfolioReader` 同形：手工单的权重口径必须和 `CheckOrder` 完全一致，
// 两处各取一份会变成两套市值/价格口径（ADR-048 D1 的同源问题）。
type AccountFacts interface {
	AccountView(ctx context.Context) (AccountView, error)
	ReferencePrice(ctx context.Context, symbol string) (float64, error)
}

// AccountFacts 暴露本引擎的账户事实读取面（nil 安全）。
//
// 返回 nil 表示装配期没有注入读取器 —— 调用方必须拒绝裁决，不能当成「权重为 0」。
func (r *StandardRiskEngine) AccountFacts() AccountFacts {
	if r == nil || r.portfolio == nil {
		return nil
	}
	return r.portfolio
}

// OrderTargetWeight 用 `quantity × 参考价 / 权益` 折算目标权重，并把折算所用的
// 参考价与权益一并返回（链上后续裁剪步要用同一份数，不得各自再取一次）。
//
// 三处 fail-closed：缺读取器、参考价取不到、权益非正 —— 都返回错误，绝不当成
// 「权重 0 合法」。限价单用请求价（它就是这笔单的价格），市价单用参考价。
func OrderTargetWeight(ctx context.Context, facts AccountFacts, symbol string, quantity, price float64) (weight, referencePrice, equity float64, err error) {
	if facts == nil {
		return 0, 0, 0, fmt.Errorf("risk: 缺账户事实读取面 —— 无法把订单折算成目标权重（不把未知当成权重 0）")
	}
	if !positive(quantity) || !finite(quantity) {
		return 0, 0, 0, fmt.Errorf("risk: 订单数量 %v 非法，无法折算目标权重", quantity)
	}
	ref := price
	if !positive(ref) || !finite(ref) {
		ref, err = facts.ReferencePrice(ctx, symbol)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("risk: %s 参考价取不到：%w", symbol, err)
		}
	}
	if !positive(ref) || !finite(ref) {
		return 0, 0, 0, fmt.Errorf("risk: %s 参考价 %v 非法 —— 无法折算目标权重", symbol, ref)
	}
	view, err := facts.AccountView(ctx)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("risk: 账户快照取不到：%w", err)
	}
	if !positive(view.Equity) || !finite(view.Equity) {
		return 0, 0, 0, fmt.Errorf("risk: 账户权益 %v 非正 —— 无法把订单折算成权重", view.Equity)
	}
	return quantity * ref / view.Equity, ref, view.Equity, nil
}
