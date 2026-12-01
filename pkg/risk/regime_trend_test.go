package risk

// 趋势方向可达性判据（DD-10）。
//
// 背景：`detectTrend` 曾把最近 20 个收盘价**反序**喂给 OLS 斜率（`recentPrices[i] =
// ohlcv[len-1-i]`），上行行情斜率恒为负、下行恒为正；而 bull 分支要求 `slope > 0`、
// bear 分支要求 `slope < 0`，于是单边行情**永远**落 `sideways`。也就是说
// regime 的 Trend 字段在生产里只有 `sideways` 一个取值，所有依赖「趋势方向」的
// 下游（仓位倍数、归因切片、监控面）实际都在看一个常量。
//
// 这条用例就是那个缺陷的判据：单边上涨必须 bull、单边下跌必须 bear，修完才绿。

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
)

// monotonicBars 生成单边行情：每日按 dailyReturn 复利，无噪声（方向唯一确定）。
func monotonicBars(symbol string, days int, start, dailyReturn float64) []domain.OHLCV {
	price := start
	bars := make([]domain.OHLCV, 0, days)
	for i := 0; i < days; i++ {
		price *= 1 + dailyReturn
		bars = append(bars, domain.OHLCV{
			Symbol: symbol,
			Open:   price, High: price, Low: price, Close: price, Volume: 1_000_000,
		})
	}
	return bars
}

func newTrendDetector() *RegimeDetector {
	return NewRegimeDetector(RegimeConfig{FastMAPeriod: 20, SlowMAPeriod: 60, VolLookback: 120}, zerolog.Nop())
}

// TestTrendDirectionIsReachable 是 DD-10 的主判据（规则层）。
func TestTrendDirectionIsReachable(t *testing.T) {
	rd := newTrendDetector()

	cases := []struct {
		name  string
		bars  []domain.OHLCV
		want  string
		rules string
	}{
		{"单边上涨必须落 bull", monotonicBars("600000.SH", 120, 100, 0.004), "bull",
			"fastMA/slowMA > 1.02 且近 20 日斜率 > 0"},
		{"单边下跌必须落 bear", monotonicBars("600000.SH", 120, 100, -0.004), "bear",
			"fastMA/slowMA < 0.98 且近 20 日斜率 < 0"},
		{"横盘必须落 sideways", monotonicBars("600000.SH", 120, 100, 0), "sideways",
			"两侧都不满足（容差 2%）"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, rd.detectTrend(tc.bars), "判定规则：%s", tc.rules)
		})
	}
}

// TestDetectRegimeReportsTrendDirection 钉住公开入口：方向必须能穿过
// `DetectRegime` 出来（而不是只在内部函数里可达）。
func TestDetectRegimeReportsTrendDirection(t *testing.T) {
	rd := newTrendDetector()
	ctx := context.Background()

	up, err := rd.DetectRegime(ctx, monotonicBars("600000.SH", 120, 100, 0.004))
	require.NoError(t, err)
	assert.Equal(t, "bull", up.Trend, "单边上涨经 DetectRegime 也必须是 bull")

	down, err := rd.DetectRegime(ctx, monotonicBars("600000.SH", 120, 100, -0.004))
	require.NoError(t, err)
	assert.Equal(t, "bear", down.Trend, "单边下跌经 DetectRegime 也必须是 bear")

	flat, err := rd.DetectRegime(ctx, monotonicBars("600000.SH", 120, 100, 0))
	require.NoError(t, err)
	assert.Equal(t, "sideways", flat.Trend)
}

// TestTrendSlopeUsesChronologicalOrder 把根因钉在斜率本身：
// 同一串**时间正序**的价格，斜率符号必须与价格走向一致。
//
// 只断言 trend 的话，「把 ratio 符号改掉」这种错误修法也能让上层用例变绿；
// 这一条要求斜率自己是对的。
func TestTrendSlopeUsesChronologicalOrder(t *testing.T) {
	rd := newTrendDetector()

	rising := make([]float64, 20)
	falling := make([]float64, 20)
	for i := 0; i < 20; i++ {
		rising[i] = 100 + float64(i)
		falling[i] = 100 - float64(i)
	}
	assert.Positive(t, rd.calculateSlope(rising), "时间正序的上涨序列斜率必须为正")
	assert.Negative(t, rd.calculateSlope(falling), "时间正序的下跌序列斜率必须为负")
}
