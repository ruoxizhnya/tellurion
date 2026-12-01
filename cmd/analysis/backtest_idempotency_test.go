package main

// CORE-V2-V40-BACKTEST-IDEMPOTENCY 的判据。
//
// 四条不变量各自独立断言，**不得合并**：
//  1. 同键 + 同口径 ⇒ 同一个 run、执行计数 1、落库 1 次，且响应**可识别为重放**；
//  2. 同键 + 不同口径 ⇒ 409 `idempotency_conflict`，报文点名差异项；
//  3. 不带键 ⇒ 行为与今天一致（每次都真跑，无重放标记）；
//  4. 并发同键 ⇒ 被判成同一次（仍然只跑一次）。
//
// 另外两条是「跨进程」那一层的证据：异步腿转给编排的键必须稳定且带命名空间，
// 编排侧的重放/冲突必须原样映射回来。
//
// 破坏验证的着力点：把 `idemStore.run` 换成直接执行（或把 key 归一化成空），
// 腿 1/4 与异步的「只提交一次」立刻复红；把 fingerprint 里的 locked_params
// 去掉，`TestIdempotency_LockedParamsChangeTheCaliber` 复红。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/internal/orchestrationworker"
	"tellurion/pkg/backtest"
)

// idemCountingRunner 每次执行返回**一个新的 run_id**。
// 这样「两次响应拿到同一个 id」才是有效证据；固定 id 的替身证明不了任何事。
type idemCountingRunner struct {
	mu    sync.Mutex
	calls int
}

func (r *idemCountingRunner) RunBacktest(_ context.Context, _ contracts.BacktestRequest) (*contracts.BacktestResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return &contracts.BacktestResponse{
		ID:       fmt.Sprintf("bt-idem-%d", r.calls),
		Status:   contracts.StatusCompleted,
		Strategy: "idem",
	}, nil
}

func (r *idemCountingRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// newIdemSyncRouter 装配同步腿：go 内核用真引擎（决定锁定闸门的生效口径），
// `idem` 内核用计次替身（决定 run_id 与执行次数）。
func newIdemSyncRouter(t *testing.T) (*gin.Engine, *memJobStore, *idemCountingRunner) {
	t.Helper()
	eng := newReadPathEngine(t)
	store := newMemJobStore()
	runner := &idemCountingRunner{}
	reg := contracts.NewEngineRegistry()
	reg.Register(contracts.DefaultKernel, eng)
	reg.Register("idem", runner)
	jobSvc := backtest.NewJobService(store, zerolog.Nop(),
		backtest.WithResultFace(memResultFace{store: store}))
	r := gin.New()
	registerBacktestRoutes(r, eng, reg, jobSvc, nil, nil, nil, zerolog.Nop(), nil)
	return r, store, runner
}

// postBacktestWithKey 发一条带（可选的）幂等键的请求。
func postBacktestWithKey(t *testing.T, r *gin.Engine, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/backtest", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set(idempotencyKeyHeader, key)
	}
	r.ServeHTTP(w, req)
	return w
}

// idemSyncBody：同步信封 + 与真引擎生效口径一致的锁定块。
const idemSyncBody = `{"strategy":"momentum","stock_pool":["600000.SH"],` +
	`"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"idem",` + lockReadPath + `}`

// 同一条请求只改结束日期 —— 用来证明「换了口径」。
const idemSyncBodyShifted = `{"strategy":"momentum","stock_pool":["600000.SH"],` +
	`"start_date":"2024-01-02","end_date":"2024-03-02","initial_capital":1000000,"kernel":"idem",` + lockReadPath + `}`

func decodeResponse(t *testing.T, body []byte) contracts.BacktestResponse {
	t.Helper()
	var resp contracts.BacktestResponse
	require.NoError(t, json.Unmarshal(body, &resp), "响应必须是 JSON: %s", string(body))
	return resp
}

