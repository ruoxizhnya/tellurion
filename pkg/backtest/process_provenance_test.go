package backtest

// V-06.P4（E-V06-1）：随机过程估计器进 provenance 的用例。
//
// 三件事各钉一条：
//   1. 参数快照必须带估计器版本 + 窗口 + 步长 + 参数，缺版本一律拒绝（「缺版本拒绝晋级」）；
//   2. 不可用状态不得携带参数（V-06.P5：不许把「没估出来」写成一组像样的数）；
//   3. 版本 / 窗口 / 参数任一变化，指纹必须变（跨版本结果不可直接比较）。

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	st "tellurion/pkg/backtest/state"
	"tellurion/pkg/risk"
)

func ouEstimateInput() ProcessEstimateInput {
	return ProcessEstimateInput{
		Estimator:        ProcessEstimatorOU,
		EstimatorVersion: ProcessEstimatorVersionOU,
		Window:           252,
		Dt:               risk.RegimeProcessDt,
		Status:           risk.RegimeEstimateOK,
		SymbolsEvaluated: 120,
		SymbolsUsable:    117,
		MeanReversion:    0.0612,
		HalfLifeDays:     11.32,
	}
}

func TestProcessProvenance(t *testing.T) {
	t.Run("可用估计带齐版本窗口参数", func(t *testing.T) {
		p, err := NewProcessEstimateProvenance(ouEstimateInput())
		require.NoError(t, err)
		assert.Equal(t, ProcessEstimatorVersionOU, p.EstimatorVersion)
		assert.Equal(t, 252, p.Window)
		assert.Equal(t, risk.RegimeProcessDt, p.Dt)
		assert.NotEmpty(t, p.KitVersion, "kit 版本必须来自构建信息（取不到记 unknown）")
		require.NoError(t, p.Validate())

		fingerprint := p.Fingerprint()
		assert.Contains(t, fingerprint, ProcessEstimatorVersionOU, "指纹必须带估计器版本")
		assert.Contains(t, fingerprint, "w=252", "指纹必须带窗口")
		assert.Contains(t, fingerprint, "theta=", "指纹必须带参数")
	})

	t.Run("缺版本拒绝晋级", func(t *testing.T) {
		in := ouEstimateInput()
		in.EstimatorVersion = "  "
		_, err := NewProcessEstimateProvenance(in)
		require.Error(t, err, "没有版本的参数快照不是身份（V-06.P4）")

		in = ouEstimateInput()
		in.Estimator = ""
		_, err = NewProcessEstimateProvenance(in)
		require.Error(t, err)
	})

	t.Run("窗口与步长必须合法", func(t *testing.T) {
		in := ouEstimateInput()
		in.Window = 0
		_, err := NewProcessEstimateProvenance(in)
		require.Error(t, err)

		in = ouEstimateInput()
		in.Dt = 0
		_, err = NewProcessEstimateProvenance(in)
		require.Error(t, err)
	})

	t.Run("不可用不得携带参数", func(t *testing.T) {
		in := ouEstimateInput()
		in.Status = risk.RegimeEstimateUnavailable
		in.Reasons = []string{"参数不可识别"}
		in.MeanReversion = 0
		in.HalfLifeDays = 0
		in.SymbolsUsable = 0
		p, err := NewProcessEstimateProvenance(in)
		require.NoError(t, err, "不可用本身不是错误：它是必须被如实记录的结论")
		require.NoError(t, p.Validate())
		assert.Contains(t, p.Fingerprint(), "status=unavailable")

		in.MeanReversion = 0.05 // 把默认值塞回来看它是否被拒
		_, err = NewProcessEstimateProvenance(in)
		require.Error(t, err, "不可用时带参数必须被拒（V-06.P5 禁止塞默认值）")
	})

	t.Run("版本或窗口变化必须改变指纹", func(t *testing.T) {
		base, err := NewProcessEstimateProvenance(ouEstimateInput())
		require.NoError(t, err)

		otherVersion := ouEstimateInput()
		otherVersion.EstimatorVersion = ProcessEstimatorVersionOU + "-next"
		v2, err := NewProcessEstimateProvenance(otherVersion)
		require.NoError(t, err)
		assert.NotEqual(t, base.Fingerprint(), v2.Fingerprint(), "跨版本结果不可直接比较")

		otherWindow := ouEstimateInput()
		otherWindow.Window = 120
		w2, err := NewProcessEstimateProvenance(otherWindow)
		require.NoError(t, err)
		assert.NotEqual(t, base.Fingerprint(), w2.Fingerprint(), "窗口变了就不是同一个估计口径")
	})

	t.Run("零值表示未接线", func(t *testing.T) {
		var p ProcessEstimateProvenance
		assert.True(t, p.Empty())
		assert.Empty(t, p.Fingerprint())
		assert.NoError(t, p.Validate(), "未接线不在这里判死：缺口由调用方记")
	})
}

// TestProcessEstimateSummaryKeepsUnavailableVisible 钉住 run 级读面：
// 全不可用必须报 unavailable 并带上原因，不能被汇总成「健康」。
func TestProcessEstimateSummaryKeepsUnavailableVisible(t *testing.T) {
	day := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	obs := []st.RegimeObservation{
		{Date: day, Trend: "sideways", Volatility: "medium", MeanReversion: st.MeanReversionObservation{
			Status: risk.RegimeEstimateUnavailable, Window: 252, Dt: risk.RegimeProcessDt,
			Reasons: []string{"参数不可识别（单位根 / 无离散度 / 非均值回归） ×3"},
		}},
		{Date: day.AddDate(0, 0, 1), Trend: "sideways", Volatility: "medium", MeanReversion: st.MeanReversionObservation{
			Status: risk.RegimeEstimateUnavailable, Window: 252, Dt: risk.RegimeProcessDt,
			Reasons: []string{"样本不足（少于 31 个收盘价） ×3"},
		}},
	}

	report := buildRunMonitorReport("run-provenance-test", obs, nil, nil, day)
	assert.Equal(t, st.ProcessStatusUnavailable, report.Process.Status)
	assert.Equal(t, 0, report.Process.DaysAvailable)
	assert.Equal(t, 2, report.Process.DaysUnavailable)
	require.NotEmpty(t, report.Process.LastReasons, "不可用原因必须带到 run 级读面")
	assert.Empty(t, report.Process.ProvenanceError)
	assert.Contains(t, report.Process.Provenance, "status=unavailable")
	// 边界：估计不可用不改写监控总状态（那是漂移/指标的判定），但它必须在
	// Process 面上被读到 —— 这条断言把「不可用」与「没接」区分开。
	assert.NotContains(t, report.Unavailable, "process_estimate_unavailable")
	assert.Contains(t, report.Unavailable, "drift_detector_not_configured")
}

// TestProcessStatusConstantsMatchRisk 钉住 state 与 risk 的状态字面量一致：
// 两处各自定义常量，一旦分叉，读面会把「可用」当成未知状态静默丢掉。
func TestProcessStatusConstantsMatchRisk(t *testing.T) {
	assert.Equal(t, risk.RegimeEstimateOK, st.ProcessStatusOK)
	assert.Equal(t, risk.RegimeEstimateUnavailable, st.ProcessStatusUnavailable)
	assert.NotEqual(t, st.ProcessStatusNotRecorded, risk.RegimeEstimateUnavailable,
		"「没接」与「接了没估出来」必须是两个状态")
	assert.False(t, math.IsNaN(risk.RegimeProcessDt))
}
