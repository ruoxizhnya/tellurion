package backtest

// CORE-AI-GEN-WASM-CARRIER C4：run 作用域 wasm 制品的选路与执行。
//
// 这里测的是「请求级制品真的进了这个 run，且只进这个 run」：
//   - 同名时优先于装配期映射（WithWASMArtifacts）；
//   - 名字不符时不采用（引擎入口另有 fail-closed 拒绝，这里测第二道保险）；
//   - 只靠 ctx 注入也能跑完一场真实回测（证明字节真的被执行）。

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/strategy"
)

func TestRunScopedWASMArtifactOverridesEngineMap(t *testing.T) {
	eng := newTestEngine(t)
	applyOptions(eng, []EngineOption{WithWASMArtifacts(WASMArtifact{
		Name:  qt26WasmName,
		Bytes: []byte("engine-level-bytes"),
		ABI:   contracts.HostAbiV2,
		Scope: contracts.ScopeMarket,
	})})

	scoped := WASMArtifact{
		Name:  qt26WasmName,
		Bytes: []byte("run-level-bytes"),
		ABI:   contracts.HostAbiV2,
		Scope: contracts.ScopeMarket,
	}
	ctx := WithWASMArtifact(context.Background(), scoped)
	rc := newRunContext(ctx, eng, domain.BacktestParams{StrategyName: qt26WasmName})
	t.Cleanup(rc.close)

	p, ok := rc.provider.(*wasmSignalProvider)
	require.True(t, ok, "run-scoped artifact should select the wasm provider, got %T", rc.provider)
	require.Equal(t, scoped.Bytes, p.artifact.Bytes,
		"run-scoped artifact must win over the engine-level map (same name)")
}

func TestRunScopedWASMArtifactIgnoredWhenNameDiffers(t *testing.T) {
	eng := newTestEngine(t)
	applyOptions(eng, []EngineOption{WithWASMArtifacts(WASMArtifact{
		Name:  qt26WasmName,
		Bytes: []byte("engine-level-bytes"),
		ABI:   contracts.HostAbiV2,
		Scope: contracts.ScopeMarket,
	})})

	// 绕过入口直接建 run：ctx 里的制品属于另一个策略，必须不被采用。
	ctx := WithWASMArtifact(context.Background(), WASMArtifact{
		Name:  "some-other-strategy",
		Bytes: []byte("foreign-bytes"),
		ABI:   contracts.HostAbiV2,
		Scope: contracts.ScopeMarket,
	})
	rc := newRunContext(ctx, eng, domain.BacktestParams{StrategyName: qt26WasmName})
	t.Cleanup(rc.close)

	p, ok := rc.provider.(*wasmSignalProvider)
	require.True(t, ok, "engine-level artifact should still select the wasm provider")
	require.Equal(t, []byte("engine-level-bytes"), p.artifact.Bytes,
		"an artifact for another strategy must never be used")
}

func TestRunScopedWASMArtifactNameMismatchFailsClosed(t *testing.T) {
	eng := newTestEngine(t)
	ctx := WithWASMArtifact(context.Background(), WASMArtifact{
		Name:  "some-other-strategy",
		Bytes: []byte("foreign-bytes"),
		ABI:   contracts.HostAbiV2,
		Scope: contracts.ScopeMarket,
	})

	_, err := eng.RunBacktestWithIdentity(ctx, BacktestRequest{
		Strategy:       qt26WasmName,
		InitialCapital: 1_000_000,
	}, RunIdentity{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "run-scoped wasm artifact")
	require.Contains(t, err.Error(), "some-other-strategy")
}

// TestRunScopedWASMArtifactDrivesRealBacktest 证明 ctx 注入的字节确实被执行：
// 引擎既没有装配期映射，也没有注册表原型 —— 信号只可能来自这份制品。
func TestRunScopedWASMArtifactDrivesRealBacktest(t *testing.T) {
	prov := provenanceProvider(t, []string{"600000.SH"}, qt26Days)
	eng, err := NewEngine(provenanceViper(42, 0.0003, 0.001, 0.001), prov, zerolog.Nop())
	require.NoError(t, err)
	applyOptions(eng, provenanceBaseOptions(t))

	ctx := WithWASMArtifact(context.Background(), WASMArtifact{
		Name:  qt26WasmName,
		Bytes: qt26LayeredArtifact(),
		ABI:   contracts.HostAbiV2,
		Scope: contracts.ScopeMarket,
	})
	resp, err := eng.RunBacktestWithIdentity(ctx, BacktestRequest{
		Strategy:       qt26WasmName,
		StockPool:      []string{"600000.SH"},
		StartDate:      provenanceTestStart.Format("2006-01-02"),
		EndDate:        provenanceTestStart.AddDate(0, 0, qt26Days-1).Format("2006-01-02"),
		FillTiming:     FillTimingSameClose.String(),
		InitialCapital: 1_000_000,
		RiskFreeRate:   ptrF64(0.03),
	}, RunIdentity{})
	require.NoError(t, err)
	require.Equal(t, StatusCompleted, resp.Status)

	// 分层加仓在 t=5 / t=8 各有一笔买入：没有信号就没有成交。
	var buys int
	for _, tr := range resp.Trades {
		if tr.Direction == cdom.DirectionLong {
			buys++
		}
	}
	require.GreaterOrEqual(t, buys, 2, "ctx-injected artifact must produce the layered buys")
}

// TestExportedWASMProviderServesEventHostSignals 钉住 C4b 导出的构造器：
// 事件内核宿主拿到的是**同一个** wasm 实现（ABI 语义、target_weight 键都一致）。
// 宿主装配层的接线另有 wiring 侧的替身用例。
func TestExportedWASMProviderServesEventHostSignals(t *testing.T) {
	const name = "host-wasm-probe"
	axis := make([]time.Time, qt26Days)
	for i := range axis {
		axis[i] = provenanceTestStart.AddDate(0, 0, i)
	}
	p := NewWASMSignalProvider(WASMArtifact{
		Name:  name,
		Bytes: qt26LayeredArtifact(),
		ABI:   contracts.HostAbiV2,
		Scope: contracts.ScopeMarket,
	}, zerolog.Nop(), nil)
	lc, ok := p.(strategy.SessionLifecycle)
	require.True(t, ok, "exported provider must keep the session lifecycle")
	require.NoError(t, lc.BeginRun(context.Background(), strategy.RunMeta{
		RunID:       name,
		Strategy:    name,
		RunUniverse: []string{"600000.SH"},
		Axis:        axis,
	}))
	t.Cleanup(func() { _ = lc.EndRun(context.Background(), name) })

	scope := strategy.Scope{
		Strategy:    name,
		RunUniverse: []string{"600000.SH"},
		Universe:    []string{"600000.SH"},
	}
	for i := 0; i < 5; i++ {
		signals, err := p.Signals(context.Background(), scope, axis[i])
		require.NoError(t, err)
		require.Empty(t, signals, "artifact emits nothing before t=5")
	}
	signals, err := p.Signals(context.Background(), scope, axis[5])
	require.NoError(t, err)
	require.Len(t, signals, 1, "t=5 must emit one target weight")
	w, ok := signals[0].Metadata[signalMetaTargetWeight].(float64)
	require.True(t, ok, "host reads target_weight from signal metadata")
	require.InDelta(t, 0.05, w, 1e-9)
}
