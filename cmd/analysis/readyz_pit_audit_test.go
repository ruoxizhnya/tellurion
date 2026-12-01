package main

// CORE-V2-W5-V30-P6 的"可见性"腿：审计未注入时，就绪态不能报 ok。
//
// 为什么单测这两个小函数而不是起整栈：判定逻辑就在这两个函数里（engine →
// (可用, 原因) → 探针字符串），把它们钉住比"调一次 /readyz 看字段"更直接；
// 端到端形状由 main.go 的接线保证（字段名 sandbox_pit_audit）。

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/sandbox"
)

type readyzRecordingSink struct{}

func (readyzRecordingSink) Append(context.Context, sandbox.AuditRecord) error { return nil }

func readyzEngine(t *testing.T, sink sandbox.AuditSink, inject bool) *backtest.Engine {
	t.Helper()
	eng, err := backtest.NewEngine(viper.New(), marketdata.NewInMemoryProvider(), zerolog.Nop())
	require.NoError(t, err)
	if inject {
		eng.SetPITAuditSink(sink)
	}
	return eng
}

// TestPITAuditCheckExposesUnavailable 钉三态：可用 / 不可用带原因 / 回调都没传。
// 最后一态是本单最容易发生的静默降级（少传一个参数就被当成健康）。
func TestPITAuditCheckExposesUnavailable(t *testing.T) {
	cases := []struct {
		name string
		fn   func() (bool, string)
		want string
	}{
		{
			name: "可用",
			fn:   func() (bool, string) { return true, "ignored" },
			want: "ok",
		},
		{
			name: "不可用（带原因）",
			fn:   func() (bool, string) { return false, "audit sink not injected" },
			want: "unavailable: audit sink not injected",
		},
		{
			name: "不可用（原因为空也得给字）",
			fn:   func() (bool, string) { return false, "   " },
			want: "unavailable: reason not provided",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, pitAuditCheck(tc.fn))
		})
	}

	got := pitAuditCheck(nil)
	assert.Contains(t, got, "unavailable", "没传判定回调 = 审计状态未知，绝不能报 ok")
	assert.NotEqual(t, "ok", got)
}

// TestPITAuditAvailabilityReadsEngine 钉"什么算可用"：nil 引擎 / 未注入 /
// 显式塞了占位 UnavailableAuditSink 都不可用；真 sink 才 ok。
func TestPITAuditAvailabilityReadsEngine(t *testing.T) {
	available := func(eng *backtest.Engine) (bool, string) {
		return pitAuditAvailability(eng)()
	}

	ok, reason := available(nil)
	assert.False(t, ok, "引擎还没装配完不该报可用")
	assert.NotEmpty(t, reason)

	ok, reason = available(readyzEngine(t, nil, false))
	assert.False(t, ok, "未注入审计落地面")
	assert.Contains(t, reason, "not injected")

	ok, reason = available(readyzEngine(t, sandbox.UnavailableAuditSink{}, true))
	assert.False(t, ok, "占位 sink 名义上有、实际写不进去 —— 不能报 ok")
	assert.Contains(t, reason, "not injected")

	ok, _ = available(readyzEngine(t, readyzRecordingSink{}, true))
	assert.True(t, ok, "注入真实 sink 时应报可用")
}

// TestPITAuditAvailabilityOnAssembledEngine 钉装配好的引擎在探针里的读法：
// 有 sink ⇒ ok；没 sink ⇒ unavailable 开头（探针字段就取这个字符串）。
func TestPITAuditAvailabilityOnAssembledEngine(t *testing.T) {
	eng := readyzEngine(t, readyzRecordingSink{}, true)
	assert.Equal(t, "ok", pitAuditCheck(pitAuditAvailability(eng)))

	unwired := readyzEngine(t, nil, false)
	assert.Contains(t, pitAuditCheck(pitAuditAvailability(unwired)), "unavailable:")
}
