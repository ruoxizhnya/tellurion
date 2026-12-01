package risk

// E-V35-1（I-V35.P1/P2）：冷静期状态机与冻结范围。
//
// 两条判据分别是「冷却中的订单被拒」与「冻结后仍能保护性减仓」——后者是这条
// 条目真正容易做错的地方：把减仓一起锁住，风控就从「控制风险」变成「制造风险」。

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
)

func newCooldown(t *testing.T, scope CooldownScope, window int) *CooldownState {
	t.Helper()
	state, err := NewCooldownState(CooldownConfig{Scope: scope, Window: window})
	require.NoError(t, err)
	return state
}

func TestCooldown(t *testing.T) {
	t.Parallel()

	t.Run("窗口是半开区间：到点即解除", func(t *testing.T) {
		t.Parallel()

		state := newCooldown(t, CooldownScopeSymbol, 5)
		require.NoError(t, state.Trigger("600000.SH"))

		until, ok := state.Until("600000.SH")
		require.True(t, ok)
		assert.Equal(t, 5, until)

		require.NoError(t, state.Advance(4))
		require.Error(t, state.CheckOpen("600000.SH"), "tick 4 仍在 [0,5) 内")

		require.NoError(t, state.Advance(1)) // tick 5 = 解冻时刻
		require.NoError(t, state.CheckOpen("600000.SH"), "到点必须自动解除，不靠人工放行")
	})

	t.Run("按标的：只有触发的那只票被冷却", func(t *testing.T) {
		t.Parallel()

		state := newCooldown(t, CooldownScopeSymbol, 3)
		require.NoError(t, state.Trigger("600000.SH"))

		require.Error(t, state.CheckOpen("600000.SH"))
		require.NoError(t, state.CheckOpen("000001.SZ"), "别的标的没有冷却")
	})

	t.Run("按策略：策略缺名即拒绝（不许悄悄降级成全局）", func(t *testing.T) {
		t.Parallel()

		state := newCooldown(t, CooldownScopeStrategy, 3)
		_, err := state.Key("600000.SH", "")
		require.Error(t, err, "范围为 strategy 却没给策略名 = 这道门判不了 ⇒ 拒绝，不是跳过")

		key, err := state.Key("600000.SH", "momentum")
		require.NoError(t, err)
		assert.Equal(t, "momentum", key)
	})

	t.Run("全局：任何标的与策略都被挡", func(t *testing.T) {
		t.Parallel()

		state := newCooldown(t, CooldownScopeGlobal, 2)
		key, err := state.Key("600000.SH", "momentum")
		require.NoError(t, err)
		require.NoError(t, state.Trigger(key))

		for _, symbol := range []string{"600000.SH", "000001.SZ"} {
			k, err := state.Key(symbol, "anything")
			require.NoError(t, err)
			require.Error(t, state.CheckOpen(k))
		}
	})

	t.Run("逻辑时钟不得倒退", func(t *testing.T) {
		t.Parallel()

		state := newCooldown(t, CooldownScopeSymbol, 1)
		require.NoError(t, state.Advance(3))
		require.Error(t, state.Advance(-1))
		assert.Equal(t, 3, state.Tick(), "被拒绝的倒退不得改动状态")
	})

	t.Run("Release 可提前解除（人工复核后放行）", func(t *testing.T) {
		t.Parallel()

		state := newCooldown(t, CooldownScopeSymbol, 10)
		require.NoError(t, state.Trigger("600000.SH"))
		require.Error(t, state.CheckOpen("600000.SH"))

		state.Release("600000.SH")
		require.NoError(t, state.CheckOpen("600000.SH"))
	})

	t.Run("配置不可用即装配失败", func(t *testing.T) {
		t.Parallel()

		_, err := NewCooldownState(CooldownConfig{Scope: CooldownScopeSymbol, Window: 0})
		require.Error(t, err)

		_, err = NewCooldownState(CooldownConfig{Scope: "portfolio", Window: 5})
		require.Error(t, err)
	})
}

func newRiskManager(t *testing.T) *RiskManager {
	t.Helper()
	rm, err := NewRiskManager(RiskManagerConfig{
		TargetVolatility:   0.15,
		MaxPositionWeight:  0.10,
		MinPositionWeight:  0.01,
		ATRPeriod:          14,
		BaseMultiplier:     2.0,
		BullMultiplier:     2.5,
		BearMultiplier:     1.5,
		SidewaysMultiplier: 2.0,
		TakeProfitMult:     3.0,
		VolLookbackDays:    60,
	}, zerolog.Nop())
	require.NoError(t, err)
	return rm
}

