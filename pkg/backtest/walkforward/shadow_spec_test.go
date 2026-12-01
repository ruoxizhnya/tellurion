package walkforward

// V-25.P2 · 同口径锁的执法测试（E-V25-1 的 core 腿）。
//
// 钉住三件事：
//  1. 五项口径（时间窗/标的池/成本/撮合/换手）任一被改 ⇒ 任务失败并**点名**；
//  2. 同口径但表达顺序不同的输入（票池顺序、费率 map 迭代顺序）⇒ 放行，
//     不能因为 map/切片顺序造成假红；
//  3. 口径未定义（无时间窗/无票池）⇒ 拒绝锁定，不允许把「没配」当「一致」。

import (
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
		TurnoverCap: 0.30,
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
		c.TurnoverCap = 0.60
		err := lock.Verify(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "换手上限")
	})

	t.Run("多处同时改：错误里逐项列出", func(t *testing.T) {
		c := base
		c.RunSpec.End = base.RunSpec.End.AddDate(0, 0, 5)
		c.RunSpec.Slippage = 0.003
		c.TurnoverCap = 0.9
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
		tampered.TurnoverCap = 99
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
		c.TurnoverCap = -0.1
		_, err := LockShadowCaliber(c)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "换手上限")
	})
}
