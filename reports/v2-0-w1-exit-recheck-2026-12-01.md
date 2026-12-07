# V2.0 W1 波次出口复核（独立 · 只读 · 实测）

- 复核日：2026-12-01
- 复核依据：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W1 施工单（28 条 `I-`）、§2.1 边表、§3 验收矩阵（154 条 E-ID）、§0.5 验收规范；派单细则 `tellurion:reports/v2-0-w1-dispatch-prep-2026-12-01.md`（含 B0 四项：W1-00/W1-01/W1-02/W1-03）
- 性质：**只读**。未改设计、未改业务代码、未改任何仓的 `docs/TASKS.md`、未改任何登记文件。为完成第 3 类核验，临时改坏-还原 6 次，**全部逐字节还原并复算 SHA256**，收工后 `git status` 回到复核前基线。
- 现场：`tellurion-data` HEAD `7828e76`、`tellurion-risk` HEAD `abef75b`、`tellurion-contracts` HEAD `be4e06f`（tag `v0.11.0` 存在）、`tellurion`(core) HEAD `721afda`、`tellurion-docs` HEAD `edac778`。

---

## 0. 结论

**三档判定：可出 W1。**

判据不是「测试全绿」，而是设计 §0.3 给 W1 的四条出口判据逐条实测成立：

| W1 出口判据（设计 §0.3） | 实测 | 证据 |
|---|---|---|
| Parquet 往返 hash 稳定 | **成立** | `TestParquetRoundTrip` 实跑 exit 0，`rows=5000 hash=0bf1f4ea…ce52c`；写→读→写三次同 hash（`writer_test.go:95-107`） |
| hypertable 扩展缺失时 fail-closed | **成立** | 真 TimescaleDB 容器 `2.17.2-pg16@127.0.0.1:15433` 上 `TestHypertableBootAndChunkExclusion` PASS(1.04s)、`TestBootFailsClosedOnBareDatabase` PASS(0.02s)（**在本机复跑，非引用记录**） |
| `dataset_snapshot_hash` 两态一致 | **成立** | `E-V21-2/consistency.md` 真实湖/宽表同窗口 22,234 键抽 1,112、`mismatch=0`；`TestDatasetIdentity`/`TestIdentity` 全绿 |
| 24 项矩阵报告可查 | **成立** | `E-V05-1/coverage-matrix.csv` 实测 25 行（表头+24），`TestCoverageMatrix` 还断言入库 CSV 与 `Entries()` 逐字节一致 |

**「全绿但不可信」迹象：没有系统性假绿，但有三类局部风险，已逐条证伪或标定：**

1. **门禁本身是真能红的**（不是空跑）：我删掉 data `COVERAGE.d/d-11-cost-ledger.md` 的 `E-V05-3` 登记行 → `TestV2Evidence` exit 1，报 `R-D 失败：git 索引 里存在未登记的 E-* 证据目录 [E-V05-3]`；逐字节还原后 exit 0。
2. **`-run` 零匹配风险已被排除**：W1 的每条 `-run` 我都先 `-list` 或看 `=== RUN` 输出确认用例存在，未发现「no tests to run 却 exit 0」的情况；28 条全部实跑并看到具名 PASS。
3. **门禁的判定强度是文本匹配，不是复算**：R-E 只认「非零 exit + FAIL + 两处 SHA256 + 逐字节声明 + exit 0」的**文本形态**，不校验 SHA256 是否真是那个文件。我用**独立复算**补了这一层：risk 两条 mutation.log 的「改坏前/还原后 SHA256」与今天的真实文件哈希**逐字符相同**（`blacklist.go=4801B2F5…25BB`、`overnight.go=05215C8C…91C9`），说明那两份日志不是编的。data 侧 `E-V05-1` 日志里 `COVERAGE.md` 的 SHA256 已不可复现（该文件 2026-12-01 改版重写），属历史状态，不能当今天的真值用。

**出关前必修／应修（详见 §5）**：必修 2 项（A、B）都是**文档计数漂移**，不改变 W1 能力与证据有效性；若口径要求「零文档漂移才放行」，则本结论降为「需修补」，必修项仅 A、B 两条。

