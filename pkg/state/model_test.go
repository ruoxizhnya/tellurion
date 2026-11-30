package state

// I-V10.P1（E-V10-1）判据：状态类型与「字段带时间戳」的失败语义。
//
// 这一条要钉住的不是「有没有 struct」，而是**时点缺失必须当场失败**：
// 市场态 / 持仓态 / 风险态各缺一个 as_of，就是三个不同的问题
//（行情是哪一刻的、仓位是哪一刻的、风控判据是哪一刻的），
// 任何一处静默取「零值时间」都会让回测悄悄用上未来的数据。

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

const testSymbol = "600000.SH"

func mustTime(t *testing.T, raw string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, raw)
	require.NoError(t, err, "测试常量时间 %q 无法解析", raw)
	return ts
}

// testInfoSet 造一个只含一条可见值的 PIT 价格视图。
func testInfoSet(t *testing.T, name string, eventAt, knowledgeAt time.Time, v float64) *InfoSet[float64] {
	t.Helper()
	entry, err := cdom.NewTimedValue(eventAt, knowledgeAt, v)
	require.NoError(t, err)
	set, err := NewInfoSet(name, []cdom.TimedValue[float64]{entry})
	require.NoError(t, err)
	return set
}

// newMarketState 造一个合法的市场态。
func newMarketState(t *testing.T, asOf time.Time) MarketState {
	t.Helper()
	return MarketState{
		Symbol:  testSymbol,
		Session: SessionOpen,
		AsOf:    asOf,
		Prices:  testInfoSet(t, "price:"+testSymbol, asOf.Add(-time.Hour), asOf.Add(-time.Minute), 10.5),
	}
}

// newPortfolioState 造一个合法的持仓态（全现金）。
func newPortfolioState(asOf time.Time) PortfolioState {
	return PortfolioState{AsOf: asOf, Cash: 1, Positions: map[string]float64{}}
}

// newRiskState 造一个合法的风险态。
func newRiskState(asOf time.Time) RiskState {
	return RiskState{AsOf: asOf, MaxGrossWeight: 1}
}

// newValidState 是各判据共用的合法初始状态（运行态 = 初始化，决策态 = 空闲）。
func newValidState(t *testing.T) State {
	t.Helper()
	asOf := mustTime(t, "2026-03-02T01:30:00Z")
	return State{
		RunPhase:      RunPhaseInitializing,
		DecisionPhase: DecisionPhaseIdle,
		Market:        newMarketState(t, asOf),
		Portfolio:     newPortfolioState(asOf),
		Risk:          newRiskState(asOf),
	}
}

func TestStateModel(t *testing.T) {
	t.Parallel()

	t.Run("三态的字段都带 as_of 时点", func(t *testing.T) {
		t.Parallel()
		for _, typ := range []reflect.Type{
			reflect.TypeOf(MarketState{}),
			reflect.TypeOf(PortfolioState{}),
			reflect.TypeOf(RiskState{}),
		} {
			f, ok := typ.FieldByName("AsOf")
			require.True(t, ok, "%s 没有 AsOf 字段 —— 状态必须带时点", typ)
			assert.Equal(t, reflect.TypeOf(time.Time{}), f.Type, "%s.AsOf 必须是 time.Time", typ)
		}
	})

	t.Run("合法状态通过校验", func(t *testing.T) {
		t.Parallel()
		require.NoError(t, newValidState(t).Validate())
	})

	t.Run("任一子态缺时点即失败", func(t *testing.T) {
		t.Parallel()
		cases := map[string]func(s *State){
			"market 缺 as_of":    func(s *State) { s.Market.AsOf = time.Time{} },
			"portfolio 缺 as_of": func(s *State) { s.Portfolio.AsOf = time.Time{} },
			"risk 缺 as_of":      func(s *State) { s.Risk.AsOf = time.Time{} },
		}
		for name, breakIt := range cases {
			breakIt := breakIt
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				s := newValidState(t)
				breakIt(&s)
				err := s.Validate()
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrMissingTimestamp),
					"缺时点必须归到 ErrMissingTimestamp（得到 %v）", err)
			})
		}
	})

	t.Run("三态时点不一致即失败", func(t *testing.T) {
		t.Parallel()
		s := newValidState(t)
		s.Portfolio.AsOf = s.Portfolio.AsOf.Add(time.Second)
		err := s.Validate()
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrAsOfMismatch), "得到 %v", err)
	})

	t.Run("枚举外的阶段/时段被拒绝", func(t *testing.T) {
		t.Parallel()
		cases := map[string]func(s *State){
			"运行态": func(s *State) { s.RunPhase = "half_open" },
			"决策态": func(s *State) { s.DecisionPhase = "totally_done" },
			"时段":  func(s *State) { s.Market.Session = "lunch_break" },
		}
		for name, breakIt := range cases {
			breakIt := breakIt
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				s := newValidState(t)
				breakIt(&s)
				assert.True(t, errors.Is(s.Validate(), ErrInvalidState), "得到 %v", s.Validate())
			})
		}
	})

	t.Run("市场态缺价格视图即失败", func(t *testing.T) {
		t.Parallel()
		s := newValidState(t)
		s.Market.Prices = nil
		assert.True(t, errors.Is(s.Validate(), ErrInvalidState))
	})

	t.Run("持仓态：负现金/超权重/越界权重被拒绝", func(t *testing.T) {
		t.Parallel()
		base := newPortfolioState(mustTime(t, "2026-03-02T01:30:00Z"))

		negCash := base
		negCash.Cash = -0.1
		assert.True(t, errors.Is(negCash.Validate(), ErrInvalidState), "负现金")

		tooBig := base
		tooBig.Positions = map[string]float64{testSymbol: 1.5}
		assert.True(t, errors.Is(tooBig.Validate(), ErrInvalidState), "单票权重 > 1")

		overGross := base
		overGross.Positions = map[string]float64{testSymbol: 0.6, "000001.SZ": 0.6}
		assert.True(t, errors.Is(overGross.Validate(), ErrInvalidState), "总权重 > 1")
	})

	t.Run("风险态：熔断必须写原因，上限必须在 (0,1]", func(t *testing.T) {
		t.Parallel()
		asOf := mustTime(t, "2026-03-02T01:30:00Z")

		noReason := RiskState{AsOf: asOf, Halted: true, MaxGrossWeight: 1}
		assert.True(t, errors.Is(noReason.Validate(), ErrInvalidState), "熔断无原因")

		zeroCap := RiskState{AsOf: asOf, MaxGrossWeight: 0}
		assert.True(t, errors.Is(zeroCap.Validate(), ErrInvalidState), "上限为 0")

		overCap := RiskState{AsOf: asOf, MaxGrossWeight: 1.2}
		assert.True(t, errors.Is(overCap.Validate(), ErrInvalidState), "上限 > 1")
	})

	t.Run("持仓总权重不得超过风险上限", func(t *testing.T) {
		t.Parallel()
		s := newValidState(t)
		s.Risk.MaxGrossWeight = 0.5
		s.Portfolio.Positions = map[string]float64{testSymbol: 0.8}
		assert.True(t, errors.Is(s.Validate(), ErrInvalidState), "得到 %v", s.Validate())
	})
}
