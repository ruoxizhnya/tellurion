package marketdata

// I-V28.P4 / E-V28-1 的验收腿：`pkg/marketdata -run TestAssembly`。
//
// 证三件事：
//  1. 源声明缺单位 / 缺频率 / 缺状态 ⇒ 装配失败（适配器缺失启动即红）；
//  2. 行缺 visible_at / 缺频率 / 频率与源不符 ⇒ 拒绝装配（不补默认值）；
//  3. 装配成功后的 bar 是契约 `market.MarketBar`，单位、时点、状态逐项可控，
//     且 `VisibleBy` 的 PIT 语义按 `visible_at <= as_of` 生效。

import (
	"context"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assemblySpec 是合法源声明（日线前复权，单位 CNY/share + share）。
func assemblySpec() BarSourceSpec {
	return BarSourceSpec{
		Name:          "ohlcv_daily_qfq",
		Frequency:     market.Freq1d,
		PriceUnit:     market.PriceUnitCNYPerShare,
		VolumeUnit:    market.VolumeUnitShare,
		AdjustFactor:  1.0,
		TradingStatus: market.TradingStatusTrading,
	}
}

// assemblyRow 是一条合法的日线行（收盘后 15:00 CST 可见）。
func assemblyRow(day time.Time) market.OHLCV {
	visible := time.Date(day.Year(), day.Month(), day.Day(), 15, 0, 0, 0, time.FixedZone("CST", 8*3600))
	return market.OHLCV{
		Symbol:    "600000.SH",
		Date:      day,
		Open:      10,
		High:      11,
		Low:       9.5,
		Close:     10.5,
		Volume:    1_000_000,
		Frequency: market.Freq1d,
		VisibleAt: visible,
	}
}

func TestAssembly(t *testing.T) {
	day := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)

	t.Run("源声明缺项即装配失败", func(t *testing.T) {
		cases := []struct {
			name string
			mut  func(*BarSourceSpec)
		}{
			{"缺源名", func(s *BarSourceSpec) { s.Name = "" }},
			{"缺频率", func(s *BarSourceSpec) { s.Frequency = "" }},
			{"缺价格单位", func(s *BarSourceSpec) { s.PriceUnit = "" }},
			{"缺成交量单位", func(s *BarSourceSpec) { s.VolumeUnit = "" }},
			{"缺复权因子", func(s *BarSourceSpec) { s.AdjustFactor = 0 }},
			{"缺交易状态", func(s *BarSourceSpec) { s.TradingStatus = "" }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				spec := assemblySpec()
				tc.mut(&spec)
				asm, err := NewBarAssembler(spec)
				require.Error(t, err, "源声明不完整必须装配失败（fail-closed）")
				assert.Nil(t, asm)
			})
		}
	})

	t.Run("合法源声明可装配", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		assert.Equal(t, market.Freq1d, asm.Spec().Frequency)
	})

	t.Run("行缺 visible_at 拒绝", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		row := assemblyRow(day)
		row.VisibleAt = time.Time{}
		_, err = asm.Assemble(row)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "visible_at")
	})

	t.Run("行缺频率拒绝", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		row := assemblyRow(day)
		row.Frequency = ""
		_, err = asm.Assemble(row)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "频率")
	})

	t.Run("行频率与源声明不符拒绝", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		row := assemblyRow(day)
		row.Frequency = market.Freq1m
		_, err = asm.Assemble(row)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "1m")
	})

	t.Run("装配成功保留单位与 PIT 时点", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		bar, err := asm.Assemble(assemblyRow(day))
		require.NoError(t, err)

		assert.Equal(t, "600000.SH", bar.Symbol())
		assert.Equal(t, market.Freq1d, bar.Frequency())
		assert.Equal(t, market.PriceUnitCNYPerShare, bar.PriceUnit())
		assert.Equal(t, market.VolumeUnitShare, bar.VolumeUnit())
		assert.Equal(t, market.TradingStatusTrading, bar.TradingStatus())
		assert.True(t, bar.IsTradable(), "有成交且状态可交易 ⇒ 可成交")
		assert.Equal(t, day.UnixMilli(), bar.TimestampUTCms())
		assert.Equal(t, 10.5, bar.Close())

		visible := bar.VisibleAt()
		assert.False(t, bar.VisibleBy(visible.Add(-time.Second)), "收盘前该 bar 不可见")
		assert.True(t, bar.VisibleBy(visible), "收盘时刻起可见（visible_at <= as_of）")
	})

	t.Run("涨跌停按行覆盖状态", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)

		up := assemblyRow(day)
		up.LimitUp = true
		bar, err := asm.Assemble(up)
		require.NoError(t, err)
		assert.Equal(t, market.TradingStatusLimitUp, bar.TradingStatus())

		down := assemblyRow(day)
		down.LimitDown = true
		bar, err = asm.Assemble(down)
		require.NoError(t, err)
		assert.Equal(t, market.TradingStatusLimitDown, bar.TradingStatus())

		both := assemblyRow(day)
		both.LimitUp, both.LimitDown = true, true
		_, err = asm.Assemble(both)
		require.Error(t, err, "同时涨停跌停是矛盾数据，必须拒绝")
	})

	t.Run("零成交量不可成交", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		row := assemblyRow(day)
		row.Volume = 0
		bar, err := asm.Assemble(row)
		require.NoError(t, err)
		assert.False(t, bar.IsTradable())
	})

	t.Run("批量装配错误点名第几条", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		bad := assemblyRow(day.AddDate(0, 0, 1))
		bad.VisibleAt = time.Time{}
		_, err = asm.AssembleBars([]market.OHLCV{assemblyRow(day), bad})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "第 1 条")
	})

	t.Run("Load 缺适配器拒绝", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		_, err = asm.Load(context.Background(), nil, "600000.SH", day, day)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "适配器")
	})

	t.Run("Load 走源并装配", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		src := &stubBarReader{rows: []market.OHLCV{assemblyRow(day)}}
		bars, err := asm.Load(context.Background(), src, "600000.SH", day, day.AddDate(0, 0, 1))
		require.NoError(t, err)
		require.Len(t, bars, 1)
		assert.Equal(t, market.Freq1d, src.gotFreq, "装配层必须按源声明的频率取数")
	})

	t.Run("源报错向上传递", func(t *testing.T) {
		asm, err := NewBarAssembler(assemblySpec())
		require.NoError(t, err)
		_, err = asm.Load(context.Background(), &stubBarReader{err: assert.AnError}, "600000.SH", day, day)
		require.ErrorIs(t, err, assert.AnError)
	})
}

// stubBarReader 是 BarReader 的测试替身。
type stubBarReader struct {
	rows    []market.OHLCV
	err     error
	gotFreq market.Frequency
}

func (s *stubBarReader) Bars(_ context.Context, freq market.Frequency, _ string, _, _ time.Time) ([]market.OHLCV, error) {
	s.gotFreq = freq
	return s.rows, s.err
}
