package event

// V3A-02 / R3-1（K1 完形）：事件内核的 `contracts.EngineRunner` 适配器。
//
// 本文件把事件内核包装成与日频引擎同一个窄接口（`RunBacktest(ctx, BacktestRequest)
// → *BacktestResponse`），使它在**装配层可注册**为可路由内核。但 K1 阶段
// **刻意不在生产装配里 `Register("event_kernel")`**：
//
//   - 仓库硬约束：`docs/TASKS.md` 的 `CORE-V3-M1-EVENT-KERNEL-ABSENT` 明确
//     「没有 K2–K4 的语义就不许挂名」，且 ADR-044 D6 禁止并行两套权威；
//   - K2 的六组制度对拍（涨跌停 / 停牌 / T+1 / tick / 费用 / 参与率）尚未做，
//     此时挂名会让 `kernel:"event_kernel"` 的请求拿到一份看着正常、其实未对拍的
//     结果——正是「以为在测 X 其实在测 Y」的陷阱。
//
// 因此本文件只交付「能实现接口 + 能产权益曲线 + 可确定性重放」这一 K1 事实；
// 挂名留到 K2 对拍通过后再接线。`KernelName` 必须与 `backtest.EngineEventKernel`
// 逐字一致（两处是同一内核标识的两个使用面，不是两份定义）。

import (
	"context"
	"fmt"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/fees"
)

// KernelName 是事件内核的注册名，必须等于 `backtest.EngineEventKernel`。
const KernelName = "event_kernel"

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
