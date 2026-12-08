package bootstrap

// V3A-01 / R1-2：把 V3 组合链接进**生产装配**（不是 e2e）。
//
// 命名选择（2026-12-09）：用顶层 `portfolio_chain.mode`，不复用 `engine_params`。
// 理由是同仓既有约定 —— `model.*` / `auth.*` / `server.*` / `data_service.*` 都是
// 「部署级开关」的顶层 dotted block；`engine_params` 是**单次 run 的请求字段**
// （见 cmd/analysis/handlers_backtest.go 的 asyncBacktestRequest.EngineParams）。
// 组合链是否启用决定的是这台服务的成交来源，跨 run 生效，属于前者。
//
// 行为边界：
//   - 缺省（空串）= `off`，引擎行为与接线前逐字节一致；
//   - `shadow` 只装配确定性实现，真正的日循环调用在 R1-3/R1-4；
//   - `authoritative` 在 R1-3 之前**装配期就拒绝**，避免「配了但没生效」的假接线。

import (
	"fmt"
	"strings"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"

	"tellurion/pkg/backtest"
)

// portfolioChainModeKey 是组合链启用模式的配置键。
const portfolioChainModeKey = "portfolio_chain.mode"

// portfolioChainWiring 解析并校验 `portfolio_chain.mode`。
//
// 未知值直接拒绝（不回落成 off）—— 拼错的开关名静默变 off 会让运维以为
// 组合链已经启用。`authoritative` 在 R1-3 落地前同样拒绝，理由同
// `backtest.ErrPortfolioChainNotEnabled`：不静默降级。
func portfolioChainWiring(v *viper.Viper) (backtest.PortfolioChainMode, error) {
	raw := strings.TrimSpace(v.GetString(portfolioChainModeKey))
	mode, err := backtest.ParsePortfolioChainMode(raw)
	if err != nil {
		return "", fmt.Errorf("resolve portfolio chain mode (V3A-01 · R1-2): %w", err)
	}
	if mode == backtest.PortfolioChainAuthoritative {
		return "", fmt.Errorf(
			"portfolio_chain.mode=authoritative 尚未启用（R1-3 需显式授权；当前只接受 off / shadow）")
	}
	return mode, nil
}

// wirePortfolioChain 把模式与默认确定性实现装到引擎上。
//
// `off` 不调用 SetPortfolioChain —— 引擎零值本身就是 off，少一次状态写入，
// 也让「未启用」在日志里是一条明确的记录，而不是一片沉默。
func wirePortfolioChain(engine *backtest.Engine, mode backtest.PortfolioChainMode, logger zerolog.Logger) error {
	if mode == backtest.PortfolioChainOff {
		logger.Info().
			Str("portfolio_chain_mode", string(mode)).
			Str("source", "config/default").
			Msg("V3 组合链未启用（默认）：回测成交路径与接线前一致")
		return nil
	}
	if err := engine.SetPortfolioChain(mode, backtest.NewDeterministicPortfolioChain()); err != nil {
		return fmt.Errorf("wire portfolio chain (V3A-01 · R1-2): %w", err)
	}
	logger.Info().
		Str("portfolio_chain_mode", string(mode)).
		Str("source", "config").
		Msg("V3 组合链已装配（shadow：只计算目标组合、不改下单量）")
	return nil
}
