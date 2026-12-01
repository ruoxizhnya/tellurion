package main

// E-V40-1（`I-V40.P2` 的判据）：回测入口的参数锁定闸门。
//
// 三条断言各自对应一条独立的不变量，**不得合并**：
//   - 没锁定 ⇒ 拒跑（不产出任何产物，`params_unlocked`）；
//   - 锁定但改过 ⇒ 检出并拒绝（点名键 / 锁定值 / 实际值，`locked_params_drift`）；
//   - 锁定块本身不合规 ⇒ 拒绝而不是忽略（`locked_params_invalid`）。
//
// 破坏验证的着力点：把 `handlers_backtest.go` 里两处 `enforceLockedParams`
// 调用删掉，前两条用例立刻复红（请求变 200/202 且落库）；把比对改成读
// `config.SlippageRate`，`TestLockedParams_ConfiguredRateIsNotEffectiveRate`
// 复红（它证明闸门比的是**实际运行参数**，不是配置旋钮）。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/internal/orchestrationworker"
)

// 两个夹具口径：锁定值必须与**引擎实际生效的口径**逐位相等。
//
// lockReadPath 对应 newReadPathEngine(t)（`NewEngineWithOptions(Config{})`）：
// 滑点 = 0.001（`fees.FixedSlippageRate`，也是引擎的默认值 —— 单一口径，
// 见 pkg/backtest/constants.go 的 V-40 注释）；佣金 = 0.0003
// （`DefaultCommissionRate`）。写死在这里是为了让「实际运行参数」这个语义
// 一眼可见，而不是引用常量后失去对照。
//
// lockZeroEngine 对应 `&backtest.Engine{}`（只走错误映射/路由腿的零值引擎）：
// 没有装配执行桥，口径是 0/0。
const (
	lockReadPath = `"locked_params":{"fill_timing":"next_open","slippage_rate":0.001,"commission_rate":0.0003}`
	// lockReadPathSameClose 用于显式钉收盘成交的请求（nautilus 只实现收盘成交）。
	lockReadPathSameClose = `"locked_params":{"fill_timing":"same_close","slippage_rate":0.001,"commission_rate":0.0003}`
	lockZeroEngine        = `"locked_params":{"fill_timing":"next_open","slippage_rate":0,"commission_rate":0}`
)

// lockCodeOf 从错误响应体里取 code（body 形状见 kit httpserver.writeError）。
func lockCodeOf(t *testing.T, body []byte) string {
	t.Helper()
	var got struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(body, &got), "错误响应必须是 JSON: %s", string(body))
	return got.Code
}

// 腿 1：没有锁定参数的运行**不得**被当作可复现结果 —— 拒跑、零产物。
func TestLockedParams_MissingBlockRefusesRun(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake"}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "缺锁定必须 400, body=%s", w.Body.String())
	assert.Equal(t, codeParamsUnlocked, lockCodeOf(t, w.Body.Bytes()))
	assert.Contains(t, w.Body.String(), "locked_params", "错误必须点名缺的字段")
	assert.Equal(t, 0, fake.callCount(), "未锁定的请求不得进入任何内核")
	assert.Equal(t, 0, store.count(), "未锁定的请求不得留下任何产物")
}

// 腿 2：锁定值与请求声明的实际参数不一致 ⇒ 「锁定但改过」，拒绝并点名三件事。
func TestLockedParams_OverrideIsDetectedNotIgnored(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)

	// 锁定 next_open，请求却要 same_close。
	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,`+
			`"kernel":"fake","fill_timing":"same_close",`+lockReadPath+`}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "覆盖锁定必须 400, body=%s", w.Body.String())
	assert.Equal(t, codeLockedParamsDrift, lockCodeOf(t, w.Body.Bytes()))
	body := w.Body.String()
	assert.Contains(t, body, "fill_timing", "错误必须点名被改的键")
	assert.Contains(t, body, "same_close", "错误必须给出这次 run 实际会用的值")
	assert.Contains(t, body, "next_open", "错误必须给出声明锁定的值")
	assert.Equal(t, 0, fake.callCount(), "被拒的请求不得执行")
	assert.Equal(t, 0, store.count(), "被拒的请求不得留下产物")
}

// 腿 3：锁定值必须等于**这次 run 的生效值**，不是「某个常见/历史默认值」。
//
// 0.0001 是 contracts 里模拟盘的建议默认（`fees.DefaultSlippageRate`），不是
// 引擎的生效口径（0.001）；拿它当锁定值必须被拒，否则一份「按老默认写的
// 锁定」会安静地放过一次 10 倍的滑点差。若闸门改成「拿锁定值反填运行参数」
// 或「配置值即口径」，这条腿会变绿 —— 那正是「声明与执行不一致」的失败模式。
func TestLockedParams_NonEffectiveRateIsRejected(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake",`+
			`"locked_params":{"fill_timing":"next_open","slippage_rate":0.0001,"commission_rate":0.0003}}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "非生效值必须拒, body=%s", w.Body.String())
	assert.Equal(t, codeLockedParamsDrift, lockCodeOf(t, w.Body.Bytes()))
	assert.Contains(t, w.Body.String(), "slippage_rate")
	assert.Contains(t, w.Body.String(), "0.0001", "错误必须给出锁定值")
	assert.Contains(t, w.Body.String(), "0.001", "错误必须给出这次 run 的生效滑点")
	assert.Equal(t, 0, fake.callCount())
	assert.Equal(t, 0, store.count())
}

// 腿 4：声明与执行参数一致 ⇒ 放行且只跑一次（闸门不是「一律拒绝」）。
func TestLockedParams_MatchingLockRuns(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake",`+
			lockReadPath+`}`)

	require.Equal(t, http.StatusOK, w.Code, "锁定一致必须放行, body=%s", w.Body.String())
	assert.Equal(t, 1, fake.callCount(), "放行的请求必须恰好执行一次")
	assert.Equal(t, 1, store.count(), "放行的请求必须落库（结果面是唯一真相）")
}

