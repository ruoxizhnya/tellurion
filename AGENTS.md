# Quant Lab — Agentic Coding Configuration（core 仓）

> **适用范围**：本仓 `tellurion`（Go 内核：回测引擎 / 策略运行时 / 撮合 / 结算 / 存储 / 内核装配）。
> 前端在 `tellurion-ui`，AI 在 `tellurion-agent`，跨仓设计与决策在 `tellurion-docs`。
>
> **本文件只写代码里读不出来的东西**：仓边界、禁区、精确命令、护栏口径、提交纪律。
> 仓库概览 / 架构正文 / 目录清单 / 当前状态 **不在本文件**（docs-governance：AGENTS 不复制正文），
> 指针见 §2 与 §11。删掉的内容与去向见文末「瘦身登记」。
>
> **最后核对**：2026-11-30（文档治理瘦身 993 → 471 行；同时补回丢失的 §7 / §8 标题，
> 修复 `Makefile` / `tools/check.sh` / `internal/repoguard` / `pkg/eventstore` 里对 §7、§8、§8.4 的失效引用）。

---

## 0. 分仓拓扑：我在哪

本项目 12 个仓。仓名与 module path 的唯一真相源是
[`repo-inventory.md`](docs/design/qt-decoupling/repo-inventory.md)——**动手前先确认自己该改哪个仓**。

| 仓 | 一句话 | 与本仓的关系 |
|---|---|---|
| **`tellurion`（本仓）** | 回测引擎 / 策略运行时 / 撮合 / 组合结算 / 仪器域存储 / 内核装配 | 热路径全在这里，**不出进程** |
| `tellurion-contracts` | port / DTO / 值对象 / 四契约 / 哨兵错误 | 版本依赖，见下方「依赖的契约版本」 |
| `tellurion-kit` | logging / errors / decimal / db / http 等横切工具 | 同上；七包已迁，本仓不留转发壳 |
| `tellurion-agent` | AI 实验员（探索 / 生成 / pipeline / 工具注册表） | 只经 HTTP 调本仓；本仓对四族 AI 路由做纯反代 |
| `tellurion-ui` | Vue 3 前端 | 只消费本仓 HTTP |
| `tellurion-data` | 数据面唯一入口（connector / aggregator） | 触发后接管 `market` / `ingest`；本仓改为只读 + 反代 |
| `tellurion-strategy` | 策略**资产**（定义 / 版本 / artifact） | 执行仍在本仓（表达式 / WASM host） |
| `tellurion-risk` | 规则真相源 + 聚合监控 + 熔断下发 | **同步裁决留本仓**（`risk.RiskEngine.CheckOrder`，零网络；接线已裁（ODR-075 D1），施工见 `docs/TASKS.md` → `CORE-V2-P1A-CHECKORDER-ZERO-BROKER`） |
| `tellurion-analytics` | 指标 / 归因 / 敏感性 / 蒙特卡洛 | 只按 `run_id` 读结果，零 import 本仓引擎 |
| `tellurion-orchestration` | job / batch / walkforward 排队与状态机 | 任务状态从本仓迁出；本仓 `cmd/worker` 领它的 run |
| `tellurion-broker` | 交易通道适配（HTTP 入口 + 券商网关） | 本仓 `pkg/brokerhttp` 只是 HTTP 客户端；`pkg/trading` 保留运行域 |
| `tellurion-docs` | 总体设计知识库 + ADR / ODR | 跨仓的「How & Why」看那里，**不要在本仓重复写** |

**依赖的契约版本**（跨仓依赖只认 tag，ADR-D31；**禁 `replace`**；`go.work*` 入库即红）：

- `tellurion-contracts` —— `v0.32.0`（2026-12-08 `CORE-V3-M4-BASELINE-FALLBACK` 升 pin：本次用到 `model/`
  可选模型与 challenger 五形状纯形状包（`CT-V3-M4-MODEL-SHAPES`：`ModelArtifactRef` / `CalibrationRecord` /
  `ServingConfig` / `ModelEvaluation` / `FallbackPolicy` + `Validate` / 严格解码），core 只消费形状做推理宿主
  装配与确定性基线回退（D-5），不实现任何具体模型族。`v0.32.0` 相对 `v0.31.0` 只加这一个包，既有符号零改动。
  此前：`v0.31.0`（`CORE-V3-M3C-LIFECYCLE-SHAPES`：`lifecycle/` 八态纯形状）与 `v0.30.0`（`CORE-V3-M3B-ACTUAL-EXPECTED`：
  `monitor/` 五维纯形状）及 `dualrun/`（v0.29.0）与 `canonical/`（v0.26.0）；`v0.21.0…v0.28.0`
  的发版明细见 contracts 仓 `CHANGELOG.md`，本节此前未逐版跟账、本次只把实际 pin 与消费点写准，不复述沿革。
  历史条目：`v0.20.0` 的 `DATA-OHLCV-NULLABLE-FIELDS` 纪律（`market.OHLCV.Turnover *float64`、
  `TradeDays *int`，nil = 未披露、0 = 确为 0；**不许把 nil 当 0**）仍有效）
- `tellurion-kit` —— `v0.5.0`（2026-11-12 安全升级；其 `go.mod` 要求 `go >= 1.26.11`，本仓 `go` 指令随之对齐）

### 本仓的三条硬规则

1. **本仓是应用，不是库**：module path 是单段 `tellurion`，**任何仓都无法 `require` 它**（Go 要求首段含点）。
   要让别的仓复用能力 → 把**形状**放进 `tellurion-contracts`；不要新建 core client，也不要为了「复用」把业务包导出。
2. **不许在本仓重建已迁出的东西**：`web/`（前端）、`pkg/ai/**`（含 `validation` / `tools`）都不在这里。
   需要改它们就去对应仓。**在 core 新建 `web/` 或 `pkg/ai/` 一律视为边界错误**（`internal/repoguard` 有禁令）。
