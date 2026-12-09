package event

// V3A-02 / R3-1（K1 完形）：事件内核的 `contracts.EngineRunner` 适配器。
//
// 本文件把事件内核包装成与日频引擎同一个窄接口（`RunBacktest(ctx, BacktestRequest)
// → *BacktestResponse`），使它在**装配层可注册**为可路由内核。
//
// 2026-12-09 K3 注册（K2 六组制度对拍已过，`pkg/event/parity_test.go`）：生产
// 装配处 `Register("event_kernel", ...)`，`kernel:"event_kernel"` 的请求不再 400。
// **但权威归属不变**：ADR-044 D6 的「同一时间只有一个权威引擎」仍未切换——K3
// 的权威切换要求事件内核覆盖全部策略执行路径（因子 / 表达式 / WASM），而本内核
// 今天只消费**目标权重信号流**，或经装配层注入的**策略宿主**（K3 切片 B/C）。
// 因此：
//
//   - 未注入策略宿主时，本内核只接受 `strategy=weight_replay` 且 `signals` 非空
//     （二者缺一即拒绝，不做「悄悄跑成现金曲线」的兜底）；
//   - 注入策略宿主后，非 `weight_replay` 的请求由宿主逐日产出目标权重；策略与
//     `signals` 同时给出即拒绝（两条输入通道不能同时成立）；
//   - 它的产物是 `reference`（`backtest.MetricAuthority` 在 `k3_before` 阶段对
//     事件内核只能显式双跑、产物一律 reference）；
//   - 真栈的 `batch_event_diff` 需要一条真实 event run，现在可以跑了；「事件
//     权威已验证」仍不成立，要等 K3 权威切换（另立任务）。
//
// `KernelName` 必须与 `backtest.EngineEventKernel` 逐字一致（两处是同一内核
// 标识的两个使用面，不是两份定义）。

import (
	"context"
	"fmt"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/fees"
)

// KernelName 是事件内核的注册名，必须等于 `backtest.EngineEventKernel`。
const KernelName = "event_kernel"

// WeightReplayStrategy 是事件内核唯一支持的 RunSpec.strategy。
//
// 事件内核的输入是**目标权重信号流**（`BacktestRequest.Signals`），没有策略
// 执行器 / 因子求值；请求里写别的策略名却拿到一份权重回放结果，就是
// 「以为在测 X 其实在测 Y」。所以这里显式点名唯一支持的模式，其余一律拒绝。
const WeightReplayStrategy = "weight_replay"

// BarSource 为事件内核提供日频 bar 流。
//
// 抽成接口而非直接依赖 `pkg/marketdata`：K1 只需要「给定请求、拿到一段已冻结的
// 日频 bar」，把取数留在装配层，内核只做确定性推进。测试注入内存源，生产装配
// （K2 之后接线时）注入 marketdata 适配器。
type BarSource interface {
	DailyBars(ctx context.Context, req cengine.BacktestRequest) ([]market.MarketBar, error)
}

// KernelConfig 是事件内核的静态配置。
type KernelConfig struct {
	// Fill 是撮合制度参数（涨跌停档位、名称、成本核等）；AsOf / PrevClose 按日覆盖。
	Fill FillConfig
	// Fees 是费率表；零值按监管默认补全。
	Fees fees.AShareFees
}

// StrategySourceFactory 为一次 run 构造策略信号源（K3 切片 B/C）。
//
// 入参是本 run 的完整日频 bar 流（已由 BarSource 取好）——策略宿主需要按日
// 累积历史行情构造 Scope，所以必须在推进前一次性拿到。返回的 release 由内核
// 在 run 结束（含失败）时调用，用于关闭策略会话；没有会话时可为 nil。
//
// 放在装配层实现：事件内核不 import 策略注册表 / 参数解析（那是 batch 内核的
// 领地），两边内核保持独立，由装配层把它们接起来。
type StrategySourceFactory func(ctx context.Context, req cengine.BacktestRequest, bars []market.MarketBar) (SignalSource, func(), error)

