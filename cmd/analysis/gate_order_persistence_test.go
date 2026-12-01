package main

// V-42.P4 · `CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE` 的读面判据：
// 「一次 run 用哪一版闸门顺序」必须能从结果面读回来，存量行必须读成「未登记」。
//
// 三条腿：
//  1. 同步 / 技能车道写进来的结果行 ⇒ 读面 `gate_order_status=registered`，且
//     版本/摘要与 `pkg/risk` 的唯一来源逐字一致；
//  2. 存量行（本列引入之前落库）⇒ `unrecorded`，**不得**回落成当前版本；
//  3. 任务面（pending / running，还没有结果行）⇒ 同样 `unrecorded`：这条 run
//     还没记过顺序，读成 registered 就是把「没记」洗成「记了」。
//
// 破坏验证的着力点：
//   - 把 `mapToJobRecord` 的空值回落改成 `risk.GateOrderVersion` ⇒ 第 2 条红；
//   - 把写入口的 `persistence.CurrentGateOrderIdentity()` 换成空身份 ⇒ 第 1 条红
//     （写入口自己会拒，见 pkg/storage 的 `TestSaveBacktestResultRequiresGateOrder`）。

import (
	"net/http"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	"tellurion/pkg/persistence"
	"tellurion/pkg/risk"
)

// 腿 1：同步车道写进来的结果行，读面必须给出与 risk 同源的顺序身份。
func TestGateOrderPersistence_SyncLaneReadsBackIdentity(t *testing.T) {
	r, _, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake",`+
			lockReadPath+`}`)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	require.Equal(t, 1, fake.callCount())

	got := getJobRead(t, r, "bt-fake")
	assert.Equal(t, persistence.GateOrderRegistered, got["gate_order_status"],
		"刚写进去的结果行必须读成 registered")
	assert.Equal(t, risk.GateOrderVersion, got["gate_order_version"],
		"顺序版本必须是 risk 的唯一来源，不能是 core 自编的标签")
	assert.Equal(t, risk.GateOrderHash(), got["gate_order_hash"],
		"顺序摘要必须是 risk 的唯一来源")
}

// 腿 2：存量行 —— 没有门序字段的结果面只能读成「未登记」。
//
// 这条是本单最容易走偏的地方：把「没记」回落成「当前版本」，会让一条从没被
// 校验过顺序的 run 看起来像「按当前顺序算的」，于是重算守卫再也拦不住它。
func TestGateOrderPersistence_LegacyRowIsUnrecorded(t *testing.T) {
	store := newMemJobStore()
	store.put("legacy-order", map[string]any{
		"id":                         "legacy-order",
		"strategy_id":                "momentum",
		"universe":                   "600000.SH",
		"start_date":                 "2024-01-02",
		"end_date":                   "2024-02-02",
		"status":                     "completed",
		"result_status":              "completed",
		"locked_params_verification": persistence.LockedParamsVerified,
		// 注意：没有 gate_order_version / gate_order_hash —— 模拟 Migration 077 之前的结果行。
	})
	svc := backtest.NewJobService(store, zerolog.Nop())

	got, err := svc.GetJob(t.Context(), "legacy-order")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, persistence.GateOrderUnrecorded, got.GateOrderStatus,
		"没有门序字段的存量行只能读成 unrecorded")
	assert.Empty(t, got.GateOrderVersion,
		"版本必须原样为空；回落成 %q 等于替存量行编造顺序身份", risk.GateOrderVersion)
	assert.Empty(t, got.GateOrderHash)
}

// 腿 3：任务面（pending / running）还没有结果行 —— 顺序身份是「未登记」。
//
// 任务面只装异步车道的 run，它没有结果行，也就没有任何顺序身份可读：读成
// registered 等于把「还没跑完」洗成「已记下用的哪一版顺序」。
func TestGateOrderPersistence_TaskFaceIsUnrecorded(t *testing.T) {
	store := newMemJobStore()
	store.put("job-pending", map[string]any{
		"id":                         "job-pending",
		"strategy_id":                "momentum",
		"universe":                   "600000.SH",
		"start_date":                 "2024-01-02",
		"end_date":                   "2024-02-02",
		"status":                     "pending",
		"locked_params_verification": persistence.LockedParamsUnverifiable,
		// 注意：没有 gate_order_version / gate_order_hash —— 任务面没有结果行。
	})
	svc := backtest.NewJobService(store, zerolog.Nop())

	got, err := svc.GetJob(t.Context(), "job-pending")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, persistence.GateOrderUnrecorded, got.GateOrderStatus,
		"还没跑完的 run 没有顺序身份可读，只能是 unrecorded")
}
