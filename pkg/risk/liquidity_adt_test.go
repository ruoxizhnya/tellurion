package risk

// E-V34-3 的 core 侧判据（I-V34.P5 取数口）：ADT 从哪来、按什么口径、缺了算不算。
//
// 与 `TestParticipationCap`（E-V34-2）的分工：
//   - E-V34-2 钉「**拿到的** ADT 怎么用」——参与率截断、向下取整、未知即拒；
//   - 本文件钉「ADT **怎么来的**」——取数窗口、口径身份、缺数据/陈旧/口径漂移
//     一律不可判（`Known == false`），且不存在「Known == true 且 ADT == 0」的形态。
//
// 两者不能互相替代：截断测试拿一个 1e8 的常数喂进去，对「这个 1e8 从哪来」一无所知。

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// adtPortDay 是取数口测试的基准日。
var adtPortDay = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// fakeADTSource 是可控的取数口（每个子用例只改自己关心的那一项事实）。
type fakeADTSource struct {
	reading ADTReading
	err     error
}

func (f fakeADTSource) ADT(string, time.Time) (ADTReading, error) { return f.reading, f.err }

// portCaliber 是一份合法口径：20 日窗口、至少 10 个有效观测、10 天陈旧上限。
func portCaliber() ADTCaliber {
	return ADTCaliber{
		Version:         "adt-20d-median-v1",
		Basis:           ADTBasisVolumeShares,
		Window:          20,
		MinObservations: 10,
		MaxStaleDays:    10,
	}
}

// goodReading 造一份与 portCaliber 相符的读数：1 亿股、20/20 观测、截止当日。
func goodReading() ADTReading {
	return ADTReading{
		Symbol:         "600000.SH",
		AsOf:           adtPortDay,
		LastDate:       adtPortDay,
		Window:         20,
		Observations:   20,
		Volume:         1e8,
		Basis:          ADTBasisVolumeShares,
		CaliberVersion: "adt-20d-median-v1",
	}
}

// requireUnknown 断言「不可判」的完整形态：Known=false、ADT 归零、error 非 nil。
//
// 三条都要查：只查 error 的话，某条分支把 ADT 留成 0 而 Known 误设 true 也能过；
// 只查 Known 的话，「返回 error 但 ADT 带着上次的值」同样能过。
func requireUnknown(t *testing.T, in LiquidityInput, err error) {
	t.Helper()
	require.Error(t, err, "不可判必须带 error，否则调用方会把零值当成结论")
	assert.False(t, in.Known, "不可判时 Known 必须为 false")
	assert.Zero(t, in.ADT, "不可判时 ADT 必须是 0 值占位，不得携带任何可被当作容量的数字")
	assert.NotEmpty(t, in.Reason, "不可判必须点名缺什么")
}

