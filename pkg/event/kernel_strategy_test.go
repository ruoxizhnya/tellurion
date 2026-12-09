package event

// V3A-02 / R3-1（K3 切片 C）：事件内核接收策略执行的能力边界。
//
// 判据：`go test ./pkg/event -run TestKernelStrategyHost -v`。
//
// 钉住四件事：
//  1. 注入策略宿主后，非 weight_replay 的策略请求由宿主驱动（不再一律拒绝）；
//  2. 未注入宿主时，策略请求仍然 fail-closed（不悄悄跑成现金曲线）；
//  3. 宿主构造失败原样上抛，run 不推进；
//  4. run 结束后宿主释放钩子必须被调用（会话不泄漏）。

import (
	"context"
	"errors"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// strategyHostStub 是事件内核策略宿主的测试替身。
type strategyHostStub struct {
	src        SignalSource
	factoryErr error
	calls      int
	bars       int
	released   bool
}

// Factory 返回一个符合 StrategySourceFactory 的闭包。
func (h *strategyHostStub) Factory() StrategySourceFactory {
	return func(_ context.Context, _ cengine.BacktestRequest, bars []market.MarketBar) (SignalSource, func(), error) {
		if h.factoryErr != nil {
			return nil, nil, h.factoryErr
		}
		h.calls++
		h.bars = len(bars)
		return h.src, func() { h.released = true }, nil
	}
}

// TestKernelStrategyHost 钉住「注入宿主 ⇒ 策略请求由宿主驱动」。
func TestKernelStrategyHost(t *testing.T) {
	host := &strategyHostStub{src: constSource{"600000.SH": 0.5}}
	k := NewKernel(fakeBarSource{bars: k1Bars(t)}, KernelConfig{})
	k = k.WithStrategySource(host.Factory())

	resp, err := k.RunBacktest(context.Background(), cengine.BacktestRequest{
		Strategy:       "risk_parity_like",
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
		RunID:          "k3-host-unit",
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "completed", resp.Status)
	assert.Len(t, resp.PortfolioValues, 3)
	assert.Equal(t, 1, host.calls, "宿主必须被调用一次（一次 run 一份信号源）")
	assert.Equal(t, 3, host.bars, "宿主拿到的是本次 run 的完整 bar 流")
	assert.True(t, host.released, "run 结束后宿主释放钩子必须被调用")
	assert.Greater(t, resp.TotalTrades, 0, "0.5 权重的买入应产生成交")
}

// TestKernelStrategyHostRejectsWithoutHost 钉住未注入宿主时策略请求仍拒绝。
func TestKernelStrategyHostRejectsWithoutHost(t *testing.T) {
	k := NewKernel(fakeBarSource{bars: k1Bars(t)}, KernelConfig{})
	_, err := k.RunBacktest(context.Background(), cengine.BacktestRequest{
		Strategy:       "risk_parity_like",
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "策略宿主")
}

// TestKernelStrategyHostRejectsSignalsAlongside 钉住「策略 + signals 同时给出」拒绝：
// 两条输入通道同时存在时，无法判断调用方想跑哪条，静默选一条就是冒充。
func TestKernelStrategyHostRejectsSignalsAlongside(t *testing.T) {
	host := &strategyHostStub{src: constSource{"600000.SH": 0.5}}
	k := NewKernel(fakeBarSource{bars: k1Bars(t)}, KernelConfig{}).WithStrategySource(host.Factory())
	_, err := k.RunBacktest(context.Background(), cengine.BacktestRequest{
		Strategy:       "risk_parity_like",
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
		Signals:        k1Signals(),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "signals")
	assert.Zero(t, host.calls, "拒绝必须发生在构造宿主之前")
}

// TestKernelStrategyHostFactoryError 钉住宿主构造失败原样上抛且不释放。
func TestKernelStrategyHostFactoryError(t *testing.T) {
	sentinel := errors.New("因子缺口：策略需要 FactorAware 供给")
	host := &strategyHostStub{factoryErr: sentinel}
	k := NewKernel(fakeBarSource{bars: k1Bars(t)}, KernelConfig{}).WithStrategySource(host.Factory())
	_, err := k.RunBacktest(context.Background(), cengine.BacktestRequest{
		Strategy:       "multi_factor",
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, sentinel)
	assert.False(t, host.released, "构造失败时不应调用释放钩子（没有会话被打开）")
}
