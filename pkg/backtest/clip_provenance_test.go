package backtest

// E-V33-3（I-V33.P4）的 provenance 腿：裁剪边界身份必须**可构造、可校验、可比对**。
//
// 与 `TestClipAudit`（`pkg/risk`，判据入口）分工：那边钉「裁剪结果自带身份、数值被
// 原地改时 hash 必变」；这边钉「身份进 provenance 时的形状校验」——缺版本/畸形 hash
// 一律拒绝，零值（本 run 没做参数包裁剪）与「有身份但空字段」不得混为一谈。
//
// 2026-12-01 补齐：`rules_version_hash`（快照里 `parameter_bounds` 规则的 version_hash）
// 也是身份的一部分——只有 core 自报的 bounds_version + 摘要时，provenance 证明不了自己
// 出自哪一版口径（E-V33-3 的「不只是 core 单侧自带」）。

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
)

// testRulesVersionHash 是 risk 侧规则 version_hash 的真实形状（64 位 sha256 hex）。
const testRulesVersionHash = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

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

	t.Run("从边界 + 快照规则版本构造：三份身份都来自输入", func(t *testing.T) {
		t.Parallel()

		bounds := clipTestBounds()
		got, err := NewClipProvenance(bounds, testRulesVersionHash)
		require.NoError(t, err)
		assert.Equal(t, bounds.BoundsVersion, got.BoundsVersion)
		assert.Equal(t, bounds.VersionHash(), got.BoundsHash)
		assert.Equal(t, testRulesVersionHash, got.RulesVersionHash)
		assert.NoError(t, got.Validate())
		assert.False(t, got.Empty())
		assert.Equal(t, risk.GateOrderVersion, got.GateOrderVersion, "顺序版本来自 risk 包的唯一来源")
		assert.Equal(t, risk.GateOrderHash(), got.GateOrderHash)
		assert.Equal(t, "clip:"+bounds.BoundsVersion+"@"+bounds.VersionHash()+"#"+testRulesVersionHash+
			"|gate:"+risk.GateOrderVersion+"@"+risk.GateOrderHash(), got.Fingerprint())
	})

	t.Run("闸门顺序版本与当前不一致 ⇒ 拒绝重算（不可比）", func(t *testing.T) {
		t.Parallel()

		got, err := NewClipProvenance(clipTestBounds(), testRulesVersionHash)
		require.NoError(t, err)
		require.NoError(t, got.RequireComparable())

		old := got
		old.GateOrderVersion = "gate-order-v0"
		err = old.RequireComparable()
		require.Error(t, err)
		assert.ErrorIs(t, err, risk.ErrGateOrderIncomparable,
			"旧版顺序一律拒绝重算，不许静默按新顺序出数")

		mutated := got
		mutated.GateOrderHash = "0000000000000000000000000000000000000000000000000000000000000000"
		assert.ErrorIs(t, mutated.RequireComparable(), risk.ErrGateOrderIncomparable,
			"版本没换但顺序被改过，同样不可比")
	})

	t.Run("缺少顺序身份 ⇒ Validate 拒绝（顺序是契约的一部分）", func(t *testing.T) {
		t.Parallel()

		got, err := NewClipProvenance(clipTestBounds(), testRulesVersionHash)
		require.NoError(t, err)

		missingVersion := got
		missingVersion.GateOrderVersion = ""
		assert.Error(t, missingVersion.Validate())

		missingHash := got
		missingHash.GateOrderHash = ""
		assert.Error(t, missingHash.Validate())
	})

	t.Run("缺版本 ⇒ 构造即失败（不留「没有版本号的 provenance」）", func(t *testing.T) {
		t.Parallel()

		bounds := clipTestBounds()
		bounds.BoundsVersion = ""
		_, err := NewClipProvenance(bounds, testRulesVersionHash)
		require.Error(t, err)
	})

	t.Run("缺 rules_version_hash ⇒ 构造即失败（不许只剩 core 自报口径）", func(t *testing.T) {
		t.Parallel()

		_, err := NewClipProvenance(clipTestBounds(), "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "rules_version_hash")
	})

	t.Run("rules_version_hash 畸形（短 / 非 hex）⇒ 构造即失败", func(t *testing.T) {
		t.Parallel()

		_, err := NewClipProvenance(clipTestBounds(), "vh-rs-bounds")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "rules_version_hash")

		nonHex := ""
		for len(nonHex) < 64 {
			nonHex += "z"
		}
		_, err = NewClipProvenance(clipTestBounds(), nonHex)
		require.Error(t, err, "64 位但不是 hex 也不算合法身份")
	})

	t.Run("数值被原地改（版本不变）⇒ 内容摘要必变", func(t *testing.T) {
		t.Parallel()

		a, err := NewClipProvenance(clipTestBounds(), testRulesVersionHash)
		require.NoError(t, err)

		tampered := clipTestBounds()
		tampered.MaxPositionWeight = 0.2
		b, err := NewClipProvenance(tampered, testRulesVersionHash)
		require.NoError(t, err)

		assert.Equal(t, a.BoundsVersion, b.BoundsVersion, "版本字串没换 —— 只靠版本号会漏")
		assert.NotEqual(t, a.BoundsHash, b.BoundsHash)
		assert.NotEqual(t, a.Fingerprint(), b.Fingerprint())
	})

	t.Run("Validate 拒绝畸形身份：空版本 / 非 64 位 / 非 hex / 缺规则版本", func(t *testing.T) {
		t.Parallel()

		valid, err := NewClipProvenance(clipTestBounds(), testRulesVersionHash)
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

		noRulesHash := valid
		noRulesHash.RulesVersionHash = ""
		require.Error(t, noRulesHash.Validate(), "缺规则版本 = 只剩 core 自报，不可接受")
	})

	t.Run("VerifyAgainst：同一份口径通过，内容或版本字串被改即拒", func(t *testing.T) {
		t.Parallel()

		bounds := clipTestBounds()
		got, err := NewClipProvenance(bounds, testRulesVersionHash)
		require.NoError(t, err)
		require.NoError(t, got.VerifyAgainst(bounds))

		changedValue := bounds
		changedValue.ParticipationCap = 0.20
		err = got.VerifyAgainst(changedValue)
		require.Error(t, err, "数值被改、版本字串没换，也必须拒（内容对不上即拒）")
		assert.Contains(t, err.Error(), "内容摘要")

		changedVersion := bounds
		changedVersion.BoundsVersion = "pb-v33-other"
		err = got.VerifyAgainst(changedVersion)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bounds_version")
	})

	t.Run("零值 = 本 run 未做参数包裁剪，Fingerprint 为空串", func(t *testing.T) {
		t.Parallel()

		var zero ClipProvenance
		assert.True(t, zero.Empty())
		assert.Equal(t, "", zero.Fingerprint())
	})
}