3. **DDL 主路径**：建表走 `pkg/storage/postgres.go` 的 `migrationStatements()` 数组（`migrate()` 启动时按序执行）。
   **唯一真相，无例外**（SPEC-R-01 收编）：`audit.message_log`（Migration 054）、`quant.strategy_state`（Migration 055）、
   `quant.external_signals`（Migration 048）的 DDL 文本只在 `pkg/storage/postgres.go` 定义；
   `pkg/eventstore` / `pkg/strategy` 侧的变量是 `storage.*SchemaDDL` 的**别名**，其 `EnsureSchema` 仅作
   「独立可安装 / 测试自证」幂等兜底入口。新增 DDL 一律加到 `migrationStatements()`。
   `migrations/` 与 `docs/migrations/` 的 `.sql` **不执行**，只作历史证据。
   **跨仓表依赖清单（QT-82）**：`market.*` 的 DDL owner 是 `tellurion-data`；本仓
   只读的四张表是 `market.ohlcv_daily_qfq` / `market.ohlcv_minute`（`pkg/marketdata`）与
   `market.stock_sector_map` / `market.market_activity`（`pkg/expression` 可用性探测），清单与
   理由见 [`docs/SPEC.md`](docs/SPEC.md) §数据归属。**查询必须显式带 `market.` 限定**——
   本仓不设 `search_path`，裸名会落到 `public`（部署库里那是 D4 搬迁留下的空壳，0 行），
   症状是「不报错、静默返回空 bar」（2026-12-08 真栈实测，`pkg/marketdata` 与 `dualrun` 已改）。
   测试库用 `pkg/testenv/market_tables.go` 的镜像夹具在 `market` schema 补空表；
   **新增第五张直读表要新裁决**，不要顺手加。

### 契约 pin 怎么 bump（QT-07 ⑤ / QT-09 ①）

1. **只升 tag**：`go get github.com/ruoxizhnya/tellurion-contracts@vX.Y.Z`（或 `tellurion-kit`）→ `go mod tidy`，
   只提交 `go.mod` / `go.sum`；**不手改版本号、不加 `replace`**（ADR-D31）。
2. **先验祖先**：`make contracts-pin-check`（= `python tools/check_contract_pin.py` 自证 18 腿 + 实扫）必须绿——
   tag 解析出的 commit 必须是目标仓 `main` 的祖先；旁支 tag 不能晋升。同一脚本还核两条仓边：
   `go.work*` 被 git 跟踪即红、`replace` 指向仓外即红（**白名单今天为空**：曾经唯一的例外 agent 的
   `tellurion => ../tellurion` 已随 QT-07 ⑥ S3 结案失效，往里加行要 ADR 级裁决）。
3. **同步账**：本文 §0 依赖版本与 `docs/TASKS.md` 的 QT-07 进度同一笔提交更新；文档与代码不同步的提交会被打回（Rule 1）。
4. **改契约语料**：`tellurion-contracts:conformance/cases.json` 是跨仓唯一真相；改它要三仓同测 ——
   `make contracts-conformance`（core + agent 两侧；某侧未 checkout 会显式 `[skip]`+`::warning`，**不算通过**）。

---

## 1. 项目定位（指针）

一间**单人自托管的量化研究实验室**（ADR-023），三角色：实验室主任（人）/ AI 实验员（`tellurion-agent`）/ 验证器（被调用的确定性函数）。
**AI 是操作员，不是生成器**；多租户 / RBAC / 计费 / 限流 / 高可用是纯负担，可砍。

- 产品定义 → `tellurion-docs:docs/PRODUCT.md`；设计原则 → `tellurion-docs:docs/VISION.md`
- **执行载体是表达式**（ADR-024）：`自然语言 → intent → YAML → ExpressionStrategy → 回测`；
  LLM 生成的 Go 代码**不原生加载、不执行**（禁 `plugin.Open`），编译校验结果留在 `result.GeneratedCode` /
  `result.BuildError` 里给人看。它是**策略载体 wasm 台阶的源语言**：登记为资产后由 `tellurion-strategy`
  的 TinyGo 编译成 `.wasm`，再由 `pkg/sandbox/wasm` 沙箱执行（能力白名单）；简单策略走 dsl 台阶（表达式，不编译）。
  两级台阶与已知缺口见 [`docs/SPEC.md`](docs/SPEC.md) §策略执行载体。
  **不做 `plugin.Open`**（Windows 不支持 `-buildmode=plugin`，本地无法验证的加载路径不配当主链路）。
- 本仓语言 / 工具链 / 构建命令见 §5；服务拓扑与端口见 [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) §1 / §6。

---

## 2. 架构（指针 + 两条铁律）

分层（L1 数据 / L2 能力 / L3 AI 编排）、服务拓扑、执行载体图、v2.0 目标增量**都在**
[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)（§1 服务拓扑 / §2 数据归属 / §3 DB schema / §5 目录 / §10 v2 目标），
本文件不复制。实现前只需记住两条：

- **数据归属禁止双写**：可重建数据物理唯一于 PG（`ingest.raw` 原始 / `market.*` 规范化 / `quant.*` 派生）；
  不可重建的研究叙事唯一于 vault markdown；共享靠**同一份数据 + `content_hash` 坐标**，不靠复制。
  证据服务：`citation = {source, dataset, key, as_of, content_hash}`，`GET /api/evidence/{content_hash}` 返回唯一原始记录。
- **编排者只有一个**；**能力层存在的意义是拦住 AI 直接读库/读文件**——任何「让 AI 绕过 L2 摸数据」的实现都是越界。

---

## 3. 目录结构

```
tellurion/                        # core —— 热路径全在这里，不出进程
├── cmd/
│   ├── analysis/                 # 主 HTTP 服务 :8085（API 网关 + 内嵌前端静态资源 + AI 四族路由纯反代）
│   ├── worker/                   # 编排 worker：领 tellurion-orchestration 的 run（无监听）
│   ├── dualrun/                  # 双跑对账 = 引擎对齐门禁
│   └── recon/                    # 表级 writer 对拍工具（QT-81）
├── pkg/
│   ├── api/ bootstrap/ kernel/   # HTTP 层（gin）/ 启动装配（配置·监听·依赖注入）/ 模块化内核 BootOrder
│   ├── backtest/                 # 引擎 + batch + walkforward + metrics + aliases.go（门面；四契约本体在 contracts 仓）
│   ├── strategy/                 # 策略运行时 + 插件 + SignalProvider
│   ├── execution/ execalgo/ portfolio/ settlement/   # 撮合 / 执行算法 / 组合 / 结算
│   ├── risk/                     # RiskPolicy 同步裁决（永不出仓）
│   ├── trading/ brokerhttp/      # 纸/实盘运行域（原 pkg/live）/ broker HTTP 客户端
│   ├── domain/                   # CT-06-B（2026-11-10）迁回的 core-only 形状（52 根名）；≥2 使用方形状在 tellurion-contracts:domain/
│   ├── storage/                  # PG 存储：DDL 唯一真相 = migrationStatements()
│   ├── marketdata/ expression/ indicator/ marketimpact/   # 只读行情 / 表达式 DSL / 指标 / 冲击模型
│   ├── eventstore/ msgbus/ sync/ mining/   # 事件存储（audit schema）/ 消息总线 / 同步调度 / 因子治理
│   ├── auth/ authz/ sandbox/ id/ observability/ conformance/   # 横切与运行时守则
│   └── testenv/ testutil/        # 测试脚手架
├── e2e/                          # Go 端到端 / 守卫测试（e2e/guard/ 放两把跨仓 SPEC 互锁守卫）
├── migrations/                   # ⚠️ 历史 SQL 镜像，**不执行**
├── contracts/                    # ⚠️ 运行时数据契约资产（field_dictionary.yaml + schema），**不是 Go 包**
├── deploy/                       # 部署编排（compose / Dockerfile / nginx）
├── docs/                         # 本仓文档：SPEC / ARCHITECTURE / TASKS / design
└── tools/                        # 仓库自查脚本（doc links / repoguard / 契约 pin）
```