---

## 1. 条目落地真实性（28/28 全查，逐条实跑）

命令全部在对应仓根执行；「实跑」列是本次真实输出摘录，不是转述。

| # | I- | 用例/产物（仓:文件:行） | 实跑命令 | 退出码 | 实测输出要点 |
|---|---|---|---|---|---|
| 1 | I-V04.P1 | data:`internal/lake/writer_test.go:31` `TestParquetRoundTrip` | `go test ./internal/lake -run '^TestParquetRoundTrip$' -v` | 0 | `E-V04-1 往返：rows=5000 data_bytes=180899 … hash=0bf1f4ea…ce52c` |
| 2 | I-V04.P1（mmap 腿） | data:`internal/lake/reader_mmap_test.go:14` `TestMmapEquivalence` | `-run '^TestMmapEquivalence$'` | 0 | PASS 0.09s（另有 `bench-mmap.txt`：mmap 27,244 B/op vs 堆读 5,577,481 B/op = 0.488%，满足 ADR-051 D4 的 50% 阈值） |
| 3 | I-V04.P2 | data:`internal/timescale/hypertable_pg_test.go:44`（真库腿） | `TIMESCALE_TEST_DSN=…v04_hypertable_test` `TIMESCALE_TEST_BARE_DSN=…v04_noext_test` `go test ./internal/timescale -run 'TestHypertableBootAndChunkExclusion|TestBootFailsClosedOnBareDatabase' -v` | 0 | 两条均 PASS（1.04s / 0.02s）；未设环境变量时这两条会 SKIP（已实测），所以「跑绿」必须带 DSN，本复核是带 DSN 跑的 |
| 4 | I-V04.P4 | data:`internal/serving/dataset_identity_test.go:56` `TestDatasetIdentity` | `-run '^TestDatasetIdentity$' -v` | 0 | 8 个子用例全 PASS（含「calendar_hash 变了 hash 必须变」「缺 data_version → 显式错误而非空 hash」） |
| 5 | I-V04.P5 | data:`internal/serving/export_parquet_test.go:115` `TestExportParquet` | `-run '^TestExportParquet$' -v` | 0 | 6 子用例 PASS（含「盘中时刻 → 拒绝而非静默压成同一交易日」） |
| 6 | I-V04.P6 | data:`internal/lake/lifecycle_test.go:153` `TestLifecycle` | `-run '^TestLifecycle$' -v` | 0 | 4 子用例 PASS（压缩前后内容 hash 不变 / 归档幂等 / 失败保留原分区） |
| 7 | I-V21.P1 | data:`internal/serving/dataset_identity_test.go:139` `TestIdentity` | `-run '^TestIdentity$' -v` | 0 | 六分量齐备 7 例 + 与 `evidence.CanonicalHash` 同值 |
| 8 | I-V21.P2 | data:`internal/serving/export_parquet_test.go:215` `TestBidirectionalExport` | `-run '^TestBidirectionalExport$' -v` | 0 | 5 子用例 PASS（反向导出/反向导入均拒绝且零写入、身份/指纹不一致阻断） |
| 9 | I-V21.P3 | data:`internal/serving/promotion_test.go:104` `TestPromotionPath` | `-run '^TestPromotionPath$' -v` | 0 | 7 组 PASS（含「回滚也失败：账目留两条原因且不谎称已回滚」） |
| 10 | I-V21.P4 | data:`reports/v2/E-V21-2/{consistency.md,mutation.log,archive.md}` | `go test ./internal/repoguard -run TestV2Evidence -v` + 读产物 | 0 | 报告含真实 `\copy` 语句与两侧输入 SHA256；`mismatch=0` |
| 11 | I-V21.P5 | data:`internal/serving/cache_test.go:205` `TestSnapshotFallback` | `-run '^TestSnapshotFallback$' -v` | 0 | 5 子用例 PASS（跨 `adjustment_basis` 不回退的反例在内） |
| 12 | I-V21.P6 | data:`internal/lake/lifecycle_test.go:410` `TestArchiveIdentity` | `-run '^TestArchiveIdentity$' -v` | 0 | PASS 0.46s |
| 13 | I-V05.P1 | data:`internal/catalog/catalog_test.go:38` `TestCoverageMatrix` | `-run '^TestCoverageMatrix$' -v` | 0 | 24 项、九列非空、CSV 25 行、缺项显式、入库 CSV 与 `Entries()` 逐字节一致 |
| 14 | I-V05.P2 | data:`internal/catalog/tier_test.go:11` `TestTier` | `-run '^TestTier$' -v` | 0 | PASS |
| 15 | I-V05.P4 | data:`reports/v2/E-V05-3/cost-ledger.csv`（1,384 B）+ `report.md` | 门禁 + 产物检查 | 0 | 采集/维护/延迟/存储/合计逐行账本，非空壳 |
| 16 | I-V05.P5 | data:`internal/normalize/reconcile_test.go:28` `TestDualSource` | `-run '^TestDualSource$' -v` | 0 | 12 子用例 PASS（规则无法裁决时报错不猜） |
| 17 | I-V05.P6 | data:`internal/ingest/quality_gate_test.go:29` `TestQualityGate` | `-run '^TestQualityGate$' -v` | 0 | 七项单项注入各自即拒 + 多项一次全报 |
| 18 | I-V16.P1 | data:`internal/schema/contract_test.go:19` `TestContractModel` | `-run '^TestContractModel$' -v` | 0 | 6 子用例 PASS（`market_statements_contain_the_new_shape_and_are_byte_stable`） |
| 19 | I-V16.P2 | data:`reports/v2/E-V16-1/width-matrix.csv`（32 行）+ `width-matrix.md` | 门禁 + 产物检查 | 0 | 四类补项逐行可 diff，无空单元格 |
| 20 | I-V16.P3 | data:`internal/ingest/new_asset_declaration_test.go:36` `TestOptionsDeclaration` | `-run '^TestOptionsDeclaration$' -v` | 0 | 5 子用例 PASS（缺合约主数据报错点名 `contract_id`/`symbol`/`currency`） |
| 21 | I-V16.P4 | data:`internal/normalize/pit_contract_test.go:19` `TestPITContract` | `-run '^TestPITContract$' -v` | 0 | 9 子用例 PASS（含 no-lookahead / 非交易日 / 缺 effective_at 显式降级） |
| 22 | I-V16.P5 | data:`internal/catalog/slo_test.go:12` `TestSLOWidth` | `-run '^TestSLOWidth$' -v` | 0 | 9 子用例 PASS（未接入资产一律「未接入且不准入」） |
| 23 | I-V16.P6 | docs:`docs/adr/adr-050-contract-data-model.md` | `python tools/check_doc_links.py` | 0 | `Status: Accepted`（2026-12-01）；活跃层 354 条链接 0 断 |
| 24 | I-V31.P1 | data:`internal/ingest/governance_test.go:73` `TestGovernanceSource` | `-run '^TestGovernanceSource$' -v` | 0 | PASS（另有 4 条细分治理用例同组全绿） |
| 25 | I-V31.P2 | risk:`internal/rule/blacklist_test.go:25` `TestBlacklistEntry` | `-run '^TestBlacklistEntry$' -v` | 0 | 24 子用例 PASS（缺原因/有效期拒收、未知键 fail-closed、`as_of` 未来拒绝） |
| 26 | I-V32.P1 | data:`internal/ingest/overnight_test.go:18` `TestOvernightSource` | `-run '^TestOvernightSource$' -v` | 0 | 6 子用例 PASS（海外指标「未覆盖」且非 true/false，符合 ADR-049 D5） |
| 27 | I-V32.P2 | risk:`internal/rule/overnight_test.go:15` `TestOvernightBudgetParams` + `reports/v2/E-V32-1/thresholds.md` | `-run '^TestOvernightBudgetParams$' -v` | 0 | PASS；阈值表如实标「未校准」，启用白名单为空 ⇒ 拒绝启用 |
| 28 | I-V44.P1/P2 | data:`reports/v2/E-V44-1/`（8 个产物：explain.txt / row-sample.csv / two-state-hash.csv / lake-roundtrip.md / identity.md / wide-table.md / matrix-summary.md / mutation.log） | 门禁 + 真库 explain 复跑 | 0 | `explain.txt` 含 `pg_extension=2.17.2`、5 张 hypertable、chunk exclusion；P3/P4 明确标「未覆盖，归 W2」 |

