package strategy

// I-V03.P2 的 core 侧切片（前半）：让**现有 Go 内核**与**进程外内核**
// （Python / nautilus 侧车）走同一个 `Kernel` 接口、同一棵监督树。
//
// 分工写清楚（ADR-044 D2 / SVC-CORE-BROKER-RETIRE 之后的现实）：
//   - Go 内核：策略实现就在本进程（`SignalGenerator`），适配器只做
//     MarketBar → OHLCV 的**纯转换**；
//   - 进程外内核：进程/连接/超时的管理归调用方（`pkg/backtest/nautilus`），
//     本包只接受一个 `DecideFunc` —— 若让它在本包持有 sidecar 客户端，
//     `pkg/strategy` 就会反向依赖回测内核，依赖方向立刻出错。
//
// 两条路径的**执行入口是同一个** `Supervise`：同一份 nil 判定、同一份 panic
// 恢复、同一份错误包装。这就是「同一棵监督树」的可执行含义。

import (
	"context"
	"fmt"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion/pkg/domain"
)

// GoKernelName 是进程内 Go 内核的规范名（与 `kernel` 请求字段的取值一致）。
const GoKernelName = "go"

// NewGoKernel 把现有 Go 策略适配成纯内核。
//
// 适配器只做两件事：把 `MarketBar` 折回 `market.OHLCV`（既有策略的输入
// 形状），把信号折成 `KernelDecision`（目标权重）。任何需要 I/O 的东西都
// 不在这一层。
func NewGoKernel(gen SignalGenerator) (Kernel, error) {
	if gen == nil {
		return nil, fmt.Errorf("strategy: Go 内核缺少策略实现（nil SignalGenerator）")
	}
	return NewFuncKernel(GoKernelName, func(in KernelInput) (KernelDecision, error) {
		bars := make(map[string][]domain.OHLCV, 1)
		bars[in.Symbol] = barsToOHLCV(in.Bars)
		signals, err := gen.GenerateSignals(context.Background(), bars, nil)
		if err != nil {
			return KernelDecision{}, err
		}
		for _, s := range signals {
			if s.Symbol != in.Symbol {
				continue
			}
			return signalToDecision(s), nil
		}
		return KernelDecision{Symbol: in.Symbol}, nil
	})
}

// barsToOHLCV 把冻结 bar 折成既有策略消费的 OHLCV 形状（纯转换，不改值）。
//
// 不可成交的 bar 折成 Volume=0：既有策略若把「无成交」当可成交处理，那是
// 策略侧的问题；适配器不替它猜。
func barsToOHLCV(bars []market.MarketBar) []domain.OHLCV {
	out := make([]domain.OHLCV, 0, len(bars))
	for _, b := range bars {
		volume := b.Volume()
		if !b.IsTradable() {
			volume = 0
		}
		out = append(out, domain.OHLCV{
			Symbol:    b.Symbol(),
			Date:      time.UnixMilli(b.TimestampUTCms()).UTC(),
			Open:      b.Open(),
			High:      b.High(),
			Low:       b.Low(),
			Close:     b.Close(),
			Volume:    volume,
			Frequency: b.Frequency(),
			VisibleAt: b.VisibleAt(),
		})
	}
	return out
}

// signalToDecision 把信号折成目标权重：卖出 → 0，其余按 Strength（clamp 到 [0,1]）。
func signalToDecision(s Signal) KernelDecision {
	weight := s.Strength
	switch s.Action {
	case "sell", "close":
		weight = 0
	}
	if weight < 0 {
		weight = 0
	}
	if weight > 1 {
		weight = 1
	}
	return KernelDecision{Symbol: s.Symbol, TargetWeight: weight, Reason: s.Action}
}

// NewSidecarKernel 把**进程外内核**（Python / nautilus 侧车）的纯决策回调
// 适配成同一个 `Kernel`。
//
// 进程、连接、重试、超时全部归调用方；本函数只校验适配器是否存在 ——
// nil 回调 = 适配器缺失 ⇒ 装配失败（启动即红，而不是运行时静默零信号）。
func NewSidecarKernel(name string, decide DecideFunc) (Kernel, error) {
	if name == "" {
		return nil, fmt.Errorf("strategy: 进程外内核缺少名称")
	}
	return NewFuncKernel(name, decide)
}
