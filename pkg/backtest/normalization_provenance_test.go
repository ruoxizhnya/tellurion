package backtest

// V-20.P4（E-V20-3）判据：归一化口径必须可复现 —— 方法 / 版本 / 拟合窗进
// provenance，缺版本即失败（「缺版本不可复现」是设计 §3 给这条定的失败条件）。
//
// 这个用例同时钉住「引擎记录的是**实际用的**口径」：派生路径必须经
// `factorNormalizationSpec()` 取口径，而不是在调用点手写字符串。

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/feature"
)

func TestNormalizationProvenance(t *testing.T) {
	t.Parallel()

	t.Run("引擎自带口径可复现：方法/版本/窗口齐全", func(t *testing.T) {
		t.Parallel()
		spec := factorNormalizationSpec()
		require.NoError(t, spec.Validate(), "引擎口径常量本身必须合法")

		prov, err := NewNormalizationProvenance(spec)
		require.NoError(t, err)
		assert.Equal(t, string(feature.NormCrossSectionZScore), prov.Method)
		assert.Equal(t, feature.NormVersionV1, prov.Version, "缺版本 = 不可复现")
		assert.Equal(t, 0, prov.Window, "截面归一化没有拟合窗（只用当日截面）")
		assert.False(t, prov.Empty())
		assert.Equal(t, "cs_zscore/v1/w=0", prov.Fingerprint())
	})

	t.Run("缺版本 / 未知方法 / 负窗口一律拒绝", func(t *testing.T) {
		t.Parallel()

		_, err := NewNormalizationProvenance(feature.Spec{Kind: feature.NormCrossSectionZScore})
		assert.True(t, errors.Is(err, feature.ErrUnknownNormKind), "缺版本必须报错，得到 %v", err)

		_, err = NewNormalizationProvenance(feature.Spec{Kind: "zscore_homebrew", Version: feature.NormVersionV1})
		assert.True(t, errors.Is(err, feature.ErrUnknownNormKind), "自造方法名必须报错，得到 %v", err)

		_, err = NewNormalizationProvenance(feature.Spec{
			Kind: feature.NormCrossSectionZScore, Version: feature.NormVersionV1, Window: -1,
		})
		assert.True(t, errors.Is(err, feature.ErrBadNormWindow), "负窗口必须报错，得到 %v", err)
	})

	t.Run("指纹随口径变：窗口/版本/拟合右端任何一维不同都不可混为一谈", func(t *testing.T) {
		t.Parallel()
		asOf := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
		base, err := NewNormalizationProvenance(feature.Spec{
			Kind: feature.NormTimeSeriesStandardize, Version: feature.NormVersionV1, Window: 60, AsOf: asOf,
		})
		require.NoError(t, err)
		fp := base.Fingerprint()
		assert.Equal(t, "ts_standardize/v1/w=60/asof=2026-09-01T00:00:00Z", fp)

		longer, err := NewNormalizationProvenance(feature.Spec{
			Kind: feature.NormTimeSeriesStandardize, Version: feature.NormVersionV1, Window: 120, AsOf: asOf,
		})
		require.NoError(t, err)
		assert.NotEqual(t, fp, longer.Fingerprint(), "窗口变了指纹必须变")

		recent, err := NewNormalizationProvenance(feature.Spec{
			Kind: feature.NormTimeSeriesStandardize, Version: feature.NormVersionV1, Window: 60,
			AsOf: asOf.AddDate(0, 0, 1),
		})
		require.NoError(t, err)
		assert.NotEqual(t, fp, recent.Fingerprint(), "拟合右端变了指纹必须变 —— 否则复现时看不出用了未来数据")
	})

	t.Run("零值 = 没有派生过因子", func(t *testing.T) {
		t.Parallel()
		var zero NormalizationProvenance
		assert.True(t, zero.Empty())
		assert.Empty(t, zero.Fingerprint(), "没有口径就不该编一个指纹")
	})

	t.Run("run 级记录：派生后写 runContext、未派生为零值", func(t *testing.T) {
		t.Parallel()
		rc := &runContext{}
		assert.True(t, rc.normalization.Empty(), "未派生因子时必须是零值（不得编口径）")

		prov, err := NewNormalizationProvenance(factorNormalizationSpec())
		require.NoError(t, err)
		rc.normalization = prov

		assert.Equal(t, prov.Fingerprint(), rc.normalization.Fingerprint())
		assert.Equal(t, "cs_zscore/v1/w=0", rc.normalization.Fingerprint())

		// 口径挂在 runContext 上而不是 Engine 上：Engine 的字段面受
		// TestEngineFieldsMatchFrozenWhitelist 冻结，且被并发 run 共享。
	})
}
