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

func TestPaperEquitySchemaDDLIsLastMigration(t *testing.T) {
	t.Parallel()

	stmts := allMigrationStatements()
	last := stmts[len(stmts)-1]
	if !strings.Contains(last, "quant.paper_equity") {
		t.Errorf("迁移序列的最后一条不是 Migration 082（got %q）—— 新迁移只能追加在最末尾，"+
			"插入中部会让存量库账本指纹整体错位（CORE-MIGRATION-REPLAY-GUARD 拒绝启动）", last)
	}
}
