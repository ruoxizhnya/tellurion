package storage

// V3 M2 T8 · quant.paper_equity 的读写（前瞻 Paper 日循环的权益状态）。
//
// 设计归属：`tellurion-docs:docs/design/v3-0-m2-implementation-design.md` §2 C-5
// 与 §3.4；对端 wire 冻结在 `tellurion-orchestration:docs/api-schema.md` §13。
//
// ─── 这张表回答什么 ─────────────────────────────────────────────────
//
// `cmd/paperday` 的日循环是 **buy-and-hold v1**：组合来自 baseline run 的
// 期末持仓（不调仓、无成交），每个交易日按收盘价 mark-to-market。权益状态
// 按 paper_id 一行存「最新态」，不存逐日历史 —— 逐日行是 orchestration T7
// 的 `run.forward_paper_runs`（owner 在那边），本仓不建第二本账。
//
// ─── 按日幂等与乱序 ─────────────────────────────────────────────────
//
// 判定在 handler（cmd/paperday）：
//   - `last_day == trading_day` ⇒ 读回既有状态（同日重复推进不重复估值）；
//   - `last_day >  trading_day` ⇒ 409 `paper_day_out_of_order`（拒绝回退）；
//   - `last_day <  trading_day` ⇒ 推进。
//
// 库层再兜一道：SavePaperEquity 的 UPSERT 带 `WHERE last_day <= EXCLUDED.last_day`
// 守卫 —— 两个写者并发时，输家拿不到 RETURNING 行（ErrPaperEquityStale），
// 不会把别人已推进到的新日覆盖回旧日。守卫用的是 `<=`：同日重写（写同一份
// 状态）合法，回写更早的日期在库层就被拒绝。
//
// ─── state 信封（positions JSONB）───────────────────────────────────
//
// 列清单是工单冻结的（paper_id / equity / positions / last_day / updated_at），
// `peak_equity` / `last_gap_days` / `initial_equity` 三个派生量没有独立列，
// 与持仓一起住在 positions JSONB 的信封里：
//
//	{"positions": {symbol: 净持仓量}, "peak_equity": x, "last_gap_days": n, "initial_equity": y}
//
//   - peak_equity：历史权益峰值，max_drawdown 的分母（当日缺口日权益不动，
//     峰值也不动 —— 回撤不会因为缺数据而"修复"）；
//   - last_gap_days：最近一次推进日的缺失 bar 数（当日值；per-run 累计由
//     编排侧合并 —— core 只报当日值），同日幂等读回时如实重报；
//   - initial_equity：种子权益 = baseline run 的期末权益（首次推进的种子），
//     幂等读回时也要能报出来，所以跟着状态走。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrPaperEquityNotFound 表示该 paper 尚无权益状态行（首次推进前）。
var ErrPaperEquityNotFound = errors.New("storage: paper equity state not found")

// ErrPaperEquityStale 表示本次 UPSERT 的 `last_day` 守卫没过去：已有更晚的
// 状态先行落库（并发写者）。消费方应重新 LoadPaperEquity 并按幂等/乱序口径
// 处理，不得把失败静默折成成功。
var ErrPaperEquityStale = errors.New("storage: paper equity state advanced by another writer")

// PaperEquityState 是一张 paper 的权益状态（v1 buy-and-hold）。
type PaperEquityState struct {
	// PaperID 是前瞻 Paper 的标识（= spec.paper_id，主键）。
	PaperID string
	// Equity 是当前权益（v1 口径 = 持仓市值 × 当日收盘 mark-to-market；
	// 无现金腿、无成交，见 cmd/paperday 的 v1 边界文档）。
	Equity float64
	// Positions 是期末持仓快照（symbol → 净持仓量，股）。buy-and-hold v1
	// 不调仓：逐日推进只重估值，不改这个 map。
	Positions map[string]float64
	// PeakEquity 是历史权益峰值（含种子权益），max_drawdown 的分母。
	PeakEquity float64
	// LastGapDays 是最近一次推进日的缺失 bar 数（当日值，不累计）。
	LastGapDays int
	// InitialEquity 是种子权益（baseline run 期末权益）。
	InitialEquity float64
	// LastDay 是已推进到的最后一个交易日（YYYY-MM-DD）。
	LastDay string
	// UpdatedAt 是本行最近一次写入时刻（UTC）。
	UpdatedAt time.Time
}