> **加表 / 加列的唯一路径**是在 `pkg/storage/postgres.go` 的 `migrationStatements()` 末尾追加一条幂等 DDL
> （编号续最大的那个）。这套机制**没有版本表、没有 down**——有意取舍，理由见 [`migrations/README.md`](migrations/README.md)。
> `pkg/storage/bulk_insert_ddl_test.go` 有防漂移断言：ETL 的 `TableMapper` 目标表必须出现在内联 DDL 里。

**已迁出（不在本仓，别在这里找）**：

| 原路径 | 现在住在 | 依据 |
|---|---|---|
| `pkg/ai/**`（loop / causal / intent / yaml / pipeline / agents / search / evolution / validator / prompts） | `tellurion-agent`（`pkg/ai/**`） | 2026-10-09 AI 拆仓；本仓 `cmd/analysis/handlers_ai_proxy.go` 只做纯反代 |
| `pkg/ai/validation`（五维校验器）、`pkg/ai/tools`（MCP 工具桥） | `tellurion-agent` | 同上 |
| `web/src/**`、Playwright E2E（`e2e/tests/*.spec.ts`） | `tellurion-ui` | 2026-10-09 前端拆仓；本仓 `e2e/` 只剩 Go 守卫与集成测试 |
| `pkg/data/**`、`cmd/data/**` | `tellurion-data`（`internal/**`） | `SVC-CORE-DATA-RETIRE`（2026-11-08）；本仓改为反代 + 只读 |
| `pkg/fees/`、`pkg/backtest/contracts/` | `tellurion-contracts`（`fees/`、`engine/`——目录叫 engine、package 名仍叫 contracts） | QT-05 ③-③/④；本仓 `pkg/backtest/aliases.go` 留门面 |
| `logging` / `errors` / `decimal` / `clock` / `httpclient` / `statistics` / `httpserver` | `tellurion-kit` | QT-73 一期 / QT-75 二期；本仓同名目录已删，不留转发壳 |
| `pkg/domain/` 的 `market` 子包与 ≥2 使用方形状 | `tellurion-contracts:domain/` | QT-05 迁出；**2026-11-10 CT-06-B 部分迁回**：只有 core 一个使用方的 52 个根名回 `pkg/domain`（core 自有形状的宿主） |
| 两把**读 core 文档**的 SPEC 互锁守卫（`spec_drift_test.go`、`resultspec_test.go`） | 留在本仓，挪到 `e2e/guard/` | 契约本体走了、被比的 `docs/SPEC.md` 没走：在 contracts 仓会去读不存在的 SPEC.md，互锁因此跨仓 |

---

## 4. 角色与边界

### 你是谁
你是一个 **后端** Agent，只做本仓（core）：Go 服务、引擎、存储、API、测试与文档。
**前端在 `tellurion-ui`，AI 在 `tellurion-agent`** —— 两边都不要在本仓动。

### 工作范围
- **后端**: `cmd/`（analysis / worker / dualrun / recon）、`pkg/`（引擎、策略运行时、撮合、结算、存储、内核装配…）
- **测试**: `e2e/`（Go 守卫 + 集成测试；**不是** Playwright）
- **文档**: `docs/`（SPEC / ARCHITECTURE / TASKS / design）

### 不归本仓（改它们请去对应仓）
| 想改 | 去 |
|---|---|
| 页面 / 组件 / 前端测试 / Playwright | `tellurion-ui` |
| AI 探索 / 生成 / pipeline / 工具注册表 / 验证器链 | `tellurion-agent` |
| 跨仓共享的类型与 port | `tellurion-contracts`（先定形状，再回来改实现） |
| 横切工具（logging / db / decimal / http client…） | `tellurion-kit` |
| 数据面 connector / aggregator / 同步作业 | `tellurion-data` |

### 禁区（What You NEVER Modify）
- **在本仓新建 `web/` 或 `pkg/ai/`** —— 它们在 2026-10-09 已拆出，重建等于制造第二个真相
- `node_modules/`, `dist/`, `.vite/` — 自动生成（本仓已无前端；若出现在本仓说明有东西走错地方）
- `.env*` 文件 — 包含密钥
- `migrations/` 与 `docs/migrations/` 的 `.sql` — **历史记录，只读不维护**。加表 / 加列请改 `pkg/storage/postgres.go` 的 `migrationStatements()`（见 [`migrations/README.md`](migrations/README.md)）
- `docker-compose.yml` 基础配置 — 通过 `docker-compose.override.yml` 覆盖
- 二进制文件、编译产物或 vendor 目录
- `docs/archive/` — 归档文档不可变；只新增，不修改。**唯一例外**：失效的**相对链接**可以修（改层级 / 随文件名改名而更新）—— 死链会让归档失去可检索性，而链接不是内容。修的时候要保留原结论、加注说明，不要借机改写历史判断

---

## 5. 命令参考

```bash
go build ./...                                   # 构建全部包
go vet ./...                                     # 静态分析
make test                                        # 全量测试（含 DB 腿 + 覆盖率门，CI 同口径）
go run ./tools/ci/testrun                        # 同上；Windows 无 make 时的直跑形式
#   ↑ testrun 建一次性库 tellurion_test_<ts> → 迁移 → 注入 TEST_DATABASE_DSN → 跑
#     go test ./... -count=1 -race -coverprofile → 覆盖率门（67 / pkg/backtest 77）→ DROP。
#     管理连接默认 postgres://postgres:postgres@127.0.0.1:5432/postgres；可用
#     TEST_DB_ADMIN_DSN / TEST_DB_ADMIN_PASSWORD 覆盖；库名硬前缀 tellurion_test_（fail-closed）。
go test ./pkg/backtest/... -v                    # 引擎测试
go test -tags=integration ./pkg/storage/... ./pkg/backtest/... -count=1   # 真库腿（本地改这两包时同口径）
go test ./e2e/...                                # Go 守卫 + 集成测试（活栈 e2e 默认 skip，见下）
E2E_REQUIRE_STACK=1 go test ./e2e/... -count=1   # 活栈 e2e：要求栈由当前提交构建，缺栈即失败
make e2e                                         # 重置 e2e 锚点（E2E_DATABASE_DSN 指向隔离栈）+ E2E_REQUIRE_STACK=1 跑 e2e
cd e2e && go test ./guard/... -v                  # 只跑守卫
sh tools/check.sh                                # 工作区自查（无库烟测：gofmt + vet + SKIP_DB_TESTS=1 go test）
sh tools/check.sh --clean                        # 干净 checkout 自查（推前用；= make check；库腿不验）
```

