package router

import (
	"errors"
	"strings"
	"testing"
)

func mustRuntime(t *testing.T, artifact ModelArtifact) *Runtime {
	t.Helper()
	runtime, err := NewRuntime(artifact)
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	return runtime
}

func mustPipeline(t *testing.T, runtime *Runtime, packs PackResolver, minGain float64) *Pipeline {
	t.Helper()
	pipeline, err := NewPipeline(runtime, PipelineConfig{Gate: GateConfig{MinGain: minGain}}, packs)
	if err != nil {
		t.Fatalf("NewPipeline: %v", err)
	}
	return pipeline
}

func defaultPacks() PackResolver {
	return stubPackResolver{
		info: PackInfo{ID: "params-bull-low", Version: "v1", Source: "test:pack-catalog"},
		ok:   true,
	}
}

func TestPipelineEnableRequiresAllConditions(t *testing.T) {
	t.Parallel()

	pipeline := mustPipeline(t, mustRuntime(t, fixtureArtifact(t)), defaultPacks(), 0.005)
	decision, err := pipeline.Decide(DecideRequest{State: "bull|low", Budget: 1000, Tick: 1})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if !decision.Enabled {
		t.Fatalf("四条件齐全时应启用，blockers=%v", decision.Blockers)
	}
	if len(decision.Blockers) != 0 {
		t.Fatalf("启用时不得有 blocker，得到 %v", decision.Blockers)
	}
	if len(decision.Allocations) != 2 {
		t.Fatalf("应路由到两个选项，得到 %v", decision.Allocations)
	}
	if got := Total(decision.Allocations); got != 1000 {
		t.Fatalf("预算合计应为 1000，得到 %v", got)
	}
	budget := map[string]float64{}
	for _, alloc := range decision.Allocations {
		budget[alloc.Strategy] = alloc.Budget
	}
	if budget["alpha"] != 600 || budget["beta"] != 400 {
		t.Fatalf("分配不符（cap→round 顺序或权重被改？）: %v", budget)
	}
	if !decision.GateEvaluated || !decision.Gate.Enabled() {
		t.Fatal("启用时 Gate 必须已评估且通过")
	}
}

func TestPipelineRefusesWhenConditionsMissing(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		mutate    func(*ModelArtifact, *Pipeline)
		wantBlock string
	}{
		{
			name: "no oos report",
			mutate: func(artifact *ModelArtifact, _ *Pipeline) {
				entry := artifact.States["bull|low"]
				entry.Validation.OOS = nil
				artifact.States["bull|low"] = entry
			},
			wantBlock: ConditionOOSGain,
		},
		{
			name: "calibration missing",
			mutate: func(artifact *ModelArtifact, _ *Pipeline) {
				entry := artifact.States["bull|low"]
				entry.Validation.Calibration = nil
				artifact.States["bull|low"] = entry
			},
			wantBlock: ConditionCalibration,
		},
		{
			name: "calibration failed",
			mutate: func(artifact *ModelArtifact, _ *Pipeline) {
				entry := artifact.States["bull|low"]
				entry.Validation.Calibration.Passed = false
				artifact.States["bull|low"] = entry
			},
			wantBlock: ConditionCalibration,
		},
		{
			name: "parameter pack missing",
			mutate: func(artifact *ModelArtifact, _ *Pipeline) {
				entry := artifact.States["bull|low"]
				entry.Validation.ParameterPack = nil
				artifact.States["bull|low"] = entry
			},
			wantBlock: ConditionParameterPack,
		},
		{
			name: "validation digest stale",
			mutate: func(artifact *ModelArtifact, _ *Pipeline) {
				entry := artifact.States["bull|low"]
				entry.Probabilities = map[string]float64{"alpha": 0.5, "beta": 0.5}
				artifact.States["bull|low"] = entry
			},
			wantBlock: ConditionModelDigest,
		},
		{
			name: "gate min gain too high",
			mutate: func(_ *ModelArtifact, pipeline *Pipeline) {
				pipeline.cfg.Gate.MinGain = 0.05
			},
			wantBlock: ConditionOOSGain,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			artifact := fixtureArtifact(t)
			pipeline := mustPipeline(t, mustRuntime(t, artifact), defaultPacks(), 0.005)
			// mutate 里的 artifact 修改必须发生在 runtime 构造之前；这里用
			// 一个新 runtime 重新绑定，避免测试夹具与运行时状态错位。
			tc.mutate(&artifact, pipeline)
			runtime, err := NewRuntime(artifact)
			if err != nil {
				t.Fatalf("mutated artifact should stay structurally valid: %v", err)
			}
			if tc.name == "gate min gain too high" {
				pipeline = mustPipeline(t, runtime, defaultPacks(), pipeline.cfg.Gate.MinGain)
			} else {
				pipeline = mustPipeline(t, runtime, defaultPacks(), 0.005)
			}

			decision, err := pipeline.Decide(DecideRequest{State: "bull|low", Budget: 1000, Tick: 1})
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			if decision.Enabled {
				t.Fatalf("条件缺失时不得启用，blockers=%v", decision.Blockers)
			}
			if len(decision.Allocations) != 0 {
				t.Fatalf("未启用时不得返回分配，得到 %v", decision.Allocations)
			}
			if !containsBlock(decision.Blockers, tc.wantBlock) {
				t.Fatalf("blockers 应点名 %q，得到 %v", tc.wantBlock, decision.Blockers)
			}
		})
	}
}

