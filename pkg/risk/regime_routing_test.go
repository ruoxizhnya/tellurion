package risk

// I-V08.P4 / E-V08-3（core 腿）的判据：`go test ./pkg/risk -run TestRegimeRouting -count=1`。
//
// 必须红的破坏路径（每条对应本文件一个子用例）：
//  1. 状态不可判时回落到默认包（未声明 `on_unknown` 时不得返回任何包）；
//  2. 映射表缺项时静默返回零值/随便一套包；
//  3. 参数包版本/状态与查询不匹配仍放行；
//  4. 显式声明的兜底**不被标注为兜底**（兜底被当成判定）。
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

// newFixtureTable 构造**未声明兜底**的表（默认 `on_unknown: reject`）。
func newFixtureTable(t *testing.T) *RegimeRoutingTable {
	t.Helper()
	table, err := NewRegimeRoutingTable(fixturePacks(), RejectUnknownRegime)
	require.NoError(t, err)
	require.Len(t, table.Keys(), len(fixturePacks()), "自证：夹具必须真的装进表里")
	require.Equal(t, "reject", table.OnUnknown().String(), "自证：默认策略就是 reject")
	return table
}

func TestRegimeRouting(t *testing.T) {
	t.Parallel()

	t.Run("状态命中 ⇒ 返回该状态那一套包，且标为按状态判定", func(t *testing.T) {
		table := newFixtureTable(t)

		decision, err := table.Route(&cdom.MarketRegime{Trend: "bear", Volatility: "high"})
		require.NoError(t, err)
		assert.Equal(t, "params-bear-high-v7", decision.Pack.Version,
			"必须取到该状态自己的包，不是随便一套")
		assert.Equal(t, RegimeKey{Trend: "bear", Volatility: "high"}, decision.Pack.Regime)
		assert.InDelta(t, 0.05, decision.Pack.Params["max_position_weight"], 1e-12)
		assert.False(t, decision.Fallback, "按状态查到的包不是兜底")
		assert.Equal(t, PackSourceRegime, decision.PackSource())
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
			decision, err := table.Route(regime)
			require.Error(t, err, "%s：未声明兜底时不可判必须失败", name)
			assert.True(t, errors.Is(err, ErrRegimeUnknown),
				"%s：错误必须可判定为「状态不可判」，实际 %v", name, err)
			assert.Empty(t, decision.Pack.Version,
				"%s：失败时不得带出任何包（回落到默认包 = 把不知道伪装成用了安全的那套）", name)
			assert.False(t, decision.Fallback, "%s：失败时更不得标注成兜底", name)
			assert.Contains(t, err.Error(), "默认参数包",
				"%s：错误措辞必须点明「不回落默认包」，改措辞等于改语义", name)
		}
	})

	t.Run("映射缺项 ⇒ 显式失败并点名已配置状态，不静默", func(t *testing.T) {
		table := newFixtureTable(t)

		// 词表内、但表里没配这一档。
		decision, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "high"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrRegimeNotMapped))
		assert.Empty(t, decision.Pack.Version, "缺项不得返回零值包冒充「查到了」")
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
		decision, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrParameterPackMismatch))
		assert.Empty(t, decision.Pack.Version, "错配的包不得被使用")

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

	t.Run("显式声明的兜底 ⇒ 必须被标注为兜底，不得冒充判定", func(t *testing.T) {
		table, err := NewRegimeRoutingTable(fixturePacks(), FallbackToPack("params-bear-high-v7"))
		require.NoError(t, err)
		require.Equal(t, "params-bear-high-v7", table.OnUnknown().String(), "自证：兜底声明真的装配进去了")

		for name, regime := range map[string]*cdom.MarketRegime{
			"regime 为 nil": nil,
			"trend 为空":     {Trend: "", Volatility: "low"},
			"trend 词表外":    {Trend: "euphoric", Volatility: "high"},
		} {
			decision, err := table.Route(regime)
			require.NoError(t, err, "%s：声明了兜底就不该再拒", name)
			assert.Equal(t, "params-bear-high-v7", decision.Pack.Version, "%s：必须用声明的兜底包", name)
			assert.True(t, decision.Fallback,
				"%s：兜底必须标成兜底 —— 否则「不知道」又一次被伪装成「用了安全的那套」", name)
			assert.Equal(t, PackSourceFallback, decision.PackSource(),
				"%s：取数来源必须是 fallback:on_unknown，不能与 routing:regime 混同", name)
			assert.NotEmpty(t, decision.FallbackReason, "%s：兜底必须写明为什么要兜底", name)
		}

		// 能判出来的状态仍走判定，不许因为配了兜底就一律兜底。
		steady, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.NoError(t, err)
		assert.False(t, steady.Fallback, "状态可判时必须按状态取包")
		assert.Equal(t, PackSourceRegime, steady.PackSource())
		assert.Equal(t, "params-bull-low-v3", steady.Pack.Version)

		// 兜底只接「不可判」，不接「映射缺项」：缺项是配置错，兜底盖住等于让错配一直躺着。
		_, err = table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "high"})
		require.Error(t, err, "配了兜底也不能吞掉映射缺项")
		assert.True(t, errors.Is(err, ErrRegimeNotMapped))
	})

	t.Run("装配期拒绝歧义（重复键 / 重复版本 / 空版本 / 空表 / 非法状态 / 兜底包不存在）", func(t *testing.T) {
		_, err := NewRegimeRoutingTable(nil, RejectUnknownRegime)
		require.Error(t, err, "空表不是「都能路由」")

		dup := append(fixturePacks(), fixturePacks()[0])
		_, err = NewRegimeRoutingTable(dup, RejectUnknownRegime)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "多个参数包", "同一状态多套包必须拒（歧义不猜）")

		noVersion := fixturePacks()
		noVersion[0].Version = ""
		_, err = NewRegimeRoutingTable(noVersion, RejectUnknownRegime)
		require.Error(t, err)

		badRegime := fixturePacks()
		badRegime[0].Regime = RegimeKey{Trend: "bull", Volatility: ""}
		_, err = NewRegimeRoutingTable(badRegime, RejectUnknownRegime)
		require.Error(t, err, "包声明的状态非法即装配失败")

		// 兜底按版本寻址 ⇒ 版本被复用即歧义，装配期就得拒。
		dupVersion := fixturePacks()
		dupVersion[1].Version = dupVersion[0].Version
		_, err = NewRegimeRoutingTable(dupVersion, RejectUnknownRegime)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "版本", "版本重复必须拒")

		// 兜底指向一个不存在的包 = 没有兜底；不能等到运行期才发现。
		_, err = NewRegimeRoutingTable(fixturePacks(), FallbackToPack("params-typo-v0"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "params-typo-v0", "必须点名写错的兜底版本")
		assert.Contains(t, err.Error(), "params-bear-high-v7", "必须列出可用的版本，便于改正")
	})

	t.Run("on_unknown 配置面：空值算配置错，reject 与包版本各自解析", func(t *testing.T) {
		_, err := ParseUnknownRegimePolicy("  ")
		require.Error(t, err, "空值不是默认 reject —— 静默按 reject 会让人以为兜底生效了")

		reject, err := ParseUnknownRegimePolicy(" REJECT ")
		require.NoError(t, err)
		assert.Equal(t, RejectUnknownRegime, reject)
		assert.Equal(t, "reject", reject.String())

		fallback, err := ParseUnknownRegimePolicy("params-sideways-medium-v1")
		require.NoError(t, err)
		assert.Equal(t, "params-sideways-medium-v1", fallback.PackVersion)
		assert.Equal(t, "params-sideways-medium-v1", fallback.String())
	})

	t.Run("路由结果是只读快照：改它不得改到表", func(t *testing.T) {
		table := newFixtureTable(t)

		decision, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.NoError(t, err)
		decision.Pack.Params["max_position_weight"] = 0.99

		again, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.NoError(t, err)
		assert.InDelta(t, 0.20, again.Pack.Params["max_position_weight"], 1e-12,
			"表内参数被调用方改坏 = 同一状态两次路由拿到不同包")
	})
}
