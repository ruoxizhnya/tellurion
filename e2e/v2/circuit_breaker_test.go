package v2

// E-V36-3（I-V36.P6）恢复演练：**触发 → 接管 → 确认 → 恢复**。
//
// 判据入口：`go test ./e2e/v2 -run TestCircuitBreakerRecovery -v`（设计 §3 归类 X：
// 判据在 e2e 包内，按 `[T]` 登记）。
//
// 为什么不满足于「熔断器能触发」：接管之后**能不能安全退出**才是运营风险所在。
// 这条演练四件事：
//  1. 触发后防火墙拒绝新开仓（Gate=breaker），且保护性减仓仍放行；
//  2. 回撤收敛**不**自动解除（自动解除等于没有接管）；
//  3. 解除必须显式且带理由（无恢复证据不得解除）；
//  4. 恢复后系统回到「能开仓」状态，且能再次被同一状态机接管（不是一次性闸门）。

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
)

func TestCircuitBreakerRecovery(t *testing.T) {
	fw := newFirewall(t)
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// ── 触发前：正常意图放行 ──────────────────────────────────────
	decision, err := fw.Admit(firewallReq())
	require.NoError(t, err)
	require.True(t, decision.Allowed, "接管前的正常意图应放行：%s", decision.Reason)

	// ── ① 触发：回撤 12% ≥ 阈值 10% ───────────────────────────────
	require.NoError(t, fw.Breaker().Observe(risk.BreakerInput{
		Date: day, Equity: 8.8e6, Drawdown: 0.12,
	}))
	require.True(t, fw.Breaker().Tripped())

	decision, err = fw.Admit(firewallReq())
	require.NoError(t, err)
	assert.False(t, decision.Allowed, "接管后新开仓必须被拒")
	assert.Equal(t, risk.GateBreaker, decision.Gate, "拒绝必须点名熔断闸门")
	assert.NotEmpty(t, decision.Reason)

	// ── ② 接管：减仓仍放行（把止损锁住 = 风控制造风险）───────────────
	require.NoError(t, fw.AdmitReduce(), "接管期间保护性减仓必须放行")

	// ── ③ 回撤收敛不自动解除 ─────────────────────────────────────
	require.NoError(t, fw.Breaker().Observe(risk.BreakerInput{
		Date: day.AddDate(0, 0, 1), Equity: 1e7, Drawdown: 0,
	}))
	require.True(t, fw.Breaker().Tripped(), "回撤回到 0 也不得自动解除")
	decision, err = fw.Admit(firewallReq())
	require.NoError(t, err)
	assert.False(t, decision.Allowed)

	// ── ④ 确认：无理由不得解除 ───────────────────────────────────
	require.Error(t, fw.Breaker().Release(""), "无恢复证据不得解除")
	require.True(t, fw.Breaker().Tripped())

	// ── ⑤ 恢复：显式解除 + 理由 ⇒ 回到可开仓 ─────────────────────
	require.NoError(t, fw.Breaker().Release("演练：确认仓位已降至上限内，复盘完成"))
	require.False(t, fw.Breaker().Tripped())

	decision, err = fw.Admit(firewallReq())
	require.NoError(t, err)
	require.True(t, decision.Allowed, "恢复后应能再次开仓：%s", decision.Reason)

	// ── ⑥ 可重复：同一状态机能再次接管（不是一次性闸门）─────────────
	require.NoError(t, fw.Breaker().Observe(risk.BreakerInput{
		Date: day.AddDate(0, 0, 2), Equity: 8.5e6, Drawdown: 0.15,
	}))
	require.True(t, fw.Breaker().Tripped())
	decision, err = fw.Admit(firewallReq())
	require.NoError(t, err)
	assert.False(t, decision.Allowed, "再次触发必须再次接管")
	assert.Equal(t, risk.GateBreaker, decision.Gate)
}
