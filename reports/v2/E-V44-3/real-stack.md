# E-V44-3 · 策略代码身份：可核证据（单元判据 + 真实 PG 落库，2026-12-07）

- 仓库坐标：`tellurion`（core），核对时 `HEAD = fa6c488fc10bfb12dd33c01a8cde344deeff5291`，工作树干净
- 被测代码：`pkg/backtest/strategy_source_identity.go`，commit **`ad2fc53`**（2026-12-01，`fix(provenance): 内置策略补上可核的代码身份，version_hash 不再恒空`）
- 库：本机 PG **16.15**（`127.0.0.1:5432`）；专用库 **`tellurion_ev443_test`**（本次新建，`go run ./tools/ci/applymigrations` 迁移；**全程未读写活栈库 `tellurion`**）
- 工具链：`go1.26.11 windows/amd64`；`gofmt -l .` 空、`go build ./...` / `go vet ./...` 均 exit 0
- 判据汇总：§3 六条测试全 PASS；§4 库层探针捕获 6 行非空 `version_hash`，且与契约编码器**逐字复算相等**

## 1. 结论先说

**结论：有解 —— 就「策略代码身份从哪来」这一环。内置策略的 `version_hash` 不再恒空，来源可核、可复算、可幂等；但「真栈那 749 行历史 `version_hash` 已经是空」是历史事实，本报告不修复它，也不回填它。**

这次升级的是**证据**，不是结论口径：

- 之前只有「代码在 main」（`ad2fc53` + 6 条测试）；今天补上「跑过、逐条 PASS、并且真的落进 PG 之后仍非空且可复算」；
- **不代表**真栈历史行被修复，**不代表**线上 HTTP 栈已产出非空 `version_hash`（本次 HTTP 真栈不可用，见 §6）。

## 2. 两条来源路径与各自的可核方式

`compiledStrategySource()`（`pkg/backtest/strategy_source_identity.go:107`）按可核强度取**第一个可用**来源；两者都拿不到 ⇒ `ErrStrategyCodeIdentityUnavailable`，`buildRunProvenance` 直接失败（`pkg/backtest/provenance.go:472`），**不写空值**。

| # | 来源标签 | 何时采用 | 可核方式 | 本次是否实证 |
|---|---|---|---|---|
| 1 | `git:<commit>` | 构建期 `-X tellurion/pkg/backtest.versionOverride=<sha>`，或 Go 构建信息里的 `vcs.revision`，且工作树干净、不是模块版本 | `git show <commit>:pkg/strategy/plugins/momentum.go`（反查得到被执行的源码） | 子用例 `干净 commit 优先` PASS（注入桩 `510c89f…`） |
| 2 | `exe-sha256:<sha256>` | 构建信息缺失（`go test`、未注入的本地构建）、`<commit>-dirty`、或模块版本（`v0.16.0`） | `sha256sum <可执行文件>` 与留痕逐字相同 | 单测真实路径即走此分支；§4 用 `ba6fc6c7…` 复核 |
| 3 | **两者皆无 ⇒ run 失败** | 既无干净 commit，又读不到可执行文件摘要 | `TestRunProvenance_FailsWhenStrategyCodeIdentityUnavailable`：要求 `ErrorIs` 且 `capture.calls == 0` | PASS |

退化标签的判据复用 `ValidateEngineVersionStamp`（与 CI 探针 `tools/ci/versionstamp`、启动日志同一份），**空 / `devel` / `unknown` / `<commit>-dirty` 一律不进身份**。插件（`.so`）策略不在本文件范围，仍走 `lookupStrategyGitHash` 的既有口径。

## 3. 判据表（逐用例 PASS/FAIL 与被测行为）

命令与原始输出：

```bash
go test ./pkg/backtest/ -run "TestStrategyCodeIdentity|TestExecutableSHA256|TestRunProvenance_BuiltinStrategy|TestRunProvenance_FailsWhen" -count=1 -v
# PASS，ok tellurion/pkg/backtest 0.265s
```

