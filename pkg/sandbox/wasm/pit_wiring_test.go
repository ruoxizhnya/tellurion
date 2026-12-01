package wasm

// I-V30.P5 宿主侧判据：on-bar 取数走 `sandbox.Frame` 后，
//   1. 宿主可见的 bar 数受 as-of 约束（不是靠 T+1 算术）；
//   2. as-of 之后的 bar 在宿主侧根本取不到；
//   3. 越权尝试被拒，且审计落到 sandbox.pit_audit_log（真库）。

import (
	"context"
	"errors"
	"testing"
	"time"

	"tellurion/pkg/domain"
	"tellurion/pkg/sandbox"
	"tellurion/pkg/testenv"
)

type pitRecordingSink struct {
	records []sandbox.AuditRecord
}

func (s *pitRecordingSink) Append(_ context.Context, record sandbox.AuditRecord) error {
	s.records = append(s.records, record)
	return nil
}

func pitBarsForTest() (*BarContext, []time.Time) {
	start := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	var days []time.Time
	var bars []domain.OHLCV
	for i := 0; i < 5; i++ {
		day := start.AddDate(0, 0, i)
		days = append(days, day)
		bars = append(bars, domain.OHLCV{Date: day, Close: 10 + float64(i)})
	}
	return &BarContext{
		T:       1, // 当前处于第 2 根 bar
		Symbols: []string{"AAA"},
		Bars:    [][]domain.OHLCV{bars},
		State:   map[string][]byte{},
	}, days
}

func TestPITHostDataBoundedByAsOf(t *testing.T) {
	bc, days := pitBarsForTest()
	sink := &pitRecordingSink{}
	if err := bc.installPIT(sink, "wasm:on_bar", "strategy:momentum@v1", "replay-7"); err != nil {
		t.Fatalf("installPIT: %v", err)
	}

	// 1) 可见 bar 数 = as-of 以内 = 2 根（D0、D1），不是全量 5 根。
	if got := bc.visibleSeriesLen(0); got != 2 {
		t.Fatalf("宿主可见 bar 数应为 2（as-of 约束），实际 %d", got)
	}

	// 2) as-of 之后的 bar 取不到（不是「取到但被劝住」）。
	if _, ok := bc.barAt(0, 2); ok {
		t.Fatal("as-of 之后的第 3 根 bar 不得可读")
	}
	bar, ok := bc.barAt(0, 1)
	if !ok || !bar.Date.Equal(days[1]) {
		t.Fatalf("as-of 当根应可读，实际 ok=%v bar=%+v", ok, bar)
	}

	view, ok := bc.PITView()
	if !ok {
		t.Fatal("应能取到 as-of 视图")
	}
	closePrice, err := view.Close("AAA")
	if err != nil || closePrice != 11 {
		t.Fatalf("as-of 收盘价应为 11，实际 %v err=%v", closePrice, err)
	}

	// 3) 越权（自带未来时间戳）被拒并留审计。
	if _, err := view.CloseAt("AAA", days[4]); !errors.Is(err, sandbox.ErrPITBypass) {
		t.Fatalf("as-of 之外的时间戳必须被拒，实际 %v", err)
	}
	if len(sink.records) != 1 {
		t.Fatalf("越权应留 1 条审计，实际 %d", len(sink.records))
	}
	record := sink.records[0]
	if err := record.Validate(); err != nil {
		t.Fatalf("审计四要素不全：%v", err)
	}
	if record.Caller != "strategy:momentum@v1" || record.ContextID != "replay-7" || record.Source != "wasm:on_bar" {
		t.Fatalf("审计归因不对：%+v", record)
	}
	if closeErr := bc.ClosePIT(); closeErr != nil {
		t.Fatalf("审计正常时帧应干净：%v", closeErr)
	}

	// 4) 推进到第 4 天再建帧：可见范围随之扩大，但仍不含第 5 天。
	bc.T = 3
	if err := bc.installPIT(sink, "wasm:on_bar", "strategy:momentum@v1", "replay-7"); err != nil {
		t.Fatalf("installPIT: %v", err)
	}
	if got := bc.visibleSeriesLen(0); got != 4 {
		t.Fatalf("T=3 时可见 bar 数应为 4，实际 %d", got)
	}
	if _, ok := bc.barAt(0, 4); ok {
		t.Fatal("第 5 根 bar 仍不得可读")
	}
}

// TestPITHostAuditLandsInTable 证明越权审计真的落到 sandbox.pit_audit_log。
func TestPITHostAuditLandsInTable(t *testing.T) {
	if testenv.DatabaseDSN() == "" {
		testenv.SkipNoDB(t)
		return
	}
	ctx := context.Background()
	pool := testenv.OpenPoolForTest(t)
	if err := sandbox.EnsurePITAuditLogSchema(ctx, pool); err != nil {
		t.Fatalf("EnsurePITAuditLogSchema: %v", err)
	}
	// 测试专用清空（临时禁用只追加触发器）。
	if _, err := pool.Exec(ctx, `ALTER TABLE sandbox.pit_audit_log DISABLE TRIGGER USER`); err != nil {
		t.Fatalf("disable trigger: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM sandbox.pit_audit_log`); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE sandbox.pit_audit_log ENABLE TRIGGER USER`); err != nil {
		t.Fatalf("enable trigger: %v", err)
	}

	sink, err := sandbox.NewPGAuditSink(pool)
	if err != nil {
		t.Fatalf("NewPGAuditSink: %v", err)
	}
	bc, days := pitBarsForTest()
	bc.PITCaller = "strategy:momentum@v1"
	bc.PITContextID = "replay-audit-1"
	if err := bc.installPIT(sink, "wasm:on_bar", bc.PITCaller, bc.PITContextID); err != nil {
		t.Fatalf("installPIT: %v", err)
	}
	view, ok := bc.PITView()
	if !ok {
		t.Fatal("应能取到 as-of 视图")
	}
	if _, err := view.CloseAt("AAA", days[4]); !errors.Is(err, sandbox.ErrPITBypass) {
		t.Fatalf("越权必须被拒，实际 %v", err)
	}
	if err := bc.ClosePIT(); err != nil {
		t.Fatalf("审计应已落库：%v", err)
	}

	records, err := sink.ReadByContext(ctx, "replay-audit-1")
	if err != nil {
		t.Fatalf("ReadByContext: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("sandbox.pit_audit_log 应有 1 行，实际 %d", len(records))
	}
	if records[0].Path != sandbox.PathTimestampOverride || !records[0].AsOf.Equal(days[4]) {
		t.Fatalf("审计行内容不对：%+v", records[0])
	}
}
