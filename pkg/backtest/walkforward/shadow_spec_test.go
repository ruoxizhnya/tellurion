package walkforward

// V-25.P2 · 同口径锁的执法测试（E-V25-1 的 core 腿）。
//
// 钉住四件事：
//  1. 五项口径（时间窗/标的池/成本/撮合/换手）任一被改 ⇒ 任务失败并**点名**；
//  2. 同口径但表达顺序不同的输入（票池顺序、费率 map 迭代顺序）⇒ 放行，
//     不能因为 map/切片顺序造成假红；
//  3. 口径未定义（无时间窗/无票池/无换手上限）⇒ 拒绝锁定，不允许把「没配」当「一致」；
//  4. 换手上限三态（AD-10 同族）：nil = 未配置 ⇒ 拒跑，显式 0 / 负数 / NaN / Inf = 非法，
//     **0 不是「不限」**。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/engine"
)

func shadowTestCaliber() ShadowCaliber {
	return ShadowCaliber{
		RunSpec: contracts.RunSpecInput{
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
		},
		TurnoverCap: ptrF64(0.30),
	}
}

// TestShadowSpec 是 E-V25-1 的 core 腿主用例。
func TestShadowSpec(t *testing.T) {
	base := shadowTestCaliber()
	lock, err := LockShadowCaliber(base)
	require.NoError(t, err)
	require.NotEmpty(t, lock.Hash)

	t.Run("同口径放行", func(t *testing.T) {
		require.NoError(t, lock.Verify(base))
	})

	t.Run("改时间窗拒绝并点名", func(t *testing.T) {
		c := base
		c.RunSpec.End = base.RunSpec.End.AddDate(0, 0, 20)
		err := lock.Verify(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "时间窗")
		assert.Contains(t, err.Error(), "2023-12-29")
	})

	t.Run("改标的池拒绝并点名", func(t *testing.T) {
		c := base
		c.RunSpec.StockPool = append(append([]string{}, base.RunSpec.StockPool...), "600519.SH")
		err := lock.Verify(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "标的池")
		assert.Contains(t, err.Error(), "600519.SH")
	})

	t.Run("改指数口径拒绝", func(t *testing.T) {
		c := base
		c.RunSpec.IndexCode = "000905.SH"
		require.ErrorContains(t, lock.Verify(c), "标的池")
	})

	t.Run("改费率拒绝并点名", func(t *testing.T) {
		c := base
		c.RunSpec.Fees = map[string]float64{
			"commission":   0.0005, // 悄悄翻倍
			"stamp_tax":    0.001,
			"transfer_fee": 0.00001,
		}
		err := lock.Verify(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "成本")
		assert.Contains(t, err.Error(), "commission")
	})

	t.Run("改滑点拒绝", func(t *testing.T) {
		c := base
		c.RunSpec.Slippage = 0.002
		require.ErrorContains(t, lock.Verify(c), "成本")
	})

	t.Run("改撮合时点拒绝", func(t *testing.T) {
		c := base
		c.RunSpec.FillTiming = contracts.FillTiming("next_close")
		err := lock.Verify(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "撮合")
	})

	t.Run("改涨跌停规则/交收拒绝", func(t *testing.T) {
		c := base
		c.RunSpec.TPlus = "t+0"
		require.ErrorContains(t, lock.Verify(c), "撮合")

		c = base
		c.RunSpec.PriceLimitRule = "ashare_20pct"
		require.ErrorContains(t, lock.Verify(c), "撮合")
	})

	t.Run("改换手上限拒绝并点名", func(t *testing.T) {
		c := base
		c.TurnoverCap = ptrF64(0.60)
		err := lock.Verify(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "换手上限")
	})

	t.Run("多处同时改：错误里逐项列出", func(t *testing.T) {
		c := base
		c.RunSpec.End = base.RunSpec.End.AddDate(0, 0, 5)
		c.RunSpec.Slippage = 0.003
		c.TurnoverCap = ptrF64(0.9)
		err := lock.Verify(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "时间窗")
		assert.Contains(t, err.Error(), "成本")
		assert.Contains(t, err.Error(), "换手上限")
	})

	t.Run("票池顺序不同不算改口径", func(t *testing.T) {
		c := base
		c.RunSpec.StockPool = []string{"000001.SZ", "600000.SH"}
		require.NoError(t, lock.Verify(c))
	})

	t.Run("费率书写顺序不同不算改口径", func(t *testing.T) {
		c := base
		c.RunSpec.Fees = map[string]float64{
			"transfer_fee": 0.00001,
			"stamp_tax":    0.001,
			"commission":   0.00025,
		}
		require.NoError(t, lock.Verify(c))
	})

	t.Run("口径锁被就地改写拒绝", func(t *testing.T) {
		tampered := lock
		tampered.TurnoverCap = ptrF64(99)
		err := tampered.Verify(base)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "改写")
	})

	t.Run("空锁不能当同口径证明", func(t *testing.T) {
		err := ShadowSpec{}.Verify(base)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "未锁定")
	})
}