| 用例（含子用例） | 它证明什么 | 实测 |
|---|---|---|
| `TestStrategyCodeIdentity_IsRealStableAndPerStrategy` | 内置 `momentum` 拿得到**真实 64 位小写 hex**（不是空串、不是 `devel`）；同进程两次调用同值；`momentum` ≠ `mean_reversion`（策略名进了编码） | **PASS** |
| `TestStrategyCodeIdentity_EncodesDeclaredSource` | 身份**等于** `contracts.StrategyVersionInput{StrategyID, Carrier:"builtin", ABI:"", Scope:market, Entry, Source}.Hash()` 的复算值 —— carrier/scope/entry/source 任一漂移就换 hash（不另造哈希口径） | **PASS** |
| `TestStrategyCodeIdentity_RefusesDegenerateBuildTags/空注入` | 无来源时退回 `exe-sha256:`，不返回空串 | **PASS** |
| `…/devel` | `devel` 不指向任何构建，不当作身份 | **PASS** |
| `…/unknown` | 同上 | **PASS** |
| `…/钻脏工作树` | `<commit>-dirty` 退回可执行文件摘要，且**不以 `git:` 开头**（不冒充某个 commit） | **PASS** |
| `…/干净 commit 优先` | 有干净 commit 时**必须**用它（只有它反查得到源码） | **PASS** |
| `TestExecutableSHA256_MatchesIndependentRead` | 留痕摘要 == 独立读文件算出的 `sha256`（可核，不是自证） | **PASS** |
| `TestRunProvenance_BuiltinStrategyRecordsVerifiableCodeIdentity` | `RunProvenance.VersionHash` 落成真实身份且等于复算值；`artifact_hash` 对 builtin **保持空**（载体事实，不是漏记） | **PASS** |
| `TestRunProvenance_FailsWhenStrategyCodeIdentityUnavailable` | 身份不可用 ⇒ **run 失败**且**一行都不写**（「不许用空串凑数」的判据本身） | **PASS** |

`go test` 二进制的构建信息里没有 `vcs.revision`（`go version -m` 只列 `path tellurion/pkg/backtest.test`，无 `vcs.*`），因此上表单测跑的**就是 `exe-sha256:` 分支**；`git:` 分支由注入桩子用例证明 —— 两条路径都被走过，不是只测了一条。

## 4. 库层探针：真的落进 PG 之后仍非空，且可复算（2026-12-07）

**这不是 HTTP 真栈探针，是库层探针**（真栈见 §6）。做法与结果：

1. 专用库 `tellurion_ev443_test` 已迁移（`quant.run_provenance` 14 列，含 `version_hash` / `artifact_hash`）；
2. 连跑 6 次 `TestRunProvenance_CooldownIdentityRoundTrip`（该用例把引擎算出的 provenance 经 `storage.SaveRunProvenance` 写进 `quant.run_provenance`，再换一个**独立连接池**按 `run_id` 读回，cleanup 删行）；
3. 同时用一条**单会话**轮询（同库，只读）捕获了那 6 行：

| run_id | `version_hash` | `artifact_hash` | `engine_version` | `kernel` |
|---|---|---|---|---|
| `v35p6-cooldown-1796673429653260100` | `fb8e7029304f6406173dbd52bfdc826626169cbbdd4f1cdbb25d2bfe2accdc25` | 空 | `devel` | `go` |
| `v35p6-cooldown-1796673429877905400` | 同上 | 空 | `devel` | `go` |
| `v35p6-cooldown-1796673430108131300` | 同上 | 空 | `devel` | `go` |
| `v35p6-cooldown-1796673430336313000` | 同上 | 空 | `devel` | `go` |
| `v35p6-cooldown-1796673430567077600` | 同上 | 空 | `devel` | `go` |
| `v35p6-cooldown-1796673430900369100` | 同上 | 空 | `devel` | `go` |

