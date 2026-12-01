package risk

import (
	"strconv"
	"testing"
	"time"

	contractsrisk "github.com/ruoxizhnya/tellurion-contracts/risk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// E-V32-3（I-V32.P5）：盘前作业缺数据 ⇒ 保守降级，不是放行。
//
// 判据（ADR-046 D4）：
//   - `halt` ⇒ 当日仓位上限降为 0（不给新增隔夜敞口）；`degrade` ⇒ 乘数（(0,1]）；
//   - 数据齐备时不降级（「恢复需数据恢复」）；
//   - 降级必须留痕：触发者、缺失项、时点、降前/降后上限；
//   - 未配置 overnight_budget / 审计要素缺失 ⇒ 报错（缺数据不得当无规则放行）。

func snapshotWithOvernight(t *testing.T, params string) []byte {
	t.Helper()
	rules := fourRules(contractsrisk.ScopeStrategy)
	rules = append(rules, rule("rs-overnight", contractsrisk.RuleTypeOvernightBudget, withParams(params)))
	return snapshotJSON(t, rules)
}

func overnightParams(threshold string, multiplier, leverage float64, posture string) string {
	params := `{"threshold_set_version":"` + threshold + `",` +
		`"exposure_cap_multiplier":` + floatJSON(multiplier) + `,` +
		`"leverage_cap":` + floatJSON(leverage)
	if posture != "" {
		params += `,"conservative_default":"` + posture + `"`
	}
	return params + `}`
}

func floatJSON(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func overnightPolicy(t *testing.T, params string) Policy {
	t.Helper()
	p, err := PolicyFromSnapshot(snapshotWithOvernight(t, params))
	require.NoError(t, err)
	require.NotNil(t, p.Overnight, "快照里的 overnight_budget 必须被解析进 Policy")
	return p
}

func TestOvernightDegrade(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 3, 2, 8, 30, 0, 0, time.UTC)
	missing := []string{"usdcnh_change", "vix_level"}

	t.Run("halt：缺数据 ⇒ 仓位上限降为 0，不是放行", func(t *testing.T) {
		t.Parallel()
		p := overnightPolicy(t, overnightParams("nightly-v2", 0.5, 1.5, OvernightConservativeHalt))
		pre := p.Config.MaxPositionWeight

		cfg, record, err := p.ApplyOvernightDegrade(at, "premarket_job", missing)
		require.NoError(t, err)

		assert.Equal(t, 0.0, cfg.MaxPositionWeight, "halt 必须把当日仓位上限降为 0")
		assert.Less(t, cfg.MaxPositionWeight, pre, "降级只能朝保守方向")
		assert.True(t, record.Applied)
		assert.Equal(t, OvernightConservativeHalt, record.Posture)
		assert.Equal(t, 0.0, record.CapMultiplier)
		assert.Equal(t, pre, record.PreMaxPositionWeight)
		assert.Equal(t, 0.0, record.PostMaxPositionWeight)
		assert.Equal(t, "premarket_job", record.TriggeredBy, "审计必须写清谁触发")
		assert.Equal(t, missing, record.MissingInputs, "审计必须写清缺的是什么")
		assert.Equal(t, at, record.At)
		assert.Equal(t, "nightly-v2", record.ThresholdSetVersion)
	})

	t.Run("degrade：缺数据 ⇒ 按乘数降仓", func(t *testing.T) {
		t.Parallel()
		p := overnightPolicy(t, overnightParams("nightly-v2", 0.5, 1.5, OvernightConservativeDegrade))
		pre := p.Config.MaxPositionWeight

		cfg, record, err := p.ApplyOvernightDegrade(at, "premarket_job", missing)
		require.NoError(t, err)

		assert.InDelta(t, pre*0.5, cfg.MaxPositionWeight, 1e-12)
		assert.Less(t, cfg.MaxPositionWeight, pre)
		assert.True(t, record.Applied)
		assert.Equal(t, OvernightConservativeDegrade, record.Posture)
		assert.InDelta(t, 0.5, record.CapMultiplier, 1e-12)
		assert.InDelta(t, cfg.MaxPositionWeight, record.PostMaxPositionWeight, 1e-12)
	})

	t.Run("conservative_default 缺省 ⇒ 最保守的 halt", func(t *testing.T) {
		t.Parallel()
		p := overnightPolicy(t, overnightParams("nightly-v2", 0.4, 1.5, ""))
		assert.Equal(t, OvernightConservativeHalt, p.Overnight.ConservativeDefault)

		cfg, _, err := p.ApplyOvernightDegrade(at, "premarket_job", missing)
		require.NoError(t, err)
		assert.Equal(t, 0.0, cfg.MaxPositionWeight)
	})

	t.Run("数据齐备 ⇒ 不降级（恢复需数据恢复）", func(t *testing.T) {
		t.Parallel()
		p := overnightPolicy(t, overnightParams("nightly-v2", 0.5, 1.5, OvernightConservativeDegrade))

		cfg, record, err := p.ApplyOvernightDegrade(at, "premarket_job", nil)
		require.NoError(t, err)
		assert.Equal(t, p.Config, cfg, "数据齐备不得改动配置")
		assert.False(t, record.Applied)
		assert.Equal(t, "none", record.Posture)
		assert.Equal(t, 1.0, record.CapMultiplier)
	})

	t.Run("降级留痕不完整 ⇒ 拒绝执行", func(t *testing.T) {
		t.Parallel()
		p := overnightPolicy(t, overnightParams("nightly-v2", 0.5, 1.5, OvernightConservativeDegrade))

		_, record, err := p.ApplyOvernightDegrade(at, "  ", missing)
		require.Error(t, err, "没有触发者的降级不可审计")
		assert.Contains(t, err.Error(), "triggered_by")
		assert.False(t, record.Applied)

		_, _, err = p.ApplyOvernightDegrade(at, "premarket_job", []string{"usdcnh_change", "  "})
		require.Error(t, err, "缺失项写不清（空串）＝审计无法定位缺什么")
		assert.Contains(t, err.Error(), "missing inputs")

		_, _, err = p.ApplyOvernightDegrade(time.Time{}, "premarket_job", missing)
		require.Error(t, err, "没有降级时点无法定位到哪一天")
	})

	t.Run("未配置 overnight_budget ⇒ 拒绝（缺数据不得当无规则放行）", func(t *testing.T) {
		t.Parallel()
		_, _, err := BuiltinPolicy().ApplyOvernightDegrade(at, "premarket_job", missing)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not configured")
	})
}

// TestPolicyFromSnapshot_OvernightBudget：params 严格解析与失败腿。
func TestPolicyFromSnapshot_OvernightBudget(t *testing.T) {
	t.Parallel()

	t.Run("合法 params 被解析", func(t *testing.T) {
		p := overnightPolicy(t, overnightParams("nightly-v2", 0.5, 1.5, OvernightConservativeDegrade))
		assert.Equal(t, "nightly-v2", p.Overnight.ThresholdSetVersion)
		assert.InDelta(t, 0.5, p.Overnight.ExposureCapMultiplier, 1e-12)
		assert.InDelta(t, 1.5, p.Overnight.LeverageCap, 1e-12)
		assert.Equal(t, OvernightConservativeDegrade, p.Overnight.ConservativeDefault)
	})

	bad := map[string]string{
		"未知键":                       `{"threshold_set_version":"v","exposure_cap_multiplier":0.5,"leverage_cap":1.5,"conservative_default":"halt","allow":true}`,
		"缺 threshold_set_version":   `{"exposure_cap_multiplier":0.5,"leverage_cap":1.5}`,
		"缺 exposure_cap_multiplier": `{"threshold_set_version":"v","leverage_cap":1.5}`,
		"缺 leverage_cap":            `{"threshold_set_version":"v","exposure_cap_multiplier":0.5}`,
		"乘数 > 1（等于加仓）":              `{"threshold_set_version":"v","exposure_cap_multiplier":1.5,"leverage_cap":1.5}`,
		"乘数 = 0":                    `{"threshold_set_version":"v","exposure_cap_multiplier":0,"leverage_cap":1.5}`,
		"杠杆非正":                      `{"threshold_set_version":"v","exposure_cap_multiplier":0.5,"leverage_cap":0}`,
		"姿态不在词表（放行类）":               `{"threshold_set_version":"v","exposure_cap_multiplier":0.5,"leverage_cap":1.5,"conservative_default":"allow"}`,
	}
	for name, params := range bad {
		t.Run(name, func(t *testing.T) {
			_, err := PolicyFromSnapshot(snapshotWithOvernight(t, params))
			require.Error(t, err, "畸形 overnight_budget params 必须拒绝")
		})
	}
}
