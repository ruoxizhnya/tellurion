package main

// V-27.P3 算法面端点的判据：按窗口计划签发 / 复判测试窗锁。
//
// 钉四件事：
//  1. 签发出的折**真的留了隔离带**（gap 个交易日），不是「首尾相接」；
//  2. 签发结果与直调 `walkforward.LockTestWindows` 逐字节一致 —— 端点不得自带
//     第二份切窗实现（那正是「切窗的人自己给自己开证明」的形状）；
//  3. 复判用重算比对：折被改、参数被改、隔离带被改一律 400（不是 oos_valid=false）；
//  4. 日历乱序 / 重复 / 形状不对 ⇒ 400（切窗按下标切片，不会自己发现乱序）。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/run"
	"tellurion/pkg/backtest/walkforward"
)

const windowLockPath = "/api/walkforward/window-lock"

func windowLockRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	calendar := func(_ context.Context, _, _ time.Time) ([]time.Time, error) { return nil, nil }
	wfEng := walkforward.NewWalkForwardEngine(
		func() (contracts.EngineRunner, error) { return &wfStubRunner{}, nil }, zerolog.Nop())
	r := gin.New()
	registerWalkForwardRoutes(r, wfEng, calendar, zerolog.Nop())
	return r
}

func windowLockPost(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, windowLockPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	windowLockRouter().ServeHTTP(w, req)
	return w
}

// windowLockDays 把 leakageTestDays 的日历转成 wire 形状（`YYYY-MM-DD`）。
func windowLockDays(n int) []string {
	days := leakageTestDays(n)
	out := make([]string, len(days))
	for i, d := range days {
		out[i] = d.Format(windowLockDateLayout)
	}
	return out
}

func windowLockGap() run.PurgeEmbargoSpec {
	return run.PurgeEmbargoSpec{PurgeDays: 5, EmbargoDays: 3}
}

func windowLockRequest(t *testing.T, days []string) run.WindowLockRequest {
	t.Helper()
	gap := windowLockGap()
	return run.WindowLockRequest{
		TradingDays:       days,
		WalkForwardParams: leakageTestParams(),
		PurgeEmbargo:      &gap,
	}
}

func windowLockBody(t *testing.T, req run.WindowLockRequest) string {
	t.Helper()
	raw, err := json.Marshal(req)
	require.NoError(t, err)
	return string(raw)
}

// TestWindowLock_IssuesLockWithRealGap 钉住「签发的折真的留了 gap」。
func TestWindowLock_IssuesLockWithRealGap(t *testing.T) {
	days := windowLockDays(200)
	w := windowLockPost(t, windowLockBody(t, windowLockRequest(t, days)))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp run.WindowLockResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, oosStatusLocked, resp.OOSStatus)
	assert.True(t, resp.OOSValid)
	assert.NotEmpty(t, resp.IssuedAt)
	require.NotEmpty(t, resp.TestWindowLock.Folds)
	assert.NotEmpty(t, resp.TestWindowLock.Digest)

	// 折边界必须与「同一份日历 + 同一参数 + 同一隔离带」直调算法逐字节一致：
	// 端点只是搬运，不得自带第二份切窗实现。
	parsed := make([]time.Time, len(days))
	for i, s := range days {
		d, err := time.Parse(windowLockDateLayout, s)
		require.NoError(t, err)
		parsed[i] = d
	}
	want, err := walkforward.LockTestWindows(parsed, leakageTestParams(), leakageTestGap())
	require.NoError(t, err)
	assert.Equal(t, want.Digest, resp.TestWindowLock.Digest)
	require.Len(t, resp.TestWindowLock.Folds, len(want.Folds))

	// gap 的算术判据：test_start 与 train_end 之间正好空出 8 个交易日（5+3）。
	idx := make(map[string]int, len(days))
	for i, s := range days {
		idx[s] = i
	}
	first := resp.TestWindowLock.Folds[0]
	gapDays := idx[first.TestStart] - idx[first.TrainEnd] - 1
	assert.Equal(t, windowLockGap().Gap(), gapDays,
		"train_end=%s test_start=%s 之间实际空出 %d 个交易日", first.TrainEnd, first.TestStart, gapDays)
}

