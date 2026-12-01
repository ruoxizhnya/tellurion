package backtest

// E-V34-3 的 core 适配层判据：日线 → `risk.ADTReading` → 流动性门输入。
//
// 这条钉三件事：取数窗口是「asOf 前 60 自然日」（口径窗口仍是 20 个交易日）、
// 读数带口径身份、读取失败时错误原样上抛并由取数口判成 `Known == false`
// （而不是造一个 0 股读数让流动性门当成「零容量」拒单或「无约束」放行）。

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/risk"
)

// fakeBarReader 记录取数区间，并按需返回夹具或错误。
type fakeBarReader struct {
	bars     []domain.OHLCV
	err      error
	from, to time.Time
	calls    int
}

func (f *fakeBarReader) DailyBars(_ string, from, to time.Time) ([]domain.OHLCV, error) {
	f.calls++
	f.from, f.to = from, to
	return f.bars, f.err
}

func TestADTProvider(t *testing.T) {
	t.Parallel()

	const symbol = "600000.SH"
	asOf := adtDay.AddDate(0, 0, ADTWindow-1)

	t.Run("取数窗口与口径窗口：60 自然日取数、20 交易日定口径", func(t *testing.T) {
		t.Parallel()

		reader := &fakeBarReader{bars: adtSeries(symbol, adtDay, adtLinear(ADTWindow))}
		reading, err := ADTProvider{Bars: reader}.ADT(symbol, asOf)
		require.NoError(t, err)

		assert.Equal(t, asOf.AddDate(0, 0, -ADTLookbackCalendarDays), reader.from,
			"取数窗口必须是 asOf 往前的 3×20 自然日（宽出来给节假日，口径窗口仍由 ComputeADT 裁到 20）")
		assert.Equal(t, asOf, reader.to, "取数上界必须是 asOf（含当日），不得取「最新」")

		assert.Equal(t, ADTWindow, reading.Window)
		assert.Equal(t, ADTWindow, reading.Observations)
		assert.Equal(t, 10.5, reading.Volume, "1..20 的中位 = (10+11)/2 = 10.5")
		assert.Equal(t, asOf, reading.LastDate)
		assert.Equal(t, risk.ADTBasisVolumeShares, reading.Basis)
		assert.Equal(t, ADTCaliberVersion, reading.CaliberVersion)
	})

	t.Run("端到端：读数经取数口判定为 Known=true", func(t *testing.T) {
		t.Parallel()

		reader := &fakeBarReader{bars: adtSeries(symbol, adtDay, adtLinear(ADTWindow))}
		in, err := risk.ResolveADT(ADTCaliber(), ADTProvider{Bars: reader}, symbol, asOf)
		require.NoError(t, err)
		assert.True(t, in.Known)
		assert.Equal(t, 10.5, in.ADT)
	})

	t.Run("读取器失败 ⇒ 错误上抛，并且经取数口判成不可判（不是 0 容量）", func(t *testing.T) {
		t.Parallel()

		boom := errors.New("db timeout")
		provider := ADTProvider{Bars: &fakeBarReader{err: boom}}

		reading, err := provider.ADT(symbol, asOf)
		require.Error(t, err)
		require.ErrorIs(t, err, boom, "底层错误必须可追溯")
		assert.Zero(t, reading.Volume, "失败时不得返回可当容量用的数字")

		in, err := risk.ResolveADT(ADTCaliber(), provider, symbol, asOf)
		require.Error(t, err)
		assert.False(t, in.Known, "取数失败只能是「不可判」，不能是「零容量」")
		assert.Zero(t, in.ADT)
	})

	t.Run("序列不足/空 ⇒ ComputeADT 的错误原样上抛", func(t *testing.T) {
		t.Parallel()

		for name, bars := range map[string][]domain.OHLCV{
			"空序列":   nil,
			"不足 20": adtSeries(symbol, adtDay, adtLinear(ADTWindow-1)),
		} {
			bars := bars
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				reading, err := ADTProvider{Bars: &fakeBarReader{bars: bars}}.ADT(symbol, adtPortDayForBacktest())
				require.Error(t, err)
				assert.Zero(t, reading.Volume)
			})
		}
	})

	t.Run("未接读取器 ⇒ 显式失败（不默认返回 0）", func(t *testing.T) {
		t.Parallel()

		reading, err := ADTProvider{}.ADT(symbol, asOf)
		require.Error(t, err)
		assert.Zero(t, reading.Volume)
		assert.False(t, math.IsNaN(reading.Volume))
	})
}

// adtPortDayForBacktest 给「空序列 / 不足 20 根」用例一个明确的基准日，
// 避免各写各的日期。
func adtPortDayForBacktest() time.Time {
	return adtDay.AddDate(0, 0, ADTLookbackCalendarDays)
}
