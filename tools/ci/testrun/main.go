// Command testrun 是本地 `make test` 的唯一实现：一条命令 = 一次性测试库 + 迁移 +
// 全量测试（含 DB 腿）+ 覆盖率门 + 清理。
//
// 为什么要有它（TP-G0-02 的根因）：`make test` 过去不建库、不注入 TEST_DATABASE_DSN，
// 而套件里有 7 条「无 DSN 即 fail」的库用例；CI 则有 service PG + applymigrations +
// DSN（.github/workflows/ci.yml）。两边口径分叉，本机 `make test` 恒红。本命令把
// 「建库 / 迁移 / DSN / 测试 / 覆盖率 / 清理」收成一个跨平台入口（Windows 无 make
// 也能 `go run ./tools/ci/testrun`），与 CI 的 Test job 同一份口径。
//
// 与 CI 的关系：不改 CI workflow。CI 的一次性 service 库仍走它自己的
// applymigrations + go test 两步（与本命令等价），不强行统一。
//
// 用法：
//
//	go run ./tools/ci/testrun        # 或 make test
//	TEST_DB_ADMIN_DSN=postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable \
//	TEST_DB_ADMIN_PASSWORD=secret go run ./tools/ci/testrun
package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"tellurion/pkg/testenv"
	"tellurion/tools/ci/testdb"
)

const (
	// adminDSNEnv 指向一台可建库的管理连接（默认连到 postgres 库）。
	adminDSNEnv = "TEST_DB_ADMIN_DSN"
	// adminPasswordEnv 可选：覆盖管理连接里的口令，免得把口令写进 DSN 明文。
	adminPasswordEnv = "TEST_DB_ADMIN_PASSWORD"
	// defaultAdminDSN 是本机默认（本机 127.0.0.1:5432 的 postgres 库）。
	defaultAdminDSN = "postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable"

	// dbNamePrefix 是临时库名硬前缀：**fail-closed 护栏**，防止把 CREATE /
	// DROP DATABASE 打到一个不该动的库上。生成时本就带这个前缀，这里再断言一次
	// 是为了让「有人改了命名规则」当场拒绝启动，而不是悄悄 DROP 生产库。
	dbNamePrefix = "tellurion_test_"

	// 覆盖率阈值。CORE-COVERAGE-FLOOR：改这三个数字必须同批更新
	// .github/workflows/ci.yml、Makefile、AGENTS.md §8、internal/repoguard/coverage_floor_test.go。
	coverageTotalMin       = "67"
	coveragePkgBacktestMin = "tellurion/pkg/backtest=77"
	coverageProfileRelPath = "coverage.out"
)

func main() {
	os.Exit(run())
}

func run() int {
	adminDSN, err := resolveAdminDSN()
	if err != nil {
		fmt.Fprintf(os.Stderr, "testrun: %v\n", err)
		return 1
	}

	dbName := dbNamePrefix + time.Now().UTC().Format("20060102T150405")
	// fail-closed：库名前缀必须成立，否则拒绝建 / 删任何库。
	if !strings.HasPrefix(dbName, dbNamePrefix) {
		fmt.Fprintf(os.Stderr, "testrun: 生成的库名 %q 不带前缀 %q，拒绝执行（防误删）\n", dbName, dbNamePrefix)
		return 1
	}

	testDSN, err := withDatabase(adminDSN, dbName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "testrun: 组装测试库 DSN 失败: %v\n", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	admin, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		// 只打印主机名与库名，绝不打印带口令的 DSN。
		fmt.Fprintf(os.Stderr, "testrun: 连不上管理库（%s）：%v\n"+
			"  提示：设 %s 指向一台可建库的 PG，或设 %s 覆盖口令。\n",
			safeHost(adminDSN), err, adminDSNEnv, adminPasswordEnv)
		return 1
	}
	defer admin.Close(context.Background())

	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{dbName}.Sanitize()); err != nil {
		fmt.Fprintf(os.Stderr, "testrun: 建临时库 %s 失败: %v\n", dbName, err)
		return 1
	}
	fmt.Printf("testrun: 已建临时库 %s（结束会 DROP）\n", dbName)

	// 无论后续成败都要删库；drop 失败只告警，不改退出码（幂等清理）。
	dropDB := func() {
		dctx, dcancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer dcancel()
		if _, err := admin.Exec(dctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{dbName}.Sanitize()+" WITH (FORCE)"); err != nil {
			fmt.Fprintf(os.Stderr, "testrun: 警告 —— 清理临时库 %s 失败（可手工 DROP）：%v\n", dbName, err)
			return
		}
		fmt.Printf("testrun: 已 DROP 临时库 %s\n", dbName)
	}

	// 迁移（与 applymigrations 同一个函数，单一真相）。
	if err := testdb.Apply(ctx, testDSN); err != nil {
		fmt.Fprintf(os.Stderr, "testrun: 迁移临时库失败: %v\n", err)
		dropDB()
		return 1
	}
	fmt.Println("testrun: 迁移与外仓表夹具已应用（schema 就绪）")

	// 跑全量测试（与 Makefile / CI 同一条命令）。
	if code := runGoTest(testDSN); code != 0 {
		// Go 的 -coverprofile 只在**全部测试通过后**才写盘；测试红时 profile 不存在。
		fmt.Fprintln(os.Stderr,
			"testrun: 测试红 ⇒ 覆盖率门未执行（Go 仅在全绿后写 coverage profile）。"+
				"先修用例，再重跑。")
		dropDB()
		return code
	}

	// 覆盖率门（测试已绿、profile 已落盘）。
	if code := runCoverageGate(); code != 0 {
		dropDB()
		return code
	}

	dropDB()
	fmt.Println("testrun: ✅ 全量测试与覆盖率门通过")
	return 0
}