// TestWindowLock_RejudgeAcceptsSamePlan 钉住幂等：同一计划复判通过，digest 不变。
func TestWindowLock_RejudgeAcceptsSamePlan(t *testing.T) {
	days := windowLockDays(200)
	req := windowLockRequest(t, days)
	first := windowLockPost(t, windowLockBody(t, req))
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())

	var issued run.WindowLockResponse
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &issued))

	req.TestWindowLock = &issued.TestWindowLock
	second := windowLockPost(t, windowLockBody(t, req))
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())

	var again run.WindowLockResponse
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &again))
	assert.Equal(t, issued.TestWindowLock.Digest, again.TestWindowLock.Digest)
	assert.Equal(t, oosStatusLocked, again.OOSStatus)
}

// TestWindowLock_RejudgeRejectsTampering 钉住复判的三条拒绝：折、参数、隔离带。
func TestWindowLock_RejudgeRejectsTampering(t *testing.T) {
	days := windowLockDays(200)
	base := windowLockRequest(t, days)
	first := windowLockPost(t, windowLockBody(t, base))
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	var issued run.WindowLockResponse
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &issued))

	tamperFold := issued.TestWindowLock
	tamperFold.Folds[0].TestStart = days[len(days)-1]

	tamperParams := issued.TestWindowLock
	tamperParams.Params.TestDays = 30

	tamperGap := issued.TestWindowLock
	tamperGap.Gap = run.PurgeEmbargoSpec{PurgeDays: 1, EmbargoDays: 1}

	for name, lock := range map[string]run.OOSLock{
		"折被改":   tamperFold,
		"参数被改":  tamperParams,
		"隔离带被改": tamperGap,
	} {
		t.Run(name, func(t *testing.T) {
			req := windowLockRequest(t, days)
			lockCopy := lock
			req.TestWindowLock = &lockCopy
			w := windowLockPost(t, windowLockBody(t, req))
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "window lock rejected")
		})
	}
}

// TestWindowLock_RejectsBadPayload 钉住必填与日历形状。
func TestWindowLock_RejectsBadPayload(t *testing.T) {
	days := windowLockDays(200)

	noGap := windowLockRequest(t, days)
	noGap.PurgeEmbargo = nil

	zeroGap := windowLockRequest(t, days)
	zeroGap.PurgeEmbargo = &run.PurgeEmbargoSpec{}

	noDays := windowLockRequest(t, nil)

	unsorted := windowLockDays(200)
	unsorted[3], unsorted[4] = unsorted[4], unsorted[3]

	dup := windowLockDays(200)
	dup[4] = dup[3]

	badShape := windowLockDays(200)
	badShape[0] = "2020/01/01"

	short := windowLockDays(70) // train 60 + gap 8 + test 20 = 88 > 70
	tooShort := windowLockRequest(t, short)

	tests := map[string]run.WindowLockRequest{
		"缺隔离带":     noGap,
		"隔离带两项皆 0": zeroGap,
		"日历为空":     noDays,
		"日历乱序":     windowLockRequest(t, unsorted),
		"日历重复":     windowLockRequest(t, dup),
		"日期形状不对":   windowLockRequest(t, badShape),
		"日历太短":     tooShort,
	}
	for name, req := range tests {
		t.Run(name, func(t *testing.T) {
			w := windowLockPost(t, windowLockBody(t, req))
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		})
	}

	// 显式 0 的窗口参数同样是 400（AD-5：nil 才是「未提供」）。
	explicitZero := windowLockRequest(t, days)
	zero := 0
	explicitZero.WalkForwardParams = domain.WalkForwardParams{TrainDays: &zero}
	w := windowLockPost(t, windowLockBody(t, explicitZero))
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
}
