package backtest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
)

// E-V31-3（I-V31.P5）：回测名单按**公告时间**生效，事后名单不得回灌。
//
// 判据：拿「决策时点之后才成立的名单」回测 ⇒ 报错（不是悄悄按当前名单拦截）；
// 公告前的时间点不得看到条目；过期 / 未生效 / 已移除不拦截。

func pitDay(d int) time.Time { return time.Date(2026, 3, d, 9, 30, 0, 0, time.UTC) }

func pitEntry(symbol, reason string, announce, effective, expires time.Time, status string) risk.BlacklistEntry {
	return risk.BlacklistEntry{
		Symbol:        symbol,
		Reason:        reason,
		Source:        "csrc",
		AnnounceTime:  announce,
		EffectiveFrom: effective,
		ExpiresAt:     expires,
		Status:        status,
	}
}

func TestBlacklistPIT(t *testing.T) {
	t.Parallel()

	t.Run("决策时点早于名单 as_of ⇒ 拒绝（事后名单回灌）", func(t *testing.T) {
		t.Parallel()
		list := risk.BlacklistList{ListID: "gov-2026w11", Entries: []risk.BlacklistEntry{
			pitEntry("000001.SZ", "penalty", pitDay(1), pitDay(1), pitDay(31), risk.BlacklistStatusActive),
		}}
		view, err := NewBlacklistPIT(pitDay(10), list)
		require.NoError(t, err)

		reason, blocked, err := view.Blocked("000001.SZ", pitDay(2))
		require.Error(t, err, "用 03-10 的名单判定 03-02 必须失败，而不是按该名单拦截")
		assert.False(t, blocked)
		assert.Empty(t, reason)
		assert.Contains(t, err.Error(), "事后名单不得回灌")
	})

	t.Run("按公告时间生效：公告前不可见，公告后拦截", func(t *testing.T) {
		t.Parallel()
		// 名单快照时点早于条目公告：条目在名单内容里，但公告前对决策不可见。
		list := risk.BlacklistList{ListID: "gov-2026w10", Entries: []risk.BlacklistEntry{
			pitEntry("000002.SZ", "investigation", pitDay(5), pitDay(1), pitDay(31), risk.BlacklistStatusActive),
		}}
		view, err := NewBlacklistPIT(pitDay(1), list)
		require.NoError(t, err)

		reason, blocked, err := view.Blocked("000002.SZ", pitDay(2))
		require.NoError(t, err)
		assert.False(t, blocked, "公告前不得拦截（否则就是用未来信息回测）")
		assert.Empty(t, reason)

		reason, blocked, err = view.Blocked("000002.SZ", pitDay(6))
		require.NoError(t, err)
		assert.True(t, blocked, "公告后且落在生效窗口内必须拦截")
		assert.Equal(t, "investigation", reason)
	})

	t.Run("未生效 / 已过期 / 已移除不拦截", func(t *testing.T) {
		t.Parallel()
		list := risk.BlacklistList{ListID: "gov-2026w10", Entries: []risk.BlacklistEntry{
			pitEntry("000003.SZ", "not yet", pitDay(1), pitDay(10), pitDay(31), risk.BlacklistStatusActive),
			pitEntry("000004.SZ", "expired", pitDay(1), pitDay(1), pitDay(5), risk.BlacklistStatusActive),
			pitEntry("000005.SZ", "removed", pitDay(1), pitDay(1), pitDay(31), risk.BlacklistStatusRemoved),
		}}
		view, err := NewBlacklistPIT(pitDay(1), list)
		require.NoError(t, err)

		cases := []struct {
			symbol string
			at     time.Time
			why    string
		}{
			{"000003.SZ", pitDay(2), "生效窗口尚未开始"},
			{"000004.SZ", pitDay(6), "已过期"},
			{"000005.SZ", pitDay(2), "已移除"},
		}
		for _, c := range cases {
			_, blocked, err := view.Blocked(c.symbol, c.at)
			require.NoError(t, err)
			assert.False(t, blocked, "%s：%s 不应拦截", c.symbol, c.why)
		}
	})

	t.Run("名单畸形 ⇒ 构造失败", func(t *testing.T) {
		t.Parallel()
		broken := risk.BlacklistList{ListID: "gov", Entries: []risk.BlacklistEntry{
			{Symbol: "000001.SZ", Reason: "x", Source: "csrc",
				EffectiveFrom: pitDay(1), ExpiresAt: pitDay(31), Status: risk.BlacklistStatusActive},
		}}
		_, err := NewBlacklistPIT(pitDay(1), broken)
		require.Error(t, err, "缺公告时间的名单进不了回测")
		assert.Contains(t, err.Error(), "announce_time")
	})

	t.Run("零时点 / nil 视图 ⇒ 错误而不是放行", func(t *testing.T) {
		t.Parallel()
		list := risk.BlacklistList{ListID: "gov"}
		_, err := NewBlacklistPIT(time.Time{}, list)
		require.Error(t, err, "没有名单快照时点无法判定可见性")

		view, err := NewBlacklistPIT(pitDay(1), list)
		require.NoError(t, err)
		_, _, err = view.Blocked("000001.SZ", time.Time{})
		require.Error(t, err, "决策时点不可判时必须报错")

		var nilView *BlacklistPIT
		_, _, err = nilView.Blocked("000001.SZ", pitDay(2))
		require.Error(t, err, "nil 视图不得当作无名单放行")
		assert.True(t, nilView.AsOf().IsZero())
	})
}