**统计**：28/28 有实现与用例；28/28 的验收命令在本机真实执行且**匹配到具名用例**；无一例 `no tests to run`。

---

## 2. 证据链完整性

### 2.1 登记 ↔ 目录对账（门禁 R-D 的正向判定已由我独立复算）

| 仓 | `COVERAGE.d` 登记数 | `reports/v2/E-*` 目录数 | 对账 | 门禁实测 |
|---|---|---|---|---|
| data | 16（6 个 `[R]/[Q]`：E-V04-3/E-V05-1/E-V05-3/E-V16-1/E-V21-2/E-V44-1；10 个 `[T]`） | 16 | 一一对应，无孤儿、无重复（R-F/R-G 绿） | `go test ./internal/repoguard -run TestV2Evidence -v` → PASS |
| risk | 2（E-V31-1、E-V32-1） | 2 | 一一对应 | 同上 → PASS |
| core | `none` + 「理由：」段（W1 期 core 无产物类验收） | 13（均为 W0 存量 `[T]` + `E-V12-5` 等） | R-C/R-D 绿 | 同上 → PASS（**首跑曾红，见 §2.3**） |

data 的 `[R]/[Q]` 集合与派单 `W1-00` 要求完全一致（`E-V04-3,E-V05-1,E-V05-3,E-V16-1,E-V21-2,E-V44-1`，6 项），无漏登也无多登。

