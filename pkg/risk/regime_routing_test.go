package risk

// I-V08.P4 / E-V08-3（core 腿）的判据：`go test ./pkg/risk -run TestRegimeRouting -count=1`。
//
// 三条必须红的破坏路径（每一条都对应本文件里的一个子用例）：
//  1. 状态不可判时回落到默认包；
//  2. 映射表缺项时静默返回零值；
//  3. 参数包版本/状态与查询不匹配仍放行。
//
// 破坏验证在独立 worktree 里做（AGENTS.md §8.4），不在共享树里改坏。

import (
	"errors"
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixturePacks 是路由表夹具：三档行情各一套包，版本互不相同（便于断言取到哪一套）。
func fixturePacks() []ParameterPack {
	return []ParameterPack{
		{
			Version: "params-bull-low-v3",
			Regime:  RegimeKey{Trend: "bull", Volatility: "low"},
			Params:  map[string]float64{"max_position_weight": 0.20, "atr_multiplier": 2.0},
		},
		{
			Version: "params-bear-high-v7",
			Regime:  RegimeKey{Trend: "bear", Volatility: "high"},
			Params:  map[string]float64{"max_position_weight": 0.05, "atr_multiplier": 1.2},
		},
		{
			Version: "params-sideways-medium-v1",
			Regime:  RegimeKey{Trend: "sideways", Volatility: "medium"},
			Params:  map[string]float64{"max_position_weight": 0.10, "atr_multiplier": 2.5},
		},
	}
}

func newFixtureTable(t *testing.T) *RegimeRoutingTable {
	t.Helper()
	table, err := NewRegimeRoutingTable(fixturePacks())
	require.NoError(t, err)
	require.Len(t, table.Keys(), len(fixturePacks()), "自证：夹具必须真的装进表里")
	return table
}

func TestRegimeRouting(t *testing.T) {
	t.Parallel()

	t.Run("状态命中 ⇒ 返回该状态那一套包（版本随包走）", func(t *testing.T) {
		table := newFixtureTable(t)

		pack, err := table.Route(&cdom.MarketRegime{Trend: "bear", Volatility: "high"})
		require.NoError(t, err)
		assert.Equal(t, "params-bear-high-v7", pack.Version,
			"必须取到该状态自己的包，不是随便一套")
		assert.Equal(t, RegimeKey{Trend: "bear", Volatility: "high"}, pack.Regime)
		assert.InDelta(t, 0.05, pack.Params["max_position_weight"], 1e-12)
	})

	t.Run("状态不可判 ⇒ 失败，且不得回落到默认包", func(t *testing.T) {
		table := newFixtureTable(t)

		for name, regime := range map[string]*cdom.MarketRegime{
			"regime 为 nil":   nil,
			"trend 为空":       {Trend: "", Volatility: "low"},
			"volatility 为空":  {Trend: "bull", Volatility: ""},
			"trend 词表外":      {Trend: "euphoric", Volatility: "low"},
			"volatility 词表外": {Trend: "bull", Volatility: "extreme"},
		} {
			pack, err := table.Route(regime)
			require.Error(t, err, "%s：不可判必须失败", name)
			assert.True(t, errors.Is(err, ErrRegimeUnknown),
				"%s：错误必须可判定为「状态不可判」，实际 %v", name, err)
			assert.Empty(t, pack.Version,
				"%s：失败时不得带出任何包（回落到默认包 = 把不知道伪装成用了安全的那套）", name)
			assert.Contains(t, err.Error(), "默认参数包",
				"%s：错误措辞必须点明「不回落默认包」，改措辞等于改语义", name)
		}
	})

	t.Run("映射缺项 ⇒ 显式失败并点名已配置状态，不静默", func(t *testing.T) {
		table := newFixtureTable(t)

		// 词表内、但表里没配这一档。
		pack, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "high"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrRegimeNotMapped))
		assert.Empty(t, pack.Version, "缺项不得返回零值包冒充「查到了」")
		assert.Contains(t, err.Error(), "bull|high", "错误必须点名缺的那一档")
		assert.Contains(t, err.Error(), "bear|high", "错误必须列出已配置的键，便于定位")
	})

	t.Run("包的版本/状态与查询不匹配 ⇒ 拒绝放行", func(t *testing.T) {
		// 绕过构造器直接塞一条错配（模拟「治理面写错了键」或运行期被改坏）。
		table := &RegimeRoutingTable{packs: map[RegimeKey]ParameterPack{
			{Trend: "bull", Volatility: "low"}: {
				Version: "params-bear-high-v7",
				Regime:  RegimeKey{Trend: "bear", Volatility: "high"},
				Params:  map[string]float64{"max_position_weight": 0.05},
			},
		}}
		pack, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrParameterPackMismatch))
		assert.Empty(t, pack.Version, "错配的包不得被使用")

		// 无版本号的包同样不得放行。
		tableNoVersion := &RegimeRoutingTable{packs: map[RegimeKey]ParameterPack{
			{Trend: "bull", Volatility: "low"}: {
				Regime: RegimeKey{Trend: "bull", Volatility: "low"},
				Params: map[string]float64{"max_position_weight": 0.1},
			},
		}}
		_, err = tableNoVersion.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrParameterPackMismatch))
	})

	t.Run("装配期拒绝歧义（重复键 / 空版本 / 空表 / 非法状态）", func(t *testing.T) {
		_, err := NewRegimeRoutingTable(nil)
		require.Error(t, err, "空表不是「都能路由」")

		dup := append(fixturePacks(), fixturePacks()[0])
		_, err = NewRegimeRoutingTable(dup)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "多个参数包", "同一状态多套包必须拒（歧义不猜）")

		noVersion := fixturePacks()
		noVersion[0].Version = ""
		_, err = NewRegimeRoutingTable(noVersion)
		require.Error(t, err)

		badRegime := fixturePacks()
		badRegime[0].Regime = RegimeKey{Trend: "bull", Volatility: ""}
		_, err = NewRegimeRoutingTable(badRegime)
		require.Error(t, err, "包声明的状态非法即装配失败")
	})

	t.Run("路由结果是只读快照：改它不得改到表", func(t *testing.T) {
		table := newFixtureTable(t)

		pack, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.NoError(t, err)
		pack.Params["max_position_weight"] = 0.99

		again, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.NoError(t, err)
		assert.InDelta(t, 0.20, again.Params["max_position_weight"], 1e-12,
			"表内参数被调用方改坏 = 同一状态两次路由拿到不同包")
	})
}
