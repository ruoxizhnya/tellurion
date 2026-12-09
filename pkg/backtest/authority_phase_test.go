package backtest

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestParseAuthorityPhase(t *testing.T) {
	cases := []struct {
		raw     string
		want    AuthorityPhase
		wantErr string
	}{
		{raw: "", want: PhaseBeforeK3},
		{raw: "k3_before", want: PhaseBeforeK3},
		{raw: " K3_AFTER ", want: PhaseAfterK3},
		{raw: "k3", wantErr: "未知权威阶段"},
		{raw: "after", wantErr: "未知权威阶段"},
	}
	for _, tc := range cases {
		got, err := ParseAuthorityPhase(tc.raw)
		if tc.wantErr != "" {
			require.Error(t, err, "raw=%q", tc.raw)
			require.Contains(t, err.Error(), tc.wantErr)
			continue
		}
		require.NoError(t, err, "raw=%q", tc.raw)
		require.Equal(t, tc.want, got, "raw=%q", tc.raw)
	}
}

func TestAuthorityPhaseFromConfig(t *testing.T) {
	v := viper.New()
	got, err := AuthorityPhaseFromConfig(v)
	require.NoError(t, err)
	require.Equal(t, PhaseBeforeK3, got, "未配置 = k3_before（既有生产行为）")

	v.Set("engine.authority_phase", "k3_after")
	got, err = AuthorityPhaseFromConfig(v)
	require.NoError(t, err)
	require.Equal(t, PhaseAfterK3, got)

	t.Setenv("ENGINE_AUTHORITY_PHASE", "k3_after")
	got, err = AuthorityPhaseFromConfig(viper.New())
	require.NoError(t, err)
	require.Equal(t, PhaseAfterK3, got, "未配置时必须读环境变量")

	t.Setenv("ENGINE_AUTHORITY_PHASE", "not-a-phase")
	_, err = AuthorityPhaseFromConfig(viper.New())
	require.Error(t, err)
	require.Contains(t, err.Error(), "未知权威阶段")
}

func TestEngineStampForKernel(t *testing.T) {
	legacy := []string{"", "go", "GO", "legacy_daily_bar", "nautilus"}
	for _, k := range legacy {
		got, err := EngineStampForKernel(k)
		require.NoError(t, err, "kernel=%q", k)
		require.Equal(t, EngineLegacyDailyBar, got, "kernel=%q", k)
	}
	got, err := EngineStampForKernel("event_kernel")
	require.NoError(t, err)
	require.Equal(t, EngineEventKernel, got)

	_, err = EngineStampForKernel("mystery-kernel")
	require.Error(t, err)
	require.Contains(t, err.Error(), "未知内核")
}

func TestValidateRunAuthority(t *testing.T) {
	cases := []struct {
		name      string
		phase     AuthorityPhase
		kernel    string
		wantErr   bool
		errSubstr string
	}{
		{name: "K3 前日频引擎写权威账本", phase: PhaseBeforeK3, kernel: "go"},
		{name: "K3 前未指定内核回落日频", phase: PhaseBeforeK3, kernel: ""},
		{name: "K3 前侧车账面保持可写", phase: PhaseBeforeK3, kernel: "nautilus"},
		{name: "K3 前事件内核不得悄悄接管", phase: PhaseBeforeK3, kernel: "event_kernel", wantErr: true, errSubstr: "非权威"},
		{name: "未知内核 fail-closed", phase: PhaseBeforeK3, kernel: "mystery", wantErr: true, errSubstr: "未知内核"},
		{name: "K3 后日频引擎必须被拒", phase: PhaseAfterK3, kernel: "go", wantErr: true, errSubstr: "非权威"},
		{name: "K3 后侧车也不得写权威账本", phase: PhaseAfterK3, kernel: "nautilus", wantErr: true, errSubstr: "非权威"},
		{name: "K3 后事件内核可写权威账本", phase: PhaseAfterK3, kernel: "event_kernel"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := &Engine{}
			require.NoError(t, e.SetAuthorityPhase(tc.phase))
			err := e.validateRunAuthority(tc.kernel)
			if !tc.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.True(t, strings.Contains(err.Error(), tc.errSubstr),
				"err=%q 应包含 %q", err.Error(), tc.errSubstr)
		})
	}
}

func TestSetAuthorityPhaseRejectsUnknown(t *testing.T) {
	e := &Engine{}
	require.Error(t, e.SetAuthorityPhase(AuthorityPhase("k3_maybe")))
	require.Equal(t, PhaseBeforeK3, e.AuthorityPhase(), "非法阶段不得改写当前阶段")

	require.NoError(t, e.SetAuthorityPhase(PhaseAfterK3))
	require.Equal(t, PhaseAfterK3, e.AuthorityPhase())
}

func TestWithAuthorityPhasePanicsOnUnknown(t *testing.T) {
	require.Panics(t, func() {
		WithAuthorityPhase(AuthorityPhase("k3_maybe"))(&Engine{})
	})
}
