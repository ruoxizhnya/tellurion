package backtest

// E-V12-5（I-V12.P5）：出数权威归属与口径戳。
//
// 判据入口：`go test ./pkg/backtest -run TestMetricAuthority -v`（设计 I-V12.P5
// 验收列）。失败条件「两套权威并行 / 非权威悄悄出数 / 缺口径」。
//
// 本用例把 ADR-044 D1/D6「同一时间只有一个权威引擎；非权威必须以显式双跑对照
// 出数」钉成可执行判据。

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMetricAuthority(t *testing.T) {
	t.Parallel()

	// ── K3 之前：日频引擎权威，事件内核只能对照 ─────────────────────
	before := PhaseBeforeK3
	assert.True(t, before.IsAuthoritative(EngineLegacyDailyBar), "K3 前 legacy 权威")
	assert.False(t, before.IsAuthoritative(EngineEventKernel), "K3 前 event 非权威")

	// 非权威引擎未声明双跑 → 拒绝（禁止悄悄接管）。
	assert.Error(t, NewMetricAuthority(EngineEventKernel, false).Validate(before),
		"事件内核在 K3 前不得悄悄出数")
	// 非权威引擎声明双跑对照 → 允许。
	assert.NoError(t, NewMetricAuthority(EngineEventKernel, true).Validate(before))
	// 权威引擎单跑 → 允许。
	assert.NoError(t, NewMetricAuthority(EngineLegacyDailyBar, false).Validate(before))

	// ── K3 之后：事件内核权威，日频引擎转为对照 ─────────────────────
	after := PhaseAfterK3
	assert.True(t, after.IsAuthoritative(EngineEventKernel), "K3 后 event 权威")
	assert.False(t, after.IsAuthoritative(EngineLegacyDailyBar), "K3 后 legacy 非权威")
	assert.NoError(t, NewMetricAuthority(EngineEventKernel, false).Validate(after))
	assert.Error(t, NewMetricAuthority(EngineLegacyDailyBar, false).Validate(after),
		"K3 后 legacy 非权威，需显式双跑")

	// ── 不并行两套权威：每阶段恰一个权威引擎 ───────────────────────
	for _, ph := range []AuthorityPhase{before, after} {
		n := 0
		for _, e := range []EngineStamp{EngineLegacyDailyBar, EngineEventKernel} {
			if ph.IsAuthoritative(e) {
				n++
			}
		}
		assert.Equal(t, 1, n, "阶段 %q 必须恰有一个权威引擎", ph)
	}

	// ── 口径戳：版本稳定、随指标打标 ───────────────────────────────
	assert.Equal(t, "ashare-metric-v1", MetricCaliberID)
	labels := NewMetricAuthority(EngineLegacyDailyBar, false).Labels()
	assert.Equal(t, "legacy_daily_bar", labels["engine"])
	assert.Equal(t, MetricCaliberID, labels["metric_caliber_id"])

	// ── 缺口径 / 未知引擎 / 未知阶段 → 拒绝 ─────────────────────────
	assert.Error(t, MetricAuthority{Engine: EngineLegacyDailyBar, CaliberID: ""}.Validate(before),
		"缺口径必须拒绝")
	assert.Error(t, MetricAuthority{Engine: "bogus", CaliberID: MetricCaliberID}.Validate(before),
		"未知引擎必须拒绝")
	assert.Error(t, NewMetricAuthority(EngineLegacyDailyBar, false).Validate("weird"),
		"未知阶段必须拒绝")
	assert.False(t, AuthorityPhase("weird").Valid())
}
