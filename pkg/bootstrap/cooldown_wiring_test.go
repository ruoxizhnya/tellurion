package bootstrap

// V-35.P6：冷静期判据参数的**配置侧**。
//
// 这里只测解析：默认值不许漂移（不配任何键 = V-35.P5/P1 落地时的 3 / 3 / 300bps），
// 显式配错（0 / 负数）必须装配失败，而不是「悄悄按默认值跑」——后者会让
// run_spec_hash 里的判据身份与运维以为的配置不一致。

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
)

func TestCooldownWiring_Defaults(t *testing.T) {
	t.Parallel()

	p, err := cooldownWiring(viper.New())
	require.NoError(t, err)

	assert.Equal(t, 3, p.WindowDays)
	assert.Equal(t, 3, p.LossWindowDays)
	assert.InDelta(t, 300.0, p.LossThresholdBps, 1e-9)
	assert.Equal(t, risk.CooldownEquityBasisMarkToMarket, p.EquityBasis)
	assert.NoError(t, p.Validate(), "默认判据必须自洽（否则每个部署一启动就失败）")
}

func TestCooldownWiring_ConfigOverrides(t *testing.T) {
	t.Parallel()

	v := viper.New()
	v.Set(cooldownKeyWindowTradingDays, 5)
	v.Set(cooldownKeyLossWindowTradingDays, 10)
	v.Set(cooldownKeyLossThresholdBps, 250.5)

	p, err := cooldownWiring(v)
	require.NoError(t, err)

	assert.Equal(t, 5, p.WindowDays)
	assert.Equal(t, 10, p.LossWindowDays)
	assert.InDelta(t, 250.5, p.LossThresholdBps, 1e-9)

	// 配置值与生效值必须能对上：这条身份串就是进 run_spec_hash 的那一个。
	identity, err := p.Identity()
	require.NoError(t, err)
	assert.Contains(t, identity, "window=5")
	assert.Contains(t, identity, "loss_window=10")
	assert.Contains(t, identity, "threshold_bps=250.5")
}

func TestCooldownWiring_ExplicitZeroIsRejected(t *testing.T) {
	t.Parallel()

	// 显式写 0 是配错，不是「用默认值」：读 0 当默认会让 run 身份记的是 3、
	// 运维以为配的是 0。
	v := viper.New()
	v.Set(cooldownKeyWindowTradingDays, 0)
	_, err := cooldownWiring(v)
	require.Error(t, err, "显式 0 必须装配失败")

	v = viper.New()
	v.Set(cooldownKeyLossThresholdBps, 0.0)
	_, err = cooldownWiring(v)
	require.Error(t, err, "阈值 0 必须装配失败（会退化成「任何亏损都冷却」）")
}
