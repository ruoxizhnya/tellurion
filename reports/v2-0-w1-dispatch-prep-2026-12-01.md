# V2.0 W1 波次派单准备（数据双轨 / 数据目录 / 数据宽度 / 治理·隔夜数据）

- 依据：`tellurion-docs:docs/design/v2-0-implementation-design.md`（2026-11-30 21:59 版，145,320 字节）§2.2 W1 行、§1 V-04/V-05/V-16/V-21/V-31/V-32/V-44、§3 验收矩阵、§0.4 ADR 约束、§0.5 验收规范
- 取证时间：2026-12-01，`C:\Users\ruoxi\Workspace\` 下 12 仓当前工作树
- 本文性质：**派单准备文档**。不改设计文件、不改业务代码、不改任何仓的 `docs/TASKS.md`。所有"命令"均为待派单任务落地后应能执行的命令，本文不执行它们。
- 用途：把 W1 的每条 `I-` 拆成可直接派单的六字段任务包，并把"现在能发 / 必须等 / 必须合并 / 必须先补前置"四类分开。
- **修订（2026-12-01 第二轮）**：三项裁决已落为正式六字段任务——§4 `W1-00`（证据门禁，W1 第 0 号）/ `W1-01`（契约 v0.11.0 一次发版）/ `W1-02`（TimescaleDB 钉版本容器）/ `W1-03`（`parquet-go/parquet-go` + ADR-051）；§6 批次表已按 B0 顺序重排，并明确 **`W1-00` 先于所有 `[R]` 验收**。

---

## 0. 六字段定义（本文统一口径）

| 字段 | 要求 | 判据 |
|---|---|---|
| 目标 | 一段话说清"做完这条，系统多了什么能力" | 不含实现细节、不写"支持 XX"这类不可判措辞 |
| 输入 | 现网已存在的桩：`仓:路径:行` + 已被实测确认的符号 | 路径必须真实存在（`[新建]` 条目写"不存在，需建"） |
| 完成项 | 可枚举、可勾选的 3~7 项 | 每项都能对应到下面验收里的一个具名用例或产物 |
| DO NOT CHANGE | 明确禁止改动的文件/包/口径 | 与 ADR 约束或"同波其它条目边界"冲突时单列 |
| 验收 | 具名用例 + 可执行命令 + 断言 + 产物路径 + 破坏验证 | 按设计 §0.5：`[T]` 单包、`[Q]` 真实 SQL、`[R]` 报告+门禁、`[A]` 文档检查 |
| 边界 | 允许改动的文件/包清单（白名单），包外即越界 | 用于并发派单时切文件域 |

**统一收工门**（每条都适用，后文不再重复）：`go build ./... && go vet ./... && go test ./...` 全绿；一条任务一个 atomic commit；commit 前缀按各仓既有习惯（data `feat(<scope>): DATA-V2-…`、risk `feat(rule): RISK-V2-…`、docs `docs(adr): …`）。**另**：凡属 `[R]`/`[Q]` 的条目，其 `reports/v2/<E-ID>/` 必须同时产出证据文件与非空 `mutation.log`（由 `W1-00` 门禁 R-B 强制，缺一即红）。

---

## 1. 计数订正（先对齐再派单）

| 项 | 文档 | 口述 | 本文采用 |
|---|---|---|---|
| W1 `I-` 条目数 | **28** | 36 | 28 |
| W1 串行组 | 10 组（①~⑩） | — | 10 组 |
| 涉及仓 | data 25 / risk 2 / docs 1 | — | 同左 |

逐条核对（文档 §2.2 W1 行原文）：

| 组 | 条目 | 数 | 主仓 |
|---|---|---|---|
| ① | `I-V04.P1` | 1 | data |
| ② | `I-V04.P2` | 1 | data |
| ③ | `I-V04.P4` / `P5` / `P6` | 3 | data |
| ④ | `I-V21.P1` / `P2` / `P3` | 3 | data |
| ⑤ | `I-V21.P4` / `P5` / `P6` | 3 | data |
| ⑥ | `I-V05.P1` / `P2` / `P4` / `P5` / `P6` | 5 | data |
| ⑦ | `I-V16.P1` ~ `P6` | 6 | data 5 + docs 1（`P6`=ADR-050） |
| ⑧ | `I-V31.P1` / `P2` | 2 | data 1 + risk 1（`P2` 同改 contracts） |
| ⑨ | `I-V32.P1` / `P2` | 2 | data 1 + risk 1（`P2` 同改 contracts） |
| ⑩ | `I-V44.P1` / `P2` | 2 | data（与 `I-V04.P1/P2` 同一实现，不重复建设） |
| 合计 | | **28** | data 25 / risk 2 / docs 1 |

> 口述 36 与文档 28 的差 8 条，最接近的解释是把 W1 出口所依赖的 W0 条目也算了进去（W0 中 data/core 相关的 `I-V23.P1/P2`、`I-V30.P1/P2`、`I-V28.P1/P2` 等）。本文按文档实际 28 条落单，W0 依赖单列在 §2.2 与每条"前置"字段，避免同一条被派两次。

---

## 2. 取证快照（2026-12-01，实测）

### 2.1 目标仓当前状态

| 仓 | 分支/工作树 | 与 W1 相关的实测结论 |
|---|---|---|
| `tellurion-data` | `main`，**13 个文件未提交** | `internal/{lake,timescale,catalog}` 三目录**均不存在**；`internal/serving/export.go:22` 只有 `exportFormatJSON`，`normalizeExportFormat`(:87) 非 json 一律拒；`internal/serving/version.go:37` 有 `DataVersion`；`dataset.go:112` 有 `snapshotInput`；`internal/evidence/evidence.go:88` 有 `CanonicalHash`；`internal/store/availability.go:89` 已落 `PITGate`；`internal/ingest/gate.go` 只有 `GatePoints`(:91)；`internal/schema/market.go` 只有 `MarketStatements()`(:12)；`internal/schema/visible_at.go:108` 有 `GateClass`；`migrations/` 只有 `0001_x1d_set_schema*`；`internal/repoguard` 仅 2 个测试，**无 `TestV2Evidence`**；**无 `reports/` 目录** |
| `tellurion`（core） | `main`，**W0 在飞的未跟踪文件** | `pkg/{state,feature,decision}` 已出现（`decision` 仅 `intent_test.go`/`model_test.go`，属 TDD 红相）；`pkg/marketdata/marketbar_assembly*.go`、`pkg/strategy/kernel*.go`、`manifest.go` 未跟踪；`go.mod`/`go.sum` 未提交；`e2e/v2` **不存在**；`reports/v2` **不存在**；`internal/repoguard` 40 个测试中**无 `TestV2Evidence`** |
| `tellurion-contracts` | `main`，工作树干净，最新 `4ea4dc5` | W0 契约增量已提交（`e2f8b7f` V-28/V-18/V-19/V-23/V-02/V-29/V-33）；`risk/snapshot.go` 已有 `RuleTypeParameterBounds`（V-33.P2 已落）；**无 `governance_blacklist` / `overnight_budget`**；`domain/feature.go`、`domain/market/{marketbar,event,unit}.go` 已存在；已有 `reports/v2/{E-V01-1,E-V28-1,E-V29-3,E-V33-4}/mutation.log`；**最新 tag 仍是 `v0.10.0`** |
| `tellurion-risk` | `main`，工作树干净 | `internal/rule/` 只有 `ddl/errors/hash/model/params/seed/service/snapshot/store`，**无 `blacklist.go` / `overnight.go`**；`params.go:43` 是 `paramsByType` 冻结词典；`model.go:17` 直接 `type RuleType = contractsrisk.RuleType`；`internal/event` 存在 |
| `tellurion-docs` | — | `docs/adr/` 最大编号 **ADR-049**，**无 ADR-050**；`tools/check_{doc_links,doc_counts,design_trace}.py` 齐全 |

### 2.2 W0 正在施工的改动（按仓逐文件）——W1 必须先避让的现场

**data（已修改、未提交，属 W0 的 `I-V23.P1` / `I-V30.P1/P2` 施工面）**

```
internal/httpapi/legacy_read_test.go
internal/httpapi/server_test.go
internal/normalize/pit.go            ← V-16.P4 目标文件
internal/schema/schema_test.go       ← V-16.* 测试会挤进同包
internal/schema/visible_at.go        ← V-23.P1 施工现场
internal/serving/aggregator.go
internal/serving/aggregator_test.go
internal/serving/errors.go
internal/serving/export.go           ← V-04.P5 / V-21.P2 目标文件
internal/serving/ports.go
internal/store/availability.go       ← V-21.P4 目标文件
internal/store/bars.go               ← V-30.P1 施工现场
internal/store/store_test.go
（另有 cov.base.txt / coverage / test.base.log 三个未跟踪产物）
```

**core（未跟踪，属 W0 的 `V-28/V-18/V-19/V-10/V-23/V-02/V-03/V-29` 施工面）**

```
pkg/decision/{intent_test.go,model_test.go}
pkg/feature/{map.go,map_test.go}
pkg/state/{model,transition,infoset,*_test}.go
pkg/marketdata/marketbar_assembly{,_test}.go
pkg/strategy/{kernel,kernel_adapters,kernel_test,manifest}.go
go.mod / go.sum
```

**contracts**：W0 已提交但**未打新 tag**（`v0.10.0` 之后只有 `7c043af`/`4ea4dc5` 两个提交）。core 已 pin 伪版本 `v0.10.1-0.20261130205822-7c043af2db58`；**data 与 risk 仍 pin `v0.10.0`**。

### 2.3 环境与依赖现状（决定 W1 能不能真验收）

| 项 | 实测 | 影响 | 裁决 / 对应任务 |
|---|---|---|---|
| TimescaleDB | 本机为原生 Windows PostgreSQL 16.15（`docker-compose.yml:33-35` 注释明确"无 TimescaleDB"），仅 Warn；隔离栈 `tellurion-next-pg-1` 占 15432、`tellurion-realauth-pg-1` 占 55432 | `I-V04.P2`、`I-V44.P2` 的 `[Q]` 验收（`pg_extension`/`hypertables`/`EXPLAIN`）**当前无法真跑** | **已裁决 → W1-02**：钉版本容器（`127.0.0.1:15433`、独立卷/网络，boundary 标"本地验证用、不是生产拓扑"） |
| parquet/arrow | data `go.mod` 零命中；`%USERPROFILE%\go\pkg\mod` 无 `parquet`/`arrow` 缓存 | `I-V04.P1` 需先引依赖（联网）并定选型 | **已裁决 → W1-03**：`parquet-go/parquet-go`（否 arrow-go），版本钉死 + ADR-051 |
| `reports/v2` 骨架 | data 无 `reports/`；core 有 `reports/` 但无 `v2/`；contracts 已有 `reports/v2/<E>/mutation.log` 先例 | W1 的 `[R]` 产物无落点；需先立骨架 | **→ W1-00**：三仓建 `reports/v2/` + `COVERAGE.md` |
| `TestV2Evidence` 门禁 | 三仓实测均**不存在** | `go test ./internal/repoguard -run TestV2Evidence -v` **会以"无匹配用例"exit 0**，等于空跑变绿——这是 W1 全部 `[R]` 验收的**系统性假绿风险** | **→ W1-00**（W1 第 0 号）：空目录/缺产物必须红，不许空过 |

---

## 3. 派单总表（按仓分组）

状态列含义：`可发` = 前置已满足且不与在飞文件碰撞；`待前置` = 等 §4 的 F0 项；`等 W0` = 与 §2.2 在飞文件同文件；`须合并` = 与同波其它条目同文件，必须并成一个工作包。

### 3.1 data 仓（25 条）

| # | 建议任务 ID | I- 映射 | 前置（W0/W1） | 碰撞 | 状态 |
|---|---|---|---|---|---|
| D-01 | `DATA-V2-W1-LAKE-PARQUET` | I-V04.P1 | W0 无；需 W1-03（ADR-051 钉版） | 无 | 待前置 |
| D-02 | `DATA-V2-W1-HYPERTABLE-BOOT` | I-V04.P2 | W0 无；需 W1-02（timescale 容器） | 无 | 待前置 |
| D-03 | `DATA-V2-W1-DATASET-IDENTITY` | I-V04.P4 + I-V21.P1 | D-01 | **F-3 同文件（serving）** | 须合并 |
| D-04 | `DATA-V2-W1-PARQUET-EXPORT` | I-V04.P5 + I-V21.P2 | D-01、D-03 | **F-4 同文件 `export.go`**；**在飞 `export.go`** | 等 W0 |
| D-05 | `DATA-V2-W1-LAKE-LIFECYCLE` | I-V04.P6 + I-V21.P6 | D-01、D-03 | **F-2 同文件 `lake/lifecycle.go`** | 须合并 |
| D-06 | `DATA-V2-W1-PROMOTION-PATH` | I-V21.P3 | D-03 | 与 D-03 同文件 `dataset.go` → 串行在 D-03 后 | 待前置 |
| D-07 | `DATA-V2-W1-CONSISTENCY-AUDIT` | I-V21.P4 | D-03、D-05 | **在飞 `store/availability.go`** | 等 W0 |
| D-08 | `DATA-V2-W1-SNAPSHOT-FALLBACK` | I-V21.P5 | D-03、D-06 | 无 | 待前置 |
| D-09 | `DATA-V2-W1-CATALOG-MATRIX` | I-V05.P1 | W0 无 | 新建包，无 | 可发 |
| D-10 | `DATA-V2-W1-CATALOG-TIER` | I-V05.P2 | D-09 | 同包不同文件 | 可发 |
| D-11 | `DATA-V2-W1-COST-LEDGER` | I-V05.P4 | D-09 | 同包不同文件 | 可发 |
| D-12 | `DATA-V2-W1-DUAL-SOURCE-RECONCILE` | I-V05.P5 | D-09 | 同包 `normalize/`（在飞 `pit.go`） | 等 W0（可提前写新文件） |
| D-13 | `DATA-V2-W1-QUALITY-GATE` | I-V05.P6 | D-09 | **F-5 同文件 `ingest/gate.go`（与 D-17）** | 须合并 |
| D-14 | `DATA-V2-W1-CONTRACT-MODEL` | I-V16.P1 | D-02（设计边 `I-V04.P2→I-V16.P1`） | 同包 `schema/`（在飞 `visible_at.go`） | 等 W0 |
| D-15 | `DATA-V2-W1-WIDTH-BACKFILL` | I-V16.P2 | D-14 | **F-6 同文件 `schema/market.go`（与 D-21）** | 须合并 |
| D-16 | `DATA-V2-W1-NEW-ASSET-DECL` | I-V16.P3 | D-14 | 新建 declarations，无 | 待前置 |
| D-17 | `DATA-V2-W1-SLO-WIDTH` | I-V16.P5 | D-09、D-15 | **F-5 同文件 `ingest/gate.go`（与 D-13）** | 须合并 |
| D-18 | `DATA-V2-W1-PIT-CONTRACT` | I-V16.P4 | D-14 | **在飞 `normalize/pit.go`** | 等 W0 |
| D-19 | `DATA-V2-W1-GOVERNANCE-SOURCE` | I-V31.P1 | D-18（设计边 `I-V16.P4→I-V31.P1`） | 新建 `declarations_governance.go`，无 | 待前置 |
| D-20 | `DATA-V2-W1-OVERNIGHT-SOURCE` | I-V32.P1 | 无（`I-V33.P2` 已落） | **F-6 同文件 `schema/market.go`（与 D-15）** | 须合并 |
| D-21 | `DATA-V2-W1-V1-LAKE-EVIDENCE` | I-V44.P1 | D-01、D-03、D-09 | 无（证据类） | 待前置 |
| D-22 | `DATA-V2-W1-V1-WIDE-EVIDENCE` | I-V44.P2 | D-02、D-03 | 无（证据类）；需 W1-02 | 待前置 |

> data 的 22 个工作包覆盖 25 条 `I-`（D-03/D-04/D-05/D-13/D-15 各含 2 条）。

### 3.2 risk 仓（2 条）＋ contracts 协同

| # | 建议任务 ID | I- 映射 | 前置（W0） | 碰撞 | 状态 |
|---|---|---|---|---|---|
| R-01 | `RISK-V2-W1-RULE-CONTRACT-EXT`（**含契约半边**，不另立 R-02） | I-V31.P2 + I-V32.P2 | W0 `I-V33.P2`（已落，仅需契约发版） | **F-1 两条互撞同一文件** | 须合并；且待 W1-01 |

> 契约侧改动（`contracts/risk/snapshot.go`）与 risk 侧改动必须**同一个工作包、同一条任务链**完成，否则会出现"契约定型了但没人发 tag / risk 读了未发版的形状"的悬空态。发 tag 动作归 W1-01。

### 3.3 docs 仓（1 条）

| # | 建议任务 ID | I- 映射 | 前置 | 碰撞 | 状态 |
|---|---|---|---|---|---|
| A-01 | `ADR-050-CONTRACT-DATA-MODEL` | I-V16.P6 | D-14 的模型形状定稿（可先行起草，Accepted 才施工） | 无 | 可发 |

### 3.4 汇总

| 状态 | 工作包数 | 覆盖 `I-` 数 |
|---|---|---|
| 可发 | 4（D-09/D-10/D-11/A-01） | 4 |
| 待前置 | 9（D-06/D-08/D-16/D-19/D-20/D-21/D-22 + D-01/D-02 待 F0） | 9 |
| 须合并 | 5（D-03/D-05/D-13/D-15/R-01） | 10 |
| 等 W0 | 5（D-04/D-07/D-12/D-14/D-18） | 5 |
| 合计 | 23 个工作包（data 21 + risk 1 + docs 1；D-17 并入 D-13 不单独计） | **28 条 `I-` 全覆盖** |

**另加 B0 前置 4 个工作包**（不覆盖任何 `I-`，但门禁全部 W1 验收）：`W1-00` 证据门禁（三仓）、`W1-01` 契约 v0.11.0、`W1-02` TimescaleDB 容器、`W1-03` parquet-go 选型 + ADR-051。见 §4。

---

## 4. B0 前置任务（四项已裁决，落为六字段正式单）

> **顺序硬约束**：`W1-00`（证据门禁）**必须先于 W1 所有 `[R]` 类验收**落地并通过破坏验证；`W1-01`/`W1-02`/`W1-03` 三者互不依赖，可并行。
> 即 B0 内部顺序：`W1-00` →（`W1-01` ∥ `W1-02` ∥ `W1-03`）。

### W1-00 · `W1-00-EVIDENCE-GATE` ＝ F0-1（W1 第 0 号任务，阻断性）

- **目标**：让 `[R]` 类验收真正可失败——core / data / risk 三仓各有门禁读取本仓 `reports/v2/`，**没有证据文件时必须红**（空目录即失败），不允许"无匹配用例 exit 0"空过。
- **输入**：
  - core：`internal/repoguard/`（40 个测试，纯测试守卫包先例，如 `ci_test_evidence_test.go`）；
  - data：`internal/repoguard/{guard.go,guard_test.go}`（已有静态护栏包，需读 `reports/` 的辅助函数）；**data 当前无 `reports/` 目录**；
  - risk：**无 `internal/repoguard`**（实测 `internal/` 仅 `breaker/event/httpapi/pgstore/rule`）→ 需新建；
  - contracts 先例：`reports/v2/{E-V01-1,E-V28-1,E-V29-3,E-V33-4}/mutation.log`（格式参照，勿改动）。
- **完成项**：
  1. 三仓各建 `reports/v2/`；根下放 `COVERAGE.md`（登记本仓承担的 E-ID 清单）；
  2. core `internal/repoguard/v2_evidence_test.go`、data 同名文件、risk 新建 `internal/repoguard/`（仅测试包）各实现同一套四条规则：
     - **R-A**：`reports/v2/COVERAGE.md` 必须存在，否则红；
     - **R-B**：`COVERAGE.md` 登记的每个 E-ID 必须有目录，且含**至少一个** `*.md`/`*.csv`/`metrics.json`（文件内须出现该 E-ID 字样）**与非空** `mutation.log`，否则红；
     - **R-C**：`COVERAGE.md` 声明 `none` 时必须在同文件写明理由，且该仓不得存在任何 `reports/v2/E-*` 目录（防"写了证据却没登记"）；
     - **R-D**：存在 `reports/v2/E-*` 目录但缺产物 ⇒ 恒红（空目录即失败）。
  3. 未覆盖必须留证：允许 `reports/v2/<E-ID>/UNCOVERED.md` 替代产物，但必须含"原因 + 重开条件"两段，否则红；
  4. W1 期 `COVERAGE.md` **只登记报告/查询类（`[R]`/`[Q]`）**，纯 `[T]` 单测类不入清单（它们由 `go test -run` 自身守护）：
     - data = `E-V04-3,E-V05-1,E-V05-3,E-V16-1,E-V21-2,E-V44-1`（6 项）；
     - risk = `E-V32-1`（1 项）；
     - core = `none` + 理由（W1 无 core 产物类验收，W2 起改登记）。
- **DO NOT CHANGE**：core `internal/repoguard` 既有 40 个测试的任何断言；contracts 既有 `reports/v2/*/mutation.log`；不改各仓 `docs/TASKS.md`；**不得**把门禁写成"只扫已存在目录"（那样空目录会空过，正是本任务要修的病）。
- **验收**：
  - `go test ./internal/repoguard -run TestV2Evidence -v`（core / data / risk 各跑一次）→ 初次落地时 data 应**红**（6 个 E 尚无产物）→ 用 `UNCOVERED.md` 逐个声明后转绿；risk 同理（`E-V32-1`）；core 在 `none` + 理由下绿。
  - **破坏验证（必做，三条）**：① 删除 `reports/v2/E-V05-1/` 整个目录 → 红；② 把 `report.md` 清空 → 红；③ 删掉 `COVERAGE.md` 一行 → 红；三次均逐字节还原后必须复绿，日志入 `reports/v2/E-V05-1/mutation.log`。
  - 断言细节：门禁输出必须列出"缺失的 E-ID 列表"（不是泛泛 fail）。
- **边界**：`core:internal/repoguard/v2_evidence_test.go`、`data:internal/repoguard/v2_evidence_test.go`、`risk:internal/repoguard/{doc.go,evidence_test.go}`、三仓 `reports/v2/**`。**不得**改任何生产代码。
- **顺序约束**：本任务未完成前，§7/§8 中所有 `[R]` 验收（D-07、D-09、D-11、D-13、D-19、D-20、D-21、D-22、R-01 的报告腿）不得声称通过。

### W1-01 · `CONTRACTS-V2-W1-01-CONTRACT-RELEASE` ＝ F0-2（裁决：一次发 v0.11.0）

- **目标**：契约仓**一次**发出 `v0.11.0`，把 `parameter_bounds` + `governance_blacklist` + `overnight_budget` 三族与 R-01 的改动一起发；7 个 pin 仓同步升版，并用既有 hash 向量证明历史结果**一字未变**。
- **输入**：
  - contracts：`risk/snapshot.go:41 DomainSnapshotHash = "tellurion.risk_snapshot_hash.v1"`、`:54 RuleType`、`:73 ruleTypes`、`:169 snapshotHash`（帧结构冻结）；
  - 既有向量：`risk/snapshot_test.go:43 TestGoldenVector_SnapshotHash`（`want = 14ecab865bebaef54052354b63caa5d351f533ab112e1a29a9dcad3707955c5b`）、`:308 TestFrozenLiterals`、`:147 TestSnapshotHash_Rejections`；
  - 发版机制先例：`CHANGELOG.md`（`v0.10.0` 条目写明 pin 链顺序 data → agent → core）、`docs/API.md` §4、`docs/api-surface.txt`；
  - 当前 pin：core `v0.10.1-0.20261130205822-7c043af2db58`、agent `v0.10.1-0.20261130194245-2fb395f6acee`、broker/data/orchestration/risk/strategy 均 `v0.10.0`。
- **完成项**：
  1. `risk/snapshot.go` 三族齐备（`parameter_bounds` 已在 `7c043af`，需确认进 tag）+ `docs/API.md` §4 与 `docs/api-surface.txt` 同步；
  2. `CHANGELOG.md` 增 `[v0.11.0]` 条目：三族、下游影响、pin 链顺序；
  3. tag `v0.11.0` 推 origin（`git tag -a` + `git push origin v0.11.0`）；
  4. 7 仓按链升版：`data → agent → core`（沿用 CHANGELOG 约定）+ `risk / broker / orchestration / strategy` 各自独立提交；core/agent 由伪版本改为 `v0.11.0` 正式 tag；
  5. 证据：`reports/v2/E-V31-1/hash-vector.md`（升级前后向量对照 + 逐仓 `go build` 结果）。
- **DO NOT CHANGE**：
  - `DomainSnapshotHash` 常量值（改 = 全历史 `risk_rules_hash` 作废）；
  - `TestGoldenVector_SnapshotHash` 的 `want` 字面量（**它就是"历史结果不变"的判据**；改它等于承认历史不可比）；
  - `snapshotHash` 的编码帧结构与 `canonicalParams` 规范化；
  - 旧四类规则语义、`ValidateScope` 行为、`MaxParamsBytes`（64<<10）与 `engine/abi.go` 的 4096 不被"统一"。
- **验收**：
  - contracts：`go test ./risk -run 'TestGoldenVector_SnapshotHash|TestFrozenLiterals|TestSnapshotHash_Rejections|TestSentinelsStayDistinct' -v` 全绿；`git diff --stat` 断言 `snapshot_test.go` 的 `want` 行**零改动**；
  - `git tag --list "v0.11.0"` 非空；`git ls-remote --tags origin v0.11.0` 有值；
  - 7 仓：`go mod graph | Select-String "tellurion-contracts@v0.11.0"` 每仓均有命中；各仓 `go build ./... && go vet ./... && go test ./...` 绿；
  - **历史不变三探针**：core `go test ./pkg/backtest -run TestRunSpecHash -v`（`run_spec_hash` 口径不变）、data `go test ./internal/serving -run TestDatasetIdentity -v`、risk `go test ./internal/rule -run TestParameterBounds -v`；
  - **破坏验证**：把 `DomainSnapshotHash` 临时改成 `v2` → golden 必须红；逐字节还原后复绿，日志入 `reports/v2/E-V33-4/mutation.log`。
- **边界**：contracts `risk/snapshot.go` + `docs/{API.md,api-surface.txt,CHANGELOG.md}` + `reports/v2/**`；消费仓仅 `go.mod`/`go.sum`（**禁止**提交 `replace`、`go.work`、`go.work.sum`）。
- **顺序约束**：必须先有 R-01 的**契约半边**合入 main（三族齐备），才能打 tag；R-01 的 risk 侧解析提交排在本次 bump 之后。

### W1-02 · `V2-W1-02-TIMESCALE-VERIFY` ＝ F0-3（裁决：钉版本容器）

- **目标**：在隔离栈里加一个**固定版本**的 TimescaleDB 容器，作为 `E-V04-3` / `E-V44-1`（宽表腿）的唯一验证载体；宿主原生 PG16 保持原样只服务其它用途，不与任何既有栈共用端口/卷/网络。
- **输入**：
  - 既有栈实测：`tellurion-next-pg-1`（`postgres:16-alpine`，`127.0.0.1:15432->5432`，网络 `tellurion-next_default`）、`tellurion-realauth-pg-1`（`55432`）、宿主原生 PG16 在 `5432`（`docker-compose.yml:33-35` 明确"无 TimescaleDB"）；
  - `tellurion/deploy/` 已存在；`tools/local-stack.sh` 是既有栈脚本（**不改**）。
- **完成项**：
  1. 新增 `deploy/timescale-verify/docker-compose.yml`：`name: tellurion-timescale`；service `timescale`；`image: timescale/timescaledb:<pinned>-pg16`（首选 `2.17.2-pg16`，落地前用 `docker manifest inspect` 实测存在；不存在则降至最近的 `2.x-pg16` 并记录实际值）；`ports: ["127.0.0.1:15433:5432"]`；`volumes: [timescale-verify-pgdata:/var/lib/postgresql/data]`；`healthcheck: pg_isready`；
  2. `deploy/timescale-verify/pin.txt`：镜像 tag + `RepoDigest`（`docker inspect --format '{{index .RepoDigests 0}}'`）+ 记录日期；
  3. `deploy/timescale-verify/README.md`：三条边界（①本地验证用、不是生产拓扑；②仅供 V2 证据采集；③宿主 PG16 不改），并写 `export TIMESCALE_VERIFY_DSN=postgres://postgres:postgres@127.0.0.1:15433/postgres?sslmode=disable`；
  4. `tools/verify-timescale.sh`：一条命令起栈 + 断言扩展版本 + 打印 DSN（可复跑）。
- **DO NOT CHANGE**：`docker-compose.yml` 主文件与 `tools/local-stack.sh`（不往主栈加 profile）；`tellurion-next` / `tellurion-realauth` 两个 project 的任何文件与卷；宿主原生 PG16 的数据目录与配置；不改 data 任何代码（DSN 只作为环境变量）。
- **验收**：
  - `docker compose -f deploy/timescale-verify/docker-compose.yml up -d` 后 `ps` 显示 `healthy`；
  - `docker inspect --format '{{index .RepoDigests 0}}' <容器>` 与 `pin.txt` 第二行**逐字节相同**（钉版本可证）；
  - `docker port <容器>` → 仅 `127.0.0.1:15433`；`docker ps` 中 **15432/55432/5432 无新增占用**；
  - `docker inspect -f '{{range .Mounts}}{{.Name}} {{end}}' <容器>` → 卷名以 `tellurion-timescale_` 开头，**不含** `tellurion-next`；
  - `docker inspect -f '{{range $k,$v := .NetworkSettings.Networks}}{{$k}} {{end}}' <容器>` → 不含 `tellurion-next_default`；
  - `psql "$TIMESCALE_VERIFY_DSN" -c "select extname,extversion from pg_extension where extname='timescaledb'"` → 1 行且版本与 `pin.txt` 一致；
  - 停栈（`down`）后 `psql -h 127.0.0.1 -p 5432 -c "select 1"` 仍成功（宿主 PG16 未受影响）；
  - 文档断言：`Select-String deploy/timescale-verify/README.md -Pattern "本地验证用"` 有命中。
- **边界**：仅 `deploy/timescale-verify/**` + `tools/verify-timescale.sh`（新增）。
- **顺序约束**：必须先于 D-02（`I-V04.P2`）与 D-22（`I-V44.P2`）派发；未就绪前这两条只能标"未覆盖"，**不得**用原生 PG 分区表充当证据（ADR-047 D1/D7）。

### W1-03 · `V2-W1-03-PARQUET-VENDOR` ＝ F0-4（裁决：`parquet-go/parquet-go`，配 ADR-051）

- **目标**：把文件湖的列式依赖钉死为 `parquet-go/parquet-go`（不用 arrow-go），并用一条 Accepted ADR 记录选型、被否方案与**可证伪**的 mmap 验收阈值；依赖版本一经钉死，升级须新 ADR。
- **输入**：设计 `I-V04.P1` 要求"Parquet/Arrow（含 mmap 零拷贝）"；data `go.mod` 现零命中 parquet/arrow，本地 module cache 无缓存（需联网拉取）；ADR 编号现状：`docs/adr/` 最大 **ADR-049**，050 归 A-01（合约数据模型）→ 本条用 **ADR-051**。
- **完成项**：
  1. docs：`docs/adr/adr-051-parquet-lake-vendor.md`，`Status: Accepted`；正文含：选定 `parquet-go/parquet-go` 与钉死版本号；被否 `apache/arrow-go` 及理由（Go 侧 mmap 无优势 + 依赖面大）；可证伪验收（下述阈值）；升级规则（换版本 = 新 ADR）；
  2. data：`go.mod` 引入 `github.com/parquet-go/parquet-go v<pinned>`，`go mod tidy`，`go.sum` 入库；版本号与 ADR 正文**逐字节一致**；
  3. `reports/v2/E-V04-1/vendor.md`：记录版本、`go list -m` 输出、拉取来源。
- **DO NOT CHANGE**：不改 `internal/lake` 任何代码（实现归 D-01）；不引入 `apache/arrow-go` 或任何第二列式库；不改 `internal/serving`；ADR-044~050 不动。
- **验收**：
  - docs：`python tools/check_doc_links.py` 退出码 0；ADR 头 `Status: Accepted`；
  - data：`go list -m github.com/parquet-go/parquet-go` 输出含 ADR 所钉版本；`go list -m all | Select-String "arrow"` **无命中**（证明未混入被否方案）；
  - 一致性断言：`Select-String docs/adr/adr-051-*.md -Pattern "parquet-go/parquet-go v"` 的版本串与 data `go.mod` 该行**完全相同**（可用脚本比对，失败即红）；
  - 阈值（由 D-01 落地时执行、本条只登记）：`go test ./internal/lake -bench BenchmarkMmapRead -benchmem -run '^$'` 产物 `reports/v2/E-V04-1/bench-mmap.txt`，断言「mmap 读 `B/op` < 堆读同数据集 `B/op` 的 50%」，达不到则该 ADR 的 mmap 零拷贝主张视为**被证伪**，须回退为"堆读 + 页缓存"并在 ADR 记否定结论。
- **边界**：`docs:docs/adr/adr-051-*.md`（+ 索引登记行）、`data:go.mod`、`data:go.sum`、`data:reports/v2/E-V04-1/vendor.md`。
- **顺序约束**：ADR Accepted 是 D-01 的开工前提；D-01 的 `TestMmapEquivalence` 与 `BenchmarkMmapRead` 以本 ADR 的阈值为判据。

---


## 5. W1 内部同文件碰撞（必须在派单前合并或串行）

| ID | 碰撞内容 | 冲突双方 | 处置建议 |
|---|---|---|---|
| **F-1** | 同一文件、同一词典、两个族 | `I-V31.P2`（`governance_blacklist`）与 `I-V32.P2`（`overnight_budget`）都要改 `contracts/risk/snapshot.go` 的 `ruleTypes` 与 risk `internal/rule/params.go:43` 的 `paramsByType` | **并成 R-01 一个工作包、两个族一次落**；契约一次提交、一次打 tag。分两次发必然互相 rebase |
| **F-2** | `data/internal/lake/lifecycle.go` 被两条重复认领 | `I-V04.P6`（保留/压缩/归档）与 `I-V21.P6`（归档不丢身份） | 合并为 D-05，验收并列 `TestLifecycle` + `TestArchiveIdentity` |
| **F-3** | `data/internal/serving/{version.go,dataset.go}` 双重身份口径 | `I-V04.P4`（统一 `dataset_snapshot_hash`）与 `I-V21.P1`（输出 `DatasetIdentity`） | 合并为 D-03，一个 `DatasetIdentity` 结构同时满足两条；验收并列 `TestDatasetIdentity` + `TestIdentity` |
| **F-4** | `data/internal/serving/export.go` 两条都要加 Parquet 分支 | `I-V04.P5`（导出 Parquet）与 `I-V21.P2`（双向导出 + lake） | 合并为 D-04；**并且**该文件当前在飞（见 §2.2），必须等 W0 落 |
| **F-5** | `data/internal/ingest/gate.go` 两条都要扩"五项" | `I-V05.P6`（缺失率/异常/时间戳单调/复权一致/跨源一致）与 `I-V16.P5`（覆盖率/延迟/缺失/异常） | 合并为 D-13；把两套指标写成一张统一检查表，避免两个 `Gate` 类型并存 |
| **F-6** | `data/internal/schema/market.go` 两条都要加表/字段 | `I-V16.P2`（两融/解禁/质押/ETF 份额）与 `I-V32.P1`（USD/CNH、US10Y、A50、VIX 指标表） | 合并为 D-15/D-20 的**同批串行**：先 D-15 后 D-20，同一人连做，禁止并行 |

---

## 6. 建议派发批次

> 组间可并行、组内串行（设计 §2.2 原意）；同文件一律串行或合并。

| 批次 | 内容 | 并行边界 | 出口 |
|---|---|---|---|
| B0（前置，已裁决） | **W1-00 证据门禁（第 0 号，先做）**；W1-01 契约 v0.11.0 发版 + 7 仓 bump；W1-02 TimescaleDB 钉版本容器；W1-03 parquet-go 选型 + ADR-051 | `W1-00` 先行；之后 `W1-01 ∥ W1-02 ∥ W1-03` | 门禁在空目录/缺产物时**真红**；`v0.11.0` tag 已推且 golden 向量未变；timescale 容器 healthy 且端口/卷/网络与 `tellurion-next` 隔离；ADR-051 Accepted 且 data go.mod 版本与之一致 |
| B1（可发，不碰在飞文件） | D-09、D-10、D-11（catalog 新建包）、A-01（ADR-050 起草） | D-09→D-10→D-11 组内串行；A-01 独立 | 24 项矩阵首版 CSV；tier/cost 可用；ADR-050 有 Draft |
| B2（地基，需 W1-02/W1-03） | D-01（lake 基座）、D-02（hypertable 启动校验）、D-13（统一质量门，独立于前两者） | D-01 ∥ D-02 ∥ D-13 | Parquet 往返 hash 稳定；扩展缺失 fail-closed；7 项质量门可失败 |
| B3（双轨与身份，需 B2） | D-03、D-05、D-06、D-08 | D-03→D-06；D-05 需 D-03；D-08 需 D-03/D-06 | `dataset_snapshot_hash` 两态一致；转正/回退/归档身份不丢 |
| B4（等 W0 工作树干净） | D-04、D-07、D-12、D-14、D-18 | 各自独立（同包串行） | 导出双向；一致性抽检；PIT 三时间；合约模型 |
| B5（宽度与声明，需 D-14） | D-15 → D-20（同文件串行）、D-16（新资产声明） | D-15→D-20 串行；D-16 可与 D-15 并行（不同文件） | 宽度矩阵 CSV；隔夜四指标；四类新资产声明 |
| B6（证据与契约族） | R-01（risk 侧解析，需 W1-01 已发版）、D-19（需 D-18）、D-21、D-22（需 B2/B3 与 W1-02） | R-01 单包串行；D-19 独立；D-21/D-22 只出证据 | 两族规则可解析且 fail-closed；`reports/v2/E-V44-1/` 含湖/宽表真实证据 |

> 表中"需 D-xx"均为**同仓文件级**依赖；跨仓出现在 W1-01（contracts→7 仓）、W1-03（docs→data）、R-01（contracts+risk）、A-01（docs）。
> **B0 内部顺序**：`W1-00 →（W1-01 ∥ W1-02 ∥ W1-03）`。`W1-00` 未完成时，任何 `[R]` 验收（D-07/D-09/D-11/D-13/D-19/D-20/D-21/D-22 的报告腿与 R-01 的报告腿）一律不得声称通过。
> **R-01 拆两步**：step1 = 契约半边（三族齐备，提交在 contracts main）**必须早于 W1-01 打 tag**，因此在 B0 内执行；step2 = risk 侧解析与 `paramsByType` 词条，在 W1-01 bump 完成后于 B6 执行。两步同属 R-01 一个工作包，只是提交顺序受发版约束。

**放行规则**：任一条目在其"前置"与"碰撞"两项都清空之前不得派单；`等 W0` 的 5 条必须在 `tellurion-data` 工作树回到干净（`git status --porcelain` 空）之后才发。

---

## 7. 逐条六字段 · data 仓（21 个工作包 / 25 条 `I-`；D-17 并入 D-13）

> 全部命令均在 `tellurion-data` 仓根执行。

### D-01 · `DATA-V2-W1-LAKE-PARQUET` ＝ `I-V04.P1`

- **目标**：data 仓出现第一个可往返的研发文件湖——把一份快照写成 Parquet + manifest，再读回来内容与 hash 完全一致；并证明 mmap 零拷贝读与堆读逐字节等价。
- **输入**：`internal/lake` **不存在**（实测 `internal/` 下无此目录）；可复用的边界产物：`internal/evidence/evidence.go:88 CanonicalHash`（内容 hash 口径先例）、`internal/serving/dataset.go:112 snapshotInput`（身份输入先例）。依赖选型见 W1-03 / ADR-051。
- **完成项**：
  1. `internal/lake/manifest.go`：manifest 结构（schema 版本、分区坐标、行数、内容 hash、`visible_at` 口径），写前校验 schema 不匹配即拒；
  2. `internal/lake/writer.go`：快照 → Parquet + manifest，返回内容 hash；
  3. `internal/lake/reader.go`：读回并复算 hash；
  4. `internal/lake/reader_mmap.go`：`MmapReader`，mmap 失败回退堆读并记录降级；
  5. `reports/v2/E-V04-1/report.md` + `metrics.json`（往返 hash、文件大小、耗时），`mutation.log`。
- **DO NOT CHANGE**：`internal/serving/*`（本包只做湖，不碰服务面）；`internal/schema/*`（表结构归 D-14/D-15）；不新增 `visible_at` 框架（ADR-049 D6：导出/快照复用 data `visible_at`）；不改 `migrations/`。
- **验收**：
  - `go test ./internal/lake -run TestParquetRoundTrip -v` → 断言：写→读→写 三次 hash 相等；manifest 行数与 Parquet 行数一致；schema 版本不同时 `Write` 返回错误且**不落文件**。
  - `go test ./internal/lake -run TestMmapEquivalence -v` → 断言：同一文件 mmap 读与 heap 读的每个字段逐字节相等；mmap 关闭（注入失败）时回退堆读并产生一条降级记录，返回值不变。
  - `go test ./internal/lake -run TestSchemaMismatch -v`（本条新增具名用例）→ 断言：schema 不匹配拒绝写。
  - 产物：`reports/v2/E-V04-1/{report.md,metrics.json,mutation.log}`；破坏验证：把 hash 比较改成 `!=` 取反必须红，逐字节还原必须绿。
- **边界**：仅新增 `internal/lake/{manifest,writer,reader,reader_mmap}.go` 及其 `_test.go`；`go.mod`/`go.sum` 只允许加选定 parquet/arrow 依赖。
- **前置/碰撞**：W1-03（ADR-051 Accepted + `go.mod` 钉版）未完成不可发；`internal/lake` 与 `I-V04.P6`/`I-V21.P6`（D-05）同包 → D-05 必须排在 D-01 之后。

### D-02 · `DATA-V2-W1-HYPERTABLE-BOOT` ＝ `I-V04.P2`

- **目标**：生产宽表以 TimescaleDB hypertable 为唯一目标形态，且扩展缺失/版本不符时**启动即失败**并打印修复命令，不 Warn 后继续。
- **输入**：`internal/timescale` **不存在**；`migrations/` 只有 `0001_x1d_set_schema.{sql,down.sql,verify.sql}`；`internal/schema/market.go:12 MarketStatements()` 是现有 DDL 出口；本机 PG16 无扩展（须用 W1-02 的容器）。
- **完成项**：
  1. `internal/timescale/ddl.go`：`market.*` hypertable 建表语句（`create_hypertable` + 分块间隔），只建 `market.` 前缀（ADR-047 D4：`index_daily` 例外归 core，`quant.*` 不代建）；
  2. `internal/timescale/verify.go`：启动校验 `pg_extension` 有 `timescaledb` 且版本 ≥ 门槛；缺失/低版本返回错误并**打印** `CREATE EXTENSION` 修复命令；
  3. `migrations/0002_*`（`sql`/`down.sql`/`verify.sql` 三件套，沿用 `0001` 命名风格）；
  4. `reports/v2/E-V04-3/{explain.txt,report.md}`：`pg_extension`、`hypertables`、`EXPLAIN`（含 chunk exclusion 证据）、行数抽样。
- **DO NOT CHANGE**：`0001_*` 迁移；`internal/store/write.go` 的写面语义；不得用原生 PG 普通表/分区表替代（ADR-047 D1）；不改 `dataset_snapshot_hash` 六分量（ADR-047 D2）。
- **验收**：
  - [Q] `psql "$DATA_TEST_DSN" -c "select extname,extversion from pg_extension where extname='timescaledb'"` → 断言 ≥1 行且版本达门槛；无扩展环境必须得到**明确的启动失败**（`go test ./internal/timescale -run TestBootFailClosed -v`，验证错误文本含修复命令）。
  - `psql ... -c "select hypertable_name from timescaledb_information.hypertables"` → 断言目标表逐个在列。
  - `EXPLAIN (ANALYZE, BUFFERS) select ... where ts between ...` → 断言计划中出现 chunk exclusion（`Chunks excluded` 或只扫目标 chunk），全文入 `explain.txt`。
  - 产物：`reports/v2/E-V04-3/`；破坏验证：把 `verify.go` 的失败改为 Warn 必须红。
- **边界**：新增 `internal/timescale/{ddl,verify}.go` + `migrations/0002_*`；`internal/schema/market.go` **不改**（表语句归 D-15）。
- **前置/碰撞**：W1-02 未就绪则本条转 ⏸ 并把 D-22 标"未覆盖"；D-14 依赖本条（设计边 `I-V04.P2 → I-V16.P1`）→ 本条是 B2 批的队首。

### D-03 · `DATA-V2-W1-DATASET-IDENTITY` ＝ `I-V04.P4` + `I-V21.P1`

- **目标**：data 输出一个统一的 `DatasetIdentity`（含 `dataset_snapshot_hash` 与六分量），研发湖与生产宽表两态对同一快照给出**同一个 hash**，身份缺失即禁止转正。
- **输入**：`internal/serving/version.go:37 DataVersion`、`version.go:52 ParseDataVersion`、`version.go:79 composeDataVersion`；`dataset.go:112 Metadata.snapshotInput()` 已折成 `contracts.DatasetSnapshotInput`；`dataset.go:128 validateEcho`；contracts 侧 `DatasetSnapshotInput` 已存在（W0 已落）。
- **完成项**：
  1. `internal/serving/version.go` 增 `DatasetIdentity`（hash + 六分量 + `data_version` + 采样口径），由 `snapshotInput` 单一来源派生；
  2. `internal/serving/dataset.go` 让 `Resolve` 结果携带 `DatasetIdentity`（字段新增，不改已有 JSON 键语义）；
  3. 身份缺失路径显式返回错误（"身份缺失禁止转正"），不返回零值 hash；
  4. 与 lake 侧（D-01）对同一快照比对 hash 的适配点（只调用，不改 lake 内部）。
- **DO NOT CHANGE**：`snapshotInput` 的六分量口径与 `DatasetSnapshotInput` 字段集（ADR-047 D2：**不升**六分量、不改 `run_spec_hash` 口径）；`internal/serving/export.go`（归 D-04）；`internal/store/*`。
- **验收**：
  - `go test ./internal/serving -run TestDatasetIdentity -v` → 断言：同一 `Metadata` 两次派生 hash 相等；改 `adjustment_basis`/`calendar_hash`/`data_version` 任一 → hash 变；改 `as_of` → hash **不变**（沿用 `DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY` 已裁口径）；缺 `data_version` → 返回显式错误而非空 hash。
  - `go test ./internal/serving -run TestIdentity -v` → 断言：`DatasetIdentity` 六分量齐备（缺任一即构造失败）；与 `evidence.CanonicalHash` 对同一 payload 的取值一致。
  - 产物：`reports/v2/E-V04-4/report.md`（两态 hash 对照表）+ `reports/v2/E-V21-1/report.md`。
- **边界**：`internal/serving/{version.go,dataset.go}` 与其 `_test.go`；**不得**改 `export.go`、`aggregator.go`、`ports.go`。
- **前置/碰撞**：需 D-01（lake 侧可比对）；与 D-06 同文件 `dataset.go` → D-06 排其后；满足 F-3 合并要求。

### D-04 · `DATA-V2-W1-PARQUET-EXPORT` ＝ `I-V04.P5` + `I-V21.P2`

- **目标**：导出从"只有 JSON"扩成"JSON + Parquet 双向"：生产→研发可导出 Parquet，研发→生产不反写；两侧 hash 不一致时阻断。
- **输入**：`internal/serving/export.go:22 exportFormatJSON`（唯一格式）、`:87 normalizeExportFormat`（非 json 直接拒）、`:57 BuildExport`、`:102 validateExportPIT`、`:125 deriveExportID`；`internal/serving/export_store.go`；D-01 的 lake 读接口。
- **完成项**：
  1. `normalizeExportFormat` 接受 `parquet`，其余仍拒；
  2. `BuildExport` 按格式分派：Parquet 走 lake 写接口，`export_id` 仍由 `hash|as_of|format` 派生（格式进 id，避免同 id 两格式）；
  3. 导入路径（lake → serving）落地，且**生产不反写研发**（反向调用返回显式错误）；
  4. 导出前后 hash 比对，不一致阻断并报错。
- **DO NOT CHANGE**：`validateExportPIT` 的 PIT 语义（ADR-049 D6：复用 data `visible_at`，不另造框架）；`exportFormatJSON` 常量值语义；`internal/lake/*` 内部实现（只调用 D-01 的公开接口）。
- **验收**：
  - `go test ./internal/serving -run TestExportParquet -v` → 断言：Parquet 导出后由 lake 读回，行/字段与源快照一致；`export_id` 与 json 版**不同**；再导出一次 `export_id` 相同（幂等）。
  - `go test ./internal/serving -run TestBidirectionalExport -v` → 断言：导出→导入 hash 相同；生产→研发方向调用返回"禁止反写"错误；hash 不一致时返回阻断错误且不产出文件。
  - 产物：`reports/v2/E-V04-1/roundtrip.csv`（导出/导入 hash 两列对照）、`reports/v2/E-V21-1/bidirectional.md`。
- **边界**：`internal/serving/{export.go,export_store.go}` 与其测试；不得改 `dataset.go`（D-03）、`internal/store/*`。
- **前置/碰撞**：**等 W0**（`export.go` 现在有未提交改动）；需 D-01、D-03；满足 F-4 合并要求。

### D-05 · `DATA-V2-W1-LAKE-LIFECYCLE` ＝ `I-V04.P6` + `I-V21.P6`

- **目标**：湖有保留/压缩/归档生命周期，且**归档不丢身份**（归档后仍能用原 hash 解析回同内容摘要）。
- **输入**：D-01 的 manifest 与 hash；`internal/lake` 新包（无历史包袱）。
- **完成项**：
  1. `internal/lake/lifecycle.go`：保留策略（按天/按大小）、压缩（小文件合并，manifest 重写）、归档（移动到归档前缀，manifest 保留 hash 索引）；
  2. 归档操作幂等；失败保留原分区并告警（不半删）；
  3. 归档后 `LookupByHash` 仍可解析；
  4. 报告 `reports/v2/E-V04-4/lifecycle.md`、`reports/v2/E-V21-2/archive.md`。
- **DO NOT CHANGE**：manifest 的 hash 定义（D-01 冻结）；不引入第二套 hash 口径；不删源分区（先复制后标记）。
- **验收**：
  - `go test ./internal/lake -run TestLifecycle -v` → 断言：压缩前后行数/内容 hash 不变；归档后原分区标记为 archived 且文件未丢；重复归档返回"已归档"而非报错。
  - `go test ./internal/lake -run TestArchiveIdentity -v` → 断言：归档后按原 hash 查询仍返回同一内容摘要；人为损坏归档目录时返回错误并保留原分区。
  - 破坏验证：把"归档失败保留原分区"改成先删后复制必须红。
- **边界**：`internal/lake/lifecycle.go` 与其测试；不动 `writer/reader/manifest` 的公开签名。
- **前置/碰撞**：需 D-01、D-03；与 D-01 同包 → 串行；满足 F-2 合并要求。

### D-06 · `DATA-V2-W1-PROMOTION-PATH` ＝ `I-V21.P3`

- **目标**：转正有账可查——记录源快照 hash 与目标分区，且生产反写研发被显式拒绝。
- **输入**：`internal/serving/dataset.go`（D-03 已带 `DatasetIdentity`）；D-01 的分区坐标。
- **完成项**：
  1. 转正记录结构（源 hash、目标分区、时间、操作者、结果）；
  2. 转正失败回滚（目标分区回退到上一状态）并告警；
  3. 反向（生产→研发）调用拒绝。
- **DO NOT CHANGE**：`dataset_snapshot_hash` 口径；`internal/lake` 内部；`internal/store` 写面。
- **验收**：
  - `go test ./internal/serving -run TestPromotionPath -v` → 断言：转正后记录含源 hash 与目标分区；源 hash 与目标读回 hash 相等；人为让目标写失败 → 记录为 failed 且分区回到转正前。
- **边界**：`internal/serving/dataset.go` 及其测试（D-03 之后）。
- **前置/碰撞**：需 D-03（同文件串行）。

### D-07 · `DATA-V2-W1-CONSISTENCY-AUDIT` ＝ `I-V21.P4`

- **目标**：两态（湖 / 宽表）抽样一致性有可查报告，不一致即告警并阻断。
- **输入**：`internal/evidence/evidence.go:88 CanonicalHash`；`internal/store/availability.go:89 PITGate`（**在飞**）；D-01/D-03 的 hash。
- **完成项**：
  1. `internal/evidence/consistency.go`（新增）：按标的×日期抽样比对两态内容 hash；
  2. 抽样口径可配（比例/固定种子），结果落报告；
  3. 不一致 → 返回错误并阻断（不静默跳过）。
- **DO NOT CHANGE**：`evidence.go` 现有 `CanonicalHash`/`Redact` 语义；`store/availability.go` 的 `PITGate` 签名（W0 在改）。
- **验收**：
  - `go test ./internal/evidence -run TestConsistencyAudit -v`（本条新增具名用例；设计 E-V21-2 只绑"报告 + 门禁"）→ 断言：人为改一行目标态 → 抽检返回不一致错误且报告记录该标的/日期；全一致时报告 `mismatch=0`。
  - 产物 `reports/v2/E-V21-2/consistency.md`（含抽样比例、种子、样本数、不一致清单）；门禁见 W1-00。
- **边界**：`internal/evidence/consistency.go` + 测试；只**读** `internal/store/availability.go`，不改。
- **前置/碰撞**：**等 W0**（`store/availability.go` 在飞）；需 D-03、D-05。

### D-08 · `DATA-V2-W1-SNAPSHOT-FALLBACK` ＝ `I-V21.P5`

- **目标**：快照坏掉时能回退到上一快照并告警；回退失败则冻结查询（宁可不可用，不给错数）。
- **输入**：`internal/serving/cache.go`、`dataset.go`、`errors.go`（在飞，仅读签名）。
- **完成项**：
  1. 上一快照索引（保留最近 N 个可用快照）；
  2. 回退路径 + 告警事件；
  3. 回退也失败 → 查询返回"冻结"错误码，不返回空集（ADR-049 D4 同款 fail-closed 语义）。
- **DO NOT CHANGE**：`errors.go` 现有错误码文本；不回退到跨 `adjustment_basis` 的快照（口径不同不得互换）。
- **验收**：
  - `go test ./internal/serving -run TestSnapshotFallback -v` → 断言：注入当前快照读失败 → 返回上一快照且标记 `fallback=true`；两个都坏 → 返回冻结错误（非空集、非 200 空 body）；跨口径不回退。
- **边界**：`internal/serving/{cache.go,dataset.go}` 与其测试。
- **前置/碰撞**：需 D-03、D-06；与 D-03/D-06 同包但不同文件，可并行（同包需重跑包级全测）。

### D-09 · `DATA-V2-W1-CATALOG-MATRIX` ＝ `I-V05.P1`

- **目标**：24 项数据资产逐项登记成机器可查的目录，缺项显式标"未接入"；未登记数据拒绝进特征。
- **输入**：`internal/catalog` **不存在**；现状线索：`internal/ingest/declarations_*.go` 12 个声明文件、`internal/schema/visible_at.go`（PIT 口径）、`internal/ingest/declaration.go`（`ConnectorDeclaration`）。
- **完成项**：
  1. `internal/catalog/catalog.go`：目录项结构（维度/字段/频率/时点/存储/PIT/owner/成本/SLO 九列，对应设计 §1 V-05.P1）；
  2. 24 项逐项登记（值与设计 §1 一致，缺项写 `未接入` 而非空）；
  3. `internal/catalog/tier.go` 的 `Tier` 类型先落形状（P0~P4），P2 实现留 D-10；
  4. 生成 `reports/v2/E-V05-1/coverage-matrix.csv`（24 行 + 表头）；
  5. "未登记拒绝进特征"的入口判定函数。
- **DO NOT CHANGE**：`internal/ingest/declarations_*.go`（本包只登记元数据，不改 connector）；`internal/schema/*`；不做因子计算（W1 出口明令）。
- **验收**：
  - `go test ./internal/catalog -run TestCoverageMatrix -v` → 断言：条目数 == 24；每行九列非空（允许"未接入"字样）；CSV 行数 == 25（含表头）；有重复键时注册失败。
  - `go test ./internal/catalog -run TestUnregisteredRejected -v`（本条新增）→ 断言：未登记键进入特征层返回错误。
  - 产物：`reports/v2/E-V05-1/coverage-matrix.csv`（逐行可 diff）。
- **边界**：新增 `internal/catalog/{catalog.go,tier.go}` + 测试 + 报告目录。
- **前置/碰撞**：可发（新建包，不碰在飞文件）；D-10/D-11/D-12/D-13/D-17 均依赖本包存在 → 本包先落。

### D-10 · `DATA-V2-W1-CATALOG-TIER` ＝ `I-V05.P2`

- **目标**：分层 P0（价量/交易状态）→ P4（另类）可判定；分层缺失默认 P4 且不参与生产。
- **输入**：D-09 的目录项与 `Tier` 形状。
- **完成项**：`tier.go` 的分层规则与默认值；生产准入判定（非 P0~P2 不得进生产特征）。
- **DO NOT CHANGE**：D-09 的九列结构；不改 24 项清单。
- **验收**：`go test ./internal/catalog -run TestTier -v` → 断言：缺 `tier` 的条目默认 P4 且 `isProductionEligible=false`；P0~P2 为 true；非法 tier 值注册失败。
- **边界**：`internal/catalog/tier.go` 与其测试。
- **前置/碰撞**：需 D-09。

### D-11 · `DATA-V2-W1-COST-LEDGER` ＝ `I-V05.P4`

- **目标**：数据成本有账（采集/维护/延迟/存储四类），超预算需显式批准。
- **输入**：D-09 目录项的 `成本` 列。
- **完成项**：
  1. `internal/catalog/cost.go`：成本台账结构 + 四项口径；
  2. 超预算判定（返回"需批准"而非静默通过）；
  3. `reports/v2/E-V05-3/cost-ledger.csv`。
- **DO NOT CHANGE**：不改目录九列口径；不引入真实计价 API（离线可算）。
- **验收**：
  - `go test ./internal/catalog -run TestCostLedger -v`（本条新增；设计 E-V05-3 只绑报告 + 门禁）→ 断言：四项齐全；超预算条目返回需批准；CSV 列固定（资产/采集/维护/延迟/存储/合计/是否超预算）。
- **边界**：`internal/catalog/cost.go` + 测试 + 报告。
- **前置/碰撞**：需 D-09。

### D-12 · `DATA-V2-W1-DUAL-SOURCE-RECONCILE` ＝ `I-V05.P5`

- **目标**：关键源冗余有冲突裁决规则，冲突按规则裁决并告警（不再"谁后到算谁"）。
- **输入**：`internal/ingest/dedupe.go`（去重已具备，复用）；`internal/normalize/{aggregate.go,pit.go}`（`pit.go` 在飞，仅读签名）。
- **完成项**：
  1. `internal/normalize/reconcile.go`（新增）：按源优先级/新鲜度/字段级规则裁决；
  2. 冲突留痕（两个来源值 + 裁决结果 + 规则 id）；
  3. 复用 `dedupe.go` 的去重入口，不另建第二套去重。
- **DO NOT CHANGE**：`internal/ingest/dedupe.go` 的去重语义；`internal/normalize/pit.go`（W0 在改）；不改写入面。
- **验收**：
  - `go test ./internal/normalize -run TestDualSource -v` → 断言：同键异值时按规则选出唯一值并生成冲突记录；规则无法裁决 → 返回错误（不猜）；同键同值时不产生冲突记录。
- **边界**：`internal/normalize/reconcile.go` + 测试。
- **前置/碰撞**：**等 W0**（同包 `pit.go` 在飞）；需 D-09（目录登记优先级）。

### D-13 · `DATA-V2-W1-QUALITY-GATE` ＝ `I-V05.P6` + `I-V16.P5`

- **目标**：入库质量门从"基础门"扩成一张统一检查表，覆盖缺失率/异常/时间戳单调/复权一致/跨源一致（V-05 侧）与覆盖率/延迟（V-16 侧）；不达标拒绝入库、不进入策略。
- **输入**：`internal/ingest/gate.go:91 GatePoints`、`internal/schema/guard.go`、`internal/ingest/declaration.go`。
- **完成项**：
  1. 统一检查表（7 项，每项独立可失败，带阈值与 owner）；
  2. `gate.go` 扩检查项但**保持** `GatePoints` 既有签名与行为；
  3. `internal/catalog/slo.go`：SLO 定义（覆盖率/延迟/缺失/异常）与判定；
  4. 拒绝路径：不达标返回错误并落拒绝原因；策略准入侧读 SLO。
- **DO NOT CHANGE**：`GatePoints` 现有签名与既有通过行为（只增不减）；`internal/schema/guard.go` 语义；`internal/ingest/declarations_*.go`（字段扩展归 D-15/D-20）。
- **验收**：
  - `go test ./internal/ingest -run TestQualityGate -v` → 断言：7 项各有"单项注入即拒"的用例；全通过时返回 nil；拒绝原因含项名与实测值/阈值。
  - `go test ./internal/catalog -run TestSLOWidth -v` → 断言：SLO 四项齐备；未接入资产 SLO 标"未达/未接入"而非默认通过。
  - 产物：`reports/v2/E-V05-1/quality-gate.md`、`reports/v2/E-V16-1/width-matrix.csv`。
- **边界**：`internal/ingest/gate.go`、新增 `internal/catalog/slo.go` 及各自测试。
- **前置/碰撞**：需 D-09；满足 F-5 合并要求（与 D-17 同一文件，本包一次落两套指标）。

### D-14 · `DATA-V2-W1-CONTRACT-MODEL` ＝ `I-V16.P1`

- **目标**：数据模型从"标的 + 日频 OHLCV"扩成含合约/条款/期限结构的统一模型，模型冲突拒绝迁移。
- **输入**：`internal/schema/market.go:12 MarketStatements()`（唯一 DDL 出口）；`internal/schema/schema.go`；`internal/schema/visible_at.go:108 GateClass`（在飞，仅读）。
- **完成项**：
  1. `internal/schema/contract.go`（新增）：`Instrument`/`Contract`/`TermStructure`/`ClauseState`；
  2. 与现有 `market.*` 表的映射与迁移语句（走 `MarketStatements()` 聚合，不另立 DDL 入口）；
  3. 模型冲突检测（同 ID 不同语义）→ 拒绝迁移。
- **DO NOT CHANGE**：`visible_at.go`（W0 在改）；`schema_test.go`（W0 在改）——新用例放**独立新文件** `contract_test.go`，不挤在既有测试文件里；ADR-047 D4 的 schema 归属（`market.*` 归 data）。
- **验收**：
  - `go test ./internal/schema -run TestContractModel -v` → 断言：四类型可构造且必填字段校验生效；同 ID 冲突模型迁移返回错误；`MarketStatements()` 输出包含新表且顺序稳定（两次调用逐字节相同）。
- **边界**：`internal/schema/contract.go` + `contract_test.go`。
- **前置/碰撞**：需 D-02（设计边 `I-V04.P2 → I-V16.P1`）；同包有在飞改动 → **等 W0**。

### D-15 · `DATA-V2-W1-WIDTH-BACKFILL` ＝ `I-V16.P2`

- **目标**：现有资产补项（两融/解禁/质押/ETF 份额），字段缺失显式标"未接入"，宽度矩阵可查。
- **输入**：`internal/schema/market.go`；`internal/ingest/declarations_{tushare,tushare_daily_basic,tushare_moneyflow,tushare_macro,eastmoney,xueqiu,juchao,mootdx,yahoo_finance,alpha_vantage}.go`。
- **完成项**：
  1. `market.go` 补四类字段/表；
  2. 对应 `declarations_*.go` 扩字段（只扩，不改既有字段语义）；
  3. 宽度矩阵 `reports/v2/E-V16-1/width-matrix.csv`（资产 × 字段 × 是否接入 × 来源）；
  4. 缺字段路径显式标"未接入"。
- **DO NOT CHANGE**：不改既有字段类型/单位；`declarations_*` 的 connector key 与路由；`schema/market.go` 之外的表 DDL。
- **验收**：
  - `go test ./internal/schema -run TestWidthMatrix -v`（本条新增；设计 E-V16-1 只绑 `TestSLOWidth` + CSV）→ 断言：四类字段各有登记行；缺字段行值为"未接入"；CSV 无空单元格。
  - `go test ./internal/ingest -run TestDeclarationFields -v`（新增）→ 断言：扩字段后声明解码仍通过旧用例（兼容）。
- **边界**：`internal/schema/market.go`、四个 `declarations_*.go`。
- **前置/碰撞**：需 D-14；**F-6**：与 D-20 同改 `schema/market.go` → 串行，本条先。

### D-16 · `DATA-V2-W1-NEW-ASSET-DECL` ＝ `I-V16.P3`

- **目标**：期权/可转债/期货/海外四类新资产有声明，合约主数据缺失拒绝入库。
- **输入**：`internal/ingest/declarations_*.go` 现有模板（取最接近的一个作范式）；D-14 的 `Contract` 模型。
- **完成项**：四个新声明文件（`declarations_{options,convertible,futures,overseas}.go`）+ 主数据缺失拒绝路径 + 注册进 `connectors.go` 的 `builtinSpecs()`。
- **DO NOT CHANGE**：不改既有 10 个声明文件；不改 `ingest/module.go` 挂载面语义（ADR-0013）；不启用真实外部请求（本轮只做声明与校验）。
- **验收**：
  - `go test ./internal/ingest -run TestOptionsDeclaration -v` → 断言：四类声明可注册；缺合约主数据时入库返回错误且原因含缺失字段名；声明重复注册返回错误。
- **边界**：四个新 `declarations_*.go` + `connectors.go`（仅登记行）。
- **前置/碰撞**：需 D-14；与 D-19/D-20 同目录不同文件。

### D-17 · `DATA-V2-W1-SLO-WIDTH`（并入 D-13）

- 见 D-13。**不要**单独派发：`internal/ingest/gate.go` 与 `I-V05.P6` 同文件（F-5）。

### D-18 · `DATA-V2-W1-PIT-CONTRACT` ＝ `I-V16.P4`

- **目标**：PIT 从"一个可见时刻"扩成"公告/生效/修订三个时间"，时区或日历错误直接阻断。
- **输入**：`internal/normalize/pit.go`（**在飞**）；`internal/schema/visible_at.go:104` 起的 `GateClass` 与 A/B/C 三集合。
- **完成项**：
  1. `pit.go` 增三时间（`announced_at` / `effective_at` / `revised_at`）的取值与优先级；
  2. 时区统一 UTC、日历校验（交易日/是否未来）；
  3. 错误路径：任一时间非法 → 阻断并给出字段级原因。
- **DO NOT CHANGE**：`visible_at.go`（W0 在改）；`GateClass` 三集合分类；ADR-049 D2（不在 core 建第二套过滤器，本条只在 data）。
- **验收**：
  - `go test ./internal/schema -run TestPITContract -v` → 断言：三时间齐备时按最早可见时刻判定；`revised_at < announced_at` → 报错；非 UTC 输入被拒绝或规范化并留痕；缺 `effective_at` 时按显式降级规则处理（不得静默用 `announced_at` 顶替）。
- **边界**：`internal/normalize/pit.go` + 测试（新增用例放新文件）。
- **前置/碰撞**：**等 W0**（`pit.go` 在飞）；需 D-14。

### D-19 · `DATA-V2-W1-GOVERNANCE-SOURCE` ＝ `I-V31.P1`

- **目标**：治理事件（处罚/解禁）有结构化数据源，源失败告警且**不默认放行**。
- **输入**：`internal/ingest/declarations_juchao.go`（公告类，复用）；`ingest/declaration.go`。
- **完成项**：
  1. `internal/ingest/declarations_governance.go`（新增）：处罚/解禁两类事件的字段与主数据约束；
  2. 注册进 `builtinSpecs()`；
  3. 源失败 → 告警并标记"数据不可用"，下游禁止默认放行。
- **DO NOT CHANGE**：`declarations_juchao.go` 既有字段；不放宽质量门；不在 data 侧做名单裁决（归 risk，`I-V31.P2`）。
- **验收**：
  - `go test ./internal/ingest -run TestGovernanceSource -v` → 断言：两类事件可解析并落库；缺主数据/缺时间 → 拒绝入库；源失败时产出"不可用"标记而不是空列表成功。
- **边界**：新增 `declarations_governance.go` + `connectors.go` 登记行。
- **前置/碰撞**：需 D-18（设计边 `I-V16.P4 → I-V31.P1`）→ 本条排在 D-18 之后（即两个 W0 落地波次之后）。

### D-20 · `DATA-V2-W1-OVERNIGHT-SOURCE` ＝ `I-V32.P1`

- **目标**：隔夜指标（USD/CNH、US10Y、A50、VIX）有指标表与可见性口径；海外盘前可见性**标"未覆盖"**（ADR-049 D5）。
- **输入**：`declarations_yahoo_finance.go`、`declarations_alpha_vantage.go`、`declarations_tushare_macro.go`；`internal/schema/market.go`（与 D-15 串行）；`internal/schema/visible_at.go`。
- **完成项**：
  1. 四个指标的表与字段（`market.go`，串行在 D-15 之后）；
  2. 三个声明文件扩字段（不改既有字段）；
  3. `visible_at` 口径写入；海外盘前可见性字段显式取值 `未覆盖`；
  4. 源缺失 → 指标标"不可用"。
- **DO NOT CHANGE**：ADR-049 D5（海外 `ingest_time` **不得**当盘前可见）；不改既有 macro 字段语义；不做阈值判定（归 risk `I-V32.P2`）。
- **验收**：
  - `go test ./internal/ingest -run TestOvernightSource -v` → 断言：四指标齐备；海外指标的"盘前可见"判定返回 `未覆盖` 而非 true/false；源缺失返回不可用。
- **边界**：`internal/schema/market.go`（D-15 之后）、三个 `declarations_*.go`。
- **前置/碰撞**：**F-6** 与 D-15 同文件 → 串行；需 D-15。

### D-21 · `DATA-V2-W1-V1-LAKE-EVIDENCE` ＝ `I-V44.P1`

- **目标**：V1 五要素的"文件湖"一项有逐条真实证据（往返 + 身份 + 24 项矩阵摘要），不是单测口号。
- **输入**：D-01/D-03/D-09 的产物与用例。
- **完成项**：`reports/v2/E-V44-1/{lake-roundtrip.md,identity.md,matrix-summary.md,mutation.log}`，按 ADR-047 D6 六项证据格式组织（湖相关部分）。
- **DO NOT CHANGE**：不新增实现（本条只出证据）；不把单测输出当证据（§0.5）。
- **验收**：`go test ./internal/repoguard -run TestV2Evidence -v`（需 W1-00 落地）→ 断言：`reports/v2/E-V44-1/` 三个文件存在且含必填头；缺任一 → 红。
- **边界**：仅 `reports/v2/E-V44-1/`。
- **前置/碰撞**：需 D-01、D-03、D-09、W1-00。

### D-22 · `DATA-V2-W1-V1-WIDE-EVIDENCE` ＝ `I-V44.P2`

- **目标**：V1 五要素的"宽表"一项有真实数据库证据（`pg_extension`/`hypertables`/`EXPLAIN`/行数抽样/两态同 hash）。
- **输入**：D-02 的 `explain.txt`、D-03 的身份、W1-02 的实例。
- **完成项**：`reports/v2/E-V44-1/{wide-table.md,explain.txt,row-sample.csv,two-state-hash.csv}`。
- **DO NOT CHANGE**：不得用原生 PG 分区表证据替代（ADR-047 D7）；不得以"扩展已装"代替 `EXPLAIN` 的 chunk exclusion 证据。
- **验收**：[Q] 贴真实 SQL 与输出；缺一条即标"未覆盖"；门禁同 D-21。
- **边界**：仅 `reports/v2/E-V44-1/`。
- **前置/碰撞**：需 D-02、D-03、W1-00、W1-02；W1-02 未就绪时本条只能标"未覆盖"，不得写成通过。

---

## 8. 逐条六字段 · risk 仓（2 条 / 1 个工作包）＋ contracts 协同

### R-01 · `RISK-V2-W1-RULE-CONTRACT-EXT` ＝ `I-V31.P2` + `I-V32.P2`（跨 contracts + risk）

- **目标**：风控快照在冻结四类之外新增两族**可选**规则——`governance_blacklist`（名单真相与审批面在 risk）与 `overnight_budget`（含 `conservative_default`）；未知键/未知类型/缺 `version_hash` 一律 fail-closed。一次落两族，避免同文件二次改造。
- **输入**：
  - contracts：`risk/snapshot.go:54 RuleType`（已有 `RuleTypeParameterBounds`，`:76` 附近为常量块）、`:130 Snapshot`、`:151 Hash()`、`:157 Verify()`、`:229 canonicalParams`；`:41 DomainSnapshotHash`（**逐字节冻结**）、`:73 ruleTypes`、`:169 snapshotHash`。
  - risk：`internal/rule/model.go:17 type RuleType = contractsrisk.RuleType`、`model.go:124 Revision.Validate()`、`params.go:43 paramsByType`（冻结词典）、`params.go:103 validateParams`、`params.go:148 rejectUnknownParamKeys`、`hash.go:21 VersionHash`、`internal/event/event.go`。
- **完成项**：
  1. contracts `risk/snapshot.go`：新增 `RuleTypeGovernanceBlacklist = "governance_blacklist"`、`RuleTypeOvernightBudget = "overnight_budget"`；`ruleTypes` map 同步；
  2. contracts：两族的字段约束文档化（`list_version_hash` / `as_of` / `source_policy`；`conservative_default`），校验入口留在 risk（ADR-046 D2：`ValidateScope` 仍只校验旧四类）；
  3. risk `params.go`：`paramsByType` 加两族词条（键名、类型、上下界）、与 `rejectUnknownParamKeys` 联动；
  4. risk `internal/rule/blacklist.go`、`internal/rule/overnight.go`（新增）：`BlacklistEntry` 结构与两族解析/校验（缺原因/缺有效期拒绝入库）；
  5. `reports/v2/E-V32-1/thresholds.md`（含"阈值未校准拒绝启用"的判定与现状标注）+ `reports/v2/E-V31-1/list-model.md`。
- **DO NOT CHANGE**：
  - `DomainSnapshotHash` 域标签保持 `v1`（ADR-046 D1，改它 = 全历史 `risk_rules_hash` 作废）；
  - 旧四类（`position_sizing`/`stop_loss`/`regime`/`take_profit`）语义与 `ValidateScope` 行为（"各恰好一条"）不变；
  - `Snapshot.Hash()`/`Verify()` 的编码帧结构不变（ADR-040 单源 + contracts 注释已冻结）；
  - 不改 `risk/internal/rule/{ddl.go,store.go,service.go,snapshot.go}`（盘前扫描归 W2 `I-V31.P3`）；
  - 不写生产快照（ADR-046 D2：先升读者）。
- **验收**：
  - contracts：`go test ./risk -run TestParameterBounds -v` → 断言：旧四类校验行为逐条不变（回归）；新增两族在 `ruleTypes` 中可识别；未知 `RuleType` 仍被拒；`Snapshot.Hash()` 对同一输入与改动前**逐字节相同**（用 golden 值守护）。
  - risk：`go test ./internal/rule -run TestBlacklistEntry -v` → 断言：缺 `list_version_hash`/`as_of`/`source_policy` 任一 → 拒绝；未知键 → `rejectUnknownParamKeys` 拒绝；`as_of` 为未来时间 → 拒绝；两族同时存在时 `VersionHash` 稳定。
  - risk：`go test ./internal/rule -run TestOvernightBudgetParams -v`（本条新增；设计 E-V32-1 只绑报告）→ 断言：`conservative_default` 缺省时取保守值且标"未校准"；显式启用未校准阈值 → 拒绝启用。
  - 产物：`reports/v2/E-V31-1/list-model.md`、`reports/v2/E-V32-1/thresholds.md`、`mutation.log`（把 fail-closed 改成放行必须红）。
- **边界**：
  - contracts：仅 `risk/snapshot.go` + 其测试；
  - risk：仅 `internal/rule/{blacklist.go,overnight.go,params.go,model.go}` 及测试（`params.go` 只加词条，不改既有词条）。
- **前置/碰撞**：
  - 设计边 `I-V33.P2 → I-V31.P2 / I-V32.P2` 已满足（`RuleTypeParameterBounds` 已在 `contracts 7c043af` 落地）；
  - **F-1**：两条必须同包落地（同一 `ruleTypes`/`paramsByType`）；
  - **两步落地**：step1 契约半边（三族齐备）提交在 main，**早于 W1-01 打 tag**；step2 risk 侧解析等 W1-01 bump 后再提交；在 tag 之前 risk 侧只能用本地 replace 调试，**禁止**把 replace 提交；
  - 与 data 侧 D-19/D-20 只是数据来源关系，无文件碰撞（可并行）。

---

## 9. 逐条六字段 · docs 仓（1 条）

### A-01 · `ADR-050-CONTRACT-DATA-MODEL` ＝ `I-V16.P6`

- **目标**：合约/数据模型的 ADR 落地并被 Accepted，作为 D-14/D-15/D-16/D-20 的施工前提（"未 Accepted 不施工"）。
- **输入**：`tellurion-docs:docs/adr/` 现有最大编号 **ADR-049**（`adr-049-pit-single-implementation-and-infoset-guard.md`），ADR-050 编号空闲；模板参考 `adr-047-storage-topology-timescaledb-v1-gate.md`（同为数据面拓扑类）。
- **完成项**：
  1. `docs/adr/adr-050-contract-data-model.md`：四类型（`Instrument`/`Contract`/`TermStructure`/`ClauseState`）语义、字段集、冲突判定规则、与 `market.*` 表的映射、与 ADR-047 的边界；
  2. 状态从 Draft → Accepted（需主任签）；
  3. 在 ADR 索引/`docs/README` 类索引处登记（按 docs 仓既有索引机制）。
- **DO NOT CHANGE**：不得占用或改写 ADR-044~049；不得在本 ADR 里裁 hypertable 拓扑（那归 ADR-047）；不改其它 ADR 的决策原文。
- **验收**：
  - [A] `python tools/check_doc_links.py` → 退出码 0；
  - [A] `python tools/check_archive_index.py` / `check_doc_counts.py` → 退出码 0（若计数口径含 ADR 数）；
  - 人工可判：ADR 头 `Status: Accepted`，且字段集与 D-14 的 Go 类型逐项对应（评审时逐条对表）。
- **边界**：仅新增 `docs/adr/adr-050-*.md` 与索引登记行。
- **前置/碰撞**：无代码依赖，可与 B1 并行起草；**但 D-14/D-15/D-16/D-20 的实施以本条 Accepted 为门**（设计原文"未 Accepted 不施工"）。

---

## 10. 附录 A · 验收命令清单（按仓可直接复制）

> 全部命令均为**任务落地后**应可执行；本文未执行。凡依赖 W1-00 的 `TestV2Evidence`，在 W1-00 落地前一律视为"门禁不存在"。

**contracts**（仓根 `tellurion-contracts`）

```
go build ./... && go vet ./... && go test ./...
go test ./risk -run TestParameterBounds -v
go test ./domain -run TestFeatureKey -v
go test ./domain -run TestMarketBar -v
```

**risk**（仓根 `tellurion-risk`）

```
go build ./... && go vet ./... && go test ./...
go test ./internal/rule -run TestBlacklistEntry -v
go test ./internal/rule -run TestOvernightBudgetParams -v
go test ./internal/rule -run TestParameterBounds -v   # 回归：旧四类不变
```

**data**（仓根 `tellurion-data`）

```
go build ./... && go vet ./... && go test ./...
go test ./internal/lake -run TestParquetRoundTrip -v
go test ./internal/lake -run TestMmapEquivalence -v
go test ./internal/lake -run TestLifecycle -v
go test ./internal/lake -run TestArchiveIdentity -v
go test ./internal/timescale -run TestBootFailClosed -v
go test ./internal/serving -run TestDatasetIdentity -v
go test ./internal/serving -run TestIdentity -v
go test ./internal/serving -run TestExportParquet -v
go test ./internal/serving -run TestBidirectionalExport -v
go test ./internal/serving -run TestPromotionPath -v
go test ./internal/serving -run TestSnapshotFallback -v
go test ./internal/evidence -run TestConsistencyAudit -v
go test ./internal/catalog -run TestCoverageMatrix -v
go test ./internal/catalog -run TestTier -v
go test ./internal/catalog -run TestCostLedger -v
go test ./internal/catalog -run TestSLOWidth -v
go test ./internal/normalize -run TestDualSource -v
go test ./internal/ingest -run TestQualityGate -v
go test ./internal/ingest -run TestDeclarationFields -v
go test ./internal/ingest -run TestOptionsDeclaration -v
go test ./internal/ingest -run TestGovernanceSource -v
go test ./internal/ingest -run TestOvernightSource -v
go test ./internal/schema -run TestContractModel -v
go test ./internal/schema -run TestWidthMatrix -v
go test ./internal/schema -run TestPITContract -v
go test ./internal/schema -run TestVisibleAt -v       # W0 已建，回归
go test ./internal/repoguard -run TestV2Evidence -v  # W1-00 后才有意义
```

**数据库证据（W1-02 后，DSN 用 `$TIMESCALE_VERIFY_DSN`）**

```
psql "$DATA_TEST_DSN" -c "select extname,extversion from pg_extension where extname='timescaledb'"
psql "$DATA_TEST_DSN" -c "select hypertable_name from timescaledb_information.hypertables"
psql "$DATA_TEST_DSN" -c "explain (analyze,buffers) select * from market.index_daily where trade_date >= current_date - 30"
```

**docs**（仓根 `tellurion-docs`）

```
python tools/check_doc_links.py
python tools/check_doc_counts.py
python tools/check_archive_index.py
python tools/check_design_trace.py
```

---

## 11. 附录 B · 与设计文档的偏差登记（drift，只登记不修改设计）

| # | 位置 | 设计写法 | 实测/推导 | 处置 |
|---|---|---|---|---|
| G-1 | §2.2 W1 行 | 口述"36 条" | 实际 **28** 条（见 §1 逐组核对） | 本文按 28 条派单；差 8 条疑为 W0 依赖被计入 |
| G-2 | 全部 `[R]` 验收 | `go test ./internal/repoguard -run TestV2Evidence -v` | 三仓**均无该用例** ⇒ 空跑 exit 0 | **已裁决 → W1-00**：三仓建门禁，空目录/缺产物必红 |
| G-3 | §0.5 `reports/v2/<E>/` | 产物落各仓 `reports/v2/` | data **无 `reports/`**、core 无 `reports/v2/`（contracts 已有先例） | 随 W1-00 建骨架 + `COVERAGE.md` |
| G-4 | `I-V04.P6` / `I-V21.P6` | 两条各自认领 `data:internal/lake/lifecycle.go` | 同一文件被两条重复认领 | 合并为 D-05（F-2） |
| G-5 | `I-V04.P4` / `I-V21.P1` | 两条各自"输出统一身份" | 同改 `serving/{version,dataset}.go` | 合并为 D-03（F-3） |
| G-6 | `I-V04.P5` / `I-V21.P2` | 两条各自扩 `export.go` | 同文件 | 合并为 D-04（F-4） |
| G-7 | `I-V05.P6` / `I-V16.P5` | 两条各自"扩 gate 五项" | 同改 `ingest/gate.go`，指标集合重叠 | 合并为 D-13（F-5） |
| G-8 | `I-V16.P2` / `I-V32.P1` | 两条各自改 `schema/market.go` | 同文件 | 串行，D-15 先（F-6） |
| G-9 | `I-V31.P2` / `I-V32.P2` | §2.2 称"在 `V-16.P4` 后并行" | 两条同改 `contracts/risk/snapshot.go` + `params.go` | 必须合并为 R-01（F-1） |
| G-10 | `E-V05-3` / `E-V21-2` / `E-V16-1`(P2 半边) | 只规定"报告产物 + 门禁"，无具名用例 | 无法"机器可判"到用例粒度 | 本文补 `TestCostLedger`/`TestConsistencyAudit`/`TestWidthMatrix`（建议名，不冲突设计） |
| G-11 | `I-V04.P2` / `I-V44.P2` 出口 | "hypertable 启动校验"作为 W1 出口 | 本机无 TimescaleDB | **已裁决 → W1-02**：钉版本容器作唯一验证载体；容器未就绪则两条标"未覆盖" |
| G-12 | 契约发布动作 | §2.2 未写"谁发 contracts tag" | `v0.10.0` 之后两提交未打 tag，data/risk 仍 pin 旧版 | **已裁决 → W1-01**：三族一次发 `v0.11.0` + 7 仓 bump + golden 向量不变 |

---

## 12. 附录 C · 未覆盖 / 不可判（不得写成通过）

| 项 | 现状 | 归属 |
|---|---|---|
| `I-V04.P2` 的 `[Q]` 证据 | 容器（W1-02）未就绪前无载体 | W1-02 完成前标"未覆盖" |
| `I-V44.P2` 的宽表证据 | 同上 | 同上 |
| `I-V05.P3` 边际贡献 | **不在 W1**（设计排 W3，依赖 V-09/V-13） | 派单时明确不做，防止顺手扩围 |
| 因子计算 / 因子求值 | W1 出口明令"不做因子计算" | 任何 W1 任务不得改 `pkg/expression`、`pkg/mining` |
| 海外盘前可见性 | ADR-049 D5：`ingest_time` ≠ 盘前可见 | D-20 必须显式取 `未覆盖` |
| 契约旧读者兼容 | 未发新 tag 前，"先升读者"无法验证 | W1-01 完成后补一次兼容回归 |

---

## 13. 附录 D · 派单前 pre-flight（每条任务开工前逐项打勾）

1. `git pull --ff-only`（本仓）；`git status --porcelain` 干净或已知在飞文件与白名单不重叠；
2. 确认本条"前置"列已全部 ✅（W0 条目以各仓台账状态为准，不以口头为准）；
3. 确认本条不在 §5 碰撞表里处于"未合并/未串行"状态；
4. 先写失败测试（TDD），提交前覆盖率：改动所在包 ≥ 80%、新增行 ≥ 90%；
5. 破坏验证做满一次"改坏必红 → 逐字节还原必绿"，日志入 `reports/v2/<E>/mutation.log`；
6. 跨仓条目（D-19/D-20/R-01）核对契约 pin 与 tag，禁止提交 `go.work`/`go.work.sum`/`replace` 指向仓外；
7. 一单一 commit；推后核对远端 SHA；台账由验收方统一更新（施工方不改 `docs/TASKS.md`）。

