package v2

// E-V35-3（I-V35.P5/P6）：回测与实盘**同一冷静期口径**对拍。
//
// 判据入口：`go test ./e2e/v2 -run TestCooldownParity -v`
//
// ─── 为什么这条对拍值得做（历史事实，不是补测）────────────────────────
// 本次接线之前，`risk.CooldownState` / `risk.Firewall` 在 core 的**生产代码里
// 零构造点**（缺陷 `RISK-V35-COOLDOWN-UNWIRED`，可复现的 grep 见
// `reports/v2/E-V35-3/parity.md`）：回测不挡、实盘不挡，「回测与实盘一致」
// 这句话一直为真，但真得毫无内容 —— 两侧都没接线，一致是必然的。
// 所以本用例不是「给已有能力补个测试」，而是**先接线再对拍**：
//   - 回测侧漏接（不触发 / 不判定）⇒ 红；
//   - 实盘侧漏接 ⇒ 红；
//   - 任一侧自己抄一份冷静期逻辑（没调到 pkg/risk）⇒ 观察点里没有它的事件 ⇒ 红。
//
// ─── 三条纪律 ────────────────────────────────────────────────────────
//  1. **两侧调同一个入口**：每侧的 `risk.CooldownState` 都装上同一个
//     `cooldownRecorder`（`risk.CooldownObserver`）。事件长在 pkg/risk 内部，
//     于是「调到了」是可数的，而不是「结论数字相等」——数字相等也可能两边都错。
//  2. **单点改动两侧同时变**：期望序列以字面量写死（`cdWantAllowed`）。把
//     pkg/risk 的判定改一处（例如 `now >= until` 改成 `now > until`），两条
//     路径会一起移位、同时撞红这张表 —— 只跑一遍一致不算证据
//     （破坏验证见 `reports/v2/E-V35-3/mutation.log`）。
//  3. **边界同答案**：到期那一刻（now == until）必须放行，两侧都按半开区间
//     `[trigger, trigger+Window)` 判。
//
// ─── 脚本（两侧喂同一份）──────────────────────────────────────────────
//
//	日  事件                                              期望
//	d0  开 A、开 B                                       放行 ×2
//	d1  A 跌到 9.2 ⇒ 止损成交（tick2，until=5）            —
//	d2  B 跌到 9.2 ⇒ 止损成交（tick3，until=6）            —
//	d3  尝试开 A / 开 B                                  均拒
//	d4  尝试开 A / 开 B                                  A 放行（now==until）/ B 拒
//	d5  尝试开 B                                         B 放行（now==until）
//
// tick = 交易日序号 + 1：两侧都在**每个交易日的开头**推进一格（回测在日循环
// 开头 `rc.advanceCooldown()`，实盘由调用方在每个交易日开头
// `LiveEngine.AdvanceCooldown(1)`），位置不同、口径同一。

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
	"tellurion/pkg/domain"
	"tellurion/pkg/risk"
	"tellurion/pkg/trading"
)

const (
	cdSymbolA = "600000.SH"
	cdSymbolB = "000001.SZ"
	// cdWindow 是冷静期窗口（交易日），与 pkg/bootstrap 的默认值一致。
	cdWindow = 3
	// cdDays 是回测侧的交易日数（d0..d7；d6/d7 只用来收尾强平）。
	cdDays = 8
	// cdLiveDays 是实盘侧的交易日数（d0..d5：脚本最后一天是 d5）。
	cdLiveDays = 6
)

// cdWantAllowed 是 `CheckOpen` 放行判定的**字面量**期望（两侧都必须逐项相等）。
//
// 顺序 = 闸门被调用的顺序（**标的升序**：000001.SZ 在 600000.SH 之前 —— 回测
// 引擎对当日信号定序，实盘脚本按同一顺序提交，见 cdAttempts 的注释）：
// d0 开 B、d0 开 A、d3 开 B、d3 开 A、d4 开 B、d4 开 A、d5 开 B。
//
// 这张表是「单点改动两侧同时变」的落点：它不来自任何一侧的实现，改 pkg/risk
// 的边界会让两侧一起偏移、一起撞红。
var cdWantAllowed = []bool{
	true,  // d0 B：无冷却
	true,  // d0 A：无冷却
	false, // d3 B：B 在 d2 触发，until=6，tick4 < 6
	false, // d3 A：A 在 d1 触发，until=5，tick4 < 5
	false, // d4 B：tick5 < 6
	true,  // d4 A：tick5 == until ⇒ 到期边界放行
	true,  // d5 B：tick6 == until ⇒ 到期边界放行
}

