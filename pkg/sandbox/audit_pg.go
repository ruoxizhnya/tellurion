package sandbox

// I-V30.P6 的持久腿：`AuditSink` 的库实现（沙箱 PIT 越权审计落库）。
//
// 为什么必须落库：越权拒绝的价值全在「事后能查到」。审计只活在内存里，重启
// 即丢——等于「拒了但没留痕」，按本轮口径那就是没拒。所以：
//
//   - 四要素（caller / context_id / source / as_of）与 path / rejected_at
//     缺一即拒绝写入，**不补默认值**（补默认值等于把「不知道谁做的」写成
//     「某个人做的」，比没有更糟）。Go 侧校验 + 库级 CHECK 各做一次。
//   - 表只追加：UPDATE / DELETE / TRUNCATE 由触发器拒绝（与 v1_freeze_log 同款），
//     审计不是可变状态，纠正只能靠再追加一条。
//   - 写入失败必须上抛：`Frame.recordAudit` 会把它记进帧失败状态，
//     `Frame.Close()` 据此返回错误。这一层不做任何「尽力而为」的吞错。
//
// 读面只提供按上下文读回（`ReadByContext`）：审计的消费方（复盘/告警）按一次
// 回放的 context_id 取该次全部越权尝试，不需要全表扫描接口。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"tellurion/pkg/storage"
)

// pitAuditTable 是越权审计表的库内坐标（sandbox schema，与因子账本分开）。
const pitAuditTable = "sandbox.pit_audit_log"

// PITAuditLogDDL 是 Migration 075 的 DDL 别名：权威文本在 pkg/storage
// 并随 migrate() 一起执行（SPEC-R-01），本包只引用，不自建第二份可执行真相。
var PITAuditLogDDL = storage.SandboxPITAuditLogSchemaDDL

// pitAuditSchemaLockKey 是建表 DDL 的事务级 advisory lock 键（'PITA'）。
//
// 为什么需要：`go test ./...` 并行跑包，`pkg/backtest` 与 `pkg/sandbox/wasm`
// 都会在真库上调用本函数；两条 `CREATE TABLE IF NOT EXISTS` / `CREATE TRIGGER`
// 并发执行会撞 PostgreSQL 的 `tuple concurrently updated (SQLSTATE XX000)`
// （2026-12-01 全量跑实测到）。DDL 是幂等的，串行化即可，不改任何判据语义。
const pitAuditSchemaLockKey int64 = 0x50495441

// EnsurePITAuditLogSchema 执行权威 DDL（幂等，可重放）。
//
// 并发安全：整批 DDL 在一个事务里执行，并先取事务级 advisory lock ——
// 锁随 COMMIT/ROLLBACK 自动释放，不需要额外的解锁路径。
func EnsurePITAuditLogSchema(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("sandbox: 缺少连接池")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("sandbox: 越权审计建表失败（开事务）: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, pitAuditSchemaLockKey); err != nil {
		return fmt.Errorf("sandbox: 越权审计建表失败（取 DDL 锁）: %w", err)
	}
	for _, statement := range PITAuditLogDDL {
		if _, err := tx.Exec(ctx, statement); err != nil {
			return fmt.Errorf("sandbox: 越权审计建表失败: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("sandbox: 越权审计建表失败（提交）: %w", err)
	}
	return nil
}

// PGAuditSink 是 `AuditSink` 的 PostgreSQL 实现。
type PGAuditSink struct {
	pool *pgxpool.Pool
}

// NewPGAuditSink 构造库实现；连接池必填。
func NewPGAuditSink(pool *pgxpool.Pool) (*PGAuditSink, error) {
	if pool == nil {
		return nil, fmt.Errorf("sandbox: 越权审计必须有库连接")
	}
	return &PGAuditSink{pool: pool}, nil
}

// Append 写入一条越权审计。
//
// 缺任何要素都直接拒绝（`ErrAuditIncomplete`），**不补默认值**：补默认值会把
// 「不知道调用方是谁」写成一条看似完整的记录，事后无法与真实归因区分。
func (s *PGAuditSink) Append(ctx context.Context, record AuditRecord) error {
	if err := record.Validate(); err != nil {
		return err
	}
	if record.RejectedAt.IsZero() {
		return fmt.Errorf("%w: 缺少 rejected_at（没有拒绝时刻的审计无法排序）", ErrAuditIncomplete)
	}
	const insert = `INSERT INTO ` + pitAuditTable + `
		(caller, context_id, source, as_of, path, detail, rejected_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`
	if _, err := s.pool.Exec(ctx, insert,
		strings.TrimSpace(record.Caller),
		strings.TrimSpace(record.ContextID),
		strings.TrimSpace(record.Source),
		record.AsOf.UTC(),
		strings.TrimSpace(record.Path),
		record.Detail,
		record.RejectedAt.UTC()); err != nil {
		return fmt.Errorf("sandbox: 越权审计写入失败: %w", err)
	}
	return nil
}

// ReadByContext 读回某次回放（context_id）的全部越权审计，按拒绝时刻排序。
func (s *PGAuditSink) ReadByContext(ctx context.Context, contextID string) ([]AuditRecord, error) {
	trimmed := strings.TrimSpace(contextID)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: 缺少 context_id", ErrAuditIncomplete)
	}
	const query = `SELECT caller, context_id, source, as_of, path, detail, rejected_at
		FROM ` + pitAuditTable + ` WHERE context_id = $1 ORDER BY rejected_at ASC, id ASC`
	rows, err := s.pool.Query(ctx, query, trimmed)
	if err != nil {
		return nil, fmt.Errorf("sandbox: 读取越权审计失败: %w", err)
	}
	defer rows.Close()

	var records []AuditRecord
	for rows.Next() {
		var (
			record AuditRecord
			asOf   time.Time
		)
		if err := rows.Scan(&record.Caller, &record.ContextID, &record.Source, &asOf,
			&record.Path, &record.Detail, &record.RejectedAt); err != nil {
			return nil, fmt.Errorf("sandbox: 读取越权审计失败（扫描）: %w", err)
		}
		record.AsOf = asOf.UTC()
		record.RejectedAt = record.RejectedAt.UTC()
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sandbox: 读取越权审计失败（遍历）: %w", err)
	}
	return records, nil
}

// 编译期断言：库实现满足审计落地面。
var _ AuditSink = (*PGAuditSink)(nil)