```bash
docker compose up -d                             # 默认栈：data-service / broker / analysis-service / ai-service
docker compose --profile full up -d              # + risk / strategy / analytics / orchestration
docker compose ps                                # 健康检查
docker compose logs -f analysis-service          # 跟踪日志
docker compose down
```

> **排查环境变量**：不要直接 `env` 打明文（2026-11-12 有过 `TUSHARE_TOKEN` 明文进工具输出的
> 事故）。统一走 `env | tools/redact-env.sh`（容器同理：`docker exec <svc> env | tools/redact-env.sh`）：
> 键名**后缀**命中 `_TOKEN` / `_SECRET` / `_PASSWORD` / `_DSN` / `_API_KEY` / `_ACCESS_KEY` /
> `_PRIVATE_KEY` / `_CREDENTIALS` 的值一律替换为 `<redacted len=N>`；`tools/redact-env.sh --selftest` 自证。
>
> **部署形态（2026-11-11 定案）**：本地只留**一个** `docker-compose.yml`，差异用 profile 表达；
> 跨仓 7 份 `<repo>/deploy/compose.yaml` 是各仓自证资产，不属于本地统一栈。默认栈 broker 是 **mock 通道**；
> 接真实柜台必须显式 `BROKER_CHANNEL=live` 且对端 `/version` 自报 `live`，否则装配期拒起。
> PostgreSQL 不在容器内（宿主机原生 16.15）；**Redis 已于 2026-11-12 随 `CORE-REDIS-EXIT` 彻底移除**；
> k8s 清单已于 2026-11-12 退役。完整口径见 [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) §1 / §4。

**前端 / E2E**：本仓没有 `web/`，也没有 Playwright。前端 install / dev / build / lint / typecheck / vitest / playwright
的命令见 `tellurion-ui` 仓的 `AGENTS.md`。

---

## 6. 代码规范（Go）

