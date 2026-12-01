package backtest

// V-35.P3：换手记账**成交侧接线**的判据（回测/研究路径）。
//
// 五条必须分得开的结局，这里逐条钉住：
//  1. 接了账 ⇒ 每笔已落账成交都被记一次，`SUM(notional)` 与结果里的
//     `trades`（数量 × 成交价）逐日对得上 —— Used 不再是恒 0；
//  2. 账户作用域是 `backtest:<runID>`，不会写实盘账户；
//  3. 未接线 ⇒ 一行不写（行为与接线前一致，不伪造「当日已用」）；
//  4. 开账失败 ⇒ run 失败（且一笔成交也不记）；记账失败 ⇒ run 失败；
//  5. 同一 run 身份重跑换了权益 ⇒ 拒绝改写当日额度（重启不得把额度变大）。
//
// 真库腿（`quant.turnover_budget_days/fills`）在 turnover_recorder_db_test.go。

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion/pkg/turnover"
)

// memTurnoverLedger 是 turnover.Ledger 的内存实现（契约与 PG 实现同口径：
// 开账不改写、未开账拒记、fill_ref 幂等、Used = SUM(notional) 现算）。
type memTurnoverLedger struct {
	mu      sync.Mutex
	days    map[turnover.DayKey]turnover.DayState
	fills   []turnover.FillRequest
	seen    map[string]struct{}
	openErr error
	fillErr error
}

func newMemTurnoverLedger() *memTurnoverLedger {
	return &memTurnoverLedger{
		days: make(map[turnover.DayKey]turnover.DayState),
		seen: make(map[string]struct{}),
	}
}

