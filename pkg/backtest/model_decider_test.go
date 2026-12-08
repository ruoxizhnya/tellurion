package backtest

// model_decider_test.go 是 V3 M4 T4 在引擎侧的判据：run 起点门的四条腿。
//
// 为什么不跑一场完整回测：这四条腿要断言的分别是「输入怎么派生」「未接线时是 no-op」
//
//	「回退后 run 继续」「拒绝时 run 失败」，都与日循环的撮合无关。真接一场回测会把
//	「行情 / 日历 / 撮合」全部拉进夹具，让失败原因变得不可归因。run 起点门本身在
//	engine.go 的调用点由 internal/repoguard 的结构护栏钉住（端口必须通电）。

import (
	"context"
	"errors"
	"testing"
	"time"

	coremodel "tellurion/pkg/model"

	"tellurion/pkg/domain"
)

// fakeDecider 是推理端口的替身：记录入参并按用例给结论。
type fakeDecider struct {
	calls int
	input coremodel.Input
	out   coremodel.Decision
	err   error
}

func (d *fakeDecider) Decide(_ context.Context, in coremodel.Input) (coremodel.Decision, error) {
	d.calls++
	d.input = in
	return d.out, d.err
}

// baselineDecision 是一份「回退到基线」的合法结论（指纹可复算）。
func baselineDecision(t *testing.T) coremodel.Decision {
	t.Helper()
	return coremodel.Decision{
		Path:         coremodel.PathFallback,
		Cause:        coremodel.CauseModelUnavailable,
		Action:       "baseline",
		ArtifactHash: "",
		Output:       coremodel.Output{Scores: map[string]float64{"000001.SZ": 1, "600000.SH": 1}},
		Reason:       "模型族未接",
	}
}

func testParams(pool []string) domain.BacktestParams {
	return domain.BacktestParams{
		StrategyName: "equal_weight",
		StockPool:    pool,
		StartDate:    time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		EndDate:      time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
	}
}

// TestModelDecisionInputFromParams：推理输入必须升序去重，时点是 run 起点的 UTC 秒级。
func TestModelDecisionInputFromParams(t *testing.T) {
	t.Parallel()

	in, ok, err := modelDecisionInput(testParams([]string{"600000.SH", "000001.SZ", "600000.SH", "  "}))
	if err != nil {
		t.Fatalf("派生推理输入失败: %v", err)
	}
	if !ok {
		t.Fatal("显式票池必须派生出可推理的输入（ok=true）")
	}
	if in.AsOf != "2026-12-08T00:00:00Z" {
		t.Fatalf("as_of=%q，期望 2026-12-08T00:00:00Z", in.AsOf)
	}
	want := []string{"000001.SZ", "600000.SH"}
	if len(in.Symbols) != len(want) {
		t.Fatalf("symbols=%v，期望 %v", in.Symbols, want)
	}
	for i := range want {
		if in.Symbols[i] != want[i] {
			t.Fatalf("symbols=%v，期望 %v", in.Symbols, want)
		}
	}
	if err := in.Validate(); err != nil {
		t.Fatalf("派生的输入必须过宿主校验: %v", err)
	}
}

// TestDecideModelAtRunStartSkipsWhenUnwired：未接线（modelDecider == nil）不得产生
// 任何推理调用，也不得报错。
func TestDecideModelAtRunStartSkipsWhenUnwired(t *testing.T) {
	t.Parallel()

	eng := newTestEngine(t)
	rc := newTestRun(t, eng)
	if err := rc.decideModelAtRunStart(context.Background(), "run-1", testParams([]string{"000001.SZ"})); err != nil {
		t.Fatalf("未接线时不得报错: %v", err)
	}
}

// TestDecideModelAtRunStartSkipsEmptyStockPool：请求未显式指定票池（常规 run 的形态）
// 时，模型路径跳过且 run 继续 —— 不报错、不产生推理调用，也不伪造一次全市场推理。
func TestDecideModelAtRunStartSkipsEmptyStockPool(t *testing.T) {
	t.Parallel()

	eng := newTestEngine(t)
	decider := &fakeDecider{out: baselineDecision(t)}
	eng.modelDecider = decider
	rc := newTestRun(t, eng)

	if err := rc.decideModelAtRunStart(context.Background(), "run-1", testParams(nil)); err != nil {
		t.Fatalf("空票池只该跳过模型路径，不该让 run 失败: %v", err)
	}
	if decider.calls != 0 {
		t.Fatalf("空票池不得产生推理调用，实际 %d 次", decider.calls)
	}
}

// TestDecideModelAtRunStartFallsBackThenContinues：回退不是失败 —— run 继续跑基线。
func TestDecideModelAtRunStartFallsBackThenContinues(t *testing.T) {
	t.Parallel()

	eng := newTestEngine(t)
	decider := &fakeDecider{out: baselineDecision(t)}
	eng.modelDecider = decider
	rc := newTestRun(t, eng)

	if err := rc.decideModelAtRunStart(context.Background(), "run-1", testParams([]string{"600000.SH", "000001.SZ"})); err != nil {
		t.Fatalf("回退到基线不得让 run 失败: %v", err)
	}
	if decider.calls != 1 {
		t.Fatalf("推理调用 %d 次，期望恰好 1 次（run 起点判一次）", decider.calls)
	}
	if got := decider.input.AsOf; got != "2026-12-08T00:00:00Z" {
		t.Fatalf("端口收到的 as_of=%q", got)
	}
}

// TestDecideModelAtRunStartRejectsRun：拒绝 / 版本锚不可交付 ⇒ run 失败（不伪造成功）。
func TestDecideModelAtRunStartRejectsRun(t *testing.T) {
	t.Parallel()

	eng := newTestEngine(t)
	decision := baselineDecision(t)
	decision.Action = "reject"
	decider := &fakeDecider{out: decision, err: coremodel.ErrRejected}
	eng.modelDecider = decider
	rc := newTestRun(t, eng)

	err := rc.decideModelAtRunStart(context.Background(), "run-1", testParams([]string{"000001.SZ"}))
	if err == nil {
		t.Fatal("回退策略要求拒绝时 run 必须失败 —— 否则这一天就是伪造成功")
	}
	if !errors.Is(err, coremodel.ErrRejected) {
		t.Fatalf("错误必须可追溯到 ErrRejected（便于上层判「配置问题」），得到 %v", err)
	}
}
