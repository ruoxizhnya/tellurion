package decision

// V-01.P2（E-V01-2）：决策账本端口 + 内存实现。
//
// 账本是**只追加**的：没有 Update / Delete，重复 id 是冲突而不是覆盖。
// 这不是实现细节，而是「订单为什么下」这条证据链的前提——一条已执行订单
// 的决策依据如果能被后来的写入改掉，账本就只是另一张可编辑的表。
//
// 端口（`Ledger`）与实现分开：无 DB 的用例用 `MemoryLedger`（语义与
// Postgres 实现一致），生产落地见 pkg/storage/decision_ledger.go。

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// ErrLedgerDuplicate 表示同一 decision_id 已入账（账本只追加，不覆盖）。
var ErrLedgerDuplicate = errors.New("decision: 决策账本只追加，该 decision_id 已存在")

// Ledger 是决策账本的写入/读取端口。
//
// 刻意只有两个方法：多一个 Update 就等于给历史开了一个改写口。
type Ledger interface {
	// Append 追加一条记录；id 已存在返回 ErrLedgerDuplicate。
	Append(ctx context.Context, rec DecisionRecord) error
	// Get 读回一条记录；不存在返回 (零值, false, nil)。
	Get(ctx context.Context, decisionID string) (DecisionRecord, bool, error)
}

// MemoryLedger 是 Ledger 的内存实现（无 DB 环境下的等价语义）。
type MemoryLedger struct {
	mu      sync.RWMutex
	records map[string]DecisionRecord
	order   []string
}

var _ Ledger = (*MemoryLedger)(nil)

// NewMemoryLedger 返回空账本。
func NewMemoryLedger() *MemoryLedger {
	return &MemoryLedger{records: make(map[string]DecisionRecord)}
}

// Append 追加一条记录。非法记录、重复 id 都拒绝，且不留下半条。
func (l *MemoryLedger) Append(_ context.Context, rec DecisionRecord) error {
	if err := rec.Validate(); err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.records[rec.ID]; exists {
		return fmt.Errorf("%w: %q", ErrLedgerDuplicate, rec.ID)
	}
	l.records[rec.ID] = rec.Clone()
	l.order = append(l.order, rec.ID)
	return nil
}

// Get 读回记录副本；不存在返回 (零值, false, nil)。
func (l *MemoryLedger) Get(_ context.Context, decisionID string) (DecisionRecord, bool, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	rec, ok := l.records[decisionID]
	if !ok {
		return DecisionRecord{}, false, nil
	}
	return rec.Clone(), true, nil
}

// IDs 按追加顺序返回全部 decision_id（审计回放用）。
func (l *MemoryLedger) IDs() []string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]string, len(l.order))
	copy(out, l.order)
	return out
}
