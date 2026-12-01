package backtest

// V-25.P2 · 影子对照口径锁的**生产位**判据（ORCH-V2-V25-P2-SHADOW-SPEC-HASH-PRODUCER）。
//
// 算法已下沉 `tellurion-contracts/shadow`（v0.23.0），五项的逐项比对与四态换手
// 在契约包里判。本文件只钉 core 这一侧的三件事：
//  1. 锁出来的指纹与下沉前**逐字节一致**（黄金值 `2779306d…` 取自旧实现实跑）；
//  2. 换手项取装配事实：没接换手门 ⇒ `not_attached`（显式），接了才带上限值 ——
//     未接入**不折成 0**，也不与任何数值上限撞指纹；
//  3. 生产用的是与 run_spec_hash 同一份生效值（口径未定义时锁不出来就失败）。

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-contracts/shadow"
)

// shadowGoldenHash 是旧实现（`walkforward.LockShadowCaliber`，v0.22.0 及之前）
// 在同一口径下的实跑输出。改这个常量 = 改已冻结的 v1 编码，不得就地改。
const shadowGoldenHash = "2779306ded2a0b463f86267d8400e306f53008b6b1846d4c0dc90ba6a3f78d99"

func shadowCaliberFixture() contracts.RunSpecInput {
	return contracts.RunSpecInput{
		Start:     time.Date(2021, 1, 4, 0, 0, 0, 0, time.UTC),
		End:       time.Date(2023, 12, 29, 0, 0, 0, 0, time.UTC),
		StockPool: []string{"600000.SH", "000001.SZ"},
		IndexCode: "000300.SH",
		Fees: map[string]float64{
			"commission":   0.00025,
			"stamp_tax":    0.001,
			"transfer_fee": 0.00001,
		},
		Slippage:       0.0005,
		CostModel:      "linear",
		FillTiming:     contracts.FillTiming("next_open"),
		PriceLimitRule: "ashare_10pct",
		TPlus:          "t+1",
		LotSize:        100,
		Kernel:         "legacy_daily_bar",
		EngineVersion:  "test-1",
		Seed:           7,
	}
}

func attachTestTurnoverRecorder(t *testing.T, eng *Engine, fraction float64) {
	t.Helper()
	require.NoError(t, eng.SetTurnoverRecorder(newMemTurnoverLedger(), TurnoverRecorderConfig{
		DailyFraction: fraction,
		OpenedBy:      "test:shadow-caliber",
	}))
}

// TestLockShadowCaliber_GoldenBytes 钉住「下沉只换实现位置、不换字节」。
func TestLockShadowCaliber_GoldenBytes(t *testing.T) {
	eng := newTestEngine(t)
	attachTestTurnoverRecorder(t, eng, 0.30)

	got, err := eng.lockShadowCaliber(shadowCaliberFixture())
	require.NoError(t, err)
	assert.Equal(t, shadowGoldenHash, got.Hash,
		"锁档指纹必须与旧实现逐字节一致 —— 否则既有锁档会集体换新")
	assert.Equal(t, shadow.TurnoverAttached, got.Turnover.State)
	require.NotNil(t, got.Turnover.Cap)
	assert.Equal(t, 0.30, *got.Turnover.Cap)
}

// TestLockShadowCaliber_TurnoverAttachmentIsExplicit 钉住「未接入 ≠ 0 ≠ 某个上限」。
func TestLockShadowCaliber_TurnoverAttachmentIsExplicit(t *testing.T) {
	fixture := shadowCaliberFixture()

	notAttachedEngine := newTestEngine(t)
	notAttached, err := notAttachedEngine.lockShadowCaliber(fixture)
	require.NoError(t, err)
	assert.Equal(t, shadow.TurnoverNotAttached, notAttached.Turnover.State,
		"没接换手门是一个显式事实，不是「没有值」")
	assert.Nil(t, notAttached.Turnover.Cap, "未接入不得带上限值（那会自相矛盾）")
	assert.NotEqual(t, shadowGoldenHash, notAttached.Hash,
		"未接入不得折成任何数值上限的指纹")

	attachedEngine := newTestEngine(t)
	attachTestTurnoverRecorder(t, attachedEngine, 0.30)
	attached, err := attachedEngine.lockShadowCaliber(fixture)
	require.NoError(t, err)
	assert.Equal(t, shadow.TurnoverAttached, attached.Turnover.State)
	assert.NotEqual(t, notAttached.Hash, attached.Hash,
		"「未接入」与「接了 0.30」必须是两个指纹")

	// 不同上限值也必须分得开：日比例改了就是换了口径。
	otherEngine := newTestEngine(t)
	attachTestTurnoverRecorder(t, otherEngine, 0.60)
	other, err := otherEngine.lockShadowCaliber(fixture)
	require.NoError(t, err)
	assert.NotEqual(t, attached.Hash, other.Hash)
}

