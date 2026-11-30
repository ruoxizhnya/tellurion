package storage

// I-V01.P2（E-V01-2）的**无 DSN 腿**：账本表注册在迁移序列里，且适配器在
// 碰数据库之前就把非法记录挡下来。
//
// 真库腿（Append/Get 往返、重复 id 冲突）需要 DSN；本文件不假装跑过它，
// 只钉住两件在无库环境里同样成立、且失败代价最高的事：
//  1. `quant.decision_ledger` 的 DDL 真的在 allMigrationStatements() 里
//     （否则表根本不会被建出来）；
//  2. 校验先于 I/O —— 非法记录不会产生一次无效写入，也不会 panic。

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/decision"
)

func TestDecisionLedgerSchemaRegistered(t *testing.T) {
	t.Parallel()

	joined := strings.Join(allMigrationStatements(), "\n")
	assert.Contains(t, joined, "quant.decision_ledger",
		"quant.decision_ledger 的 DDL 不在 allMigrationStatements() 里 —— 迁移不会建表")
	assert.Contains(t, joined, "IF NOT EXISTS",
		"迁移语句必须幂等（存量库首次接管会完整重放一遍）")

	// 反向：DDL 变量自身也不能退化成无 schema 的裸表。
	ddl := strings.Join(DecisionLedgerSchemaDDL, "\n")
	assert.Contains(t, ddl, "CREATE SCHEMA IF NOT EXISTS quant")
	assert.Contains(t, ddl, "info_set_hash")
	assert.Contains(t, ddl, "evidence_refs")
	assert.Contains(t, ddl, "actor")
}

func TestDecisionLedgerValidatesBeforeIO(t *testing.T) {
	t.Parallel()

	// 未连接数据库的适配器：合法记录应报「未连接」，非法记录应先报校验错误。
	ledger := NewPostgresDecisionLedger(nil)
	var _ decision.Ledger = ledger

	ctx := context.Background()

	broken := decision.DecisionRecord{ID: "dec-x"}
	err := ledger.Append(ctx, broken)
	require.Error(t, err)
	assert.True(t, errors.Is(err, decision.ErrDecisionInvalid),
		"非法记录必须先被校验拒绝（拿到 %v）", err)
	assert.NotContains(t, err.Error(), "未连接数据库",
		"先碰数据库再校验会让非法记录产生一次无效 I/O")

	valid := decision.DecisionRecord{
		ID:        "dec-valid",
		CreatedAt: time.Date(2026, 3, 2, 1, 31, 0, 0, time.UTC),
		AsOf:      time.Date(2026, 3, 2, 1, 30, 0, 0, time.UTC),
		Actor:     "svc:research",
		Input: decision.InputSummary{
			DatasetSnapshotHash: strings.Repeat("a", 64),
			InfoSetHash:         strings.Repeat("b", 64),
		},
		Hypothesis:   "低估值因子在横盘期仍有超额",
		ParamPackage: cdom.ParamPackageRef{ID: "pkg", VersionHash: "v1"},
		EvidenceRefs: []cdom.EvidenceRef{{
			Source: "data-service", Key: "600000.SH@2026-03-02",
			AsOf: "2026-03-02T08:00:00Z", ContentHash: strings.Repeat("c", 64),
		}},
		State: decision.DecisionStateProposed,
	}
	err = ledger.Append(ctx, valid)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "未连接数据库",
		"合法记录应走到连接检查（说明校验已通过），拿到 %v", err)

	_, ok, err := ledger.Get(ctx, "dec-valid")
	assert.Error(t, err, "无连接时读取必须报错而不是 panic")
	assert.False(t, ok)

	// JSONB 列的形状：nil map 写成 `{}` 而不是 `null`（否则读回是 nil map）。
	assert.Equal(t, map[string]any{}, nonNilMap(nil))
	params := map[string]any{"lookback": 20}
	assert.Equal(t, params, nonNilMap(params))
}