// Kernel 是事件内核的 `contracts.EngineRunner` 实现。
type Kernel struct {
	bars BarSource
	cfg  KernelConfig
	// strategySource 非 nil 时，非 weight_replay 的策略请求由它构造的
	// 按日信号源驱动（K3 切片 C）。nil = 只支持 weight_replay。
	strategySource StrategySourceFactory
}

var _ cengine.EngineRunner = (*Kernel)(nil)

// NewKernel 用给定 bar 源与配置构造事件内核。
func NewKernel(bars BarSource, cfg KernelConfig) *Kernel {
	return &Kernel{bars: bars, cfg: cfg}
}

// WithStrategySource 注入策略信号源工厂（装配期一次），返回自身便于链式装配。
func (k *Kernel) WithStrategySource(f StrategySourceFactory) *Kernel {
	k.strategySource = f
	return k
}

// RunBacktest 执行一次事件内核回测，返回权益曲线与成交。
//
// 只产出权益曲线、成交与总收益率；更完整的绩效指标（Sharpe / 回撤曲线等）由
// 上层对权益曲线计算，不在此重复（`pkg/backtest/metrics` 是唯一实现）。
func (k *Kernel) RunBacktest(ctx context.Context, req cengine.BacktestRequest) (*cengine.BacktestResponse, error) {
	if k == nil || k.bars == nil {
		return nil, fmt.Errorf("event: event kernel 未装配 bar 源")
	}

	if req.Strategy == WeightReplayStrategy {
		if len(req.Signals) == 0 {
			return nil, fmt.Errorf("event: event_kernel 缺少 signals —— 没有目标权重流时它只会产出一条现金曲线（拒绝：不把「没跑」写成「跑完了」）")
		}
		bars, err := k.bars.DailyBars(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("event: 取数失败: %w", err)
		}
		res, err := RunDaily(bars, req.Signals, k.dailyConfig(req))
		if err != nil {
			return nil, err
		}
		return dailyResponse(req, res), nil
	}

	// 策略路径（K3 切片 C）：需要装配层注入的策略宿主。
	if k.strategySource == nil {
		return nil, fmt.Errorf("event: event_kernel 只支持 strategy=%q（目标权重信号流），得到 %q —— 本内核未装配策略宿主（策略执行由装配层注入，拒绝：不把别的策略跑成一次权重回放）",
			WeightReplayStrategy, req.Strategy)
	}
	if len(req.Signals) > 0 {
		return nil, fmt.Errorf("event: event_kernel 同时收到 strategy=%q 与非空 signals —— 两条输入通道无法同时成立（signals 只属于 strategy=%q；拒绝静默挑一条冒充另一条）",
			req.Strategy, WeightReplayStrategy)
	}

	bars, err := k.bars.DailyBars(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("event: 取数失败: %w", err)
	}
	src, release, err := k.strategySource(ctx, req, bars)
	if err != nil {
		return nil, err
	}
	if release != nil {
		defer release()
	}
	res, err := RunDailyWithSource(ctx, bars, src, k.dailyConfig(req))
	if err != nil {
		return nil, err
	}
	return dailyResponse(req, res), nil
}

// dailyConfig 把请求与静态配置折成推进参数（两条路径共用）。
func (k *Kernel) dailyConfig(req cengine.BacktestRequest) DailyConfig {
	return DailyConfig{
		InitialCapital: req.InitialCapital,
		Fill:           k.cfg.Fill,
		Fees:           k.cfg.Fees,
	}
}

// dailyResponse 把推进结果装配成 wire 响应（两条路径共用）。
func dailyResponse(req cengine.BacktestRequest, res DailyResult) *cengine.BacktestResponse {
	resp := &cengine.BacktestResponse{
		ID:              req.RunID,
		Status:          "completed",
		Strategy:        req.Strategy,
		StartDate:       req.StartDate,
		EndDate:         req.EndDate,
		InitialCapital:  req.InitialCapital,
		PortfolioValues: res.Equity,
		Trades:          res.Trades,
		TotalTrades:     len(res.Trades),
	}
	if n := len(res.Equity); n > 0 && req.InitialCapital > 0 {
		resp.TotalReturn = res.Equity[n-1].TotalValue/req.InitialCapital - 1
	}
	return resp
}
