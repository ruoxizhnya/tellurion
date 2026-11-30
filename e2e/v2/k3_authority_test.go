package v2

// E-V44-1 · 事件引擎腿（I-V44.P3）：**K3 权威门**。
//
// 判据入口：`go test ./e2e/v2 -run TestK3Authority -v`（设计 §I-V44.P3 / §3）。
// 失败条件：非权威引擎悄悄出数、旧引擎产物被标成权威、同一 run 混用两引擎指标。
//
// 与 `pkg/backtest` 内 `TestMetricAuthority`（E-V12-5）的分工：那条钉的是**契约**
// （阶段 → 权威引擎、标签、拒绝缺口径）；本条钉的是**出数编排**（产物地位由阶段
// 推导、同一 run 单引擎、事件内核可重放是它当权威的执行前提）。两条不重复断言。

import (
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	"tellurion/pkg/event"
)

// k3Bars 是权威门用的冻结输入（两标的、两个交易日；与 K1 用同一构造器）。
func k3Bars(t *testing.T) []market.MarketBar {
	t.Helper()
	return []market.MarketBar{
		k2Bar(t, 1_700_000_000_000, "600000.SH", 10, 1e6, market.TradingStatusTrading),
		k2Bar(t, 1_700_000_000_000, "000001.SZ", 12, 1e6, market.TradingStatusTrading),
		k2Bar(t, 1_700_000_086_400, "600000.SH", 10.1, 1e6, market.TradingStatusTrading),
		k2Bar(t, 1_700_000_086_400, "000001.SZ", 11.9, 1e6, market.TradingStatusTrading),
	}
}

func TestK3Authority(t *testing.T) {
	t.Run("K3 前：日频引擎是唯一权威，事件内核只能显式双跑且产物标 reference", func(t *testing.T) {
		phase := backtest.PhaseBeforeK3

		legacyClass, err := backtest.NewMetricAuthority(backtest.EngineLegacyDailyBar, false).Class(phase)
		require.NoError(t, err)
		assert.Equal(t, backtest.ArtifactAuthoritative, legacyClass, "K3 前的权威产物来自日频引擎")

		// 事件内核在 K3 前出数：不声明双跑 ⇒ 拒绝（禁止悄悄接管）。
		_, err = backtest.NewMetricAuthority(backtest.EngineEventKernel, false).Class(phase)
		assert.Error(t, err, "K3 前事件内核不得单跑出数")

		// 声明双跑 ⇒ 允许出数，但产物只能标 reference。
		eventClass, err := backtest.NewMetricAuthority(backtest.EngineEventKernel, true).Class(phase)
		require.NoError(t, err)
		assert.Equal(t, backtest.ArtifactReference, eventClass,
			"K3 前的对照产物一律 reference，不得冒充 V1 证据")
	})

	t.Run("K3 后：事件内核是唯一权威，旧引擎产物只能标 reference", func(t *testing.T) {
		phase := backtest.PhaseAfterK3

		eventClass, err := backtest.NewMetricAuthority(backtest.EngineEventKernel, false).Class(phase)
		require.NoError(t, err)
		assert.Equal(t, backtest.ArtifactAuthoritative, eventClass)

		for _, dualRun := range []bool{false, true} {
			auth := backtest.NewMetricAuthority(backtest.EngineLegacyDailyBar, dualRun)
			if !dualRun {
				_, err := auth.Class(phase)
				assert.Error(t, err, "K3 后旧引擎未声明双跑 ⇒ 拒绝")
				continue
			}
			legacyClass, err := auth.Class(phase)
			require.NoError(t, err)
			assert.Equal(t, backtest.ArtifactReference, legacyClass,
				"K3 后旧引擎即使双跑也只能出 reference 产物")
		}

		// 「唯一权威」的可执行含义：每个阶段恰有一个引擎能产出 authoritative。
		for _, ph := range []backtest.AuthorityPhase{backtest.PhaseBeforeK3, phase} {
			n := 0
			for _, e := range []backtest.EngineStamp{backtest.EngineLegacyDailyBar, backtest.EngineEventKernel} {
				if ph.IsAuthoritative(e) {
					n++
				}
			}
			assert.Equal(t, 1, n, "阶段 %q 必须恰有一个权威引擎", ph)
		}
	})

	t.Run("同一 run 不得混用两引擎指标", func(t *testing.T) {
		phase := backtest.PhaseBeforeK3

		mixed := []backtest.MetricAuthority{
			backtest.NewMetricAuthority(backtest.EngineLegacyDailyBar, false),
			backtest.NewMetricAuthority(backtest.EngineEventKernel, true),
		}
		_, err := backtest.ValidateRunMetrics(phase, mixed)
		require.Error(t, err, "两引擎混算必须拒绝")
		assert.Contains(t, err.Error(), "不得混用")

		// 同引擎多条（例如不同口径同名指标）是允许的；返回该 run 的引擎。
		engine, err := backtest.ValidateRunMetrics(phase, []backtest.MetricAuthority{
			backtest.NewMetricAuthority(backtest.EngineLegacyDailyBar, false),
			backtest.NewMetricAuthority(backtest.EngineLegacyDailyBar, false),
		})
		require.NoError(t, err)
		assert.Equal(t, backtest.EngineLegacyDailyBar, engine)

		// 一条都没有 ⇒ 拒绝：没有声明就无法回答「这组数是谁算的」。
		_, err = backtest.ValidateRunMetrics(phase, nil)
		assert.Error(t, err)
	})

	t.Run("事件内核可重放：同一冻结输入两次 run 逐位一致（它当权威的执行前提）", func(t *testing.T) {
		bars := k3Bars(t)

		first, err := event.Run(bars)
		require.NoError(t, err)
		// 打乱到达顺序再跑一次：归并序不得依赖投递顺序（ADR-044 D3）。
		shuffled := []market.MarketBar{bars[2], bars[0], bars[3], bars[1]}
		second, err := event.Run(shuffled)
		require.NoError(t, err)

		require.Equal(t, 4, first.Events)
		require.Equal(t, first.Digest, second.Digest,
			"同一冻结输入（仅到达序不同）必须得到同一事件序摘要")
		require.NotEmpty(t, first.Digest)

		// 权威声明与可重放性必须同时成立：一方成立不能替另一方背书。
		m := backtest.NewMetricAuthority(backtest.EngineEventKernel, false)
		require.NoError(t, m.Validate(backtest.PhaseAfterK3))
		assert.Equal(t, "event_kernel", m.Labels()["engine"])
		assert.Equal(t, backtest.MetricCaliberID, m.Labels()["metric_caliber_id"])
	})
}
