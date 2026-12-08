package backtest

// V3A-01 / R1-3 前置：把组合链接进**日循环**的 shadow 调用点（只留痕、不改成交）。
//
// 为什么到这一步才接：R1-1 给了端口与三态，R1-2 给了装配，但没人真的在调仓日
// 调它——「零件都在、没通电」。本文件补上那根线：shadow 模式下，每有候选信号的
// 交易日跑一次 `policy.Build`，把「若由组合链决定，目标组合长什么样」记进结构化
// 日志，供 R1-3 打开 authoritative 前对拍。**它不碰任何下单量。**
//
// 最小 policy 来源（本文件的裁决）：**内置确定性参考 policy，不新增配置块**。
// 理由：① shadow 只观测，不驱动成交，运维为一个「看不见结果」的开关填 15 个字段
// 是过度配置；② 仓库纪律「不为假想需求加配置」；③ 参考 policy 是**常量身份**，
// 其 `policy_hash` 跨 run 稳定，正好当对拍基线的锚。等 R1-3 真要让权重驱动下单时，
// 才需要一份可配置、可审计的生产 policy（届时另立工单）。

import (
	"context"
	"sort"
	"time"

	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"

	"tellurion/pkg/domain"
	"tellurion/pkg/portfolio/policy"
)

// shadowReferencePolicy 是 shadow 观测用的**参考组合策略**（常量，不读配置）。
//
// 取等权 + 满仓 + 无单标的上限：这是最中性的「如果只是把候选等权持有」基线。
// 分数变换必须是 none（等权的形状要求，见 contracts `PortfolioPolicy.Validate`）。
func shadowReferencePolicy() cport.PortfolioPolicy {
	return cport.PortfolioPolicy{
		PolicyID:        "v3-shadow-reference",
		Version:         "v1",
		WeightRule:      cport.WeightRuleEqual,
		ScoreTransform:  cport.ScoreTransformNone,
		MaxPositions:    0,
		MinCashRatio:    0,
		MaxSingleWeight: 1,
		TopN:            0,
		MaxTopNWeight:   0,
		SectorCap:       nil,
		VolTarget:       nil,
		BufferBand:      0,
		MaxTurnover:     1,
		CostAware:       false,
		Fallback:        cport.FallbackHoldCash,
	}
}

// buildShadowInput 把「当日候选信号 + 当前组合」落成 `policy.Input`。
//
// 语义边界：
//   - `close` 信号是**退出意图**，不是候选标的——把它们当候选会让目标组合凭空
//     多出「要买的票」，故排除；只保留 long / short 等非平仓方向。
//   - 当前持仓权重用 `市值 / 总资产`，现金占比用 `现金 / 总资产`；总资产 ≤ 0 时
//     视为空组合 + 全现金，不产生 NaN（`policy.Build` 对 NaN 会 fail-closed）。
//   - 只计多头持仓（Quantity > 0）：A 股研究场景是长仓，空头不进当前权重。
func buildShadowInput(signals []domain.Signal, portfolio *domain.Portfolio) (policy.Input, error) {
	p := shadowReferencePolicy()
	hash, err := policy.HashPolicy(p)
	if err != nil {
		return policy.Input{}, err
	}

	candidates := make([]policy.Candidate, 0, len(signals))
	for _, sig := range signals {
		if sig.Direction == cdom.DirectionClose {
			continue
		}
		candidates = append(candidates, policy.Candidate{
			Symbol: sig.Symbol,
			Score:  sig.CompositeScore,
		})
	}

	current, cashRatio := currentPortfolioState(portfolio)

	return policy.Input{
		PolicyHash: hash,
		Policy:     p,
		Candidates: candidates,
		Current:    current,
		CashRatio:  cashRatio,
		Cost:       policy.CostRates{},
	}, nil
}

// currentPortfolioState 从 tracker 快照算当前持仓权重与现金占比。
//
// 遍历顺序必须显式排序（仓库 P1-14）：这里不求和，权重各自独立，但输出顺序
// 影响 `policy.Build` 的 `Current` 序列——固定排序让同一天重跑逐位一致。
func currentPortfolioState(portfolio *domain.Portfolio) ([]cdom.TargetHolding, float64) {
	if portfolio == nil || portfolio.TotalValue <= 0 {
		return nil, 0
	}
	syms := make([]string, 0, len(portfolio.Positions))
	for sym, pos := range portfolio.Positions {
		if pos.Quantity <= 0 {
			continue
		}
		syms = append(syms, sym)
	}
	sort.Strings(syms)

	current := make([]cdom.TargetHolding, 0, len(syms))
	for _, sym := range syms {
		pos := portfolio.Positions[sym]
		weight := pos.MarketValue / portfolio.TotalValue
		if weight <= 0 {
			continue
		}
		current = append(current, cdom.TargetHolding{Symbol: sym, Weight: weight})
	}

	cashRatio := portfolio.Cash / portfolio.TotalValue
	if cashRatio < 0 {
		cashRatio = 0
	}
	if cashRatio > 1 {
		cashRatio = 1
	}
	return current, cashRatio
}

// runPortfolioShadow 在 shadow 模式下跑一次目标组合计算并留痕。
//
// 三条纪律：
//   - 只有 `shadow` 模式才动作；`off` / 未装配直接返回（零副作用、零分配）；
//   - 计算失败**不中断回测、不改成交**：shadow 是观测通道，让它比 off 更危险
//     （少算一团就算失败整轮）是错的。失败以 Warn 显式留痕，可被稳定 grep；
//   - 成功也只写结构化日志，不写库、不进决策账——真正的账本接线归 R1-3 打开
//     权威时一并设计（那时才有 `definition_hash` 等完整身份）。
func (e *Engine) runPortfolioShadow(
	ctx context.Context,
	signals []domain.Signal,
	portfolio *domain.Portfolio,
	date time.Time,
	logger zerolog.Logger,
) {
	if e.portfolioChainMode != PortfolioChainShadow {
		return
	}
	in, err := buildShadowInput(signals, portfolio)
	if err != nil {
		logger.Warn().Err(err).Time("date", date).
			Msg("portfolio chain shadow input build failed (fills unaffected)")
		return
	}
	target, evaluated, err := e.evaluatePortfolioShadow(ctx, in)
	if err != nil {
		logger.Warn().Err(err).Time("date", date).
			Msg("portfolio chain shadow evaluation failed (fills unaffected)")
		return
	}
	if !evaluated {
		return
	}
	logger.Info().
		Time("date", date).
		Int("target_holdings", len(target.Holdings)).
		Float64("target_cash_ratio", target.CashRatio).
		Msg("portfolio chain shadow target computed (fills unaffected)")
}
