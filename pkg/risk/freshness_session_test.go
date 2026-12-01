package risk

// E-V42-7 的主体判据：**交易龄**（只累计交易时段内的时间）。
//
// 三条反证各有用例：
//   - 缺时戳当新鲜 ⇒ `TestSessionFreshnessRejectsMissingAsOf`（以及 `TradingAge` 的零 as-of 腿）；
//   - 陈旧判新鲜 ⇒ `TestSessionFreshnessStaleIsRejected`；
//   - 非交易时段算错 ⇒ `TestTradingAgeSkipsNonTradingTime`（周末/午休/隔夜/长假四腿）。
//
// 判据口径：2026-12-01 是周二；2026-12-04 周五；12-05/06 周末；12-07 周一。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTradingAgeSkipsNonTradingTime(t *testing.T) {
	t.Parallel()

	// 交易日集合：12-01(二) 12-02(三) 12-03(四) 12-04(五) 12-07(一) 12-08(二)
	days := []time.Time{
		day(2026, 12, 1), day(2026, 12, 2), day(2026, 12, 3),
		day(2026, 12, 4), day(2026, 12, 7), day(2026, 12, 8),
	}
	cfg := sessionConfig(&fakeCalendar{days: days}, 4*time.Hour)

	cases := []struct {
		name     string
		asOf     time.Time
		decision time.Time
		want     time.Duration
		why      string
	}{
		{
			name: "同日半小时", asOf: mkt(2026, 12, 1, 9, 30), decision: mkt(2026, 12, 1, 10, 0),
			want: 30 * time.Minute,
		},
		{
			name: "跨午休只计两段", asOf: mkt(2026, 12, 1, 11, 0), decision: mkt(2026, 12, 1, 13, 30),
			want: time.Hour, why: "11:00–11:30 半小时 + 13:00–13:30 半小时；11:30–13:00 午休不流动",
		},
		{
			name: "隔夜不流动", asOf: mkt(2026, 12, 1, 14, 0), decision: mkt(2026, 12, 2, 10, 0),
			want: time.Hour + 30*time.Minute, why: "当日 14:00–15:00 一小时 + 次日 09:30–10:00 半小时",
		},
		{
			name: "周末不流动（周五收盘价到周六仍是最近可得）",
			asOf: mkt(2026, 12, 4, 15, 0), decision: mkt(2026, 12, 5, 10, 0),
			want: 0, why: "按墙钟是 19 小时，按交易时钟是 0 —— 周末没有更新的价格可以拿",
		},
		{
			name: "跨周末只累计交易日", asOf: mkt(2026, 12, 4, 15, 0), decision: mkt(2026, 12, 7, 15, 0),
			want: 4 * time.Hour, why: "周一一个完整交易日；周六周日不计",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			age, err := cfg.TradingAge(context.Background(), tc.asOf, tc.decision)
			require.NoError(t, err)
			assert.Equal(t, tc.want, age, tc.why)
		})
	}

	// 长假：12-07（周一）不在日历里 ⇒ 那一段不流动。开市那一刻，长假前的收盘价交易龄是 0。
	// 这是判据的**刻意选择**（非交易时段不产生新的价格，也就不产生「陈旧」）：
	// 它同时意味着「长假前的价」不会被交易龄抓到 —— 要防这一档得另加墙钟上界，本条不做。
	holiday := sessionConfig(&fakeCalendar{days: []time.Time{day(2026, 12, 4), day(2026, 12, 8)}}, 4*time.Hour)
	age, err := holiday.TradingAge(context.Background(), mkt(2026, 12, 4, 15, 0), mkt(2026, 12, 8, 9, 30))
	require.NoError(t, err)
	assert.Zero(t, age, "长假期间不流动（12-07 休市样例）")
}

func TestSessionFreshnessStaleIsRejected(t *testing.T) {
	t.Parallel()

	// 三个交易小时的上限：周一到收盘已累计四个交易小时 ⇒ 必须判陈旧。
	cfg := sessionConfig(&fakeCalendar{days: []time.Time{
		day(2026, 12, 4), day(2026, 12, 7),
	}}, 3*time.Hour)

	fresh := ReferenceQuote{Price: 10, AsOf: mkt(2026, 12, 7, 14, 0), Source: SourceRealtimeQuote}
	require.NoError(t, cfg.Check(context.Background(), fresh, mkt(2026, 12, 7, 15, 0)))

	stale := ReferenceQuote{Price: 10, AsOf: mkt(2026, 12, 4, 15, 0), Source: SourceRealtimeQuote}
	err := cfg.Check(context.Background(), stale, mkt(2026, 12, 7, 15, 0))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "过期")
	assert.Contains(t, err.Error(), "4h0m0s", "错误必须点名实际交易龄，否则无法判断是阈值还是口径问题")

	// 同一份「过期」的价，在周末决策时交易龄为 0 ⇒ 不算陈旧（不因休市惩罚）。
	require.NoError(t, cfg.Check(context.Background(), stale, mkt(2026, 12, 5, 10, 0)))
}