func (l *memTurnoverLedger) OpenDay(_ context.Context, req turnover.OpenRequest) (turnover.DayState, error) {
	if l.openErr != nil {
		return turnover.DayState{}, l.openErr
	}
	n, err := req.Normalized()
	if err != nil {
		return turnover.DayState{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if st, ok := l.days[n.Day]; ok {
		if st.Equity != n.Equity || st.DailyFraction != n.DailyFraction {
			return turnover.DayState{}, turnover.ErrDayAlreadyOpened
		}
		return st, nil
	}
	st := turnover.DayState{Day: n.Day, Equity: n.Equity, DailyFraction: n.DailyFraction, OpenedAt: time.Now()}
	l.days[n.Day] = st
	return st, nil
}

func (l *memTurnoverLedger) RecordFill(_ context.Context, req turnover.FillRequest) (turnover.DayState, error) {
	if l.fillErr != nil {
		return turnover.DayState{}, l.fillErr
	}
	n, err := req.Normalized()
	if err != nil {
		return turnover.DayState{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	st, ok := l.days[n.Day]
	if !ok {
		return turnover.DayState{}, turnover.ErrDayNotOpened
	}
	key := fmt.Sprintf("%s|%s|%s", n.Day.AccountID, turnover.FormatDate(n.Day.TradeDate), n.FillRef)
	if _, dup := l.seen[key]; dup {
		return st, nil
	}
	l.seen[key] = struct{}{}
	l.fills = append(l.fills, n)
	st.Used += n.Notional
	l.days[n.Day] = st
	return st, nil
}

func (l *memTurnoverLedger) LoadDay(_ context.Context, key turnover.DayKey) (turnover.DayState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st, ok := l.days[turnover.DayKey{AccountID: key.AccountID, TradeDate: turnover.NormalizeDate(key.TradeDate)}]
	if !ok {
		return turnover.DayState{}, turnover.ErrDayNotOpened
	}
	return st, nil
}

func (l *memTurnoverLedger) snapshot() (map[turnover.DayKey]turnover.DayState, []turnover.FillRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()
	days := make(map[turnover.DayKey]turnover.DayState, len(l.days))
	for k, v := range l.days {
		days[k] = v
	}
	fills := append([]turnover.FillRequest(nil), l.fills...)
	return days, fills
}

// turnoverTestConfig 是测试用配置（比例只用来开账，不参与撮合）。
func turnoverTestConfig() TurnoverRecorderConfig {
	return TurnoverRecorderConfig{DailyFraction: 0.5, OpenedBy: "test:backtest-run"}
}

// ─── 1. 装配纪律 ──────────────────────────────────────────────────

func TestSetTurnoverRecorderRejectsUnusableAssembly(t *testing.T) {
	t.Parallel()

	eng := newTestEngine(t)
	ledger := newMemTurnoverLedger()

	t.Run("账本为 nil ⇒ 拒绝（内存里自己累加不是当日已用）", func(t *testing.T) {
		t.Parallel()
		err := eng.SetTurnoverRecorder(nil, turnoverTestConfig())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "账本")
	})

	t.Run("日比例 0 ⇒ 拒绝（没配 ≠ 无约束）", func(t *testing.T) {
		t.Parallel()
		err := eng.SetTurnoverRecorder(ledger, TurnoverRecorderConfig{DailyFraction: 0, OpenedBy: "test"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "(0,1]")
	})

	t.Run("日比例 > 1 ⇒ 拒绝（账本契约域）", func(t *testing.T) {
		t.Parallel()
		err := eng.SetTurnoverRecorder(ledger, TurnoverRecorderConfig{DailyFraction: 1.5, OpenedBy: "test"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "(0,1]")
	})

	t.Run("开账人不留 ⇒ 拒绝", func(t *testing.T) {
		t.Parallel()
		err := eng.SetTurnoverRecorder(ledger, TurnoverRecorderConfig{DailyFraction: 0.5, OpenedBy: "  "})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "操作人")
	})
}

// ─── 2. 每笔真实成交都记进当日账 ───────────────────────────────────

func TestTurnoverRecorderRecordsEveryBookedFill(t *testing.T) {
	const symbol = "600519.SH"

	ledger := newMemTurnoverLedger()
	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 10.50, 11.00}), symbol, zerolog.Nop())
	require.NoError(t, eng.SetTurnoverRecorder(ledger, turnoverTestConfig()))

	resp, err := eng.RunBacktest(context.Background(), breakerRequest(symbol))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NotEmpty(t, resp.ID)
	require.NotEmpty(t, resp.Trades, "夹具必须真的产生成交，否则本用例什么也没证明")

	account := TurnoverRunAccountPrefix + resp.ID
	days, fills := ledger.snapshot()

	// 账户作用域：只为这一个 run 记账，且绝不写实盘账户。
	require.NotEmpty(t, days)
	for key := range days {
		assert.Equal(t, account, key.AccountID, "换手账必须按 run 派生账户（不写实盘账户）")
	}
	for _, f := range fills {
		assert.Equal(t, account, f.Day.AccountID)
	}

	// 三天的日账都开了（每个交易日一行，含无成交日）。
	require.Len(t, days, 3, "每个交易日都要开当日账")
	for _, d := range []time.Time{d6Day, d6Day.AddDate(0, 0, 1), d6Day.AddDate(0, 0, 2)} {
		_, ok := days[turnover.DayKey{AccountID: account, TradeDate: turnover.NormalizeDate(d)}]
		assert.True(t, ok, "交易日 %s 的日账必须存在", turnover.FormatDate(d))
	}

	// 成交笔数：每一笔进 trades 的成交都要有且只有一笔记账。
	require.Len(t, fills, len(resp.Trades), "记账笔数必须等于已落账成交笔数")

	// 逐日名义额：SUM(fills.notional) == Σ(trade.Quantity × trade.Price)。
	expected := make(map[string]float64)
	for _, tr := range resp.Trades {
		expected[turnover.FormatDate(tr.Timestamp)] += tr.Quantity * tr.Price
	}
	actual := make(map[string]float64)
	for _, f := range fills {
		actual[turnover.FormatDate(f.Day.TradeDate)] += f.Notional
		assert.Positive(t, f.Notional)
		assert.Contains(t, []string{turnover.SideBuy, turnover.SideSell}, f.Side)
	}
	require.Len(t, actual, len(expected))
	for day, want := range expected {
		assert.InDelta(t, want, actual[day], 1e-6, "交易日 %s 的当日已用必须等于该日成交名义额之和", day)
	}

	// 日账读回的 Used 与明细同口径（不是内存里另记一个数）。
	for key, st := range days {
		var wantUsed float64
		for _, f := range fills {
			if turnover.NormalizeDate(f.Day.TradeDate).Equal(key.TradeDate) {
				wantUsed += f.Notional
			}
		}
		assert.InDelta(t, wantUsed, st.Used, 1e-6, "日账 Used 必须等于明细之和（%s）", turnover.FormatDate(key.TradeDate))
	}

	// 方向：买开仓记 buy、平多头记 sell（不能所有成交都记成 sell）。
	var wantBuy, wantSell int
	for _, tr := range resp.Trades {
		switch tr.Direction {
		case cdom.DirectionLong:
			wantBuy++
		default:
			wantSell++
		}
	}
	var gotBuy, gotSell int
	for _, f := range fills {
		if f.Side == turnover.SideBuy {
			gotBuy++
		} else {
			gotSell++
		}
	}
	assert.Equal(t, wantBuy, gotBuy)
	assert.Equal(t, wantSell, gotSell)
	assert.Positive(t, gotBuy, "夹具必须包含买入成交")
	assert.Positive(t, gotSell, "夹具必须包含卖出成交（尾部强平）")
}

// ─── 3. 未接线 ⇒ 一行不写 ─────────────────────────────────────────

func TestTurnoverRecorderNotWiredLeavesLedgerUntouched(t *testing.T) {
	const symbol = "600519.SH"

	ledger := newMemTurnoverLedger()
	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 10.50, 11.00}), symbol, zerolog.Nop())

	resp, err := eng.RunBacktest(context.Background(), breakerRequest(symbol))
	require.NoError(t, err)
	require.NotEmpty(t, resp.Trades, "未接线也要照常跑出成交（不接线 ≠ 不交易）")

	days, fills := ledger.snapshot()
	assert.Empty(t, days, "未接线 ⇒ 不开日账")
	assert.Empty(t, fills, "未接线 ⇒ 不记成交（不伪造当日已用）")
}

