package risk

// 冷静期门在手工单上的接线判据（2026-12-01 接线）。
//
// 与熔断门同一套纪律，但结论不同：冷静期**不依赖权益曲线**，完全由持久化状态行 +
// 放行记录决定，所以「查清了没在冷却」是一次真裁决（clear 记 pass）。
//
//   - 冷却键存在且 active（未到期）⇒ reject，理由点名解冻日与触发理由；
//   - 状态读不到 / unknown ⇒ reject（未知不是未冷却）；
//   - 明确 clear（无记录 / 已解除 / 窗口已到期）⇒ pass；
//   - 声明适用却只挂了内存状态机 ⇒ 装配错误（冷启动空表会把库里的冷却读成 clear）。
//
// 破坏方式（都必须红）：把 clear 记成 reject 或 not_evaluated、把 unknown 折成
// clear/pass、把内存空表当成 clear、把已到期的窗口读成仍在冷却。

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// manualChainWithCooldown 装配一条「硬边界 + 冷静期（持久化读面）」的手工单链。
// 夹具复用 `cooldown_persist_test.go` 的 `fakeCooldownStore`（可注入 active/读失败）。
func manualChainWithCooldown(t *testing.T, store CooldownStore) *OrderChain {
	t.Helper()
	preset, err := ManualOrderPresetWith(GateCooldown)
	require.NoError(t, err)
	chain, err := NewOrderChain(OrderChainConfig{
		Bounds:             clipperBounds(),
		PersistentCooldown: newTestPersistentCooldown(t, store),
		Presets:            []GatePreset{preset},
	})
	require.NoError(t, err)
	return chain
}

// manualCooldownRequest 是手工单请求 + 决策时刻（冷静期按它算「今天」）。
func manualCooldownRequest() OrderChainRequest {
	req := manualRequest()
	req.Freshness = FreshnessObservation{DecisionTime: cooldownTestToday.Add(9 * time.Hour)}
	return req
}

// activeCooldownRecord 是一条库里仍在冷却的记录（直到 until 日）。
func activeCooldownRecord(until time.Time) CooldownRecord {
	return CooldownRecord{
		Scope:           cooldownTestScope,
		Key:             cooldownTestKey,
		Active:          true,
		TriggeredAt:     cooldownTestAsOf,
		TriggerReason:   "窗口[2026-12-01,2026-12-01] 1 笔已实现合计 -40000.00 元 = 400.00 bps（阈值 300.00 bps），越线 ⇒ 触发冷却 3 个交易日",
		UntilTradingDay: until,
		LossBps:         400,
		ThresholdBps:    300,
		Samples:         1,
		PolicyVersion:   "cooldown-loss-window-v1",
	}
}