### 2.2 mutation.log 四要素

- 四要素（改坏失败、还原前后 SHA256、逐字节一致、复绿退出码）在 16 个 data 目录 + 2 个 risk 目录中**全部齐备**，门禁 R-E 对每一条都判过（任一条缺项即红，重建时我删过一行做过反向验证，见 §3 的 M6）。
- **真实性独立校验**（不采信日志自述）：
  - risk `E-V31-1/mutation.log` 记「改坏前=还原后=SHA256 `4801B2F5…25BB`」 → 我复算 `internal/rule/blacklist.go` 今天哈希 = `4801B2F58DBC1A0617048349EBF5519F25FB3FE05BD41294277E806358CC25BB`，**逐字符相同**。
  - risk `E-V32-1/mutation.log` 记 `05215C8C…91C9` → 复算 `internal/rule/overnight.go` = `05215C8C3465795BDCB28ED332E9A79136ACBD29EB779F6ED7C913C601B891C9`，**相同**。
  - data `E-V05-1/mutation.log` 记 `COVERAGE.md` = `91CADD29…` → 今天该文件为 `D837CA17…`：**对不上，但属合理**（2026-12-01 登记结构从单文件改为 `COVERAGE.d/` 后重写过），该行只能视为历史快照，不能当今天的真值。
- **未发现「只声称通过」**：16+2 份日志均含具名 FAIL 子用例 + 非零退出码 + 两处 SHA256；无「结论：通过」而无执行痕迹的条目。
- **未发现空壳产物**：所有 `[R]/[Q]` 目录的 md/csv 最小 1,304 B（`E-V31-1` 只有 `[T]`，产物是用例本身），最大 42,693 B；`E-V44-1` 8 个产物均为真实数据摘录（`row-sample.csv` 5,040 B、`two-state-hash.csv` 725 B）。
- **一处历史残留需要说明**：data `E-V05-1/mutation.log` 头部仍留着「mutation #1（未执行）—— 本条尚无产物可破坏」并引用已删除的 `UNCOVERED.md`（commit `ed368fe` 删了残留声明）。同一日志后面追加了 #4~#9 的真实记录，门禁因此是绿的，但**头尾口径矛盾**（详见 §5-E）。

### 2.3 并发会话造成的瞬态（如实标注，未清理）

