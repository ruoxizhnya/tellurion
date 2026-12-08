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
// 今天只消费**目标权重信号流**。因此：
//
//   - 本内核只接受 `strategy=weight_replay` 且 `signals` 非空（二者缺一即拒绝，
//     不做「悄悄跑成现金曲线」的兜底）；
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

// Kernel 是事件内核的 `contracts.EngineRunner` 实现。
type Kernel struct {
	bars BarSource
	cfg  KernelConfig
}

var _ cengine.EngineRunner = (*Kernel)(nil)

// NewKernel 用给定 bar 源与配置构造事件内核。
func NewKernel(bars BarSource, cfg KernelConfig) *Kernel {
	return &Kernel{bars: bars, cfg: cfg}
}

// RunBacktest 执行一次事件内核回测，返回权益曲线与成交。
//
// 只产出权益曲线、成交与总收益率；更完整的绩效指标（Sharpe / 回撤曲线等）由
// 上层对权益曲线计算，不在此重复（`pkg/backtest/metrics` 是唯一实现）。
func (k *Kernel) RunBacktest(ctx context.Context, req cengine.BacktestRequest) (*cengine.BacktestResponse, error) {
	if k == nil || k.bars == nil {
		return nil, fmt.Errorf("event: event kernel 未装配 bar 源")
	}
	if req.Strategy != WeightReplayStrategy {
		return nil, fmt.Errorf("event: event_kernel 只支持 strategy=%q（目标权重信号流），得到 %q —— 本内核没有策略执行器，别的策略名会被跑成一次权重回放（拒绝，不冒充）",
			WeightReplayStrategy, req.Strategy)
	}
	if len(req.Signals) == 0 {
		return nil, fmt.Errorf("event: event_kernel 缺少 signals —— 没有目标权重流时它只会产出一条现金曲线（拒绝：不把「没跑」写成「跑完了」）")
	}
	bars, err := k.bars.DailyBars(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("event: 取数失败: %w", err)
	}
	res, err := RunDaily(bars, req.Signals, DailyConfig{
		InitialCapital: req.InitialCapital,
		Fill:           k.cfg.Fill,
		Fees:           k.cfg.Fees,
	})
	if err != nil {
		return nil, err
	}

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
	return resp, nil
}