// cdAttempts 是脚本里的开仓尝试（day = 交易日序号）。
//
// 同一交易日内**按标的升序**排列：回测引擎会把当日信号定序后再处理，实盘侧
// 按同一顺序提交，两条观察序列才逐项可比（顺序本身就是「哪一次尝试」的身份）。
func cdAttempts() []struct {
	day    int
	symbol string
	allow  bool
} {
	return []struct {
		day    int
		symbol string
		allow  bool
	}{
		{day: 3, symbol: cdSymbolB, allow: false},
		{day: 3, symbol: cdSymbolA, allow: false},
		{day: 4, symbol: cdSymbolB, allow: false},
		{day: 4, symbol: cdSymbolA, allow: true},
		{day: 5, symbol: cdSymbolB, allow: true},
	}
}

// ── 观察点（两侧共用同一个实现，长在 pkg/risk 内部）────────────────────

// cooldownRecorder 记录 pkg/risk 冷静期状态机的每一次操作。
//
// 它只可能收到「真的调到了 pkg/risk」的路径发来的事件：一条自己抄了一份
// 冷静期逻辑的路径不会在这里留下任何痕迹。
type cooldownRecorder struct {
	mu  sync.Mutex
	ops []string
}

// ObserveCooldown 实现 risk.CooldownObserver。
func (r *cooldownRecorder) ObserveCooldown(op risk.CooldownOp, key string, tick int, allowed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ops = append(r.ops, fmt.Sprintf("tick=%d op=%s key=%s allowed=%v", tick, op, key, allowed))
}

// sequence 返回全部事件的稳定副本。
func (r *cooldownRecorder) sequence() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.ops))
	copy(out, r.ops)
	return out
}

// of 返回某一类操作的事件（顺序不变）。
func (r *cooldownRecorder) of(op risk.CooldownOp) []string {
	var out []string
	for _, ev := range r.sequence() {
		if strings.Contains(ev, " op="+string(op)+" ") {
			out = append(out, ev)
		}
	}
	return out
}

// allowedOf 从 `allowed=true/false` 事件里取判定。
func cdAllowedOf(t *testing.T, events []string) []bool {
	t.Helper()
	out := make([]bool, 0, len(events))
	for _, ev := range events {
		switch {
		case strings.HasSuffix(ev, "allowed=true"):
			out = append(out, true)
		case strings.HasSuffix(ev, "allowed=false"):
			out = append(out, false)
		default:
			t.Fatalf("冷静期事件里没有 allowed 判定：%q", ev)
		}
	}
	return out
}

// ── 回测路径 ─────────────────────────────────────────────────────────

// cdPricesA / cdPricesB 是两侧共用的价格脚本：d0 建仓价 10.0，之后各自在
// d1 / d2 跌到 9.2（-8%，日内涨跌幅以内；ATR 止损价约 9.98，必然触发）。
func cdPricesA() []float64 {
	return []float64{10, 9.2, 9.2, 9.2, 9.2, 9.2, 9.2, 9.2}
}

func cdPricesB() []float64 {
	return []float64{10, 10, 9.2, 9.2, 9.2, 9.2, 9.2, 9.2}
}

