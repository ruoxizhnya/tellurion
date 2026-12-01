package storage

// 测试侧连接预算：`pkg/storage` 的全部 DB 用例只许从这里开池。
//
// 缺陷现场（2026-12-01 实测，干净 HEAD 复现）：
//   - `go test ./pkg/storage -count=1`（带 DSN）在 7.9s 内一片红，报
//     `SQLSTATE 53300（sorry, too many clients already）`，连 `pool.Ping` 都失败；
//   - 同一次运行采样 `pg_stat_activity` 峰值 97 条（`max_connections=100`），
//     采样查询自己有几次都连不进去 —— 说明**服务器当时就在上限**；
//   - 跑完立刻回落到 0 条 ⇒ **不是泄漏，是瞬时并发开池**。
//
// 根因两条相乘：
//  1. 生产入口给每个池设 `MinConns=5`，而 `pgxpool` 在**构造时**就同步建满
//     MinConns（不是用到才建）。77 个 DB 用例 = 385 条连接的瞬时需求；
//  2. 33 个用例带 `t.Parallel()`，Go 的默认并发上限 = `GOMAXPROCS`（本机 16），
//     于是 16 个池同时构造 = 80 条起，叠加子用例与池增长直接顶到 100。
//
// 后果不是「有个用例红」，而是**没人能跑全量真库套件**，只能挑 `-run` 定向跑 ——
// 那正是证据纪律明令不接受的形态。
//
// 两条约束换一条可重复的整包绿（**不改断言、不改跳过语义、不把 DB 用例改成无库**）：
//   - **有界池**：`MaxConns=4`、`MinConns=0`（构造时不开连接，用到才开）；
//   - **受控并发**：同时存活的测试池不超过 8 个，槽位在 `t.Cleanup` 归还。
//
// 峰值 ≈ 8×4 = 32，给同一个库上的其它进程留足余量（实测空闲时该库 6 条）。
// 测试内自己 `store.Close()` 的用例（重启模拟、关池 fail-closed）照常工作：
// `pgxpool.Pool.Close` 幂等，helper 的 cleanup 再关一次是空操作。

import (
	"context"
	"testing"

	"tellurion/pkg/testenv"
)

const (
	// storageTestPoolMaxConns 是测试池的单池连接上限（生产是 20）。
	storageTestPoolMaxConns int32 = 4
	// storageTestPoolSlots 是同时存活的测试池数量上限。
	storageTestPoolSlots = 8
)

var storageTestPoolSlotsCh = make(chan struct{}, storageTestPoolSlots)

// openStorageTestStore 打开一个**有界池**的测试 store，并按槽位限流。
//
// 调用方负责在此之前判 DSN（未设置该跳过还是该红，各用例口径不同，见
// `cooldown_test.go` 的「缺 DSN 默认红」）；这里只管资源预算。
func openStorageTestStore(t *testing.T, ctx context.Context, dsn string) *PostgresStore {
	t.Helper()

	storageTestPoolSlotsCh <- struct{}{}
	t.Cleanup(func() { <-storageTestPoolSlotsCh })

	store, err := connectPostgresStoreWithLimits(ctx, dsn, storageTestPoolMaxConns, 0)
	if err != nil {
		t.Fatalf("[testdb] %s 已设置但连不上（fail-loud：显式配置的 DSN 不通=环境坏，不静默跳过）: %v",
			testenv.DatabaseDSNEnv, err)
	}
	t.Cleanup(store.Close)
	return store
}
