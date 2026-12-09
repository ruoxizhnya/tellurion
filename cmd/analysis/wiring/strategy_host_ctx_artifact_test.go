package wiring

// CORE-AI-GEN-WASM-CARRIER C4b：事件内核宿主的 wasm 分支。
//
// 用可替换的供给工厂（`newWASMProvider`）验证接线本身：ctx 里的制品按名字
// 交给工厂、BeginRun/EndRun 成对、宿主读的是供给返回的 target_weight。
// 真 wasm 字节的语义由 `pkg/backtest` 的 `TestExportedWASMProviderServesEventHostSignals`
// 覆盖（同一实现，两处判据互补）。

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	"tellurion/pkg/event"
	"tellurion/pkg/sandbox"
	"tellurion/pkg/strategy"
)

// stubWASMHostProvider 是 wasm 供给的替身：记录会话边界与宿主交给它的元数据。
type stubWASMHostProvider struct {
	begin   int
	end     int
	meta    strategy.RunMeta
	scope   strategy.Scope
	signals []strategy.Signal
}

var _ strategy.SignalProvider = (*stubWASMHostProvider)(nil)
var _ strategy.SessionLifecycle = (*stubWASMHostProvider)(nil)

func (s *stubWASMHostProvider) Stateful() bool { return true }

func (s *stubWASMHostProvider) BeginRun(_ context.Context, meta strategy.RunMeta) error {
	s.begin++
	s.meta = meta
	return nil
}

func (s *stubWASMHostProvider) EndRun(context.Context, string) error {
	s.end++
	return nil
}

func (s *stubWASMHostProvider) Signals(_ context.Context, scope strategy.Scope, _ time.Time) ([]strategy.Signal, error) {
	s.scope = scope
	return s.signals, nil
}

// stubWASMFactory 替换 `newWASMProvider` 并记录收到的制品；返回还原函数。
func stubWASMFactory(t *testing.T, provider strategy.SignalProvider, handed *backtest.WASMArtifact, called *bool) {
	t.Helper()
	old := newWASMProvider
	newWASMProvider = func(a backtest.WASMArtifact, _ zerolog.Logger, _ sandbox.AuditSink) strategy.SignalProvider {
		if called != nil {
			*called = true
		}
		if handed != nil {
			*handed = a
		}
		return provider
	}
	t.Cleanup(func() { newWASMProvider = old })
}

func wasmHostKernel(t *testing.T, reader fakeReader) *event.Kernel {
	t.Helper()
	barSource := &eventBarSource{router: reader, asm: testAssembler(t)}
	return event.NewKernel(barSource, event.KernelConfig{}).
		WithStrategySource(newStrategySourceFactory(barSource, reader, nil, zerolog.Nop()))
}

func wasmHostReader() fakeReader {
	d1 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	d3 := time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC)
	return fakeReader{rows: map[string][]market.OHLCV{
		"600000.SH": {
			dailyRow("600000.SH", d1, 10),
			dailyRow("600000.SH", d2, 11),
			dailyRow("600000.SH", d3, 12),
		},
	}}
}

func TestStrategyHostWASMArtifactFromContext(t *testing.T) {
	const name = "host_test_wasm_ctx"
	stub := &stubWASMHostProvider{signals: []strategy.Signal{{
		Symbol:   "600000.SH",
		Action:   "buy",
		Metadata: map[string]any{targetWeightKey: 0.5},
	}}}
	var handed backtest.WASMArtifact
	stubWASMFactory(t, stub, &handed, nil)

	reader := wasmHostReader()
	kernel := wasmHostKernel(t, reader)
	artifact := backtest.WASMArtifact{
		Name:  name,
		Bytes: []byte{0x00, 0x61, 0x73, 0x6d},
		ABI:   cengine.HostAbiV2,
		Scope: cengine.ScopeMarket,
	}
	ctx := backtest.WithWASMArtifact(context.Background(), artifact)

	resp, err := kernel.RunBacktest(ctx, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
		RunID:          "host-test-wasm-ctx",
	})
	require.NoError(t, err)
	require.Len(t, resp.PortfolioValues, 3)

	assert.Equal(t, name, handed.Name, "the ctx artifact must be handed to the provider factory")
	assert.Equal(t, 1, stub.begin, "wasm session must be opened once")
	assert.Equal(t, 1, stub.end, "BeginRun/EndRun must be paired")
	assert.Equal(t, "host-test-wasm-ctx", stub.meta.RunID)
	assert.Equal(t, []string{"600000.SH"}, stub.meta.RunUniverse)
	assert.Len(t, stub.meta.Axis, 3, "host must hand the trading-day axis to the provider")
	assert.NotEmpty(t, stub.meta.MarketData, "symbol-scope artifacts need the full run OHLCV")
	assert.Equal(t, name, stub.scope.Strategy)

	// 0.5 的目标权重经撮合真的建了仓：末日权益高于首日（10 → 12 的升值）。
	assert.Greater(t, resp.PortfolioValues[2].TotalValue, resp.PortfolioValues[0].TotalValue*1.05)
}

func TestStrategyHostWASMArtifactNameMismatchUsesRegistry(t *testing.T) {
	const name = "host_test_wasm_mismatch"
	stub := &stubWASMHostProvider{}
	called := false
	stubWASMFactory(t, stub, nil, &called)

	ctx := backtest.WithWASMArtifact(context.Background(), backtest.WASMArtifact{
		Name:  "some-other-strategy",
		Bytes: []byte{0x00, 0x61, 0x73, 0x6d},
		ABI:   cengine.HostAbiV2,
		Scope: cengine.ScopeMarket,
	})
	_, err := wasmHostKernel(t, wasmHostReader()).RunBacktest(ctx, cengine.BacktestRequest{
		Strategy:       name,
		StockPool:      []string{"600000.SH"},
		InitialCapital: 100000,
		StartDate:      "2026-09-01",
		EndDate:        "2026-09-03",
		RunID:          "host-test-wasm-mismatch",
	})
	require.Error(t, err, "a strategy without a Go prototype and without a matching artifact must fail")
	assert.Contains(t, err.Error(), "未注册")
	assert.False(t, called, "an artifact for another strategy must never construct a provider")
}
