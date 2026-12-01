package backtest

// V-36：阈值熔断的**权益观测生产者**判据（回测/研究路径）。
//
// 三条必须分得开的结局，这里逐条钉住：
//  1. 日亏超阈值 ⇒ 触发，且 `quant.risk_breaker_state` 有 active 行、
//     `quant.risk_breaker_events` 有且只有一条 trip（equity/drawdown/daily_loss 齐）；
//  2. 回撤超阈值 ⇒ 触发，原因点名 max_drawdown；
//  3. 阈值未登记 ⇒ **不可判且不触发**（库里零行，日志点名 missing_thresholds）。
//
// 外加两条装配纪律：store 为 nil / 阈值显式 0 一律拒；落库失败 ⇒ run 失败
// （不许把错误吞成「内存里接管了、库里没有」）。
//
// 真库腿的口径与 `provenance_db_test.go` 一致：缺 `TEST_DATABASE_DSN` 默认红，
// 只有显式 `SKIP_DB_TESTS=1` 才跳过 —— 「ok tellurion/pkg/backtest」不许单独
// 冒充「触发落库验过了」。
//
// 生产适配器是 `cmd/analysis/wiring.BreakerTakeoverStore`（pkg/backtest 不能
// import cmd/analysis，否则成环），本文件用字段映射相同的测试适配器直连
// `storage.PostgresStore`；适配器本身的映射由 wiring 侧用例覆盖。

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	"tellurion/pkg/storage"
	"tellurion/pkg/strategy"
	"tellurion/pkg/testenv"
)

// ─── 测试替身 ──────────────────────────────────────────────────────

// logBuffer 是可并发写的日志缓冲（引擎日志可能来自多个取数 goroutine）。
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// breakerBuyOnceProvider 在首个交易日发一笔满强度买入，之后不再发信号。
//
// 用注入 provider 而不是注册真策略：本用例要钉的是「权益曲线 → 观测」，
// 不是策略语义；价格路径由测试直接给定。
type breakerBuyOnceProvider struct {
	symbol  string
	emitted bool
}

func (p *breakerBuyOnceProvider) Signals(_ context.Context, _ strategy.Scope, _ time.Time) ([]strategy.Signal, error) {
	if p.emitted {
		return nil, nil
	}
	p.emitted = true
	return []strategy.Signal{{Symbol: p.symbol, Action: "buy", Strength: 1.0}}, nil
}

// pgTakeoverStore 是 `risk.TakeoverStore` 的测试适配器（映射与生产适配器逐项相同）。
type pgTakeoverStore struct{ store *storage.PostgresStore }

func (a pgTakeoverStore) LoadBreakerTakeover(ctx context.Context, scope string) (risk.TakeoverRecord, error) {
	rec, err := a.store.LoadBreakerTakeover(ctx, scope)
	if err != nil {
		return risk.TakeoverRecord{}, err
	}
	return risk.TakeoverRecord{
		Scope:         rec.Scope,
		Active:        rec.Active,
		TrippedAt:     rec.TrippedAt,
		TrippedBy:     rec.TrippedBy,
		ReleasedAt:    rec.ReleasedAt,
		ReleasedBy:    rec.ReleasedBy,
		ReleaseReason: rec.ReleaseReason,
	}, nil
}

func (a pgTakeoverStore) RecordBreakerTrip(ctx context.Context, trip risk.TakeoverTrip) error {
	return a.store.RecordBreakerTrip(ctx, storage.BreakerTripRecord{
		Scope:      trip.Scope,
		Actor:      risk.SystemTakeoverActor,
		Reason:     trip.TrippedBy,
		ObservedAt: trip.ObservedAt,
		Equity:     trip.Input.Equity,
		Drawdown:   trip.Input.Drawdown,
		DailyLoss:  trip.Input.DailyLoss,
	})
}

func (a pgTakeoverStore) RecordBreakerRelease(ctx context.Context, release risk.TakeoverRelease) error {
	return a.store.RecordBreakerRelease(ctx, storage.BreakerReleaseRecord{
		Scope:  release.Scope,
		Actor:  release.Actor,
		Reason: release.Reason,
		At:     release.At,
	})
}

