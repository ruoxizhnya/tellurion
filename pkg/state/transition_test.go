package state

// I-V10.P2（E-V10-1）判据：纯转移 Apply(state, action, params)。
//
// 纯 = 不读墙钟、不落盘、不改入参；不确定性（成交与否）只能来自**显式注入**
// 的随机源。这条判据两侧都钉：
//   - 行为侧：同种子同结果、入参零改动、非法转移拒绝且不产生半成品状态；
//   - 结构侧：transition.go 的 import 白名单 + 禁止 time.Now —— 出现 I/O 或
//     隐式时钟即红，而不是靠人读代码自觉。

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// filled 是「一定成交」的转移参数。
func filledParams(now time.Time, seed int64) TransitionParams {
	return TransitionParams{Now: now, FillProbability: 1, RNG: rand.New(rand.NewSource(seed))}
}

func TestPureTransition(t *testing.T) {
	t.Parallel()

	t.Run("合法序列推进到成交与平仓", func(t *testing.T) {
		t.Parallel()
		s := newValidState(t)
		now := s.AsOf()

		now = now.Add(time.Minute)
		next, err := Apply(s, StateAction{Kind: ActionStartRun}, TransitionParams{Now: now})
		require.NoError(t, err)
		assert.Equal(t, RunPhaseRunning, next.RunPhase)
		s = next

		now = now.Add(time.Minute)
		next, err = Apply(s, StateAction{Kind: ActionProposeDecision}, TransitionParams{Now: now})
		require.NoError(t, err)
		assert.Equal(t, DecisionPhaseProposed, next.DecisionPhase)
		s = next

		now = now.Add(time.Minute)
		next, err = Apply(s, StateAction{Kind: ActionCommitDecision}, TransitionParams{Now: now})
		require.NoError(t, err)
		assert.Equal(t, DecisionPhaseCommitted, next.DecisionPhase)
		s = next

		now = now.Add(time.Minute)
		next, err = Apply(s, StateAction{Kind: ActionSubmitOrder, Symbol: testSymbol, Weight: 0.3}, filledParams(now, 7))
		require.NoError(t, err, "成交额 0.3 在上限内，应被接受")
		assert.InDelta(t, 0.3, next.Portfolio.GrossWeight(), 1e-9)
		assert.InDelta(t, 0.7, next.Portfolio.Cash, 1e-9)
		assert.Equal(t, DecisionPhaseIdle, next.DecisionPhase, "成交后决策回到空闲")
		s = next

		now = now.Add(time.Minute)
		next, err = Apply(s, StateAction{Kind: ActionClosePosition, Symbol: testSymbol}, TransitionParams{Now: now})
		require.NoError(t, err)
		assert.InDelta(t, 0, next.Portfolio.GrossWeight(), 1e-9)
		assert.InDelta(t, 1, next.Portfolio.Cash, 1e-9)
		s = next

		now = now.Add(time.Minute)
		next, err = Apply(s, StateAction{Kind: ActionHaltRun, Reason: "回撤触线"}, TransitionParams{Now: now})
		require.NoError(t, err)
		assert.Equal(t, RunPhaseHalted, next.RunPhase)
		assert.True(t, next.Risk.Halted)
		assert.Equal(t, "回撤触线", next.Risk.Reason)
		s = next

		now = now.Add(time.Minute)
		_, err = Apply(s, StateAction{Kind: ActionProposeDecision}, TransitionParams{Now: now})
		assert.True(t, errors.Is(err, ErrIllegalTransition), "熔断中不得开启新决策，得到 %v", err)

		now = now.Add(time.Minute)
		s, err = Apply(s, StateAction{Kind: ActionResumeRun}, TransitionParams{Now: now})
		require.NoError(t, err)
		assert.False(t, s.Risk.Halted)

		now = now.Add(time.Minute)
		s, err = Apply(s, StateAction{Kind: ActionCloseRun}, TransitionParams{Now: now})
		require.NoError(t, err)
		assert.Equal(t, RunPhaseClosed, s.RunPhase)

		now = now.Add(time.Minute)
		_, err = Apply(s, StateAction{Kind: ActionStartRun}, TransitionParams{Now: now})
		assert.True(t, errors.Is(err, ErrIllegalTransition), "终态不可再转移，得到 %v", err)
	})

	t.Run("转移不改入参状态", func(t *testing.T) {
		t.Parallel()
		s := newValidState(t)
		// 先开仓，让入参里带一个非空 map —— 浅拷贝的克隆会在这里露馅。
		s, err := Apply(s, StateAction{Kind: ActionStartRun}, TransitionParams{Now: s.AsOf().Add(time.Minute)})
		require.NoError(t, err)
		s, err = Apply(s, StateAction{Kind: ActionProposeDecision}, TransitionParams{Now: s.AsOf().Add(time.Minute)})
		require.NoError(t, err)
		s, err = Apply(s, StateAction{Kind: ActionCommitDecision}, TransitionParams{Now: s.AsOf().Add(time.Minute)})
		require.NoError(t, err)
		s, err = Apply(s, StateAction{Kind: ActionSubmitOrder, Symbol: testSymbol, Weight: 0.2},
			filledParams(s.AsOf().Add(time.Minute), 11))
		require.NoError(t, err)

		before := s.Clone()
		_, err = Apply(s, StateAction{Kind: ActionClosePosition, Symbol: testSymbol},
			TransitionParams{Now: s.AsOf().Add(time.Minute)})
		require.NoError(t, err)
		assert.True(t, reflect.DeepEqual(before, s),
			"Apply 改了入参状态：before=%+v after=%+v", before.Portfolio, s.Portfolio)
	})

	t.Run("同种子同结果，且随机源必须显式注入", func(t *testing.T) {
		t.Parallel()
		base := newValidState(t)
		base.RunPhase = RunPhaseRunning
		base.DecisionPhase = DecisionPhaseCommitted
		now := base.AsOf().Add(time.Minute)

		action := StateAction{Kind: ActionSubmitOrder, Symbol: testSymbol, Weight: 0.25}

		out1, err := Apply(base, action, TransitionParams{
			Now: now, FillProbability: 0.5, RNG: rand.New(rand.NewSource(42)),
		})
		require.NoError(t, err)
		out2, err := Apply(base, action, TransitionParams{
			Now: now, FillProbability: 0.5, RNG: rand.New(rand.NewSource(42)),
		})
		require.NoError(t, err)
		assert.True(t, reflect.DeepEqual(out1, out2), "同种子得到不同结果 —— 转移里藏着别的随机源")

		_, err = Apply(base, action, TransitionParams{Now: now, FillProbability: 0.5})
		assert.True(t, errors.Is(err, ErrMissingRandomSource), "缺随机源必须拒绝，得到 %v", err)

		// 概率 0 ⇒ 一定不成交：状态只推进时间，不产生仓位。
		noFill, err := Apply(base, action, TransitionParams{
			Now: now, FillProbability: 0, RNG: rand.New(rand.NewSource(1)),
		})
		require.NoError(t, err)
		assert.InDelta(t, 0, noFill.Portfolio.GrossWeight(), 1e-9)
		assert.Equal(t, DecisionPhaseCommitted, noFill.DecisionPhase, "未成交前决策保持已提交")
	})

	t.Run("时间不可回退且必须显式给出", func(t *testing.T) {
		t.Parallel()
		s := newValidState(t)
		_, err := Apply(s, StateAction{Kind: ActionStartRun}, TransitionParams{})
		assert.True(t, errors.Is(err, ErrMissingTimestamp), "缺 Now 必须拒绝，得到 %v", err)

		_, err = Apply(s, StateAction{Kind: ActionStartRun}, TransitionParams{Now: s.AsOf().Add(-time.Second)})
		assert.True(t, errors.Is(err, ErrNonMonotonicTime), "时间回退必须拒绝，得到 %v", err)
	})

	t.Run("非法转移拒绝且不返回半成品", func(t *testing.T) {
		t.Parallel()
		s := newValidState(t)

		next, err := Apply(s, StateAction{Kind: ActionSubmitOrder, Symbol: testSymbol, Weight: 0.1},
			filledParams(s.AsOf().Add(time.Minute), 3))
		assert.True(t, errors.Is(err, ErrIllegalTransition), "初始化态直接下单必须拒绝，得到 %v", err)
		assert.True(t, reflect.DeepEqual(s, next), "失败时必须原样返回入参状态")

		_, err = Apply(s, StateAction{Kind: "self_destruct"}, TransitionParams{Now: s.AsOf().Add(time.Minute)})
		assert.True(t, errors.Is(err, ErrIllegalTransition), "未知动作必须拒绝，得到 %v", err)

		halted := s.Clone()
		halted.RunPhase = RunPhaseRunning
		halted.Risk.Halted = true
		halted.Risk.Reason = "熔断中"
		_, err = Apply(halted, StateAction{Kind: ActionSubmitOrder, Symbol: testSymbol, Weight: 0.1},
			filledParams(halted.AsOf().Add(time.Minute), 4))
		assert.True(t, errors.Is(err, ErrIllegalTransition), "熔断中不得开新仓，得到 %v", err)
	})

	t.Run("超出风险上限的开仓被拒绝", func(t *testing.T) {
		t.Parallel()
		s := newValidState(t)
		s.RunPhase = RunPhaseRunning
		s.Risk.MaxGrossWeight = 0.5
		s.Portfolio.Positions = map[string]float64{"000001.SZ": 0.4}
		s.DecisionPhase = DecisionPhaseCommitted

		_, err := Apply(s, StateAction{Kind: ActionSubmitOrder, Symbol: testSymbol, Weight: 0.3},
			filledParams(s.AsOf().Add(time.Minute), 5))
		assert.True(t, errors.Is(err, ErrInvalidState), "0.4+0.3 越过 0.5 上限必须拒绝，得到 %v", err)
	})

	t.Run("transition.go 只依赖纯包且不读墙钟", func(t *testing.T) {
		t.Parallel()
		allowed := map[string]bool{
			"errors": true, "fmt": true, "math": true, "math/rand": true,
			"strings": true, "time": true,
		}

		file, err := parser.ParseFile(token.NewFileSet(), "transition.go", nil, parser.ParseComments)
		require.NoError(t, err, "transition.go 解析失败 —— 结构判据判不了，别把绿当结论")

		for _, imp := range file.Imports {
			path, uerr := strconv.Unquote(imp.Path.Value)
			require.NoError(t, uerr)
			assert.True(t, allowed[path],
				"transition.go import 了 %q —— 纯转移不允许 I/O / 外部依赖（白名单：%v）", path, allowed)
		}

		var clockReads []string
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "time" {
				switch sel.Sel.Name {
				case "Now", "Since", "After", "Tick", "NewTimer":
					clockReads = append(clockReads, "time."+sel.Sel.Name)
				}
			}
			return true
		})
		assert.Empty(t, clockReads,
			"transition.go 读了墙钟 %v —— 时钟必须由 TransitionParams.Now 显式注入", clockReads)

		raw, readErr := readFileForTest("transition.go")
		require.NoError(t, readErr)
		assert.False(t, strings.Contains(string(raw), "os."),
			"transition.go 出现了 os. 调用 —— 纯转移不允许 I/O")
	})
}
