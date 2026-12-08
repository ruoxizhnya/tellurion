// Package testdb 承载「把一个一次性测试库迁到 schema 就绪」这条动作的唯一实现，
// 供两条 CI / 本地入口复用（单一真相，不复制逻辑）：
//
//   - tools/ci/applymigrations —— CI 的 Test job 在跑 go test 之前显式调一次；
//   - tools/ci/testrun         —— 本地 `make test` 建临时库后调一次。
//
// 为什么需要它：core 的库侧测试统一走 NewPostgresStoreConnected（只连不迁移），
// DATA-09 的结构护栏把「迁移」限制在启动 / 部署路径
// （见 internal/repoguard/store_migration_isolation_test.go）。CI / 本地测试既没有
// 服务启动过程，又需要一个 schema 已就绪的库 —— 于是在跑 go test 之前显式迁移一次。
// 库是一次性 service（CI）或 throwaway 库（本地），绝不是共享开发库。
package testdb

import (
	"context"
	"fmt"

	"tellurion/pkg/storage"
	"tellurion/pkg/testenv"
)

// Apply 对一个**已存在**的库 dsn 应用 core 迁移与外仓表夹具，使 schema 就绪。
//
// 它不 seed 任何业务数据、不写除迁移账本以外的行；调用方负责库的生命周期
// （建库 / 删库）。合并了 applymigrations 原先的两步：
//  1. storage.NewPostgresStore —— 迁移入口（migrate() 的唯一承载者）；
//  2. testenv.EnsureMarketTableFixturesSQL —— 外仓表镜像（避免各测试包并行
//     CREATE TABLE IF NOT EXISTS 在 pg_type 上竞争，偶发把绿变红）。
func Apply(ctx context.Context, dsn string) error {
	store, err := storage.NewPostgresStore(ctx, dsn)
	if err != nil {
		return fmt.Errorf("迁移失败: %w", err)
	}
	defer store.Close()

	if err := testenv.EnsureMarketTableFixturesSQL(ctx, store.DB()); err != nil {
		return fmt.Errorf("外仓表夹具失败: %w", err)
	}
	return nil
}
