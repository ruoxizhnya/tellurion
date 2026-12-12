---
status: active
last-verified: 2026-12-09
verified-by: 2026-12-09 V3 测试计划覆盖补齐轮（G2/G6–G11 共 29 条用例落 `docs/test-plans/v3.yaml` v0.2.0；两条新 devkit 探针；TP-G4-05 破坏点订正；证据 `%TEMP%/v3runs/20261209T1115Z-v3-353f338/report.md`）；此前：2026-12-08 V3.0 M4 全面收口轮（三条既有红收口：E-V44-3 维持 absent 但理由重登记 + 新增 `reports/v2/E-V44-3/mutation.log` 与 `COVERAGE.d` 登记（`[R]` 四要素齐）；`docs/TASKS.md` §八 census 行补 `§八 0`；core 真库腿 `-tags=integration ./pkg/storage/... ./pkg/backtest/...` 在隔离库 `tellurion_core_m4_test` 全绿；`cmd/analysis` 测试侧 `gin.SetMode` 数据竞争按 AUD-12 既有规则清除（16 个测试文件删冗余调用，`TestMain` 保留唯一一次写）后带 DSN `-race` 复跑绿）；此前：2026-12-07 V3.0 M1 core 腿边界登记（§七 三条：`CORE-V3-M1-DECISION-ID-LEGACY-CANONICAL` / `RISK-V3-M1-RISK-EVENTS-DECISION-ID` / `CORE-V3-M1-EVENT-KERNEL-ABSENT`；证据 `reports/v2/E-V44-3/real-stack.md` 六条判据全 PASS + 真实 PG 落库 `version_hash` 与契约编码器逐字复算相等，`reports/v2/E-V44-3/baseline.md` 两张基线清单（不带 DSN 3 包 7 条全为缺 DSN 的 fail-loud；带 DSN 0 红、13 条 opt-in 跳过）；`go build`/`go vet` exit 0、`gofmt -l` 空）；此前：2026-12-01 kit `v0.6.0` + contracts `v0.13.0` 双 pin 升级与 V-06.P3/P4/P5 落地（判据 `TestProcessConsumption` / `TestEstimateUnavailable` / `TestProcessProvenance` 真跑绿，能力收紧回归 `TestLegacyServiceTokenIsRejectedByParseServiceToken` 绿，全仓 `go build`/`go vet`/`go test` 绿；`CORE-REGIME-TREND-SLOPE-SIGN`（DD-10）同日修复并补方向可达判据）；此前：2026-12-01 I-V17.P7 决策时点价捕获落地（E-V17-4 绿、4 条破坏验证红/还原绿、design 计数 260/155 自洽；实盘账本写点按裁决挂起为 `CORE-V2-V17-ARRIVAL-LEDGER-WRITE`，重开条件 = X6c）；此前：2026-12-01 V2.0 W0 core 侧 14 条落地（`3162b50`…`191015f`，判据 15 条全绿、破坏验证 12 条真做真还原、覆盖率 69.2% ≥ 67%；唯一红为 `e2e/tests` 两条外部栈数据前置缺失，已逐条写明不声称通过）；此前：2026-12-01 `CORE-V2-P1A-DATA-VERSION-READSTATUS` 按 ADR-043 改判（状态不落冻结读面，由内容指纹/版本派生；原「加列 + 第 16 键」作废，改立派生口径 + 两条冻结守卫）；此前：2026-11-30 订正 `CORE-V2-P1A-REPLAY-BITWISE`（真栈复跑 114 vs 108 笔的根因 = `pkg/strategy/expression/risk.go` top-N 的 map 序 + 无平手裁决，与 seed 无关；删掉引擎墙钟播种、补默认路径 3 连跑用例、原结论范围收窄，破坏验证红/逐字节还原绿）；此前：2026-11-30 W7 总验收收口 `CORE-AUDIT-FULLSTACK-2026-11`（对齐门 bh/quarterly 双腿 exit 0；破坏验证三腿改坏必红/还原必绿；五角审查 core 侧 21 条发现重核无悬空项，新发现 R1 登记不修复）+ 7 条 ⏸ 重开条件复核（全部仍不成立，逐条证据见 `reports/test-2026-11-30/summary.md` §7/§8）；此前：2026-11-30 收口 `CORE-BACKTEST-ASYNC-WRITETIMEOUT`（长任务载体选异步，同步腿单请求写截止时间延长 `cd02b6c`；真栈 300 只 × 20 日 HTTP 200/144.7s）、`X-PROBE-CANONICAL-HEALTHZ`（compose ai-service 探针改 `/healthz` + 护栏）、`X-COVERAGE-FLOOR`（11 个有测试的仓逐仓核销）；此前：2026-11-30 立单 `CORE-BACKTEST-ASYNC-WRITETIMEOUT`（同步回测 60s `WriteTimeout` 致大池长区间 EOF；实测 300 只 × 11 日 66.4s，判据 300 只 × 20 日不 EOF）；此前：2026-11-30 迁入并收口 `CORE-XREPO-MIGRATION-023-COLDSTART`（迁移器加 advisory lock `8e6bdec`，去锁稳定复现 pg_type 唯一键）；此前：2026-11-30 真栈跨仓验收收口（`CORE-V2-P1A-SNAPSHOT-ASOF-NOT-IDENTITY` ✅：data `c0aa3c8` 修复后同一请求连跑两次均 200/completed，`dataset_snapshot_hash=363e2c72…` 两行一致）；此前：2026-11-30 真栈跨仓联跑取证（core `6cf6d381…` == data `6cf6d381…`，六分量一致；同请求二次 500 立单）；此前：2026-11-30 v2 P1a② 收口三单（`CORE-V2-P1A-DATASET-HASH-PARITY` core 腿 `78816ff` / `CORE-V2-P1A-RESOLVE-AUTH` `ee4b2af` / `CORE-V2-P1A-ENGINE-VERSION-STAMP` `f41d7e3`）；此前：2026-11-30 v2.0 门禁立单并按 ODR-075 落四条裁决（C-2 入 hash ⇒ P1a② 拆为 `CORE-V2-P1A-DATA-VERSION-WIRING`（填空）+ `CORE-V2-P1A-REPLAY-BITWISE`（重放证据）；C-1 接线 ⇒ P1a④ 转 ⬜；P1c 归 analytics；ADR 只起草 ① 并推进 Accepted（授权代裁）；施工顺序 C-2 → C-1；P1c 退市证据 / P1d ⏸ / P2a ⏸ 见 §一 末「v2.0 门禁任务单」）；`CORE-BACKTEST-ENGINE-SPLIT` 的作废标记由 ✅ 改 ❌，原文与裁决原样保留）；此前：2026-11-13 九条挂起裁决 · core 侧落账——`CORE-STOCKSTATE-DISPOSITION` 退役 / `CORE-DEAD-PACKAGE-DISPOSITION` 交易三包退役 / `CORE-TEST-EVIDENCE-VERSIONED` CI artifact / `BROKER-LIVE-LOOPBACK-GUARD` 保持 Warn 并成文 / `X-CI-WINDOWS` 交叉编译门（五条原文与施工记录移入 `archive` §二十七）；`CORE-BACKTEST-ENGINE-SPLIT` 裁决不做（原文保留在本文件、标 ✅ 作废，引擎代码零改动）；2026-11-13 五角审查立单 → 同日施工收口 10 条并归档（档 3 四条 / 档 4 四条 / 档 5 两条，正文与施工记录逐字移入 `archive` §二十六；`CORE-S1-EXIT-EVIDENCE` 按主任裁决落 ⏸；`X-COVERAGE-FLOOR` / `X-CI-BASELINE-PIN` / `X-PROBE-CANONICAL-HEALTHZ` 标注 core 腿已落、留伞待对侧仓）；2026-11-13 五角审查立单（只立单不施工）——档 2（产品设计）新立 `CORE-S1-EXIT-EVIDENCE` ⬜ 与 `CORE-STOCKSTATE-DISPOSITION` ⏸；档 3（实现）新立 `CORE-REPOGUARD-HANDLER-WIRED` / `CORE-DATA-URL-SINGLE-DEFAULT` / `CORE-API-V1-INDEX` / `CORE-BACKTEST-REQUEST-UNION` ⬜、`CORE-BACKTEST-ENGINE-SPLIT` / `CORE-DEAD-PACKAGE-DISPOSITION` ⏸，并新增 §四 跨仓伞 `X-PROBE-CANONICAL-HEALTHZ`；档 4（测试）新立 `CORE-E2E-FAIL-LOUD` / `CORE-INTEGRATION-TAG-CI` / `CORE-COVERAGE-FLOOR` / `CORE-TEST-HERMETIC` ⬜、`CORE-TEST-EVIDENCE-VERSIONED` ⏸，§四 伞 `X-COVERAGE-FLOOR` / `X-CI-BASELINE-PIN` / `X-CI-WINDOWS`；档 5（文档与代码一致性）新立 `CORE-OPENAPI-MEASUREMENT-INDEX` / `CORE-CONTRACTS-DIR-NAMING`；此前：2026-11-11 全面审查 W7 台账立单（A5 授权）——§一 新立 12 条 core 六字段单（`CORE-PG-BACKUP-DR` / `CORE-CI-IMAGE-GATE` / `CORE-REDIS-EXIT` / `CORE-MIGRATION-REPLAY-GUARD` / `CORE-K8S-EXIT` / `CORE-DEAD-PROXY-SCREEN-VERIFY` / `CORE-CI-ARCHIVE-LINKS-FIX` / `CORE-DEPLOY-DRIFT-PARAM` / `CORE-RUNNER-FLAKE-RESIDUAL` / `CORE-FEE-ROUNDING-ASSERT` / `CORE-RESULT-RETENTION` / `CORE-REFS-TRAILER-RULE`），新增 §四 5 条跨仓批次伞（`X-DEP-BUMP-CONSUMERS` / `X-AGENTS-DEPENDENCY-TABLE` / `X-CI-RACE-STATICCHECK` / `X-PROBE-NAMING` / `X-LOW-CLEANUP`）；证据坐标引 ODR-068~073（`tellurion-docs:docs/archive/odr/`）；本轮只立单不修复，施工另逐单授权；2026-11-11 DDD 边界审查落单（新增 §三 13 条台账；新立 `CORE-FACTOR-DERIVED-GUARD` / `CORE-FACTOR-DEAD-PROXY` / `CORE-SPEC-FACTOR-ENDPOINTS-STALE` / `CORE-COMPOSE-FACTOR-COMMENT` / `CORE-ANALYSISARTIFACT-RETENTION` / `CORE-MARKET-INDEX-DAILY-EXCEPTION`；跨仓裁决 ADR-038~041）；2026-11-11 `CORE-FACTOR-CACHE-WRITER` 裁决（ADR-037：`factor_cache` 是分析上下文的读模型，owner=core、形态=消费点按需实时，不新增数据库写者；否决 core 预热作业与归 data，四条落地卡点与重开条件已写入任务单，本轮不实现）；2026-11-11 本地编排收敛为单一 `docker-compose.yml`（撤销 QT-79 代裁 `D-DEPLOY-1 = A`，见归档 §二十三 `CORE-COMPOSE-UNIFY`）：默认 4 服务 + `--profile full` 4 服务、broker 进默认栈、数据库走宿主机原生 16.15、e2e 高额度改命令行 env；2026-11-11 登记 `CORE-RISK-REMOTE-FALLBACK-DEAD`（`risk_service.url` 的三处远程回落恒不可达，本轮只文档化：`config/analysis-service.yaml` 注释 + `docs/SPEC.md` §主要配置段 写实，代码零改动，待裁决删 or 接线）；改写 `CORE-BROKER-STARTUP-PRECONDITION` 的前提（实测三种编排都没给 core 注入 `BROKER_URL`，先后顺序问题排在接线之后）并给 `CORE-BROKER-RUNTIME-RECHECK` 补行号；2026-11-10 data-service 部署面收口（compose 改跨仓镜像 + `DATABASE_URL`/`DATA_MARKET_SCHEMA`，e2e 删死覆盖，k8s configmap/deployment 补 schema 与 DSN，`check_deploy_consistency.py` 新增 5e + 跨仓读取点；checker `exit 0`，四条破坏验证真做真还原；Docker daemon 不可达，未跑容器腿）；2026-11-10 晚 `QT-32` 真资产服务端到端取证（新增 opt-in `cmd/analysis/wiring/strategy_asset_live_test.go`：对真 `assetservice` 进程走 create → source → 登记 artifact → validate → promote(`X-Actor`) → `promotions` 审计读 → `CheckStrategyRef` 放行 `{id}@{v1}` 与 latest；拒绝两条真实路径 = v2 版本 hash 404 `strategy_not_found` / v2 artifact hash 409 `strategy_not_promoted`；`ASSET_SERVICE_URL=http://127.0.0.1:18090 go test ./cmd/analysis/wiring -run TestStrategyAssetGate_LiveAssetService -count=1 -v` PASS，未设 env 时 SKIP；破坏验证把状态位判定临时 `&& false` ⇒ 红，按备份还原本文件 `sha256=E2CBBAC6…712DFF4A` 一致、复跑绿）；2026-11-10 有库腿实测 + `QT-82` 收口（独立 PG 16.15 `:5433` 库 `tellurion_core`：先补 `NewPostgresStore` 运行时迁移、再按序 psql 应用 `migrations/0000000{1,2,3}/up.sql`，`pkg/storage` 11 条有库用例全绿；`pkg/marketdata` 3 条 / `pkg/backtest` 1 条 / `pkg/expression` 1 条原因 `ohlcv_minute`、`market_activity`、`stock_sector_map` 已随数据面退役且全仓无 DDL 而红，裁决 ①a 后新增 `pkg/testenv/market_tables.go` 形状镜像夹具并接入三处测试，5 条全绿（`EXIT=0`），破坏验证删表 + 撤夹具 ⇒ 重回 42P01 红、还原后复绿；`docs/SPEC.md` §数据归属 与 `AGENTS.md` 第 3 条已写跨仓只读表清单）；`QT-32` K11 执行侧闸门（2026-11-10：`strategy_ref` 非空先在资产服务过「`status=promoted` + promote 审计留痕」闸门，同步 handler / worker 旁路 / provenance 身份覆盖三处落地，空 ref 内置路径逐字节不变；三条破坏验证真做真还原、`gofmt -l` 空、`go vet ./...` = 0、`go test ./... -count=1` = 0（ok=70）；strategy 侧读面 `SVC-STRAT-G3-B` 同步 commit `92573b5`）；`QT-32` 收口（2026-11-10 晚：dsl 载体 promote 代裁 B = 不开放无 artifact 载体的版本级 promote，strategy `Promote` 对 builtin/dsl/external 显式 400 `unsupported_carrier` + 两条测试腿 + 破坏验证真做真还原；core 侧闸门无需改动——这三类版本 resolve 恒 404、不会被假放行；`tellurion-strategy` 全套 `gofmt -l` 空 / `go vet` = 0 / `go test ./... -count=1` = 0）；`QT-78` 收口（2026-11-10：真栈真 run `203ae0a198dd02f0530aeb70dfc0c036` 产出 portfolio-snapshot / factor-exposures 两类载荷且 hash 非空、analytics 两条归因恒等式 |Δ|=0、删持仓反证腿真跑出 409 `missing=holdings`；同批修掉「收尾强平清空期末持仓」与「发布期误读引擎级因子缓存」两条生产路径缺陷，`go build/vet/test ./... -count=1` 全 0）；`SVC-CORE-AI-RETIRE` 收口（2026-11-10：七表 DDL/索引/读写实现/启动 seed 清零，当场实测 ①写点 6→0 ②seed 3→0 ③DDL 7→0；core 新增 `internal/repoguard/storage_ai_tables_retired_test.go` 三条反向护栏 + agent 侧缺表尝试，三处破坏验证真做真还原、`go build/vet/test ./... -count=1` 全 0）；`SVC-RISK-G3` 跨仓收口证据（2026-11-10：core 侧新增 `pkg/risk` 新旧限额对拍测试；真 PG + 真 risk 进程的告警投递演练跑出真实行、停服后 outbox 转 `failed/attempts=3` 不静默丢；演练痕迹已清、生产代码零改动）；`SVC-CORE-AN-RETIRE` 收口（2026-11-09：归属裁决 = 保留并冻结；生产侧 import 冻结为 3 条、repoguard 新增/减少均红、破坏验证真做真还原、`go build/vet/test ./... -count=1` 全 0）；`SVC-CORE-RISK-RETIRE` 收口（2026-11-09：14 个 `risk_manager.*` 读点归零、5 个 `alert.*` 阈值改代码常量、`resolve_enabled` 出厂 true、新增 `pkg/risk` 快照换算与 wiring 装配测试、`go build/vet/test ./... -count=1` 全 0）；`SVC-CORE-STRAT-RETIRE` 收口（2026-11-09：三条 grep 生产侧归零 0/0/0、删 DDL / storage 5 方法 / `pkg/strategy/db.go` DB 腿、新建退役护栏 + 两条破坏腿真做真还原、`go build/vet/test ./... -count=1` 全 0）；`SVC-CORE-RUN-RETIRE` WF 半边收口（2026-11-09）；`SVC-CORE-DATA-RETIRE` 收口（2026-11-08：④ 四条 grep 生产侧归零 0/0/0/0、新建退役护栏 + 破坏验证真做真还原、`go build/vet/test ./... -count=1` 全 0；库侧用例因未设 `TEST_DATABASE_DSN` 按既有约定 skip）；`SVC-DEPLOY-01` 收口（2026-11-08：聚合 compose 栈 `up -d --build --wait` EXITCODE=0、7/7 容器 healthy；同轮修 `strategy` 缺 `JWT_SECRET` 的启动闸缺陷；宿主机 PG 占 5432 ⇒ postgres 宿主端口用临时 override 5433，已在正文如实登记）；跨仓补裁 #11~#13 落档（2026-11-08）；QT-77 结案（2026-11-07 晚：真 PG + 真服务补齐风险 resolve 200 / data ingest 200 / 无 token 401 与空 token 破坏腿；同批在 risk 修 PG approve 撞主键缺陷，见 QT-77 ⑥/⑥b/⑦）；QT-51 收口合入（2026-11-07：`task/qt51-execution-port` rebase 到本地 `main@b3f100e` → 唯一冲突 `docs/TASKS.md`（保留 main 侧）→ ff merge `a2e388a`；回滚点 tag `archive/qt51-execution-port`；四道门禁真退出码全 0、`ok`=70 / `FAIL`=0；等价性摘要 `60a2713b…` 与归档报告同值；破坏验证真做真还原）；第五轮·ADR-036 并行服务化 MVP（2026-10-26：六仓=服务、G0/G1/G2 并行、G3 切读串行、旧实现退役总单）；第四轮·目的对齐审计（2026-10-26，见 `docs/design/qt-decoupling/purpose-alignment-audit-2026-10-26.md`；不改既有单状态，只加审计指针）。第 4 代换代（2026-10-20）；**2026-10-20 补分仓批次（ADR-D29 / QT-05~09）与改名批次（ADR-D30 / QT-60）**。来由：ADB-029 abi v2 裁决（D24/D25/D26/D28）+ P0 第二轮深度审查（`docs/design/qt-decoupling/p0-round2-review.md`，N1~N9）。本代 30 张新工单**全部可追溯到设计文档的具体节**（无一条来自猜测）；第 3 代 6 项（DBT-13~18）经前提复核后原样延续。第 3 代正文已归档到 `archive/TASKS-2026-10-20-archived.md`。**2026-10-21 任务台账批量重分布**：QT-05 主单 → `tellurion-contracts`（kit 腿拆 QT-05-B → `tellurion-kit`）、QT-17 → `tellurion-agent`、QT-40~45 + QT-41b → X 线 6 个服务仓（各自 `docs/TASKS.md` 正式六字段单，「占位仓不写正式任务单」旧约定作废）、QT-61 按腿拆分登记（agent/ui 各留本腿记录，core 本文件为完整四腿权威版）；本仓台账收缩为**总序 + 指针**，迁出单正文不镜像。**2026-10-23 B6**：QT-10/11/22 落点已核（只加「落点已核」注记，不改六字段语义），W1 七单仓归属见 `docs/design/qt-decoupling/w1-repo-ownership.md`。**2026-10-23 C1**：QT-07 S2 ①~⑤ 与 QT-09 ①~⑤ 落地（双仓 tag、pin/仓边护栏 18 腿、契约语料 33 条三侧自检、`make contracts-conformance`）；⑥ S3 仍等 QT-50 + QT-17。**2026-10-25 B6-1**：QT-07 ⑥ **S3 结案**——agent 侧已删 `replace tellurion => ../tellurion`（三查：零 import / `go.mod` 无 require 无 `=>` / CI 不 checkout core），core 侧同批清空两条为它开的过期容忍（`check_contract_pin.py` 的 `LOCAL_REPLACE_WHITELIST` 清空 + `check_repo_autonomy.py` 的 `KNOWN_GAPS` R1 行），夹具腿翻成「不在白名单 → 红」；18 腿自证、9 pin 实扫、12 仓全量三查全绿，取证与破坏验证见 QT-07 ⑥ 结案两条。**同日 裁-17**：B6-2「服务间凭证传递」的派工前提经源码实测订正为三条面（只有 `core→risk` 与 `analytics→上游` 是真 401；本仓 `authz` 不管读面；compose 里 `data-service` 未接 `JWT_SECRET`；`tellurion-data` 那四条路径没进策略表 ⇒ 403，token 不解决）—— 0 代码，落 QT-50 未落第 5 条。2026-11-12 `CORE-FACTOR-CACHE-WRITER` 按 ADR-037 D2 实现收口（run 级按需求值 + 门禁只读 run 级物化；`public.factor_cache` 标为退役遗留表，删表与读面清理另立 `CORE-FACTOR-CACHE-RETIRE`）；`CORE-REDIS-EXIT` / `CORE-BACKTEST-RANGE-COVERAGE` / `CORE-BACKTEST-OPS-TEXT` / `CORE-FACTOR-CACHE-RETIRE` 同日收口并归档；2026-11-12 `CORE-MIGRATION-REPLAY-GUARD` 收口（迁移改为「每条一事务 + 账本 `core_schema_migrations`（版本 + 指纹 + 应用时间）」：已应用同指纹跳过，指纹不符或账本领先于代码拒绝启动，存量库首次接管重放幂等 DDL 并记账；集成用例覆盖半途失败、重启续跑、接管与拒绝启动）；2026-11-12 `CORE-CI-ARCHIVE-LINKS-FIX` 收口（归档层 60 条相对链接补层级、2 处失效配置引用加「已删除」注记；`check_doc_links.py --include-archive` 由 60+2 条红转绿，两条破坏验证真做真还原）；2026-11-12 `CORE-STRATEGY-SCREEN-FALLBACK-DEAD-UPSTREAM` 按裁决 B1 收口（`value_screen` 多票删死腿、改为可诊断 `contracts.ErrDataGap` ⇒ 逐日 `data_gap_skipped`、终态 `invalid`；`multi_factor` 只删死腿、控制流不变；`retiredUpstreamAllowlist` 归零 + 4 条正向对照；真验红：改前同一引擎用例 `completed`、改后 `invalid`）。2026-11-12 `CORE-STRATEGY-MULTIFACTOR-PSEUDO-VALUE` 收口（本地价量路径的 `valueScore` 实为价格区间，裁决选 ②：价值维度缺席、quality/momentum 重归一化，Factors/Metadata 标记可追溯）；同批 `CORE-STRATEGY-SCREEN-LOCAL-VALUE` 立单（C 方案，值维度读路径 `pkg/storage/daily_basic.go` 已就位：PIT `trade_date <=` 取最近一条、`pe_ttm`→`pe` 回退且来源可见、市值万元→元单点换算、NULL = 该票当日不参与筛选；映射单测 + 真库反例绿）；2026-11-12 `CORE-STRATEGY-SCREEN-LOCAL-VALUE` 收口并归档（C 方案落地：run 内 daily_basic 快照 + fundamentals ROE，`pe<=`/`pb<=`/`roe>=` 单多票统一生效，零覆盖与 <50% 低覆盖按 B1 报 `ErrDataGap`，provenance 暴露 `pe_source`/覆盖数；commit `1317934`、`de85f71`）；2026-11-12 `CORE-CI-IMAGE-GATE` 收口并归档（CI 新增 `image-build` job 真跑 `docker build -f Dockerfile.service .`，检查器补 compose build 面与 `go build ./cmd/xxx` 目标目录两项静态检查；破坏验证改坏构建目标 ⇒ 检查器 exit 1 + 真构建 exit 1，还原后 SHA256 一致；commit `dd5a98f`）；2026-11-12 `CORE-K8S-EXIT` 收口并归档（7 份清单移入 `deploy/k8s/archive/`，检查器加「活跃层必须零清单」守卫、退役态明说跳过范围；12 仓 grep `kubectl apply`/kustomize/helm 零命中；破坏验证放回一份清单 ⇒ exit 1、删除后 exit 0；commit `480aab9`）；2026-11-12 `CORE-REFS-TRAILER-RULE` 收口并归档（`Refs:`/`Reviewed:` 改可选、任务号可追溯仍为硬约束、不回填历史；取证按实测订正为「少数带 trailer」并写入 AGENTS；commit `cca11ec`）；2026-11-12 `CORE-RESULT-RETENTION` 收口并归档（明细 90 天 / run 级汇总与 provenance 365 天 / 被引用的结果永不删；时间基准 `finished_at`、清理留 `detail_purged_at`、引用判定按真实表且拿不准即保留、运行中跳过、逐 run 事务 + 幂等 + dry-run；commit `f50affe`、`1d07a39`、`5af46cb`）；2026-11-12 `CORE-RISK-REMOTE-FALLBACK-DEAD` 收口并归档（裁决 = 删：删三处恒不可达的 HTTP 回落与 `risk_service.url`，无 RiskManager 即 fail-closed；AST 护栏 + 三条 fail-closed 行为腿、破坏验证真做真还原；commit `5729395`）；同日 `CORE-RISK-CREDENTIAL-PATH` 三态鉴权真跑取证（无 token 401 / viewer 403 / service 200，隔离实例、凭证不入库；commit `a916a51`）；`X-PROBE-NAMING` 收口归档（data 摘 `/health` 别名后 e2e 复验全绿）；`CORE-ANALYSISARTIFACT-RETENTION` 复核 T1 未触发（commit `ee9a8cf`）；台账口径订正：挂起 23 条中 core/risk 两条 CREDENTIAL-PATH 为同一缺口两侧；2026-11-12 `CORE-AUDIT-FULLSTACK-2026-11` 全栈运行时验收（复用运行中的 `--profile full` 栈：8/8 健康、开放态鉴权、数据面读写、momentum / multi_factor / value_screening 三策略 completed、UI 四路由渲染通过；4 项未覆盖各有原因，W1~W7 未完成，保持 🔶）；2026-11-12 `CORE-BROKER-STARTUP-PRECONDITION` 收口归档（文档腿补齐：deploy README 启动前置 + 三类失败原文、runbook 补 `wait-for-deps` entrypoint 阶段；k8s 腿随 `CORE-K8S-EXIT` 退役消失；隔离容器真跑 broker 不可达 ⇒ exit 1 且点名依赖）；2026-11-12 四条 X 伞逐仓只读复核：`X-DEP-BUMP-CONSUMERS`（kit pin **6 仓**均为 `v0.5.0`；broker **未引入 kit**、不是 pin 落后；7 仓 pgx `v5.11.0` / go `1.26.11` + `govulncheck` 门，本轮独立复跑 EXIT=0）、`X-AGENTS-DEPENDENCY-TABLE`（6 仓 AGENTS §4 与 `go.mod` 一致；broker 未引入 kit）与 `X-LOW-CLEANUP`（5/5 腿）关账归档；`X-CI-RACE-STATICCHECK` 收口归档（7/7 腿：CI 步骤 8/8 + ui 构建门；AGENTS §2 覆盖面 data `8bc33e8` / strategy `4839b54` / risk `b79de84` / orchestration `37349eb` / analytics `6f05d20` / contracts `4fdcb53` / broker `984646e`，逐仓只读核对与各自 `ci.yml` 一致）。2026-11-12 新登记 `CORE-BENCH-CALENDAR-FIXTURE`（⏸：`BenchmarkBacktest` 缺交易日历、一跑即 fail；重开 = 提供 fixture 或改用合成日历）；同日 W3 回测审计实跑后新登记 `CORE-LISTING-SEED-UNWIRED`（⏸：上市日历种子无生产调用者 + 偏差标记未实现，幸存者偏差修正在真实路径未生效）与 `CORE-CI-DB-LEGS-SKIPPED`（⏸：CI Test job 无 PG/DSN，PIT 与迁移账本用例长期 skip）。2026-11-12 台账卫生批次：活跃层 8 条已完成项（`CORE-COMPOSE-UNIFY` / `CORE-STRATEGY-MULTIFACTOR-PSEUDO-VALUE` / `CORE-FACTOR-DERIVED-GUARD` / `CORE-FACTOR-DEAD-PROXY` / `CORE-SPEC-FACTOR-ENDPOINTS-STALE` / `CORE-COMPOSE-FACTOR-COMMENT` / `CORE-RISK-CREDENTIAL-PATH` / `OPS-X1D-PROD-MIGRATION`）原文逐字移入归档 §二十三并补索引行；同批把共享内存/竞态硬化的 4 个提交（`5e8b433` / `fac3a3f` / `b25fb6a` / `4054f52`）补登为伞条目 `CORE-MEMORY-HARDENING-2026-11`，验证证据坐标见该条（CI run `43225020965` / `43226869498`）。2026-11-12 `CORE-FACTOR-ANALYTICS-SURFACE` 收口并归档（B-05 后端腿：`factor_returns` / `ic_analysis` 的生产者 + 横截面聚合读面 `/api/factor-analytics/*` 4 条；不复活 ADR-041 D1 禁止的 per-symbol 求值面；真库 `ON CONFLICT` 幂等与 summary 用例 PASS）。2026-11-12 `CORE-SIGNAL-FEED-READ` 收口并归档（A-09 后端腿：`GET /api/signals` 倒序信号流，读能力缺失 503 不伪装空流；真库 `ListRecent` 用例 PASS）。2026-11-12 `CORE-REVIEW-PENDING-AGGREGATE` 收口并归档（A-04 断言 5 / G1：`GET /api/review/pending` 多源聚合，任一源未知即 `pending:null` — 不画恒 0 角标；agent 侧 `GET /api/explore/review/pending` 契约定稿写在 openapi 与归档条目）。2026-11-12 `CORE-BENCH-CALENDAR-FIXTURE` 收口并归档（按 fixture 日期合成交易日历，`BenchmarkBacktest` 恢复 `88979200 ns/op` + PASS；新增 `TestBenchmarkTradingDaysMatchFixture` 钉住口径）。2026-11-12 `CORE-LISTING-SEED-UNWIRED` 收口并归档（data `72b96aa` 的 `GET /api/v1/stocks/listing-windows` 接线：新增 `internal/listingseed`，启动期与 walk-forward 窗口引擎都注入 `SetListingWindows`；失败**不合成**窗口、快照 `degraded` + `pool_source=current`；新增 `GET /api/listing-windows/status` 偏差标记读面）。2026-11-12 `CORE-CI-DB-LEGS-SKIPPED` 收口并归档（CI Test job 设 `TEST_DATABASE_DSN` + `tools/ci/applymigrations` 显式迁移步，PIT / 迁移账本用例不再 skip；补齐 `ohlcv_daily_qfq` / `market.stocks` 外仓表镜像；隔离 PG 上全套件 `EXIT=0`、总量覆盖率 72.5%，破坏验证改公告日判定即红）。2026-11-12 W5 起栈追加验收（隔离卷/独立库：新镜像 `tellurion-core:w5-20261112` 首启 ledger 85 行 = 代码 85 条、二启 digest 不变零重放；结论已记入 ODR-072 追加节，详见 §五）。2026-11-12 台账口径按活跃层实际条目重算为 **18 条**（§一 5 + §三 13），`CORE-CI-DB-LEGS-SKIPPED` 正文「没有 services: postgres」的过时描述已订正。
---

# TASKS — tellurion 未完成项

> **归档说明（2026-11-11）**：本文件已瘦身为「只装未做的事」。2026-11-10 及以前已收口（✅）的任务原文、施工记录、验收输出与破坏验证，已逐字移入 [`docs/archive/tasks-archive-2026-11.md`](archive/tasks-archive-2026-11.md)；该文件顶部有「检索索引」表（ID / 标题 / 收口日期 / commit / 证据链接）。检索：`grep -n "<任务ID或commit>" docs/archive/tasks-archive-2026-11.md`。
>
> 状态：`⬜ 待做` / `🔶 进行中` / `⛔ 阻塞（有未解除前置）` / `⏸ 挂起（外部依赖或已裁决暂不实施；**不计入开放项**，重开须另立单并满足该条「重开条件」）` / `❌ 作废（主任裁决不做或前提证伪；**不计完成、不计入开放项**，留裁决记录）` / `✅ 完成（附日期，随即移入归档）`

> **挂起计数（判据维护，勿手改）**：§一 8 · §二 0 · §三 0 · §四 0 · §五 0 · §六 4 · §七 2 · §八 0 · §九 1 · 合计 15
> 口径 = 各分区内 `### ` 条目标题含 `⏸` 的条数；判据 = `internal/repoguard/tasks_census_test.go`，手改数字一位即红并点名差在哪几条。下方 2026-11-12 的「18 条」是历史审计快照，不作现状读。

> **台账口径订正（2026-11-12 复核查出）**：
> - **挂起计数 18 条**（2026-11-12 只读复核后，按**活跃层实际条目逐条计数**，不再用「加减推算」）：§一 5 条（`CORE-ANALYSISARTIFACT-RETENTION` / `CORE-BROKER-RUNTIME-RECHECK` / `CORE-RISK-SNAPSHOT-RELOAD` / `CORE-MARKET-INDEX-DAILY-EXCEPTION` 不改 / `CORE-AUDIT-FULLSTACK-2026-11` 🔶；`CORE-DATA-MIGRATIONS-EXIT` 已标 ✅ 作废，不计）+ §三 13 条 = 18。此前写 23 是错的：处置稿收口的 8 条从未从计数里减掉，`CORE-BENCH-CALENDAR-FIXTURE` 又漏加，两处误差叠在旧数上。
> - `CORE-RISK-REMOTE-FALLBACK-DEAD` 旧写「本轮只文档化、代码零改动、待裁决」容易被读成「什么都没做」；准确口径是**文档化已落、等的是删/接线裁决**。2026-11-12 裁决 = 删，已收口并归档（commit `5729395`）。
> - `CORE-RISK-CREDENTIAL-PATH` 的验收从「200/401/401」订正为「200/401/403」（无凭证 401、凭证有效但角色不足 403）；真跑取证见归档（commit `a916a51`）。
> - `X-PROBE-NAMING` 收口归档：data 已摘 `/health` 别名，core 侧 e2e 复验全绿。
> - `CORE-ANALYSISARTIFACT-RETENTION` 复核：ADR-039 T1 **未触发**，保持「等 T1」挂起（commit `ee9a8cf`）。

## 一、未做 / 挂起 / 外部依赖

> 本节 = 本轮（2026-11-11）台账重整时登记的遗留边界。此前 74 张已收口单的正文与施工记录全部在归档文件里，本文件不再镜像。

### CORE-AI-GEN-WASM-CARRIER · AI 生成源码的载体口径收敛（C1/C2/C4/C5/C6 已落地；C3 编译门诊断待做）[P2] ⬜

> 来源：2026-12-10 主任质询「Go 与 WASM 为什么两个都有，像多次设计遗留」。第一轮只统一口径；
> 同日第二轮按本单拆单，C1（agent 登记前形状校验 + carrier 默认值）已施工。

- **现状（已文档化）**：策略载体是「一条主线、两个台阶」——dsl（表达式，YAML → `ExpressionStrategy`，不编译）
  与 wasm（Go 源语言 → TinyGo → `.wasm` → wazero 沙箱）。Go 源码不是草稿，是 wasm 台阶的源语言；
  「不执行」只指不原生加载（禁 `plugin.Open`）。口径已同步 `AGENTS.md` §1、`docs/SPEC.md` §策略执行载体、
  `tellurion-agent:pkg/ai/prompts.go` 注释。
- **两处未收敛（本单要做）**：① 生成侧 `go build` 校验的是 core `strategy.Strategy` 形状，而 TinyGo 编译目标是
  `//go:wasmexport OnBar` + host imports 形状 —— 双语法，过前者不保证过后者；② AI 生成的默认
  `strategy_asset.carrier=dsl`（2026-10-25 裁决⑩「仅 L3 才 wasm」）与生成物是 Go 源码错配，生产链路里两级未接通。
- **拆单**（一仓一单，施工期按此顺序）：
  - **C1 · agent 登记前形状校验 + carrier 默认值（✅ 2026-12-10）**：`pkg/ai/client` 新增
    `ErrSourceCarrierMismatch` / `ValidateSourceForCarrier`，`Register` 在**任何 HTTP 之前**校验
    （dsl 拒 Go 源码；wasm 要求 `//go:wasmexport <entry>` 且禁 import core；so 拒 AI 产物；
    builtin/external 不接收源码）；删除客户端静默 `dsl` 缺省（carrier 必填）；
    `config/ai-service.yaml` 默认 `dsl → wasm`。判据：`go test ./pkg/ai/client -run
    'TestValidateSourceForCarrier|TestStrategyAssetClient_Shape' -v`，含「形状不符 ⇒ 零请求」腿。
  - **C2 · agent 生成目标改 wasm ABI（✅ 2026-12-10，agent `f23b2f0`）**：提示词从 core
    `strategy.Strategy` 形状改为 wasm ABI 形状；本地门与资产服务编译门用同一 target。
    落地：`copilot.BuildExecutor.Run(..., env []string)` + `wasmBuildEnv`（`GOOS=wasip1`
    `GOARCH=wasm` `CGO_ENABLED=0` `GOFLAGS=-mod=mod` 独立 `GOCACHE`）+ `WASMWorkingDir`
    （`config/copilot-wasm` 空模块，不把 core module 塞进预检）；`cmd/ai/builders.go` 透传
    `runner.Options.Env`；`config/ai-service.yaml` 落 `abi_version: on_bar/2` / `scope: market` /
    `toolchain: tinygo 0.34.0`；判据 `go test ./pkg/ai ./pkg/copilot ./pkg/ai/client`（`pkg/ai`
    的模板用例在 `GOOS=wasip1 GOARCH=wasm` 下**真编译**）。
    **C5 期间订正（本单补丁）**：模板导出名由 `OnBar` 改为宿主真正调用的
    `initialize` / `on_bar` / `finalize`（TinyGo 允许任意导出名，实测编译通过）；client 的
    `entry` 缺省与 `config/ai-service.yaml` 同步改 `on_bar` —— 否则制品「导出存在、宿主找不到」。
    边界不变：生产镜像无 Go 工具链（`AGENT-COPILOT-WORKING-DIR` ⛔），C2 只保证 CI/dev 的
    本地门与编译门同形状。
  - **C3 · strategy 编译门形状诊断（✅ 2026-12-12，draft 端点除外）**：build job 终态
    `error_code` 现在区分 `entry_export_missing`（编译成功但入口不在导出表里）、
    `toolchain_failed`（工具链非零退出 / 产物缺失）与既有的 `imports_not_allowed`
    （服务端 Verify 的 wire code，编译器原样透传）；`compile_failed` 仍是兜底。
    实现：`internal/asset` 自写 wasm export section 解析（不引新依赖）并接进 `Verify`；
    `compile.Runner` 失败同时包 `ErrToolchainFailed`；`compilerjob.ServiceRejection`
    透传服务端 wire code。判据：`TestWasmExports_*`、`TestVerify_EntryExportMissing`、
    `TestErrorCodeFor`（toolchain / entry / 透传三行）。
    **draft 编译端点（2026-12-12 补做）**：`POST /api/strategies/drafts/build`，service-only。
    请求 `{carrier, abi_version, entry, source, toolchain?}`，同步返回
    `{artifact_hash, size_bytes, imports, exports, compile_log, toolchain}`；形状错误按
    400 + `error_code` 返回；不写 `strategy_build_jobs`、不登记 artifact、不落定义。
    实现为 `cmd/compiler -draft -report` 模式 + `compilerclient.CompileDraft`（复用同一
    exec 模型，不把 tinygo 塞进 assetservice 进程）。判据：`TestRunDraft_*`（3 条）、
    `TestCompileDraft_*`（3 条）、`TestDraftBuild_*`（2 条）、`TestServedPolicyIsServiceOnly`
    的条目数更新；破坏验证：摘掉 `RunDraft` 里的 Verify ⇒ 入口用例红。
  - **C4 · core 取件 + 宿主接线（✅ 2026-12-10，C4a + C4b）**：
    - **C4a 批量内核**：`wiring` 的 resolve 视图补齐 `abi_version/scope/toolchain`；新增
      `CheckStrategyRefResolved` / `GateResolved`（复用同一次 resolve）与 `FetchWASMArtifact`
      （64 MiB 上限、`X-Artifact-Hash` 必须等于过闸 artifact、Content-Type 白名单、
      abi/scope 必须可解析，全部 fail-closed 的 `GateError`）。制品经
      `backtest.WithWASMArtifact` 按**run 作用域**进 ctx（不写引擎级映射，不缓存）；
      `newSignalProvider` 同名优先，`RunBacktestWithIdentity` 拒绝名字不符的注入。
    - **C4b 事件内核宿主**：导出 `backtest.NewWASMSignalProvider`；宿主的工厂在
      ctx 制品同名时跳过注册表探测，直接开 wasm 会话（RunID / axis / RunUniverse /
      OHLCV 全交给 `BeginRun`，release 里 `EndRun`）；信号缺 `target_weight` 在该路径
      fail-closed（没有 `Weight()` 可回落）。
    - 判据：`go test ./pkg/backtest ./cmd/analysis/wiring -run
      'TestRunScopedWASMArtifact|TestFetchWASMArtifact|TestStrategyHostWASMArtifact|TestExportedWASMProvider'`；
      破坏验证（独立 worktree：摘优先级 / 摘 hash 校验 / 摘 wasm 分支 / 摘 EndRun）四条腿均变红。
    - **已知边界**：① `cmd/worker` 的异步 run 路径**已接取件**（2026-12-12，本单
      C4c）：`Executor.StrategyResolve` 返回身份 + `AssetSpec`，`ArtifactFetcher`
      取回制品并按 run 作用域注入 ctx；取件失败 / wasm 缺取件器均 fail-closed
      （判据 `TestExecutor_FetchesWASMArtifactIntoRunContext` /
      `TestExecutor_WASMFetchFailureFailsClosed` / `TestExecutor_WASMWithoutFetcherFailsClosed`，
      破坏验证：摘注入 / 吞取件错误两条腿变红）；
      ② 取件不做跨请求缓存（重复 run 重新下载）；③ 事件内核只支持多头，
      wasm 发负权重会被 `validateTargetWeight` 拒（与内核口径一致，不静默取绝对值）。
  - **C5 · 端到端（✅ 2026-12-10，真栈 `tellurion-next`）**：真 TinyGo 0.34.0 编译 ABI v2 模板
    → 资产服务 `create → source → 注册 artifact → validate → promote`（`entry=on_bar`，
    `version_hash=8fa12aae…aae9`，`artifact_hash=e9272e3d…07f4`，703 B）
    → core（当前 HEAD 镜像）`POST /api/backtest` 带 `strategy_ref`：
    **批量内核 200/completed/total_trades=5**，**事件内核 200/completed/total_trades=22**
    （`quant.reference_runs` 落 `engine=event_kernel, authority_phase=k3_before`，run_id
    `1a317c82…fe6d5`）。日志三连：`strategy_ref passed the asset promote gate` →
    `wasm artifact fetched and bound to this run`（`artifact_bytes=703`）→
    `abi_diagnostic=scalar_host_region_absent`。
    **C5 暴露并同批修掉的两处宿主门缺陷**（都是「生成物永远跑不起来」级）：
    - ① **族判定误杀合法 v2**：`get_symbol_count` 是 v1 引入但 v2 同样可用的共享函数，
      旧判定把 `Since==1` 一律当 v1 标记 ⇒ `get_bar2 + get_symbol_count` 被判「混导」。
      修法：只有 `get_bar`/`get_series_len`（v2 有对应能力的 v1 专属）才是 v1 标记；
      共享函数不参与混导，也不单独自证 v2（无 v2 导入按 v1 兜底）。判据
      `TestDetectHostAbiFamily_SharedV1FunctionIsNotAV1Marker`。
    - ② **v2 无条件要求宿主区 global**：TinyGo 无法从 Go 代码导出 wasm global。裁决 A（主任
      2026-12-10）：只有消费宿主 scratch 的制品（导入 `get_state`）强制声明；标量族缺省
      ⇒ `hasRegion=false` + `DiagScalarHostRegionAbsent`，**不写 params**（非空参数
      fail-closed，不覆盖 offset 0），日志可见。判据
      `TestNewOnBarSession_V2ScalarArtifactWithoutHostRegion` /
      `TestWASMProvider_ScalarArtifactWithoutHostRegion` /
      `TestNewOnBarSession_V2MissingHostRegionExports`（改用 `get_state` 载体，语义不变）。
    - ③ **WASI reactor 时序**：TinyGo/Go 产物导出 `_initialize`，宿主不先调它，业务导出
      一调就 `unreachable`（真栈实测症状）。修法：`NewSession` 在 params 写入前、以独立
      5s 上限调一次 `_initialize`（只在导出存在时）；判据
      `TestNewOnBarSession_RunsReactorInitializeBeforeBusinessExports`。
    - **未覆盖（C6 已解，见下条）**：① 资产编译走的是 `POST /internal/strategies/{id}/artifacts`
      直接登记（栈内 strategy 无 `-compiler-bin`，`build` 端点按设计 503
      `compile_unavailable`），编译字节由本地一次性 `tinygo/tinygo:0.34.0` 容器产出；
      **C6 已把编译器进程接回资产服务并重跑本腿**（2026-12-10，见下）。
      ② 手工 v2 fixture（导出宿主区三 global）也跑过两内核
      （batch 200/2 笔、event 200/14 笔），证明严格路径未回归。
  - **C6 · 真编译接回资产服务（✅ 2026-12-10）**：`tellurion-strategy` 新增
    `Dockerfile.service`（`tinygo/tinygo:0.34.0` 基底 + `cmd/assetservice` + `cmd/compiler`，
    **构建期**按镜像里那颗 tinygo 的 sha256 生成 `/app/toolchains.lock`；`USER nobody` +
    `HOME/TMPDIR=/tmp` 供 TinyGo 的 GOCACHE 落盘），core 侧
    `deploy/compose/strategy-compiler.override.yml` 把 `strategy` 服务换成该镜像并带全部
    `-compiler-*` 参数（`-compiler-bin /app/compiler`、
    `-compiler-toolchain-path /usr/local/tinygo/bin/tinygo`、6 个 `-compiler-arg`、3 个 `-compiler-env`）。
    基础 compose 仍用 lean `Dockerfile` ⇒ build 端点恒 503（fail-closed，不变）。
    **真栈实测（`tellurion-next`，2026-12-09T23:11Z）**：
    - 装配日志 `storage=postgres compiler="external (cmd/compiler)"`；`/healthz` `/readyz` 均 200。
    - `POST /api/strategies/{id}/build` **202**（不再是 503）→ `state=succeeded`、
      `artifact_hash=e9272e3d…07f4`（703 B，imports `env.get_bar2` / `get_series_len2` /
      `get_symbol_count` / `emit_target2`）；负向 `toolchain="tinygo 9.9.9"` ⇒
      `400 unsupported_toolchain`（文案点出 configured `tinygo 0.34.0`）。
    - **可复现**：两条独立 definition（`version_hash` 不同）编出**逐字节相同**的
      `artifact_hash=e9272e3d…07f4`；且与 C5 时本地 `tinygo/tinygo:0.34.0` 容器产出的字节
      **完全一致** —— 两条编译路径互证。
    - `validate` 200 / `promote` 200（`memory_limit_bytes=67108864`）/ `resolve` 200。
    - **用真编译产物重跑内核**（`strategy_ref=st_88f48a38…@284e85cc…`）：
      批量内核 `POST /api/backtest` **200/completed/total_trades=5/total_return=0.0161**
      （run `36ce16f5…fb6`）；事件内核 **200/completed/total_trades=41/total_return=0.0196**
      （run `d961fcb4…affb`；`quant.reference_runs` 落 `engine=event_kernel,
      authority_phase=k3_before`）。日志三连同 C5：`strategy_ref passed the asset promote gate`
      → `wasm artifact fetched and bound to this run`（`artifact_bytes=703`）→
      `abi_diagnostic=scalar_host_region_absent`。
    - **agent 侧活栈腿**：`tellurion-agent:pkg/ai/client/live_register_test.go`
      （`STRATEGY_ASSET_LIVE_URL` 为空即 skip）真栈 PASS：
      `strategy_id=st_19d090d1…66c6`，`artifact_hash=0c93dc8b…3a9`，1.03s。
    - **JWT 全闸下的编译回写（2026-12-12 已解）**：`cmd/compiler` 回写 `/internal/*` 现在
      从环境变量 `STRATEGY_COMPILER_ASSET_TOKEN` 取 service token（只走 env，不进 argv），
      判据 `TestStatusReporter_SendsServiceToken` / `TestStatusReporter_NoTokenNoHeader`；
      全闸部署需给 assetservice 注入该变量（`compilerclient` 以 `os.Environ()` 传给子进程），
      并在 core 侧配 `strategy_asset.resolve_token`。无 secret 部署留空，行为逐字节不变。
- **约束与非目标**：不改 ADR-024「不原生执行」结论；不为让校验通过放宽沙箱白名单；`carrier` 变更须三仓同步
  （core 文档 / agent 提示词与 `config/ai-service.yaml` / strategy 编译面）。
- **验收**：同一份生成源码在「生成侧校验」与「资产服务编译」两处得到同一可编译结论；
  `carrier` 与源码形状一致；「形状错配 ⇒ 注册即拒且零请求」已有判据（C1）。
- **边界**：跨 `core` / `tellurion-agent` / `tellurion-strategy` 三仓；施工期按仓拆单。
- **剩余能力收口（2026-12-12，④ / ① token / ② C3 / ③ 沙箱 / ⑤ 验证）**：
  - **代码与单测腿全部落地**：④ worker 取件（core）、① compiler token（strategy + core 文档）、
    ② C3 归因码（strategy）、③ 构建沙箱（agent + core override）。
    判据：core `TestExecutor_FetchesWASMArtifactIntoRunContext` 等 3 条、strategy
    `TestStatusReporter_SendsServiceToken`、`TestWasmExports_*` / `TestVerify_EntryExportMissing`、
    `TestErrorCodeFor`、agent `TestValidate_Whitelist` / `TestRemoteBuildExecutor_*`；
    每条护栏都在独立 worktree 做过「改坏 ⇒ 红」。
  - **core 全量 + DB 腿 + 覆盖率门（2026-12-12 实测）**：`go run ./tools/ci/testrun` 通过——
    一次性库注入 DSN 跑 `go test ./... -count=1 -race`，末行 `PASS: 总量 76.8% ≥ 67.0%，
    包级阈值全部达标`（含 `pkg/backtest` ≥77）。strategy / agent 全量 `go test ./...` 均 0 失败
    （agent `-p 1`）。
  - **真栈腿（2026-12-12，Rancher Desktop containerd + nerdctl；Docker Desktop 引擎本机不可用）**：
    栈 = `strategy-realtest` 容器（`tellurion-strategy:compiler`，127.0.0.1:18090，DSN
    `tellurion_strategy_realtest`，JWT 全闸 + `STRATEGY_COMPILER_ASSET_TOKEN`）+ 宿主 risk `:18089`
    （内存档、出厂四条 global 规则 active，`risk_rules_hash=84a95d7d…`）+ orchestration `:18088`
    （新库 `tellurion_orch_realtest`）+ data-service `:8081`（`DATA_MARKET_SCHEMA=market`、
    `DATA_TIMESCALE_VERIFY=off` 本地研究形态）+ core worker（`-kernels go,event_kernel`）。
    - **① 全闸 build**：无 token 的 `POST /api/strategies` / `POST /internal/.../artifacts` → 401
      `unauthenticated`；带 token create 201 → source 200 → build 202 → `state=succeeded`
      `artifact_hash=e9272e3d…07f4`（703 B）→ validate 200 → promote 200（`X-Actor`）→ resolve
      `status=promoted`；promote 缺 `X-Actor` → 400 `actor_required`。编译回写 401 的修复
      （strategy `c26d6fb`）由本腿复验证：`STRATEGY_COMPILER_ASSET_TOKEN` 经
      `compilerclient` 的 `os.Environ()` 到子进程，回写登记不再 401。
    - **② 三码实测**：draft 合法源 200（exports 含 `on_bar`）；缺入口 → 400
      `entry_export_missing`；`wasi_snapshot_preview1` 导入 → 400 `imports_not_allowed`
      （strategy `6d52785`：编译器拒绝按服务端 wire 码归因，此前落 `compile_failed`）；
      语法错 → 400 `toolchain_failed`；draft 无 token → 401；draft 前后
      `strategy.strategy_definitions` 计数 19→19（不落定义）。
    - **④ 异步 run 真栈**：`POST /api/runs/jobs`（`strategy_ref=st_c5408c27…@0c9f202c…`，3 票 ×
      2024H1）→ job `ad74e848…0fd2` **completed**；worker 日志三连
      `strategy_ref passed the asset promote gate` → `wasm artifact fetched and bound to this run`
      （`artifact_bytes=703`、`abi_version=on_bar/2`、`scope=market`）→ 引擎 `Starting backtest`；
      `run.backtest_results` 落 19 笔、`total_return=0.0270`。负向腿：data-service 不在时同一
      spec 落 `failed`（`[DATA_QUALITY] trading calendar not synced`），fail-closed 不静默跑空。
    - **③ 构建沙箱（容器级）**：nerdctl `internal` 网络 + `read_only` + `cap_drop ALL` 跑
      `go build` exit 0、产物 1,821,780 B 落共享卷；越界/畸形 4 条负向全 400；出网
      `Network is unreachable`。
    - **③ generate 端到端（真栈，同一会话补跑）**：`POST /api/copilot/generate`（真 LLM
      provider，走 `AI_API_URL/AI_API_KEY`）→ 202 job `007be9a9…3ba7`；LLM 产出 →
      staticcheck 过 → **沙箱构建 exit 0** → 资产登记 `strategy_id=st_195cd28b…` /
      `version_hash=27567d89…`，`strategy.strategy_artifacts.status=built`（993 B）→ 终态停在
      promote 人工闸门（`sandbox_rejected`，`blocked_reason=promote_gate`，按 QT-32 设计）。
      `ai.generation_chain` attempt 0 `build_state=passed`（source 1518 B）。共享卷同路径
      验证：沙箱 `POST /v1/exec` exit 0，ai-service 侧 `ls /work/verify` 见 `out.wasm`
      （1,851,573 B）。**本腿暴露并当批修掉两个真缺陷**（agent `f9f0f53` / `af29efd`）：
      ① `wasmBuildEnv` 曾转发整个 `os.Environ()`，容器里的 `HOSTNAME` / DB 口令 / LLM key
      撞沙箱 env 白名单（400，且 chain 的 `build_error` 被空 stderr 吞成空串）；
      ② 沙箱把调用方 PATH 交给子进程，构建报 `go: exec: line 6: go: not found`
      （PATH/HOME/TMPDIR 现由沙箱自持）。负向：带 `HOSTNAME=` 仍 400，白名单 9 条拒绝腿不变。
  - **⑤ 30 票 × 2 年压测（2026-12-12 实测，票池受数据面限制）**：
    - 池 = 数据面**全部可用标的 20 只**：`market.ohlcv_daily_qfq` 共 22 个 symbol，其中 19 只覆盖
      2024-01-02～2025-12-31 各 485 根（另 `600519.SH` 仅 22 根、`600000.SH` 仅 59 根且断档）；
      区间 = 2024-01-02～2025-12-31（2 年）。**库里没有 2023 年数据**，计划的「2023–2024 × 30 票」
      做不到——按 plan §6.2「缺就如实登记」处理，不伪造票池、不把 20 票写成 30 票。
    - 批量内核（`kernel=go`）：job `cac6356c…e435` **completed**，222 笔，`total_return=0.1627`，
      提交→终态 191.8s（服务端 `created_at→completed_at` 191.3s），worker RSS 40.4 MiB。
    - 事件内核（`kernel=event_kernel`）：job `645baf41…c2d5` **completed**，168 笔，
      `total_return=0.5027`，1.15s，RSS 56.4 MiB；两腿均无 5xx。
    - 判据「事件内核耗时 < 批量内核 5×」成立（1.15s vs 191.8s）。
  - **未完成（环境阻塞，如实登记，不得写成通过）**：④ / ① / ② / ③ 五条真栈腿已全部跑通；
    唯一偏差是 ⑤ 的票池与年份受数据面限制（20 票 × 2024–2025，见上），重开条件 =
    data-service 补齐 2023 年与 30 票池后按 plan §6.2 复跑同一脚本。


### CORE-V3-TESTPLAN-COVERAGE · G2/G6–G11 用例补齐与计划 v0.2.0 [P0] ✅ 2026-12-09

> 档 G2–G11（V3 系统级验收）· 来源：2026-12-08 V3 收口报告 §4「G2、G6–G11 未写入计划，报告不得对它们作任何结论」。

- **改动**：`docs/test-plans/v3.yaml` 由 v0.1.0 → v0.2.1，新增 30 条用例（G2 6 / G6 4 / G7 5 / G8 4 / G9 4 / G10 3 / G11 4），并在 `phases` 追加 8 个阶段；devkit `plans/v3/manifest.yaml` 由 0.2.0 → 0.3.1，`order` 扩到 12 阶段、`sources.sha256` 重新绑定、`not_planned` 清空。
- **新判据（devkit 探针）**：`TestProbe_MarketSQLIsSchemaQualified`（TP-G8-01：非测试 Go 源码里四张只读表一律带 `market.`，扫 484 文件并自证下限）；`TestProbe_UntriggeredCapabilitiesHaveNoLanding`（TP-G11-02：go.mod 无 ML 框架依赖、源码无 KnowledgeCutoff/Distill 标识符）。两条都做了「改坏 → 红 → 还原 → 绿」独立 worktree 验证。
- **TP-G4-05 订正**：原破坏点「给 `overall_pass` 加 omitempty」实测无效（`WalkForwardReport` 走自定义 `MarshalJSON`，struct tag 不参与输出）。改为「删 map 里的 `overall_pass` 条目」，并实测红 / 绿。
- **本轮执行结果**（基线 core `353f338`，隔离栈 `tellurion-next` 11 容器 healthy）：G2 5+1、G6、G7、G8、G9、G11 全部 pass；G10-01/02 pass；G10-03 **inconclusive**（analytics 进程内绿 + 健康 ok，但「真栈读面同值」判据未落）。真栈 replay 腿 `TestRealReplayAgainstStack` PASS（父作业 `16117545…` 3/3 settled，OOS 证据 `ac294dcb…`，结论 `failed/overall_pass_false`，重试 attempt=2 幂等复用）。
- **未验 / 边界**：未重跑 G0/G1/G3/G4/G5（本轮零生产代码改动，沿用 `20261208T235208Z-v3-353f338` 基线）；G10-03 不得把进程内绿写成真栈验证。
- **证据**：`%TEMP%/v3runs/20261209T1115Z-v3-353f338/report.md`。

### CORE-G0-02-TESTRUN-HARNESS · TP-G0-02 修复：make test 一条命令复现 CI 口径 [P0] ✅ 2026-12-09（`c07a4f0`）

> 档 G0（V3 系统级验收）· 来源：2026-12-09 V3 G0 只读实测 TP-G0-02 fail（证据 `%TEMP%/v3runs/20261208T230206Z-v3-e22543c/`）· 方案 `.trae/documents/g0-02-fix-plan.md`

- **根因（A–G）**：A `make test` 不建库 / 不注入 DSN，而套件 7 条库用例无 DSN 即 fail（CI 有 service PG + applymigrations）；B e2e `TestBacktestAPI_EndToEnd` 500 = 栈库 qfq 锚点与当前序列 digest 不符（fail-closed 守卫，属正确行为，处置是清锚点非关守卫）；C `TestExecutionService_RiskRejectedOrder` 缺 `decision_id`（V3 M1 §5.3 2026-12-07 起必填）；D `TestManualOrderChain_RealStack` 命中旧镜像旧文案（环境所致）；E `pkg/sandbox/runner` Windows Job Object 用例以 `QueryInformationJobObject` 回读为 oracle，偶发返回全零且无 error；F 覆盖率门在测试红时拿不到 profile（Go 仅全绿后写）；G `cmd/paperday` 的 Migration-082 指纹用例假设 082 是序列尾巴，而 083/084 已追加在其后 —— 提供 DSN 后必然假红（无 DSN 时被跳过掩盖）。
- **施工顺序**：① 新增 `tools/ci/testrun`（一次性库 `tellurion_test_<ts>` + 迁移〔抽 `tools/ci/testdb.Apply` 供 applymigrations 复用〕+ 注入 `TEST_DATABASE_DSN` + 全量 `go test -race -coverprofile` + 覆盖率门 67/77 + `DROP ... WITH (FORCE)`；库名硬前缀 fail-closed、日志不打印口令、测试红时明确「覆盖率门未执行」）；`Makefile test` 改直跑它，`tools/check.sh` 降为无库烟测（`SKIP_DB_TESTS=1` + 横幅）；② e2e 活栈用例改显式 opt-in（`E2E_REQUIRE_STACK=1`），`RiskRejectedOrder` 补 `decision_id`；③ 新增 `tools/ci/reset_e2e_anchors.sql` + `make e2e`（清 e2e 窗口 qfq 锚点，不动守卫、不改行情）；④ sandbox 抽 `jobObjectInfo` 纯函数，判据落到 struct（保留 `MapsEverySupportedLimit` 的 OS 回读）；⑤ 计划 `TP-G0-02` env 由 `hermetic` 改 `temp-db`，manifest sha256 同步；⑥ `cmd/paperday` 的 Migration-082 指纹断言改为「按指纹是否在账本里判」（082 后已有 083/084），并在用例内先删后建专用测试库以对齐当前 DDL；⑦ 两处 repoguard（覆盖率地板读 `testrun` 常量、迁移构造器白名单 applymigrations→testdb）随重构同步。
- **验收**：`go build ./...` / `go vet ./...` / `gofmt -l .` 绿；`go run ./tools/ci/testrun` exit 0（total ≥ 67%、pkg/backtest ≥ 77%，结束无 `tellurion_test_%` 残留）；`go test ./e2e/...` 默认打印「未验证」并 skip；破坏验证 5 条（删 `KILL_ON_JOB_CLOSE` / 去 `decision_id` / `-total-min=99` / 放行任意库名 / 把 `SKIP_DB_TESTS=1` 塞进 make test）各有红后逐字节还原。
- **未做 / 边界**：不改 CI workflow（service 一次性库保持原样，与 testrun 等价不强行统一）；不改覆盖率阈值；`make e2e` 需 psql + 一台隔离栈（Windows 无 make 时按 AGENTS §5 手跑 psql + `E2E_REQUIRE_STACK=1 go test`）。

### CORE-V2-V17-ARRIVAL-CAPTURE · I-V17.P7 决策时点价捕获：到达价带来源与时戳，下单 wire 带 `arrival_price` [P1] ✅ 2026-12-01（`22c5a03` + docs `dd79efe`）

> 来源：2026-12-01 上级裁决「捕获点要做，不挂起」—— 到达价不是可选元数据：没有捕获点，滑点分解在真实路径上永远是 unresolved/undetermined。· 依赖：contracts `v0.12.0`（broker 回带 `arrival_price`，core 已 pin）、`I-V17.P1` 读侧三态解码（`41af48a`）

- **① 目标**：core 在决策→下单的同一处真捕获到达价（带**来源**与**时戳**），`SubmitOrder` 的 wire 请求按 contracts `v0.12.0` 带 `arrival_price`；拿不到就 uncovered 且原因必填，绝不填 0、绝不拿成交价或收盘价顶替；非法值仍按 `ErrArrivalPriceInvalid` 拒绝。
- **② 上下文（施工前实测）**：设计侧 ADR-048 D5 已写「`arrival_price` 决策时点捕获」，但实现侧只有 `I-V17.P1` 的「broker 只回传 `arrival_price`」——**core 无捕获点**；`pkg/ledger.PriceObservation` 只有 state/value/reason，捕获了也追不到「哪一路行情、哪个时刻」；`execution.OrderRequest` 无到达价字段，`BrokerHTTPPort.SubmitOrder` 从不填 `broker.OrderRequest.ArrivalPrice`（contracts v0.12.0 字段已就绪）；`cmd/analysis` 全链路没有 quote feed 装配。
- **③ 要求**：① 设计先行：补 `V-17.P7` / `I-V17.P7` + `E-V17-4` 并让 `tools/check_design_trace.py` 自洽；② `pkg/ledger` 增 `source` / `observed_at` 与 `CapturePriceAt`（缺来源或缺时戳不得标 captured）、`EncodeArrivalPrice`（与读侧解码对称）；③ `pkg/trading/arrival.go` 定义 `ArrivalSource` / `CaptureArrival`，失败形态逐个落 uncovered + 原因；④ `pkg/brokerhttp` 在 `SubmitOrder` 捕获并填 wire，非法观测在发请求前拒绝；⑤ 读侧缺回带不覆盖本端已捕获观测（通道没回带 ≠ 没捕获）。
- **④ 约束与非目标**：不碰 `pkg/risk`、不碰 `internal/repoguard/**`；不改 contracts wire 形状（`v0.12.0` 字段即全部）；不改 `trading.LiveTrader` 方法签名（避免波及全部替身）；**不建**实盘订单→账本写点（见 `CORE-V2-V17-ARRIVAL-LEDGER-WRITE`）；不改 paper 回放既有 arrival 口径。
- **⑤ 验收（可机械执行）**：`go test ./pkg/trading -run TestDecisionArrivalCapture -v`（E-V17-4）；`go test ./pkg/ledger ./pkg/brokerhttp ./pkg/backtest/execution ./cmd/analysis/wiring` 全绿；`python tools/check_design_trace.py`（tellurion-docs）260 点 / 155 E 全绿。
- **⑥ 边界**：行情源的真实接线（实时 feed）不在本单 —— 未注入 `ArrivalSource` 时每笔订单记 uncovered + 原因、启动期 WARN `reason=arrival_source_missing`；接线与账本写点一并进 `CORE-V2-V17-ARRIVAL-LEDGER-WRITE`（X6c 重开）。
- **施工记录（2026-12-01，`22c5a03` + docs `dd79efe`）**：
  - **设计**：高层补 `V-17.P7`；实现补 `I-V17.P7`（落点 `pkg/trading/arrival.go` + `pkg/brokerhttp/port.go`）与 `E-V17-4`；计数 259→260、154→155，`check_design_trace.py` 输出 `260/260/155/155 PASS`。
  - **代码**：`PriceObservation` 增 `source` / `observed_at`；`CapturePriceAt` 拒绝空来源/零时戳；`EncodeArrivalPrice` 与 `DecodeArrivalPrice` 三态对称（captured→指针、uncovered→缺键、非法→`ErrArrivalPriceInvalid`）；`ArrivalSource` + `CaptureArrival`（nil 源/读失败/非正价/缺来源/缺时戳 → uncovered+原因）；`QuoteFeedArrivalSource` 买取卖一、卖取买一，**缺对应一侧直接报错而不回退 Close**；`BrokerHTTPPort.SubmitOrder` 捕获后写 `wireReq.ArrivalPrice`，非法观测在发请求前拒绝（通道 `postCount=0`）。
  - **行为订正（如实）**：`applyFillDetail` 原实现无条件用通道回带覆盖结果；现改为「回带 captured 才覆盖、回带缺键保留本端捕获、回带非法值仍覆盖为 uncovered（协议违规必须可见）」。
  - **测试**：`TestDecisionArrivalCapture`（6 个子用例）、`TestQuoteFeedArrivalSourceUsesOppositeSide`（4 个）、`TestEncodeArrivalPrice`（3 组）、`TestCapturePriceAtRequiresProvenance`、brokerhttp 写侧 4 条（捕获上 wire / 未捕获缺键 / 非法前置拒绝 / 调用方捕获逐字沿用）；覆盖率 `pkg/ledger 81.8%`、`pkg/trading 81.4%`、`pkg/brokerhttp 79.7%`，新增函数 `CaptureArrival 92.9%` / `EncodeArrivalPrice 100%` / `CapturePriceAt 87.5%` / `ObserveArrival 90.9%`。
  - **破坏验证（临时 worktree，4 条红 → 逐字节还原绿）**：① `CaptureArrival` 的 nil 源返回 captured 0 ⇒ 缺来源用例红；② `EncodeArrivalPrice` 把 uncovered 编码成 0 ⇒ `TestEncodeArrivalPrice/uncovered` 红；③ `wireReq` 不带 `ArrivalPrice` ⇒ 写侧上 wire 用例红；④ `CapturePriceAt` 去掉来源必填 ⇒ 缺来源用例红。
  - **未覆盖（如实）**：真实实时 feed 未接线（core 无生产 quote feed），因此生产订单当前一律 uncovered + 原因；`GetOrder` 读回带只有值、没有来源/时戳（wire 契约如此），provenance 只保存在于本次下单结果与（将来的）账本写点。

### CORE-V2-W5-V42-MANUAL-ORDER-SOURCES · 手工单剩余四道闸门的输入腿（触发源/取数口）[P0] ⏸ 2026-12-01 更新

> 档 5（v2 门禁）· 来源：2026-12-01 上级裁决「`OrderChain.Evaluate` 必须从 HTTP 入口被走到；但『走到』不等于每道闸门对每一类订单都适用……未评估的闸门不得显示成通过，也不得因为缺输入就把整单拒掉；『手工单缺预测/ADT/熔断触发源』按 P0 前置单登记，写清**补的是触发源，不是补一个默认值**」· 前置：`pkg/risk` 闸门链与顺序版本化已落（`docs/design/adr-046-amendment-gate-order.md`）
>
> **2026-12-01 进展：硬边界（V-33）已从「不适用」转为真判。** 依据是它的输入腿本来就在场 —— 单票权重上限与版本来自 `CheckOrder` 同一份限额（`risk.ManualOrderBounds`），目标权重由 handler 用 `quantity × 参考价 / 权益` 从同一个 `PortfolioReader` 折出。手工单现在 `verdict=adjudicated`、`evaluated=1`。
>
> **2026-12-01 第二笔：熔断（V-36）已适用，但只裁决接管态。** 接管态读面（`quant.risk_breaker_state`）已在，装配期挂上并启动加载；`active`/读不到 ⇒ `reject`，`clear` ⇒ **仍记 `not_evaluated`**（阈值触发因无权益观测生产者为不可判）。故 `evaluated` 仍是 1、`not_evaluated` 仍是 5（四道不适用 + 熔断适用但未判完）—— 计数看不出这次接线，接线证据是 breaker 行的 reason；查过一半不算判过，这是计数的诚实代价（见 ADR-046 §12）。**剩余四道**（新鲜度/冷静期/换手/流动性）仍不适用，原因见下。
>
> **2026-12-01 第三笔：新鲜度（V-42）的取数口与交易时钟判据已接进手工单链，但阈值未配置 ⇒ 仍不适用。** `ReferenceQuoteReader`（`wiring.LivePortfolioReader.ReferenceQuote`）已注入 handler，链走 `EvaluateContext` + `SessionFreshnessConfig`；三态为 pass/reject/not_evaluated（缺 as-of、日历读不到都记 not_evaluated 并点名，不是 pass）。阈值 `risk.freshness.max_trading_age` / `max_wall_age` **不写代码默认值**：两个都没配 ⇒ 不声明适用，不适用原因显式改写为「阈值未配置」（不再沿用「没有行情时戳取数口」——取数口已经接了）；只配一半 ⇒ 拒绝启动。真实栈仍是 `evaluated=1`、`not_evaluated=5`（见 ADR-046 §12.2）。
>
> **2026-12-01 第四笔：冷静期（V-35.P1）已从「不适用」转为真判。** 接的是**持久化读面**（`quant.risk_cooldown_state` + 只增的触发/解除事件），不是一个新的触发源：`OrderChainConfig.PersistentCooldown` + 启动 `Restore`，请求期按决策时刻判「解冻日是否已过」。三态：active ⇒ `reject`（点名解冻日与触发理由）／读不到或 unknown ⇒ `reject`（未知不是未冷却）／明确 clear ⇒ **`pass`**（冷静期不依赖权益曲线，clear 是真裁决）。真实栈计数变为 **`evaluated=2` / `not_evaluated=4`**。**已知缺口（如实）**：触发侧落库（成交 → `PersistentCooldown.TriggerIfWarranted`）今天没有生产调用点，所以库为空、这道门稳定 `pass` —— 那是「库里确实没有冷却记录」的真话，**不等于冷却机制在生效**（另立 `CORE-V2-W5-V35-COOLDOWN-PRODUCER`）。见 ADR-046 §12.3。

> **2026-12-01 第五笔：流动性门的上限来源已由契约 `v0.22.0` 给出（`parameter_bounds.participation_cap`），ADT 取数口仍缺。** 契约增可选 `ParticipationCap *float64`（`(0,1]`；nil = **未登记**，消费方不得启用门、也不得读成「参与率无限」；显式 0/负/NaN/Inf/`>1` = 非法）。core 读侧 `risk.ManualOrderBounds` 把它填进 `Bounds.ParticipationCap`；装配层据此决定适用性：未登记 ⇒ 门**不在适用集**（**不 503**，reason 点名「上限未登记」）；已登记 ⇒ 声明适用，本链没有 ADT 读数时门记 `not_evaluated` 并点名缺读数（不阻塞下单）；超限才 `reject`。503 只保留给「preset 声明适用、链上却没配置」。`pass` 必须点名 `participation/adt/asof`（新输入 `ADTAsOf`，缺基准日记 not_evaluated）。判据 `TestManualOrderParticipationCapThreeState`（六条子用例）。**仍未收口**：ADT 取数口（`ComputeADT` 在 `pkg/backtest`，`pkg/risk` 不能 import）—— 没有它，登记上限只把门推到 `not_evaluated`。见 ADR-046 §12.5。

- **① 目标**：让 HTTP 手工单（`POST /api/execution/orders`）在 `risk.SourceManualOrder` 下把**剩余三道**（新鲜度/换手/流动性）从 `not_evaluated` 变成「逐门有真实输入」——**补的是触发源/取数口**，不是给闸门填默认值。（熔断已于 2026-12-01 接上接管态，只剩阈值触发这一半缺生产者；冷静期已于同日接上持久化读面，只剩触发侧落库的生产调用点；流动性已于同日由契约 `v0.22.0` 补上上限来源，只剩 ADT 取数口。）
- **② 上下文（2026-12-01 实测，事实）**：`ExecutionHandler.createOrder` 只有 symbol/side/type/qty/price；`risk.RiskEngine.CheckOrder` 裁订单（数量/停牌/单票权重），不带参数包语义。剩余三道的输入腿现状：输入新鲜度（2026-12-01 已接线：`ReferenceQuoteReader` 取数口 + `SessionFreshnessConfig` 交易时钟判据；仍缺**制度阈值配置**与**带时戳的行情生产者** —— 持仓行 `broker_position` 无 as-of，门如实记 `not_evaluated`，不为凑 pass 造时戳）／**熔断已接（2026-12-01）：接管态读面接进手工单链，只裁决接管态；仍缺权益观测生产者，阈值触发不可判**／**冷静期已接（2026-12-01）：持久化读面接进手工单链，active/未知 ⇒ 拒、clear ⇒ pass；仍缺触发侧落库的生产调用点（见 `CORE-V2-W5-V35-COOLDOWN-PRODUCER`）**／换手（无日度记账面与当日权益归属）／流动性（**上限来源已解（2026-12-01，契约 `v0.22.0` 的 `participation_cap`，nil = 未登记）**；仍无 ADT 取数口；`ComputeADT` 在 `pkg/backtest`，`pkg/risk` 不能 import，必须由调用方按单一口径算好传入）。
- **③ 要求（重开后）**：① 每个触发源都要有**生产者**（谁在什么时候喂观测/触发/预算开账），没有生产者不许把该门改成适用；② `ManualOrderPreset()` 的适用集只能与触发源同批扩，改一条必须同时改 golden 用例、`e2e/v2/TestManualOrderChain_RealStack`（它断言 `evaluated==2`：硬边界 + 冷静期）与 ADR 台账；③ 闸门需要的数拿不到时仍然 fail-closed（该门拒绝），不得退化成「无约束」。
- **④ 约束与非目标**：**不为凑「全绿」造默认值**（默认 ADT、默认熔断未触发、默认冷却未命中都属于把不可判洗成可判）；杠杆口径已作为**结构性事实**处理（本通道无融资字段，`risk.ManualOrderLeverage`），谁加融资字段必须同批接上这道门；不改 `CheckOrder` 的职责边界（ADR-046 §5.4）；不把 `pkg/backtest` 的 ADT 算法复制进 `pkg/risk`。
- **⑤ 验收（重开后）**：`ManualOrderPreset()` 中每道「适用」门都有真实输入来源的文件/行号或守卫；`go test ./pkg/risk -run 'TestGatePresetGolden|TestOrderChain|TestManualOrderFreshness|TestManualOrderCooldown|TestManualOrderBreaker'`、`go test ./cmd/analysis -run 'TestExecution_(OrderChain|FreshnessGate)'` 与 `./e2e/v2 -run TestManualOrderChain` 同步更新并通过；把任一门的输入源摘掉 ⇒ 对应用例红。
- **⑥ 边界**：触发源归属由各自的产出方决定（权益曲线归组合状态机，ADT 归 `pkg/backtest` 口径，时戳归行情面）；`pkg/risk` 只消费，不生产。
- **部署期决策项：新鲜度阈值**（`risk.freshness.max_trading_age` / `max_wall_age`，2026-12-01 裁决）：
  - **谁定**：部署方运维 / 风控主任，按本部署所服务策略的频率选定；必须**成对**给出（只配一半 ⇒ 服务拒绝启动，因为两条上界互补：只判交易龄会放过「节前收盘价在节后开市那一刻」，那时交易龄恰为 0）。
  - **定了之后行为怎么变**：该门从「不适用（阈值未配置）」变成「适用」。若 as-of 生产者仍未落地，它会**稳定落在 `not_evaluated`**（持仓行 `broker_position` 无时戳 / 取数口无 as-of），`evaluated` 计数不变（仍为 1），响应里新鲜度行的 reason 从「阈值未配置」变成「不可判（缺 as-of）」。
  - **依赖**：必须先有 **as-of 生产者**（带时戳的行情快照，或持仓行提供时戳）。**今天打开阈值不增加任何判断力** —— 只是把「没配」换成「配了但永远判不了」，读起来像接了，实际什么都没判。等生产者落地后，打开阈值是一行配置的事。
  - 推荐值与推导（日线 4h/72h；**66.5h** 是「周五 15:00 收盘 → 周一 09:30 开盘」的墙钟下界，上界低于它每个周一都会被判陈旧）写在 `config/analysis-service.yaml` 的注释里，**不进代码默认值**。
- **重开条件**：① 任一门出现**真实生产者**（例如权益曲线观测开始喂进生产风控、或行情面提供带时戳的快照）；或 ② 出现第一个生产 `Blend` 生产者（与 `CORE-V2-W5-V42-ROUTER-PROD-WIRING` 的重开条件②同源）；或 ③ 实盘通道开启前的门禁评审要求手工单必须逐门可评。三条任一成立即重开。

### CORE-V2-W5-V35-COOLDOWN-PRODUCER · 冷静期触发侧落库（成交 → 判据 → 状态 → 库）[P0] ⏳ 2026-12-01 登记

> 档 5（v2 门禁）· 来源：2026-12-01 冷静期接线时实测「门读的是 `quant.risk_cooldown_state`，但没有任何生产调用点会往里写」· 关联：`CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` ② 的冷静期一行

- **① 目标**：把成交侧的止损已实现亏损接成**唯一写入口** `PersistentCooldown.TriggerIfWarranted`（经 `NewPersistentCooldownController`），使状态行在真实交易里真的会被写、解除真的会留痕。
- **② 上下文（实测，2026-12-01）**：`pkg/trading` 的 `LiveEngine` 已接 `CooldownController`（判据），但用的是 `NewCooldownController`（无持久化，不落库）；`NewPersistentCooldownController` 全仓零生产调用点；`pkg/backtest` 的 run 路径用内存状态机（tick 推进、可复现，故意不落库）。
  - **2026-12-01 更新**：生产构造入口 `pkg/trading.NewWiredLiveEngine` 已落地并调用 `NewPersistentCooldownController`（落库 + 构造时 `Restore`），但**该入口在生产上零调用方**（真实链是 `LiveTrader` + `ExecutionHandler`，没有成交回报流）⇒ 本条仍未收口，见 `CORE-V2-W5-LIVE-FILL-FEED`。
- **③ 要求**：① 落库失败必须上报（不得 `_ =`）：内存保持冷却、库没写 = 重启会丢；② 解除只走 `ReleaseBy(actor, reason)`（落库成功才改内存）；③ 到期与人工放行分 kind（`expired` / `release`）；④ 装配 scope 必须与读面同源（`risk.CooldownScopeDefault`），否则门永远读到「没有冷却」。
- **④ 边界**：不改闸门链与适用集（已由 `CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` 接完）；不把触发判据的阈值接进 `cmd/analysis` 的放行判断（门只按库判到期）；回测路径保持不落库（确定性优先）。
- **⑤ 重开判据**：真实栈的手工单 cooldown 行从「库中没有记录」变成能读出 active／已解除的那一刻。在那之前，这道门的 `pass` 只说明「库里没有记录」，不说明冷却机制在生效 —— 这句话必须同时写在 ADR-046 §12.3 与启动日志里。

### CORE-V2-W5-LIVE-FILL-FEED · 实盘路径缺成交回报流：冷却 / 熔断 / 换手预算在真实链上不可达 [P0] ⛔ 2026-12-01 登记

> 档 5（v2 门禁）· 来源：2026-12-01 收口 `RISK-V35-COOLDOWN-UNWIRED` 时的施工前核查 · 关联：`CORE-V2-W5-V35-COOLDOWN-PRODUCER`、`CORE-V2-W5-V36-BREAKER-TAKEOVER` ⑥、risk 仓 `RISK-V35-COOLDOWN-UNWIRED`

- **① 目标**：让三道依赖「成交侧事实」的门在**实际跑的那条链**上可判 —— 冷静期（要止损成交的已实现盈亏）、熔断（要权益的时序观测，日度快照即可）、换手预算（要成交额）。前提是先有**成交回报流**；在此之前这三道门在真实路径上不是「没接线」，是「**不可达**」。
- **② 事实与证据（2026-12-01 实测，均可复现）**：
  - 构造点：`git grep -n "NewLiveEngine(" -- "*.go"` 的非测试命中只有定义处 `pkg/trading/engine.go:85`；`NewLiveEngine(` 只出现在 `pkg/trading/*_test.go` 与 `e2e/v2/cooldown_parity_test.go` ⇒ **生产零构造点**。
  - 权益端口：`git grep -n "func .*GetAccountBalance" -- "*.go"` 只命中测试实现；`pkg/brokerhttp` 的 `AccountInfo.TotalAssets` 属于另一条链（`trading.LiveTrader`）的端口，不是 `trading.Broker` 的实现。
  - 真实链：`cmd/analysis` 走 `trading.LiveTrader`（`pkg/brokerhttp`）→ `NewExecutionHandler`（`handlers_execution.go`）。`LiveTrader` 的方法集只有 `GetPositions` / `GetAccount` / `SubmitOrder` / `GetOrders`，**没有成交回报订阅**；`ExecutionHandler` 不消费成交事件 ⇒ 「止损成交 → 已实现盈亏」在这条链上**不产生**。
- **③ 影响面（点名，不泛指）**：
  - **冷静期**：唯一把「止损成交 → 判据 → 状态 → 库」串起来的是 `LiveEngine.handleStopLossCooldown`，它挂在不跑的引擎上 ⇒ 真实链上 `quant.risk_cooldown_state` 永远没有生产写入行，闸门 `pass` 只说明「库里没有记录」。
  - **熔断**：`BreakerState.ObserveContext` 需要权益/回撤观测；真实链只有 `AccountInfo.TotalAssets` 的点值，无持久化时序、无调度（见 `CORE-V2-W5-V36-BREAKER-TAKEOVER` ⑥「权益曲线观测生产者仍缺」）。
  - **换手预算**：`TurnoverBudget` 需要成交额；真实链上没有任何成交额累计点。
- **②′ 成交回报面核查（2026-12-01 实测，结论：不能直接接，缺口不在「有回执没接」）**：
  - **已有、不必重造**：broker `GET /api/broker/accounts/{accountID}/fills`（`tellurion-broker/internal/httpapi/httpapi.go:77,159`）+ `Gateway.QueryFills(ctx, accountID, since)`（`internal/gateway/ports.go:29`，`since` 含边界、按 `(FilledAt, FillID)` 升序）+ core 侧 `trading.FillReceiptSource` 与 `LiveLedgerWriter.Ingest`（`pkg/trading/live_ledger.go:275`：`fill_id` 幂等、费用三态、确认链）。
  - **阻断 A（tellurion-broker · 谁补：broker 仓）**：真实网关 `XTPTrader.QueryFills`（`internal/gateway/xtp.go:128`）**恒返回 `down()`（`ErrChannelDown`）**；回执只有 `Mock` 产生（`internal/gateway/mock.go:538`）。更关键的是**服务端今天装配的就是 Mock**（`cmd/…/main.go:109` `Gateway: mock`）⇒ 现在把消费者接上去，读到的会是**合成回执**——拿假成交去触发冷却/换手预算，比没有数据更糟。**今天券商不返回真实成交回执。**
  - **阻断 B（数据项 · 谁补见括注）**：`broker.Fill` 有 `Side` / `Quantity` / `Price` / `Commission+StampTax+TransferFee` / `FilledAt`（方向与成交额可得出），但**没有**判据要的两项：
    - **成交前成本**（谁补：维护持仓成本的唯一所有者，须单独立口径）——`pkg/ledger.FillLedgerEntry` 只记成交，不含平均成本/已实现盈亏 ⇒ 减仓成交的已实现盈亏在实盘链上根本不产生；
    - **成交时刻的账户权益点值**（谁补：**券商回执**）——`Fill` 无此字段；`GetAccount().TotalAssets` 是轮询点值且 XTP 未实现，**滞后值不能替代**（会与本条⑥的分母口径冲突）。
  - **阻断 C（core · 前置小项）**：`trading.FillReceipt` 丢了 `Side` 与 `Symbol`（映射 `pkg/brokerhttp/fills.go:50` 只带 id/数量/价/费用/时间）⇒ 接线前必须补；补了今天也无消费者，故登记为前置而非本单改动。
  - **阻断 D（host）**：`NewLiveLedgerWriter` / `FillReceipts` **零生产调用点**——没有进程轮询回执（`cmd/analysis` 的 `ExecutionHandler` 不消费成交）。
  - **口径已达标的一半（别改坏）**：`Ingest` 把回执源报错原样上抛（`live_ledger.go:283-286`），**不会**把「拉不到」读成「没有成交」；`FillReceipt.Fee` 三态（nil = 通道没带，不得记 0）。
  - **重开顺序（写死）**：A（券商真实回执）→ C（core 补 `Side`/`Symbol`）→ B②（回执带成交时刻权益点值）→ B①（持仓成本/已实现盈亏的唯一维护点）→ D（宿主轮询）。任一步未落地就接「回执 → 判据 → 落库」，都只会得到一条恒空的链。
- **④ 重开施工时的要求**：① 成交回报流必须有**唯一生产者**与明确职责方（broker 回调 / 对账轮询二选一，写明谁的职责）；② 每笔成交至少带：成交前成本、方向、数量、成交额、成交时刻、**当时账户总权益点值**；③ 三道门接在**同一个**成交回报点上（一次成交同时喂冷却 / 换手预算 / 熔断观测），禁止各自轮询出三份「事实」；④ 冷静期落库走 `risk.NewPersistentCooldownController`，core 侧唯一装配入口是 `pkg/trading.NewWiredLiveEngine`（缺 store / policy / 权益口径 / scope / 时钟即构造失败）。
- **⑤ 重开条件**：出现第一条**生产**成交回报流（真实下单后，库里能读到该笔成交及其已实现盈亏）。三条门任一声称「已可判」时，必须在真实栈上有一条可读的状态行，不以用例通过为据。
- **⑥ 关闭禁令**：本条**不得以「`LiveEngine` 已接冷却」为由关闭**。`NewWiredLiveEngine` 交付的是「能力就绪 + 宿主接线只有一条路」（守卫 `TestLiveEngineOnlyBuiltThroughWiredConstructor` 禁止生产代码直接调 `NewLiveEngine`），**不是**「冷却在真实下单里生效」——真实链上没有它的构造点，也没有成交回报。**也不得**以「回测/研究侧已接成交记账」为由关闭（见 `CORE-V2-W5-V42-TURNOVER-FILL-WIRING`）：研究成交记进 `backtest:<runID>` 的 run 作用域日账，不是实盘账户的成交事实。

### CORE-V2-W5-V36-BREAKER-TAKEOVER · 熔断接管态持久化与读面（重启不解封、解除必留痕）[P0] ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：用户 2026-12-01 裁决「`BreakerState` 是进程内状态机，生产链从未观测过，也没有任何持久化的接管标志，等于熔断在真实下单一律不存在；先查再写」· 关联：`CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` ② 的熔断一行

- **① 目标**：把熔断接管态从「进程内、重启即归零」改成**持久化真相 + 只读面**：重启后必须知道自己仍在接管态；解除必须落库留痕（谁/何时/为什么）；读不到接管状态时**不得**当成未接管。
- **② 上下文（施工前实测）**：`BreakerState` 只有 `tripped` 进程内布尔，`Release(reason)` 只清内存；`SetBreaker` 全仓无生产调用点；`ManualOrderPreset()` 把 breaker 标 `not_evaluated`；`main.go` 的手工单链只装 `Bounds`；realauth/next 两套栈的库都没有任何接管状态表。权益观测同样是空的：broker `GetAccount().TotalAssets` 只是点值，core 没有活体权益曲线表/写入者/调度。
- **③ 要求（已按此施工）**：① 阈值按指针三态（`nil` = 未登记 ⇒ 不可判；显式 `0` 非法；关闭走独立开关），与 contracts `ParameterBounds.max_drawdown_limit` / `daily_loss_limit` 同口径；② 接管状态落 `quant.risk_breaker_state`（每 scope 一行 = 当前真相），trip/release 各写一条只增事件 `quant.risk_breaker_events`；③ 读失败 ⇒ `TakeoverUnknown`，`CheckOpen` 拒绝，HTTP 读面 503 `unknown`；④ 解除只允许 `ReleaseBy(actor, reason)`，先落库成功再改内存；⑤ 读面 `GET /api/risk/breaker` 未接线 503 `unwired`、读失败 503 `unknown`，两种情况都不得出现 `active` 键。
- **④ 约束与非目标**：不碰 `pkg/risk/order_chain.go` 的闸门顺序（仅把装配条件从「非 0」改为 `HasAnyDimension`）、不碰 `cmd/analysis/handlers_execution*.go`；不把接管态接进订单路径（见 ⑥）；**不造权益曲线**；不新增 `E-*` 编号（复用 `E-V36-1`）。
- **⑤ 验收（可机械执行）**：`go test ./pkg/risk -run 'TestBreakerTakeover|TestBreakerConfigTriState'`；`go test ./pkg/storage -run 'TestBreakerTakeover'`（真库腿需 `TEST_DATABASE_DSN`）；`go test ./cmd/analysis -run 'TestBreakerTakeoverReadFace|TestRouteContract_CodeToSpec'`；`go test ./internal/repoguard ./e2e/v2`。把「重启后忽略持久化 active」「读失败折成 clear」「解除不落库/不写 actor」任一放回去 ⇒ 对应用例红（破坏验证见施工记录）。
- **⑥ 边界**：**实盘侧权益曲线观测生产者仍缺** —— 要接真实熔断，需在 data/broker 侧新增「实盘账户权益日度快照」的持久化与调度，再按 `metrics.CalculateMaxDrawdown` 口径算回撤/日亏后调 `ObserveContext`；今天没有这条数据面，故**接管态在手工单链上只能裁决「是否已被接管」**（2026-12-01 接线，`BreakerConfig.TakeoverOnly` + `ManualOrderPresetWithBreakerTakeover()`）：`active`/读不到 ⇒ 拒，`clear` ⇒ 仍 `not_evaluated` 并写明阈值触发不可判。解除也暂无 HTTP 写口：只能经 `ReleaseBy` 或 SQL，而 SQL 会被状态行 CHECK 强制写 provenance。
- **施工记录（2026-12-01）**：
  - **三态订正**：删除「`0 = 该维不启用`」；`BreakerConfig.MaxDrawdown/DailyLossLimit` 改为 `*float64`，显式 0 在 `Validate` 拒，关闭用 `DisableMaxLoss` / `DisableDailyLoss`；`CheckOpen` 对未登记维度报「不可判」并点名缺哪个阈值（不可判 ≠ 未超限）。
  - **落库分工**：状态行是唯一当前真相，事件表只增（触发器拒 UPDATE/DELETE）。选 core 自有 `quant` schema 的理由：结果面 `run.backtest_results` 是回测产物，config 被 `CORE-RISK-RETIRE` 护栏禁止承载限额，进程内状态重启即丢。
  - **非法解除的三道闸**：应用层 `ReleaseBy` 要求 actor/reason 且落库成功才改内存；存储层 `RecordBreakerRelease` 只接受 active 行且 actor/reason 非空；库层 CHECK 要求 inactive 行必须带 `last_released_at/by/reason`。
  - **判据与真库口径**：真库腿跑在专用库 `tellurion_breaker_takeover_test`（宿主 PG 16.15 `127.0.0.1:5432`，一次性建库 + Migration 078 DDL），不碰 `tellurion-next` / `tellurion-realauth` 活栈。
  - **破坏验证**：见 `reports/v2/E-V36-1/persistence.md` 与同目录 `mutation-persistence.log`（独立 worktree，逐字节还原）。
  - **已知缺口（如实）**：① 回测/研究侧权益观测生产者已接（2026-12-01，见下条）；**实盘侧仍不存在**，故实盘仍不可判（见 ⑥）；② 接管态已接进 `/api/execution/orders`（2026-12-01，只裁决接管态），**策略 run 的开仓判定仍未接**；③ `consecutive_loss_limit` 有契约字段但 `BreakerState` 没有消费者。
  - **后续接线（2026-12-01，`CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` 那条线做的）**：`OrderChainConfig.Breaker=BreakerConfig{TakeoverOnly:true}` + `AttachTakeoverStore` + 启动 `LoadTakeover`；适用集切到 `ManualOrderPresetWithBreakerTakeover()`；`clear` 记 `not_evaluated`（half-judged ≠ judged）。判据 `pkg/risk -run TestManualOrderBreakerTakeoverGate` 与 `e2e/v2 -run TestManualOrderChain`。
  - **回测侧阈值观测生产者（2026-12-01 本单，补熔断的另一半）**：新增 `pkg/backtest/breaker_observer.go` —— `Engine.SetBreakerObserver(cfg, store)`（`store == nil` / 全未登记 / 显式 0 一律拒，装配失败即启动失败）；runContext 按 run 造 `risk.BreakerState`，日循环在 `RecordDailyValue` 之后每天一次 `ObserveContext`：权益取当日已记录曲线点（与冷却同一 `GetTotalValue` 口径），回撤走 `metrics.CalculateMaxDrawdown` 唯一公式（负数取反，不自算峰值），日亏按相邻两日权益差；触发同步落 `quant.risk_breaker_state` + `quant.risk_breaker_events`，**落库失败 = run 失败**（不 `_ =`）。作用域是 run 级 `backtest:<runID>`，**不写**实盘 `account:default`（否则一次历史回撤会锁住实盘手工单）。
  - **装配（两处）**：`cmd/analysis/wiring.AttachBreakerObserver` 把 `risk.Policy.ParameterBounds` 的 `max_drawdown_limit` / `daily_loss_limit` 映射成 `BreakerConfig`，store 用 `NewBreakerTakeoverStore`；主引擎（`wiring/modules_analysis.go` 的 strategy-runtime）与 walk-forward 窗口引擎工厂（`cmd/analysis/main.go` 的 `newEngine`）都注入。未下发 `parameter_bounds` 或两维皆 nil ⇒ **Warn「阈值熔断不可判」且不注入**（未登记 ≠ 关闭，不伪造配置）；部分登记仍注入，未登记维在启动与 run 日志点名；`consecutive_loss_limit` 无判据实现 ⇒ 点名不静默。
  - **判据（带 DSN）**：`pkg/backtest -run 'TestSetBreakerObserver|TestBreakerObserver'`（真库 `TEST_DATABASE_DSN` → `127.0.0.1:55432/tellurion`，建表走事务级 advisory lock）：日亏越线 ⇒ state active + 恰 1 条 trip 事件（equity/drawdown/daily_loss 齐）；回撤越线 ⇒ `tripped_by` 点名 `max_drawdown`；`max_drawdown` 未登记 + −60% 行情 ⇒ 两表零行且日志含 `missing_thresholds`/`不可判`；fake store 落库失败 ⇒ run 失败；`store=nil`/空配置/阈值 0 ⇒ 装配拒绝。`cmd/analysis/wiring -run 'TestAttachBreakerObserver|TestBreakerTakeoverStoreTripRoundTrip'` 另钉生产适配器字段映射（真库往返）。
  - **破坏验证（三刀全红，还原后复绿）**：① 删掉日循环 `observeBreaker` 调用 ⇒ 日亏/回撤两条真库用例红（库里无行）；② `DailyLoss` 恒置 0 ⇒ 日亏用例红（`no rows`）；③ 把 `ObserveContext` 的错误吞成 `_ =` ⇒ 落库失败用例红（run 不再失败）。
  - **顺带修的测试隔离**：`pkg/sandbox` 的 `TestPGAuditSink` 原先把「全表 DELETE + 全表 count」当隔离，`go test ./...` 并行包往同一张表写时会把「缺要素不得落行」判成红；改为按 per-run `context_id` 圈定本用例的行（改隔离，不改断言）。
  - **未关闭的缺口（保持）**：实盘/实盘链仍无权益曲线（`LiveTrader` + `ExecutionHandler` 无成交回报流，见 `CORE-V2-W5-LIVE-FILL-FEED`），实盘熔断阈值仍不可判；**本条不得以「回测侧已接观测」为由关闭**。


### CORE-V2-W5-V42-FRESHNESS-ASOF · 输入新鲜度的 as-of 取数口与交易时钟判据 [P0] ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：2026-12-01 上级裁决「参考价端口只给价格、不给时戳，所以『这个价是多少分钟前的』今天根本无从判断——新鲜度门不是缺接线，是缺输入」· 关联：`CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` ② 的新鲜度一行 · 证据 `E-V42-7`（**不复用 `E-V42-4`**：那条属 `pkg/router` 的 Blend OOS 增益，一条判据不能同时证明两件不相干的事）

- **① 目标**：把「输入新鲜度」这道门的**输入腿**补齐 —— 参考价必须带 as-of（这份价对应哪个时刻/哪根 bar），并定义「新鲜」的判据（多旧算陈旧、按交易日还是墙钟、非交易时段怎么算）。**「多旧算陈旧」是两条上界同时满足**：交易龄 ≤ `MaxTradingAge` **且** 墙钟龄 ≤ `MaxWallAge` —— 只判交易龄会把「节前收盘价在节后开市」判成新鲜（那时交易龄恰为 0）。只交端口扩展、判定源与判据，**不接闸门链**。
- **② 上下文（施工前实测）**：`risk.PortfolioReader.ReferencePrice` 只返回 `float64`；`trading.PositionInfo` 无任何时间字段；`marketdata.Provider.GetLatestPrice` 只返回 float，分析栈装的是没有 `GetLatestQuote` 的 `DataAdapter`；唯一自带时戳的源是 `*marketdata.RealtimeProvider`（`Quote.Timestamp`）；`domain.OHLCV` 有 PIT 字段 `VisibleAt`（日线=当日 15:00 CST），但遗留取数路径不声明（零值）。
- **③ 要求（已按此施工）**：① 旧实现不得默认成「当前」——拿不到时戳就是不可判，`ReferenceQuote.Validate` 四拒（价非法 / 来源未登记 / 缺 as-of / as-of 在未来），**无例外分支**；② 判据按**交易时钟**：只累计交易日 × 交易时段的交集，午休/隔夜/周末/节假日不加龄；并**另设墙钟上界**（`MaxWallAge`，同样必填、零值即装配失败）—— 只判交易龄会把「节前收盘价在节后开市」判成最新鲜，而那正是这道门要拦的；③ 阈值 `MaxTradingAge` **不给默认值**（零值即装配失败），推荐值只写文档；④ 时戳与价格**同源**（不拿 A 源价格配 B 源时戳），并在装配用例里用「两源价格不同」钉死；⑤ 三类「不可判」全部拒并点名：日历读失败、决策日（工作日）不在日历、as-of 落在工作日盘中而日历说不交易（日历与行情源矛盾）。
- **④ 约束与非目标**：**不碰** `pkg/risk/order_chain.go` 与 `cmd/analysis/handlers_execution*.go`（另一会话在真栈验证）；不给 `PositionInfo` 加假时戳、不伪造市场事实；不改既有 `PortfolioReader` / `AccountFacts`（`ReferencePrice` 行为一字未动）；不新建第二份交易日历（复用 `GetTradingDays`，且**不用** `CheckCalendarExists`——它只答「窗口内有行」）。
- **⑤ 验收（可机械执行）**：`go test ./pkg/risk -run 'TestTradingAge|TestSessionFreshness|TestReferenceQuote' -count=1`、`go test ./cmd/analysis/wiring -run TestReferenceQuote -count=1`、`go test ./pkg/risk ./cmd/analysis/wiring -count=1`。把「拿不到时戳当新鲜」「陈旧判成新鲜」「非交易时段按墙钟算」「摘掉墙钟上界」任一放回去 ⇒ 对应用例红（四刀破坏验证见施工记录）。判据里另有一条不可误杀腿：常规周末（66.5h）必须放行，否则每个周一开盘都会被判陈旧。
- **⑥ 边界**：新鲜度判据归 `pkg/risk`（只消费时戳，不生产）；**时戳归行情面**——今天生产链必判「不可判」，要真可判需行情面提供带时戳的快照（或 broker 持仓带 quote timestamp）；接进闸门链另立 `CORE-V2-W5-V42-FRESHNESS-WIRING`。
- **施工记录（2026-12-01）**：
  - **端口**（`pkg/risk/reference_quote.go`）：`ReferenceQuote{Price,AsOf,Source}` + `ReferencePriceSource`（`broker_position` / `realtime_quote` / `market_bar`）+ `ReferenceQuoteReader{ReferenceQuote(ctx,symbol,decision)}`。`AsOf` 零值 = 该源无法证明新鲜，**不是「当前」**。
  - **判据**（`pkg/risk/freshness_session.go`）：`SessionFreshnessConfig{MaxTradingAge,MaxWallAge,Calendar,Sessions,Location}` + `TradingAge` + `Check`。交易时段默认 `DefaultSessions()`（09:30–11:30 / 13:00–15:00）、时区 `MarketLocation()`（固定 +08:00，不依赖宿主 tzdata）；四个哨兵 `ErrFreshnessUndecidable` / `ErrCalendarUnavailable` / `ErrCalendarDayUnknown` / `ErrCalendarContradiction` **全部拒绝**。
  - **两条上界的分工（订正 2026-12-01）**：`MaxTradingAge` 拦「盘中拿了个上午的价」；`MaxWallAge` 拦「跨休市拿了个节前的价」。后者的必要性由用例钉死：节前 15:00 收盘价在节后 09:30 的**交易龄是 0**（休市不流动），只有墙钟能看出已过 90.5 小时。推荐值写进注释（日线 4h + 72h、单日 30m + 8h），**两个字段都不给默认值**；72h 的下界由「常规周末 66.5h 必须放行」定，避免把每个周一判成陈旧。
  - **同源纪律**：三档取数各自从**同一个对象**取价与时刻（持仓行只能给价 + 零 as-of；`Quote` 给 `Close`+`Timestamp`；bar 给 `Close`+`VisibleAt`）。判据 `TestReferenceQuotePriceAndAsOfComeFromSameQuote` 让两源价格不同（11 vs 12）⇒ 跨源拼接必红。
  - **破坏验证（隔离 worktree，四刀全红、逐字节还原后复绿）**：① 零 as-of 返回 0 ⇒ `TestSessionFreshnessRejectsMissingAsOf` 红；② 摘掉 `age > MaxTradingAge` ⇒ `TestSessionFreshnessStaleIsRejected` 红；③ 改回墙钟 `decision.Sub(asOf)` ⇒ 午休/隔夜/周末/跨周末/长假五条红；④ 摘掉墙钟上界（`false && wall > MaxWallAge`）⇒ `TestSessionFreshnessWallClockCatchesHolidayPrice` 红（节前价在节后开市被判新鲜）。证据：`reports/v2/E-V42-7/{freshness-asof.md,mutation.log}`，登记 `reports/v2/COVERAGE.d/w5-v42-freshness-asof.md`。
  - **已知缺口（如实）**：生产链今天的新鲜度判定**一律「不可判」**——持仓无时戳是结构性的、`GetLatestPrice` 不带时刻、分析栈无 `GetLatestQuote`、`VisibleAt` 依赖取数路径声明。不为此编时戳。判据本身的边界已由 `MaxWallAge` 收口（长假前的价在开市那一刻判陈旧），墙钟上界与「常规周末必须放行」同批钉住。
  - **E-ID 归属**：新增 `E-V42-7`（设计 §3 已加行、`internal/repoguard` 白名单同步、`docs/ARCHITECTURE.md` 的 V-42 区间改为 `E-V42-1 ~ E-V42-7`）。**不复用 `E-V42-4`**，并在条目里写明「本条证新鲜度判据，不证闸门顺序」。

### CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE · 门序身份落结果面（写入门径强制表态 + 重算不可比即拒）[P0] ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：2026-12-01 独立复核 Q2「`RequireComparable` 与 `NewClipProvenance` 全仓零生产调用点，`RunProvenanceRecord` 那 14 列里也没有门序字段——『门序进 provenance、旧版本重算一律拒』现在还只是声明」· 关联：`docs/design/adr-046-amendment-gate-order.md` §3「落库现状」

- **① 目标**：让「一次 run 用哪一版闸门顺序」成为 **run 级持久化事实**，并且旧版本记录在重算时真的被拒（`risk.ErrGateOrderIncomparable`），而不是只在 HTTP 响应/日志里可查。
- **② 上下文（2026-12-01 实测）**：`persistence.RunProvenanceRecord` 14 列（`run_id`…`created_at`）无门序字段；`quant.run_provenance` 由 core 迁移维护，加列需迁移 + 写入/读回改造，且 `pkg/storage/*` 当前是跨会话共享改动面；`pkg/backtest.ClipProvenance` 已有 `GateOrderVersion/GateOrderHash` 与 `RequireComparable`，但**零生产写入点**（守卫用例 `TestClipProvenanceHasNoProductionWriter` 钉住这一事实）。
- **③ 要求（已按此施工）**：① 迁移新增门序列（版本字符串 + 64 位 hex 摘要），写入期缺失即拒（与 `risk_rules_hash` 的 not_configured 口径对齐但不得混用空串表示「未接线」）；② 读回路径（`run.backtest_results` 或 provenance 读面）能给出该 run 的顺序身份；③ 重算入口在版本不一致时返回 `ErrGateOrderIncomparable` 并标注「不可比」，不得静默按新顺序重跑；④ 同批删掉「暂无写入点」守卫或改为「必须已接线」。
- **④ 约束与非目标**：不改 `risk.GateOrderSteps()` 顺序语义（那是另一条已落地的契约）；不为过表而把门序塞进既有 hash 字段（会把两种身份混成一种，破坏可回查性）；不复制 risk 侧渲染规则。
- **⑤ 验收（已施工）**：`go test ./pkg/backtest -run 'TestClipProvenance'`（含把守卫翻成「必须已接线」的那条）、`go test ./pkg/storage -run 'TestBacktestResultGateOrderDDL|TestSaveBacktestResultRequiresGateOrder|TestSaveBacktestResultRejectsIncomparableRecompute|TestBacktestResultLegacyRowIsUnrecorded' -v`（后两条需 `TEST_DATABASE_DSN`）、`go test ./cmd/analysis -run 'TestGateOrderPersistence|TestLockedParams' -v`；把门序列从 INSERT/SELECT 摘掉、把写入期表态放宽、把重算校验摘掉、把存量行回落成当前版本 ⇒ 对应用例红（四条破坏验证见施工记录）。
- **⑥ 边界**：表与迁移归 core；`pkg/risk` 只提供版本/摘要（唯一来源），不感知存储。
- **施工记录（2026-12-01）**：
  - **落点裁决（为什么不是 `quant.run_provenance`）**：那 14 列冻结不动。门序身份落到 core 自己的结果面 `run.backtest_results`，照同周 `locked_params_verification` 的先例：结果面单一写者、写入门径能强制表态、存量行能被显式标成「没记」。
  - **为什么身份原语放 `pkg/persistence`（不是 `pkg/backtest`）**：重算守卫在结果面写入期（`pkg/storage.SaveBacktestResult`），而 `pkg/storage` **不能** import `pkg/backtest` —— 后者的测试是内部测试包（`package backtest`）且 import `pkg/storage`，反向导入即测试期成环。可比性规则只有一份实现：`persistence.GateOrderIdentity.RequireComparable()`，`backtest.ClipProvenance.RequireComparable()` 委托给它。裁决已写进 ADR-046 §3。
  - **迁移 077**（`BacktestResultGateOrderSchemaDDL`）：`gate_order_version VARCHAR(64) NOT NULL DEFAULT ''` + `gate_order_hash VARCHAR(64) NOT NULL DEFAULT ''`，CHECK「两列同空 或 版本非空且摘要长度 64」。只前滚，不改 063 的 CREATE TABLE（账本指纹）。默认空串只承接存量行与旁路 SQL：**写入口径拒绝空值、读面口径回落 `unrecorded`**，两条都不因 DEFAULT 放宽。
  - **写入门径强制表态**：`job.ResultFaceWriter` / `orchestrationworker.ResultFaceStore` 的 `SaveBacktestResult` 增加 `gateOrder persistence.GateOrderIdentity` 参数 —— 漏传即编译不过；三个调用点（同步车道 `SaveSyncResult`、worker 的 `ResultStoreSink.Save` 与 `recordFailure`）都传 `persistence.CurrentGateOrderIdentity()`（来源 `risk` 唯一来源）。
  - **重算入口 = 同 run_id 覆盖写**：`SaveBacktestResult` 在 INSERT 前读旧行的门序身份并调 `RequireComparable()`；不一致或存量未登记 ⇒ `SaveBacktestResult: 门序版本不可比，拒绝重算 run …`（`errors.Is(err, risk.ErrGateOrderIncomparable)` 成立），旧行逐字不变。**这是有意的取舍**：同一条 run 换口径重跑必须开新 run_id，不能覆盖 —— 否则新旧两份数字挤在同一个 id 上，「哪一版顺序算的」永久丢失。因此这条守卫在需要「同 id 换口径」的场景下**会**拒绝，那不是 bug（并发说明：写前读判定不加锁，拦的是跨版本覆盖，不是写写竞争）。
  - **读面三态**：`GetBacktestResult` / `ListBacktestResults` 读回两列并派生 `GateOrderStatus`（`registered` / `unrecorded`）；`jobMapFromResult` 原样透传、`job.mapToJobRecord` 缺键回落 `unrecorded`（**不回落 `risk.GateOrderVersion`**）；`backtest.Job` 出 `gate_order_version/hash/status` 三键。
  - **守卫翻转**：`TestClipProvenanceHasNoProductionWriter` 改为 `TestClipProvenanceRequireComparableIsWiredToRecomputeEntry` —— 生产代码必须出现 `RequireComparable` 调用点，且 `pkg/storage/backtest_results.go` 必须在其中；扫描自证（`scan.RequireScanned`，本次实测 419 个生产 `.go`）保留，因为反向要求下「扫到 0 个文件」同样会假绿。
  - **判据与真库口径**：真库腿跑在**专用库** `tellurion_gate_order_test`（宿主 PG 16.15 `127.0.0.1:5432`，一次性建库 + 迁移），不碰 `tellurion-next` 活栈（`127.0.0.1:15432`）。
  - **破坏验证（三条真做真还原，还原后四包全绿）**：① 写入口放宽成「空即放行」⇒ `TestSaveBacktestResultRequiresGateOrder` 红；② 摘掉 `requireRecomputable` 调用 ⇒ `TestSaveBacktestResultRejectsIncomparableRecompute` 两条子用例红（`An error is expected but got nil`）；③ 存量行回落成当前版本（storage 读面与 `mapToJobRecord` 各改一次）⇒ `TestBacktestResultLegacyRowIsUnrecorded` 与 `TestGateOrderPersistence_LegacyRowIsUnrecorded` / `_TaskFaceIsUnrecorded` 红。证据：`reports/v2/E-V42-6/mutation.log`（设计 §3 的 `E-V42-6` = 门序身份接线自证；`E-V42-5` 是生产端清单，不属本条）。
  - **未做/边界**：`NewClipProvenance` 仍无生产调用点（它需要边界 + 规则版本，结果面写入点拿不到）；本单只让**可比性**判定进生产，不伪造 provenance 构造。`quant.run_provenance` 十四个列一字未动。

### CORE-V2-W5-V42-TURNOVER-LEDGER · 换手预算的日度记账面（源 + 存储 + 读面 + 判据）[P0] ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：2026-12-01 上级裁决「`TurnoverBudget` 生产里从未 `Reset` 也从未 `Consume`，换手门在真实下单一律『未初始化』而拒——它不是没接线，是没有记账源」· 关联：`CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` ② 的换手一行（本单补的正是它的「触发源」，但**不接线**）

- **① 目标**：给换手预算一个**日度记账面**：按交易日开账、成交后记账、跨日重置、重启后从存储恢复当日已用额度；只交「源 + 存储 + 读面 + 判据」，不接订单链。
- **② 上下文（施工前实测）**：`risk.TurnoverBudget` 的 `Reset`/`Consume`/`ClipToBudget` 全仓无生产调用点，换手门对真实下单必然以「未初始化」拒绝；core 的 `public.trading_calendar` 已随 SVC-CORE-DATA-RETIRE 退役（owner = 数据服务），core 侧既有日历取数口是 `marketdata.Provider.GetTradingDays`（装配点 `cmd/analysis/setup.go`）；没有账户级日度换手表。
- **③ 要求（已按此施工）**：① 按交易日开账，交易日必须由**日历**裁决（不是自然日）；② 成交后记账，粒度 = 成交（不是订单意图），重复上报不重复计；③ 重启后当日已用额度必须从存储读回，**不得归零**；④ 读不到账必须拒绝，且与「用了 0」区分；⑤ 三条判据必须能红（归零 / 跨日不重置 / 读不到当 0）。
- **④ 约束与非目标**：**不碰 `pkg/risk/order_chain.go`，也不改 `pkg/risk` 任何文件**（四路并行改动正在那片）；不做闸门裁决（账本只记事实）；不建第二份交易日历；不引入在途委托额度预留。
- **⑤ 验收（可机械执行）**：`TEST_DATABASE_DSN=… go test ./pkg/storage -run TestTurnover -count=1`、`go test ./pkg/turnover -count=1`；把「重启后已用归零」「跨日按累计」「读不到当 0 用」任一放回去 ⇒ 对应用例红（破坏验证见施工记录）。
- **⑥ 边界**：记账源不裁决「超限即拒」—— 成交已发生，超限照记并由读面如实给出，闸门在下单前拒绝下一笔；恢复口径是**已成交**，重启时未成交委托不占额度（要预留需引入委托生命周期，另立单）；接线另立 `CORE-V2-W5-V42-TURNOVER-WIRING`。
- **施工记录（2026-12-01）**：
  - **交易日历（已有，不新建）**：`pkg/turnover.TradingCalendar` 是窄接口（只含 `GetTradingDays(ctx,start,end)`），`marketdata.Provider` / `DataAdapter` 结构化满足，装配层零改动即可注入。**日历不含当日 ⇒ 拒开账**：取数口只返回窗口内存在的交易日，「当日休市」与「日历未同步到当日」在它上面无法区分，两者都拒绝（后者若放行会开出一份本不该存在的额度）；日历取数失败同样拒不。
  - **记账粒度 = 成交**：`quant.turnover_budget_fills` 只增（触发器拒 UPDATE/DELETE），`fill_ref` 是幂等键（回执/重试只计一次），外键指回日账（没开账记不进去）。
  - **重启恢复**：已用额度 = `SUM(notional)` 现算，不维护可被覆盖的 used 列；日账行 `(account_id, trade_date)` 冻结当日 `equity` 与 `daily_fraction`，同日重开只在两者完全一致时幂等，否则 `ErrDayAlreadyOpened` —— 允许改写等于允许「重启时用新权益把额度变大」。
  - **读不到 = 拒绝**：未开账 `ErrDayNotOpened`、查询失败单独包装；理由与 `TurnoverBudget`「未初始化 ⇒ 拒绝、无预算 ≠ 无约束」同源，也与「读不到 ≠ 没有」一致。
  - **判据与真库口径**：真库腿跑在专用库 `tellurion_turnover_test`（宿主 PG 16.15 `127.0.0.1:5432`，一次性建库 + 全量迁移），不碰 `tellurion-next` 活栈（`127.0.0.1:15432`）与 `:55432`。
  - **破坏验证（独立 worktree，四条改坏全红、逐字节还原后复绿）**：① `LoadDay` 把已用归零 ⇒ `TestTurnoverLedgerRestartRestoresUsed` 红（42500 vs 0）；② 求和跨日累计 ⇒ `TestTurnoverLedgerCrossDayResetsByTradingCalendar` 红（0 vs 50000）；③ `ErrNoRows` 回落成零值 + nil ⇒ `TestTurnoverLedgerUnopenedDayIsRefused` 红；④ 摘掉日历裁决 ⇒ 跨日用例的「非交易日拒开账」腿红。证据：`reports/v2/E-V35-4/mutation.log`。
  - **未做/边界**：换手门仍未 `Reset`/`Consume`（接线另立）；在途委托不预留额度；账本不裁决超限。

### CORE-V2-W5-V42-TURNOVER-RESTORE · 换手门接线的前置能力：预算侧回填 + 惰性开账 [P0] ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：2026-12-01 上级「换手门接线的前置能力，落点只在 `pkg/risk` + `pkg/turnover`，不要动 `order_chain.go` 的适用集」· 关联：`CORE-V2-W5-V42-TURNOVER-LEDGER`（账本已给读面，但没人把读面回填进预算、也没人给手工单开当日账）、`CORE-V2-W5-V42-TURNOVER-WIRING`（接线由另一路负责）

- **① 目标**：补两件接线缺的入口 —— ① `risk.TurnoverBudget` 的「按账本回填已用」（重启不归零）；② 手工单路径的「按权益 + 交易日历惰性开账」（当日没开账就先开）。
- **② 上下文（施工前实测）**：`TurnoverBudget` 只有 `Reset`（把 `used` 清 0）与 `Consume`，没有任何入口能把库里当日的 `SUM(notional)` 读回预算；`turnover.Source` 只有 `Open`（要求调用方先判「今天开过没有」），而手工单没有那个调用方 —— 于是当日永不开账、闸门只能一直以「未初始化」拒单。
- **③ 要求（已按此施工）**：① `Restore` 回填已用；② `EnsureOpen` 惰性开账；③ 未开账/读不到 ⇒ 拒（无预算 ≠ 无约束）；④ 同日重开只在权益与日比例**完全一致**时幂等，否则拒；⑤ 内存已用与库内 `SUM(notional)` 不一致必须能红（真库判据）。
- **④ 约束与非目标**：**`pkg/risk/order_chain.go` 一字不动**（适用集与接线归 `CORE-V2-W5-V42-TURNOVER-WIRING`）；不新建交易日历（仍用 `marketdata.Provider.GetTradingDays`）；不做闸门裁决；不给在途委托预留额度。
- **⑤ 验收（可机械执行）**：`go test ./pkg/risk ./pkg/turnover -count=1`；`TEST_DATABASE_DSN=… go test ./pkg/storage -run TestTurnover -count=1`。把「回填归零」「异权益回填放行」「读账失败即开账」「摘掉日历裁决」「drift 不报」任一放回去 ⇒ 对应用例红（破坏验证见 `reports/v2/E-V35-4/mutation-restore.log`）。
- **⑥ 边界**：`Restore` 不替调用方决定「超限要不要拒」——超限回填照收（与账本「超限照记」同口径），由 `Consume` 在下单前拒下一笔；`Reconcile` 只报告不一致，**不改写**任何一侧（改哪侧要人裁决）。
- **施工记录（2026-12-01）**：
  - **回填（`risk.TurnoverBudget.Restore`）**：入参是与 `turnover.DayState` 同口径的 `risk.LedgerDay`（`pkg/risk` 不 import `pkg/turnover`，由装配层搬字段，两侧错误哨兵因此不被打通）。四条纪律：未初始化时直接建立当日预算；同日且权益**逐位一致**才幂等，否则 `ErrTurnoverBudgetMismatch`；更早的交易日拒绝（额度不得倒回用掉的那天）；日比例与预算自身口径不一致同样拒绝（配置漂移与换权益一样会放大当日额度）。
  - **核对（`risk.TurnoverBudget.Reconcile`）**：日/权益/比例/已用四项对照，已用差超过 1e-6 即 `ErrTurnoverBudgetDrift`（容差只吸收求和顺序尾差，一分钱也算不一致）；核对不改写任何一侧。
  - **惰性开账（`turnover.Source.EnsureOpen`）**：先过日历（与 `Open` 同一条路，取数失败与「日历不含当日」都拒且不落库）→ 读账：已开账则核对权益/口径后原样读回（不重开，否则把已用清零）、`ErrDayNotOpened` 才落一次开账、读账的**其他**失败直接拒（不得当成「没开账」去开一份新额度）。
  - **真库判据**：`pkg/storage` 三条 —— 回填后 `Used == SUM(notional)` 且 `Reconcile` 通过；内存多记（`Consume` 了没落库的成交）与库内多记（裸 SQL 记了成交、预算没记）各一条 drift 红；重启拿 120 万新权益建当日预算再回填 ⇒ `ErrTurnoverBudgetMismatch`（额度不被放大到 18 万）。真库口径同 E-V35-4：专用库 `tellurion_turnover_test`（宿主 PG `127.0.0.1:5432`），不碰 `:15432` / `:55432`。
  - **破坏验证（独立 worktree，五条改坏全红、逐字节还原后复绿）**：① `Restore` 把已用写 0 ⇒ 真库回填用例红（42500 vs 0）；② 同日不再核对权益 ⇒ 新权益回填用例红（期望 error 得到 nil）；③ `EnsureOpen` 读账失败即开账 ⇒ `TestEnsureOpenFailsClosedOnLoadError` 红；④ 摘掉 `EnsureOpen` 的日历裁决 ⇒ 休市拒开账与日历故障两条红；⑤ `Reconcile` 容差放到无穷 ⇒ 真库「库内多记」用例红。证据：`reports/v2/E-V35-4/mutation-restore.log`。
  - **未做/边界（如实登记）**：本单**不接线** —— 换手门仍未 `Reset`/`Consume`，手工单仍未适用该门；`EnsureOpen` 的权益来源（组合状态机）与日比例来源（策略参数）由接线单装配。

### CORE-V2-W5-V42-TURNOVER-FILL-WIRING · 换手记账的成交侧接线（`RecordFill` 落到真实成交）[P0] ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：2026-12-01 上级「换手门已接上持久化账本（`pkg/risk/turnover_budget.go` + `pkg/turnover/ledger.go`），但 `RecordFill` 没有任何生产调用点，所以 `Used` 恒 0 —— 库里没有成交记录是真的，但不等于换手机制生效。请在真实成交发生的位置接上 `RecordFill`，回测/研究路径优先；实盘侧缺少成交回报流是已知阻塞，不要为它编造数据源或拿合成成交凑数」· 关联：`CORE-V2-W5-V42-TURNOVER-LEDGER`（账本）、`CORE-V2-W5-V42-TURNOVER-RESTORE`（读面）、`CORE-V2-W5-LIVE-FILL-FEED`（实盘侧仍阻塞）

- **① 目标**：把回测/研究路径的**已落账成交**记进换手日账，让「当日已用」= `SUM(fills.notional)` 从真实成交累计而来，而不是恒 0 让门稳定 pass。
- **② 上下文（施工前实测）**：`turnover.Source.RecordFill` / `risk.TurnoverBudget.Consume` 全仓零生产调用点；回测的成交落账点只有 `tracker.ExecuteTrade` / `tracker.ApplyTrade`（开仓、平仓、止损、exec-algo 子单、摘牌强平、尾部强平共 8 处调用最后都汇到这两个）；实盘链没有成交回报流（见 `CORE-V2-W5-LIVE-FILL-FEED`）。
- **③ 要求（已按此施工）**：① 记账粒度 = **已落账成交**（数量 × 成交价），不是订单意图；② 账户作用域 `backtest:<runID>`，**不写实盘账户**；③ 每个交易日开头按「上一交易日收盘权益（首日 = `initial_capital`）」开当日账，日历 = 本 run 从 provider 取到的交易日集合（不新造日历）；④ 开账失败 / 记账失败 ⇒ **run 失败**，不许吞成「少记一笔」；⑤ 未接线 ⇒ 一行不写，行为与接线前一致。
- **④ 约束与非目标**：**不碰 `pkg/risk` 与实盘链**（`order_chain.go` 的适用集与 `handlers_execution*.go` 归 `CORE-V2-W5-V42-TURNOVER-WIRING`）；**不造成交回报流、不拿 Mock/合成成交凑数**；不改账本契约（未开账拒记、`fill_ref` 幂等、`Used = SUM(notional)` 现算）。
- **⑤ 验收（可机械执行）**：`go test ./pkg/backtest -run 'TestSetTurnoverRecorder|TestTurnoverRecorder' -count=1`；`TEST_DATABASE_DSN=… go test ./pkg/backtest -run TestTurnoverRecorderPersistsFillsToLedger -count=1`；`go test ./cmd/analysis/wiring -run TestAttachTurnoverRecorder -count=1`。把「落账后不记账」「日账不开就记」「记账失败不失败 run」「写实盘账户」「未接线仍写账」任一放回去 ⇒ 对应用例红（破坏验证见施工记录）。
- **⑥ 边界**：研究成交进的是**该 run 自己的**日账（`backtest:<runID>`），与手工单闸门读的实盘 `risk.turnover.account_id` 是两把键 —— 研究成交**不得**让实盘闸门按回测算账。因此本单**不关闭** `CORE-V2-W5-LIVE-FILL-FEED`：实盘侧成交量今天仍不可得，那道门在实盘链上仍不可判。
- **施工记录（2026-12-01）**：
  - **记账落点**（`pkg/backtest/tracker/tracker.go`）：`Tracker` 新增只读 `FillObserver`，在 `ExecuteTrade` / `ApplyTrade` 把成交 append 进 `t.trades` **之后**回调（`Side` 在落账前按「开多=buy / 开空=sell / 平多=sell / 平空=buy」定好，因为 Close 分支会把仓位删掉）。挂在两个落账点而不是 8 个调用点：写在调用点迟早漏一条，且观察事实与结果里的 `trades` 同源。
  - **接线与开账**（`pkg/backtest/turnover_recorder.go`，新增）：`Engine.SetTurnoverRecorder(ledger, cfg)` 装配期一次性接线（ledger 为 nil / 日比例不在 (0,1] / 空 `OpenedBy` 一律拒）；`runContext` 按 run 构造 `turnover.Source`（日历 = `runTradingCalendar`，只回答本 run 的交易日），账户 `backtest:<runID>`；日循环在 `advanceCooldown` 之后 `EnsureOpen`（权益 = 上一交易日 `RecordDailyValue` 的 `TotalValue`，首日 = `initial_capital`），成交按 `account#%06d` 递增序号做幂等键；日循环收口与尾部强平之后各检查一次 `turnoverFailure()`，失败即 run 失败。
  - **装配（两处）**（`cmd/analysis/wiring/turnover_recorder.go`，新增）：`AttachTurnoverRecorder` 读部署事实 `risk.turnover.daily_fraction`（账本契约要求 (0,1]）；**未配置 ⇒ Warn「换手记账不接线」且不注入**（没有当日额度口径就不开日账，不拿猜出来的比例开账；未配置 ≠ 无约束），配置非法 ⇒ 装配期失败；主引擎（`wiring/modules_analysis.go`）与 walk-forward 窗口引擎工厂（`cmd/analysis/main.go` 的 `newEngine`）都注入。**刻意不读** `risk.turnover.account_id`：研究成交不能写实盘账户。
  - **判据（内存替身 + 真库）**：`pkg/backtest` 五条 —— 每笔成交都记且逐日 `SUM(notional)` = Σ(数量×成交价)、账户全为 `backtest:<runID>`、三日日账齐、未接线零写入、开账/记账失败各自让 run 失败、同 run 身份换权益重开被拒；真库腿 `TestTurnoverRecorderPersistsFillsToLedger`（专用库 `tellurion_turnover_test`，与 E-V35-4 同口径，不碰活栈）另验 `quant.turnover_budget_days` 每交易日一行、`quant.turnover_budget_fills` 笔数与名义额与 `resp.Trades` 一致、读面 `LoadDay` 逐日 `Used` = 当日成交名义额、`filled_at` 非 NULL。装配层 `cmd/analysis/wiring` 四条钉「未配置不接线 / 非法比例拒启动 / 合法才接线 / 缺端口拒装配」。
  - **破坏验证（独立 worktree `../wt-turnover-mut` @ 本单提交，逐刀实跑，2026-12-01）**：
    ① 删掉 `ApplyTrade` 落账后的 `notifyFill` ⇒ `TestTurnoverRecorderRecordsEveryBookedFill` 红（实记 1 笔，应为 2 笔 —— 生产开仓路径漏记被抓出）；
    ② 删掉日循环的 `openTurnoverDay` ⇒ 同用例红（`turnover: 当日换手账未开 —— 读不到账不等于额度为 0`，run 失败而非静默少记）；
    ③ `turnoverFailure()` 改成恒返回 nil（吞掉记账失败）⇒ `TestTurnoverRecorderRecordFailureFailsRun` 红（期望报错却拿到 nil）；
    ④ 账户作用域 `backtest:<runID>` 改成 `live:default` ⇒ 同用例红（run 账户下找不到日账 —— 研究成交混实盘账户被抓出）；
    ⑤ 删掉 `cmd/analysis/main.go`（walk-forward 窗口工厂）的 `AttachTurnoverRecorder` ⇒ `TestAttachTurnoverRecorderWiringSites` 红（白名单陈旧，窗口 run 的账会静默为空）；
    ⑥ 删掉 `modules_analysis.go`（主引擎）的同调用 ⇒ 同上红。
    六刀全部「改坏真红 → 逐字节还原 → 复绿」，还原后 mutation worktree `git status` 干净。
  - **接线护栏**（`internal/repoguard/turnover_fill_wiring_test.go`，新增）：用 `wiring_sites` 的 AST 口径钉死「`SetTurnoverRecorder` 只在装配层被调用一次」与「`AttachTurnoverRecorder` 在主引擎、窗口工厂各恰好一次」—— 本单的原始缺陷就是「能力齐了但没有生产调用点」，这条护栏让同样的漏接在 CI 上直接红。
  - **未关闭的缺口（如实登记）**：① 实盘侧仍无成交回报流，手工单闸门的 `Used` 仍恒 0（`CORE-V2-W5-LIVE-FILL-FEED`，不得以本单关闭）；② 研究侧的日比例暂时只有一个部署键（`risk.turnover.daily_fraction`），尚未按 run 的策略 `parameter_bounds.daily_turnover_cap` 取 —— 等换手门接进策略 run 路径（`CORE-V2-W5-V42-TURNOVER-WIRING`）时一并收口；③ 回测每交易日都会开一行日账，长区间研究会在 `quant.turnover_budget_days` 留下按 run 作用域的可审计行（opt-in，未配置不写）。

### CORE-STORAGE-DB-TEST-CONN-BUDGET · storage 真库套件连接预算（一条命令跑完全量） [P1] ✅ 2026-12-01

> 档 4（测试）· 来源：2026-12-01 上级「77 个 DB 用例并行各开一个池，撞上 `max_connections=100`，于是全量真库腿在干净 HEAD 上也跑不完……修到一条命令能跑完，但不许靠跳过用例换绿」· 关联：`CORE-V2-W5-V42-TURNOVER-RESTORE`（上一单把这个环境红如实登记为「与本单无关」）

- **① 目标**：`TEST_DATABASE_DSN=… go test ./pkg/storage -count=1` 一条命令能跑完整个真库套件。
- **② 上下文（施工前实测）**：HEAD 干净 worktree 上同一命令 7.8s 内 14 条用例红在 `SQLSTATE 53300（sorry, too many clients already）`，连 `pool.Ping` 都失败；同批采样 `pg_stat_activity` 峰值 **99/100**（分布：0 → 34 → 40 → … → 88×34 → 99），跑完立刻回落到 **0** ⇒ **不是泄漏，是瞬时并发开池**。根因两条相乘：① 生产入口给每个池 `MinConns=5`，而 `pgxpool` 在**构造时**同步建满 MinConns（77 个用例 = 385 条瞬时需求）；② 33 条用例带 `t.Parallel()`，默认并发 = `GOMAXPROCS`（本机 16），16 个池同时构造即 80 条起。
- **③ 要求（已按此施工）**：有界池 + 受控并发；**不改断言、不改跳过语义、不把 DB 用例改成无库也能过**。
- **④ 约束与非目标**：不动生产池参数（`PostgresMaxConns=20` / `PostgresMinConns=5` 原样）；不动 `NewPostgresStore` 的迁移语义；不给生产入口加「测试开关」；宿主 `max_connections` 与 CI 的建库/迁移不在本单。
- **⑤ 验收（可机械执行）**：带 DSN 一条命令 `ok`（4.975s，峰值 2）；`SKIP_DB_TESTS=1` 仍 `ok`（跳过语义未改）；无 DSN 仍按原口径红（`cooldown_test.go` 的「缺 DSN 默认红、显式 SKIP 才跳」未被削弱）；`go test ./internal/repoguard -run "TestMigratingStoreConstructor|TestNoMigrateConstructor|TestNonMigratingEntryBody"` 仍绿。
- **⑥ 边界**：只管**测试进程内**的连接预算；不承诺 CI 的库准备（`tools/ci/applymigrations`）之外的 schema 状态。
- **施工记录（2026-12-01）**：
  - `pkg/storage/postgres.go`：池构造抽成 `connectPostgresStoreWithLimits(ctx, dsn, maxConns, minConns)`，生产入口 `connectPostgresStore` 传常量 —— **行为零变化**，只是把「上限」变成可参数化的一处。
  - 新增 `pkg/storage/testdb_pool_test.go`：`openStorageTestStore(t, ctx, dsn)` = 有界池（`MaxConns=4`、`MinConns=0`，构造时不开连接）+ 槽位信号量（同时最多 8 个测试池，`t.Cleanup` 归还；峰值上界 8×4=32）。测试内自己 `store.Close()` 的重启用例照常工作（`pgxpool.Pool.Close` 幂等）。
  - 12 个 `new*TestStore` helper 统一改走该入口；`TestNewPostgresStoreConnected_Connects` **刻意**直连生产的不迁移入口 —— DATA-09 护栏要求「默认构建的测试确实在用这个入口」，否则「生产侧零调用方」那条绿不可信。
  - **数字**：改前 峰值 99/100、14 条用例红、7.8s、尾连接 0；改后 峰值 2、0 红、4.975s（另两条同口径复跑 5.303s / 5.677s）、尾连接 0。
  - **环境前置（如实登记）**：测试库需先 `TEST_DATABASE_DSN=… go run ./tools/ci/applymigrations` 迁到最新；否则会看到 `quant.risk_cooldown_state` 不存在、`factor_registrations.run_spec_hash` 缺失这类 **schema 漂移**红（与本单无关，CI 的 Test job 本就执行该步）。

### CORE-MARKET-SCHEMA-QUALIFY · 只读行情表必须带 `market.` 限定：裸名静默读空表 [P0] ✅ 2026-12-08

> 档 1（正确性）· 来源：2026-12-08 真栈验收（`tellurion-docs:docs/reviews/2026-12-08/v3-0-closure.md` §9）实测到「`public.ohlcv_daily_qfq` 0 行 / `market.ohlcv_daily_qfq` 9,781 行」而 core 读的是裸名

- **① 目标**：`pkg/marketdata.Router` 与 `cmd/dualrun` 的只读行情 SQL 显式限定 `market.`，让「读不到 bar」只可能因为真的没数据，不再因为读错 schema。
- **② 上下文（施工前实测）**：本仓不设 `search_path`（`pkg/storage/fundamentals.go` 的注释早就点明裸名会落到 `public`），但 `pkg/marketdata/router.go` 的 `tableDaily`/`tableMinute` 仍是裸名、`cmd/dualrun/main.go` 的 `FROM ohlcv_daily_qfq` 同样裸名；部署库与隔离栈里 `public.ohlcv_daily_qfq` 都是 **0 行**（D4 物理搬迁留下的空壳），`market.*` 才有真数据。裸名**不报错**，只返回空集：`cmd/paperday` 会把每个持仓都记成 `data_gap_days`，看起来像「行情没到」。
- **③ 要求（已按此施工）**：`tableDaily = "market.ohlcv_daily_qfq"`、`tableMinute = "market.ohlcv_minute"`；`dualrun` 的 `FROM market.ohlcv_daily_qfq`；测试夹具（`pkg/testenv/testdata/market_fixtures.sql`）把四张镜像表建在 `market` schema（与生产同一条 SQL，杜绝「应用读 market、夹具写 public」的假绿）；四处真库用例的裸名 SQL 同步改限定名。
- **④ 约束与非目标**：不改 `search_path`（**不**给 DSN 加 `options`，那会让「表在哪」重新变成隐式）；`stock_fundamentals` **保持不带 schema**（它是 core 自己的 `public` 表，不归数据仓）；不动任何写入路径；新增第五张直读表仍需新裁决（QT-82）。
- **⑤ 验收（可机械执行）**：`TEST_DATABASE_DSN=… go test -tags=integration ./pkg/marketdata/ ./cmd/paperday/ -count=1` 全绿；`go test -tags=integration ./pkg/backtest/ -run 'TestEngine_IntradayAwareStrategy_Backtest' -count=1` PASS（非 SKIP）；`go test ./pkg/expression/ ./pkg/storage/ ./internal/repoguard/ -count=1`（带 DSN）全绿。破坏验证（**独立 worktree**，改坏→贴红→逐字节还原）：把两个表名常量退回裸名，`pkg/marketdata` 真库腿三条红（`TestRouterSameRouteThreeFrequencies` / `TestRouterRegressionDailyUnchanged` / `TestRouterDailyPathNotSpanCapped`），还原后复绿。
- **⑥ 边界与残留（如实）**：真栈 A/B 只做了「修复后」一侧——`run-day 2026-10-15`（该日 `bare(public)=0`、`market.=2`）返回 `data_gap_days=0`；「修复前」一侧是同一 DSN 上 `select count(*) from ohlcv_daily_qfq …` 的 0 行与 worktree 破坏腿，不是再跑一次旧二进制。**追加（同一单的第二笔，CI 首轮红后补）**：① `pkg/expression` 的四张依赖表常量也一并改限定（`market.` 三张 + `stock_fundamentals` 留裸名），`TableHasRows` 增加 `schema.table` 支持（两段各自 `pgx.Identifier` 消毒，多段退回整体消毒）——不补这一笔，`TestFieldAvailabilityMatchesRealDatabase` 会因「夹具搬到 market、探测仍裸名」而红，那是**真信号**：生产里可用性探测同样读的是 public 空壳。② `tools/ci/seed_alignment_fixture.sql` 的建表/插入改到 `market`，否则 Dual-run 门禁读 `market.ohlcv_daily_qfq` 会 `relation does not exist`（CI 首轮实测）。③ 这两处都不是新发现，是同一缺陷的另两个入口——**修的时候按「所有读点」一次扫干净，别只修报错的那一处**。④ CI 第二轮又红在第三个入口：`nt-sidecar/tools/export_bars.py` 的 `QUERY` 也读裸名（Dual-run 的 `Export fixture catalog` 步），同批改成 `FROM market.ohlcv_daily_qfq`；这三次红说明「按入口逐个修」必然漏，最终按 `grep -rn 'ohlcv_daily_qfq'` 把读点全扫了一遍。

### CORE-V2-V08-P4-PACK-PROVENANCE · regime→参数包路由的**来源面**（ADR-046 §12.1） [P0] ✅ 2026-12-01

> 档 5（v2 门禁）· 设计 `I-V08.P4` / 验收 `E-V08-3` · 来源：2026-12-01 上级「I-V08.P4 的 regime→参数包路由必须做到 `pack_version`/`pack_source`/`fallback_reason` 进响应与 provenance；只换权重数字而不写来源，判据必须红」

- **① 目标**：把「这套参数包是哪来的、是判出来的还是兜的」变成**必填、可机械判红**的三项，堵住「抄一份权重改两个数、报告里只剩 params」这条路。
- **② 上下文（施工前实测）**：纯映射腿**已落地** —— `afdd847` 新增 `pkg/risk/regime_routing.go`（`Route`/`RegimeRoutingTable`/`RouteDecision`，`TestRegimeRouting` 8 子用例全绿），`16f7cbf` 把「路由失败默认防守包」改成显式 `on_unknown`（不内置默认包）。缺的是**来源面**：三项只是 `RouteDecision` 上分散的三个字段，没有任何判据要求它们与参数同进同出 —— `Pack.Params` 可以被单独抄走改数，来源留在原地说不上话。
- **③ 要求（已按此施工）**：三项进响应与 provenance；**只换权重不写来源必红**；不可判不许折成默认包（沿用 `on_unknown` 显式兜底 + 标注）；**不许临时造入口**（无生产者就不加永远 `not_evaluated` 的门）。
- **④ 约束与非目标**：不动 `pkg/risk/regime_routing.go`（映射腿语义不变）；不动 `policy.go`/`manager.go`/`order_chain.go`（接线留后续单）；不新造 regime 生产者；回测窗口 / as-of / 状态陈旧归检测侧 `RegimeProvenance`，路由层不重复判。
- **⑤ 验收（可机械执行）**：`go test ./pkg/risk -run "TestRegimeRouting|TestRegimePackProvenance" -count=1 -v`；四条破坏验证（不校验来源 / 不比对摘要 / 兜底不要求原因 / 跳过校验）见 `reports/v2/E-V08-3/mutation.log`；`go test ./... -count=1` 全绿。
- **⑥ 边界**：`RoutedParameters` 只是响应载体，**今日无生产接线**（`Route` 无调用方）；能力可用但未接入，重开条件见施工记录。
- **施工记录（2026-12-01）**：
  - `pkg/risk/regime_pack_provenance.go`（新增）：`PackProvenance{PackVersion,PackSource,FallbackReason,ParamsDigest}` + `Validate`（版本必填；来源只接受 `routing:regime`/`fallback:on_unknown`；兜底必写原因、判定必须为空；缺摘要即拒）；`RoutedParameters{Provenance,Params}` + `Validate`（先校来源 → 再校参数非空 → 最后比对摘要）；`RouteDecision.Provenance()` / `.Routed()`。
  - `ParamsDigest` 用稳定序 + `strconv.FormatFloat(v,'g',-1,64)` 计算，机器间可复算：**权重改一个数、来源仍挂旧包** ⇒ `ErrPackProvenanceMismatch`；**参数照用、来源空着** ⇒ `ErrPackProvenanceIncomplete`。
  - 判据 `TestRegimePackProvenance` 八条子用例（判定/兜底/只换权重不写来源/改权重挂旧来源/错配五例/空参数/零值结论/快照隔离）。
  - 破坏验证：独立 worktree `%TEMP%\tellurion-regime-wt` @ `d835d11`，四刀全红、逐字节还原（sha256 `e631b74f…` / git `76666da…`）后 `go test ./pkg/risk` 复绿。
  - **未接线（如实登记，不造入口）**：今日 `pkg/risk` 没有 `Route` 的生产调用方，因此**没有**在 `order_chain` 加永远 `not_evaluated` 的 regime 门。**重开条件** = 有人把 `RegimeRoutingTable` 装配进策略选择（`Policy`/`manager`）并把 `RoutedParameters` 写进 run provenance；入口即 `RouteDecision.Routed()`。



### CORE-E2E-STACK-PRECONDITIONS · e2e 两条环境红的判定、订正与「未验证」口径 [P2] ✅ 2026-12-01

> 来源：2026-12-01 上级「要判定不要变绿」+ 同日收紧「别留一个看起来绿了但什么都没证明的用例」· 对象：`e2e/tests/integration_test.go`

- **① 判定（首因）**：两条红都是**测试侧契约漂移**，不是服务端缺陷：
  - OHLCV：参数实际是 `start_date` / `end_date`（[handlers_proxy.go:130](file:///c:/Users/ruoxi/Workspace/tellurion/cmd/analysis/handlers_proxy.go#L130)），响应是 `{"ohlcv":[...]}`；用例写 `start`/`end` 且按裸数组解析 ⇒ 恒 400，形状错误被 400 掩盖。
  - 订单：`handlers_execution.go:212` 明写「裁决拒绝 = 422 + `code=risk_rejected`」，用例只认 `{201,400}`。
- **② 订正（两条用例各自只证一件事）**：
  - `TestExecutionService_OrderPersistence`：**必须** 201，并 `GET /api/execution/orders/{id}` 回查同一 `order_id`/标的（落库往返），不再拿 422 当通过。
  - `TestExecutionService_RiskRejectedOrder`（新增）：无近期日线的标的 ⇒ 422 + `risk_rejected` + 无 `order_id`，专门证明风控拒绝路径。
  - 参考价前置由用例自备：风控取的是**近 5 个自然日**的最后一根日线（[http_provider.go:125](file:///c:/Users/ruoxi/Workspace/tellurion/pkg/marketdata/http_provider.go#L125)），`seedReferencePrice` 在 `market.ohlcv_daily_qfq` 按当日补一根（只补不改）。
- **③ 环境事实（本机实测）**：`:8085`/`:8081` 的活栈属于 **`tellurion-next` compose 项目**，其库是 `tellurion-next-pg-1`（`127.0.0.1:15432`）；`tellurion-realauth`（`:55432`）与宿主 `:5432` 的库**都不是它**。证据：往 realauth 库写入 2024-01-15 的 close=777.77 后，`:8081` 仍返回 6.51。⇒ 播种必须落在**这套栈自己的库**，否则「库里明明有、行情面看不见」，会浪费半天。
  - 因此用例读 `E2E_DATABASE_DSN`（回退 `TEST_DATABASE_DSN`）。本机复现：
    `E2E_DATABASE_DSN='postgres://postgres:postgres@127.0.0.1:15432/tellurion?sslmode=disable' go test ./e2e/tests -run 'TestExecutionService_' -v`
- **④ 未验证口径（不许装绿）**：
  - 没有 DSN / 连不上库 / 种子写不进 ⇒ `t.Skip` 且文案以「**未验证**：…这条用例本次没有证明订单持久化」开头，台账这一条即为其登记处。
  - 无活栈：`TestMain` 打印「**本套件未验证任何东西**（0 条用例执行）」并 exit 0；要求「缺栈即失败」用 `E2E_REQUIRE_STACK=1`（发布前检查/要求栈的 CI 用它）。
  - **结论**：没有活栈时这套 e2e **不构成任何证据**，只是一条被显式记录的未验证。
- **⑤ 判红条件**：无栈 ⇒ 显式未验证；有栈但某标的近 5 日无日线 ⇒ 参考价缺失（422）；`E2E_DATABASE_DSN` 缺失 ⇒ 持久化用例未验证；有栈有库 ⇒ 201 且可回查。
- **⑥ 边界**：只动 e2e 断言与种子；`pkg/backtest`/`pkg/router` 未碰；数据同步归 `tellurion-data`。
- **施工记录（2026-12-01）**：`✅ 订单已落库并可回查：id=core-377dec85… status=pending`；`✅ 风控拒绝路径符合契约（422 risk_rejected）`；破坏验证（把回查断言改成 `core-deadbeef`）⇒ `--- FAIL: TestExecutionService_OrderPersistence`，还原后绿。

### CORE-V2-W5-V30-P6-PIT-AUDIT-PROD-WIRING · 沙箱越权审计的生产落地注入 [P1] ✅ 2026-12-01

> 来源：2026-12-01 上级裁决「先查清 `WASMSandbox` / `sandbox.Frame` 有没有生产构造点：有就在那注入 `PGAuditSink` 并用真库判据证明；没有就登记事实与重开条件，不造假入口」· 前置：`CORE-V2-W5-V30-P5P6`（沙箱 PIT 与审计落库已落）、`pkg/sandbox/wasm` 已接 `sandbox.Frame`

- **① 目标**：让生产路径上的 PIT 越权拒绝真的写进 `sandbox.pit_audit_log`，而不是停在默认 `UnavailableAuditSink`（拒绝发生、库里无痕）。
- **② 上下文（已查清，事实）**：`wasm.NewSandbox` 的**唯一生产构造点**是 `pkg/backtest/wasm_signal_provider.go:140`（`BeginRun` 内），上游 `pkg/backtest/run_context.go:645` 只传 `artifact / shardCfg / logger`；`pkg/backtest` 不持有 DB，`cmd/analysis` 虽持有 `deps.Store`，但引擎构造面没有把 `sandbox.AuditSink` 传下来的通道。`git grep "PITAudit\|AuditSink" pkg/backtest cmd/analysis` 只命中 `cmd/analysis/route_capability.go` 的能力审计（另一套事）。结论：**构造点在，但审计落地在构造点及其上游都不可达** —— 现在硬接等于新造一个没人调用的注入面。
- **③ 要求（重开后）**：① 引擎构造链能拿到**已构造**的 `sandbox.AuditSink`（推荐外层传 `sandbox.NewPGAuditSink(pool)`，不让 `pkg/backtest` 直接依赖 pgxpool）；② 在 `wasm_signal_provider.go:140` 之后调用 `sb.SetPITAuditSink(sink)`；③ 判据必须是**真实宿主**（非桩 sink）越权后表中有行；④ 未注入时保持 `UnavailableAuditSink` 的失败语义，不静默降级。
- **④ 约束与非目标**：不为凑接线在 `pkg/backtest` 造 Option 占位或默认 sink；不改 `pkg/sandbox` 既有判据语义。重开后本单动手 `cmd/analysis` 装配（主引擎 + walk-forward 窗口引擎两处只注入 sink，不重排 BootOrder、不改其它 `Set*`）。
- **⑤ 验收（重开后）**：新增 `TestPITAuditProductionWiring`（`pkg/backtest`，真库）：宿主越权 ⇒ `sandbox.pit_audit_log` 有行且四要素齐全；`go test ./pkg/sandbox/...` 语义与用例不变。
- **⑥ 边界**：审计落地归 `pkg/sandbox`；引擎构造面归 `pkg/backtest`；池与装配归 `cmd/analysis`（迁移落定后再接）。
- **施工记录（2026-12-01）**：
  - **通道（`pkg/backtest`）**：`Engine.pitAuditSink`（`sandbox.AuditSink` 接口，装配期只读，已登记 `internal/repoguard` 的 Engine 字段冻结白名单）+ `SetPITAuditSink` / `PITAuditSink()`；`runContext.newSignalProvider` 读出后传给 `newWASMSignalProvider`，`BeginRun` 在 `sb.SetLogger` 之后调 `sb.SetPITAuditSink(...)`。`pkg/backtest` **不 import pgxpool**，只认接口。
  - **装配（`cmd/analysis`）**：`assembleKernel` 用 `store.DB()` 调 `sandbox.NewPGAuditSink` 构造一次；构造失败 **`return nil, err`（服务不启动）**，不静默退回 `UnavailableAuditSink`。同一实例经 `StrategyRuntimeDeps.PITAuditSink` 给主引擎、经 `AnalysisWiring.PITAuditSink` 给 walk-forward 的每窗口工厂 —— **两处都注入**（批量回测那条路不再是空的）。
  - **未注入可见性（不只加字段）**：`Engine.SetPITAuditSink` 对 nil / `UnavailableAuditSink` 打 Warn；provider 的 `BeginRun` 在无 sink 时给每次 run 留一条 Warn；`/readyz`、`/api/readyz` 的 `checks` 新增 `sandbox_pit_audit`（`ok` / `unavailable: <原因>`），判定回调没传也按不可用处理。审计缺失不把探针打成 503（库才是接流量的硬门槛），但**不会报 ok**。
  - **判据（真实宿主，非桩公开）**：`TestPITAuditProductionWiring`（`pkg/backtest`，真库）走 `Engine.SetPITAuditSink → newRunContext → newSignalProvider → BeginRun → 真实 on_bar 帧 → PITView().CloseAt(未来日)`，断言 `sandbox.pit_audit_log` 有 1 行且 caller/context_id/source/as_of + path + rejected_at 齐全；`TestPITAuditUnwiredStaysUnavailable`（无库可跑）证明未注入时越权仍拒绝、`Frame.Close` 报 `ErrAuditFailed`（不假装审计成功）；`cmd/analysis` 的 `TestPITAuditCheckExposesUnavailable` / `TestPITAuditAvailabilityReadsEngine` 钉三态（含"显式塞占位 sink 也不能报 ok"）。
  - **破坏验证（各自红 → 备份逐字节还原后绿，`wasm_signal_provider.go` 哈希 `1B2798A3…` 不变）**：① `BeginRun` 不调 `sb.SetPITAuditSink` ⇒ `TestPITAuditProductionWiring` 红（帧报"未注入审计落地"）；② `pitAuditCheck` 恒返回 `ok` ⇒ `cmd/analysis` 三个可见性用例红。
  - **并发口径（本单全量跑实测出的真红，非本单逻辑缺陷）**：`go test ./...` 并行跑包时，`pkg/backtest` 与 `pkg/sandbox/wasm` 会在同一张表上同时 `EnsurePITAuditLogSchema`，撞 PostgreSQL `tuple concurrently updated`；随后既有用例的「关触发器 + 全表 DELETE」清场又会与另一条用例的写入互踩（DELETE 被只追加触发器拒绝）。修法：① `EnsurePITAuditLogSchema` 改为**单事务 + 事务级 advisory lock**（DDL 幂等、串行化，判据语义不变）；② 既有 `TestPITHostAuditLandsInTable` 的清场改成**每次运行唯一 context_id、只读回自己那几行**（断言不变，不再动全局触发器状态）；新用例同样不清理、不碰全局状态。
  - **未覆盖（如实）**：guest 的 import 面不带时间戳（只有 t_offset），真实越权只能由**宿主** as-of 视图构造（本单按此证）；审计写入失败导致 run 失败沿用沙箱既有语义（`Frame.Close`），本单未改；未跑活栈 e2e（本机栈与真库不是同一套）。
  - **核查记录（2026-12-01）**：`git grep "wasm.NewSandbox("` 生产调用仅 `pkg/backtest/wasm_signal_provider.go:140`；`git grep "sandbox.NewFrame("` 生产调用仅 `pkg/sandbox/wasm/pit_wiring.go:59`（宿主内部，每 bar 建帧）；无其它入口。接单前默认 sink 为 `UnavailableAuditSink`，越权会拒绝并让帧失败（`Frame.Close` 报审计失败），但**不写库**。

### CORE-V2-W5-V42-ROUTER-PROD-WIRING · `pkg/router` 的生产接线（后处理顺序 + 启用凭证）[P1] ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：2026-12-01 上级裁决「先查清生产侧有没有定义好的接线位置：有就按设计的两个唯一来源接；没有就登记事实与重开条件，不造假入口」· 前置：`pkg/router` 能力已落（`49d303c` 融合腿、`c5295c0` 后处理定序与启用门禁）

- **① 目标**：把 `pkg/router` 接进生产调用路径——后处理顺序只由 `PostProcessSteps()` 驱动（不在调用方再排一遍归一/上限/取整/再归一）；启用只经 `Activate(report, en)` 用门禁凭证换出 `Active`（不直接置 `Active`）；接线后由护栏报陈旧并摘掉 `unwiredPackages` 条目。
- **② 上下文（2026-12-01 实测，事实）**：`pkg/router` 全仓（含其余 11 仓）**零导入者**，唯一登记是 [`internal/repoguard/package_wiring_test.go`](internal/repoguard/package_wiring_test.go#L132-L137) 的 `unwiredPackages` 条目。core 的生产路径是**单策略**：`pkg/risk/manager.go` 的 `CalculatePosition` / `CalculatePositionsBatch` 只处理单信号权重（`base × strength` 再夹 min/max），`pkg/backtest/run_context.go:230` 每次 run 只解析一个 `strategyName`，batch 是多策略独立 run 矩阵、不合并组合权重；全仓无 `Blend` / `OOSReport` / `Enablement` / `Active` 的生产生产者或消费者。设计侧：`I-V42.P4` 的「`pkg/risk/manager.go` 单点」是**目标态**（`v2-0-design-defect-register.md:79` 明写「会让人以为链路已在」），`I-V42.P6` 四条件里「V2 参数包存在」不成立；跨策略「目标权重」语义另有裁决「另一套设计，建议单独立项，不要混在 v2 里」（`docs/design/qt-decoupling/p0-remediation-design.md:168`）。摘条目的直接后果：条目在时 `go test ./internal/repoguard -run TestEveryPackageHasAConsumer` 绿；**没有真实导入者就摘 ⇒ 护栏按设计变红**（白名单只列「当前无人用」的包）。
- **③ 要求（重开后）**：① `I-V42.P4` 的四闸门顺序先在 `pkg/risk` 单点落地并**版本化**（顺序是契约的一部分，改顺序或钉死版本号必须被判据检出）；② 出现**第一个生产 `Blend` 生产者**（`V-42.P1` 模型/推理运行时，或 `I-V42.P2` 校准输出）；届时 `PostProcessSteps()` 是唯一顺序源、`Activate` 是唯一启用路径，并在同一单里摘掉护栏条目。
- **④ 约束与非目标**：**不为凑接线新造入口**——在 `pkg/risk` 加「Blend 后处理」方法、在 champion 晋升处直接调 `Activate`，都属于把「启用不可判」洗成可启用，明确否掉；不改 `pkg/router` 既有语义；不碰 contracts 与本任务无关的包。
- **⑤ 验收（重开后）**：生产代码出现 `tellurion/pkg/router` 的真实导入点；顺序判据与凭证判据「改坏就红」；`unwiredPackages` 条目删除且 `TestEveryPackageHasAConsumer` 仍绿。
- **⑥ 边界**：融合/启用语义归 `pkg/router`；后处理链归 `pkg/risk`；模型与推理生产端归 `V-42.P1`（agent/analytics）；本仓不得自造生产端。
- **重开条件（两条必须同时满足）**：
  1. `I-V42.P4` 的四闸门顺序在 `pkg/risk` 单点落地并版本化（含判据 `TestPostprocessOrder`，顺序变更可被检出）；
  2. 出现第一个生产 `Blend` 生产者（`V-42.P1` 或 `I-V42.P2` 的产物进入生产路径）。
- **核查记录（2026-12-01）**：`git grep "tellurion/pkg/router"` 只命中白名单与报告；`pkg/risk` 无归一/上限/取整/再归一链（全仓 `math.Round(<weight>/grid)` 只命中 `pkg/router/postprocess.go:153`）；champion 阶段闸门消费的是策略登记面投来的 `OOSConclusion`（`internal/champion/stage_gate.go:113-125`、`cmd/analysis/handlers_champion.go:235-239`），不是 `router` 的 OOS 报告与启用凭证。
- **重开条件①已满足（2026-12-01）**：`I-V42.P4` 的闸门顺序已在 `pkg/risk` 单点落地并版本化（`GateOrderSteps()` 唯一顺序源 + `gate-order-v1` + `GateOrderHash()`，判据 `TestPostprocessOrder`/`TestGateOrderGolden`，裁决见 `docs/design/adr-046-amendment-gate-order.md`）。该条已由下方施工记录解挂（重开条件②以「先建生产 `Blend` 生产者」的方式落地）。
- **施工记录（2026-12-01，重开条件②）**：
  - **生产端（`I-V42.P1`）**：新增 [`pkg/router/model.go`](pkg/router/model.go) / [`runtime.go`](pkg/router/runtime.go)。模型工件是**数据**（`spec.carrier/runtime/version/weights_source/weights_digest/hardware/latency_budget_ms` + `options` + `states` + 冻结 `validation`/`calibration`/`parameter_pack`），严格 JSON 解码；`Runtime.Produce(state)` 按状态取离散概率，经 `BlendWeights`（λ=0，模型先验）与 `PostProcess`（唯一顺序源）产出候选权重，并记录延迟是否在预算内。状态键由调用方传入，未覆盖一律 `ErrUnknownState`，不回落默认模型。
  - **启用链（`I-V42.P6`）**：新增 [`pkg/router/pipeline.go`](pkg/router/pipeline.go)。唯一顺序：推理 → `PostProcess` → `Gate`（三条判据）→ 四条件（OOS/校准/延迟/参数包）→ `Activate` → `Active.Route`；另加「冻结报告权重摘要 == 当前后处理权重摘要」防止验证后改模型。任一条件缺失返回 `enabled=false` + 逐条 `blockers`，`allocations` 缺席；`Activate` 仍是唯一产出 `Active` 的入口。
  - **生产装配**：新增 [`cmd/analysis/wiring/router_model.go`](cmd/analysis/wiring/router_model.go)，`router.model_path`（`ROUTER_MODEL_PATH`）为空 = 未配置；配置了但工件不合法 = 启动失败。新增只读 `POST /api/risk/router_decision`（[`handlers_risk.go`](cmd/analysis/handlers_risk.go)）：服务端用同一 `RiskManager.DetectRegime` 在真实行情区间上判定状态（**不接受外部 `StatePayload`**），再调启用链；模型未装配/取数面未接线 503、无行情 404、状态不可判或未覆盖 422、预算/步长非法 400。路由策略/能力表/OpenAPI 已同步。
  - **分层裁决（为什么选只读决策面，而不是 `pkg/risk/manager.go` 仓位链）**：`pkg/router` 的 `Blend` 是对「选项」的组合权重，`manager.CalculatePosition` 是单信号权重，两者不是同一对象；更关键的是 P6 第四条件（V2 参数包存在）在本仓**没有生产目录**，接进仓位链等于绕过第四条件并把 V1 基线改成「未验证的路由权重」。因此本单只让生产端与门禁在只读决策面真实跑起来，执行面仍只认 `Active`；不伪造参数包，也不为了摘护栏条目造一个装饰性消费者。
  - **启用现状（诚实口径）**：装配层当前传 `packs=nil`（没有参数包目录），因此 `parameter_pack` 条件恒为 false、`enabled=false`、`allocations` 缺席 —— 这是设计 §V-42 P6 的真实状态，不是遗漏。四条件齐全时 `Activate`/`Route` 可工作，已有夹具用例覆盖；生产要真正启用，仍需 V2 参数包目录（以及工件携带的真实 OOS/校准证据）。本单**没有**随仓发布默认模型工件：没有 `router.model_path` 时端点 503。
  - **护栏**：[`internal/repoguard/package_wiring_test.go`](internal/repoguard/package_wiring_test.go) 已删除 `tellurion/pkg/router` 条目；生产导入者 = `cmd/analysis` 的装配与决策端点，`TestEveryPackageHasAConsumer` 保持绿。
  - **破坏验证（独立 worktree `%TEMP%\wt-router-verify`，逐刀改坏→跑→还原并核对 SHA256）**：① `PostProcessSteps()` 的 cap/round 对调 → `TestPostProcessOrderIsPinned`、`TestPostProcessFixedOrderNumbers`、`TestRuntimeProducePostProcessOrderAndWeights`、`TestPipelineEnableRequiresAllConditions` 红；② 删 `Activate` 的 `Enabled()` 检查 → `TestActivateRejectsDisabledEnablement` 红；③ `parameterPackCondition` 在无目录时返回 true → `TestPipelineRefusesWithoutPackCatalog` 红；④ 跳过冻结权重摘要比对 → `TestPipelineRefusesWhenConditionsMissing/validation_digest_stale` 红；⑤ 忽略延迟预算 → `TestPipelineRefusesLatencyOverBudget` 红；⑥ 放行概率合计≠1 → `TestModelArtifactValidation/probabilities_do_not_sum_to_1` 红。
  - **验证**：`go test ./pkg/router ./internal/repoguard`、`SKIP_DB_TESTS=1 go test ./cmd/analysis/...` 绿；全量 `go test ./...` 在独立 worktree 运行（共享工作树有另一会话未跟踪的空文件 `pkg/backtest/walkforward/zz_golden_tmp_test.go` 阻断编译，未触碰）。

### CORE-V2-V17-ARRIVAL-LEDGER-WRITE · 实盘订单 → 权威账本的写点 [P1] ✅ 2026-12-01（`0a2b03a`）

> 来源：2026-12-01 上级裁决「实盘订单 → 账本的写点按你的判断挂起。真钱通道还没开，现在建写点就是建一条没人走的路径」· 前置：`CORE-V2-V17-ARRIVAL-CAPTURE`（捕获已落）、`I-V17.P1`（账本模型）

- **① 目标**：捕获到的到达价（含来源/时戳）随实盘订单与成交一起落 `pkg/ledger`，让 TCA 与成本归因在真实路径上可算，而不是只有 paper 腿。
- **② 上下文**：`pkg/ledger` 的生产写入者目前只有 `pkg/trading/paper_ledger.go`；实盘链路 `handlers_execution.createOrder → trading.LiveTrader → brokerhttp.Trader → BrokerHTTPPort` 只回结果、不写账本，且订单没有 `decision_id`（账本外键必填）。真钱通道未开（`BROKER_CHANNEL=live` 需真实网关；broker 侧 `X6c` 仍 ⏸），现在建写点等于建一条没人走的路径。
- **③ 要求（重开后）**：① 实盘订单落账必须先有 `decision_id`（`order_store` / 决策账本解析，缺失即拒绝入账，不伪造）；② 到达价用捕获观测原样写入（来源/时戳不丢），未捕获写 uncovered + 原因；③ 成交以通道回报为准（不得用委托价或本地撮合推断）；④ 写点失败语义与 paper 一致：fail-closed、`Promotable()` 标不可晋级；⑤ 同批把实时行情源接进 `BrokerHTTPOptions.ArrivalSource`（当前未装配，仅留 WARN 与 uncovered 原因）。
- **④ 约束与非目标**：不在真钱通道开通前建空路径；不把 paper 的「bar 收盘价」捕获口径复制到实盘；不让写点吞掉入账失败。
- **⑤ 验收（重开后）**：真栈一笔实盘订单 ⇒ 账本有对应订单/成交行且 `arrival_price.source` / `observed_at` 非空；未捕获路径落 uncovered 且原因可见；破坏验证 = 去掉写点 ⇒ 账本缺行且 `Promotable()` 红。
- **⑥ 边界**：账本写入归 core；决策 id 真相归 `I-V01.P2`；真钱通道归 `tellurion-broker` 的 `X6c`。
- **施工记录（2026-12-01，`0a2b03a`）**：
  - **设计取舍**：写点做成 `pkg/trading` 的写入器而不是改 `LiveTrader` 方法签名（签名一改波及全部替身，且把「决策引用」塞进通道接口等于让通道替决策负责）。`LiveOrderRequest.DecisionID` 必填，缺失时在**报送前**返回 `ErrOrderWithoutDecision` —— 通道零调用；`decision_id` 为空才发现等于订单已发出去而「为什么下」永久丢失。
  - **代码**：`pkg/trading/live_ledger.go`（`LiveLedgerWriter`）—— 到达价三态就地合并（本端 `CaptureArrival` 捕获、通道 captured 才覆盖、回带缺键不覆盖本端）；订单 + 确认 + 回执成交 + 现金流水四段落账；确认按累计回执量补环（I-V36.P5），`unknown` 与未知状态**不写确认**并在结果 `message` 标注；`FillReceipt.Fee == nil` 报 `ErrFillReceiptFeeUnknown`（缺费用键 ≠ 免费）；同 `fill_id` 同内容计 `replayed`、不同内容（数量/价格/费用/订单/时刻任一）报 `ErrFillReceiptMismatch`，不落第二笔也不假装重放；现金流水买 `-(p·q+fee)`、卖 `+(p·q−fee)`，余额链续写。
  - **消费端**：`pkg/brokerhttp/fills.go` 给 `Trader` 补 `FillReceipts(ctx, since)`，读 broker G1 的 `GET /api/broker/accounts/{id}/fills`（`since` 原样透传、含边界，费用=佣金+印花税+过户费）。**broker 仓与 contracts 一字未动**，只补 core 客户端读面。
  - **判据**：`go test ./pkg/trading -run TestLiveLedgerWrite -v` 7 个子用例（一笔买入落账 + 守恒式 `现金+持仓市值=初值+已实现盈亏−费用`；未捕获记 uncovered 带原因且值恒 0；同 fill_id 同内容重放 `Written=0/Replayed=1`；撞号内容不一致报错；缺 decision_id 通道零调用；缺费用报错不落账；unknown 不写确认）；`go test ./pkg/brokerhttp -run TestTraderFillReceipts -v`。`go test ./pkg/ledger ./pkg/trading ./pkg/brokerhttp` 全绿。
  - **破坏验证（3 条各自红 → 备份逐字节还原后绿，`live_ledger.go` 哈希 `DCAD17F6…` 不变）**：① 未捕获分支改成 captured 0 ⇒ `TestLiveLedgerWrite` 多条红（账本拒绝 captured 0）；② 重复回执改写成第二笔（`-dup`）⇒ 重放用例红（累计成交 200 超过委托 100）；③ 去掉撞号内容一致性校验、一律当重放 ⇒ `同 fill_id 内容不一致` 用例红（期望报错得到 nil）。
  - **未覆盖（如实）**：**尚未接进** `POST /api/execution/orders` 与 `cmd/analysis` 装配 —— 该请求体今天没有 `decision_id`，生产来源（策略/决策账本解析）与实时行情源接线仍归 `X6c` 与 `I-V01.P2`；账本仍是进程内 `pkg/ledger.Book`，落库与 JSONL 审计流接线在账本存储另一单；`emergency-flatten` 路径不写账（它绕过 `SubmitOrder`，并且通道不回单笔费用）。


### CORE-NT-SIDECAR-RC9-UPGRADE · NT 侧车 pin rc6 → rc9 与破坏性变更逐条评估 [P2] ✅ 2026-12-01（`8523ce3`）

> 来源：2026-11-30 外部依赖复核（`reports/external-deps-2026-11-30.md` §3）登记「实际 pin 落后 3 个 RC、rc8/rc9 破坏性变更从未评估」· 主任裁决（2026-12-01）：「2.0 正式版不阻塞任何施工任务，所以不留尾巴」· 依赖：无

- **① 目标**：侧车运行在 NautilusTrader `2.0.0rc9` 上，`requirements.txt` / `Dockerfile` / `docker-compose.yml` 三处 pin 逐字一致；rc7/rc8/rc9 每一条破坏性变更都有影响判定；同一 catalog + 同一 RunSpec 下 rc6 与 rc9 的侧车业务载荷**逐字节相同**。
- **② 上下文（2026-12-01 实测）**：pin 原为 rc6 —— `nt-sidecar/requirements.txt:8`、`nt-sidecar/Dockerfile:8`、`docker-compose.yml:586`。PyPI JSON API 实测 rc7（10-15）/ rc8（10-29）/ rc9（11-10）均已发布且未 yank；`Requires-Python` 由 rc6 的 `>=3.12,<3.15` 变为 rc7/rc8 的 `>=3.13,<3.15`、rc9 的 `>=3.13,<3.16`，**rc7 起无 cp312 轮子**（3.12 解释器装不上该 pin；用 3.12 跑 `pip index versions` 会误显示「最高 rc6」）。唯一真正打破代码的是 rc8「扁平 `BacktestDataConfig` catalog 字段 → `catalog: DataCatalogConfig`」，命中 `nt-sidecar/sidecar/engine.py:147`。冻结契约面（RunSpec 线格式、`same_close` 口径）不动，见 `nt-sidecar/sidecar/runspec.py:34-47`。
- **③ 要求**：① 三处 pin 与 README 版本口径同批改 rc9；② `BacktestDataConfig` 改传 `catalog=DataCatalogConfig(path=…)`（测试内同款构造一并改）；③ rc7/rc8/rc9 破坏性变更 208 条逐条登记影响面；④ 用同一 catalog / RunSpec 做 rc6↔rc9 载荷对拍；⑤ 宿主解释器升级到 3.13 并重建 `.venv`（否则本机跑不起侧车）。
- **④ 约束与非目标**：只动 `nt-sidecar/` 与三处 pin 文件；**不动 core 其他包**（含 `pkg/backtest`，可能有并行会话）；不改 RunSpec 线格式与 `fill_timing` 口径；不为让测试变绿放宽断言；不追 nightly、不引入 `>=` / `~=`。
- **⑤ 验收（可机械执行）**：① 容器（`python:3.13-slim` + rc9）`python -m pytest tests -q` → `108 passed, 37 subtests passed`；② 宿主 venv（Python 3.13.17，按 `requirements.txt` 安装）`python -m unittest discover -s tests -t .` → `Ran 108 tests … OK`；③ 破坏验证：rc9 + 旧 `catalog_path=` 形态 → `24 failed`（全部同一 `TypeError`），改成 `catalog=` 后 108 绿；④ 冒烟：`/healthz` 200、`POST /v1/backtest` 200 `completed`；⑤ 载荷对拍：`buy_and_hold`（2 标的 × 2024 全年）与 `weight_replay`（600519.SH × 2024-01）两腿的 `trades` + `equity_curve` 逐字节相同；⑥ `docker build` 成功且镜像内 `2.0.0rc9 / 3.13.18`。
- **⑥ 边界**：侧车进程、pin 与升级文档归本仓；上游 `v2.0.0` 正式版适配**等上游 final**（重开条件：final 发布后按同一流程再走一遍）；`DOC-14` 的文档收口归 `tellurion-docs`。
- **施工记录（2026-12-01，`8523ce3`）**：三处 pin + README 改 rc9；`engine.py` 与 `tests/test_k14_replay.py` 的 `BacktestDataConfig` 改 `catalog=DataCatalogConfig(path=…)`；新增 [`nt-sidecar/docs/nt-2.0.0rc9-upgrade.md`](../nt-sidecar/docs/nt-2.0.0rc9-upgrade.md)（208 条破坏性变更逐条影响判定 + rc6↔rc9 等价性证据 + 下一次升级的检查清单）。
  - **实测证据**：容器 `108 passed / 37 subtests`（3.42s）；宿主 venv `Ran 108 tests … OK`（2.797s）；冒烟 `/healthz` `{"status":"ok","kernel":"nautilus"}`、回测 200 `completed` `total_return=0.2133` `orders=2` `trades=2` `equity_points=261`；镜像内 `2.0.0rc9 / 3.13.18`。rc6↔rc9 两腿载荷逐字节相同（`buy_and_hold` total_return 0.2133 / Sharpe 4.141548856416198 / 期末净值 1213300.0 / trades 2 / equity 261；`weight_replay` total_return −0.022411020000000018 / 期末净值 977588.98 / trades 3 / equity 22）。
  - **未覆盖（如实）**：K15 `dualrun -gate` 双腿未重跑（门的两侧输入已被「载荷逐字节相同」证明未变；重跑需 Go 侧构建 + 隔离栈，属并行会话可能改动的 area）；`tools/export_bars.py` 真取数未跑（需 Postgres + `ohlcv_daily_qfq`，且会改写 gitignore 的 `catalog/`；rc9 写入路径由 `test_k14_replay` 覆盖）；compose 的 `network host` 容器形态未实跑（与版本无关的既有 Windows Docker Desktop 限制，冒烟走宿主形态）。
  - **文档口径对齐（2026-12-01 复核）**：`nt-sidecar/sidecar/engine.py` 两处 `Money`/`equity` 注释的版本标注改 rc9 实测；本文档设计 §8 未决表第 4 行改为「pin 已到 rc9、正式版跟随策略仍未决」；docs 仓 `guides/nt-sidecar-operations.md` 的过期 pin / 测试条数 / Python 区间同步更正（该仓另提）。复跑证据：宿主 venv（Python 3.13.17 + rc9）`Ran 108 tests … OK`、`go test -count=1 ./pkg/backtest/nautilus/...` ok。

### CORE-NT-K15-RERUN-RC9 · RC9 升级后的 K15 双跑复验（挂起，硬期限 2027-01-31）[P2] ⏸

> 来源：`CORE-NT-SIDECAR-RC9-UPGRADE`（`8523ce3`）的「未覆盖（如实）」项——升级时未重跑 K15 双腿，理由是门两侧输入已被 rc6↔rc9 载荷逐字节等价锁住。· 依赖：真 PG `ohlcv_daily_qfq` + 导出 catalog + 可用侧车进程

- **① 目标**：用 rc9 侧车重跑 `cmd/dualrun -gate` 两腿（bh / quarterly）exit=0，证明「Go 内核 ↔ NT 侧车」的对齐门在 rc9 上仍成立，而不是只靠文档里的等价性推断。
- **② 当前状态（2026-12-01）**：未跑；理由与其边界见 [`nt-sidecar/docs/nt-2.0.0rc9-upgrade.md`](../nt-sidecar/docs/nt-2.0.0rc9-upgrade.md) §7 该行，该行与本单写死同一套触发条件。
- **③ 强制重开条件（任一命中即由 ⏸ 转 🔶，不必等硬期限）**：① 侧车数值路径任一文件改动（`engine.py` / `ashare.py` / `weight_replay.py` / `catalog.py` / `runspec.py` / `strategies.py`）；② catalog 重导，或 `ohlcv_daily_qfq` 刷新 / 换算口径变动；③ Go 内核成交或净值口径变动（`pkg/backtest` 撮合 / 费用 / tracker / metrics）或 `cmd/dualrun/gate.go` 阈值 / 对账腿改动；④ 侧车运行时栈任一 pin 变动（`nautilus_trader` 含 v2.0.0 正式版、`numpy` / `pandas` / `pyarrow`）或 Python 主次版本变动；⑤ K15 阈值裁决被修订。
- **④ 硬期限：2027-01-31**。到期无论上述前提是否变化都必须执行本单；**到期未执行 = `CORE-NT-SIDECAR-RC9-UPGRADE` 视为未收口**，本单不得继续留 ⏸（转 🔶 并排期）。本条存在的唯一目的：防止「等价性推断」变成永久豁免。
- **⑤ 验收（可机械执行）**：`go run ./cmd/dualrun -strategy bh -gate` 与 `go run ./cmd/dualrun -strategy quarterly -gate` 双腿 exit=0（阈值表见设计文档 §8 表 1；超阈先归因，不得调阈值），输出留证写进本单施工记录。
- **⑥ 边界**：本单只做复验，不负责修两侧数值差异（超阈另立单归因：价源 / 费用 / 撮合）；不重导 catalog（重导是 ② 的触发前提，另单执行）。

### CORE-BACKTEST-ASYNC-WRITETIMEOUT · 同步回测响应 60s 写超时导致大池长区间 EOF [P1] ✅ 2026-11-30（`cd02b6c`）

> 来源：2026-11-30 agent 侧真栈 e2e 取证实测（`tellurion-agent:AGENT-UNIVERSE-POOL-RESOLVE`）。归 core：同步回测的响应时长边界。

- **① 目标**：让「大池 + 长区间」的同步回测能拿到结果，而不是客户端读到 EOF。判据（唯一验收标准）：**300 只 × 20 个交易日跑完不 EOF**。
- **② 上下文（实测）**：服务级 `http.Server` 在 `pkg/bootstrap/server.go:219` 设 `WriteTimeout: 60 * time.Second`。2026-11-30 隔离栈（analysis 8085）实测：300 只 × 11 个交易日（2026-11-09..2026-11-13）耗时 **66.4s**，core 访问日志 `status=200 latency=66.4s`，agent 侧 `POST /api/backtest` 收到 `EOF`（`ai.experiments` exp 27/28，run `18e12b2b-94dd-4034-bf38-3cef0f33c5a0`）；同池 5 个交易日 **26.4s** 正常返回 200/completed；45 只 × 11 日 6.5s 正常。影响面：**≥300 只且区间 >5 个交易日**的同步回测 —— agent 默认 2020-2024 区间必然命中，explore 一旦解析出 csi300 全池即触发。
- **③ 要求**：二选一，施工前写明理由与取舍：**(A) 异步化** —— `POST /api/backtest` 返回 202 + job_id，读面轮询到终态（沿用现有 job 机制；调用方需配套轮询，agent 侧另立单）；**(B) 放宽写超时** —— 按回测时长设置 `WriteTimeout`（或对回测路由单独放宽），同时核对上游网关/客户端超时，避免把 60s 的截断挪到更外层。
- **④ 约束与非目标**：不改回测数值语义与指标公式；不伪造进度或部分结果；不让超时变成「看起来成功的空结果」；不改 agent 侧现有契约（若走 A，agent 按新读面另立单适配）。
- **⑤ 验收（可机械执行）**：同一请求 `stock_pool=300 只`、区间 20 个交易日 ⇒ 客户端拿到 200 + 完整 JSON（或 202 + 轮询得 `completed`），**无 EOF**；对照组 300 只 × 5 个交易日仍 200；破坏验证 = 把 `WriteTimeout` 改回 60s ⇒ 20 日用例复红。
- **⑥ 边界**：本仓 HTTP 装配与 job 读面；agent 侧轮询消费（若走 A）归 `tellurion-agent`；成分/行情数据量级归 `tellurion-data`。

- **施工记录（2026-11-30，`cd02b6c`）**：**选 A（异步）作为长任务的载体** ——
  判据不是「HTTP 能不能等」，而是「v2.0 要求的证据在哪里」：run 的三 hash 与结果
  落 `run.backtest_jobs` / `run.backtest_results`，异步作业由 worker 在进程内执行
  （`cmd/worker/main.go` 直调 `Engine`），一次 HTTP 响应的时长不参与成败判定。
  **否决 B（全局放宽 `WriteTimeout`）**：它同时放宽所有路由，且仍让 HTTP 写超时
  充当长任务的判据。**兼容腿**：存量同步客户端按 200 + 完整 body 消费，契约不动；
  同步分支用 `http.ResponseController.SetWriteDeadline` 把**单请求**写截止时间推到
  既有 10 分钟运行预算 + 2 分钟余量（`syncBacktestRunBudget` / `syncBacktestWriteSlack`），
  服务级 `WriteTimeout=60s` 保持不动；包装器不支持该接口时只记 WARN 并回落到现状。
  - **真栈判据（`tellurion-next` 隔离栈）**：300 只 × 20 个交易日
    （2026-10-19..2026-11-13，300 只全区间 20 个交易日逐日有点）。同步：HTTP **200**、
    **144.7s**、`status=completed`、`portfolio_values=20`、`stock_pool=300`、27,274 B
    —— 修复前 60s 必被截断（agent 侧实测 66.4s `EOF`，run `18e12b2b-…`）。
    异步：POST 返回 **202** `job_id=ded75f75d0503e58846826132bf6e762`，轮询 **127.5s**
    到终态 `completed`（`run.backtest_jobs` 行 completed、`run.backtest_results` 有对应行）；
    该窗口异步结果为 `result_status=invalid(zero_trades)`，属信号性质，不是超时。
  - **破坏验证（`TestExtendWriteDeadlineOutlivesServerWriteTimeout`）**：服务级
    `WriteTimeout=100ms` + 300ms 慢响应，去掉 `extendWriteDeadline` ⇒ 客户端
    `Get …: EOF`（红）；还原 ⇒ PASS。
  - **未覆盖 / 边界**：异步 `run_spec` 仍不透传 `strategy_params`（沿用既有形状，
    改它会动编排契约，另议）；因此异步腿的「有交易」证据需走同步 DTO 的
    `strategy_params`（本次 `lookback_days=5, top_n=5` 才得到 `completed`）。
  - **回滚**：删除同步分支里的 `extendWriteDeadline` 调用即回到 60s 截断行为。

### CORE-ANALYSISARTIFACT-RETENTION · `internal/analysisartifact` 生产分析产物，是否属本仓 [P2] ⏸ 等 T1（当前未触发）

> **状态（2026-11-12 复核）**：ADR-039 T1 **未触发**，判据「core 报告出口归零」不成立 ——
> `GET /api/backtest/:id/report` 仍由 core 产出（`cmd/analysis/handlers_backtest.go:371`
> 调 `reporting.RenderHTML`），`internal/analysisartifact` 仍在组装并向 analytics 发布产物。
> 本条是**等 T1 的挂起**（不是含糊的「暂缓」）：T1 触发前不施工、不迁组装。

- **① 目标**：记录「core 在生产分析产物」这一上下文渗出的**保留决定与退出条件**，防止它继续无声扩张。
- **② 上下文**：`internal/analysisartifact/builder.go` 从 core 的 run 终态 + `factor_returns` + 因子 z-score 组装 `PortfolioSnapshot`/`FactorExposures`，再发布给 analytics（`publisher.go:198-236`）。DDD 审查 C6 判它是「分析上下文的渗出」；但产物输入全在 core 进程内、analytics 又不回写，迁走会制造跨仓取数。
- **③ 要求**：**本轮不改代码**。保留在 core，条件：① 只组装 core 已持有的 run 终态，不做新计算；② 不新增对外读面（analytics 仍通过现有 artifact 指针消费）；③ 产物形状变更必须同步 analytics 的消费侧（`internal/analysis` 的 reader）。
- **④ 约束与非目标**：不迁 analytics、不新增 `analysis.*` 写者；不据此扩产新产物类型。
- **⑤ 验收**：本条无施工；以 ADR-039 T1 是否触发作为退出信号（2026-11-12 复核：未触发）。
- **⑥ 边界**：产物组装与发布；指标公式归 core `pkg/backtest/metrics`（ADR-039）。
- **重开条件**：**等 T1（当前未触发）** —— ADR-039 T1 触发（core 报告出口归零、analytics 成为唯一报告产出面）⇒ 届时再把组装迁往 analytics 并新立 ADR。

> **重开条件复核（2026-11-30）**：仍不成立 —— T1 的两条判据都还差：`cmd/analysis/handlers_backtest.go:423`
> 仍调 `reporting.RenderHTML`、`:456` 仍调 `CompareReports`（生产调用点未归零）。差的是 analytics 侧报告端点
> 成为唯一产出面。见 [`reports/test-2026-11-30/summary.md` §8](../reports/test-2026-11-30/summary.md)。

### CORE-MARKET-INDEX-DAILY-EXCEPTION · `market.index_daily` 的跨 schema 建表权 [P3] 不改（已裁决）

- **① 目标**：登记该例外**不改**的理由，避免下轮审查重复提出。
- **② 上下文**：`market.index_daily` 的 `CREATE TABLE` 在 core（`pkg/storage/postgres.go`），owner = core 是第三轮裁决 ⑰ 的结果；`internal/repoguard/storage_market_tables_retired_test.go:18,79` 把它钉成机器判据（其余 `market.*` 在 core 零建表，违者红）。本例外只覆盖 `index_daily` 的建表权；`index_constituents` 的写者归 data（`tellurion-data:DATA-INDEX-CONSTITUENTS` 已于 2026-11-12 收口），与本条无关。
- **③ 要求**：无施工；若将来 data 接管该表，必须先改裁决 ⑰ 与 guard test，再迁 DDL。
- **④ 约束与非目标**：不因「DDD 看起来不纯」而迁表；不新增第二张 core 拥有的 `market.*` 表。
- **⑤ 验收**：guard test 持续绿即可。
- **⑥ 边界**：DDL 归属与 guard test。
- **重开条件**：data 侧正式承接指数日频（含回填与读面切换）并新立 ADR。

### CORE-BROKER-RUNTIME-RECHECK · broker 通道性质只在启动期核对一次 [P1] ⏸

- **① 目标**：运行期对端被替换 / 重启成 mock 时，core 能发现并拒绝下单，而不是沿用启动期那一次核对结论。
- **② 上下文**：`pkg/brokerhttp/trader.go:122` 定义 `verifyPeerChannel`，`:177` 在构造期调一次（读对端 `/version` 的 `channel` 并与 `BROKER_CHANNEL` 比对，不一致 / 不可达 / 无 `channel` 一律拒绝启动），此后整个进程生命周期不再复校；`pkg/brokerhttp/trader_channel_test.go` 只覆盖构造期四条分支。今天把 broker 换成 mock 实例再重启，core 不会知道。
- **③ 要求**：① 在「下单前」或「固定周期」二者中定死一种复核时机并写明理由；② 失败语义与启动期同口径（fail-closed，绝不 fake success）；③ 复核失败要有可观测计数，不能只留一行日志。
- **④ 约束与非目标**：不改启动期核对与 `BROKER_CHANNEL` 契约；不引入服务发现；不做多副本。
- **⑤ 验收**：真进程把对端换成另一 channel 的替身后，下一笔下单被拒且错误码与启动期一致；破坏验证 = 去掉复核 ⇒ 用例红。
- **⑥ 边界**：只改 core 消费面；对端 `/version` 的内容归 `tellurion-broker`。
- **重开条件**：交易面进入「多环境共用一套 core」，或 `X6c` 真钱通道重开（真钱场景下运行期换端不可接受）。

> **重开条件复核（2026-11-30）**：仍不成立 —— `tellurion-broker:docs/TASKS.md` 的 `X6c` 仍 ⏸（外部依赖：
> XTP 全量适配器）；部署仍是单环境单栈（`BROKER_URL` / `BROKER_CHANNEL` 单值）。且 v2 目标 §4/§8 明写
> broker **继续维持 Mock 边界**、完整订单生命周期与 broker 重连**不进入 P0~P2 前置**，不得提前复活。
> 见 [`reports/test-2026-11-30/summary.md` §8](../reports/test-2026-11-30/summary.md)。

### CORE-RISK-SNAPSHOT-RELOAD · risk 快照只在启动期加载一次，无热更新 [P1] ⏸

- **① 目标**：运行期新增 / 调整审批规则后，core 的进程内风控能生效，不必重启。
- **② 上下文**：`cmd/analysis/wiring/risk_rules.go` 在装配期把 risk 快照换算进 `pkg/risk`（`SVC-CORE-RISK-RETIRE` 收口时落的快照换算与 wiring 测试），运行期不再拉取；`config/analysis-service.yaml` 的 `risk_service.resolve_enabled` 也只控制启动期那一次。改风控 = 重启 core。
- **③ 要求**：① 定死刷新触发（定时 / risk 推送 / 审批通过后回调）与失败时的降级口径（继续用旧快照并告警，不是清空）；② 快照切换必须原子，不得出现半份规则；③ 刷新失败不得静默。
- **④ 约束与非目标**：不把 risk 的裁决权搬回 core；不改 `pkg/risk` 的快照格式（那是 `contracts/risk` 的冻结形状）。
- **⑤ 验收**：真栈里改一条规则 → 不重启 core → 下一次判定按新规则执行；破坏验证 = 关闭刷新通道 ⇒ 新规不生效且告警可见。
- **⑥ 边界**：规则真相源归 `tellurion-risk`；本条只做 core 侧的消费与刷新。
- **重开条件**：出现「不重启就要改风控」的运维需求，或 risk 侧提供版本化快照的推送端点。

> **重开条件复核（2026-11-30）**：仍不成立 —— `tellurion-risk:docs/api-schema.md:35` 明写「**未落地**：
> 外部推送通道」，`POST /api/risk/events` 是 core→risk 的回传而非 risk→core 推送；全仓无该运维需求记录。
> 差 risk 的推送端点（或该需求出现）。见 [`reports/test-2026-11-30/summary.md` §8](../reports/test-2026-11-30/summary.md)。

### CORE-AUDIT-FULLSTACK-2026-11 · 12 仓全面审查（产品→DDD→整洁度→最佳实践，W0~W7）[P1] ✅ 2026-11-30（W7 总验收）

- **① 目标**：按主任批准的计划完成 12 仓全维度审查，产出逐项判定表（P-1…X-3，每项带证据坐标），发现全部走 ODR（自 068 起编）+ 各仓六字段立单；Critical/High 当场修复或当场立单。
- **② 上下文**：计划文件 = `C:\Users\ruoxi\.qoder-cn\plans\gentle-creek-tench.md`（主任已批，**不落仓**）；14 个工作流 / 风险分层 T0~T3 / 波次 W0~W7。去重基准 = 本文件 §一 开放项与 ⏸、§三 DDD C1~C13、ODR-043/065 闭项、第四轮目的对齐审计；工作件在 `C:\Users\ruoxi\.qoder-cn\plans\audit-w0\dedup.md`（仓外，非报告文件）。
- **③ 要求**：① 每波开工前按仓规立单，一 task 一 commit；② 真退出码 + 证据分级 E1~E4，环境降级须标注；③ 护栏破坏验证用绝对数值断言 + 「调大阈值」腿，改坏/写操作/起服务先拿主任授权；④ 派工前提先证伪；⑤ 每波做完停下核对，结论反转处放最前面。
- **④ 约束与非目标**：不写独立 Report .md；已裁例外不重报（只验钉住护栏）；⏸/⛔ 只核解冻条件；本单只做审查与立案，**代码修复另立单**，不在审查 commit 里混修复。
- **⑤ 验收**：逐项判定表齐（通过/不通过/已裁例外 + 证据坐标）；真跑项全 E1/E2；发现全部进 ODR/台账或归入已裁例外；主任逐波 checkpoint 签收 + W7 总验收。
- **⑥ 边界**：审查证据、ODR 立案、各仓立单；修复施工归各修复单。

> **施工记录（2026-11-12，全栈运行时验收，E1 实跑/复用运行中栈）**：
> **环境**：Docker Desktop，复用已运行的 `--profile full` 栈（未重建），8 容器全 healthy ——
> `data-service` :8081 / `broker` :8091 / `analysis-service` :8085 / `ai-service` :8086 /
> `risk` :8089 / `strategy` :8090 / `analytics` :8087 / `orchestration` :8088（全部只发布在
> `127.0.0.1`）。宿主机 PG 16.15 :5432，UI dev server :5173。
> **通过**：
> 1. **服务健康** 8/8 探针 200 —— analysis/ai `GET /health`；data/broker/risk/analytics/orchestration
>    `GET /healthz`；strategy `GET /healthz` + `GET /readyz`（`{"status":"ready","store":"postgres"}`）。
> 2. **鉴权姿态** 默认栈 `JWT_SECRET` 空 + `AUTH_INSECURE_EXPOSURE=loopback-published`（ADR-026 第三态）：
>    受保护写面按设计放开 —— `POST /api/backtest` 无 token 200、伪造 token 同样 200（该形态不验签）；
>    `POST /api/execution/orders` 无 token 201。带 secret 的三态（service 200 / viewer 403 / 无 token 401）
>    已由 `CORE-RISK-CREDENTIAL-PATH` 隔离实例取证归档，本轮不重复起隔离栈。
> 3. **数据面读** `GET /datasets/resolve?symbols=600519.SH&from=2024-01-01&to=2024-03-31&freq=1d&adjustment=qfq&as_of=2024-04-01`
>    → 200，返回 `dataset_hash=69272fd6…` 与 metadata（`data_version=1d:2025-12-31+n=9780`）；
>    `GET /api/ohlcv/600519.SH?start_date=20240101&end_date=20240131` → 200（22 根日线）。
>    （注：旧参数名 `start/end` 会 400 `start_date and end_date required`，是契约内行为，不是缺陷。）
> 4. **数据面写** `POST /ingest/points`（`ohlcv_daily`，600519.SH / 2026-01-15 全 OHLCV 字段）→ 200
>    `{"received":1,"persisted":1,"skipped":0}`；**验收后已删除该行**，`select count(*)` 复核 0，无残留。
>    反例观察：缺 `open` 等必填字段时 500 `null value in column "open" ... violates not-null`（库层拒绝，未静默写半行）。
> 5. **回测链路** `POST /api/backtest` 三策略全部 `completed`：`momentum`（2024-01-02~02-02，1 票，return 0.000025）；
>    `multi_factor`（2024-01-02~03-29，3 票，13 笔，return 0.000946）；`value_screening`（同区间，3 票，6 笔，
>    return -0.000153）。读面 `GET /api/backtest/{id}` 200、`GET /api/backtest/{id}/report` 200（14,631 字节 HTML）。
> 6. **执行写面** `POST /api/execution/orders`（market mock）→ 201，`broker_order_id=MOCK-000017`；
>    `GET /api/execution/account` 200（broker 通道实为 mock，与 `BROKER_CHANNEL=mock` 一致）。
> 7. **UI 关键路径** :5173 首页、`/backtest`、`/screener`、`/strategy-lab` 均渲染出页面主体
>    （标题分别为 控制台 / 回测引擎 / 选股与市场 / 策略库），console 无 JS 异常、network 无 4xx/5xx。
> **失败**：无。
> **未覆盖 + 原因**：
> 1. **带 `JWT_SECRET` 的全闸形态**未在本轮重跑 —— 复用栈是开放态；三态证据在
>    `CORE-RISK-CREDENTIAL-PATH` 归档（隔离实例，2026-11-12），重复起隔离栈只会增加写窗口。
> 2. **`-race` 竞态门**未跑 —— 本机无 gcc（W0 已登记），一律以 CI 为准（E2）。
> 3. **UI 表单内提交回测**未做 —— UI 本轮只验加载/导航；回测提交链路已在 API 层真跑，
>    页面表单交互留 W6 UI 波次。
> 4. **外部行情同步（tushare 拉取）**未跑 —— 会写入行情表并依赖外部配额，不属"复用运行中栈"的验收范围。
> **结论**：全栈运行时验收通过（7 项通过 / 0 失败 / 4 项未覆盖且各有原因）；
> **本条 W1~W7 审查波次仍未完成**，保持 🔶。

> **施工记录（2026-11-30，W7 总验收，E1 真跑 + E3 只读核对）**：按
> `docs/COMPREHENSIVE-TEST-PLAN-2026-11-13.md` §0 W7 行与 §4 Wave 7 的判据补跑收尾波次，
> 证据蒸馏在 [`reports/test-2026-11-30/summary.md`](../reports/test-2026-11-30/summary.md)
> （原始日志与两份 dualrun 报告留工作区、不入库，口径同 2026-11-13）。
> **环境**：隔离栈 `tellurion-next` 未重建（9 容器 healthy）；对齐库 `tellurion_align`
> 建在同一隔离 PG（`:15432`），灌 `tools/ci/seed_alignment_fixture.sql` **522 行**；
> 对齐 catalog 导出到 `%TEMP%\align-catalog`（**不开** `nt-sidecar/catalog` 既有生成物）；
> 侧车 `127.0.0.1:9100`；宿主部署库全程未连接。
> **① 对齐门**：`dualrun -gate` 两条腿（`bh` / `quarterly`，2024 全年、`000001.SZ,600000.SH`）
> 均 **exit 0** —— K15 六项阈内（bh `total_return` 相对差 +0.01135%、`max_drawdown` +0.1582%、
> `sharpe` −0.0123；quarterly −0.006068% / +0.2647% / −0.0065）、两腿 `mismatch=0`、
> fills 相对差 1.11% / 1.83%（≤5%）、两侧确定性腿一致；数字与 2026-11-13 记录逐位相同（合成 fixture 可复现）。
> **② 破坏验证 3 项**（临时 worktree，主工作区未改，逐项还原后 `git diff --exit-code`=0）：
> 删 `RateLimitExemptPaths` 的 `/api/auth/status` ⇒ `TestRateLimitExemptPaths_AreExactlyTheDocumentedSet`
> FAIL(1)；`gate.go` 把 `total_return` 相对阈改 1e-9 ⇒ `dualrun -gate` **exit 2** 并点名该指标
> （阈值腿：证明门禁真执法）；`ci.yml` 把 `govulncheck@v1.9.0` 改回 `@latest` ⇒
> `TestCIToolVersionsArePinned` FAIL(1)。三项还原后全部复绿。
> **③ 判定表**：五角审查 core 侧 21 条发现逐条重核（不看台账自述、按 HEAD `ec6866d` 代码事实）——
> 成立 15、已裁例外/裁决不做 3、非 core 归属 5、**部分不成立 1**；无悬空项。
> **④ W7 新发现 R1（登记不修复）**：`CORE-TEST-HERMETIC` 当时只修了「不依赖工作目录」，
> **没有**实现「只扫被跟踪文件」—— `cmd/analysis/rate_limit_budget_test.go:144-168` 仍 `WalkDir`
> 整个工作区（跳过 `.git/node_modules/reports/vendor`）。本轮实证：放一个**未跟踪**的
> `deploy/compose/*.yml`（含写死的 `100000`）⇒ 该用例 FAIL(1)，删掉即 `ok`，与 2026-11-13 F1 同机理。
> 按本条 ④「审查只立案、代码修复另立单」的边界，**不在本审查 commit 里改代码**，待另立单把扫描面
> 收成 `git ls-files`（或显式白名单）。
> **⑤ 未覆盖 + 归属**：W7.2 的 orchestration policy 与 agent conformance 两条破坏腿属
> `tellurion-orchestration` / `tellurion-agent` 仓（本轮按要求只动 core），由另路按同配方执行。
> **⑥ 清理**：`tellurion_align` 已 drop、临时 catalog 已删、侧车已停、worktree 已 remove、探针 yml 已删。

- **施工记录（W0 基线，2026-11-11）**：12 仓工作树全干净（in-place = 干净 checkout），HEAD 锚定：core `27e0c15` / agent `8ace9b9` / analytics `cc440f0` / broker `fbaa9fe` / contracts `fb19870` / data `2fdf48b` / docs `975a403` / kit `7d7c3a8` / orchestration `ab2ee94` / risk `693f590` / strategy `03a5d91` / ui `90d0a2c`。**基线红名单 = 空**：10 Go 仓 gofmt/build/vet/test 全 EXIT=0；contracts 5 护栏 + conformance 全 0；kit 2 护栏全 0；core 4 Python 检查器全 0；docs 3 检查器 + 38 条自测全 0（guide_refs 首跑 GBK 假红，UTF-8 复跑绿）；ui lint/typecheck/vitest 全 0（**945 条 eslint warnings 不红**，T-1/K-7 候选发现留 W6 立案；vitest 38 文件全过）。agent 两条历史红（QT-17 ③ 端点字面量）已随数据面退役消解（grep 零命中）。DB 依赖腿无 DSN 按设计 skip，留 W3/W5/W6；-race 本机无 gcc，只认 CI。**W0-3 C2 核实**：research_tool vault 镜像回落有契约授权（legacy §3.3/§3.5 + agent db-schema.md:73 + hermes tools yaml:445），不构成违规；治理观察一条（C2 规范文本住归档层）留 W1 G-4。日志：`C:\Users\ruoxi\.qoder-cn\plans\audit-w0\<repo>.log`。

#### 2026-11-13 五角审查 · 档 2（产品设计）

> 来源：`tellurion-docs:docs/reviews/2026-11-13/01-product-design.md`。本档每条先判性质（能力已具备未暴露 / 承诺写高 / 不该做 / 真缺功能），再决定立单或挂起；需主任拍板的标 ⏸ 并写重开条件。

### CORE-S1-UNATTENDED-AUTH-PATH · 真鉴权（第 1 态）下「无人干预」通路的服务凭证与档位 [P1] ✅ 2026-12-01

> 档 2（产品设计）· 来源：`CORE-S1-EXIT-EVIDENCE` 的前置缺口（隔离全栈已在真鉴权下跑通 3 轮 explore）· 顺序 2-1 前置 · 依赖：agent 数据读凭证、core 服务档位、data 读面鉴权

- **① 目标**：把「无人干预」通路从开放态（无 `JWT_SECRET`）搬到**真鉴权**（第 1 态）下成立：服务身份能读 data、能起 backtest 与 walk-forward、能登记策略产物，且 `healthz` 探针与首个管理员照样可用。
- **② 上下文**：2026-12-01 本地隔离栈（`tellurion-realauth`）冷启动实测出四处断点：① agent 的 `DataSourceClient` 完全不带 token，`JWT_SECRET` 一配就断在「指数别名 → 成分股」「lookback 日历」两处 401；② `POST /api/walkforward` 挂在 Trader 档，`service:agent` 403（与 `POST /api/backtest` 是同一个 `BacktestClient`、同一个 token）；③ `/healthz` 漏在 `pkg/auth.publicPaths` 外，第 1 态下探针 401 → compose healthcheck 判 unhealthy → `depends_on: service_healthy` 卡死整栈（开放态中间件 no-op 所以从未暴露）；④ compose 的 analysis-service 段没注入 `data_service.token`，`internal/listingseed` 拉 listing-windows 401，启动日志只报 degraded、回测票池退化成 `pool_source=current`（生存偏差）。
- **③ 要求**：① core 把 walk-forward 移入 Service 档并留裁决理由；② core 的探针白名单补 `/healthz`；③ compose 给 analysis-service 注入 `service:core` 身份的 `DATA_SERVICE_TOKEN`（变量名 `CORE_DATA_SERVICE_TOKEN`，与 agent 的 `service:agent` 分开）；④ agent 的 `DataSourceClient` 支持 `data_service.token`，空值不发头（开放态行为不变、真鉴权态显式 401 而非静默降权）；⑤ 改档位、改白名单、加 token 三处各留一条回归用例 + 破坏验证；⑥ 交付一套可复跑的隔离覆盖层 `deploy/compose/real-auth.override.yml`（独立 project/端口/卷/库）。
- **④ 约束与非目标**：不改 S1 出口定义（100 次连续实验仍是 `CORE-S1-EXIT-EVIDENCE` 的事）；不放宽任何既有档位（walk-forward 是 any-of 的**新增**档位，trader/admin 照旧可调）；不为「让服务 token 通过」把路由挪进 Public；不碰正在跑的 `tellurion-next`（不重启、不改其 .env、不写它的库）。
- **⑤ 验收**：① `go test ./cmd/analysis -run 'TestRoutePolicy|TestHealthz'` 全绿，且破坏验证可复现（把 walk-forward 挪回 Trader 档 ⇒ service token 403；把 `/healthz` 移出白名单 ⇒ 探针 401）；② 真鉴权隔离栈冷启动：`POST /api/backtest` 无 token ⇒ 401、`service:agent` ⇒ 过策略层、`POST /api/execution/orders` 带服务 token ⇒ 403；③ 启动日志出现 `listing_seed windows=5925 delisted=344`（而非 degraded）与 `auth: JWT enabled`；④ 3 轮无人干预 explore 无环境失败，逐条 attempt 终态落在 `ai.experiments`。
- **⑥ 边界**：凭证签发沿用 `tools/issue_service_token.go`（不新造签发路径）；服务身份拆分口径归 core（`service:core` vs `service:agent`），agent 侧只消费 `DATA_SERVICE_TOKEN`；LLM 生成的非法策略（`type=custom`、`zero_trades`）属「invalid」研究结果，不在本条修。

- **施工记录（2026-12-01，提交 `313a532`）**：① `cmd/analysis/route_policy.go` 把 `POST /api/walkforward` 从 Trader 移入 Service 并写裁决注释；`route_policy_rev17_test.go` 新增 `TestRoutePolicy_WalkForwardIsServiceTier`（只挂中间件+策略层的裸路由：service⇒200、viewer⇒403），原「Service 档恰好一条」改为钉住两条。② `pkg/auth/middleware.go` 白名单补 `/healthz`；`cmd/analysis/healthz_test.go` 新增 `TestHealthzIsReachableUnderRealAuth`（真鉴权下 /healthz、/readyz 必须 200；非公开路径仍 401）。③ `docker-compose.yml` analysis-service 段注入 `DATA_SERVICE_TOKEN: ${CORE_DATA_SERVICE_TOKEN:-}`、ai-service 段注入 `DATA_SERVICE_TOKEN: ${DATA_SERVICE_TOKEN:-}`。④ `deploy/compose/real-auth.override.yml`：project `tellurion-realauth`，端口 9081/9085/9086/9090/9091、PG 55432，独立卷 `realauth-pgdata`（`!override` 覆盖宿主端口，避免与 `tellurion-next` 的 8081/15432 相撞）。⑤ 真栈实测：无 token `POST /api/backtest` ⇒ 401；`service:agent` 打 `/api/walkforward` 与 `/api/backtest` ⇒ 均非 403（400 = 过了策略层、倒在参数校验）；`service:agent` 打 `/api/execution/orders` ⇒ 403；启动 `listing_seed windows=5925 delisted=344`、`auth: JWT enabled`；3 轮 explore 6 条 attempt：4 completed / 2 invalid（`type=custom` YAML、`zero_trades`）/ 0 环境失败，`ai.ai_costs` 8 calls、$0.016303。证据与失败分类见 [`reports/realauth-2026-12-01/summary.md`](../reports/realauth-2026-12-01/summary.md)。

- **重验记录（2026-12-01 第二批：重建镜像后复验）**：
  - **姿态（一条里写全，便于按同一口径复跑）**：compose project `tellurion-realauth`，`-f docker-compose.yml -f deploy/compose/real-auth.override.yml`；容器 `pg`（`127.0.0.1:55432`）/ `data-service`（9081）/ `analysis-service`（9085）/ `ai-service`（9086）/ `strategy`（9090）/ `broker`（9091）；库是本栈自带 `postgres:16-alpine` 的 `tellurion`（`market` schema 从 `tellurion-next` **只读** dump 恢复），**不是** `tellurion-next` 的 `15432`，也没碰它的容器/`.env`。
  - **env**：`JWT_SECRET`（进程内存随机 48 字，签完即弃、不落盘不打印）、`CORE_DATA_SERVICE_TOKEN` / `DATA_SERVICE_TOKEN` / `CORE_SERVICE_TOKEN` / `STRATEGY_ASSET_TOKEN`（`tools/issue_service_token.go` 签：`service:core`=`data:read`、`service:agent`=`run:execute,run:read`）、`AUTH_INSECURE=false`。两服务启动日志均 `auth: JWT enabled`，core 另有 `listing_seed windows=5925 delisted=344`（=`service:core` 读 data 生效）。
  - **镜像代次（这条决定了结论的适用范围）**：首轮结论来自 2026-11-30T19:46 的旧镜像，而两仓之后都有 runtime 变更（agent `212ef12` 委员会交付前开会 / `b516f49` diag；core `5ae5858`、`7f04bc0` walkforward、`107d829` backtest）⇒ 先 `docker compose build analysis-service ai-service data-service` 重建，再跑。**下面的结论只对这批重建镜像成立**，重建时间与两仓 HEAD 记在 `reports/realauth-2026-12-01/summary.md §7`。
  - **鉴权面（成立）**：无 token / 错 token 打 core `POST /api/backtest`、ai `POST /api/explore/runs` ⇒ 全 401（`missing Authorization header` / `invalid or expired token`）；`service:agent` 打 `/api/backtest` ⇒ 400（过策略层）、`/api/execution/orders` ⇒ 403（Trader 档没被顺手放宽）；`service:agent` 能直接起 explore（空 body ⇒ 400 binding = 已过鉴权）。
  - **无人干预（两轮 max_tries=1，2026-10-01..11-13，`stock_pool=["csi300"]`；一轮服务身份 seed 2001、一轮 admin JWT seed 2002）**：两轮都**启动成功**，但两条 attempt 都倒在同一点 —— `HTTP 400 code=bad_request：initial_capital 必填且必须为正有限值（未填与 0 都拒，不再默认 1e6），得到 0`；`ai.experiments` 两行 `status=failed`，原因同文。
  - **判定**：**鉴权这一段在真鉴权下成立**（凭证、档位、探针、读面全通；全程无鉴权失败：data-service 32,506 次读 0 次 401/403，core 侧 401/403 只有我自己打的负向探针）；**但「无人干预跑完一次实验」在当前 HEAD 不成立**，卡点与鉴权无关，是 `CORE-AGENT-BACKTEST-INITIAL-CAPITAL-DRIFT`（agent 的 `pkg/ai/client.BacktestRequest` 没有 `initial_capital`，core AD-3 起必填）。本单不修，已另立条目 —— 不用手工补参数把证据糊过去。
  - 附：旧镜像下状态响应 `admission` 为 `null`；重建后两轮都是 `rejected`（`212ef12` 之后委员会在交付前开会），与 AD-3 失败一致。

### CORE-AGENT-BACKTEST-INITIAL-CAPITAL-DRIFT · agent 的 explore 回测请求缺 `initial_capital`，AD-3 之后必然 400 [P1] 🔶 ①②③ 已落（`tellurion-agent d7df2e3`），④ 被锁闸门挡住 2026-12-01

> 来源：`CORE-S1-UNATTENDED-AUTH-PATH` 第二批重验（重建镜像后实测）· 跨仓：修在 `tellurion-agent`

- **① 判定**：契约漂移，不是鉴权也不是环境。core 侧 `contracts.BacktestRequest.Validate()` 与 [engine.go:671-679](file:///c:/Users/ruoxi/Workspace/tellurion/pkg/backtest/engine.go#L671-L679) 自 AD-3 起要求 `initial_capital` 为正有限值（未填与 0 都拒、不再兜 1e6）；agent 侧 `pkg/ai/client/backtest_client.go:178` 的 `BacktestRequest` 结构**没有这个字段** ⇒ 出网请求恒缺该键，第一次回测就 400。
- **② 证据（2026-12-01，真鉴权隔离栈，镜像按当时 HEAD 重建）**：两轮 explore（服务身份一轮 / admin JWT 一轮）attempt 均 `failed`，错误原文「用户输入错误（client.RunBacktest）：回测请求（HTTP 400，code=bad_request） —— core 以 4xx 拒绝：initial_capital 必填…得到 0」，`ai.experiments` 两行同因；同上栈的负向/正向鉴权探针全绿，说明卡点是请求形状而非凭证。open 姿态同样会红。
- **③ 要求（修复口径）**：① 本金来源必须**单一且可追** —— 取 agent 侧 `pkg/ai/yaml` 生成配置里已有的 `backtest.initial_capital`（现按意图默认 1e6），不另造常量、不在 explore handler 里替用户填；② 出网 body 必须带 `initial_capital`（`omitempty` 不得吃掉它）；③ 判据：单测钉住「出网 body 含 `initial_capital` 且 > 0」，破坏验证 = 去掉该字段 ⇒ 用例红；④ 真栈一轮 explore 的 attempt 到 `completed`（或研究级 `invalid`），且 `ai.experiments` 有终态。
- **④ 约束与非目标**：不在 core 侧恢复 1e6 兜底（AD-3 的裁决就是删掉它）；不改 walk-forward 的必填口径；不用「驱动脚本手工补字段」代替修复。
- **⑤ 边界**：修在 `tellurion-agent`（客户端与 runner）；core 只消费，本仓不动作。

- **施工记录（2026-12-01，`tellurion-agent d7df2e3`）**：
  - **口径实现**：`client.BacktestRequest` 增 `InitialCapital float64`（json tag `initial_capital`，**不带 `omitempty`**：缺键要看得见）。唯一来源 = 本次运行 YAML 的 `backtest.initial_capital`：pipeline 在 `runBacktest` 里唯一一次经 `client.WithInitialCapital` 下传（跨仓冻结的 `BacktestRunner` 签名装不下第四个参数，ctx 是本仓既有的运行期声明通道，同 `WithStockPool`/`WithDateRange`）；`cmd/ai` 与 `agents` / `strategy` 四处 DTO 构造点只搬运、不补默认值。YAML 没声明时下传 0，由闸门拒绝。
  - **出网前闸门**：`RunBacktest` 对「≤0 / NaN / ±Inf」返回 `ErrInitialCapitalInvalid`（三要素：平台配置 / 点名 `initial_capital` / 指向 YAML 来源）且**一次请求都不发** —— 没有声明面的通路（`backtest.run` 工具直接调适配器、无 YAML）就是这样 fail-closed，不发明 1e6。
  - **判据**：agent 仓 `go build ./... && go test ./...` 全绿；新用例 `pkg/ai/client/backtest_capital_test.go`（出网体必带且为正有限；0/负数/NaN/+Inf 必红且零请求；tag 不带 `omitempty`）、`cmd/ai/http_runner_test.go` 两条（250000 原样搬运 / 无声明 fail-closed）、`pkg/ai/pipeline/capital_declaration_test.go`（两次运行 250000 / 700000 各取各的；YAML 缺声明不得补 1e6）。
  - **破坏验证（复红后逐字还原复绿）**：pipeline 来源改写死 `1_000_000` ⇒ 两条 pipeline 用例红；`http_runner` 改 `1_000_000.0` ⇒ 搬运用例红；去掉客户端闸门 + tag 加 `omitempty` ⇒ 负面腿与线上形状用例红。
  - **真栈（`tellurion-realauth`，镜像按 `d7df2e3` 重建）**：`ai.experiments` 10 的「initial_capital 必填…得到 0」不再出现；出网体取证（客户端临时打印 marshal 后 body，抓完逐字还原并重建镜像）为 `…"end_date":"2026-11-13","initial_capital":1000000,"strategy_params":{…}`；同栈 core 探针「带锁（`next_open`/0.001/0.0003）不带本金 ⇒ 400 initial_capital」「同一锁 + `initial_capital=1000000` ⇒ 200 且跑到终态 `invalid`（现金 1e6 未动）」—— 确认 AD-3 未被放宽，且锁闸门先于本金闸门。
  - **④ 未达成（不声称通过）**：三次 explore（run `94b605e1` / `b527e832` / `c70bec66`）attempt 全 `failed`、`stopped=exhausted`、admission `rejected`，错误已从 `initial_capital` 换成 `params_unlocked` —— 卡点是**下一道门**：探索链路没有任何 `locked_params` 声明面（core 闸门 `754cfd9` 之后，无人干预探索按设计一步都跑不下去）。已立 `tellurion-agent:AGENT-V2-V40-EXPLORE-LOCKED-PARAMS`（⏸ 待裁决锁的来源面 A/B/C，推荐 A：YAML 即产物声明面）。**未用驱动脚本手工补字段顶替修复**。
  - **附带发现（本仓不改，另单）**：`docs/openapi.yaml` 的 `BacktestRequest.initial_capital` 仍写 `default: 1000000` 且不在 `required` 列表，与 AD-3「必填、删掉 1e6 兜底」的口径不一致 —— core 文档侧漂移。

### CORE-WALKFORWARD-REPORT-NONFINITE · walk-forward 报告含 NaN 时被吞成「200 + 空 body」 [P1] ✅ 2026-12-01

> 档 3（实现）· 来源：`CORE-S1-UNATTENDED-AUTH-PATH` 的真实链路补测（真鉴权隔离栈）· 顺序 2-2 · 依赖：无

- **① 目标**：`POST /api/walkforward` 的成功路径不得返回「200 + 空 body」；报告里的非有限浮点要有明确的契约（`null` / 省略 / 报错），并让 agent 侧能区分「指标未定义」与「调用失败」。
- **② 上下文**：`pkg/backtest/walkforward` 的 `oosVsTrain := math.NaN()`（trainSharpe ≤ 1e-9 即赋值，见该文件 REV-20 注释）会原样进入 `domain.WalkForwardResult.OOSvsTrain`。`encoding/json` 不支持 NaN/Inf，`json.Marshal` 必然报错；而 gin 的 `Context.Render` 在 Render 返回错误时只记进 `c.Errors` 再 `Abort`，收尾时 `WriteHeaderNow` 补 `200` —— 于是客户端收到 **200 + `Content-Length: 0`**。2026-12-01 在 `tellurion-realauth`（第 1 态）实测 3 次真实调用（1 窗 / 5 窗 / 300 只票 × 30 日）全部命中，`service:agent` 完全合规却拿不到报告；agent 的 `RunWalkForward` 只会报 `unexpected end of JSON input`。
- **③ 要求**：(a) handler 不再用 `c.JSON`，改为显式 `json.Marshal`，杜绝「伪装成功的空响应」；(b) **非有限值写 `null`、字段保留不省略**——省略会与「字段不存在」混淆，500 会因一个窗口指标未定义废掉整份报告；(c) 在该对象上附 `undefined_metrics`（`metric` 路径 + `reason` 成因），消费端据此显式判「未定义」，不得把 `null` 当 0；(d) **500 只留给真正畸形的报告**（结构不可序列化），并保留点名原因的报错。
- **④ 约束与非目标**：不改 `OOSvsTrain` 的既有 json tag（REV-20 已明确「字段名是历史遗留、含义以注释为准」）；不把 NaN 静默替换成 0 又不留痕（那会把「未定义」伪装成「零衰减 = 最好」）；不在 handler 里做字段级改写（契约归 contracts）。
- **⑤ 验收**：① `TestWriteWalkForwardReport_MalformedReportFails`（结构畸形 ⇒ 返回错误、不写 body、不刷状态码）与 `TestWriteWalkForwardReport_NonFiniteIsEncodable`（真 `WalkForwardReport` 带 NaN ⇒ 200 + null + 清单）双绿，破坏验证可复红；② contracts 侧 4 条用例（null+清单 / 嵌套窗口各带清单 / 有限值无清单 / 解码端可读未定义）绿，`check_api_surface` 与 `check_surface_freeze` 绿；③ 真栈三形状（单窗 / 多窗 / 小票池）全部 **200 且 body 非空**，`avg_degradation` 与 `oos_vs_train` 为 `null` 且带 `undefined_metrics`。
- **⑥ 边界**：非有限值的对外表示由 contracts 定义（下游只消费）；引擎侧「什么时候产生 NaN」不改语义；agent 侧的「未定义态」渲染归 `tellurion-agent`，不在本仓做。

- **施工记录（2026-12-01，裁决后收口）**：
  - contracts `2fb395f`：新增 `domain/walkforward_json.go`——`WalkForwardResult` / `WalkForwardReport` 各实现 `MarshalJSON`（逐字段判有限性，非有限写 `null` 并登记 `UndefinedMetric{Metric,Reason}`）、`UndefinedMetricNames` 辅助；`windows` 恒存在，嵌套窗口走各自 `MarshalJSON`（各带自己的清单）。`docs/API.md` 登记 4 个新导出符号并重生成 `docs/api-surface.txt`。
  - core `handlers_walkforward.go`：`writeWalkForwardReport` 显式 marshal；失败回 500 且消息改为「500 只留给畸形报告，不为未定义指标」，NaN 不再走 500（由 contracts 负责）。
  - 运行时复验（重建镜像 + recreate 一套新栈，admin 口令与 token 未保留、按 runbook §5.1 重建即可）：单窗 `HTTP=200 SIZE=2095`、多窗 `200 SIZE=16284`、小票池 `200 SIZE=33458`（5 窗），`avg_degradation=null` + `{"metric":"avg_degradation","reason":"train_sharpe ≈ 0 ⇒ 分母 ≈ 0 ⇒ 比值无定义"}`，`windows[0].oos_vs_train=null` 且带自己的清单。修复前同一台栈上三种形状全部 `200 + Content-Length: 0`。
  - 证据：`reports/realauth-2026-12-01/summary.md` §6 与 `wf-verify.log`。

### CORE-WALKFORWARD-LEAKAGE-ENTRY · 生产 WFA 入口：隔离带强制 + 服务端测试窗锁 + 报告自证（含跨仓消费者破坏性变更）[P1] 🔶 core 腿已落，消费方待跟

> 来源：2026-12-01 对抗复核（临时仓 `tw-adv-v27` @ `40b8151`，`adv_purge_embargo_test.go` / `adv_oos_lock_test.go`）· 依赖：无

- **① 目标**：`POST /api/walkforward` 与 `/api/batch` 的 walk-forward 一律带**真**隔离带；未锁定测试窗的 WFA 报告不得声称「OOS 有效」；批量侧 WFA 失败必须是**任务失败**。
- **② 上下文（三处 fail-open）**：(a) `cmd/analysis/handlers_walkforward.go` 与 `pkg/backtest/batch/batch.go` 都不设 `PurgeEmbargo`/`TestWindowLock` ⇒ 所有真实 WFA 报告折间 gap 恒为 0；(b) `batch.runSingleTask` 把 `wfErr` 只写成一条 Debug（"Walk-forward skipped for this task"）后任务仍 completed ⇒ 泄漏触发的作废退化成「少一份报告」；(c) 锁可选且可重铸 —— `OOSLock.Digest` 是无密钥自算指纹，客户端把 `test_days` 改大后重铸一把自洽的锁，`Verify` 照样放行。
- **③ 要求**：① 缺隔离带（缺字段 / 两项皆 0 / 负数）⇒ 400 且不产出报告，不代填魔数默认值；② 测试窗锁由服务端按同一份交易日历签发并进程内登记，**不接受客户端递交的锁**（带 `test_window_lock` 直接 400），同一身份（策略⊕股票池⊕起止日期）改参即拒；③ 每份报告带 `leakage_control` 自证块（生效隔离带 + 来源、锁 Digest/折数/签发时间、`oos_valid`/`oos_status`）；④ 批量 `run_walk_forward=true` 要求 `wf_purge_days + wf_embargo_days ≥ 1`，批量不签发锁 ⇒ 结果显式 `oos_valid=false`/`unlocked` + 警告；⑤ WFA 任一失败（含引擎未装配、股票池为空、日历取不到）⇒ 该任务 `failed`。
- **④ 约束与非目标**：只动 `cmd/analysis`、`pkg/backtest/batch`、`docs/openapi.yaml` 与对应测试；不动 `pkg/ledger` / `pkg/risk` / `pkg/mining` / `internal/repoguard/**` / `pkg/backtest/walkforward`；不引入存储（`walk_forward_reports` 持久化已退役）；不改回测数值语义。
- **⑤ 验收（可机械执行）**：`TestADV_BandCanNeverBeSkippedSilently`（隔离带缺失/为 0/为负 ⇒ 400 且零窗口请求）、`TestADV_LockOmission_CannotBypass`（摘掉锁的改参请求仍被拒且不再跑窗口）、`TestADV_LockForgery_ClientLockRejected`（库内自洽的伪造锁 ⇒ 入口 400）、`TestADV_BandAndLockAreAttested`（报告 Digest 与同日历同参数独立算出的锁一致）、`TestADV_BatchWalkForwardRequiresBand` / `...FailureFailsTask` / `...BandIsAppliedAndUnlocked` 常驻绿；破坏验证：去掉 handler 的 `purge_embargo` 守卫 ⇒ 隔离带用例复红，把批量 `wfErr` 改回 Debug ⇒ 任务失败用例复红（临时 worktree 内做，共享树只留终态）。
- **⑥ 边界 / 跨仓消费方（破坏性变更）**：`POST /api/walkforward` 现在要求 `purge_embargo`、带 `test_window_lock` 直接 400；`/api/batch` 的 `run_walk_forward=true` 需要 `wf_purge_days`/`wf_embargo_days`。**待跟**：`tellurion-ui:UI-WALKFORWARD-LEAKAGE-ENTRY`（`web/src/pages/WalkForwardBatch.vue` 的 `handleWalkForward` 未带 `purge_embargo`；批量 tab 未带 `wf_purge_days`/`wf_embargo_days`）、`tellurion-agent:AGENT-WALKFORWARD-LEAKAGE-ENTRY`（`pkg/ai/tools/builtin/walkforward_tool.go` 未带 `purge_embargo`，部署后该工具会 400）。core 侧不改这两仓；锁记录的已知边界（进程内存、重启后首跑重签、身份键不含 `strategy_params`/数据版本）写进 openapi 与代码注释。

- **施工记录（2026-12-01，`e4e13ac`）**：`cmd/analysis/walkforward_leakage.go` 新增自证块与服务端锁登记（`LeakageControl` / `oosLockRegistry`：按身份签发、复判、失败回滚）；`handlers_walkforward.go` 强制 `purge_embargo`（缺/0/负 ⇒ 400）、拒收客户端 `test_window_lock`、成功响应并入 `leakage_control`（先让报告自己的 `MarshalJSON` 处理 NaN/Inf，再挂自证块，不破坏 `null + undefined_metrics` 口径）；`pkg/backtest/batch` 增 `wf_purge_days`/`wf_embargo_days` 与 `Run` 守卫、WFA 失败判任务失败、结果带未锁定自证块。
  - **判据（实跑）**：`go test ./pkg/backtest/batch/ ./cmd/analysis/ -count=1` → `ok 0.129s` / `ok 6.696s`（含 `TestADV_BandCanNeverBeSkippedSilently` / `TestADV_LockOmission_CannotBypass` / `TestADV_LockForgery_ClientLockRejected` / `TestADV_BandAndLockAreAttested` / `TestADV_BatchWalkForward*`）。
  - **破坏验证（临时 worktree `tw-leak-verify` @ `e4e13ac`，用完即删，共享树只留终态）**：① 把 handler 的 `purge_embargo` 守卫拆掉 ⇒ `TestADV_BandCanNeverBeSkippedSilently` 复红（缺隔离带的请求从 400 变 500）；② 把 `runSingleTask` 的 `wfErr` 改回「只记 Debug、照常 completed」⇒ `TestADV_BatchWalkForwardFailureFailsTask` 与 `...ConfigMissingIsTaskFailure` 复红（`got "completed"`）。两处逐字节还原后复绿。
  - **顺带发现（登记不实施，属 contracts 仓）**：`domain.WalkForwardParams` 没有 json tag，`encoding/json` 只做大小写不敏感匹配 ⇒ 原 handler 直接绑 `backtest.WalkForwardRequest` 时，openapi/前端/agent 发的 `walk_forward_params`（snake_case）**整段被静默丢弃**、按默认 250/60/60 跑。本单在 handler 侧新增线上形状 DTO（`walkForwardRequestPayload`）显式绑定，使「请求里写的窗口参数」真的生效；contracts 加 tag 属另一仓，未动。

### CORE-V2-V40-LOCKED-PARAMS-ENTRY · 回测入口强制 `locked_params`：未锁定拒跑 + 锁定但改过检出 [P1] 🔶 core 腿已落，消费方待跟

> 档 5（v2 门禁）· 来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §W5 `I-V40.P2` / 判据 `E-V40-1`；高层设计 V-40.P2「锁定不可改：调用方只能提供允许变化的输入；试图覆盖锁定参数即失败」· 依赖：无（`I-V40.P1` 的 Skill 契约是锁的**来源**，不是本单前置 —— 本单只保证「声明值 == 实际值」）

- **① 目标**：`POST /api/backtest`（同步 legacy 与异步 job 两条腿）在**执行/提交之前**强制参数锁定：没有 `locked_params` 的运行不得被当作可复现结果（拒跑，不产出任何产物）；声明了锁定但与实际运行参数不一致的，必须被检出并拒绝。
- **② 上下文（门禁未建时的实测口径）**：入口此前对「这次 run 用什么测量口径跑」没有任何前置声明 —— `slippage_rate` / `commission_rate` 来自部署配置、`fill_timing` 来自请求或默认，结果面与 provenance 都没有可区分「同一口径下的两个样本」与「两个口径」的声明。施工中还实测到一个更要紧的缺陷：**滑点有两套默认值并存** —— 撮合（执行服务 fixed 模型）未配置时用 `fees.FixedSlippageRate`（0.1%），`backtest.Config` 的默认却是 `fees.DefaultSlippageRate`（0.01%），于是①同一个 run 里进场走执行服务付 0.1%、止损/止盈出场走 `Tracker.ExecuteTrade` 只付 0.01%；②配置里写 0.0001 既不等于「不配置」，也不等于文档声称的默认值 —— 配置项在骗人。已在同一收口批次里合并为单一口径（见下条施工记录）。
- **③ 要求**：① 三个键全部必填（`fill_timing` / `slippage_rate` / `commission_rate`），半套锁定等于没锁；② 缺锁定 ⇒ `params_unlocked` + 400，**不执行、不落库、不提交编排**；③ 锁定值 ≠ 实际值 ⇒ `locked_params_drift` + 400，点名键、锁定值、实际值；④ 未知键 / 缺项 / 非已知成交口径 ⇒ `locked_params_invalid` + 400（fail-closed，不静默忽略）；⑤ 「实际值」单源取自引擎读口（`EffectiveCostCaliber` + `EffectiveFillTiming`），闸门不得自己另算一套。
- **④ 约束与非目标**：只动 `cmd/analysis`、`pkg/backtest`（新增只读访问器）、`docs/openapi.yaml` 与对应测试、`e2e/tests` 的那条真栈用例；不动 `pkg/risk` / `pkg/ledger` / `internal/repoguard/**` / `pkg/backtest/walkforward`；**不改**冻结四契约（`locked_params` 是 API 层声明，不进 `BacktestRequest`、不进 `run_spec_hash`）；不改引擎算法与指标口径；不新增存储（provenance 列清单仍冻结在 QT-63）。
- **⑤ 验收（可机械执行）**：`go test ./cmd/analysis/ -run TestLockedParams -v` 全绿（11 条：缺块拒跑 / 覆盖检出 / 配置旋钮≠实际口径 / 一致放行 / 未知键 / 缺项 / 空块 / 野成交口径 / 异步缺块不提交 / 异步改过不提交 / 异步一致提交）；两条腿都断言「零执行、零落库、零提交」。
- **⑥ 边界 / 跨仓消费方（破坏性变更）**：core 的锁只保证「声明值 == 实际值」，**锁的来源可信性**（谁能签发锁定值）归 `tellurion-agent` 的 Skill 契约（`I-V40.P1`）。当前入口要求锁定块 ⇒ 任何还没带 `locked_params` 的消费方会 400。**待跟**：`tellurion-agent:AGENT-V2-V40-LOCKED-PARAMS`（`pkg/ai/tools/builtin` 的回测工具未带 `locked_params`，部署后会 400；同时是 Skill 契约的落点）、`tellurion-ui:UI-V2-V40-LOCKED-PARAMS`（`web/src/pages` 的回测提交未带 `locked_params`）。**2026-12-01 真栈实测补一条**：无人干预探索链路（`pipeline.runBacktest` → `HTTPBacktestRunner`）同样没有锁声明面，本金补齐后每次回测仍 400 `params_unlocked`，见 `tellurion-agent:AGENT-V2-V40-EXPLORE-LOCKED-PARAMS`（⏸ 待裁决锁的来源面）。**挂起（本仓后续单）**：见 `CORE-V2-V40-LOCKED-PARAMS-RECORD`。

- **施工记录（2026-12-01，`754cfd9`）**：
  - `cmd/analysis/backtest_locked_params.go`（新）：闸门本体。三个 wire code 分开（`params_unlocked` / `locked_params_invalid` / `locked_params_drift`），`DisallowUnknownFields` + 三键必填 + 成交口径枚举校验；费率比对容差 1e-12（只为吸收末位浮点差，远小于任何有经济含义的档位）。
  - `pkg/backtest/cost_caliber.go`（新）：`Engine.EffectiveCostCaliber()` —— 实际口径的唯一读口，滑点复用 `effectiveExecutionCost`（与 provenance 的 `run_spec_hash` 同源）、佣金取 `WithDefaults` 后的 `config.CommissionRate`；零值引擎（`&backtest.Engine{}`）不 panic，如实回落 `config`（0/0）。
  - `cmd/analysis/handlers_backtest.go`：`backtestRequestEnvelope` / `asyncBacktestRequest` 各加 `locked_params`（API 层字段，同 `market` 的理由不进冻结契约）；同步腿在 `runner.RunBacktest` 与放宽写超时**之前**过闸门，异步腿在 `tasks.Submit` **之前**过闸门；通过后记一条 Info（成交口径 + 两项费率）作为审计留痕的起点。`api_index.go` 描述同步更新。
  - `docs/openapi.yaml`：`BacktestRequest` / `CreateJobRequest` 增 `locked_params`（指向新 `components/schemas/LockedParams`），`POST /api/backtest` 的 `400` 写明三种 code 的语义与「两条腿同一道闸门」。
  - **判据（实跑）**：`go test ./cmd/analysis/ -run TestLockedParams -count=1 -v` → 11/11 通过；`go test ./cmd/analysis/ -count=1` → `ok 6.622s`；`go build ./... && go vet ./...` 全绿。
  - **本仓全量（实跑）**：`go test ./... -count=1` → 除 `tellurion/e2e/tests` 外全绿；该包含两条**需要活栈**的用例（`TestOHLCVAPI_DataRetrieval` 报 `start_date and end_date required`、`TestExecutionService_OrderPersistence` 报 `OHLCV not found`），失败原因是本机没有已同步数据的 e2e 栈，与本单无关（同包含 `TestBacktestAPI_EndToEnd`，本单已给它补上锁定块，待活栈复跑）。
  - **破坏验证（临时 worktree `tw-v40-verify` @ `754cfd9`，用完即删，共享树只留终态）**：① 让 `enforceLockedParams` 直接 `return nil`（闸门未建）⇒ 9 条拒跑/检出用例复红（`MissingBlock` / `Override` / `ConfiguredRate` / `UnknownKey` / `Partial` / `Empty` / `UnknownFillTiming` / `AsyncUnlocked` / `AsyncDrift`），3 条放行型用例仍绿（符合预期）；② 把 `EffectiveCostCaliber` 的滑点源从 `effectiveExecutionCost()` 改成 `e.config.SlippageRate`（比对了但比错了）⇒ `ConfiguredRateIsNotEffectiveRate` 与两条放行用例复红。两处逐字节还原后复绿。
  - **顺带发现（登记不实施，属其他仓/其他单）**：异步信封仍接收 `commission_rate` / `slippage_rate` 却**不写进 run_spec**（`buildAsyncRunSpec` 不转发），所以这两个字段在异步腿上一直是装饰；本条不改它的语义，只把「声明值 == 实际值」钉死 —— 异步腿的锁定口径因此按部署实际值比对。
  - **同批收掉的缺陷（`滑点两套默认值`）**：`pkg/backtest/constants.go` 的 `DefaultSlippageRate` 改为别名 `fees.FixedSlippageRate`（0.1%，= 撮合口径），`engine.go` 的 `NewEngine` / `NewEngineWithOptions` 都把 config 的生效值显式交给执行服务（删掉 REV-19 的 `explicitSlippageRate` 与「传 0 让执行服务回落」）。效果：未配置 ⇒ 两条成交路径都 0.1%（生产进场数值不变）；显式配 0.0001 ⇒ 两条路径都 0.01%（此前 tracker 那条是否跟随纯属巧合）。**行为变更只有一处**：止损/止盈出场与无执行服务兜底路径从 0.01% 提到 0.1%（更保守），已写进 `docs/SPEC.md`「滑点口径」。
    - 用例：新 `pkg/backtest/slippage_caliber_test.go` 钉「未配置时 配置默认值 == 执行服务值 == 闸门读口值 == fees.FixedSlippageRate」、「显式 0.0001 两条路径同值」、两个构造器同默认；`constants_drift_test.go` 把该常量的别名目标改为 `fees.FixedSlippageRate` 并加 `NotEqual(fees.DefaultSlippageRate, ...)`；原 `engine_rev19_slippage_test.go` 被上述用例取代后删除（REV-19 的装配语义仍在，只是不再需要「抓默认值覆盖前的原始值」这套绕法）。
    - **破坏验证**：① 把 `DefaultSlippageRate` 改回 `fees.DefaultSlippageRate` ⇒ `TestSlippageCaliber_*` 与 constants 漂移守卫复红；② 删掉 `NewEngine` 里 `SlippageRate: config.SlippageRate` 那一行（回到「传 0 回落」）⇒ 两条 `TestSlippageCaliber_*` 复红。逐字节还原后复绿（在隔离 worktree `tw-v40-caliber` 做，共享树只留终态）。
  - **顺带发现的残留（已升级为缺陷 + 外发单，见下两条）**：`fees.DefaultSlippageRate`（0.01%）仍留在 contracts，且仍是 `fees.DefaultAShareFees` 的默认 —— 「回测 0.1%、模拟盘 0.01%」的对比失真，登记为 `CORE-V2-V40-SLIPPAGE-DEFAULT-SPLIT`，外发给 `CONTRACTS-V2-V40-SLIPPAGE-DEFAULT-SINGLE-TRUTH`。

### CORE-V2-V40-SLIPPAGE-DEFAULT-SPLIT · 缺陷：回测按 0.1%、模拟盘按 0.01%（同一名字两种含义）[P2] ✅ 已收口（contracts v0.14.0，2026-12-01）

> 档 5（v2 门禁）· 来源：`CORE-V2-V40-LOCKED-PARAMS-ENTRY` 施工实测 · 收口依赖：`CONTRACTS-V2-V40-SLIPPAGE-DEFAULT-SINGLE-TRUTH`（已按 A 方案发 v0.14.0）

- **① 现象（可复现）**：core 引擎（回测/撮合）的默认滑点 = `fees.FixedSlippageRate` = **0.1%**（V-40 收成单一口径，`4fab448`）；contracts 的 `fees.DefaultSlippageRate` = **0.01%**，且它是 `fees.DefaultAShareFees.SlippageRate` 的默认（`contracts/fees/ashare.go:201,226`），`contracts/docs/API.md:153` 还写着它是「回测真实性旋钮」。后果：①回测 → 模拟盘这一步的对比天然带 10 倍滑点差，报告里看不出来源；②两个常量都叫「default slippage」，一个 0.01% 一个 0.1%，配置与文档读者无法从名字判断域。
- **② 判定口径（什么算修好；A/B 二选一，不许含糊，也不许只写「已登记」）**：
  - **A 单一默认**：全系统滑点默认只有一个值。判据：一条测试同时断言 paper 侧默认与引擎默认相等（contracts `fees.DefaultAShareFees.SlippageRate` == core `backtest.DefaultSlippageRate`），且 `docs/API.md` 不再保留第二套「回测默认」说法。
  - **B 显式分域**：允许不同但**名字必须表达域**（如 `PaperSlippageRate` / `BacktestSlippageRate`），且有成文断言「二者不同是被批准的」。判据：contracts 侧测试断言两常量名→值逐一对应且互不别名，core 侧 drift 守卫改取分域名，`docs/API.md` 与 core `docs/SPEC.md` 两侧口径表互相指认。
  - **反判据（任一成立即视为没修好）**：还能写出一句不误导人的「`fees.DefaultSlippageRate` 是回测默认」；或对比报告仍无法从默认值上看出两侧不同。
- **③ 现状边界**：core 侧已无第二套默认（`DefaultSlippageRate = fees.FixedSlippageRate`，`pkg/backtest/slippage_caliber_test.go` + `constants_drift_test.go` 钉死）；本条**不改** contracts —— 两个常量在 `contracts/docs/api-surface.txt` 里是 frozen，改值/改名是 contracts 的 API 决策。
- **④ 影响面**：paper/模拟盘成本估算（`fees.DefaultAShareFees`、回放替身）、回测 vs 模拟盘对比报告、`contracts/docs/API.md` 与 `api-surface.txt` 的 frozen 声明、core `docs/SPEC.md`「滑点口径」表。
- **⑤ 验收**：contracts 单按其 A/B 判据落地；随后 core 侧把 `constants_drift_test.go` 的守卫目标与 `docs/SPEC.md` 表同步（本仓小改，不另立单）。
- **⑥ 边界**：不改撮合算法；不引入第三套默认；core 不镜像 contracts 的常量值（只引用），也不在 core 里「抹平」两侧差异。
- **收口记录（2026-12-01，A 方案）**：contracts 发 `v0.14.0` —— `fees.DefaultSlippageRate = FixedSlippageRate`（0.0001 → 0.001，破坏性），并在源码注释写明「全系统单一默认，无 `PaperSlippageRate`/`BacktestSlippageRate` 分域」。core 侧：`go.mod`/`go.sum` 升 `github.com/ruoxizhnya/tellurion-contracts v0.14.0`；`pkg/backtest/constants_drift_test.go` 把原来的 `NotEqual(fees.DefaultSlippageRate, DefaultSlippageRate)` **反转**为三条「单一默认」断言（core 别名 `== FixedSlippageRate`、contracts 默认 `== FixedSlippageRate`、两侧同值）—— 守卫没有删，方向反过来；`docs/SPEC.md`「滑点口径」表补「全系统单一默认」并把 paper 行改成与生产同值（示例里的 `slippage_rate` 也从 0.0001 改为 0.001 并注明「省略即 0.1%」）。
  - **判据（实跑，隔离 worktree `tw-v40-pin` @ `09939d3`+本单改动，共享树当时被另一路会话改到半编译）**：`go test ./pkg/backtest/ -run 'TestBacktestFeeConstants|TestSlippageCaliber' -count=1` → `ok 0.079s`；**全量** `go test ./... -count=1` → 75 个包 `ok`，唯一红是 `tellurion/e2e/tests` 的两条需活栈用例（`TestOHLCVAPI_DataRetrieval` / `TestExecutionService_OrderPersistence`，与本次 pin 无关，换 pin 前同样红）；`go build ./...` 绿。
  - **破坏验证**：① 把 `constants_drift_test.go` 里第二条断言改回 `NotEqual` 语义（= contracts 侧允许分叉）⇒ 该用例红；② 把 contracts 钉回 `v0.13.0` ⇒ 同一用例红（`Should not be: 0.001` 变 `0.0001`）。还原复绿。
  - **「写死金额期望」逐条判定（升 pin 后全量跑的真正目的）**：把 `fees.DefaultSlippageRate` 当**配置输入**的用例共 11 处（6 个文件 + 2 个 env-gated），输入值本次从 0.01% → 0.1%。逐条判定后**没有一条需要改期望**，原因分类如下：

    | 用例（文件:行） | 用法 | 断言内容 | 判定 |
    |---|---|---|---|
    | `pkg/backtest/tracker/tracker_settlement_test.go:38,80,119` | `NewTracker(初始资金, 佣金, 滑点, …)` 的滑点入参 | 全部断言在 stamp tax 分段、佣金/过户费 primitive、IsFlat 阈值；**无滑点金额断言** | 输入惰性（不涉及） |
    | `pkg/backtest/riskwarning_wiring_test.go:45` | 同上 | 北交所日买入上限（股数） | 输入惰性 |
    | `pkg/backtest/qt66_risk_rules_test.go:62,120` | `provenanceViper(seed, commission, slippage, stampTax)` | 风险规则生效 + provenance 身份 | 输入惰性 |
    | `pkg/backtest/engine_synthetic_bench_test.go:104` | viper 配置 | bench，只 `ReportMetric`，无断言 | 输入惰性 |
    | `pkg/backtest/provenance_test.go:216,242` | run 输入 | provenance 记录/哈希/口径字段 | 输入惰性（身份类） |
    | `pkg/backtest/engine_rev18_reproducibility_test.go:83` | viper 配置 | `assert.Exactly(resp1.TotalReturn, resp2.TotalReturn)` 两次 run 相等 | **数值跟随**（自洽，不依赖绝对值） |
    | `pkg/backtest/scale_invariance_probe_test.go:272` | viper 配置 | 价格缩放不变性 / 敏感度上界（相对差） | **数值跟随**（相对量） |
    | `cmd/analysis/p1a_replay_bitwise_test.go:294` | `Config{SlippageRate: …}` | 逐位复现（两次 run 的浮点串全等） | **数值跟随**（自洽） |
    | `cmd/analysis/p1c_delisted_universe_test.go:223` | viper 配置 | `UniverseMaxSize` 等规模字段 | 输入惰性 |
    | `cmd/analysis/signals_e2e_test.go:117` | viper 配置 | 信号→成交链路，无成本金额断言 | 输入惰性 |
    | `e2e/backtest_live/signal_reconcile_test.go:121` | viper 配置 | env-gated 真栈对齐，无滑点金额断言 | 输入惰性 |

    **唯一钉住滑点金额的断言**是 `pkg/backtest/execution/execution_test.go:185`：`assert.InDelta(10.01, trade.Price, 0.01) // 0.1% slippage` —— 它走的是 execution 包自己的 fixed 模型（显式 0.1%），**本来就不是 0.01%**，所以 pin 前后同值、没跟着动。结论：这批用例**没有一条在掩盖行为变化**，但也**没有一条在守滑点默认值** —— 守它的只有 `constants_drift_test.go`（本节收口的三条断言）与 `slippage_caliber_test.go`（装配口径）。
  - **部署样例的显式覆盖已按裁决删除（2026-12-01）**：`config/analysis-service.yaml` 原第 282 行 `slippage_rate: 0.0001` **整行删除**，原位置留注释说明「滑点默认由 contracts `fees.DefaultSlippageRate` 统一决定（当前 0.1%），此处不覆盖；确有不同需求才显式配置并写明理由」。裁决理由是**不改成 0.001 而直接删**：显式写死任何数字都会重新制造「部署样例与默认值各自漂移」（今天写 0.001，明天默认变了样例又落后，且两边不一致没人看得出）。配置文件本身已无第二份真相。
  - **影响（如实记录）**：删掉该行后，该部署样例的生效滑点由 **1bp（0.01%）→ 10bp（0.1%）**，本地栈的基线数字（成交价、总收益、对账/对比报告、以该 yaml 跑出的任何历史实测）都会向 0.1% 靠。**凡拿旧基线做对比的地方，一律标「口径已变，旧基线不可直接比」**，要可比就先按现口径重跑。`docs/SPEC.md`「滑点口径」节已同步这段提示。
  - **验证口径**：无测试依赖该 yaml 的 `backtest.slippage_rate` 键（`pkg/backtest/engine_trading_config_test.go` 的 dead-key 守卫只覆盖 `trading:` 段；引用该 yaml 的 `rate_limit_budget_test.go` / `repotest_helper_test.go` / `redis_retired_test.go` / `risk_limit_config_retired_test.go` 均不涉滑点）；未配置时的生效值由 `pkg/backtest/slippage_caliber_test.go` 钉为 `fees.FixedSlippageRate`。

### CONTRACTS-V2-V40-SLIPPAGE-DEFAULT-SINGLE-TRUTH · 外发需求单：滑点默认值单一化或分域命名 [P1] ✅ 已发 v0.14.0（A 方案）

> 落点：`tellurion-contracts:fees`（`ashare.go` 常量与 `DefaultAShareFees`、`docs/API.md`、`docs/api-surface.txt`）· 发起：`CORE-V2-V40-SLIPPAGE-DEFAULT-SPLIT` · **本仓不动 contracts**，派单后在 contracts 仓立正式条目

- **① 要什么（最小集，二选一，单内必须写明选了哪个）**：
  - **A 对齐值**：`fees.DefaultSlippageRate` 改为引擎默认值 `0.001`，`DefaultAShareFees.SlippageRate` 随之为 0.001；同步改 `docs/API.md` 描述与 `api-surface.txt` 的 frozen 值。
  - **B 分域命名**：`DefaultSlippageRate` 拆成 `PaperSlippageRate`（0.0001）与 `BacktestSlippageRate`（0.001），`DefaultAShareFees.SlippageRate` 取 paper 名；旧名保留 deprecation 别名还是直接删，由单内声明。
  - **不许出现第三种**：同名两义；或文档说「回测默认 0.0001」而引擎跑 0.001。
- **② 判据（可机械执行 + 破坏验证）**：
  - A：`go test ./fees/` 一条断言 `DefaultSlippageRate == 0.001` 且 `DefaultAShareFees.SlippageRate == DefaultSlippageRate`；core 侧把 `constants_drift_test.go` 的守卫改回别名 `fees.DefaultSlippageRate` 后仍全绿（证明两侧同值）。
  - B：`go test ./fees/` 一条断言两常量名→值对应（paper=0.0001、backtest=0.001）且 `DefaultAShareFees.SlippageRate == PaperSlippageRate`；core 侧守卫改取 `fees.BacktestSlippageRate` 后全绿。
  - 破坏验证：把任一侧改回「同名两义」形态，上述判据必红。
- **③ 影响面（须写进 contracts CHANGELOG）**：`fees.DefaultAShareFees` / `ApplyDefaults`（A 方案把 paper 成本估算滑点提高 10 倍，属可见的行为变更）、`docs/API.md:153-154`、`docs/api-surface.txt:507,511`（frozen 值/名字变更 = breaking，需要版本说明）、下游引用方（core 的 `constants_drift_test.go`、测试夹具里的 `fees.DefaultSlippageRate` 用例）。
- **④ 约束与非目标**：不改撮合算法；不改 `StampTaxRateFor`；不新增第三套默认；A 方案若判 breaking，按 contracts 版本策略走 minor/major 声明，**不得静默改 frozen 值**。
- **⑤ 交付物**：contracts 侧代码 + 一条判据测试 + CHANGELOG 行 + `docs/API.md` 口径表；core 侧由发起方在本仓跟一步「守卫 + SPEC 表」同步（不另立单）。
- **⑥ 边界**：只在 contracts 仓落地；core 引擎默认（0.1%）已由主任批准，不在本单可改范围内。

### CORE-V2-V40-LOCKED-PARAMS-RECORD · 锁定值的持久化与执行侧复验 [P2] 🔶 (b) 已交付：异步车道显式标 `unverifiable`；(a) 待冻结重开

> 档 5（v2 门禁）· 来源：`CORE-V2-V40-LOCKED-PARAMS-ENTRY` 施工中实测的两处缺口 · 跨仓：`tellurion-agent`（`I-V40.P6` 审计）· 依赖：(b) 已按 2026-12-01 裁决落地（异步车道显式 `unverifiable`）；(a)「锁定块进 run 身份面」转登记为 ADR-043 §7 下的冻结重开条件（需 core/contracts/orchestration 三仓同批）

- **① 目标**：一次 run 的锁定值能被**事后审计**（不是只留在入口日志里），且异步腿在**执行期**（worker 领取后）再验一次口径，防止「创建期口径一致、执行期部署配置被改」。
- **② 上下文**：本条（`754cfd9`）只在入口比对一次并打结构化日志；`run.quant.run_provenance` 的列清单冻结（14 列，QT-63），加列要 core/data/orchestration 三仓同批，故未落库。异步腿的真实执行在 worker 进程（`internal/orchestrationworker/executor.go`），入口无法替它复验。
- **③ 要求**：① 锁定值（或它的摘要）+ 校验结论进入 run 的机器可读身份面；② worker 执行前按同一读口复验，不一致即让作业失败并点名键，不得「照跑」；③ 读面若新增字段，须同时更新 openapi 与跨仓消费口径。
- **④ 约束与非目标**：不为此解冻 provenance 列；不在入口重复实现执行期校验；不改变 `run_spec_hash` 口径。
- **⑤ 验收（2026-12-01 裁决改写）**：异步回测车道的 run 从 **202 回执 / 任务面读 / 结果面读** 三处都读得到 `locked_params_verification = unverifiable`；同步（含技能宿主）车道读 `verified`；存量行读 `unrecorded`。破坏验证：去掉标注、或让两路都报 `verified`，判据必红。(a) 落地时再补「锁定值从身份面读得出 + 执行期漂移 ⇒ failed」两条。
- **⑥ 边界**：审计读面归 `tellurion-agent`（`I-V40.P6`）；core 只记**校验结论**，不复制锁定值原字节（原字节归 `run.skill_jobs` / `run.run_evidence` 承载）。
- **重开条件（2026-12-01 主任裁决改写；原「三条同时成立才开工」的口径作废）**：
  1. **（保留为 (a) 的重开条件）锁定值进 run 的身份面**：`quant.run_provenance` 加列，或 run_spec 携带锁定块且 `run_spec_hash` 口径不变 —— 二者都要 core/contracts/orchestration 三仓同批。**冻结面出现合法重开窗口时一次性落，不得分期**；在此之前不动那 14 列、不在别的仓的表上补键。
  2. **（已满足）技能车道已承载**：`tellurion-orchestration` 的 `run.skill_jobs`（`locked_params_raw` 原字节 + `locked_params_hash`）与 `run.run_evidence`（+ `core_run_id`）是锁定值的机器可读身份面；core 同步入口每次执行都复验，`internal/coreskill` 把 `locked_params_drift` 等三码按不可重试落 failed。
  3. **（本条交付）异步车道显式标注不可复验**：异步回测车道**不得静默地**没有执行期复验 —— 它必须在读面显式说自己是 `unverifiable`，同步/技能车道说 `verified`，存量行说 `unrecorded`；三处读面（202 回执 / 任务面 / 结果面）口径一致，且任何一处都不得回落成 `verified`。
- **本轮交付（2026-12-01，按 (b) 收口）**：
  - 结果面：`run.backtest_results.locked_params_verification`（Migration 076，`verified` / `unverifiable` / `unrecorded` 三值 CHECK，列默认 `unrecorded` 只服务存量行与旁路 SQL）；`storage.SaveBacktestResult` **写入期强制表态**，空值 / `unrecorded` 直接拒（错误点名字段与两条车道的正确取值）。
  - 写入口径：同步与技能车道（走 core 同步入口）由 `job.SaveSyncResult` 写 `verified`；worker 异步车道由 `ResultStoreSink` 与 `Executor.recordFailure` 写 `unverifiable`。签名加参数，编译期强制每个写入点想一次「我是哪条车道」。
  - 读面：`GET /api/backtest/{id}` 的 `locked_params_verification`、异步 202 回执的同名字段、任务面 `jobMapFromTaskState` / `jobMapFromTaskView` 的同名字段；`openapi.yaml` 已同步。存量行（无该键）由 `job.mapToJobRecord` 显式回落 `unrecorded`。
  - 判据：`go test ./cmd/analysis -run TestLockedParams -v`（13 条，其中 4 条 `TestLockedParamsVerification_*`）、`go test ./internal/orchestrationworker -count=1`、`go test ./pkg/backtest/job -count=1`、`go test ./pkg/storage -run "TestBacktestResultLockVerificationDDL|TestSaveBacktestResultRequiresLockVerification" -v`；破坏验证见 `reports/v2/E-V40-1/mutation.log`（三种改坏：摘掉异步标注 / 两路都报 verified / 空值回落 verified）。
  - (a) 的登记：ADR-043 §7「未来消费者要求一条 API 拿到状态必须回到本条评审」之下，追加「锁定块进 run 身份面」的**重开条件**（tellurion-docs 同批提交）。
  - **执行期复验（2026-12-09，`I-V40.P3` 成本侧已落）**：worker 的 `specEnvelope` 现解析 `commission_rate/slippage_rate/seed`（`CaliberFromSpec`），`Executor.Execute` 在 `RunBacktest` **之前**用引擎实际读口（`EffectiveCostCaliber` / `EffectiveSeed`）比对——成本声明了且不等 ⇒ **拒跑**（`locked_params_drift`，写 failed 行、错误点名键，不落正常产物）；成本相等 ⇒ `ResultStoreSink` 写 `verified`（不再恒 `unverifiable`）；`seed` 声明但引擎不同（引擎无随机路径，seed 只进 provenance/hash）⇒ 如实 `unverifiable`（不冒充 verified）。**边界**：锁定值来自 run_spec 顶层（研究协议 / 任何携三键的 spec 都覆盖），**不依赖** (a) 的「锁定块进身份面」——那条仍冻结。判据：`go test ./internal/orchestrationworker -run TestExecute_ -v`（3 条：drift 拒跑 / match verified / seed unverifiable）+ 独立 worktree 破坏验证（关掉核对 ⇒ `TestExecute_CostDriftRefusedPreRun` 红）。

- **重开条件复核（2026-12-01 裁决前记录；结论已被上面的裁决与交付覆盖，保留作证据）**：
  1. **落点（不成立）**：`run.backtest_jobs.request_json` 必须是 `contracts.BacktestRequest`（`tellurion-orchestration:internal/queue/skilljob.go:8`、`internal/queue/ddl.go:337`），而 core 的异步 run_spec 是固定键拼装、**不转发锁定块**（`cmd/analysis/orchestration_jobs.go:291-312`）—— 往里补键＝在别的仓的表与契约上自造列。编排侧确有「等价物」，但不在本车道：技能走独立车道 `run.skill_jobs`（`locked_params_raw` 原字节 + `locked_params_hash`，`internal/queue/ddl.go:344-358`），审计落 `run.run_evidence`（同名两字段 + `core_run_id`），执行时由 `internal/coreskill` 把原字节拼进 core 的 `POST /api/backtest`（`internal/coreskill/client.go:245-269`）。那是 `I-V40.P3` 的宿主腿，不是 run_spec 携带；orch 也没有「同一 spec 带/不带锁定块 ⇒ hash 不变」的用例。
  2. **审计读面（不成立）**：agent 的技能契约仍自述「内部契约、跨仓 wire 挂起」（`tellurion-agent:pkg/ai/skill/spec.go:8-14`），未声明「锁定值从哪个读面取」；`ai.skill_runs` 是 agent 自持的调用流水（`pkg/aistore/schema.go:332-360`），不是 core run 的身份面 ⇒ core 侧仍无对应写入点。
  3. **失败语义（core 单实现已具备；两路一致性用例写不出）**：`enforceLockedParams` 唯一实现、三码唯一（`cmd/analysis/backtest_locked_params.go`）；技能车道的每次执行都打 core 的同步信封（含 `strategy`），经**同一道**闸门复验（`cmd/analysis/handlers_backtest.go:431`），400 三码在 `internal/coreskill` 是「不可重试 ⇒ 立即 failed + 原码」（`internal/coreskill/client.go:166-176`）—— 执行期复验在技能车道上事实上已生效。但异步**回测**车道只在创建期比一次（`handlers_backtest.go:282-286`），执行期 `Executor.Execute` 直接进内核（`internal/orchestrationworker/executor.go:111`），没有锁定块可复验 ⇒ 第 3 条要求的两路断言只能覆盖一半。
  - **记账落点（原始卡点，未变）**：`quant.run_provenance` 仍是 QT-63 ⑦ 的 14 列（`pkg/persistence/types.go:17-32`）；ADR-043 D1 冻结读面 15 键 / 14 列，§4.1 明确**不采纳**可扩展 envelope，§7 要求「不得自行往 `ProvenanceView` 加键」；`params_json` / `strategy_ref_input` 各有既定语义，混装锁定块即污染 `params_hash` / 策略引用；「事后从结果反推」被本条验收明确排除。
  - **解锁方式（已于 2026-12-01 裁决为 (b)，见上方「本轮交付」；(a) 转登记为冻结重开条件）**：原二选一 —— (a) 给 `run_spec`（或 `BacktestRequest`）一个受控锁定块字段，并同批钉住 `run_spec_hash` 不变 + provenance 加列（core/contracts/orchestration 三仓同批）；(b) 承认「锁定值只由技能车道的 `run.skill_jobs` / `run.run_evidence` 承载」，据此改写本条 ①③（core 只保留技能车道的执行期复验）。



### CORE-S1-EXIT-EVIDENCE · S1 出口整链验收：无人干预连续 100 次实验 [P1] ⏸ 前置不成立（等隔离全栈 + LLM 配额）

> 档 2（产品设计）· 来源：01-product-design P1-1 · 顺序 2-1 · 依赖：agent 探索循环、data 数据面、risk、orchestration；开工前先证伪 LLM 配额与数据覆盖

- **① 目标**：用可复现证据证明 S1 出口——无人干预连续跑完 100 次实验，产出逐轮终态、失败分类与可追溯 run id。
- **② 上下文**：`ROADMAP.md:18` 明写"今天尚未达成"；core/agent 台账均无整链连续运行记录，现有证据只到单轮与三策略全栈验收（本文件 `CORE-AUDIT-FULLSTACK-2026-11` 施工记录）。瓶颈可能是 LLM 配额、沙箱、数据缺口或稳定性，未验证前不得假设。
- **③ 要求**：① 先做 10 次连续预跑，逐轮记录终态 / 耗时 / 失败原因；任一失败先定位，再决定是否扩到 100；② 用 opt-in 集成用例或脚本驱动，不把 100 轮塞进单测；每轮留 run id、策略、数据集 hash；③ 结果按「completed / invalid / 环境失败」三类出表，环境失败单列、不计入成功率；④ 证据按版本化/CI artifact 口径留存（与档 4 `CORE-TEST-EVIDENCE-VERSIONED` 一致）。
- **④ 约束与非目标**：不用 mock 冒充 LLM 或数据；不把失败轮静默重试到成功；不改 S1 出口定义；不借本条顺手改探索算法。
- **⑤ 验收**：100 次连续运行完成并附三类结果表；成功率与失败原因可复核；至少一条破坏验证（如断掉 LLM key ⇒ 明确环境失败，而非假 `completed`）。
- **⑥ 边界**：验收驱动与证据归 core；agent 探索循环的缺陷在 agent 另立单，不在本条修。
- **前置**：若 10 次预跑暴露阻塞缺陷，本条转 ⛔ 并先修缺陷；环境不满足时如实记"未覆盖 + 原因"，不得改判为通过。
- **状态（2026-11-13 主任裁决）**：**⏸ 挂起**。本条的前提在现状下不成立，且不得为关账
  借用/消耗正在运行的 `tellurion-next` 栈（那是唯一活跃全栈，且 LLM 凭证只注入其容器内）。
  证据：① 可用的**隔离**全栈不存在（本地 8085/8765/8086 未起，`docker ps` 无隔离实例；
  `tellurion-next` 禁碰）；② 100 次真实实验需要 LLM 配额，本单④ 明确「不用 mock 冒充
  LLM」，无配额即无法产生合法证据；③ 无授权消耗。三项都不是 core 代码缺陷，
  因此不转 ⛔（没有待修的阻塞缺陷），保持 ⏸、不计入开放项。
- **重开条件（主任原话）**：用户提供**可用的隔离全栈**（含 **LLM 配额**）并**授权消耗**；
  满足后另立施工单，先 10 次预跑再决定是否扩到 100，按 ③ 的三类结果表留证。

> **重开条件复核（2026-11-30）**：仍不成立 —— 今天唯一活跃全栈是共享的 `tellurion-next`（另一路会话在用），
> `docker exec tellurion-next-ai-service-1 env` 实测 `AI_API_KEY` / `AI_MODEL` **只注入该容器**；无第二套
> 隔离全栈、无消耗授权。三项前置（隔离全栈 / LLM 配额 / 授权）**缺一不可**。
> 见 [`reports/test-2026-11-30/summary.md` §8](../reports/test-2026-11-30/summary.md)。

> `CORE-STOCKSTATE-DISPOSITION` 已按主任裁决 **B 退役**（2026-11-13），原文与施工记录见 [归档 §二十七](archive/tasks-archive-2026-11.md)。

#### 2026-11-13 五角审查 · 档 3（实现）

> 来源：`tellurion-docs:docs/reviews/2026-11-13/02-implementation.md`。以下均为只读静态审查确认的实测项；`stockstate` 的去留已由档 2 裁决为退役（2026-11-13），本档只补护栏与分叉收敛。

> 本轮（2026-11-13）档 3 已完成 4 条（`CORE-REPOGUARD-HANDLER-WIRED` / `CORE-DATA-URL-SINGLE-DEFAULT` / `CORE-API-V1-INDEX` / `CORE-BACKTEST-REQUEST-UNION`），原文与施工记录已逐字移入 [归档 §二十六](archive/tasks-archive-2026-11.md)。

### CORE-BACKTEST-ENGINE-SPLIT · 回测引擎超大文件切分（登记不实施）[P2] ❌ 2026-11-13 作废（主任裁决不做）

> 档 3（实现）· 来源：02-implementation P2-5 · 顺序 3-5 · 依赖：无

- **① 目标**：降低 `pkg/backtest` 撮合核心的单文件影响面（本轮只登记，不施工）。
- **② 上下文**：`pkg/backtest/engine.go` 2237 行 + `engine_daily.go` 1128 行；`pkg/backtest` 下测试文件 70+ 个（单文件最大 1341 行）。测试密度是优点，但引擎核心体量让局部改动的影响面难以静态评估。
- **③ 要求（重开时）**：先补 characterization tests，再按"纯撮合 / 日频编排 / 数据访问"切分；禁止纯格式化搬迁。
- **④ 约束与非目标**：不改变撮合、对账、滑点、涨跌停语义；不为切分而切分。
- **⑤ 验收（重开时）**：切分后全量测试与基准同量级（`BenchmarkBacktest` 约 88979200 ns/op 不得显著劣化）。
- **⑥ 边界**：`tellurion:pkg/backtest`。
- **重开条件**：下一次需要同时改 `engine.go` 与 `engine_daily.go` 的撮合/日频语义，或新增交易所口径时。

> **裁决记录（2026-11-13，主任裁决 = 不做，原文保留）**：
> 切分是纯结构收益，当前没有触发「必须同时改 `engine.go` 与 `engine_daily.go`」
> 的燃眉需求；在没有 characterization tests 保护的前提下动引擎，风险大于收益。
> **本轮不动任何引擎代码**（`git show --stat` 本条提交应只含 `docs/TASKS.md` /
> 归档指针）。原六字段与重开条件原样保留；若未来触发上述重开条件，按本条
> ③~⑤ 执行，不另起新单。

> `CORE-DEAD-PACKAGE-DISPOSITION` 已按主任裁决 **工具 9 包保留 / 交易三包退役**（2026-11-13），原文与施工记录见 [归档 §二十七](archive/tasks-archive-2026-11.md)。

#### 2026-11-13 五角审查 · 档 4（测试）

> 来源：`tellurion-docs:docs/reviews/2026-11-13/03-testing.md`。core 的 CI DB 腿已于 2026-11-12 收口（见归档 `CORE-CI-DB-LEGS-SKIPPED`），本档不再重复立 DB 腿；7 个服务仓的 DB 腿与覆盖率门在各仓立单。

> 本轮（2026-11-13）档 4 已完成 4 条（`CORE-E2E-FAIL-LOUD` / `CORE-INTEGRATION-TAG-CI` / `CORE-COVERAGE-FLOOR` / `CORE-TEST-HERMETIC`），原文与施工记录已逐字移入 [归档 §二十六](archive/tasks-archive-2026-11.md)。

> `CORE-TEST-EVIDENCE-VERSIONED` 已按主任裁决 **B（CI artifact + 仓内摘要）** 落地（2026-11-13），原文与施工记录见 [归档 §二十七](archive/tasks-archive-2026-11.md)。

#### 2026-11-13 五角审查 · 档 5（文档与代码一致性）

> 本轮（2026-11-13）档 5 已完成 2 条（`CORE-OPENAPI-MEASUREMENT-INDEX` / `CORE-CONTRACTS-DIR-NAMING`），原文与施工记录已逐字移入 [归档 §二十六](archive/tasks-archive-2026-11.md)。

#### 2026-11-30 v2.0 门禁任务单（只立单不施工）

> 来源：`tellurion-docs:docs/design/v2-0-target-architecture.md` §6 九段门禁 + §4 仓级增量。只按门禁拆可执行单，不从目标文档自造范围；**冲突项标 ⛔ 待裁决，不在文档里替主任选解释**（目标 §10「冲突即停」）。
> 证伪边界：条目里的代码坐标均已本轮实测；未实测的写「未覆盖」，不写成通过。

| 门禁 | 本仓落点 | 状态 |
|---|---|---|
| P0a 最小 S1 | `CORE-S1-EXIT-EVIDENCE`（既有单，不另立） | ⏸ 等隔离全栈 + LLM 配额 + 授权消耗 |
| P1a① provenance 可读 | **不立项**：三 hash + `seed` + `/provenance` 读面已可用（`pkg/backtest/provenance.go:242-374`、`cmd/analysis/handlers_backtest_provenance.go:69-93`） | ✅ 现状即证据 |
| P1a② 重放逐位一致 | `CORE-V2-P1A-DATA-VERSION-WIRING`（填空）+ `CORE-V2-P1A-REPLAY-BITWISE`（重放证据）；连带 `CORE-V2-P1A-DATA-VERSION-READSTATUS`（ADR-043：派生口径 + 冻结守卫）⬜ / `CORE-V2-P1A-DATASET-HASH-PARITY` ✅ / `CORE-V2-P1A-RESOLVE-AUTH` ✅ | ✅ 2026-11-30（`4000ca9`）；跨仓口径对齐与 resolve 鉴权同日收口（PARITY 的 core 腿 `78816ff` 留本地、与 data 侧同批放行） |
| P1a③ 未来数据反例 | `CORE-V2-P1A-VISIBLE-AT-CROSS-REPO` | ✅ 2026-11-30（`b5bad16` + `7cbca28`，常态 CI） |
| P1a④ 拒绝零报送 | `CORE-V2-P1A-CHECKORDER-ZERO-BROKER` | ✅ 2026-11-30（`862e657`） |
| P1b 原 S2 出口 | **本仓不新立**：`hypothesis_source` 在 agent 侧（`AGENT-S2-HYPOTHESIS-SOURCE` ⏸），且须 P0a 先过 | ⏸（外部） |
| P1c 相关性 <0.5 / 含退市标的 | 退市腿落 `CORE-V2-P1C-DELISTED-UNIVERSE`（✅ `b20bade`）；相关性判定已裁归 `tellurion-analytics`（ODR-075 D3） | ✅ 退市腿 2026-11-30 |
| P1d 冻结 V1 | `CORE-V2-P1D-FREEZE-V1` + 机制半边 `CORE-V2-P1D-A-CHAMPION-IDENTITY`（✅ 2026-11-30） | ⏸ 父单仍等 P1b/strategy 两单；机制已落 |
| P2a regime + drift 接主流程 | `CORE-V2-P2A-MONITOR-WIRING` + 接线骨架 `CORE-V2-P2A-A-MONITOR-SKELETON`（✅ 2026-11-30） | ⏸ 父单仍等 P1d；接线与读面已落，基线对照待 P2a-b |
| P2b challenger 对照 | **不立项**：未触发（需 P2a 通过 + 动态选包 ADR Accepted） | — |
| P3 V3 蒸馏 | **不立项**：未触发 | — |

> **不立项补充**：向量粗筛 / Python 侧车在 core **不做**（目标 §5.2 只给淘汰权；粗筛属 agent 侧，且 `ADR-042` 已于 2026-11-30 生效（授权代裁），边界由它约束）；V2 选包执行 / 保持 / 防抖 / fail-safe **本轮不立**（触发条件 = 主任启动 V2，目标 §4「仅在启动 V2 时」）。

> **施工顺序（2026-11-30 裁决，ODR-075）**：**先做 C-2 的填空**（`CORE-V2-P1A-DATA-VERSION-WIRING`：成本最低、修已发生的双值 bug，且同时解锁 P1a② 与 orchestration 的重放证据）→ **C-1 接线次之**（`CORE-V2-P1A-CHECKORDER-ZERO-BROKER`）→ P1a③ / P1c 退市证据并行 → P1d / P2a 等前置。C-2 的 data 侧语义单 `DATA-V2-DATA-VERSION-SEMANTICS` 是 core 填空的硬前置。

### CORE-V2-P1A-DATA-VERSION-WIRING · P1a② 前置：把 `data_version` 填进快照身份 [P0] ✅ 2026-11-30（`4000ca9`）

> 档 5（v2 门禁）· 来源：v2 目标 §5.1/§6 P1a② + ODR-075 D2 · 依赖：**硬前置** `tellurion-data:docs/TASKS.md` → `DATA-V2-DATA-VERSION-SEMANTICS`

- **① 目标**：同一请求下，core 算出的 `dataset_snapshot_hash` 与 data `/datasets/resolve` 返回的 `dataset_hash` **逐字符相等**；data 未给版本时 core 显式标「未登记」，不编造版本号。
- **② 上下文**：`pkg/backtest/provenance.go:284-288` 今天是 `DataVersion: ""`；`contracts/engine/provenance.go:145-178` 已把 `DataVersion` 定为六项之一并参与编码（**形状与算法都不改**）；data 侧已填（`tellurion-data:internal/serving/aggregator.go:144`），core 空着 ⇒ 两侧 hash 必然不一致；`/datasets/resolve` 响应里已有 `metadata.data_version`（形如 `1d:2025-12-31+n=9780`）。
- **③ 要求**（可枚举，逐条落地）：① core 解析 resolve 响应时把 `metadata.data_version` 填进 `contracts.DatasetSnapshotInput.DataVersion`；② 响应缺该字段 / 为空 ⇒ 保持空串，并在 provenance 读面把该 run 标为「数据版本未登记」（读时派生，不落库、不改写 run 行）；③ 旧 run 不重算、不迁移、不改写；④ 两条护栏用例：「同请求 core hash == data hash」与「改一行行情 ⇒ data 的 version 变 ⇒ core 的 dataset hash 变」。
- **④ 约束与非目标**：**不改** `DatasetSnapshotInput` 字段与编码、不新增 domain 前缀、不做 hash 算法版本化；不新建版本表 / Manifest；不回填历史 run；**不实现**重放逐位用例（那是 `CORE-V2-P1A-REPLAY-BITWISE`）。
- **⑤ 验收**（可机械执行）：① `go test ./pkg/backtest -run 'TestDatasetIdentity_DataVersion' -count=1` PASS（新增：对同一响应，core hash == data hash；缺版本时 hash 可见且状态为「未登记」）；② `go test ./pkg/storage ./cmd/analysis -run 'Provenance.*Unregistered|TestProvenanceView_LegacyRun' -count=1` PASS（旧 run 读面出现「早于水位登记」派生标记，且三 hash 与旧值逐字节一致）；③ 破坏验证 A：把填充改回 `""` ⇒ 用例 ① 红；破坏验证 B：把 data_version 换成时间戳（临时改测试夹具）⇒ 用例 ④ 红；④ 还原后 `git diff` 为空。
- **⑥ 边界**：只动 `pkg/backtest/provenance.go`（取值）、`pkg/storage/run_provenance.go` 与 `cmd/analysis/handlers_backtest_provenance.go`（只读派生标记）、对应测试；`data_version` 的语义与稳定性归 data 仓。
- **重开条件**：无（data 语义单落地即可开工）。
- **分流（2026-11-30，主任裁决 B）**：③② 里「读面把该 run 标为未登记」这一句**本轮不落 API**，拆到 `CORE-V2-P1A-DATA-VERSION-READSTATUS`（⏸）。原因实测：留痕行 `pkg/persistence/types.go:17-32` 没有 `data_version` 列（列清单由 QT-63 固定），读面 `handlers_backtest_provenance.go:50-66` 是**冻结 15 键**且与 orchestration 逐字对齐；而 UI 在缺该字段时已渲染「数据版本未登记」，再加机器可读状态属于**重复表达**，代价却是「改列清单 + 三仓 parity 同批改」。本轮改为 run 级结构化日志三态（`resolved` / `not_configured` / `unregistered`），只输出 `data_version` 本身，不带其它敏感内容。

> **2026-12-01 追加（ADR-043）**：上述「读面不落 API」被上升为口径 —— 状态由 `data_version` 内容指纹派生，冻结读面 15 键 / 表 14 列不再承载 status；`READSTATUS` 据此改判为「派生口径 + 冻结守卫」（见下条）。原「QT-63 放行加列」的前置不再适用：将来真有消费者，落点是 data 的按 hash 身份面（`DATA-V2-DATASET-IDENTITY-READ` ⏸），不是本读面。

### CORE-V2-W0-EXECUTION-PLANE · V2.0 W0：状态机 / 决策账本 / 特征映射 / Kernel / 能力闸 / 证据 [P0] ✅ 2026-12-01（`3162b50` `bf24b66` `9d99d6f` `e743198` `9dcbe28` `191015f`）

- **① 背景与依据**：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W0 施工单（core 侧 14 条）；ADR-044 D2（一套事件词汇）、ADR-045 D1/D8（目录投影 + 生命周期住账本）、ADR-047 D2（不改 `run_spec_hash` 口径）、ADR-049 D1（PIT 过滤在 data 读面）。
- **② 范围**：`pkg/state`（新）、`pkg/feature`（新）、`pkg/decision`（新）、`pkg/storage/decision_ledger.go`、`pkg/trading/order_store.go`、`pkg/marketdata/marketbar_assembly.go`（新）、`pkg/strategy/{kernel,manifest}.go`（新）、`pkg/backtest/execution/adapters.go`（新）、`pkg/backtest/provenance.go`、`pkg/auth/claims.go`、`cmd/analysis/route_capability.go`（新）+ `setup.go`、`internal/repoguard/execution_plane_imports_test.go`（新）、`e2e/v2/`（新，空套件）。
- **③ 判据**：`TestStateModel` / `TestPureTransition` / `TestInvariants`（E-V10-1）、`TestInfoSet`（E-V23-3）、`TestFeatureMap`（E-V19-3）、`TestDecisionRecord` / `TestLedgerAppendOnly` / `TestOrderRequiresDecision`（E-V01-1/2）、`TestIntentBoundary` / `TestCrossPlaneAudit`（E-V02-1）、`TestCapability`（E-V02-1 core 腿）、`TestExecutionPlaneImports`（E-V02-3）、`TestAssembly`（E-V28-1）、`TestKernelPurity` / `TestAdapters`（E-V03-1/2 注入腿）、`TestRunSpecHash`（E-V29-3）、`TestServiceTokenCapabilitiesSurviveCoreParse`（claim 传输腿）。
- **④ 验证实测**：`go build ./...` = 0、`go vet ./...` = 0、`go test ./... -count=1` 唯一红为 `e2e/tests` 两条**外部已运行栈数据前置缺失**（`localhost:8085` 未同步 `600000.SH` 日线；两文件自 `d3e3cce` 未改，非本批引入，不声称通过）；`internal/repoguard` 全绿（含覆盖率门 69.2% ≥ 67%、`TestV2Evidence` 为 W1-00 实现）；破坏验证 12 条全部改坏即红、逐字节还原（SHA256 前后一致）后复绿。
- **⑤ 裁决**：动作类型命名 `StateAction`（避免与 contracts `engine.Action` 双命名）；分析面能力名用 kit 闭集别名 `run:read`/`run:execute`（不另立 `analysis:read` 平行词表）；多票/因子计算类路由归 `run:read`、起回测/ walk-forward 归 `run:execute`；`pkg/storage` DDL 追加为 Migration 068 且**插在 `allMigrationStatements()` 末尾**（插进 `migrationStatements()` 内部会让既有下标/指纹错位）；`pkg/decision` 账本的 Postgres 腿因无 DSN 未跑真库，等价覆盖为「校验先于 I/O」+「拒绝发生在 Save 之前」。
- **⑥ 证据与残留**：`reports/v2/{E-V10-1,E-V19-3,E-V23-3,E-V01-1,E-V01-2,E-V02-1,E-V02-3,E-V03-1,E-V28-1,E-V29-3}/mutation.log`（本仓 `.gitignore` 含 `*.log`，日志留工作区作本地证据，结论已写入各 commit body 与本条）；`reports/v2/E-V02-1/three-paths.md`（三路径拦截点 + 无 DSN 等价验证）。**未覆盖（如实）**：E-V02-1 的 HTTP 中间件与部署网络策略（W1/W2）、E-V02-2 执行面自治、E-V03-2 进程外内核同构对拍、E-V30 系列（data 仓）、声明指纹的上游解析接线、`e2e/v2` 五条占位用例（W2 填充）。**建议并入 W1-00 证据门禁的唯一实现**：`mutation.log` 至少含「改坏失败证据 / 还原 SHA256 前后值 / 逐字节一致 / 复绿」四要素，否则破坏验证可被写成「声称通过」。

### CORE-V2-P1A-DATA-VERSION-READSTATUS · 数据版本状态的派生口径与读面冻结守卫 [P2] ⬜

> 档 5（v2 门禁）· 来源：v2 目标 §5.1 / ODR-075 D2 的读面腿 · 裁决：2026-12-01 **ADR-043**（状态不落冻结读面，由内容指纹 / 版本派生）⇒ 原「加 `dataset_version` 列 + 第 16 键」方案**作废**（理由见 ADR-043 §4.3）· 前置：无

- **① 目标**：让「数据版本状态」可被机器判定，同时**不动冻结读面**：读面 15 键 / 表 14 列保持原样；状态按 ADR-043 D2 派生（`not_configured` 归部署自证，`resolved` / `unregistered` 由 `data_version` 形状派生）；新增负断言，任何 status 类键或新列出现即红。
- **② 上下文（实测 2026-12-01）**：`pkg/persistence/types.go:17-32` 的 14 列无版本列；`cmd/analysis/handlers_backtest_provenance.go:50-66` 的 15 键与 `tellurion-orchestration:internal/httpapi/provenance.go`、`contracts/run/run.go` 逐字对齐并有 parity 测试；三态日志已在 `pkg/backtest/provenance.go:266-276`（`resolved` / `not_configured` / `unregistered`）；`data_version` 的形状判据唯一在 data `internal/serving/version.go` 的 `IsRegisteredDataVersion`。ADR-043 已裁决：不加字段。
- **③ 要求**：① 不加列、不加键、不新建端点；② 在 `backtestProvenanceView` 与 `provenanceViewOf` 注释写死 ADR-043 D2 的派生规则与「状态由消费者派生、core 不复制」；③ 新增 `TestProvenanceView_KeySetFrozen`：编码后 JSON 键集合恰为 15 个，且不存在任何以 `status` 结尾或以 `data_version` 开头的键；④ 新增 `TestRunProvenanceRecordColumnSetFrozen`：`RunProvenanceRecord` 字段数恰为 14（等价于列集不变）；⑤ run 级三态日志保留原字段名与取值，不改格式。
- **④ 约束与非目标**：**不改** contracts `run.ProvenanceView` 与 orchestration `provenanceView`；不新建版本表 / Manifest；不回填旧 run、不重算旧 hash；不为 UI 文案重复造字段；不把状态塞进 `params_json` 等既有列。
- **⑤ 验收**：`go test ./cmd/analysis -run 'TestProvenanceView_KeySetFrozen|TestProvenanceView_LegacyRun' -count=1` PASS，`go test ./pkg/persistence -run TestRunProvenanceRecordColumnSetFrozen -count=1` PASS，既有 core↔orchestration parity 测试仍绿；破坏验证 A：给 DTO 临时加 `DataVersionStatus string \`json:"data_version_status"\`` ⇒ 键集断言红，逐字节还原 ⇒ 绿；破坏验证 B：给 `RunProvenanceRecord` 临时加一列 ⇒ 字段数断言红，还原 ⇒ 绿。
- **⑥ 边界**：core 的 DTO、行结构与两条守卫测试；`data_version` 的形状 / 登记语义归 `tellurion-data`；历史 run 的机器可读身份查询归 data 的 `DATA-V2-DATASET-IDENTITY-READ`（⏸）。
- **重开条件**：无（可开工，P2；不改任何 wire 形状与 hash 算法）。
- **施工闸（2026-12-01 主任指令）**：本条已可开工、无挂起前置，但**暂不施工** —— 须先与 core 仓排期对齐（同期有其它 session 在本仓施工）。排期是唯一等待项，不是技术前置。
- **改判记录（2026-12-01）**：原方案「加 `dataset_version` 列 + `data_version_status` 第 16 键」作废；状态改为读时派生，`not_configured` 归部署属性（不再逐 run 重复）。原 2026-11-30 的「只打日志」复核结论被 ADR-043 上升为口径，证据与理由见该 ADR §1/§3/§4。原「reopen = orchestration 需要机器可读状态且 QT-63 放行加列」不再适用：若真实消费者出现，落点是 data 的按 hash 身份面，不是本读面。

### CORE-XREPO-MIGRATION-023-COLDSTART · 空库冷启动并发迁移撞 `pg_type` 唯一键（迁入自 ui 仓 `UI-XREPO-MIGRATION-023-COLDSTART`）[P1] ✅ 2026-11-30（`8e6bdec`）

> 档 5（部署/迁移）· 来源：2026-11-30 e2e 专用库冷启动实测（ui 仓登记、本仓实现）· 互指：`tellurion-ui:docs/TASKS.md` 同名条目已标「已由 core 实现」

- **① 目标**：全新空库冷启动**不依赖人工启动顺序**一次成功，不再出现 `migration 023 failed（事务已回滚）: ERROR: duplicate key value violates unique constraint "pg_type_typname_nsp_index"`。
- **② 上下文**：空库上 `--profile full` 冷启动时 `analysis-service` 与 `worker` 同时执行迁移，023 失败、analysis exit 1、`--wait` 连带 ai-service 起不来；先单独起 analysis 等迁移跑完再起其余即恢复。归因：023 里的 `CREATE TABLE IF NOT EXISTS` 并发不安全 —— 两个事务都通过存在性检查后同时往 `pg_type` 写行类型（不是裸 `CREATE TYPE` 的错）。本仓迁移器此前不取任何 advisory lock。
- **③ 要求**：① 迁移事务开头先 `SELECT pg_advisory_xact_lock(<固定 key>)`，事务结束自动释放，覆盖多进程并发；② 账本表的 `CREATE TABLE IF NOT EXISTS` 同锁（它同样会撞 `pg_type`）；③ 拿锁后重读账本，已应用则跳过 DDL 只核指纹；④ 不改迁移语义、不改已应用库的账本。
- **④ 约束与非目标**：不靠「重试 up」或人工顺序兜底；不把 compose 的 `depends_on` 当唯一防线（k8s / 裸机没有 compose 依赖）；不在 ui 仓改 core 代码；测试只用临时空库。
- **⑤ 验收**：① `go test -tags integration ./pkg/storage -run TestIntegration_MigrateColdStart`：8 个迁移器在临时空库上并发迁移 ⇒ 账本无重复版本、023 恰好一份、023 的表真的建出；② 破坏验证：去掉迁移事务里的 advisory lock ⇒ 稳定复现 `pg_type_typname_nsp_index`（红），还原 ⇒ 绿；③ 默认构建 `go test ./pkg/storage ./internal/repoguard` 全绿。容器腿（一条 `up -d --wait` 10 容器 healthy）见施工记录「未覆盖」。
- **⑥ 边界**：迁移锁与幂等归本仓 `pkg/storage`；ui 仓只负责登记与复现配方；data / agent 各自的迁移账本不在本条范围。
- **施工记录（2026-11-30）**：新增 `migrationLockKey=7215002`（`7215001` 已属 `pkg/auth` bootstrap，锁键登记写在注释里）；`createMigrationLedger` 单独事务取锁后建账本；`applyOneMigration` 取锁 → 重读账本（已应用则只核指纹并跳过 DDL）→ 执行 DDL → 写账本。测试 `pkg/storage/migrate_coldstart_integration_test.go`（integration tag，`CREATE DATABASE` 临时空库 → 8 并发 → `DROP DATABASE ... WITH (FORCE)`），并在「DDL 已执行、事务未提交」处设会合点 —— 只对齐起跑线时存活检查到写入的窗口只有微秒级，去锁也会绿（本轮实测过），这一点写进用例注释避免后人退化。
  - **破坏验证原文**：去锁后 `failed to run migrations: migration 001 failed（事务已回滚）: ERROR: duplicate key value violates unique constraint "pg_type_typname_nsp_index" (SQLSTATE 23505)`；还原后 PASS，hook 统计 `v23 到达 1 次`（第二个迁移器被锁挡在 DDL 之前）。
  - **未覆盖**：compose 级 10 容器冷启动复跑本条未做（需为第二套栈单独映射宿主端口；当前 `tellurion-next` 正在占用），改用 8 迁移器并发等价复现竞态。如需容器腿，另起一次性 override（临时库 + 空闲端口）再跑 `up -d --wait`。
  - **回滚方式**：删除两处 `pg_advisory_xact_lock` 调用即回到旧行为（不推荐；`IF NOT EXISTS` 的并发不安全是 PostgreSQL 侧事实）。

### CORE-V2-P1A-DATASET-HASH-PARITY · P1a② `dataset_snapshot_hash` 跨仓逐字节对齐 [P1] ✅ 2026-11-30（core 侧 `78816ff`，已随 data 侧同批推送）

> 档 5（v2 门禁）· 来源：`CORE-V2-P1A-DATA-VERSION-WIRING`（4000ca9）施工中实测的残留差异 · 跨仓：`tellurion-data`（见其台账同名条目）· 依赖：无（可独立开工）

- **① 目标**：同一个请求下，core 的 `quant.run_provenance.dataset_snapshot_hash` 与 data 侧 `/datasets/resolve` 回显的 `dataset_hash` **逐字节相等**；同一份数据包在两侧只有一个身份。
- **② 上下文（实测，2026-11-30）**：`data_version` 这一分量已由 `CORE-V2-P1A-DATA-VERSION-WIRING` 接线（`pkg/backtest/provenance.go` 的 `DatasetSnapshotInput.DataVersion`），但另有两个分量两侧口径不同：
  - **`adjustment_basis`**：data 侧是裸口径 `qfq`；core 侧是 `qfq+unpinned` 或 `qfq+snapshot@range_start;anchors=<摘要>`（`pkg/backtest/provenance.go` 的 `adjustmentBasis*` 常量，锚点摘要随锚点存储变化）。
  - **`calendar_hash`**：两侧各自取本仓日历（core 取本次 run 的交易日轴 `tradingDays`，data 取其库内日历）。
  因此**今天两侧 hash 必然不等**，`CORE-V2-P1A-DATA-VERSION-WIRING` 的「对拍」只覆盖了 `data_version` 这一分量，不能当作跨仓对拍已达成。
- **③ 要求（两条路线，条目内选定，不许两侧各自改）**：
  - **路线 A · core+data 同批改口径**：把 `adjustment_basis` 的锚点摘要挪出 `DatasetSnapshotInput`（另立一个 `adjustment_provenance` 分量或只进日志），让两侧都算裸口径；日历统一由一侧提供（建议 data 出 `calendar_hash`，core 传引用）。取舍：口径干净、可逐字节对拍；代价是 `DatasetSnapshotInput` 与既有 9 个 run 的 hash 全部变化 —— 必须**不重算、不改写旧 run**，旧 hash 只在读面标「旧口径」。
  - **路线 B · 定一份映射规范**：新增一份跨仓《dataset 身份口径》规范（放 `tellurion-docs`），把两侧分量映射与归一化规则写死（例如 core 的 `qfq+unpinned` 归一成 `qfq`；日历 hash 归一成「交易日轴摘要」，由 core 计算、data 在 resolve 响应里回显同一函数的输入参数）。取舍：不动 `DatasetSnapshotInput`、旧 hash 稳定；代价是两侧都要实现同一份归一化，且规范本身就是第三个真相源。
  - 无论哪条：① 差异必须可机械复现（同一请求跑两侧，diff 出具体分量）；② 不允许靠某一侧单方面改写口径达成（例如只在 core 里把 `adjustment_basis` 写死成 `qfq` 而 data 不变）；③ 旧 run 不回填、不重算、不改写。
- **④ 约束与非目标**：不改 `DatasetSnapshotInput` 的 hash 编码函数（除非路线 A 单独立单并说明旧 hash 处置）；不新建版本表 / Manifest；不改 `data_version` 的生成口径（归 data）；不把「两侧都失败且错误一致」当作对拍通过。
- **⑤ 验收**（可机械执行）：① 新增 `TestDatasetHashParity_CrossRepo`（`pkg/backtest` 或 `cmd/analysis` 的跨仓对拍文件）：同一请求下 core 计算的 `dataset_snapshot_hash` == 夹具里 data 计算出的 `dataset_hash`，**逐字节**相等，输出两侧的分量 diff 作为证据；② 破坏验证：把任意一侧的 `adjustment_basis` 或 `calendar_hash` 改一位 ⇒ 用例红且 diff 指向该分量；③ 旧 run 用例：`TestDatasetHashParity_LegacyRunUntouched` 证明旧 hash 未被重算（读面三 hash 与落库值逐字节相同）。
- **⑥ 边界**：`adjustment_basis` 与 `calendar_hash` 的**事实**分别归 `tellurion-data` 与本仓；口径统一的**规范**（若走路线 B）归 `tellurion-docs`；两侧实现同批合入，任一侧单独合入视为未完成。
- **施工记录（2026-11-30，core 侧，路线 B）**：`backtest.DatasetIdentity` 承接 data 回显三分量（`data_version` / `adjustment_basis` / `calendar_hash`，字段名与 resolve 响应逐字一致）；`adjustment_basis` 原样进 `DatasetSnapshotInput`（锚点摘要仍留在 `RunSpecInput.adjustment_anchor_digests`，身份不丢）；`calendar_hash` 因契约从 `Calendar` 派生、没有可填字符串的字段，改为**核对**本仓交易日轴 —— 不一致 ⇒ `ErrDatasetCalendarMismatch` 且不写留痕；data 未回显时退回本仓口径并 WARN「parity 未证明」。用例 `TestDatasetHashParity_CrossRepo`（逐字节相等 + 分量 diff 证据 + 与旧口径不同）/ `_CalendarMismatchIsLoud` / `_LegacyRunUntouched`，两条破坏验证真做真还原。
  - **未覆盖**：真正的跨仓联跑对拍（两侧进程同时在场）需 data 侧同号单与联调；本仓用同一契约复算 data 侧夹具。
  - **同批约束（已满足）**：core 侧 `78816ff` 与 data 侧同名单均已合入 `main`（2026-11-30 收尾核对：`git merge-base --is-ancestor 78816ff origin/main` 成立；data `c0aa3c8` 已在远端）。

### CORE-V2-P1A-SNAPSHOT-ASOF-NOT-IDENTITY · P1a② `as_of` 不得进 resolve 快照身份等值比较 [P1] ✅ 2026-11-30（data `c0aa3c8` + 本仓真栈验收）

> 档 5（v2 门禁）· 来源：2026-11-30 `tellurion-next` 真栈跨仓联跑（run `af9cc9ad-1750-4f2e-96bb-082fc704cac0` 首次 HTTP 200；同一请求第二次 HTTP 500）· 跨仓：`tellurion-data`（主单，改 `sameMetadata`）· 依赖：`CORE-V2-P1A-DATASET-HASH-PARITY`、`CORE-V2-P1A-RESOLVE-AUTH`

- **① 目标**：同一数据集（六分量 + 内容指纹相同）可被**重复 resolve**：第二次不再因 `as_of` 不同报 `snapshot_mismatch`；core 侧连续两次 run 均成功且 `dataset_snapshot_hash` 逐字节不变。
- **② 上下文（实测，2026-11-30）**：`as_of` 不进 dataset hash，却进 data 的 `sameMetadata` 全等比较（`tellurion-data:internal/serving/cache.go:62`）。core 每次 `as_of = time.Now()`，因此同一份数据集的**第二次** resolve 必然 hash 相同、metadata 不同 ⇒ data 500。实测：同一请求二次运行 → core 500 `dataset_version_unavailable`（响亮失败，未静默降级，②的判据同时被真栈验证）。影响面：同一数据集只能成功跑一次回测，批量 / 重复回测不可用。
- **③ 要求**：① data 侧把 `as_of` 排除出 `sameMetadata` 等值比较，身份 = 六分量 + 内容指纹，`as_of` 仍原样回显（主单在 data 仓）；② core 侧**不改** `as_of`（仍取 run 发起时刻，PIT 可见性语义不变）、不改 dataset hash 编码；③ 本仓保留互指条目 + 真栈验收证据。
- **④ 约束与非目标**：不把 `as_of` 塞进 dataset hash（身份会随墙钟漂移）；不改 core 的 PIT 过滤；不改 data 的 `visible_at` 语义；不靠重启 data-service 清缓存来「通过」验收。
- **⑤ 验收**（可机械执行）：① data 修复进入运行栈后，同一请求连跑两次：两次 HTTP 200、两次 `dataset_snapshot_hash` 逐字节相同、`quant.run_provenance` 出现**两条 completed** 行；② 破坏验证：把 data 的修复回退 ⇒ 第二次 500 `dataset_version_unavailable`（core 响亮失败）；③ 本仓 `go test ./pkg/backtest -run TestDatasetIdentity` 仍绿。
- **⑥ 边界**：`sameMetadata` 的等值口径归 `tellurion-data`（主单）；core 只负责「不把 `as_of` 变成身份」与真栈验收，不改 data 实现。
- **施工记录（2026-11-30）**：本条先以临时编号 `CORE-V2-P1A-RESOLVE-ASOF-IDENTITY` 立单，收口时按主任裁决对齐 data 侧命名，统一为 `SNAPSHOT-ASOF-NOT-IDENTITY`。data 侧 `c0aa3c8`（`DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY`）：`sameMetadata` 比较前把 `AsOf` 归零，其余字段仍全等；`metadata.as_of` 保留**首次物化**坐标。core 零代码改动（`as_of=time.Now()` 与 dataset hash 编码都不动）。
  - **真栈验收（`tellurion-next`，analysis 镜像构建于 `01:07:42Z` > `78816ff` 提交时间 `01:01:29Z`，data 镜像由 `c0aa3c8` 重建 `01:12:59Z`）**：同一请求 `momentum / 600519.SH / 2024-02-01→2024-03-29` 连跑两次：
    - RUN1 `37dae8c3-2531-4fe9-9ee8-a6e3005a3e89` HTTP 200 `completed` `total_return=0.0023666665749636014`；
    - RUN2 `54760fa6-161c-45d7-ad36-5ee6627e9a9e` HTTP 200 `completed` `total_return=0.0023666665749636014`；
    - `quant.run_provenance`（库 `tellurion_e2e`）两行同值：`dataset_snapshot_hash=363e2c72e009392a9a92b2bdc848fac629604c69659753f369db60f38a7bd039`，`run_spec_hash` 同为 `64dd7219…`，`data_version=1d:2026-11-13+n=6355816#c=4cb011c096341ee6`，`adjustment_basis=qfq`；
    - `run.backtest_results` 两行 `result_status=completed`；
    - `GET /datasets/363e2c72…` → 200，`metadata.as_of=2026-11-30T01:13:15Z`（首次物化坐标，第二次未被改写），`calendar_hash=e8b22af3…`。
  - **破坏证据（修复前，同栈同请求）**：第二次 HTTP 500 `dataset_version_unavailable`（data 侧 `snapshot_mismatch: … different metadata (same six components, different as_of?)`）——core 响亮失败，未静默降级。修复后同场景 200，前后对照成立。
  - **遗留说明**：本次栈内 analysis 用 `Dockerfile.service` 本地构建、未传 `BUILD_COMMIT`，故两行 `engine_version=devel`，符合「本地可为 devel、发行路径必须注入」的取舍（`CORE-V2-P1A-ENGINE-VERSION-STAMP`），不影响本条判据。

### CORE-V2-P1A-RESOLVE-AUTH · P1a② `/datasets/resolve` 鉴权：响亮失败而非静默降级 [P2] ✅ 2026-11-30（core 侧 `ee4b2af`）

> 档 5（v2 门禁）· 来源：`CORE-V2-P1A-DATA-VERSION-WIRING`（4000ca9）施工中实测缺口 · 跨仓：`tellurion-data`（见其台账同名条目）· 依赖：无

- **① 目标**：data 开启 secret（`data_service.token`）之后，core 的 `/datasets/resolve` 仍能取到 `data_version`；取不到时**明确报错**（或启动期就探测出来），而不是 401 后静默落成 `unregistered` —— 今天的行为会让「鉴权配错了」和「data 真的没登记版本」在留痕里长得一模一样。
- **② 上下文（实测，2026-11-30）**：`cmd/analysis/wiring/dataset_version.go:51-56` 的 `NewDatasetVersionResolver` 只吃 `baseURL`，请求**不带** `data_service.token`；`pkg/backtest/dataset_version.go:94-100` 把任何 resolve 错误（含 401）统一映射为 `unregistered` + 一条 WARN，run 继续 —— 于是配错 token 的部署会静默产出「版本未登记」的留痕，且无人发现。
- **③ 要求**：① 取数口带上 `data_service.token`（与其它 data 调用同源，不新增配置项、不复制 token）；② 区分**可降级的缺失**（200 且 `metadata.data_version` 为空 ⇒ `unregistered`）与**不可降级的鉴权/网络失败**（401/403 及其它非 200 ⇒ 明确错误，run 失败或启动期硬失败）；③ 启动期探测：若 `data_service.token` 已配置，则启动时对 `/datasets/resolve` 打一次探针，鉴权失败即拒绝启动（fail-fast），避免跑到第一批 run 才发现。
- **④ 约束与非目标**：不改 data 侧鉴权实现（归 data）；不新增配置键；不把 token 写进日志 / 留痕 / 错误文本（脱敏）；不动「版本号不改变回测结果」的既有取舍（缺版本仍可降级，鉴权错误不可）。
- **⑤ 验收**（可机械执行）：① `go test ./cmd/analysis/wiring -run TestDatasetVersionResolver_SendsToken` PASS（httptest 断言 `Authorization` 头带上 token）；② `go test ./cmd/analysis/wiring -run TestDatasetVersionResolver_UnauthorizedIsLoud` PASS（桩返回 401 ⇒ 返回可识别错误，**不是** nil-error 空版本）；③ `go test ./pkg/backtest -run TestDatasetIdentity_AuthFailureIsNotUnregistered` PASS（鉴权错误不再映射成 `unregistered`）；④ 破坏验证：把 token 头去掉 ⇒ ① 红；把 401 也当 `unregistered` ⇒ ②③ 红；⑤ 启动期探针：`go test ./cmd/analysis -run TestKernel_DataServiceAuthProbe`（配了 token 且探针 401 ⇒ 启动失败并点名 `data_service.token`）。
- **⑥ 边界**：token 配置口径与鉴权实现归 `tellurion-data` 与本仓 `pkg/bootstrap`（既有 `data_service.token` 解析）；本单只改 resolve 取数口与降级策略。
- **施工记录（2026-11-30，core 侧）**：`NewDatasetVersionResolver` 增加 token 参数（空 token 不发 `Authorization`，与行情取数同一口径）；`resolveDatasetIdentityForRun` 把 401/403、其它非 200、网络失败、响应解不出统一映射为 `ErrDatasetVersionUnavailable`（run 失败、不写留痕），只有 200 + 空版本才降级 `unregistered`；启动期探针 `probeDataServiceToken` 在配了 token 时探一次 `/datasets/resolve`，401/403 ⇒ Fatal 并点名 `data_service.token`（连不上 / 其它状态码不拦启动，避免一次抖动放大成拒起）。用例 `TestDatasetVersionResolver_SendsToken` / `_UnauthorizedIsLoud`、`TestDatasetIdentity_AuthFailureIsNotUnregistered`、`TestKernel_DataServiceAuthProbe`；破坏验证两条真做真还原（去 token 头 ⇒ 红；401 压回 unregistered ⇒ 红）。data 侧（401 稳定错误码、401/404 不得表达「没有版本」）归 data 仓同号单。

### CORE-V2-P1A-ENGINE-VERSION-STAMP · 执行核版本可钉：发行产物与 `/version` 与留痕一致 [P2] ✅ 2026-11-30（`f41d7e3`）

> 档 5（v2 门禁）· 来源：`CORE-V2-P1A-REPLAY-BITWISE` 的 `engine_version` 维度（测试侧已去平凡化，见其施工记录补充）· 跨仓：`tellurion-orchestration`（`/version` 汇总）、部署编排（镜像构建参数）· 依赖：无

- **① 目标**：任一 run 的留痕 `engine_version` 能**反查到确实跑起来的那个构建**：发行镜像 / 生产进程带上构建期注入的真实标签，`/version` 回显同一值，门禁能断言「标签非退化且与部署产物一致」。
- **② 上下文（实测，2026-11-30）**：`pkg/backtest` 的 `engineVersion()` 今天已支持构建期注入（`-ldflags "-X tellurion/pkg/backtest.versionOverride=<commit>"`，优先级高于 `debug.ReadBuildInfo` 的 `vcs.revision`）；`ci.yml` 与 `Makefile` 的 `test` 目标已带该参数，因此**测试内**两 run 的标签相等已是真值。仍缺三块：① 镜像 / 部署编排是否传该 `-ldflags`（未验证、无守护）；② `/version` 是否回显同一标签（未接线）；③ 门禁是否断言「标签非 `devel`/`unknown`」（今天退化只打印日志，不红）。
- **③ 要求**：① 发行构建（Dockerfile / 部署清单 / `make build`）统一注入 commit（或 tag+commit），并把注入点收成一处（不许多处各写一遍）；② `/version` 回显该标签，且与最近一次 run 留痕的 `engine_version` 可对账；③ 新增门禁断言：v2 门禁 job 里 `engine_version` 为 `devel`/`unknown` 时**红**（而不是只打印「未覆盖」），促使部署侧补齐注入；④ 缺注入时启动日志点名缺的是哪个来源（`versionOverride` / `vcs.revision` / 模块版本）。
- **④ 约束与非目标**：不改 `engineVersion()` 的派生优先级与 `RunSpecInput` 编码（改就升域标签）；不引入版本服务或新表；不要求本地开发环境注入（本地仍可为 `devel`，但门禁必须红）。
- **⑤ 验收**（可机械执行）：① `go test ./pkg/backtest -run TestEngineVersion_RejectsDegenerateInGate` PASS（退化标签在门禁模式下报错，本地模式只告警）；② 镜像构建产物内 `go tool buildid`/启动日志显示注入值，`/version` 返回同一值（`cmd/analysis` 的 `/version` 用例）；③ 破坏验证：把注入参数从 Dockerfile 去掉 ⇒ 门禁用例红且日志点名缺注入；④ `ci.yml` 与 `Makefile` 的注入口径仍是同一份（repoguard 或注释守护）。
- **⑥ 边界**：注入参数与构建产物归本仓（与部署编排）；`/version` 汇总归 `tellurion-orchestration`；本单不重写 `engine_version` 的派生规则。
- **施工记录（2026-11-30）**：派生规则收成 `engineVersionWithSource()` 唯一实现，导出 `EngineVersionStamp()`（值 + 来源）与 `ValidateEngineVersionStamp()`（空 / `devel` / `unknown` 判退化）；新增 `tools/ci/versionstamp` 探针 —— CI 用 `-ldflags "-X tellurion/pkg/backtest.versionOverride=$(git rev-parse HEAD)"` 断言「标签 == 实际 commit」，并配负向对照（错期望必须非零退出）；`cmd/analysis/Dockerfile` 注入同键且缺 `BUILD_COMMIT` 拒绝构建，`Dockerfile.service` 按 `BUILD_COMMIT` 注入（本地可留空）；Makefile 的 `COMMIT` 改为完整 SHA；启动日志打 `engine_version` + `engine_version_source`，退化时点名缺的来源；`tools/check_deploy_consistency.py` 新增「四处注入键同一份 + Makefile 不得短 SHA」静态守护（三条破坏验证真做真还原）。
  - **未覆盖/归属**：`/version` 汇总归 `tellurion-orchestration`（本仓无该端点，不新建）；镜像容器内读取标签需 Docker daemon，本机不可用，只有真构建 + 静态守护。

### CORE-V2-P1A-REPLAY-BITWISE · P1a② 同一冻结输入两次 run 结果逐位一致 [P1] ✅ 2026-11-30（2026-11-30 订正：原证据只覆盖显式 seed + 3 只票池，已补默认路径用例并收窄结论范围）

> 档 5（v2 门禁）· 来源：v2 目标 §6 P1a② · 裁决：ODR-075 D2 · 依赖：`CORE-V2-P1A-DATA-VERSION-WIRING`（否则「冻结输入」不可判定）

- **① 目标**：给出整链证据——同一 `dataset_snapshot_hash` + 同一 `run_spec_hash` + 同一 seed 跑两次，结果**逐位相等**；这是 P1a 转正判据。
- **② 上下文（实测）**：现有证据只到「同参 hash 一致」（`pkg/backtest/provenance_test.go:7,297`）与 Go 内置 vs WASM 的逐位一致（`pkg/backtest/qt31_symbol_scope_test.go:509+`），**没有**「两次 run 结果逐位一致」的整链用例；`dataset_snapshot_hash` 的数据版本由 `CORE-V2-P1A-DATA-VERSION-WIRING` 补齐后，「同 hash ⇒ 同数据版本」才成立。
- **③ 要求**：① 一条 opt-in 集成用例，用同一 `run_spec` 连跑两次（第二次冷启动或新进程，避免内存复用掩盖不确定性）；② 对结果做**规范化序列化**后比较字节：按既有 provenance 的 canonical JSON 口径（键排序、浮点格式化固定、不含时间戳 / 随机 id / 指针地址）；③ 同时断言三 hash 与 `seed` 相等；④ 结果摘要不得依赖 run 开始时间、worker 顺序或 map 迭代顺序。
- **④ 约束与非目标**：不改引擎算法、不改指标口径、不新增结果表；不负责调度编排（那是 `ORCH-V2-P1A-REPLAY-JOB`）；**不把「两次都失败且错误文本一致」当作通过**（失败必须显式排除）。
- **⑤ 验收**（可机械执行）：① `go test ./cmd/analysis -run TestP1A_ReplayBitwiseIdentical -count=1` PASS，输出两次的 `result_digest` 与三 hash 六元组相等（**2026-11-30 本单落地时去掉了 `V2_REPLAY_IT` 开关**：实测 0.05s，SKIP 不算绿，故改为常态跑进 `go test ./...`，需要临时排除时用 `-run` 选择器）；② 三条破坏验证各自红：seed 改 1 / 区间多一天 / 票池少一只 ⇒ `dataset_snapshot_hash` 或 `run_spec_hash` 变且 `result_digest` 不等；③ 还原后重跑绿。**（2026-11-30 订正追加）** ④ `go test ./cmd/analysis -run TestP1A_ReplayBitwiseIdentical_DefaultSeed -count=1` PASS —— 不带 seed、30 只票池（> `MaxOpenPositions`）、连跑 3 次，成交笔数/成交明细/净值曲线/指标逐位相同；⑤ 破坏验证：`pkg/strategy/expression/risk.go` 的 top-N 退回 map 序 + 去掉平手裁决 ⇒ ④ 红（`trades` 与 `result_digest` 均变），逐字节还原后复绿。
- **⑥ 边界**：用例与摘要口径只落在 `cmd/analysis/`（或 `pkg/backtest` 的 opt-in 集成文件）+ 测试辅助；不改 `pkg/backtest` 的生产计算路径（除非为可复现性修明确的非确定性缺陷，那要另立单）。
- **施工记录（2026-11-30）**：`cmd/analysis/p1a_replay_bitwise_test.go`。两次独立 run（各自新建 provider + engine，`require.NotEqual` 钉住 run id 不同），三 hash 取自引擎自己写的 provenance 记录，`result_digest = sha256(canonical)` 覆盖成交（symbol|direction|qty|price|RFC3339Nano，按结果顺序不排序）+ 净值序列 + 关键指标；浮点用 `'g',17` 无损往返；刻意排除 `Trade.ID`（tracker 用 `uuid.New()`）、`response.ID`、`StartedAt/CompletedAt`。证据 `result_digest=67015354…` 两次相同、`trades=31`、`run_spec_hash=4a3c1d08…`、`dataset_snapshot_hash=5ca9a9c5…`，三次独立进程复跑同值。三条破坏验证为子用例（seed 改 1 ⇒ 只动 `run_spec_hash`，如实记录「引擎不用 RNG 撮合」；区间多一天 ⇒ 三 hash + digest 均变，31→33 笔；票池少一只 ⇒ 31→17 笔）。手工破坏：让第二次 run 复用第一次的 id ⇒ 红并指明「不是两次独立执行」，还原后复绿。
- **施工记录补充（2026-11-30，engine_version 维度去平凡化）**：初版落地时该维是**退化**的（`engine_version=devel`，两次 run 相等平凡成立，等于没证）。已做两件事：
  1. `pkg/backtest/provenance.go` 新增构建期注入点 `versionOverride`（`-ldflags "-X tellurion/pkg/backtest.versionOverride=<commit>"`，优先级最高），`engineVersion()` 四级派生被 `TestEngineVersion_DerivationMatchesBuildInfo` 逐分支钉住；`TestEngineVersion_DrivesRunSpecHash` 证明它进 `RunSpecInput` ⇒ 进 `run_spec_hash`（注入后实测 `run_spec_hash` 由 `4a3c1d08…` 变 `2d262039…`）。
  2. `ci.yml` 的 Test 步骤与 `Makefile` 的 `test` 目标都带上该 `-ldflags`（无 git 时退回 `devel`，不阻断构建），于是**CI 里这一维是真值**；本用例按实际标签打印覆盖状态：真值 ⇒ `engine_version 维度已覆盖（钉到构建标签 …）`，退化 ⇒ `… 维度**未覆盖**（相等是平凡成立）…`，不再拿平凡相等当证明。
  - **仍未覆盖的一小段（已立单 `CORE-V2-P1A-ENGINE-VERSION-STAMP`）**：CI 只能证「同一二进制内两次 run 的标签相等」，证不了「这个标签等于跑起来的那个 commit」——后者要发行镜像/生产进程同样注入，并在 `/version` 与留痕之间做一致性检查。
- **订正记录（2026-11-30，agent 侧真栈回放取证触发）**：
  1. **原结论范围收窄**：上面两条施工记录证明的是「**显式 seed** + 3 只票池」下的逐位一致。票池 3 只远低于 `MaxOpenPositions=20`，探测策略也只按 symbol 排序发信号 —— **没有**走到「候选数超过上限且权重相同」这条真实路径，所以原证据**不构成默认路径（不带 seed）的可复现性证据**，也不能据此说「同一请求重跑必然逐位一致」。
  2. **真栈实测到的反例**：隔离栈 `analysis:8085`，同一请求（`expression_template`、`lookback=8`、312 只票池、2024-06-03..06-28）连跑两次 ⇒ 成交 **114 vs 108** 笔、Sharpe **-9.73 vs -9.56**，差异从第 1 个交易日就出现（都买满 20 只，名单不同）。此前 agent explore 侧同现象为 113 vs 111（Sharpe -2.255 vs -2.312），两次的 `run_spec_hash` 逐字节相同。
  3. **根因（与 seed 无关）**：`pkg/strategy/expression/risk.go` 在 `len(weights) > MaxOpenPositions` 时先按 **map 遍历序**灌 `entries`，再只按 `weight` 降序排（`sort.Slice` 不稳定）。默认表达式 `cs_rank(close) > 0.8` 让所有通过的票拿到同一 strength，等权后 weight **完全相同** ⇒ top-20 的取舍由 map 序决定。同函数的缩放求和、以及 `sizer.Size` 的 `MaxTotal` 求和也是 map 序累加（浮点不满足结合律，尾数随之漂移）。**引擎没有任何随机撮合环节、没有任何生产路径消费 `Engine.RNG()`**，所以这条缺陷与 seed 完全无关；无论 seed 配什么都会漂。
  4. **seed 口径落地**：`pkg/backtest/engine.go` 两条构造入口都删掉了「`Seed == 0` 用 `time.Now().UnixNano()` 播种」这条路径，缺省固定 0；`provenance.seed` / `run_spec_hash` 照旧，`docs/SPEC.md`「随机性只来自显式 seed」与 `docs/openapi.yaml` 的 `seed` 描述均写明「引擎无随机撮合，seed 仅身份位、不参与数值」。**不新增请求字段**（加一个不参与数值的 DTO 字段只是噪音，还要动 contracts 发版）。
  5. **修复**：`risk.go` 的 top-N 改 `(weight desc, symbol asc)` 平手裁决、缩放求和按 symbol 升序；`sizer.Size` 的求和同口径（该分支在等权下不可达，属同类隐患一并收口）。
  6. **新增默认路径用例**：`TestP1A_ReplayBitwiseIdentical_DefaultSeed`（`cmd/analysis/p1a_replay_bitwise_test.go`）—— 30 只票池、恒真表达式 `close > 0`、真实 `ExpressionStrategy`（等权 sizing，30 > 20 必触发平手截断）、**不配 seed**、连跑 **3** 次。证据：`trades=142`、`seed=0`、`run_spec_hash=4acf69bb…`、`dataset_snapshot_hash=e0eb7c76…`、`result_digest=7af03a97…` 三次相同。
  7. **破坏验证（本仓两条）**：① `risk.go` 改回「map 序 + 只按 weight 排」⇒ 上述默认路径用例红（`trades=155 vs 171`、`result_digest` 不等），`TestCheck_TopN_TiedWeights_Deterministic` / `TestCheck_CashBuffer_SumOrderStable` 同步红（后者报 `S29.SH` 权重尾数差 1 个 ULP）；② `engine.go` 改回墙钟播种 ⇒ `TestEngine_DefaultSeedIsDeterministicNotWallClock` / `TestEngineWithOptions_DefaultSeedIsDeterministic` 红。逐字节还原后（`risk.go` sha256 `1ff3707c…`、`engine.go` sha256 `420f399b…`）全部复绿。
  8. **seed 维度的判据同步收紧**：原「seed 改 1」子用例只断言 `run_spec_hash` 变；现在补断言 `result_digest` **必须不变**（引擎无随机成分）。将来若真引入随机撮合，这条断言会红，迫使同步改 SPEC 与本节口径，而不是让「seed 仅身份位」悄悄失效。
  9. **仍未覆盖**：默认路径用例没有跨进程冷启动（与基线用例同限制）；`Trade.ID` 的纳秒墙钟仍不进摘要（REV-22 已登记）。

### CORE-V2-P1A-VISIBLE-AT-CROSS-REPO · P1a③ 跨仓 `visible_at` 未来数据反例 [P1] ✅ 2026-11-30（`b5bad16` + `7cbca28`）

> 档 5（v2 门禁）· 来源：v2 目标 §6 P1a③ · 依赖：无（不依赖任何裁决）

- **① 目标**：构造「data 侧返回了 `visible_at` 晚于 `as_of` 的行，core 回测不可见」的跨仓反例，证明 PIT 不可见在整链上成立，而不是只有单侧单测。
- **② 上下文（实测）**：今天只有 core 单测（`pkg/backtest/intraday_test.go:192-199`、`pkg/backtest/engine_listing_test.go:57-65`）与 data 侧过滤（`tellurion-data:internal/schema/visible_at.go`、`docs/dataflow.md:44-61`），**缺**「同一条未来行在整链上不可见」的对拍。
- **③ 要求**：① 固定夹具在 data 侧造一条 `visible_at > as_of` 的行情行；② 同参跑 core run，断言该行未进入任何信号与成交；③ 把该行 `visible_at` 改到 `as_of` 之前再跑，断言结果**发生变化**（证明夹具真能影响结果，不是空跑）。
- **④ 约束与非目标**：不新建 PIT 框架（目标 §5.1）；不改 data 的 `visible_at` 过滤语义（只读消费）。
- **⑤ 验收**（可机械执行）：`V2_PIT_IT=1 go test ./cmd/analysis/... -run TestP1A_VisibleAtFutureRowInvisible -count=1` PASS。用例必须同时给出三向断言：① 夹具行（`visible_at > as_of`）不出现在任何信号 / 成交明细中（按 `trade_date` 与 `visible_at` 双查）；② 把该行 `visible_at` 改到 `as_of` 之前重跑，结果集合**增加**（证明夹具真能影响结果）；③ 断言使用的是 data 的真实过滤路径（HTTP 桩返回原始行，过滤发生在 data 侧而非测试里先剪掉）。破坏验证：把 data 的 `visible_at` 过滤临时置为恒真 ⇒ 用例 ① 红；未设 `V2_PIT_IT` 时 SKIP（不算绿）。
- **⑥ 边界**：夹具与断言归 core e2e / integration；过滤实现归 `tellurion-data`。

### CORE-V2-P1A-CHECKORDER-ZERO-BROKER · P1a④ Mock 报送前被拒时 broker 调用次数为零 [P1] ✅ 2026-11-30（`862e657`）

> 档 5（v2 门禁）· 来源：v2 目标 §6 P1a④ · 裁决：ODR-075 D1 · 依赖：无裁决依赖（risk 快照可用即可开工）

- **① 目标**：让「最终订单在 core 同步裁决」这条稳定边界在代码里成立，并证明拒绝路径下 broker 调用次数为 0。
- **② 上下文（实测，与目标叙述冲突）**：`pkg/risk/interfaces.go:95` 的 `StandardRiskEngine.CheckOrder` 仍是 `panic("contract stub: not implemented")`，**零生产调用者**；`pkg/trading/interfaces.go:99` 的 `ExecEngine.Submit` 也是 stub，护栏 `pkg/trading/exec_submit_risk_check_test.go:40-49` 只钉住「未来实现必须先调 `CheckOrder` 并接住裁决」；手工下单 `cmd/analysis/handlers_execution.go:194` 直接 `trader.SubmitOrder`，**不经任何风控**。而目标 §2/§3 与本仓 `AGENTS.md:29` 按「已在 core 同步裁决」叙述（类型名也写错成 `RiskPolicy`）。
- **③ 裁决结论（2026-11-30，ODR-075 D1）**：**接线**。四份真相源同向——v2 §2 稳定边界、§5.4「无论谁选包最终都过 CheckOrder」、`pkg/trading/interfaces.go:89-91` 冻结契约（Submit 必须先过挂点、被拒不得送 broker）、`pkg/risk/interfaces.go:59-66` 冻结注释（任何订单报送 broker 前必须先过这里）；改目标口径等于同时推翻这四处，且「别处」没有落点（broker 只有整手形状校验 `tellurion-broker:internal/gateway/mock.go:670`，orchestration 不解释结果，risk 不出订单）。
  - **范围（最小裁决集，做）**：① 数量合法（复用 `pkg/risk/lot.go:136 ValidateOrderQuantity`，实测今天零生产调用）；② 单票权重上限（`risk.Policy.Config.MaxPositionWeight`，`PolicyFromSnapshot` 已有）；③ 停牌 / 不可交易（若 `pkg/marketdata/riskwarning.go` 在场上则接，不新增数据面）。
  - **fail-closed**：零值 `Verdict{}` 一律拒绝（`pkg/risk/interfaces.go:42-51` 已冻结该语义，`TestVerdictFailClosed` 在钉）。
  - **明确不做（留 K1+）**：T+1、自成交、涨跌停制度等实盘级合规规则——`pkg/risk/interfaces.go:64-66` 明写留 K1+，不属于 P1a④；也不借本单引入实盘通道。
- **④ 要求**：`CheckOrder` 实现（持有 `Policy` + 装配层注入的持仓读取依赖，**不改 `OrderIntent` 冻结形状**）+ 两个消费点接线（`handlers_execution.go:178-233` 与 `ExecEngine.Submit` 真实现；stub 登记同批删除）+ 风控拒绝专用错误码（不复用模糊 400）+ 启动日志点名 `Policy.Source`（`risk_snapshot` / `builtin_default`）。**不得 fake success**。
- **⑤ 验收**（四组，全绿才算过）：① `go test ./pkg/risk -run 'TestCheckOrder_(QuantityReject|WeightReject|HaltReject|ZeroVerdictReject|Allow)' -count=1` PASS（数量 / 权重 / 停牌 / 零值 fail-closed / 正常放行各一条）；② `go test ./cmd/analysis -run TestExecution_RejectedOrderZeroBrokerCalls -count=1` PASS（手写下单被拒时 `SubmitOrder` 调用计数 = 0，返回专用错误码如 `risk_rejected`）；③ `go test ./pkg/trading -run TestExecSubmitRiskCheck -count=1` PASS（A/B/C 三条护栏转绿，stub 登记删除）；④ 破坏验证：摘掉任一消费点的闸门 ⇒ 对应用例红且计数 1；还原后复绿。
- **⑥ 边界**：裁决实现与消费点在本仓；规则真相源归 `tellurion-risk`；`/version` 通道性质与运行期复核见 `CORE-BROKER-RUNTIME-RECHECK`（⏸，另一件事）。
- **施工记录（2026-11-30，`862e657`）**：`pkg/risk/checkorder.go` 实现最小裁决集（数量 → 停牌 → 单票权重），`Verdict{}` 零值即拒绝，事实查不到（依赖报错 / 权益非正 / 参考价缺失）一律落回拒绝；手工下单在 `trader.SubmitOrder` 前裁决（拒绝 ⇒ 422 `code=risk_rejected` + `rule`；闸门未装配 ⇒ 503，不留静默旁路）；`*StandardExecEngine.Submit` 真实现（先 `CheckOrder` 再接 broker），`execSubmitStubSlots` 清空。装配共用一个闸门，启动日志点名 `risk_policy_source` / `max_position_weight` / `tradability_check=not_configured`（core 无停牌数据面，以端口实现规则、装配期 nil 并显式登记，不新增数据面）。覆盖率：`checkorder.go` 语句 100%，`pkg/risk` 87.8%、`pkg/trading` 82.6%。破坏验证两处（handler 拒绝分支置假 / Submit 裁决分支置假）均红且计数 1，还原后复绿。

### CORE-V2-P1C-DELISTED-UNIVERSE · P1c 回测 universe 含退市标的的证据 [P1] ✅ 2026-11-30（`b20bade`）

> 档 5（v2 门禁）· 来源：v2 目标 §6 P1c · 依赖：无（机制已具备）

- **① 目标**：证明回测票池确实包含区间内已退市 / 将退市的标的（无幸存者偏差），并留可复核证据。
- **② 上下文（实测）**：机制已具备 —— data `/api/v1/stocks/listing-windows` 已实装（`tellurion-data:internal/httpapi/server.go:155`），core 启动期与 walk-forward 窗口引擎已注入（`cmd/analysis/main.go:86-112,151-155`），偏差标记读面在 `cmd/analysis/handlers_listing_status.go`；缺的是「一次真实 run 里退市票确实进池、退市后不再入选」的证据。
- **③ 要求**：① 选一个含退市标的的区间跑一次 run；② 断言退市票退市前入选、退市后不再入选；③ 留 run id + listing 状态读面输出；④ 与 data 侧 `market.stocks` 的退市覆盖（2026-11-12 起 343 行）对拍。
- **④ 约束与非目标**：不为证据改引擎语义；不改 data 端点形状。
- **⑤ 验收**（可机械执行）：`V2_DELISTED_IT=1 go test ./cmd/analysis/... -run TestP1C_DelistedUniverse -count=1` PASS，断言三条：① 退市日之前该票出现在票池（`in_universe=true`），退市日之后不再出现；② 一次真实 run 的 `listing_status` 读面输出被存档为证据（run id + 计数）；③ 与 data `listing-windows` 对拍：该区间内 `delisted` 数量与 data 返回值一致（2026-11-12 起 343 行口径）。破坏验证：关掉 listing 注入（`SetListingWindows` 传 nil）⇒ 断言 ① 红、退市票数量归零。
- **⑥ 边界**：证据与断言在 core；数据与端点归 `tellurion-data`。
- **施工记录（2026-11-30，`b20bade`）**：`cmd/analysis/p1c_delisted_universe_test.go`，**常态跑**（原 `V2_DELISTED_IT` 开关已移除：只依赖内存行情 + 进程内引擎，0.09s，SKIP 不算绿）。夹具 `600009.SH` List=2010-01-01 / Delist=2021-06-01 + 全程在市对照票；两段真回测（退市前 2021-04-01..06-11、退市后 2021-07-01..07-30），第二段**保留退市后 K 线**以排除「数据缺失」的假绿。证据：`in_universe_before=62 in_universe_after=0 trades_before=7 trades_after=0`，退市前 60 个交易日逐日名单均含该票。破坏验证：`SetListingWindows(nil)` ⇒ 三条腿全红（退市后仍 30 个交易日在池、7 笔退市后成交、票池规模 2≠1），还原后复绿。

### CORE-V2-P1D-FREEZE-V1 · P1d 冻结一个静态确定性 champion 与对照口径 [P2] ⏸

> 档 5（v2 门禁）· 来源：v2 目标 §6 P1d / §5.3 · 依赖：P1b、P1c 通过 + `tellurion-strategy:STRATEGY-V2-P1D-FROZEN-V1-IDENTITY`（身份来源，先立）

- **① 目标**：冻结 **1 个**静态、确定性 champion（V1）及其身份与对照口径，作为后续唯一默认基线。
- **② 上下文**：全仓 grep `champion|freeze|V1` 无业务落点；P1d 要求前序 P1b（`hypothesis_source` + 完整验证）与 P1c（相关性 / 退市）先过；strategy 侧身份落在 `STRATEGY-V2-P1D-EVIDENCE-REGISTRATION`（精验凭证）与 `STRATEGY-V2-P1D-FROZEN-V1-IDENTITY`（不可变身份）两单。
- **③ 要求**：① 选定 champion 并固定参数与 seed；② 记录身份四元组（strategy ref + 版本 hash + `run_spec_hash` + 数据集身份）与对照口径（成本、滑点、区间）；③ 复用 P1a② 用例提供「同身份重跑即同结果」引证。
- **④ 约束与非目标**：**不要求凑参数包数量、不建参数高原库**（目标 §5.3）；不做选包 / 保持 / 防抖（那是 V2）。
- **⑤ 验收**（可机械执行）：① `docs/v1-champion.md` 冻结节落库，字段固定为「strategy ref + 版本 hash + `run_spec_hash` + `dataset_snapshot_hash`（含 `data_version`）+ seed + 对照口径（成本 / 滑点 / 区间）+ 冻结节 hash」；② `go test ./cmd/analysis/... -run TestV1ChampionIdentityStable -count=1` PASS（重复计算身份 hash 恒等；任一字段改动 ⇒ hash 变）；③ `V2_REPLAY_IT=1` 的 P1a② 用例以该身份跑通（同身份 ⇒ 同结果）；④ 破坏验证：把封存身份里的 seed 改 1 ⇒ 身份 hash 变、用例 ② 红；⑤ 改 champion 必须新立单（本单完成后关闭，不得原地改身份）。
- **⑥ 边界**：身份与对照口径在 core；资产登记归 `tellurion-strategy`。
- **重开条件**：P1b 与 P1c 通过，且 `STRATEGY-V2-P1D-EVIDENCE-REGISTRATION` 与 `STRATEGY-V2-P1D-FROZEN-V1-IDENTITY` 均落地。

> **重开条件复核（2026-11-30）**：仍不成立 —— P1c 已过（退市腿 ✅ `b20bade`，相关性已裁归 analytics ODR-075 D3），
> 但 **P1b 未过**：`tellurion-agent:docs/TASKS.md` 的 `AGENT-S2-HYPOTHESIS-SOURCE` 仍 ⏸（等 S1 出口）；
> strategy 两条身份单（`EVIDENCE-REGISTRATION` / `FROZEN-V1-IDENTITY`）均 ⏸。差 P1b + strategy 两单。
> 见 [`reports/test-2026-11-30/summary.md` §8](../reports/test-2026-11-30/summary.md)。
>
> **2026-11-30 追加（ODR-076 D2）**：本单拆两段 —— **机制半边已落**
> `CORE-V2-P1D-A-CHAMPION-IDENTITY`（✅ 同日），剩余工作量收窄为「填值 + 引证」；
> **本单本身仍 ⏸，不出 ✅**。

### CORE-V2-P1D-A-CHAMPION-IDENTITY · P1d 的机制半边：身份口径与冻结清单骨架 [P2] ✅ 2026-11-30

> 档 5（v2 门禁）· 来源：ODR-076 D2 · 依赖：无（刻意不依赖 P1b / strategy 两单）

- **① 目标**：把 P1d「冻结一个 champion」里**不含外部证据**的那半边做掉 —— 身份七项怎么编码、怎么复算、改了怎么被发现；不填任何真实冻结值。
- **② 上下文（实测）**：全仓 `grep champion` 无业务落点；身份七项里 strategy ref / 版本 hash / 资产登记归 strategy 两单（均 ⏸），而「身份怎么表达、清单长什么样、变了会不会被发现」零外部依赖 —— 这是可以不等 P1b 的部分（ODR-076 D2）。
- **③ 要求**：① `internal/champion` 提供 `Identity`（strategy_ref / version_hash / run_spec_hash / dataset_snapshot_hash / data_version / seed / comparison 七字段）+ `Validate`（缺项点名、区间倒置拒绝）+ `Canonical` + `Hash`（`sha256:` + schema 版本前缀参与输入）；② `docs/v1-champion.md` 冻结节骨架：`status: unfrozen`，七格逐项写「未定 + 为何未定」，写明解冻四步；③ 守卫用例钉住「重复计算恒等 / 任一字段改动 ⇒ hash 变 / 缺字段拒绝出值 / 文档保持 unfrozen」。
- **④ 约束与非目标**：不宣告 V1 已冻结；不填任何版本 hash / 冻结节 hash；不改 contracts；不做选包、不建参数高原（§5.3）。
- **⑤ 验收**（可机械执行）：`go test ./internal/champion -count=1 -cover` PASS（实测 96.8%）；`TestV1ChampionIdentityStable` 覆盖 10 处单字段变动；`TestV1ChampionDocStaysUnfrozen` 只认 YAML front matter（正文出现 `status: unfrozen` 不算）；破坏验证两条 —— ① `DataVersion` 的 json tag 改 `-`（移出编码）⇒ `data_version` 子用例红；② 文档 front matter 改 `status: frozen` ⇒ 文档用例红；两者逐字节还原后复绿。
- **⑥ 边界**：身份机制与清单骨架在 core；版本 hash、资产登记与 `FROZEN-V1-IDENTITY` 归 `tellurion-strategy`；真实冻结值归父单 `CORE-V2-P1D-FREEZE-V1`（b 段）。
- **施工记录（2026-11-30）**：新增 `internal/champion/champion.go`（`SchemaVersion=v1-champion-identity/v1`、`StatusUnfrozen`、`Identity/Comparison`、`Validate/Canonical/Hash`）与 `champion_test.go`（4 条用例）；新增 `docs/v1-champion.md`（unfrozen 骨架 + 解冻四步）。设计取舍：`Hash()` 只记录 `run_spec_hash` / `dataset_snapshot_hash` 的**值**，不复制其算法 —— 复制一份就是「同一个 hash 两个实现」的第二真相源。**未覆盖**：真实冻结值、`V2_REPLAY_IT` 同身份复跑腿（父单 b 段，等 P1b + strategy 两单）。

### CORE-V2-P2A-MONITOR-WIRING · P2a regime + drift 接入主流程 [P2] ⏸

> 档 5（v2 门禁）· 来源：v2 目标 §6 P2a · 依赖：P1d

- **① 目标**：让 regime 判定与指标漂移检测进入主流程，能回答「策略是否退化、何时该停」，支撑原 S4 两问。
- **② 上下文（实测）**：`pkg/strategy/monitor/monitor.go:180-236` 的 `StrategyMonitor` 与 `DriftDetector` 存在但**零生产调用**（仅测试引用）；analytics 侧指标漂移只有 golden 对拍，真实 run artifact 腿 ⏸（`tellurion-analytics` 归档条目重开条件）。
- **③ 要求**：① 定死调用点（run 收尾 / 周报）与失败降级口径；② 输出可见的健康度与漂移结论；③ 刷新 / 计算失败不得静默。
- **④ 约束与非目标**：只做监控即可停在本门；**不预埋** Block Bootstrap 与 HMM 基线（仅启动动态路由时，见 analytics 单）。
- **⑤ 验收**（可机械执行）：① `go test ./cmd/analysis -run 'TestP2A_MonitorWired|TestP2A_MonitorFailureVisible' -count=1` PASS；② 一次 run 收尾后读面（run 详情）出现 `regime` 与 `drift` 两类结论字段，字段非空且带计算时间；③ 失败腿：让监控计算返回错误 ⇒ 读面出现显式 `monitor_unavailable` 告警（**不得**静默返回旧值或空对象）；④ 破坏验证：删除调用点 ⇒ 用例 ① 红。`monitor_unavailable` 不算通过（属未覆盖，必须显式告警）。
- **⑥ 边界**：监控装配与读面在 core；压力检验归 `tellurion-analytics`；调度归 `tellurion-orchestration`。
- **重开条件**：P1d 冻结 V1 之后。

> **重开条件复核（2026-11-30）**：仍不成立 —— P1d 未开工（其重开条件「P1b 通过 + strategy 两单落地」未满足，
> 见 `CORE-V2-P1D-FREEZE-V1` 的复核块）。见 [`reports/test-2026-11-30/summary.md` §8](../reports/test-2026-11-30/summary.md)。
>
> **2026-11-30 追加（ODR-076 D3）**：本单拆两段 —— **接线骨架已落**
> `CORE-V2-P2A-A-MONITOR-SKELETON`（✅ 同日：drift 实现 + run 收尾汇总 + `/monitor` 读面），
> 剩余只有「基线对照 / 周报口径」；**本单本身仍 ⏸，不出 ✅**。

### CORE-V2-P2A-A-MONITOR-SKELETON · P2a 的接线骨架：drift 实现 + run 收尾汇总 + 只读监控面 [P2] ✅ 2026-11-30

> 档 5（v2 门禁）· 来源：ODR-076 D3 · 依赖：无（不依赖 P1d 的 champion 存在）

- **① 目标**：让 regime 与 drift 结论真正进入主流程并能从 run 读面查到；计算失败显式告警。不含「退化到什么程度该停」的基线对照口径。
- **② 上下文（实测）**：`pkg/strategy/monitor/monitor.go` 的 `StrategyMonitor` / `DriftDetector` **零生产调用**；`pkg/ai/drift` 包**已不存在**（`monitor.go:27/45/225` 注释引用的 `drift.Detector` 是幽灵引用）⇒ drift 侧零实现；regime 已在日循环（`engine.go:1289`）但结论不外露；`BacktestResponse` 是跨仓冻结契约。
- **③ 要求**：① `pkg/strategy/monitor/drift.go` 补唯一确定性实现（两窗对拍：均值位移按参考窗样本标准差归一，零方差参考退化为位移绝对值，波动放大按标准差比值；零随机）；② 日循环收集 regime 观测（含「检测失败回落默认值」标记），run 收尾汇总漂移与滚动指标，挂进 `BacktestState` 新字段并打结构化日志；③ 新只读面 `GET /api/backtest/:id/monitor`，三态 `ok` / `degraded` / `monitor_unavailable`，持久化 run 显式 `persisted_run_has_no_monitor_evidence`；④ 不改 `BacktestResponse` 字段、不新增数据库列。
- **④ 约束与非目标**：调用点只定在 run 收尾（周报 / 基线对照归 P2a-b）；**不预埋** Block Bootstrap 与 HMM 基线；`monitor_unavailable` 属未覆盖，不得计入通过。
- **⑤ 验收**（可机械执行）：① `go test ./pkg/backtest -run 'TestP2A_MonitorWired|TestP2A_MonitorFailureVisible' -count=1` 与 `go test ./cmd/analysis -run TestBacktestMonitorSurface -count=1` PASS；② 真 run 收尾后读面出现 `regime` 与 `drift` 两类结论字段、非空且带 `computed_at`；③ 失败腿：检测器报错 ⇒ 读面 `monitor_unavailable` + `drift_detector_error`（不静默、不返回旧值）；④ 破坏验证：摘掉 `SetMonitorReport` 调用 ⇒ `TestP2A_MonitorWired` 红；`monitorStatus` 直接返回 `ok` ⇒ 漂移降级用例红。
- **⑥ 边界**：监控装配与读面在 core；压力检验归 `tellurion-analytics`；周报调度归 `tellurion-orchestration`。
- **施工记录（2026-11-30）**：新增 `pkg/strategy/monitor/drift.go`（`TwoWindowDriftDetector`，零值可用）+ 9 条用例（含 1 条与 `StrategyMonitor.CheckStatus` 的合流用例，顺带覆盖此前零覆盖的 `Stop/Restart/SetWindowSize/String`）；新增 `pkg/backtest/state/monitor_report.go`（`RunMonitorReport` 三态 + 四段载荷）与 `state.go` 的 `SetMonitorReport`/`MonitorReport`（副本语义、冻结后拒写）；新增 `pkg/backtest/monitor_report.go`（`buildRunMonitorReport` 纯函数）与 `engine.go` 接线（日循环 `regimeObservations` → 收尾汇总 → 结构化日志 `monitor_status`）；新增 `cmd/analysis` 的 `newBacktestMonitorHandler`（三态 + 两种「没有」分开措辞）；`docs/openapi.yaml` 增 `/api/backtest/{id}/monitor`；`internal/repoguard` 两条白名单同步（`monitorDetector` 进 Engine 字段白名单；`pkg/strategy/monitor` 移出未接线包表 —— 它重新有了生产导入者，`internal/champion` 以 P1d-a 理由登记）。覆盖率：`drift.go` 100%、`pkg/strategy/monitor` 95.0%、`pkg/backtest` 82.5%、`pkg/backtest/state` 92.8%、新 handler 100%。**未覆盖**：真栈腿（一次真实 run 后读面出两类结论）+ 周报/基线对照口径 —— 前者因 `tellurion-next` 隔离栈被百次预跑占用，待预跑结束后补证；后者归 P2a-b。

## 二、跨仓指针（不在本仓，勿双写）

| 事项 | 去哪 |
|---|---|
| 六服务各自的就绪门、挂起项与重开条件 | `tellurion-data` / `tellurion-strategy` / `tellurion-risk` / `tellurion-analytics` / `tellurion-orchestration` / `tellurion-broker` 的 `docs/TASKS.md` |
| 契约形状与工具层 | `tellurion-contracts:docs/TASKS.md` / `tellurion-kit:docs/TASKS.md` |
| 文档、ADR 与 NT 侧车升级 | `tellurion-docs:docs/TASKS.md` |
| agent / ui 本仓任务 | 各自 `docs/TASKS.md` |

> 旧的「八、跨仓任务索引」逐条状态快照（多数已过期）随本轮重整移入归档，**状态以各仓台账为准**。

## 三、DDD 边界审查 13 条冲突台账（2026-11-11）

> 来源：`tellurion-docs:docs/design/ddd-boundary-review-2026-11-11.md` §4。**每条都有落点**：要么对应一个六字段任务，要么写明「不改的理由」或「判定不存在」。状态以本表为准；各仓任务细节看对应仓台账。

| # | 冲突（一句话） | 处置 | 落点 | 状态 |
|---|---|---|---|---|
| C1 | agent 三个因子工具打向 core 不存在的端点 | 改代码：显式「未提供」，不补端点 | 跨仓 ADR-041；`tellurion-agent:AGENT-FACTOR-TOOLS-UNAVAILABLE` | ✅ 2026-11-11 |
| C2 | data `db-schema` 的 SPEC-R-02 把因子域 owner 写成 data | 改文档（已改） | `tellurion-data:DATA-FACTOR-OWNER-DOC`（`docs/db-schema.md` §1.3/SPEC-R-02 + `docs/ARCHITECTURE.md` §2.1；收口记录在该仓 `docs/archive/tasks-archive-2026-11.md`） | ✅ 2026-11-11 |
| C3 | `factor_returns`/`ic_analysis` 孤儿表、产物组装静默跳过 | 裁决归 core + 改代码（说明缺失原因） | 跨仓 ADR-038；`CORE-FACTOR-DERIVED-GUARD`（见归档 §二十三） | ✅ 2026-11-11 |
| C4 | core 与 analytics 指标双实现、无权威条款 | 新建 ADR + 漂移检测 | 跨仓 ADR-039；`tellurion-analytics:ANALYTICS-METRIC-DRIFT` | ✅ 2026-11-11（真实 run artifact 腿 ⏸，见 Analytics 归档重开条件） |
| C5 | risk 自持 `Snapshot`，与 `contracts/risk` 双定义 | 改代码：别名引用 contracts | 跨仓 ADR-040；`tellurion-risk:RISK-CONTRACTS-SNAPSHOT-MIGRATION` | ✅ 2026-11-11（真栈 hash 对拍腿 ⏸，见 Risk 归档重开条件） |
| C6 | core `internal/analysisartifact` 生产分析产物 | 保留 + 记退出条件（本轮不改代码） | `CORE-ANALYSISARTIFACT-RETENTION` | ⏸ 挂起 |
| C7 | core ↔ agent 运行期「双向调用」的文档口径 | 改文档：core→agent 是 HTTP 反代，无领域语义 | `tellurion-docs:DOC-15`（`DOC-CORE-AGENT-PROXY-NOTE`，`docs/REPO-MAP.md` 依赖图脚注；收口记录在该仓 `docs/archive/tasks-archive-2026-11.md`） | ✅ 2026-11-11 |
| C8 | `GET /api/factors/:name` 死链（反代 data 已撤路由） | 改代码：显式退役 | `CORE-FACTOR-DEAD-PROXY`（见归档 §二十三）；UI 消费方登记为 `tellurion-ui:UI-FACTOR-CITATION-RETIRED` | ✅ 2026-11-11 |
| C9 | compose/agent 注释称 `/api/factor/*` 已注册 | 改注释（事实订正） | `CORE-COMPOSE-FACTOR-COMMENT`（见归档 §二十三）+ agent 同批 | ✅ 2026-11-11 |
| C10 | `analysis.benchmarks` 零写者（K7） | 不改（维持挂起，重开=出现写消费者） | `tellurion-analytics` K7 条目 | ⏸ 已挂起 |
| C11 | contracts 版本列 v0.9.0 与 `go.mod` 实测 v0.10.0 不一致 | 改文档（已改） | `tellurion-docs:DOC-16`（`DOC-REPO-MAP-VERSION-CORRECTION`，`docs/REPO-MAP.md` 版本列与推进顺序；收口记录在该仓 `docs/archive/tasks-archive-2026-11.md`） | ✅ 2026-11-11 |
| C12 | `market.index_daily` 由 core 建表（跨 schema 例外） | 不改（第三轮裁决 ⑰ + guard test 已固化） | `CORE-MARKET-INDEX-DAILY-EXCEPTION` | 不改（已裁） |
| C13 | `public.factor_cache` 无写者、表未收尾 | 裁决 + 按需求值实现；表删除另立单 | 跨仓 ADR-037 §6；`CORE-FACTOR-CACHE-WRITER` ✅ 2026-11-12（见归档 §十三）；`CORE-FACTOR-CACHE-RETIRE` ✅ 2026-11-12（删表，见归档 §十五） | ✅ 2026-11-12（实现 + 删表） |

**判定「不存在」的条目**：无。13 条全部有代码或文档证据，无一条因前提不成立而关单。

**清单外的顺手发现**：只登记、不实现；本轮未新增此类条目（如后续发现，追加到本表末尾并标注「清单外」）。

## 四、跨仓批次（X-，本仓为协调伞）

> 这些是**跨多仓的协调批次**，不是 core 单仓施工。本仓台账是总序伞（docs 仓 AGENTS §4 禁止施工单进 docs），故登记在此；**每仓的实际改动落该仓自己的 commit**，按单号串行。批次内各仓的子项在各仓台账以指针引用本批，不双写正文。

### X-PROBE-CANONICAL-HEALTHZ · 探针名统一为 `/healthz`（core + agent）[P2] ✅ 2026-11-30（core 腿 2026-11-13／agent 腿 2026-11-13／compose ai-service 探针 2026-11-30）

> 档 3（实现）· 来源：02-implementation P2-1 · 顺序 3-7 · 依赖：无；agent 腿见 `tellurion-agent:docs/TASKS.md` → `AGENT-PROBE-HEALTHZ`

- **① 目标**：12 仓探针名只有一个规范：`/healthz`；`/health` 在兼容期内保留为 deprecated 别名。
- **② 上下文**：data 已按已收口的 `X-PROBE-NAMING` 统一为 `/healthz` 并删除 `/health`（`tellurion-data/internal/httpapi/server.go:121-126`）；core 仍只有 `GET /health`（`cmd/analysis/main.go:309`），agent 仍只有 `GET /health`（`tellurion-agent/cmd/ai/main.go:128`，免鉴权白名单写死 `/health` 于 `cmd/ai/lifecycle.go:143`）；`docker-compose.yml` 按各自实际路径分别配置（core `:274` `/health`、data `:160` `/healthz`），所以今天不坏，只是跨仓不统一。
- **③ 要求**：① core 增加 `GET /healthz`，`/health` 保留 deprecated 别名一个发布周期；② 同步 core 的 rate-limit 豁免测试（`cmd/analysis/rate_limit_exempt_test.go:45`）、compose healthcheck、e2e 探针断言、`SERVICE.md`；③ 下一周期删除别名（删除单另立）。
- **④ 约束与非目标**：不一次性删除 `/health`（避免滚动升级断探针）；不改 `/readyz` 语义；其余 10 仓只核验不改。
- **⑤ 验收**：core `/healthz` 200 且内容与 `/health` 同构；compose 健康检查全绿；e2e 探针断言改用 `/healthz`；`grep` 活跃文档无"core 只有 /health"表述。
- **⑥ 边界**：core + agent 施工；data 已符合。

> **施工记录（2026-11-13，E1，core 腿）**：`cmd/analysis/main.go` 新增
> `GET /healthz`（规范名）；`/health` 与 `/api/health` 保留为 deprecated 别名，
> 同一 handler、响应体同构，附 `Deprecation: true` + `Warning: 299` 头。
> 同步改动：`pkg/bootstrap/server.go` 限流豁免名单加 `/healthz`（硬编码断言同步
> 更新，并新增行为腿）、`cmd/analysis/Dockerfile` 与 `docker-compose.yml`
> （analysis-service）HEALTHCHECK 改 `/healthz`、`e2e/tests/integration_test.go`
> 四处探针断言改 `/healthz`、`SERVICE.md` / `docs/runbook.md` /
> `docs/STACK-TEST-PREREQ.md` / `docs/openapi.yaml`（新增 `/healthz`，
> `/health` 与 `/api/health` 标 `deprecated: true`）同提交更新。
> 结果：`go test ./cmd/analysis ./pkg/bootstrap ./e2e/guard -count=1` 全 PASS。
> 破坏验证：注释掉 `router.GET("/healthz", …)` ⇒ `TestHealthzIsCanonicalProbe`
> FAIL（404）；还原后复跑 PASS。
> **对侧仓待办（未跨仓改动）**：agent 需新增 `GET /healthz` 并把
> `cmd/ai/lifecycle.go` 免鉴权白名单改为 `/healthz`（`/health` 留别名）；
> agent 落地后 core `docker-compose.yml` 的 ai-service 健康检查（`:355`）才可切
> `/healthz` —— 现在切会把未升级的 agent 判 unhealthy，故本腿保持 `/health`。

> **compose 腿施工记录（2026-11-30，`cd02b6c`）**：`docker-compose.yml` 的
> ai-service healthcheck 由 `/health` 改为 `/healthz`。前置已具备：agent 于
> 2026-11-13 落了规范名与兼容别名（`cmd/ai/main.go:182-183`），并把免鉴权白名单
> 改为 `/healthz`（`cmd/ai/lifecycle.go:143`）。新增判据
> `internal/repoguard/probe_canonical_test.go`：解析 compose，**7 条 HTTP 探针**
> 必须全部打 `/healthz`（strategy 用 `nc -z` TCP 探针，不在判据内），并断言探针
> 条数恰为 7，防抓漏后假绿。破坏验证：把 ai-service 探针改回 `/health` ⇒ FAIL
> 并点名 `ai-service … /health`；还原 ⇒ PASS。
> **部署现状（如实）**：隔离栈里正在跑的 ai-service 仍是 2026-11-12 的旧镜像
> （容器内 `/healthz` 实测 404，`/health` 200），本次**未现场 recreate**（共享栈，
> 避免打断其它会话）；已用 agent HEAD 重建并同网络冒烟（`/healthz`、`/readyz`
> 均 200）后重打 `tellurion-ai-service:latest`，下次 `docker compose up -d`
> 重建 ai-service 即生效。

### X-COVERAGE-FLOOR · 12 仓覆盖率门统一抬到实测低 5 点 [P2] ✅ 2026-11-30（11 个有测试的仓逐仓落地，见施工记录表）

> 档 4（测试）· 来源：03-testing P2-2 · 顺序 4-3 · 依赖：各仓先测后设，互不阻塞

- **① 目标**：每个有测试的仓都有能拦住回退的覆盖率门；无门的仓补门。
- **② 上下文**：core 总量门 52% vs 实测 72.5%；contracts/kit 自述"75% 门槛无承接者"；7 个服务仓未见覆盖率门；UI `package.json` 无 `test:coverage`。
- **③ 要求**：逐仓落腿——core `CORE-COVERAGE-FLOOR`；contracts `CT-COVERAGE-FLOOR`；kit `KIT-COVERAGE-FLOOR`；服务仓随各自 `*-CI-GATES`；ui `UI-CI-COVERAGE`。统一口径：门槛 = 本仓最新实测 - 5 点，先测后设，不猜数。
- **④ 约束与非目标**：不靠删测试/空壳测试抬覆盖；不设跨仓统一百分比（各仓基线不同）；不阻塞于 core。
- **⑤ 验收**：12 仓中每个有测试的仓都有门；每仓至少一次"删测试 ⇒ 红 / 还原 ⇒ 绿"的破坏验证记录。
- **⑥ 边界**：各仓自己的 CI；伞只做口径与对账。

> **core 腿施工记录（2026-11-13，E1 实跑，commit `2f2b790`）**：
> 隔离 PG16（容器 `:55433`，迁移后 `-p 1` 全量）实测 total **72.6%** / `pkg/backtest`
> **82.4%**，按「实测 − 5 点」把 `.github/workflows/ci.yml` 与 `Makefile` 同步改为
> `-total-min=67`、`-pkg-min=tellurion/pkg/backtest=77`；新增
> `internal/repoguard/coverage_floor_test.go` 冻结这组数字并断言 CI/Makefile/AGENTS.md
> 三处逐字一致。门禁有效性证据：把 `pkg/storage`+`cmd/analysis`+`pkg/marketdata`
> 的已覆盖语句清零（total 59.4%）⇒ 旧阈值 52/65 PASS（不执法）、新阈值 67/77
> FAIL「差 7.6 个百分点」。**⑤ 的「删一个测试文件即红」在 core 不成立**（单文件
> 占比远小于 5 点余量，移走 `pkg/backtest/qt04_duplicate_signal_scan_test.go` 后
> 仍 82.4%），已改用「成片回退」验证并如实登记。
> **对侧仓要求（回报给各仓）**：contracts `CT-COVERAGE-FLOOR`、kit
> `KIT-COVERAGE-FLOOR`、ui `UI-CI-COVERAGE` 及各服务仓 `*-CI-GATES` 按同一口径
> （本仓最新实测 − 5 点，先测后设）各自落腿；core 侧**不代改**。

> **逐仓核销（2026-11-30，口径 = 本仓最新实测 − 5 点，先测后设）**：
>
> | 仓 | 实测 total | 门 | 执行者 |
> |---|---|---|---|
> | core | 72.6%（`pkg/backtest` 82.4%） | 67（pkg 77） | `tools/coveragegate` + `internal/repoguard/coverage_floor_test.go` |
> | contracts | 79.3% | 74% | CI Coverage gate |
> | kit | 86.4% | 81% | CI Coverage gate |
> | agent | 65.6% | 60% | CI Coverage gate |
> | analytics | 77.1% | 72% | CI Coverage gate |
> | broker | 78.0% | 73% | CI Coverage gate |
> | data | 58.9% | 54% | CI Coverage gate |
> | risk | 74.6% | 69% | CI Coverage gate |
> | strategy | 77.6% | 72% | CI Coverage gate |
> | orchestration | 56.4% | 51% | CI Coverage gate |
> | ui | lines 66.50 / stmts 65.65 / branch 51.60 / funcs 61.35 | 各 −2 点 | `vitest` coverage thresholds |
> | docs | 无 Go/TS 测试（CI 只有归档索引检查） | 不设门 | — |
>
> **为何可以关**：12 仓里 11 个有测试的仓都有可执行的门，且每仓都按同一口径
> 落过「删测试 / 成片回退 ⇒ 红，还原 ⇒ 绿」的破坏验证记录（core 因单文件占比
> 小于 5 点余量，改用成片回退验证，见上）；唯一没门的 docs 是纯文档仓，没有
> 测试可跑。伞条只做口径与对账，各仓腿已在各自仓内收口，故本条 ✅。

### X-CI-BASELINE-PIN · CI 工具链版本与执行次数收敛 [P3] 🔶（core 腿已落，其余仓待各自施工）

> 档 4（测试）· 来源：03-testing P3-1 · 顺序 4-6 · 依赖：无

- **① 目标**：10 个 Go 仓的 staticcheck 版本一致、agent 有 gofmt 门、避免同一套件跑两遍。
- **② 上下文**：data/risk/strategy 固定 `staticcheck@v0.8.2`，core/agent 等用 `@latest`；agent CI 无 `gofmt -l` 门（本地可能带格式漂移）；部分仓先全量 `go test` 再 `-race` 全量，重复执行。
- **③ 要求**：① 选定一个已在 CI 验证过的 staticcheck 版本并写入 10 仓 CI（施工时先确认当前可用版本，不凭空指定）；② agent 加 `gofmt -l` 门（非空即红）；③ 把"全量 + 全量 -race"改为"`-short` 全量 + `-race` 关键包/全量二选一"，并写明理由。
- **④ 约束与非目标**：不引入新工具；不改业务代码；不在本条改 Windows runner（另见 `X-CI-WINDOWS`）。
- **⑤ 验收**：10 仓 CI 的 staticcheck 版本一致；agent 故意留一处未格式化 ⇒ 红；CI 总时长不高于现状（贴前后对比）。
- **⑥ 边界**：各仓 CI；伞只做口径与对账。

> **core 腿施工记录（2026-11-13，E1 实跑）**：
> - **③① 的前提在 core 已被现状证伪**：② 写「core/agent 等用 `staticcheck@latest`」，
>   但 core 的 CI **根本没有 staticcheck 步**（`grep -rn staticcheck .github/ Makefile`
>   零命中；历史条目 X-CI-RACE-STATICCHECK 也只给 6 个服务仓 + agent + contracts 补，
>   明文「core/kit 的 CI 未被改动」）。实测 `go run staticcheck@v0.8.2 ./...` 在 core
>   报出**成片** U1000/S1009/SA4006/SA1019/ST1005（示例：`pkg/strategy/registry.go`
>   5 条、`pkg/strategy/examples/value_momentum.go` 6 条、`pkg/trading/order_store.go`、
>   `pkg/sync/worker.go` 的 kit 弃用符 …）。按 ④「不改业务代码」，**本单不新装
>   这道门** —— 装了就是当场红，修它要动业务代码，超出本条范围。core 若要接这条
>   staticcheck 腿，需另开一单：先清 finding（或引 baseline 机制）再接门。
> - **core 能落的部分 = 工具版本钉死**：`.github/workflows/ci.yml` 的 Govulncheck
>   由 `govulncheck@latest` 改为 `@v1.9.0`（施工时 `go list -m -versions
>   golang.org/x/vuln` 确认的当前最高可用版；本仓实测 `./...` EXIT=0、0 个可达漏洞）。
> - **③③ 在 core 无需改动**：core 一直是「一次全量 `go test ./... -count=1 -race`」，
>   不存在「先全量再 -race 全量」的重复执行（`Test` 步只有一条 `go test ./...`）。
>   护栏把这一形态钉住，防止将来被改成两遍。
> - **新增护栏** `internal/repoguard/ci_tool_pin_test.go:TestCIToolVersionsArePinned`：
>   run 里不得出现任何 `@latest`；`govulncheck@vX.Y.Z` 必须存在；`go-version`
>   不得是 `stable`/`latest`/`1.26.x`；`go test ./...` 必须恰好出现 1 次且带 `-race`。
> - 破坏验证：把 `@v1.9.0` 改回 `@latest` ⇒ 护栏 FAIL 并点名 `govulncheck@latest`；
>   逐字节还原（`SHA256=994AE72D…3DE87` 一致）⇒ `go test ./internal/repoguard` 全 PASS。
> - **对侧仓要求（回报给各仓）**：agent 仓需 ①加 `gofmt -l` 非空即红门（③②）；
>   ② 若 agent 的 CI 沿用 `staticcheck@latest`，统一钉到已在 data/risk/strategy/
>   contracts CI 上验证过的 `v0.8.2`；orchestration/broker 现为 `@latest`（见归档
>   X-CI-RACE-STATICCHECK 对账表），同批收敛。core 侧**不代改**。

> `X-CI-WINDOWS` 已按主任裁决 **不引入 Windows runner、改交叉编译门** 落地（2026-11-13），原文与施工记录见 [归档 §二十七](archive/tasks-archive-2026-11.md)。

## 五、W5 起栈追加验收（2026-11-12）

> 目的：验证 `CORE-MIGRATION-REPLAY-GUARD` 的迁移账本在**新镜像 + 空库**上的真实行为（首启记账完整、二次启动零重放），**不复用部署库数据**。

- **隔离方式**：独立网络 `w5net` + 独立卷 `w5-pgdata` + 独立容器 `w5-pg`（`postgres:16-alpine`，库名 `tellurion`）；analysis-service 以 `w5-analysis-1` 单跑。全程不指向宿主机 5432 上的部署库，验收后容器/卷/网络全部删除。
- **镜像**：`tellurion-core:w5-20261112`（`sha256:c745594c1c70...`，由 `Dockerfile.service` 本地构建）。
- **启动前提**（缺一即 fatal，实测踩过）：`BROKER_URL` + `BROKER_CHANNEL=mock` + `BROKER_ALLOW_MOCK=true` + `BROKER_SERVICE_TOKEN`（装配期 GET 对端 `/version` 对拍）、`AUTH_INSECURE=true` + `AUTH_INSECURE_EXPOSURE=loopback-published`、**`RISK_SERVICE_RESOLVE_ENABLED=false`**（否则尝试 POST `http://localhost:8089/api/risk/resolve` 后退出）。
- **首启（空库）**：
  - `select count(*), min(version), max(version), max(applied_at) from core_schema_migrations` → `85|1|85|2026-11-12 15:24:00.889372+00`；与代码侧 `allMigrationStatements()` 条数 **85** 一致（版本 1..85 连续、无空洞、无重复）。
  - 账本指纹摘要 `md5(string_agg(version||':'||checksum, ',' order by version))` = `81dde09be08d9935678748fb789bb0a6`（用于二启对拍）。
  - `/health` → `{"service":"analysis-service","status":"healthy",...}`；日志 `fatal` 命中 0。
- **二启（`docker restart w5-analysis-1`，同卷同库）**：
  - 账本仍 `85|1|85`、`max(applied_at)` 不变、指纹摘要仍 `81dde09b…`；
  - 日志 `Applying migration` 命中 **0** 次、`Analysis Service starting` 2 次、`fatal` 0 次 ⇒ **零重放**；且不是靠整段跳过迁移换来的（账本读取与指纹校验照常执行）。
- **结论**：新镜像首启的账本行数 = 代码实际迁移数，二次启动幂等不重放，`CORE-MIGRATION-REPLAY-GUARD` 在真实镜像形态下成立。同一组证据写入 `tellurion-docs:docs/archive/odr/odr-072-audit-wave5-security-reliability-deps.md` 的「追加验收（2026-11-12）」节。

## 六、v2.0 V-06 / V-08 与依赖 pin 升级（2026-12-01）

### CORE-V2-KIT-V060-CAPABILITY · kit `v0.6.0` pin + 服务令牌 capability 重签口径（I-V02.P1 core 腿）✅ 2026-12-01

> 档 5（v2 门禁）· 来源：kit `v0.6.0`（annotated tag `2dcce78` → `512b431`）· 依赖：无

- **① 目标**：显式升 pin 到 `v0.6.0`，并消化「`ParseServiceToken` 拒收无 `capabilities` 的老服务令牌」这一升级后果。
- **② 上下文（实测）**：默认代理 `go list -m -versions` 只到 `v0.5.0`（CDN 缓存滞后），按显式版本号升；本仓唯一签发入口 `tools/issue_service_token.go` 已在 `9d99d6f` 改为 `IssueServiceTokenWithCapabilities` 并强制 `-capabilities`，但 `deploy/README.md` / `docs/runbook.md` / `docs/SPEC.md` / `docs/STACK-TEST-PREREQ.md` 四处的签发命令仍是旧形状（现在会退出码 2）。
- **③ 要求**：① `go.mod` 的 kit pin 改 `v0.6.0`（`go.sum` 旧伪版本清理）；② 补 `TestLegacyServiceTokenIsRejectedByParseServiceToken`：老令牌必 `ErrMissingCapabilities`、重签（带能力）后必通过；③ 四处文档改新命令，写清「哪些调用会恢复」与两种失败形态（对端 `ParseServiceToken` 401 / core 能力闸 403）。
- **④ 约束与非目标**：不改 core 入站策略（`Parse` 宽松 + 能力闸 fail-closed 是既有裁决）；不替其他仓定义能力口径。
- **⑤ 验收**：`go test ./pkg/auth -run TestLegacyServiceToken -count=1` PASS；`go build ./...` 绿。
- **⑥ 边界**：签发实现归 kit；本仓只做消费、文档与回归钉。

### CORE-V2-V06-OU-CONSUMPTION · regime 接 OU 均值回归过滤并把「不可用」显式化（I-V06.P3/P5）✅ 2026-12-01

> 档 5（v2 门禁）· 来源：v2 实现设计 V-06 P3/P5 · 依赖：`CORE-V2-KIT-V060-CAPABILITY`（kit `statistics/process`）

- **① 目标**：`pkg/risk/regime.go` 用 kit 的 OU 估计做均值回归过滤；估计不可用时显式标不可用，不塞默认参数、不沿用旧值。
- **② 上下文（实测）**：`Engine.detectRegime` 传的是多标的**拼接**序列（`engine.go` 按 symbol 字典序拼），拼接处是几百倍价格跳变；把那条序列当一条 OU 路径估，速度由边界主导 ⇒ 改为按 symbol 分组逐标的估、取横截面中位数。kit `process.FitOU` 最小样本 31 点（30 对观测）。
- **③ 要求**：① 新增 `MeanReversionEstimate`（status/reasons/window/symbols/θ/半衰期/是否过滤）与 `AssessRegime`；`DetectRegime` 契约不变、内部走评估；② 过滤只降不升：半衰期 ≤ 慢均线周期一半 ⇒ bear/bull 降 sideways；阈值由既有配置派生，不新增旋钮；③ 不可用 = 显式 `unavailable` + 原因列表 + 参数保持零值；④ 估计器只用 kit，不自写。
- **④ 约束与非目标**：不改 `cdom.MarketRegime`（冻结契约，无法表达「不可用」）；不改 `detectTrend` 的既有判定（见 `CORE-REGIME-TREND-SLOPE-SIGN`）。
- **⑤ 验收**：`go test ./pkg/risk -run 'TestProcessConsumption|TestEstimateUnavailable' -count=1` PASS（含「不可用不沿用上一次估计」腿）；`go test ./pkg/risk -count=1` 全绿（规模不变性用例未破）。
- **⑥ 边界**：估计器实现归 kit；本仓只消费与映射。

### CORE-V2-V06-PROCESS-PROVENANCE · 过程估计器进 run provenance 与监控读面（I-V06.P4）✅ 2026-12-01

> 档 5（v2 门禁）· 来源：v2 实现设计 V-06 P4 · 依赖：`CORE-V2-V06-OU-CONSUMPTION`

- **① 目标**：估计器版本 / 窗口 / 参数进 provenance，跨版本结果不可直接比较；缺版本拒绝晋级。
- **② 上下文（实测）**：`pkg/backtest/provenance.go` 已有 `NormalizationProvenance` / `ClipProvenance` 同构范式；`RunMonitorReport` 已有三态与 `Unavailable` 清单可挂载。
- **③ 要求**：① `ProcessEstimateProvenance`（构造器 + Empty + Validate + Fingerprint）：estimator/version 必填、window/dt 为正、ok 时参数为正有限、unavailable 时参数必须为零；kit 版本取 build info（取不到记 `unknown`）；② 日循环把估计快照写进 `RegimeObservation.MeanReversion`，run 收尾汇总进 `RunMonitorReport.Process`（可用/不可用天数、过滤天数、参数中位数、指纹）；③ provenance 非法 ⇒ run 级 `unavailable`。
- **④ 约束与非目标**：估计不可用如实记录但不改写监控总状态（总状态是漂移/指标判定）；不新增数据库列、不改 `BacktestResponse`。
- **⑤ 验收**：`go test ./pkg/backtest -run 'TestProcessProvenance|TestProcessEstimateSummary|TestProcessStatusConstantsMatchRisk' -count=1` PASS。
- **⑥ 边界**：provenance 形状在本仓；估计器语义归 kit。

### CORE-V2-CONTRACTS-V013-READSIDE · contracts `v0.13.0` 读侧三项 ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：contracts `v0.13.0`（annotated tag `79f67ae` → `db46160`）· 依赖：无（core 是读侧，先升）

- **① 目标**：升 pin 并消化读侧的三个形状变化。
- **② 上下文（实测）**：`parameter_bounds` 族此前不在 core 的解析分支里（落到 `default` 即「未知类型」拒收）；`pkg/risk/blacklist.go` 自带一份 hash 实现（与 contracts 逐字节同口径的复制品）；`cmd/analysis/handlers_walkforward.go` 用平行 DTO 补 snake_case（契约已补 tag）。
- **③ 要求**：① `PolicyFromSnapshot` 解析 `parameter_bounds`（薄转发 `contractsrisk.ParseParameterBounds`，含严格解码与 `Validate`），`Policy.ParameterBounds` + `MissingCircuitThresholds()` 暴露「未登记」；写 0 一律拒、不补默认值；② 名单内容 hash 改薄转发 `contractsrisk.BlacklistList.Hash()`，删掉本仓那份实现与 `writeBlacklistField`；状态常量与域标签改为转自 contracts；③ `cmd/analysis` 直接用 `domain.WalkForwardParams`，删除 `walkForwardParamsPayload`；`test_window_lock` 的显式拒绝保持 fail-closed（不兼容旧档）。
- **④ 约束与非目标**：不复制契约实现、不补默认常数；不改 `test_window_lock` 的拒绝语义。
- **⑤ 验收**：`go test ./pkg/risk -run 'TestPolicyFromSnapshot|TestBlacklist' -count=1` PASS（含 null=未登记、写 0 拒收、未知键拒收）；`go test ./cmd/analysis -run TestWalkForward -count=1` PASS。
- **⑥ 边界**：形状与编码归 contracts；本仓只做消费。

### CORE-V2-V08-HMM-CONSUMPTION · HMM regime 后端消费（I-V08.P3/P4）⏸

> 档 5（v2 门禁）· 来源：v2 实现设计 V-08 P3/P4 · 依赖：kit HMM 估计器

- **① 目标**：`pkg/backtest/walkforward` / `policy.go` 消费 HMM 后验与状态转移。
- **② 上下文（实测）**：kit `v0.6.0` 只交付 `statistics/process`（OU/GBM/诊断），**没有** HMM 估计器；core 侧无消费接口可接。
- **③ 要求**：待 kit 交付 HMM 后按 P3（后验消费点）与 P4（`policy.go:106` 状态转移）落地；先出「不可用」口径（同 V-06.P5），不得用默认后验。
- **④ 约束与非目标**：不自写 HMM、不用 mock 后验充数。
- **⑤ 验收**（重开后填）：`go test ./pkg/... -run TestHMM` 类判据需随 kit 的判据名对齐。
- **⑥ 边界**：估计器归 kit。
- **重开条件**：kit 发布含 HMM 估计器的版本（`go get ...@vX.Y.Z` 可解析且 `statistics/process` 或新包导出 HMM 拟合）后重开。

### CORE-V2-V06-GBM-BASELINE · GBM 基准消费点（I-V06.P3 的另一半）⏸

> 档 5（v2 门禁）· 来源：v2 实现设计 V-06 P3 的 `factor_derive.go` 半 · 依赖：设计澄清

- **① 目标**：`pkg/backtest/factor_derive.go` 按设计「接 GBM 基准」。
- **② 上下文（实测）**：`factor_derive.go` 现有因子派生走「截面稳健 z-score → top-N」，没有任何位置需要几何布朗运动基准；设计只写了「接 GBM 基准」，未定义它在这里判定什么（漂移基准？波动基准？用于哪一步比较？）。kit 侧 GBM 估计（`FitGBM`）已可用。
- **③ 要求**：先由设计澄清「GBM 基准在因子派生里判什么」，再实现；不得为了消掉条目录入一个没有消费者的基准。
- **④ 约束与非目标**：不为凑任务发明需求。
- **重开条件**：实现设计 V-06 P3 或 ADR 明确 GBM 基准在 `factor_derive` 的比较对象与用途。

### CORE-REGIME-TREND-SLOPE-SIGN · `detectTrend` 近期斜率取反导致 bull/bear 不可达（DD-10）✅ 2026-12-01

> 档 5（v2 门禁）· 来源：`CORE-V2-V06-OU-CONSUMPTION` 施工中的发现 · 依赖：无（主任决定「现在就修」，理由：尚无生产数据与已校准的历史 regime 分布，重校准成本最低）

- **① 目标**：修正趋势判定的斜率符号，使 bull/bear 可达。
- **② 上下文（实测）**：`pkg/risk/regime.go` 的 `detectTrend` 用 `recentPrices[i] = ohlcv[len-1-i].Close` **反序**填斜率输入，导致上行行情斜率恒负、下行恒正；而 bull 分支要求 `ratio > 1+tol && slope > 0`、bear 分支要求 `ratio < 1-tol && slope < 0`，方向条件与自己用的斜率相反 ⇒ 单边行情永远落 `sideways`。迁移历史仅 `3e765ed`，无注释/ADR 表明反序有意。
- **③ 要求**：取窗改时间正序；2% 容差与分支方向条件一律不动；补「单边上涨必 bull / 单边下跌必 bear / 横盘必 sideways」判据，并钉住斜率本身的符号（防「翻 ratio 符号」式假修）。
- **④ 约束与非目标**：不校准阈值（2% 容差、20 日斜率窗、20/200 均线）—— 阈值校准另立单；不为让用例绿而放宽断言或改判据。
- **⑤ 验收**：`go test ./pkg/risk -run 'TestTrendDirectionIsReachable|TestDetectRegimeReportsTrendDirection|TestTrendSlopeUsesChronologicalOrder' -count=1` PASS（修前三条全红、实测 `expected "bull", actual "sideways"`）；破坏验证在隔离 worktree 把取窗改回反序 ⇒ 主判据 bull/bear 两腿必红，移出后复绿；`./pkg/... ./cmd/... ./internal/...` 全绿。
- **⑥ 边界**：`pkg/risk`。下游影响面（仓位规模 / 回测结论 / 监控面 / 归因切片 / 下游键值域）见 `tellurion-docs:docs/design/v2-0-design-defect-register.md` 的 DD-10 节。
- **重校准提示**：`Trend` 从常量变为三值，历史报告与修复后报告不可直接对比；按 regime 分组的下游需按新分布复核。

### CORE-REGIME-TREND-BRANCH-SAFETY · DD-10 后新可达分支的安全判据 ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：DD-10 修复后的下游核查 · 依赖：`CORE-REGIME-TREND-SLOPE-SIGN`

- **① 目标**：证明 `bull`/`bear` 分支首次可达后**不会做错事**（不是「看起来合理」）。
- **② 上下文（实测）**：此前 Trend 恒为 `sideways`，所有乘数/止损/权重分支只在单一取值下跑过。
- **③ 要求**：逐 trend×volatility 断言不变量：权重 ∈ [Min,Max] 且有限、多头止损 < 现价、止盈 > 现价、数量非负；单笔与批量两路径各一遍；并把两处 `t.Logf` 软断言改成真判据。
- **④ 约束**：不改判据去迎合实现；夹具与预期不符时修夹具（Test 22 的 0.5/日步长在 2% 容差下够不到 bull）。
- **⑤ 验收**：`go test ./pkg/risk -count=1` 绿；`TestReachableTrendBranchesProduceValidSizing` / `TestTrendMultiplierIsLiveWhereObservable` PASS。
- **⑥ 边界**：`pkg/risk`。

### CORE-RISK-REGIME-REQUIRED · 缺 regime 改为 fail-closed ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：DD-10 下游核查 · 依赖：无

- **① 目标**：`regime` 缺失时不许静默补默认档、也不许崩溃。
- **② 上下文（实测）**：单笔路径把 nil regime 静默补成 `{sideways, medium}`；批量路径无守卫，nil 直接解引用崩溃（`POST /api/risk/calculate_position` 省略 regime 即可触发）；HTTP 侧原本会变成 500。
- **③ 要求**：两条路径统一 `InvalidInput` 拒绝；请求体 `regime` 加 required 绑定（缺字段 400）；补三条判据。
- **④ 约束**：不为兼容旧客户端保留「缺 regime 按 sideways」的行为。
- **⑤ 验收**：`go test ./pkg/risk ./cmd/analysis -count=1` 绿。
- **⑥ 边界**：`pkg/risk`、`cmd/analysis/handlers_risk.go`。

### CORE-RISK-TREND-MULTIPLIER-CAP-ORDER · 趋势乘数与单票上限的先后口径 ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：DD-10 下游核查 · 裁决：bear 减仓不得被上限抵消 / bull 被截断必须记 `cap_binding`

- **① 目标**：让 bull 1.1 / bear 0.7 在默认参数下按风险语义务必生效（bear 可观测、bull 可记账），杜绝装饰性参数。
- **② 上下文（实测，修前）**：`calculateBaseWeightFromRegime` 先把波动×趋势系数乘完，再按 `MaxPositionWeight`（0.10）截断。medium（0.15）/low（0.18）两档乘完都撞上限 ⇒ bull 与 bear 的基**完全相等**，只有 high（0.075×系数）在上限之下乘数才可观测。
- **③ 做法（裁决 ①）**：乘数分两段施加 —— **bull 在上限之前**（截断时 `capBinding=true`），**bear 在上限之后**（`weight = min(base, cap) × 0.7`）。改后基数对照：
  - medium：bull `0.165 → 0.10`（`cap_binding`）/ bear `0.07` / sideways `0.10`
  - low：bull `0.198 → 0.10`（`cap_binding`）/ bear `0.07` / sideways `0.10`
  - high：bull `0.0825` / bear `0.0525` / sideways `0.075`（三值两两可分，无截断）
  即 **bear 在任何波动档都可观测**（低于 sideways），「两档恒等于上限」的前提不再成立，不需要按风险预算重算基数、也不需要删除乘数。
- **④ `cap_binding` 口径与可见性（裁决 ②）**：语义是「基数被单票上限截断」（最终权重未必等于上限 —— 信号强度在上限之后还会缩一次）；bear 减仓后权重必然离开上限，故 bear 不标 `cap_binding`（避免「被吃掉」与「减仓生效」混淆）。出口两条：`domain.PositionSize.cap_binding`（单笔/批量结果可见）+ `RunMonitorReport.sizing{orders,cap_binding,bear_reduced}`（run 级报告 + 收尾日志 `monitor_sizing_*`）。计数挂 `runContext`（run 私有，不落 Engine，避免并发 run 串扰）。
- **⑤ 验收**：`go test ./pkg/risk ./pkg/backtest ./cmd/analysis -count=1` 绿；`TestReachableTrendBranchesProduceValidSizing`（逐 trend×volatility 的 `cap_binding` 格子归属：bull/sideways 在 low/medium 为真、bear 恒假）+ `TestTrendMultiplierIsLiveWhereObservable`（bear 必须低于 sideways 且 `cap_binding=false`）+ `TestP2A_MonitorWired`（真 run 的 `Sizing.orders/cap_binding > 0`；破坏验证：把 `monitorReport.Sizing = rc.sizing` 换成零值 ⇒ 该用例红）。
- **⑥ 边界**：`pkg/risk`、`pkg/domain/types.go`、`pkg/backtest`（sizing 记账与监控面）。
- **附（已办）**：`pkg/risk/volatility.go` 的死代码 `weight > maxPositionWeight*2` 截断已直接删除（恒被后面的 `> maxPositionWeight` 覆盖，行为不变）。

### CORE-RISK-STOPLOSS-REGIME-SOURCE-SPLIT · 止损的 regime 来源统一为市场 regime ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：DD-10 下游核查 · 裁决：唯一来源 = 市场 regime，缺失 fail-closed

- **① 目标**：新开仓与持仓复核用**同一个** regime 来源定止损宽度。
- **② 上下文（实测，修前）**：新开仓用市场 regime 的 ATR 倍数；持仓复核 `CheckStopLoss` 却用 `inferTrend`/`inferVolatility` 按**持仓浮盈亏与 ATR 占比**自造 regime —— 亏 → 判 bear → 放宽止损 → 亏更多，是自我强化回路；且有第二份重复实现 `CheckStopLossWithRegime` 与导出函数 `InferRegimeFromMarket`（engine 的 `checkStopLossesWithATR` 也走它）。
- **③ 做法**：`StopLossChecker.CheckStopLoss` / `RiskManager.CheckStopLoss` / `domain.RiskManager` / `RiskEngine`（含编译期守卫）/ engine 的 `checkStopLosses`、`checkStopLossesWithATR`、`processStopLosses` 全部改为透传 `regime *cdom.MarketRegime`；`nil` ⇒ `InvalidInput("market regime is required for stop loss width (no P&L-derived fallback)")`。HTTP `POST /api/risk/check_stoploss` 的 `regime` 加 required 绑定（缺字段 400，不被映射成 500）。`InferRegimeFromMarket`、`inferTrend`、`inferVolatility`、`CheckStopLossWithRegime` **全部删除**（死代码不留注释）。
- **④ 同标准复核（「按盈亏调风控参数」）**：`CheckStopLoss` 内已无任何由持仓盈亏派生 regime/倍数/阈值的写法。残留两处**数据缺失兜底**不属于此类：ATR 缺失时用 `AvgCost × 2%`（持仓复核）与 `currentPrice × 2%`（`RiskManager` 粗估），均为价格/成本口径的常量近似并打 Warn —— 与浮盈亏方向无关，也未参与 regime 判定。
- **⑤ 验收判据**：`TestBoundary_StopLossChecker_CheckStopLoss_RequiresRegime`（nil regime 必拒）；`TestBoundary_StopLossChecker_CheckStopLoss_UsesMarketRegime`（同一持仓/价格/ATR，仅换市场 regime ⇒ 止损价随倍数变化，证明唯一来源）；`TestRiskManager_CheckStopLossWithATR_UsesCallerATR`（真实 ATR 与「现价 × 2%」粗估给出不同结论，证明 ATR 通道没被丢掉）；`TestStopLossUsesCallerATR`（源码守卫：engine 主路径必须调 `CheckStopLossWithATR`，不得退回粗估入口）；`go test ./pkg/risk ./pkg/backtest ./pkg/trading ./cmd/analysis -count=1` 绿。
- **⑥ 分解证据（2026-12-01，确定性，无随机/网络/库）**：初版施工把 `checkStopLossesWithATR` 顺手改成调 `rm.CheckStopLoss`，**把引擎已算好的真实 ATR 丢了**（退回「现价 × 2%」粗估），导致 `scale_invariance_probe_test.go` 的「统一缩放」腿差从 0.29pp 涨到 3.79pp。用三档对照拆开（同一合成数据，旧/新两版代码各跑一遍）：
  - 三档：`探针原配置`（Bull1.5/Sideways2.0/Bear3.0，regime 敏感）、`全部乘数=2.0`（regime 源不敏感 ⇒ **控制组**）、`乘数=10000`（止损关闭，只剩止盈）。
  - 控制组（全 2.0）旧 `0.3064% / 1.3490% / −2.2146%`，新（丢 ATR 时）`0.8011% / 6.2512% / −1.5309%` ⇒ **同一 regime 下仍不同，证明差异不在 regime 源，而在 ATR 通道**；修好 ATR 通道后新旧控制组逐位一致。
  - 止损关闭档新旧完全一致（`3.1948 / 24.1536 / 20.1112`）⇒ 整手/绝对金额通道的 13~21pp 是**既有**的尺度敏感性，与本次改动无关。
  - 修好后探针原配置：基线 `0.3704%`、统一 `−1.1140%`（差 **1.48pp**）、每票 `−4.5750%`（差 **4.95pp**）、尺度不变腿 `0.4830%`（差 0.11pp）。
  - 合并 origin 的滑点默认收口（`5629ecb`）后同一探针跑到 **3.2778pp**（每票 6.73、尺度不变 0.096、只改资金 0.68），一次与止损无关的执行成本口径改动就把 3.0 的硬上界顶穿 —— 硬上界的实现锚问题由此定案，按资金档位重写判据（见 CORE-TEST-THRESHOLD-FROM-MEASUREMENT）。
- **⑦ 边界**：`pkg/risk`、`pkg/domain/types.go`、`pkg/backtest`、`cmd/analysis/handlers_risk.go`。

### CORE-TEST-THRESHOLD-FROM-MEASUREMENT · 判据上界「按实测值定」是坏约定 ✅ 2026-12-01

> 档 5（v2 门禁）· 来源：CORE-RISK-STOPLOSS-REGIME-SOURCE-SPLIT 的评审否决 · 依赖：定量口径

- **① 现象**：`pkg/backtest/scale_invariance_probe_test.go` 原来用**一个硬上界**（`maxUniformLevelDriftPP=3.0`）与「每票 ≫ 统一」的方向断言兜敏感度，数字是按某一次跑出来的结果定的。这类判据跟着实现走：实现一改、实测一挪，判据就要跟着挪，最后钉住的是当下的实现而不是某条性质。
- **② 本次的教训（实证）**：施工中看到 3.79pp 超界，第一版处置是「上界按实测上调到 4.5、方向断言换成弱版本」——被评审否决。按「先分解」重做后发现 3.79pp 是一次**代码缺陷**（ATR 通道被丢）造成的；修好后合并并行会话的滑点收口，又在 3.2778pp 处把 3.0 顶穿。结论：**看到超界先分解，不许先挪门槛**；而硬上界本身也必须换掉。
- **③ 做法（已落地，2026-12-01，评审口径：两件事分开判）**：测试改名 `TestBacktestSensitivityToCapitalTiers`。
  - **可用性只看机制量 `r`**：`r = 一手金额中位数 / 单票预算(资金 × MaxPositionWeight 0.10)`，取 **`r ≤ 0.05`**（单票预算至少装 20 手）为可用，`r > 0.05` 判该档**不可用**，不看收益差多少。理由：仓位粒度被交易所规则接管时，回测数字再好看也不代表可执行。`r` 不随实测漂。
  - **一致性只在可用档上要求**：差(pp) ≤ **24 × r + 固定费用项**（推导见 ⑤、固定项见 ⑥）。不可用档**不设收益差上界**，只在表里写明不可用及 r（一手占预算多少）—— 它们根本不该有界，也就不存在「放宽上界」这种操作。
  - 「只改资金」的绝对上界（1.5pp）删除，改为**规模收敛断言**：最大资金档的相邻档基线差必须显著小于最小资金档（实测 0.04pp vs 6.20pp）。
  - 方向断言（每票 ≫ 统一）与尺度不变归因断言（≤0.5pp）**保留原意**，只在可用档上断言。
  - **口径澄清**：评审举例里的「1e6 允许 ≤1pp」**只是举例、不是本意**；本意是用机制量（`r`）判可用性，而不是给某个档拍一个数字。
- **④ 实测曲线（2026-12-01，确定性；r 取基线与水平缩放两种价格里的较差者）**：

  | 资金 | 基线收益 | 统一缩放差 | 每票差 | 尺度不变差 | 相邻档基线差 | r | 量化项 24×r | 固定费用项 | 合计界 | 可用性（r ≤ 0.05） |
  |---|---|---|---|---|---|---|---|---|---|---|
  | 1e4 | 7.3443% | 9.299pp | 3.153pp | 7.877pp | — | 34.37 | 824.84pp | 1040.00pp | 1864.84pp | 不可用（单票预算装 0.03 手） |
  | 1e5 | 1.1481% | 14.963pp | 1.027pp | 1.320pp | 6.20pp | 3.437 | 82.48pp | 104.00pp | 186.48pp | 不可用（0.3 手） |
  | 1e6 | −0.3880% | 3.278pp | 6.735pp | 0.096pp | 1.54pp | 0.344 | 8.25pp | 10.40pp | 18.65pp | 不可用（2.9 手） |
  | 1e7 | 0.2491% | 0.309pp | 2.955pp | 0.005pp | 0.64pp | 0.034 | 0.825pp | 1.04pp | 1.865pp | **可用**（29 手） |
  | 1e8 | 0.2912% | 0.115pp | 1.297pp | 0.000pp | 0.04pp | 0.0034 | 0.082pp | 0.104pp | 0.186pp | **可用**（290 手） |

  读法：量化项随资金 824.84 → 0.082（≈1 万倍资金 ≈1 万倍收缩，与 r 同步）；真不变量（尺度不变腿）7.877 → 0.000。**1e6 及以下判不可用的依据是机制量而不是收益差**（价格水平 ×9.04 后单票预算只装 2.9 手），这正是「价格 ×9 后只装 2.9 手 ⇒ 不可用」的机制结论。
- **⑤ 量化项与余量怎么来的**：主通道是整手离散化，两档实测 `差(pp)/r ≈ 11.6 / 11.0`（同一机制）⇒ 量化项取 **24 × r**。2.2 倍余量覆盖的是「同一机制换一套价格分布 / 换手率时的系数漂移」，不是「运气」；若某可用档实测超过合计界，结论是该档实现一致性不成立，**先分解通道再谈系数**。
- **⑥ 固定费用项（公式与参数来源，2026-12-01 第三条处置）**：界 = **量化项 `24×r` + 固定费用项**，两项分开显示（见 ④ 表），判定用合计界。

  ```
  fixed(pp) = 最低佣金 × 预期成交笔数 / 资金 × 100
  预期成交笔数 = 票池规模 × 结算腿数 × 交易日数
              = 20 × 2 × 520 = 20,800 笔
  ```

  - **为什么单列**：最低佣金是**绝对金额**（元/笔），不随资金缩放；`24×r` 这一侧与资金成正比、这一项与资金成反比，所以资金越大正比项趋零、固定项相对上升，高资金端出现 0.1pp 量级地板（1e8 实测 0.115pp 就落在那里）。把地板解析地加进界，比把大资金档划出适用域更诚实：正比律失效不等于那一段没有意义，而资金恰恰会往那一段去。
  - **参数来源（全部是假设 / 契约常量，无一是实测值）**：
    - 最低佣金 = `fees.DefaultMinCommission = 5 元/笔`（`tellurion-contracts/fees/ashare.go`，同文件另有 `DefaultCommissionRate=0.0003`、印花税卖出 0.05%、过户费双边 0.001%）。
    - 结算腿数 = 2（每票每天卖出 1 笔 + 买入 1 笔）⇒ 对应**换手上界假设**「每交易日把组合整体换一遍」，刻意取大（界不允许比现实更紧）。
    - 票池规模 20 / 交易日 520 = 探针夹具本身（`probeSymbols` / `probeDays`），不是策略实测成交笔数。
  - **禁止**用回测实测笔数反推这一项：那会让界随被测实现漂，正是本单 ① 要消灭的毛病（「上界按实测值定」的复发）。
  - **哪些费用不在这里**：佣金率、印花税、过户费、滑点都按成交金额比例收，与资金同阶，归 `24×r` 那一侧。
  - **判据联动**：若某档合计界仍被顶穿且固定项 > 量化项，错误信息与结论的理由写「**固定成本占主导**」（这是真信息：无论怎么执行都不可能达标），仍判该档不可用；不得只把界抬高。

### X-ANALYTICS-REGIME-ROUTE-MISSING-KEY · regime 标签缺键会 panic（归属 tellurion-analytics）⏸

> 档 5（v2 门禁）· 来源：DD-10 下游核查 · 归属：**tellurion-analytics**（本仓未改该仓一行）

- **① 现象（读码取证）**：`internal/analysis/regime_study.go` 的 OOS 路由按 `Definition.Labels` 选参数包（`selected[...]` → `in.PackReturns[...]` → `pack[t]`）。DD-10 之前 regime 恒为单值 `sideways`，切片定义的标签集几乎必然覆盖；现在出现 bull/bear，若某个 OOS 标签不在切片定义的 `Labels` 里（或定义未登记该标签），选中值为空串、`PackReturns[""]` 为 nil，随后 `nil[t]` **越界 panic**，而不是回落到基线参数包或报错。
- **③ 要求**：缺键必须显式失败或回落基线（并记账），不得 panic；补「标签不在定义内」的用例。
- **④ 约束**：本仓不修改 analytics 代码；修复与用例归 analytics 仓。
- **重开条件**：analytics 仓立单修复。

### X-AGENT-REGIME-SAMPLE-STALE · regime 工具样例口径过期（归属 tellurion-agent）⏸

> 档 5（v2 门禁）· 来源：DD-10 下游核查 · 归属：**tellurion-agent**（本仓未改该仓一行）

- **① 现象（读码取证）**：`market_regime_tool_test.go` 的样例登记了 `=> trend=sideways` 的旧口径，工具描述/示例仍隐含「regime 只会是 sideways」。mock 夹具不会因此变红，但文档与样例会把旧口径继续教给 agent。
- **② 要求**：样例与工具描述按三值更新，并补一条 bull/bear 的样例。
- **③ 约束**：归属 agent 仓。
- **重开条件**：agent 仓立单更新样例。

### CORE-V2-V43-P1-STAGE-GATE · 晋级/回退阶段闸门（`I-V43.P1` core 腿） [P1] ✅ 2026-12-01（`dec0f0f`）

> 档 3（W3 ⑭）· 来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §1 `I-V43.P1` + §3 `E-V43-1` · 归属：core

- **① 目标**：给策略制品建**阶段闸门**：晋级只能逐级、回退只能逐级、证据缺失一律拒绝并点名缺什么；闸门只消费账本/登记面已有结论，不重算指标。
- **② 上下文（实测）**：core 只有 `internal/champion/champion.go` 的身份七项与 `StatusUnfrozen`，无阶段/阶段表；strategy 仓 `internal/asset/promotions.go` 有 `PromotionEvent` 审计与 `ShadowComparison`（样本外口径/预注册指标 `Met`），但 V-43 整单因 core 无 `stage_gate.go` 挂起（其台账 `STRATEGY-V2-W5-V43-STAGE-GATE` 重开条件①）。
- **③ 要求**：`draft → shadow → production` 三级的同一张阶段表；晋级须齐备 `strategy_identity` + `shadow_comparison`（进入 production 另需 `oos_conclusion` + `reproducibility` + `v1_elements` 五要素逐项）；回退须带 `demotion_record`（人/原因/证据坐标）；身份、影子候选、OOS 结论三处 `version_hash` 必须一致；样本内口径、指标未达标、对照未做完、OOS 未通过均拒绝。
- **④ 约束与非目标**：**不重算任何指标/阈值/显著性**（阈值归 analytics `I-V25.P3/P5`，OOS 结论归 `I-V24`/WFA）；不做证据账本（归 orchestration `I-V43.P5`）；不做状态落库与审计写入（`promotions.go` 侧改造属 strategy `I-V43.P4`）；不碰 `pkg/router/gate.go`（属 `I-V42.P1~P3`）；只新建文件，不动 `pkg/risk`/`pkg/backtest`/`cmd/analysis`（contracts v0.17.0 迁移在途）。
- **⑤ 验收**：`go test ./internal/champion -run TestStageGate -v` 真跑，7 组子用例：逐级晋级放行、**跳级被拒**（证据齐全也拒）、**回退走中间态**（`production→draft` 必拒并点名 shadow）、**证据缺失被拒**（影子/OOS/回退记录/身份/`run_spec_hash` 逐项点名）、版本不符、对照未做完·样本内·指标未达标、同阶段与词表外阶段。
  **`I-V43.P1` 的「五要素逐项」补记（2026-12-01）**：设计该行写的是「五要素逐项 + OOS + 可复现」，此前 ⑤ 只覆盖 OOS/可复现，五要素在代码里没有落点。已补 `V1Elements`（文件湖 / 宽表 / 事件引擎 / 风控防火墙 / OOS+身份）与 `checkV1Elements`，进入 production 时逐项点名 `v1_elements.<name>`；设计点名的入口 `go test ./internal/champion -run TestV1Gate -v` 现由 5 组子用例承载：五要素齐备才放行、五项逐项缺失各点名、五项全缺恰好五条不折叠、**OOS 缺席走拒绝分支（`Allowed=false` + `missing_evidence`，不是默认通过）**、draft→shadow 不受 V1 门禁影响（研究阶段不承担上线风险）。
- **⑥ 边界**：判定是纯函数（无 IO/无状态），证据坐标由调用方从账本/登记面读出后传入；`Allowed=false` 时 `Missing` 与 `Rejections` 同时给出，不早退。**破坏验证**：① 删掉晋级/回退跳级检查 ⇒ 「跳级被拒」「回退走中间态」红；② `missing()` 只记录不拒绝 ⇒ 「证据缺失被拒」红；两次均逐字节还原后绿（文件哈希不变）。
- **已知边界：真实 HTTP 读面不放行任何晋级（2026-12-01；B3 已把「证据包恒为零值」改掉，见下方补记）**：`factorStageSource.Snapshot`（`cmd/analysis/champion_stage_source.go`）只把账本六态投影成阶段，**证据包恒为零值** —— 它不猜影子/OOS/V1 的坐标。因此 `/api/champion/strategies/{id}/transitions/{to}` 在真实读面上必然 `allowed=false` + `missing_evidence`，并逐项点名。缺的四个证据源：
  1. **strategy 登记面**：`identity` 七项里账本只有 name / version_hash / dataset_snapshot_hash，缺 `run_spec_hash`、`seed`、比较窗口；
  2. **analytics**：影子对照报告正文（`shadow_comparison` 需要指标总条数与未达标条数，账本没有该坐标）；
  3. **orchestration**：OOS 结论正文（账本只有 `oos_report_ref` 坐标，不含「已完成/通过/样本外」结论）；
  4. **E-V44**：V1 五要素验收报告（目前不存在，五要素只能被拦、不能凭空生成）。
  判据：`TestProductionStageSource_DoesNotFabricateEvidence` 钉「读面不造证据 + 闸门逐项点名拒绝」；`TestChampionHandlers` 的放行子用例已改名为「（假 source 造证据；生产读面不放行）」，假 source 类型也改名 `championFabricatingStageSource` 并写明不代表生产通路。**接上任一项证据源后，这条判据里的缺失清单会缩短，必须同步改；不许反过来让读面造证据把它喂绿。** 证据面调查件：`reports/v2/E-V43-1/evidence-surface-survey.md`（只查不改；含四类证据的产出/存储/读面、12 仓扫描、方案 A/B 与代价、`present|absent|unavailable` 失败语义；本单**未裁决**方案，裁决前不施工）。
- **B3 补记（2026-12-01，`E-V43-1` 的 core 消费腿；contracts 升 `v0.18.0`）**：上面那段「证据包恒为零值」已被改掉。`factorStageSource.Snapshot(ctx, strategy, runID)` 现在合并四类证据、逐类给三态（`present` / `absent` / `unavailable`）：
  - `strategy_identity`：来源是因子登记面（`CatalogEntry`）。七项里登记面只有 name / version_hash，缺 `run_spec_hash` / `data_version` / `seed` / `comparison` 起止 ⇒ 如实 `absent` 并在 reason 点名缺项，**不合成半份身份**。
  - `shadow_comparison` / `oos_conclusion`：来源是 orchestration 的 `GET /api/runs/{id}/evidence-pack`（B2）。端点 503 / 超时 / 404 全部传导成 `unavailable`（**读不到 ≠ 没有**）；**`present` 在 core 这一层也只能报 `unavailable`** —— B2 的包只携带 `ref` + `hash`，不携带结论字段（`complete` / `basis` / `metrics_total` / `metrics_failed` / `passed`）与版本绑定，拿 ref 拼半结构会让闸门说出「尚未做完 / 未通过」这种账本并未断言的话。补齐它要扩证据包载荷（另立一条，不在 B3 里「凑」）。
  - `v1_elements`：E-V44 只有 `reports/v2/E-V44-1/k3-authority-firewall.md`（事件引擎 + 风控两腿），E-V44-2/3 不存在、无机器可读读面 ⇒ `absent` + 原因。
  - 失败语义：任一类 `unavailable` ⇒ `/transitions/{to}` **503 `evidence_unavailable`** 并逐类带出 `evidence`，**不返回 `allowed`**；`absent` 才进闸门 `missing`，且逐类逐条点名（`missing` 与 `rejections` 等长，不合并成一句）。缺 run 坐标不报 400，而是 `unavailable`（账本按 run 存证据，core 没有「策略→候选 run」的持久登记；坐标由调用方可选 `?run_id=` 给出，openapi 已登记）。
  - 判据：`go test ./cmd/analysis -run "TestOrchestrationEvidencePackReader|TestLedgerClassOf|TestFactorStageSource|TestProductionStageSource|TestChampionHandlers" -v`。
  - **破坏验证（独立 worktree，逐条还原后复绿）**：① 把 503 当 `absent` ⇒ `TestOrchestrationEvidencePackReader/503` 红；② 把缺席类别补成零值结构 ⇒ `TestFactorStageSource_EvidenceClasses` 三个子用例 + `TestProductionStageSource_DoesNotFabricateEvidence` 红；③ 把闸门的缺失清单合并成一条（五要素折成 `v1_elements`）⇒ `TestProductionStageSource_DoesNotFabricateEvidence` 与 `TestChampionHandlers/四类缺席` 红。
  - **仍然不得声称 E-V43-1 通过**：四类里没有一类能诚实喂进闸门（原因见上），生产读面今天到不了「放行」；唯一 `allowed=true` 的用例走的是假 source `championFabricatingStageSource`，注释已写明它不代表生产通路。
- **B5 补记（2026-12-01，登记面登记 run 身份 + V1 五要素逐项如实）**：
  - **identity：从「永远缺」变成「可登记，且缺了不许长得像有」**。`domain.FactorRegistration` 增可选 `RunIdentity`（`run_identity`）：`run_spec_hash`（**由 run 自己的 `contracts.RunSpecInput` 派生**——客户端自带 hash 直接 400，不静默忽略）/ `dataset_snapshot_hash` / `data_version` / `seed *int64`（nil = 没给，**≠ 0**）/ `comparison{segment(train|test), start_date, end_date, commission_rate, slippage_rate}`（成本口径从 spec 派生，不手填）。整块**全有全无**：nil = 这一版没绑定 run（读面报缺席），非 nil 必须处处填满；`Validate()` 与 Migration 081 的库层 CHECK（`factor_registrations_run_identity_all_or_none`）双道兜底 —— 半截身份连绕过写入路径的 INSERT 都进不来。存量行整块为空，仍可读（如实就是「没绑定 run」）。
  - **读面取真值**：`mining.CatalogEntry` 带身份 → `identityClassOf` 拼 `champion.Identity` 后**交给 `Identity.Validate()` 判齐**（唯一裁判，不另写一份必填清单）；seed 为 nil 直接缺席，不读成 0。绑定身份后闸门缺失清单里 `strategy_identity` / `reproducibility.*` 消失（判据 `TestIdentityClass_PresentFromRegistry`）。
  - **v1_elements 逐项如实（只报告，不补报告）**：文件湖 / 宽表（落点在 tellurion-data，本仓无坐标）与 OOS+身份（E-V44-2/3 不存在）报 `absent` 并写清缺什么；事件引擎 / 风控两腿**有证据**（`reports/v2/E-V44-1/k3-authority-firewall.md §2/§3`）报 `present`，其坐标同时喂进闸门，缺失清单因此只剩真实没有的三项。**没有新增任何验收报告**：E-V44-2/3 不存在就是不存在。
  - 判据：`go test ./pkg/domain -run "TestBindRunSpec|TestFactorRunIdentityValidate|TestFactorRegistration_RunIdentity" -v` 与 `go test ./cmd/analysis -run "TestIdentityClass|TestV1Elements|TestFactorRegistration_RunIdentity" -v`。
  - **破坏验证（独立 worktree，基线 exit 0，逐条还原后复绿且 sha256 同值）**：① 摘掉登记时的身份校验 ⇒ `TestFactorRegistration_RunIdentityAllOrNone` + `TestFactorRegistration_RunIdentityMissingPieces`（缺 window 起/段别、缺 data_version、缺 dataset_snapshot_hash）红 **exit 1**；② `BindRunSpec` 把 nil seed 折成 0 ⇒ `TestBindRunSpec_SeedMissingIsNotZero` + `…/seed 没给` 红 **exit 1**；③ 把 `file_lake` 报成 present 并指向不存在的报告 ⇒ `TestV1ElementsReport` + `TestV1ElementsClassAggregates` 红 **exit 1**。三次 `git checkout --` 还原后 `factor_registration.go 96210646…`、`factor_run_identity.go a7189ba6…`、`champion_evidence.go fdd9dd03…` 与改坏前逐字节一致。
  - **边界没有移动**：身份能登记、V1 能逐项报了，但湖 / 宽表证据在 data 仓尚未汇入本仓可见坐标、E-V44-2/3 不存在 —— 生产读面仍到不了「放行」，`TestProductionStageSource_RealEvidenceStopsAtIdentityV1` 继续钉住这一点（缺失清单缩短为 identity 三项 + V1 三项，是事实变了，不是判据放宽）。
- **E-V44-1 真栈实测补记（2026-12-01，analysis 重建到 HEAD 后逐要素探测）**：
  - 同代方式：干净 worktree + `docker build -f Dockerfile.service` ⇒ `tellurion-core:ev44`（`sha256:2727919…`），**只** `up -d --no-deps --force-recreate analysis-service`，其余七个服务未重启；`/readyz` → database/schema ok。完整观测与命令见 `reports/v2/E-V44-1/real-stack.md`。
  - **五项真栈结论**：`file_lake` 不可达（data-service 容器无 parquet/lake 目录，`/api/datasets/<hash>` → 502 `dataset_snapshot_contract_invalid`）；`wide_table` 不可达（栈库扩展只有 plpgsql、data-service `DATA_TIMESCALE_VERIFY=off`，钉版本库 15433 不在链路）；`event_engine` **下调为不可达**（`kernel:"event_kernel"` → 400 kernel not registered，仅 `[go]`；真栈只能证「同输入两次 run 逐位一致」）；`risk_firewall` 保留 present 但带保留（422 `risk_rejected` + `breaker`/`metrics` 200，四道门因取价即拒而未被评估，`risk_rules_hash` 为空）；`oos_and_identity` 机制可跑、内容为空（walkforward 200 + `oos_valid:true` + 锁生效，3 票池 10 折全 0 成交，provenance `version_hash` 空）。
  - **登记面按实测改口径**：`v1Elements()` 五要素逐项指向 `real-stack.md §2–§6`；`event_engine` 从 `present` 改 `absent`（判据 `TestV1ElementsReport` 同步，缺项必须带真栈章节坐标）；`v1_elements` 聚合仍 absent（缺 4 项），闸门缺失清单相应多出 `v1_elements.event_engine`。
  - **E-V44-2 / E-V44-3 的可产路径已说清**：E-V44-2 = `POST /api/walkforward`（`purge_embargo` 必填）取 `oos_status=locked` 且 `oos_valid:true` 的报告，但需更大票池与 >60s 响应窗口（实测 73.9s 服务端 200、客户端空回复被截断）；E-V44-3 = 同请求两次 run 的 `run_spec_hash`/`dataset_snapshot_hash`/`params_hash` 全等且指标逐位一致（可真栈复核），但 `version_hash` 未记录 ⇒ 冻结只能覆盖 run_spec + 数据集两维。
  - **仍然不得声称 E-V44-1 通过**：五项里没有一项「真栈可跑且有产出物」，`risk_firewall` 只到「链路装配并拒绝」。
- **给 strategy 仓（`STRATEGY-V2-W5-V43-STAGE-GATE`）**：core 已有 `internal/champion/stage_gate.go`，`I-V43.P1` 的 core 腿落地，重开条件①的 `stage_gate.go` 一半已满足；**另一半 `pkg/router/gate.go` 由 `pkg/router/enable.go` 满足**（2026-12-01，`c5295c0`）：`Gate` 判三条硬判据——OOS 增益成立、训练/评估不重叠、权重摘要可复算，任一不成立即 `ErrNotEnabled`（不是警告后继续），且「算出来」与「生效」分层（`Active` 只能由 `Activate` 用门禁凭证换出，凭证按权重摘要 + 评估段指纹双向绑定，拿 A 的凭证启 B 直接拒）。判据 `go test ./pkg/router -run TestEnablement -v`，证据见 `reports/v2/E-V42-4/blend-oos.md` §5 与同目录 `mutation.log` M4（改回「无增益仍启用」⇒ 红）。**重开条件①至此两半齐备。**
- **对 strategy 侧两条缺口的判读（2026-12-01，读设计原文后的裁决）**：台账旧句「缺 V2 参数包 + V1 五要素，所以 E-V43-1/E-V43-2 不能声称通过」把两件不同性质的事捆在了一起：
  - **V1 五要素**：设计 `I-V43.P1` 明确要「五要素逐项」，落点在 core `stage_gate.go` —— **该做没做**，本次已补（见 ⑤ 补记与 `TestV1Gate`）。
  - **V2 参数包**：设计 `I-V43.P2` 的落点**在 strategy `internal/asset/v2_gate.go`**，语义是「**无参数包 ⇒ 不可判、保持原级**」；它不是 core 阶段闸门的准入行，也不能在 core 里补一个「缺参数包就拒」的检查（那会把「不可判」错造成「缺证据拒绝」，并长成第二份真相）。该腿已由 strategy 侧落地为三态 `undecidable / rejected / passed`，`Promote()` 只认 `passed`。
  - **结论**：E-V43-1（跨仓各级门禁）现在仍**不得声称通过**，但理由不再是「缺两样东西」，而是 ① V1 五要素的**验收证据**（E-V44-1/2/3 报告）尚未产出，门禁只能拦、不能凭空生成证据；② `I-V43.P3`（V3 蒸馏）设计本身挂起。E-V43-2 仍等 strategy `I-V43.P4`（`TestStagePromotion`）。三条都写进各自台账，不再用「暂缓」含糊带过。

### CORE-V2-OOS-GAP-ZERO-DIRECT-CALL · 直调 `WalkForwardRequest` 时 gap=0 仍能跑出「无隔离带」报告 [P3] ✅ 2026-12-01

> 档 4（v0.17.0 迁移独立复核 F1–F5 的相邻项）· 来源：contracts v0.17.0 AD-5 复核 · 归属：core

- **① 现象（读码取证）**：`pkg/backtest/walkforward/oos_lock.go:60-66` 的 `LockTestWindows` 对隔离带是「**全零 ⇒ 跳过校验**」（零值当未配置，只要填了任一项才严格校验，负数是配置错误）。两条 HTTP 入口（`cmd/analysis/handlers_batch.go:99-107` 与 walk-forward handler）已在请求层强制「RunWF 时必须显式 gap 且合计 ≥1」，所以**从 HTTP 面不可达**；但进程内直调 `WalkForwardRequest`（脚本、内部包、将来新增的调用点）仍可传 gap=0，跑出一份没有隔离带的 walk-forward 报告，且报告本身与「有隔离带」同形 —— 与 V-27 的「gap=0 的分段回测不能作为样本外证据」正面冲突。
- **② 要求**：把「gap=0 是否合法」收敛到**一处**判定（建议下沉到 `LockTestWindows` 的失败语义：`RunWalkForward` 侧零值即拒绝并点名 `purge_days`/`embargo_days`），HTTP 层不再各自兜一遍；同时保留「零值 = 未配置」在**配置层**的表达，只在「进入样本外证据链」时拒绝。
- **③ 约束**：本单**只登记不改**（v0.17.0 迁移单已收口，避免与在途的 `walkforward.ShadowCaliber.TurnoverCap` 改造撞同一包）；改动必须与「两条 HTTP 入口的既有 400 判据」同一 commit 交付，不得只改引擎一侧。
- **重开条件**：① 新增任何一个进程内 `WalkForwardRequest` 调用点；或 ② `walkforward.ShadowCaliber.TurnoverCap` 三态改造合入 main 后，本包重新开工；或 ③ 有人在 issue/复核里要求「直调路径也必须 fail-closed」。三条任一成立即重开。
- **现状更新（2026-12-01，`7f04bc0`）**：锁层那一半已收口 —— `LockTestWindows` 改为无条件 `gap.Validate()`，`OOSLock.Verify` 先对锁内 gap 过 `Validate`（0 与负数都点名「隔离带」，且不再靠改参比对顺带挡住），判据 `TestLockedOOS_GapRequired` 含「自洽 gap=0 锁」与「锁内负隔离带」两条伪造子用例。**运行路径 gap=0 仍按裁决保留**（能跑 ≠ 能锁；两条 HTTP 入口仍强制显式 gap）。本项余下只有「直调 `WalkForwardRequest` 允许 gap=0」这一半，属**已裁决的设计行为**，不再是待修缺陷；重开条件③成立时才翻案。
- **施工记录（2026-12-01 收口，重开条件③满足）**：
  - **直调构造点已核清**：仓内生产构造只有 4 处 —— `cmd/analysis/handlers_walkforward.go`（HTTP 证据路径，强制显式 `purge_embargo` + 服务端签锁）、`pkg/backtest/batch/batch.go`（批量，`gap.Validate()` 已拒 0，结果 `oos_valid=false`），其余 8 处是包内测试与 `e2e/v2`。其它 11 仓**不 import core 的 `walkforward` 包**（`tellurion-agent` 有自己的 HTTP 客户端 `client.WalkForwardRequest`，走 `POST /api/walkforward`，仍受两条 400 闸约束），所以绕过点只在 core 进程内。
  - **堵在类型/校验层**：新增 `RunIntent`（`pkg/backtest/walkforward/run_intent.go`），字段不导出、只能由 `ResearchRun()` / `OOSevidenceRun()` 构造；`RunWalkForward` 签名改为 `(ctx, intent, req)`，零值（未表态）在取数与切窗前即报错 —— 直调不能再「悄悄」拿到 gap=0 报告。证据批 `gap<1`（未配置或显式 0）报错并点名 `purge_days`/`embargo_days`，明说**不代填默认 gap**；研究批未配置隔离带照旧能跑，但显式全零仍是配置错误（不静默接受）。
  - **两条路由各自表态**：HTTP 入口 `OOSevidenceRun()`（它签发锁并写 `oos_valid=true`），批量 `ResearchRun()`（不签锁、`oos_valid=false`）。HTTP 层既有 400 判据保留（它们是 openapi 契约），与引擎侧不是同一条：前者判「请求缺字段 / 合计 0」，后者判「本次运行口径」。
  - **判据**：`go test ./pkg/backtest/walkforward -run "TestRunWalkForwardRequiresExplicitIntent|TestOOSevidenceRunRejectsZeroGap|TestResearchRunStillRunsWithoutGap|TestResearchRunStillRejectsExplicitZeroGap|TestRunIntentIsNotConstructibleByZeroValue" -v`；`go test ./pkg/backtest/walkforward ./pkg/backtest/batch ./cmd/analysis ./e2e/v2 -count=1` 全绿。
  - **破坏验证（独立 worktree）**：① 摘掉入口的 `intent.validate` ⇒ `TestRunWalkForwardRequiresExplicitIntent` 红（`An error is expected but got nil` —— 即直调 gap=0 静默跑通）；② 把证据批规则一刀切套到研究批 ⇒ `TestResearchRunStillRunsWithoutGap` 红。两处改坏均从主工作树逐字节还原（`walkforward.go` sha256 `27f67e2d…`、`run_intent.go` sha256 `bd76a26a…`），复绿 `exit 0`。
  - **边界**：只堵「gap=0 却签发样本外结论」，不改「研究批允许相邻切分」的既有裁决，不引入任何默认 gap；`LockTestWindows` / `OOSLock.Verify` 的零隔离带拒绝保持不变。

### CORE-V2-V25-P2-SHADOW-CALIBER-WIRING · 影子对照口径：core 证据面不再丢指纹（第一段，2026-12-01）✅ [P2]

> 档 4（2026-12-01 对 `5ae5858`/`7f04bc0` 的独立复核）· 来源：V-25.P2 / E-V25-1 core 腿 · 归属：core（第一段）/ orchestration（第二段）
>
> **这不是接线（看这条的人先读这一句，别看到 ✅ 就以为通了）**：`LockShadowCaliber` 至今**没有任何生产调用者**；`nil` / 显式 `0` / 负值 / NaN 四态在**真实调用路径**上的判据也**做不出来**——不是判据没写，是**那条路径不存在**（core 没有影子对照执行点）。本条 ✅ 只代表「core 的证据面不再把口径指纹丢掉」，不代表「真实的影子评估已经用上这份口径锁」；后者是下面第二段，归属 orchestration。

- **① 现象（读码取证，两处，同一个根因的两个面）**：
  - **(a) 数据在、链断了（本单最值钱的发现）**：contracts 的 `evidence.ShadowComparisonPayload` **一直带着** `shadow_spec_hash`，证据包也把它原样送上来；但 core 的 `shadowComparisonOf`（`cmd/analysis/champion_evidence.go`）**没有映射这个字段** —— 于是即使上游某天真的带了口径指纹，闸门今天也看不见它，而且**不报错**。这不是「补字段」，是链在 core 内部静默断掉：证据到了、判据看不见。
  - **(b) 库层契约已立、生产接线为零**：`pkg/backtest/walkforward/shadow_spec.go` 的 `ShadowCaliber` / `LockShadowCaliber` / `ShadowSpec.Verify` 三态齐备（nil = 未配置 ⇒ 拒跑；`0` / 负数 / NaN / Inf = 非法；锁档存值副本；指纹 `turnover:%g` 与三态化前逐字节一致），但**全仓除自身测试外没有任何调用点**。
  - **谁是影子对照的执行方（核清结论）**：core **没有**影子执行点 —— `internal/champion` 只有晋级闸门与**只读** GET（`/api/champion/strategies/:s/stage|transitions/:to`），没有可注入口径的写面；`reporting.CompareReports` 是 UI 多策略对比（不带 run 口径）；`pkg/backtest/batch` 是参数扫描。真实链在 **orchestration**（`ShadowService.Submit` 调度 + `kind=shadow` 入账）与 **analytics**（`EvaluateShadow` 算 Δ、`BuildComparisonEvidence` 出载荷）。
- **② 要求（两段式，不许合并成一顶「已接线」的帽子）**：
  - **第一段（本段，已做）· core 侧证据面不再丢指纹**：`champion.ShadowComparison` 承载 `ShadowSpecHash`；`checkShadow` 只判**在场**（缺则点名 `shadow_comparison.shadow_spec_hash`，空白串同缺席），并在注释里写清「格式不在这里校验——指纹的生产者不在 core 闸门」；`shadowComparisonOf` 原样过桥。**本段不是「已接线」**：闸门只看得见指纹在不在，看不见口径内容，也无法复算。
  - **第二段（待建，已单独立条）**：见下一条 `ORCH-V2-V25-P2-SHADOW-SPEC-HASH-PRODUCER` —— `shadow_spec_hash` 的生产位在 orchestration 的 `POST /api/runs/shadow` 收单面，归属 orchestration；本仓只提供可复算的 `LockShadowCaliber` 与指纹语义。
  - **判据（第一段）**：`TestStageGate/影子对照缺口径指纹被拒`（缺 / 空白 ⇒ 点名 `shadow_comparison.shadow_spec_hash` 且不放行）、`TestShadowComparisonOfCarriesSpecHash`（包里有什么，闸门输入就必须有什么）、锁档线形状四态 `TestShadowSpec_JSONTurnoverCapOffWire`（负值可上线 ⇒ 读回非 nil 后判非法；NaN/Inf 上不了线 ⇒ `json.Marshal` 直接红）、落盘往返 `TestShadowSpec_FileRoundTrip`（显式 0 落盘读回仍非 nil 0）。既有 `TestShadowSpec_JSONTurnoverCapTriState` 与 `TestTurnoverCapRenderingAndEquality` **未削弱**（接线单的硬要求）。
- **③ 约束与非目标**：不改 `shadow_spec.go` 现有三态语义与锁档指纹；不做影子对照的指标计算（归 analytics `I-V25.P3/P5`）；不把换手上限并入 contracts `risk.ParameterBounds.DailyTurnoverCap`（口径合并另立单，须走契约变更评审）；**不新增 HTTP 写面 / 持久化列 / 契约字段来「造一个入口」**。
- **为什么不硬接（留档，供第二段的人省一遍路）**：换手上限既不在 `contracts.RunSpecInput`（`shadow_spec.go:32-33` 明说），也不在 `persistence.RunProvenanceRecord`，也不在 `BacktestResponse` ⇒ core 从任何已落盘数据都复算不出 `ShadowSpec`；任何「从 run 记录复算口径」的接法只可能得到 nil 换手上限，`LockShadowCaliber` 会拒绝每一次真实 run。所以四态（nil / 显式 0 / 负值 / NaN）在**真实调用路径**上的判据今天做不到 —— 这条路径在 core 里不存在，缺口即第二段。
- **重开条件**：① orchestration 开始生产 `shadow_spec_hash`（第二段开工）；或 ② `E-V25-1` 的证据要求升级为「Δ 归因须附同口径证明」（闸门从「判在场」升级为「判同口径」，需要口径内容随证据上链）；或 ③ 有人提出把换手上限并入契约 `DailyTurnoverCap`。三条任一成立即重开。
- **订正（2026-12-01，第二段收口时）**：本条上半部分写的「`walkforward.LockShadowCaliber` 三态齐备」与上列 `TestShadowSpec_*` 判据**已随实现下沉 contracts v0.23.0 而失效** —— `pkg/backtest/walkforward/shadow_spec.go` 与其测试已删除（不再存在 core/contracts 两份实现），对应判据迁到 `contracts/shadow/shadow_caliber_test.go`；core 侧改由 `TestLockShadowCaliber_*`（黄金值与未接入显式态）守住「下沉不改字节」。正文其余取证（core 无影子执行点、`checkShadow` 只判在场、`shadowComparisonOf` 已映射）仍然成立。

### ORCH-V2-V25-P2-SHADOW-SPEC-HASH-PRODUCER · 影子口径指纹没有生产者（core 接线第二段）[P2] ✅ 2026-12-01

> 2026-12-01 由 `CORE-V2-V25-P2-SHADOW-CALIBER-WIRING` 第一段拆出 · 来源：V-25.P2 / E-V25-1 · 归属：core（生产位）+ orchestration（证据账本与收单搬运）

- **裁决（先定后做）**：生产者 = **core 执行路径**（拆法 A），算法**下沉 contracts**。理由：闸门要的是**执行真相**，不是「调用方声称的口径」；让收单方在请求体里自报 hash 等于把假红换成假绿。下沉是为了三个跨仓消费方（core 生产、orchestration 搬运、analytics 装证据）算出同一个 hex —— 任一仓私有一份实现就是两套真相。
- **契约（已推送）**：contracts `a539887` + annotated tag `v0.23.0` 新增 `shadow` 包（`Caliber` / `Spec` / `Turnover` / `Lock` / `Verify`，导入 `tellurion-contracts/shadow`）；v1 编码无域标签、逐字节冻结（黄金值 `2779306d…` 取自旧实现实跑）；`go test ./...` + 四条检查器全绿。
- **core（本仓）**：
  - `go.mod` pin `v0.22.0 → v0.23.0`；
  - **临时双份已收口**：`pkg/backtest/walkforward/shadow_spec.go` 与其测试**删除**，实现只剩 contracts 一份（原先「pin 未升前 core 里那份还在」的账不再存在）；
  - 生产位 `pkg/backtest/shadow_caliber.go`：`lockShadowCaliber` 用 `buildRunProvenance` 同一份 `RunSpecInput` 锁档（费率/滑点/成本模型/撮合均为**生效值**），换手取装配事实 —— 接了 `SetTurnoverRecorder` ⇒ `attached` + 日比例，没接 ⇒ `not_attached`（**显式状态，不折成 0**，也不与任何上限撞指纹）；
  - `provenance.go` 的 `buildRunProvenance` 回吐 `RunSpecInput`；`recordRunProvenance` 在落库前锁档并交给 ctx sink（`WithShadowSpecSink`）——**不接 sink 的路径零变化**（HTTP 同步回测不会因「口径未定义」被拒）。
- **运输（用户批准的那条）**：core worker `Complete` 上报时带 `shadow_spec`（`contracts/shadow.Spec`）→ orchestration 落 `kind=shadow_spec` 证据（同 kind 同载荷幂等，worker 重试不追加）→ 影子收单按 `baseline.run_id` 读该证据搬运指纹；`POST /api/runs/shadow` 请求体**删掉 `shadow_spec_hash`**（`decodeBody` 是 `DisallowUnknownFields`，再传即 400）。缺证据 ⇒ 400 并点名 run 与 kind（fail-closed，不退回 `baseline.run_spec_hash`，也不允许「没有就空着」）。证据账本归 orchestration（ADR-045 D8），收单因此不需要引 core 依赖。
- **判据**：
  - core `TestLockShadowCaliber_GoldenBytes`（锁档 hex == `2779306d…`，证明下沉只换位置不换字节）、`TestLockShadowCaliber_TurnoverAttachmentIsExplicit`（未接入 / 0.30 / 0.60 三个指纹互不相同、未接入 `Cap == nil`）、`TestLockShadowCaliber_RejectsUndefinedCaliber`、`TestShadowSpecSinkContext`；
  - orchestration `TestShadowJob/基线缺口径锁证据拒绝并点名`、`TestShadowJob/基线的锁档以最后一条为准`、`TestSubmitShadowHTTP/调用方自报口径指纹 400`、`TestSubmitShadowHTTP/基线缺口径锁证据 400`、`TestReport_ShadowSpecEvidence`（入账 + 重放不追加 + 不合格锁档 400 且不写终态）。
- **破坏验证（2026-12-01，三刀，每刀复原后复绿）**：① core `lockShadowCaliber` 把「未接入」改成 `AttachedTurnover(0)` ⇒ `TestLockShadowCaliber_TurnoverAttachmentIsExplicit` 红（`0 / 负数都不是「不限」`）；② core `emitShadowCaliber` 锁完不调 sink ⇒ `TestEmitShadowCaliber/接线时锁档必达` 红（`[]` 应为 1 条）；③ orchestration（HEAD worktree `%TEMP%\orch-shadow-knife`）把 `baselineShadowSpecHash` 的「缺证据」改成返回空串 ⇒ `TestShadowJob/基线缺口径锁证据拒绝并点名` 红；再把 `shadow_spec_hash` 加回请求 DTO ⇒ `TestSubmitShadowHTTP/调用方自报口径指纹 400` 红（实测 202）。worktree 已 remove，两仓改动均未 push。
- **边界**：不做 Δ 指标计算（归 analytics `I-V25.P3/P5`）；不新增持久化列 / 契约字段；不把换手上限并入 `risk.ParameterBounds.DailyTurnoverCap`；analytics 的 `BuildComparisonEvidence` 不改（它仍原样接收 hash，生产者在编排侧证据账本）。
- **重开条件**：① analytics 要求「Δ 归因须锁档内容而不只是指纹」；② 换手上限并入契约 `DailyTurnoverCap`；③ 出现「同 run 多份锁档且需要审计哪份被采用」的需求（今天取最后一条已在判据里钉住）。

### CORE-V2-EV44-2-OOS-REPORT · OOS 报告落地（票池 / 截断 / 产出三问）[P1] ✅ 2026-12-01

> 档 4（E-V44-2 由「可产路径」变「仓内产物」）· 来源：V-44 / E-V44-2 · 归属：core

- **① 现象（上一单留下的三个未决）**：E-V44-1 补记把 E-V44-2 的可产路径说清了，但当时 3 票池 10 折**样本外 0 成交**，73.9 s 那次「服务端日志 200 / 客户端空回复」也只被记成「需要更大响应窗口」。三件事没核：真栈到底有多少票有可用日线、截断落在哪一层、能不能签出 `oos_status=locked` + `oos_valid=true` 且**有成交**的报告。
- **② 票池（先查清再跑）**：`market.ohlcv_daily_qfq` 共 **5774** 只；2025-01-01 起 ≥400 个交易日 **5351** 只；库内交易日覆盖 2025-01-02..2026-11-13 共 **451** 天。**数据覆盖不是瓶颈**——`000001.SZ` / `600519.SH` 的数据止于 2026-11-13（按「今天」取价会 `NOT_FOUND`，与 E-V44-1 风控取价失败同因），故区间上界取 2026-06-29。本次票池 = 该区间内 ≥300 个交易日有数据、按代码升序前 **30** 只（`000001.SZ`…`000042.SZ`）。
- **③ 截断（核清是服务端写截止，已修，不是调大超时）**：`pkg/bootstrap/server.go` 的 `WriteTimeout=60s` 是**绝对**写截止 —— 服务端算完了却写不出去，60 s 处关连接，客户端 `curl` 得到空回复（exit 52），中间件仍记 `status=200 latency=73943ms`。**不是客户端超时，也不是网关超时。** 处置与同步回测同一套：`cmd/analysis/handlers_walkforward.go` 用 `extendWriteDeadline(c.Writer, walkForwardWriteBudget)`（`http.ResponseController`）只放宽**本端点**，不动全局 `WriteTimeout`。实证：281 s / 211 s 两次均完整返回（222,633 / 237,237 bytes）。
- **④ 产出（`reports/v2/E-V44-2/oos.md`）**：`POST /api/walkforward` 200、210.89 s、237,237 bytes；`oos_status=locked`、`oos_valid=true`、`issuer=core.walkforward`、`digest 32166582…5adeb6f`、`folds=2`（train 90 / test 90 / step 90，区间 2025-01-02..2026-06-29，`purge=2 + embargo=2`）；两折样本外成交 **72 / 73**，`pass_rate=0.5`、`overall_pass=false`、`avg_test_sharpe=-1.32`。**结论是「策略未通过样本外」**，不是「跑通了所以合格」。
- **⑤ 这份报告不构成 E-V44-2 验收通过（写在报告 §1/§6，不当脚注）**：① ~~选票规则要求窗口内 ≥300 个交易日有数据 ⇒ **退市票被天然排除**（幸存者偏差），要覆盖退市须按上市/退市日取交集重造票池~~ → **已在 ⑨ 做掉**；② 30 / 5351（0.56%）且集中深市主板，**非全市场**（⑨ 提到 0.87%，仍非全市场）；③ 仅 2 折、样本外 272 个交易日。另记一条反例：同参数把测试窗压到 20 个交易日时 4 折**全 0 成交**（`digest e14df15b…`）——**锁签齐全但 OOS 全 0 的报告不得当证据**。
- **⑥ 判据**：`go test ./cmd/analysis -run "TestV1Elements|TestIdentityClass|TestProductionStageSource|TestADV_BandCanNeverBeSkippedSilently|TestADV_LockOmission_CannotBypass|TestADV_LockForgery_ClientLockRejected" -count=1` → ok；`go test ./internal/repoguard -run TestV2Evidence -count=1` → ok（`reports/v2/COVERAGE.d/w3-oos-evidence.md` 登记 `E-V44-2`，`mutation.log` 满足 R-E 四要素）。`v1_elements` 的 OOS+身份一档**仍 absent**：报告有了，但 E-V44-3（`version_hash` / `risk_rules_hash` 为空）仍缺；`TestV1ElementsReport` 改为「`reports/v2/E-V44-2/oos.md` 必须真在 + `reports/v2/E-V44-3` 必须不存在」，不让判据继续以「报告不存在」为由报 absent。
- **⑦ 破坏验证（独立 worktree `%TEMP%\wt-ev442`，基线 exit 0）**：M1 让隔离带缺失被静默补 `PurgeDays:1` ⇒ `TestADV_BandCanNeverBeSkippedSilently/完全不传隔离带` 红 exit 1；M2 改 `if false && req.TestWindowLock != nil` ⇒ `TestADV_LockForgery_ClientLockRejected` 红 exit 1；两刀还原后 sha256 与改坏前逐字节一致并复绿 exit 0（详见 `reports/v2/E-V44-2/mutation.log`）。
- **⑧ 边界**：只放宽 WFA 端点的写截止，不动全局 `WriteTimeout`、不改锁与隔离带判据、不为了出报告缩短测试窗（20 天窗那组 0 成交如实记为反例）；票池不足这条**没有用「跑通」掩盖**，报告 §6 列明要补的是「含退市票的票池 + 全市场/异步出口 + 更多折数」。
- **⑨ 第二轮收口（2026-12-01）：把「不含退市」这条真补上，并把 `version_hash` 为什么空核到代码**
  - **票池覆盖先查清（数据在，卡的是同步时长）**：`market.stocks` 有 `delist_date`/`status` —— delisted **344** 只，其中 **195** 只有日线，**55** 只落在 2025-01-02..2026-11-13。上一版「不含退市」是**选票规则**（窗口内 ≥300 个交易日）把退市票筛掉了，**不是没数据**。
  - **重造票池（按上市/退市日取交集，不按数据行数筛）**：**20 只退市票**（退市日 2026-04-27..2026-11-13，覆盖深主板/创业板/沪主板/科创板/北交所）+ 30 只存续票（按板块前缀各取头部）= **50 只**；逐票 `delist_date` / `days_in_window` / `first_bar` / `last_bar` 落盘 `reports/v2/E-V44-2/pool.csv`。
  - **产出**：区间延长到 2026-11-13（451 个交易日）⇒ 折数 2 → **3**；`POST /api/walkforward` 200、**529.15 s**、383,249 bytes；`oos_status=locked`、`oos_valid=true`、`digest 49c7eaf1…a87d0`、`folds=3`；**样本外成交 78 / 76 / 67 = 221 笔**（训练段 223 笔）；`pass_rate=0`、`avg_test_sharpe=-1.3683`、`avg_test_return=-4.10%`。结论仍是**策略未通过样本外**。摘要 `reports/v2/E-V44-2/metrics.md`（`reports/**/*.json` 被 `.gitignore` 挡在库外，故摘要与请求体以 markdown 取景框落盘）。
  - **`version_hash` 空的根因（用户点名的那条）**：`lookupStrategyGitHash`（`pkg/backtest/engine.go:1184`）只在插件 loader 查得到该策略 `GitHash` 时返回值，`momentum` 是编译进二进制的内置策略、loader 只加载 `.so` ⇒ 恒为 `""`；`provenance.go:431-432` 已把「内置策略无插件字节码 ⇒ 无 artifact_hash」写成设计。**全库佐证**：`quant.run_provenance` 共 **749** 行，`version_hash` / `artifact_hash` 非空行数均为 **0** —— 与票池/折数/区间无关，换任何参数都填不上。要填只有两条真路径：① 策略走资产路径（`identity.VersionHash`，`provenance.go:435-437` 已支持）；② 内置策略注册成插件并在构建期注入 git 指纹。**本条不把 `version_hash` 写成已解决**：`E-V44-3` 继续被挡，`v1_elements` 的 OOS+身份一档继续如实报 `absent`。
  - **第二个弱身份如实标**：`engine_version=devel`（`provenance.go:873` 的兜底；镜像无 ldflags、无 build info），已登记为 `CORE-V2-P1A-ENGINE-VERSION-STAMP`，不在本单顺手改。
  - **制度约束与扣费有同一次运行的实测计数**：涨停拒买 106、T+1 可卖量削减 20、持仓对账 670、停牌顺延 24、止损/止盈 397/278；`commission=0.0003`、`slippage=0.001`、`fill_timing=next_open`（`run_spec_hash` 内可见）。
  - **仍缺的（写进报告 §7，不当通过理由）**：① 50/5774 = 0.87%，**非全市场**；② 退市腿偏近期退市（55 只里 35 只不足 300 天，更早退市要逐票建窗）；③ 只 3 折、`overfit_score=1`/`prob_no_overfit=0`/`stability_score=1` 撑不起「稳健」；④ **同步出口 12 分钟写预算 ⇒ 50 只 × 3 折是实用上限（529 s = 预算 74%）**，做全市场必须上异步出口（能力缺口，不是数据缺口）。
  - **判据与破坏验证不变**：`go test ./internal/repoguard -run TestV2Evidence -count=1` + `go test ./cmd/analysis -run "TestADV_…" -count=1` 仍绿；`mutation.log` 两刀（隔离带被补默认 / 客户端自铸锁被采信）未改动，故 R-E 四要素照旧成立。

## 七、V3.0 M1 边界登记（2026-12-07，core 腿；M1 已于 2026-12-07 获用户授权）

> 本段不是新开施工单，而是 **M1 的三条边界**的正式登记：它们决定 M1 出口能走多远，登记在此是为了让后续 agent 不把它们当「顺手能补的缺口」。每条都写明**不做什么**。
>
> 证据：身份缺口那一环已从「代码在 main」升级为「有可复核证据」——[`reports/v2/E-V44-3/real-stack.md`](../reports/v2/E-V44-3/real-stack.md)（六条单元判据逐条 PASS + 真实 PG 落库后 `version_hash` 非空且与契约编码器逐字复算相等）与 [`reports/v2/E-V44-3/baseline.md`](../reports/v2/E-V44-3/baseline.md)（不带 DSN / 带 DSN 两张失败清单 + 13 条 opt-in 跳过项）。代码坐标 `pkg/backtest/strategy_source_identity.go`（`ad2fc53`）。**历史 749 行 `version_hash` 仍为空：只读事实，不得回填。**

### CORE-V3-M1-DECISION-ID-LEGACY-CANONICAL · `pkg/decision` 的 `Intent.Hash` 是 legacy 编码，不进 M1 身份链 [P1] ✅ 2026-12-07 登记（约束，无施工项）

> 来源：`tellurion-docs:docs/design/v3-0-m1-implementation-design.md` §3.5（M1 授权 2026-12-07）。

- **① 目标**：把「`pkg/decision/intent.go` 的 `Intent.Hash = sha256(json.Marshal(env))` 是 **legacy 编码**」钉成事实：**不改算法、不进 M1 身份链、不得与新 canonical 互相顶替**；读面展示必须**并列标注来源**。
- **② 上下文**：该 Hash 直接对 `json.Marshal(env)` 取 sha256 —— **无域标签**、**浮点不归一**（`1` 与 `1.0` 是不同字节）、**顺序敏感**（结构体字段顺序 / `omitempty` 决定串）。它与 `contracts.StrategyVersionInput` / `RunSpecInput` 那套 canonical 编码不是一回事；同为 64 hex，读面上分不出「撞值」与「同一身份算两次」。
- **③ 要求**：出现身份的地方（响应体 / 日志 / 报告 / 台账）并列标注 `legacy:intent-json` 与 `canonical:*` 两种来源；新增代码不得调用 legacy 编码生成新身份，也不得把 legacy 值写进新版身份列。
- **④ 约束与非目标（不做什么）**：**不改 `Intent.Hash` 的算法**（改了历史值全变，而历史值没有备份口径）；**不把 legacy 值搬进 M1 身份链**；**不做 legacy ↔ canonical 桥接或迁移**；不新增替代字段、不改 `pkg/decision` 的 wire 形状。
- **⑤ 验收（可机械执行）**：读面上身份与来源标签成对出现（评审 diff + `grep -n "legacy:"` 可核）；`go test ./pkg/decision/... ./pkg/portfolio/... -count=1` 绿；无任何新增调用点从 `Intent.Hash` 派生身份。
- **⑥ 边界**：只登记口径与读面标注；`pkg/decision` 实现与 contracts 的 canonical 编码器都不在本条范围。

### RISK-V3-M1-RISK-EVENTS-DECISION-ID · `risk.risk_events` 的 `decision_id` / `gate` 写入面未定（待 risk 仓裁决）[P1] ⛔ 2026-12-07 登记

> 来源：M1 审计闭环设计（`tellurion-docs:docs/design/v3-0-m1-implementation-design.md` §3.5 相邻节）；`risk.risk_events` 的 schema owner = **risk 仓**。

- **① 目标**：明确 M1 的审计闭环**改走** `RebalanceDecision.rejected[]` + `quant.decision_ledger`；`risk.risk_events` 的 `decision_id` / `gate` 两列**由 risk 仓裁决后**再接线。**此条不进 M1 出口。**
- **② 上下文**：该表 schema owner 是 risk 仓，**core 全仓无任何 `INSERT INTO risk.*` 先例**（本仓对该 schema 只有只读消费）；M1 的「订单→决策」身份链在 core 侧已落在 `quant.decision_ledger`（本仓自有表）与 `RebalanceDecision.rejected[]`（响应体），两处均可复核。再往 `risk.risk_events` 写 = 由非 owner 仓替别人定义表语义。
- **③ 要求（重开后）**：risk 仓先裁决三件事——**谁写**（core 写 / risk 裁决时写 / 总线消费写）、**写哪列**（`decision_id` / `gate` 的取值域与 NULL 语义）、**payload 契约**（事件类型、幂等键、失败重试与丢弃策略）；裁决落档后 core 再接线。
- **④ 约束与非目标（不做什么）**：**不写 `risk.*`**（含 `INSERT` / `UPDATE` / 迁移 / 索引，本单零 DDL）；**不为凑审计闭环在 risk 表里造行或补默认值**；**不把 M1 出口挂在这两列上**；不新增跨 schema 写权限。
- **⑤ 验收（重开后）**：risk 仓裁决记录（谁写 / 写哪列 / payload 契约）+ core 侧接线 diff + 一条「拒单 → `decision_id` 可追到决策」的真库用例。
- **⑥ 边界**：本条只登记「写入面未定」这一事实；M1 出口只认 `RebalanceDecision.rejected[]` + `quant.decision_ledger` 的可复核性。
- **重开条件**：risk 仓就上述三件事给出裁决。

### CORE-V3-M1-EVENT-KERNEL-ABSENT · `event_kernel` 未注册，M1 的「Batch/Event 同版本」只到装配层 + 进程内 [P1] ✅ 2026-12-09（K3 注册完成；权威切换另立）

> 来源：V3 M1 设计 §3.5；判据 `e2e/v3m1/chain_test.go` 的 `TestV3M1EventKernelAbsentIsDeclared`（把「缺」钉成会红的事实）。

- **① 目标**：把「core 没有 `event_kernel`」写成边界：M1 的「Batch/Event 同版本」**只做到装配层 + 进程内**；真栈 Event 权威归 **M3 / ADR-044 K2–K4**。
- **② 上下文**：请求 `kernel:"event_kernel"` → **400**，错误文本 `registered kernels: [go]`。`pkg/event` 的 **K1 已完形**（2026-12-09，`R3-1`）：新增 `RunDaily` / `Portfolio` / `Kernel`，能产出权益曲线、成交与逐位可重放摘要，且 `Kernel` 已实现 `contracts.EngineRunner`；但**刻意不注册**——**K2 六组制度对拍已于 2026-12-09 落成**（`pkg/event/parity_test.go`：涨跌停 / 停牌 / T+1 / tick / 费用 / 参与率，三态「一致 / 可归因 / 不可归因」，三条破坏验证已红转绿），但**挂名仍留到 K3 权威切换获主任授权后**：K3/K4 未完成时注册会让请求拿到一份「已对拍但非权威」的结果，且违反 ADR-044 D6「不并行两套权威」。因此任何「Batch 与 Event 指标一致」的断言在 core 仍是造假。
- **③ 要求**：M1 的「同版本」结论一律限定「同一进程、同一装配、同一批输入」；对外表述必须带这层限定；`TestV3M1EventKernelAbsentIsDeclared` 保持常绿（它红了 = 有人把「缺」写成了「有」）。**重开条件（K1→K2）**：K2 六组制度对拍（`pkg/event/parity`）通过后，才在装配处 `Register("event_kernel")`，同批改写该用例为「已注册但未获权威（K3 未完成）」，并补真栈证据。
- **④ 约束与非目标（不做什么）**：**不注册 `event_kernel`**（没有 K2–K4 的语义就不许挂名）；**不在 core 实现事件侧绩效**；**不断言 Batch == Event**；**不把 M1 的「同版本」写成跨进程 / 真栈结论**；不引入第二套 kernel 路由。
- **⑤ 验收（可机械执行）**：`go test ./e2e/v3m1 -run TestV3M1EventKernelAbsentIsDeclared -count=1 -v` 绿（它读的是**真实注册表** `contracts.EngineRegistry.Names()`，不是文件里搜字符串）；注册集合变成非 `[go]` 即红（新增内核必须同批改这条用例与真栈证据）。
- **⑥ 边界**：M1 只做装配层 + 进程内；真栈 Event 权威归 M3（ADR-044 K2–K4）。

**完成记录（2026-12-09，K3 注册）**：`cmd/analysis/wiring/event_kernel.go` 把事件内核接成可路由
`EngineRunner`，`cmd/analysis/main.go` 与 `cmd/worker/main.go` 装配期 `Register("event_kernel")`——
`kernel:"event_kernel"` 不再 400（重开条件「K2 六组对拍」已于 2026-12-09 满足，`pkg/event/parity_test.go`）。
同时钉住三条输入边界（`pkg/event/kernel.go`）：**只接受 `strategy=weight_replay` + 非空 `signals`**
（别的策略名会被跑成权重回放、无信号会产出一条现金曲线——两者都拒绝）；取数按 signals 的标的集合走
进程内唯一的规范层 Router，信号标的缺任一行情即失败（缺失 ≠ 权重 0）；绩效指标由 `pkg/backtest/metrics`
（唯一实现）补齐，成交口径声明 `same_close` + `same_close_fill` 偏差。
`TestV3M1/V3M3/V3M4EventKernelRegisteredButNotAuthoritative` 三条用例把「注册 ≠ 权威」钉住：
`k3_before` 阶段事件内核单跑拒绝、双跑只出 `reference`，旧日频引擎仍是唯一权威。
**仍未完成（另立 `CORE-V3-K3-AUTHORITY-SWITCH`）**：K3 的权威切换、真栈 event run 与 `batch_event_diff` 证据。

### CORE-V3-K3-AUTHORITY-SWITCH · 事件内核权威切换与 `batch_event_diff` 真跑 [P1] ⏸ 2026-12-09 登记

> 来源：ADR-044 D5 的 K3 出口判据（「同一输入的权威指标只来自事件内核；旧引擎不再出现在权威字段」）；
> V3A-09 残留的**唯一硬阻塞**（`batch_event_diff` / technical 链的 `batch_event_diff_explained`）。

- **① 目标**：把权威从日频引擎切到事件内核，并用一条真实 `kernel:"event_kernel"` run 产出
  `batch_event_diff` 证据；切换后 `engine=legacy_daily` 不得出现在权威字段。
- **② 上下文**：注册已完成（见上一条完成记录），400 硬阻塞已解除。**但「能跑」不等于「能切」**：
  事件内核今天只消费目标权重信号流，不执行策略 / 因子 / 表达式 / WASM——此时切权威会把所有正常
  run 变成 `reference`（D6 不允许并行两套权威）。另外 `pkg/backtest` 的 Go 内核**不消费**
  `RunSpec.signals`（只有 nautilus 侧车消费），所以 `batch_event_diff` 的「batch 侧」今天没有
  「同一信号流」的执行入口——这是口径裁决，不是接线遗漏。
  **2026-12-09 分片 A–E6 后的现状订正**：策略 / 因子 / 表达式 / 基本面 / 估值 / 日内已能从事件
  内核策略宿主执行（`cmd/analysis/wiring/strategy_host.go`），覆盖门禁由
  `TestStrategyHostCoversAllRegisteredStrategies` 遍历全部 15 个注册策略；WASM 仍未接宿主——
  2026-12-10 复核确认资产服务**有** artifact 下载面（`GET /api/strategies/{id}/versions/{hash}/artifact`），
  缺的是 core 侧取件客户端 + 生产装配（`WithWASMArtifacts` 零调用方）与事件宿主分支。
  **归属裁决重开（2026-12-09）**：事件内核的绩效指标复用 `pkg/backtest/metrics`（ADR-039 唯一实现），
  新增生产引用面 `cmd/analysis/wiring/event_kernel.go`；`internal/repoguard/analytics_impl_freeze_test.go`
  的冻结快照同批从 3 处订正为 4 处。理由：指标公式只能有一份实现，另写一套 Sharpe 就是两份真相。
- **③ 要求**：① 先裁定 `batch` 侧口径（同一信号流走哪条执行路径），再谈 diff；② 事件内核覆盖
  全部策略执行路径后，才接权威标签（`run_provenance` 权威字段 + 「legacy 写权威字段即红」用例，
  ADR-044 §6 验收 3）；③ 真栈重建镜像后跑一条 `weight_replay` event run，经 analytics
  `POST /api/analysis/batch-event-diff` 出 `report_ref` + `report_hash`（归因四类闭集 + 证据坐标）。
- **④ 约束与非目标**：**不并行两套权威**（ADR-044 D6）；不删旧引擎（K4 才删）；不让无 signals /
  非 `weight_replay` 的请求进事件内核；不把「已注册」写进任何「事件权威已验证」字段。
- **⑤ 验收（可机械执行）**：`go test ./e2e/v2 -run TestK3Authority` 全绿；新增「legacy 产物进权威
  字段 ⇒ 校验红」破坏验证；真栈 `batch_event_diff` 报告 `conclusion` 为三态之一且 `unattributed`
  与归因账一致（不静默降级 consistent）。
- **⑥ 边界**：权威切换在 core；control plane / 晋级账在 orchestration；报告在 analytics；契约形状在
  contracts。真栈重建与前向窗口行情属测试阶段，不在本条代码范围。

**口径裁定 + 实现（2026-12-09）**：
- ② 的「batch 侧口径」已裁定为 **A**：在 Go 内核（`pkg/backtest`）新增 `strategy=weight_replay`
  的**组合级**权重回放执行路径，与事件内核吃同一份 `RunSpec.signals`（`fill_timing=same_close`）。
- 落地：`pkg/backtest/weight_replay.go`（目标 = `weight × 组合权益`、按 `pkg/execution` 同一成本核
  计算滑点 + tick、监管默认费率、`pkg/tradingrule` 唯一制度规则；**不 import `pkg/backtest/metrics`**）；
  `pkg/backtest/engine.go` 在 `RunBacktestWithIdentity` 分流，`runWeightReplay` 用唯一指标实现补齐。
- 判据：`pkg/backtest/weight_replay_test.go` 的 `TestWeightReplayMatchesEventKernel`——同一 bar+signals
  分别喂 batch 与 `event.RunDaily`，终值权益差 < 0.01；**破坏验证已实测**：把 batch 滑点改回 0
  ⇒ 与事件内核（默认 fixed 滑点 0.1%）差 ~843 → 红，对齐成本核后转绿。三条输入边界（空 signals /
  非 `same_close` / 空 symbol）fail-closed（`TestWeightReplayStockPoolGuards`）。
- **真栈证据（2026-12-08 实跑）**：`docker build -f Dockerfile.service -t tellurion-core:head .` 后
  重建 analysis-service（启动日志确认 `event_kernel registered … authority reference`）。
  - **batch 腿**：`POST /api/backtest`（`kernel:"go", strategy:"weight_replay", fill_timing:"same_close"`,
    `locked_params{same_close, slippage 0.001, commission 0.0003}`, 3 标的 600000.SH/000001.SZ/000002.SZ，
    2026-09-01..11-13，本金 1e6）→ HTTP 200 `completed`，run_id `9a5e666e-9990-4a7b-b458-701bf61be878`
    （已落 `run.backtest_results`）；ret `0.052496` / sharpe `1.630613` / mdd `-0.056825` / trades `68`。
  - **event 腿**：`kernel:"event_kernel"` 同 signals/same_close → HTTP 200 `completed`，指标与 batch
    **逐位相同**；因事件内核是 reference-only（K3 未切权威）**不铸持久 run_id**（响应 `id:""`）。
  - **差异报告**：`POST /api/analysis/batch-event-diff` → `conclusion:"consistent"`、`deltas:[]`；
    `report_ref=analysis://batch-event-diff-reports/0c394179c2c860f37f5a8b03c9303c9b00e09cd9b87fef7aba85512e0fa7d342`、
    `report_hash=f0a52389b9531846269b6bed9b5dd30d4c6816abc31245676300050bdd740d9d`。
    `definition_hash=5bd0ffef…`（signals+窗口+本金+口径的规范 sha256）；`event_run_id=eventref-78529443…`
    是该 reference run 的**内容坐标**（事件内核无持久 run_id，非伪造的库内 run）。
  - **仍卡**：K3 权威切换未做（两腿产物均 reference）；且事件内核不持久 run ⇒ 要让
    `batch_event_diff` 引用**已落库**的 event run 坐标，需先给 reference 事件产物补一层 run 记账（另立 task）。

**验收取证（2026-12-09，只读复核 + 独立 worktree 破坏验证）**：

- **⑤-1 判据绿**：`go test ./e2e/v2 -run TestK3Authority -count=1 -v` 4/4 PASS；`go test ./pkg/backtest -run TestMetricAuthority` PASS。
- **⑤-2 破坏验证（真做）**：独立 worktree 把 `MetricAuthority.Class` 的非权威分支改成 `ArtifactAuthoritative`
  → `TestK3Authority/K3 后：…旧引擎产物只能标 reference` 红（actual `authoritative` ≠ want `reference`）；还原后绿，worktree 干净。
- **⑤-3 真栈腿**：`batch_event_diff` 证据沿用 2026-12-08 实跑（`conclusion:consistent`，`report_ref/report_hash` 见上）；
  2026-12-09 复跑真栈 replay 腿 `TestRealReplayAgainstStack`（orchestration `:8088`，0.25s PASS，幂等复用父作业
  `16117545…`，OOS 证据 `ac294dcb…`，结论 `failed/overall_pass_false`，重试 attempt=2 仍复用同一父作业）。
- **状态保持 ⏸ 不改成 ✅**：验收 ⑤ 三条已具备；③-② 的**覆盖门禁**已由分片 A–E6 补齐（全部注册
  策略经事件宿主跑通，含因子 / 基本面 / 估值 / 日内）。仍不切权威的原因有二：① WASM 策略宿主
  未接（资产服务有 artifact 下载面，缺 core 侧取件 + 生产装配 + 宿主分支，见
  `CORE-AI-GEN-WASM-CARRIER`）；② 切 `k3_after` 会让
  默认 `kernel` 的日频 run 被 `validateRunAuthority` 拒绝，需要先裁定默认路由（部署级决策），
  不能由一次代码提交代替。重开条件：默认路由裁定 + WASM 宿主接线（真栈策略级执行证据已由
  2026-12-09 实跑 `momentum` / `multi_factor` / `value_screening` 三条 event run 补齐，见切片 E7）。

**权威闸落地（2026-12-09，机制层；阶段默认仍是 k3_before，不算切换）**：

- `engine.authority_phase`（env `ENGINE_AUTHORITY_PHASE`，默认 `k3_before`）接进 `NewEngine`；未知取值**拒起**，不回落。
- 唯一写入口 `recordRunProvenance` 增加 `validateRunAuthority`：按阶段判定本次 run 的产物地位，非权威引擎
  （K3 前的事件内核 / K3 后的日频与侧车）一律拒绝写 run 账本；未知内核 fail-closed。
  这样 ③-② 的覆盖门禁在**运行期**是可执行的：未覆盖前把阶段改成 `k3_after`，正常策略 run 会明确失败，
  而不是悄悄变成 reference。
- 判据：`go test ./pkg/backtest -run 'TestValidateRunAuthority|TestParseAuthorityPhase|TestAuthorityPhaseFromConfig|TestEngineStampForKernel'`
  全绿；破坏验证（`%TEMP%` 副本把闸短路成 `return nil`）→ 三条「K3 后日频/侧车必须被拒」红，还原后绿。
- **仍未做**：阶段切换本身 + WASM 策略宿主（覆盖门禁已由分片 E6 满足；reference 事件产物 run
  记账已由切片 D 的 `quant.reference_runs` 落地）。

**分片推进（2026-12-09，用户授权的覆盖路线 = 事件侧策略宿主，不改 ADR 分治权威）**：

- **切片 A ✅ 事件内核按日信号源**：`pkg/event/adapter_daily.go` 新增 `PortfolioSnapshot` + `SignalSource`
  端口与 `RunDailyWithSource`；`RunDaily` 经 `staticSource` 适配、复用同一段推进实现（同输入摘要与权益
  逐位一致）。信号源每日恰调一次（交易日升序）；权重越界 / NaN / 空 symbol / nil 源一律 fail-closed。
  判据：`go test ./pkg/event -run TestRunDailyWithSource`（含空权重=清仓、越界、确定性、错误上抛）。
- **切片 B ✅ 策略宿主（OHLCV 先行）**：`cmd/analysis/wiring/strategy_host.go`——每 run 一份
  `LocalSignalProvider` 会话（BeginRun/EndRun），逐日按 `Scope`（累积行情、停牌整天不出现、稳定
  RunUniverse、组合快照）取信号，把 `target_weight` 折成**持久**目标权重（未发声 ≠ 清仓；sell/close
  置 0；无权重买入 fail-closed）。因子 / 基本面 / 估值 / 日内按接口能力探测 fail-closed 点名缺口。
  判据：`go test ./cmd/analysis/wiring -run TestStrategyHost`。
- **切片 C ✅ Kernel 接策略**：`pkg/event/kernel.go` 新增 `StrategySourceFactory` + `WithStrategySource`；
  未注入宿主仍 fail-closed，策略与非空 signals 同时给出即拒绝；取数在 signals 为空时按 `stock_pool`
  （`index_code` 的成分展开归数据服务仓，与批式引擎同口径 fail-loud，见下方口径澄清）。
- **切片 D ✅ reference run 记账**：Migration 085 `quant.reference_runs`（run_id 主键 / engine /
  authority_phase / definition_hash / signals_hash / metrics_json）+ `pkg/storage/reference_runs.go`
  （同 run_id 换输入身份即 `ErrReferenceRunConflict`）；事件内核每次 run 结束写账，调用方没给
  run_id 时派生确定性坐标（sha256(engine|phase|definition|signals)）。真库判据：
  `go test -tags=integration ./pkg/storage -run TestIntegration_ReferenceRuns -count=1`（已实跑 PASS）。
  **重开条件 ② 由此满足**：`batch_event_diff` 的 `event_run_id` 现在指向真实落库坐标。
- **切片 E（部分）✅ 覆盖补齐**：
  - **E1 目标权重折算**：`LocalSignalProvider.WeightFor`（会话门同 Signals）+ 宿主对无
    `target_weight` 的买入信号改走策略自己的 `Weight()`；越界 / NaN fail-closed。判据
    `go test ./pkg/strategy -run TestWeightFor` 与 wiring 的 `TestStrategyHostFoldsStrengthViaStrategyWeight`
    （真实 momentum 插件端到端：`TestStrategyHostRunsRealMomentumPlugin`）。
  - **E2 基本面 / 估值**：宿主经同一 store 预热（`GetFundamentalsPITBulk` + 先验/区间估值，
    拼接复用导出的 `backtest.MergeDailyBasicSnapshot`），注入 `SetFundamentalsProvider` /
    `SetValuationProvider`；要数据面但 store 未装配即 fail-closed。
  - **E3 因子**：把按需求值抽成导出的 `backtest.DeriveFactorCrossSections`（引擎与宿主同一实现），
    `RequiredFactorTypes` / `FactorsNeedFundamentals` / `FactorDeriveWarmupDays` 一并导出；
    宿主按 `FactorDeriveWarmupDays` 多取暖机行情后现场派生并注入 `SetFactorReader`；必需因子
    全部派生失败即 fail-closed，部分缺失与批式引擎同口径（策略按可用因子加权）。
    判据：`go test ./cmd/analysis/wiring -run TestStrategyHostDerivesFactors`（动量十字截面）
    与 `go test ./pkg/backtest -run Factor`（引擎侧回归）。
  - **E4 日内**：`backtest.LoadIntradaySnapshot` 导出（参数抽成 `IntradayBarReader` 接口）+
    新增 `NewSnapshotIntradayProvider`；宿主按 `IntradayAware` 探测预热分钟快照，`SignalsFor`
    逐日 `SetIntradayProvider` 绑定回放日；区间内零分钟 bar 或取数面未装配即 fail-closed。
    判据：`go test ./cmd/analysis/wiring -run 'TestStrategyHostInjectsIntraday|TestStrategyHostFailClosedWhenIntradayMissing'`
    （特征 = 09:59 收 / 09:30 开 - 1；空快照点名「日内」）。**破坏验证已实测**：独立 worktree 摘掉
    `SignalsFor` 的逐日绑定 ⇒ `TestStrategyHostInjectsIntraday` 红（「日内供给未注入」），还原后绿。
  - **E5 Turnover / TradeDays**：`eventBarSource.DailyRows` 从同一 Router、同一窗口取原始日线行，
    宿主按 (symbol, 日期) 补上 `MarketBar` 不携带的 Turnover / TradeDays（原始行未披露保持 nil，
    不写 0）；因子暖机行情同口径富化。判据：`go test ./cmd/analysis/wiring -run TestStrategyHostCarriesTurnoverAndTradeDays`
    （富化标的读到 1234567.5 / 42；未披露标的保持 nil）。**破坏验证已实测**：独立 worktree 把
    `extras` 置 nil ⇒ 同一用例红（「turnover = <nil>，期望 1234567.5」），还原后绿。
  - **E6 覆盖门禁**：`TestStrategyHostCoversAllRegisteredStrategies` 遍历注册表里全部生产策略
    （15 个，含 `expression_template` / `value_screening` / `multi_factor` / `convertible_bond`），
    用同一份合成行情 + 数据面替身逐个跑事件内核宿主 run；新增注册策略自动纳入，缺数据面接线
    或未知能力接口会在该用例变红。这是「事件内核覆盖全部策略执行路径」的可执行证据（进程内）。
    **破坏验证已实测**：独立 worktree 让因子数据面无条件报错 ⇒ 仅 `multi_factor` 子用例红
    （「因子数据面未接线」），还原后绿。
  - **E7 真栈验证（2026-12-09 实跑）**：`docker build -f Dockerfile.service -t tellurion-core:head .`
    后重建 analysis-service（镜像 `sha256:eee4c8f8…`；启动日志
    `strategy host wired for OHLCV strategies, reference runs persisted`）。同一窗口
    （2026-09-01..11-13、3 标的、`kernel:"event_kernel"`、`fill_timing:"same_close"`、
    `locked_params` 声明同口径）实跑三条真实策略 run：
    - `momentum`（lookback 10 / top_n 1 / daily）→ HTTP 200 `completed`，16 笔平仓，
      `total_return=-0.009017`，reference id `3896bbe5…d1ac147`；
    - `multi_factor`（默认参数，因子 + 基本面）→ HTTP 200 `completed`，23 笔，
      id `2ae4879b…67dbac4`；
    - `value_screening`（默认参数，基本面 + 估值）→ HTTP 200 `completed`，2 笔，
      id `13c37dc7…d630816`。
    三条 `quant.reference_runs` 行实测：`engine=event_kernel` / `authority_phase=k3_before` /
    `definition_hash` 64 小写 hex / `signals_hash` 空串 / `metrics_json` 含 total_trades 与
    total_return。同一 momentum 请求重跑 → 同一 id、仍 1 行（幂等 upsert，无
    `ErrReferenceRunConflict`）。反证：`strategy:"value_screen"`（未注册名）→ HTTP 500 且错误
    点名「未注册（事件内核策略宿主查不到定义）」，宿主 fail-closed 生效。
- **仍未做（切片 E 剩余 + 切换）**：① WASM 策略宿主（资产服务有 artifact 下载面；缺 core 取件
  客户端 + 生产装配 + 宿主分支，见 `CORE-AI-GEN-WASM-CARRIER`）；② 默认路由裁定后把
  `engine.authority_phase` 改成 `k3_after` 并回写本文 ✅。**在此之前不得宣布事件权威已验证**。
- **口径澄清（2026-12-09 复核）**：`index_code` 的区间成分展开**不是 core 缺口**——
  `market.index_constituents` 直读已随 `SVC-CORE-DATA-RETIRE` 退役（owner = 数据服务仓），
  批式引擎（`pkg/backtest.resolveStockPool`）同样 fail-loud 要求显式 `stock_pool`；事件内核
  宿主与它同口径，不重建已退役的数据面直读。Turnover / TradeDays 亦无需 contracts 形状升级：
  走同一 Router 的原始日线行富化（见 E5）。



### CORE-V3-GENERATIVE-FEATURE-KNOWLEDGE-CUTOFF · 生成式特征的知识截止隔离未触发 [P2] ⏸ 2026-12-09 登记

> 来源：V3 审计偏差 **V3A-06**（12 仓 Go 代码搜 `knowledge cutoff` / `KnowledgeCutoff` / `知识截止` 零命中）。

- **① 目标**：在**引入任何 LLM 生成式特征之前**先把「知识截止隔离 + 标注」立成契约；当前判为**未触发**，只登记重开条件，不提前建设。
- **② 上下文**：core / agent 目前没有任何生成式特征落点；白皮书 §7.2 要求一旦引入 LLM 特征，必须能隔离并标注其知识截止，否则「用未来信息生成的特征」会被当成合法因子进热路径。
- **③ 重开条件**：任一生成式特征要进入特征池 / 策略 / 回测输入之前 —— 先在 `tellurion-contracts` 落生成式特征纯形状（含 `knowledge_cutoff` / 训练语料窗）并发版，core / agent 同批升 pin；**未落契约前不得引入**。
- **④ 约束与非目标（不做什么）**：当前**不实现**（ADR 纪律「未触发不建设」）；不新建表 / DDL；不引入生成式依赖；不把「未触发」写成「已覆盖」。
- **⑤ 验收（可机械执行）**：本条无施工；退出信号 = 生成式特征是否进入特征池 / 热路径（进入即必须先落契约并改本条）。
- **⑥ 边界**：契约形状归 `tellurion-contracts`，生成归 `tellurion-agent`，core 只消费形状。

## 八、V3.0 M3 施工单（2026-12-08，已授权）

> 来源：`tellurion-docs:docs/design/v3-0-m3-implementation-design.md` §4 / §6 / §7 / §9（T3 / T5 / T8 / T13 core 腿 / T15 core 腿）；用户 2026-12-08 授权 M3（D-1 控制面归 orchestration、D-4 五维 core 算、D-7 不扩 bundle v1）。三单按 M3a → M3b → M3c 顺序开工，段门不过不进入下一段。

### CORE-V3-M3A-DUAL-RUN-EXEC · 双跑执行与逐日对比（含 M3a e2e）[P0] ✅ 2026-12-08

- **① 目标**：复用 `cmd/paperday` runner 跑候选 / 权威两链，按契约 `Tolerance` 逐日判 `DiffConclusion`，证据经 `dual_run_diff` 上报；口径不一致先拒比；e2e 证明候选失败不影响旧链（设计 §4.1、§8.1、§9.1 T3/T5）。
- **② 上下文**：M2 T8 已落 `cmd/paperday`（buy-and-hold v1，无成交无调仓）；影子口径锁在 `pkg/backtest/shadow_caliber.go`；契约形状来自 `CT-V3-M3-DUALRUN-SHAPES`；执行账 / 决策身份按 M1（`decision_id`）。
- **③ 要求**：① 两链复用同一 runner 与同一 `universe_ref` / `cost_model_ref` / `risk_policy_ref` / `baseline_ref`；`shadow_spec_hash` 任一不同 ⇒ 不比较并如实记原因；② 按 `Tolerance` 逐日判四值结论；超差未归因 ⇒ `inconclusive`；任一链 `status != ok` ⇒ `unavailable`；③ 候选链输出标 `authority=candidate`，失败只停候选（`stopped(candidate_failed)`）；④ 证据上报 `run_evidence(kind=dual_run_diff)`；⑤ 新增 `e2e/v3m3/dual_run_test.go`：两链同口径、候选失败隔离、切换前旧链可读、`event_kernel=absent` 声明不丢。
- **④ 约束与非目标**：不复制切窗 / 执行算法 / 指标；不自动切换权威；不改 `cmd/dualrun`（Go vs NT 侧车，仅复用容差工程模式，不作策略双跑证据）；不建第二运行账。
- **⑤ 验收**：`go build ./...` / `go vet ./...` / `gofmt -l .` 空；`go test ./pkg/... ./e2e/v3m3/... -count=1` 全绿；同输入两次结论逐字相等；`TestDualRunDiffWithinToleranceOrAttributed`、`TestDualRunUnattributedIsInconclusive`、`TestCandidateFailureDoesNotAffectAuthority`、`TestDualRunCompletionDoesNotSwitch`。破坏验证 3 条（跳过口径校验 / 超差标 consistent / 候选失败污染旧链），独立 worktree 真做。
- **⑥ 边界**：执行与对比在本仓；控制面与日账归 orchestration；报告归 analytics；契约形状在 contracts。
- **完成记录（2026-12-08）**：`pkg/backtest/dualrun`（执行器 + 逐日容差判定 + 口径拒比 + 证据载荷，零 storage 依赖）；`cmd/paperday/dualrun.go` 是
  `dualrun.Runner` 的生产适配（两条链都走 `runDay` = `/api/paper/run-day` 同一条代码路径）+ 装配 `NewDualRunExecutor`，HTTP 触发面仍归 orchestration T2
  （本单不新增端点）。e2e 在 `e2e/v3m3/dual_run_test.go`。**登记两处与设计的偏差（供 T6 回写）**：① 窗口级 `report_hash` 用新域标签
  `tellurion.dualrun.diff_digest/v1`（设计 §5 表未列 windows 级对象；它只是逐日指纹的复核锚，落账与幂等仍以 `DailyRecord.ComputeHash()` 为准）；
  ② v1 日循环没有回测 `run_id`，`ChainDay.run_id` 取内容派生的 `paperday:<paper_id>:<trading_day>`（不是 `run.backtest_results` 的 run_id，T9 接真栈后替换）。
  归因端口（`dualrun.Attributor`）在生产装配里留空 ⇒ 超差落 `inconclusive`（四类归因归 analytics T4，core 不猜）。

### CORE-V3-M3B-ACTUAL-EXPECTED · 五维实际 vs 预期成对计算 [P1] ✅ 2026-12-08（3f86de9）

- **① 目标**：扩展 `pkg/backtest/monitor_report.go` 收尾汇总：actual = paper 执行账、expected = ForwardPaper spec / 基线，产出恰好五维 `ActualVsExpected`（设计 §4.2、§9.2 T8；D-4）。
- **② 上下文**：五维 = returns / exposure / fills / risk / stability；形状来自 `CT-V3-M3-MONITOR-SHAPES`；既有运行期监控在 `pkg/strategy/monitor/monitor.go`（告警三态，不复用作退役状态机）；TCA / 归因归 analytics。
- **③ 要求**：① 每维成对计算并给 `actual_ref/hash` + `expected_ref/hash`；② 任一维缺输入 ⇒ 该维 `unavailable` 且不带数值，顶层 `coverage` 按设计 §6 三态；③ `snapshot_id` / `content_hash` 按契约 canonical 复算；④ 新增只读端点供 orchestration 调度取数；⑤ 不重算 TCA。
- **④ 约束与非目标**：不新建第二套指标；不把「没有实际成交」写成「实际=预期」；不物化第二写账；不改 analytics 冻结面。
- **⑤ 验收**：`TestActualVsExpectedFiveDimensions`（恰好 5 维、升序）；缺成交 / 缺基线用例分别落 `unavailable`；`go test ./pkg/backtest/... -count=1` 绿。破坏验证 3 条（缺成交当 0 / 缺基线当一致 / 失败静默 ok）。
- **⑥ 边界**：计算在本仓；调度入账归 orchestration；报告归 analytics。

**收口（2026-12-08，3f86de9）**

- **落地位置与实施选择**：契约 pin `v0.29.0 → v0.30.0`（`monitor/` 五维纯形状包，既有符号零改动；
  `tools/check_contract_pin.py` 实跑 GREEN，`AGENTS.md` §0 同批记账）。计算器**新建**
  `pkg/backtest/actual_vs_expected.go`（不是改写 `monitor_report.go`）：run 收尾汇总与「五维成对」
  是两份对象 —— 后者必须带两侧坐标与指纹（契约 `present` 的硬形状），而 `monitor_report` 只描述
  一次 run 自己的汇总；`Unavailable` 语义在那里延续、不另立词表。容差判定**不复制第二套**：
  `pkg/backtest/dualrun` 的私有 `withinTolerance` 导出为 `WithinTolerance`（M3a 调用点同步，
      既有 6 条 dualrun 用例保持全绿），计算器直接复用。数值按 canonical 量化到 ≤6 位小数
  （`QuantizeCanonical`），量化值同时进指标对 / `delta` / 容差判定。v1 **不产 `absent`**
  （core 没有「确认该维不该有」的判据；`fill_count=0` 这类事实走 `present` + 0）。
- **端点**：`cmd/paperday/monitor.go` 的 `POST /api/paper/actual-vs-expected`（只读：不落表、
  不调 `SavePaperEquity`、不推进日循环；路由与 `/run-day` 同一个鉴权 group）。actual 读
  `quant.paper_equity` 最新态（权益比 / 持仓票数 / 成交 0 / 峰值回撤 / `last_gap_days`），
  expected 读 `run.backtest_results` 的 `completed` 载荷（期末期初权益比 / `trades` 净多头数 /
  成交条数 / 峰谷回撤 / 未登记 `data_gap_skipped` 记 0）。spec 入口闸门抽成 `checkSpec`
  （run-day 与本端点共用，篡改指纹的 `spec_hash_mismatch` 不分叉），净多头规则抽成
  `netLongPositions`（run-day 组合推导与预期侧暴露计数共用）。
- **登记三处实施选择（供 T9 / T10 对齐）**：① 新增两条 core 自有域标签
  `tellurion.monitor.paper_equity_state/v1` 与 `tellurion.monitor.baseline_result/v1`
  （+`…baseline_result_payload/v1`）—— 设计 §5 表只列了快照两个标签，这两条是「侧信封」指纹，
  已在 `docs/SPEC.md` §8 登记；② expected 侧用的是**基线 run 自己的窗口**（不对齐监控周期）：
  forward paper 从基线期末往前跑，两侧周期本来就不同，对齐会变成伪造；③ `stability` 的预期侧
  只能表达「结果有没有登记 `data_gap_skipped`」（逐日缺口条数结果里没有），携带该 Code 时该指标缺。
- **未做 / 未验证**：无 DSN 时 `pkg/backtest` / `pkg/storage` 的既有库侧用例仍按基线红（不是本单引入）；
  本轮未跑 `-race`、未上真栈；端点尚未被 orchestration（T10）接线；无表 / 列 / DDL 变更；
  TCA / 归因未做（analytics T9）；`exposure` 是票数不是行业 / 风格暴露。
- **破坏验证（独立 worktree，3/3 转红后还原复绿）**：M1 把「没有权益状态」补 0 / 删掉「某侧读不到
  却带着取值」的拒绝 ⇒ `TestActualVsExpectedRejectsFabricatedValues` + `TestPaperdayActualVsExpectedMissingActualIsNotZero`
  红；M2 把预期侧读不到改成「等于实际」⇒ `TestPaperdayActualVsExpectedMissingBaselineIsUnavailable`
  三个子例红；M3 吞掉 `LoadPaperEquity` / `GetBacktestResult` 错误返回 200 ⇒
  `TestPaperdayActualVsExpectedStoreFailuresAre503` 两腿红。


### CORE-V3-M3-P0C-DRIFT-EVIDENCE · run 漂移证据坐标（core 计算）[P0] ✅ 2026-12-08

- **① 目标**：把 run 收尾已算出的确定性漂移结论（`TwoWindowDriftDetector`）做成可寻址证据（`ref + hash`），供 analytics 内容寻址漂移报告只渲染（M4 design §0.2 #5 / §4.0 #5；ADR-048 指标权威 = core）。
- **② 上下文**：`pkg/backtest/monitor_report.go` 的 `buildRunMonitorReport` 已用 `monitor.DriftDetector` 计算 `DriftSummary`；`GET /api/backtest/{id}/monitor` 会原样输出 `drift`。缺的是「结论 → 内容指纹 + 坐标」，导致 analytics `drift_evidence` 只能恒 `unavailable`。
- **③ 要求**：`DriftSummary` 增 `ref` / `hash`（additive）；`hash = canonical(available,detected,type,severity,statistic,message)`（域标签 `tellurion.monitor.drift_evidence/v1`），不覆盖 runID / 时间（同结论同 hash）；`available=false` 时 `ref`/`hash` 必须为空。
- **④ 约束与非目标**：不新建第二套漂移指标（复用既有检测器）；不改 `BacktestResponse` 冻结 DTO；不在 analytics 侧重算漂移。
- **⑤ 验收**：`TestBuildRunMonitorReport_DriftEvidenceCoordinates`（有结论有坐标 + 同结论同 hash + 没测无坐标）；`SKIP_DB_TESTS=1 go test ./pkg/backtest/... -count=1` 绿；破坏验证（把 `available=false` 也派生坐标 / hash 掺入时间）真红真还原。
- **⑥ 边界**：计算与坐标在本仓；漂移报告渲染归 analytics（M4 T5）；orchestration 不重算。
- **收口（2026-12-08）**：`pkg/backtest/monitor_report.go` 增加 `driftEvidenceCoordinates` / `driftEvidenceBody`；`state.DriftSummary` 增 `Ref`/`Hash`；`engine.go` 调 `buildRunMonitorReport` 传入 `state.ID`；`docs/openapi.yaml` 的 `/api/backtest/{id}/monitor` drift schema 同步。破坏验证已做（去掉 `available` 守卫 → 坐标护栏红 → 还原复绿）；真库腿本轮 `SKIP_DB_TESTS=1`，未跑。
- **既有红登记（非本单引入，`14c5430` 隔离复跑确认）**：P0-D 全量测试发现三条红，均与本单无关——① `cmd/analysis` 的 `TestV1ElementsReport`：`reports/v2/E-V44-3/` 已存在（`30cd26a` / `513c157`）但 `v1Elements()` 仍登记 `absent`；② `internal/repoguard` 的 `TestV2Evidence`：同一 `E-V44-3` 目录在 git 索引里但未进证据登记面（R-D）；③ `internal/repoguard` 的 `TestTasksSuspendedCensusMatchesLedgerLine`：`docs/TASKS.md` §八的挂起计数行没写该分区（实际 0 条）。修法分别归属 v1 五要素登记面（E-V44-3 究竟 present 还是 absent 待裁决）与 §八 census 行，不在 P0-C 范围。
  - **三条已收口（2026-12-08，M4 全面收口轮）**：① 裁决 = **继续 absent**（E-V44-3 自身 §6 写明 HTTP 真栈探针 `environment_failed`，`version_hash` 真栈非空未取得、`risk_rules_hash` 仍空 ⇒ 有报告 ≠ 真栈闭合），只把 `Missing` 的理由改成指向 `reports/v2/E-V44-3/real-stack.md` 并点明 `environment_failed`，判据同步加两条反向断言（要求理由点名 E-V44-3 与 `environment_failed`）；② 新增 `reports/v2/E-V44-3/mutation.log`（隔离 worktree 真做：删 `ValidateEngineVersionStamp` 守卫 ⇒ 三个退化标签子用例红 ⇒ 逐字节还原复绿，SHA256 `b3ce953c…4318fc` 前后一致）+ 登记 `reports/v2/COVERAGE.d/v3-m4-closure-identity.md`（`E-V44-3` 走 `[R]`，产物 + mutation.log 四要素齐）；③ §八 census 行补 `§八 0`（实际 0 条）。三条复跑均绿。

### CORE-V3-M3C-REVALIDATION-SOURCES · 再验证八类可观测源 [P1] ✅ 2026-12-08

- **① 目标**：为八类再验证触发提供可复核可观测源（数据快照 / 标签 / 定义 / 执行语义 / 漂移 / 成本容量 / 依赖升级 / 休眠重启），只供数不改状态（设计 §4.3、§8.4；D-5）。
- **② 上下文**：评估器与入账归 orchestration（`ORCH-V3-M3C-REVALIDATION`）；触发形状来自 `CT-V3-M3-LIFECYCLE-SHAPES`；漂移 / 成本容量源复用既有监控与 `pkg/marketimpact`。
- **③ 要求**：① 每类给出可观测端点或内部访问器，返回 `fired/not_fired/unavailable` + `source_ref`；② 读不到 ⇒ `unavailable` + reason，不得默认 `not_fired`；③ 源必须可复核（同输入两次 `source_ref` 与结论逐字相等）；④ 不调用任何迁移写入面。
- **④ 约束与非目标**：不自动降权 / 暂停 / 退役；不定义业务阈值策略（阈值归 orchestration 评估器配置，本仓只供原始观测）；不写 `strategy.*` / `risk.*`。
- **⑤ 验收**：八类各有正例 + 反例；`TestRevalidationSourcesDoNotChangeState`；破坏验证 3 条（读不到当未触发 / 观测值不稳定 / 源直接触发迁移）。
- **⑥ 边界**：供数在本仓；评估与事件归 orchestration；状态迁移归 strategy；报告归 analytics。

**施工记录（2026-12-08）**

- **端点**：`POST /api/paper/revalidation-sources`（`cmd/paperday/revalidation.go`，与 `run-day` 同 group 同鉴权）；纯计算在 `pkg/revalidation`（无 I/O、不读时钟，`observed_at` 注入）。契约正文见 `docs/SPEC.md` §9 / `docs/openapi.yaml`。
- **真观测（4 类）**：`snapshot_changed` = `quant.run_provenance` 最新行 `dataset_snapshot_hash`（新增只读 `GetLatestRunProvenance`）；`label_changed` = `pkg/domain.BuiltinFactorDefinitions` 目录指纹（名 + `VersionHash`，升序，域标签 `tellurion.revalidation.label_catalog/v1`）；`dependency_upgraded` = `backtest.EngineVersionStamp()` + 构建信息里的 `tellurion-contracts` 版本；`dormant_restart` = `baseline.last_activity_at` 与 `observed_at` 的间隔 > `dormant_after_days`，活动水位取 `quant.paper_equity` 最新 `updated_at`（新增只读 `LatestPaperActivity`）。
- **如实 `unavailable`（4 类，伪造源比缺口更糟）**：`definition_changed`（定义身份归 strategy）、`execution_semantics_changed`（core 只算不留 `shadow_spec_hash`，锁档经 `ShadowSpecSink` 交 orchestration，入参也不含 run 口径）、`drift_detected`（无按定义的滚动指标序列；v1 baseline 无 drift 字段）、`cost_capacity_invalid`（成本/容量口径随 `forwardpaper.Spec.cost_model_ref` 下发，core 无 registry）。前两类由 orchestration 用自己的源覆盖。
- **验收证据**：`go build ./...` / `go vet ./...` / `gofmt -l .` 全绿；`go test ./pkg/revalidation/... ./cmd/paperday/... -count=1` 通过（八类正反例表 + `TestRevalidationSourcesDoNotChangeState` + 同输入两次逐字相等 + 严格解码 400）；破坏验证 3 条均在独立 worktree 做（读不到改 `not_fired` ⇒ 红；`source_ref` 混入 map 序 ⇒ 幂等用例红；端点内写一次状态 ⇒ 只读用例红），还原后复跑绿。
- **封闭边界**：`dormant_restart` 的活动水位是**全局**的（core 无 definition → paper 映射），`fired` 判据是 baseline 记录的定义活动时刻距 `observed_at` 超阈值，水位只作旁证；无 `definition→paper` 映射是已登记边界。

### CORE-V3-M3-EXIT-E2E · M3b/M3c 负结论端到端腿（core 腿 T15a；docs 收口 T15b 另记）[P0] ✅ 2026-12-08（dea167d）

- **① 目标**：在 core 落「**策略 / 定义侧失败，但平台仍可用**」的端到端判据：八类再验证源与五维监控在缺输入时如实 `unavailable`，**不折成** present / not_fired / 0 / ok，且不 panic、不报错、不产生任何状态写（设计 §4.2 / §4.3 / §6 / §8.4 / §9.2 T8 / §9.3 T13 / §9.3 T15；D-4 / D-5）。
- **② 上下文**：纯计算腿已就位 —— `pkg/revalidation.Build`（八类源，零 I/O、不读时钟，`observed_at` 注入）、`pkg/backtest.BuildActualVsExpected`（五维成对，契约 `monitor.ActualVsExpected`）。M3a 的 `e2e/v3m3/dual_run_test.go` 已给出同包进程内 e2e 风格与 `event_kernel=absent` 的 `TestV3M3EventKernelAbsentIsDeclared`。契约形状：`tellurion-contracts/monitor`（`ActualVsExpected` / `Dimension` / `Coverage`）与 `dualrun.Dimension` 五值词表；wire 见 `docs/SPEC.md` §8 / §9。
- **③ 要求**：① 八类源全缺 ⇒ `sources` 恰好 8 条、顺序与 `revalidation.Kinds` 逐位一致、每条 `state=unavailable` 且 `Reason` 非空、`SourceRef` 为空，**不得**出现 `not_fired`；② 部分源可观测 + 定义侧失败 ⇒ 可比源按机械比较得 fired / not_fired（带坐标），`definition_changed` / `drift_detected` / `execution_semantics_changed` / `cost_capacity_invalid` 如实 unavailable，整体仍是合法响应（wire 严格解码通过）；③ M3b 五维：实际侧缺成交 / 预期侧缺基线 ⇒ 该维 `unavailable` + reason 且不带数值、顶层 `coverage=unavailable`（不得 complete / ok），其余四维照常 present + within / exceeded；缺维指标进 `unresolved`；④ 只读：链路入参无 interface / func / chan / unsafe 写注入点，同输入两次输出逐字节相等（含派生指纹）。
- **④ 约束与非目标（不做什么）**：**不改** `pkg/revalidation` 与 `pkg/backtest` 的实现语义（本单只加 e2e 与台账）；不新增依赖、不要求 PG / DSN / 网络；不复制 `cmd/paperday` 的 HTTP 面单测（那里已有 `TestRevalidationSourcesDoNotChangeState` / `TestPaperdayActualVsExpectedMissingActualIsNotZero`）；不重复 `event_kernel=absent` 判据；不把「某一维读不到」升格成「平台不可用」。
- **⑤ 验收（可机械执行）**：`go build ./...` / `go vet ./...` / `gofmt -l .`（必须空）；`go test ./e2e/v3m3/... -count=1` 全绿；`go test ./pkg/revalidation/... ./pkg/backtest/... -count=1` 绿（`pkg/backtest` 无 DSN 时 5 条库侧用例 fail-loud 属 HEAD 既有，`SKIP_DB_TESTS=1` 下全绿）。破坏验证 2 条（独立 worktree：`unavailable → not_fired` ⇒ 红；`unavailable` 抹掉 reason（只留结构）⇒ 红），逐字节还原 + SHA256 一致后复绿。
- **⑥ 边界**：本条只验计算链的负结论与只读性；HTTP 面 / 真栈 / 跨仓（orchestration 评估器、analytics 报告）不在本单。T15b（docs 收口：出口 4 条映射、看板、设计偏差回写）另记。

**完成记录（2026-12-08，core 腿 T15a，`dea167d`）**

- **落地位置**：`e2e/v3m3/revalidation_e2e_test.go`（进程内纯函数链路，零 DB / 零网络 / 零新依赖）。四条用例：`TestRevalidationAllSourcesMissingAreEightUnavailable`、`TestRevalidationPartialObservationsKeepPlatformUsable`、`TestActualVsExpectedNegativeConclusionDoesNotFoldToZero`（子例「实际侧缺成交」「预期侧缺基线」）、`TestV3M3ChainsWriteNoState`。
- **偏差（HTTP 面 vs 纯函数链路）**：`cmd/paperday` 是 `package main`，测试无法 import，故 HTTP 面走不通；只读端点侧行为已由 `cmd/paperday` 既有单测覆盖，本单不重复。e2e 因此选择纯函数链路，`TestV3M3ChainsWriteNoState` 用「入参类型无 interface / func / chan / unsafe」+「同输入两次逐字节相等」两道机械判据替代 store 计数（纯函数无 store 可注入）。
- **验收证据**：`go build ./...` / `go vet ./...` / `gofmt -l .` 全绿；`go test ./e2e/v3m3/... -count=1` → `ok tellurion/e2e/v3m3 0.059s`（含 M3a 六条 + 本单四条）；`go test ./pkg/revalidation/... -count=1` → ok；`pkg/backtest` 无 DSN 时 5 条库侧用例 fail-loud（`breaker_observer_db_test.go` ×3 / `provenance_db_test.go` / `turnover_recorder_db_test.go`，HEAD 既有），`SKIP_DB_TESTS=1` 下 `ok tellurion/pkg/backtest 11.596s`。
- **破坏验证（独立 worktree `..\wt-core-m3e2e` @ `dea167d`，2/2 红后逐字节还原）**：M1 在 `Build` 里把 `StateUnavailable` 折成 `StateNotFired` ⇒ `TestRevalidationAllSourcesMissingAreEightUnavailable` + `TestRevalidationPartialObservationsKeepPlatformUsable` 双红；M2 只留 `state=unavailable`、抹掉 `Reason`（结构在、理由没了，证明用例不是存在性检查）⇒ 两条用例红在「必须写明为什么读不到」。两次还原后 `revalidation.go` SHA256 = `F665BBEDDB004D4604DD53D7EA465156EEABD8AA07C497923BBD347C039A2516`（与改坏前逐字节一致）、`git status` 干净、`go test ./e2e/v3m3/` 复绿。
- **未做 / 未验证**：未上真栈（无 DSN）；未跑 `-race`；未跑 CI；未跨仓联调（orchestration 评估器 / analytics 报告）；未新增表 / 端点 / 契约字段。

## 九、V3.0 M4 施工单（2026-12-08，已授权）

### CORE-V3-M4-BASELINE-FALLBACK · 纯 Go 推理宿主骨架 + 确定性基线 + 回退 [P1] ✅ 2026-12-08

- **① 目标**：core 拥有「推理宿主骨架 + 确定性基线 + 回退」的**族类无关主干**：模型族未接 / 不可用 / 推理失败 / 校准或超差判定不可用 ⇒ 回确定性基线并留痕，**不静默保持上次输出、不用 0/默认值顶替**，推理失败不得让日循环伪造成功（设计 §1.2 / §5 / §8.3 / §9 / §10 T4 行；裁决 D-5）。
- **② 上下文**：五个形状已发版在 `tellurion-contracts@v0.32.0:model/`（`ModelArtifactRef` / `CalibrationRecord` / `ServingConfig` / `ModelEvaluation` / `FallbackPolicy` + `Validate` / 严格 `Parse*`）；本仓既有接入面 = `pkg/backtest`（`EngineOption` 装配式，`runBacktestInternal` 的 run 起点）与 `cmd/paperday`（`RunnerDeps` 窄接口依赖面 + `runDay`）。
- **③ 要求**：① `pkg/model` 提供 `Predictor` / `Validator` 端口、`Host.Decide`、确定性 `Baseline`、三条出口（model / fallback+baseline|reject|last_known_good）；② 装配判据 = 制品 / 策略 / 服务配置契约校验 + `artifact_hash` / `fallback_policy_ref` / 推理器制品三者互相一致 + `format` 含 `plugin` 即拒；③ 同输入两次 `CanonicalBytes()` 与 `Digest()` 逐字相等；④ 端口注入进 `pkg/backtest`（`WithModelDecider`，run 起点判一次）与 `cmd/paperday`（`RunnerDeps.Model`，本日推进前判一次）；⑤ 拒绝 ⇒ run 失败 / 503 `paper_model_unavailable` 且零状态写；⑥ 未接线 = no-op，行为与接线前逐字节一致。
- **④ 约束与非目标（不做什么）**：**不做 `plugin.Open`**（Windows 不支持 `-buildmode=plugin`）；**不实现任何具体模型族**（GBDT / DL / 生成式 / 路由 / 蒸馏 = 闸门选族后 Tier 2）；不改义 `asset.Definition` / `pkg/mining` / `PaperSession`；`event_kernel=absent` 不变；不写 `risk.risk_events`；不新增表 / DDL（本单零迁移）；模型分数**不进入**选股 / 下单热路径。
- **⑤ 验收**：`go build ./...` / `go vet ./...` / `gofmt -l .`（空）；`go test ./pkg/model/... ./cmd/paperday/... -count=1` 全绿、`pkg/backtest` 在 `SKIP_DB_TESTS=1` 下全绿（无 DSN 时 5 条库侧用例 fail-loud 属既有）；`make contracts-pin-check` 绿；破坏验证 3 条（独立 worktree：失败时静默保持上次输出 / 推理失败伪造成功 / 引入 plugin 加载路径）各有红后逐字节还原复绿。
- **⑥ 边界**：本单只落主干与回退语义；模型族的训练 / 校准 / 制品生产归 strategy，预注册对照与证据入账归 orchestration（`run_evidence(kind=model_evaluation)`），扣费后增量归 analytics。

**完成记录（2026-12-08）**

- **落地位置**：`pkg/model/{model,predictor,host}.go`（宿主 / 端口 / 基线 / 结论指纹）+ `pkg/model/host_test.go`；`pkg/backtest/model_decider.go`（`ModelDecider` 端口 + `WithModelDecider` + run 起点门）+ `pkg/backtest/model_decider_test.go`；`cmd/paperday/model.go`（`applyModelDecision`）+ `cmd/paperday/model_test.go`；结构护栏 `internal/repoguard/model_inference_boundary_test.go`（推理宿主无插件加载 + 端口必须接在 run 起点）。
- **语义**：`Decision.path ∈ {model, fallback}`、`cause ∈ {model_unavailable, inference_error, drift_exceeded}`、`action = on_unavailable | on_drift` 的实际取值（`baseline` / `reject` / `last_known_good:<64hex>`）。回退原因与结论指纹（域标签 `tellurion.core.model.inference.decision/v1`）逐次入日志（`model_path` / `model_cause` / `model_action` / `model_decision_digest`），供编排侧 `run_evidence` 复核。
- **D-5 的结构化保证**：`Host` 只有不可变装配，无「上一次输出」字段 ⇒ 「静默保持上次输出」不是纪律而是**不存在那条路径**；`last_known_good` 只在版本锚逐字匹配时交付，否则 `ErrFallbackUndeliverable`（不退化、不沿用）。
- **契约 pin**：`tellurion-contracts` `v0.30.0` → `v0.32.0`（只加 `model/` 一个包，既有符号零改动）；`make contracts-pin-check` 绿。
- **未做 / 未验证**：未上真栈 / 未跑 `-race` / 未跑 CI；`pkg/backtest` 库侧用例无 DSN，按仓内约定 `SKIP_DB_TESTS=1` 跑（未验证真库腿）；模型族实现与 `agent` / `strategy` / `orchestration` 侧接线不在本单。

### CORE-V3-M4-E2E · M4 回退语义与确定性端到端腿（T6 core 腿）[P1] ✅ 2026-12-08

- **① 目标**：在 core 落 M4 的端到端判据 —— 模型不可用 / 拒绝 / 超差时**回确定性基线且不伪造成功**，同输入两次逐字相等，负结论不得折成通过（设计 §8.3 / §9 / §10 T6 行 / §11 出口 4 条；裁决 D-5 / D-7）。
- **② 上下文**：`pkg/model` 已给出 `Host.Decide` 的三条出口（`PathModel` / `PathFallback`+`baseline|reject|last_known_good`）、`Baseline`、`Output` / `Decision` 的 canonical 字节与 digest；引擎侧端口在 `pkg/backtest/model_decider.go`（run 起点判一次）、日循环侧在 `cmd/paperday/model.go`（推进前判一次）。契约 `tellurion-contracts@v0.32.0:model/` 的 `ModelEvaluation`（四值裁决 + `Validate`）与 `FallbackPolicy`（闭集 `baseline` / `reject` / `last_known_good:<64hex>`）是判据形状。同包既有写法见 `e2e/v3m1/chain_test.go`、`e2e/v3m3/{dual_run,revalidation_e2e}_test.go`（进程内纯函数链路 + `event_kernel=absent` 守卫）。
- **③ 要求**：① `Predictor == nil` ⇒ `PathFallback` + `CauseModelUnavailable` + `Action=baseline`，产出与 `Baseline{}.Predict` **逐字相等**（不是 0、不是上次值）；② 同一 `Input` 连续两次 `Decide` 的 `Output` / `Decision` canonical 字节与 digest 逐字相等（含独立装配的第二实例）；③ `on_unavailable=reject` ⇒ `errors.Is(err, ErrRejected)` 且**零产出**（无假的模型输出、无 0 顶替、不记成 `PathModel`）；④ `unavailable` / `inconclusive` 的 `ModelEvaluation` 不得被当作 `passed`（形状合法但 `verdict != passed`；带增量 / 带指标 / 缺 reason 由 `Validate` 拒）；⑤ 有 `event_kernel=absent` 守卫；⑥ 正例腿：接上替身推理器可走到 `PathModel`，且与同输入的回退结论指纹不同（否则第 ① 条是空断言）。
- **④ 约束与非目标（不做什么）**：**不改生产代码**（`pkg/model` / `pkg/backtest` / `cmd/paperday` 零改动，无「为让测试通过」的分支）；不实现任何模型族；不 `plugin.Open`；不建第二套指标 / 第二本账 / 第二份 canonical；不新增表、端点、依赖；不要求 PG / DSN / 网络。
- **⑤ 验收（可机械执行）**：`go build ./...` / `go vet ./e2e/v3m4/...` / `gofmt -l e2e/v3m4`（空）全绿；`go test ./e2e/v3m4/... -count=1` 绿。破坏验证 2 条（独立 worktree：不可用路径标成 `PathModel` ⇒ 红；把 `unavailable` / `inconclusive` 当成 `passed`（弱化「可当作通过」门）⇒ 红），逐字节还原 + SHA256 一致后复绿。
- **⑥ 边界**：本条只验 core 侧回退语义与确定性；`run_evidence(kind=model_evaluation)` 入账归 orchestration、扣费后增量归 analytics、制品 / 生命周期归 strategy；HTTP 面 / 真栈 / 跨仓联调不在本单。

**完成记录（2026-12-08，T6 core 腿）**

- **落地位置**：`e2e/v3m4/model_fallback_e2e_test.go`（进程内链路，零 DB / 零网络 / 零新依赖）。用例：`TestV3M4ModelUnavailableFallsBackToBaseline`（①不可用回基线）、`TestV3M4DecisionIsByteIdenticalAcrossTwoRuns`（②同输入两次逐字相等）、`TestV3M4RejectPathProducesNothing`（③拒绝不产出）、`TestV3M4NegativeVerdictIsNotPassed`（④负结论不折成通过，含 `passed` 正例反证腿）、`TestV3M4EventKernelAbsentIsDeclared`（⑤`event_kernel=absent`）、`TestV3M4ModelPathIsDistinguishableFromBaseline`（⑥正例腿：两路结论指纹可分辨）。
- **出口映射（设计 §11 第 4 条「失败回确定性基线，不叠加复杂度」）**：`TestV3M4ModelUnavailableFallsBackToBaseline` + `TestNoSilentKeepLastOutput`（`pkg/model`）+ `TestV3M4RejectPathProducesNothing`；本单 commit 即该出口的 core 证据。
- **验收证据**：`go build ./...` 绿；`go vet ./e2e/v3m4/...` 无警告；`gofmt -l e2e/v3m4` 无输出；`go test ./e2e/v3m4/... -count=1` → `ok tellurion/e2e/v3m4 0.056s`（6 条用例 / 11 个子例）。
- **破坏验证（独立 worktree `..\wt-core-v3m4e2e` @ `8c1efc3`，2/2 红后逐字节还原）**：A「把存在当通过」= `pkg/model/host.go` 的 `fallback()` 里 `Path: PathFallback` 改成 `PathModel` ⇒ `EXIT=1`，`TestV3M4ModelUnavailableFallsBackToBaseline` / `TestV3M4RejectPathProducesNothing` / `TestV3M4ModelPathIsDistinguishableFromBaseline` 红；还原后 `host.go` SHA256 = `6A3FE71D4873C4509EED90773E19BA1771BFF77A44C6F12DDED8CDAFE8E04CCD`（与改坏前一致）、复绿。B「未跑写通过」= 把「可当作通过」判据弱化成 `verdict != ""`（`unavailable` / `inconclusive` 也算 passed）⇒ `EXIT=1`，`TestV3M4NegativeVerdictIsNotPassed` 的 `unavailable` / `inconclusive` 两条子例红；还原后测试文件 SHA256 = `B33044B690F04A314AD573BEFC7EF393B2B3EF8B4EF4B7F01EF86F03B0D40719`、复绿；worktree 已删除，主树 `git status` 仅剩本单新增目录。
- **未做 / 未验证**：未上真栈（无 DSN）；未跑 `-race`；未跑 CI；未跨仓联调（orchestration 证据入账 / analytics 增量报告 / strategy 制品与生命周期）；未新增表 / 端点 / 契约字段。设计偏差：无（`cmd/paperday` 是 `package main` 不可 import，故引擎 / 日循环接线仍由既有单测与 `internal/repoguard/model_inference_boundary_test.go` 覆盖，本单不重复）。

### CORE-V3-M4-MODEL-WIRING · M4 T4 生产接入（配置 → 宿主 → 引擎 / 日循环）[P1] ✅ 2026-12-08

- **① 目标**：把已落地的推理宿主真正接进生产装配 —— 配置可启用、引擎在 run 起点判一次模型路径、`cmd/paperday` 在推进前判一次；未启用时行为与接线前**逐字节一致**（设计 §10 T4「`pkg/backtest` / `cmd/paperday` 接入」；裁决 D-5）。
- **② 上下文**：宿主与端口已就位（`pkg/model` 的 `NewHost` / `Config`；`pkg/backtest` 的 `ModelDecider` + `WithModelDecider` + `decideModelAtRunStart`；`cmd/paperday` 的 `RunnerDeps.Model`）。缺口在装配：`pkg/bootstrap.BuildBacktestEngine`、`cmd/analysis`（`assembleKernel` → `wiring.StrategyRuntimeDeps` → `StrategyRuntimeModule.Init`、`main.go` 的 walk-forward `newEngine`）、`cmd/paperday.main` 之前都没有构造 / 注入宿主（传 nil）。
- **③ 要求**：① `pkg/bootstrap` 新增 `LoadModelHost(v, logger)` 与 `BindModelEnv(v)`：读 `model.*` 原始字段 → 现算 `artifact_hash` / `content_hash` / `serving_id` / `fallback_policy_ref` → `model.NewHost`；未启用返回 `(nil, nil)`；半配置、字段非法、`format` 含 `plugin` 一律返回 error（fail-closed）。② `Engine.SetModelDecider` 与 `WithModelDecider` 同源。③ 四处装配接线：`BuildBacktestEngine`、strategy-runtime 模块 Init、walk-forward 窗口工厂、paperday `buildServer`；`nil` 不注入（typed-nil 会把「未启用」改写成「启用且每次报错」）。④ `modelDecisionInput` 遇空 `stock_pool` 返回跳过信号（记 Warn、跑基线），不打断常规 run。⑤ 配置示例以注释态写入 `config/analysis-service.yaml`。
- **④ 约束与非目标（不做什么）**：不实现任何模型族（`Predictor` 恒 nil）；不新增表 / DDL / 依赖；不改 `pkg/model` 与 `cmd/paperday` 的判定语义；不改 `RunSpec` / `ResultSpec` 冻结面（结论指纹仍只进日志，证据归 orchestration `run_evidence`）。
- **⑤ 验收（可机械执行）**：`go build ./...` / `go vet ./...` / `gofmt -l .`（空）；`pkg/bootstrap` 新增五条用例（未启用 nil / 半配置拒 / 字段非法拒 / plugin 格式拒 / 启用后回基线且指纹稳定）；`pkg/backtest` 新增「空票池跳过」用例；`go test ./... -count=1 -race` 带 `TEST_DATABASE_DSN` 全绿。破坏验证 2 条（独立 worktree：删「空票池跳过」⇒ 红；派生 `serving_id` 不回填 ⇒ 红）。
- **⑥ 边界**：本单只做 core 侧生产接线与判据；模型制品 / 训练 / 校准归 strategy，证据入账与预注册对照归 orchestration，扣费后增量归 analytics。

**完成记录（2026-12-08）**

- **落地位置**：`pkg/bootstrap/model.go`（`LoadModelHost` / `BindModelEnv` / 键闭集）+ `pkg/bootstrap/model_test.go`（5 条）；`pkg/backtest/model_decider.go`（`SetModelDecider` + 空票池跳过）+ `model_decider_test.go`（`TestDecideModelAtRunStartSkipsEmptyStockPool`）；`pkg/backtest/options.go`（`WithModelDecider` 改调 `SetModelDecider`）；`pkg/bootstrap/engine.go`、`cmd/analysis/kernel_wiring.go`、`cmd/analysis/wiring/modules_analysis.go`、`cmd/analysis/main.go`、`cmd/paperday/main.go`（四处装配 + env-only 宿主）；`config/analysis-service.yaml`（注释态 `model:` 示例）。
- **派生字段纪律**：`artifact_hash` / `content_hash` / `serving_id` / `fallback_policy_ref` **不进配置**，由内容现算并经契约 `Validate` 复算 —— 配置里自报 hash 会直接被拒。
- **验收证据**：`go build ./...` / `go vet ./...` / `gofmt -l pkg cmd internal` 全绿；`TEST_DATABASE_DSN=…/tellurion_core_m4_test go test ./pkg/bootstrap/... ./pkg/backtest/... ./cmd/paperday/... ./cmd/worker/... ./internal/repoguard/... ./cmd/analysis/... -count=1` 全绿（含 DB 腿）；全量 `go test ./... -count=1 -race`（同 DSN）`EXIT=0`。
- **破坏验证（独立 worktree `%TEMP%\wt-model-skip`，2/2 红后逐字节还原）**：M1 删 `decideModelAtRunStart` 的「空票池跳过」分支 ⇒ `TestDecideModelAtRunStartSkipsEmptyStockPool` 红（「空票池不得产生推理调用，实际 1 次」）；M2 `serving.ServingID` 不回填 ⇒ `TestLoadModelHostFallsBackToBaseline` 红（「serving_id 必填」）。还原后 `pkg/bootstrap/model.go` SHA256 = `545BDC4799C790078BCACEBC21DC19BA7328FFD2A2CE7F5B1FF0A788C2101BDF`、`pkg/backtest/model_decider.go` SHA256 = `1791D07928EC0C696F0465A6A8BC219A36D6812099D3273C827E7D17B6385138`（与改坏前一致），复跑绿，worktree 已删除。
- **未做 / 未验证**：未上真栈（无隔离栈 + 无模型制品，交接条件不变）；未跑 CI；未跨仓联调；真启用 `model.enabled=true` 的部署仍需一个真实制品（今天只有基线可执行，启动日志会 WARN 说明）。

### X-QA-HOMELAB-FOLLOWUPS · QA 集群（Ubuntu + k3s，GitOps/Terraform）收尾项 [P2] ⏸ 2026-12-11

- **① 目标**：把 homelab QA 环境（`192.168.0.102` 单节点 k3s、`rx-dev-s/k8s-gitops` + `rx-dev-s/homelab-terraform`）当前**已知但未收口**的运维与验证缺口逐项记账，每项都有可机械判定的完成条件；不把「零件齐了」当成「通电路了」。
- **② 上下文**：QA 栈已跑通（11 个工作负载 Running，同步 / 异步回测 200，`e2e/tests` 9/9 PASS）。以下缺口都是 2026-12-11 试点中观察到的真实状态，不是推测：① `GITOPS_PAT` 是带过期时间的 PAT，过期后 8 个仓的 `deploy-qa.yml` 会在「Update Manifest and Push」步失败，而镜像其实已推成功（症状是清单停在旧 tag，容易误判成 ArgoCD 坏了）；② `homelab-terraform` 用 `local` backend，state 在 `/home/ruoxi/tf-state/homelab.tfstate`，无锁（靠 workflow `concurrency` 串行）、无备份；③ PostgreSQL 数据只在 `postgres-0` 的 local-path PVC 上，单节点、无备份；④ `QA_E2E_ADMIN_TOKEN`（role=admin）长期驻留在 `qa-app-secrets`；⑤ ai-service 只验过 `/healthz`，四族 AI 路由（core 纯反代）未做业务级验证；⑥ analytics 只验过 `/healthz`，对已完成 run 的指标读取链路未做业务级验证；⑦ UI（`tellurion-ui`）的 nginx 把 `/api` 反代到 `analysis-service:8085`，集群里该名字必须可解析（现有 Service 名是 `analysis-service-svc`），且同源链路未验收。
- **③ 要求**：① 建立 PAT 到期提醒，或换 Deploy Key / GitHub App 这类不随个人账号过期的凭证；且 `GITOPS_PAT` 失效时 CI 必须**显式红**，不能「镜像推成功、清单没改」；② 给 tfstate 加定期备份（含一次恢复演练记录）；③ 给 postgres 加定时 `pg_dump`（落到非 PVC 路径或外部存储），含一次恢复演练；④ 决定 `QA_E2E_ADMIN_TOKEN` 去留——要么改为跑 e2e 时临时 mint（不进长期 secret），要么在风险登记里明确接受；⑤ ai-service 至少一条真实路由的端到端判据（请求 → 上游反代 → 响应形状）；⑥ analytics 对已完成 run 的指标读取与 core 同源核对；⑦ UI 部署后补「nginx `/api` → `analysis-service:8085`」同源链路验收（页面 200 + 一次真实 `/api` 调用 200）。
- **④ 约束与非目标（不做什么）**：不改 QA 的 GitOps 形态（ArgoCD 仍是唯一同步入口，禁止手工 `kubectl edit/patch`）；不新建第二套 registry / 第二份清单真相；不为收尾引入付费服务；不写「只跑一次、坏了没人知道」的备份脚本——每项都必须有可判定的检查。
- **⑤ 验收（可机械执行）**：① 让 `GITOPS_PAT` 失效后跑一次 `deploy-qa.yml`，期望「Update Manifest」步红且日志点名 token 失效（或换凭证后连跑 3 次绿）；② `ls /home/ruoxi/tf-state/backups/` 有按日文件，且从备份 `terraform plan` 无 drift；③ `pg_dump` 产物存在且 `pg_restore --list` 能读出表；④ `kubectl -n qa get secret qa-app-secrets -o jsonpath='{.data}'` 不再含长期 admin token，或风险条目有明确接受记录；⑤/⑥/⑦ 各一条真实 HTTP 判据（200 + 关键字段），**不是** healthz。
- **⑥ 边界**：本单只登记与收口 QA homelab 的运维 / 验证缺口；业务功能缺陷、core / agent 代码改动、跨仓契约变更不在本单（各自立单）。

## 维护本文件

- 新增 task 必须按 [AGENTS.md §8.5](../AGENTS.md) 写全六字段；**六字段里必须显式引用冻结契约的路径与节号**（本代 wave-0 的冻结文本在 `docs/design/qt-decoupling/p0-round2-review.md` §8、`p0-remediation-design.md`、`adr-029-amendment-host-api-v2.md`）。
- 完成即标 ✅（附日期）并移入 `archive/`；本文件只留未完成项。换代时整篇加时间戳归档（`archive/TASKS-YYYY-MM-DD-archived.md`），旧代正文不改写。
- **派工前必须先证伪工单前提**（读码核对 → 不符就停下回报 + 给拆法，不硬做、不扩范围）。
- **执行顺序（偏序，非全序；refactor-plan-review M4）**：硬链 **S-1(QT-60 ✅) → QT-61 → S0（QT-06 → QT-18 → QT-08）→ W0 → S1(QT-05)**；S2 段（QT-17 → QT-07 → QT-19 → QT-09）须在 W0 + QT-05 全绿后；**W1 不依赖 S2**——W0 后即可开工，且 **仅 QT-17 可与 W1 并行**（QT-07/09/19 不与 W1 抢档）；W2 在 W1 后、W3 在 W2 后。同波次内撞文件的按 QT 序号串行，一单一 commit。**W0 完成前不开 W1 的代码单**——否则 artifact 与基准都要重做。
- **冻结 schema 变更评审（硬规则；refactor-plan-review H1）**：凡触碰 `ResultSpec` / `RunSpec` / `SignalSpec` / `docs/SPEC.md` 冻结字段的单，六字段内必须列「**schema 变更评审项 + 需同步更新的 SPEC 节号**」，并按固定顺序执行：**先触发合规测试红 → 更新 SPEC 文本 → 走正式变更评审记录 → 才许合入**；未列评审项的单一律不得改冻结面（含「顺手加一列/加一字段」）。
- **合入门禁（硬约束，不是建议）**：⓪ ~~QT-60 未完成前 QT-06 不得开工~~ → **已满足（QT-60 于 2026-10-20 完成）**，tag 现在可以打在新仓；新增 ⓪' **QT-61 的「gofmt + doc-links」两项绿之前，QT-06 的「两仓 CI 绿」验收不可达**——要么先做 QT-61，要么把 QT-06 验收改成「本次改动相关的 job 绿 + 其余 known-fail 登记」；① **QT-18 未合入 main 前，QT-01 不得合入**——第一个 breaking 就在 QT-01 的 abi v2，护栏不在就会漏；② QT-05 未合入前，QT-07 不得开工；③ QT-07/QT-09 未绿前，不得在任何仓新增跨仓 `replace`（D29 §9 C1）。
- **新需求优先于存量未完成任务**；与旧任务重叠的可合并或直接删除，跨仓迁移的任务条目保留可追溯指针。
- 归档文件的状态标记若与自身完成记录矛盾，**只在文件头加订正说明**，条目正文与标题的历史措辞不改写。
