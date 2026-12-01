package risk

// I-V08.P4 / E-V08-3（core 腿）的**来源面**判据：
// `go test ./pkg/risk -run "TestRegimeRouting|TestRegimePackProvenance" -count=1`。
//
// 必须红的破坏路径（每条对应下面一个子用例）：
//  1. **只换权重不写来源** —— 参数照用、来源空着，必须拒绝（本单核心）；
//  2. 权重被改过、来源仍挂旧包（版本号还在）—— 摘要对不上必须拒绝；
//  3. 兜底不写 `fallback_reason`，或判定却写了兜底原因 —— 两种错配都必须拒绝；
//  4. `pack_source` 不是那两个字面量之一（自造来源）—— 必须拒绝。
//
// 破坏验证在独立 worktree 里做（AGENTS.md §8.4），不在共享树里改坏。

import (
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// routedFixture 取「bull|low」那一套包的路由结论（判定路径）。
func routedFixture(t *testing.T) RouteDecision {
	t.Helper()
	decision, err := newFixtureTable(t).Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
	require.NoError(t, err)
	require.False(t, decision.Fallback, "自证：这是判定路径，不是兜底")
	return decision
}

func TestRegimePackProvenance(t *testing.T) {
	t.Parallel()

	t.Run("判定路径 ⇒ 三项齐全且来源是 routing:regime", func(t *testing.T) {
		t.Parallel()

		routed, err := routedFixture(t).Routed()
		require.NoError(t, err)
		assert.Equal(t, "params-bull-low-v3", routed.Provenance.PackVersion)
		assert.Equal(t, PackSourceRegime, routed.Provenance.PackSource)
		assert.Empty(t, routed.Provenance.FallbackReason, "判定路径不得留兜底原因")
		assert.NotEmpty(t, routed.Provenance.ParamsDigest, "参数摘要必须落进来源记录")
		assert.Equal(t, 0.20, routed.Params["max_position_weight"])
	})

	t.Run("兜底路径 ⇒ 来源是 fallback:on_unknown 且写明原因", func(t *testing.T) {
		t.Parallel()

		table, err := NewRegimeRoutingTable(fixturePacks(), FallbackToPack("params-sideways-medium-v1"))
		require.NoError(t, err)
		decision, err := table.Route(nil) // 状态读不到
		require.NoError(t, err)

		routed, err := decision.Routed()
		require.NoError(t, err)
		assert.Equal(t, PackSourceFallback, routed.Provenance.PackSource, "兜底不得冒充判定")
		assert.Contains(t, routed.Provenance.FallbackReason, "nil", "兜底必须说清为什么不可判")
		assert.Equal(t, "params-sideways-medium-v1", routed.Provenance.PackVersion)
	})

	// 本单核心：参数照用、来源空着 —— 必须红。
	t.Run("只换权重不写来源 ⇒ 拒绝", func(t *testing.T) {
		t.Parallel()

		decision := routedFixture(t)
		bare := RoutedParameters{Params: decision.Pack.clampCopy().Params}
		err := bare.Validate()
		require.ErrorIs(t, err, ErrPackProvenanceIncomplete, "只有参数没有来源必须拒绝")
		assert.Contains(t, err.Error(), "pack_version")
	})

	t.Run("权重改过但来源仍挂旧包 ⇒ 拒绝", func(t *testing.T) {
		t.Parallel()

		routed, err := routedFixture(t).Routed()
		require.NoError(t, err)
		routed.Params["max_position_weight"] = 0.35 // 手调权重，来源没动
		err = routed.Validate()
		require.ErrorIs(t, err, ErrPackProvenanceMismatch,
			"版本号还在、权重已换，比「没写来源」更隐蔽，也必须红")
	})

	t.Run("来源与原因错配 ⇒ 拒绝", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name string
			mut  func(*PackProvenance)
		}{
			{"兜底不写原因", func(p *PackProvenance) {
				p.PackSource = PackSourceFallback
			}},
			{"判定却写兜底原因", func(p *PackProvenance) {
				p.FallbackReason = "regime 为 nil"
			}},
			{"来源自造", func(p *PackProvenance) {
				p.PackSource = "routing:manual"
			}},
			{"缺版本", func(p *PackProvenance) {
				p.PackVersion = " "
			}},
			{"缺参数摘要", func(p *PackProvenance) {
				p.ParamsDigest = ""
			}},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()

				routed, err := routedFixture(t).Routed()
				require.NoError(t, err)
				c.mut(&routed.Provenance)
				require.ErrorIs(t, routed.Validate(), ErrPackProvenanceIncomplete)
			})
		}
	})

	t.Run("空参数不是「用默认值」", func(t *testing.T) {
		t.Parallel()

		routed, err := routedFixture(t).Routed()
		require.NoError(t, err)
		routed.Params = nil
		routed.Provenance.ParamsDigest = packParamsDigest(routed.Params)
		require.ErrorIs(t, routed.Validate(), ErrPackProvenanceIncomplete)
	})

	t.Run("零值 RouteDecision 不得伪装成有来源", func(t *testing.T) {
		t.Parallel()

		_, err := RouteDecision{}.Routed()
		require.ErrorIs(t, err, ErrPackProvenanceIncomplete,
			"没走过 Route 的结论必须是红，不能得到一条「来源为空但格式合法」的记录")
	})

	t.Run("响应是快照：改拿到的参数不得改到路由表", func(t *testing.T) {
		t.Parallel()

		table := newFixtureTable(t)
		decision, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.NoError(t, err)
		routed, err := decision.Routed()
		require.NoError(t, err)

		routed.Params["max_position_weight"] = 0.99
		again, err := table.Route(&cdom.MarketRegime{Trend: "bull", Volatility: "low"})
		require.NoError(t, err)
		assert.Equal(t, 0.20, again.Pack.Params["max_position_weight"])
	})
}