// failingTakeoverStore 让落库必失败（钉「不许 _ =」那条）。
type failingTakeoverStore struct{ trips int }

func (f *failingTakeoverStore) LoadBreakerTakeover(context.Context, string) (risk.TakeoverRecord, error) {
	return risk.TakeoverRecord{}, nil
}
func (f *failingTakeoverStore) RecordBreakerTrip(context.Context, risk.TakeoverTrip) error {
	f.trips++
	return fmt.Errorf("simulated breaker store outage")
}
func (f *failingTakeoverStore) RecordBreakerRelease(context.Context, risk.TakeoverRelease) error {
	return nil
}

// ─── 脚手架 ────────────────────────────────────────────────────────

// newBreakerDBStore 连真库并确保 Migration 078 的表在位。
//
// 建表走事务级 advisory lock：并行包同时 `CREATE TABLE IF NOT EXISTS` 会撞
// `tuple concurrently updated`（2026-12-01 全量跑的教训），锁内重建才是幂等的。
func newBreakerDBStore(t *testing.T) *storage.PostgresStore {
	t.Helper()

	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		if os.Getenv("SKIP_DB_TESTS") == "1" {
			fmt.Fprintln(os.Stderr, "[testdb] 本套件未验证任何数据库语义：熔断触发落库用例因 SKIP_DB_TESTS=1 被跳过（TEST_DATABASE_DSN 未设置）—— 这是「没跑」，不是「通过」。")
			t.Skip("SKIP_DB_TESTS=1：显式放行；本套件未验证任何数据库语义")
		}
		t.Fatalf("[testdb] 本套件未验证任何数据库语义：TEST_DATABASE_DSN 未设置。" +
			"这条用例钉的是「阈值触发真的写进 quant.risk_breaker_state/events」，跳过等于没验。" +
			"无库环境请显式设 SKIP_DB_TESTS=1（会打印「未验证」横幅）。")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := storage.NewPostgresStoreConnected(ctx, dsn)
	require.NoError(t, err, "[testdb] TEST_DATABASE_DSN 已设置但连不上（fail-loud）")
	t.Cleanup(store.Close)

	if _, err := store.DB().Exec(ctx, `SELECT 1 FROM quant.risk_breaker_state LIMIT 1`); err == nil {
		return store
	}

	tx, err := store.DB().Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(780_078))
	require.NoError(t, err)
	for _, stmt := range storage.BreakerTakeoverSchemaDDL {
		_, err := tx.Exec(ctx, stmt)
		require.NoError(t, err, "建熔断表失败：%s", stmt)
	}
	require.NoError(t, tx.Commit(ctx))
	return store
}

// breakerEngine 造一台「3 个交易日 + 满强度买入一次」的回测引擎。
func breakerEngine(t *testing.T, daily map[string][]domain.OHLCV, symbol string, logger zerolog.Logger) *Engine {
	t.Helper()

	prov := marketdata.NewInMemoryProvider()
	for sym, bars := range daily {
		prov.LoadOHLCV(sym, bars)
	}
	prov.SetTradingDays([]time.Time{d6Day, d6Day.AddDate(0, 0, 1), d6Day.AddDate(0, 0, 2)})
	prov.LoadStocks([]domain.Stock{
		{Symbol: symbol, Name: "熔断观测样本", ListDate: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)},
	})

	eng, err := NewEngine(viperD6(), prov, logger)
	require.NoError(t, err)
	applyOptions(eng, []EngineOption{WithSignalProvider(&breakerBuyOnceProvider{symbol: symbol})})
	eng.LoadOHLCVInMemory(daily)
	eng.SetRiskManager(d6RiskManager(t))
	eng.SetParallelWorkers(1)
	return eng
}

// breakerRequest 是一次最短回测的请求（3 个交易日，与 engine 的日历对齐）。
func breakerRequest(symbol string) BacktestRequest {
	return BacktestRequest{
		Strategy:       "breaker-observer-probe",
		StockPool:      []string{symbol},
		StartDate:      "2024-01-02",
		EndDate:        "2024-01-04",
		InitialCapital: 1_000_000,
		RiskFreeRate:   ptrF64(0.03),
	}
}

