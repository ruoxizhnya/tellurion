package main

// model_test.go —— 日循环里模型路径的判据（V3 M4 T4，裁决 D-5）。
//
// 三条腿，都断言「不冒充」：
//   - 模型不可用 / 推理失败 ⇒ 回确定性基线，本日**照常推进**（v1 的日循环本来就是基线）；
//   - 回退策略要求拒绝 ⇒ 503 `paper_model_unavailable`，且**一行状态都没写**；
//   - 同日幂等不触发推理（幂等读回没有推进任何东西）。
//
// 另有一条「未接线」的对照：`Model == nil` 时行为与接线前逐字节一致。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	coremodel "tellurion/pkg/model"
	"tellurion/pkg/storage"
)

// fakeModelDecider 是推理端口的替身：记录入参并按用例给结论。
type fakeModelDecider struct {
	calls  int
	inputs []coremodel.Input
	out    coremodel.Decision
	err    error
}

func (f *fakeModelDecider) Decide(_ context.Context, in coremodel.Input) (coremodel.Decision, error) {
	f.calls++
	f.inputs = append(f.inputs, in)
	return f.out, f.err
}

// paperFallbackDecision 是一份「回退到基线」的合法结论（指纹可复算）。
func paperFallbackDecision() coremodel.Decision {
	return coremodel.Decision{
		Path:   coremodel.PathFallback,
		Cause:  coremodel.CauseModelUnavailable,
		Action: "baseline",
		Output: coremodel.Output{Scores: map[string]float64{"000858.SZ": 1, "600519.SH": 1}},
		Reason: "模型族未接",
	}
}

// modelTestDeps 是首推当天可推进的一组依赖（bar 全可得）。
func modelTestDeps(t *testing.T, decider ModelDecider) (*RunnerDeps, *fakeEquity) {
	t.Helper()
	equity := newFakeEquity()
	deps := &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   equity,
		Bars: &fakeBars{closes: map[string]map[string]float64{
			"600519.SH": {"2026-06-01": 10.0},
			"000858.SZ": {"2026-06-01": 5.0},
		}},
		Model:  decider,
		Logger: zerolog.Nop(),
	}
	return deps, equity
}

// TestRunDayModelFallbackAdvancesOnBaseline：回退不是失败——本日照常推进，
// 推理入参是「本日 + 当前持仓（升序）」。
func TestRunDayModelFallbackAdvancesOnBaseline(t *testing.T) {
	decider := &fakeModelDecider{out: paperFallbackDecision()}
	deps, equity := modelTestDeps(t, decider)

	w := doRunDay(t, deps, makeSpec(t, "paper-1"), "2026-06-01")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	out := decodeResponse(t, w)
	assert.Empty(t, out.ErrorCode, "回退到基线不该带错误码")
	assert.Equal(t, 1, equity.saves, "回退后本日仍须推进并落一次状态")

	require.Equal(t, 1, decider.calls, "run 起点每日判一次")
	in := decider.inputs[0]
	assert.Equal(t, "2026-06-01T00:00:00Z", in.AsOf)
	assert.Equal(t, []string{"000858.SZ", "600519.SH"}, in.Symbols, "票池必须升序（确定性）")
	require.NoError(t, in.Validate())
}

// TestRunDayModelRejectionDoesNotAdvance：拒绝 ⇒ 503，且状态一行都没写。
func TestRunDayModelRejectionDoesNotAdvance(t *testing.T) {
	decision := paperFallbackDecision()
	decision.Action = "reject"
	decider := &fakeModelDecider{out: decision, err: coremodel.ErrRejected}
	deps, equity := modelTestDeps(t, decider)

	w := doRunDay(t, deps, makeSpec(t, "paper-1"), "2026-06-01")
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "响应体: %s", w.Body.String())
	assert.Equal(t, codeModelUnavailable, body["error_code"])
	assert.Contains(t, body["error"], "模型路径不可交付")
	assert.Equal(t, 0, equity.saves, "模型路径不可交付时不得写状态（否则这一天就是伪造成功）")
	assert.Equal(t, 1, decider.calls)

	// 反证：拒绝之后状态仍是缺席态，第二天再来还得重新过闸（没有「上次的结论」可沿用）。
	if _, err := equity.LoadPaperEquity(context.Background(), "paper-1"); !errors.Is(err, storage.ErrPaperEquityNotFound) {
		t.Fatalf("拒绝后不应留下任何权益状态，得到 %v", err)
	}
}

// TestRunDayModelSkippedOnIdempotentDay：同日幂等读回不触发推理。
func TestRunDayModelSkippedOnIdempotentDay(t *testing.T) {
	decider := &fakeModelDecider{out: paperFallbackDecision()}
	deps, _ := modelTestDeps(t, decider)
	spec := makeSpec(t, "paper-1")

	require.Equal(t, http.StatusOK, doRunDay(t, deps, spec, "2026-06-01").Code)
	second := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())

	assert.Equal(t, 1, decider.calls, "同日幂等不得再推理一次（没有推进任何东西）")
}

// TestRunDayModelUnwiredKeepsLoopUnchanged：未接线时行为与接线前一致，且不产生推理调用。
func TestRunDayModelUnwiredKeepsLoopUnchanged(t *testing.T) {
	deps, equity := modelTestDeps(t, nil)

	w := doRunDay(t, deps, makeSpec(t, "paper-1"), "2026-06-01")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Empty(t, decodeResponse(t, w).ErrorCode)
	assert.Equal(t, 1, equity.saves)
}

// TestApplyModelDecisionSkipsEmptyPositions：无持仓时不伪造一次空推理。
func TestApplyModelDecisionSkipsEmptyPositions(t *testing.T) {
	decider := &fakeModelDecider{out: paperFallbackDecision()}
	deps, _ := modelTestDeps(t, decider)

	state := &storage.PaperEquityState{PaperID: "paper-1", Positions: map[string]float64{}}
	failure := applyModelDecision(context.Background(), deps, "paper-1", state,
		time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	assert.Nil(t, failure, "无持仓不是失败")
	assert.Equal(t, 0, decider.calls, "无持仓不得调用推理")
}
