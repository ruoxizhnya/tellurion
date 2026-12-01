package sandbox

// I-V30.P6 持久腿判据（真库）。
//
//  1. 真库写入一条越权审计并读回：四要素 + path/detail/rejected_at 全部一致；
//  2. 四要素缺一（caller / context_id / source / as_of / path）被拒，且表里 0 行；
//  3. 写失败可感知：库不可用时 `Frame.Close()` 返回错误（不静默通过）；
//  4. 表只追加：直接 UPDATE 被触发器拒绝。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"tellurion/pkg/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.RunWithDBSummary(m)) }

func TestPGAuditSink(t *testing.T) {
	ctx := context.Background()
	if testenv.DatabaseDSN() == "" {
		testenv.SkipNoDB(t)
		return
	}
	pool := testenv.OpenPoolForTest(t)
	require.NoError(t, EnsurePITAuditLogSchema(ctx, pool))

	// 本用例的隔离键：`go test ./...` 会并行跑多个包，而 `pkg/backtest` /
	// `cmd/analysis` 的 PIT 用例也往同一张表写。按 context_id 圈定本用例的行，
	// 不再全表 DELETE / 全表 count —— 全表口径会让别的包的合法行把
	// 「缺要素不得落行」判成红（2026-12-01 全量跑的实际失败）。
	contextID := fmt.Sprintf("replay-42-%d", time.Now().UnixNano())

	reset := func() {
		_, err := pool.Exec(ctx, `ALTER TABLE sandbox.pit_audit_log DISABLE TRIGGER USER`)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `DELETE FROM sandbox.pit_audit_log WHERE context_id = $1`, contextID)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `ALTER TABLE sandbox.pit_audit_log ENABLE TRIGGER USER`)
		require.NoError(t, err)
	}
	reset()
	t.Cleanup(reset)

	record := AuditRecord{
		Caller:     "plugin:evil-strategy",
		ContextID:  contextID,
		Source:     "feed:mock",
		AsOf:       time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC),
		Path:       PathWindowOverreach,
		Detail:     "AAA 请求 10 根，超过上限 3",
		RejectedAt: time.Date(2026, 12, 1, 9, 30, 1, 0, time.UTC),
	}

	countRows := func() int {
		var count int
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT count(*) FROM sandbox.pit_audit_log WHERE context_id = $1`, contextID).Scan(&count))
		return count
	}

	t.Run("写入一条越权审计并读回", func(t *testing.T) {
		reset()
		sink, err := NewPGAuditSink(pool)
		require.NoError(t, err)
		require.NoError(t, sink.Append(ctx, record))

		records, err := sink.ReadByContext(ctx, record.ContextID)
		require.NoError(t, err)
		require.Len(t, records, 1)
		got := records[0]
		require.Equal(t, record.Caller, got.Caller)
		require.Equal(t, record.ContextID, got.ContextID)
		require.Equal(t, record.Source, got.Source)
		require.True(t, record.AsOf.Equal(got.AsOf), "as_of 应逐字回带：%v vs %v", record.AsOf, got.AsOf)
		require.Equal(t, record.Path, got.Path)
		require.Equal(t, record.Detail, got.Detail)
		require.True(t, record.RejectedAt.Equal(got.RejectedAt))
	})

	t.Run("四要素缺一被拒且不落行", func(t *testing.T) {
		sink, err := NewPGAuditSink(pool)
		require.NoError(t, err)

		cases := map[string]func(*AuditRecord){
			"caller":     func(r *AuditRecord) { r.Caller = "" },
			"context_id": func(r *AuditRecord) { r.ContextID = "  " },
			"source":     func(r *AuditRecord) { r.Source = "" },
			"as_of":      func(r *AuditRecord) { r.AsOf = time.Time{} },
			"path":       func(r *AuditRecord) { r.Path = "" },
			"rejected_at": func(r *AuditRecord) {
				r.RejectedAt = time.Time{}
			},
		}
		for name, mutate := range cases {
			reset()
			broken := record
			mutate(&broken)
			err := sink.Append(ctx, broken)
			require.Error(t, err, "%s 缺失必须被拒", name)
			require.True(t, errors.Is(err, ErrAuditIncomplete), "%s 应报审计要素不全，实际 %v", name, err)
			require.Equal(t, 0, countRows(), "%s 缺失不得落行", name)
		}
	})

	t.Run("写失败时 Frame.Close 返回错误", func(t *testing.T) {
		brokenPool := testenv.OpenPoolForTest(t)
		brokenPool.Close() // 库不可用：写入必然失败
		sink, err := NewPGAuditSink(brokenPool)
		require.NoError(t, err)

		frame, err := NewFrame(FrameConfig{
			Source: "feed:mock", Caller: "plugin:evil-strategy", ContextID: "replay-broken",
			AsOf: record.AsOf, MaxWindow: 3, Audit: sink,
			Bars: []Bar{{Symbol: "AAA", At: record.AsOf, Close: 100}},
		})
		require.NoError(t, err)

		_, err = frame.View().Window("AAA", 10)
		require.True(t, errors.Is(err, ErrPITBypass), "越权仍须被拒，实际 %v", err)
		require.True(t, errors.Is(err, ErrAuditFailed), "审计写失败必须随拒绝报出，实际 %v", err)
		require.Error(t, frame.Close(), "审计写失败后帧不得以干净收场")
	})

	t.Run("表只追加：UPDATE 被触发器拒绝", func(t *testing.T) {
		reset()
		sink, err := NewPGAuditSink(pool)
		require.NoError(t, err)
		require.NoError(t, sink.Append(ctx, record))

		_, err = pool.Exec(ctx, `UPDATE sandbox.pit_audit_log SET detail = 'tampered' WHERE context_id = $1`, contextID)
		require.Error(t, err, "审计表必须拒绝 UPDATE")
		require.True(t, strings.Contains(err.Error(), "append-only"), "实际 %v", err)
		require.Equal(t, 1, countRows())
	})
}
