// Command applymigrations 为 CI 的 Test job 准备一个「已迁移」的测试库。
//
// 为什么要一个独立入口：core 的库侧测试统一走 NewPostgresStoreConnected
// （只连不迁移），DATA-09 的结构护栏把「迁移」这个动作限制在启动/部署路径
// （见 internal/repoguard/store_migration_isolation_test.go）。CI 的 Test job
// 既没有服务启动过程，又需要一个 schema 已就绪的库 —— 于是在跑 go test 之前
// 由本命令显式调用一次迁移入口。这样库侧用例真正执行，而不是长期 skip 假绿。
//
// 它不 seed 任何业务数据、不写除迁移账本以外的行；库是 CI 的一次性 service
// （或本地显式指定的 throwaway 库），绝不是共享开发库。
//
// 迁移本体（迁移入口 + 外仓表夹具）在 tools/ci/testdb.Apply，本命令只负责
// 解析环境变量与退出码；testrun 复用同一函数，保证两处口径一致。
//
// 用法：
//
//	TEST_DATABASE_DSN=postgres://postgres:postgres@127.0.0.1:5432/tellurion?sslmode=disable \
//	  go run ./tools/ci/applymigrations
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"tellurion/pkg/testenv"
	"tellurion/tools/ci/testdb"
)

func main() {
	dsn := os.Getenv(testenv.DatabaseDSNEnv)
	if dsn == "" {
		fmt.Fprintf(os.Stderr, "applymigrations: %s 未设置（本命令只给 CI / 一次性测试库用）\n", testenv.DatabaseDSNEnv)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := testdb.Apply(ctx, dsn); err != nil {
		fmt.Fprintf(os.Stderr, "applymigrations: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("applymigrations: core 迁移与外仓表夹具已应用（schema 就绪）")
}
