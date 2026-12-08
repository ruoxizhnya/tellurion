package main

// paperday_db_test.go —— T8 的真库腿（TEST_DATABASE_DSN 指向真 PG 时执行）。
//
// 两条验收：
//  1. DDL 迁移幂等：专用库 tellurion_paperday_test 上连续两次启动（各跑一遍
//     migrate()），第二次零重放 —— 账本（core_schema_migrations）的行集与
//     applied_at 逐字节不动，且序列尾部的两条迁移指纹 == PaperEquitySchemaDDL
//     （Migration 082 确实接在序列最末尾）。
//  2. 状态腿走真存储：baseline 结论面（run.backtest_results）+ 行情夹具
//     （testenv 的外仓表镜像 + 直插日线）+ quant.paper_equity 真读写，
//     run-day 全链路（首推种子 → 次日部分缺口 → 同日幂等 → 乱序 409 →
//     spec_hash 篡改 400）。
//
// 库侧测试的 DSN 语义沿用 pkg/testenv（未设置显式 skip 并登记）。专用库与
// 共享开发库隔离：本文件只连 tellurion_paperday_test，绝不碰 TEST_DATABASE_DSN
// 本身指向的库（DATA-09 的精神 —— 测试不改共享库）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/pkg/marketdata"
	"tellurion/pkg/persistence"
	"tellurion/pkg/storage"
	"tellurion/pkg/testenv"
)

const (
	paperdayTestDBName = "tellurion_paperday_test"
	paperdayBaselineID = "paperday-t8-baseline"
	paperdaySymA       = "PDTEST001"
	paperdaySymB       = "PDTEST002"
)

// ensurePaperdayTestDB 从 TEST_DATABASE_DSN 派生专用库 DSN（同实例，库名换
// tellurion_paperday_test），不存在则创建。返回专用库 DSN。
func ensurePaperdayTestDB(t *testing.T) string {
	t.Helper()
	raw := testenv.DatabaseDSN()
	u, err := url.Parse(raw)
	require.NoError(t, err, "TEST_DATABASE_DSN 必须是 URL 形态的 DSN: %s", raw)
	require.NotEmpty(t, u.Scheme, "TEST_DATABASE_DSN 必须是 URL 形态的 DSN: %s", raw)

	admin := *u
	admin.Path = "/postgres"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, admin.String())
	require.NoError(t, err, "连管理库（postgres）失败：%s", admin.String())
	defer conn.Close(ctx)

	var exists bool
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, paperdayTestDBName).Scan(&exists))
	if !exists {
		_, err = conn.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s`, pgx.Identifier{paperdayTestDBName}.Sanitize()))
		require.NoError(t, err, "创建专用测试库 %s 失败", paperdayTestDBName)
	}
	paper := *u
	paper.Path = "/" + paperdayTestDBName
	return paper.String()
}

// paperdayLedgerRow 是 core_schema_migrations 的一行快照。
type paperdayLedgerRow struct {
	Version   int
	Checksum  string
	AppliedAt time.Time
}

func snapshotLedger(ctx context.Context, store *storage.PostgresStore) []paperdayLedgerRow {
	rows, err := store.DB().Query(ctx, `SELECT version, checksum, applied_at FROM core_schema_migrations ORDER BY version`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []paperdayLedgerRow
	for rows.Next() {
		var r paperdayLedgerRow
		if rows.Scan(&r.Version, &r.Checksum, &r.AppliedAt) == nil {
			out = append(out, r)
		}
	}
	return out
}

// T8 验收 · DDL 迁移幂等：两次启动零重放。
func TestPaperDayDBMigrationReplayZero(t *testing.T) {
	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		testenv.SkipNoDB(t)
		return
	}
	paperDSN := ensurePaperdayTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	boot1, err := newStore(ctx, paperDSN)
	require.NoError(t, err, "第一次启动（含迁移）失败")
	defer boot1.Close()
	before := snapshotLedger(ctx, boot1)
	require.NotEmpty(t, before, "迁移账本为空 —— 第一次启动没有记账？")

	// 序列尾部的两条迁移指纹必须 == PaperEquitySchemaDDL（Migration 082 在最末尾，
	// 且真的是本单的表）。
	require.GreaterOrEqual(t, len(before), 2)
	lastTwo := before[len(before)-2:]
	for i, stmt := range storage.PaperEquitySchemaDDL {
		sum := sha256.Sum256([]byte(strings.TrimSpace(stmt)))
		want := hex.EncodeToString(sum[:])
		require.Equal(t, want, lastTwo[i].Checksum,
			"Migration 082 的第 %d 条指纹与 PaperEquitySchemaDDL 不符 —— DDL 没接进迁移序列或被改动", i+1)
	}

	boot2, err := newStore(ctx, paperDSN)
	require.NoError(t, err, "第二次启动（应零重放）失败")
	defer boot2.Close()
	after := snapshotLedger(ctx, boot2)

	require.Equal(t, len(before), len(after),
		"第二次启动后账本行数变化 —— 有迁移被重放（幂等破坏）")
	for i := range before {
		assert.Equal(t, before[i].Version, after[i].Version)
		assert.Equal(t, before[i].Checksum, after[i].Checksum)
		assert.True(t, before[i].AppliedAt.Equal(after[i].AppliedAt),
			"version %d 的 applied_at 变了 —— 该迁移被重放（幂等破坏）", before[i].Version)
	}

	// quant.paper_equity 必须已随迁移建到位。
	var exists bool
	require.NoError(t, boot2.DB().QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema='quant' AND table_name='paper_equity')`).Scan(&exists))
	require.True(t, exists, "quant.paper_equity 未随启动迁移建表")
}