- **core 门禁首跑红**：`TestV2Evidence` 报 `R-F 失败：E-V17-1 在同一个文件 w3-authoritative-ledger.md 里登记了两次`；两分钟后复跑 PASS。该文件属 W3（`I-V17.*`）在飞登记，**不是 W1 缺陷**，但说明门禁结果对并行写入敏感。
- **data 门禁文件在我复核期间被另一会话改写**：`internal/repoguard/v2_evidence_test.go` 出现 `+29/-11` 未提交改动（R-C 从「全仓互斥」改为「按文件自洽」），mtime 与我的复核时段重叠。我前后两次跑门禁都是绿；**该改动不在 W1 复核范围，未触碰、未清理**。
- 复核前已存在的脏文件（均非本次产生）：data `?? coverage`（构建产物目录）；core ` M internal/repoguard/package_wiring_test.go`、` M reports/v2/COVERAGE.d/w2-event-kernel-parity.md`、`?? pkg/ledger/`、`?? reports/v2/E-V12-5/` 及 12 个 `reports/*.md` 评审稿（W2/W3 施工面）。

---

## 3. 破坏验证（我自己动手复做，6 组）

方法：临时改坏 → 跑具名用例看红 → 用改坏前备份覆盖还原 → 复算 SHA256 与改坏前逐字节比对 → 复跑看绿。备份放在 `%TEMP%\w1recheck`，不落仓。

| # | 目标 | 改坏内容 | 改坏后 | 还原 SHA256 | 还原后 |
|---|---|---|---|---|---|
| M1 | data:`internal/catalog/catalog.go:330` | 首行 `SLO` 置空 | `TestCoverageMatrix` **exit 1** | `3A77C7B4…F424` = 改坏前（逐字节一致） | exit 0 PASS |
| M2 | data:`internal/normalize/pit.go:189` | 短路 `effective_at < announced_at` 校验 | `TestPITContract` **exit 1**，红子用例 `effective_before_announced_is_refused_(no_lookahead)` | `CD32BB39…857F` = 改坏前 | exit 0 PASS |
| M3 | data:`internal/ingest/gate.go:276` | `if true \|\| rule.Pass(observed)` | `TestQualityGate` **exit 1**（`quality_gate_test.go:87` 6 处断言炸） | `0A222219…6EFB` = 改坏前 | exit 0 PASS |
| M4 | data:`internal/lake/writer.go:76` | 删 `sortRows(rows)` | **E-V04-1 主判据 `TestParquetRoundTrip` exit 0（存活）**；整包 `go test ./internal/lake` **exit 1**（`TestLifecycle`、`TestArchiveIdentity` 红） | `1B5D8482…8645` = 改坏前 | 整包 exit 0 |
| M5 | data:`internal/serving/dataset.go:123` | `Calendar: calendar` → `Calendar: nil` | `TestDatasetIdentity` **exit 1**（子用例「同一 metadata 两次派生同 hash」） | `16B6FC17…3012` = 改坏前 | exit 0 PASS |
| M6 | data:`reports/v2/COVERAGE.d/d-11-cost-ledger.md` | 删 `E-V05-3` 登记行 | `TestV2Evidence` **exit 1**，`R-D 失败：… 未登记的 E-* 证据目录 [E-V05-3]` | `D96069DC…2EB0` = 改坏前 | exit 0 PASS |

**M4 是一条值得记的「变异存活」**：`E-V04-1` 的主判据对「写侧排序」不敏感——因为夹具本身已有序，且内容 hash 的稳定性判据比的是「同一输入三次写」而非「乱序输入同 hash」。排序不变量实际由 `E-V04-4`（`TestLifecycle` 压缩前后内容 hash 不变）与 `E-V21-2`（`TestArchiveIdentity`）守着。**结论：`E-V04-1` 全绿不能当作「排序确定」的证据**，这不构成缺陷，但后续若有人删排序，红的是 E-V04-4/E-V21-2，不是 E-V04-1，归因时别找错用例。

收工核对：`git -C tellurion-data status --porcelain` 与复核前一致（仅原有 `?? coverage`，外加 §2.3 所述他人 `M internal/repoguard/v2_evidence_test.go`），`git diff --stat` 对我改过的 5 个源文件为 0。

