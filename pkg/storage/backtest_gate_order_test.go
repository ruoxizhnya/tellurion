package storage

// V-42.P4 · `CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE` 的施工判据。
//
// 本单的要求三条，各对应下面一条腿：
//  1. 写入门径必须强制表态 —— 空身份（版本/摘要任一缺失、摘要不是 64 位 hex）
//     一律拒，且错误点名 `gate_order_version` / `gate_order_hash`；
//  2. 存量行必须读成「未登记」—— 两列皆空的旧行不得回落成当前实现版本；
//  3. 重算入口必须真的调 `RequireComparable` —— 同一 run_id 覆盖写（worker 重试 /
//     重跑）遇到旧版本或摘要不符时**拒绝**，理由说清「门序版本不可比」，并且
//     旧结论逐字不变（不能拒了却先改了一半）。
//
// 破坏验证的着力点（三条都必须真红，见台账的施工记录）：
//   - 把 `validateGateOrder` 放宽成「空即放行」⇒ `TestSaveBacktestResultRequiresGateOrder` 红；
//   - 把 `SaveBacktestResult` 里的 `requireRecomputable` 摘掉 ⇒
//     `TestSaveBacktestResultRejectsIncomparableRecompute` 红；
//   - 把读面的空列回落改成 `risk.GateOrderVersion` ⇒
//     `TestBacktestResultLegacyRowIsUnrecorded` 红。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/persistence"
	"tellurion/pkg/risk"
)

// TestBacktestResultGateOrderDDL 钉住 Migration 077 的形状（无库也能跑）：
// 两列必须进迁移序列、默认空串只承接存量行，且两列要么同空、要么成对完整。
func TestBacktestResultGateOrderDDL(t *testing.T) {
	t.Parallel()

	joined := strings.Join(allMigrationStatements(), "\n")
	for _, want := range []string{
		"ADD COLUMN IF NOT EXISTS gate_order_version",
		"ADD COLUMN IF NOT EXISTS gate_order_hash",
		"backtest_results_gate_order_check",
		"gate_order_version = '' AND gate_order_hash = ''",
		"length(gate_order_hash) = 64",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("迁移序列缺 %q（Migration 077 没接进 allMigrationStatements？）", want)
		}
	}
	// 默认值必须是空串：默认成当前版本会把「没记」伪装成「按当前顺序算的」。
	if !strings.Contains(joined, "gate_order_version VARCHAR(64) NOT NULL DEFAULT ''") {
		t.Error("gate_order_version 的列默认值必须是空串（只承接存量行）")
	}
}

// TestSaveBacktestResultRequiresGateOrder 是写入期的「必须表态」守卫。
//
// 校验发生在任何 SQL 之前，所以无库也能跑（store 只有一个 nil pool：真走到
// SQL 会 panic，用例因此也能反过来证明「没被校验拦下的写入是危险的」）。
func TestSaveBacktestResultRequiresGateOrder(t *testing.T) {
	t.Parallel()

	store := &PostgresStore{}
	cases := []struct {
		name    string
		version string
		hash    string
	}{
		{"两列都空（存量行默认值不是写入借口）", "", ""},
		{"只有版本", risk.GateOrderVersion, ""},
		{"只有摘要", "", risk.GateOrderHash()},
		{"摘要长度不对", risk.GateOrderVersion, "deadbeef"},
		{"摘要不是 hex", risk.GateOrderVersion, strings.Repeat("z", 64)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := store.SaveBacktestResult(context.Background(), &BacktestResultRecord{
				RunID:                    "test-br-gate-guard",
				ResultStatus:             "completed",
				Result:                   json.RawMessage(`{}`),
				LockedParamsVerification: persistence.LockedParamsVerified,
				GateOrderVersion:         c.version,
				GateOrderHash:            c.hash,
			})
			require.Error(t, err, "门序身份是表态，不是留默认：%s 必须被拒", c.name)
			assert.Contains(t, err.Error(), "gate_order_",
				"错误必须点名字段（%s），否则调用方看不出缺的是什么", c.name)
		})
	}
}