// TestShadowSpec_LockRejectsUndefinedCaliber 钉住「口径未定义 ≠ 口径一致」。
func TestShadowSpec_LockRejectsUndefinedCaliber(t *testing.T) {
	t.Run("无时间窗", func(t *testing.T) {
		c := shadowTestCaliber()
		c.RunSpec.Start = time.Time{}
		c.RunSpec.End = time.Time{}
		_, err := LockShadowCaliber(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "时间窗")
	})

	t.Run("无标的池", func(t *testing.T) {
		c := shadowTestCaliber()
		c.RunSpec.StockPool = nil
		c.RunSpec.Universe = nil
		c.RunSpec.IndexCode = ""
		_, err := LockShadowCaliber(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "标的池")
	})

	t.Run("换手为负", func(t *testing.T) {
		c := shadowTestCaliber()
		c.TurnoverCap = ptrF64(-0.1)
		_, err := LockShadowCaliber(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "换手上限")
	})
}

// TestShadowSpec_TurnoverCapThreeState 钉住换手上限的三态口径。
//
// 语义与 contracts v0.17.0 `risk.ParameterBounds.DailyTurnoverCap`（AD-10）同族：
// nil = 未配置 ⇒ 拒跑；> 0 = 上限；`0` / 负数 / NaN / Inf = 非法。**不给「0 等于
// 不限」留口子** —— 影子对照的 Δ 对换手敏感，任一侧把闸读松，Δ 就不再归因于策略。
func TestShadowSpec_TurnoverCapThreeState(t *testing.T) {
	t.Run("未配置（nil）拒跑，不当不限", func(t *testing.T) {
		c := shadowTestCaliber()
		c.TurnoverCap = nil
		_, err := LockShadowCaliber(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "换手上限")
		assert.Contains(t, err.Error(), "未配置")
		assert.Contains(t, err.Error(), "不等于「不限」")
	})

	t.Run("显式 0 非法，不是不限", func(t *testing.T) {
		c := shadowTestCaliber()
		c.TurnoverCap = ptrF64(0)
		_, err := LockShadowCaliber(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "换手上限")
		assert.Contains(t, err.Error(), "0 / 负数都不是「不限」")
	})

	t.Run("负值非法", func(t *testing.T) {
		c := shadowTestCaliber()
		c.TurnoverCap = ptrF64(-0.1)
		_, err := LockShadowCaliber(c)
		require.ErrorContains(t, err, "换手上限")
	})

	t.Run("NaN 非法", func(t *testing.T) {
		c := shadowTestCaliber()
		c.TurnoverCap = ptrF64(math.NaN())
		_, err := LockShadowCaliber(c)
		require.ErrorContains(t, err, "换手上限")
	})

	t.Run("Inf 非法", func(t *testing.T) {
		for _, inf := range []float64{math.Inf(1), math.Inf(-1)} {
			c := shadowTestCaliber()
			c.TurnoverCap = ptrF64(inf)
			_, err := LockShadowCaliber(c)
			require.ErrorContains(t, err, "换手上限")
		}
	})

	t.Run("正值生效且逐值比对", func(t *testing.T) {
		lock, err := LockShadowCaliber(shadowTestCaliber())
		require.NoError(t, err)
		require.NotNil(t, lock.TurnoverCap)
		assert.Equal(t, 0.30, *lock.TurnoverCap)
		require.NoError(t, lock.Verify(shadowTestCaliber()))
	})

	t.Run("锁档存副本：调用方改指针不改锁档", func(t *testing.T) {
		c := shadowTestCaliber()
		lock, err := LockShadowCaliber(c)
		require.NoError(t, err)

		*c.TurnoverCap = 0.99 // 调用方在锁档后改自己那份指针

		require.NotNil(t, lock.TurnoverCap)
		assert.Equal(t, 0.30, *lock.TurnoverCap,
			"锁档必须存值副本：跟着调用方的指针漂移就等于「口径发出后还能改」")
		require.NoError(t, lock.Verify(shadowTestCaliber()), "原口径仍应判同口径")

		err = lock.Verify(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "换手上限")
		assert.Contains(t, err.Error(), "0.3 → 0.99")
	})

	t.Run("候选侧未配置：Verify 报口径不可用，不判同口径", func(t *testing.T) {
		lock, err := LockShadowCaliber(shadowTestCaliber())
		require.NoError(t, err)

		c := shadowTestCaliber()
		c.TurnoverCap = nil
		err = lock.Verify(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "口径不可用")
		assert.Contains(t, err.Error(), "未配置")
	})

	// 三态化只改「怎么校验」，不改「已锁口径的指纹」：生效值的渲染必须与迁移前
	// 的 `turnover:%g` 逐字节一致，否则已有的锁档 Hash 会集体换新。
	t.Run("锁档指纹与三态化前逐字节一致", func(t *testing.T) {
		lock, err := LockShadowCaliber(shadowTestCaliber())
		require.NoError(t, err)

		legacy := fmt.Sprintf("window:%s;universe:%s;cost:%s;matching:%s;turnover:%g;",
			lock.TimeWindow, lock.Universe, lock.Cost, lock.Matching, *lock.TurnoverCap)
		sum := sha256.Sum256([]byte(legacy))
		assert.Equal(t, hex.EncodeToString(sum[:]), lock.Hash)
	})
}

