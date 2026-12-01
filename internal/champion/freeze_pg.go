package champion

// I-V44.P6 / E-V44-3 的持久腿：`FreezeStore` 的库实现（事件日志 + 哈希链）。
//
// 为什么需要它：内存替身一旦被误接线，重启即自然解冻 —— 而那种缺陷只在生产
// 重启时暴露。冻结状态必须落库、按同一份日志重建，并且**改写可检出**：
//
//   - 表只追加（UPDATE / DELETE / TRUNCATE 由触发器拒绝），冻结与解冻都是新行；
//   - 每行带 `seq` 与 `prev_hash`，`row_hash` 覆盖该行全部字段（哈希链）；
//   - 读时逐行重算：seq 不连续、prev_hash 对不上、row_hash 被改写 —— 一律
//     报 `ErrFreezeChainBroken`，`V1Freeze.State` 据此回答「状态不可判定」，
//     绝不回退成「未冻结」，也绝不「按最后一行算」；
//   - 无审计解冻 / 解冻先于冻结由 `replayFreezeEvents` 拒绝（与内存路径同一套）；
//   - 读面不缓存：每次 State 都从库重放。
//
// 并发：追加事务里先取 `pg_advisory_xact_lock`，再读链头、计算、插入。锁粒度是
// 整张日志（冻结/解冻是低频治理动作），换来的是链条永远线性、不会分叉。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"tellurion/pkg/storage"
)

// freezeLogTable 是冻结事件日志的库内坐标（champion schema，独立于因子账本）。
const freezeLogTable = "champion.v1_freeze_log"

// freezeGenesisHash 是链条起点的 prev_hash（首行指向它）。
const freezeGenesisHash = "sha256:" + "0000000000000000000000000000000000000000000000000000000000000000"

// freezeChainLockKey 是追加时使用的 advisory lock key（整张日志一把锁）。
const freezeChainLockKey int64 = 2026120101

// ErrFreezeChainBroken 表示日志哈希链断裂（行被改写、删除或插入位置不对）。
//
// 它与 `ErrFreezeInvalid` 分开：前者是「存储被动过」，后者是「日志内容本身
// 不符合状态机」。两者都让状态不可判定，但排查方向完全不同。
var ErrFreezeChainBroken = errors.New("champion: 冻结日志哈希链断裂（行被改写或删除）")

// FreezeLogSchemaDDL 是 Migration 074 的 DDL 别名：权威文本在 pkg/storage
// 并随 migrate() 一起执行（SPEC-R-01），本包只引用，不自建第二份可执行真相。
var FreezeLogSchemaDDL = storage.ChampionFreezeLogSchemaDDL

// EnsureFreezeLogSchema 执行权威 DDL（幂等，可重放）。
func EnsureFreezeLogSchema(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("%w: 缺少连接池", ErrFreezeStoreMissing)
	}
	for _, statement := range FreezeLogSchemaDDL {
		if _, err := pool.Exec(ctx, statement); err != nil {
			return fmt.Errorf("champion: 冻结日志建表失败: %w", err)
		}
	}
	return nil
}

// PGFreezeStore 是 `FreezeStore` 的 PostgreSQL 实现。
type PGFreezeStore struct {
	pool *pgxpool.Pool
}

// NewPGFreezeStore 构造库实现；连接池必填。
func NewPGFreezeStore(pool *pgxpool.Pool) (*PGFreezeStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: 冻结日志必须有库连接", ErrFreezeStoreMissing)
	}
	return &PGFreezeStore{pool: pool}, nil
}