// 腿 1：同键 + 同口径 ⇒ 同一个 run，只跑一次、只落一次库，且第二次可识别为重放。
func TestIdempotency_SyncReplayReturnsTheSameRun(t *testing.T) {
	r, store, runner := newIdemSyncRouter(t)

	first := postBacktestWithKey(t, r, idemSyncBody, "sync-key-replay")
	require.Equal(t, http.StatusOK, first.Code, "首次必须 200, body=%s", first.Body.String())
	assert.Empty(t, first.Header().Get(idempotencyReplayHeader), "首次不是重放，不许打重放标记")
	require.Equal(t, 1, runner.callCount())
	require.Equal(t, 1, store.count(), "首次必须落库")
	firstRun := decodeResponse(t, first.Body.Bytes())
	require.Equal(t, "bt-idem-1", firstRun.ID)

	second := postBacktestWithKey(t, r, idemSyncBody, "sync-key-replay")
	require.Equal(t, http.StatusOK, second.Code, "重放必须 200, body=%s", second.Body.String())
	assert.Equal(t, "true", second.Header().Get(idempotencyReplayHeader),
		"重放必须可识别（调用方要能分出「新跑」与「上次结论」）")
	secondRun := decodeResponse(t, second.Body.Bytes())

	assert.Equal(t, firstRun.ID, secondRun.ID, "同键同口径必须返回同一个 run")
	assert.Equal(t, 1, runner.callCount(), "重复提交不得再执行一次")
	assert.Equal(t, 1, store.count(), "重复提交不得再落一次库")
	assert.Equal(t, first.Body.String(), second.Body.String(), "重放的结论必须与首次逐字节相同")
}

// 腿 2：同键 + 不同口径 ⇒ 409 并点名差异，不许当成同一次、也不许偷偷跑第二次。
func TestIdempotency_SyncDifferentCaliberConflicts(t *testing.T) {
	r, store, runner := newIdemSyncRouter(t)

	first := postBacktestWithKey(t, r, idemSyncBody, "sync-key-conflict")
	require.Equal(t, http.StatusOK, first.Code, "首次必须 200, body=%s", first.Body.String())
	require.Equal(t, 1, runner.callCount())

	second := postBacktestWithKey(t, r, idemSyncBodyShifted, "sync-key-conflict")
	require.Equal(t, http.StatusConflict, second.Code, "同键改口径必须 409, body=%s", second.Body.String())
	assert.Equal(t, idempotencyConflictCode, lockCodeOf(t, second.Body.Bytes()))
	body := second.Body.String()
	assert.Contains(t, body, "request.end_date", "报文必须点名被改的键")
	assert.Contains(t, body, "2024-02-02", "报文必须给出原口径的值")
	assert.Contains(t, body, "2024-03-02", "报文必须给出这次的值")
	assert.Equal(t, 1, runner.callCount(), "冲突的请求不得执行")
	assert.Equal(t, 1, store.count(), "冲突的请求不得留下第二份产物")
}

// 腿 2 的补充：`locked_params` 必须参与口径指纹。
//
// 走不通 HTTP：锁定闸门在幂等层之前，任何与生效口径不同的锁定值都会先被 400
// 打回（闸门是第一条防线）。因此这一条在口径层证：同一份请求、只改锁定块，
// 指纹必须不同 —— 否则将来真出现第二个合法口径时会被静默合并成同一次。
func TestIdempotency_LockedParamsChangeTheCaliber(t *testing.T) {
	var req contracts.BacktestRequest
	require.NoError(t, json.Unmarshal([]byte(idemSyncBody), &req))

	nextOpen, err := caliberOf(backtestModeSync, req, json.RawMessage(
		`{"fill_timing":"next_open","slippage_rate":0.001,"commission_rate":0.0003}`))
	require.NoError(t, err)
	sameClose, err := caliberOf(backtestModeSync, req, json.RawMessage(
		`{"fill_timing":"same_close","slippage_rate":0.001,"commission_rate":0.0003}`))
	require.NoError(t, err)

	assert.Equal(t, nextOpen["request.strategy"], sameClose["request.strategy"], "除锁定块外完全同口径")
	assert.NotEqual(t, nextOpen["locked_params"], sameClose["locked_params"])
	assert.NotEqual(t, fingerprintOf(nextOpen), fingerprintOf(sameClose),
		"锁定值不同必须是不同口径（否则会被静默当成同一次提交）")
}

