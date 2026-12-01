package risk

// V-42.P4 的判据：闸门顺序是契约。
//
// 三条必须真的能红的判据：
//  1. 顺序（或渲染规则）被改 ⇒ `TestGateOrderGolden` 的字面量对不上；
//  2. 只改版本号不改 hash（或只改 hash 不改版本号）⇒ `RequireGateOrder` 拒；
//  3. 适用集被悄悄删门 ⇒ `TestGatePresetGolden` 红（删门必须在 ADR 里留台账）。

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGateOrderGolden 钉死顺序身份：调换/增删任何一道门，这里必红。
func TestGateOrderGolden(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "gate-order-v1", GateOrderVersion,
		"改顺序必须同时升版本号；版本号是审计上的「哪一版顺序」")

	wantRender := strings.Join([]string{
		"veto/freshness@0",
		"veto/breaker@1",
		"veto/cooldown@2",
		"clip/turnover@3",
		"clip/bounds@4",
		"clip/liquidity@5",
	}, "\n")
	assert.Equal(t, wantRender, RenderGateOrder(),
		"渲染规则写死：class/gate@position，换行连接，无空格无尾随换行")

	// hash 是对「版本 + 渲染」的 sha256；任何一项变了这里就对不上。
	assert.Equal(t, gateOrderGoldenHash, GateOrderHash(), "闸门顺序的内容摘要变了 —— 顺序/渲染/版本被改过")
}

// gateOrderGoldenHash 是 2026-12-01 交付时的顺序摘要。
//
// 它变红只有两种正当理由：①顺序/渲染规则真的改了（必须同时升 `GateOrderVersion`
// 并在 ADR 里写「为什么改」）；②版本号没升却改了顺序 —— 那是缺陷，不是升级。
const gateOrderGoldenHash = "ab3784bab9170f1e56c14838882d22d6289a1eaf9fba889e3442534589bb8328"

// TestGateOrderAllPairSwapsDetected 证明「调换任意两道」都会被摘要检出：
// 位置与顺序都进渲染，所以同集合不同顺序不可能得到同一个 hash。
// 覆盖全部 C(6,2)=15 组对（不是抽样七组）。
func TestGateOrderAllPairSwapsDetected(t *testing.T) {
	t.Parallel()

	golden := GateOrderHash()
	lines := strings.Split(RenderGateOrder(), "\n")
	require.Len(t, lines, len(GateOrderSteps()))

	pairs := 0
	for i := 0; i < len(lines); i++ {
		for j := i + 1; j < len(lines); j++ {
			mutated := append([]string(nil), lines...)
			mutated[i], mutated[j] = mutated[j], mutated[i]
			want := strings.Join(mutated, "\n")
			assert.NotEqual(t, golden, sha256Hex(GateOrderVersion+"\n"+want),
				"调换 %d↔%d 后摘要必须变（否则顺序不是契约）", i, j)
			pairs++
		}
	}
	assert.Equal(t, len(lines)*(len(lines)-1)/2, pairs, "必须覆盖全部两两组合")
}

// TestRequireGateOrderRejectsMismatch：旧版本/旧 hash 一律「不可比」，不是「重试一下」。
func TestRequireGateOrderRejectsMismatch(t *testing.T) {
	t.Parallel()

	require.NoError(t, RequireGateOrder(GateOrderVersion, GateOrderHash()))

	cases := []struct {
		name    string
		version string
		hash    string
	}{
		{"版本不一致（旧 run）", "gate-order-v0", GateOrderHash()},
		{"hash 不一致（版本没换但顺序改了）", GateOrderVersion, strings.Repeat("0", 64)},
		{"版本缺失", "", GateOrderHash()},
		{"hash 缺失", GateOrderVersion, ""},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			err := RequireGateOrder(tc.version, tc.hash)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrGateOrderIncomparable), "必须是可判定的「不可比」：%v", err)
			assert.Contains(t, err.Error(), "不可比")
		})
	}
}