// cdRunBacktest 跑**真实回测**，产出（观察点事件、逐次开仓判定）。
//
// 观测口径：某日某标的是否出现开仓成交（Direction=Long 且成交日 == 该日）。
// 这就是回测路径的「是否放行」——引擎只有在闸门放行时才会真的下这笔单。
func cdRunBacktest(t *testing.T) (*cooldownRecorder, []struct {
	day    int
	symbol string
	allow  bool
}) {
	t.Helper()

	prov := laProvider(t, cdDays, map[string][]domain.OHLCV{
		cdSymbolA: laBars(cdSymbolA, cdPricesA()...),
		cdSymbolB: laBars(cdSymbolB, cdPricesB()...),
	})

	// 策略只在 d0（建仓）与 d3/d4/d5（尝试再入场）发买单；d1/d2 是止损日，
	// 不发信号 —— 否则「同日先开仓后止损」会让两侧的日界顺序产生无意义的差异。
	probe := &laProbe{
		name:     "e-v35-3-cooldown-parity",
		symbols:  []string{cdSymbolA, cdSymbolB},
		buyDates: map[string]bool{},
	}
	for _, d := range []int{0, 3, 4, 5} {
		probe.buyDates[laDay(d).Format("2006-01-02")] = true
	}
	laRegister(t, probe)

	rec := &cooldownRecorder{}
	eng, err := backtest.NewEngineWithOptions(
		backtest.Config{InitialCapital: 1_000_000, CommissionRate: 0.0003, SlippageRate: 0},
		prov,
	)
	require.NoError(t, err)
	eng.SetRiskManager(laRiskManager(t))
	require.NoError(t, eng.SetCooldownConfig(risk.CooldownConfig{
		Scope:  risk.CooldownScopeSymbol,
		Window: cdWindow,
	}), "回测侧冷静期接线必须成功（接线失败 = 退化成没有冷静期）")
	eng.SetCooldownObserver(rec)

	resp := laRun(t, eng, backtest.BacktestRequest{
		Strategy:       probe.name,
		StockPool:      []string{cdSymbolA, cdSymbolB},
		StartDate:      laDay(0).Format("2006-01-02"),
		EndDate:        laDay(cdDays - 1).Format("2006-01-02"),
		InitialCapital: 1_000_000,
		FillTiming:     "same_close",
	})

	opened := map[string]bool{}
	for _, tr := range resp.Trades {
		if tr.Direction != cdom.DirectionLong {
			continue
		}
		opened[tr.Symbol+"@"+tr.Timestamp.Format("2006-01-02")] = true
	}

	got := make([]struct {
		day    int
		symbol string
		allow  bool
	}, 0, len(cdAttempts()))
	for _, a := range cdAttempts() {
		got = append(got, struct {
			day    int
			symbol string
			allow  bool
		}{day: a.day, symbol: a.symbol, allow: opened[a.symbol+"@"+laDay(a.day).Format("2006-01-02")]})
	}
	return rec, got
}

// ── 实盘路径 ─────────────────────────────────────────────────────────

// cdLiveBroker 是实盘通道替身：只记录报送，不做撮合（成交由行情回调驱动）。
type cdLiveBroker struct {
	mu     sync.Mutex
	orders []domain.Order
}

func (b *cdLiveBroker) Connect() error    { return nil }
func (b *cdLiveBroker) Disconnect() error { return nil }

func (b *cdLiveBroker) SubmitOrder(o domain.Order) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.orders = append(b.orders, o)
	return fmt.Sprintf("broker-%d", len(b.orders)), nil
}

func (b *cdLiveBroker) CancelOrder(string) error              { return nil }
func (b *cdLiveBroker) GetOrderStatus(string) (string, error) { return "submitted", nil }
func (b *cdLiveBroker) GetPositions() ([]domain.Position, error) {
	return nil, nil
}
func (b *cdLiveBroker) GetAccountBalance() (float64, error) { return 1_000_000, nil }

// cdLiveFeed 是**同步**行情源：Emit 内联调回调，避免后台 goroutine 让
// 「止损成交 → 触发冷静期」的时序不确定（SimulatedDataFeed 是异步的）。
type cdLiveFeed struct {
	mu     sync.RWMutex
	quotes map[string]trading.Quote
	cb     func(trading.Quote)
}

func newCDLiveFeed() *cdLiveFeed {
	return &cdLiveFeed{quotes: map[string]trading.Quote{}}
}

func (f *cdLiveFeed) Subscribe([]string) error   { return nil }
func (f *cdLiveFeed) Unsubscribe([]string) error { return nil }

func (f *cdLiveFeed) GetQuote(symbol string) (trading.Quote, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	q, ok := f.quotes[symbol]
	if !ok {
		return trading.Quote{}, fmt.Errorf("no quote for %s", symbol)
	}
	return q, nil
}

func (f *cdLiveFeed) SetCallback(cb func(trading.Quote)) {
	f.mu.Lock()
	f.cb = cb
	f.mu.Unlock()
}

// Emit 推一条报价并**同步**触发回调（成交判定在同一调用栈里完成）。
func (f *cdLiveFeed) Emit(q trading.Quote) {
	f.mu.Lock()
	f.quotes[q.Symbol] = q
	cb := f.cb
	f.mu.Unlock()
	if cb != nil {
		cb(q)
	}
}

// cdQuote 构造一条报价（卖出侧看 Bid，买入侧看 Ask）。
func cdQuote(symbol string, price float64, day int) trading.Quote {
	return trading.Quote{
		Symbol:    symbol,
		Timestamp: laDay(day),
		Open:      price,
		High:      price,
		Low:       price,
		Close:     price,
		Volume:    1_000_000,
		Bid:       price - 0.05,
		Ask:       price + 0.05,
	}
}