// 腿 5：未知键拒绝而非忽略（与 engine_params 同一条 fail-closed 纪律）。
func TestLockedParams_UnknownKeyRefused(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake",`+
			`"locked_params":{"fill_timing":"next_open","slippage_rate":0.001,"commission_rate":0.0003,"slippage":0.001}}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "未知键必须 400, body=%s", w.Body.String())
	assert.Equal(t, codeLockedParamsInvalid, lockCodeOf(t, w.Body.Bytes()))
	assert.Contains(t, w.Body.String(), "slippage", "错误必须点名未知键")
	assert.Equal(t, 0, fake.callCount())
	assert.Equal(t, 0, store.count())
}

// 腿 6：缺项（只锁了一部分）同样拒绝 —— 半套锁定等于没锁。
func TestLockedParams_PartialBlockRefused(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake",`+
			`"locked_params":{"fill_timing":"next_open"}}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "半套锁定必须 400, body=%s", w.Body.String())
	assert.Equal(t, codeLockedParamsInvalid, lockCodeOf(t, w.Body.Bytes()))
	assert.Contains(t, w.Body.String(), "slippage_rate", "错误必须点名缺的键")
	assert.Contains(t, w.Body.String(), "commission_rate", "错误必须点名缺的键")
	assert.Equal(t, 0, fake.callCount())
	assert.Equal(t, 0, store.count())
}

// 腿 7：空锁定块 = 什么都没锁，与「没有锁定参数」同一条语义（拒绝）。
func TestLockedParams_EmptyBlockRefused(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake",`+
			`"locked_params":{}}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "空锁定块必须 400, body=%s", w.Body.String())
	assert.Equal(t, codeLockedParamsInvalid, lockCodeOf(t, w.Body.Bytes()))
	assert.Equal(t, 0, fake.callCount())
	assert.Equal(t, 0, store.count())
}

// 腿 8：锁定里的成交口径必须是已知口径（拼错的锁定值不许进比对）。
func TestLockedParams_UnknownFillTimingRefused(t *testing.T) {
	r, _, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r,
		`{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake",`+
			`"locked_params":{"fill_timing":"close","slippage_rate":0.001,"commission_rate":0.0003}}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "野口径必须 400, body=%s", w.Body.String())
	assert.Equal(t, codeLockedParamsInvalid, lockCodeOf(t, w.Body.Bytes()))
	assert.Contains(t, w.Body.String(), "not a known caliber")
	assert.Equal(t, 0, fake.callCount())
}

// ─── 异步腿：闸门必须在**提交编排之前** ────────────────────────────────

// newAsyncLockRouter 装配「真引擎口径 + 任务面客户端」，编排侧用计次服务替身：
// 被闸门拒绝的请求必须让编排侧一次都没被调用（而不是「先提交再撤回」）。
func newAsyncLockRouter(t *testing.T, submits *atomic.Int32) *gin.Engine {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		submits.Add(1)
		_, _ = io.WriteString(w, `{"job_id":"job-lock","status":"pending","idempotent_replay":false}`)
	}))
	t.Cleanup(srv.Close)

	eng := newReadPathEngine(t)
	reg := contracts.NewEngineRegistry()
	reg.Register(contracts.DefaultKernel, eng)
	r := gin.New()
	registerBacktestRoutes(r, eng, reg, nil, nil,
		orchestrationworker.NewClient(srv.URL, srv.Client()), nil, zerolog.Nop(), nil)
	return r
}

const asyncLockBody = `{"strategy_id":"momentum","universe":"600000.SH","start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000`

func TestLockedParams_AsyncUnlockedIsRefusedBeforeSubmit(t *testing.T) {
	var submits atomic.Int32
	r := newAsyncLockRouter(t, &submits)

	w := postBacktestKernel(t, r, asyncLockBody+`}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "异步缺锁定必须 400, body=%s", w.Body.String())
	assert.Equal(t, codeParamsUnlocked, lockCodeOf(t, w.Body.Bytes()))
	assert.Equal(t, int32(0), submits.Load(), "被拒的请求不得提交到编排")
}

func TestLockedParams_AsyncDriftRefusedBeforeSubmit(t *testing.T) {
	var submits atomic.Int32
	r := newAsyncLockRouter(t, &submits)

	// 异步入口不接收 fill_timing，执行侧口径是默认值；锁定成 same_close
	// 就是「锁定但改过」。
	w := postBacktestKernel(t, r, asyncLockBody+
		`,"locked_params":{"fill_timing":"same_close","slippage_rate":0.001,"commission_rate":0.0003}}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "异步覆盖锁定必须 400, body=%s", w.Body.String())
	assert.Equal(t, codeLockedParamsDrift, lockCodeOf(t, w.Body.Bytes()))
	assert.Equal(t, int32(0), submits.Load(), "被拒的请求不得提交到编排")
}

func TestLockedParams_AsyncMatchingLockSubmits(t *testing.T) {
	var submits atomic.Int32
	r := newAsyncLockRouter(t, &submits)

	w := postBacktestKernel(t, r, asyncLockBody+`,`+lockReadPath+`}`)

	require.Equal(t, http.StatusAccepted, w.Code, "锁定一致必须提交, body=%s", w.Body.String())
	assert.Equal(t, int32(1), submits.Load(), "放行的请求必须提交一次")
}