// TestTurnoverCapRenderingAndEquality 直接钉住两个内部渲染/比较函数的三态分支。
//
// 为什么单列：nil 只可能出现在「被改写 / 伪造的锁」上（正常锁定路径不会产出
// nil），所以三态主体用例覆盖不到这两条分支 —— 把 `未配置` 渲染成 `0`、或让
// nil 与 nil 判不等，整包都会绿的。而这两句话正是「0 ≠ 未配置」的最后一道文字
// 防线，必须有判据。
func TestTurnoverCapRenderingAndEquality(t *testing.T) {
	assert.Equal(t, "未配置", formatTurnoverCap(nil), "nil 必须渲染成「未配置」")
	assert.NotEqual(t, "0", formatTurnoverCap(nil), "把未配置渲染成 0 正是这次要消灭的口子")
	assert.Equal(t, "0.3", formatTurnoverCap(ptrF64(0.3)), "生效值沿用 %g")

	assert.True(t, equalTurnoverCap(nil, nil), "nil 只与 nil 相等")
	assert.False(t, equalTurnoverCap(nil, ptrF64(0)), "nil 与显式 0 不是同一回事")
	assert.False(t, equalTurnoverCap(ptrF64(0), nil))
	assert.True(t, equalTurnoverCap(ptrF64(0.3), ptrF64(0.3)))
	assert.False(t, equalTurnoverCap(ptrF64(0.3), ptrF64(0.6)))
}

