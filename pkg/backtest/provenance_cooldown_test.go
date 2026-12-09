package backtest

// V-35.P6：冷静期触发判据是**执行前**的 run 身份事实，不是内置常数。
//
// 两条验收腿：
//   - 参数进 run_spec_hash：同一次 run 换阈值 ⇒ 换身份（不是「结果里记了就算数」）；
//   - 配置值 / 实际生效值两侧不一致 ⇒ 红：装配期声明了判据而本 run 没造出控制器时，
//     今天会静默退回「任何一笔止损都无条件冷却」——那正是「看起来有、其实没有」。

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
)

func cooldownPolicyFixture(window, lossWindow int, bps float64) risk.CooldownTriggerPolicy {
	return risk.CooldownTriggerPolicy{
		Version:          "cooldown-loss-window-v1",
		WindowDays:       window,
		LossWindowDays:   lossWindow,
		LossThresholdBps: bps,
		EquityBasis:      risk.CooldownEquityBasisMarkToMarket,
	}
}

// TestVerifyCooldownIdentity 钉住「两侧比对」的四条分支。
func TestVerifyCooldownIdentity(t *testing.T) {
	t.Parallel()

	t.Run("两侧都为空 ⇒ 空身份（不写帧，历史 hash 不变）", func(t *testing.T) {
		t.Parallel()

		got, err := verifyCooldownIdentity(nil, nil)
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("只有配置侧 ⇒ 红", func(t *testing.T) {
		t.Parallel()

		p := cooldownPolicyFixture(3, 3, 300)
		_, err := verifyCooldownIdentity(&p, nil)
		require.Error(t, err, "声明了判据却没有生效判据 = 静默退回无条件冷却，必须红")
		assert.Contains(t, err.Error(), "没有生效判据")
	})

	t.Run("只有生效侧 ⇒ 红", func(t *testing.T) {
		t.Parallel()

		p := cooldownPolicyFixture(3, 3, 300)
		_, err := verifyCooldownIdentity(nil, &p)
		require.Error(t, err, "判据不是装配期声明的 ⇒ run 身份无法归因")
		assert.Contains(t, err.Error(), "没有配置侧")
	})

	t.Run("两侧一致 ⇒ 生效侧身份", func(t *testing.T) {
		t.Parallel()

		configured := cooldownPolicyFixture(3, 3, 300)
		effective := cooldownPolicyFixture(3, 3, 300)
		got, err := verifyCooldownIdentity(&configured, &effective)
		require.NoError(t, err)

		want, err := effective.Identity()
		require.NoError(t, err)
		assert.Equal(t, want, got, "身份串必须就是生效判据的 Identity()")
	})

	t.Run("两侧不一致 ⇒ 红且点名两侧", func(t *testing.T) {
		t.Parallel()

		configured := cooldownPolicyFixture(3, 3, 300)
		effective := cooldownPolicyFixture(3, 3, 400)
		_, err := verifyCooldownIdentity(&configured, &effective)
		require.Error(t, err)

		configuredID, idErr := configured.Identity()
		require.NoError(t, idErr)
		effectiveID, idErr := effective.Identity()
		require.NoError(t, idErr)
		assert.Contains(t, err.Error(), configuredID, "错误必须点名配置值")
		assert.Contains(t, err.Error(), effectiveID, "错误必须点名实际生效值")
	})

	t.Run("配置侧本身不可用 ⇒ 红（不是「当作没接线」）", func(t *testing.T) {
		t.Parallel()

		broken := cooldownPolicyFixture(3, 3, 300)
		broken.EquityBasis = ""
		effective := cooldownPolicyFixture(3, 3, 300)
		_, err := verifyCooldownIdentity(&broken, &effective)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "配置值")
	})
}

// cooldownProvenanceFixture 造一个「判据已装配」的引擎，并返回它这一 run 的上下文。
//
// rc 是整个用例的关键：生效侧取自 `rc.cooldownCtl.Policy()`（run 真正用来判定的
// 控制器），不是引擎上的种子 —— 种子与控制器之间正好隔着 `NewCooldownController`
// 的校验，而那一步失败今天只写一条日志。
func cooldownProvenanceFixture(
	t *testing.T,
	cooldownWindow int,
	policy *risk.CooldownTriggerPolicy,
	opts ...EngineOption,
) (*Engine, *BacktestState, []time.Time, []string, *runContext, *provenanceCapture) {
	t.Helper()

	capture := &provenanceCapture{}
	eng, state, days, pool := datasetIdentityFixture(t, append([]EngineOption{WithRunProvenanceWriter(capture)}, opts...)...)
	// cooldownWindow <= 0 ⇒ 不配冷却状态机（构造「只有判据、没有冷却机器」的现场）。
	if cooldownWindow > 0 {
		require.NoError(t, eng.SetCooldownConfig(risk.CooldownConfig{
			Scope:  risk.CooldownScopeSymbol,
			Window: cooldownWindow,
		}))
	}
	if policy != nil {
		require.NoError(t, eng.SetCooldownTriggerPolicy(*policy))
	}
	return eng, state, days, pool, newRunContext(context.Background(), eng, state.Params), capture
}

// TestRunProvenance_CooldownIdentityIsPartOfRunSpecHash 是这单的主腿：
// 判据参数必须在**执行前**就是 run 身份的一部分。
func TestRunProvenance_CooldownIdentityIsPartOfRunSpecHash(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	policy300 := cooldownPolicyFixture(3, 3, 300)
	engA, state, days, pool, rcA, capA := cooldownProvenanceFixture(t, 3, &policy300)
	require.NotNil(t, rcA.cooldownCtl, "夹具必须真的接上判据控制器（否则测的是「没判据」那条路）")
	require.NoError(t, engA.recordRunProvenance(ctx, state, days, pool, nil, rcA, zerolog.Nop()))
	hash300 := capA.last(t).RunSpecHash

	// ① 同一份判据再算一次：身份必须稳定（否则「同参复现」无从谈起）。
	engB, _, _, _, rcB, capB := cooldownProvenanceFixture(t, 3, &policy300)
	require.NoError(t, engB.recordRunProvenance(ctx, state, days, pool, nil, rcB, zerolog.Nop()))
	assert.Equal(t, hash300, capB.last(t).RunSpecHash, "同一份判据两次 run 必须同一个 run_spec_hash")

	// ② 只改阈值：run 身份必须变。改的是**判断依据**，不是记录字段。
	policy400 := cooldownPolicyFixture(3, 3, 400)
	engC, _, _, _, rcC, capC := cooldownProvenanceFixture(t, 3, &policy400)
	require.NoError(t, engC.recordRunProvenance(ctx, state, days, pool, nil, rcC, zerolog.Nop()))
	assert.NotEqual(t, hash300, capC.last(t).RunSpecHash,
		"阈值 300 → 400bps 而 run_spec_hash 不变 = 换了判据却仍是同一个 run 身份")

	// ③ 只改统计窗口：同样必须变。
	policyLossWindow := cooldownPolicyFixture(3, 5, 300)
	engD, _, _, _, rcD, capD := cooldownProvenanceFixture(t, 3, &policyLossWindow)
	require.NoError(t, engD.recordRunProvenance(ctx, state, days, pool, nil, rcD, zerolog.Nop()))
	assert.NotEqual(t, hash300, capD.last(t).RunSpecHash,
		"亏损统计窗口 3 → 5 而 run_spec_hash 不变 = 判据参数没进身份")

	// ④ 完全没接判据（旧口径路径）：身份里就没有这一帧。
	engE, _, _, _, rcE, capE := cooldownProvenanceFixture(t, 3, nil)
	require.Nil(t, rcE.cooldownCtl, "没有判据时不应该凭空造出一个控制器")
	require.NoError(t, engE.recordRunProvenance(ctx, state, days, pool, nil, rcE, zerolog.Nop()))
	assert.NotEqual(t, hash300, capE.last(t).RunSpecHash,
		"接没接判据必须是两个身份（否则「有没有判据」在留痕里看不出来）")
}

// TestRunProvenance_CooldownEffectiveDiffersFromConfigured 是「用配置侧顶替生效侧」
// 那条改坏法的对手用例：run 里实际判定用的控制器**不是**由装配期声明的那份判据
// 造出来的。
//
// 这不是假想：控制器从持久化 / 远端读回判据（`NewPersistentCooldownController`）
// 或按 run 覆写时，就会出现「配置一个、跑另一个」。此时若只记生效值，run 身份
// 会诚实地记下「跑的那份」，却没人发现它与声明的不是同一份 —— 那正是要红的。
func TestRunProvenance_CooldownEffectiveDiffersFromConfigured(t *testing.T) {
	t.Parallel()

	configured := cooldownPolicyFixture(3, 3, 300)
	other := cooldownPolicyFixture(3, 3, 500)

	eng, state, days, pool, _, capture := cooldownProvenanceFixture(t, 3, &configured)

	cd, err := risk.NewCooldownState(risk.CooldownConfig{Scope: risk.CooldownScopeSymbol, Window: 3})
	require.NoError(t, err)
	ctl, err := risk.NewCooldownController(cd, other)
	require.NoError(t, err)
	rc := &runContext{e: eng, cooldownCtl: ctl}

	err = eng.recordRunProvenance(context.Background(), state, days, pool, nil, rc, zerolog.Nop())
	require.Error(t, err, "run 实际判据与装配期声明不同 ⇒ 必须红（否则身份记的是「打算怎么判」）")
	assert.Contains(t, err.Error(), "两侧不一致")
	assert.Zero(t, capture.calls, "两侧不一致的 run 不得留痕")
}

// TestRunProvenance_CooldownConfiguredButNotEffectiveFails 钉住「静默降级 ⇒ 红」。
//
// 造法：只配判据、不配冷却状态机（`SetCooldownConfig` 没调）。这条路径**是通的**：
// `SetCooldownTriggerPolicy` 在 `cooldownCfg == nil` 时只校验判据本身，于是 run 里
// 没有冷却状态机、也就没有控制器 —— 判据白写，止损仍按旧口径无条件冷却。
// （窗口不一致那条路已在装配期被 `SetCooldownTriggerPolicy` 拒掉，这里不重复。）
func TestRunProvenance_CooldownConfiguredButNotEffectiveFails(t *testing.T) {
	t.Parallel()

	policy := cooldownPolicyFixture(3, 3, 300)
	eng, state, days, pool, rc, capture := cooldownProvenanceFixture(t, 0, &policy)
	require.Nil(t, rc.cooldownCtl, "没有冷却状态机就不该有判据控制器")

	err := eng.recordRunProvenance(context.Background(), state, days, pool, nil, rc, zerolog.Nop())
	require.Error(t, err, "声明了判据而本 run 没有生效判据 ⇒ run 必须失败，不得退回无条件冷却")
	assert.Contains(t, err.Error(), "没有生效判据")
	assert.Zero(t, capture.calls, "判据不一致的 run 连留痕都不该有 —— 它不允许被执行")
}