// PaperEquitySchemaDDL 建表 DDL —— migrate() 的 Migration 082 执行的就是这组语句。
//
// 表结构是 T8 工单冻结的列清单；state 信封（peak_equity / last_gap_days /
// initial_equity）住在 positions JSONB 里，加列 = 走追加迁移，不改本文本
// （CORE-MIGRATION-REPLAY-GUARD：已记账的迁移文本不许动）。
var PaperEquitySchemaDDL = []string{
	// quant schema 幂等：048 已建则本条为 no-op，顺延即可。
	`CREATE SCHEMA IF NOT EXISTS quant`,
	`CREATE TABLE IF NOT EXISTS quant.paper_equity (
		paper_id   TEXT PRIMARY KEY,
		equity     NUMERIC NOT NULL,
		positions  JSONB NOT NULL,
		last_day   DATE NOT NULL,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
}

// paperEquityEnvelope 是 positions JSONB 的信封形状（列清单冻结，派生量入信封，
// 见文件头）。
type paperEquityEnvelope struct {
	Positions     map[string]float64 `json:"positions"`
	PeakEquity    float64            `json:"peak_equity"`
	LastGapDays   int                `json:"last_gap_days"`
	InitialEquity float64            `json:"initial_equity"`
}

// LoadPaperEquity 读回一张 paper 的权益状态；不存在时返回 ErrPaperEquityNotFound。
func (s *PostgresStore) LoadPaperEquity(ctx context.Context, paperID string) (*PaperEquityState, error) {
	const q = `
		SELECT paper_id, equity::float8, positions, last_day, updated_at
		FROM quant.paper_equity WHERE paper_id = $1
	`
	var (
		st        PaperEquityState
		envelope  []byte
		lastDay   time.Time
		updatedAt time.Time
	)
	err := s.pool.QueryRow(ctx, q, paperID).Scan(&st.PaperID, &st.Equity, &envelope, &lastDay, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: paper_id %q", ErrPaperEquityNotFound, paperID)
		}
		return nil, fmt.Errorf("load paper equity for %s: %w", paperID, err)
	}
	var env paperEquityEnvelope
	if err := json.Unmarshal(envelope, &env); err != nil {
		return nil, fmt.Errorf("load paper equity for %s: positions 信封不是合法 JSON: %w", paperID, err)
	}
	st.Positions = env.Positions
	st.PeakEquity = env.PeakEquity
	st.LastGapDays = env.LastGapDays
	st.InitialEquity = env.InitialEquity
	st.LastDay = lastDay.Format("2006-01-02")
	st.UpdatedAt = updatedAt
	return &st, nil
}

// SavePaperEquity 写入 / 推进一张 paper 的权益状态。
//
// 幂等守卫（库层兜底，见文件头）：`WHERE quant.paper_equity.last_day <= EXCLUDED.last_day`
// —— 同日重写合法（写同一份状态），把状态回写到更早的日期直接拿不到
// RETURNING 行（ErrPaperEquityStale）。写入必须携带完整状态（equity /
// positions / last_day 全非零），半截状态在这里被拒绝（fail-closed）。
func (s *PostgresStore) SavePaperEquity(ctx context.Context, st *PaperEquityState) (*PaperEquityState, error) {
	if st == nil {
		return nil, fmt.Errorf("SavePaperEquity: nil state")
	}
	if st.PaperID == "" {
		return nil, fmt.Errorf("SavePaperEquity: paper_id is required")
	}
	if st.LastDay == "" {
		return nil, fmt.Errorf("SavePaperEquity: last_day is required")
	}
	if st.Positions == nil {
		return nil, fmt.Errorf("SavePaperEquity: positions is required（空持仓写空 map，不写 nil）")
	}
	envelope, err := json.Marshal(paperEquityEnvelope{
		Positions:     st.Positions,
		PeakEquity:    st.PeakEquity,
		LastGapDays:   st.LastGapDays,
		InitialEquity: st.InitialEquity,
	})
	if err != nil {
		return nil, fmt.Errorf("SavePaperEquity: encode positions envelope: %w", err)
	}

	const q = `
		INSERT INTO quant.paper_equity (paper_id, equity, positions, last_day, updated_at)
		VALUES ($1, $2::numeric, $3::jsonb, $4::date, now())
		ON CONFLICT (paper_id) DO UPDATE SET
			equity     = EXCLUDED.equity,
			positions  = EXCLUDED.positions,
			last_day   = EXCLUDED.last_day,
			updated_at = now()
		WHERE quant.paper_equity.last_day <= EXCLUDED.last_day
		RETURNING paper_id, equity::float8, positions, last_day, updated_at
	`
	var (
		out       PaperEquityState
		outEnv    []byte
		lastDay   time.Time
		updatedAt time.Time
	)
	err = s.pool.QueryRow(ctx, q, st.PaperID, strconv.FormatFloat(st.Equity, 'f', -1, 64),
		string(envelope), st.LastDay,
	).Scan(&out.PaperID, &out.Equity, &outEnv, &lastDay, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: paper_id %q last_day %q", ErrPaperEquityStale, st.PaperID, st.LastDay)
		}
		return nil, fmt.Errorf("save paper equity for %s: %w", st.PaperID, err)
	}
	var env paperEquityEnvelope
	if err := json.Unmarshal(outEnv, &env); err != nil {
		return nil, fmt.Errorf("save paper equity for %s: positions 信封不是合法 JSON: %w", st.PaperID, err)
	}
	out.Positions = env.Positions
	out.PeakEquity = env.PeakEquity
	out.LastGapDays = env.LastGapDays
	out.InitialEquity = env.InitialEquity
	out.LastDay = lastDay.Format("2006-01-02")
	out.UpdatedAt = updatedAt
	return &out, nil
}

// ErrPaperActivityNotFound 表示 quant.paper_equity 里一行都没有（本仓没有 paper 活动）。
var ErrPaperActivityNotFound = errors.New("storage: no paper activity recorded")

// LatestPaperActivity 读回本仓最近一次 paper 日循环推进的 (paper_id, updated_at)。
//
// 只读：再验证观测面（`POST /api/paper/revalidation-sources` 的 dormant_restart）
// 用它给「本仓看到的活动水位」一个可复核坐标。并列时按 paper_id 降序，确定性。
//
// ⚠️ 边界：本仓没有 definition → paper 的映射，这个水位是**全局**的；调用方必须在
// reason 里如实说明，不能把它当成「这个定义自己有没有活动」的直接证据。
func (s *PostgresStore) LatestPaperActivity(ctx context.Context) (string, time.Time, error) {
	const q = `
		SELECT paper_id, updated_at FROM quant.paper_equity
		ORDER BY updated_at DESC, paper_id DESC LIMIT 1
	`
	var (
		paperID   string
		updatedAt time.Time
	)
	if err := s.pool.QueryRow(ctx, q).Scan(&paperID, &updatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", time.Time{}, ErrPaperActivityNotFound
		}
		return "", time.Time{}, fmt.Errorf("get latest paper activity: %w", err)
	}
	return paperID, updatedAt.UTC(), nil
}