// T8 验收 · 状态腿（真库）：run-day 全链路走真存储。
func TestPaperDayDBStateLeg(t *testing.T) {
	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		testenv.SkipNoDB(t)
		return
	}
	paperDSN := ensurePaperdayTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	store, err := newStore(ctx, paperDSN)
	require.NoError(t, err)
	defer store.Close()
	pool := store.DB()

	// 外仓表镜像（ohlcv_daily_qfq 裸表名，与 Router 查询口径一致）。
	require.NoError(t, testenv.EnsureMarketTableFixturesSQL(ctx, pool))

	preClean := func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer ccancel()
		_, _ = pool.Exec(cctx, `DELETE FROM quant.paper_equity WHERE paper_id IN ('paper-db-1','paper-db-2')`)
		_, _ = pool.Exec(cctx, `DELETE FROM run.backtest_results WHERE run_id LIKE $1`, paperdayBaselineID+"%")
		_, _ = pool.Exec(cctx, `DELETE FROM market.ohlcv_daily_qfq WHERE symbol IN ($1,$2)`, paperdaySymA, paperdaySymB)
	}
	preClean() // 先清一次（上次运行可能留了残行）
	t.Cleanup(preClean)

	// ── baseline 结论行（completed）与行情夹具 ────────────────────────
	d1, err := time.Parse(time.RFC3339, "2026-06-01T00:00:00Z")
	require.NoError(t, err)
	d0 := d1.AddDate(0, 0, -1)
	resp := contracts.BacktestResponse{
		ID:     paperdayBaselineID,
		Status: "completed",
		PortfolioValues: []domain.PortfolioValue{
			{Date: d0, TotalValue: 1_000_000},
			{Date: d1, TotalValue: 1_020_000},
		},
		Trades: []domain.Trade{
			{ID: "t1", Symbol: paperdaySymA, Direction: domain.DirectionLong, Quantity: 100, FilledQty: 100},
			{ID: "t2", Symbol: paperdaySymB, Direction: domain.DirectionLong, Quantity: 200, FilledQty: 200},
		},
	}
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	gate := persistence.CurrentGateOrderIdentity()
	_, err = store.SaveBacktestResult(ctx, &storage.BacktestResultRecord{
		RunID:                    paperdayBaselineID,
		ResultStatus:             "completed",
		Result:                   raw,
		LockedParamsVerification: "unverifiable",
		GateOrderVersion:         gate.Version,
		GateOrderHash:            gate.Hash,
	})
	require.NoError(t, err, "铺 baseline 结论行失败")

	insertBar := func(sym, day string, close float64) {
		t.Helper()
		_, err := pool.Exec(ctx, `
			INSERT INTO market.ohlcv_daily_qfq (symbol, trade_date, open, high, low, close, volume)
			VALUES ($1, $2::date, $3, $3, $3, $3, 1000)
			ON CONFLICT (symbol, trade_date) DO UPDATE SET close = EXCLUDED.close`,
			sym, day, close)
		require.NoError(t, err, "铺行情夹具失败 %s@%s", sym, day)
	}
	insertBar(paperdaySymA, "2026-06-01", 10.0)
	insertBar(paperdaySymB, "2026-06-01", 5.0)
	// 次日只给 A：B 缺口（部分缺口 ⇒ 权益不动，缺口计 1）。
	insertBar(paperdaySymA, "2026-06-02", 12.0)

	deps := &RunnerDeps{
		Baseline: store,
		Equity:   store,
		Bars:     marketdata.NewRouter(pool),
		Logger:   zerolog.Nop(),
	}

	gin.SetMode(gin.TestMode)

	// ── 首推（种子 + 当日全可得 ⇒ mark-to-market）────────────────────
	spec := makeSpec(t, "paper-db-1")
	spec.BaselineRef = "core://runs/" + paperdayBaselineID
	specHash, err := spec.ComputeSpecHash()
	require.NoError(t, err)
	spec.SpecHash = specHash
	w1 := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusOK, w1.Code, w1.Body.String())
	out1 := decodeResponse(t, w1)
	assert.Equal(t, 1_020_000.0, out1.Metrics.InitialEquity, "种子 = baseline 期末权益")
	assert.Equal(t, 0, out1.Metrics.DataGapDays)
	assert.InDelta(t, 1018000.0/1020000.0, out1.Metrics.MaxDrawdown, 1e-12,
		"当日权益 100×10+200×5 = 2000，峰值仍是种子 1_020_000")

	st, err := store.LoadPaperEquity(ctx, "paper-db-1")
	require.NoError(t, err)
	assert.InDelta(t, 2000, st.Equity, 1e-9)
	assert.InDelta(t, 1_020_000, st.PeakEquity, 1e-9)
	assert.Equal(t, "2026-06-01", st.LastDay)

	// ── 同日幂等（真库行不重复推进）──────────────────────────────────
	w1b := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusOK, w1b.Code, w1b.Body.String())
	assert.Equal(t, w1.Body.String(), w1b.Body.String(), "同日重推必须逐字节等于首推读回")

	// ── 次日部分缺口：200 + data_gap_days=1 + 权益不动 ────────────────
	w2 := doRunDay(t, deps, spec, "2026-06-02")
	require.Equal(t, http.StatusOK, w2.Code, w2.Body.String())
	out2 := decodeResponse(t, w2)
	assert.Equal(t, 1, out2.Metrics.DataGapDays)
	assert.Empty(t, out2.ErrorCode, "缺口日不是失败日")
	st2, err := store.LoadPaperEquity(ctx, "paper-db-1")
	require.NoError(t, err)
	assert.InDelta(t, 2000, st2.Equity, 1e-9, "部分缺口 ⇒ 不重估")
	assert.Equal(t, "2026-06-02", st2.LastDay)

	// ── 乱序 409 ─────────────────────────────────────────────────────
	w3 := doRunDay(t, deps, spec, "2026-06-01")
	require.Equal(t, http.StatusConflict, w3.Code, w3.Body.String())
	var body3 map[string]any
	require.NoError(t, json.Unmarshal(w3.Body.Bytes(), &body3))
	assert.Equal(t, codePaperDayOutOfOrder, body3["error_code"])

	// ── spec_hash 篡改 400 ───────────────────────────────────────────
	tampered := spec
	tampered.AccountID = "attacker"
	tampered.SpecHash = spec.SpecHash
	w4 := doRunDay(t, deps, tampered, "2026-06-03")
	require.Equal(t, http.StatusBadRequest, w4.Code, w4.Body.String())
	var body4 map[string]any
	require.NoError(t, json.Unmarshal(w4.Body.Bytes(), &body4))
	assert.Equal(t, codeSpecHashMismatch, body4["error_code"])

	// ── baseline 未完成 409（paper-db-2 → failed run）────────────────
	_, err = store.SaveBacktestResult(ctx, &storage.BacktestResultRecord{
		RunID:                    paperdayBaselineID + "-failed",
		ResultStatus:             "failed",
		ErrorMessage:             "fixture",
		LockedParamsVerification: "unverifiable",
		GateOrderVersion:         gate.Version,
		GateOrderHash:            gate.Hash,
	})
	require.NoError(t, err)
	spec2 := makeSpec(t, "paper-db-2")
	spec2.BaselineRef = "core://runs/" + paperdayBaselineID + "-failed"
	hash2, err := spec2.ComputeSpecHash()
	require.NoError(t, err)
	spec2.SpecHash = hash2
	w5 := doRunDay(t, deps, spec2, "2026-06-01")
	require.Equal(t, http.StatusConflict, w5.Code, w5.Body.String())
	var body5 map[string]any
	require.NoError(t, json.Unmarshal(w5.Body.Bytes(), &body5))
	assert.Equal(t, codeBaselineNotCompleted, body5["error_code"])
}