---

## 4. 口径一致性（三处对账）

### 4.1 `TableNames()` ↔ 实际 DDL

| 项 | 实测 | 结论 |
|---|---|---|
| `schema.TableNames()` 长度 | 33（`schema_test.go:273` `require.Len(t, TableNames(), 33)` 通过） | 一致 |
| DDL ↔ 表名双向 | `TestTableNames_MatchCreateStatements` PASS（DDL 建了未登记 ⇒ 红；登记了未建 ⇒ 红） | 一致 |
| 文档声明 | `docs/db-schema.md:84`「实测 33 张（`market` 29 + `ingest` 4）」 | 一致 |
| 迁移脚本对账 | `TestMigrationTableListMatchesSchema` PASS（`0001` 清单 ⊆ `TableNames()`，新增表必须进 allowlist） | 一致 |

### 4.2 connector / 声明 / data_type 计数 —— **不一致（2 处）**

| 处 | 写的 | 实测 | 差异 |
|---|---|---|---|
| data:`internal/assembly/assembly.go:115,125,137,140` | 「**12 个** connector」 | `internal/ingest/connectors.go:136` 自述并实测为 **17 个**；`declarations_*.go` 共 17 个文件 | **-5**：W1 的 D-16（options/convertible/futures/overseas）、D-19（governance）、D-20（overnight）加了 connector，装配面注释没跟上 |
| data:`docs/db-schema.md:189` | 「`tellurion:pkg/data/source/declarations.go`：**18 条声明、去重 15 个 `data_type`**」 | 该文件在 core **已不存在**（`pkg/data` 已删，实测 MISSING）；本仓 `internal/ingest/declarations_*.go` 的声明条目约 **28 条** / 17 个 connector | 路径失效 + 计数过期 |

### 4.3 设计 §3 E-ID 数量 ↔ 登记数量

| 项 | 实测 | 结论 |
|---|---|---|
| 设计 §3 矩阵行数 | **154** | — |
| 三仓门禁常量 `v2DesignEIDs` | **154**，与设计集合 `Compare-Object` 差集为空（逐 ID 相同） | 一致 |
| `check_design_trace.py` | `高层 V 点 259 / 实现 I 点 259 / E 判据 154 / 矩阵行 154`，PASS | 一致 |
| 本仓登记数 | data 16 / risk 2 / core 13（`none` + 理由） | 与其波次归属一致，无越界登记 |

---

## 5. 问题清单

### 必修（出关前，预计 15 分钟内可完成，只改文档/注释）

- **A（中）** `data:internal/assembly/assembly.go:115/125/137/140` 的「12 个 connector」应改 **17**，否则后续 agent 按注释推断装配面会漏 5 个源。
- **B（中）** `data:docs/db-schema.md:189` 应删除对已删除 core 路径 `pkg/data/source/declarations.go` 的引用，并按本仓实测改口径（17 connector / 声明条数以实际为准），否则「门覆盖面」的判据本身是过期的。

### 应修（不阻塞出关，建议 W2 派单前一并做）

- **C（低）** risk `reports/v2/COVERAGE.d/w1-00-evidence-gate.md` 把 `E-V32-1` 写在「当前未覆盖」下，但同目录 `thresholds.md`（5,082 B）与 `mutation.log` 已交付；「未覆盖」易被读成未交付，应改为「阈值未校准（预期行为）」这一准确口径。
- **D（低）** 同一文件里 `E-V31-1` 只出现在「> 提醒：… `reports/v2/E-V31-1/list-model.md`」这一引文行，被门禁解析器当作 `[R]/[Q]` 登记；设计 §3 中 `E-V31-1` 是 `[T]`。属于靠文本巧合过关，应把 `E-V31-1` 明确写进 `[T]` 段、把提醒行与登记行分开。
- **E（低）** data `reports/v2/E-V05-1/mutation.log` 头部留着「mutation #1（未执行）」并引用已删除的 `UNCOVERED.md`，与当前「已交付」状态矛盾；建议保留为首段但补一行「2026-12-01 已由 #4 取代」。

