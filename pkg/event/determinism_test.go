package event

// E-V12-1（I-V12.P2）：逻辑时钟严格单调 + 事件序确定性 + 两次 run 逐位一致。
//
// 判据入口：`go test ./pkg/event -run TestDeterministicOrder -v`（设计 §3 钉定），
// 失败条件「任意位差」。
//
// 本用例钉住四件事：
//  1. 逻辑时钟拒绝回退；
//  2. 同时间戳按「类型优先级 + 序号」出队（与投递序无关）；
//  3. 重复三元键被拒绝（否则出队序会依赖投递序）；
//  4. 同一冻结输入的两次 run 摘要逐位一致，且与到达序无关。

import (
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mkBar(t *testing.T, ts int64, symbol string, close float64) market.MarketBar {
	t.Helper()
	bar, err := market.NewMarketBar(market.MarketBarFields{
		TimestampUTCms: ts,
		Symbol:         symbol,
		Open:           close,
		High:           close,
		Low:            close,
		Close:          close,
		Volume:         1000,
		IsTradable:     true,
		AdjustFactor:   1,
		TradingStatus:  market.TradingStatusTrading,
		Frequency:      market.Freq1d,
		VisibleAt:      time.UnixMilli(ts),
		PriceUnit:      market.PriceUnitCNYPerShare,
		VolumeUnit:     market.VolumeUnitShare,
	})
	require.NoError(t, err)
	return bar
}

func TestDeterministicOrder(t *testing.T) {
	t.Parallel()

	// ── 1. 逻辑时钟拒绝回退 ──────────────────────────────────────────
	c := NewClock()
	require.NoError(t, c.Advance(100))
	require.NoError(t, c.Advance(100), "同一时间戳允许")
	require.NoError(t, c.Advance(200))
	err := c.Advance(150)
	require.Error(t, err, "时钟不得回退")
	assert.ErrorIs(t, err, ErrTimeRegression)

	// ── 2/3. 同时间戳按类型+序号出队，重复键拒绝 ────────────────────
	const ts = int64(1_700_000_000_000)
	sig, err := market.NewSignalEvent("600000.SH", ts, time.UnixMilli(ts), 0.5, "test", 7)
	require.NoError(t, err)
	mkt, err := market.NewMarketEvent(mkBar(t, ts, "600000.SH", 10), 7)
	require.NoError(t, err)

	q := NewQueue(NewClock())
	// 故意先投信号（秩 1），后投行情（秩 0）。
	require.NoError(t, q.Push(sig))
	require.NoError(t, q.Push(mkt))
	// 重复投递同一行情事件（同 时间/类型/序号）必须被拒。
	require.ErrorIs(t, q.Push(mkt), ErrDuplicateEvent)

	first, err := q.Pop()
	require.NoError(t, err)
	assert.Equal(t, market.EventTypeMarket, first.EventType(), "同时间戳行情先于信号出队")
	second, err := q.Pop()
	require.NoError(t, err)
	assert.Equal(t, market.EventTypeSignal, second.EventType())

	// ── 4. 两次 run 逐位一致 + 到达序无关 ───────────────────────────
	bars := []market.MarketBar{
		mkBar(t, ts, "000001.SZ", 12),
		mkBar(t, ts, "600000.SH", 10),
		mkBar(t, ts-86_400_000, "600000.SH", 9.9),
		mkBar(t, ts+86_400_000, "000001.SZ", 12.1),
	}

	r1, err := Run(bars)
	require.NoError(t, err)
	r2, err := Run(bars)
	require.NoError(t, err)
	assert.Equal(t, r1.Digest, r2.Digest, "同一输入的两次 run 必须逐位一致")
	assert.Equal(t, r1.Events, 4)

	// 逆序到达：归并序应只取决于集合，与到达序无关。
	reversed := make([]market.MarketBar, len(bars))
	for i := range bars {
		reversed[i] = bars[len(bars)-1-i]
	}
	r3, err := Run(reversed)
	require.NoError(t, err)
	assert.Equal(t, r1.Digest, r3.Digest, "到达序不得决定归并序（ADR-044 D3）")
}