// TestSessionFreshnessWallClockCatchesHolidayPrice 钉住墙钟上界的存在理由：
// 「节前收盘价在节后开市那一刻」交易龄恰为 0 —— 只判交易龄会把它判成新鲜，而它正是
// 这道门要拦的。反过来，上界也不能误杀常规周末（否则每个周一开盘都陈旧）。
func TestSessionFreshnessWallClockCatchesHolidayPrice(t *testing.T) {
	t.Parallel()

	fridayClose := ReferenceQuote{Price: 10, AsOf: mkt(2026, 12, 4, 15, 0), Source: SourceMarketBar}

	// 常规周末：周五 15:00 → 周一 09:30，交易龄 0、墙钟 66.5h ≤ 72h ⇒ 新鲜。
	weekend := sessionConfig(&fakeCalendar{days: []time.Time{day(2026, 12, 4), day(2026, 12, 7)}}, 4*time.Hour)
	require.NoError(t, weekend.Check(context.Background(), fridayClose, mkt(2026, 12, 7, 9, 30)),
		"常规周末必须放行，否则每个周一开盘都会被判陈旧")

	// 周末 + 1 个额外休市日（12-07 不在日历）：日历只说 12-08 开市，交易龄仍是 0，
	// 但墙钟已是 90.5h > 72h ⇒ 节前收盘价必须判陈旧。
	holiday := sessionConfig(&fakeCalendar{days: []time.Time{day(2026, 12, 4), day(2026, 12, 8)}}, 4*time.Hour)
	decision := mkt(2026, 12, 8, 9, 30)

	age, err := holiday.TradingAge(context.Background(), fridayClose.AsOf, decision)
	require.NoError(t, err)
	require.Zero(t, age, "前提：休市期间交易时钟不流动，所以交易龄确实是 0")

	err = holiday.Check(context.Background(), fridayClose, decision)
	require.Error(t, err, "交易龄 0 不等于新鲜：节前收盘价在节后开市必须判陈旧")
	assert.Contains(t, err.Error(), "墙钟")
	assert.Contains(t, err.Error(), "90h30m0s", "错误必须点名实际墙钟龄")

	// 开市后的新价两条都满足 ⇒ 放行。
	freshAfterOpen := ReferenceQuote{Price: 10, AsOf: mkt(2026, 12, 8, 9, 50), Source: SourceRealtimeQuote}
	require.NoError(t, holiday.Check(context.Background(), freshAfterOpen, mkt(2026, 12, 8, 10, 0)))
}

func TestSessionFreshnessRejectsMissingAsOf(t *testing.T) {
	t.Parallel()

	cfg := sessionConfig(&fakeCalendar{days: []time.Time{day(2026, 12, 1)}}, 4*time.Hour)

	// 持仓价：有价、无时戳 ⇒ 不可判（不是新鲜，也不是过期）。
	_, err := cfg.TradingAge(context.Background(), time.Time{}, mkt(2026, 12, 1, 10, 0))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrFreshnessUndecidable))

	err = cfg.Check(context.Background(), ReferenceQuote{Price: 10, Source: SourceBrokerPosition}, mkt(2026, 12, 1, 10, 0))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "没有 as-of")

	// 缺决策时刻同样不可判。
	_, err = cfg.TradingAge(context.Background(), mkt(2026, 12, 1, 10, 0), time.Time{})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrFreshnessUndecidable))

	// 未来时戳是口径错位，不是「更新鲜」。
	_, err = cfg.TradingAge(context.Background(), mkt(2026, 12, 1, 10, 1), mkt(2026, 12, 1, 10, 0))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "未来时戳")
}

