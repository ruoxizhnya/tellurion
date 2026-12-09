package backtest

// CORE-V2-W5-V30-P6 判据腿：PIT 越权审计的**生产装配面**是否真的通到库里。
//
// 与 pkg/sandbox/wasm 的 TestPITHostAuditLandsInTable 的分工：
//   - 那条证明「宿主建帧 + 真库 sink ⇒ 越权有行」，但它是**直接构造** BarContext，
//     绕过了引擎装配；
//   - 本文件走生产路径：Engine.SetPITAuditSink → runContext.newSignalProvider →
//     wasmSignalProvider.BeginRun → wasm.NewSandbox.SetPITAuditSink → 真实帧。
//     装配链断在任何一环，这里都会红。
//
// 两个用例各自只证一件事：
//  1. TestPITAuditProductionWiring（真库）：真实宿主 + 真实 PGAuditSink，
//     越权 ⇒ sandbox.pit_audit_log 有行且四要素齐全；
//  2. TestPITAuditUnwiredStaysUnavailable（无库可跑）：未注入 ⇒ 帧带着
//     "没留痕"失败 —— 拒绝语义不变，但绝不假装审计成功。

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion/pkg/domain"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/sandbox"
	"tellurion/pkg/strategy"
	"tellurion/pkg/testenv"
)

const pitAuditWiringStrategy = "pit-audit-wiring"

// pitAuditWiringProvider 按**生产装配面**造一台引擎，再从它派生 provider。
//
// 注意这里没有任何地方直接 newWASMSignalProvider：必须走
// Engine.SetPITAuditSink → newRunContext → newSignalProvider，否则本文件
// 证明不了"生产链通了"。
func pitAuditWiringProvider(t *testing.T, sink sandbox.AuditSink) (*wasmSignalProvider, strategy.RunMeta) {
	t.Helper()

	eng, err := NewEngine(viper.New(), marketdata.NewInMemoryProvider(), zerolog.Nop())
	require.NoError(t, err)
	eng.SetPITAuditSink(sink)
	applyOptions(eng, []EngineOption{
		WithWASMArtifacts(WASMArtifact{
			Name:  pitAuditWiringStrategy,
			Bytes: qt26LayeredArtifact(),
			ABI:   contracts.HostAbiV2,
			Scope: contracts.ScopeMarket,
		}),
	})

	symbols := []string{"600000.SH"}
	axis := qt25Axis(provenanceTestStart, 3)
	meta := qt25Meta("pit-audit-wiring-run", symbols, axis)

	rc := newRunContext(context.Background(), eng, domain.BacktestParams{
		StrategyName: pitAuditWiringStrategy,
		StartDate:    axis[0],
		EndDate:      axis[len(axis)-1],
	})
	p, ok := rc.provider.(*wasmSignalProvider)
	require.True(t, ok, "装配了同名 WASM 制品，provider 必须是 wasmSignalProvider（实际 %T）", rc.provider)
	return p, meta
}

// pitAuditOverreach 跑一根真实 bar（宿主建帧），再做一次越权取数。
//
// 返回错误：as-of 之外的取数结果（必须是被拒）。行是否落库由调用方判。
func pitAuditOverreach(t *testing.T, p *wasmSignalProvider, meta strategy.RunMeta, contextID string) error {
	t.Helper()
	ctx := context.Background()

	p.bc.PITCaller = "strategy:pit-audit-wiring@v1"
	p.bc.PITContextID = contextID

	_, err := p.Signals(ctx, strategy.Scope{MarketData: meta.MarketData}, meta.Axis[0])
	require.NoError(t, err, "真实宿主的 on_bar 应正常执行")

	view, ok := p.bc.PITView()
	require.True(t, ok, "on_bar 之后必须有 as-of 视图（没有视图 = 数据面没受约束）")
	_, overreachErr := view.CloseAt(meta.RunUniverse[0], meta.Axis[2])
	return overreachErr
}

func TestPITAuditProductionWiring(t *testing.T) {
	if testenv.DatabaseDSN() == "" {
		testenv.SkipNoDB(t)
		return
	}
	ctx := context.Background()
	pool := testenv.OpenPoolForTest(t)
	require.NoError(t, sandbox.EnsurePITAuditLogSchema(ctx, pool))

	sink, err := sandbox.NewPGAuditSink(pool)
	require.NoError(t, err)

	contextID := fmt.Sprintf("pit-audit-wiring-%d", time.Now().UnixNano())
	// 表是只追加的（触发器拒绝 DELETE）：清理时临时停触发器，只删本用例
	// 自己那一行 —— 不碰别的用例/别的测试并发写进来的审计。
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `ALTER TABLE sandbox.pit_audit_log DISABLE TRIGGER USER`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM sandbox.pit_audit_log WHERE context_id = $1`, contextID)
		_, _ = pool.Exec(context.Background(), `ALTER TABLE sandbox.pit_audit_log ENABLE TRIGGER USER`)
	})

	p, meta := pitAuditWiringProvider(t, sink)
	require.NoError(t, p.BeginRun(ctx, meta))
	t.Cleanup(func() { _ = p.EndRun(context.Background(), meta.RunID) })

	overreachErr := pitAuditOverreach(t, p, meta, contextID)
	require.True(t, errors.Is(overreachErr, sandbox.ErrPITBypass),
		"as-of 之后的取数必须被真实宿主拒绝，实际 %v", overreachErr)
	require.NoError(t, p.bc.ClosePIT(), "审计已落库时帧应干净收场")

	records, err := sink.ReadByContext(ctx, contextID)
	require.NoError(t, err)
	require.Len(t, records, 1, "sandbox.pit_audit_log 必须有 1 行（拒绝发生了却没行 = 有痕的缺口）")

	record := records[0]
	require.NoError(t, record.Validate(), "审计四要素必须齐全")
	assert.Equal(t, "strategy:pit-audit-wiring@v1", record.Caller)
	assert.Equal(t, contextID, record.ContextID)
	assert.Equal(t, "wasm:on_bar", record.Source)
	assert.True(t, record.AsOf.Equal(meta.Axis[2]), "as_of 应是被越权指向的那一天，实际 %s", record.AsOf)
	assert.Equal(t, sandbox.PathTimestampOverride, record.Path)
	assert.False(t, record.RejectedAt.IsZero(), "rejected_at 不能为零值")
}

func TestPITAuditUnwiredStaysUnavailable(t *testing.T) {
	p, meta := pitAuditWiringProvider(t, nil)
	require.NoError(t, p.BeginRun(context.Background(), meta))
	t.Cleanup(func() { _ = p.EndRun(context.Background(), meta.RunID) })

	require.Nil(t, p.audit, "未注入时 provider 不该自己造一个 sink")
	overreachErr := pitAuditOverreach(t, p, meta, "pit-audit-unwired")
	require.True(t, errors.Is(overreachErr, sandbox.ErrPITBypass),
		"越权拒绝语义与注入与否无关，实际 %v", overreachErr)

	closeErr := p.bc.ClosePIT()
	require.Error(t, closeErr, "未注入审计时帧必须带着「没留痕」失败，不能像审计成功一样干净")
	assert.True(t, errors.Is(closeErr, sandbox.ErrAuditFailed),
		"失败原因应是审计写入失败，实际 %v", closeErr)
}