// TestShadowSpec_JSONTurnoverCapTriState 钉住锁档的**线形状**。
//
// 三态化把字段从 `float64` 改成 `*float64` + `omitempty`，于是线上一共有三种
// 形状，必须各自落到正确的语义上：
//   - 有值        ⇒ `"turnover_cap":0.3`，往返后仍是同口径；
//   - 键缺失      ⇒ 未配置（nil），**不是 0**；
//   - 显式 0      ⇒ 有值且为 0（非 nil），随后被三态判非法 —— 不是「不限」，
//     也不是「未配置」。
//
// 当前仓内还没有 ShadowSpec 的序列化点（见台账 CORE-V2-V25-P2-SHADOW-CALIBER-WIRING），
// 这条用例是接线前置：先把线形状钉住，再接落盘/跨进程。
func TestShadowSpec_JSONTurnoverCapTriState(t *testing.T) {
	lock, err := LockShadowCaliber(shadowTestCaliber())
	require.NoError(t, err)

	raw, err := json.Marshal(lock)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"turnover_cap":0.3`, "有值时字段必须在线上")

	var restored ShadowSpec
	require.NoError(t, json.Unmarshal(raw, &restored))
	require.NotNil(t, restored.TurnoverCap)
	assert.Equal(t, 0.30, *restored.TurnoverCap)
	require.NoError(t, restored.Verify(shadowTestCaliber()), "JSON 往返后仍判同口径")

	var absent ShadowSpec
	require.NoError(t, json.Unmarshal([]byte(`{"hash":"x"}`), &absent))
	assert.Nil(t, absent.TurnoverCap, "键缺失 ⇒ 未配置，不得读成 0")

	rawNil, err := json.Marshal(ShadowSpec{TimeWindow: "2021-01-04~2023-12-29"})
	require.NoError(t, err)
	assert.NotContains(t, string(rawNil), "turnover_cap", "未配置在线上是缺键，不是 0")

	var zero ShadowSpec
	require.NoError(t, json.Unmarshal([]byte(`{"turnover_cap":0}`), &zero))
	require.NotNil(t, zero.TurnoverCap, "显式 0 必须读成「有值且为 0」，不能折成未配置")
	assert.Equal(t, 0.0, *zero.TurnoverCap)

	c := shadowTestCaliber()
	c.TurnoverCap = zero.TurnoverCap
	_, err = LockShadowCaliber(c)
	require.Error(t, err, "线上读回的显式 0 必须被三态判非法")
	assert.Contains(t, err.Error(), "换手上限")
}

// TestShadowSpec_JSONTurnoverCapOffWire 补上「上得了线的另外两态」与「上不了线的
// 两态」，把四态的边界一次说清（接线上限的四态判据在真实调用路径上做不到，
// 原因见台账：core 没有影子执行点；这里钉的是唯一存在的运输带 —— 锁档的线形状）。
//
//   - 负值：JSON 表达得了 ⇒ 读回是**非 nil 的负值**，随后被三态判非法；
//   - NaN / Inf：JSON 表达不了 ⇒ 判据必须落在 `json.Marshal` 上（写进去就红），
//     而不是假装它们也是线形状的一态。进程内传进来那一侧由 `caliberTurnoverCap`
//     判（见 `TestShadowSpec_TurnoverCapThreeState`）。
func TestShadowSpec_JSONTurnoverCapOffWire(t *testing.T) {
	t.Run("负值：读回非 nil 负值，随后被三态判非法", func(t *testing.T) {
		var negative ShadowSpec
		require.NoError(t, json.Unmarshal([]byte(`{"turnover_cap":-0.1}`), &negative))
		require.NotNil(t, negative.TurnoverCap, "负值在线上是「有值」，不是「未配置」")
		assert.Equal(t, -0.1, *negative.TurnoverCap)

		c := shadowTestCaliber()
		c.TurnoverCap = negative.TurnoverCap
		_, err := LockShadowCaliber(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "换手上限")
		assert.Contains(t, err.Error(), "0 / 负数都不是「不限」")
	})

	t.Run("NaN / Inf 无法上线：marshal 直接拒绝", func(t *testing.T) {
		for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			v := bad
			spec := ShadowSpec{TimeWindow: "2021-01-04~2023-12-29", TurnoverCap: &v}
			_, err := json.Marshal(spec)
			require.Error(t, err, "NaN/Inf 不得被写进锁档：%v", bad)
			assert.Contains(t, err.Error(), "unsupported value",
				"坏值必须在写线这一步就红，不能读回来变成某个近似值：%v", err)
		}
	})
}

// TestShadowSpec_FileRoundTrip 是锁档的**落盘往返**判据（OOSLock 有，锁档此前没有）。
//
// 往返要证明两件事，缺一不可：
//  1. 落盘再读回，指纹与五项口径不变 ⇒ 读回的锁档仍能 `Verify` 同一份口径；
//  2. 显式 0 落盘再读回仍是「有值且为 0」，不会被折成「未配置」——
//     这正是「0 = 不限」从线上重新长回来的那条路。
func TestShadowSpec_FileRoundTrip(t *testing.T) {
	lock, err := LockShadowCaliber(shadowTestCaliber())
	require.NoError(t, err)

	raw, err := json.MarshalIndent(lock, "", "  ")
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "shadow_spec.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	readBack, err := os.ReadFile(path)
	require.NoError(t, err)

	var restored ShadowSpec
	require.NoError(t, json.Unmarshal(readBack, &restored))
	assert.Equal(t, lock.Hash, restored.Hash, "落盘不得改动指纹")
	assert.Equal(t, lock.TimeWindow, restored.TimeWindow)
	require.NotNil(t, restored.TurnoverCap)
	assert.Equal(t, 0.30, *restored.TurnoverCap)
	require.NoError(t, restored.Verify(shadowTestCaliber()), "落盘往返后仍判同口径")

	// 显式 0：落盘 → 读回 ⇒ 非 nil 的 0（不是缺键、也不是「不限」）。
	zero := 0.0
	zeroRaw, err := json.Marshal(ShadowSpec{
		TimeWindow:  "2021-01-04~2023-12-29",
		Universe:    "index=000300.SH;pool=",
		Cost:        "model=linear;slippage=0.0005;fees={}",
		Matching:    "fill_timing=next_open;price_limit=ashare_10pct;t_plus=t+1;lot=100",
		TurnoverCap: &zero,
		Hash:        "locked-hash",
	})
	require.NoError(t, err)
	zeroPath := filepath.Join(t.TempDir(), "shadow_spec_zero.json")
	require.NoError(t, os.WriteFile(zeroPath, zeroRaw, 0o600))

	zeroBack, err := os.ReadFile(zeroPath)
	require.NoError(t, err)
	var zeroRestored ShadowSpec
	require.NoError(t, json.Unmarshal(zeroBack, &zeroRestored))
	require.NotNil(t, zeroRestored.TurnoverCap, "显式 0 落盘读回不得折成未配置")
	assert.Equal(t, 0.0, *zeroRestored.TurnoverCap)
}
