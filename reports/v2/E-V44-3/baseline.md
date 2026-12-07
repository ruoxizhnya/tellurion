# E-V44-3 / M1 · 全仓基线两张清单（2026-12-07）

- 仓库：`tellurion`（core），`HEAD = fa6c488`，工作树干净（本次改动前）；`go1.26.11 windows/amd64`
- 库：专用库 `tellurion_ev443_test`（新建 + `tools/ci/applymigrations` 迁移）；**未读写活栈库 `tellurion`**
- 命令（两次仅差 `TEST_DATABASE_DSN` 一个变量）：

```bash
env -u HTTP_PROXY -u HTTPS_PROXY -u http_proxy -u https_proxy go test ./... -count=1 -p 1
env -u HTTP_PROXY -u HTTPS_PROXY -u http_proxy -u https_proxy \
  TEST_DATABASE_DSN="postgres://postgres:postgres@127.0.0.1:5432/tellurion_ev443_test?sslmode=disable" \
  go test ./... -count=1 -p 1
```

包总数 **87**（82 有测试 + 5 `no test files`），两次一致。

## 1. 不带 `TEST_DATABASE_DSN`：79 ok / 3 FAIL / 5 no test files，`EXIT=1`

失败的包 **3 个**，失败用例 **7 条**：

| # | 包 | 用例 | 断言/打印位置 | 判定 |
|---|---|---|---|---|
| 1 | `tellurion/cmd/analysis/wiring` | `TestBreakerTakeoverStoreTripRoundTrip` | `breaker_observer_test.go:118` | **DSN 缺失所致** |
| 2 | `tellurion/pkg/backtest` | `TestBreakerObserverDailyLossTripsAndPersists` | `breaker_observer_db_test.go:256` | **DSN 缺失所致** |
| 3 | `tellurion/pkg/backtest` | `TestBreakerObserverDrawdownTripsAndPersists` | `breaker_observer_db_test.go:306` | **DSN 缺失所致** |
| 4 | `tellurion/pkg/backtest` | `TestBreakerObserverUnregisteredThresholdNeverTrips` | `breaker_observer_db_test.go:338` | **DSN 缺失所致** |
| 5 | `tellurion/pkg/backtest` | `TestRunProvenance_CooldownIdentityRoundTrip` | `provenance_db_test.go:68` | **DSN 缺失所致** |
| 6 | `tellurion/pkg/backtest` | `TestTurnoverRecorderPersistsFillsToLedger` | `turnover_recorder_db_test.go:74` | **DSN 缺失所致** |
| 7 | `tellurion/pkg/storage` | `TestCooldownPersistenceSemantics` | `cooldown_test.go:74` | **DSN 缺失所致** |

**逐条判定依据（打开测试看过，不是按名字猜）**：这 7 条的失败文本全部是同一形态 ——
`[testdb] 本套件未验证任何数据库语义：TEST_DATABASE_DSN 未设置。…跳过等于没验。无库环境请显式设 SKIP_DB_TESTS=1`
（`t.Fatalf`，见 `pkg/backtest/provenance_db_test.go:44-52`）。即这是本仓**故意**的「缺 DSN 默认红」纪律：
显式配置的 DSN 不通/未配置 = 环境坏，不许静默 `t.Skip` 伪绿；只有显式 `SKIP_DB_TESTS=1` 才打印「未验证」横幅并跳过。
**所以：这 7 条红是环境缺 DSN，不是代码 bug；也不得写成「代码有 bug」。**

同一轮里被**登记并跳过**的 DB 用例（`testenv` 汇总行，属"Well-known skip"，不是 fail）：

| 包 | 跳过数 | 汇总行 |
|---|---|---|
| `tellurion/pkg/storage` | **77** | `[testdb] TEST_DATABASE_DSN 未设置：本测试二进制 77 个 DB 用例被跳过` |
| `tellurion/pkg/backtest` | **2** | `[testdb] TEST_DATABASE_DSN 未设置：本测试二进制 2 个 DB 用例被跳过` |

即「`ok` 的包里也可能一个 DB 用例都没真跑」—— 这正是本仓要打印汇总行的原因，本报告不把这种 `ok` 当「验过」。