func TestManualOrderCooldownGate(t *testing.T) {
	t.Parallel()

	t.Run("冷却键 active ⇒ reject，理由点名解冻日与触发理由", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		store.records[cooldownTestScope+"/"+cooldownTestKey] =
			activeCooldownRecord(cooldownTestToday.AddDate(0, 0, 2))
		decision, err := manualChainWithCooldown(t, store).Evaluate(manualCooldownRequest())
		require.NoError(t, err)

		assert.False(t, decision.Allowed, "冷却中的键必须拒绝新开仓/加仓")
		assert.Equal(t, GateCooldown, decision.Gate)
		assert.Contains(t, decision.Reason, "冷静期")
		assert.Contains(t, decision.Reason, "解冻日")
		assert.Contains(t, decision.Reason, "触发理由", "必须说清凭什么冷的，而不是只说「在冷却」")
		assert.Equal(t, ChainVerdictRejected, decision.Verdict())
	})

	t.Run("状态读不到 ⇒ reject（未知不是未冷却）", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		store.failLoad = errors.New("connection refused")
		decision, err := manualChainWithCooldown(t, store).Evaluate(manualCooldownRequest())
		require.NoError(t, err)

		assert.False(t, decision.Allowed, "读不到状态不得当成「没在冷却」")
		assert.Equal(t, GateCooldown, decision.Gate)
		assert.Contains(t, decision.Reason, "读不到")
		assert.Contains(t, decision.Reason, "未知不是未冷却")
	})

	t.Run("active 记录缺解冻日 ⇒ reject（剩余窗口不可判）", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		store.records[cooldownTestScope+"/"+cooldownTestKey] = CooldownRecord{
			Scope: cooldownTestScope, Key: cooldownTestKey, Active: true,
			TriggeredAt: cooldownTestAsOf, TriggerReason: "缺解冻日的坏记录",
		}
		decision, err := manualChainWithCooldown(t, store).Evaluate(manualCooldownRequest())
		require.NoError(t, err)

		assert.False(t, decision.Allowed)
		assert.Equal(t, GateCooldown, decision.Gate)
		assert.Contains(t, decision.Reason, "未知", "缺解冻日 = 剩余窗口不可判，不得当成没在冷却")
	})

	t.Run("明确 clear（无记录）⇒ pass，reason 点名读自持久化", func(t *testing.T) {
		t.Parallel()

		decision, err := manualChainWithCooldown(t, newFakeCooldownStore()).Evaluate(manualCooldownRequest())
		require.NoError(t, err)

		assert.True(t, decision.Allowed, "库里没有冷却记录 = 查清了没在冷却：%s", decision.Reason)
		cooldown, ok := decision.Assessment(GateCooldown)
		require.True(t, ok)
		assert.Equal(t, GateStatusPass, cooldown.Status)
		assert.Contains(t, cooldown.Reason, "持久化", "pass 必须能追溯「读的是哪一份真相」")
		assert.Contains(t, cooldown.Reason, "没有", "理由要写清「库里没有这条记录」，而不是空着")

		// 计数：硬边界 + 冷静期 = 2；其余四道（新鲜度/熔断/换手/流动性）未评估。
		evaluated, notEvaluated := 0, 0
		for _, gate := range decision.Gates {
			switch gate.Status {
			case GateStatusPass, GateStatusReject:
				evaluated++
			case GateStatusNotEvaluated:
				notEvaluated++
			}
		}
		assert.Equal(t, 2, evaluated)
		assert.Equal(t, 4, notEvaluated)
	})

	t.Run("已解除的键 ⇒ pass，理由带最近一次解除", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		record := activeCooldownRecord(cooldownTestToday.AddDate(0, 0, 2))
		record.Active = false
		record.LastReleasedAt = cooldownTestToday
		record.LastReleasedBy = "ops"
		record.LastReleaseReason = "复核后提前放行"
		record.LastReleaseKind = CooldownReleaseManual
		store.records[cooldownTestScope+"/"+cooldownTestKey] = record

		decision, err := manualChainWithCooldown(t, store).Evaluate(manualCooldownRequest())
		require.NoError(t, err)

		cooldown, ok := decision.Assessment(GateCooldown)
		require.True(t, ok)
		assert.Equal(t, GateStatusPass, cooldown.Status)
		assert.Contains(t, cooldown.Reason, "解除")
		assert.Contains(t, cooldown.Reason, "ops")
	})

	t.Run("已到期的 active 行 ⇒ pass（到期不是仍在冷却）", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		store.records[cooldownTestScope+"/"+cooldownTestKey] =
			activeCooldownRecord(cooldownTestToday.AddDate(0, 0, -1))

		decision, err := manualChainWithCooldown(t, store).Evaluate(manualCooldownRequest())
		require.NoError(t, err)

		cooldown, ok := decision.Assessment(GateCooldown)
		require.True(t, ok)
		assert.Equal(t, GateStatusPass, cooldown.Status,
			"解冻日已过就是到期；把到期读成「仍在冷却」会让冷却只能靠重启解除")
		assert.Contains(t, cooldown.Reason, "到期")
	})

	t.Run("别的标的在冷却不影响本单", func(t *testing.T) {
		t.Parallel()

		store := newFakeCooldownStore()
		other := activeCooldownRecord(cooldownTestToday.AddDate(0, 0, 2))
		other.Key = "000001.SZ"
		store.records[cooldownTestScope+"/"+other.Key] = other

		decision, err := manualChainWithCooldown(t, store).Evaluate(manualCooldownRequest())
		require.NoError(t, err)

		cooldown, ok := decision.Assessment(GateCooldown)
		require.True(t, ok)
		assert.Equal(t, GateStatusPass, cooldown.Status)
	})

	t.Run("没有决策时刻 ⇒ reject（无法判断是否已过解冻日）", func(t *testing.T) {
		t.Parallel()

		req := manualRequest() // 不带 Freshness.DecisionTime
		decision, err := manualChainWithCooldown(t, newFakeCooldownStore()).Evaluate(req)
		require.NoError(t, err)

		assert.False(t, decision.Allowed, "算不出「今天」时不得放行")
		assert.Equal(t, GateCooldown, decision.Gate)
		assert.Contains(t, decision.Reason, "决策时刻")
	})

	t.Run("声明适用却只挂了内存状态机 ⇒ 装配错误（不是 clear）", func(t *testing.T) {
		t.Parallel()

		preset, err := ManualOrderPresetWith(GateCooldown)
		require.NoError(t, err)
		chain, err := NewOrderChain(OrderChainConfig{
			Bounds:   clipperBounds(),
			Cooldown: CooldownConfig{Scope: CooldownScopeSymbol, Window: 3},
			Presets:  []GatePreset{preset},
		})
		require.NoError(t, err)

		_, evalErr := chain.Evaluate(manualCooldownRequest())
		require.Error(t, evalErr, "冷启动空表会被读成 clear，必须按装配错误拒绝（503）")
		assert.Contains(t, evalErr.Error(), "没接线不等于查过")
	})

	t.Run("内存状态机与持久化读面同时配置 ⇒ 装配错误", func(t *testing.T) {
		t.Parallel()

		_, err := NewOrderChain(OrderChainConfig{
			Bounds:             clipperBounds(),
			Cooldown:           CooldownConfig{Scope: CooldownScopeSymbol, Window: 3},
			PersistentCooldown: newTestPersistentCooldown(t, newFakeCooldownStore()),
		})
		require.Error(t, err, "同一道门不许有两个真相源")
		assert.True(t, strings.Contains(err.Error(), "两个真相源"))
	})
}

// TestManualOrderPresetWithCooldown 钉死扩门后的适用集：只多冷静期一道，顺序取整链。
func TestManualOrderPresetWithCooldown(t *testing.T) {
	t.Parallel()

	preset, err := ManualOrderPresetWith(GateCooldown)
	require.NoError(t, err)
	require.NoError(t, preset.Validate())

	var gates []Gate
	for _, step := range preset.Applicable {
		gates = append(gates, step.Gate)
	}
	assert.Equal(t, []Gate{GateCooldown, GateBounds}, gates, "顺序必须与整链一致（冷静期在边界之前）")
	assert.Empty(t, preset.NotEvaluated[GateCooldown], "已适用的门不得再写「不适用」")
	require.Len(t, preset.NotEvaluated, len(GateOrderSteps())-2)
	for _, gate := range []Gate{GateFreshness, GateBreaker, GateTurnover, GateLiquidity} {
		assert.Contains(t, preset.NotEvaluated[gate], "CORE-V2-W5-V42-MANUAL-ORDER-SOURCES",
			"%s 的不适用原因必须仍点名 P0 前置单", gate)
	}
}
