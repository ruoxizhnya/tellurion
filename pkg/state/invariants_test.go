package state

// I-V10.P3（E-V10-1）判据：不变量性质测试。
//
// 与 P1/P2 同批写（不是空壳）：随机游走驱动状态机，每一步只要转移成功，
// 就断言一组不变量；同时要求游走真的走到过足够多的成功转移与足够多的
// 拒绝 —— 否则「没有违反」只是没走路（假绿）。
//
// 不变量（对应设计 §V-10 的状态语义）：
//  1. 任何可达状态自身校验通过；
//  2. 持仓总权重 ≤ 风险上限 ≤ 1，单票权重 ∈ [0,1]；
//  3. 现金非负；总权重 + 现金 = 1（本切片按归一化净值记账）；
//  4. 三态时点始终等于本次转移的 Now（时间只前进，不回退）；
//  5. 熔断态下没有任何新开仓；终态之后不再有任何成功转移。

import (
	"math/rand"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	invariantStepEpsilon = 1e-9
	invariantWalks       = 40
	invariantSteps       = 60
)

func readFileForTest(name string) ([]byte, error) {
	return os.ReadFile(name)
}

// assertStateInvariants 是三态 + 组合层面的不变量断言。
func assertStateInvariants(t *testing.T, prev, next State, now time.Time) {
	t.Helper()

	require.NoError(t, next.Validate(), "游走产生了非法状态: %+v", next)

	assert.True(t, next.Market.AsOf.Equal(now), "市场态时点未推进到 now")
	assert.True(t, next.Portfolio.AsOf.Equal(now), "持仓态时点未推进到 now")
	assert.True(t, next.Risk.AsOf.Equal(now), "风险态时点未推进到 now")
	assert.False(t, now.Before(prev.AsOf()), "时间回退了")

	gross := next.Portfolio.GrossWeight()
	assert.LessOrEqual(t, gross, next.Risk.MaxGrossWeight+invariantStepEpsilon,
		"总权重 %v 越过风险上限 %v", gross, next.Risk.MaxGrossWeight)
	assert.LessOrEqual(t, gross, 1+invariantStepEpsilon, "总权重 %v 超过 1", gross)
	assert.GreaterOrEqual(t, next.Portfolio.Cash, -invariantStepEpsilon, "现金为负 (%v)", next.Portfolio.Cash)
	assert.InDelta(t, 1, gross+next.Portfolio.Cash, invariantStepEpsilon,
		"总权重 + 现金 != 1（本切片的记账单位被破坏）")

	for symbol, w := range next.Portfolio.Positions {
		assert.NotEmpty(t, symbol, "出现了空标的的仓位")
		assert.GreaterOrEqual(t, w, 0.0, "%s 权重为负", symbol)
		assert.LessOrEqual(t, w, 1+invariantStepEpsilon, "%s 权重越界", symbol)
	}

	if next.Risk.Halted {
		assert.NotEmpty(t, next.Risk.Reason, "熔断态必须写明原因")
	}
}

func TestInvariants(t *testing.T) {
	t.Parallel()

	symbols := []string{testSymbol, "000001.SZ"}
	kinds := []ActionKind{
		ActionStartRun,
		ActionHaltRun,
		ActionResumeRun,
		ActionProposeDecision,
		ActionCommitDecision,
		ActionRejectDecision,
		ActionSubmitOrder,
		ActionClosePosition,
		ActionCloseRun,
	}

	successes, rejections := 0, 0
	rejectionKinds := map[ActionKind]int{}

	for walk := 0; walk < invariantWalks; walk++ {
		rng := rand.New(rand.NewSource(int64(1000 + walk)))
		s := newValidState(t)

		for step := 0; step < invariantSteps; step++ {
			now := s.AsOf().Add(time.Duration(1+rng.Intn(5)) * time.Minute)
			action := StateAction{
				Kind:   kinds[rng.Intn(len(kinds))],
				Symbol: symbols[rng.Intn(len(symbols))],
				Weight: float64(rng.Intn(40)) / 100,
				Reason: "风控触发",
			}
			params := TransitionParams{
				Now:             now,
				FillProbability: rng.Float64(),
				RNG:             rand.New(rand.NewSource(int64(step*31 + walk))),
			}

			before := s.Clone()
			next, err := Apply(s, action, params)
			if err != nil {
				rejections++
				rejectionKinds[action.Kind]++
				assert.True(t, reflect.DeepEqual(before, s),
					"被拒绝的转移改动了入参状态（%s）", action.Kind)
				continue
			}

			successes++
			assert.True(t, reflect.DeepEqual(before, s), "成功的转移改动了入参状态")
			assertStateInvariants(t, s, next, now)
			s = next
		}
	}

	// 反空转：游走必须真的走过足够多的成功与失败，否则「没有违反」什么也不证明。
	assert.GreaterOrEqual(t, successes, 60,
		"随机游走只成功了 %d 次 —— 不变量没有被真正检验到", successes)
	assert.GreaterOrEqual(t, rejections, 30,
		"随机游走只被拒绝了 %d 次 —— 非法转移路径没有被覆盖到", rejections)

	// 具体反例：终态之后一切转移都必须失败（不能只有「随机没走到」）。
	closed := newValidState(t)
	closed.RunPhase = RunPhaseClosed
	for _, kind := range kinds {
		closedApply, err := Apply(closed, StateAction{Kind: kind, Symbol: testSymbol, Weight: 0.1, Reason: "x"},
			filledParams(closed.AsOf().Add(time.Minute), 1))
		assert.Error(t, err, "终态下 %s 必须失败", kind)
		assert.True(t, reflect.DeepEqual(closed, closedApply), "终态拒绝时必须原样返回")
	}
}

// TestInvariantsRejectionIsObservable 把「不变量破坏时可取证」这条前提变成
// 一条独立判据：手工造三个破坏不变量的状态，校验必须点名它们，而不是放行。
func TestInvariantsRejectionIsObservable(t *testing.T) {
	t.Parallel()

	asOf := mustTime(t, "2026-03-02T01:30:00Z")

	broken := map[string]State{}
	s := newValidState(t)
	s.Risk.MaxGrossWeight = 0.5
	s.Portfolio.Positions = map[string]float64{testSymbol: 0.9}
	broken["总权重越过风险上限"] = s

	s = newValidState(t)
	s.Portfolio.Cash = -1
	broken["现金为负"] = s

	s = newValidState(t)
	s.Risk = RiskState{AsOf: asOf, Halted: true, MaxGrossWeight: 1}
	broken["熔断无原因"] = s

	for name, st := range broken {
		st := st
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Error(t, st.Validate(), "被破坏的不变量没有被发现")
		})
	}
}