### 观察（记录即可，无需动作）

- **F** 门禁结果对并发写敏感：复核期内 core 因 W3 在飞登记出现瞬时 `R-F` 红、data 的门禁文件被另一会话改写（`+29/-11`）。两次实测均绿，但「门禁绿」只能在 `git` 索引稳定的时点当作结论。
- **G** contracts 仓有 `reports/v2/{E-V01-1,E-V28-1,E-V29-3,E-V31-1,E-V33-4}`，但没有 `COVERAGE.md`/`COVERAGE.d` 与 `TestV2Evidence`（`W1-00` 只要求 core/data/risk 三仓）。W1-01 的 `E-V31-1/hash-vector.md` 因此无门禁守护，靠人读。

---

## 6. 未覆盖与边界（如实登记）

- `TestSchemaReplay_TwoRunsLeaveShapeUnchanged`：需 `DATA_TEST_DSN`，本次 SKIP（我只断言了需要它的那一条跳过，未冒充通过）。
- timescale 真库腿：**已带 DSN 复跑通过**；不带 DSN 时按设计 SKIP，这个「绿」不算数（本复核没有把 SKIP 当 PASS）。
- 未复核项（不属 W1）：W2/W3 的 `E-V12-*`、`E-V17-*`、`I-V33.P1/P3~P6` 等；core 里在飞改动一律只标注不评判。
- `data:reports/v2/E-V21-2/consistency.md` 的抽检数字（22,234 / 1,112 / 0）我核对了其 SQL、来源与哈希口径，但**未重跑**那次 `\copy`（需在部署库重导 22k 行）；结论按「证据形态合格、数字自洽、未独立复算」记录。

---

## 7. 复跑指令清单（任何人可原样再跑）

```powershell
# 0) 三门禁
cd c:\Users\ruoxi\Workspace\tellurion-data   ; go test ./internal/repoguard -run TestV2Evidence -v
cd c:\Users\ruoxi\Workspace\tellurion-risk   ; go test ./internal/repoguard -run TestV2Evidence -v
cd c:\Users\ruoxi\Workspace\tellurion        ; go test ./internal/repoguard -run TestV2Evidence -v

# 1) W1 主判据（data）
go test ./internal/lake    -run 'TestParquetRoundTrip|TestMmapEquivalence|TestLifecycle|TestArchiveIdentity' -v
go test ./internal/serving -run 'TestDatasetIdentity|TestIdentity|TestExportParquet|TestBidirectionalExport|TestPromotionPath|TestSnapshotFallback' -v
go test ./internal/catalog -run 'TestCoverageMatrix|TestTier|TestSLOWidth' -v
go test ./internal/normalize -run 'TestDualSource|TestPITContract' -v
go test ./internal/ingest  -run 'TestQualityGate|TestOptionsDeclaration|TestGovernanceSource|TestOvernightSource' -v
go test ./internal/schema  -run 'TestContractModel|TestTableNames_MatchCreateStatements' -v

# 2) 真库腿（需 W1-02 容器在跑）
$env:TIMESCALE_TEST_DSN='postgres://postgres:postgres@127.0.0.1:15433/v04_hypertable_test?sslmode=disable'
$env:TIMESCALE_TEST_BARE_DSN='postgres://postgres:postgres@127.0.0.1:15433/v04_noext_test?sslmode=disable'
go test ./internal/timescale -run 'TestHypertableBootAndChunkExclusion|TestBootFailsClosedOnBareDatabase' -v

# 3) risk / contracts
cd c:\Users\ruoxi\Workspace\tellurion-risk       ; go test ./internal/rule -run 'TestBlacklistEntry|TestOvernightBudgetParams' -v
cd c:\Users\ruoxi\Workspace\tellurion-contracts  ; go test ./risk -run 'TestGoldenVector_SnapshotHash|TestFrozenLiterals|TestSnapshotHash_Rejections' -v

# 4) 文档追溯
cd c:\Users\ruoxi\Workspace\tellurion-docs ; python tools/check_design_trace.py ; python tools/check_doc_links.py
```
