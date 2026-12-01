package main

// V-40 · `CORE-V2-V40-LOCKED-PARAMS-RECORD`（按 (b) 收口）的判据：
// **两条车道的锁定校验结论必须可读、且必须各说各的**。
//
// 背景（裁决原文）：异步回测车道的执行在 worker 进程，创建期比对过的锁定值
// 到不了那里 ⇒ 这条 run 只能记 `unverifiable`。如果两路都报 `verified`，就是
// 把「缺了」写成「有」——那正是这一轮一直在杀的失败模式。
//
// 四条腿：
//  1. 同步 / 技能车道（core 的同一条同步入口）⇒ 结果面 `verified`，读面可读；
//  2. 异步创建回执 ⇒ 提交当时就标 `unverifiable`（不必等跑完）；
//  3. 任务面（pending / running，只可能是异步车道）⇒ `unverifiable`；
//  4. 存量行（本列引入之前落库）⇒ `unrecorded`，**不得**回落成 `verified`。
//
// 破坏验证的着力点（见 reports/v2/E-V40-1/mutation.log）：
//   - 把 `asyncSubmitAccepted.LockedParamsVerification` 摘掉 / 改成 verified
//     ⇒ 第 2 条红；
//   - 把 `jobMapFromTaskState` 的标注改成 verified ⇒ 第 3 条红；
//   - 把 `mapToJobRecord` 的空值回落改成 verified ⇒ 第 4 条红；
//   - 让 worker 侧写 `verified`（`executor.go` 传错常量）⇒
//     `TestLockedParamsVerification_WorkerWriteIsUnverifiable` 红。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/internal/orchestrationworker"
	"tellurion/pkg/backtest"
	"tellurion/pkg/persistence"
)

// getJobRead 打 GET /api/backtest/:id 并解出读面 JSON。
func getJobRead(t *testing.T, r *gin.Engine, id string) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/backtest/"+id, nil)
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, "读面必须 200, body=%s", w.Body.String())
	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), "读面必须是 JSON: %s", w.Body.String())
	return got
}

// 腿 1：同步 / 技能车道 —— 入口闸门与执行在同一请求里，结论是 verified。
func TestLockedParamsVerification_SyncLaneIsVerified(t *testing.T) {
	r, _, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake",`+
			lockReadPath+`}`)
	require.Equal(t, http.StatusOK, w.Code, "锁定一致必须放行, body=%s", w.Body.String())
	require.Equal(t, 1, fake.callCount())

	got := getJobRead(t, r, "bt-fake")
	assert.Equal(t, persistence.LockedParamsVerified, got["locked_params_verification"],
		"同步 / 技能车道必须标 verified（锁定值与实际参数在同一请求内逐键比过）")
}

// 腿 2：异步创建回执 —— 提交当时就写明这条 run 的锁定参数不可在执行期复验。
func TestLockedParamsVerification_AsyncAcceptIsUnverifiable(t *testing.T) {
	var submits atomic.Int32
	r := newAsyncLockRouter(t, &submits)

	w := postBacktestKernel(t, r, asyncLockBody+`,`+lockReadPath+`}`)
	require.Equal(t, http.StatusAccepted, w.Code, "锁定一致必须受理, body=%s", w.Body.String())
	require.Equal(t, int32(1), submits.Load())

	var accepted map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
	assert.Equal(t, persistence.LockedParamsUnverifiable, accepted["locked_params_verification"],
		"异步车道（执行在 worker 进程）必须在回执里就标 unverifiable，不能等跑完才说")
}

// 腿 3：任务面读 —— pending / running 只可能是异步车道，同样不可声称已验证。
func TestLockedParamsVerification_TaskFaceIsUnverifiable(t *testing.T) {
	pending := jobMapFromTaskState(orchestrationworker.JobState{JobID: "job-1", Status: "pending"})
	assert.Equal(t, persistence.LockedParamsUnverifiable, pending["locked_params_verification"])

	running := jobMapFromTaskView(orchestrationworker.JobView{JobID: "job-1", Status: "running"})
	assert.Equal(t, persistence.LockedParamsUnverifiable, running["locked_params_verification"])
}

// 腿 4：存量行 —— 本列引入之前落库的 run 是「没记」，不是「已验证」。
//
// 破坏腿：把 mapToJobRecord 的空值回落改成 verified ⇒ 本用例红（那会给一条
// 从没被标注过的 run 编造结论）。
func TestLockedParamsVerification_LegacyRowIsUnrecorded(t *testing.T) {
	store := newMemJobStore()
	store.put("legacy-1", map[string]any{
		"id":            "legacy-1",
		"strategy_id":   "momentum",
		"universe":      "600000.SH",
		"start_date":    "2024-01-02",
		"end_date":      "2024-02-02",
		"status":        "completed",
		"result_status": "completed",
		// 注意：没有 locked_params_verification —— 模拟本列之前的结果面。
	})
	svc := backtest.NewJobService(store, zerolog.Nop())

	got, err := svc.GetJob(t.Context(), "legacy-1")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, persistence.LockedParamsUnrecorded, got.LockedParamsVerification,
		"没有标注的存量行只能读成 unrecorded；回落成 verified 等于替它编造结论")
}