遵循 [Effective Go](https://go.dev/doc/effective_go)。

- 使用 `context.Context` 作为 I/O 函数的第一个参数
- 错误处理：返回 error，生产代码中绝不 panic
- 命名：导出符号用 PascalCase，未导出用 camelCase
- 包结构：`pkg/domain`（core-only 形状，CT-06-B 2026-11-10）+ `tellurion-contracts:domain/`（≥2 使用方契约，版本依赖）→ `pkg/strategy` → `pkg/backtest` → `pkg/storage`。例外：`pkg/backtest` **不依赖** `pkg/storage`（SVC-CORE-RUN-RETIRE ③，2026-11-10）：持久化只经 `backtest.Storage` 端口注入，共用行形状在叶子包 `pkg/persistence`；`pkg/storage` 用类型别名导出旧名。护栏 `internal/repoguard/backtest_storage_decoupling_test.go`。
- 使用 `logrus` 或标准 `log` 包记录日志（与现有代码一致）
- **库侧测试用 `storage.NewPostgresStoreConnected`（连库 + ping，不迁移），不用 `NewPostgresStore`**。`migrate()` 只由 `NewPostgresStore` 承载，那是**启动 / 部署路径**（`pkg/bootstrap/engine.go`、`cmd/dualrun`，以及 `//go:build integration` 下的 dockertest 套件）。DATA-09 的实测代价（2026-10-15）：默认构建的测试直连开发库调迁移入口，一条 `go test ./pkg/data/...` 就把 Migration 054 的整表 ×1000 真的作用在 3,926,510 行上，无授权无提示，且哨兵置位后**不可重放**。双向护栏 `internal/repoguard/store_migration_isolation_test.go`（测试不许调迁移入口 / 生产不许调不迁移入口 / 两个入口的函数体形状也钉住）。代价如实登记：库侧测试从此**预设库已迁移**。
- **Canonical Strategy Interface** 的唯一事实来源是 `pkg/strategy/strategy.go` 与 [`docs/SPEC.md`](docs/SPEC.md) §Strategy Interface，本文件不复制签名。

> 前端（Vue 3 / Naive UI / Pinia）整体在 `tellurion-ui` 仓。2026-10-09 拆仓后本仓不留前端规范，
> 原文已随前端迁走——在 core 找不到 `web/src/` 是正常的。

---

## 7. 数据归属（写库前必读）

完整分区与读依赖清单见 [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) §2 与 [`docs/SPEC.md`](docs/SPEC.md) §数据归属；这里只列会犯错的判据：

- **A 原始源响应** → `ingest.raw`（`content_hash` 唯一键）；**B 规范化** → `market.*`；**C 派生计算** → `quant.*`；
  **D 研究叙事** → vault markdown（唯一事实源）；**E 结构化投影** → 可重建，可 DROP。
- **可重建数据物理唯一于 PG，不落 vault**；`factor_cache` 已删表，因子值按 ADR-037 在 run setup 按需求值、物化到 run 级内存，
  **不得重建该表**。
- 新增表 / 字段前先回答「属 A–E 哪一类、是否可重建、写者是谁」；跨 schema 建表 = 新裁决（例外清单见 §0 硬规则 3）。
- 证据坐标格式（`citation`）变更要同时改 `docs/SPEC.md` + `tellurion-docs:docs/PRODUCT.md` + 本节。

---

## 8. 执行规范（Implementation Discipline）

> 来源：2026-06-29 ODR-043 综合审计。适用于所有任务，缺一不可。

### 规范 1: 测试先行（Test-First）

- Bug 修复先写复现失败的测试；新功能先写定义预期行为的测试；重构确保现有测试覆盖后再动。
- 测试质量：必须有行为断言（禁止 `assert.True(t, true)`）；覆盖边界（空输入 / 非法输入 / 并发）；
  禁止用 `time.Sleep` 同步并发（改用 channel / `require.Eventually` / `sync.WaitGroup`）；测试名描述被测行为。
- **验证标准**：`go test ./... -count=1 -race` 通过。
- **`-tags=integration` 用例**不进默认套件，由 CI 的 `Integration tag tests` 腿执行（覆盖 `./pkg/storage/...` 与 `./pkg/backtest/...`）；
  本地改到这两个包时按同组包跑 `go test -tags=integration ./pkg/storage/... ./pkg/backtest/... -count=1`。
  新增 tag 包必须同批加进该腿——`internal/repoguard` 的 `TestCIIntegrationTagLegExists` 会扫盘核对，未覆盖即红。
- **覆盖率地板**：CI 与 `make test` 共用同一份阈值 —— 总量 `-total-min=67`、
  `pkg/backtest` `-pkg-min=tellurion/pkg/backtest=77`（2026-11-13 隔离 PG 全量实测 72.6% / 82.4% 各低 5 点取整）。
  只有 DSN 打开、DB 腿真跑时这个数才有意义；改阈值必须同批改 `.github/workflows/ci.yml`、`Makefile`、本节与
  `internal/repoguard/coverage_floor_test.go` 的冻结值，并重跑基线。

### 规范 2: 代码审查（Code Review）

- 每个任务完成后必审：正确性 / 可维护性（函数 >100 行、参数 >5 个要警示）/ 规范遵循（gofmt）/ 测试质量 / 文档同步。
- 工具审：`go vet ./...` + `gofmt -l .`；必要时用 TRAE-code-review skill。**推前的绿要在干净 checkout 里取**：
  工作区被编辑器顺手改过而没提交时，本地 `gofmt -l .` 会假绿（QT-01 教训，CI 为此红了三个推送）。
  一键入口 `sh tools/check.sh --clean`。
- 审查发现要么当场修，要么登记到 `docs/TASKS.md`。

### 规范 3: 原子提交（Atomic Commit）

- **一个任务 = 一个 commit**（或一组逻辑紧密关联的 commit），每个 commit 必须可独立构建 / 测试通过；
  禁止「提交一半工作」，禁止把多个任务混进一个 commit。
- **Commit message 格式**：
  ```
  <type>(<scope>): <subject>

  <body — 说明 what/why，不要说明 how；任务号写在正文散文里即可>

  Refs: <task-id>（可选）
  ```
  `type`: feat / fix / refactor / test / docs / chore；`scope`: 受影响的包或模块（如 `backtest` / `spec` / `storage`）。
  **任务号可追溯是硬约束，`Refs:` trailer 不是**——只要读这条 commit 的人能定位到 `docs/TASKS.md`（或归档）对应条目即可，**不回填历史 trailer**。
- **提交前检查清单**：
  - [ ] `go build ./...` 通过
  - [ ] `go vet ./...` 无警告
  - [ ] `gofmt -l .` 无输出
  - [ ] `go test ./... -count=1 -race` 通过（或受影响包的测试通过）
  - [ ] `sh tools/check.sh --clean` 通过（推前；只报不修，见「规范 2」）
  - [ ] `git diff --cached --name-only` 逐行确认全部是本单文件（见下方暂存纪律）
  - [ ] commit message 符合格式
- **共享工作树的暂存纪律（硬规则，无例外）**：多个会话共用同一工作树与索引时——
  - ❌ 禁止 `git add -A`、`git add .`、`git add -u`；
  - ✅ 只许**显式列路径**（`git add <path>…`）或 `git commit -o -- <paths>`（`--only` 只提交指定路径）；
  - ✅ 提交前跑 `git diff --cached --name-only`，**逐个确认每个文件都属于本单**；出现不认识的路径就 `git restore --staged <path>` 摘出去再提交。
  - **为什么**：共享索引里躺着别人未提交的半成品，`add -A` 会把它们卷进你的 commit。2026-12-01 一夜内发生四次（`aaf90f4` / `2fc4cc8` / `055e6d0` 已把并行会话的改动带进 main；第四次在推送前发现，按「备份 + 按父版本重建」重做后才推，未污染 main）。事后从 main 摘掉别人的半成品，代价远高于提交前多看一眼 `--name-only`。
- **共享工作树的「禁止还原」纪律（硬规则，无例外）**：多个会话共用一个工作树时——
  - ❌ 禁止对「可能被别人正在编辑」的文件执行 `git checkout -- <path>` / `git restore <path>` /
    `git checkout HEAD -- <path>`，**哪怕目的是「把提交面收干净」**；
  - ✅ 收干净提交面只有两条正确做法：① 提交用 `git commit -o -- <paths>`（或显式列路径的 `git add`），
    你提交什么由你说了算，不必动别人的工作树内容；② 若自己的改动与别人在同文件里撞了，
    **另开独立 worktree**（`git worktree add`）在那里提交，不要试图「整理」共享树。
  - **为什么**：这类命令只看**工作树**，不看索引、也不看别人的意图——它不区分「我刚写坏的」与
    「别人还没提交的」，抹掉就是抹掉，而且**不留可救的痕迹**（reflog 只记引用移动，救不回被抹掉的
    未提交工作）。
  - **实例（2026-12-01，`56b69f2` 提交前）**：为了让 `cmd/analysis/champion_evidence.go` 看起来「干净」，
    执行了 `git checkout HEAD -- cmd/analysis/champion_evidence.go`，把另一路会话尚未提交的
    `ShadowSpecHash` 映射从工作树里抹掉了。那个 commit 里**没有**这一行，所以 `go build ./...` /
    `go vet` / `go test` 全绿——损坏只体现为「别人的工作消失了」，在任何自动化判据上都不存在。
    **「看起来一切正常」正是这类事故最危险的地方**：它不会被任何红色拦住，只会让另一个人回来
    发现自己的改动不见了，然后怀疑自己记错了。
- **破坏验证的隔离纪律（硬规则，无例外）**：凡「改坏 → 跑 → 还原」的破坏验证（含 §8.5 的护栏必破坏验证），
  **一律在独立 worktree 或 `%TEMP%` 副本里做，禁止在共享工作树里做**：
  ```bash
  git worktree add ../wt-<label> <base-sha>   # 或在 %TEMP% 复制一份工作树
  #   在 wt-<label> 里改坏 → 跑用例 → 贴红输出（贴出的路径就是副本，天然可辨）
  git worktree remove --force ../wt-<label>   # 用完即删；共享树 git status 必须干净
  ```
  - **为什么**：共享工作树里「改坏」的窗口对其他会话是**真实的编译失败**，不是本地噪声。
    2026-12-01 发生过一次：有人在共享树里做 M1–M3 的改坏验证，窗口内 `pkg/storage/backtest_results.go`
    引用未定义符号、还留着 `MUTATION-M3` 注释，全仓 `go build ./...` 红了，所有并行会话被牵连
    （谁在那一刻跑全量谁就拿走一条假红）；事后本人还原并承认是流程错。
  - **「窗口很短」不是理由**：别的会话随时可能在那个窗口里跑 `go build ./...` / `go test ./...`；
    窗口长短不由你决定。隔离副本的成本是一行 `worktree add`，被牵连的会话要花几十分钟分辨「这红是不是我的」。
- **分支策略（ODR-067）**：单人自托管维护期**允许直接提交 `main`**。代价是提交前门禁必须自己当闸：
  受影响包的测试 + vet + gofmt 当场跑过、一个 commit 只做一件事、**不得把新红当成既有噪声**（红必须登记在案）。
  **对外贡献（他人开的 PR）与本仓之外的上游（如 `nautilus_trader`）仍走 PR 工作流**，不套用本授权。

### 8.5 任务定义规范（派工给独立 coding agent 的标准）

> 目标：**一个独立 coding agent 拿着一份 task，不需要读其他 task、不需要问人，就能完成并自证。**
> 达不到这条，是 task 没写细——回去补 task，不要怪 agent。

**独立可运行判据**：task + 它显式引用的冻结契约（接口 / 消息 / DB schema / 测试）足以完成并通过验收，
不需要读其他模块实现。（与 [design/kernel/ §5.1 模块边界契约](docs/design/kernel/target-architecture-modular-kernel.md) 同源：那里是模块级，这里是 task 级。）

**必备六字段（缺一不可）**：

| 字段 | 写什么 | 反例 |
|---|---|---|
| **① 目标 Goal** | 一句话、可判定的结果（outcome，不是动作） | 「优化回测」「处理一下数据」 |
| **② 上下文 Context** | 相关 `文件:行号`、现有模式、依赖的**冻结契约**（指向 `pkg/<mod>/interfaces.go` / `pkg/kernel/topics.go` / `contracts/schema.sql`）、为什么做 | 只给一句「在回测里改下」让 agent 猜架构 |
| **③ 要求 Requirements** | 接口签名、数据流、行为清单（具体、可枚举） | 「让它更快」无轴向（latency? 吞吐? 内存?） |
| **④ 约束与非目标** | **明确「不做什么」**（DO NOT CHANGE 清单）——AI 不能推断省略的边界 | 不写非目标，agent 顺手重构了稳定代码 |
| **⑤ 验收 Acceptance** | **可机械执行的判据**：哪条测试通过、哪条破坏验证变红、哪条命令输出什么、文档同步到哪 | 「跑一下看看没问题就行」 |
| **⑥ 边界 Scope** | 只做这一个模块 / 这几个文件；超出即另立 task | 一个 task 塞 3 个模块 |

**派工三律**：
1. **一 task 一 commit**；做不完或发现要改别的，先停下拆 task。
2. **护栏必破坏验证**：凡新增检查 / 测试 / 门禁，必须做「改坏 → 变红 → 还原」，并分清「护栏错」与「脚手架错」。**假护栏比没护栏更糟。**
3. **要正证据，不靠失败**：造「只有 X 成立才能成功」的场景 + 一条反证腿；跑测试前先核验真实环境（库 / 端口 / 数据在不在）。

**推荐工作流**：先写验收测试（讲不清需求 = 还没想好）→ 测试先红 → 再实现转绿 → 破坏验证 → 把「绿 / 红 / 输出」作为完成证据交付。

**禁止的 task 写法**：把综合判断甩给 agent（「根据你的发现修复它」）；缺验收标准；跨多模块 / 多关注点；
假设 agent 知道上下文（不引契约、不给文件:行号）；过度指定实现细节（限定到「接口与行为」即可）。

### 8.6 三道对齐闸门（收口制度，2026-12-01 批准）

> 目的：防「实现了但跑偏」与「零件都在、但没通电」。三道闸门成本递增、触发时机不同，**每道都必须真的执行**，不是口号。
> 追溯链的权威判据是 `tellurion-docs/tools/check_design_trace.py`（**只读调用**，那份脚本归 `tellurion-docs` 仓，本仓不改它）。

**闸门 1 · 每批收口 → 局部回证**

- **触发时机**：每批改动准备提交前（与 §8.4 提交前清单同一次执行）。
- **入口命令**：
  ```bash
  python ../tellurion-docs/tools/check_design_trace.py     # 期望末行：PASS：三层追溯、波次唯一、边方向、引用路径与门禁全部闭合
  ```
  外加一条人工回证（脚本查不出这层对应关系）：本批新增的每条判据（测试名）必须指回某个 `I-`（写在测试注释或 commit message 里），该 `I-` 必须指回某个 `V-`（`tellurion-docs` 的追溯矩阵）。指不回去 ⇒ 说明这条判据在验的不是设计里的东西。
- **不做的后果（已发生过）**：2026-12-01 闸门清单在三份文档里互相矛盾（vision register「冷静期、换手预算与硬边界裁剪」／高层设计「冷静期(含换手 V-35)→硬边界→流动性→熔断」／实现设计「陈旧的预测→冷静期→边界→流动性→熔断」），实现按错的那份写了三周，直到 ADR-046 补篇才收敛。同晚还出现「判据在、但没指回 I」的形态：逐门计数把空状态算成已评估（Q5）、换手门被 e2e helper 预开账遮住（Q3-1）——两条都有测试，却都不红。

**闸门 2 · 每条 vision 主线收口 → 端到端对账**

- **触发时机**：某条 vision 主线（一组 `V-`）的最后一个 `I-` 合入后，宣布「这条线做完」之前。
- **入口命令**：逐项填 [`docs/checklists/vision-mainline-reconciliation.md`](docs/checklists/vision-mainline-reconciliation.md)。六问任一答不出「有」或「有证据」⇒ 这条线不算收口，只能算「零件齐了」。
- **不做的后果（已发生过）**：2026-12-01 闸门链的端点、契约、判据全都齐，但**账本不携带结论字段**，core 根本喂不动闸门；同一晚真栈自醒判据报「未验证」达数小时（8085 上是接线前的镜像），零件看着都在、通电与否没人知道。这类缺口单测永远抓不到，只有端到端对账能抓。

**闸门 3 · 里程碑 → 全量**

- **触发时机**：**S1 出口 / P0 清零 / 真钱之前**，三者任一。
- **入口命令**（三条一起跑，结果贴进里程碑记录）：
  ```bash
  python ../tellurion-docs/tools/check_design_trace.py     # 三层追溯闭合 + 「高层 V 点 / 实现 I 点 / E 判据 / 矩阵行」四个计数
  # 落地率：已实现 I- 数 ÷ 矩阵行数（取上一条输出里的「实现 I 点」与「矩阵行」），低于 100% 必须能逐条说出差在哪
  go test ./... -count=1                                   # 全仓；e2e 环境红单独列，不许混进「已知噪声」
  ```
- **不做的后果（已发生过）**：单批收口都过了，但挂起项与重开条件没人复核——`CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` 这类「唯一生产订单入口零风控」的单靠局部回证发现不了；真钱之前漏一次全量，代价不是返工而是资金。

---

## 9. 行为边界

### Always Do（必须做）
- ✅ 提交后端变更前跑 `go vet ./... && go test ./...`
- ✅ 更改接口或架构时同步文档（Rule 1，见 §10）
- ✅ 新增数据表 / 字段时先确认**数据归属**（§7）— 可重建数据物理唯一于 PG，不落 vault
- ✅ 改动鉴权 / 新增写端点时守住**三态口径**（`pkg/bootstrap.DecideAuthStartup`）：有 `JWT_SECRET` 全闸；无 secret 且未显式声明 + 回环绑定 → 进程起但写面 / 受保护端点 `503 auth_unavailable`、读面公开；无 secret + 显式声明（`AUTH_INSECURE=true` 或 `AUTH_INSECURE_EXPOSURE=loopback-published`）→ 放开且绑定地址不限（容器必须绑 0.0.0.0），启动 WARN 必须写出「写面 / 角色校验无鉴权」+ 绑定地址、非回环点名「已对外暴露」；无 secret 且未声明 + 非回环绑定 → 拒绝启动。**回环豁免只免「启动拒绝」，不免写端点鉴权**——写端点在第二态必须 503，不能 200/400。`AUTH_INSECURE` 只作为显式声明参与启动裁决，不是每请求复查的中间件开关。
- ✅ 保持文档与代码同源：改契约 / 改表 / 改端口 / 改链路时同批更新对应文档（Rule 1）

### Ask First（先问再做）
- ❓ 修改数据库 schema（在 `pkg/storage/postgres.go` 的 `migrationStatements()` 数组末尾追加幂等 DDL —— **不是**在 `migrations/` 加文件）
- ❓ 添加新的 Go 依赖
- ❓ 更改核心接口（`Strategy` 留本仓；契约形状自 2026-10-23 起住在 `tellurion-contracts:domain/`，改它要去那个仓、按它的兼容矩阵走 breaking 评审）
- ❓ 移除或重命名现有 API 端点
- ❓ 修改 `docker-compose.yml` 基础配置
- ❓ 新增数据层 schema 分区（`ingest.raw` / `market.*` / `quant.*`）
- ❓ 让 AI 绕过能力层直连数据库 / 读文件（违反 ADR-023 §2）

### Never Do（绝对不做）
- ❌ **绝不在代码中硬编码 API 密钥、密码或凭据**
- ❌ **绝不绕过评审直接推他人贡献的分支** — 单人维护期本仓可直接提交 `main`（前提与补偿门禁见 §8 规范 3）；上游仓（如 `nautilus_trader`）按各自 `AGENTS.md` 走 PR
- ❌ **绝不修改 `node_modules/`, `dist/`, `.env*` 或自动生成的文件**
- ❌ **绝不生成无法解释的代码**
- ❌ **绝不让同一份数据在两个位置各自存储** — 共享走 `content_hash` 证据坐标，不复制
- ❌ **绝不让 AI 直接摸数据**（读库 / 读文件）— 一律经能力层 MCP 工具（ADR-023 §2）
- ❌ **绝不把「没有密钥」当成「不用鉴权」** —— 无 secret 且未显式放开时必须降级（写面 503），不得让 Middleware / RequireRole 悄悄 `c.Next()`；`auth.Config{}` 是 unavailable，显式放开必须写 `OpenAccess: true`
- ❌ **绝不编写独立的 Report (.md) 文件 — 使用 ODR 替代**（决策记录住 `tellurion-docs:docs/archive/odr/`）

---

## 10. 文档维护

### 文档分类（本仓只留内核自身 + 活跃治理 + 契约）

| 类型 | 位置 | 说明 |
|---|---|---|
| 技术规格 / 架构 / 任务 | `docs/SPEC.md`、`docs/ARCHITECTURE.md`、`docs/TASKS.md` | 本仓三个活跃真相源 |
| 设计集 | `docs/design/` | 内核目标架构、qt-decoupling、构件图 |
| 归档 | `docs/archive/` | 只新增不修改（见 §4 禁区） |
| ADR / ODR / 产品与愿景 | `tellurion-docs:docs/` | 已随文档拆仓迁走，本仓不复制 |

**生命周期**：`Active → Stale（顶部加 ⚠️ 提示）→ Archived（移入 `docs/archive/`，带季度标签）`。
检测到 AGENTS / SPEC / ARCHITECTURE 与代码不符时**主动修**，不要等用户提问。

### Rule 1: Update-on-Change Triggers

| 代码变更 | 要更新的文档 | 更新内容 |
|---|---|---|
| 新增 / 修改 Go API 端点 | `docs/SPEC.md` + `docs/openapi.yaml` | 端点、方法、请求 / 响应 |
| 新增 / 修改数据库表 | `docs/ARCHITECTURE.md` §3 | 表名、列、索引；DDL 只改内联 `migrationStatements()` |
| 新增 / 修改服务端口 | `docs/ARCHITECTURE.md` §1/§6 | 服务拓扑与端口表 |
| 更改 Strategy 接口 | `docs/SPEC.md` + `pkg/strategy/strategy.go` | 签名（两处必须一致） |
| 新增 / 移除 Go 依赖 | 本文 §0「依赖的契约版本」 | tag 与理由 |
| 变更跨仓表依赖 / schema 分区 | `docs/SPEC.md` §数据归属 + 本文 §0 硬规则 3 | 归属、是否可重建、新裁决 |
| 变更 Docker compose 服务 | `docs/ARCHITECTURE.md` §1 | 服务清单与端口 |

### Rule 2 / Rule 3

- **Rule 2（决策记录）**：删除 / 归档文档、审计、文档架构迁移、流程变更 → 在 `tellurion-docs:docs/archive/odr/` 新建 ODR
  并按该仓 ADR.md 索引登记（本仓不维护 ODR 模板副本）。
- **Rule 3（No Report Files）**：绝不创建新的 `*_REPORT.md`。决策类 → ODR；审计发现 → ODR + 直接修受影响的文档；
  迁移记录 → ODR。测试证据按 `CORE-TEST-EVIDENCE-VERSIONED` 走 CI artifact + 仓内摘要。

---

## 11. 文档导航（按需披露）

> 推荐读取顺序：**任务包 → 当前边界（§4）→ 相关目标 / 门禁 → 相关决策 → owner 契约 → 代码与测试**。
> 只展开当前任务需要的章节；历史调查才进 `docs/archive/` 正文，且其内容不是当前事实。

| 文档 | 用途 | 何时读 |
|---|---|---|
| [`docs/SPEC.md`](docs/SPEC.md) | 技术规格：API / 领域模型 / 规范层 schema / Strategy 接口 | 实现端点、写策略、查契约 |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | 服务拓扑 / 数据归属 / DB schema 口径 / 缓存 / v2.0 目标增量 | 理解布局、调试、判断归属 |
| [`docs/TASKS.md`](docs/TASKS.md) | **唯一活跃任务台账**（只装未做的事；已完成移入 `docs/archive/`） | 开工前、收工后 |
| [`docs/design/qt-decoupling/repo-inventory.md`](docs/design/qt-decoupling/repo-inventory.md) | 12 仓仓名与 module path 唯一真相源 | 跨仓改动前 |
| [`docs/design/qt-decoupling/retire-index-2026-11-07.md`](docs/design/qt-decoupling/retire-index-2026-11-07.md) | 七条退役线：删什么、判据、回滚、谁的单 | 判断某对象是否已退役 |
| [`docs/migrations/README.md`](docs/migrations/README.md) | `.sql` 只作历史证据的口径 | 想「加个迁移文件」之前 |
| `tellurion-docs:docs/PRODUCT.md` / `VISION.md` | 顶层产品定义 / 设计原则 | 任何任务开始前、质疑方法时 |
| `tellurion-docs:docs/ADR.md` + `adr/` | 架构决策（Accepted / Superseded 状态以索引为准） | 质疑过往决策、理解理由 |
| `tellurion-docs:docs/TEST.md` | 测试策略、覆盖率目标、T+1 / 涨跌停规格 | 写测试、验正确性 |
| `tellurion-docs:docs/ROADMAP.md` | Sprint / Phase 进度 | 规划、看进度 |
| `tellurion-docs:docs/design/v2-0-target-architecture.md` | 系统 v2.0 目标架构与门禁（**目标，非现状**） | 判断「这是现状还是目标」 |

---

## 12. 会话与任务上下文

多步任务的状态写在 `docs/TASKS.md`（唯一台账），不另建 `.session/` 之类的影子文件。
上下文丢失时用 Standup 格式重置：

```
@AGENTS.md
## Standup
- Completed: <已完成>
- In Progress: <当前工作>
- Blocked: <阻塞项 / 需要谁裁决>
- Next: <下一步>
```

---

## 13. 当前状态（以台账为准）

本文件**不保存状态快照**（覆盖率、审计结论、Phase 进度一抄就腐烂）。需要时只读这两个真相源：

- 未完成项、挂起项与重开条件 → [`docs/TASKS.md`](docs/TASKS.md)
- 路线图 / Phase 里程碑 → `tellurion-docs:docs/ROADMAP.md`

---

## 14. 已知风险与禁区（会真出事的那几条）

| 风险 / 历史坑 | 现在的事实与要求 |
|---|---|
| **Legacy HTML UI 已退役**（[AUD-33]，2026-09-22） | `cmd/analysis/static/` 与全部 HTML 路由已删。**`:8085/` 返回 404 是预期行为**。**不要重新引入** catch-all `/` 或 `/static` 挂载——两个前端会在同一端口悄悄分叉，`cmd/analysis/deps_test.go` 的 `mustNotHave` 会立刻报错 |
| **`LiveEngine` 生产零调用方**（[AUD-34]，裁决保留） | `pkg/trading/engine.go` 的 `LiveEngine` 只被测试覆盖、**从未被真实请求跑过**；活的 `/api/execution/*` 走 `pkg/brokerhttp`，不经过它。**这是被明确接受的风险**：接线到实时行情 / 真实券商之前，先补一条从 HTTP 层真的接一次的集成测试，不要直接上资金 |
| **`factor_cache` 已删表**（`CORE-FACTOR-CACHE-RETIRE` / Migration 066） | 因子值按 ADR-037 在 run 级内存物化。**不得重建该表**，也不得新增写者 |
| **多源冲突无数值仲裁**（ODR-011 残留） | 同 `DataType` 多源返回不同值时仍按「先注册者优先」；数值仲裁留待后续。写侧已不在本仓（`tellurion-data`） |
| **`market.index_daily` 由 core 建表** | 跨 schema 例外，第三轮裁决 ⑰ 已固化，`internal/repoguard/storage_market_tables_retired_test.go` 钉住；其余 `market.*` 在 core 零建表。改它要先改裁决 |
| **`analytics` 指标面冻结引用** | `pkg/backtest/{metrics,reporting}` 只减不增（`internal/repoguard/analytics_impl_freeze_test.go`） |

---

## 附：瘦身登记（2026-11-30）

删掉的内容与去向，避免「信息无声消失」：

| 原章节 | 处置 | 去向 |
|---|---|---|
| §0 各仓长描述 / 契约版本沿革 | 压缩 | 版本现状留 §0；沿革见 `tellurion-contracts` / `tellurion-kit` 的 `docs/TASKS.md` |
| §1 项目概述 / 技术栈 / 服务清单 | 迁移 | `docs/ARCHITECTURE.md` §1 / §6 + `tellurion-docs:docs/PRODUCT.md` |
| §2 架构概览（分层图 / 服务框图 / ADR 表） | 迁移 | `docs/ARCHITECTURE.md` §1 / §2 / §10；ADR 索引 `tellurion-docs:docs/ADR.md` |
| §3 目录树细节 | 压缩 | 完整条目见 `docs/ARCHITECTURE.md` §5 |
| §5 Playwright 命令段 | 删除（过期且与本仓自相矛盾） | 前端命令见 `tellurion-ui:AGENTS.md` |
| §6 前端规范段 | 删除（已随前端迁走） | `tellurion-ui:AGENTS.md` |
| §6 工作类型 / 前置 / 后置动作表 | 删除（通用流程，非本仓约束） | 可执行部分收敛为 §8 执行规范 + §10 Rule 1 |
| §12 会话管理（`.session/task-current.md`） | 删除（该文件不存在） | 台账口径见 §12 / `docs/TASKS.md` |
| §13 当前状态快照 | 删除（2026-06 的覆盖率与 Phase 快照已腐烂） | `docs/TASKS.md` + `tellurion-docs:docs/ROADMAP.md` |
| §14 已知问题长条目（DBT / DATA / ODR-056 / 已修项） | 删除正文，留结论 | 原始记录在 `docs/archive/tasks-archive-2026-11.md` 与 `docs/SPEC.md` 对应节 |
| 附录「快速启动清单」 | 删除（指向已改号的章节） | 现由 §4 + §11 承担 |
| 「关键文件速查」跨仓行 | 迁移 | [`docs/README.md`](docs/README.md) 的跨仓指针表 |

_Last updated: 2026-11-30（文档治理：AGENTS 瘦身 + 补回 §7 / §8 标题；仅文档，未改代码）_