// freezeTestSignal 是一笔「正常会开出仓位」的买入信号。
func freezeTestSignal() domain.Signal {
	return domain.Signal{
		Symbol:    "600000.SH",
		Direction: cdom.DirectionLong,
		Strength:  0.8,
	}
}

func TestFreezeScope(t *testing.T) {
	t.Parallel()

	t.Run("冻结后拒绝新开仓/加仓", func(t *testing.T) {
		t.Parallel()

		rm := newRiskManager(t)
		portfolio := &domain.Portfolio{TotalValue: 1e7}
		regime := &cdom.MarketRegime{Trend: "bull", Volatility: "medium"}

		_, err := rm.CalculatePosition(context.Background(), freezeTestSignal(), portfolio, regime, 10, nil)
		require.NoError(t, err, "未冻结时默认放行（默认路径零变化）")

		require.NoError(t, rm.Freeze("日亏超阈值"))
		frozen, reason := rm.Frozen()
		require.True(t, frozen)
		assert.Equal(t, "日亏超阈值", reason)

		_, err = rm.CalculatePosition(context.Background(), freezeTestSignal(), portfolio, regime, 10, nil)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrFrozen)
	})

	t.Run("冻结期间保护性减仓仍放行", func(t *testing.T) {
		t.Parallel()

		rm := newRiskManager(t)
		require.NoError(t, rm.Freeze("熔断接管"))

		// ① 减仓闸显式放行；② 止损检查照常产出事件（不是「冻结了就不算止损」）。
		require.NoError(t, rm.AdmitReduce())

		positions := []domain.Position{{
			Symbol:       "600000.SH",
			Quantity:     1000,
			AvgCost:      10,
			MarketValue:  9000,
			CurrentPrice: 9,
		}}
		events, err := rm.CheckStopLoss(context.Background(), positions,
			map[string]float64{"600000.SH": 8}, &cdom.MarketRegime{Trend: "sideways"})
		require.NoError(t, err, "冻结不得让止损检查失败/跳过")
		assert.NotEmpty(t, events, "跌 20% 必须触发止损事件")
	})

	t.Run("解冻后恢复开仓", func(t *testing.T) {
		t.Parallel()

		rm := newRiskManager(t)
		require.NoError(t, rm.Freeze("人工复核"))
		rm.Unfreeze()

		frozen, reason := rm.Frozen()
		assert.False(t, frozen)
		assert.Empty(t, reason)

		_, err := rm.CalculatePosition(context.Background(), freezeTestSignal(),
			&domain.Portfolio{TotalValue: 1e7}, &cdom.MarketRegime{Trend: "bull"}, 10, nil)
		require.NoError(t, err)
	})

	t.Run("重复冻结保留首个原因（审计要的是最先的触发事件）", func(t *testing.T) {
		t.Parallel()

		rm := newRiskManager(t)
		require.NoError(t, rm.Freeze("第一次：日亏"))
		require.NoError(t, rm.Freeze("第二次：回撤"))

		frozen, reason := rm.Frozen()
		assert.True(t, frozen)
		assert.Equal(t, "第一次：日亏", reason)
	})

	t.Run("冻结必须给原因", func(t *testing.T) {
		t.Parallel()

		rm := newRiskManager(t)
		require.Error(t, rm.Freeze(""))
		frozen, _ := rm.Frozen()
		assert.False(t, frozen, "无原因的冻结不得生效")
	})

	t.Run("并发冻结/判定无竞态：状态只可能是「开」或「冻」", func(t *testing.T) {
		t.Parallel()

		rm := newRiskManager(t)
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if i%2 == 0 {
					_ = rm.Freeze("并发冻结")
					return
				}
				_ = rm.CheckOpen()
			}(i)
		}
		wg.Wait()

		frozen, reason := rm.Frozen()
		assert.True(t, frozen)
		assert.NotEmpty(t, reason)
	})

	t.Run("冻结与时间无关：只有显式 Unfreeze 才解除", func(t *testing.T) {
		t.Parallel()

		rm := newRiskManager(t)
		require.NoError(t, rm.Freeze("接管"))
		// 冻结态没有「窗口到期自动解除」的语义：解除必须是显式动作（V-36.P6 的恢复演练）。
		time.Sleep(2 * time.Millisecond)
		frozen, _ := rm.Frozen()
		assert.True(t, frozen)
	})
}
