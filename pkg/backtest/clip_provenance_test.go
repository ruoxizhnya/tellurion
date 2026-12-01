package backtest

// E-V33-3（I-V33.P4）的 provenance 腿：裁剪边界身份必须**可构造、可校验、可比对**。
//
// 与 `TestClipAudit`（`pkg/risk`，判据入口）分工：那边钉「裁剪结果自带身份、数值被
// 原地改时 hash 必变」；这边钉「身份进 provenance 时的形状校验」——缺版本/畸形 hash
// 一律拒绝，零值（本 run 没做参数包裁剪）与「有身份但空字段」不得混为一谈。

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
)

func clipTestBounds() risk.Bounds {
	return risk.Bounds{
		MaxPositionWeight: 0.10,
		MaxLeverage:       1.0,
		ParticipationCap:  0.10,
		BoundsVersion:     "pb-v33-provenance",
	}
}

func TestClipProvenance(t *testing.T) {
	t.Parallel()

	t.Run("从边界构造：版本与内容摘要都来自边界本身", func(t *testing.T) {
		t.Parallel()

		bounds := clipTestBounds()
		got, err := NewClipProvenance(bounds)
		require.NoError(t, err)
		assert.Equal(t, bounds.BoundsVersion, got.BoundsVersion)
		assert.Equal(t, bounds.VersionHash(), got.BoundsHash)
		assert.NoError(t, got.Validate())
		assert.False(t, got.Empty())
		assert.Equal(t, "clip:"+bounds.BoundsVersion+"@"+bounds.VersionHash(), got.Fingerprint())
	})

	t.Run("缺版本 ⇒ 构造即失败（不留「没有版本号的 provenance」）", func(t *testing.T) {
		t.Parallel()

		bounds := clipTestBounds()
		bounds.BoundsVersion = ""
		_, err := NewClipProvenance(bounds)
		require.Error(t, err)
	})

	t.Run("数值被原地改（版本不变）⇒ 内容摘要必变", func(t *testing.T) {
		t.Parallel()

		a, err := NewClipProvenance(clipTestBounds())
		require.NoError(t, err)

		tampered := clipTestBounds()
		tampered.MaxPositionWeight = 0.2
		b, err := NewClipProvenance(tampered)
		require.NoError(t, err)

		assert.Equal(t, a.BoundsVersion, b.BoundsVersion, "版本字串没换 —— 只靠版本号会漏")
		assert.NotEqual(t, a.BoundsHash, b.BoundsHash)
		assert.NotEqual(t, a.Fingerprint(), b.Fingerprint())
	})

	t.Run("Validate 拒绝畸形身份：空版本 / 非 64 位 / 非 hex", func(t *testing.T) {
		t.Parallel()

		valid, err := NewClipProvenance(clipTestBounds())
		require.NoError(t, err)

		emptyVersion := valid
		emptyVersion.BoundsVersion = ""
		require.Error(t, emptyVersion.Validate())

		shortHash := valid
		shortHash.BoundsHash = valid.BoundsHash[:63]
		require.Error(t, shortHash.Validate())

		nonHex := valid
		nonHex.BoundsHash = ""
		for len(nonHex.BoundsHash) < 64 {
			nonHex.BoundsHash += "z"
		}
		require.Error(t, nonHex.Validate(), "64 位但不是 hex 也不算合法身份")
	})

	t.Run("零值 = 本 run 未做参数包裁剪，Fingerprint 为空串", func(t *testing.T) {
		t.Parallel()

		var zero ClipProvenance
		assert.True(t, zero.Empty())
		assert.Equal(t, "", zero.Fingerprint())
	})
}