// 腿 3：不带键 ⇒ 行为与今天一致（每次都真跑、无重放标记）。
func TestIdempotency_WithoutAKeyRunsEveryTime(t *testing.T) {
	r, store, runner := newIdemSyncRouter(t)

	first := postBacktestWithKey(t, r, idemSyncBody, "")
	second := postBacktestWithKey(t, r, idemSyncBody, "")

	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	assert.Empty(t, first.Header().Get(idempotencyReplayHeader))
	assert.Empty(t, second.Header().Get(idempotencyReplayHeader), "没带键就没有重放这回事")
	assert.Equal(t, 2, runner.callCount(), "不带键 = 存量行为：每次都跑")
	assert.Equal(t, 2, store.count())
	assert.NotEqual(t, decodeResponse(t, first.Body.Bytes()).ID, decodeResponse(t, second.Body.Bytes()).ID)
}

// 键本身的形状：超长直接 400，且不进入执行、不改写键。
func TestIdempotency_OverlongKeyIsRejected(t *testing.T) {
	r, store, runner := newIdemSyncRouter(t)

	w := postBacktestWithKey(t, r, idemSyncBody, strings.Repeat("k", maxIdempotencyKeyLen+1))

	require.Equal(t, http.StatusBadRequest, w.Code, "超长键必须 400, body=%s", w.Body.String())
	assert.Equal(t, invalidIdempotencyKeyCode, lockCodeOf(t, w.Body.Bytes()))
	assert.Equal(t, 0, runner.callCount())
	assert.Equal(t, 0, store.count())
}

// 腿 4：并发同键 ⇒ 被判成同一次（只跑一次，所有响应同一个 run）。
//
// 这是「内存表 + 每键一条在飞记录」的实现能被接受的全部理由：没有这条，
// 只是把「重试重复建 run」换成「并发重复建 run」。
func TestIdempotency_ConcurrentSameKeyRunsOnce(t *testing.T) {
	r, store, runner := newIdemSyncRouter(t)

	const callers = 8
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, callers)
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func(i int) {
			defer wg.Done()
			results[i] = postBacktestWithKey(t, r, idemSyncBody, "sync-key-concurrent")
		}(i)
	}
	wg.Wait()

	ids := make([]string, 0, callers)
	for _, w := range results {
		require.Equal(t, http.StatusOK, w.Code, "并发同键都必须拿到结论, body=%s", w.Body.String())
		ids = append(ids, decodeResponse(t, w.Body.Bytes()).ID)
	}
	for _, id := range ids {
		assert.Equal(t, ids[0], id, "并发同键必须收敛到同一个 run")
	}
	assert.Equal(t, 1, runner.callCount(), "并发同键只允许执行一次")
	assert.Equal(t, 1, store.count(), "并发同键只允许落一次库")
}

// 过期：TTL 之后同键被当成新提交（内存实现的能力边界，不是漏洞 —— 但要被钉住，
// 免得有人以为内存表能记住一辈子）。
func TestIdempotency_EntryExpiresAfterTTL(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store := newIdempotencyStore(time.Hour, func() time.Time { return now })
	caliber := map[string]string{"mode": "sync", "request.strategy": `"m"`}

	entry, owner, conflict := store.claim("k1", "sync", caliber)
	require.Nil(t, conflict)
	require.True(t, owner)
	store.complete(entry, &idempotencyOutcome{status: http.StatusOK, runID: "run-1", render: func(bool) []byte { return nil }})

	_, ownerAgain, conflictAgain := store.claim("k1", "sync", caliber)
	require.Nil(t, conflictAgain)
	assert.False(t, ownerAgain, "TTL 内必须命中既有结论")

	now = now.Add(2 * time.Hour)
	_, ownerAfterTTL, conflictAfterTTL := store.claim("k1", "sync", caliber)
	require.Nil(t, conflictAfterTTL)
	assert.True(t, ownerAfterTTL, "超过 TTL 后必须重新执行（边界如实暴露，不假装记得）")
}

