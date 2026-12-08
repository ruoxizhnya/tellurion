package bootstrap

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"tellurion/pkg/backtest"
	"tellurion/pkg/brokerhttp"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	"tellurion/pkg/storage"
	"tellurion/pkg/trading"
)

// BuildBacktestEngine 构造回测引擎与 HTTP 行情 provider。HTTP provider
// 单独返回，供 DataAdapter 的多源回退路径复用。
//
// fundamentals 非 nil 时，基本面读口切回 core 自己的 public.stock_fundamentals
// （归属裁决 2026-11-12）；其余行情能力仍走数据服务。
//
// CORE-DATA-URL-SINGLE-DEFAULT：data-service 地址经 DataServiceURL 解析 ——
// 与网关反代（cmd/analysis/handlers_proxy.go）共用同一入口，缺配置即返回
// 错误（fail-closed），不再有本包私有的 localhost 回落。
func BuildBacktestEngine(v *viper.Viper, fundamentals marketdata.FundamentalQuerier, logger zerolog.Logger) (*backtest.Engine, marketdata.Provider, error) {
	dataServiceURL, err := DataServiceURL(v)
	if err != nil {
		return nil, nil, err
	}
	// data 服务已上鉴权闸（裁-15）：配了 secret 的部署必须带服务间凭证，
	// 否则取数全线 401。token 为空时不发头（回环 + 无 secret 的开发态）。
	httpProvider := marketdata.NewHTTPProviderWithToken(dataServiceURL, v.GetString("data_service.token"), logger)
	provider := marketdata.NewLocalFundamentalProvider(httpProvider, fundamentals)
	engine, err := backtest.NewEngine(v, provider, logger)
	if err != nil {
		return nil, nil, fmt.Errorf("initialize backtest engine: %w", err)
	}

	// V3 M4 T4：模型推理宿主。未启用（`model.enabled` 缺省 false）⇒ nil，引擎行为
	// 与接线前逐字节一致；启用但配置不成立 ⇒ 装配失败（fail-closed，不带半套配置跑）。
	modelHost, err := LoadModelHost(v, logger)
	if err != nil {
		return nil, nil, fmt.Errorf("initialize model inference host (V3 M4 T4): %w", err)
	}
	if modelHost != nil {
		engine.SetModelDecider(modelHost)
	}

	// V-35.P5（E-V35-3）：回测侧接线冷静期 —— 与实盘路径（pkg/trading.LiveEngine）
	// 走 `pkg/risk` 的同一处状态机。回测不接冷静期等于系统性高估收益，所以这里
	// 是**默认接线**而不是可选开关；配置不可用即装配失败，不退化成「没有冷静期」。
	//
	// V-35.P6：判据参数从配置读（见 cooldownWiring），并且**进 run_spec_hash** ——
	// 不再是「内置常数 + 事后才想起来的缺口」。
	cooldown, err := cooldownWiring(v)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve risk cooldown policy (V-35.P6): %w", err)
	}
	// 冷却窗口只有一个来源：状态机的 Window 与判据的 WindowDays 必须同值
	// （`risk.NewCooldownController` 拒不一致）。两者都取 cooldown.WindowDays。
	if err := engine.SetCooldownConfig(risk.CooldownConfig{
		Scope:  risk.CooldownScopeSymbol,
		Window: cooldown.WindowDays,
	}); err != nil {
		return nil, nil, fmt.Errorf("wire risk cooldown (V-35.P5): %w", err)
	}
	// I-V35.P1：止损成交的**触发判据**（越线才冷却，而不是任何一笔止损都冷却）。
	// 装配期这是一次**声明**；run 开始时 `pkg/backtest` 会核对「声明 vs 实际生效」
	// 两侧一致才继续（V-35.P6）。
	if err := engine.SetCooldownTriggerPolicy(cooldown); err != nil {
		return nil, nil, fmt.Errorf("wire risk cooldown trigger policy (V-35.P1): %w", err)
	}
	logger.Info().
		Str("scope", string(risk.CooldownScopeSymbol)).
		Int("window_trading_days", cooldown.WindowDays).
		Int("loss_window_trading_days", cooldown.LossWindowDays).
		Float64("loss_threshold_bps", cooldown.LossThresholdBps).
		Str("equity_basis", cooldown.EquityBasis).
		Str("source", "config (defaults when unset); identity enters run_spec_hash").
		Msg("risk cooldown wired into backtest engine (V-35.P5/P6) — stop-loss triggers symbol cooldown, opens gated")

	// V3A-01 / R1-2：V3 组合链的生产装配点。默认 off（行为不变）；shadow 只装配
	// 确定性实现；authoritative 在 R1-3 之前装配期即拒绝（见 portfolio_chain.go）。
	portfolioMode, err := portfolioChainWiring(v)
	if err != nil {
		return nil, nil, err
	}
	if err := wirePortfolioChain(engine, portfolioMode, logger); err != nil {
		return nil, nil, err
	}

	return engine, provider, nil
}