// TestLiquidityADTPort 是取数口的行为判据。
func TestLiquidityADTPort(t *testing.T) {
	t.Parallel()

	t.Run("正常取数：Known=true 且透传口径构成", func(t *testing.T) {
		t.Parallel()

		in, err := ResolveADT(portCaliber(), fakeADTSource{reading: goodReading()}, "600000.SH", adtPortDay)
		require.NoError(t, err)
		assert.True(t, in.Known)
		assert.Equal(t, 1e8, in.ADT)
		assert.Equal(t, 20, in.Window)
		assert.Equal(t, 20, in.Observations)
		assert.Equal(t, adtPortDay, in.LastDate)
		assert.Equal(t, "adt-20d-median-v1", in.CaliberVersion)
		assert.NotEmpty(t, in.Source, "取数口实现名要进审计")
	})

	t.Run("取数口失败 ⇒ 不可判（不得当成 0 成交量放过去）", func(t *testing.T) {
		t.Parallel()

		in, err := ResolveADT(portCaliber(), fakeADTSource{err: errors.New("db timeout")}, "600000.SH", adtPortDay)
		requireUnknown(t, in, err)
		require.ErrorIs(t, err, ErrADTUnavailable)
		assert.Contains(t, in.Reason, "取数口失败")
	})

	t.Run("读数为零/负/非有限 ⇒ 不可判，且不产生 Known=true 的 0", func(t *testing.T) {
		t.Parallel()

		for _, volume := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
			reading := goodReading()
			reading.Volume = volume
			in, err := ResolveADT(portCaliber(), fakeADTSource{reading: reading}, "600000.SH", adtPortDay)
			requireUnknown(t, in, err)
			require.ErrorIs(t, err, ErrADTUnavailable)
		}
	})

	t.Run("有效观测不足口径下限 ⇒ 不可判", func(t *testing.T) {
		t.Parallel()

		reading := goodReading()
		reading.Observations = portCaliber().MinObservations - 1
		in, err := ResolveADT(portCaliber(), fakeADTSource{reading: reading}, "600000.SH", adtPortDay)
		requireUnknown(t, in, err)
		require.ErrorIs(t, err, ErrADTUnavailable)
	})

	t.Run("口径漂移：窗口/版本/基任一不符 ⇒ 拒绝（不是照用）", func(t *testing.T) {
		t.Parallel()

		cases := map[string]func(*ADTReading){
			"窗口 5 日":    func(r *ADTReading) { r.Window = 5 },
			"版本是上一版":    func(r *ADTReading) { r.CaliberVersion = "adt-20d-median-v0" },
			"成交额基":      func(r *ADTReading) { r.Basis = "notional_cny" },
			"串了别的标的":    func(r *ADTReading) { r.Symbol = "000001.SZ" },
			"基准日是昨天":    func(r *ADTReading) { r.AsOf = adtPortDay.AddDate(0, 0, -1) },
			"窗口含未来 bar": func(r *ADTReading) { r.LastDate = adtPortDay.AddDate(0, 0, 1) },
		}
		for name, mutate := range cases {
			mutate := mutate
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				reading := goodReading()
				mutate(&reading)
				in, err := ResolveADT(portCaliber(), fakeADTSource{reading: reading}, "600000.SH", adtPortDay)
				requireUnknown(t, in, err)
				require.ErrorIs(t, err, ErrADTCaliberMismatch)
			})
		}
	})

	t.Run("数据陈旧：超过 MaxStaleDays 即不可判，边界当天仍可用", func(t *testing.T) {
		t.Parallel()

		caliber := portCaliber()

		fresh := goodReading()
		fresh.LastDate = adtPortDay.AddDate(0, 0, -caliber.MaxStaleDays)
		in, err := ResolveADT(caliber, fakeADTSource{reading: fresh}, "600000.SH", adtPortDay)
		require.NoError(t, err, "恰好 %d 天不该判陈旧", caliber.MaxStaleDays)
		assert.True(t, in.Known)

		stale := goodReading()
		stale.LastDate = adtPortDay.AddDate(0, 0, -(caliber.MaxStaleDays + 1))
		in, err = ResolveADT(caliber, fakeADTSource{reading: stale}, "600000.SH", adtPortDay)
		requireUnknown(t, in, err)
		require.ErrorIs(t, err, ErrADTUnavailable)
		assert.Contains(t, in.Reason, "数据未更新")
	})

	t.Run("没有任何 bar（LastDate 零值）⇒ 不可判", func(t *testing.T) {
		t.Parallel()

		reading := goodReading()
		reading.LastDate = time.Time{}
		in, err := ResolveADT(portCaliber(), fakeADTSource{reading: reading}, "600000.SH", adtPortDay)
		requireUnknown(t, in, err)
	})

	t.Run("调用方用错：asOf 零值 / 未接取数口 ⇒ 显式失败", func(t *testing.T) {
		t.Parallel()

		in, err := ResolveADT(portCaliber(), fakeADTSource{reading: goodReading()}, "600000.SH", time.Time{})
		requireUnknown(t, in, err)
		require.ErrorIs(t, err, ErrADTAsOfMissing)

		in, err = ResolveADT(portCaliber(), nil, "600000.SH", adtPortDay)
		requireUnknown(t, in, err)
		require.ErrorIs(t, err, ErrADTSourceMissing)
	})

	t.Run("口径未登记：版本空 / 基不符 / 窗口或阈值非正 ⇒ 拒绝", func(t *testing.T) {
		t.Parallel()

		cases := map[string]func(*ADTCaliber){
			"缺版本":     func(c *ADTCaliber) { c.Version = "  " },
			"基不是股数":   func(c *ADTCaliber) { c.Basis = "notional_cny" },
			"窗口为 0":   func(c *ADTCaliber) { c.Window = 0 },
			"最少观测为 0": func(c *ADTCaliber) { c.MinObservations = 0 },
			"最少观测超窗口": func(c *ADTCaliber) { c.MinObservations = c.Window + 1 },
			"陈旧上限为 0": func(c *ADTCaliber) { c.MaxStaleDays = 0 },
		}
		for name, mutate := range cases {
			mutate := mutate
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				caliber := portCaliber()
				mutate(&caliber)
				in, err := ResolveADT(caliber, fakeADTSource{reading: goodReading()}, "600000.SH", adtPortDay)
				requireUnknown(t, in, err)
				require.ErrorIs(t, err, ErrADTCaliberUnregistered)
			})
		}
	})

	t.Run("确定性：同一输入两次取数逐位一致", func(t *testing.T) {
		t.Parallel()

		caliber := portCaliber()
		source := fakeADTSource{reading: goodReading()}
		first, err := ResolveADT(caliber, source, "600000.SH", adtPortDay)
		require.NoError(t, err)
		second, err := ResolveADT(caliber, source, "600000.SH", adtPortDay)
		require.NoError(t, err)
		assert.Equal(t, first, second)
	})
}
