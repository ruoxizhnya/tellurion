package wiring

// V-36 装配层判据：
//   - 阈值三态（登记 / 部分登记 / 未下发）在装配处必须给出可读结局，
//     不许把「没配」翻成「判过了」；
//   - 生产适配器 `BreakerTakeoverStore` 的字段映射必须真能落库（真库腿）。

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsrisk "github.com/ruoxizhnya/tellurion-contracts/risk"

	"tellurion/pkg/backtest"
	"tellurion/pkg/risk"
	"tellurion/pkg/storage"
	"tellurion/pkg/testenv"
)

func breakerTestEngine(t *testing.T) *backtest.Engine {
	t.Helper()
	eng, err := backtest.NewEngine(viper.New(), nil, zerolog.Nop())
	require.NoError(t, err)
	return eng
}

func TestAttachBreakerObserver_UntransmittedPolicyIsExplicitlyUnadjudicable(t *testing.T) {
	t.Parallel()

	eng := breakerTestEngine(t)
	err := AttachBreakerObserver(eng, risk.BuiltinPolicy(), &storage.PostgresStore{}, zerolog.Nop())
	require.NoError(t, err, "未下发 parameter_bounds 不是装配错误，但必须明确不可判")
	_, ok := eng.BreakerObserverConfig()
	assert.False(t, ok, "未登记时不得注入观察者（否则会伪造一份「已判过」的熔断）")
}

func TestAttachBreakerObserver_RejectsNilStore(t *testing.T) {
	t.Parallel()

	pb := &contractsrisk.ParameterBounds{DailyLossLimit: ptrFloat(0.02)}
	ploy := risk.Policy{ParameterBounds: pb}
	err := AttachBreakerObserver(breakerTestEngine(t), ploy, nil, zerolog.Nop())
	require.Error(t, err, "没有落库端口就不许装配观测者")
	assert.Contains(t, err.Error(), "落库")
}

func TestAttachBreakerObserver_AllThresholdsMissingDoesNotWire(t *testing.T) {
	t.Parallel()

	eng := breakerTestEngine(t)
	ploy := risk.Policy{ParameterBounds: &contractsrisk.ParameterBounds{}}
	require.NoError(t, AttachBreakerObserver(eng, ploy, &storage.PostgresStore{}, zerolog.Nop()))
	_, ok := eng.BreakerObserverConfig()
	assert.False(t, ok, "两维都未登记 ⇒ 不注入（Unregistered ≠ disabled）")
}

func TestAttachBreakerObserver_PartialThresholdsWireAndNameMissing(t *testing.T) {
	t.Parallel()

	eng := breakerTestEngine(t)
	ploy := risk.Policy{ParameterBounds: &contractsrisk.ParameterBounds{DailyLossLimit: ptrFloat(0.02)}}
	require.NoError(t, AttachBreakerObserver(eng, ploy, &storage.PostgresStore{}, zerolog.Nop()))

	cfg, ok := eng.BreakerObserverConfig()
	require.True(t, ok, "已登记一维就必须注入观察者（已登记那维照判）")
	require.NotNil(t, cfg.DailyLossLimit)
	assert.Equal(t, 0.02, *cfg.DailyLossLimit)
	assert.Nil(t, cfg.MaxDrawdown, "未登记维必须保持 nil（不可判），不得补 0")
}

// ─── 生产适配器 + 真库 ────────────────────────────────────────────

func newBreakerWiringDBStore(t *testing.T) *storage.PostgresStore {
	t.Helper()

	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		if os.Getenv("SKIP_DB_TESTS") == "1" {
			fmt.Fprintln(os.Stderr, "[testdb] 本套件未验证任何数据库语义：熔断适配器落库用例因 SKIP_DB_TESTS=1 被跳过（TEST_DATABASE_DSN 未设置）—— 这是「没跑」，不是「通过」。")
			t.Skip("SKIP_DB_TESTS=1：显式放行；本套件未验证任何数据库语义")
		}
		t.Fatalf("[testdb] 本套件未验证任何数据库语义：TEST_DATABASE_DSN 未设置。无库环境请显式设 SKIP_DB_TESTS=1。")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := storage.NewPostgresStoreConnected(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(store.Close)

	if _, err := store.DB().Exec(ctx, `SELECT 1 FROM quant.risk_breaker_state LIMIT 1`); err == nil {
		return store
	}
	tx, err := store.DB().Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(780_078)); err != nil {
		require.NoError(t, err)
	}
	for _, stmt := range storage.BreakerTakeoverSchemaDDL {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			require.NoError(t, err, "建熔断表失败：%s", stmt)
		}
	}
	require.NoError(t, tx.Commit(ctx))
	return store
}

func TestBreakerTakeoverStoreTripRoundTrip(t *testing.T) {
	store := newBreakerWiringDBStore(t)
	ctx := context.Background()

	scope := fmt.Sprintf("wiring-probe:%d", time.Now().UnixNano())
	adapter := NewBreakerTakeoverStore(store)

	observed := time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC)
	require.NoError(t, adapter.RecordBreakerTrip(ctx, risk.TakeoverTrip{
		Scope:      scope,
		ObservedAt: observed,
		TrippedBy:  "daily_loss 0.012000 >= 0.010000",
		Input:      risk.BreakerInput{Date: observed, Equity: 987_654.32, Drawdown: 0.031, DailyLoss: 0.012},
	}))

	rec, err := adapter.LoadBreakerTakeover(ctx, scope)
	require.NoError(t, err)
	assert.True(t, rec.Active)
	assert.Contains(t, rec.TrippedBy, "daily_loss")
	assert.Equal(t, observed.UTC(), rec.TrippedAt.UTC())

	var (
		equity, drawdown, dailyLoss float64
		actor, reason               string
	)
	require.NoError(t, store.DB().QueryRow(ctx,
		`SELECT actor, reason, equity, drawdown, daily_loss
		 FROM quant.risk_breaker_events WHERE scope = $1 AND event = 'trip'`, scope).
		Scan(&actor, &reason, &equity, &drawdown, &dailyLoss))
	assert.Equal(t, risk.SystemTakeoverActor, actor)
	assert.Contains(t, reason, "daily_loss")
	assert.InDelta(t, 987_654.32, equity, 0.01)
	assert.InDelta(t, 0.031, drawdown, 1e-9)
	assert.InDelta(t, 0.012, dailyLoss, 1e-9)
}

func ptrFloat(v float64) *float64 { return &v }