**逐字复算（第三方可独立重做）**：

```bash
sha256sum /tmp/bt_ev443.test
# ba6fc6c7fc38d0f7d81e0ff6b739c1d923cde20e512088e7a058c88cd015b85f
# 按契约编码器复算（源标签 = exe-sha256:<上面那串>，策略名 = 夹具的 dataset-version-probe）
contracts.StrategyVersionInput{StrategyID:"dataset-version-probe", Carrier:"builtin", ABIVersion:"",
  Scope:contracts.ScopeMarket, Entry:"dataset-version-probe",
  Source:"exe-sha256:ba6fc6c7…015b85f"}.Hash()
# fb8e7029304f6406173dbd52bfdc826626169cbbdd4f1cdbb25d2bfe2accdc25  ← 与库中 6 行逐字相等
```

这条链是闭合的：**二进制字节 → `sha256sum` → 来源标签 → 契约编码器 → `quant.run_provenance.version_hash`**。同一个二进制 6 次 run 得到同一个身份（幂等），换二进制/换策略名就换值。

## 5. 这份证据能证明什么 / 不能证明什么

**能证明（且只证明这些）**：

1. 内置（编译进二进制）策略的 `version_hash` **不再恒空**：经真实 `storage.SaveRunProvenance` 落进 PG 后是 64 位小写 hex；
2. 来源**可核**：`exe-sha256:` 分支与 `sha256sum <可执行文件>` 逐字一致，`git:` 分支有干净 commit 时优先且能 `git show` 反查源码；
3. 编码**与契约唯一**：落库值与 `contracts.StrategyVersionInput.Hash()` 的独立复算相等（不是本仓另造的一套哈希）；
4. 身份**不可用即 run 失败**，不会退回「安静地记空值」；
5. 上述行为在**单元级 + 库层**都成立，且可复现（§8 命令）。

**不能证明（写清，防止被读成通过）**：

1. **不能证明真栈那 749 行历史 `version_hash` 已被修复** —— 那些行仍然是空；它们是 2026-12-01 那个部署的历史事实，**不得回填**（§7）；
2. **不能证明线上 HTTP 栈产出的 `version_hash` 非空** —— 本次没有可用的真栈（§6）；库层探针用的是测试二进制，`engine_version=devel` 而非某个 commit；
3. **不能证明 `artifact_hash` 对 builtin 有值** —— 它按载体事实（无 wasm/.so 字节码）保持空，这是设计（N7 / ADR-0006），不是缺口；
4. **不能证明插件（`.so`）路径** —— 范围外，仍走 `lookupStrategyGitHash`；
5. **`-race` 已补跑（2026-12-07 复查后）** —— 更正：本报告初版写「本机无 cgo/gcc」是错的，gcc 由 WinGet 装的 WinLibs mingw-w64 提供（`gcc 16.2.0`），只是不在 PATH 且 `go env CGO_ENABLED` 默认 `0`。显式 `CGO_ENABLED=1 CC=gcc` 后，`pkg/backtest` 本报告涉到的 6 条身份用例在 `-race` 下 ok（库 `tellurion_ev443_test`）。

## 6. 未验证项（如实列，不粉饰）

| 项 | 状态 | 缺什么 / 为什么 |
|---|---|---|
| **HTTP 真栈探针**（起栈 → 最小 backtest → 查 `quant.run_provenance.version_hash` 非空） | **`environment_failed`** | 本机 8080–8085 端口**无任何服务监听**（含 analysis `:8085`）；装配一个 analysis 还需要 broker 网关（启动期 `GET <BROKER_URL>/version` 核对通道，不可达即拒绝启动）与 data 服务；专用库**没有行情数据**，按红线**不硬造**行情、**不碰活栈**。故本次探针**未跑**，不是「跑了失败」 |
| 真栈 749 行历史 `version_hash` 为空 | **仍然是空**（只读事实） | 不是本次任务的范围，且**禁止回填** |
| `artifact_hash` 对 builtin | **仍为空** | 载体事实（无独立字节码），预期如此 |
| `-race` | **已跑（本报告 6 条身份用例）** | 更正：本机**有** gcc（WinGet WinLibs mingw-w64 16.2.0，不在 PATH）；显式 `CGO_ENABLED=1 CC=gcc` 后 6 条用例 `-race` ok。全仓 `-race` 仍归 CI |
| 插件策略的代码身份 | **未验证** | 范围外，沿用 `lookupStrategyGitHash` 旧口径 |