// ─── 4. 开账 / 记账失败 ⇒ run 失败 ─────────────────────────────────

func TestTurnoverRecorderOpenFailureFailsRun(t *testing.T) {
	const symbol = "600519.SH"

	ledger := newMemTurnoverLedger()
	ledger.openErr = errors.New("simulated ledger outage")
	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 10.50, 11.00}), symbol, zerolog.Nop())
	require.NoError(t, eng.SetTurnoverRecorder(ledger, turnoverTestConfig()))

	resp, err := eng.RunBacktest(context.Background(), breakerRequest(symbol))
	require.Error(t, err, "开账失败 ⇒ 当日没有额度口径，run 不能继续")
	assert.Contains(t, err.Error(), "换手日账开账失败")
	assert.Contains(t, err.Error(), TurnoverRunAccountPrefix, "报错必须点名账户作用域")
	assert.Equal(t, StatusFailed, resp.Status)

	_, fills := ledger.snapshot()
	assert.Empty(t, fills, "开账没成功就不该有任何成交记账")
}

func TestTurnoverRecorderRecordFailureFailsRun(t *testing.T) {
	const symbol = "600519.SH"

	ledger := newMemTurnoverLedger()
	ledger.fillErr = errors.New("simulated insert outage")
	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 10.50, 11.00}), symbol, zerolog.Nop())
	require.NoError(t, eng.SetTurnoverRecorder(ledger, turnoverTestConfig()))

	resp, err := eng.RunBacktest(context.Background(), breakerRequest(symbol))
	require.Error(t, err, "记账失败 ⇒ Used 会少记，run 结果不可信")
	assert.Contains(t, err.Error(), "换手记账未落地")
	assert.Equal(t, StatusFailed, resp.Status)
}

// ─── 5. 同 run 身份重跑换了权益 ⇒ 拒绝改写当日额度 ─────────────────

func TestTurnoverRecorderRejectsReopenWithDifferentEquity(t *testing.T) {
	const symbol = "600519.SH"

	ledger := newMemTurnoverLedger()
	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 10.50, 11.00}), symbol, zerolog.Nop())
	require.NoError(t, eng.SetTurnoverRecorder(ledger, turnoverTestConfig()))

	req := breakerRequest(symbol)
	req.RunID = "turnover-reopen-probe"
	_, err := eng.RunBacktest(context.Background(), req)
	require.NoError(t, err)

	// 同一 run 身份、翻倍本金：日账已按 1,000,000 冻结，重开不得把额度变大。
	req.InitialCapital = 2_000_000
	_, err = eng.RunBacktest(context.Background(), req)
	require.Error(t, err, "同日重开换权益必须拒绝（重启不得改变当日额度）")
	assert.Contains(t, err.Error(), "拒绝改写")

	days, _ := ledger.snapshot()
	require.Len(t, days, 3, "失败发生在第二轮的首次开账；已有的三行日账不得被改写")
}