// TestSaveBacktestResultRejectsIncomparableRecompute 是「重算入口」的判据。
//
// 场景：结果面已有旧版本（或摘要被改过）的结论，现在按当前实现重跑同一条 run
// —— 覆盖写必须被拒，且理由必须说清「门序版本不可比」，不能混成数据库错误或
// 「参数非法」。拒绝之后旧行逐字不变。
func TestSaveBacktestResultRejectsIncomparableRecompute(t *testing.T) {
	store := newBacktestResultsTestStore(t)
	ctx := context.Background()
	current := persistence.CurrentGateOrderIdentity()

	cases := []struct {
		name    string
		version string
		hash    string
	}{
		{"旧版本（gate-order-v0）", "gate-order-v0", current.Hash},
		{"版本没换但摘要被改过", current.Version, strings.Repeat("0", 64)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runID := fmt.Sprintf("test-br-recompute-%d", time.Now().UnixNano())
			t.Cleanup(func() {
				_, _ = store.pool.Exec(ctx, `DELETE FROM run.backtest_results WHERE run_id = $1`, runID)
			})

			first := &BacktestResultRecord{
				RunID:                    runID,
				ResultStatus:             "completed",
				Result:                   json.RawMessage(`{"metrics":{"total_return":0.1}}`),
				LockedParamsVerification: persistence.LockedParamsVerified,
				GateOrderVersion:         c.version,
				GateOrderHash:            c.hash,
			}
			_, err := store.SaveBacktestResult(ctx, first)
			require.NoError(t, err, "首写不受重算守卫约束（没有旧结论可覆盖）")

			_, err = store.SaveBacktestResult(ctx, &BacktestResultRecord{
				RunID:                    runID,
				ResultStatus:             "completed",
				Result:                   json.RawMessage(`{"metrics":{"total_return":0.9}}`),
				LockedParamsVerification: persistence.LockedParamsVerified,
				GateOrderVersion:         current.Version,
				GateOrderHash:            current.Hash,
			})
			require.Error(t, err, "旧版本/摘要不符时重算必须被拒")
			assert.True(t, errors.Is(err, risk.ErrGateOrderIncomparable),
				"拒绝理由必须是 ErrGateOrderIncomparable（调用方要能判定「不是数据坏了」），得到: %v", err)
			assert.Contains(t, err.Error(), "门序版本不可比",
				"拒绝理由必须说清是门序不可比，不能混在别的错误里: %v", err)

			// 拒绝之后旧结论必须逐字不变：不能拒了却先写了一半。
			got, getErr := store.GetBacktestResult(ctx, runID)
			require.NoError(t, getErr)
			assert.Equal(t, c.version, got.GateOrderVersion, "被拒的覆盖写不得改动旧行")
			assert.JSONEq(t, `{"metrics":{"total_return":0.1}}`, string(got.Result),
				"被拒的覆盖写不得改旧结论的载荷")
		})
	}
}

// TestBacktestResultLegacyRowIsUnrecorded 是读面的存量行判据。
//
// 存量行 = 两列为空（迁移只补列、不回填）。读出来必须是「未登记」：版本/摘要
// 原样为空、状态是 unrecorded。回落成当前实现版本会让重算守卫再也拦不住它。
func TestBacktestResultLegacyRowIsUnrecorded(t *testing.T) {
	store := newBacktestResultsTestStore(t)
	ctx := context.Background()
	runID := fmt.Sprintf("test-br-legacy-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = store.pool.Exec(ctx, `DELETE FROM run.backtest_results WHERE run_id = $1`, runID)
	})

	// 裸 SQL 写入，故意不带门序列 —— 模拟 Migration 077 之前落库的行。
	_, err := store.pool.Exec(ctx, `
		INSERT INTO run.backtest_results (run_id, result_status, result, locked_params_verification)
		VALUES ($1, 'completed', '{"metrics":{}}'::jsonb, 'verified')`, runID)
	require.NoError(t, err)

	got, err := store.GetBacktestResult(ctx, runID)
	require.NoError(t, err)
	assert.Equal(t, persistence.GateOrderUnrecorded, got.GateOrderStatus,
		"存量行只能读成 unrecorded")
	assert.Empty(t, got.GateOrderVersion,
		"版本必须原样为空；回落成 %q 等于替存量行编造顺序身份", risk.GateOrderVersion)
	assert.Empty(t, got.GateOrderHash)

	// 列表读面走同一条判定，不能只在单条读面正确。
	list, err := store.ListBacktestResults(ctx, 500)
	require.NoError(t, err)
	var found bool
	for _, rec := range list {
		if rec.RunID != runID {
			continue
		}
		found = true
		assert.Equal(t, persistence.GateOrderUnrecorded, rec.GateOrderStatus)
		assert.Empty(t, rec.GateOrderVersion)
	}
	assert.True(t, found, "列表读面必须包含刚写入的存量行")
}