func TestTradingAgeUndecidableSources(t *testing.T) {
	t.Parallel()

	t.Run("日历读失败 ⇒ 不可判", func(t *testing.T) {
		t.Parallel()
		cfg := sessionConfig(&fakeCalendar{err: errors.New("data 502")}, 4*time.Hour)
		_, err := cfg.TradingAge(context.Background(), mkt(2026, 12, 1, 9, 30), mkt(2026, 12, 1, 10, 0))
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCalendarUnavailable))
		assert.Contains(t, err.Error(), "data 502")
	})

	t.Run("决策日是工作日却不在日历 ⇒ 不可判", func(t *testing.T) {
		t.Parallel()
		cfg := sessionConfig(&fakeCalendar{days: []time.Time{day(2026, 12, 4)}}, 4*time.Hour)
		_, err := cfg.TradingAge(context.Background(), mkt(2026, 12, 4, 15, 0), mkt(2026, 12, 7, 10, 0))
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCalendarDayUnknown))
	})

	t.Run("时戳落在工作日盘中、日历却不含该日 ⇒ 矛盾、不可判", func(t *testing.T) {
		t.Parallel()
		// 决策日 12-02 在日历里，as-of 日 12-01（周二 10:00，盘中）不在。
		cfg := sessionConfig(&fakeCalendar{days: []time.Time{day(2026, 12, 2)}}, 4*time.Hour)
		_, err := cfg.TradingAge(context.Background(), mkt(2026, 12, 1, 10, 0), mkt(2026, 12, 2, 10, 30))
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCalendarContradiction))
	})

	t.Run("周末决策不要求日历含周末", func(t *testing.T) {
		t.Parallel()
		cfg := sessionConfig(&fakeCalendar{days: []time.Time{day(2026, 12, 4)}}, 4*time.Hour)
		age, err := cfg.TradingAge(context.Background(), mkt(2026, 12, 4, 15, 0), mkt(2026, 12, 6, 12, 0))
		require.NoError(t, err)
		assert.Zero(t, age)
	})
}

func TestSessionFreshnessConfigValidation(t *testing.T) {
	t.Parallel()

	days := []time.Time{day(2026, 12, 1)}
	valid := sessionConfig(&fakeCalendar{days: days}, 4*time.Hour)
	require.NoError(t, valid.Validate())

	t.Run("阈值为零即配置错（不是「用默认」）", func(t *testing.T) {
		t.Parallel()
		cfg := valid
		cfg.MaxTradingAge = 0
		err := cfg.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MaxTradingAge")
	})

	t.Run("墙钟阈值为零同样是配置错", func(t *testing.T) {
		t.Parallel()
		cfg := valid
		cfg.MaxWallAge = 0
		err := cfg.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MaxWallAge", "只判交易龄会放过「节前价在节后开市」，这条上界不可省")
	})

	t.Run("缺日历/缺时区/缺时段都拒绝装配", func(t *testing.T) {
		t.Parallel()
		noCal := valid
		noCal.Calendar = nil
		require.Error(t, noCal.Validate())

		noLoc := valid
		noLoc.Location = nil
		require.Error(t, noLoc.Validate())

		noSessions := valid
		noSessions.Sessions = nil
		require.Error(t, noSessions.Validate(), "空时段会把任何窗口的交易龄都算成 0")
	})

	t.Run("时段非法或重叠都拒绝", func(t *testing.T) {
		t.Parallel()
		bad := valid
		bad.Sessions = []Session{{Start: 11 * time.Hour, End: 10 * time.Hour}}
		require.Error(t, bad.Validate())

		overlap := valid
		overlap.Sessions = []Session{
			{Start: 9*time.Hour + 30*time.Minute, End: 11*time.Hour + 30*time.Minute},
			{Start: 11 * time.Hour, End: 15 * time.Hour},
		}
		err := overlap.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "重叠")
	})
}

// ─── 替身 ────────────────────────────────────────────────────────────

// mkt 构造市场时区（Asia/Shanghai）下的时刻，避免用例里到处写 FixedZone。
func mkt(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, MarketLocation())
}

// sessionConfig 用默认时段 + 市场时区装配一份判据配置（只替换日历与交易龄阈值）。
//
// 墙钟上界给 72h（日线推荐值：容得下常规周末 66.5h、容不下长假）。要用别的墙钟上界的
// 用例直接改字段 —— 它同样必填，这里不给「零值也行」的口子。
func sessionConfig(calendar TradingCalendar, maxTradingAge time.Duration) SessionFreshnessConfig {
	return SessionFreshnessConfig{
		MaxTradingAge: maxTradingAge,
		MaxWallAge:    72 * time.Hour,
		Calendar:      calendar,
		Sessions:      DefaultSessions(),
		Location:      MarketLocation(),
	}
}

// fakeCalendar 是交易日历替身：只返回窗口内的交易日，可注入错误。
type fakeCalendar struct {
	days []time.Time
	err  error
}

func (f *fakeCalendar) GetTradingDays(_ context.Context, start, end time.Time) ([]time.Time, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []time.Time
	for _, d := range f.days {
		if !d.Before(start) && !d.After(end) {
			out = append(out, d)
		}
	}
	return out, nil
}