## 2. 带 `TEST_DATABASE_DSN`（专用库）：82 ok / 0 FAIL / 5 no test files，`EXIT=0`

上述 7 条**全部转绿**（未被跳过，真跑）：

```
--- PASS: TestBreakerTakeoverStoreTripRoundTrip
--- PASS: TestBreakerObserverDailyLossTripsAndPersists
--- PASS: TestBreakerObserverDrawdownTripsAndPersists
--- PASS: TestBreakerObserverUnregisteredThresholdNeverTrips
--- PASS: TestRunProvenance_CooldownIdentityRoundTrip   (0.27s)
--- PASS: TestTurnoverRecorderPersistsFillsToLedger     (0.08s)
--- PASS: TestCooldownPersistenceSemantics
```

**但这不是「全部通过」**：`-v` 下仍有 **13 条 `--- SKIP`**，逐条如下（全是 opt-in 外部栈，与本任务的 DSN 无关）：

| # | 包 | 跳过用例 | 跳过原因（源码条件） |
|---|---|---|---|
| 1 | `tellurion/cmd/analysis` | `TestBacktestPost_D7MarketEndToEnd` | `nautilus.URLEnvVar`（NT sidecar URL）未设 |
| 2 | `tellurion/cmd/analysis` | `TestBacktestPost_NautilusKernelEndToEnd` | 同上：NT sidecar 未启动 |
| 3 | `tellurion/cmd/analysis/wiring` | `TestStrategyAssetGate_LiveAssetService` | `ASSET_SERVICE_URL` 为空 |
| 4 | `tellurion/e2e/v2` | `TestManualOrderChain_RealStack` | 「未验证：真实栈不可达」 |
| 5 | `tellurion/e2e/v2` | `TestKernelSidecarHelper` | 只由 `startSidecar` 以子进程启动（`sidecarEnv != "1"`） |
| 6 | `tellurion/e2e/v2` | `TestExecutionAutonomy` | 占位：需 `pkg/trading` 的 `risk_cache` 与离线策略快照 |
| 7 | `tellurion/internal/orchestrationworker` | `TestWireWithRealOrchestrationProcess` | `ORCHESTRATION_TEST_DSN` 未设 |
| 8 | `tellurion/internal/orchestrationworker` | `TestWireWalkForwardWithRealOrchestrationProcess` | `ORCHESTRATION_TEST_DSN` 未设 |
| 9 | `tellurion/internal/orchestrationworker` | `TestWireControlPlaneWithRealOrchestrationProcess` | `ORCHESTRATION_TEST_DSN` 未设 |
| 10 | `tellurion/internal/repoguard` | `TestQT71_ServiceCredentialsAreSecretRefs` | k8s 清单已随 `CORE-K8S-EXIT` 退役（只读归档） |
| 11 | `tellurion/pkg/backtest` | `TestGenerateFixtures` | `DATA_SERVICE_TEST=1` 才跑 |
| 12 | `tellurion/pkg/backtest/nautilus` | `TestRunObserver_LiveSidecarSmoke` | `NT_SIDECAR_URL` 未设 |
| 13 | `tellurion/pkg/brokerhttp` | `TestTraderAgainstRealBrokerProcess` | `BROKER_PARITY_URL` 未设（opt-in） |

## 3. 结论口径（三句话，别混用）

1. **不带 DSN 的 3 包 7 条红 = 环境缺 DSN**，不是代码缺陷；
2. **带 DSN 转绿 = 那 82 个包里的用例真跑了并通过**，但**不是全仓全绿**：13 条 opt-in 外部栈用例仍 `SKIP`，一律不计入通过；
3. 本仓结构门（`go build ./...`、`go vet ./...`、`gofmt -l .` 空）三次均 exit 0。**`-race` 更正（2026-12-07 复查）**：本机**有** gcc（WinGet WinLibs mingw-w64 16.2.0，仅不在 PATH，且 `CGO_ENABLED` 默认 0），显式 `CGO_ENABLED=1 CC=gcc` 后 `pkg/backtest` 身份 6 条与 core M1 相关包 `-race` 均 ok；全仓 `-race` 仍交 CI（未跑的部分不声称）。
