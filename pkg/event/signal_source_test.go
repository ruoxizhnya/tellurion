package event

// V3A-02 / R3-1（K3 切片 A）：事件内核的按日信号源端口。
//
// 判据：`go test ./pkg/event -run TestRunDailyWithSource -v`。
//
// 事件内核今天只消费一次性冻结的 `[]engine.SignalWeight`。K3 要接策略宿主，
// 策略必须能**逐日**拿到组合快照再决定目标权重。本文件钉住四件事：
//
//  1. 静态信号路径 = 按日信号源路径（同一输入的摘要与权益逐位一致）；
//  2. 空权重 = 清仓（不是「跳过」），且快照如实反映前一日持仓；
//  3. 权重越界 / NaN / 空 symbol 一律拒绝（不悄悄截断）；
//  4. 两次 run 逐位一致，信号源按交易日升序每日恰调一次。

import (
	"context"
	"errors"
	"math"
	"testing"

	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scriptedSource 按交易日返回预置权重，并记录调用序与快照。
type scriptedSource struct {
	byDay map[string]map[string]float64
	calls []string
	snaps []PortfolioSnapshot
	err   error
	fn    func(snap PortfolioSnapshot) (map[string]float64, error)
}

func (s *scriptedSource) SignalsFor(_ context.Context, snap PortfolioSnapshot) (map[string]float64, error) {
	key := snap.Date.UTC().Format("2006-01-02")
	s.calls = append(s.calls, key)
	s.snaps = append(s.snaps, snap)
	if s.err != nil {
		return nil, s.err
	}
	if s.fn != nil {
		return s.fn(snap)
	}
	w, ok := s.byDay[key]
	if !ok {
		return map[string]float64{}, nil
	}
	cp := make(map[string]float64, len(w))
	for k, v := range w {
		cp[k] = v
	}
	return cp, nil
}

// constSource 恒返回同一份权重（对齐静态信号的「一直生效」语义）。
type constSource map[string]float64

func (c constSource) SignalsFor(context.Context, PortfolioSnapshot) (map[string]float64, error) {
	out := make(map[string]float64, len(c))
	for k, v := range c {
		out[k] = v
	}
	return out, nil
}

// TestRunDailyWithSourceMatchesStaticSignals 钉住两条路径同源：
// 静态 as_of 从首日生效的信号 == 每日返回同一权重的信号源。
func TestRunDailyWithSourceMatchesStaticSignals(t *testing.T) {
	static, err := RunDaily(k1Bars(t), k1Signals(), DailyConfig{InitialCapital: 100000})
	require.NoError(t, err)

	viaSource, err := RunDailyWithSource(context.Background(), k1Bars(t),
		constSource{"600000.SH": 0.9}, DailyConfig{InitialCapital: 100000})
	require.NoError(t, err)

	assert.Equal(t, static.Digest, viaSource.Digest,
		"静态信号路径与按日信号源路径必须逐位一致（同一段推进实现）")
	require.Len(t, viaSource.Equity, len(static.Equity))
	for i := range static.Equity {
		assert.Equal(t, static.Equity[i].TotalValue, viaSource.Equity[i].TotalValue,
			"第 %d 个权益点必须逐位一致", i)
	}
	assert.Equal(t, static.Fills, viaSource.Fills)
}

// TestRunDailyWithSourceEmptyWeightsClears 钉住「空权重 = 清仓」：
// 第 1 日建仓，第 2 日给空权重必须卖出（T+1 已过），第 3 日快照里持仓归零。
func TestRunDailyWithSourceEmptyWeightsClears(t *testing.T) {
	src := &scriptedSource{byDay: map[string]map[string]float64{
		"2026-09-01": {"600000.SH": 0.9},
		"2026-09-02": {},
		"2026-09-03": {},
	}}
	res, err := RunDailyWithSource(context.Background(), k1Bars(t), src,
		DailyConfig{InitialCapital: 100000})
	require.NoError(t, err)
	require.Len(t, res.Equity, 3)

	var closed, bought float64
	for _, tr := range res.Trades {
		switch tr.Direction {
		case directionLong:
			bought += tr.Quantity
		case directionClose:
			closed += tr.Quantity
		}
	}
	require.Positive(t, bought, "第 1 日应建仓")
	assert.InDelta(t, bought, closed, 1e-9, "第 2 日空权重必须把第 1 日仓位全部卖掉")

	require.Len(t, src.snaps, 3)
	assert.InDelta(t, bought, src.snaps[1].Positions["600000.SH"], 1e-9,
		"第 2 日快照（决策前）应如实反映第 1 日买入的持仓")
	assert.InDelta(t, 0, src.snaps[2].Positions["600000.SH"], 1e-9,
		"第 3 日快照里持仓必须已清零（第 2 日空权重已清仓）")
}

// TestRunDailyWithSourceRejectsBadWeights 钉住输入边界：越界 / NaN / 空 symbol
// 一律报错点名，不做截断或跳过。
func TestRunDailyWithSourceRejectsBadWeights(t *testing.T) {
	cases := []struct {
		name   string
		source SignalSource
		want   string
	}{
		{"负权重", constSource{"600000.SH": -0.1}, "600000.SH"},
		{"超过 1", constSource{"600000.SH": 1.5}, "600000.SH"},
		{"NaN", constSource{"600000.SH": math.NaN()}, "600000.SH"},
		{"空 symbol", constSource{"": 0.5}, "symbol"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RunDailyWithSource(context.Background(), k1Bars(t), tc.source,
				DailyConfig{InitialCapital: 100000})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

// TestRunDailyWithSourcePropagatesError 钉住信号源错误不被吞掉。
func TestRunDailyWithSourcePropagatesError(t *testing.T) {
	sentinel := errors.New("策略宿主炸了")
	_, err := RunDailyWithSource(context.Background(), k1Bars(t),
		&scriptedSource{err: sentinel}, DailyConfig{InitialCapital: 100000})
	require.Error(t, err)
	assert.ErrorIs(t, err, sentinel, "信号源错误必须原样上抛（不降级成现金曲线）")
}

// TestRunDailyWithSourceDeterministicAndDailyCalls 钉住确定性与调用节奏：
// 两次 run 摘要逐位一致；信号源按交易日升序、每日恰调一次。
func TestRunDailyWithSourceDeterministicAndDailyCalls(t *testing.T) {
	mk := func() *scriptedSource {
		return &scriptedSource{byDay: map[string]map[string]float64{
			"2026-09-01": {"600000.SH": 0.5},
			"2026-09-02": {"600000.SH": 0.9},
			"2026-09-03": {"600000.SH": 0.7},
		}}
	}
	s1, s2 := mk(), mk()
	r1, err := RunDailyWithSource(context.Background(), k1Bars(t), s1, DailyConfig{InitialCapital: 100000})
	require.NoError(t, err)
	r2, err := RunDailyWithSource(context.Background(), k1Bars(t), s2, DailyConfig{InitialCapital: 100000})
	require.NoError(t, err)

	assert.Equal(t, r1.Digest, r2.Digest, "同输入两次 run 摘要必须逐位一致")
	assert.Equal(t, []string{"2026-09-01", "2026-09-02", "2026-09-03"}, s1.calls,
		"信号源必须按交易日升序、每日恰调一次")
}

// TestRunDailyWithSourceRequiresSource 钉住装配边界：nil 源直接拒绝。
func TestRunDailyWithSourceRequiresSource(t *testing.T) {
	_, err := RunDailyWithSource(context.Background(), k1Bars(t), nil,
		DailyConfig{InitialCapital: 100000})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "信号源")
}

// TestRunDailySameDaySignalOverrides 钉住静态信号的覆盖语义：同一标的后出现的
// as_of 覆盖先前权重（以最后一笔为准），且同 as_of 时后者胜出。
func TestRunDailySameDaySignalOverrides(t *testing.T) {
	sigs := []cengine.SignalWeight{
		{Symbol: "600000.SH", Weight: 0.2, AsOf: "2026-09-01"},
		{Symbol: "600000.SH", Weight: 0.8, AsOf: "2026-09-01"},
	}
	res, err := RunDaily(k1Bars(t), sigs, DailyConfig{InitialCapital: 100000})
	require.NoError(t, err)
	require.NotEmpty(t, res.Trades)
	first := res.Trades[0]
	assert.Equal(t, directionLong, first.Direction)
	// 权重 0.8 × 100000 / 10 元 = 8000 股（整手归一化后仍为 8000）。
	assert.InDelta(t, 8000, first.Quantity, 1e-9, "同 as_of 时后一笔权重必须胜出")
}
