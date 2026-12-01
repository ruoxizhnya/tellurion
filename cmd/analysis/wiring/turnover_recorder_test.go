package wiring

// V-35.P3：换手记账装配的判据（未配置 ≠ 无约束；配置非法 ≠ 静默截断）。
//
// 这里只钉**装配决策**：未配置不接线、配了非法就拒启动、配了合法才接线。
// 「成交真的写进了 quant.turnover_budget_fills」由 pkg/backtest 的真库用例
// （turnover_recorder_db_test.go）负责 —— 本文件不冒充那条证据。

import (
	"bytes"
	"testing"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	"tellurion/pkg/storage"
)

func TestAttachTurnoverRecorderUnsetDoesNotWire(t *testing.T) {
	var logs bytes.Buffer
	eng := newTestEngine(t, zerolog.New(&logs))

	require.NoError(t, AttachTurnoverRecorder(eng, viper.New(), &storage.PostgresStore{}, zerolog.New(&logs)))

	_, ok := eng.TurnoverRecorderConfig()
	assert.False(t, ok, "未配置当日换手比例 ⇒ 不接线（没有额度口径就不开日账）")
	assert.Contains(t, logs.String(), "换手记账不接线")
	assert.Contains(t, logs.String(), "未配置")
}

func TestAttachTurnoverRecorderRejectsInvalidFraction(t *testing.T) {
	t.Run("显式 0 ⇒ 拒启动（0 不是「不限」）", func(t *testing.T) {
		v := viper.New()
		v.Set(turnoverDailyFractionKey, 0)
		eng := newTestEngine(t, zerolog.Nop())
		err := AttachTurnoverRecorder(eng, v, &storage.PostgresStore{}, zerolog.Nop())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "(0,1]")
	})

	t.Run("> 1 ⇒ 拒启动（账本契约域）", func(t *testing.T) {
		v := viper.New()
		v.Set(turnoverDailyFractionKey, 2.0)
		eng := newTestEngine(t, zerolog.Nop())
		err := AttachTurnoverRecorder(eng, v, &storage.PostgresStore{}, zerolog.Nop())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "(0,1]")
	})
}

func TestAttachTurnoverRecorderWiresValidFraction(t *testing.T) {
	v := viper.New()
	v.Set(turnoverDailyFractionKey, 0.3)
	eng := newTestEngine(t, zerolog.Nop())

	require.NoError(t, AttachTurnoverRecorder(eng, v, &storage.PostgresStore{}, zerolog.Nop()))

	cfg, ok := eng.TurnoverRecorderConfig()
	require.True(t, ok, "配置合法 ⇒ 必须接线")
	assert.Equal(t, 0.3, cfg.DailyFraction)
	assert.Equal(t, turnoverBacktestOpenedBy, cfg.OpenedBy)
	assert.Equal(t, backtest.TurnoverRunAccountPrefix, "backtest:")
}

func TestAttachTurnoverRecorderRejectsMissingDependencies(t *testing.T) {
	v := viper.New()
	v.Set(turnoverDailyFractionKey, 0.3)

	require.Error(t, AttachTurnoverRecorder(nil, v, &storage.PostgresStore{}, zerolog.Nop()),
		"引擎为 nil ⇒ 装配失败")

	eng := newTestEngine(t, zerolog.Nop())
	err := AttachTurnoverRecorder(eng, v, nil, zerolog.Nop())
	require.Error(t, err, "没有账本落库端口 ⇒ 拒绝装配（内存里累计不是当日已用）")
	assert.Contains(t, err.Error(), "store")
}
