package backtest

// V3 M1 组合链的生产入口（审计 V3A-01 修复 · R1-1）。
//
// 背景：`pkg/portfolio/policy` 与 `pkg/portfolio/rebalance` 实现完整，但审计
// （2026-12-08，v3-implementation-vs-design-audit §3）确认它们在 core **没有任何
// 生产导入者** —— 只有 `e2e/v3m1` 与自身测试在调用。于是白皮书 §3.1 的第三跳
// 「信号不是组合」在生产回测里不成立。
//
// 本文件只做三件事，且**不改变任何既有成交**：
//
//  1. 定义三态开关 `off / shadow / authoritative`（默认 `off`，与接线前逐位一致）；
//  2. 定义 `PortfolioChain` 端口，默认实现直接委派 `policy.Build` / `rebalance.Build`
//     —— 本仓不重写组合算法（ADR-053 D4：算法 owner 是 core，但只有一份实现）；
//  3. 提供 `evaluatePortfolioShadow`：`shadow` 下**只计算、不执行**，供装配层在
//     调仓日调用并存证。
//
// 为什么默认 off：本仓 §8「不允许静默改数」。接线要先能观测（shadow），
// 再谈切权威（authoritative，R1-3，需主任授权）。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"

	"tellurion/pkg/portfolio/policy"
	"tellurion/pkg/portfolio/rebalance"
	"tellurion/pkg/risk"
)

// PortfolioChainMode 是组合链的启用形态（三值闭集，`string` 底层）。
type PortfolioChainMode string

const (
	// PortfolioChainOff：不启用组合链。行为与接线前逐位一致。
	PortfolioChainOff PortfolioChainMode = "off"
	// PortfolioChainShadow：每调仓日计算 TargetPortfolio / RebalanceDecision，
	// 只留痕、不改下单量。用于接线初期的对拍与观测。
	PortfolioChainShadow PortfolioChainMode = "shadow"
	// PortfolioChainAuthoritative：组合链产出的目标权重驱动下单量。
	// R1-3 之前一律返回 ErrPortfolioChainNotEnabled（fail-closed，不静默降级）。
	PortfolioChainAuthoritative PortfolioChainMode = "authoritative"
)

// ParsePortfolioChainMode 解析开关值。空串按 `off`（默认），大小写不敏感，
// 未知值直接拒绝 —— 不把拼错的名字当成 `off` 静默吞掉。
func ParsePortfolioChainMode(raw string) (PortfolioChainMode, error) {
	switch PortfolioChainMode(strings.ToLower(strings.TrimSpace(raw))) {
	case "", PortfolioChainOff:
		return PortfolioChainOff, nil
	case PortfolioChainShadow:
		return PortfolioChainShadow, nil
	case PortfolioChainAuthoritative:
		return PortfolioChainAuthoritative, nil
	default:
		return "", fmt.Errorf(
			"backtest: 未知的 portfolio chain 模式 %q（只接受 off / shadow / authoritative）", raw)
	}
}

// ErrPortfolioChainNotEnabled 表示 authoritative 模式尚未打开（R1-3 之前）。
//
// 它不是错误配置，而是**尚未授权的行为切换**：静默退回 shadow 会让调用方
// 以为目标权重已经在驱动成交，所以这里 fail-closed。
var ErrPortfolioChainNotEnabled = errors.New(
	"backtest: portfolio chain authoritative 模式尚未启用（R1-3 需显式授权；当前只支持 off / shadow）")

// PortfolioChain 是组合构建与调仓决策的端口。
//
// 两个方法分别对应白皮书 §4.6 与 §8.1 的两段：
//   - BuildTarget：信号 → 目标组合（`policy.Build`）；
//   - BuildRebalance：目标组合 + 当前持仓 → 调仓决策与订单意图（`rebalance.Build`）。
type PortfolioChain interface {
	BuildTarget(ctx context.Context, in policy.Input) (policy.Target, error)
	BuildRebalance(ctx context.Context, in rebalance.Input) (cport.RebalanceDecision, []risk.OrderIntent, error)
}

// deterministicPortfolioChain 是默认实现：只委派，不重写算法。
type deterministicPortfolioChain struct{}

// NewDeterministicPortfolioChain 返回默认的确定性组合链实现。
func NewDeterministicPortfolioChain() PortfolioChain { return deterministicPortfolioChain{} }

func (deterministicPortfolioChain) BuildTarget(_ context.Context, in policy.Input) (policy.Target, error) {
	return policy.Build(in)
}

func (deterministicPortfolioChain) BuildRebalance(_ context.Context, in rebalance.Input) (cport.RebalanceDecision, []risk.OrderIntent, error) {
	return rebalance.Build(in)
}

var _ PortfolioChain = deterministicPortfolioChain{}

// SetPortfolioChain 装配组合链。
//
// `off` 时 chain 可为 nil（等价于未接线）；`shadow` / `authoritative` 必须给
// 非 nil 实现 —— 声明了模式却没有实现，是装配错误，不是「安静地不跑」。
func (e *Engine) SetPortfolioChain(mode PortfolioChainMode, chain PortfolioChain) error {
	parsed, err := ParsePortfolioChainMode(string(mode))
	if err != nil {
		return err
	}
	if parsed != PortfolioChainOff && chain == nil {
		return fmt.Errorf("backtest: portfolio chain 模式 %q 需要非 nil 实现", parsed)
	}
	e.portfolioChainMode = parsed
	e.portfolioChain = chain
	return nil
}

// PortfolioChainMode 返回当前模式（未装配时为零值 `""`；调用方按 off 处理）。
func (e *Engine) PortfolioChainMode() PortfolioChainMode {
	return e.portfolioChainMode
}

// evaluatePortfolioShadow 在 `shadow` 模式下计算目标组合并返回。
//
// 三条纪律：
//   - `off`：直接返回 (zero, false, nil)，不产生任何副作用；
//   - `shadow`：只调用 `BuildTarget`，**不**调用 `BuildRebalance`（后者要求
//     `definition_hash` 等身份，身份贯通在 R2），也**不**触碰下单量；
//   - `authoritative`：R1-3 之前返回 ErrPortfolioChainNotEnabled。
//
// 返回值第二项表示「本次是否真的计算了组合」——调用方据此决定是否留痕，
// 不得把「没算」写成「算了但为空」。
func (e *Engine) evaluatePortfolioShadow(ctx context.Context, in policy.Input) (policy.Target, bool, error) {
	switch e.portfolioChainMode {
	case "", PortfolioChainOff:
		return policy.Target{}, false, nil
	case PortfolioChainShadow:
		if e.portfolioChain == nil {
			return policy.Target{}, false, fmt.Errorf("backtest: portfolio chain 模式 shadow 但实现为 nil")
		}
		target, err := e.portfolioChain.BuildTarget(ctx, in)
		if err != nil {
			return policy.Target{}, false, err
		}
		return target, true, nil
	case PortfolioChainAuthoritative:
		return policy.Target{}, false, ErrPortfolioChainNotEnabled
	default:
		return policy.Target{}, false, fmt.Errorf("backtest: 非法 portfolio chain 模式 %q", e.portfolioChainMode)
	}
}