// Append 追加一条事件（事务内取链头 → 计算 prev/row hash → 插入）。
//
// 事务级 advisory lock 保证「读链头 + 插入」原子：两个并发冻结不会写出两条
// seq 相同或 prev 分叉的行。
func (s *PGFreezeStore) Append(ctx context.Context, event FreezeEvent) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("champion: 冻结日志追加失败（开启事务）: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, freezeChainLockKey); err != nil {
		return fmt.Errorf("champion: 冻结日志追加失败（取锁）: %w", err)
	}

	var headSeq int64
	var headHash string
	err = tx.QueryRow(ctx, `SELECT seq, row_hash FROM `+freezeLogTable+` ORDER BY seq DESC LIMIT 1`).
		Scan(&headSeq, &headHash)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		headSeq, headHash = 0, freezeGenesisHash
	case err != nil:
		return fmt.Errorf("champion: 冻结日志追加失败（读链头）: %w", err)
	}

	seq := headSeq + 1
	rowHash := freezeRowDigest(seq, headHash, event)
	const insert = `INSERT INTO ` + freezeLogTable + `
		(seq, kind, strategy_id, identity_hash, actor, reason, reference, at, prev_hash, row_hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`
	if _, err := tx.Exec(ctx, insert,
		seq, string(event.Kind), event.StrategyID, event.IdentityHash,
		event.Actor, event.Reason, event.Reference, event.At.UTC(), headHash, rowHash); err != nil {
		return fmt.Errorf("champion: 冻结日志追加失败（插入第 %d 行）: %w", seq, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("champion: 冻结日志追加失败（提交）: %w", err)
	}
	return nil
}

// Events 读全量事件并**逐行重算哈希链**。
//
// 任何不自洽都返回错误而不是「尽量读」：链断说明存储被动过，此时任何
// 结论（包括「未冻结」）都不可信。
func (s *PGFreezeStore) Events(ctx context.Context) ([]FreezeEvent, error) {
	const query = `SELECT seq, kind, strategy_id, identity_hash, actor, reason, reference, at, prev_hash, row_hash
		FROM ` + freezeLogTable + ` ORDER BY seq ASC`
	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("champion: 读取冻结日志失败: %w", err)
	}
	defer rows.Close()

	var events []FreezeEvent
	expectedSeq := int64(1)
	expectedPrev := freezeGenesisHash
	for rows.Next() {
		var (
			seq                            int64
			kind, strategyID, identityHash string
			actor, reason, reference       string
			at                             time.Time
			prevHash, rowHash              string
		)
		if err := rows.Scan(&seq, &kind, &strategyID, &identityHash, &actor, &reason, &reference,
			&at, &prevHash, &rowHash); err != nil {
			return nil, fmt.Errorf("champion: 读取冻结日志失败（第 %d 行）: %w", expectedSeq, err)
		}
		if seq != expectedSeq {
			return nil, fmt.Errorf("%w: 第 %d 行 seq=%d（序号必须从 1 连续递增）",
				ErrFreezeChainBroken, expectedSeq, seq)
		}
		if prevHash != expectedPrev {
			return nil, fmt.Errorf("%w: 第 %d 行 prev_hash 与上一行 row_hash 不一致",
				ErrFreezeChainBroken, seq)
		}
		event := FreezeEvent{
			Kind:         FreezeEventKind(kind),
			StrategyID:   strategyID,
			IdentityHash: identityHash,
			Actor:        actor,
			Reason:       reason,
			Reference:    reference,
			At:           at.UTC(),
		}
		if recomputed := freezeRowDigest(seq, prevHash, event); recomputed != rowHash {
			return nil, fmt.Errorf("%w: 第 %d 行 row_hash 与内容重算不一致（期望 %s，实得 %s）",
				ErrFreezeChainBroken, seq, recomputed, rowHash)
		}
		events = append(events, event)
		expectedPrev = rowHash
		expectedSeq++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("champion: 读取冻结日志失败（遍历）: %w", err)
	}
	return events, nil
}

// freezeRowDigest 计算一行的事件哈希（sha256，覆盖 seq + prev + 全部字段）。
//
// 规范编码用换行分隔、时刻统一 UTC RFC3339Nano：库回读的时区表示可能不同，
// 但同一瞬间的编码必须逐字节一致，否则「没被改过」也会被判成断链。
func freezeRowDigest(seq int64, prevHash string, event FreezeEvent) string {
	payload := fmt.Sprintf("%d\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s",
		seq,
		prevHash,
		string(event.Kind),
		event.StrategyID,
		event.IdentityHash,
		event.Actor,
		event.Reason,
		event.Reference,
		event.At.UTC().Format(time.RFC3339Nano),
	)
	sum := sha256.Sum256([]byte(payload))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// 编译期断言：库实现满足冻结日志的读写面。
var _ FreezeStore = (*PGFreezeStore)(nil)