// TestGatePresetGolden 钉死「订单来源 → 适用闸门集」。
//
// 删/加一道门不是改数组：这里逐条比对适用集与不适用原因，改动即红；真要改，
// 必须在 ADR `docs/design/adr-046-amendment-gate-order.md` 里写台账与裁决依据。
func TestGatePresetGolden(t *testing.T) {
	t.Parallel()

	strategyRun := StrategyRunPreset()
	require.NoError(t, strategyRun.Validate())
	assert.Equal(t, SourceStrategyRun, strategyRun.Source)
	assert.Empty(t, strategyRun.NotEvaluated, "策略 run 六道门全适用，不得有「不适用」条目")
	var strategyGates []Gate
	for _, step := range strategyRun.Applicable {
		strategyGates = append(strategyGates, step.Gate)
	}
	assert.Equal(t, []Gate{GateFreshness, GateBreaker, GateCooldown, GateTurnover, GateBounds, GateLiquidity},
		strategyGates, "策略 run 的适用集被改过（顺序须与整链一致）")

	manual := ManualOrderPreset()
	require.NoError(t, manual.Validate())
	assert.Equal(t, SourceManualOrder, manual.Source)
	var manualGates []Gate
	for _, step := range manual.Applicable {
		manualGates = append(manualGates, step.Gate)
	}
	// 2026-12-01：硬边界门接线（输入腿已在场），其余五道仍缺触发源。
	assert.Equal(t, []Gate{GateBounds}, manualGates,
		"手工单今天只有硬边界能真判；再给一道开适用必须同时接上触发源与判据（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES）")
	require.Len(t, manual.NotEvaluated, len(GateOrderSteps())-len(manual.Applicable),
		"每一道未适用的门都要写明为什么没评估")
	for _, step := range GateOrderSteps() {
		if step.Gate == GateBounds {
			assert.Empty(t, manual.NotEvaluated[step.Gate], "已适用的门不得再写「不适用」原因")
			continue
		}
		reason := manual.NotEvaluated[step.Gate]
		assert.NotEmpty(t, strings.TrimSpace(reason), "%s 缺少不适用原因 —— 缺省不得等于跳过", step.Gate)
		assert.Contains(t, reason, "CORE-V2-W5-V42-MANUAL-ORDER-SOURCES",
			"%s 的不适用原因必须点名 P0 前置单（补触发源，不补默认值）", step.Gate)
	}
}

// TestGatePresetValidateRejectsIncompleteDeclaration：漏写原因 / 重排 / 未知来源都要红。
func TestGatePresetValidateRejectsIncompleteDeclaration(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		preset GatePreset
	}{
		{
			name: "漏写某道门的原因（缺省不得等于跳过）",
			preset: GatePreset{
				Source:       SourceManualOrder,
				Applicable:   nil,
				NotEvaluated: map[Gate]string{GateFreshness: "没有预测输入（P0 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES）"},
			},
		},
		{
			name: "适用集重排顺序",
			preset: GatePreset{
				Source: SourceStrategyRun,
				Applicable: []GateStep{
					{Class: GateClassVeto, Gate: GateBreaker, Position: 1},
					{Class: GateClassVeto, Gate: GateFreshness, Position: 0},
				},
				NotEvaluated: map[Gate]string{
					GateCooldown: "x", GateTurnover: "x", GateBounds: "x", GateLiquidity: "x",
				},
			},
		},
		{
			name:   "未知来源",
			preset: GatePreset{Source: "unknown_source"},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			assert.Error(t, tc.preset.Validate())
		})
	}

	_, err := PresetFor("unknown_source")
	assert.Error(t, err, "认不出来源不得默认全适用")
}

// TestEvaluateFollowsSingleSourceOrder 证明执行顺序真的来自 `GateOrderSteps()`。
func TestEvaluateFollowsSingleSourceOrder(t *testing.T) {
	t.Parallel()

	chain, req := freshStrategyChain(t)
	decision, err := chain.Evaluate(req)
	require.NoError(t, err)
	require.Len(t, decision.Gates, len(GateOrderSteps()))

	for i, step := range GateOrderSteps() {
		assert.Equal(t, step.Gate, decision.Gates[i].Gate, "第 %d 道门与唯一顺序源不一致", i)
		assert.Equal(t, step.Position, decision.Gates[i].Position)
		assert.Equal(t, step.Class, decision.Gates[i].Class)
	}
	assert.Equal(t, GateOrderVersion, decision.GateOrderVersion)
	assert.Equal(t, GateOrderHash(), decision.GateOrderHash)
	assert.True(t, decision.Allowed, "全部通过的请求必须放行：%s", decision.Reason)
}

func freshStrategyChain(t *testing.T) (*OrderChain, OrderChainRequest) {
	t.Helper()
	chain, err := NewOrderChain(OrderChainConfig{
		Bounds:                clipperBounds(),
		Freshness:             FreshnessConfig{MaxAge: 48 * time.Hour},
		Cooldown:              CooldownConfig{Scope: CooldownScopeSymbol, Window: 3},
		Breaker:               drawdownOnly(0.2),
		TurnoverDailyFraction: 0.5,
	})
	require.NoError(t, err)
	require.NoError(t, chain.Budget().Reset(day(2026, 12, 1), 1e7))
	return chain, OrderChainRequest{
		Source:       SourceStrategyRun,
		Symbol:       "600000.SH",
		Strategy:     "test",
		TargetWeight: 0.05,
		Leverage:     1,
		Price:        10,
		Equity:       1e7,
		ADT:          1e9,
		// 流动性门记 pass 必须说得出「哪一天的 ADT」：fixture 显式给基准日。
		ADTAsOf: day(2026, 12, 1),
		Freshness: FreshnessObservation{
			PredictionAsOf: day(2026, 12, 1).Add(9 * time.Hour),
			MarketDataAsOf: day(2026, 12, 1).Add(9*time.Hour + 25*time.Minute),
			DecisionTime:   day(2026, 12, 1).Add(9*time.Hour + 30*time.Minute),
		},
	}
}

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// sha256Hex 与服务端 `GateOrderHash` 同一算法（测试侧独立重算，避免「用被测函数证被测函数」）。
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