func TestPipelineRefusesLatencyOverBudget(t *testing.T) {
	t.Parallel()

	runtime := mustRuntime(t, fixtureArtifact(t))
	// 固定注入一个超过预算（1000ms）的延迟：Windows 上的真实 time.Since 可能是 0，
	// 不能靠「跑得够慢」来验证这条拒绝。
	overBudget := 1000.001
	runtime.latencyOverride = &overBudget

	pipeline := mustPipeline(t, runtime, defaultPacks(), 0.005)
	decision, err := pipeline.Decide(DecideRequest{State: "bull|low", Budget: 1000, Tick: 1})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if decision.Enabled {
		t.Fatalf("延迟超预算时不得启用，blockers=%v", decision.Blockers)
	}
	if !containsBlock(decision.Blockers, ConditionLatency) {
		t.Fatalf("blockers 应点名延迟条件，得到 %v", decision.Blockers)
	}
}

func TestPipelineRefusesWithoutPackCatalog(t *testing.T) {
	t.Parallel()

	pipeline := mustPipeline(t, mustRuntime(t, fixtureArtifact(t)), nil, 0.005)
	decision, err := pipeline.Decide(DecideRequest{State: "bull|low", Budget: 1000, Tick: 1})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if decision.Enabled {
		t.Fatalf("没有参数包目录时不得启用，blockers=%v", decision.Blockers)
	}
	if !containsBlock(decision.Blockers, ConditionParameterPack) {
		t.Fatalf("blockers 应点名参数包条件，得到 %v", decision.Blockers)
	}
	if !strings.Contains(strings.Join(decision.Blockers, "\n"), "未装配参数包目录") {
		t.Fatalf("参数包 blocker 必须说明是「未装配目录」而不是静默跳过: %v", decision.Blockers)
	}
}

func TestPipelineRefusesWhenPackNotInCatalog(t *testing.T) {
	t.Parallel()

	pipeline := mustPipeline(t, mustRuntime(t, fixtureArtifact(t)), stubPackResolver{ok: false}, 0.005)
	decision, err := pipeline.Decide(DecideRequest{State: "bull|low", Budget: 1000, Tick: 1})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if decision.Enabled {
		t.Fatalf("声明的包不在装配层目录里时不得启用，blockers=%v", decision.Blockers)
	}
	if !containsBlock(decision.Blockers, ConditionParameterPack) {
		t.Fatalf("blockers 应点名参数包条件，得到 %v", decision.Blockers)
	}
}

func TestPipelineRejectsInvalidBudgetEvenWhenDisabled(t *testing.T) {
	t.Parallel()

	pipeline := mustPipeline(t, mustRuntime(t, fixtureArtifact(t)), nil, 0.005)
	cases := []struct {
		name string
		req  DecideRequest
		want error
	}{
		{"zero budget", DecideRequest{State: "bull|low", Budget: 0, Tick: 1}, ErrInvalidBudget},
		{"fractional budget", DecideRequest{State: "bull|low", Budget: 1000.5, Tick: 1}, ErrInvalidBudget},
		{"zero tick", DecideRequest{State: "bull|low", Budget: 1000, Tick: 0}, ErrInvalidTick},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := pipeline.Decide(tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
		})
	}
}

func TestPipelineUnknownStateIsRefused(t *testing.T) {
	t.Parallel()

	pipeline := mustPipeline(t, mustRuntime(t, fixtureArtifact(t)), defaultPacks(), 0.005)
	if _, err := pipeline.Decide(DecideRequest{State: "bear|high", Budget: 1000, Tick: 1}); !errors.Is(err, ErrUnknownState) {
		t.Fatalf("未覆盖状态应报 ErrUnknownState，得到 %v", err)
	}
}

func TestActivateRejectsDisabledEnablement(t *testing.T) {
	t.Parallel()

	artifact := fixtureArtifact(t)
	report := *artifact.States["bull|low"].Validation.OOS
	disabled := Gate(report, GateConfig{MinGain: 0.05})
	if disabled.Enabled() {
		t.Fatalf("gate 不应通过: %v", disabled.Reasons())
	}
	if _, err := Activate(report, disabled); !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("Activate 必须拒绝未启用的 Enablement，得到 %v", err)
	}
}

func TestNewPipelineRejectsNilRuntime(t *testing.T) {
	t.Parallel()

	if _, err := NewPipeline(nil, PipelineConfig{}, nil); !errors.Is(err, ErrPipelineConfig) {
		t.Fatalf("nil runtime 应报配置错误，得到 %v", err)
	}
}

func containsBlock(blockers []string, prefix string) bool {
	for _, blocker := range blockers {
		if strings.HasPrefix(blocker, prefix+":") || strings.HasPrefix(blocker, prefix+" ") {
			return true
		}
	}
	return false
}