// cooldownWiring 解析冷静期判据（V-35.P6）。
//
// 三个参数各有配置键，缺省 = 下面三个内置默认值（与 V-35.P5/P1 落地时的取值一致，
// 所以不配任何东西的部署行为**逐字节不变**）：
//
//	backtest.cooldown.window_trading_days        冷却窗口（交易日）
//	backtest.cooldown.loss_window_trading_days   亏损统计窗口（交易日）
//	backtest.cooldown.loss_threshold_bps         触发阈值（bps of equity）
//
// 用 `IsSet` 而不是「读到 0 就用默认」：显式写 0 是**配错**，必须由 `Validate`
// 拒掉并让装配失败 —— 「写了 0，结果悄悄按默认跑」正是留痕最怕的那种假绿。
//
// 权益口径**不可配**：今天只有一种实现（现金 + 持仓按收盘价重估），给一个没有
// 计算实现的键让人填，等于允许声明一个引擎算不出来的分母。
func cooldownWiring(v *viper.Viper) (risk.CooldownTriggerPolicy, error) {
	p := risk.CooldownTriggerPolicy{
		Version:          "cooldown-loss-window-v1",
		WindowDays:       cooldownWindowTradingDays,
		LossWindowDays:   cooldownLossWindowTradingDays,
		LossThresholdBps: cooldownLossThresholdBps,
		EquityBasis:      risk.CooldownEquityBasisMarkToMarket,
	}
	if v.IsSet(cooldownKeyWindowTradingDays) {
		p.WindowDays = v.GetInt(cooldownKeyWindowTradingDays)
	}
	if v.IsSet(cooldownKeyLossWindowTradingDays) {
		p.LossWindowDays = v.GetInt(cooldownKeyLossWindowTradingDays)
	}
	if v.IsSet(cooldownKeyLossThresholdBps) {
		p.LossThresholdBps = v.GetFloat64(cooldownKeyLossThresholdBps)
	}
	if err := p.Validate(); err != nil {
		return risk.CooldownTriggerPolicy{}, err
	}
	return p, nil
}

const (
	cooldownKeyWindowTradingDays     = "backtest.cooldown.window_trading_days"
	cooldownKeyLossWindowTradingDays = "backtest.cooldown.loss_window_trading_days"
	cooldownKeyLossThresholdBps      = "backtest.cooldown.loss_threshold_bps"
)

// cooldownWindowTradingDays 是冷静期默认窗口（交易日）。
//
// 3 个交易日 = 「止损后至少静默两个交易日，第三个交易日开盘恢复」：短到不会
// 把趋势策略的再入场永久掐死，长到足以吸收一次连续止损。改成别的值必须同时
// 更新 V-35 的证据（E-V35-3 的到期边界用例按 tick 断言）。
const cooldownWindowTradingDays = 3

// cooldownLossWindowTradingDays / cooldownLossThresholdBps 是冷静期触发判据的**默认**参数
// （I-V35.P1）：最近 3 个有平仓的交易日内已实现亏损累计 ≥ 3% 权益 ⇒ 冷却。
//
// 取值理由：3 个交易日与冷却窗口同长（「这一轮连续性亏损」而不是「很久以前的旧账」）；
// 3% 权益约等于一次满仓单票 10% 止损的 1/3，既能被单笔大亏触发，也不会被一次正常
// 波动触发。V-35.P6 起它们可被 `backtest.cooldown.*` 覆盖，覆盖后的生效值进
// run_spec_hash（`RunSpecInput.RiskCooldownIdentity`），不再是「跑的是 A、记的是 B」。
const (
	cooldownLossWindowTradingDays = 3
	cooldownLossThresholdBps      = 300
)

// BuildRiskManager 从显式配置构造进程内风控管理器（P1-15，ODR-021 合并形态），
// 同时作为 tools 门面 get_market_regime 的 RegimeDetectorClient。
//
// 配置来源**只有一处**（SVC-CORE-RISK-RETIRE，2026-11-09）：调用方传
// `risk.Policy.Config` —— analysis / worker 都经 `wiring.LoadRiskPolicy` 从
// tellurion-risk 的规则快照取限额；未接入（`resolve_enabled=false`）时那是
// `risk.BuiltinPolicy()` 的代码常量。本函数不再读 `risk_manager.*`
// （`config/*.yaml` 里的同名块已删，见 docs/TASKS.md 本单 ⑤④）。
func BuildRiskManager(cfg risk.RiskManagerConfig, logger zerolog.Logger) *risk.RiskManager {
	rm, err := risk.NewRiskManager(cfg, logger)
	if err != nil {
		logger.Fatal().Err(err).Msg("Failed to initialize in-process risk manager (P1-15)")
	}
	logger.Info().Msg("risk manager attached to backtest engine in-process (P1-15)")
	return rm
}

// BuildExecutionTrader 构造 core 唯一的真实交易通道：broker HTTP 网关
// （SVC-CORE-BROKER-RETIRE 步骤 B）。
//
// 进程内撮合（MockTrader）已删除：`BROKER_URL` 缺失即返回装配错误，
// 由调用方 fail-loud；不再有静默回退到内存撮合的分支。
func BuildExecutionTrader(logger zerolog.Logger) (trading.LiveTrader, error) {
	return brokerhttp.NewTraderFromEnv(logger)
}

// InitStore 构造 Postgres store（DSN 组装与连接失败均 fail-loud）。
func InitStore(v *viper.Viper, logger zerolog.Logger) *storage.PostgresStore {
	dbURL, err := storage.BuildDSN(storage.DatabaseConfig{
		URL:      v.GetString("database.url"),
		Host:     v.GetString("database.host"),
		Port:     v.GetInt("database.port"),
		User:     v.GetString("database.user"),
		Password: v.GetString("database.password"),
		Name:     v.GetString("database.database"),
		SSLMode:  v.GetString("database.sslmode"),
	})
	if err != nil {
		logger.Fatal().Err(err).Msg("invalid database configuration")
	}
	store, err := storage.NewPostgresStore(context.Background(), dbURL)
	if err != nil {
		logger.Fatal().Err(err).Msg("Failed to initialize postgres store")
	}
	return store
}
