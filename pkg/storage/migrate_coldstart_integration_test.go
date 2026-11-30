//go:build integration

package storage

// UI-XREPO-MIGRATION-023-COLDSTART 的验收腿：空库 + 并发迁移。
//
// 复现的是冷启动真事故：analysis / worker / dualrun 同时启动，各自跑迁移器；
// 两个事务都通过 `CREATE TABLE IF NOT EXISTS` / `CREATE TYPE` 的存在性检查，
// 同时往 `pg_type` 插入行类型，后者报
// `duplicate key value violates unique constraint "pg_type_typname_nsp_index"`。
//
// 这里用**临时空库**（CREATE DATABASE → 并发 N 个 NewPostgresStore → DROP）
// 复现同一竞态，绝不碰 `tellurion` 共享库：共享库的账本与行都不该被测试改写。

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/testenv"
)

// TestIntegration_MigrateColdStartConcurrentAppliesEachVersionOnce 并发冷启动。
func TestIntegration_MigrateColdStartConcurrentAppliesEachVersionOnce(t *testing.T) {
	baseDSN, admin := coldStartAdminPool(t)

	dbName := fmt.Sprintf("tellurion_migcold_%d", time.Now().UnixNano())
	quoted := `"` + dbName + `"`
	_, err := admin.Exec(context.Background(), `CREATE DATABASE `+quoted)
	require.NoError(t, err, "创建临时空库失败（需要 CREATEDB 权限）")
	t.Cleanup(func() {
		// FORCE：并发连接可能还没完全关闭；不碰任何既存库。
		_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+quoted+` WITH (FORCE)`)
	})

	// 注意：不能用 pgxpool.ParseConfig 改 ConnConfig.Database 再 ConnString() ——
	// ConnString() 返回的是原始 DSN，改写不会生效（本轮踩过：测试实际跑在
	// TEST_DATABASE_DSN 指向的共享库上，钩子 0 次全被「已应用」跳过）。
	tempDSN := dsnWithDatabase(t, baseDSN, dbName)

	// 与真栈冷启动同形：多个进程同时从零开始迁移。
	//
	// 光靠「同时起 goroutine」复现不了竞态：DDL 太快，第一个迁移器往往已经把
	// 023 做完，窗口一闪而过（本轮实测过——去掉锁也能绿）。所以在 023 之前加
	// 一个会合点：前两个到达的迁移器对齐后再一起进入，锁缺失必然撞车。
	var arrivals int32
	var hookCalls int32
	released := make(chan struct{})
	migrationPreLockHook = func(version int) {
		atomic.AddInt32(&hookCalls, 1)
		if version != 23 {
			return
		}
		n := atomic.AddInt32(&arrivals, 1)
		if n == 2 {
			close(released)
		}
		select {
		case <-released:
		case <-time.After(800 * time.Millisecond):
			// 有锁时第二个迁移器在 advisory lock 上排队，永远到不了这里；
			// 这个超时只用于说明「本轮没有真实的并发窗口」。
			t.Logf("v23 会合点超时：第二个迁移器被锁挡在 DDL 之前（预期行为）")
		}
	}
	t.Cleanup(func() { migrationPreLockHook = nil })

	const migrators = 8
	errs := make([]error, migrators)
	stores := make([]*PostgresStore, migrators)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < migrators; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			store, err := NewPostgresStore(ctx, tempDSN)
			if err != nil {
				errs[i] = err
				return
			}
			stores[i] = store
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil && strings.Contains(err.Error(), "pg_type_typname_nsp_index") {
			t.Fatalf("迁移器 %d 撞上 pg_type 唯一键（锁没生效）: %v", i, err)
		}
		require.NoError(t, err, "迁移器 %d 失败", i)
	}
	t.Logf("hook 总调用 %d 次，v23 到达 %d 次", hookCalls, arrivals)
	for _, store := range stores {
		if store != nil {
			store.pool.Close()
		}
	}

	// 账本必须每条迁移只有一份，且 023 只出现一次。
	verify, err := NewPostgresStoreConnected(context.Background(), tempDSN)
	require.NoError(t, err)
	defer verify.pool.Close()

	var rows, distinct, v023 int
	err = verify.pool.QueryRow(context.Background(), `
		SELECT COUNT(*), COUNT(DISTINCT version),
		       COUNT(*) FILTER (WHERE version = 23)
		FROM core_schema_migrations`).Scan(&rows, &distinct, &v023)
	require.NoError(t, err)
	require.NotZero(t, rows, "账本为空：并发迁移没有留下任何记录")
	require.Equal(t, rows, distinct, "账本出现重复版本（并发写未串行化）")
	require.Equal(t, 1, v023, "迁移 023 必须恰好一份")

	// 023 里的表真的建出来了（防止「只记账没执行」的假绿）。
	var exists bool
	err = verify.pool.QueryRow(context.Background(), `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema = 'public' AND table_name = 'stock_fundamentals'
		)`).Scan(&exists)
	require.NoError(t, err)
	require.True(t, exists, "迁移 023 的表未建出")
}

// dsnWithDatabase 把 DSN 指向另一个库（保留用户名 / 主机 / 参数）。
func dsnWithDatabase(t *testing.T, dsn, database string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	require.NoError(t, err, "TEST_DATABASE_DSN 必须是 URL 形式")
	u.Path = "/" + database
	return u.String()
}

func coldStartAdminPool(t *testing.T) (string, *pgxpool.Pool) {
	t.Helper()
	dsn := testenv.DatabaseDSN()
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN 未设置：跳过并发迁移验收（需一个可建库的 PG）")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	require.NoError(t, pool.Ping(context.Background()), "TEST_DATABASE_DSN 已设置但连不上（fail-loud）")
	t.Cleanup(pool.Close)
	return dsn, pool
}
