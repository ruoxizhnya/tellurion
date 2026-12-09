package storage

// V3 M2 T8 · quant.paper_equity 的建表护栏。
//
// 与 backtest_gate_order_test.go 同款：DDL 变量（pkg/storage/paper_equity.go）
// 与实际执行的迁移序列（allMigrationStatements）必须一一对应 —— 改任一处
// 而不同步另一处 → 测试红。防的是「两条建表路径漂移」：变量说建了、序列没跑，
// 新库上 paperday 的状态腿会直接「relation does not exist」。
//
// 附带钉住 Migration 082 只能追加在序列最末尾（CORE-MIGRATION-REPLAY-GUARD：
// 版本 = 数组下标 + 1，向中间插入会让存量库的账本指纹整体错位）。

import (
	"strings"
	"testing"
)

func TestPaperEquitySchemaDDLIsInMigrationSequence(t *testing.T) {
	t.Parallel()

	joined := strings.Join(allMigrationStatements(), "\n")
	for _, want := range PaperEquitySchemaDDL {
		if !strings.Contains(joined, want) {
			t.Errorf("迁移序列缺这段 DDL（Migration 082 没接进 allMigrationStatements？）：\n%s", want)
		}
	}
}

func TestPaperEquitySchemaDDLShape(t *testing.T) {
	t.Parallel()

	if len(PaperEquitySchemaDDL) != 2 {
		t.Fatalf("PaperEquitySchemaDDL 语句数 = %d, want 2（schema + 表，缺一条就建不起来）",
			len(PaperEquitySchemaDDL))
	}
	joined := strings.Join(PaperEquitySchemaDDL, "\n")
	for _, want := range []string{
		"CREATE SCHEMA IF NOT EXISTS quant",
		"CREATE TABLE IF NOT EXISTS quant.paper_equity",
		"paper_id   TEXT PRIMARY KEY",
		"equity     NUMERIC NOT NULL",
		"positions  JSONB NOT NULL",
		"last_day   DATE NOT NULL",
		"updated_at TIMESTAMPTZ",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("PaperEquitySchemaDDL 缺 %q —— T8 工单冻结的列清单不许漂移", want)
		}
	}
}

// TestNewestMigrationIsLast 钉住「最新迁移一定在数组末尾」这条位置约束。
//
// 它不关心最新一条是哪个业务表 —— 只要求调用方在追加新迁移时**同步把这里的
// 期望值换成新的 DDL 变量**。忘记换会红，忘记「追加到末尾」也会红。
//
// 2026-12-08（V3A-03 / R2-1）：最新迁移从 Migration 082（paper_equity）
// 换成 Migration 083（run_provenance.definition_binding）。
// 2026-12-08（V3A-05 / R2-3）：最新迁移再往后换成 Migration 084
// （run_provenance 的 protocol_hash / universe_ref / label_ref）。
// 2026-12-10：最新迁移是 Migration 085（quant.reference_runs，事件内核 reference 账本）；
// 追加它时漏改本期望值，`go test ./pkg/storage` 一直红——本轮推送前补回。
func TestNewestMigrationIsLast(t *testing.T) {
	t.Parallel()

	stmts := allMigrationStatements()
	last := stmts[len(stmts)-1]
	wantNewest := ReferenceRunSchemaDDL[len(ReferenceRunSchemaDDL)-1]
	if last != wantNewest {
		t.Errorf("迁移序列的最后一条不是最新迁移（got %q，want %q）—— 新迁移只能追加在最末尾，"+
			"插入中部会让存量库账本指纹整体错位（CORE-MIGRATION-REPLAY-GUARD 拒绝启动）", last, wantNewest)
	}
}