补充一条只读核对（避免拿错数当对照）：本机 `tellurion` 库现存 `quant.run_provenance` **127 行**、`count(nullif(version_hash,'')) = 0`、`market.ohlcv_daily_qfq` **9781 行**。它与 E-V44-2 记录的「749 行」**不是同一库、不是同一时点**，两个数都不能当「修复后」的对照。本报告只读、未写该库。

## 7. 不得回填声明

**历史行为只读事实。** `reports/v2/E-V44-2/oos.md` §6 记录的 749 行 `version_hash` 为空，是那个时点那个部署的**真实留痕**；本次修复改变的是**此后**的写入路径。任何「把历史行补上 `git:<commit>` / `exe-sha256:<sha>`」的做法都是伪造证据：那些 run 当时跑的是 `devel` 身份的二进制，谁也答不出它们对应哪份字节。**不回填，也不允许后续 agent 顺手回填。**

## 8. 复跑命令（可机械执行）

```bash
export GOROOT=/c/Users/ruoxi/.workbuddy/binaries/go/go
export GOPATH=/c/Users/ruoxi/.workbuddy/binaries/go/gopath
export GOMODCACHE=/c/Users/ruoxi/.workbuddy/binaries/go/gopath/pkg/mod
export PATH=$GOROOT/bin:$PATH

# ① 单元判据（§3）
go test ./pkg/backtest/ -run "TestStrategyCodeIdentity|TestExecutableSHA256|TestRunProvenance_BuiltinStrategy|TestRunProvenance_FailsWhen" -count=1 -v

# ② 库层探针（§4）：先造一个专用库并迁移
psql "postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable" -c "create database tellurion_ev443_test"
TEST_DATABASE_DSN="postgres://postgres:postgres@127.0.0.1:5432/tellurion_ev443_test?sslmode=disable" \
  go run ./tools/ci/applymigrations
TEST_DATABASE_DSN="postgres://postgres:postgres@127.0.0.1:5432/tellurion_ev443_test?sslmode=disable" \
  go test ./pkg/backtest -run TestRunProvenance_CooldownIdentityRoundTrip -count=1 -v
# 该用例 cleanup 会删行；要「看得见那一行」，需在它运行期间并发只读轮询：
#   select run_id, version_hash, artifact_hash, engine_version, kernel
#     from quant.run_provenance where nullif(version_hash,'') is not null;

# ③ 全仓基线（§9）
env -u HTTP_PROXY -u HTTPS_PROXY -u http_proxy -u https_proxy \
  go test ./... -count=1 -p 1                       # 期望：3 包红，全部 = 缺 DSN 的 fail-loud
env -u HTTP_PROXY -u HTTPS_PROXY -u http_proxy -u https_proxy \
  TEST_DATABASE_DSN="postgres://postgres:postgres@127.0.0.1:5432/tellurion_ev443_test?sslmode=disable" \
  go test ./... -count=1 -p 1                       # 期望：0 红，13 SKIP

# ④ 静态门
go build ./... && go vet ./... && gofmt -l .
```

## 9. 本报告引用的基线（同一环境、同一天）

见 `reports/v2/E-V44-3/baseline.md`：不带 DSN / 带 DSN 两张失败清单，逐条判定「是否 DSN 缺失所致」，并把带 DSN 后仍跳过的 **13** 条单列。