// cdRunLive 跑**真实实盘引擎**（trading.LiveEngine），产出（观察点事件、逐次开仓判定）。
//
// 观测口径：`SubmitOrder`（开仓方向）是否被接受 —— 闸门拒绝时引擎直接返回
// 错误且**不报送** broker，这正是实盘路径的「是否放行」。
func cdRunLive(t *testing.T) (*cooldownRecorder, []struct {
	day    int
	symbol string
	allow  bool
}) {
	t.Helper()

	rec := &cooldownRecorder{}
	cs, err := risk.NewCooldownState(risk.CooldownConfig{
		Scope:  risk.CooldownScopeSymbol,
		Window: cdWindow,
	})
	require.NoError(t, err)
	cs.SetObserver(rec)

	broker := &cdLiveBroker{}
	feed := newCDLiveFeed()
	eng := trading.NewLiveEngine(broker, feed, domain.ExecutionConfig{
		CommissionRate: 0.0003,
		MinCommission:  5,
	})
	eng.SetCooldownState(cs)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		_ = eng.Stop([]string{cdSymbolA, cdSymbolB})
		cancel()
	})
	require.NoError(t, eng.Start(ctx, []string{cdSymbolA, cdSymbolB}))

	openOrder := func(symbol string) (bool, error) {
		_, err := eng.SubmitOrder(domain.Order{
			Symbol:    symbol,
			Direction: cdom.DirectionLong,
			OrderType: domain.OrderTypeMarket,
			Quantity:  100,
		})
		return err == nil, err
	}
	// 保护性止损单：DirectionClose**不得**被冷静期拦下（V-35.P2）。
	stopOrder := func(t *testing.T, symbol string) {
		t.Helper()
		_, err := eng.SubmitOrder(domain.Order{
			Symbol:    symbol,
			Direction: cdom.DirectionClose,
			OrderType: domain.OrderTypeStop,
			StopPrice: 9.5,
			Quantity:  100,
		})
		require.NoError(t, err, "冷却/止损通道：平仓单永远不该被冷静期挡下")
	}

	verdicts := map[string]bool{}
	advance := func(t *testing.T) {
		t.Helper()
		require.NoError(t, eng.AdvanceCooldown(1), "实盘侧冷静期时钟必须能推进（未接线即失败）")
	}

	// d0：开 B、开 A（放行，标的升序）→ 成交 → 各自挂保护性止损。
	advance(t)
	okB, err := openOrder(cdSymbolB)
	require.NoError(t, err, "d0 开 B 应放行")
	verdicts[fmt.Sprintf("%s@%d", cdSymbolB, 0)] = okB
	okA, err := openOrder(cdSymbolA)
	require.NoError(t, err, "d0 开 A 应放行")
	verdicts[fmt.Sprintf("%s@%d", cdSymbolA, 0)] = okA
	feed.Emit(cdQuote(cdSymbolA, 10, 0))
	feed.Emit(cdQuote(cdSymbolB, 10, 0))
	stopOrder(t, cdSymbolA)
	stopOrder(t, cdSymbolB)

	// d1：A 跌到 9.2 ⇒ 止损单触发成交 ⇒ 进入冷静期。
	advance(t)
	feed.Emit(cdQuote(cdSymbolA, 9.2, 1))

	// d2：B 跌到 9.2 ⇒ 止损单触发成交 ⇒ 进入冷静期。
	advance(t)
	feed.Emit(cdQuote(cdSymbolB, 9.2, 2))

	// d3/d4/d5：每个交易日开头推进一格，然后按脚本尝试开仓、只记录判定。
	for day := 3; day <= 5; day++ {
		advance(t)
		for _, a := range cdAttempts() {
			if a.day != day {
				continue
			}
			allowed, _ := openOrder(a.symbol)
			verdicts[fmt.Sprintf("%s@%d", a.symbol, a.day)] = allowed
		}
	}

	got := make([]struct {
		day    int
		symbol string
		allow  bool
	}, 0, len(cdAttempts()))
	for _, a := range cdAttempts() {
		got = append(got, struct {
			day    int
			symbol string
			allow  bool
		}{day: a.day, symbol: a.symbol, allow: verdicts[fmt.Sprintf("%s@%d", a.symbol, a.day)]})
	}
	return rec, got
}

// ── 判据 ─────────────────────────────────────────────────────────────