// TestLockShadowCaliber_RejectsUndefinedCaliber 钉住「口径未定义 ≠ 口径一致」。
func TestLockShadowCaliber_RejectsUndefinedCaliber(t *testing.T) {
	eng := newTestEngine(t)

	t.Run("无标的池", func(t *testing.T) {
		c := shadowCaliberFixture()
		c.StockPool = nil
		c.Universe = nil
		c.IndexCode = ""
		_, err := eng.lockShadowCaliber(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "标的池")
	})

	t.Run("无时间窗", func(t *testing.T) {
		c := shadowCaliberFixture()
		c.Start = time.Time{}
		c.End = time.Time{}
		_, err := eng.lockShadowCaliber(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "时间窗")
	})
}

// TestShadowSpecSinkContext 钉住「不接线就零变化」：没有 sink 的 run 不产生锁档。
func TestShadowSpecSinkContext(t *testing.T) {
	ctx := context.Background()
	assert.Nil(t, shadowSpecSinkFrom(ctx), "未接线时不得凭空造一个 sink")

	var got shadow.Spec
	sinkCtx := WithShadowSpecSink(ctx, func(s shadow.Spec) { got = s })
	require.NotNil(t, shadowSpecSinkFrom(sinkCtx))

	eng := newTestEngine(t)
	locked, err := eng.lockShadowCaliber(shadowCaliberFixture())
	require.NoError(t, err)
	shadowSpecSinkFrom(sinkCtx)(locked)
	assert.Equal(t, locked.Hash, got.Hash)
	assert.Equal(t, locked.Turnover.State, got.Turnover.State)

	assert.Nil(t, shadowSpecSinkFrom(WithShadowSpecSink(ctx, nil)), "nil sink 等价于不接线")
}

// TestEmitShadowCaliber 钉住「锁出来必须真交出去」。
//
// 锁档生成成功但没调用 sink，就是一次静默断链：run 看起来一切正常，上游却永远
// 等不到口径证据。三条判据分别对应：接了 ⇒ 必达；锁不出来 ⇒ 报错且不交半成品；
// 没接 ⇒ 零动作（不能凭空产证据，也不能因此让与影子无关的 run 失败）。
func TestEmitShadowCaliber(t *testing.T) {
	eng := newTestEngine(t)

	t.Run("接线时锁档必达", func(t *testing.T) {
		var got []shadow.Spec
		ctx := WithShadowSpecSink(context.Background(), func(s shadow.Spec) { got = append(got, s) })
		require.NoError(t, eng.emitShadowCaliber(ctx, shadowCaliberFixture()))
		require.Len(t, got, 1, "锁成功却没交给 sink = 静默断链")
		assert.Equal(t, shadow.TurnoverNotAttached, got[0].Turnover.State)
	})

	t.Run("口径未定义时报错且不交半成品", func(t *testing.T) {
		var called bool
		ctx := WithShadowSpecSink(context.Background(), func(shadow.Spec) { called = true })
		bad := shadowCaliberFixture()
		bad.StockPool, bad.Universe, bad.IndexCode = nil, nil, ""
		err := eng.emitShadowCaliber(ctx, bad)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "标的池")
		assert.False(t, called, "锁不出来时不得把零值锁档当成证据交上去")
	})

	t.Run("未接线时零动作", func(t *testing.T) {
		require.NoError(t, eng.emitShadowCaliber(context.Background(), shadowCaliberFixture()))
	})
}