// breakerDaily 造三天收盘价（首日买入，之后按给定跌幅走）。
func breakerDaily(symbol string, closes [3]float64) map[string][]domain.OHLCV {
	days := [3]time.Time{d6Day, d6Day.AddDate(0, 0, 1), d6Day.AddDate(0, 0, 2)}
	bars := make([]domain.OHLCV, 0, 3)
	for i, day := range days {
		c := closes[i]
		bars = append(bars, d6DailyBar(symbol, day, c, c*1.01, c*0.99, c))
	}
	return map[string][]domain.OHLCV{symbol: bars}
}

// ─── 1. 装配纪律 ──────────────────────────────────────────────────

func TestSetBreakerObserverRejectsUnwiredAssembly(t *testing.T) {
	t.Parallel()

	eng := newTestEngine(t)

	t.Run("store 为 nil ⇒ 拒绝（触发必须落库）", func(t *testing.T) {
		t.Parallel()
		err := eng.SetBreakerObserver(risk.BreakerConfig{DailyLossLimit: ptrF64(0.02)}, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "落库")
	})

	t.Run("阈值全未登记 ⇒ 拒绝（没配 ≠ 不启用）", func(t *testing.T) {
		t.Parallel()
		err := eng.SetBreakerObserver(risk.BreakerConfig{}, &failingTakeoverStore{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "未登记")
	})

	t.Run("阈值显式 0 ⇒ 拒绝（0 不是关闭）", func(t *testing.T) {
		t.Parallel()
		err := eng.SetBreakerObserver(risk.BreakerConfig{MaxDrawdown: ptrF64(0)}, &failingTakeoverStore{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "max_drawdown")
	})
}

// ─── 2. 日亏超阈值 ⇒ 触发并落库 ───────────────────────────────────

func TestBreakerObserverDailyLossTripsAndPersists(t *testing.T) {
	const symbol = "600519.SH"

	store := newBreakerDBStore(t)
	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 7.00, 7.00}), symbol, zerolog.Nop())

	// 阈值取 0.1%（可判下界）：这条腿要证明的是「越线必触发并落库」，
	// 不是「阈值取值像不像生产」。损失本身来自 -30% 的行情，不是拿 0 冒充。
	require.NoError(t, eng.SetBreakerObserver(
		risk.BreakerConfig{DailyLossLimit: ptrF64(0.001), DisableMaxLoss: true},
		pgTakeoverStore{store: store}))

	resp, err := eng.RunBacktest(context.Background(), breakerRequest(symbol))
	require.NoError(t, err, "触发不是失败：熔断只产出观测与接管态，不改变撮合")
	require.NotNil(t, resp)
	require.NotEmpty(t, resp.ID)

	scope := BreakerRunScopePrefix + resp.ID
	ctx := context.Background()

	var (
		active    bool
		trippedBy string
		trippedAt time.Time
	)
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT active, tripped_by, tripped_at FROM quant.risk_breaker_state WHERE scope = $1`, scope).
		Scan(&active, &trippedBy, &trippedAt))
	assert.True(t, active, "日亏越线必须落库为 active 接管态")
	assert.Contains(t, trippedBy, "daily_loss", "触发原因必须点名日亏维度")
	assert.False(t, trippedAt.IsZero())

	var count int
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT COUNT(*) FROM quant.risk_breaker_events WHERE scope = $1 AND event = 'trip'`, scope).
		Scan(&count))
	assert.Equal(t, 1, count, "一次 run 只留一条触发事件（后续观测不得重复写）")

	var equity, drawdown, dailyLoss float64
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT equity, drawdown, daily_loss FROM quant.risk_breaker_events
		 WHERE scope = $1 AND event = 'trip'`, scope).
		Scan(&equity, &drawdown, &dailyLoss))
	assert.Positive(t, equity, "事件必须带触发时的权益（不是 NULL / 0 顶替）")
	assert.Greater(t, dailyLoss, 0.001, "日亏观测值必须越线且原样留痕")
	assert.GreaterOrEqual(t, drawdown, 0.0)
}

// ─── 3. 回撤超阈值 ⇒ 触发（日亏维显式关闭）────────────────────────

func TestBreakerObserverDrawdownTripsAndPersists(t *testing.T) {
	const symbol = "600519.SH"

	store := newBreakerDBStore(t)
	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 9.50, 6.00}), symbol, zerolog.Nop())

	require.NoError(t, eng.SetBreakerObserver(
		risk.BreakerConfig{MaxDrawdown: ptrF64(0.001), DisableDailyLoss: true},
		pgTakeoverStore{store: store}))

	resp, err := eng.RunBacktest(context.Background(), breakerRequest(symbol))
	require.NoError(t, err)
	require.NotEmpty(t, resp.ID)

	scope := BreakerRunScopePrefix + resp.ID
	ctx := context.Background()

	var trippedBy string
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT tripped_by FROM quant.risk_breaker_state WHERE scope = $1 AND active`, scope).
		Scan(&trippedBy))
	assert.Contains(t, trippedBy, "max_drawdown", "回撤越线必须由回撤维触发（不是日亏）")

	var drawdown float64
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT drawdown FROM quant.risk_breaker_events WHERE scope = $1 AND event = 'trip'`, scope).
		Scan(&drawdown))
	assert.Greater(t, drawdown, 0.001, "回撤观测值必须按 metrics 口径为正数跌幅并原样留痕")
}

// ─── 4. 阈值未登记 ⇒ 不可判且不触发 ───────────────────────────────

func TestBreakerObserverUnregisteredThresholdNeverTrips(t *testing.T) {
	const symbol = "600519.SH"

	store := newBreakerDBStore(t)
	// -60% 行情：若回撤维已登记（哪怕按 0.1%），这条腿必然触发；这里它**未登记**。
	var logs logBuffer
	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 4.00, 4.00}), symbol, zerolog.New(&logs))

	require.NoError(t, eng.SetBreakerObserver(
		// MaxDrawdown 留 nil = 未登记（不是「关闭」）；日亏阈值放到 50%，不可达。
		risk.BreakerConfig{DailyLossLimit: ptrF64(0.5)},
		pgTakeoverStore{store: store}))

	resp, err := eng.RunBacktest(context.Background(), breakerRequest(symbol))
	require.NoError(t, err)
	require.NotEmpty(t, resp.ID)

	scope := BreakerRunScopePrefix + resp.ID
	ctx := context.Background()

	var states, events int
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT COUNT(*) FROM quant.risk_breaker_state WHERE scope = $1`, scope).Scan(&states))
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT COUNT(*) FROM quant.risk_breaker_events WHERE scope = $1`, scope).Scan(&events))
	assert.Zero(t, states, "回撤维未登记 ⇒ 不可判且不触发（不许拿 0 当「不启用」再判过）")
	assert.Zero(t, events)

	logged := logs.String()
	assert.Contains(t, logged, "missing_thresholds", "未登记维必须在日志里点名，不能静默跳过")
	assert.Contains(t, logged, "不可判", "日志必须说清这是「不可判」，不是「未超限」")
}

// ─── 5. 落库失败 ⇒ run 失败（不许 _ =）────────────────────────────

func TestBreakerObserverPersistenceFailureFailsRun(t *testing.T) {
	const symbol = "600519.SH"

	store := &failingTakeoverStore{}
	eng := breakerEngine(t, breakerDaily(symbol, [3]float64{10.00, 7.00, 7.00}), symbol, zerolog.Nop())
	require.NoError(t, eng.SetBreakerObserver(
		risk.BreakerConfig{DailyLossLimit: ptrF64(0.001), DisableMaxLoss: true}, store))

	resp, err := eng.RunBacktest(context.Background(), breakerRequest(symbol))
	require.Error(t, err, "落库失败必须让 run 失败：内存里接管、库里没有 = 重启后丢失接管态")
	assert.Contains(t, err.Error(), "熔断观测失败")
	assert.Equal(t, StatusFailed, resp.Status)
	assert.Positive(t, store.trips, "必须真的尝试过落库")
}