func TestCooldownParity(t *testing.T) {
	btRec, btAttempts := cdRunBacktest(t)
	liveRec, liveAttempts := cdRunLive(t)

	// 证据面：把两侧观察到的**全部**事件原文打出来（-v 可见）。对拍失败时
	// 这些原文就是「哪一种触发在哪一侧不同」的第一手材料。
	t.Logf("回测侧冷静期事件：%v", btRec.sequence())
	t.Logf("实盘侧冷静期事件：%v", liveRec.sequence())

	// ① 两侧都必须**真的调到** pkg/risk（观察点有事件），且 tick 口径一致。
	btAdvances := btRec.of(risk.CooldownOpAdvance)
	liveAdvances := liveRec.of(risk.CooldownOpAdvance)
	require.Len(t, btAdvances, cdDays, "回测侧每个交易日必须推进一格冷静期时钟（实际事件：%v）", btAdvances)
	require.Len(t, liveAdvances, cdLiveDays, "实盘侧每个交易日必须推进一格（实际事件：%v）", liveAdvances)
	assert.True(t, strings.HasSuffix(btAdvances[len(btAdvances)-1], "tick=8 op=advance key= allowed=true"),
		"回测侧最后一个 tick 应是 8（d0..d7 各一格），实际 %q", btAdvances[len(btAdvances)-1])

	// ② 触发源：只有两次止损成交（A@d1、B@d2），止盈不算触发。
	btTriggers := btRec.of(risk.CooldownOpTrigger)
	liveTriggers := liveRec.of(risk.CooldownOpTrigger)
	require.Len(t, btTriggers, 2, "回测侧应恰好触发两次（A、B 各一次止损），实际：%v", btTriggers)
	require.Len(t, liveTriggers, 2, "实盘侧应恰好触发两次（A、B 各一张保护性止损成交），实际：%v", liveTriggers)
	assert.Equal(t, btTriggers, liveTriggers, "两侧的触发事件必须逐字一致（tick / key 都对）")

	// ③ 两侧闸门调用的**逐次判定**都要等于字面量期望（防「两侧一起错」）。
	btChecks := btRec.of(risk.CooldownOpCheckOpen)
	liveChecks := liveRec.of(risk.CooldownOpCheckOpen)
	require.Len(t, btChecks, len(cdWantAllowed), "回测侧闸门调用次数不对：%v", btChecks)
	require.Len(t, liveChecks, len(cdWantAllowed), "实盘侧闸门调用次数不对：%v", liveChecks)

	assert.Equal(t, cdWantAllowed, cdAllowedOf(t, btChecks),
		"回测侧放行序列与字面量期望不符（列出的是事件原文）：\n%s", strings.Join(btChecks, "\n"))
	assert.Equal(t, cdWantAllowed, cdAllowedOf(t, liveChecks),
		"实盘侧放行序列与字面量期望不符（列出的是事件原文）：\n%s", strings.Join(liveChecks, "\n"))

	// ④ 对拍本体：两侧的观察点事件必须逐字一致（同一入口、同一 tick、同一判定）。
	if diff := cdEventDiff(btChecks, liveChecks); len(diff) > 0 {
		t.Fatalf("E-V35-3 失败：回测路径与实盘路径的冷静期判定不一致（%d 处）：\n%s",
			len(diff), strings.Join(diff, "\n"))
	}

	// ⑤ 结果面也要对上：逐次「是否开仓成功」两侧一致，且等于脚本期望。
	require.Len(t, btAttempts, len(cdAttempts()))
	require.Len(t, liveAttempts, len(cdAttempts()))
	for i, want := range cdAttempts() {
		bt, live := btAttempts[i], liveAttempts[i]
		if bt.allow != live.allow {
			t.Fatalf("E-V35-3 失败：d%d %s 的放行结论不同 —— 回测=%v，实盘=%v（触发序号 #%d）",
				want.day, want.symbol, bt.allow, live.allow, i)
		}
		assert.Equal(t, want.allow, bt.allow,
			"d%d %s 的实际放行结论与脚本期望不符（回测侧）", want.day, want.symbol)
	}
}

// cdEventDiff 逐项比较两条事件序列；空 = 一致。
func cdEventDiff(want, got []string) []string {
	var diff []string
	n := len(want)
	if len(got) > n {
		n = len(got)
	}
	for i := 0; i < n; i++ {
		switch {
		case i >= len(want):
			diff = append(diff, fmt.Sprintf("#%d 只有实盘侧有事件：%s", i, got[i]))
		case i >= len(got):
			diff = append(diff, fmt.Sprintf("#%d 只有回测侧有事件：%s", i, want[i]))
		case want[i] != got[i]:
			diff = append(diff, fmt.Sprintf("#%d 判定不一致：\n  回测: %s\n  实盘: %s", i, want[i], got[i]))
		}
	}
	return diff
}