// resolveAdminDSN 取管理 DSN，并按 TEST_DB_ADMIN_PASSWORD 覆盖口令（若设了）。
// 返回的 DSN 可能含口令，调用方只应把它交给 pgx，不要打印。
func resolveAdminDSN() (string, error) {
	raw := os.Getenv(adminDSNEnv)
	if raw == "" {
		raw = defaultAdminDSN
	}
	if pw := os.Getenv(adminPasswordEnv); pw != "" {
		u, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("解析 %s 失败: %w", adminDSNEnv, err)
		}
		user := ""
		if u.User != nil {
			user = u.User.Username()
		}
		u.User = url.UserPassword(user, pw)
		return u.String(), nil
	}
	return raw, nil
}

// withDatabase 把 dsn 里的库名换成 dbName，其余（主机 / 口令 / 查询参数）不变。
func withDatabase(dsn, dbName string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	u.Path = "/" + dbName
	return u.String(), nil
}

// safeHost 抽掉口令后只留 host 段，用于报错文案。
func safeHost(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil {
		return "（无法解析的 DSN）"
	}
	return u.Host
}

// runGoTest 执行与 Makefile / CI 同一条 go test 命令，返回其退出码。
func runGoTest(testDSN string) int {
	sha := gitHead()

	args := []string{
		"test", "./...",
		"-count=1",
		"-race",
		"-coverprofile=" + coverageProfileRelPath,
		// 注入真实 commit 作 engine_version（与 ci.yml 同一份口径，见 CORE-V2-P1A-REPLAY-BITWISE）。
		"-ldflags=-X tellurion/pkg/backtest.versionOverride=" + sha,
	}
	cmd := exec.Command("go", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// 去掉可能残留的 TEST_DATABASE_DSN，再注入本次临时库，避免重复变量歧义。
	cmd.Env = append(stripEnvKey(os.Environ(), testenv.DatabaseDSNEnv),
		testenv.DatabaseDSNEnv+"="+testDSN)

	fmt.Printf("testrun: go test ./... -count=1 -race（注入 %s → 临时库，versionOverride=%s）\n",
		testenv.DatabaseDSNEnv, sha)
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "testrun: 启动 go test 失败: %v\n", err)
		return 1
	}
	return 0
}

// runCoverageGate 执行覆盖率门，返回其退出码。
func runCoverageGate() int {
	cmd := exec.Command("go", "run", "./tools/coveragegate",
		"-profile="+coverageProfileRelPath,
		"-total-min="+coverageTotalMin,
		"-pkg-min="+coveragePkgBacktestMin,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()

	fmt.Println("testrun: 覆盖率门（total ≥ " + coverageTotalMin + "%，" + coveragePkgBacktestMin + "）")
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "testrun: 启动 coveragegate 失败: %v\n", err)
		return 1
	}
	return 0
}

// gitHead 返回完整 HEAD SHA；取不到时退回 devel（与 Makefile 的兜底一致）。
func gitHead() string {
	out, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "devel"
	}
	sha := strings.TrimSpace(string(out))
	if sha == "" {
		return "devel"
	}
	return sha
}

// stripEnvKey 从 env（形如 KEY=VALUE 的切片）里删掉指定 key 的所有条目。
func stripEnvKey(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		out = append(out, kv)
	}
	return out
}