// ─── 异步腿 ────────────────────────────────────────────────────────────

// fakeOrchestration 记录每次提交的幂等键与次数，并可按需返回冲突/重放。
type fakeOrchestration struct {
	mu      sync.Mutex
	submits int
	keys    []string
	// respond 非空时用它回包（模拟编排侧的重放 / 冲突）。
	respond func(attempt int) (status int, body string)
}

func (f *fakeOrchestration) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var payload struct {
			IdempotencyKey string `json:"idempotency_key"`
		}
		_ = json.Unmarshal(raw, &payload)

		f.mu.Lock()
		f.submits++
		attempt := f.submits
		f.keys = append(f.keys, payload.IdempotencyKey)
		respond := f.respond
		f.mu.Unlock()

		if respond != nil {
			status, body := respond(attempt)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"job_id":"job-1","status":"pending","result_status":null,"idempotent_replay":false}`)
	}
}

func (f *fakeOrchestration) snapshot() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.submits, append([]string(nil), f.keys...)
}

func newIdemAsyncRouter(t *testing.T, orch *fakeOrchestration) *gin.Engine {
	t.Helper()
	srv := httptest.NewServer(orch.handler())
	t.Cleanup(srv.Close)

	eng := newReadPathEngine(t)
	reg := contracts.NewEngineRegistry()
	reg.Register(contracts.DefaultKernel, eng)
	r := gin.New()
	registerBacktestRoutes(r, eng, reg, nil, nil,
		orchestrationworker.NewClient(srv.URL, srv.Client()), nil, zerolog.Nop(), nil)
	return r
}

const idemAsyncBody = `{"strategy_id":"momentum","universe":"600000.SH",` +
	`"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000`

const idemAsyncBodyShifted = `{"strategy_id":"momentum","universe":"600000.SH",` +
	`"start_date":"2024-01-02","end_date":"2024-03-02","initial_capital":1000000`

func decodeAsyncAccepted(t *testing.T, body []byte) asyncSubmitAccepted {
	t.Helper()
	var accepted asyncSubmitAccepted
	require.NoError(t, json.Unmarshal(body, &accepted), "响应必须是 JSON: %s", string(body))
	return accepted
}

// 异步腿 1：同键 ⇒ 只提交一次，同一个 job_id，重放有标记；键带命名空间透传。
func TestIdempotency_AsyncReplaySubmitsOnce(t *testing.T) {
	orch := &fakeOrchestration{}
	r := newIdemAsyncRouter(t, orch)

	first := postBacktestWithKey(t, r, idemAsyncBody+`,`+lockReadPath+`}`, "async-key-replay")
	require.Equal(t, http.StatusAccepted, first.Code, "首次必须 202, body=%s", first.Body.String())
	assert.Empty(t, first.Header().Get(idempotencyReplayHeader))
	firstAccepted := decodeAsyncAccepted(t, first.Body.Bytes())
	assert.Equal(t, "job-1", firstAccepted.JobID)
	assert.False(t, firstAccepted.IdempotentReplay, "首次不是重放")

	second := postBacktestWithKey(t, r, idemAsyncBody+`,`+lockReadPath+`}`, "async-key-replay")
	require.Equal(t, http.StatusAccepted, second.Code, "重放必须 202, body=%s", second.Body.String())
	assert.Equal(t, "true", second.Header().Get(idempotencyReplayHeader))
	secondAccepted := decodeAsyncAccepted(t, second.Body.Bytes())
	assert.Equal(t, firstAccepted.JobID, secondAccepted.JobID, "同键必须返回同一个 job")
	assert.True(t, secondAccepted.IdempotentReplay, "重放必须在 body 上可识别")

	submits, keys := orch.snapshot()
	assert.Equal(t, 1, submits, "重复提交不得再提交编排一次")
	require.Len(t, keys, 1)
	assert.Equal(t, orchIdempotencyPrefix+"async-key-replay", keys[0],
		"转给编排的键必须稳定且带命名空间（跨重启/多副本的判重靠它）")
}

// 异步腿 2：同键改口径 ⇒ 409 并点名差异，且不再提交编排。
func TestIdempotency_AsyncDifferentCaliberConflicts(t *testing.T) {
	orch := &fakeOrchestration{}
	r := newIdemAsyncRouter(t, orch)

	first := postBacktestWithKey(t, r, idemAsyncBody+`,`+lockReadPath+`}`, "async-key-conflict")
	require.Equal(t, http.StatusAccepted, first.Code, first.Body.String())

	second := postBacktestWithKey(t, r, idemAsyncBodyShifted+`,`+lockReadPath+`}`, "async-key-conflict")
	require.Equal(t, http.StatusConflict, second.Code, "同键改口径必须 409, body=%s", second.Body.String())
	assert.Equal(t, idempotencyConflictCode, lockCodeOf(t, second.Body.Bytes()))
	assert.Contains(t, second.Body.String(), "request.end_date")

	submits, _ := orch.snapshot()
	assert.Equal(t, 1, submits, "冲突的请求不得再提交编排")
}

// 异步腿 3：编排侧自己判出是重放（换实例/重启后）⇒ core 照样如实透出，
// 不许把它当成一次新提交来报告。
func TestIdempotency_AsyncOrchestrationReplayIsSurfaced(t *testing.T) {
	orch := &fakeOrchestration{respond: func(int) (int, string) {
		return http.StatusOK, `{"job_id":"job-other-replica","status":"pending","result_status":null,"idempotent_replay":true}`
	}}
	r := newIdemAsyncRouter(t, orch)

	w := postBacktestWithKey(t, r, idemAsyncBody+`,`+lockReadPath+`}`, "async-key-orch-replay")
	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
	accepted := decodeAsyncAccepted(t, w.Body.Bytes())
	assert.Equal(t, "job-other-replica", accepted.JobID)
	assert.True(t, accepted.IdempotentReplay, "编排侧说是重放，core 不得改口说成新提交")
}

// 异步腿 4：编排侧以 `idempotency_conflict` 拒绝 ⇒ core 映射成 409，不再重试。
func TestIdempotency_AsyncOrchestrationConflictBecomes409(t *testing.T) {
	orch := &fakeOrchestration{respond: func(int) (int, string) {
		return http.StatusConflict, `{"error":"queue: idempotency conflict","code":"idempotency_conflict"}`
	}}
	r := newIdemAsyncRouter(t, orch)

	w := postBacktestWithKey(t, r, idemAsyncBody+`,`+lockReadPath+`}`, "async-key-orch-conflict")
	require.Equal(t, http.StatusConflict, w.Code, "编排侧冲突必须映射成 409, body=%s", w.Body.String())
	assert.Equal(t, idempotencyConflictCode, lockCodeOf(t, w.Body.Bytes()))
	assert.Contains(t, w.Body.String(), "async-key-orch-conflict")
}

// 异步腿 5：不带键 ⇒ 每次都提交，且每次用一个新的键（今天的 uuid 行为不变）。
func TestIdempotency_AsyncWithoutKeySubmitsEachTime(t *testing.T) {
	orch := &fakeOrchestration{}
	r := newIdemAsyncRouter(t, orch)

	for i := 0; i < 2; i++ {
		w := postBacktestWithKey(t, r, idemAsyncBody+`,`+lockReadPath+`}`, "")
		require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
		assert.Empty(t, w.Header().Get(idempotencyReplayHeader))
	}

	submits, keys := orch.snapshot()
	assert.Equal(t, 2, submits)
	require.Len(t, keys, 2)
	assert.NotEqual(t, keys[0], keys[1], "不带键时不得复用编排键")
	assert.False(t, strings.HasPrefix(keys[0], orchIdempotencyPrefix),
		"没带客户端的键时不加命名空间前缀（保持存量形状）")
}
