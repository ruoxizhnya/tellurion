---
status: evergreen
last-verified: 2026-11-30
verified-by: 2026-11-30 文档复核（1.x 退役口径清理：factor_cache 历史 DDL 与同名澄清 / pkg-data·pkg-tools·pkg-validation 改指现 owner / research 与 k8s 退役标注；仅文档复核，未重验代码现状）；此前：factor_cache 历史 DDL / 因子归属 / 空态语义标注（2026-11-30）；AUD-30 定位校准 + AUD-41 `## Configuration` 整段订正（2026-09-22）；其余段落沿用 2026-09-16 代码审查；QT-05 B3 契约迁移路径对拍（2026-10-23）
---

# Quant Trading System - System Specification

> **Version:** 1.6.0 (AI 实验员实验室 — ADR-023 / ADR-024)
> **Owner:** 龙少 (Longshao) — AI Assistant
> **Related:** [PRODUCT.md](PRODUCT.md) (top-level), [VISION.md](VISION.md) (design), [ARCHITECTURE.md](ARCHITECTURE.md) (layout), [TEST.md](TEST.md) (quality)
>
> **任务号指针（DATA-xx，2026-10-21 补）**：本文引用的 DATA-xx 工单（DATA-01/02/03/05/06/07/08/09/10/11/12/13）
> 均已 ✅ 完成并按「完成即归档」入
> [archive/TASKS-2026-10-16-archived.md](archive/TASKS-2026-10-16-archived.md)——
> DATA-01 :311、DATA-02 :483、DATA-03 :513、DATA-05 :578、DATA-07 :696、DATA-11 :722、
> DATA-12 :762、DATA-13 :788、DATA-08 :809、DATA-10 :842、DATA-09 :881、DATA-06 :914。
> ✅ **DATA-04 已消歧（2026-10-21，SPEC-R-03）**：活台账中的「空集合编码 `null`/`[]`」单已换号为
> **DATA-14**；本文所有「DATA-04」引述的均是已归档的「成交量单位统一」单（同文件 :553），归档旧单不改。
>
> **Changelog v1.3 (Migration):**
> - 添加标准元数据头部（Status, Owner, Related）
> - 标注未实现服务 (Risk/Execution) 为 "Planned"
> - 统一 Strategy Interface 为实际代码签名
> - 添加文档导航链接
>
> **Changelog v1.4.1 (Documentation Sync, ODR-012, 2026-06-08 + 2026-06-10 P1 follow-up):**
> - CR-11: Data Source Management endpoints moved from AI Research section
>   to Analysis Service section (matches handlers_datasource.go)
> - CR-12: Backtest endpoints documented with `/api/backtest/*` prefix;
>   legacy `/backtest/*` aliases added as redirect section
> - CR-13: Data Service endpoints expanded to include registry views and
>   the multi-source sync routes (sync/ohlcv, sync/fundamental, etc.)
> - CR-16: AI Pipeline endpoints updated to `/pipeline/*` (not `/api/pipeline/*`)
> - Added `mode: 'sync'|'async'` discriminator note for backtest client
> - CR-29 (2026-06-10): Added 4 sections to Analysis Service API
>   (Batch Backtest, Walk-Forward, Data Source Management, Factor Analysis)
>   and the `/api`-prefixed Data Proxy variants
> - CR-33 (2026-06-10): `Signal` → `domain.Signal` consistency in Vision/SPEC
>
> **Changelog v1.6.1 (§Configuration 整段订正, AUD-41, 2026-09-22):**
> - `## Configuration` 段此前是一份**设计草图** —— 描述了一个并不存在的
>   `config/global.yaml`，且键名与实际不符（`database.name` / `redis.host|port|password` /
>   `app.env` / `services.*.port` 全无读取点）。现已改为**如实描述**：三份真实配置
>   文件及其定位方式、键名 → env 名规则、主要配置段导航、`${...}` 禁令、
>   策略 YAML 的真实 schema
> - 该段还描述了另一个**不存在**的文件 `config/strategies/value_momentum.yaml`
>   —— `value_momentum` 实际是 Go 实现 `pkg/strategy/examples/value_momentum.go`。
>   已改为 `pkg/ai/yaml.Config` 的真实 schema + `LoadStrategy` 的加载条件
> - `tools/check_doc_links.py` 新增第二项检查：文档里引用的 `config/` · `deploy/`
>   路径必须存在（按仓库根**或文档自身目录**解析）。这类引用**不是 Markdown 链接**，
>   原检查看不见它 —— 这正是本段能烂掉而无人发现的原因
>
> **Changelog v1.6.0 (定位校准到 ADR-023/024, AUD-30, 2026-09-22):**
> - 顶层定位从 ADR-022（Proposed，**从未实施**，已被 ADR-023 取代）切到
>   [ADR-023](adr/adr-023-ai-experimenter-lab.md)（AI 实验员 + 人类监督者实验室）
> - §Unified Research Platform → **§AI 实验员实验室**：四层（L0-L3）改为 ADR-023 的
>   三层（**L1 数据 / L2 能力 / L3 AI 编排**）；「双对等工作面 + 飞轮闭环」取消，
>   EquityDeep 降为 L1 数据底座；新增验证器链（5 确定性 + 1 因果）与
>   「**可校准，不是准确**」目标
> - 新增 §策略执行载体（ADR-024）：执行载体是 YAML → `ExpressionStrategy`，
>   LLM 生成的 Go 代码只是 artifact（不加载、不执行），不做 `plugin.Open`
>   （2026-12-10 口径订正：不**原生**加载；源码是 wasm 台阶的源语言，见 §策略执行载体）
> - 保留 ADR-022 中**经 ADR-023 明确承接**的三件事：单一数据面、内容坐标证据、
>   按数据性质分区（A-E）
> - ⚠️ **层号已改**：旧版用 ADR-022 的 `L0 = 数据面`；ADR-023 是 `L1 = 数据层`。
>   本文件与 `docs/archive/` 旧任务号中的「L0」一律读作 **L1**
>
> **Changelog v1.5.0 (Unified Research Platform, ADR-022, 2026-09-15):**
> - 新增 §Unified Research Platform：四层架构（L0-L3）、双对等工作面、数据归属（A-E 分区）
> - 新增 Evidence API 规格草案（`GET /api/evidence/{content_hash}`，Proposed 未实现）
> - 顶层定位变更：Quant Lab 降维为共享底座，EquityDeep 升级为工作面 1 — 见 [PRODUCT.md](PRODUCT.md)
> - 关联文档新增 [PRODUCT.md](PRODUCT.md)（顶层 canonical，优先级高于本文件）

> **Changelog v1.6.2（1.x 退役口径清理，2026-11-30；仅文档）：**
> - 逐处标注 v2.0 下已退役对象的旧口径，历史记录保留但显式标「历史 / 历史取证口径」：
>   `public.factor_cache`（`CORE-FACTOR-CACHE-RETIRE` / Migration 066，含 D5 步骤 9 与
>   `pkg/backtest/cache/factor_cache.go` 同名澄清）、`pkg/data` / `cmd/data`
>   （`SVC-CORE-DATA-RETIRE`，2026-11-08）、`pkg/validation` / `pkg/tools`
>   （2026-10-09 AI 拆仓）、`research.*` schema（数据归属 E 行）、compose ↔ k8s 检查
>   （`CORE-K8S-EXIT`）。
> - 处置原则：**路径改口径**（指向现 owner，如 `tellurion-agent:pkg/ai/...`）/
>   **整节加历史 banner**（规范层 / 因子定义 / D4 / D5 / Data Layer / Tools API 六节）/
>   **行内标历史**（D5 步骤 9、ETL 白名单归零说明）。逐条判定表见该次 commit message。
> - 未改任何代码；`tools/check_doc_links.py` 与 `internal/repoguard` 文档腿复跑绿。

---

## Overview

A production-grade quantitative trading system targeting A-share markets with market-agnostic core services. The system implements a microservices architecture with hot-swappable multi-factor strategies, dynamic risk management, and comprehensive backtesting capabilities.

**Phase 2.5 Changes:**
- Unified error handling: `pkg/errors` with structured error codes (ErrorCode, AppError)
- ATR StopLoss: Market regime-adaptive stop loss (bull/bear/sideways multipliers)
- Strategy interface finalized: Configure(), Weight(), GenerateSignals(), Cleanup()
- Signal type enhanced: Direction enum, Factors map, Metadata map
- Test coverage: 55+ unit tests across core packages

**Phase 4 Changes (AI-Native Evolution):**
- AI Research Service (port 8086): Factor discovery, strategy generation, optimization
- Execution Service abstraction: BacktestExecutionService with pluggable slippage models
- Paper Trading API: Full order lifecycle management with simulated broker
- AI Components: FactorLab, StrategyWorkshop, EvolutionObs, GenealogyTree, FitnessChart
- Gene Pool: Factor and strategy gene pool with PostgreSQL persistence
- Metrics: IC/RankIC calculator, Turnover calculator

> ⚠️ **上表是 Phase 4 的「历史交付清单」，不是现状**（2026-09-22 复核）：
> `:8086` AI Research Service **已删除**（2026-09-18，P2-5）；
> `/api/paper/*` Paper Trading API **已删除**（AUD-19 —— 而且它**从未挂载过**，
> 前端页面打开就是 404）；前端 AI Components（FactorLab / StrategyWorkshop /
> EvolutionObs / GenealogyTree / FitnessChart）**已删除**（ODR-045）；
> Gene Pool 端点全仓零注册。**现行状态以下面的 Microservices 一节为准。**
- Search: TPE Bayesian optimization, Genetic Algorithm, Walk-Forward validation
- Drift Detection: Mean shift, variance shift, distribution shift detection
- Evolution: Population management with selection, crossover, mutation operators

---

## Architecture Principles

1. **Market-Agnostic Core**: Core services (strategy, risk, execution, analysis) operate on abstract interfaces, making them reusable across markets (A-share, US equities, crypto, etc.)
2. **A-Share Specifics**: Data layer and some configurations are A-share specific (tushare.pro, Chinese market conventions)
3. **Declarative Strategies**: Strategies are defined via YAML configuration, loaded dynamically at runtime
4. **Hot-Swap Capability**: Strategies can be loaded, replaced, and unloaded without service restart

---

## AI 实验员实验室（ADR-023 / ADR-024）

> **Status**: Accepted — 顶层定义已落盘，实现按阶段推进。
> **Canonical 定义**: [PRODUCT.md](PRODUCT.md)（顶层产品）→ [ADR-023](adr/adr-023-ai-experimenter-lab.md)（架构决策）。
> 本节仅摘录对 API/数据模型有约束力的部分；冲突时以 PRODUCT.md / ADR-023 为准。
>
> ⚠️ **本节上一版按 [ADR-022](archive/superseded-adr/adr-022-unified-research-platform.md)
> 陈述**（四层 L0-L3 / 双对等工作面 / 飞轮闭环）—— 该 ADR 在 Proposed 期间即被
> ADR-023 取代、**从未实施**（见 [ADR.md](ADR.md) 索引）。ADR-023 明确保留了
> ADR-022 中方向正确的三件事：**单一数据面、内容坐标证据、按数据性质分区**，
> 下面照录；被否掉的是「两个对等工作面 + 飞轮闭环」。
>
> ⚠️ **层号变了，别照抄旧文**：ADR-022 用 `L0 = 数据面`，ADR-023 用
> **`L1 = 数据层`**。本文件及 `docs/archive/` 里旧任务号中的「L0」一律读作
> **L1 数据层**（例：原「L0-1 单一摄取门」= 现在的 L1 摄取门）。

### 三角色

| 角色 | 谁 | 职责 |
|---|---|---|
| **实验室主任** | 人（用户） | 给方向、批阅、拍板。**不操作仪器** |
| **AI 实验员** | Hermes agent | **操作底座**：挖因子、调系数、跑回测、看结果、决定下一步 |
| **验证器**（validation subagent） | 验证方 | **主动证伪**；被调用、不自主循环；输出概率估计 + 质疑清单 |

**AI 是操作员，不是生成器。** 底座是仪器，已存在且可用；缺的是「操作它的人」和「看见他在干什么的窗」。

### 三层模型（L1-L3，编排者唯一）

```
L3  AI 编排层    AI 实验员（唯一编排者，会循环） · 因果审查（被调用，不循环）   ← 唯一需要人在环
L2  能力层       [MCP Tool Bridge] → 因子计算 | 回测 | 产业链查询 | 证据查询 | 验证器链×5   ← 禁止 AI 直接摸数据
L1  数据层       行情 | 财务 | 产业链图谱 | 研究洞察 | 实验日志
```

对 API 的约束：

- **分界线是「能否无人值守」**，不是「静态 vs 动态」。L1/L2 给定输入必有确定输出、
  可自动测试；L3 会失败，必须可监督。
- **能力层存在的意义是拦住 AI 直接读库/读文件。** 现状仍有违反
  （`tellurion-agent:pkg/ai/tools/builtin/research_tool.go` 直接 `os.ReadFile` 读 vault），须收敛。
- **编排者只有一个**：禁止 EquityDeep 成为第二个 agent。直接后果是
  **不存在「EquityDeep 自己的工作流端点」** —— 它没有独立编排，只有被调用的查询面。
- **验证器不是第二个编排者**：它是被调用的（输入一份提案 → 运行一次 → 输出
  概率 + 质疑清单 → 结束），因此它的 API 形态是**同步的、无会话状态的**。
  **拒绝多 agent 投票与 arbitrator 仲裁**（错误相关会放大偏差；仲裁层不可解释）。

### 验证器链：5 个确定性 + 1 个因果

| 维度 | 性质 | 归属 | 内容 |
|---|---|---|---|
| 统计 / 经济 / 稳健 / 偏差 / 冗余 | 确定性 | **L2** | 多重检验校正 / 净收益（费·滑·冲击）/ 参数敏感度与分组 / 前视·幸存者·复权 / 与已有策略相关性 |
| **因果** | 需语义理解 | **L3** | 讲得出它为什么有效吗 |

> **六个维度里五个是纯计算，不需要 LLM。** 因此验证器实现于
> `tellurion-agent:pkg/ai/validation`（2026-10-09 起随 AI 层拆仓，**本仓无此包**），
> 入口 `ValidateProposal`；只有「因果」一项需要模型（`AttachCausal` 事后补）。

**信息隔离（这是 API 契约的一部分）**：

| | 挖掘 agent | 验证器 |
|---|---|---|
| 能看到 | 训练期数据 + 全部工具 | **保留期数据** + 提案 + **完整实验日志** |
| 看不到 | 保留期数据（防偷看） | 挖掘 agent 的推理过程（防锚定） |
| 输出 | 候选 + 因果来源 | **概率估计 + 质疑清单**（不是通过/不通过） |

两条不能破的实现约束：**给验证器 LLM 的请求不含回测结果**（`blind.Result = nil`
物理剜掉 —— 知道答案后的「预测」只是复述）；**没查就说没查**（未评估的维度进
`Unassessed`，绝不拿剩下几维凑一个完整的数字）。

### EquityDeep：从「工作面」降为数据底座

| 块 | 性质 | 归属 | 能否当因子 |
|---|---|---|---|
| **① 产业链图谱** | 公司-环节归属、上下游映射、传导指标 | L1 数据层，与行情/财务并列 | **能** |
| **② 研究洞察** | 「为什么值得关注」的自然语言 | L1，供 AI 生成假设时检索 | 不能 |

- 纵向深度研究从「**研究的前置步骤**」变为「**被异常触发的按需动作**」——
  不再要求验证一个想法前先给几十家公司各写完整档案。
- 产业链数据最有价值的形态是**传导信号**（上游涨价 → 下游毛利受压），而非行业标签。
- 每个因子增加 `hypothesis_source` 字段：**从产业链假设出发挖出的因子天然带因果
  解释**，这解决「AI 挖的因子不敢用」问题。

### 目标：可校准，不是准确

系统输出「未来有效的概率 X%」，考核指标是**校准误差**（声称 60% 的应实际命中
50–70%），而非推荐准确率。理由：校准良好的信心才能用于配仓位；不准却表现得有
把握会导致重仓受伤。

### 数据归属（A-E 分区，不重复存储）

| 类别 | 内容 | 唯一权威位置 | 其他侧副本 |
|---|---|---|---|
| A | 原始源响应 | PG `ingest.raw`（`content_hash` 唯一键） | ❌ 仅持 `content_hash` |
| B | 规范化数据（OHLCV / 财报 / 日历 / 公司行为） | PG `market.*` | ❌ 只读证据 API |
| C | 派生计算结果（因子 / 回测 / IC） | PG `quant.*`；因子值按 ADR-037 D2 在 run setup 按需求值、物化到 run 级内存（`public.factor_cache` 已于 `CORE-FACTOR-CACHE-RETIRE` 删除，不得重建） | ❌ 只读计算 API |
| D | 研究叙事（人的判断） | **Vault markdown**（事实源） | — |
| E | 研究结构化状态 | **已退役**：`research.*` schema 不再由本仓建表，结构化状态唯一权威在 D（vault markdown） | — |

> **跨仓只读表依赖清单（QT-82 裁决 ①a，2026-11-10；待主任追认）**
>
> `SVC-CORE-DATA-RETIRE` 之后，`market.*` 的 **DDL owner = `tellurion-data`**
> （`tellurion-data:internal/schema/market.go`），本仓生产迁移里不再建这些表。
> core 仍有**只读**依赖的表只有四张，且都只出现在下列位置（**2026-12-08 起
> 全部带 `market.` 显式限定**：本仓不设 `search_path`，裸名会落到 `public`，
> 而部署库里 `public.ohlcv_daily_qfq` 是 D4 搬迁留下的空壳（实测 0 行）、真数据在
> `market.*`——裸名查询不报错，只静默返回空 bar）。
>
> | 表 | core 读它的位置 | 为什么仍直读 PG（而不是走 data-service HTTP） |
> |---|---|---|
> | `market.ohlcv_daily_qfq` | `pkg/marketdata/router.go`（1d）、`cmd/dualrun`（对齐门禁） | 回测取数主路径；本仓 `migrations/00000002` 仍保留该表 DDL（历史基线，本轮不动） |
> | `market.ohlcv_minute` | `pkg/marketdata/router.go`（1m / 15m 聚合） | 分钟线是日内 warm-up 的高频输入；`tellurion-data` 的硬边界禁止「逐 bar / 逐笔的远程取数」，内网直读 PG 是唯一符合延迟预算的路径 |
> | `market.stock_sector_map` | `pkg/expression` 的字段可用性探测（`sector`） | 同上：探测只查行数，不值得为它引入 HTTP 往返 |
> | `market.market_activity` | `pkg/expression` 的字段可用性探测（`turnover_rate*`） | 同上 |
>
> ⚠️ `stock_fundamentals` **不在**上表：它是 core 自己的表（`public.stock_fundamentals`，
> 由 `pkg/storage` 迁移建），不归数据仓，所以探测时保持不带 schema。
>
> 测试库（`TEST_DATABASE_DSN`）用 core 迁移搭建时不含这四张的 data 侧 DDL ⇒
> `pkg/testenv/market_tables.go` 按 data 仓**列形状镜像**在 `market` schema 里补空表
> 夹具（仅测试，不写生产 DDL、不恢复数据面写路径；建在 `market` 是为了与生产
> 走同一条限定 SQL，避免「应用读 market、夹具写 public」的假绿）。这四张之外，
> core 读数据面一律走 `data_service.url`；新增第五张直读表 = 越界，需要新裁决。

### 证据服务（已实现 — 原「L0-3」，见 [ODR-050](archive/odr/odr-050-p1-base-contract-landing.md)）

证据坐标从"文件路径 + 模糊字符串"升级为**不可变内容坐标**：

```
citation = { source, dataset, key, as_of, content_hash }
```

**摄取入口**（已实现 — 原「L0-1」，见 [ODR-051](archive/odr/odr-051-l0-1-single-ingest-entry.md)）：

| Method | Path | 说明 |
|---|---|---|
| POST | `/api/ingest/raw` | 外部生产者（akshare 侧 / 同步 executor）上报原始响应，落 `ingest.raw`；同 `content_hash` 幂等 |
| POST | `/api/ingest/equitydeep` | 归一化已归档的 EquityDeep 快照（ndjson，每行一条 `contracts/snapshot.schema.json` 记录）→ `fundamentals_detail`（类 B）；须先经 `/api/ingest/raw` 归档并携带其 `content_hash`（见 [ODR-055](archive/odr/odr-055-eqd-p1-2-vertical-factors.md)） |
| GET | `/api/evidence/{content_hash}` | 返回该哈希对应的**唯一原始记录**（类 A），404 表示未摄取 |

约束：

- `content_hash` 由 L1 摄取时计算并作为 `ingest.raw` 唯一键，全平台共享；
- `POST /api/ingest/raw` 是类 A 数据的**唯一写入口**，`source`/`dataset`/`key` 三者
  构成人类可读坐标，`content_hash` 为机器坐标；
- `POST /api/ingest/equitydeep` 是 EquityDeep 快照进入类 B（`fundamentals_detail`）
  的唯一门：它**拒绝** `ingest.raw` 不认识的 `content_hash`，并把该哈希盖在每一行
  `snapshot_uri` 上 —— 没有可解析的原始响应在背后，任何数字都进不了
  `fundamentals_detail`；
- `snapshot.fetched_at` 接受 `format: date-time`（RFC3339，带偏移，归一为 UTC）与
  `YYYY-MM-DD`（视为当日 `00:00:00Z` 的**日标记**，不是精确时点）；`ann_date` /
  `report_period` 仍严格 `YYYY-MM-DD`，PIT 锚点不受影响（DBT-14 / 裁-16，2026-10-25）；
- **EquityDeep（数据底座）不得自建数据副本**，运行期经本 API 只读取数；
- 该设计在架构层面消除 ODR-047 记录的 P0 假阳性缺陷（校验对象由"文本"变为"citation 元组 + JSON Pointer"）。

### 策略执行载体（ADR-024）

**一条意图的落地路径是固定的，回测跑的是表达式算出来的信号，不是 LLM 写的 Go 代码**：

```
自然语言 → intent（语义类型）→ YAML 配置 → ExpressionStrategy → GlobalRegisterFactory → 回测
```

| 约束 | 内容 |
|---|---|
| **执行载体** | YAML → `ExpressionStrategy`（确定性引擎）。人能审阅能改；同样输入永远得到同样的起点 |
| **LLM 生成的 Go 代码** | **不原生加载、不执行**（禁 `plugin.Open`）；继续生成、继续真编译校验，留在 `result.GeneratedCode` / `result.BuildError` 里给人看。它是 **策略载体 wasm 台阶的源语言**：登记为资产（`carrier=wasm`）后由 `tellurion-strategy` 用 TinyGo 编成 `.wasm`，再由 `pkg/sandbox/wasm` 沙箱执行（能力白名单） |
| **代码生成失败不阻断实验** | 它失败时 pipeline 不再 fail（回测压根不用那段代码）。此前会让整个 pipeline 失败 |
| **不做 `plugin.Open`** | Windows 不支持 `-buildmode=plugin`；依赖版本须逐字节一致；且「让 LLM 写代码再动态加载」= AI 造仪器，与 ADR-023 冲突。**ADR-001 的插件机制保留** —— 它服务人工编写、需要热插拔的策略，与「AI 生成代码」是两回事 |
| **给不出默认表达式的意图** | `value` / `quality` 要的是 PE / PB / ROE，而表达式引擎只暴露 OHLCV → **明确失败**，不套一个无关的价格表达式（那会跑出看似像样、实则答非所问的回测数字，比失败更糟）。见 TASKS P2-12 |
| **参数如何进入载体** | 见 [ADR-024](adr/adr-024-expression-as-execution-target.md) §补充（2026-09-17，P1-2b） |

> **策略载体是「一条主线、两个台阶」（2026-12-10 口径订正）**：
> **dsl** = 表达式（YAML → `ExpressionStrategy`，不编译）与 **wasm** = Go 源语言 → TinyGo → `.wasm` → wazero
> 沙箱。Go 源码不是「没用的草稿」，它是 wasm 台阶的源语言；「不执行」只指**不原生加载二进制**。
> 两个台阶的生成物形状与编译门已收敛（`CORE-AI-GEN-WASM-CARRIER` C1/C2/C4/C5，2026-12-10）。
>
> **可加载的 wasm 形状有两条，判据只看 import / export（`pkg/sandbox/wasm`）**：
>
> | 形状 | 触发条件 | 导出要求 | params 落点 |
> |---|---|---|---|
> | **严格 v2（宿主区）** | 导入 `get_state`（要把宿主 scratch 的 `(ptr,len)` 交回模块） | `initialize` / `on_bar` / `finalize` + `__host_params_ptr` / `__host_scratch_ptr` / `__host_scratch_size` | 声明的 params 区（`ValidateParamsWrite` 守卫） |
> | **标量族 v2**（AI 生成的 TinyGo 形状） | 其余 v2 制品（`get_bar2` / `get_series_len2` / `get_date2` / `get_symbol_count` / `emit_target2`） | `initialize` / `on_bar` / `finalize` | **不写内存**：只接受空参数（`""` / `{}` / `null`），非空 fail-closed |
>
> 标量族存在的原因：TinyGo 无法从 Go 代码导出 wasm global，要求宿主区等于宣布 AI 生成物不可执行。
> 缺省**不是放宽安全**——不写 params、不提供 scratch，导入 `get_state` 的制品仍强制声明（主任 2026-12-10 裁决 A）。
> 族判定只把 `get_bar` / `get_series_len`（v2 有对应能力的 v1 专属）当 v1 标记；`get_symbol_count` 等
> 共享函数不算 v1，否则合法 v2 会被误判「混导」。
>
> **reactor 时序**：导出 `_initialize` 的模块（TinyGo / Go 的 wasip1 产物）由宿主在写 params 之前
> 调用一次（独立 5s 上限）；手写 WAT 不导出该符号，跳过。漏调的症状是业务导出 `unreachable`。

> **估值字段按可用日接入**：倍数非正一律 NaN（PE 为负是亏损不是便宜）；
> 无财报数据时用 pe **必须报错**，不能返 0。

---

## Core Domain Models

> **Canonical Path (S7-P3-4)**: 市场数据类型（OHLCV / Stock / Fundamental /
> FundamentalData / IndexConstituent / Split / Dividend / Provider）的 canonical
> 定义位于 `tellurion-contracts:domain/market/`。
> `tellurion-contracts:domain/types.go` 通过 Go type alias（`type OHLCV = market.OHLCV`）重导出
> 这些类型以保持向后兼容 — 旧代码 `domain.OHLCV` 仍可用，新代码应直接 import
> `tellurion-contracts:domain/market`。包签名与稳定性登记见 `tellurion-contracts:docs/API.md` §4。

### Stock
```go
type Stock struct {
    Symbol         string    // e.g., "000001.SZ", "600000.SH"
    Name           string    // e.g., "平安银行"
    Exchange       string    // "SZ", "SH", "BJ"
    Market         string    // "A-share", "US", "Crypto"
    Sector         string    // e.g., "金融", "科技"
    MarketCap      float64   // Total market cap in CNY
    FloatMarketCap float64   // Float market cap in CNY
    Status         string    // "active", "suspended", "delisted"
}
```

### OHLCV (Candlestick Data)

> **规范层 schema（数据因子蓝图 D1，tellurion-docs:docs/design/data-factor-unification.md）**：字段全集、时间语义与聚合口径见
> [规范层 Schema（Canonical Layer）](#规范层-schemacanonical-layer) 节
> （防漂移测试钉住字段表）。相对旧定义的变更：**频率是记录自带字段**
> （Frequency，不靠来源表隐式区分）；每条 bar **自带可见时间点**
> （VisibleAt，PIT 语义）。
```go
type OHLCV struct {
    Symbol    string
    Date      time.Time // bar 周期起点：1m=分钟起点；15m=bucket 起点；1d=交易日（UTC 零点）
    Open      float64
    High      float64
    Low       float64
    Close     float64
    Volume    float64
    Turnover  *float64  // 成交额（CNY）；nil = 源端未披露（≠ 0）
    TradeDays *int      // 上市后第几个交易日；nil = 未计算（≠ 0）
    Frequency market.Frequency // "1m"/"15m"/"1d"；零值 "" = 未声明（遗留取数路径不填）
    VisibleAt time.Time         // 可见时间点（PIT）：1m/15m=周期结束；1d=当日 15:00 收盘 CST
    LimitUp   bool              // 涨停（日线路径有值；聚合 bar 恒 false，不推导）
    LimitDown bool              // 跌停（同上）
}
```

### Fundamental Data

> **规范层 schema（数据因子蓝图 D1）**：数值字段一律 `*float64`——
> **缺失（nil）与等于 0 是两件不同的事**（PE=0 会被读成"白送的股票"）。
> 字段全集与时间语义（Date=可用日 / AnnDate=披露日即可见时间点）见
> [规范层 Schema（Canonical Layer）](#规范层-schemacanonical-layer) 节。
```go
type Fundamental struct {
    Symbol       string
    Date         time.Time  // 可用日：从哪天起这条数据才存在（COALESCE(ann_date, trade_date)）
    AnnDate      *time.Time // 真实披露日（nil = 未知）；披露日即可见时间点
    PE           *float64   // Price-to-Earnings；nil = 缺失
    PB           *float64   // Price-to-Book
    PS           *float64   // Price-to-Sales
    ROE          *float64   // Return on Equity (%)
    ROA          *float64   // Return on Assets (%)
    DebtToEquity *float64   // Debt to Equity ratio
    GrossMargin  *float64   // Gross margin (%)
    NetMargin    *float64   // Net profit margin (%)
    Revenue      *float64   // Total revenue
    NetProfit    *float64   // Net profit
    TotalAssets  *float64
    TotalLiab    *float64
}
```

### Market Data Aggregator
```go
type MarketData interface {
    GetOHLCV(symbol string, start, end time.Time) ([]OHLCV, error)
    GetFundamental(symbol string, date time.Time) (*Fundamental, error)
    GetStocks(filter StockFilter) ([]Stock, error)
}
```

> **规范层取数入口**：新代码使用 `pkg/marketdata.Router.Bars(ctx, freq,
> symbol, start, end)`——声明频率（1m/15m/1d）、返回自带 VisibleAt 的
> bar，不感知底层表。本接口的 GetOHLCV 是遗留路径（无频率声明、无
> VisibleAt，护栏基线登记在册），消费方按内核迁移时逐个切 Router。
> 路由与聚合口径见 [规范层 Schema（Canonical Layer）](#规范层-schemacanonical-layer)。

### Signal

> **Canonical definition** — matches [pkg/strategy/strategy.go](../pkg/strategy/strategy.go)

```go
type Signal struct {
    Symbol      string             `json:"symbol"`
    Action      string             `json:"action"`
    Strength    float64            `json:"strength"`
    Price       float64            `json:"price"`
    Date        interface{}        `json:"date"`
    Direction   domain.Direction   `json:"direction"`
    Factors     map[string]float64 `json:"factors"`
    Metadata    map[string]interface{} `json:"metadata"`
    OrderType   domain.OrderType   `json:"order_type"`
    LimitPrice  float64            `json:"limit_price"`
}

type Direction int
const (
    DirectionLong Direction = 1
    DirectionShort Direction = -1
    DirectionClose Direction = 0
)
```

### Position & Portfolio
```go
type Position struct {
    Symbol      string
    Quantity    float64
    AvgCost     float64
    CurrentPrice float64
    UnrealizedPnL float64
    RealizedPnL float64
}

type Portfolio struct {
    Cash        float64
    Positions   map[string]Position
    TotalValue  float64
    DailyReturn float64
}
```

## 规范层 Schema（Canonical Layer）

> **历史取证口径（2026-11-30 标注）**：本节记录的 connector / 取数 / 归一实现已随
> `SVC-CORE-DATA-RETIRE`（2026-11-08）整体移出本仓，现由 `tellurion-data` 承接
> （该仓为 `internal/**` 布局）。文中 `pkg/data/...` 与 `cmd/data/...` 是**当时**
> 的文件位置，本仓今天已无这两个目录——按现状施工请认 `tellurion-data`，
> 不要在本仓找回或重建这些包。退役判据与回滚见
> [`design/qt-decoupling/retire-index-2026-11-07.md`](design/qt-decoupling/retire-index-2026-11-07.md)。

> **定位**（ADR-031 蓝图 §4，2026-10-14 D1 落定）：全系统数据取用只认
> 一套规范层 schema——三类字段（OHLCV / Fundamental / FactorOutput），
> **每条记录自带频率与可见时间点**；connector 之外无人感知底层表
> （ohlcv_daily_qfq / ohlcv_minute 只归 pkg/marketdata 的 Router 与
> 登记的遗留基线）。
>
> - 本节是**文档真相**；代码真相在 `tellurion-contracts:domain/market`（OHLCV /
>   Fundamental / Frequency / 时间语义）、`tellurion-contracts:domain`（FactorOutput）、
>   `pkg/marketdata`（Router 透明路由 + 聚合口径）。
> - **防漂移**：`e2e/guard/spec_drift_test.go` 以反射比对下文三张字段表
>   与 Go 类型（字段名 + json tag，双向）及频率词表；对不上即红。
> - **棘轮护栏**：`internal/repoguard/canonical_layer_test.go` 禁止非测试
>   Go 文件新开直连物理表的路径（只减不增，见下文「护栏」）。

### 频率词表

<!-- drift:frequency -->
| 频率 | Go 常量 | 取数路径 | 说明 |
| --- | --- | --- | --- |
| 1m | market.Freq1m | ohlcv_minute 原样 | 日内 bar；含集合竞价打点（开盘 09:15–09:25 / 收盘 14:57–15:00） |
| 15m | market.Freq15m | 由 1m 聚合产出（不物化） | 日内 bar；bucket 对齐见「聚合口径」 |
| 1d | market.Freq1d | ohlcv_daily_qfq（Tushare 前复权） | 日频 bar；唯一进回测的口径 |
<!-- /drift:frequency -->

**扩展频率 = 四件套同步**：加常量 + Router 路由分支 + 聚合口径 + 本节
词表，缺一即漂移（测试会红）。**未知频率 fail-loud**：`ParseFrequency`
报错、`Router.Bars` 拒请求，不静默回退任何「默认」频率——回测里
「默认」就是泄漏。

### ETL 落库路径的列集与 tiebreak（DBT-01/02）

- **ohlcv_daily mapper（DBT-01）**：`BulkInsert` 的 mapper 列集曾含幻影列
  `source`/`ingest_time`——真库 `ohlcv_daily_qfq` 没有它们，每行 INSERT 必报
  42703，ETL 日线路径从未在真库跑通。已与真实 DDL 逐列对齐（9 列；
  created_at 有 DEFAULT 惯例不写）。形态测试
  `TestDBT01_OhlcvDailyMapper_MatchesRealDDL` 钉住（加回幻影列即红）。
- **fundamentals 快照 tiebreak（DBT-02，裁决 b）**：ETL wire 不承载
  end_date ⇒ ETL 行该列 NULL，`end_date DESC` 在 PG 默认 NULLS FIRST ⇒
  多期同 available_date 时选错期。全部读取查询显式 `NULLS LAST`（九处同改，
  防分裂），生产行为零影响。已知边界：`fundamentals_detail` 索引 DDL 仍是
  `end_date DESC`——已建库不重建，索引以 available_date 为主序，影响面小。
  ETL 接生产调用方属 DATA-10，另立。

### 复权基准快照（qfq 可复现红线，REV-18）

前复权的固有性质：qfq 基准 = 「同步时区间内最新交易日的因子」⇒ 同一段历史
在两次同步之间**整体差一个常数倍**——无任何代码变更，回测收益即漂移。
系统性对外承诺确定性（seed / 喂序定序 / reproducibility 测试），而那些测试
跑内存 fixture，测不到真实数据路径上的这一层。

**机制**（`pkg/backtest/adjustment_snapshot.go` + 表 `backtest_adjustment_anchors`）：

1. **起跑时**（warmCache 后，本 run 的 L1 已有区间数据）每个 symbol 一次性处理：
   序列**先按 `[StartDate, EndDate]` 切片**（QT-13：缓存里可能有装配期种子塞进来的、
   本 run 根本不会回放的 bar，锚点吃整条缓存就会冻出一行后来谁都校验不过的基准），
   然后：库里已有冻结基准 → 按锚点日收盘算 ratio 并**校验区间序列 digest**；
   没有 → 以**切片首根 bar** 为新基准冻结（anchor 日期 + 收盘 + digest），
   运行结束落库（`ON CONFLICT DO NOTHING`，**首写者胜**——基准一旦冻结不可
   被改写）；
2. 日环内对取数窗口做定比缩放（`ratio = anchorClose / 当前锚点日收盘`），
   价格量化到 **1e-6**（远小于 0.01 最小报价单位）——同区间重跑的输入
   逐位相同，输出自然逐位相同；
3. digest = FNV-1a over (日期, O/H/L/C 量化值)。**换基准**（整条曲线乘常数）
   能精确还原，digest 必然一致；**改价/补行**（数据修正）还原不出来 →
   fail loud（`ErrAdjustmentDrift`），不给一条看起来一样的曲线；
   摘要串自描述覆盖范围（`<hash>@<YYYY-MM-DD>`，QT-13 ③）：主键是
   `(symbol, start_date)`、不含 end，所以「同 start 不同 end」共用同一行 ——
   重跑区间更长就按记录声明的那段核对，更短则核对不了（哈希不可分解），
   只钉刻度并计数（`digest_unverified_narrower_range`），不把一次正常的重跑
   误报成数据损坏。**无后缀的存量行**按旧口径（整个取数区间）核对，不清理；
   其中当年由合并缓存冻歪的行（锚点日早于区间起点）仍会红，报错点名修法
   （删该行重跑）。
4. 暖机失败（拿不到区间数据）的 symbol 不钉、如实计数，保持当前刻度直通；
   表未建（迁移未跑）时整表降级为「无冻结基准」，回测照常（42P01 判别）。

**为什么锚点收盘存原始值不量化**：ratio 带上量化误差会把 ~40 元的价推过
1e-6 半格（实测 digest 必炸）；原始锚点让 ratio 干净，量化只作用在缩放后的
序列上。

**与 REV-06 (a) 的衔接**：除权不改账（信号层确定性）+ 基准快照（数据层
确定性）= 双重确定性。执法测试：`engine_rev18_reproducibility_test.go`
（×0.5 漂移后同区间重跑，净值曲线逐位一致；破坏验证 = 基准改「实时最新」
→ 红）、`adjustment_snapshot_test.go`（增长窗口前缀逐位一致、改价 fail-loud）
与 `adjustment_range_test.go`（QT-13：锚点输入集合 = run 区间；同 start 不同
end 的双向重跑；无后缀存量行行为不变）。

**已知边界**：`Trade.ID` 是纳秒墙钟（tracker 既有行为），对拍剥离 ID 比对
语义字段；digest 挡得住「同 symbol 序列变化」，跨 symbol 的新增/剔除由
universe 解析层负责，不在本机制范围。

### 随机性只来自显式 seed（回测 RNG 口径，2026-11-30 订正）

**原则**：随机性必须是**显式输入**，不能来自墙钟。`pkg/backtest/engine.go` 两条
构造入口（`NewEngine` / `NewEngineWithOptions`）都曾写成「`Seed == 0` 就
`rand.NewSource(time.Now().UnixNano())`」——同一份冻结输入换个时刻重跑就换一条
随机流，与「同输入同输出」的承诺正面对撞。现在缺省固定为 seed 0 的确定性流，
要多样性就显式配 `backtest.seed`。

**今天 seed 不参与数值**：引擎没有任何随机撮合环节，没有任何生产路径消费
`Engine.RNG()`；`seed` 只进 run 身份（`provenance.seed` / `run_spec_hash`）。
将来若引入随机成分（成交抖动、bootstrap 抽样等），必须走 `e.RNG()` 并沿用
显式 seed，不得再引入墙钟。执法测试：`pkg/backtest/engine_seed_test.go`
（缺省 seed 两次构造随机流逐位相同 = 没有墙钟；换 seed 随机流变 = seed 真接线）。

**结果面确定性的另一半不在 seed 上**：`pkg/strategy/expression` 里凡是
「遍历 map 后做取舍 / 做浮点累加」的路径都必须先定序 —— `risk.Check` 的
top-N 截断按 `(weight desc, symbol asc)` 裁决、缩放求和按 symbol 升序累加，
`sizer.Size` 的求和同口径。2026-11-30 真栈实测的 114 vs 108 笔就出在这里
（等权 sizing 下 weight 全平手，map 序决定谁进 top-20），与 seed 无关。
执法测试：`risk_test.go` 的 `TestCheck_TopN_TiedWeights_Deterministic` /
`TestCheck_CashBuffer_SumOrderStable`，以及整链
`cmd/analysis/p1a_replay_bitwise_test.go:TestP1A_ReplayBitwiseIdentical_DefaultSeed`。

### 复权口径（前复权 + 除权不双重计算）

1d 唯一进回测的口径是 **Tushare 前复权**（`ohlcv_daily_qfq`，qfq = raw ×
当日因子 / 区间内最新因子）——除权跳空（分红除息、拆股送股）按构造已被
平滑进历史价，qfq 序列在除权日**连续**。

**裁决（2026-10-16，REV-06 (a)）**：前复权数据源下，引擎对持仓**不再做
任何除权改账**（不贷现金、不加股数）——qfq 已代表除权效应，再改账即双重
计算（分红贷两次：价格没跌+现金入账；拆股市值翻倍：价格不变+股数加倍）。
虚高幅度可执行量化（`pkg/backtest` 的 REV-06 测试）：10 送 5 + 每股派
0.1 的除权日，旧口径单日虚高 **+51%**；只派现单日虚高 **+1%**（普通 A 股
年化 2-3pct 量级）。除权事件只记录（日志），不改账；exec-algo 父单取消
语义（K18）保留。原始价口径的改账语义留在 `tracker.ProcessDividend` /
`tracker.ProcessSplit`（ExecuteTrade 内存路径专用，非 qfq 生产口径）。
备选方案 (b)（切原始价数据源 + 引擎改账）已裁**不采用**：要改造取数通道
与存量数据回填，工程量高一个量级且触碰 D1 规范层。复权基准快照
（回测启动时冻结 adj 因子口径）另立（REV-18）。

### 成本口径（两条路径同构）

**费用三件套**（A 股）：佣金 `max(notional × rate, min_commission)`、过户费
`notional × rate`（买卖双收）、印花税 `notional × rate`（**只卖出侧**，且按
交易日期分段：2023-08-28 前 0.1%、之后 0.05%）。唯一实现：
`portfolio.ComputeFees(tradeValue, isSell, feeSchedule(asOf))`，其中
`asOf` 必须是**成交日**（AUD-20；回测没有 wall clock）。

**两条路径必须同构（REV-07）**：
- 生产路径 = `ExecutionService.ExecuteOrder → Tracker.ApplyTrade`；
- 内存路径 = `Tracker.ExecuteTrade`（纸交易同公式）。
两侧都经 `ComputeFees` 计价；**`ApplyTrade` 重算并覆盖 `trade` 的费用字段**
（执行服务只产价格，费用不在服务里定死）。历史缺陷（REV-07 修复）：`ApplyTrade`
原样采信执行服务只设了 Commission 的 trade，过户费/印花税恒零 ⇒ 生产路径
费用全免、回测收益系统性高估。

**执法测试位置**：`pkg/backtest/tracker/tracker_rev07_applytrade_fees_test.go`
——买入/卖空开仓两条腿的对拍（生产路径 vs `ExecuteTrade` 三项费用逐分相等）
+ 分段税率的跨路径一致。

#### 滑点口径（全系统单一默认 0.1%，2026-12-01）

| 路径 | 生效滑点 | 来源 |
|---|---|---|
| 生产路径（`ExecutionService` → `ApplyTrade`） | 由 `backtest.slippage_rate` 决定；未配置 = **0.001（0.1%）** | 引擎把 config 的生效值显式交给执行服务（不再靠执行服务零值回落） |
| tracker 内存路径（`ExecuteTrade`，止损/止盈出场与无执行服务时的撮合） | **与生产路径同值** | `backtest.DefaultSlippageRate` = `fees.FixedSlippageRate` |
| paper（回放会话注入的替身） | **与生产路径同值**（未显式配置时 0.1%） | contracts `fees.DefaultSlippageRate`（v0.14.0 起 `= FixedSlippageRate`） |

> **全系统单一默认**：滑点默认值只有一个定义 —— `fees.FixedSlippageRate`（0.1%），
> `fees.DefaultSlippageRate`（contracts v0.14.0 起）与 `backtest.DefaultSlippageRate`
> 都是它的同值派生，**不存在 paper / 回测分域的两套默认**。
> 守卫：`pkg/backtest/constants_drift_test.go` 同时断言「core 别名 == FixedSlippageRate」、
> 「contracts 默认 == FixedSlippageRate」与「两侧同值」——任一侧再分叉即红。

**接线语义**：`backtest.slippage_rate` 显式配置 ⇒ 三条路径都跟随该值（含 0.0001，
即「显式配 0.01%」真的生效，只是不再有人把 0.01% 当默认）；未配置 ⇒ 都是 0.1%。

**部署样例跟随默认（2026-12-01 裁决）**：`config/analysis-service.yaml` 里的
`backtest.slippage_rate` 已**删除**（原为 `0.0001`），原位置改为注释「跟随
`fees.DefaultSlippageRate`，此处不覆盖」。理由是显式写死任何数字都会重新制造
「部署样例与默认值各自漂移」——今天写 0.001，明天默认变了样例又落后，且看不出两边不一致。

> ⚠️ **口径已变，旧基线不可直接比**：该 yaml 的生效滑点由此从 **1bp（0.01%）** 变为
> **10bp（0.1%）**。2026-12-01 之前用这份部署样例跑出的回测/对账/对比数字（成交价、
> 总收益、回测 vs paper 差异、e2e 断言的历史值）都取自 1bp 口径，**不能与现在的数字
> 直接比较**；引用旧数字时必须同时标注「0.01% 滑点口径」，否则重跑后再比。

**为什么改（V-40 发现的缺陷）**：此前 `backtest.Config` 的默认是 0.0001 而执行服务
默认 0.001，于是同一个 run 里进场付 0.1%、止损出场付 0.01%，且「显式配 0.0001」与
「不配置」并不等价 —— 配置项在骗人。行为变更两处：①止损/止盈出场与兜底路径
0.01% → 0.1%（更保守，`4fab448`）；②contracts `v0.14.0` 把 `fees.DefaultSlippageRate`
从 0.0001 改成 0.001（paper/模拟盘按 0.1% 估算成本，消除「回测 0.1% / 模拟盘 0.01%」
的对比失真）。生产进场/出场 0.1% 不变。

滑点**模型选择**（fixed / variable / impact / none）的取舍另立。

### 三类字段（规范层 schema）

三类字段的共同纪律：**缺失 ≠ 0**。无 bar = 缺失（停牌 / 未上市 /
当日无成交，不零填充）；可空数值字段（`*float64`）nil = 缺失，
消费前必须显式判空。

#### OHLCV — `market.OHLCV`

<!-- drift:ohlcv -->
| 字段 | Go 类型 | json tag | 语义 |
| --- | --- | --- | --- |
| Symbol | string | symbol | 股票代码，如 "000001.SZ" |
| Date | time.Time | date | bar 周期起点：1m=分钟起点；15m=bucket 起点；1d=交易日（UTC 零点，PG DATE 扫描形态） |
| Open | float64 | open | 开盘价（聚合 bar = 首笔开） |
| High | float64 | high | 最高价（聚合 bar = 期间最高） |
| Low | float64 | low | 最低价（聚合 bar = 期间最低） |
| Close | float64 | close | 收盘价（聚合 bar = 末笔收） |
| Volume | float64 | volume | 成交量（股；聚合 bar = 期间合计）。日线由 tushare `vol`（手）在同步边界 ×100 落库，见 `pkg/data` 的 `sharesPerLot` 与 migration 052 |
| Turnover | *float64 | turnover | 成交额（CNY；聚合 bar = 期间合计）。日线由 tushare `amount`（**千元**）在同步边界 ×1000 落库，见 `pkg/data` 的 `cnyPerAmountUnit` 与 migration 054。**可缺失**（contracts `v0.20.0`）：`nil` = 源端未披露、`0` = 确为 0；读面 NULL → nil（**禁 `COALESCE`**），分钟表 amount 可空也按 nil 出（不再是「折 0」）。聚合时任一子 bar 缺 ⇒ 结果为 nil（不做 partial sum） |
| TradeDays | *int | trade_days | 上市后第几个交易日（日线路径有值；聚合 bar 恒 nil，不发明语义）。**可缺失**：`nil` = 未计算（≠ 0；0 会被读成「上市首日」） |
| Frequency | market.Frequency | frequency | 记录自带频率："1m"/"15m"/"1d"；零值 "" = 未声明（遗留取数路径不填，规范层路径必须填） |
| VisibleAt | time.Time | visible_at | 可见时间点（PIT）：1m/15m = 周期结束时刻；1d = 当日 15:00 收盘（Asia/Shanghai）。零值 = 未声明 |
| LimitUp | bool | limit_up | 涨停标记（日线路径有值；聚合 bar 恒 false，不推导） |
| LimitDown | bool | limit_down | 跌停标记（同上） |
<!-- /drift:ohlcv -->

##### 行情表数值单位（DATA-05，2026-10-15）

这里区分两件事，别再混：**规范层单位是规定**（本节说了算，落库必须符合），
**源侧单位是实测**（取一次真实响应核对，决定该源要不要在同步边界换算）。
DATA-04 的病根正是把两者当同一件事 —— SPEC 写着「股」、`pkg/data` 照抄 tushare 的
「手」，两边都觉得自己对，差 100 倍且无人报错。0 行的表照样要先定单位：
先规定后灌数，才不会把同一个坑再挖一遍。

| 物理表 · 列（类型） | 规范层单位 | 源侧实测与换算点 |
| --- | --- | --- |
| `ohlcv_daily_qfq.volume` (double) | 股 | tushare `vol` = **手**（实测：×100 后 392.6 万行全为整数股）⇒ 同步边界 `×sharesPerLot`；存量见 migration 052 |
| `ohlcv_daily_qfq.turnover` (double) | CNY | tushare `amount` = **千元**（实测：全表 `turnover/(volume_股 × close)` 中位 0.0010127、max 0.003535，即元的千分之一）⇒ 同步边界 `×cnyPerAmountUnit`；存量见 migration 054。**不取整**（与 volume 相反）：真库实测 ×1000 后 199,240 行偏离整数元 >1e-3（5,015 行正好 0.5 元），那是元以下的真实精度；仅 61,699 行是 <1e-6 的浮点噪声。下游也没有整数纪律（NT 导出不带 turnover） |
| `ohlcv_minute.volume` (bigint) | 股（整数股） | 唯一计划中的源是 mootdx，**今天没接线**（`cmd/data/registry_init.go` 以 nil transport 注册 ⇒ `Enabled()=false`），故源侧单位**未实测**、其 wire schema 的 `Unit` 如实留空。接线顺序固定：实测 → 同步边界换算 → 补声明，缺一步就红（`cmd/data/ohlc_units_guard_test.go`）。表内 0 行（2026-10-15 实测） |
| `ohlcv_minute.amount` (double) | CNY | 同上的换算规定；null 时 `Turnover` 为 **nil**（不可判，2026-12-01 `DATA-OHLCV-NULLABLE-FIELDS` 起不再折 0） |
| `realtime_quote.volume` (bigint) | 股 | 同上（mootdx 五档快照，表内 0 行，源侧单位未实测） |
| `realtime_quote.amount` (double) | CNY | 同上 |
| `global_ohlcv.volume` (double) | 股 | 源 = yahoo_finance / alpha_vantage；两者 wire schema 都没声明 volume 单位，表内 0 行 ⇒ 未实测。本行同样是**规定**：境外线灌数前必须先实测源侧口径再落库（D7/D9 的前置） |
| `global_ohlcv`（无 turnover 列） | — | 内联 DDL 里这张表根本没有成交额列（实测：列集为 symbol/trade_date/OHLC/volume/adj_close）⇒ 境外线目前给不了成交额类因子，需要时先加列再谈单位 |
| `capital_flow.main_net` / `super_net` / `large_net` / `medium_net` / `small_net` / `retail_net`（double） | CNY（元） | 源 = eastmoney push2 资金流。接线（DATA-10，2026-10-16）时**同步边界不换算**，依据是实测而不是文档：同族分钟端点 `/api/qt/stock/fflow/kline/get` 200 真读数 600519 14:51 累计主力 `357,794,007`，同日 `/api/qt/stock/kline/get` 当日成交额 `5,075,528,306` ⇒ 同量纲，即元。⚠️ **日线端点本身当天本机不可达**（`/api/qt/stock/fflow/daykline/get`：push2 恒 502、push2his 连接重置），所以这条实测是从**同族端点**推的，日线读数的直接对质挂在 `data10live` 那条腿上；`close_price` 是元/股、`main_net_ratio` / `retail_net_ratio` / `change_pct` 是百分数刻度（与 DATA-07 的 pct 口径同族），都不乘 100/1000 |
| `capital_flow.main_buy_amount` / `main_sell_amount`（double） | CNY（元） | eastmoney 的 wire schema 不产出这两列（`fetchCapitalFlowForSymbol` 的 Data map 里没有它们）⇒ 恒落 **NULL**，不是 0。NULL 是「源没给」，0 是「源给了 0」，下游别把两者混用一个 coalesce 折掉 |

**为什么这张表值得存在**：`ohlcv_daily_qfq` 那两个字段是全库唯一有数据的行情列，
它们的单位此前只写在 Go 注释里，SPEC 的字段表只说「股 / CNY」而不说「源侧是什么、
在哪一步折成规范层」——读的人无法判断「库里这个数该乘多少」。现在每一行都能被质问：
规定在左列，证据在中列，换算点在 `pkg/data`，存量对齐在 migration。

**NT 侧跟随（DBT-03，2026-10-16 裁决 + 2026-10-17 复验）**：NautilusTrader
侧车**不另立成交量口径**，跟随国内线规范层的「股」——`tools/export_bars.py`
按规范层字段名导出（`trade_date AS date`）、翻译层 `sidecar.mapping.as_quantity`
只执行整数纪律不做换算（上游已是整数股）。align-gate 复验（2026-10-17，
真库 3,926,510 行 / 非整数 0 / catalog 重导后）：`cmd/dualrun -gate` 的 bh 与
quarterly 两腿均输出「全部指标在 K15 阈值内，确定性腿一致，无成交 mismatch」。
运维细节见 tellurion-docs 仓 `docs/guides/nt-sidecar-operations.md` §4.4。


#### Fundamental — `market.Fundamental`

<!-- drift:fundamental -->
| 字段 | Go 类型 | json tag | 语义 |
| --- | --- | --- | --- |
| Symbol | string | symbol | 股票代码 |
| Date | time.Time | date | 可用日：从哪天起这条数据才存在（读取侧 COALESCE(ann_date, trade_date)） |
| AnnDate | *time.Time | ann_date | 真实披露日（nil = 不知道何时披露）。**披露日即可见时间点**，故本类型不设 VisibleAt |
| PE | *float64 | pe | 市盈率；nil = 缺失（≠ 0） |
| PB | *float64 | pb | 市净率 |
| PS | *float64 | ps | 市销率 |
| ROE | *float64 | roe | 净资产收益率（%） |
| ROA | *float64 | roa | 总资产收益率（%） |
| DebtToEquity | *float64 | debt_to_equity | 产权比率 |
| GrossMargin | *float64 | gross_margin | 毛利率（%） |
| NetMargin | *float64 | net_margin | 净利率（%） |
| Revenue | *float64 | revenue | 营业总收入 |
| NetProfit | *float64 | net_profit | 净利润 |
| TotalAssets | *float64 | total_assets | 总资产 |
| TotalLiab | *float64 | total_liab | 总负债 |
<!-- /drift:fundamental -->

频率为类别级声明：按日消费（1d）；公告驱动的事件语义由 AnnDate 承载
（connector 侧「事件流」声明属 D2）。

#### FactorOutput — `domain.FactorOutput`

<!-- drift:factor_output -->
| 字段 | Go 类型 | json tag | 语义 |
| --- | --- | --- | --- |
| Factor | string | factor | 因子名（命名空间与 domain.FactorType 冻结清单同域） |
| Date | time.Time | date | 分数对应日（按日分数序列） |
| Symbol | string | symbol | 股票代码 |
| Value | *float64 | value | 分数；nil = 缺失（输入未齐那天不产分，≠ 0） |
| Caliber | FactorCaliber | caliber | 口径标签随分数走："z-score" / "rank" / "raw"——量纲不同，禁止混用加权 |
| Frequency | market.Frequency | frequency | 产出序列频率；当前恒为 1d（D6 引入日内特征时扩展） |
| VisibleAt | time.Time | visible_at | 可见时间点：由输入数据的可见性推导（输入未齐 = 分数不可见） |
<!-- /drift:factor_output -->

因子定义入库 / 版本指纹属 D3；消费属 D6 / D8——D1 只冻结形状。

#### 市场活跃度 — `domain.MarketActivity`（D5 新增数据类）

个股日频活跃度观测（换手率族），来源 = Tushare `daily_basic`，经
`tushare_daily_basic` adapter 导入 `market_activity` 表（Migration 056）。
时间语义 **`after_close`**（换手率由当日全天成交量除以股本统计得出，
收盘前不存在——蓝图 §4.2 点名的高危 PIT 场景）；可见锚点 = `trade_date`。

<!-- drift:activity -->
| 字段 | Go 类型 | json tag | 语义 |
| --- | --- | --- | --- |
| Symbol | string | symbol | 股票代码（wire 侧 ts_code） |
| TradeDate | time.Time | trade_date | 交易日（DATE，UTC 零点）——**可见时间锚点**：该日收盘后可见 |
| TurnoverRate | *float64 | turnover_rate | 换手率（%，总股本口径 = 成交量/总股本）；nil = 缺失（停牌/未发布，≠ 0） |
| TurnoverRateF | *float64 | turnover_rate_f | 自由流通换手率（%，自由流通股本口径）；nil = 缺失 |
| VolumeRatio | *float64 | volume_ratio | 量比（当日均量 / 近 5 日均量，无量纲）；nil = 缺失 |
| Source | string | source | 溯源列（tushare） |
| AsOf | time.Time | as_of | 导入时刻（观察时点，非可见时间点） |
<!-- /drift:activity -->

唯一键 `(symbol, trade_date, source)` = 幂等键（同键重导刷新取值）。
与 `stock_fundamentals`（fina_indicator 财报期截面，`announcement_day`
事件流）并列不重复：那是财报口径，这是日频市场关注度截面。

#### 指数日线 — `domain.IndexDaily`（DATA-12 新增数据类，2026-10-16）

指数日频 OHLCV 观测，来源 = Tushare `index_daily`，经
`POST /sync/index-daily/:index_code` 落 `market.index_daily` 表（Migration 057）。
时间语义 **`after_close`**（日线收盘点位当日收盘后可见）；可见锚点 = `trade_date`。

与 `domain.OHLCV` 分开而不是复用：后者的 `Symbol` 语义是「股票代码」、落点是
`ohlcv_daily_qfq`（被票池 / 因子 / NT 导出消费）；指数日线是 **B 类规范化数据**，
落 `market.index_daily`，身份列是 `code`。混用会让指数被当成一只股票进票池。

<!-- drift:index_daily -->
| 字段 | Go 类型 | json tag | 语义 |
| --- | --- | --- | --- |
| Code | string | code | 指数代码（wire 侧 ts_code；服务集 000300.SH/000001.SH/399006.SZ） |
| TradeDate | time.Time | trade_date | 交易日（DATE，UTC 零点）——**可见时间锚点**：该日收盘后可见 |
| Open | *float64 | open | 开盘点位；nil = 缺失（≠ 0） |
| High | *float64 | high | 最高点位；nil = 缺失 |
| Low | *float64 | low | 最低点位；nil = 缺失 |
| Close | float64 | close | 收盘点位（必填，读侧非指针） |
| PreClose | *float64 | pre_close | 上一收盘（源侧 pre_close）；nil = 缺失 |
| Change | *float64 | change | 涨跌点数；nil = 缺失 |
| PctChg | *float64 | pct_chg | 涨跌幅（%，源侧刻度，**不**再乘 100）；nil = 缺失 |
| Volume | float64 | volume | 成交量，单位 **股**（规范层口径；源侧手 ×100，round）；必填 |
| Turnover | *float64 | turnover | 成交额，单位 **CNY**（源侧千元 ×1000）；nil = 缺失（≠ 0） |
| Source | string | source | 溯源列（tushare） |
| AsOf | time.Time | as_of | 导入时刻（观察时点，非可见时间点） |
<!-- /drift:index_daily -->

唯一键 `(code, trade_date)` = 幂等键（同键重导刷新取值）。单位换算在同步边界完成，
依据是 2026-10-16 真库实测（沪深300 成分股当日量/额求和 vs `index_daily` 原值，
×100 / ×1000 后比值 ≈0.949 / 0.951）。

### 时间语义（PIT 红线）

蓝图 §4.2：每条数据必须自带「什么时候才可见」，否则即数据泄漏，且
极难事后发现（回测曲线照样漂亮）。

| 频率 | Date 语义 | VisibleAt 口径 |
| --- | --- | --- |
| 1m | 分钟起点 | 周期结束：stamped 10:00 → 10:01 可见 |
| 15m | bucket 起点 | bucket 结束：stamped 09:30 → 09:45 可见 |
| 1d | 交易日（UTC 零点） | 当日 15:00 收盘（Asia/Shanghai）——Tushare 日更落库更晚，15:00 是「收盘后可见」的保守口径（不早于真实可见时刻） |

时区：Asia/Shanghai = 固定 +8 偏移（`time.FixedZone`），不依赖运行时
tzdata——Windows 开发机与精简 CI 容器默认没有 zoneinfo，
`LoadLocation("Asia/Shanghai")` 会直接失败。

### connector 注册契约（时间语义 + 频率口径，D2）

蓝图 §4.2 红线：时间语义漏声明 = 数据泄漏，且回测曲线照样漂亮、事后极难
发现。因此它不是注释约定，而是**注册期的结构性闸门**——connector 注册时
必须显式声明下两项，缺失 / 非法 / 与数据形态矛盾一律 fail-closed 拒收，
不静默放行、不降级、不猜默认值。

| 声明字段 | 枚举 | 说明 |
| --- | --- | --- |
| 时间语义 `TimeSemantics` | `announcement_day` / `after_close` / `next_open` / `custom` | 何时可见；`custom` 必须附判定表达 `VisibleExpr` |
| 频率口径 `FrequencySpec` | `daily` / `intraday` / `event` | 数据源的产出节奏（与记录自带 `Frequency` 是两个正交的轴） |

Go 侧词表是唯一真相：`tellurion-contracts:domain/market`（`TimeSemantics` / `FrequencySpec`
+ `Parse*` fail-loud，零值 `""` = 未声明、不算合法）。connector 契约在
`pkg/data/source`：`ConnectorDeclaration`（`DataType` / `TimeSemantics` /
`VisibleExpr` / `VisibleField` / `Frequency`）+ `DataSourceAdapter.Declarations()`
（在接口上，新 adapter 漏声明 = 编译错误）+ `Registry.Register` 的
`validateDeclarations`（校验在改状态之前，被拒 adapter 不污染 Registry）。

`VisibleField` 是记录中承载可见时间锚点的字段名：`DataSchema.Fields` 里的
date/datetime 字段名，或**保留锚点记号**——`trade_time`（OHLCV 类数据锚点在
`DataItem.TradeTime`，不在 schema 字段里）、`ann_date`（财报类数据锚点是规范
层 `market.Fundamental.AnnDate`，披露日即可见时间点，见「规范层 Schema」）。

**优先级（D2-R1 定稿）**：保留记号的语义**以规范层为准**；connector 在 wire
schema 里投影同名字段是**可选**的——D2 时代 `ann_date` 只在规范层（声明悬空、
不可实测），D2-R1 起 `tushare` 财报 connector 把它投影进 wire schema
（`Schema(DataTypeFundamental)` 的 date 字段 + `fundamentalToMap` 的 `ann_date`
键），锚点变**可实测**。投影一旦存在，类型必须是 date/datetime：
`validateReservedAnchorProjection` 对用 string/float 冒充可见时间点的投影按
`ErrDeclarationMismatch` 拒收；不投影仍合法（语义仍在规范层）。

**fail-closed 三类拒收**（错误信息点名 adapter + 数据类型 + 缺什么）：

| 类别 | 触发 | 哨兵 |
| --- | --- | --- |
| 未声明 | `SupportedTypes` 某成员没有对应声明 | `ErrDeclarationMissing` |
| 声明非法 | 时间语义/频率口径枚举非法、`custom` 缺表达式、重复声明、声明了未支持的类型 | `ErrDeclarationInvalid` |
| 形态矛盾 | 可见时间锚点 `VisibleField` 不在该数据类型 schema 里，或其类型不是 date/datetime | `ErrDeclarationMismatch` |

**高危样例（蓝图 §4.2 点名场景）**：市场活跃度 / 拥挤度类数据「收盘后才
可得」，盘中用当日值即偷看——其声明必须是 `TimeSemantics: after_close`
（保守口径，不早于真实可见时刻），**不得**声明任何盘中可见语义。**D5 已按此
落地第一个真实考卷**：`tushare_daily_basic` 声明 `after_close` + 锚点
`trade_date`，并由 PIT 破坏验证钉死（改宽成盘中可见 → 测试红，见 D5 节）。

**存量 connector 声明一览**（`pkg/data/source/declarations.go`，「声明即登记」；
新增 connector 必须在此为每个 `SupportedTypes` 成员补声明）：

| adapter | 数据类型 | 时间语义 | 频率口径 |
| --- | --- | --- | --- |
| tushare | `ohlcv_daily` | `after_close` | `daily` |
| tushare | `fundamentals` | `announcement_day`（锚点=`ann_date` 保留记号 = **披露日**，非报告期截止日；D2-R1 起同时投影进 wire schema） | `event` |
| tushare_macro | `macro_series` | `announcement_day`（锚点=`as_of` **导入时刻**，保守；2026-10-16 裁决 A 收紧，见已知边界④） | `event` |
| tushare_daily_basic | `daily_basic` | `after_close`（锚点=`trade_date`；**D5 高危场景第一个真实考卷**） | `daily` |
| mootdx | `realtime_quote` | `custom`（观察时刻即可见） | `intraday` |
| mootdx | `ohlcv_minute` | `custom`（bar 周期结束即可见） | `intraday` |
| mootdx | `ohlcv_daily` | `after_close` | `daily` |
| eastmoney | `capital_flow` | `after_close` | `daily` |
| eastmoney_sectors | `sectors` | `custom`（盘中快照，观察即可见） | `intraday` |
| eastmoney_sectors | `stock_sector` | `custom`（参考数据，观察即可见） | `event` |
| eastmoney_toplist | `top_list` / `limit_up_pool` | `after_close` | `daily` |
| juchao | `announcements` | `announcement_day`（`ann_time`） | `event` |
| xueqiu | `hot_search` | `custom`（观察时刻即可见） | `intraday` |
| xueqiu | `news` | `custom`（`publish_time` 即可见） | `event` |
| alpha_vantage / yahoo_finance | `global_ohlcv` | `after_close` | `daily` |

**护栏与测试**（`pkg/data/source/contract_test.go`）：三类拒收逐条负例、
全部存量 connector 的声明完整（`SupportedTypes` ⇄ 声明一一对应）且整批
注册成功、被拒 adapter 不污染 Registry（注册原子性）。**破坏验证（改坏→
红→还原→绿）**：① 注册一个不声明时间语义的 connector → 拒收且报错点名；
② 删掉任一 adapter 的某条声明 → 集成测试红；③ 把「收盘后可见」改成词表
外的「盘中即可见」→ 集成测试红；④ 保留锚点的 wire 投影写成非 date/datetime
（如 string）→ `reserved_ann_date_projected_as_string_fails` 红（D2-R1 新增）。

**已知边界（D2 如实登记）**：①（**已关闭**，2026-12-01 `DATA-OHLCV-NULLABLE-FIELDS`）
`mootdx` 分钟表 `amount` 为 NULL 时 `Turnover` 现在是 **nil（不可判）**，不再记 0 ——
折零会把「源端没披露」写成「确为零成交额」；② 产业链 fetcher（`pkg/data/supply_chain.go`）不走 Registry，
其时间语义在此成文登记为已知边界。**注**：D5（2026-10-16）落地的样板源是
**`daily_basic` 市场活跃度**（`tushare_daily_basic` adapter），**不是**产业链
adapter——后者仍不在册，建它属后续「一源一单」；③（**D2-R1 已关闭**，2026-10-16）
`tushare` 财报 connector 的 wire schema / `Data` map 曾**未透出 `ann_date`**：
`fundamentalToMap` 透出 `ann_date`（nil = 未披露，缺失≠0）、
`Schema(DataTypeFundamental)` 增 `ann_date`（date，非必填），锚点从「悬空、
不可实测」变为「可实测」，投影类型由 `validateReservedAnchorProjection` 执法。
真实披露日仍由底层 `data.TushareClient` 直写 `stock_fundamentals.ann_date`
（规范层 `market.Fundamental.AnnDate` 承载可见语义）；④ `tushare_macro` 的可见
锚点**已收紧为 `as_of`（导入时刻）** —— **2026-10-16 用户裁决 A，正式变更 P2-1 的
「obs_date 为 PIT」口径**。变更前：锚点声明为 `obs_date`，但 `obs_date` 是**观测日**
（月频取当月首日），真实发布日**晚于**它（9 月 CPI 10 月中才发布）⇒ 声明「观测日
当天可见」**不保守**，任何按 `obs_date` 做 PIT 过滤的消费方一接线即前视。收紧后：
锚点取 `as_of`（导入时刻；wire schema 已有 datetime 列，无需 DDL）⇒ `as_of ≥ 真实
发布日`，按 `as_of` 过滤**不早于**真实可见时刻（保守）；代价是失去发布日精度（用户
裁决接受）。时间语义仍为 `announcement_day`（宏观确为披露驱动，换的只是承载可见
时刻的字段）。**现状核验（D2-R1，证据指针见 TASKS D2-R1）**：变更前该缺口**当前
不可达**（决策路径零消费方：`pkg/backtest` / `pkg/strategy` / `pkg/mining` 对 macro
零引用；因子输入字段词表无宏观来源；唯一读者是只读 API `GET /api/macro/series`），
故**不是现行前视**。**正式义务（自本变更起）**：宏观数据的 PIT 过滤**只可按
`as_of`**，**不得按 `obs_date`**；`obs_date` 仍是**观察日**（数据模型身份列之一），
但不再是可见锚点。守卫钉死见 `pkg/data/source/tushare_macro_adapter_test.go` 的
`TestMacroDeclaration_AnchorIsConservativeAsOf`。

⑤（**D2-R2 已关闭**，2026-10-16）ETL 落库路径（`storage.BulkInsert` →
`stock_fundamentals`）的 mapper 列集曾缺 `ann_date`，且含幻影列
`source`/`ingest_time`（真库无此二列，2026-10-16 `information_schema`
实测，内联 DDL 同样没有）——两病各一半：缺 `ann_date` 时生成列
`available_date = COALESCE(ann_date, trade_date)` 退化成报告期截止日
（`DataItem.TradeTime` = end_date，见 tushare adapter `fetchFundamentals`），
三季报（9/30 截止、10/25 披露）在 9/30 即可见；幻影列则让该路径**每一行
INSERT 直接 `column does not exist`**，从未在真库跑通。现已：列集补
`ann_date` 并删幻影列（列序与 DDL 对齐；`created_at`/`available_date`
不写——前者有 DEFAULT，后者是生成列），`buildInsertArgs` 对 `ann_date`
**显式判空**（typed nil / 零值 / 键缺失一律落 NULL；string/float 冒充
fail-loud 跳行计数，与数值列强转失败同形）。守卫见
`pkg/storage/bulk_insert_fundamentals_pit_test.go`：真库读回
`available_date` = 披露日且 ≥ 报告期截止日、缺失落 NULL 回落 trade_date
（与生产路径 `SaveFundamentalBatch` 同形）；破坏两腿（摘 `ann_date` /
加回幻影列）均红。**仍登记**：`ETLPipeline.Process` 零生产调用方
（DATA-08；2026-10-25 QT-40 H4 ① 之后重新实测仍为零 —— 曾经唯一的两个调用点
`capital_flow_executor.go` / `top_list_executor.go` 已改成投点，`pkg/data/source/etl.go`
只剩定义本身，repoguard 的白名单同批清空为空名单），本路径当前不可达，修复消灭的是**潜在洞**而非现行前视；
`ohlcv_daily_qfq` 的 mapper 列集存在同类幻影列问题（其他数据类型列集，
另立）；ETL 路径不写 `end_date`（wire 未承载该字段），
`GetFundamentalsSnapshot` 的 `ORDER BY available_date DESC, end_date DESC`
对 ETL 行退化为 end_date=NULL（DESC 默认 NULLS FIRST）——单期查询无影响，
多期同可用日的 tiebreak 偏差留待评估。

### 透明路由

调用方**声明频率**，不感知存在哪张表：

```go
Router.Bars(ctx, freq, symbol, start, end) ([]market.OHLCV, error)
```

| 声明频率 | 取数路径 | 数值口径 |
| --- | --- | --- |
| 1d | ohlcv_daily_qfq 直查 | 与遗留 storage.GetOHLCV 逐字段相等（回归红线：集成测试对拍，D1 ③5） |
| 1m | ohlcv_minute 直查 | 原样返回：表内 `volume` 由 BIGINT 承载，单位**股**；`amount` → `Turnover`，单位 **CNY**（单位口径与源侧实测状态见「行情表数值单位」） |
| 15m | 1m 直查 + 聚合 | 见「聚合口径」；不物化 |
| 其他 | **fail-loud 报错** | 拒绝静默回退 |

start/end 语义：1d 按交易日闭区间（trade_date BETWEEN）；1m/15m 按
时刻闭区间（ts BETWEEN）。

**日内跨度边界（REV-01）**：1m/15m 单次请求的跨度上限 `maxIntradaySpan` = **366 自然日**
—— 单标的约 243 交易日 × 240 根/日 = **58,320 行**，× 实测 `unsafe.Sizeof(market.OHLCV)`
= 144 B/行 ⇒ 切片本体 **8.4MB**（含 symbol 字符串背板约 9.3MB）。超限 **fail-loud 报错**，
报错里点名已支持上限、当前请求跨度（两者都换算成自然日，因为纯 Duration 串读不出
「超了多少、该切几片」）与下一步动作「切片分次取」；不静默截断，也不做无上限全量加载。
1d 不受该上限约束（日线单票量级可接受）。

三点别读混：① 上限按**自然日**而非按行数 —— 每日 bar 数不同的市场同一跨度行数不同
（A 股 240 根/日、美股 390 根/日，D7/D9 国外线到位后同一跨度约差 1.6 倍），所以它是
**内存量级护栏**，不是"最多 N 行"的保证；② 与上表 15m 那行的「不物化」不矛盾 —— 那句说
15m 结果**不落库**，本边界管的是「分钟行先读进内存再聚合」这一步；③ 判定在**库层**，
今天 `Router.Bars` 还没有 HTTP 消费面（全仓零生产调用方，实测），将来接线方要负责把这个
error 映射成 400。

### 聚合口径（1m → 15m / 1d）

**主口径**：开 = 首笔开，高 = 期间最高，低 = 期间最低，收 = 末笔收，
量 = 期间合计（turnover 同比合计）。

**边界三细则**（蓝图 §9 #2 的归属地，2026-10-14 落定在此）：

1. **午休断点**：15m bucket 按会话内时钟对齐，**不跨午休**。每日 16 个：
   上午 09:30 / 09:45 / 10:00 / 10:15 / 10:30 / 10:45 / 11:00 / 11:15，
   下午 13:00 / 13:15 / 13:30 / 13:45 / 14:00 / 14:15 / 14:30 / 14:45。
2. **集合竞价**：开盘竞价打点（09:15–09:25；实现口径为早于 09:30 的
   打点）并入首个上午 bucket（09:30，开价取竞价成交价）；收盘竞价打点
   （14:57–15:00，含 15:00:00 收盘价打点）并入末 bucket（14:45）。
   上午收盘打点（11:30:00）对称并入上午末 bucket（11:15）——下午收盘
   打点接纳、上午收盘打点拒收没有口径理由；且 Tushare 1m 普遍含 11:30
   整点 bar（mootdx 导出不带），两种分钟形态在入站处兼容（REV-04，
   2026-10-15）。
3. **停牌日**：当日无 1m bar → **不产出**聚合 bar（缺失，不零填充）；
   半日停牌 → 已覆盖 bucket 照常产出、未覆盖 bucket 缺失。

另外两条硬规则：

- **时段外 bar fail-loud**：早于 09:15、落在午休（11:30–13:00）、晚于
  15:00 的打点 → 聚合器报错，不静默丢弃（静默丢 bar = 悄悄改口径）。
- **秒级精度**（REV-04，2026-10-15）：时段边界按秒判定——整点收盘打点
  （11:30:00 上午收盘 / 15:00:00 下午收盘）合法，分别并入 11:15 /
  14:45 bucket；边界带秒/亚秒的打点（11:30:01+、15:00:01+，含
  15:00:00.000000001 这类亚秒越界）拒收。分钟粒度判定会把 15:00:30 与
  15:00:00 混同，静默放宽口径边界——标准分钟 bar 秒恒 0 使该路径实际
  不可达，但非标数据不该靠「恰好没出现」活着。
- **不发明语义**：聚合 bar 的 TradeDays 恒 0、LimitUp/LimitDown 恒
  false（前者无消费方，后者需日线参考价，属 D6 按需计算）；1d 聚合的
  Date 用 UTC 零点，与日线表扫描形态一致，保证两种 1d 口径可比。

### 按内核翻译层

- **Go 侧直吃规范层**：`pkg/marketdata.Router` 是唯一读路径（见
  「透明路由」）。
- **NT 侧**（nautilus_trader 内核）：`nt-sidecar/tools/export_bars.py`
  是第一条实现，经 `nt-sidecar/sidecar/mapping.py` 的映射表把规范层行
  数据翻译成 NT `Bar()` 构造参数——**加一种数据类 = 映射加一行**
  （`nt-sidecar/tests/test_d1_mapping.py` 钉住）。
- **跨语言字面量契约**：Python `FREQ_1D = "1d"` 等常量与 Go
  `market.Freq1d` 等**逐字相同**，翻译层测试双向钉住（改一侧即红）。
- export_bars 换算：trade_date → UTC 午夜纳秒（与 daily 表 DATE 扫描形态
  一致）；volume 取规范层的**「股」**（tushare 的「手」由 pkg/data 同步侧
  按 sharesPerLot 换算，存量由 migration 052 对齐），导出层只要求它是整数
  （as_quantity 的整数纪律），不再做单位换算。

### 护栏（棘轮 + 防漂移）

1. **物理表直连棘轮**（`internal/repoguard/canonical_layer_test.go`）：
   非测试 Go 文件中出现 `ohlcv_daily_qfq` / `ohlcv_minute` 字符串字面量
   （SQL / DDL / 表名常量）的，只允许 `pkg/marketdata`（Router）与
   `directTableAccessBaseline` 登记的遗留文件。**只减不增**：新开直连
   路径 = 红；基线文件被清理 = 红（逼着删条目——白名单不许替已消失的
   违规打掩护）。
2. **防漂移测试**（`e2e/guard/spec_drift_test.go`）：上文三张字段表 +
   频率词表与 Go 类型反射比对，双向缺失都红。
3. **翻译层测试**（`nt-sidecar/tests/test_d1_mapping.py`）：Python 映射
   表与 Go 常量逐字一致；`bar_kwargs_for_row` 产出与 export_bars 消耗
   自洽。

## 因子定义 Schema（Factor Definition，D3）

> **历史取证口径（2026-11-30 标注）**：定义库的读写仍在 `tellurion-contracts:domain` +
> `pkg/storage`，但本节引用的公式求值 / 取数实现（`pkg/data/factor_*.go`）已随
> `SVC-CORE-DATA-RETIRE` 移出本仓；`public.factor_cache` 亦已于 2026-11-12 删表
> （`CORE-FACTOR-CACHE-RETIRE` / Migration 066），因子值改 run 级内存物化。
> 下文涉及 `pkg/data` 的路径按「当时位置」读，不得据此重建表或包。

> ADR-031 蓝图 §5.2/§6 三期①：因子定义从 Go 代码迁入「库里公式」，因子名
> 注册表从「代码冻结」改「库管理 + fail-closed」。**语义不放松**：名册
> 本身仍是冻结协议，变的是定义的存放与分派方式。

### 定义骨架（一个样，三种内核 + pending）

<!-- drift:factor_definition -->
| 字段 | JSON | 含义 |
|---|---|---|
| Name | name | 因子名。必须落在冻结名册（`domain.ParseFactorType`）内——D3 不放开「谁可以是新因子」 |
| Kernel | kernel | 计算内核：leaf / formula / code / pending |
| Formula | formula | leaf/formula 型的公式文本（`pkg/expression` DSL）。pending 型为空 |
| Validity | validity | 可选域过滤公式：与 Formula 同形求值，逐点非零（且非 NaN）才产出分数——输入落在数学定义域外（PE<=0、价格<=0）= 缺失，不是 0 分 |
| CodeRef | code_ref | code 型的 Go 出口标识（`pkg/data/factor_registry.go` 绑定表）。未知标识 fail-closed |
| Caliber | caliber | 口径标签：z-score / rank / raw。随分数走，苹果橘子不混用 |
| InputFields | input_fields | 消耗的规范层字段名（D1 字段词表 / expression fieldRegistry / equitydeep 契约字段码）。pending 型为空 |
| EffectiveFrom | effective_from | 生效日（YYYY-MM-DD，字符串契约——格式校验在 Go 侧） |
| Lookahead | lookahead | 前视纪律声明：横截面行情因子 = `trade_date`；纵向财报因子 = `ann_date<=trade_date`（PIT 在 storage 层强制） |
| Lookback | lookback | 公式型求值窗口（自然日）。code 型留 0 |
<!-- /drift:factor_definition -->

**产出 schema**（策略看到的那一半）不变，仍是 D1 冻结的 `FactorOutput`：
因子名 / 日期 / 股票 / 值（`*float64`，nil=缺失）/ 口径 / 频率 / 可见时间点。

### 内核四态

| 态 | 求值路径 | 冻结名册的因子 |
|---|---|---|
| leaf | 表达式引擎（字段直取） | quality（`roe`） |
| formula | 表达式引擎（叶子 + 算子） | momentum（`close / ts_delay(close, 20) - 1`）、value（`1 / pe`）、**market_activity**（`turnover_rate / ts_mean(turnover_rate, 20) - 1`，D5 新增） |
| code | Go 出口（`CodeRef` 绑定闭包） | 纵向 5 因子——单季差分 / TTM 桥接 / 跨期趋势需要财报期坐标，表达引擎的求值模型是日频数字序列、没有「季」维度，**不硬凑公式**（D3 判据） |
| pending | 不计算，fail-closed 报「已登记未定义」 | size / volatility / growth——名册有名字、计算线从未实现，**不发明数学定义** |

### 版本哈希纪律（可复现的铁律）

- `VersionHash = SHA-256(canonical JSON)`：字段全量进哈希（InputFields
  排序后），**改公式 = 新哈希天然成立**；方法是派生的，结构体里没有
  hash 字段——没有可篡改的存储入口。
- 库里存的哈希（`factor_definitions.version_hash`）写入时以派生值为准，
  加载时重新 derive 比对：不符即拒绝加载（`pkg/storage/factor_definition.go`，
  有测试钉住）。
- 同一次回测全程持同一 `Registry` 快照：定义不可能在计算中途被换掉
  （`Registry` 构造时定稿、之后只读）。

### 计算分派（registry 驱动）

```
FactorComputer.ComputeFactorByName(ctx, name, date)
  → Registry.Definition(name)        未登记 → ErrFactorNotRegistered（带可用清单）
  → code    → CodeRef 闭包（原 Compute*Factor 方法）
  → formula → 表达式引擎现算（Formula + Validity）
  → leaf    → 同上（公式即单 identifier）
  → pending → ErrFactorKernelUndefined
```

`ComputeAllFactors` 的因子清单 = 注册表投影（定义序），报告顺序与原
硬编码列表一致（可观测行为不变）；pending 因子显式进
`FactorBatchReport.Skipped`——「没算」必须说出口（AUD-15 同款纪律）。
公式型因子的窗口由定义 Formula 钉死：改窗口 = 改定义 = 新哈希，这是
版本纪律，不是退化。

### 数值回归红线

公式库版 vs 原代码版**同输入同输出**（`pkg/data/factor_formula_test.go`
对拍测试）：momentum / value / quality 三因子 raw / z-score / percentile
三列全等，域过滤（PE>0、ROE>0、两端价格>0）由 Validity 复现，历史不足
（动量不足 20 根 bar）由 `ts_delay` 窗口不足给 NaN → 缺失复现。

### 护栏（棘轮 + 防漂移）

1. **因子注册表护栏**（`internal/repoguard/factor_registry_test.go`）：
   非测试 Go 文件引用 `Compute*Factor` 内核方法（定义/绑定表三文件除外）
   = 绕过 registry 直调内核 → 红；同一 composite literal 内聚集 ≥3 个
   名册常量 = 库外重建清单 → 红。**只减不增**（基线带裁决理由）。
2. **种子词表测试**（`pkg/data/factor_registry_test.go`）：种子定义的
   财报字段码字面量与 `equitydeep.FieldX` 契约常量逐一比对，防漂移。
3. **防漂移测试**（`e2e/guard/spec_drift_test.go`）：本节目定义骨架表
   与 `domain.FactorDefinition` 反射比对，双向缺失都红。

### 已知边界（D3 如实登记）

- size / volatility / growth 三因子**无计算线**（全仓无 Compute* 出口、
  无数学定义）：D3 登记为 pending，不发明定义。查询它们得到的是
  fail-closed 报错而非静默 0——定义补齐属后续工单。
- 公式型因子的 universe 规则：全 market 字段 → OHLCV 出现过的股票；
  全 fundamentals 字段 → 财报快照股票；混源 → 并集（缺侧 NaN → 缺失）。
  种子名册的公式型因子均单源；混源并集路径在取数侧已实现，将来名单若
  扩出混源公式因子会一次拉齐多张来源表——成本面见下条。
- `pkg/backtest/cache/factor_cache.go` 的回测预热清单是存量库外清单
  （基线登记），收敛到 Registry 读取留待 D6。**该文件与已删表 `public.factor_cache`
  只是同名**：它是一份回测预热名单，不是因子值缓存，不在删表范围内。
- **公式型因子现算的取数成本形状（REV-02，2026-10-16 登记）**：
  `loadFactorSeries`（`pkg/data/factor_formula.go`）按（计算日 × 因子）
  各自拉取窗口数据，**无跨因子、跨日共享**。来源形状逐类实测
  （2026-10-16，本机库）：market 源 → `GetOHLCVForDateRange` **无 symbol
  过滤 = 全市场区间扫描**，Lookback=30 自然日窗口内 5,569 标的 ×
  22 交易日 = 122,097 行，单次端到端实测 1.22s（psql 全列取回，
  不含 Go 侧 scan 开销，量级口径与工单「秒级」一致）；activity 源 →
  `GetMarketActivityForDateRange` 同为全市场区间扫描
  （`market_activity` 现 0 行，形态同构）；fundamentals 源 →
  `GetFundamentalsSnapshot` 单日快照，非区间扫描（`stock_fundamentals`
  现 0 行）。
  **放大面 = 计算日数 × 当日行情/活跃度系因子数，且当下系数是 1 不是
  3**：真正打全市场区间扫描的只有 momentum；value / quality 走财报单日
  快照，market_activity 扫现 0 行的活跃度表。**计算名册当下是编译期
  种子**——`NewFactorComputer` 只装 `BuiltinFactorDefinitions`
  （`pkg/data/factor.go:62`），库里 `factor_definitions` 表是种子向库
  的投影（`SyncFactorDefinitions`），反向读取 `LoadFactorDefinitions`
  与 D4/D8 的登记线**零生产调用方**。所以「系数随登记数增长」不是
  已成立的事实，而是**接线后即出现的放大面**：把 DB 名册接进计算注册
  表的工单，必须连同本条成本形状一起读——每登记一个行情系公式因子，
  批量回填就多一次全市场区间扫描。`ComputeFactorsForRange` 历史回填
  N 日即 N 个批次串行推进，`ComputeAllFactors(parallel=true)` 则批内
  并发各拉各的。**适用面结论（本期裁决 (a2)：登记成文，不做共享
  预取）**：单日按名路径里行情系因子一次全市场扫描、财报系因子一次
  快照，量级可接受，**保留现状是有意的，不是遗漏**；批量回填在预取
  落地前须自控视野（分区间跑、错峰跑），跑出来的「慢」是形状如此，
  不是代码坏。共享预取（请求级缓存 / 按「日区间 × 来源表」预取一次，
  数值与现路径对拍一致）的兑现面在「名册扩量接线」落地之后，届时另立
  工单——那是对拍纪律下的独立行为变更，不该夹进文档登记单。

### 已知边界（D1 如实登记）

- （**已关闭**，2026-12-01 `DATA-OHLCV-NULLABLE-FIELDS`）分钟表 `amount` 可空时
  `Turnover` 记 **nil**（契约已改三态），不再折 0；bar 级「无 bar = 缺失」不受影响。
- 分钟 / 实时 / 境外线三张表的 volume·amount 单位**只有规定、没有实测**（表内 0 行，
  且源都没接线）：DATA-05 2026-10-15 核对到日线 fallback 链整条不可达 ——
  mootdx 以 nil transport 注册（`Enabled()=false`）、eastmoney 的 `Fetch` 对
  `ohlcv_daily` 直接 `ErrUnsupported`、`ETLPipeline` 当时零调用方。灌数前必须
  先实测源侧口径并在同步边界换算到规范层，否则就是 DATA-04 的坑换个表重演。
  单位口径见「行情表数值单位」，机械守卫见 `cmd/data/ohlc_units_guard_test.go`。
  链本身的状态由 **DATA-08（2026-10-16）收口**为「明确停用 = 纯观测面」，
  接线计划在 **DATA-10（2026-10-16）** 兑现 —— 注意兑现范围：今天只有
  `capital_flow:[eastmoney]` 这一条接进了作业层，上面这三张表的源**仍未接线**，
  本条的「只有规定、没有实测」对它们一字未改地继续成立。
  见「Adapter registry & fallback chain」节的实况与 `internal/repoguard/
  registry_etl_wiring_test.go` 的白名单。
- 会话边界秒级精度与 11:30 bar 形态（REV-04，2026-10-15）：
  `checkInSession` 按秒判定，11:30:00 并入 11:15 bucket、15:00:00
  并入 14:45 bucket（收盘打点对称接纳）；11:30:01 / 15:00:01 及
  亚秒越界打点拒收。Tushare 1m 的 11:30 整点 bar 与 mootdx（无该
  bar）两种分钟形态在聚合入站处兼容，无需同步侧 normalize——D6 灌
  Tushare 1m 前无需为此加处理。
- 15m 不物化：每次取数实时聚合；分钟表数据量上来后的物化 / 预聚合属
  后续性能工单，不在 D1 范围。
- 既有两表明细数据不迁移（D1 ④ 非目标）：迁移 = 消费方逐个切 Router，
  由棘轮基线逐条销号。

---

## 因子注册表治理细则（Factor Registration，D4）

> **历史取证口径（2026-11-30 标注）**：登记协议的**形状**（`domain.FactorDefinition` /
> `RegistrationBook`）仍是现行契约，但本节引用的 `pkg/data/factor_governance.go`
> 已随 `SVC-CORE-DATA-RETIRE` 移出本仓（现归 `tellurion-data`）；本仓今天保留的是
> `pkg/mining` 治理层与 `pkg/storage` 的持久化投影。按路径施工前先确认归属。

> ADR-031 蓝图 §5.2 三条铁律、§6 协议变更纪律、§9 #3（参考外部门户信号
> `content_hash` 幂等先例）。D3 把因子定义从代码搬进库（「库里公式」），
> **D4 定「进库之后的纪律」**：谁在什么时候把哪一版定义接进来、哪一版被
> 回滚。语义不放松——名册仍是冻结协议，登记不是「写个字符串进库」。

### 登记记录（一条登记 = 定义快照 + 登记人）

<!-- drift:factor_registration -->
| 字段 | JSON | 含义 |
|---|---|---|
| Definition | definition | 登记时的**定义快照**（`FactorDefinition`）。改公式必须新登记一份（新哈希），老快照原样留存——「回滚后老版本仍可复现」的载体，自包含、不依赖别处还留着旧定义对象 |
| VersionHash | version_hash | 登记的版本指纹（四样之「哈希」）。**记录而非权威**：写入/加载都以 `Definition.VersionHash()` 重新 derive 比对，不符即拒收（与 D3 `factor_definitions.version_hash` 同款纪律） |
| Registrar | registrar | 登记人（四样之「登记人」）：谁把这一版定义接进来的。非空（纯空白不算） |
| ProposedBy | proposed_by | 提出人（治理三角色之一，ADR-045 D6）。登记即提出，缺省 = 登记人。非空 |
| ValidatedBy | validated_by | 验证人（精验签核人）。与提出人必须不同一人，除非带有限期例外（`exception_expires_at` + `exception_reason`） |
| ApprovedBy | approved_by | 批准人（转正签核人）。不得与提出人、验证人同人，例外同上 |
| ExceptionExpiresAt | exception_expires_at | 角色例外的到期时刻（破例有限期，到期即失效）。有值时必须同时有 `exception_reason` |
| ExceptionReason | exception_reason | 角色例外的原因（审计「为什么破例」） |
| Evidence | promotion_evidence | 转正证据包引用与哈希（ADR-045 D5）：精验报告 / 5+1 结果 / OOS 指标的**证据坐标** + `dataset_snapshot_hash` + 定义 hash（必须 == `version_hash`）。正文落 orchestration，账本只存引用——`Status=approved` 时必填 |
| Status | status | 生命周期态（ADR-045 D2 六态）：draft（登记未验）/ screened（过海选）/ validated（过精验）/ approved（审批通过，带证据，可被新引用解析）/ production（已上线，可解析）/ retired（退役，不再对外），外加 rolled_back（回滚标记：新引用不再命中，钉住的历史引用仍可读） |
| RunIdentity | run_identity | 这一版绑定的 run 身份（B5）：`run_spec_hash`（**由 run 自己的 spec 派生**，不收外部值）/ `dataset_snapshot_hash` / `data_version` / `seed`（指针：nil = 没给，≠ 0）/ `comparison{segment(train\|test), start_date, end_date, commission_rate, slippage_rate}`。整块**可选但全有全无**：nil = 没绑定 run（读面如实报 identity 缺席），非 nil 必须处处填满，缺一项即拒收（Migration 081 的库层 CHECK 同口径） |
| RegisteredAt | registered_at | 登记时刻（审计「何时」） |
| RolledBackAt | rolled_back_at | 回滚时刻。仅 Status=rolled_back 时有值 |
| RolledBackBy | rolled_back_by | 回滚人。仅 Status=rolled_back 时有值 |
| RollbackReason | rollback_reason | 回滚缘由（审计「为什么」）。仅 Status=rolled_back 时有值 |
<!-- /drift:factor_registration -->

> 六态迁移的唯一允许边表在 `tellurion/pkg/domain.CanTransition`（进程内账本与库
> 写路径共用一张表）；`validated` / `approved` 只能经治理签核入口
> （`MarkValidated` / `Approve`）进入——普通迁移入口显式拒绝这两态，
> 避免「不带证据的 approved」绕过证据包。状态枚举、角色列与证据包的 DDL 为
> Migration 069 / 070 / 071（`docs/migrations/`）。

### 四样齐全（fail-closed，缺一拒收）

一条登记**四样齐全**方可生效：**公式、哈希、登记人、生效日**。

| 四样 | 载体 | 校验 |
|---|---|---|
| 公式 | `Definition` 的内核体（leaf/formula 的 `Formula`、code 的 `CodeRef`） | `Definition.Validate()` 逐型校验；pending 态无内核体 → 拒收（`four-required: formula`） |
| 哈希 | `VersionHash` | 非空且 == `Definition.VersionHash()`（同一算法：canonical JSON 的 SHA-256，见 D3） |
| 登记人 | `Registrar` | `strings.TrimSpace` 非空 |
| 生效日 | `Definition.EffectiveFrom` | `YYYY-MM-DD`（由 `Definition.Validate()` 覆盖） |

校验在**两道关卡**共同守住（`tellurion-contracts:domain/factor_registration.go` 的
`FactorRegistration.Validate` + Migration 053 的 DB CHECK）：连「绕过写入
路径直接 INSERT」也被库拒绝（registrar 非空 + 内核体存在 + 状态枚举）。

登记（`pkg/data/factor_governance.go` 的 `RegistrationBook.Register`）在四样
之外**再过一道 D3 注册表闸门**（公式可解析 / 过 L1 / identifier↔输入字段
双向相等 / 输入字段 ⊆ 规范层字段词表 / code_ref 已绑定）——登记不是「写个
字符串进库」，是「这一版定义真的能算」。同一 `(因子名, 版本哈希)` 重复登记
= 幂等 no-op；改内容必然改哈希 → 新行（`ErrRegistrationDuplicate`）。

### 回滚语义（钉死 —— 可复现性红线）

回滚 = **新引用不再命中该版本，历史回测仍能引到老版本**。两种引用解析：

| 引用 | 入口 | 语义 |
|---|---|---|
| 新引用（按名） | `RegistrationBook.ResolveEffective(name)` | 命中该因子最新的 **active** 版本；被回滚的版本不参与。无在册版本 → miss（`ok=false`，不凑默认定义） |
| 历史引用（按哈希） | `RegistrationBook.ResolvePinned(name, hash)` | 按 `(名, 哈希)` 精确锁定，**无论是否已回滚都命中**——历史回测钉着「当时那一版哈希」跑 |

因此「登记 v1 → 登记 v2（新引用抬到 v2）→ 回滚 v2（新引用回落到 v1，
钉 v2 的历史引用仍命中）」是可演练、可测试的确定性行为
（`pkg/data/factor_governance_test.go`）。回滚**不删版本行**，只把该行
`status` 置 `rolled_back` 并留痕——老定义快照原样在库，复现链不断。

### 审计留痕（谁 / 何时 / 改了什么 / 为什么）

每次登记与回滚各留一条 `RegistrationAuditEntry`（`factor_registration_audit`
表）：「谁」=`Actor`、「何时」=`At`、「改了什么」=`VersionHash`（内容指纹）
+ `Detail`、「为什么」=`Reason`。登记/回滚缺 actor 一律拒收（审计「谁」不可缺）。

### 并发语义（进程内账本是并发安全类型，REV-03）

`RegistrationBook` 是**可变**账本，与 D3 `Registry` 有别——后者是构造时定稿的
**不可变快照**（读侧无需加锁），前者写路径直接改索引 map、登记序 slice、审计
slice，故自持 `sync.RWMutex` 成为**并发安全类型**：

| 路径 | 方法 | 锁 |
|---|---|---|
| 写 | `Register` / `Rollback` | `mu.Lock`（整个方法是一个写事务：校验 + 去重 + 落账 + 留痕原子完成） |
| 读 | `ResolveEffective` / `ResolvePinned` / `Registrations` / `Audit` | `mu.RLock` |

读路径在写事务边界上取到自洽快照——不会看到「map 已写一半、审计还没补」的
撕裂中间态。锁只护**进程内**账本：签名与治理语义（四样校验、回滚保复现、审计
字段）均不变；DB 侧落库的并发由调用方事务管理（另立），HTTP 接入面另立。将来
接「登记 / 回滚」的 HTTP 或后台入口时，并发写不再退化成 map 并发写（panic 或
静默丢登记与审计留痕）。

### 演练记录（D4 ⑤1：登记 → 被公式引用 → 回滚）

可执行形态在 `pkg/data/factor_governance_test.go`
（`TestRegistrationBook_Drill_RegisterReferenceRollback`）：逐步断言等价于
逐步截图——① 登记 v1（审计 +1，新引用命中 v1）；② 解析出的定义过计算闸门
（`NewRegistry`，即「被引用」）+ 登记 v2 抬新引用、钉 v1 历史引用仍命中；
③ 回滚 v2（审计 +1，新引用回落 v1、钉 v2 历史引用仍命中）。

### 护栏与测试

1. **四样拒收**（`tellurion-contracts:domain/factor_registration_test.go`）：8 例表驱动
   （缺公式/空公式/空哈希/哈希不符/空登记人/纯空白登记人/空生效日/生效日
   格式错）+ 未知状态 + 陈旧哈希。
2. **登记与回滚 fail-closed**：重复登记、回滚未登记/已回滚/缺 actor。
3. **破坏验证**（`pkg/storage/factor_registration_test.go`）：绕过写入路径
   直接 INSERT（缺 registrar / 缺内核体 / 未知状态）→ DB CHECK 拒收（护栏
   红）；走正常写入路径 → 绿。另钉「库行被绕过改坏 → 加载时哈希校验拒载」。
4. **防漂移测试**（`e2e/guard/spec_drift_test.go`）：上表
   `factor_registration` 锚点与 `domain.FactorRegistration` 反射比对，双向
   缺失都红。
5. **并发语义**（`pkg/data/factor_governance_test.go`，REV-03）：
   `TestRegistrationBook_ConcurrentRegisterResolveRollback` 在 `-race` 下把写侧
   （Register/Rollback）与读侧（Resolve*/Registrations/Audit）并发交叠，钉住
   写侧锁——并发下不撕裂；且同因子双版本并发登记**去重封闭**（恰好 1 成功、
   其余 `ErrRegistrationDuplicate`），并发回滚同样恰好 1 成功。

### 实现指针

- 治理核心类型与校验：`tellurion-contracts:domain/factor_registration.go`
- 进程内账本（登记 / 回滚 / 版本解析）：`pkg/data/factor_governance.go`
- DB 侧持久化与审计：`pkg/storage/factor_registration.go`
- DDL：`pkg/storage/postgres.go` Migration 053（`factor_registrations` /
  `factor_registration_audit`）+ `docs/migrations/053_add_factor_registrations.sql`

---

## 新数据源样板：挂新数据 → 可挖因子（D5）

> **历史取证口径（2026-11-30 标注）**：本节的落点是**当时**本仓的数据面实现
> （`pkg/data/...`、`cmd/data/...`）。这些包已随 `SVC-CORE-DATA-RETIRE`（2026-11-08）
> 移出本仓；新数据源接入今天在 `tellurion-data` 施工，本仓只保留只读消费面
> （`pkg/marketdata` / `pkg/expression` / `pkg/storage`）。步骤留档可作模板参考，
> 路径不作现状依据。

**目标口径**（蓝图 §4.4 / §6 三期②）：接入**一个**新数据源，翻译进规范层 +
按 D2 契约注册 + 写**一个**引用它的公式因子并算出按日分数序列——打样
「挂新数据 → 可挖因子」全链路；多源接入后续一源一单。

### 端到端步骤留档（后续一源一单的模板）

| # | 步骤 | 落点 | 证据 |
| --- | --- | --- | --- |
| 1 | **前置核实**：官方 API 文档 / 时间戳语义 / token 配额，实测不臆断 | 本单上下文（见下「实测记录」） | 真 token 逐接口探测（`daily_basic` code:0，5563 行/日） |
| 2 | **存储层**：Migration 056 建 `market_activity` 表 + 读写面 | `pkg/storage/postgres.go` / `pkg/storage/market_activity.go` | 真库往返 / 幂等 / PIT 上界三测试绿 |
| 3 | **领域层**：规范层数据类 | `tellurion-contracts:domain/market_activity.go` | SPEC 本文件字段表 + 漂移锚点 `activity`（反射双向比对） |
| 4 | **connector**：adapter + 声明 + 注册 + kill-switch | `pkg/data/source/tushare_daily_basic_adapter.go` / `declarations.go` / `cmd/data/registry_init.go` | 契约注册 / 声明政策 / Fetch 汇总落库测试绿 |
| 5 | **数据层**：Tushare 拉取 + normalize + 幂等落库 | `pkg/data/tushare_daily_basic.go` | 缺失≠0 / 脏值跳过 / 全跳过 fail-loud 测试绿 |
| 6 | **语言层**：新数据字段进表达式词表（新来源 `activity`） | `pkg/expression/registry.go`（`FieldSourceActivity` + `TableMarketActivity`） | 可用性地图 / 来源声明 / 跨包能力护栏测试绿 |
| 7 | **因子**：公式因子定义入库 + D4 登记四样 | `tellurion-contracts:domain/factor_def_seed.go` / `tellurion-contracts:domain/factor.go`（名册） | 手算值钉死 / 缺失≠0 / 历史不足 / PIT 不可见测试绿 |
| 8 | **策略侧供给**：`OHLCVDataProvider` 供应活跃度字段（未注入 → 明确报错） | `pkg/strategy/expression/data_provider.go` | 能力清单双向相等护栏绿 |
| 9 | **集成测试（真库贯通）**：注册 → 同步 → 因子出分，真 adapter → 真 PostgresStore → 真 `factor_cache`（**历史**：该表已于 2026-11-12 删除，判据改为 run 级物化读回） | `pkg/data/source/daily_basic_integration_test.go` | 手算分落真库 / 重放幂等 / 晚于计算日的观测不可见（真 SQL 上界），用例自清且复核归零 |

### 实测记录（要求①：不实测不动工，2026-10-15）

真 token 逐接口探测（`20261014` 数据）：可访问 —— `daily_basic`（5563 行，
换手率/量比/市值族）、`moneyflow`（5574 行）、`index_dailybasic`（指数换手率）、
`top_list`（73 行）、`daily`（5563 行）；无权限（40203）—— `bak_daily` /
`limit_list_d` / `limit_step` / `ths_hot` / `hm_list` / `hm_detail` / `kpl_list` /
`stk_factor` / `stk_factor_pro` / `moneyflow_ind_dc`。

**选型结论**：取 `daily_basic` 换手率族做「市场活跃度」。理由：换手率
是活跃度的教科书定义（成交量/股本），单位（%）无歧义、无需单位实测
（对比 `moneyflow` 金额单位未实测，按项目纪律不实测不声明）；且
`daily_basic` **未被任何现有链路使用**（现有 fundamentals 走
`fina_indicator`），是真新数据类。单交易日一次请求（全市场约 5.5k 行/日，
官方单次上限 6000），按日迭代、跨度上限 400 日（自己的配额保护，非上游
文档限额）。

### 名册协议变更记录（D5，正式变更）

D3 之后**第一个新增名册名** `market_activity`（`domain.FactorMarketActivity`）。
依据蓝图 §6「协议变更纪律」：因子名清单是冻结面，改注册表管理是正式契约
变更、审计要求更高。D5 是「挂新数据 → 可挖因子」全链路样板——不新开名册名，
新数据源的公式因子无处登记（size/volatility/growth 三个 pending 名语义上都不
接受活跃度数据，硬塞 = 发明数学定义）。故走正式变更：加名 + D3 十字段骨架
定义 + D4 登记四样（公式/哈希/登记人/生效日，演练见
`pkg/data/factor_market_activity_governance_test.go`）+ 本文件与蓝图同步留痕。
**不放松任何既有校验**：`Definition.Validate` / `NewRegistry` 六重 fail-closed /
`RegistrationBook` 四样齐全，全部照旧适用于它。

### 因子定义（market_activity）

| 项 | 值 |
| --- | --- |
| 内核 | `formula`（表达式引擎） |
| 公式 | `turnover_rate / ts_mean(turnover_rate, 20) - 1`（异常活跃度：当日换手率 / 近 20 日含当日平均换手率 − 1） |
| 域过滤 `Validity` | `turnover_rate > 0 and ts_mean(turnover_rate, 20) > 0` |
| 输入字段 | `turnover_rate`（D1 规范层新字段，来源 `activity`） |
| 口径 | `z-score` |
| 前视纪律 | `trade_date`（横截面日频因子；`after_close` 声明的取数侧由 `GetMarketActivityForDateRange` 的 `trade_date <= end` 执法） |
| 生效日 | `2026-10-16`（D5 落地日；用户批准于 2026-10-15） |

**为什么不是裸换手率（leaf）**：水平值受个股流通盘结构影响不可比，相对
自身历史的偏离才是关注度**变化**信号（Barber & Odean 注意力机制的作用量
是注意力冲击而非水平）。

### 破坏验证（改坏 → 红 → 还原 → 绿）

| # | 破坏 | 目标测试（红） |
| --- | --- | --- |
| ① | 声明 `after_close` → 改宽成盘中可见（`custom` + fetch_time 表达式） | `TestDailyBasicDeclaration_MustBeAfterClose`（source 包） |
| ② | 取数上界 `trade_date <= end` → 去掉上界/改方向 | `TestMarketActivity_RangeQueryIsPITBounded`（storage 真库）+ `TestMarketActivityFactor_FutureRowsAreInvisible`（因子链路）+ `TestD5Integration_RegisterSyncComputeScores` 第④步（真库贯通） |
| ③ | 摘掉「有行但全跳过」的 fail-loud 闸门 | `TestFetchDailyBasic_FailsLoudWhenAllRowsSkipped`（data 包） |

**另有一条结构护栏顺带执法**：AUD-42 的
`TestNoHandRolledPostgresDSNAssemblyOutsideStorage`（`pkg/storage` 是唯一
DSN 构造点）——集成测试初版手拼 DSN 被它当场判红，改为
`storage.BuildDSN(DatabaseConfig{...})` 后过。这类「新代码撞上既有护栏」
是护栏在正常工作，不是障碍。

### 实现指针

- 领域类型：`tellurion-contracts:domain/market_activity.go`；名册与假设：`tellurion-contracts:domain/factor.go`；
  种子定义：`tellurion-contracts:domain/factor_def_seed.go`
- 存储：`pkg/storage/market_activity.go` + Migration 056
- 数据层：`pkg/data/tushare_daily_basic.go`；connector：
  `pkg/data/source/tushare_daily_basic_adapter.go` + `declarations.go`
- 语言层：`pkg/expression/registry.go`（`FieldSourceActivity`）；策略侧供给：
  `pkg/strategy/expression/data_provider.go`
- 因子计算链路：`pkg/data/factor_formula.go`（`loadActivitySeries`）

### 已知边界（D5 如实登记）

- 只做**一个源 + 一个因子**（样板）：第二个源、AI 挖掘消费（D8）另立；
   `moneyflow` / `index_dailybasic` 等其余可访问源未接入。
- **多日分片导入不是原子的**（`TushareDailyBasicAdapter.Fetch` 如实声明）：
  范围内每天独立「取数 → normalize → 落库」，落库以日为事务边界；中途失败
  报错返回但**之前成功的天已入库**。逐日 upsert 幂等 ⇒ 失败后重跑整个范围安全；
  调用方须把返回 error 读作「该范围未完整导入」而非「什么都没写」。
- **日期参数在本地前置校验**（`FetchDailyBasic` 要求 `YYYYMMDD`）：
  格式错误以 `INVALID_INPUT` 拦下，不消耗一次上游请求；PIT 身份（交易日）
  是这条链路的锚点，必须点名到参数。
- 未接入生产同步环路：数据经 adapter `Fetch`（按日迭代）导入，尚无
   `cmd/data` 的定时同步任务（与宏观 P2-1 同姿态——先打通链路，调度另立）。
- 策略侧 `OHLCVDataProvider` 已能供应活跃度字段，但回测引擎尚未在
  快照阶段注入活跃度数据（用该字段的策略会得到明确报错而非静默 0）；
  注入属后续「新数据进回测视野」工单（与 D6 同型）。
- `turnover_rate_f` / `volume_ratio` 已进字段词表与存储，但当前只有一个
  因子消费 `turnover_rate`；另两个字段待后续因子使用。

---

## 多频率策略视野（Intraday Features，D6）

**目标口径**（蓝图 §4.3 裁定 4）：策略在回测中「日频决策 + 引用当日内分钟
特征」（如开盘半小时动量）；分钟级防偷看闸门按分钟粒度生效（10:00 的
1 分钟线 10:01 才可见）；**现有纯日线回测结果数值不变**（未声明
`IntradayAware` 的策略零行为变化——预热跳过、注入被类型断言挡掉）。

### 红线：快照预加载，不许运行时查询

策略运行时**禁止**直接查 `marketdata.Provider`。日内数据与日线同制：
回测启动前经规范层 `Router.Bars(ctx, Freq1m, …)` 一次取完全区间，存进
引擎 L1 快照（`map[symbol][]market.OHLCV`，按 ts 升序），回测期间只读。
结构执法（两道，缺一不可）：

| 执法者 | 判据 | 位置 |
|---|---|---|
| import 隔离护栏 | `pkg/strategy` 生产文件不许 import `pkg/marketdata`（AST 扫 import） | `internal/repoguard/strategy_marketdata_isolation_test.go` |
| provider 无数据通道 | 特征 provider 字段集合 = 快照 + 日期边界，无 provider/router/pool 句柄（反射断言） | `pkg/backtest/intraday_test.go` |

### 供给契约（声明注入，延续 FactorAware / FundamentalAware 范式）

```go
type IntradayFeatureProvider interface {
    Features() []string                                                   // 能力声明（目录封闭）
    IntradayFeature(ctx, symbol, name string, asOf time.Time) (float64, bool) // (值, 此刻是否可得)
}

type IntradayAware interface {
    SetIntradayFeatures(provider IntradayFeatureProvider)
}
```

- 引擎每个交易日经 `strategy.LocalSignalProvider` 把「**绑定回放日**」的
  provider 注入 `IntradayAware` 策略；策略未实现该接口 ⇒ 注入被断言挡掉，
  零成本。事件内核的策略宿主（`cmd/analysis/wiring/strategy_host.go`，K3 切片 E4）
  复用同一份 `LoadIntradaySnapshot` + `NewSnapshotIntradayProvider`，逐日绑定口径一致。
- `asOf` 是**分钟粒度**的回放时刻（不是日）：特征只许由
  `VisibleAt <= asOf` 的 bar 算出（判定原语 `market.OHLCV.VisibleBy`）。
- `ok=false` = 「此刻还没有这个特征」（窗口未闭合 / 当日无数据 / 停牌
  半日），**不是 0**——缺失≠0，把「还没有」读成 0 会让策略对着凭空捏造的
  数值排序。
- 按日绑定（day-scoped）：provider 只暴露**回放日当日**的分钟 bar
  （二分切片），快照里别的交易日的 bar 策略取不到——「启动前快照」与
  「不许偷看别的日子」两道红线的交点。

### 日内特征目录（封闭词表，扩展 = 加名 + 加实现 + 同步本节 + 手算样本测试）

| 特征名 | 口径 | 1m 输入 | 15m 输入（D1 聚合） | 可得条件 |
|---|---|---|---|---|
| `open_momentum_30m` | 开盘半小时动量 = 窗口末 bar 收 / 窗口首 bar 开 − 1 | `close(09:59)/open(09:30)−1` | `09:45 bucket 收 / 09:30 bucket 开 − 1` | ① **窗口闭合**：存在周期跨过 10:00 的 bar（1m = 09:59，VisibleAt 10:00；15m = 09:45 bucket，VisibleAt 10:00）——半日停牌/数据断档 ⇒ 半窗，不给残缺样本；② **已可见**：首、末 bar 的 `VisibleAt` 都不晚于 asOf |

窗口 = 当日 09:30–10:00（Asia/Shanghai）；集合竞价打点（09:15–09:25 成交）
在窗口外，特征的「开」取 09:30 首笔连续竞价 bar 的开盘价，不是竞价成交价。
首 bar 开盘价非正 ⇒ 不可得（数据异常不当成 0 动量）。

### 对拍口径（多频率输入进双核翻译点）

按 D1 聚合规则（开=首笔开、收=末笔收），`open_momentum_30m` 在 1m 与
15m 两条输入上算出**同一个数**——对拍测试
（`TestSnapshotIntradayProvider_FeatureParity_1m_vs_15m`）钉住该相等性，
且两路都等于手算样本（10.50/10.00−1 = 0.05）。NT 侧翻译点由 D1 的
`BAR_FIELD_MAP` 映射测试覆盖（D6 不新增频率接入）。

### 取数区间（实现口径，坑已埋）

引擎的 `start/end` 是 **UTC 零点的交易日**，而 1m 路由按 `ts BETWEEN`
取数——直接传会把当日 09:30 CST（= 01:30 UTC）之后的全部分钟 bar 挡在
门外。预热路径把区间展开为 `[start, end+1d)`，并按 365 自然日分片
（Router 日内跨度上限 366 天，REV-01；末片上界退 1ns 把半开区间映射到
闭区间 BETWEEN）。

### 护栏与测试

| 测试 | 钉住什么 |
|---|---|
| `tellurion-contracts:domain/market/visibility_test.go` | 闸门判定原语：10:00 bar 在 10:00:30 不可见、10:01 可见；15m bucket / 日线同构；零值 VisibleAt 恒不可见 |
| `pkg/backtest/intraday_test.go` | 手算样本；特征可用性在窗口闭合时刻翻转；半窗/空数据/目录外名 = 不可得；按日绑定不泄漏别的交易日；1m/15m 对拍；样例策略回测（买入价 = 收盘含滑点、强平在末日）；纯日线策略对 D6 接线逐点不敏感；预热三「不」；provider 无运行时数据通道 |
| `internal/repoguard/strategy_marketdata_isolation_test.go` | 红线：策略包不许 import 规范层取数包（破坏验证腿②） |
| `pkg/backtest/intraday_test.go`（DB 集成，skip-if-unreachable） | 真 PG + 真 Router 自灌自证：31 根种子 bar 的快照内容、频率声明、VisibleAt 口径、端到端特征值 |

### 已知边界（D6 如实登记）

1. **分钟级撮合不在本单**：日频决策的成交价仍是当日收盘（含滑点），日内
   择时执行另立工单（蓝图 §4.3 裁定 4 后半句）。
2. **15m 不物化**（D1 裁定）：快照只预载 1m；特征计算对 15m 输入同构
   （对拍测试证明），但生产预热不单独灌 15m。
3. **快照内存**：全区间 1m 预载的单标的上限约 8.4MB（REV-01 实测口径），
   大票池 × 长区间的内存峰值由调用方的切片/分次策略管理（预热内部已按
   365 天分片，但快照本体是全量）。多年分钟视野的场景需要更细的窗口化，
   属后续治理项。
4. **`amount` NULL**（**已关闭**，2026-12-01 `DATA-OHLCV-NULLABLE-FIELDS`）：
   分钟表 turnover 缺失现在是 nil（不可判），不再记 0；本单特征只用价格，不受影响。

---

## AI 因子挖掘流水线 + 治理层（D8）

> ADR-031 蓝图 §5.5 / §6 三期③。**产物是公式文本不是代码**——LLM/MCTS
> 只负责提出公式假设，公式带哈希入库、策略即用，全程零代码改动（「即挖即测」）。
> 挖掘算法本体不在流水线内：`Proposer`（提候选）/ `Evaluator`（在快照上测 IC）
> 是两个接口，LLM/MCTS/基因池是实现细节，躲在其后。

### 闭环流水线

```
Candidate（公式文本 + 来源留痕）
  → Candidate.Definition()（内核固定 formula，InputFields 由公式 identifier 派生）
  → 沙箱验证（解析 + L1 闸门 + 字段词表 + Validity + 有界求值）→ Attestation（绑定版本哈希）
  → 治理层（过拟合检测 + 样本外验证）
  → D4 登记（四样齐全，凭证必须绑定该版本）
  → 策略按名引用（Pipeline.Effective / EvaluateOnSnapshot）
```

单条候选任一环节不过**只拒收该条**并记录 `RejectReason`，不中断整轮——「挖一批、
坏的挡在外面、好的进库」是流水线的正常形态。

### 三条命根子（可复现 / 防偷看 / 可比）

| 命根子 | 结构性落法 | 钉住它的测试 |
|---|---|---|
| ① 可复现 | 版本哈希由定义内容派生（canonical JSON 的 SHA-256，同 D3）——改一个字符即变；同一挖掘输入重跑哈希一致 | `TestCandidate_VersionHash_LocksContent` / `TestPipeline_Run_Reproducible` |
| ② 防偷看 | 沙箱与治理求值只读**预加载快照**（`Snapshot`，只读适配器，无运行时查询入口）；快照缺字段一律 NaN（缺失≠0） | `TestSnapshot_MissingFieldIsNaN` |
| ③ 可比 | 同一公式 + 同一快照两次求值逐点相等（NaN 感知） | `TestEvaluateOnSnapshot_BilateralComparability` |

沙箱的隔离边界就是表达式 DSL 本身（无 IO、无循环、算子白名单）——不复用
`pkg/sandbox/runner`（那是跑 Go **代码**的进程隔离，公式不编译不执行任意代码）。
安全约束不放宽：闸门一条不少、`Lookback ≤ DefaultMaxEvalBars(4096)`、求值 panic 兜底。
挖掘产物是「已有因子名的新公式版本」（改公式=新哈希），**不动态新增因子名**
——名册仍是冻结协议（`ParseFactorType`）。

### 治理层三件

**① 过拟合检测**（`DetectOverfit`，多重检验校正）：

```
z   = |IC| × sqrt(期数)         该 IC 的 t 近似（H0: 真实 IC = 0）
raw = 2·(1 − Φ(z))             单次检验的 p 值
adj = 1 − (1 − raw)^NumTrials  族系误差（试 N 次至少中一次的概率）
```

`adj ≥ alpha(0.05)` ⇒ 判过拟合（拒收）。**`NumTrials` 必须含失败**——只统计成功率
等于把选择偏差藏起来（先例 `tellurion-agent:pkg/ai/validation` 的 `StatisticalInput.NumTrials` 教训）；
失败占比过半额外附因。输入不合法（期数/尝试次数非正、IC NaN/Inf）→ fail-closed 判过拟合
（「说不清就不放行」）。正例：弱 IC 试 500 次被标记；反例：强信号 IC=0.30×252 期×只试 1 次不误伤。

**② 样本外验证**（`ValidateOutOfSample`）：样本内外 IC **同号**且幅度保留比
`|Out|/|In| ≥ 0.5`（默认）才通过。fail-closed：样本内 IC 为 0/NaN 或样本外缺失（NaN）
一律判不通过——「没测」不等于「通过」。

**③ 审计留痕**（`FactorMiningRecord`，以 `(factor_name, version_hash)` 为键）：

<!-- drift:factor_mining_record -->
| 字段 | JSON | 含义 |
|---|---|---|
| FactorName | factor_name | 因子名（须在冻结名册内） |
| VersionHash | version_hash | 该定义版本的指纹（sha-256 hex，64 字符） |
| SourceKind | source_kind | 来源分类：ai_hypothesis / literature / supply_chain / ad_hoc（「有机制支撑」与「试出来的」可信度不同一个量级） |
| Generator | generator | 生成器标识（审计「谁生成」）。非空（纯空白不算） |
| Generation | generation | 第几代（挖掘迭代代数） |
| Rationale | rationale | 生成依据（可空） |
| NumTrials | num_trials | 本轮共试次数（**含失败**，过拟合校正的输入）。为正 |
| FailedTrials | failed_trials | 其中失败次数（≥0 且 ≤ NumTrials） |
| SandboxHash | sandbox_hash | 沙箱凭证哈希（= 该定义版本哈希，绑定内容）。**Admitted 时必须 == VersionHash** |
| Admitted | admitted | 是否登记入库 |
| RejectReason | reject_reason | 拒收原因。**未入库时必须非空** |
| RunHash | run_hash | 本轮海选的运行指纹（sha-256 hex）= 规则版本指纹 ｜ 快照内容指纹 ｜ 升序候选版本哈希。淘汰与进精验同源，用来回答「哪一轮、按什么规则、在哪份数据上淘汰的」（I-V11.P6） |
| OverfitRawP | overfit_raw_p | 过拟合检测原始 p 值 |
| OverfitAdjP | overfit_adj_p | 多重检验校正后 p 值 |
| OverfitFlag | overfit_flag | 是否被判过拟合 |
| OOSInSample | oos_in_sample | 样本内 IC |
| OOSOutSample | oos_out_sample | 样本外 IC |
| OOSPass | oos_pass | 样本外是否通过 |
| CreatedAt | created_at | 留痕创建时刻 |
<!-- /drift:factor_mining_record -->

校验在**两道关卡**共同守住（`FactorMiningRecord.Validate` + Migration 055 的 DB CHECK）：
生成器非空 / 来源枚举 / 尝试次数自洽 / **admitted ⇒ sandbox_hash==version_hash** /
被拒必须写明原因 / **`run_hash` 一旦写上必须是完整 sha-256**（Migration 072 的
`factor_mining_records_run_hash_full` CHECK）——连「绕过写入路径直接 INSERT 缺样」也被库拒绝（fail-closed）。

### 破坏验证（D8 ⑤3，实跑闭环：改坏→红→还原→绿→`git diff` 零残留）

1. 禁用 `Pipeline.admit` 的「凭证非空」闸门（跳过沙箱直接入库）→
   `TestPipeline_Admit_RejectsWhenSandboxNotRun` 红（`ErrSandboxNotRun`）。
2. `domain.FactorDefinition.VersionHash` 改为内容无关（去掉哈希锁版本）→
   `TestCandidate_VersionHash_LocksContent` 红。
3. 库侧兜底：`FactorMiningRecord{Admitted:true, SandboxHash:""}` / 凭证不绑定版本
   → `TestFactorMiningRecord_AdmittedRequiresSandboxAttestation` 红。

### 实现指针

- 流水线 / 候选 / 来源留痕：`pkg/mining/pipeline.go`、`pkg/mining/mining.go`
- 沙箱与只读求值：`pkg/mining/sandbox.go`（`Attestation`、`EvaluateOnSnapshot`）
- 只读预加载快照：`pkg/mining/snapshot.go`
- 治理层两件：`pkg/mining/governance.go`
- 留痕类型与校验：`tellurion-contracts:domain/mining.go`
- DB 持久化：`pkg/storage/mining.go`
- DDL：`pkg/storage/postgres.go` Migration 055（`factor_mining_records`）+
  `docs/migrations/055_add_factor_mining_records.sql`

---

## Strategy Interface

> **Canonical definition** — matches [pkg/strategy/interfaces.go](../pkg/strategy/interfaces.go)
> (single source of truth, P1-24 ADR-020 §6 ODR-013 CQ-006)

The `Strategy` interface is a **composite** of 4 ISP single-responsibility
sub-interfaces. Concrete strategies implement the composite by embedding
`*strategy.BaseStrategy` (which provides `Configure`/`Cleanup`/`Parameters`
defaults) and adding `GenerateSignals`/`Weight`.

```go
// 4 个 single-responsibility 子接口
type StrategyCore interface {
    Name() string
    Description() string
}
type Configurable interface {
    Parameters() []Parameter
    Configure(params map[string]interface{}) error
}
type SignalGenerator interface {
    GenerateSignals(ctx context.Context,
        bars map[string][]domain.OHLCV,
        portfolio *domain.Portfolio) ([]domain.Signal, error)
    Weight(signal domain.Signal, portfolioValue float64) float64
}
type ResourceManaged interface {
    Cleanup()
}

// 复合接口 (向后兼容, 7 方法 surface 不变)
type Strategy interface {
    StrategyCore
    Configurable
    SignalGenerator
    ResourceManaged
}
```

**Sub-interface responsibilities**:

| Sub-interface | Required? | Default in `*BaseStrategy` | Purpose |
|---|---|---|---|
| `StrategyCore` | ✅ | yes | Identity (Name/Description) |
| `Configurable` | ⬜ optional | yes | Runtime parameters |
| `SignalGenerator` | ✅ | ❌ (no default) | Signal generation + position sizing |
| `ResourceManaged` | ⬜ optional | yes (no-op) | Resource release |

**Type-assertion helpers** (accept `any`, not `Strategy`):
- `strategy.AsConfigurable(s)` — runtime check + safe downcast
- `strategy.AsSignalGenerator(s)` — runtime check + safe downcast
- `strategy.AsResourceManaged(s)` — runtime check + safe downcast

> **P1-24 migration note**: External API unchanged. The composite
> `Strategy` interface still embeds 4 sub-interfaces whose union is
> the original 7 methods. All 30+ existing strategy implementations,
> tests, and plugin loaders work without modification.

### Hot-Swap Mechanism
- Strategies are loaded from YAML + Go plugin
- `StrategyLoader` interface allows runtime replacement
- Context cancellation triggers graceful strategy unload
- Version tracking for audit trail

---

## Streaming Strategy Interface — BarHandler（2026-10-08，目标形态）

> **Canonical definition（目标形态）** — 模块化内核新增，服务 L2/L3 有状态策略。与批式 `SignalGenerator`（§Strategy Interface）**并存**，引擎按策略实现的接口自动选执行模式。详细设计见 [design/kernel/target-architecture-modular-kernel.md](design/kernel/target-architecture-modular-kernel.md) §6。

```go
// 流式策略接口（新增）—— 服务 L2/L3 有状态策略
type BarHandler interface {
    // OnBar 逐 bar 回调，&mut self 语义（持有内部状态）
    // ⚠️ 2026-10-08 订正：此处原写 domain.Bar，但该类型并不存在
    //（`tellurion-contracts:domain` 与其 `market/` 均无；全仓零引用）——它是目标形态
    // 里的未建类型。K0 冻结实现用 domain.OHLCV（`tellurion-contracts:domain/market/types.go`，
    // 本项目唯一的 bar 载体）。将来若真引入 domain.Bar（如给 bar 加复权
    // 标记）属**改冻结契约**，须走变更评审并同步 pkg/strategy/streaming.go
    // 及全部调用方。
    OnBar(ctx context.Context, bar domain.OHLCV) error
    // Warmup 声明需要多少根历史 bar 才能产出首个有效信号（静态推导）
    Warmup() int
    // SaveState / LoadState 状态持久化（断点续跑 / 回测-实盘迁移）
    SaveState() ([]byte, error)
    LoadState([]byte) error
    // Signals 取走自上次调用以来 OnBar 产生的全部信号（**取走即清空**）。
    // 引擎在每根 bar 喂完后调用并消费；重复调用不应拿到重复信号——
    // 防重复消费是接口属性（2026-10-08 K2 切片 2 新增的信号出口）。
    Signals() []Signal
}
```

**双模式与回测-实盘同构**：

| | 批式 `SignalGenerator` | 流式 `BarHandler` |
|---|---|---|
| 服务层 | L0 / L1（横截面） | L2 / L3（有状态） |
| 回测驱动 | VirtualClock 攒窗口 → `GenerateSignals` | VirtualClock 逐 bar → `OnBar` |
| 实盘驱动 | feed 攒窗口 → `GenerateSignals` | feed bar 到达 → `OnBar` |
| 状态 | 无（窗口纯函数 DAG） | 有，`SaveState`/`LoadState` 落 `quant.strategy_state` |

**同一份策略代码，回测与实盘只换三个实现**：Clock（Virtual/Live）、DataSource（PG 快照/推送 feed）、Broker（模拟撮合/真实券商）——策略本身一行不动。

---

## ExpressionStrategy (S7-P3-1)

> **Package**: `pkg/strategy/expression/`
> **Source**: [ADR-015](adr/adr-015-ai-agent-architecture.md) AI-Native Evolution

`ExpressionStrategy` lets a DSL expression run as a `strategy.Strategy`
inside the backtest engine. It composes four config-driven components
into the canonical Strategy interface:

| Component | File | Responsibility |
|-----------|------|----------------|
| `SignalGenerator` | `signal.go` | DSL comparison expression → `[]Signal` (truthy filter) |
| `PositionSizer` | `sizing.go` | Signals → target weights (`equal` / `strength_prop` / `fixed`) |
| `RiskController` | `risk.go` | Weights → risk-checked weights (per-position cap, max open, cash buffer) |
| `OHLCVDataProvider` | `data_provider.go` | `map[string][]domain.OHLCV` → `aiexpr.DataProvider` adapter |

### GenerateSignals Pipeline

```
bars → OHLCVDataProvider → aiexpr.Evaluator
                                ↓
        SignalGenerator.Generate(bars, evaluator) → raw signals
                                ↓
        PositionSizer.Size(signals, portfolioValue) → weights
                                ↓
        RiskController.Check(weights, portfolio) → filtered weights
                                ↓
        signals with Strength=weight, Metadata["raw_strength"]=DSL value
```

`Weight()` returns the precomputed `signal.Strength` — risk checks are
set-level (MaxOpenPositions, MinCashBuffer) and cannot be decomposed into
per-signal `Weight()` calls.

### Configuration Parameters

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `signal_expr` | string | `cs_rank(close) > 0.8` | DSL formula for signal generation |
| `action` | string | `buy` | Signal action: `buy` or `sell` |
| `direction` | string | `long` | Trade direction: `long`/`short`/`close` |
| `min_strength` | float | `0.0` | Minimum signal strength to emit |
| `sizing_method` | string | `equal` | `equal` / `strength_prop` / `fixed` |
| `fixed_weight` | float | `0.05` | Per-signal weight (fixed method) |
| `max_per_stock` | float | `0.10` | Max weight per single position |
| `max_total` | float | `1.0` | Max total exposure |
| `max_position_pct` | float | `0.10` | Risk: max weight per position |
| `max_open_positions` | int | `20` | Risk: max concurrent positions |
| `min_cash_buffer` | float | `0.05` | Risk: min cash buffer fraction |
| `lookback` | int | `60` | Evaluator lookback window (trading days) |

### AI Pipeline Integration (S7-P3-2)

The default `expression_template` strategy self-registers via `init()`.
For custom expression strategies, the AI pipeline emits a YAML config
that `pkg/ai/yaml.LoadStrategy` parses into an `ExpressionStrategy`,
bypassing the LLM Go-codegen + compile path entirely:

```
Intent → Generator → YAML → LoadStrategy → ExpressionStrategy → GlobalRegister → backtest
```

This closes the loop from natural-language strategy intent to executable
backtest without generating Go code (per ADR-015 §3 "AI as quant researcher").

#### YAML Schema

The `expression:` section of a strategy YAML maps 1:1 to
`ExpressionStrategyConfig`. Example:

```yaml
strategy:
  name: my_expr_strat
  type: expression
  description: top-decile by close-price rank
expression:
  signal:
    expression: "cs_rank(close) > 0.8"
    action: buy
    direction: long
    min_strength: 0
    lookback: 60
  sizing:
    method: equal           # equal | strength_prop | fixed
    fixed_weight: 0.05
    max_per_stock: 0.10
    max_total: 1.0
  risk:
    max_position_pct: 0.10
    max_open_positions: 20
    min_cash_buffer: 0.05
```

| Section | Field | Maps to | Default |
|---------|-------|---------|---------|
| `expression.signal` | `expression` | `SignalConfig.Expression` | (required if section present) |
| | `action` | `SignalConfig.Action` | `buy` |
| | `direction` | `SignalConfig.Direction` | `long` (long/short/close/hold) |
| | `min_strength` | `SignalConfig.MinStrength` | `0` |
| | `lookback` | `SignalConfig.Lookback` | `60` |
| `expression.sizing` | `method` | `SizingConfig.Method` | `equal` |
| | `fixed_weight` | `SizingConfig.FixedWeight` | `0.05` |
| | `max_per_stock` | `SizingConfig.MaxPerStock` | `0.10` |
| | `max_total` | `SizingConfig.MaxTotal` | `1.0` |
| `expression.risk` | `max_position_pct` | `RiskConfig.MaxPositionPct` | `0.10` |
| | `max_open_positions` | `RiskConfig.MaxOpenPositions` | `20` |
| | `min_cash_buffer` | `RiskConfig.MinCashBuffer` | `0.05` |

> **Note**: The top-level `risk:` section (max_positions/stop_loss/take_profit) is
> engine-level risk control applied during backtest execution. The
> `expression.risk:` section is post-signal weight risk control applied
> inside `ExpressionStrategy.GenerateSignals`. They are independent.

#### Loader API (`pkg/ai/yaml/loader.go`)

| Function | Purpose |
|----------|---------|
| `yaml.ParseConfig(yamlStr) (*Config, error)` | Parse YAML into Config struct (validates strategy + name) |
| `yaml.LoadStrategy(yamlStr) (strategy.Strategy, error)` | Parse + build ExpressionStrategy (not registered) |
| `yaml.LoadAndRegister(yamlStr) (strategy.Strategy, error)` | Load + GlobalRegister (convenience wrapper) |

**Detection logic**: `LoadStrategy` builds an ExpressionStrategy when
either (a) the `expression:` section is present with a non-empty
`signal.expression`, or (b) `strategy.type == "expression"`. In case
(b) with no expression section, package defaults are used
(`cs_rank(close) > 0.8`, equal sizing, 10% per stock, 20 positions).

**Reserved name**: `expression_template` is rejected by `LoadStrategy`
to avoid collision with the self-registered default.

#### Direct Execution via ExecuteFromYAML

`Pipeline.ExecuteFromYAML` runs a backtest directly from a YAML strategy
config, **bypassing the LLM Go-codegen + compile path entirely**. This is
the execution path for expression-type strategies once the AI has
emitted the YAML:

```
YAML → ParseConfig + LoadStrategy → registerOrConfigure → RunBacktest
```

| Method | Signature |
|--------|-----------|
| `Pipeline.ExecuteFromYAML` | `(ctx, yamlStr string, runner BacktestRunner) (*Result, error)` |

**Behavior**:

- **No codegen**: `Result.GeneratedCode` and `Result.BuildError` are left
  empty; `Result.YAMLConfig` is set to the input YAML.
- **Registration collision**: if a strategy with the same name is already
  registered and is also an `*expression.ExpressionStrategy`, the existing
  one is reconfigured in place via `Configure` (partial-update semantics).
  If the existing strategy is a different concrete type, an error is
  returned. If the name is not registered, `GlobalRegister` is called.
- **Universe / dates**: taken from the YAML `data.universe` and
  `backtest.start_date` / `backtest.end_date` fields. When absent, they
  fall back to `nil` (all stocks) and `2022-01-01` → `2024-01-01`
  (matching `Pipeline.runBacktest` defaults).
- **Nil runner**: when `runner` is nil, backtest is skipped and the
  result reaches `StageComplete` after registration — supports
  "load and register without running" callers.

This method is synchronous (like `Execute`). An async variant
`ExecuteFromYAMLAsync` may be added in a follow-up if needed.

### cs_neutralize Fix (S7-P3-1 Phase 1)

The `cs_neutralize(x, group)` cross-sectional operator was declared in
`IsCrossSectionalOp` and advertised in the LLM prompt as 2-arg, but the
parser enforced 1-arg arity and the evaluator had no implementation.
Fixed across all 4 layers: AST (`CrossSectionalNode.Group` field),
parser (2-arg special case), evaluator (group evaluation + signature
change), operators (`csNeutralize` + `globalDemean` helpers).

---

## Multi-Factor Strategy: value_momentum

### Factor Definitions

| Factor | Description | Threshold | Weight |
|--------|-------------|-----------|--------|
| value_pe | PE < 30th percentile of stock's historical PE | < Percentile(30) | 0.25 |
| value_pb | PB < 30th percentile of stock's historical PB | < Percentile(30) | 0.20 |
| momentum | 20-day momentum > 0 | > 0 | 0.30 |
| quality | ROE > 15% | > 15% | 0.25 |

### Filters
- Market cap: Top 80% by float market cap
- Status: Only "active" stocks
- Price: > 1 CNY (avoid penny stocks)
- Liquidity: Average daily turnover > 10M CNY

### Composite Score
```
composite_score = 0.25*z_value + 0.20*z_pb + 0.30*z_momentum + 0.25*z_quality
```

### Weight Calculation
- Base weight: `signal.Strength * composite_score`
- Volatility adjustment: Reduce by `1 / (1 + volatility)`
- Final weight capped at 5% per position

---

## Dynamic Risk Management

### Volatility Targeting
- Target portfolio volatility: 15% annualized
- Current volatility calculated from 20-day returns
- If `actual_vol > target_vol`: reduce position by `target_vol / actual_vol`
- If `actual_vol < target_vol * 0.8`: can increase position by `min(1.25, target_vol / actual_vol)`

### Market Regime Detection
```go
type MarketRegime struct {
    Trend      string  // "bull", "bear", "sideways"
    Volatility string  // "low", "medium", "high"
    Sentiment  float64 // -1.0 to 1.0
}
```

### Dynamic Stop-Loss
- Base stop-loss: 2x ATR (Average True Range)
- In high volatility regime: 2.5x ATR
- In low volatility regime: 1.5x ATR
- Trailing stop: Activated after 5% profit, trails at 3x ATR

### Position Sizing
```
position_size = min(
    portfolio_value * risk_fraction / stock_volatility,
    portfolio_value * 0.05,  // Max 5% per position
    portfolio_value * 0.5 * (1 - portfolio_beta)  // Beta-adjusted
)
```

---

## Data Layer

> **历史取证口径（2026-11-30 标注）**：本节是一次性数据补齐 / 缺口实测的**时点记录**
> （DBT-xx / DATA-xx 系列）。写入链与 connector 已随 `SVC-CORE-DATA-RETIRE`
> 移出本仓，文中 `pkg/data/...`、`cmd/data/...` 指当时实现；表内行数是**当时读数**，
> 不随现状更新。需要当前状态时查 `tellurion-data` 与该仓台账，不按本节数字决策。

### 深财务族数据缺口：实测与处置（DBT-07，2026-10-17）

> 台账 DBT-07：消灭「表已落地、表内无数据」的**静默状态**。处置判据：源可得 →
> 走既有同步链路灌数；不可得 → 显式登记「表结构预留 + 数据不可得 + 受影响因子
> 降级语义」。以下四张表全部经真库 + 真 token 实测，数字可复现。

| 表 | 实测行数 | 源 / 接口 | 权限实测 | 处置 |
|---|---|---|---|---|
| `stock_fundamentals` | **112**（本单灌入；此前 0） | Tushare `fina_indicator`，经既有 `fundamentalsExecutor` | 可用（`code=0`） | ✅ **灌数**：既有链路跑通。集成测试 `cmd/data/dbt07_fundamentals_fill_test.go` 钉住（baseline→after，幂等 upsert） |
| `capital_flow` | 0 | eastmoney `fflow/daykline`（`capital_flow:[eastmoney]` 链，DATA-10 接线） | **不可达**（HTTP=000，连接重置；与本节下方 2026-10-16 单位实测记录一致） | ❌ **不可得 → 登记**：链源不可达，表结构预留。⚠️ Tushare `moneyflow` 实测**可得**（`code=0`）但切换 = 新 connector 声明（D5 样板），**接线另立** |
| `top_list` | 0 | Tushare `top_list`（落库表 `BulkInsert` 已预留键） | **可得**（`code=0`，`trade_date=20240930` 有数据） | ⚠️ **接口可得 / 生产链路未接线 → 登记**：落库侧已就位，但无 producer（`eastmoney_adapter.go` 注释排期 Sprint 2+），灌数需新 executor + connector 声明，**接线另立** |
| `fundamentals_detail` | 0 | EquityDeep 归档快照归一化（`cmd/data/main.go`） | 无 raw 源 | ❌ **不可得 → 登记**：依赖 `ingest.raw` 归档快照，当前无 raw 入库 ⇒ 恒 0 行（AGENTS.md「基本面深度不足」条同步更新） |

### 深财务族数据缺口：2026-10-19 复测订正（DBT-09 / DBT-10 / DBT-11）

> 上面那张表是 **2026-10-17 的读数**，按本仓口径它作为时点快照保留、不改写。
> 2026-10-19 三条工单改变了其中三格的**处置**，并且把 DBT-07 对
> `fundamentals_detail` 的阻塞理由**证伪**（两句皆假）。新读数如下，均可复现。

| 表 | 2026-10-19 实测 | 处置变更 | 证据与代价 |
|---|---|---|---|
| `capital_flow` | **18 行**（0 → 18；`source=tushare_moneyflow`） | ❌「源不可得 → 登记」→ ✅ **已接线并灌数**：链首选换成 Tushare `moneyflow`，eastmoney 降为兜底（判据是**可得性**，不是源的字段丰富度 —— 把不可达的成员排在首位等于让作业恒失败） | `1a1bb38`；真源腿 `cmd/data/dbt09_moneyflow_live_test.go`（tag `dbt09live`）。⚠️ **口径代价**：表内数值现在是 Tushare 的**分档成交额**形态（万元 ×10000 在同步边界折成元），`main_net` / `main_buy_amount` / `main_sell_amount` / 两个 ratio / `retail_*` / `close_price` / `change_pct` 本源不给 ⇒ 实测 **18/18 全 NULL（不是 0）**；两族口径混在同一张表里**靠 `source` 列区分**，任何读方按东财含义解释这些列之前必须先读 `source`。该表**零读方**（无 handler / 无因子 / 无前端）⇒ 刻意不进 cron 名单，用途归 DBT-17 |
| `top_list` | **256 行**（0 → 256；窗口 2026-09-21~09-24，`source=eastmoney_toplist`） | ⚠️「接口可得 / 无 producer → 登记」→ ✅ **已接线并灌数**。且原登记的「无 producer」**不准确**：`EastmoneyTopListAdapter.fetchTopList` 自 ODR-011 就在册（`pkg/data/source/eastmoney_sectors_adapter.go:440`，注册 `cmd/data/registry_init.go:76`），缺的从来是**作业层那一段**（job_type 枚举 + params + executor + Normalizer + 类型化门 case）；`eastmoney_adapter.go:86-89` 那句「Sprint 2+ will add top_list」是过期注释 | `1a1bb38`；真源腿 `cmd/data/dbt10_top_list_live_test.go`（tag `dbt10live`）：后缀核对 200 行、`\|net_buy\| ≤ buy+sell` 量纲核对 200 行。**顺带修掉两处真缺陷**（都是 httptest 永远抓不到的）：① 东财 datacenter 的 filter 语法是括号串联 `(A)(B)`，用 `(A) and (B)` 它**不报错、整条当没看见**，回按 TRADE_DATE 倒序的第 1 页 ⇒ 窗口外三周的数据照样落库、作业照样 completed（真源对照：and 版返回 2026-10-19/pages=372，串联版返回 2026-09-24/pages=100）；另加一道与语法无关的兜底 `checkTopListWindow`（回来的行越界就整页失败，一行都不交出去）。② `parseEastmoneyDate` 不认源实际返回的 `"2026-09-24 00:00:00"`（带时刻），于是每行日期都掉进它那个「解析失败回落 `time.Now()`」⇒ 落库日期全变成今天；已补齐带时刻两种形状；**回落本体已由 DBT-13 收口（2026-10-21）**：`parseEastmoneyDateStrict` 认不出即返回 `ok=false`，三个调用点（`fetchTopList` + juchao 两处）全部迁过去，juchao 改按实测形状读 `announcementTime`（epoch **毫秒**，折成交易所日历日）并以 `adjunctUrl` 日期段兜底，两处都读不懂 ⇒ 拒收该行 |
| `fundamentals_detail` | **0 行**（但写入链路已端到端真跑一次：`0 → 5 → 0`，零残留） | ❌ 阻塞理由**证伪并改写**。旧登记「依赖 `ingest.raw` 归档快照，当前无 raw 入库（`EQD-P1-2` 待做）」两句皆假：`ingest.raw` 今天 **12,108 行**，自动归档腿早在生产装配里（`pkg/data/tushare.go:220` `call()` 内 → `pkg/data/tushare_raw.go:31 archiveRaw` → `pkg/storage/ingest_raw.go:50 SaveRawIngest`，跑任一 Tushare 同步即落快照），EQD-P1-2 亦已于 `7b5dd8e`（2026-09-15）结案。真正缺的两件：① **没有生产者**往 `POST /api/ingest/equitydeep` 投 snapshot；② Tushare 免费权限**给不出**所需 8 个 field_code | `1764598`（DBT-11，**生产代码零改动**）。取证是**纯读库、0 次 API 调用**：全仓 25 条 `tushare.fina_indicator` 的 `fields` 只有一种形状 `[ts_code, ann_date, end_date, roe, roa, gross_margin]`，与 `total_revenue` / `operating_cost` / `contract_liability` / `ocf_net` / `net_profit_attr` / `total_assets` / `equity_attr` / `inventory` 一个都不对得上，这 6 名经字典 raw_names 查找全部 miss。⇒ **仍不可得**，但原因改写成「需要 EquityDeep 侧产出 snapshot」，工单 DBT-16；读方降级语义 `ErrNoFundamentalsDetail`（`pkg/data/equitydeep/equitydeep.go:67`）。同批 `pkg/data/equitydeep` 覆盖率 **0% → 100%**（ODR-055 的最高优先遗留）；并登记一处契约漂移 DBT-14：`snapshot.schema.json` 把 `fetched_at` 声明为 `format: date-time`，实现只收 `YYYY-MM-DD`（`equitydeep.go:102`）—— 按契约发 date-time 会整条 400 |

### `fundamentals_detail` 的产出方（DBT-16 裁决：先成文「不可得」，2026-10-25）

**今天的状态**（真库实测，非读码推测）：`public.fundamentals_detail` = **0 行**。门、字典、normalizer 与五个纵向因子读方**都在册**，写入腿也被真跑过一次（DBT-11，`1764598`：真 HTTP 门 → 真库 → PIT 读回 `0 → 5 → 0`，零残留）。**真正缺的两件**（旧登记的阻塞理由已被证伪，见上表 `fundamentals_detail` 行）：① **没有生产者**往 `POST /api/ingest/equitydeep` 投 snapshot；② Tushare 免费权限**给不出**所需 8 个 field_code。

**本节是「不可得」的结论 + 一条可执行的对外产出请求**（不是待办清单）：

- **产出方**：EquityDeep 侧（vault 研究产出的投影）。core **不实现** EquityDeep 研究逻辑（ADR-023：EquityDeep 是**数据底座**，不是第二个 agent）。
- **投递形状**：一份已合法的 snapshot 文件（ndjson，**每行一条** `contracts/snapshot.schema.json` 记录），经两步顺序投：先 `POST /api/ingest/raw` 归档拿 `content_hash`，再 `POST /api/ingest/equitydeep` 引用该 `content_hash`。若要 core 提供投递工具，实现放 `cmd/data` 子命令，形状照 `mining` 子命令（`cmd/data/mining_cmd.go`，DBT-04 的先例）。
- **`fetched_at` 必须是 RFC 3339**：那是 DBT-14 对 `docs/SPEC.md` + `AGENTS.md` 同时判四件事 —— 有「不可得」结论、降级语义带**已核实的指针**、押后、需另立单。
- **降级语义**：五个因子在无数据时走 `ErrNoFundamentalsDetail`（`pkg/data/equitydeep/equitydeep.go`）—— **缺失≠0**，不补 0、不猜测。
- **⚠️ 本单不许用编造数据灌数**：那五个因子会直接读到假财务数值。

**与 DBT-14 是同一个决定的两侧**（谁产出、以什么形状产出），**先定形状再定投递**。

### `capital_flow` / `top_list` 的用途（DBT-17 裁决：登记为**数据储备**，2026-10-25）

**裁决**：两张都登记为「**仅储备、暂无读方**」：不接读方、不建排程。理由就是「读方必须服务某个研究问题」—— 本轮没有这样的问题，所以**不为了「表里有数」造一个读方**。

| 表 | 2026-10-23 真库实测 | 口径与 NULL 语义 | 读方 | cron / 排程状态 |
|---|---|---|---|---|
| `capital_flow` | **18 行**，`source` 单一 = `tushare_moneyflow`（18/18） | Tushare 的**分档成交额**形态（万元 ×10000 在同步边界折成元）。`main_net` / `main_buy_amount` / `main_sell_amount` / 两个 ratio / `retail_*` / `close_price` / `change_pct` **本源不给 ⇒ 落 NULL**（实测 `main_net` 与 `close_price` 都是 **18/18 NULL，不是 0**）。两族口径混在同一张表里**靠 `source` 列区分**：任何读方在按东财含义解释这些列之前**必须先读 `source`**，否则把「本源没给」读成「净额为 0」 | **0 个** —— 全仓 grep `SELECT … FROM capital_flow` **零命中**，无 handler、无因子（写侧也不在 core 了：2026-10-25 H4 ① 之后 core 只取数与归一，写入方是 `tellurion-data`） | **不在** `RegisterJobType` 名单 ⇒ 排不进 cron。逐 symbol 一发、全池 ≈5,900 发，免费档 200 req/min ⇒ 日更等于把当天整桶配额烧在没人读的表上（DBT-09 的裁决） |
| `top_list` | **256 行**，`trade_date` 跨 **2026-09-21 .. 2026-09-24**（⇒ 到本单当天**已停更约一个月**） | 东财 datacenter 龙虎榜（实测 `source=eastmoney_toplist`，见上方 2026-10-19 那行；本单元格原文写的是「Tushare 龙虎榜」，2026-10-25 通读 diff 时证伪并订正），整市场按日翻页（1–2 发请求/日，日更成本可忽略） | **0 个** —— 全仓 grep `SELECT … FROM top_list` **零命中**（写侧同上一条：写入方已是 `tellurion-data`） | **在**名单（`cmd/data/sync_handlers.go`，由 `cmd/data/top_list_job_test.go` 钉住），但 `sync_schedules` 全表只有 **1 行且是 `ohlcv active=false`** ⇒ 没有 top_list 的排程行，**今天不日更**（数据停在 09-24 正是这个状态的直接后果） |

**⚠️ 一条口径订正（不改实现，只改叙述）**：上表「`top_list` 则**进了** cron 名单」**代码那半对，但它带的推论（⇒ 所以在日更）不成立** —— 名单只影响 `sync_schedules` 的校验，**没有任何 schedule 行存在就不会跑**。今天的真实状态是「**在名单里 + 无排程行 = 事实上不日更**」。

**⚠️ 写入方换了（QT-40 H4 ①，2026-10-25）**：这两张表的 `INSERT` 不再由 core 发。
core 的执行器只做取数 + 归一，然后把点投给 `tellurion-data` 的
`POST /ingest/points`；校验 / 闸门 / 去重 / 幂等 / `visible_at` 推导全在对端。
两条读侧要知道的后果：**①** 表里今天的行是 core 的老 `ON CONFLICT DO UPDATE`
写的，对端今天判的是「同主键不同内容 ⇒ 整批 409」，所以对这两张表**重跑历史窗口**
而不是增量追新时，可能撞上响亮失败（处置见 `tellurion-data:docs/adr/0006` 代价 1）；
**②** 未配置 `ingest_write.base_url` 的部署里这两条作业一律失败（不回落本地写）。
上面「2026-10-23 真库实测」那一列是历史时点读数，不因这次改动而变。

**「储备」的操作含义**（免得下一个人再猜）：

- **数据留在表里**。已经花掉的配额是沉没成本，而这两张表还是 DBT-09 / DBT-10 两条链路的**验收载体** —— 删表等于把那两单的取证基础一起丢掉，所以「储备」**不等于**「清掉」。
- **不建排程、不接读方**。要启用，先回答「服务哪个研究问题」，再走 D3 的因子定义流程 + 因子值归属（C 类派生计算，现按 ADR-037 在 run 级内存物化，`public.factor_cache` 已删表）。

### `ingest.raw` 里只放真归档（DBT-15 裁决：经授权按锚点删除，2026-10-25）

`cmd/data/handlers_ingest_test.go` 历史上每跑一次落一条探针假归档（payload 带 `probe` 键、`source=akshare`、`dataset=akshare.stock_financial_abstract`）且从不删，积到 **164 行**；另有 **2 行** `source LIKE 'unit-test%'`。

**已按锚点精确删除**（禁 TRUNCATE、禁无条件 DELETE）：

```
DELETE FROM ingest.raw WHERE payload ? 'probe' AND source='akshare';   -- 影响 164 行
DELETE FROM ingest.raw WHERE source LIKE 'unit-test%';                 -- 影响   2 行
```

删前 `total=12,134 / probe=164 / unit-test=2`，删后 `total=11,968 / probe=0 / unit-test=0`；`source='tushare'` 的 **11,968 行一行不动** ⇒ 这一刀的效果是把证据表还原成「只有真归档」。这 166 行被 `public.fundamentals_detail.snapshot_uri` 引用的行数 = **0** ⇒ 删掉不产生孤儿引用。

> **⚠️ 计数订正**：台账正文原写的「155 行」与「预期 12,108 → 11,951」是 **2026-10-19 的快照**；删除当天的实数是 **164 + 2 行**、`12,134 → 11,968`。**旧数字不得再引用。**

**执行带 fail-closed 判据**：实际 probe / unit-test 行数若**大于**授权取证时的 164 / 2 就**中止不动**（多出来意味着取证之后又长了新残行，那不在授权范围内）。授权是对着**一组数**给的，执行不能对着一组不同的数动手。

**口径更正（台账误引）**：DBT-07 台账上下文写的「`capital_flow_daily`/`top_list` =
东财 502 + Tushare 40203 无权限族」**不准确** —— 40203 那族实测属于
`bak_daily` / `limit_list_d` / `limit_step` / `ths_hot` / `hm_list` / `kpl_list` /
`stk_factor`（见「实测记录（要求①：不实测不动工）」节）。`top_list`（73 行）与
`moneyflow`（5574 行）在 2026-10-15 那次实测里就是**可访问**的，2026-10-17 复测
`code=0` 再次确认。`stock_fundamentals` 长期 0 行的真因是**从未执行过灌数**
（被「免费额度不可得」的误判挡住），不是接口不可得。

**灌数腿顺带逮到的真缺陷（2026-10-17，已修）**：`normalizeFundamentalsData`
原先按请求时的**固定列索引**解包 `fina_indicator` 响应，而 Tushare 会从响应里
**剔除该期全空的列**（实测 `600000.SH` `20240930` 只回 6 列：ts_code / ann_date /
end_date / roe / roa / gross_margin）⇒ `roe` 的值 4.8669 被写进 `pe` 列、`roe`
落空 —— 数据静默错位。已改为按响应自带 `fields` 建「列名 → 索引」映射
（`pkg/data/tushare.go`），缺列则对应字段落 NULL（缺失≠0，不补 0、不猜测）。
钉子：`pkg/data/dbt07_normalize_nameindex_test.go`（列齐全回归腿 + 缺列腿；
破坏验证：改回固定索引 → 缺列用例立即红）。

**受影响因子的空态语义**（`pkg/data/dbt07_factor_empty_state_test.go` 钉住）：

- `value`（公式型 `1/pe`）与 `quality`（叶子型 `roe`）在 fundamentals 空态下 =
  **跳过**（不是 fail-loud）：`ComputeFactorByName` 返回 nil 错误、run 级因子物化
  **零写入**、服务端 Warn 一条（`saveFormulaFactor` 的 "No factor values computed"
  分支）；有数据时同一条路径产出非空 entries —— 证明「跳过」是数据驱动，
  不是计算路径坏了。
- 选股/组合侧看到的是 run 级物化里**没有**该因子 = 缺失，与全局
  「缺失≠0」口径一致：空态既不崩，也不写 0 分污染下游。
- ⚠️ `GetFundamentalsSnapshot` 带 `AND pe IS NOT NULL`（value 因子语义），而
  `fina_indicator` 对银行股不产 pe ⇒ **快照视角恒 0 行 ≠ 表内没数据**（本单
  112 行里 pe 全 NULL、roe 全非空）。统计表内行数要直查表，别拿快照当代理。

### Provider Interface

The system uses a unified `Provider` interface for all data sources, enabling seamless switching and fallback:

```go
type Provider interface {
    Name() string
    CheckConnectivity(ctx context.Context) error
    GetOHLCV(ctx context.Context, symbol string, start, end time.Time) ([]domain.OHLCV, error)
    GetFundamental(ctx context.Context, symbol string, date time.Time) (*domain.Fundamental, error)
    GetStocks(ctx context.Context, exchange string) ([]domain.Stock, error)
    GetLatestPrice(ctx context.Context, symbol string) (float64, error)
    GetIndexConstituents(ctx context.Context, indexCode string) ([]string, error)
    GetTradingDays(ctx context.Context, start, end time.Time) ([]time.Time, error)
    GetStock(ctx context.Context, symbol string) (domain.Stock, error)
    BulkLoadOHLCV(ctx context.Context, symbols []string, start, end time.Time) (map[string][]domain.OHLCV, error)
    CheckCalendarExists(ctx context.Context, start, end time.Time) (bool, error)
}
```

### Provider Implementations

| Provider | Source | Use Case | File |
|----------|--------|----------|------|
| `PostgresProvider` | Local PostgreSQL/TimescaleDB | Primary data source (zero latency) | `pkg/marketdata/postgres_provider.go` |
| `HttpProvider` | Generic HTTP | Generic REST API adapter (e.g., L0 data service) | `pkg/marketdata/http_provider.go` |
| `InMemoryProvider` | In-memory | Testing and caching | `pkg/marketdata/inmemory_provider.go` |

> **External-source direct providers retired** ([ODR-058](archive/odr/odr-058-p5-1-retire-direct-providers.md)): the former `TushareProvider` / `AkShareProvider` (which called tushare.pro / AkShare directly) have been removed. Per [ADR-023](adr/adr-023-ai-experimenter-lab.md) (which carried this forward from ADR-022 §1), external data may only enter through the **L1** single ingest door (`POST /api/ingest/raw` → `ingest.raw`); read-only consumers go through `http` / `postgres`. The adapter factory now rejects `type: tushare` / `type: akshare` explicitly.

### DataAdapter (Three-Layer Architecture)

The `DataAdapter` implements a primary/fallback pattern with health checking:

```go
type DataAdapter struct {
    primary  Provider    // e.g., PostgresProvider
    fallback Provider    // e.g., HttpProvider (L0 data service)
    logger   zerolog.Logger
}
```

- **Primary**: Local PostgreSQL for fast, reliable data
- **Fallback**: A read-only L0-facing provider (e.g., `HttpProvider` → data service) when local data is missing
- **Auto-switching**: Health checks on every request, automatic fallback on failure

### CachedProvider（Redis 缓存装饰）—— **已于 2026-11-12 移除**

`pkg/marketdata/cached_provider.go` 随 `CORE-REDIS-EXIT` 删除：`CachedProvider` /
`CacheConfig` 全仓零实例化，`go-redis` 依赖一并移除。本仓没有任何缓存装饰层；
行情读路径直接走本地 PG 与 data 服务回落。历史设计（TTL 1h OHLCV / 24h
fundamentals、`ohlcv:{symbol}:{start}:{end}` 键）只在 Git 历史里，不再作为接线参照。

### DataEventBus (Pub/Sub)

Event-driven data updates for real-time synchronization:

```go
type DataEventBus struct {
    mu        sync.RWMutex
    listeners map[EventType][]EventListener
}
```

Event types: `EventOHLCVUpdated`, `EventFundamentalUpdated`, `EventStockListUpdated`

### TimescaleDB Schema

```sql
-- Stocks table
CREATE TABLE stocks (
    symbol TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    exchange TEXT NOT NULL,
    market TEXT NOT NULL,
    sector TEXT,
    market_cap FLOAT,
    float_market_cap FLOAT,
    status TEXT DEFAULT 'active',
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW()
);

-- Daily OHLCV (hypertable)
CREATE TABLE ohlcv_daily (
    symbol TEXT,
    date TIMESTAMPTZ,
    open FLOAT,
    high FLOAT,
    low FLOAT,
    close FLOAT,
    volume FLOAT,
    turnover FLOAT,
    PRIMARY KEY (symbol, date)
);

SELECT create_hypertable('ohlcv_daily', 'date');

-- Fundamentals
-- 原独立的 fundamentals 表已在 EQD-P3-1（C-8）中并入 stock_fundamentals 并 DROP：
-- 两表 12 个指标列同名同义，读写路径统一为 stock_fundamentals（见 ODR-056 / migration 025）。

-- [已废止] public.factor_cache 已于 2026-11-12 随 CORE-FACTOR-CACHE-RETIRE / Migration 066 DROP；因子值改 run 级内存物化。以下 DDL 仅存历史，不得重建。
CREATE TABLE factor_cache (
    symbol TEXT,
    date TIMESTAMPTZ,
    factor_name TEXT,
    factor_value FLOAT,
    PRIMARY KEY (symbol, date, factor_name)
);

SELECT create_hypertable('factor_cache', 'date');
```

### 模块化内核新表（2026-10-08，目标形态）

> 以下表为模块化内核的目标 schema，遵循单一事实源、禁止双写。**尚未实施**者见表；`quant.strategy_state` **已随 SPEC-R-01 实施**（2026-10-21，Migration 055，DDL 文本 `storage.StrategyStateSchemaDDL`，已并入 `migrate()`；2026-10-23 随 QT-16 修订——PK 扩 `(strategy_id, run_id, shard_key)` + 身份信封四列，旧库由 Migration 058 幂等迁移，冻结 schema 的 strategy_state 节同步修订）；`audit.message_log` 同样已收编（Migration 054，`storage.AuditSchemaDDL`）；`quant.external_signals` **已随 K8 实施**（2026-10-12，见下节），不再列入本表。

| 表 | 归属模块 | 用途 |
|---|---|---|
| `quant.portfolio_snapshot` | portfolio | 组合净值 / 持仓快照 |
| `quant.positions` | portfolio | 当前持仓 |
| `quant.risk_events` | risk-engine | 风控裁决记录 |
| `quant.orders` | exec-engine | 订单生命周期 |
| `quant.fills` | exec-engine | 成交回报 |
| `quant.recon_report` | exec-engine | 对账差异报告 |
| `quant.strategy_state` | strategy-runtime | L2/L3 流式策略状态（`SaveState`）——**已实施**（SPEC-R-01，Migration 055；QT-16 扩分片 + 信封，Migration 058） |
| `audit.message_log` | eventstore | 模块间消息（先记录后分发，BusTap 语义）——**已收编**（SPEC-R-01，Migration 054） |

### 外部模型信号注入（K8，已实施 — 2026-10-12）

> 引擎取信号改经 `SignalProvider` 接口（`pkg/strategy/signal_provider.go`）；外部模型（进程外，任意 Python/ML 框架）不直接下单，产出信号经 HTTP 写入门注入 `quant.external_signals`，由 `SignalStrategy` 按 `as_of` 拉取消费。契约级防前视：`Signals(ctx, scope, asOf)` 只返回 `as_of <= asOf` 的信号——未来信号物理不可见是接口语义（`RejectFutureSignals` fail-loud，`DayOf` 日粒度为唯一判定口径），写入门对未来的 `as_of` 直接 400。

| Method | Path | 说明 |
|---|---|---|
| POST | `/api/signals` | 批量写入 `ExternalSignal`（RBAC `trader`/`admin`）；逐条 `ValidateExternalSignal` + 未来 as_of 拒绝，全批校验先于落库；`content_hash`（model_id/symbol/direction/strength/as_of 的 sha256）幂等去重，重复注入安全 |

`quant.external_signals` 表（Migration 048，`storage.ExternalSignalsSchemaDDL`，镜像 `docs/migrations/048`）：`content_hash` UNIQUE 既是幂等键也是证据坐标的 source 位；`factors` 为诊断快照（JSONB，不入哈希）。消费侧 `SignalStrategy.ListFor` 按 (model_id, symbol) + `as_of <= upTo` 拉取。

### Provider 生命周期（QT-14，已实施 — 2026-10-23）

> `pkg/strategy/signal_provider.go` 在 `SignalProvider` 旁落三个类型（落点裁决：**不进 contracts**，见 `docs/design/qt-decoupling/w1-repo-ownership.md` §2.3——消费方全在 core，无第二仓需要）：
>
> - `RunMeta`：run 身份与输入快照（RunID = 引擎 backtestID / Strategy / Params / Start / End / Universe）。`Params` 通路归 QT-20，今日恒空。
> - `SessionLifecycle`（`BeginRun(ctx, meta)` / `EndRun(ctx, runID)`）：有状态 provider 必须实现。EndRun = finalize + Close，信号归属该 runID，**不许跨 run 合并**；会话数超限 fail-closed 不排队；顺序 run 同样走 Begin/End（不做「复用会话」优化）。
> - `Stateful`：显式状态声明。`Stateful()==true` 却未实现 `SessionLifecycle` ⇒ **装配期拒绝构造**（`strategy.ValidateSessionLifecycle`，在 `NewEngineWithOptions` 里执行；bootstrap `BuildBacktestEngine` 把该错误连同 `data_service.url` 解析失败一起向上返回，由 `cmd/worker` 拒绝启动）——不做「可选接口 + 静默降级」。
>
> 引擎执行（`runBacktestInternal`）：拿到 backtestID 后 BeginRun、defer EndRun（错误路径同样走到）；EndRun 失败且本 run 无更早错误时接管为 run 失败——finalize/Close 没做成的结果不可信。绕过装配塞进来的 stateful-no-lifecycle provider 由运行期第二道门拦下（`runContext.beginProviderSession`）。
>
> `LocalSignalProvider` 如实声明 `Stateful` 并实现 `SessionLifecycle`（会话上限 1——一个 provider 的实例缓存就是一份 run 的状态，并发第二个 BeginRun 直接报错）；`Signals` 无会话即拒绝。QT-11 的「一个 provider 只服务一个 run」由此从注释纪律升级为代码：跨 run 共享 provider 的调用路径当场报错，而不是悄悄串状态。
>
> 执法测试：`pkg/strategy/signal_provider_lifecycle_test.go`（会话门 / 簿记 fail-closed / EndRun = Cleanup + 清缓存）+ `pkg/backtest/engine_provider_session_test.go`（装配门 / 运行期第二道门 / 每笔 run 恰好一次 Begin-End 且 RunMeta 逐字段正确 / Begin/End 失败即 run 失败）。破坏验证 8 腿改坏→变红→还原（见 TASKS.md QT-14 施工记录）。

### 产业链静态数据层（P2-2，已实施 — quant schema 四表）

> ADR-023 数据层 L1「产业链图谱」的静态底座（TASKS.md §五 P2-2，2026-10-12）。取代手抄快照：四表统一带 `source`（来源标识）+ `as_of`（观察时点）溯源列，各有幂等唯一约束（同键重导刷新行，不插新行）。加表唯一执行路径为 `pkg/storage/postgres.go` 内联 `migrate()`（Migration 049，DDL 文本 `SupplyChainSchemaDDL`，镜像 `docs/migrations/049_add_supply_chain_tables.sql`）。

| 表 | 唯一键（幂等） | 用途 |
|---|---|---|
| `quant.sw_industry_tree` | `code` | 申万行业树（`parent_code` 一级行业为空串哨兵；`is_leaf` 由父子关系导入时推导） |
| `quant.supply_chain_edge` | `upstream+downstream+relation` | 组件→整机 / 上下游映射；`relation=industry_member` 为申万行业成分（index_member）——**当前成分快照，非 PIT**：仅 `out_date` 为空的段（当前在表成员）入表，历史出表段导入时过滤（P2-2-R2 裁决①） |
| `quant.industry_vitality` | `industry_code+metric+obs_date+source` | 行业景气指标（`obs_date` 为 DATE，PIT；唯一键含 source——不同来源各行其行） |
| `quant.etf_constituent` | `etf_code+symbol+obs_date` | ETF 成分（`obs_date` 为报告期，PIT；`weight` 为占净值比例百分数） |

**导入**（`pkg/data/supply_chain.go`，ETL 错误一律向上传播、幂等落库）：tushare `index_classify` → 行业树；`index_member` → 成分边（仅 `out_date` 为空的当前在表段，历史出表段过滤，见上表注）；`fund_portfolio` → ETF 成分；行业景气指标首版为 seed CSV 导入器（无现成 API，`source` 取自 CSV 列，人工维护）。

**只读查询 API**（`cmd/analysis/handlers_industry.go`，不设 RBAC；空结果为 200 + `[]`；非法参数 400 先于库访问；未接库 503）：

| Method | Path | 参数 | 说明 |
|---|---|---|---|
| GET | `/api/industry/tree` | `level`、`parent_code`（均可选） | 行业树节点，按 code 排序 |
| GET | `/api/industry/edges` | `upstream`/`downstream`/`relation`（至少一个） | 上下游/成分映射；无过滤全表扫描 400 |
| GET | `/api/industry/vitality` | `industry_code`（必填）、`metric`、`start_date`、`end_date`（可选） | 景气观测，按 (obs_date, metric) 排序 |
| GET | `/api/industry/etf/{etf_code}/constituents` | `obs_date`（可选） | ETF 成分；省略 obs_date 取最新报告期 |

契约详情（请求/响应 schema）以 `docs/openapi.yaml`（`/api/industry/*`，tag `Industry`）为准。

### tushare.pro API Adapter
- REST API with token authentication
- Rate limiting: 200 requests/minute
- Data normalization to unified format
- Local cache with TTL

---

## Tools API (S7-P3-3)

> **历史取证口径（2026-11-30 标注）**：工具注册表与执行体已随 2026-10-09 AI 拆仓迁往
> `tellurion-agent`（`pkg/ai/tools`）。本仓 `cmd/analysis` 对 `/api/tools*` 只做
> **纯反代**（`handlers_ai_proxy.go`），`buildToolsRegistry()` 在本仓已不存在
> （`cmd/analysis/main.go` 只剩说明注释）。本节的工具清单、分组与 handler 细节是
> 当时形态；**端点面**仍有效（反代），**实现与清单**以 `tellurion-agent` 为准。

> 架构方向：本服务作为对外的工具提供方，外部 agent 通过 HTTP 调用工具。

### GET /api/tools

列出所有已注册工具及其 schema。

**响应**:
```json
{
  "tools": [
    {
      "name": "backtest.run",
      "description": "Run a backtest for a strategy",
      "parameters": [...],
      "output_schema": {...}
    }
  ],
  "count": 16
}
```

### GET /api/tools/:name

获取单个工具的 schema。

**响应**: `ToolInfo` 对象（name + description + parameters + output_schema）

**错误**:
- `404` `{"error": "...", "code": "TOOL_NOT_REGISTERED"}`

### POST /api/tools/:name

执行工具。

**请求体**:
```json
{
  "args": {
    "strategy_name": "momentum",
    "stock_pool": ["000001.SZ"],
    "start_date": "2022-01-01",
    "end_date": "2024-01-01"
  }
}
```

**响应**: `{"result": <任意 JSON 值>}`

**错误**:
- `404` `TOOL_NOT_REGISTERED` — 工具名未注册
- `400` `INVALID_ARGS` — 参数缺失或类型错误
- `400` `INVALID_BODY` — 请求体非合法 JSON
- `500` `TOOL_EXECUTION_FAILED` — 工具执行失败

### 内置工具

> S7-P3-3 注册了原始 8 个工具；Hermes Phase 1 (S7-P3-4) 新增 8 个工具；
> Hermes Phase 2 新增 2 个；EQD-P2-1 (2026-09-15, ODR-057) 新增 1 个
> （`research.profile`），当前共 19 个，分为 10 组。详见 `cmd/analysis/setup.go` `buildToolsRegistry()`。

#### 原始工具 (S7-P3-3, 8 个)

| 工具名 | 参数 | 输出 | 验证门禁 |
|--------|------|------|---------|
| `backtest.run` | strategy_name, stock_pool, start_date, end_date | BacktestResult | L3 |
| `factor.compute` | formula, symbols, start_date, end_date | map[string][]float64 | — |
| `factor.evaluate` | formula, symbols, start_date, end_date | FactorMetrics | — |
| `data.ohlcv` | symbol, start_date, end_date | []OHLCV | — |
| `data.stocks` | symbol? | []Stock | — |
| `data.fundamentals` | symbol, start_date?, end_date? | []Fundamental | — |
| `strategy.list` | (无) | []StrategyInfo | — |
| `strategy.get` | name | StrategyInfo | — |

#### Hermes Phase 1 新增工具 (S7-P3-4, 8 个)

| 工具名 | 参数 | 输出 | 验证门禁 |
|--------|------|------|---------|
| `validate_factor` | expression | {valid, inputs, ast, error, level, passed, reason, recommendation} | L1 (<1s) |
| `compute_factor_ic` | expression, symbols, start_date, end_date | computeFactorICResult {ic, ir, level, passed, reason, recommendation} | L2 (<10s) |
| `walk_forward_validate` | strategy_name, stock_pool, start_date, end_date, train_days?, test_days? | walkForwardSummary {..., level, passed, reason, recommendation} | L4 (<10min) |
| `list_factors` | category?, min_ic?, limit? | []FactorGene | — |
| `save_factor` | name, category, formula, description, rationale?, ic, turnover, sharpe? | {factor_id} | — |
| `list_strategies` | strategy_type?, min_fitness?, limit? | []StrategyGene | — |
| `save_strategy` | name, strategy_yaml, factor_ids?, sharpe, max_drawdown, total_return | {strategy_id} | — |
| `summarize_backtest` | result_json | backtestSummary {..., level, passed, reason, recommendation} | L3 |

#### Hermes Phase 2 新增工具

| 工具名 | 参数 | 输出 | 验证门禁 |
|--------|------|------|---------|
| `get_strategy_lineage` | strategy_id, max_depth? (default 5) | strategyLineageResult {root, depth_reached, max_depth, cycles_detected?, missing_parent_ids?} | — |
| `get_market_regime` | start_date, end_date, symbol? (default 000300.SH) | marketRegimeResult {symbol, start_date, end_date, bars_analyzed, trend, volatility, sentiment, as_of} | — |

> **GetStrategyLineageTool (Phase 2.2)**: 递归查询策略的系谱树（祖先链）。
> 输入 `strategy_id`，沿 `ParentIDs` 向上遍历，构造嵌套树形结构。
> 每个节点携带 id/name/strategy_type/factor_ids/parent_ids/sharpe/fitness/
> generation/status；丢弃重型字段（Code/Params/Description/timestamps）以保持
> LLM 友好的 JSON 大小（< 500 tokens）。
>
> 遍历使用标准 DFS 白/灰/黑三色算法区分两种情况：
> - **BLACK**（已完全展开的共享祖先）— 静默跳过，避免重复子树
> - **GRAY**（递归栈上的祖先，构成真环）— 记录到 `cycles_detected`
>
> 缺失父策略（Get 返回错误）记录到 `missing_parent_ids`，分支终止但兄弟继续展开。
> 同一缺失 ID 经多条路径到达时去重。
>
> `max_depth` 限制递归深度（默认 5，上限 10）。0 = 只返回根节点。
> 根节点本身找不到时返回错误（区别于"找到但树中有缺失"）。

> **GetMarketRegimeTool (Phase 2.3)**: 分析指定时间段的市场状态
> （牛市/熊市/震荡 + 波动率水平 + 情绪分数）。包装
> `risk.RiskManager.DetectRegime()`，输入 OHLCV 序列，输出
> `*domain.MarketRegime`。
>
> 工具内部完成 OHLCV 获取 → 类型转换 → 状态检测的完整流水线：
> 1. 通过 `DataSourceClient.FetchOHLCV` 从 data-service 获取原始 OHLCV 记录
> 2. `recordsToOHLCV` 将 `[]map[string]interface{}` 转换为 `[]domain.OHLCV`
>    （按日期升序排序，防御性处理多种日期格式）
> 3. 调用 `DetectRegime` 进行 MA 交叉 + 波动率分类
>
> 默认 symbol 为 `000300.SH`（沪深 300 指数，A 股市场基准）。
> `DetectRegime` 需要至少 `SlowMAPeriod`（通常 200）根 K 线，不足时返回错误。
> 结果扁平化为 `marketRegimeResult`（避免嵌套，LLM 友好）。

> **验证门禁架构**: L1 语法检查 → L2 快速 IC → L3 标准回测 → L4 Walk-Forward 过拟合检测。
>
> **GateDecision (Phase 2.1)**: 所有 L1-L4 门禁工具的返回值都嵌入统一的
> `GateDecision { level, passed, reason, recommendation }` 结构。
> - `level`: 门禁标识 ("L1"/"L2"/"L3"/"L4")
> - `passed`: 是否通过门禁阈值（机器可读）
> - `reason`: 失败原因代码（`passed`/`syntax_error`/`low_ic`/`low_sharpe`/
>   `excessive_drawdown`/`sharpe_gap_exceeded`/`low_oos_sharpe`）
> - `recommendation`: LLM 可读的中文建议
>
> Hermes 只需读取 `passed` 字段即可决定是否进入下一层，无需解析工具特定字段。
> 门禁阈值在 `pkg/tools/builtin/gate.go` 集中定义（`GateL2MinIC=0.02`、
> `GateL3MinSharpe=0.50`、`GateL3MaxDrawdown=-0.30`、`GateL4MaxSharpeGap=0.30`、
> `GateL4MinOOSSharpe=0.30`）。L4 的 `passed` 可能与引擎的 `overall_pass`
> 不同——前者使用更严格的门禁阈值，是 Hermes 决定是否保存到基因池的权威依据。
> 因子/策略必须按序通过 L1→L2→L3→L4 才能保存到基因池。
> 详见 Hermes Agent Integration System Design §6。
> ⚠️ 该设计文档原位于 `.trae/documents/`，已随目录删除而遗失（2026-09-16 CI 文档校验发现）。
> 现行行为以 `docs/hermes/` 下的配置与 prompts 为准；如需补回该设计文档，见 TASKS P2-11。

#### EQD-P2-1 新增工具 (2026-09-15, 1 个)

| 工具名 | 参数 | 输出 | 验证门禁 |
|--------|------|------|---------|
| `research.profile` | ticker (required), sections? | profileResult {ticker, name, schema_version, source, stale, stale_reason?, generated_at, last_researched, needs_review, review_reason?, conclusions[], questions[]} | — |

> **ResearchProfileTool (EQD-P2-1, 桥 B2, ODR-057)**: 读取某标的的研究档案
> （EquityDeep 侧的结论 + 疑点），实现于 `pkg/tools/builtin/research_tool.go`。
> 来源解析为「PG `research.*` 投影优先 → vault `_profile.json` 镜像回退 →
> 404 `NOT_FOUND`」；输出逐字对齐契约 C2（citations 原样透传，不做 LLM 二次加工），
> 并附 `source` / `stale` 字段供调用方判断来源与可信度。

#### Hermes Agent Configuration & Skill (Phase 2.4-2.5)

Hermes 端的配置和工作流定义存放在 `docs/hermes/` 下，Go 后端不读取这些文件
（per System Design §7 边界划分 — Hermes 是唯一工作流存储）。三组文件协同：

| 文件 | 角色 | 部署路径 | 关注点 |
|------|------|---------|--------|
| [docs/hermes/prompts/quant-research.md](hermes/prompts/quant-research.md) | System Prompt | `~/.hermes/prompts/quant-research.md` | 研究员角色 + 能力描述 + 约束规则 |
| [docs/hermes/skills/autonomous_factor_mining.md](hermes/skills/autonomous_factor_mining.md) | Skill 定义 | `~/.hermes/skills/autonomous_factor_mining.md` | 10 步自主挖掘循环 + 终止条件 |
| [docs/hermes/config/hermes.yaml](hermes/config/hermes.yaml) | Agent 配置 | `~/.hermes/config/hermes.yaml` | 模型 + 内存 + 预算 + 安全护栏 |
| [docs/hermes/tools-quant-backtest.yaml](hermes/tools-quant-backtest.yaml) | MCP 工具镜像 | `~/.hermes/tools/quant-backtest.yaml` | 19 个工具的静态 schema |

**autonomous_factor_mining Skill (Phase 2.4)** 定义 10 步循环：

1. `list_factors` + `get_strategy_lineage` + `get_market_regime` — 查询已有因子 + 系谱路径 + 市场状态
2. LLM 推理生成因子假设（DSL 表达式）
3. `validate_factor` — L1 语法门禁
4. `compute_factor_ic` — L2 快速 IC 门禁
5. 生成策略 YAML（根据 market regime 调整 risk 参数）
6. `backtest.run` + `summarize_backtest` — L3 标准回测
7. `walk_forward_validate` — L4 分段稳健性概览（rolling-origin 分段回测；「过拟合检测」的字段名是历史遗留，见 REV-20）
8. `save_factor` + `save_strategy` — 沉淀到基因池
9. `get_strategy_lineage` 反思 — 为下一轮提供上下文
10. 检查终止条件（成功 / 预算耗尽 / 迭代上限 / 收敛停滞）

**Budget Controller (Phase 2.5)** 采用两层预算模型：

- **Layer 1 — Session-wide hard cap** (`hermes.yaml` `budget.*`):
  `max_cost_per_session=5.0` USD, `max_iterations=50`, `max_llm_calls=200`。
  Hermes 启动时读取，整个会话期间不可超过；即使 Skill 传入更大的值也会被截断。
- **Layer 2 — Per-skill-invocation soft default** (Skill 输入 `max_iterations`):
  默认 30，比 session cap 保守，留出 headroom 给其他 Skill。调用方可显式传入
  更小的值（如验收测试用 20）。

成本模型：`cost = (tokens_in + tokens_out) / 1000 * rate`，其中
Ollama 本地 `rate=0`，Together.ai hermes-3-8b `rate=$0.0002`，
Together.ai nous-hermes-3-70b `rate=$0.0006`（高质量可选模式）。

**安全护栏** (per System Design §附录A 风险登记):
- R1 过拟合幻觉 → 强制 L4 Walk-Forward (`require_l4_before_save: true`)
- R2 LLM 幻觉因子 → 强制 L1 语法门禁 (`require_l1_before_l2: true`)
- R3 成本爆炸 → 预算控制器 (`budget.max_cost_per_session`)
- R4 数据泄露 → 优先 Ollama 本地部署 (`prefer_local_model: true`)

**验收标准** (Phase 2): 给定 `{target_ic: 0.04, category: "momentum", budget: 2.0,
max_iterations: 20}`，Hermes 在 $2 预算内自主完成 L1-L4 验证并保存到基因池。
详见 [docs/hermes/e2e-acceptance-test.md](hermes/e2e-acceptance-test.md)。

#### Hermes Integration Tests (Phase 2.6-2.7)

| 测试层 | 文件 | 覆盖范围 |
|--------|------|---------|
| Go 单元测试 | `pkg/tools/builtin/*_test.go` | 每个工具的 Execute 方法（含 mock 依赖） |
| Go HTTP 集成测试 | `cmd/analysis/handlers_tools_integration_test.go` | 6 个测试：L1 门禁成功/失败 HTTP 往返、发现 schema 与执行一致性、save→list 往返、L1→save 链式、GateDecision 全字段 JSON 序列化 |
| Go 注册测试 | `cmd/analysis/setup_test.go` | 19 个工具全部注册、无重名 |
| Go HTTP plumbing | `cmd/analysis/handlers_tools_test.go` | 假工具测试 HTTP 层（状态码、错误分类、JSON 结构） |
| E2E 验收测试 | `docs/hermes/e2e-acceptance-test.md` | Hermes + Ollama + 全栈基础设施下的自主挖掘验收（手动执行） |

Go 集成测试 (Phase 2.7) 使用真实 builtin 工具 + mock 依赖，验证 L1 GateDecision
结构体通过 HTTP JSON 序列化往返后保持完整（level/passed/reason/recommendation 四
字段全部存在且类型正确）。这是 Hermes 自主循环的关键契约 — 如果任何字段缺失或类型
错误，自主循环会中断。

E2E 验收测试 (Phase 2.6) 需要 Hermes + Ollama + 全栈基础设施运行，包含 3 个冒烟
测试（工具发现、L1 门禁、市场状态）+ 完整自主循环 + 结果验证脚本。

---

## Microservices

### 1. Data Service (port 8081)
**Responsibilities**:
- Fetch data from multi-source adapters (Tushare, AkShare, Eastmoney, local Postgres)
- Normalize and store in TimescaleDB
- Serve data queries via HTTP API
- Expose adapter registry and fallback chains

**Endpoints** (registered in `cmd/data/main.go`):
```
GET  /health                       - Health check
GET  /stocks                       - List stocks (with filters)
GET  /stocks/:symbol               - Get single stock
GET  /stocks/count                 - Stock records + status split + latest quote date
                                     (DATA-02 / DATA-03, 见下方响应形状)
GET  /market/index                 - Get market index data (DATA-07, 见下方响应形状)
     ?symbol=000001.SH&date=2026-01-01
     两个参数都生效（DATA-11 (a1)，2026-10-16）：
       symbol  只认服务集 `000300.SH / 000001.SH / 399006.SZ` 之内的那一个，
               不传 = 三个都给；服务集外（含个股代码）⇒ 400 指名理由，**不透传**
               （`ohlcv_daily_qfq` 里全是股票，透传等于把一只股票当指数卖）。
       date    YYYY-MM-DD（只此一种格式，`20240101` 一律 400）⇒ 该日或之前**最近一根
               bar**。⚠️ 这不是 PIT 快照：可见锚点就是 trade_date 本身，没有公告日
               或摄取时刻过滤，别把它当成财务类数据的 PIT 读数（那套口径在 D2 线）。
GET  /ohlcv/:symbol                - Get OHLCV data for symbol
     ?start_date=20240101
     &end_date=20241231
     日期**只认 YYYYMMDD**（DATA-13，归档 docs/archive/TASKS-2026-10-16-archived.md：`2024-01-01` 这类写法 ⇒ 400
     `invalid start_date format, use YYYYMMDD`，不再被 parseDate 吞成
     零值日期后回 200 `{"ohlcv":null}` —— 把「格式不认」显示成「这段时间没有行情」）
POST /api/v1/ohlcv/bulk            - Bulk OHLCV query
GET  /fundamental/:symbol          - Get fundamental data
GET  /fundamentals/:symbol/history - PIT 财务历史（**数据服务内部面，网关不转发**，
                                     见下方「PIT 历史读数」；DATA-03 b2）
GET  /index/:code/constituents     - Get index constituent stocks
POST /sync/index-constituents/:index_code - Sync index constituents (DATA-06, 见下方响应形状)
POST /sync/index-daily/:index_code - Sync index daily bars (DATA-12, 见下方响应形状)
GET  /api/v1/trading/calendar      - **已退役**（ODR-062 S-C，见下方「Removed」清单）
POST /sync/calendar                - Sync trading calendar
POST /sync/stocks                  - Trigger stock-list sync
POST /sync/ohlcv                   - Trigger OHLCV sync (specific symbols)
POST /sync/ohlcv/all               - Trigger OHLCV sync for all stocks
POST /sync/fundamental             - Trigger fundamental sync

# Adapter registry & fallback chain (added in ODR-011)
GET  /api/datasource/registry/status    - Snapshot of all adapters and chains
GET  /api/datasource/registry/health    - Run HealthCheck on every adapter
GET  /api/datasource/registry/chains    - List configured fallback chains
```

> **DATA-10（2026-10-16）之后：这三个端点仍然是纯观测面，但「链全部没接线」不再是
> 事实**。`capital_flow` 这一条已经接进**作业层** ——
> `POST /api/sync/jobs`（job_type=`capital_flow`）→ `sync_jobs` → worker →
> `capitalFlowExecutor`（`cmd/data/capital_flow_executor.go`）→ `Registry.Fetch`
> → 归一 → **投点给 `tellurion-data` 的 `POST /ingest/points`**。
> （2026-10-25 QT-40 H4 ① 改的就是最后这一段：`→ source.NewETLPipeline → BulkInsert`
> 那两跳从 core 消失了，落库与 `visible_at` 推导归 `tellurion-data`；
> 决策与代价在 `tellurion-data:docs/adr/0006`。）
>
> 其余链（日线 / 分钟 / 实时 / 境外 / 板块 / 公告…）**仍然没有任何生产调用方**，
> 数据同步直连 `TushareClient`（`handlers_sync.go` 与 `sync_handlers.go` 里其余
> 执行器）—— 对那几条，`/chains` 展示的仍是**设计意图**，不是「今天会发生
> 的降级」。链上的不可达腿照旧点名：mootdx 以 nil transport 注册
> （`Enabled()=false`）、eastmoney 只声明 `capital_flow`（日线/分钟/实时三条链里
> 的 eastmoney 备胎是 chain drift 形状，`Registry.Fetch` 会 loud-skip）。
>
> **护栏的形状跟着变了两次**：`internal/repoguard/registry_etl_wiring_test.go` 规则 A
> 的判据是「站点必须逐条被批准」，白名单按 **文件 + 形态** 精确匹配（不是文件级
> 免检）并强制带理由，**死条目同样报红**。QT-40 H4 ① 之后白名单**为空**——core
> 生产代码里 `NewETLPipeline` 的引用与 `ETLPipeline.Process` 的调用方**双双归零**
> （2026-10-25 实测：非测试文件里只剩 `pkg/data/source/etl.go` 自己的定义；该包已于
> 2026-11-08 随 `SVC-CORE-DATA-RETIRE` 整体移出本仓，今天**连定义也不在 core**）。空名单不是
> 「守卫关掉」：同一批补了 `TestETLWiringEmptyAllowlistStillHasTeeth`，
> 它把「站点 + 空名单 ⇒ 必须红」钉成一条可执行的判据。规则 B（观测面文件出现
> `.Fetch` 即红）不变：解禁的是作业层，不是把 HTTP 面变成取数面。
>
> ⚠️ **代码接上了 ≠ 源取得到**（2026-10-16 实测，别把这两件事记成一件）：
> `/api/qt/stock/fflow/daykline/get` 这条 path 本机不可达 —— push2 恒 502、
> push2his 连接重置、浏览器同结果；同主机的 `ulist.np` / `kline` / `fflow/kline`
> 三条都返回 200。所以 `capital_flow` 表靠东财那条腿今天仍是 0 行（DBT-09 换源
> Tushare `moneyflow` 后灌过 18 行），真源那条腿挂在 build tag `data10live`
> （`cmd/data/capital_flow_live_test.go`），默认套件用 httptest 替身取证。失败是
> **可见**的而不是静默的：错误一路从源侧传到
> `sync_jobs.error_message`（`capital_flow: all 1 chunk(s) failed, nothing
> persisted: … eastmoney 502`），作业不会以 `completed` 收口。
>
> ⚠️ **未配置写面 = 这两条作业必失败**（H4 ① 刻意不回落本地 `BulkInsert`，
> 回落等于把刚消灭的第二写者藏进 fallback 分支）：`ingest_write.base_url` 空 ⇒
> 作业以 `ErrIngestWriteUnconfigured` 收口，`cmd/data/main.go` 启动时打一条 Warn。

#### `GET /stocks/count` 的响应形状（DATA-02，2026-10-14）

```json
{"count": <总行数>, "by_status": {"<status>": <行数>, "…": 0}, "latest_date": "<YYYY-MM-DD>" | null}
```

- `count` **含已退市**，且由各档**求和**导出（同一条 GROUP BY 的产物，不是第二次
  `COUNT(*)`）—— 所以「各档加起来不等于总数」这个中间态在这条端点上结构上不存在。
  把 `count` 读成"在市股票数"是错的；要在市数就取 `by_status.active`。
- `by_status` 逐值等于 `SELECT status, COUNT(*) FROM stocks GROUP BY status`。
- status 为 NULL 或空串的行折成 `"unknown"` 一档（该列可空：DDL 只有
  `DEFAULT 'active'`，无 NOT NULL）。这是一档**显式**读数，不是被静默丢弃的行。
- 票池为空时 `by_status` 序列化成 `{}` 而不是 `null`（前端类型按对象读，
  `null` 会被当成"字段不存在"而不是"票池是空的"）。
- `latest_date` 由 **DATA-03**（2026-10-16）落地：键**恒在**，值取自
  `SELECT MAX(trade_date) FROM ohlcv_daily_qfq`。原形状是把 date 扫进 `*string`
  （pgx 收到 `**string`）并丢弃 error，实测报
  `cannot scan date (OID 1082) in binary format into **string` —— 查询成功、值也回来了，
  是类型映射不进去，所以这个字段在任何库里都不曾出现过。
  - 现在三种情形各有形状：**读到日期** = `"YYYY-MM-DD"`；**库里没有行情** = 显式 `null`；
    **这一趟读失败** = 5xx。`null` 只表示「没有读数」这一个意思，不背「读挂了」这层含义。
  - 缺席不是合法形状：契约声明了它，读不出来就该响，而不是让界面无声少一个数。
  - 失败响应点名是哪一步（`httpserver.FailCause` 的静态文案），底层原因只进服务端日志 ——
    同一个端点上的「票池拆分没读到」与「行情日期没读到」不回同一个字节串。
- 网关 `GET /api/stocks/count` 是**字段透传**（`proxyRequest` 解码成 map 再编码），
  所以这条形状不需要网关侧改动，也不需要在网关再登记一遍。

#### `GET /market/index` 的响应形状（DATA-07，2026-10-16）

```json
{"indices": [{"code": "000300.SH", "name": "沪深300", "close": <数>,
  "change": <数|null>, "pct": <数|null>, "volume": <股>, "amount": <CNY|null>}]}
```

- **`volume` / `amount` 是新补上的通道**（此前响应里从来没有这两个字段，ui 那两格因此
  恒 '-'）。单位沿用规范层已定死的口径：`volume` 股（DATA-04）、`amount` CNY（DATA-05），
  **服务端不换算**——亿/万是展示层的事，这里除一次就有了第二处真相。
- `pct` 是**百分数刻度**（`1.23` 表示 +1.23%），沿用该字段改动前的语义；展示端不要再乘 100。
- `change` / `pct` 在没有上一期收盘时为 `null`，不是 `0` —— 把「无从算起」显示成
  `+0.00%` 是假数字。`amount` 在 `turnover` 列为 NULL 时同理（`market.index_daily.turnover`
  可空，NULL = 上游未发布，缺失≠0）。
- 一趟窗口函数取回最新一期与上一期收盘。旧形状是每个代码两趟查询、且第二趟的 error
  被丢进 `if err == nil` 分支，于是「读失败」与「这个指数没数据」同样是「这条不出现」。
  现在读失败 ⇒ 5xx（响应文案点名是这条端点读的，不是通用句），没数据 ⇒ `[]`。
- **参数怎么落地（DATA-11 (a1)，2026-10-16）**：`symbol` 把读数面收窄到服务集内的
  那一个代码（不传 = 三个都给），`date` 走 as-of（`trade_date <= date` 里最近的一根）。
  `prev_close` 与 `change/pct` 跟着**所选那一期**走，不是全表次新那期 —— 否则 as-of
  读到 9/20 那期时，涨跌幅会拿 9/23 当基准，等于用未来算现在。
  ⚠️ as-of 是「最近一根 bar」，**不是 PIT 快照**（无公告日/摄取时刻过滤）。
  坏参数一律 400（服务集外的 symbol / 非 `YYYY-MM-DD` 的 date），不折成 `[]` ——
  「这里不供给」与「今天没有行情」是两件事。
- **指数日线的数据源是独立表 `market.index_daily`（DATA-12，2026-10-16）**。此前
  `000300.SH / 000001.SH / 399006.SZ` 在 `ohlcv_daily_qfq` 里 0 行、全库也没有指数
  日线表，故这条端点长期回 `{"indices":[]}`。DATA-12 补上数据面：新表
  `market.index_daily`（**B 类规范化数据**，A–E 分区表口径）+ tushare `index_daily`
  新源 + `POST /sync/index-daily/:index_code` 灌数入口，本端点的读路径
  （`LatestIndexBars`）改从新表取数。**未灌数的库仍如实回 `[]`** —— 空数组是
  「今天没有行情」，不是这条端点的缺陷。
- 指数日线**不进** `ohlcv_daily_qfq`：那张表全是股票，指数代码进去会被票池 / 因子
  计算 / NT 导出当成一只普通股票看见 —— 这正是 DATA-12 要避开的形态。
- 参数化（DATA-11）与数据面（DATA-12）是两件事：DATA-11 之后这条端点认参数，
  但库里没数时它照样如实回空。
- 库里没有行的代码**不产出条目**，不会编一条零值读数（零值 close 会被读成「收盘价 0.00」）。

#### PIT 历史读数：`/fundamentals/:symbol/history` 不对 SPA 开放（DATA-03 b2，2026-10-16）

- 该路由只存在于**数据服务**（`cmd/data/main.go:208`），网关不转发，`openapi.yaml`
  也不登记 —— 这是裁决后的形状，不是遗漏。护栏在
  `cmd/analysis/deps_test.go`：有人加转发就红。
- 为什么不开这个面：PIT 三时刻（财务期末 / 公告披露 / 因子可交易起始）的数据前提是
  `fundamentals_detail`，该表 2026-10-16 实测 **0 行**（摄取链路未通 = **EQD-P1-2**）。
  转发出去只会给前端一条恒回 `{"history":null}` 的通道 —— 一个看起来能用、
  实际给不出读数的面，比"没有面"更坏。
- 工单 ③ 的注同样是这条：**通道与数据是两件事，别混着结案**。
  等 EQD-P1-2 通了，再按「先有数、再开面」的顺序另立单补。

#### `POST /sync/index-constituents/:index_code` 的响应形状（DATA-06，2026-10-16）

成功（200）：

```json
{"message": "index constituents synced successfully", "index_code": "000300.SH",
 "fetched_count": <取到条数>, "persisted_count": <落库条数>}
```

- 旧形状是单个 `count`。DATA-06 把它拆成两个可区分的数：`SaveIndexConstituentBatch`
  是全有全无的单事务，**成功路径上两数恒等**；「取到了但没落库」不再可能以 200 出现。
- **落库失败 ⇒ 500**，`error.message` 为静态文案 `"index constituents fetched but
  failed to persist"`（经 `data.ErrIndexConstituentPersistFailed` 哨兵区分环节）；
  原始 DB 错误按本仓 5xx 口径**只进日志不进响应体**。取数失败同样 500（通用文案）。
- 此前落库 error 只 `logger.Warn`，端点照样回 `"synced successfully"` ——
  「Tushare 取到了、一行没写进去」与「写成功」在 HTTP 面上不可区分（工单 ②）。
- `GET /index/:code/constituents` 的 DB 回源路径共用同一函数，语义随之一致：
  回源落库失败 ⇒ 500（旧行为是把未落库的行直接回给调用方）。

#### `POST /sync/index-daily/:index_code` 的响应形状（DATA-12，2026-10-16）

成功（200）：

```json
{"message": "index daily synced successfully", "index_code": "000300.SH",
 "fetched_count": <取到条数>, "persisted_count": <落库条数>}
```

- 灌数入口是 **HTTP 层**（仿 DATA-06 的 `POST /sync/index-constituents/:index_code`），
  不是作业层：单指数一次 tushare `index_daily` 调用即可取全区间，没有无界批量问题。
- `:index_code` 只认服务集 `000300.SH / 000001.SH / 399006.SZ`（与 `GET /market/index`
  的 `?symbol=` 同一份来源，不另抄清单）；服务集外 ⇒ 400 指名理由。
- `start_date` / `end_date` 可选（`YYYYMMDD`；`YYYY-MM-DD` 由 `formatDate` 折叠成
  `YYYYMMDD`；不传 = 不限）。
- **单位在同步边界换算**：源侧 `index_daily` 的 `vol` 是**手**、`amount` 是**千元**，
  落 `market.index_daily` 前换成规范层口径 **股**（×100）/ **CNY**（×1000）——
  与个股 `daily` 同常量（`sharesPerLot` / `cnyPerAmountUnit`）。依据是 2026-10-16
  真库实测：沪深300 成分股当日量/额求和 vs `index_daily` 原值，×100 / ×1000 后
  比值 ≈0.949 / 0.951（成分股口径 vs 整指数口径的差异）。**不换算 = 差 100 / 1000 倍
  的脏数据入库**（工单 ③ 点名单位必须实测校准，不准猜）。
- 落库走 `market.index_daily` 的幂等键 `(code, trade_date)`：同键重导原地刷新
  （ON CONFLICT DO UPDATE），不插重复行；`fetched_count` 与 `persisted_count` 在成功
  路径上恒等（全有全无的单事务）。
- **落库失败 ⇒ 500**，`error.message` 为静态文案 `"index daily fetched but failed to
  persist"`（经 `data.ErrIndexDailyPersistFailed` 哨兵区分环节）；原始 DB 错误按本仓
  5xx 口径只进日志不进响应体。取数失败同样 500（通用文案）。
- 响应**有行却全部被跳过**（缺 close / vol，或 trade_date 不可解析）⇒ 报错，
  不以「导入 0 行」伪装成功（对齐 P2-2-R3 的闸门口径）。

### 2. Strategy Service (port 8082) — **已删除（REV-16，2026-10-17）**

> **Status**: Removed. ADR-012 closed.
>
> 该服务在 OBS-11 删掉信号端点与引擎侧 fallback 之后只剩 `/health` 与恒空的
> `/strategies`（`registerStrategies` 不注册任何策略），**零调用方**：全仓非测试
> 代码没有 `strategy_service` 读取，ADR-012/031 设想的「远程 SignalProvider 将来
> 形态」所依赖的 core 侧接口也已拆掉——standby 没有占位价值。
>
> **策略执行现在只走进程内路径**：策略注册表在 analysis-service 内（`pkg/strategy`），
> 信号由 `Engine` 直接调本地注册表生成（见上方 Backtest 与 ExpressionStrategy 章节）。
> `pkg/strategy` **库层保留**——将来若真需要远程形态，从库层重建服务很便宜。
>
> 下列端点清单仅作历史记录，**不要**据此调用（`POST /signals`、`GET /signals/:date`
> 均已不存在）：
```
GET  /health                      - Health check                [removed]
GET  /strategies                  - List available strategies   [removed]
GET  /strategies/:name            - Get strategy details        [removed]
POST /strategies/load             - Load a strategy             [removed]
POST /strategies/unload/:name     - Unload a strategy           [removed]
POST /signals                     - Generate signals            [removed, OBS-11]
GET  /signals/:date               - Get signals for date        [removed, OBS-11]
```

### 3. Risk API (in-process, /api/risk/* on :8085) ✅ *Implemented — P1-15 (ODR-021)*
> **Status**: Implemented as in-process `risk.RiskManager` in analysis-service.
> Merged from standalone risk-service(8083) per ODR-021 (P1-15, 2026-06-12).

**Responsibilities**:
- Calculate position sizes
- Monitor portfolio risk metrics
- Apply dynamic stop-losses
- Market regime detection

**Endpoints** (all on analysis-service :8085):
```
POST /api/risk/calculate_position   - Calculate position size
     {"portfolio_value": 1000000, "signal": {...}, "market_regime": {...}}
POST /api/risk/detect_regime        - Detect current market regime
     // 形状一（存量）：内联 OHLCV，回测引擎用
     {"data": [{symbol, date, open, high, low, close, volume, ...}, ...]}
     // 形状二（QT-70）：symbol + 日期区间，服务端取前复权日线
     {"symbol": "600000.SH", "start_date": "2024-01-01", "end_date": "2024-12-31"}
     // 内联 data 非空时优先。粗粒度形状：三字段缺一/日期坏/start>end ⇒ 400；
     // 取数面未接线 ⇒ 503；区间内无行 ⇒ 404（不拿空序列编一份看似合理的 regime）。
POST /api/risk/check_stoploss       - Check stop-loss triggers
     {"positions": [...], "current_prices": {...}}
GET  /api/risk/metrics              - Get current risk metrics
     ?portfolio_value=1000000

# Legacy aliases (no /api/risk prefix, backward compat):
POST /calculate_position            - legacy alias for /api/risk/calculate_position
POST /detect_regime                 - legacy alias
POST /check_stoploss                - legacy alias
GET  /risk_metrics                  - legacy alias
```

> **Source**: `cmd/analysis/handlers_risk.go` — `RiskHandler.RegisterRoutes`

### 4. Execution API (/api/execution/* on :8085) ✅ *Implemented — P1-15 (ODR-021)*
> **Status**: LiveTrader interface defined. **2026-11-10（SVC-CORE-BROKER-RETIRE）**：进程内 MockTrader / 订单存储 / XTP 适配已删除，`/api/execution/*` 的执行面是 broker HTTP（`pkg/brokerhttp`，`BROKER_URL` 缺失即装配失败）。券商适配 owner 在 `tellurion-broker`。Merged from standalone execution-service(8084) per ODR-021 (P1-15, 2026-06-12).

**Responsibilities**:
- Order management (submit, cancel, query)
- Simulated order execution with A-share trading rules (成本/结算口径在 core 运行域；报单经 broker HTTP)
- Position tracking with T+1 settlement
- Account summary and PnL tracking
- Batch order submission
- Quote subscription (mock streaming)

**LiveTrader Interface** (`pkg/trading/trader.go`):
```go
type LiveTrader interface {
    SubmitOrder(ctx context.Context, symbol string, direction domain.Direction, orderType domain.OrderType, quantity float64, price float64) (*OrderResult, error)
    CancelOrder(ctx context.Context, orderID string) error
    GetOrder(ctx context.Context, orderID string) (*OrderResult, error)
    GetPositions(ctx context.Context) ([]PositionInfo, error)
    GetAccount(ctx context.Context) (*AccountInfo, error)
    Name() string
    HealthCheck(ctx context.Context) error
}
```

**A-Share Trading Rules** (core 运行域的成本/结算口径；真实报单与交易所规则归 broker 仓):
- T+1 settlement: shares bought today cannot be sold today
- Stamp tax: 0.1% on sell trades only
- Commission: 0.03% with minimum 5 CNY per trade
- Transfer fee: 0.001% of trade value
- Slippage: 0.01% applied to execution price

**Endpoints** (all on analysis-service :8085):
```
POST /api/execution/orders            - Create new order
     {"decision_id": "<32-hex>", "symbol": "000001.SZ", "quantity": 100, "side": "long", "type": "market"}
GET  /api/execution/orders            - List orders
GET  /api/execution/orders/:id        - Get order status
POST /api/execution/orders/:id/cancel - Cancel order
GET  /api/execution/positions         - Get current positions
GET  /api/execution/account          - Get account summary

# Legacy aliases (root-level, backward compat):
POST /orders                          - legacy alias
GET  /orders                          - legacy alias
GET  /orders/:id                      - legacy alias
POST /orders/:id/cancel               - legacy alias
GET  /positions                       - legacy alias
GET  /account                        - legacy alias
```

> **Source**: `cmd/analysis/handlers_execution.go` — `ExecutionHandler.RegisterRoutes`
>
> **报送前同步裁决（2026-11-30，P1a④ / ODR-075 D1）**：`POST /api/execution/orders`
> 在调用 broker 之前先过 `risk.RiskEngine.CheckOrder`（最小裁决集：数量合法 →
> 停牌/不可交易 → 单票权重上限，`Policy.Config.MaxPositionWeight`）。三种结果：
> - 放行 → 照常报送（201）；
> - **裁决拒绝** → `422`，body 含 `{"status":"rejected","code":"risk_rejected","rule":"quantity|position_weight|not_tradable","error":"..."}`，
>   broker **零调用**（不复用模糊的 400 rejected，便于调用方区分「改参数重试」与「这笔单不该下」）；
> - 闸门缺失或裁决自身报错 → `503`（fail-closed，不静默放行）。
>
> 不在此列（留 K1+）：T+1、自成交、涨跌停等实盘合规规则。
>
> **`decision_id` 必填（V3 M1 §5.3，2026-12-07）**：手工单请求必须携带 `decision_id`
> （32 位小写 hex，由产出 `RebalanceDecision` 的那一处生成一次）。缺失/空白 ⇒ `400`，
> body 含 `{"status":"invalid_request","code":"decision_id_required","field":"decision_id","error":"..."}`
> —— 这是**请求不合法**，与上面的 `422 risk_rejected`（订单被风控拒绝）不是一回事。
> 服务端**不生成、不派生**该值（uuid / 时间戳 / 订单号顶替都不允许）：伪造的 id 指向
> 一条不存在的决策，比空串更坏（它能骗过所有「非空」校验）。
> `risk.CheckOrder` 入口另有一道 fail-closed 拒绝（`Reason=decision_id_missing`），
> 两层都把「空 `decision_id` ⇒ 拒绝」当不变量，而不是靠调用方自觉。
> 风控拒绝（`422`）的 body 另带 `gate`（命中的闸门常量）与 `decision_id`（回链）。
>
> **回测 run 的订单与这里不是同一条链（V3A-04 · 2026-12-09 钉住）**：上面这条
> 「报送前同步裁决」只覆盖**手工执行单**（`POST /api/execution/orders`，经
> `risk.RiskEngine.CheckOrder` 与六门闸门链 `risk.OrderChain.Evaluate`）。**回测
> run 内部的订单不经过六门闸门链**——它只经进程内 `risk.RiskManager` 的
> `calculatePosition` / `checkStopLosses` / `detectRegime`（仓位计算与止损/状态
> 检测），不跑 `Firewall` / `OrderChain.Evaluate`。原因：六门含「按交易时钟判
> 新鲜度 / 按墙钟判时戳」等只对实时/在途委托成立的语义，历史回放里没有「现在」，
> 套用会得出无意义的拒单。**这是被明确接受的语义差异，不是缺陷**；若将来要让
> 回测也走六门，只能走 `EvaluateClip`（只裁剪 turnover/bounds/liquidity，否决类
> 仍由 RiskManager），且必须在 `PORTFOLIO_CHAIN_MODE=off` 时不启用。重开条件：
> 触发「回测 run 的订单也须受换手/边界/流动性裁剪」的裁决落地后，另立工单接线并
> 补 `TestBacktestClipGatesDoNotVeto` 对拍；在此之前，本节口径与代码注释
> （`pkg/backtest/engine.go` 的 `SetRiskManager`）保持一致，不得各写一套。

### 5. ~~Paper Trading Service~~ — 已删除（AUD-19, 2026-09-22）

**这一节描述的 `/api/paper/*` 端点从未挂载过**，已整条删除。保留标题是为了让
查过旧版文档的人能看到「它去哪了」，而不是以为文档漏了一节。

删它的依据（逐项核实过，不是按「零调用方」一笔带过）：

- `registerPaperTradingRoutes` **零调用方** —— 10 个端点从未挂到任何 router。
- 前端确实有一个「模拟交易」页面在调这 10 个路径，**但那个页面打开就是 404**：
  功能从未上线，不是「坏了」。该页面（`PaperTrading.vue`）与它的导航入口
  已随本次删除。
- 能力上 7/10 已被**活的** `/api/execution/*` 覆盖（见上一节），且那套带 RBAC：
  orders / orders/:id / orders/:id/cancel / positions 一一对应，
  `/api/execution/account` 对应 portfolio。剩下的 start / stop / status 是
  「模拟会话生命周期」，没有生产用途。
- 底层的 `SimulatedDataFeed` 文件头自己写着 `for testing` —— 它是测试脚手架，
  不是行情接入。即使挂载起来也没有真实数据源。
- 顺带关掉了两个缺陷：`LiveEngine.GetPortfolio()` 恒返回「初始资金 + 空持仓」
  （字段从构造后从未被写入，AUD-31），且无锁返回内部指针（AUD-23）。
  两者都随消费方消失而删除。

**仍然有效的部分**：下面这些是 `pkg/trading` 的订单类型与校验规则。`LiveEngine` /
`OrderManager` 仍在仓库中（当前**无生产接线** —— `/api/execution/*` 走 broker HTTP
通道）。文档保留，免得下次需要时无从查起。

**Order types (P1-3 / ODR-016)** — `pkg/trading/engine.go:tryFillOrder`:
- `market` — 立即按 Ask/Bid 成交
- `limit` — 限价单: `Buy: Ask <= LimitPrice` 时成交, `Sell: Bid >= LimitPrice` 时成交; 成交价为限价或更优
- `stop` — 止损单: `Buy: Ask >= StopPrice` 触发后转市价; `Sell: Bid <= StopPrice` 触发后转市价
- `trailing` — 跟踪止损: HWM 单调递增, 触发价 = `HWM - TrailOffset` (TrailAmount 优先于 TrailPercent); 触发后转市价

字段要求 (server-side validation in `OrderManager.SubmitOrder`):
- `limit`     → `LimitPrice > 0`
- `stop`      → `StopPrice > 0`
- `trailing`  → `TrailAmount > 0` 或 `TrailPercent > 0`

### 6. Analysis Service (port 8085)
**Responsibilities**:
- API Gateway (proxies to data-service and ai-service)
- Backtesting engine
- Strategy CRUD management
- AI Copilot strategy generation
- Data source management
- Factor analysis (IC, quintile returns)
- Performance metrics calculation
- Report generation

**Endpoints**:

#### Health & Info
```
GET  /health                      - Health check
GET  /api/v1                      - API info and endpoint listing
```

#### Backtest
```
GET  /backtest?limit=20           - List recent backtest jobs
POST /backtest                    - Run backtest (sync or async)
     {
       "strategy": "value_momentum",
       "start_date": "2020-01-01",
       "end_date": "2024-12-31",
       "stock_pool": ["000001.SZ", ...],
       "initial_capital": 1000000,
       "commission_rate": 0.0003,
       "slippage_rate": 0.001        // 省略即 0.1%（全系统单一默认）
     }
GET  /backtest/:id                - Get backtest job status/result (async)
GET  /backtest/:id/report         - Get backtest report (checks DB if not in memory)
GET  /backtest/:id/trades         - Get backtest trades (checks DB if not in memory)
GET  /backtest/:id/equity         - Get equity curve data (checks DB if not in memory)
```

#### 分析产物读面（QT-78）：portfolio-snapshot / factor-exposures

归因消费端（`tellurion-analytics`）按 `{ANALYTICS_ARTIFACT_URL}/runs/{id}/<kind>`
取期末持仓与逐因子暴露。载荷由 core 的 `cmd/worker` 在 run 终态写入
`quant.run_analysis_artifacts`（Migration 062），读面也由 core 自持：

```
GET /api/runs/:id/portfolio-snapshot   - 期末持仓 + 基准分行业权重/收益
GET /api/runs/:id/factor-exposures     - 逐因子暴露 + 区间因子收益
```

**为什么在 core**：orchestration 的 `run.run_artifacts` 只存三 hash 身份，且其非目标
明写「不做对象存储」，没有 R2 读面；core 的 `POST /api/runs/jobs/{id}/artifacts`
也只回传身份。载荷因此不跨进程复制，orchestration 的冻结 schema 不动。

**wire 形状**（与 analytics `docs/api-schema.md` §6.2 逐字一致；定义本体在
`internal/analysisartifact/contract.go`）：

- `PortfolioSnapshot { holdings[], benchmark_sector_weights{}, benchmark_sector_returns{}, benchmark_return, dataset_hash }`
- `Holding { symbol, sector, weight, period_return }`
- `FactorExposures { factors[], dataset_hash }`
- `FactorExposure { name, exposure, factor_return }`

**口径**：

- `weight` = 期末 `MarketValue` 占比；`period_return` = 窗口首末收盘之比。
  「期末」取**收尾强平之前**的持仓快照（`BacktestState.TerminalPositions`）：
  引擎结算收益时会 `forceCloseAllPositions`，强平后 Tracker 为空，不能把空表
  当作期末持仓（那会让每个已结束的 run 都缺 `holdings`）；
- `benchmark_sector_weights` = 基准成分按期末 `MarketCap` 加权的行业权重；
- `benchmark_sector_returns` / `benchmark_return` = 窗口首末收盘、同样按市值加权；
- `exposure` = 持仓 `weight` 加权的期末因子 z-score；`factor_return` = 窗口末
  `top_minus_bot`。z-score 由 `Publisher.ZScores`（run 级物化读面）在装配期注入；
  未注入时 factor-exposures 按缺输入 fail-closed，不编空归因。`public.factor_cache`
  已删除（`CORE-FACTOR-CACHE-RETIRE`），发布期不再回库重读：QT-12 之后 run 内的
  因子缓存是 runContext 私有的、run 结束即释放；
- 因子清单取自 `tellurion-contracts:domain.BuiltinFactorDefinitions`（种子定义是
  唯一权威，本仓 `internal/repoguard` 钉住不许再抄一份清单）。名册在册 ≠ 本次有数：
  取不到 z-score 或 `top_minus_bot` 的因子不进产物。

**基准**：默认取 `config/analysis-service.yaml` 的 `benchmark.index_code`
（`000300.SH`），单条 run 可用 `engine_params.benchmark_index_code` 覆盖（open map，
不改冻结的 `BacktestResponse` 27 字段）。

**fail-closed**：缺持仓 / 缺行业 / 缺区间收益 / 缺基准成分时**不产出**该类产物
（`MissingError`，只记 Warn，不改变 run 结论）；读面此时 `404`，消费侧折成
`run_result_incomplete`。不许编一份空持仓让归因「算得出」。读面 `503` = 本部署未接库。

**已知局限**：市值取股票目录的最新 `MarketCap`，没有历史股本，故基准权重不是严格
PIT；区间收益用窗口首末收盘价（行情源已是前复权序列），未单独做复权校正。

**身份回传**：worker 仍调 orchestration 的 `POST /api/runs/jobs/{id}/artifacts`，
`artifact_uri` 写 `analysis:<run_id>`，`artifact_hash` 沿用 `run_provenance` 的策略
产物 hash；分析 bundle 的 sha256 只进日志，不污染 orchestration 的 provenance 读面。


#### Data Proxies (→ data-service :8081)

All of these are registered by `registerProxyRoutes`
(`cmd/analysis/handlers_proxy.go`). **The SPA reaches them through the `/api`
prefix only** — the no-prefix mirrors are gone (see "Removed" below).

```
GET  /api/ohlcv/:symbol           - Get OHLCV data for symbol
     ?start_date=20240101&end_date=20241231
                                     日期只认 YYYYMMDD（DATA-13，归档 docs/archive/TASKS-2026-10-16-archived.md；网关把数据服务的
                                     400 原状态码原文透出，不 launder）
POST /api/v1/ohlcv/bulk           - 批量行情查询（QT-50 第 4 类粗粒度动作）
     {"symbols": ["000001.SZ", ...], "start_date": "20240101", "end_date": "20241231"}
                                     一次请求取回多 symbol × 日期区间；转发到 data-service 同名端点。
                                     ⚠️ agent 的研究循环**不得**退回 per-symbol 的 GET /api/ohlcv/:symbol
                                     （D24 禁 per-symbol 远程调用）；单 symbol 失败在该条 error 字段里，整批仍 200
POST /api/screen                  - Screen stocks by criteria
GET  /api/stocks/count            - Stock count + status split + latest quote date
                                    (passthrough; 形状见 §1「`GET /stocks/count` 的响应形状」)
GET  /api/market/index            - Get market index data (core 本地供数，2026-11-10 起)
                                    形状与单位见 §1「`GET /market/index` 的响应形状」
     ?symbol=000001.SH&date=2026-01-01
     读 `market.index_daily`（裁决 ⑰ 把该表判给 core）：2026-11-10 起由网关**本地**
     供数，不再反代 data-service。旧反代在数据面退役后指向 data 的 `/market/index`，
     而 data 的兼容面没有这条 ⇒ 404 → 502，界面恒走「读数失败」空态。
     symbol 不传 = 服务集三个；服务集外（含个股代码）一律 400、不透传；
     date 只认 YYYY-MM-DD，语义是「该日或之前最近一根 bar」，**不是 PIT 快照**。
     响应仍是 `{"indices":[...]}`：pct 百分数刻度，turnover/prev_close 缺失给 null
     （不补零），库里没有行的 code 不产条目；未接库时路由仍注册、请求 503。
GET  /api/datasets/:hash         - 数据集快照只读面（反代 data `GET /datasets/{hash}`）
                                     `fallback` / `fallback_from` 原样透传；另补始终存在的
                                     `fallback_state`（三态：none / previous / source_uncovered）。
                                     「回退来源未覆盖」（fallback=true 但无 fallback_from）是独立状态，
                                     不得按空串/默认值渲染成「没有回退」；
                                     上游 200 缺显式 `fallback` ⇒ 502
                                     `dataset_snapshot_contract_invalid`（不用零值冒充 false）；
                                     data 的 404 snapshot_not_found / 500 snapshot_frozen 原状态码透传。
ANY  /api/sync/*path              - Streaming reverse proxy to data-service
                                    `/api/sync/*` (job CRUD, workers, schedules).
                                    SSE at /api/sync/jobs/:id/progress is
                                    deliberately unbuffered.
```

**Removed — do not re-document these as live:**

- `GET /api/factors/:factor_name` — **已退役（2026-11-11，C8 / ADR-037 §5 / ADR-041）**。
  路径仍注册（保持与 `openapi.yaml` 一一对应），但一律返回 `410 Gone` +
  机器码 `factor_http_surface_retired`，**不再反代** data 的 `/factors/:name`
  （该上游路由已随数据面退役）。调用方按 code 分支，别把它当「因子不存在」。
- `GET /ohlcv/:symbol`, `POST /screen`, `GET /stocks/count`, `GET /market/index`
  — the 4 no-prefix mirrors, removed by **AUD-33 (2026-09-22)**. They existed
  only to serve the legacy HTML pages in `cmd/analysis/static/`, retired in the
  same change. `cmd/analysis/deps_test.go` asserts they stay unregistered.
- `POST /sync/calendar`, `POST /api/sync/calendar`, `GET /api/v1/trading/calendar`
  — removed as dead code in **ODR-062 (S-C)**. Note the `/api/sync/*path`
  wildcard does **not** resurrect `/api/sync/calendar`: data-service serves
  calendar sync only at the bare `/sync/calendar` (`cmd/data/main.go:112`),
  which is outside that prefix.

#### 契约护栏（REV-13）：yaml ↔ 路由双向对拍

`docs/openapi.yaml`（`go:embed` 成 `docs.OpenAPISpec`）是 analysis-service 的
**唯一契约源**。但在此之前没有任何机制把这份 yaml 和真实注册的路由放在一起
看，双向漂移都没人管：代码里在跑的端点从未登记（`GET /api/health`、
`GET /api/factors/:factor_name`（该路由已于 2026-11-11 退役为 410，见上文 Removed）、
对账 4 条、`/api/explore` · `/api/tools` 反代族），yaml 里写着的端点早已不在（退役的 `/api/v1/trading/calendar`，
以及只在 `:8081` 注册的 `POST /api/ingest/*` 被错记在 `:8085` 的 servers 下）。

**执法者**：`cmd/analysis/routes_contract_rev13_test.go`，四条断言：

| 断言 | 判据 |
|---|---|
| `TestRouteContract_CodeToSpec` | 每条已注册路由都必须在 yaml 有 `path+method`（或命中豁免） |
| `TestRouteContract_SpecToCode` | 每个 yaml `path+method` 都必须在代码里真的注册（或被反代族通配覆盖） |
| `TestRouteContract_ExemptionTables` | 豁免表条数/理由固定：legacy 别名 16、元端点 2、反代族 5 |
| `TestRouteContract_WildcardCoverage` | 族内子路径算覆盖；`/api/syncx` 这类同前缀兄弟**不算**；方法必须相同 |

**豁免三类（每条一行理由，条数有断言）**：

1. **legacy 别名 16 条**——根路径上的历史兼容层（AUD-02 / AUD-33 冻结的一版），
   逐条列出而非前缀匹配（前缀规则会把将来的新漂移一起吞掉）。
2. **元端点 2 条**——`/api/docs`（Swagger UI 页面）与 `/api/openapi.yaml`
   （spec 自身）：文档的载体，不是被文档化的 API。
3. **反代族 5 族**——`/api/{copilot,pipeline,explore,tools,sync}`：`gin.Any`
   一次注册 9 个方法、上游子路径不可枚举，yaml 用族条目
   （`/api/explore`、`/api/tools`、`/api/sync/{path}` 等）表达族语义。

**宿主声明**：`x-served-by: data-service` 只允许 `POST /api/ingest/raw` 与
`POST /api/ingest/equitydeep` 两条（它们只在 `:8081` 注册，本文件 servers 是
`:8085`）。断言里写死了「只应有 2 条且只能是这两条」——否则 `x-served-by`
会变成绕过双向对拍的万能后门。

**装配一致性**：护栏调用 `registerRoutes` + `registerAuxRoutes`（后者是
REV-13 从 `main()` 抽出的 alerts / reconciliation 第二批接线），与生产走同一
入口；给 `PluginLoader` 一个空 loader（为 nil 时整族不注册，会给护栏一份假
快照）。新增第三批路由时只要接进 `registerAuxRoutes`，护栏自动覆盖。

**破坏验证（三腿，均红→还原→绿）**：① 删 yaml 里 `/api/strategies/{id}` →
`GET` 当场红（该路径的 `PUT`/`DELETE` 已于 `SVC-CORE-STRAT-RETIRE` 删除）；
② 代码注册 `/api/rev13-sabotage` → 红；③ yaml
加一条 `/api/rev13-ghost` → `SpecToCode` 红。

#### Agent 粗粒度动作（QT-50 ②③）

agent ↔ core 的 wire 面**只有八类粗粒度动作**（D24 白名单，不是示例；
第 7 类于 2026-10-24 由用户裁-04 确认、第 8 类于 2026-10-25 由用户裁-12 确认，
两类各落两条端点 ⇒ 动作条目 10 条；2026-11-08 `SVC-CORE-DATA-RETIRE` 撤掉
第 7 类两条与 `query_factor_evaluation` 后，**现役 7 条**，`agent_actions.go`
的 `coarseActionCount = 7` 与下表一一对应）。
声明处：`cmd/analysis/agent_actions.go`；每条的 openapi operation 带
`x-agent-coarse-action: <name>`，与 `docs/openapi.yaml` 双向对拍
（`cmd/analysis/agent_coarse_actions_test.go`）。

| 动作 | endpoint | 最低角色 | 为什么是粗粒度 |
|---|---|---|---|
| `submit_backtest` | `POST /api/backtest` | trader | 一次请求一个 RunSpec，universe 在 core 内展开 |
| `submit_batch_backtest` | `POST /api/batch` | trader | 一次请求一批参数组合 |
| ~~`query_factor_evaluation`~~ | ~~`GET /api/factor/returns/{factor}`~~ | — | **已撤销（`SVC-CORE-DATA-RETIRE`，2026-11-08）**：端点从未实现；因子求值不新造端点（ADR-041），agent 侧三个因子工具显式返回「该能力当前未提供」 |
| `query_market_data` | `POST /api/v1/ohlcv/bulk` | 已认证（readonly-post） | 多 symbol × 区间一次取回 |
| `fetch_strategy_definitions` | `GET /api/strategies` | 已认证（GET） | 运行时注册表清单/详情（定义真相源在 `tellurion-strategy`）；执行与逐 bar 信号留在 core |
| `register_factor` | `POST /api/factor/registrations` | admin | 一版定义一次登记（治理账本，非行情写） |
| ~~`query_trading_calendar`~~ | ~~`GET /api/v1/trading-calendar`~~ | — | **已退役（`SVC-CORE-DATA-RETIRE`，2026-11-08）**：core 不再持有 `trading_calendar`；读面改由 data 仓 `GET /api/v1/trading/calendar` 提供（路径与响应形状不同，见 §Reference Data） |
| ~~`query_listing_windows`~~ | ~~`POST /api/v1/listing-windows`~~ | — | **已退役（同上）**：data 仓今天没有等价的清单/退市窗口端点，见 §Reference Data 的移交说明 |
| `submit_walkforward` | `POST /api/walkforward` | trader | 整段 walk-forward 一次提交，窗口切分与逐窗派生在 core 内 |
| `query_market_regime` | `POST /api/risk/detect_regime` | 已认证（readonly-post） | 整段区间一次识别（纯函数、不落库），不按交易日逐次调用 |

**硬否决**：任何 per-bar / per-symbol / per-order 远程调用；策略执行、风控裁决、
撮合永远在 core 进程内。护栏（`TestAgentCoarseActions_AreCoarseGrain`）拒绝通配
路由，并拒绝路径里出现 `{bar}` / `{symbol}` / `{order_id}` 这类 per-item 参数。
**第 7 类**（交易日历 / 上市窗口查询）**已于 2026-11-08 退役**（`SVC-CORE-DATA-RETIRE`，
D24 条目数 10 → 7）。当年它解锁了 agent 侧删除最后一处 `tellurion/pkg/storage`
生产 import（QT-17 ③，已完成且不随端点退役回退）；两条端点本身不再存在于本进程，
读面归属见下节。
**第 8 类**（作业提交与裁决查询，2026-10-25 裁-12）已落地：`POST /api/walkforward`
把「窗口切分 + 逐窗派生」收在一次请求内（agent 不自己切窗、不逐窗发请求）；
`POST /api/risk/detect_regime` 对整段区间做 regime 识别，故 agent 侧 S3-c 只需 HTTP
客户端、不必 import `pkg/risk` / `pkg/backtest`。注意口径：按**类**是第 8 类，
按**条目**是第 9~10 条。表达式元数据两端点（QT-69）**不**登记为粗粒度动作——
它们是目录/校验，不是作业。

鉴权：JWT + `route_policy.go` 的端点 × 最低角色表（`authz.Middleware` 全局一次，
查不到即 403 fail-closed）；本地 insecure 模式仍由 `DecideAuthStartup` 限定为
loopback / loopback-published，非环回一律拒绝启动。错误码与限流语义随每条
endpoint 写进 `docs/openapi.yaml`（`400/401/403/429/502/503`）。

#### 服务间凭证：签发、分发与轮换（QT-77，裁-17）

服务与服务之间**不共享用户 token**：每个消费者签一个 `sub=service:<repo>`、
`role=service` 的长期 access token，由部署面按 env 注入（不落库、不进镜像、
不进 yaml 真值）。校验侧只认 `role=service`；kit 的 middleware / httpadapter
对这类 token 豁免「数字 subject」校验（`KT-11`，kit `v0.1.4`）。

**签发（唯一入口）**：

```bash
JWT_SECRET=... go run ./tools/issue_service_token.go \
  -sub service:analysis -ttl 720h -capabilities run:execute,run:read
```

该工具消费 kit `auth.TokenService.IssueServiceTokenWithCapabilities`，不自造 JWT；secret 只从
env 读（`-secret-env` 可改名），stdout 只输出 token，`-sub` 不是
`service:<repo>` 直接拒绝。

**`-capabilities` 自 kit `v0.6.0` 起必填**（`I-V02.P1`）：不带声明的令牌在
服务间校验路径（`ParseServiceToken`）上 401，在 core 分析面的能力闸上 403
`insufficient_capability`。能力取自 kit 的闭集（`auth.KnownCapabilities()`：
`data:read` / `data:write` / `run:read` / `run:execute` / `audit:write`），按消费者
真正用到的端点给，不给满白名单。重签步骤与「哪些调用会恢复」见
`deploy/README.md` §服务令牌重签。

签出来的 claim 形状由本仓
`pkg/auth/service_token_claims_test.go` 钉住（`sub` / `role=service` /
`kind=access` / `iss=tellurion` / `capabilities` 原样解析）。

**最低权限清单**（只签这个消费者真正需要的端点；`service` 角色**不得**出现在
`Trader` / `Admin` 列表）：

| 消费者 | `sub` | 目标端点 | 注入变量 |
|---|---|---|---|
| analysis | `service:analysis` | risk `POST /api/risk/resolve` | `RISK_SERVICE_RESOLVE_TOKEN` |
| analysis | `service:analysis` | risk `POST /api/risk/events` | `RISK_SERVICE_EVENTS_TOKEN` |
| analytics | `service:analytics` | core `POST /api/backtest` | `ANALYTICS_CORE_TOKEN` |
| analytics | `service:analytics` | data `GET /datasets/*` | `DATA_SERVICE_TOKEN` |
| analytics | `service:analytics` | core `GET /api/runs/{id}/{portfolio-snapshot,factor-exposures}` | `ANALYTICS_ARTIFACT_TOKEN`（缺省复用 core token） |
| worker（core） | `service:worker` | orchestration 任务面（`/api/runs/workers/*`、`/api/runs/jobs/*/lease、result、cancel-ack`） | `ORCHESTRATION_SERVICE_TOKEN`（2026-11-09 全量 R5 启用） |
| analysis / worker（core） | `service:analysis` / `service:worker` | orchestration 作业面（`/api/runs/jobs*`、`/api/runs/parents*`、`GET /api/runs/{id}/provenance`） | `ORCHESTRATION_SERVICE_TOKEN`（同上；`service` 角色即可） |
| analytics | `service:analytics` | orchestration `POST /api/runs/parents` / `GET /api/runs/parents/{id}` | `ANALYTICS_ORCHESTRATION_TOKEN`（缺省读 `ORCHESTRATION_SERVICE_TOKEN`） |
| core | `service:core` | broker 订单面 | `BROKER_SERVICE_TOKEN`（G1 是常量时间比对的共享串，**不是** JWT；换成 JWT 归 `SVC-BROKER-G1`） |

校验侧（被打的一方）只需要共享 `JWT_SECRET`，不需要任何 `*_TOKEN`：
risk / data / core 的 analysis 都按 `AUTH_JWT_SECRET`（或 `JWT_SECRET`）验签 +
`route_policy` 角色表。**只有发送方**持有 token。

**有效期与轮换**：服务 token 30 天（`-ttl 720h`），`JWT_SECRET` 90 天；
轮换 = 用同一 secret 重签 → 更新对应 secret → 滚动重启消费者。签发与轮换
**由部署方显式执行**，仓库里只有空占位（`${VAR:-}`），没有可用的默认真值。

**吊销语义（如实）**：kit 没有 revocation list，也没有 introspection 端点。
单个 token 失效的唯一手段是等它过期；要立即失效只能轮换 `JWT_SECRET` ——
那会同时作废所有用户 access token。这是单人自托管的取舍，不引 OIDC / mTLS。

**未启用的两跳**：orchestration / broker 的鉴权归各自 `SVC-*-G1`；在那之前
它们的 deploy 清单只留来源注记，不签 token、不加校验（否则部署即 401）。

**未落的跨仓腿（如实）**：agent 侧 HTTP 客户端在 G10（本仓只提供 wire 面）；
`contracts/dto` 由 `oapi-codegen` 生成的前提是 contracts 新增 `dto` 包
（v0.3.0 无此包，报 **G0D-C5**），本批没有手写/伪造生成物。

#### Data Synchronization (Phase 3 — gateway to data-service)

`/api/sync/*` on **this** service is a **streaming reverse proxy** to
data-service's `/api/sync/*` (`registerProxyRoutes`, ODR-062 S-B). The SPA talks
to these and never to `:8081` directly.

```
GET  /api/sync/jobs               - List sync jobs (supports ?status=&type= filters)
GET  /api/sync/jobs/:id           - Get sync job details
POST /api/sync/jobs               - Create and enqueue a sync job (typed door)
     {"type": "<JobType>", "params": {...}}
POST /api/sync/jobs/:id/cancel    - Cancel a running sync job
POST /api/sync/jobs/:id/retry     - Retry a failed sync job
GET  /api/sync/jobs/:id/progress  - SSE stream of job progress
GET  /api/sync/workers            - Worker stats
GET  /api/sync/scheduler/stats    - Scheduler stats (response contract below)
POST /api/sync/schedules          - Create a schedule
```

> **`GET /api/sync/scheduler/stats` 响应契约**（SYNC-04，2026-10-16）：
> `{"active_schedules":N,"total_entries":N,"next_runs":[…],"is_running":bool,"start_error":"…"}`。
> `is_running` 恒在，是**活性**读数（`Stop()` 后置回 false）；`start_error` 仅在
> `Scheduler.Start()` 失败时出现（`omitempty`）。两个旧计数同报 0 的成因由此可区分：
> `is_running=false` 且 `start_error` 非空 = 调度器启动失败，排程**不会**触发；
> `is_running=false` 且 `start_error` 缺席 = 从未启动或已停止（正常服务中不该出现，
> 启动接线由 `cmd/data/wiring_guard_test.go` 钉住）；`is_running=true` 且计数为 0 =
> 正常启动、确实没有 active 排程。三个旧字段未改名、未改语义（纯增量；消费方见 ui 仓 A-08）。

> **类型清单以代码为准**：`pkg/sync/types/types.go` 的 `JobType` 常量
> （`stocks` / `ohlcv` / `ohlcv_all` / `fundamental` / `fundamentals` /
> `dividends` / `splits` / `calendar` / `factor` / `factors` /
> `factor_attribution` / `factor_ic` / `index_constituents` / `capital_flow` /
> `top_list`，2026-10-25 实测 15 个）。`POST /api/sync/jobs` 是**类型化创建门**
> —— params 在门口校验，打错类型当场 400，而不是排一个注定失败的后台任务。
>
> `capital_flow`（DATA-10，2026-10-16）是第一条走**多源 Registry 链**而不是
> `TushareClient` 直连线的作业类型：params = `{symbols（必填非空）, period,
> start_date, end_date, batch_size}`，门口拒空 symbols、拒非法日期、拒
> `period ≠ daily`（adapter 恒发 `klt=1`，接受 "5d" 等于把日线数据贴上 5 日
> 标签写进 `(symbol, trade_date, period)` 主键）。**没有 cron**：本类型未注册进
> `Scheduler.jobTypes`，`sync_schedules` 想按排程跑它会在校验处失败 ——
> 调度策略按工单 ⑥ 另议。逐 symbol 顺序 HTTP 的源，取数、进度上报与取消的粒度是
> `batch_size`（默认 25 个 symbol 一个 chunk）。
> ⚠️ **「一个 chunk 一个写事务」这句话在 2026-10-25（H4 ①）之后不再成立**：
> 落库出了进程，chunk 内部还要按对端单次上界（10000 点）分片，**片与片之间不共享
> 事务**。所以 `persisted` 的口径是「对端回执已就位的点数」（新插入 + 同内容
> no-op），而一个失败 chunk 可能是「前两片已落、第三片被 409 拒」。
>
> `top_list`（DBT-10，2026-10-19）是同族的第二条多源链作业（链上只有
> `eastmoney_toplist` 一员）：params = `{start_date、end_date 两端必填, page_size,
> max_pages}`，**不接受 `symbols`**（整市场按交易日起榜单，门上点名拒掉 ——
> 「写了却不生效」的旋钮比不给更糟），窗口判据**复用执行器那一个**
> （`topListWindow`，不在门上写第二套），翻页到空页为止、预算用尽仍未取尽 ⇒
> 响亮报错（CR-41 的静默截断）。它在 cron 名单里，但 `sync_schedules` 没有它的
> 排程行 ⇒ 事实上不日更（DBT-17 的口径订正）。
>
> ⚠️ **SSE 路径是 `GET /api/sync/jobs/:id/progress`**（按 job 订阅），
> **不是**旧文档里的 `/api/sync/stream`。反代必须 `proxy_buffering off`，
> 否则进度事件会被攒到最后一次性下发（前端表现：进度条一动不动，跑完才跳到 100%）。
>
> ⚠️ **（REV-10）SSE 连接的写截止必须由入口显式清掉**：服务级
> `WriteTimeout`（data 30s / analysis 网关 60s）是读完请求头后给连接设的
> **绝对**写截止，不是空闲超时——长作业的进度流不清就必然到点被掐断
> （前端只能反复重连）。两侧都在进入 SSE 路径时用
> `http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})` 清**本连接**，
> 全局 `WriteTimeout` 保留（防慢客户端占连接），其余路由行为不变。网关侧
> 按 `Accept: text/event-stream` 或 `/progress` 路径判定是否清。执法测试：
> `cmd/data/sse_deadline_test.go` + `cmd/analysis/proxy_sse_deadline_test.go`
> （真 `http.Server` + 缩短的 `WriteTimeout` 复现断流；破坏验证两腿）。

#### Batch Backtest (Phase 3)
```
POST /api/batch                   - Run batch of backtests (multi-strategy × multi-period)
     {"tasks": [{"strategy": "...", "stock_pool": [...], "start_date": "...",
                 "end_date": "...", "capital": 1000000}],
      "config": {"concurrency": 4, "run_walk_forward": false,
                 "wf_train_days": 252, "wf_test_days": 63, "wf_step_days": 63}}
     限制（REV-11）：tasks ≤ 100、concurrency ≤ 16（超出 400）；整批 ctx 预算 30min
     （同步单回测是 10min；批量按任务数放宽并在 handler 成文）。
     配置随请求进出——BatchEngine 不持有可变配置，并发请求之间不共享、不串味。
GET  /api/batch/:batch_id         - Get aggregated batch report
GET  /api/batch/:batch_id/export/:format - Export batch report (json/csv)
```

#### Walk-Forward Analysis (Phase 3)
```
POST /api/walkforward             - Run rolling-origin segmented backtest (no param optimization; REV-20)
     {"strategy": "momentum", "stock_pool": ["600000.SH"],
      "start_date": "2024-01-01", "end_date": "2024-12-31",
      "strategy_params": {"lookback_days": 40},      // QT-68：run 级覆写（可选）
      "walk_forward_params": {"train_days": 250, "test_days": 60, "step_days": 60}}
     strategy_params 与同步 /api/backtest 共用 QT-20 的两层校验：
       ① 形状（嵌套对象/数组拒绝，contracts.ValidateRunSpec）；
       ② 语义（未知键 / 类型 / 范围按策略清单判定，点名出错的键）。
     两层都在启动任何窗口之前完成 ⇒ 非法参数 400；每个窗口的 train / test
     两段都原样带上同一份 map，生效值由引擎在 RunBacktest 入口解析
     （清单默认 ⊕ 覆写）。窗口内单个回测失败仍是跳过语义（Warn + 略过），
     与「参数非法」的 400 不是同一条路径。
# SVC-CORE-RUN-RETIRE（2026-11-09）：报告不落库（walk_forward_reports 表已退役），
# POST 直接返回；原两个 GET 读端点随表一起删除。
```

#### Expression Validation / Catalog (QT-69 — S3 交接件)

agent 的 `validate_factor` 与研究提示词不再 import core 的 `pkg/expression`，
改走两条只读端点（求值仍只在引擎进程内，**不做逐 bar 远程调用**）。校验端点
与 core 内的 `Parse(...)` + `(*Expression).Validate()` 是**同一条实现**，不复制
闸门；目录从注册表派生（`AvailableOperators()` + `OperatorDef` 的声明七项）。

```
POST /api/expression/validate     - 静态校验（Parse + 算子/字段闸门）  [readonly-post]
     {"expression": "ts_rank(close, 20)"}
     ⇒ {"valid": true, "inputs": ["close"], "ast": "..."}
     invalid 是 200 的正常判定（不是 HTTP 4xx）：
     ⇒ {"valid": false, "error": "…未知算子/字段/参数个数…", "stage": "parse"|"gate",
        "inputs": [], "ast": ""}
     `400` 只用于请求体非法 / expression 为空。
GET  /api/expression/catalog      - 算子 + 字段目录（含可用性）  [已认证]
     ?fields=close,pe,nope         // 省略 = 全部已登记字段
     ⇒ {"availability": "probed"|"unknown",
        "operators": [{name, category, arity, scalar_params,
                       spec: {signature, lookback, causal, state, warmup, init, nan_policy}}],
        "fields": [{name, source, depends_on,
                    status: "available"|"unavailable"|"unknown", reason}],
        "thresholds": {lookback_unit, warmup_unit, zero_lookback_means, zero_warmup_means}}
```

「字段不可用 ≠ 返回空」（OBS-08 切片 2）：`?fields=` 点名的名字**逐个**返回
一条记录；未登记的名字是 `status=unavailable, reason=field_not_registered`
（不是从数组里消失），已登记但源表为空是 `unavailable + source_table_empty`，
未装探测是 `unknown + availability_probe_not_mounted`（**不冒充 available**）。
探测本身失败（库连不上 / 查询报错）⇒ `503` fail-closed，不降级成「没有数据」。

#### Data Source Management (Phase 3 — ODR-011 multi-source)
```
GET  /api/datasource/status       - Current data adapter status (primary, stopped, mode)
GET  /api/datasource/health       - Health check of all registered adapters
```
> 运行时切换门 `POST /api/datasource/switch` 已于 [ODR-059](archive/odr/odr-059-p5-1-retire-datasource-switch.md) 退役（任意 URL 冲突 [ADR-023](adr/adr-023-ai-experimenter-lab.md) 的单一数据面原则，承 ADR-022 §1；读源由启动期 `data_service.url` 固定）。

#### Factor Analysis
```
POST /api/factor/registrations    - 登记一版因子定义（QT-50 第 6 类粗粒度动作）   [admin]
     {"definition": { ... }, "registrar": "仅鉴权关闭时采纳"}
                                     version_hash 由服务端从 definition 派生；登记人取自 JWT；
                                     四样（公式/哈希/登记人/生效日）缺一 400；同 (name, hash) 幂等
```

> **历史契约，当前未实现（2026-11-11 订正，C9 / ADR-041）**：下列五条曾在本文与旧版
> openapi 里写成现役，但 `cmd/analysis/main.go` 从未注册、`routes_contract` 对拍也不认。
> **不要按它们接线**；`POST /api/factor/registrations` 是本节唯一现役端点。
>
> - `GET /api/factor/returns/:factor`（历史：Get factor returns time series）
> - `GET /api/factor/ic/:factor`（历史：Get factor IC time series）
> - `POST /api/factor/compute-returns`（历史：Compute factor returns for given universe）
> - `POST /api/factor/compute-ic`（历史：Compute IC for factor × returns cross-section）
> - `GET /api/factor/list`（历史：List all available factors）
>
> 裁决：**不新造端点**（ADR-041）。派生表 `factor_returns` / `ic_analysis` 归 core
> 所有（ADR-038），但读面/求值面在真实需求出现前不提供；agent 侧三个因子工具
> 显式返回「该能力当前未提供」，而不是让测试变绿去补空壳端点。

#### Reference Data (QT-67 — D24 第 7 类) — 已退役（2026-11-08）

> **今天不成立**：`GET /api/v1/trading-calendar` 与 `POST /api/v1/listing-windows`
> 随 `SVC-CORE-DATA-RETIRE`（2026-11-08）一并删除——core 不再持有 `trading_calendar` /
> `stocks`。`cmd/analysis/main.go` 已明确不注册这两条，`cmd/analysis/agent_actions.go`
> 的粗粒度动作表同步移除（条目数 10 → 7，`coarseActionCount` 常量为证）。
> 本节保留的是**历史契约**，不是当前端点。
>
> **当前真身（2026-11-11 核对）**：
> - 交易日历：data 仓 `GET /api/v1/trading/calendar?start=YYYY-MM-DD&end=YYYY-MM-DD`
>   （G3 只读兼容，2026-11-10），响应 `{trading_days:["YYYY-MM-DD"]}`。**路径、方法、
>   响应形状都与 QT-67 不同**，不能按旧客户端直接替换。
> - 上市 / 摘牌窗口：**今天没有任何服务提供**。data 仓 G3 只读面与股票相关的是
>   `GET /stocks[?exchange=]`（全量/按交易所）与 `GET /api/v1/stocks/{symbol}`（单票），
>   没有 list/delist 窗口。
>
> **本仓保留的形状**：`docs/openapi.yaml` 的 `TradingCalendarEntry` /
> `TradingCalendarResponse` / `ListingWindowsRequest` / `ListingWindow` /
> `ListingWindowsResponse` 五个 schema 今天**没有 path 引用**；保留它们只为给 agent
> `pkg/ai/client` 的 DTO 对拍提供字段出处，不代表端点存活。原先注释里提到的
> `cmd/analysis/handlers_reference_data_test.go` 已随 handler 一起删除。
>
> **跨仓移交（未完成）**：agent 的 `pkg/ai/client/reference_data_client.go` 仍调用上面
> 两条已删路径，`pkg/ai/client/openapi_contract_test.go` 因此在「同工作区存在 core
> checkout」时变红。这是**真实的客户端漂移**，不是 core openapi 漏登记——core 侧不恢复
> 幽灵路由（`cmd/analysis/routes_contract_rev13_test.go` 会拒绝「yaml 有、代码无」）。
> 修法归 agent：calendar 改指 data 的 `/api/v1/trading/calendar`；listing-windows 要么
> 在 data 新建读面、要么删掉该客户端腿。

#### Strategy Management
```
GET    /api/strategies            - List registered strategies (built-ins + plugins, sorted by name)
GET    /api/strategies/:id        - Get a registered strategy descriptor
```
**归属（SVC-CORE-STRAT-RETIRE，2026-11-09）**：策略**定义**的真相源是
`tellurion-strategy` 的 `strategy.strategy_definitions` + 版本链；core 的
`public.strategies` 表、`pkg/storage/strategies.go` 与 `pkg/strategy/db.go`
的 DB 腿已删除。本组端点只读**运行时注册表**（ADR-036 §6「运行时
`pkg/strategy` 保留」）。`POST` / `PUT` / `DELETE` 已退役：定义的创建、版本
提升与下线走 strategy 服务，core 不再有可写落点。
**内置策略配置行判定**：core 不再为任何内置策略保留配置行（原
`SeedStrategies` 播种的 momentum / value / quality 与 registry 内置集重复）。
运行时参数 = registry 默认值 + QT-20 的 run 级参数投递。

#### Plugin Management (Phase 3 — Hot-Reload)
```
GET    /api/plugins                - List all loaded plugins
GET    /api/plugins/active         - List active plugins only
GET    /api/plugins/:name          - Get plugin details by name
POST   /api/plugins/load           - Load plugin from file path      [admin]
       {"path": "/path/to/strategy.so"}
POST   /api/plugins/:name/unload   - Unload plugin by name           [admin]
POST   /api/plugins/:name/reload   - Reload plugin by name           [admin]
POST   /api/plugins/reload         - Reload plugin from file path    [admin]
       {"path": "/path/to/strategy.so"}
POST   /api/plugins/load-all       - Load all .so files from watch directory  [admin]
POST   /api/plugins/watch-dir      - Set plugin watch directory      [admin]
       {"dir": "./plugins"}
GET    /api/plugins/watch-dir      - Get current watch directory
```

**REV-08（安全）**：`[admin]` 端点要求 `admin` 角色（viewer/trader → 403）；
`/load` 与 `/reload` 的路径必须落在配置的 `plugins.directory` 之内（`../`
逃逸或目录外绝对路径 → 400 并点名目录；未配置目录 ⇒ fail-closed）。
`watch-dir` 与 load 同级把关——它是路径校验的锚点，能改写它等于绕过前缀
约束。读端点（GET）保持「任意已认证角色」。执法测试：
`cmd/analysis/handlers_plugin_rev08_test.go` + `pkg/strategy/loader_rev08_test.go`。

**Plugin System Architecture**:
- Plugins are compiled as Go shared libraries (`.so` files) using `-buildmode=plugin`
- Each plugin must export a `Strategy` symbol implementing `strategy.Strategy` interface
- The `PluginLoader` manages plugin lifecycle: Load → Active → Unload → Reload
- Directory watching auto-detects new/modified plugins and loads/reloads them
- Go plugin limitation: true unload requires process restart; we mark as unloaded in registry

**Build Plugin**:
```bash
cd pkg/strategy/plugins
go build -buildmode=plugin -o my_strategy.so ./my_strategy.go
```

#### AI Copilot (Legacy — Phase 3)
```
POST /api/copilot/generate        - Start AI strategy generation task
GET  /api/copilot/generate/:job_id - Poll generation task result
GET  /api/copilot/stats           - Get Copilot usage statistics
POST /api/copilot/save            - Save generated strategy code to file
```

#### AI Pipeline (Phase 4 — Intent-to-Strategy)
```
POST /api/pipeline/run            - Run full AI strategy generation pipeline
     {"description": "20日动量策略，在沪深300中选出最强10只股票"}
     Response: {
       "id": "uuid",
       "status": "complete|failed",
       "intent": { "strategy_type": "momentum", "parameters": [...] },
       "yaml_config": "...",
       "generated_code": "...",
       "build_error": "...",
       "duration_ms": 12345,
       "logs": ["..."]
     }
GET  /api/pipeline/jobs           - List all pipeline jobs
GET  /api/pipeline/jobs/:id       - Get specific pipeline job result
```

**Pipeline Stages**:
1. **Intent Parsing**: Extract structured parameters from natural language (Chinese/English)
2. **YAML Generation**: Generate strategy configuration from parsed intent
3. **Code Generation**: Use LLM to generate Go strategy code — **an artifact, not the execution target**
4. **Compilation Validation**: Verify the generated code compiles — the result is recorded, and **failure does not block the run**
5. **Backtest Execution**: Backtest the **YAML → `ExpressionStrategy`** signal, not the generated code

> ⚠️ 第 3~5 步的语义由 [ADR-024](adr/adr-024-expression-as-execution-target.md) 定：
> 回测跑的是**表达式引擎算出来的信号**，不是 LLM 写的 Go 代码；代码继续生成、
> 继续真编译校验，但**不原生加载**（禁 `plugin.Open`）——它是 wasm 台阶的源语言，
> `carrier=wasm` 时由 TinyGo 编译后进沙箱执行；失败也不让整个 pipeline 变 `failed`。
> 详见 §策略执行载体。`value` / `quality` 类意图给不出默认表达式 →
> **明确失败**，不套一个无关的价格表达式。

### 7. Forward Paper Day Runner（`cmd/paperday`，默认 port 8086；compose full 用 8092）✅ *Implemented — V3 M2 T8（2026-12-08）*

V3 M2 C-5（`tellurion-docs:docs/design/v3-0-m2-implementation-design.md`
§2）的**最小日循环 runner**：单账户 / 单策略 / **无成交** / 日频 / 按日幂等。
**不接真钱、不接 XTP**；`PaperSession`（历史回放）与 `LiveEngine`（无生产装配）
都**不用**，本节是独立的最小实现。

**对端 wire**（冻结于 [`tellurion-orchestration:docs/api-schema.md`](https://github.com/ruoxizhnya/tellurion-orchestration/blob/main/docs/api-schema.md) §13）：
orchestration T7 控制面经 `HTTPRunner` 调用，core 不持有 spec store（spec 原文由
控制面下发），编排侧 5xx ⇒ 503 `forward_paper_runner_unavailable`、4xx ⇒
502 `forward_paper_runner_rejected`：

```
POST /api/paper/run-day
     {"spec": {…contracts forwardpaper.Spec 原文…}, "trading_day": "YYYY-MM-DD"}
200  = contracts RunRecord 字段 + "metrics" 对象（停止条件的唯一输入）
```

**探针**：`GET /healthz`（进程活着）/ `GET /readyz`（库能连 + `quant.paper_equity` 随启动迁移建到位）。

**v1 执行语义（诚实、有界）**：

1. **组合来源**：`spec.baseline_ref` 必须是 `core://runs/{run_id}`，且该 run 在
   `run.backtest_results` 中 `result_status='completed'`（否则 409
   `baseline_run_not_completed` —— 环境缺数据 ≠ 策略失败，也不折成空仓继续跑）。
   组合 = 该 run 结果的**期末持仓**（buy-and-hold，v1 不调仓 ⇒ `filled=0`、
   `run_id=""`、`decision_id=""`）。期末持仓从结果载荷的 `trades` 逐 symbol
   净量（long filled − short filled）汇总，只保留净多头 —— 结果载荷里
   `PortfolioValues.Positions` 是聚合市值、分析产物只有权重，trades 净量是
   v1 能拿到的唯一 per-symbol 数量面（已知近似，登记为边界）。
2. **当日推进**：对持仓每个 symbol 取 `trading_day` 当日 bar（走
   `pkg/marketdata.Router` 既有读入口；**本单不新增第五张直读表**）。bar 缺失
   计入 `metrics.data_gap_days`（当日缺口按 1 计，per-run 累计由编排侧合并
   —— core 只报当日值）；**全部 bar 可得** ⇒ 收盘价 mark-to-market：
   `equity = Σ 净持仓量 × 当日收盘`。部分缺失 ⇒ 权益不动（全部或没有，
   缺一根就重估等于伪造精度）。真栈行情端到端（HTTP provider / data-service
   供数）= **T9**；本单的实测行情腿走测试夹具表。
3. **权益状态**：新表 `quant.paper_equity`（Migration 082，DDL 唯一真相 =
   `pkg/storage/postgres.go` 的迁移序列；state 信封
   `{positions, peak_equity, last_gap_days, initial_equity}` 住在 positions
   JSONB 列）。**按日幂等**：`last_day == trading_day` ⇒ 读回既有状态
   （同日重复推进不重复估值）；`trading_day` 早于 `last_day` ⇒ 409
   `paper_day_out_of_order`；库层 UPSERT 的 `last_day <=` 守卫再兜一道
   （并发写者不回写旧日）。
4. **metrics（当日值）**：`max_drawdown`（基于 `quant.paper_equity` 历史权益的
   累计回撤，峰值存 `peak_equity`；种子权益 = baseline 期末权益
   `initial_equity`）、`data_gap_days`（当日缺失 bar 数）。
   **`tracking_error` / `cost_drift` 不返回**（v1 缺测；编排侧如实不触发）。
5. **三态诚实**：当日行情全缺 ⇒ 照常 200，`metrics.data_gap_days =
   len(positions)`，`error_code=""`、`state="running"` 不变 —— 缺口由编排侧
   停止条件判；bar 表不可用（DB 错误）⇒ 503 `paper_store_unavailable`。
6. **spec 校验**：契约 `Spec.Validate` + `ComputeSpecHash` 复算；调用方传的
   `spec_hash` 与复算不符 ⇒ 400 `spec_hash_mismatch`（篡改指纹拿专属错误码，
   不淹没在 invalid_params 里）；`spec.account_id` / `paper_id` 必填沿用契约。
7. **模型路径（V3 M4 T4）**：`RunnerDeps.Model`（生产 = `*model.Host`）非 nil 时，
   在**本日推进之前**判一次模型路径（判据 = 当日 + 当前持仓票池，升序）：
   回退（模型不可用 / 推理失败 / 超差）⇒ 记 Warn 后**按确定性基线推进**（v1 本来就是
   buy-and-hold 基线）；回退策略要求拒绝 / 版本锚不可交付 ⇒ 503
   `paper_model_unavailable`，且**一行状态都不写**（门在 `markToMarket` /
   `SavePaperEquity` 之前）；无持仓 ⇒ 跳过推理（不伪造空推理）；同日幂等读回不触发推理。
   装配呈 `nil` = 未接线，行为与本节其余条款逐字节一致。详见「Backtesting」的
   《模型推理宿主与回退（V3 M4 T4）》。

**错误码**：400 `invalid_params` / 400 `spec_hash_mismatch` / 409
`baseline_run_not_completed` / 409 `baseline_result_unusable`（completed 但
载荷推不出期末持仓/权益）/ 409 `paper_day_out_of_order` / 503
`paper_store_unavailable` / 503 `paper_model_unavailable`（模型路径不可交付：
回退策略要求拒绝 / `last_known_good` 版本锚缺失 / 结论无法取指纹）。

**v1 边界（缺测就是缺测，不冒充）**：无成交、无调仓、无现金腿（权益只计持仓
市值；与 baseline 期末权益的差额只进种子与峰值口径）、不评 tracking_error /
cost_drift、期末持仓由 trades 净量近似（含停牌/分红期间的真实持仓漂移不可见）。
**调仓 / 成交 / 对照口径 = M3+；真栈行情 e2e = T9**。

**端口与 env**：默认 `:8086`（`-addr` / `PAPER_ADDR` 覆盖）。⚠️ 8086 也是
ai-service（ADR-036 G0，agent 仓）——本地并行起栈用 `-addr` 错开；正式接线由
T9/运维单经 `CORE_PAPER_URL` 指到本服务，端口冲突在部署单裁决（本单不动根目录
`docker-compose.yml`）。

| env / flag | 必配 | 说明 |
|---|---|---|
| `-dsn` / `DATABASE_URL` | **是** | PostgreSQL DSN；缺失即拒绝启动（fail-closed）。启动即执行迁移（Migration 082 建 `quant.paper_equity`） |
| `-addr` / `PAPERDAY_ADDR` | 否 | 监听地址，默认 `:8086` |
| `JWT_SECRET` / `AUTH_JWT_SECRET` | 三态 | 鉴权照 core 统一口径（`bootstrap.DecideAuthStartup`）：有 secret 全闸（orchestration 用 `PAPER_SERVICE_TOKEN` 的 service 角色 JWT 调入）；无 secret 且未显式声明时仅回环绑定可降级启动（受保护端点 503 `auth_unavailable`），非回环绑定拒绝启动；`AUTH_INSECURE=true` / `AUTH_INSECURE_EXPOSURE=loopback-published` 显式放开 |

**路由角色**：`POST /api/paper/run-day` 在 `auth.Middleware()` +
`RequireRole(service, admin, trader)` 之后 —— 与 analysis 的 service/JWT 姿态
同风格，但不挂在 analysis 进程（独立二进制）。

---

### 8. Paper Actual vs Expected（`cmd/paperday`，只读端点）✅ *Implemented — V3 M3b T8（2026-12-08）*

五维「实际 vs 预期」的 core 侧计算与只读取数（`tellurion-docs:docs/design/v3-0-m3-implementation-design.md`
§4.2 / §6 / §9.2 T8；裁决 D-4）。**计算在本仓，调度入账归 orchestration（T10），
报告归 analytics（T9）**；本端点不重算 TCA / 归因。

```
POST /api/paper/actual-vs-expected
     {"spec": {…contracts forwardpaper.Spec 原文…},
      "tolerance": {…contracts dualrun.Tolerance…},
      "period_start": "YYYY-MM-DD", "period_end": "YYYY-MM-DD"}
200  = contracts monitor.ActualVsExpected（恰好五维 + coverage + unresolved + snapshot_id / content_hash）
```

**只读语义**：不落任何表、不调 `SavePaperEquity`、不推进日循环、不跑 `run-day`。
实际侧只读 `quant.paper_equity`（一张 paper 的最新态），预期侧只读
`run.backtest_results`（`spec.baseline_ref` = `core://runs/{run_id}`）。

**五维映射（v1）**：

| 维度 | 指标名 | actual（paper 执行账） | expected（基线 run 结论载荷） |
|---|---|---|---|
| returns | `equity_ratio` | 当前权益 / `initial_equity`（种子权益） | 期末 / 期初总权益（`portfolio_values` 两端，< 2 行 ⇒ 缺） |
| exposure | `position_count` | 持仓票数 | `trades` 逐 symbol 净多头计数（与 run-day 同一条净量规则） |
| fills | `fill_count` | **0**（buy-and-hold v1 不调仓，成交确为 0 —— 事实，不是「缺测折 0」） | `trades` 条数 |
| risk | `max_drawdown` | `(peak_equity − equity) / peak_equity`（峰值 ≤ 0 ⇒ 缺） | `portfolio_values` 峰谷最大回撤（< 2 行 ⇒ 缺） |
| stability | `data_gap_days` | `last_gap_days` | 结果 `invalid_reasons` 无 `data_gap_skipped` ⇒ 0（登记事实）；带该 Code ⇒ 缺 |

两侧周期口径不同（实际 = paper 从种子权益到最新权益；预期 = 基线 run 自己的窗口）：
这是 forward paper 的固有形状，不是把窗口对齐的近似。容差判定复用
`pkg/backtest/dualrun.WithinTolerance`（与 M3a 逐日对比同一份实现；绝对 / 相对取宽）。
数值按 canonical 口径量化到 ≤6 位小数（`backtest.QuantizeCanonical`），量化后的值同时
进入指标对、`delta` 与容差判定。

**三态与 fail-closed**（契约 `monitor` 同口径）：

- 任一侧读不到（paper 尚未推进 / `last_day` 不在监控周期内 / 基线缺失 / 未完成 /
  明细已按保留期清理 / 该侧某个指标推不出来）⇒ **该维 `unavailable`** + 具体 `reason`，
  不带任何数值，相关 `维度名.指标名` 进顶层 `unresolved`；任一维 `unavailable` ⇒
  `coverage=unavailable`。**不得**用 0 / 上一日 / 基线值顶替。
- v1 **不产 `absent`**：`absent`（「该维确为 0 / 不该有」）需要上游显式声明，core
  目前没有这个判据；`fill_count=0` 这类事实走 `present` + 数值 0。
- 容差表没声明某个两侧都有值的指标 ⇒ 该维 `unavailable`（没有声明就没有「在容差内」，
  不得默认判一致）。
- 两侧坐标：`actual_ref = core://paper/<paper_id>/equity@<last_day>`、
  `expected_ref = core://runs/<run_id>/result@<as_of>`；指纹用 contracts `canonical`
  原语派生，域标签 `tellurion.monitor.paper_equity_state/v1`（实际侧状态信封）与
  `tellurion.monitor.baseline_result/v1` + `…baseline_result_payload/v1`（预期侧行身份
  + 载荷摘要）。快照自身的 `snapshot_id` / `content_hash` 由 contracts `monitor` 复算。

**错误码**：400 `invalid_params`（body / spec 形状 / 容差表 / 周期）/ 400
`spec_hash_mismatch`（spec 篡改，与 run-day 同一个入口闸门）/ 409
`baseline_result_unusable`（completed 但载荷解析不了）/ 503
`paper_store_unavailable`（`quant.paper_equity` 或 `run.backtest_results` 读失败 ——
「读不到」不得静默成「缺数据」）/ 500 `internal_error`（库里的坏行：非 canonical 数值）。

**v1 边界**：不产 `absent`；不做归因 / TCA（T9）；不写 `run_evidence`（T10 落账）；
`exposure` 的实际侧是持仓票数、预期侧是净多头票数（两者都不是行业 / 风格暴露）；
稳定性维在预期侧只能表达「结果有没有登记 `data_gap_skipped`」，没有逐日缺口条数。

**路由角色**：与 `/api/paper/run-day` 同一个 group（`auth.Middleware()` +
`RequireRole(service, admin, trader)`；三态鉴权口径见上表）。

---

### 9. Paper Revalidation Sources（`cmd/paperday`，只读端点）✅ *Implemented — V3 M3c T13（2026-12-08）*

再验证触发的**八类可观测源**（`tellurion-docs:docs/design/v3-0-m3-implementation-design.md`
§4.3 / §6 / §8.4；裁决 D-5）。**本端点只供数、不改状态**：评估与事件入账归 orchestration
（`ORCH-V3-M3C-REVALIDATION`），状态迁移归 strategy，报告归 analytics。阈值与 baseline
全部归 orchestration 配置 —— 本仓只做机械比较（字符串 / 版本不等、活动间隔超阈值）。

```
POST /api/paper/revalidation-sources
     {"definition_hash": "<64 位小写 hex>",
      "observed_at": "<RFC3339 UTC 秒级 Z>",        // 可缺省：缺省用服务端 now（UTC 秒级）
      "baseline": {                                  // 全部可缺省；某类缺 baseline 即该类 unavailable
        "dataset_snapshot_hash": "<string>",
        "label_version": "<string>",
        "execution_semantics_hash": "<string>",
        "cost_model_ref": "<string>",
        "engine_version": "<string>",
        "contracts_version": "<string>",
        "last_activity_at": "<RFC3339 UTC 秒级 Z>",
        "dormant_after_days": <整数，缺省 0 = 不判休眠>}}
200  = {"definition_hash": "<同入参>", "observed_at": "<实际使用的时刻>",
        "sources": [恰好 8 条，顺序固定]}
```

`sources` 的 `kind` 顺序（冻结）：`snapshot_changed` → `label_changed` →
`definition_changed` → `execution_semantics_changed` → `drift_detected` →
`cost_capacity_invalid` → `dependency_upgraded` → `dormant_restart`。每条 = `{kind, state,
source_ref, reason}`；`state` 三值闭集 `fired | not_fired | unavailable`。

**八类的实际落地（哪几类是本仓真观测、哪几类如实 `unavailable`）**：

| kind | 本仓观测源 | baseline 字段 | 判据 |
|---|---|---|---|
| `snapshot_changed` | `quant.run_provenance` 最新一行的 `dataset_snapshot_hash`（`marketdata://dataset_snapshot/<hash>`） | `dataset_snapshot_hash` | 字符串不等 ⇒ fired |
| `label_changed` | 编译进来的因子定义目录指纹：`pkg/domain.BuiltinFactorDefinitions` 的（名称 + `VersionHash()`）按名升序折成 sha256（`label://factor_definitions/<hash>`，域标签 `tellurion.revalidation.label_catalog/v1`） | `label_version` | 字符串不等 ⇒ fired |
| `definition_changed` | **无**（定义身份归 `tellurion-strategy`，core 不持有定义资产 registry） | — | **恒 `unavailable`** + reason |
| `execution_semantics_changed` | **无**（core 只算不留 run 的 `shadow_spec_hash`：口径锁经 `ShadowSpecSink` 交 orchestration；入参也不含 run 口径） | `execution_semantics_hash` | **恒 `unavailable`** + reason |
| `drift_detected` | **无**（`pkg/strategy/monitor` 的漂移检测器需要按定义的样本序列；v1 wire 也没有 drift 的 baseline 字段） | — | **恒 `unavailable`** + reason |
| `cost_capacity_invalid` | **无**（成本 / 容量口径随 `forwardpaper.Spec.cost_model_ref` 下发，core 无全局 registry） | `cost_model_ref` | **恒 `unavailable`** + reason |
| `dependency_upgraded` | 构建期引擎版本标签（`backtest.EngineVersionStamp()`，含来源）+ 构建信息里的 `tellurion-contracts` 版本（`engine://version/<v>?source=<src>&contracts=<ver>`） | `engine_version` + `contracts_version` | 任一不等 ⇒ fired；两个 baseline 分量缺一个 ⇒ unavailable |
| `dormant_restart` | `quant.paper_equity` 最新活动水位（`core://paper/<paper_id>/activity@<updated_at>`） | `last_activity_at` + `dormant_after_days` | `observed_at − last_activity_at > dormant_after_days` 天 ⇒ fired；`dormant_after_days` 未声明（0）⇒ unavailable |

**三态纪律（fail-closed）**：

- 观测源读不到（DB 错误 / 未接线 / 无行）或 baseline 缺该类字段 ⇒ `unavailable` +
  具体 `reason`，`source_ref` 留空。**`unavailable` 绝不当 `not_fired`**；`not_fired`
  只有一个来源 —— 真的比过且相同。
- 读失败不升级成 5xx：它在本端点语义里就是「不可判」。4xx 只用于**请求形状**不成立。
- 只读：不写任何表、不调 `SavePaperEquity` / 不推进日循环 / 不跑迁移；只做两条读
  （`quant.run_provenance` 最新行、`quant.paper_equity` 活动水位），其余观测来自本构建常量。
- `source_ref` 必须 `scheme://` 可寻址，且同一输入两次调用逐字相等（`observed_at` 可注入）。

**错误码**：400 `invalid_params` —— body 严格解码（`DisallowUnknownFields` + 尾部检查）、
未知 `kind`、`definition_hash` 非 64 位小写 hex、`observed_at` / `last_activity_at` 不是
RFC3339 UTC 秒级 `Z`、`dormant_after_days` 为负。**不默认放行**。

**v1 边界**：`definition_changed` / `execution_semantics_changed` / `drift_detected` /
`cost_capacity_invalid` 四类在本仓**没有可复核源**，如实 `unavailable`（伪造源比缺口更糟）；
orchestration 侧评估器对前两类用自己的源（定义资产 / 口径锁）覆盖。`dormant_restart` 的
「本仓活动水位」是**全局**的（core 没有 definition → paper 映射），`fired` 的判据是
baseline 记录的定义活动时刻距 `observed_at` 超阈值，活动水位只作可复核旁证。

**路由角色**：与 `/api/paper/run-day` 同一个 group（`auth.Middleware()` +
`RequireRole(service, admin, trader)`）。

---


### ~~AI Research Service (port 8086)~~ — 已删除（2026-09-18，TASKS P2-5）

**这一节描述的 `:8086` 服务已删除**（零调用方，且建在废弃的交互层上；见
[ARCHITECTURE.md](ARCHITECTURE.md) 的服务表）。本文件此前仍把它标为
"✅ *Implemented — Phase 4*" 并列出约 100 行端点 —— 那是**服务删除时没清理的陈旧副本**。

它列的三类内容，实际归属是：

| 旧内容 | 现状 |
|---|---|
| Factor Research / Strategy Generation / Optimization / Evolution / Gene Pool | **端点全部不存在** —— `/api/factors/discover`、`/api/strategies/generate`、`/api/optimize`、`/api/evolution/*`、`/api/gene-pool/*` 全仓零注册。AI 生成策略的现行路径是上面的 **AI Pipeline**，执行载体见 §策略执行载体（ADR-024） |
| Data Source Management / Factor Analysis / Batch Backtest / Walk-Forward | 这些**活着**，但一直属于 **§6 Analysis Service (8085)**；此处那份是**路径写错的副本**（例如它写 `/api/batch/backtest`，实际是 `/api/batch`）。**以上面 §6 的版本为准** |
| Data Synchronization | 已上移到 §6 Analysis Service（`/api/sync/*` 网关） |

> **为什么留这一节而不是直接删干净**：删掉之后，查过旧版文档的人会以为
> 「文档漏了一节」，而不是「它被删了」。留一个带裁决的墓碑，比留一个空洞好。
> 同理见 §5 ~~Paper Trading Service~~。
>
> ⚠️ **节号 `6.` 已被 §6 Analysis Service 占用**，此处不再复用编号。

---

## 授权矩阵（端点 × 角色，REV-17）

**规则（2026-10-16 主任裁决）**：所有 `POST` / `PUT` / `PATCH` / `DELETE` 至少
`trader`；管理面 `admin`；登录类三条 `public`；**POST 承载纯查询**的端点单列
`readonly-post`（任意已认证角色）。

四档语义：

| 档位 | 要求 | 典型端点 |
|---|---|---|
| `public` | 无 token 可达（同时在 `pkg/auth` 的 publicPaths 白名单里） | `POST /api/auth/{login,refresh,bootstrap}` |
| `admin` | admin | 用户管理、插件 load/unload/reload/watch-dir、同步排程的增删改启停 |
| `trader` | trader 或 admin | 下单/撤单/kill-switch、回测/批量/走查、策略 CRUD、因子计算、合规动作、同步触发、ingest 写门、反代族的写方法 |
| `readonly-post` | 任意已认证角色 | `POST /screen`、`POST /api/v1/ohlcv/bulk`、`POST /api/expression/validate`、`POST /api/risk/{calculate_position,check_stoploss,detect_regime}`（及 legacy 别名）——**用 POST 承载查询/纯计算，不写库**；`POST /api/v1/listing-windows` 已于 2026-11-08 退役（见 §Reference Data） |

**执法位置**：`pkg/authz.Middleware`，在 `auth.Service.Middleware()` **之后**、
**注册路由之前**挂载（gin 在注册时快照 handler 链）。规则表逐条写在服务里：

- `cmd/analysis/route_policy.go` —— 78 条（analysis 全部变更端点，2026-10-24 实测）
- `cmd/data/route_policy.go` —— 28 条（data 全部变更端点）

**为什么逐条列而不是前缀批量生成**：批量规则会在新端点落进来时**自动放行**，
等于没有表态。逐条 + 双向守卫测试才能让「新加了一个变更端点但没决定谁能用」
变成红灯。

**守卫（三条腿，缺一条都会退化成纸面规则）**：

| 断言 | 位置 | 判据 |
|---|---|---|
| 路由表 ≡ 策略表 | `cmd/analysis/route_policy_rev17_test.go`、`cmd/data/route_policy_rev17_test.go` | 变更端点漏表态 → 红；表里写了不存在的路由 → 也红 |
| 档位生效 | 同上（行为腿） | 无 token → 401、viewer → 403、trader/admin → 过闸、`readonly-post` 放行 viewer |
| 生产装配真的挂了 | 同上（装配腿） | analysis 比 `bootstrap.BuildRouter` 恰好多一个 handler；data 的 `buildRouter` 无 token 401 / viewer 403 |

**data-service 的鉴权（本单新增）**：`buildRouter` 此前**只有** Recovery / CORS /
限流 / 日志——`POST /api/ingest/raw`（证据链唯一写门）与 `POST /sync/ohlcv/all`
（一次 ≈5900 只逐只调 Tushare）任何能连到 `:8081` 的人都能打。现在与 analysis
共用同一份 `auth.*` 配置与 secret（`AUTH_JWT_SECRET`）：analysis 签发的 token 在
data-service 同样有效，网关转发透传 `Authorization` 即可。**留空 = 未启用**
（data-service 仍是二态，开发/CI 的 open-access 模式不变；三态改造见 data 仓任务），
**生产必须设置**。

> analysis-service 已改为**三态**（2026-11-12，本仓）：有 `JWT_SECRET` 全闸；
> 无 secret + 未显式声明 + 回环绑定 → 进程启动但写面 / 受保护端点
> `503 auth_unavailable`、读面公开；无 secret + 显式声明（`AUTH_INSECURE=true`
> 或 `AUTH_INSECURE_EXPOSURE=loopback-published`）→ 放开且**绑定地址不限**
> （容器必须绑 0.0.0.0），启动 WARN 写出「写面 / 角色校验无鉴权」+ 绑定地址，
> 非回环时点名「已对外暴露」；无 secret + 未声明 + 非回环绑定 → 拒绝启动。
> **回环豁免只免启动拒绝，不免写端点鉴权**。`AUTH_INSECURE` 只作为显式声明
> 参与启动裁决（`pkg/bootstrap.DecideAuthStartup`），不再是每请求复查的
> 中间件开关。

**已知边界**：部署边界（ADR-025 的「只发布回环/内网」）仍是外部访问的第一道
屏障，本单不改变拓扑；`readonly-post` 档位是对「所有 POST 至少 trader」规则的
**显式收窄例外**（把查询也压成 trader 会让 viewer 连选股都做不了，是功能回退
而非安全收紧），四条理由写在策略表注释里。

## Backtesting

### Backtest Engine Flow
1. **Initialization**: Load strategy, set date range, initialize portfolio
2. **Data Loading**: Load OHLCV and fundamental data for universe
3. **Daily Loop**:
   - Update market regime
   - Generate signals from strategy
   - Calculate positions via in-process risk.RiskManager (ODR-021)
   - Execute "orders" at close price
   - Update portfolio
4. **Daily Rebalance**: At month-end or threshold breach

### 成交真实性假设（停牌 / 流动性 / partial，REV-09）

**停牌不成交**：日循环取「末根 bar」当今日 bar 前必须校验
`末根 bar 日期 == 回测日`；不等 ⇒ 该 symbol 当日停牌（或数据缺口），
**当日不产信号、不参与撮合、不触发止盈止损**——旧行为是把停牌前旧 bar
当今日 bar：信号在旧数据上产生、按旧 close 成交、限价单用旧区间判触及，
全是虚假成交。停牌股仍进 `pricesCache`（按最后成交价盯市，估值口径不因
停牌改变），只是不进 `marketDataCache`。止盈止损顺延到复牌日重判。

**流动性上限下沉到生产共用层**：单笔委托量上限 = 当日成交量 ×
`liquidity_factor`（配置项，零值回落 **0.1**，>1 clamp 到 1）。
旧行为只有 `Tracker.ExecuteTrade` 且 `dayBar != nil` 时才有这层上限，
生产路径（ExecutionService → `ApplyTrade`）与 ClosePosition/止损全部绕过
——想买 100 万股、当日只成交 10% 也全额成交。现在在 `executeSignalTrade`
**下单前**统一截断：截断按 **partial** 语义记账（run 级诊断计数 + 日志
点名首个现场），当日买不满的部分由次日的「目标 − 持仓」差自然续上。

**计数进 run 级诊断，不进 invalid_reasons**：停牌跳过与流动性截断都是
**正确行为**（不是缺陷），塞进「无效运行」会把一次正常的长期回测判成
invalid；计数按 `execAlgoRunDiag` 同款模式落 `fillRunDiag`（末轮
`logSummary` + 单测可断言）。执法测试：
`pkg/backtest/engine_rev09_fill_realism_test.go`。
已知边界：volume 单位口径（DBT-03）另立；生产路径不另设 partial 成交单
（截断即在引擎层完成，订单簿记的是**实际成交**量）。

### Live Trading Bridge

The backtest engine supports seamless transition from simulation to live/paper trading via the `execution.ExecutionPort` contract (QT-51 / BE-02). The engine itself does **not** import `pkg/trading`; the `trading.LiveTrader` adapter lives in the composition layer:

```go
// Attach a LiveTrader to the engine (adapter lives in cmd/analysis/wiring)
trader, err := brokerhttp.NewTraderFromEnv(logger) // broker HTTP；BROKER_URL 必填
engine.SetLiveTrader(wiring.NewLiveTraderPort(trader))

// Execute a single signal through the execution port
result, err := engine.ExecuteSignalViaLiveTrader(ctx, signal, currentPrice)

// Execute multiple signals (daily rebalancing)
results := engine.ExecuteSignalsViaLiveTrader(ctx, signals, prices)

// Health check the port
err := engine.HealthCheckLiveTrader(ctx)
```

**Engine Live Trading Methods**:
| Method | Purpose |
|--------|---------|
| `SetLiveTrader(port execution.ExecutionPort)` | Attach/detach an execution port (nil = pure simulation) |
| `GetLiveTrader()` | Get currently attached execution port |
| `ExecuteSignalViaLiveTrader(ctx, signal, price)` | Execute one signal |
| `ExecuteSignalsViaLiveTrader(ctx, signals, prices)` | Batch execute signals |
| `HealthCheckLiveTrader(ctx)` | Verify port connectivity |

> **QT-51 (BE-02) verification** — `ExecutionPort` is defined in
> `pkg/backtest/execution/port.go`（下单 / 撤单 / 成交回报 / 身份 / 健康）;
> `trading.LiveTrader` → `ExecutionPort` 的适配只允许住在
> `cmd/analysis/wiring/live_trader_port.go`。结构护栏
> `internal/repoguard/backtest_live_isolation_test.go` 断言 `pkg/backtest`
> 全树不 import `pkg/trading`；行为锁 `pkg/backtest/qt51_equivalence_test.go`
> 断言挂不挂 port 回测结果逐位相同。

When an execution port is attached, the engine can run in "paper trading" mode where signals are executed through the port while still tracking performance internally. This enables:
- **Backtest → Paper Trading**: Same strategy code, different execution backend
- **Paper Trading → Live Trading**: broker HTTP 通道的后端由 mock 网关换成真实券商实现，core 一行不动
- **Hybrid Mode**: Backtest with live execution for validation

#### 价格笼子（Price Cage）状态：**未接线** — 实盘接入的前置条件（REV-25 冻结）

`pkg/trading/price_cage.go` 实现了 A 股申报价格笼子（沪深主板 ±2%，涨停/跌停价不适用；
创业板 / 科创板 / 北交所只有日涨跌幅、无 2% 笼子）。**实现正确，但没有接线**：

| 项 | 实况 |
|---|---|
| `SetPriceCageValidator` 的生产调用方 | **0**（只有 `pkg/trading` 包内与测试调用） |
| core 侧限价单是否做笼子校验 | **否**——笼子只有在被显式接线后才生效；真实通道的限价单校验归 broker 仓 |
| `SetCurrentBarProvider`（对照项） | 已接（`paper_session.go`），说明「同类接线」有先例 |

**为什么冻结（主任裁决 2026-10-16；2026-11-10 通道迁移后仍成立）**：core 不承担
真实报单的交易所规则（撮合与规则由 broker 仓负责），笼子校验在 core 侧没有消费
场景；给 paper 侧替身加一条它模拟不出来的交易所规则，只会让「模拟盘通过」与
「实盘能报单」的差距更难看清。冻结无回退成本：接实时只需在装配处接一行。

**实盘 broker 接入的前置条件**（清单与 `pkg/trading/price_cage.go` 文件头一致，
两处同步改——ODR-067）：

1. 在 `LiveEngine` / `OrderManager` 装配路径接 `SetPriceCageValidator`，并提供
   `refProvider`（best_bid / best_ask / last_price + prev_close）；
2. `ReferencePrice` 取自**交易所实时行情**，不是回测 bar；
3. 实盘前 smoke：偏离 ±2% 的限价单必须被 `PriceCageError` 拒绝；
4. 同步更新本节与代码注释（两处一起改）。

**护栏**：`internal/repoguard/price_cage_wiring_test.go` 断言「生产代码里没有
`SetPriceCageValidator` 调用」——真接线的那天它会红，强制你回来把这份冻结记录
改成「已接线」，而不是让文档继续撒谎。
5. **Finalization**: Calculate metrics, generate report

### RunSpec 内核路由（K10，2026-10-12）：EngineRunner 可插拔

一次回测运行请求可以声明由哪个内核执行（FR-1.1/FR-1.3，ADR-031 D1）：

- **路由键**：`RunSpec.kernel`（`tellurion-contracts:engine.BacktestRequest.Kernel`）。空值 =
  默认内核 `"go"`（`EffectiveKernel()` 语义，默认值**不**回填字段 —— 存量请求序列化不变）。
- **注册表**：`contracts.EngineRegistry`（`Register` / `Resolve`）是内核路由的唯一实现。
  注册仅发生在**装配期**（无热插拔）；`Resolve` 可并发。同步 handler（`POST /api/backtest`
  旧格式）、异步 job（`pkg/backtest/job`）、batch 编排统一经 `Resolve` 取 runner。
- **已注册内核（2026-12-09）**：① `go`——默认内核，K3 前的唯一权威；② `event_kernel`——K3 注册
  （K2 六组制度对拍已过）：两条输入通道 ——（a）`strategy=weight_replay` + 非空 `signals`
  （目标权重流）；（b）**策略宿主路径**（K3 切片 B/C，装配层 `cmd/analysis/wiring/strategy_host.go`）：
  任意已注册的策略名 + `stock_pool`（无 `signals`），宿主逐日构造 `strategy.Scope` 并把信号折成
  **持久**目标权重（未发声 ≠ 清仓）：优先 `target_weight` 元数据，其次策略自己的 `Weight()`
  （方向 + Strength 类策略），`sell`/close 置 0；越界权重与取不到所需数据面的策略 **fail-closed 点名缺口**。
  基本面 / 估值 / 因子 / 日内数据面已接入（快照经同一 store 与同一 Router 预热：因子用
  `FactorDeriveWarmupDays` 暖机行情经 `backtest.DeriveFactorCrossSections` 现场派生，日内经
  `backtest.LoadIntradaySnapshot` 一次预热并在每个回放日绑定 `NewSnapshotIntradayProvider`，
  均与批式引擎同一实现；`MarketBar` 不携带的 Turnover / TradeDays 由宿主从同一 Router 的
  原始日线行按 (symbol, 日期) 补上，原始行未披露保持 nil）；两条通道同时
  给出即拒绝。行情按 `signals` 标的或 `stock_pool` 经进程内规范层 Router 取日线（`index_code`
  的成分展开归数据服务仓，与批式引擎同口径 fail-loud：只给 `index_code` 会被拒绝）；绩效指标由
  `pkg/backtest/metrics` 补齐，
  成交口径 `same_close`。reference 产物写 `quant.reference_runs`（K3 切片 D）：
  `event_run_id` 从此有真实落库坐标；`k3_before` 阶段它的产物只能作 `reference`（K3 权威切换
  未完成，见 `CORE-V3-K3-AUTHORITY-SWITCH`）；③ `nautilus`——NT 侧车，受 `$NT_SIDECAR_ENABLED` 控制，
  默认不注册。
- **fail-closed（零静默回退）**：未注册/空名内核 → `Resolve` 返回
  `ErrKernelNotRegistered`，message 点名被拒内核与已注册集合。同步路径映射 400；异步 job
  终态 `failed` + `error_msg` 点名内核；两者都不得回退 go —— 防「以为在测 NT 其实在测 Go」。
- **接口边界**：注册表承载 `contracts.EngineRunner`
  （`RunBacktest(ctx, BacktestRequest) → *BacktestResponse`）。`runner.go` 的
  `BacktestRunner`（五参签名，返回 `*domain.BacktestResult`）是 AI 管线端口，**签名不动**，
  与内核路由无关。walk-forward 编排每窗口构造全新 Engine（引擎级缓存 per-instance，
  共享会跨窗口污染），不经注册表解析共享实例。
- **护栏**：`tellurion-contracts:engine/registry_test.go`（含「未知名回退 go → 红」的破坏腿）、
  `pkg/backtest/job/job_kernel_routing_test.go`、`cmd/analysis/handlers_backtest_kernel_test.go`。

#### 市场路由（D7）与异步 job 的接线（DBT-06，2026-10-17）

同步与异步两条路径的 market → kernel 映射**同构**，映射逻辑单一实现
（`contracts.ResolveRunTarget`）：

- **同步端点**（`POST /api/backtest` 旧格式 envelope）：`market` 在 handler
  解析成内核名写进 `req.Kernel`（既有行为不变）。
- **异步 job**（`CreateJobRequest.Market`，DBT-06 补齐）：`market` 在
  **创建期**（`JobService.CreateJob`）经同一个 `ResolveRunTarget` 解析，
  内核名落定进 params 保留键 `"kernel"`（与 K10 同一条落库路径），market
  原样留 `params["market"]` 做审计。**worker 执行期只消费已定路由**——
  `StartJob` 不感知 market，零改动。未登记市场 / market-kernel 冲突 /
  路由表未装配 → 创建即拒绝（错误、**job 不落库**、任何 runner 零调用；
  handler 对 `ErrMarketNotRegistered` / `ErrKernelNotRegistered` 回 400）。
  不带 market 的存量请求 params 序列化逐字节不变。
- **装配**：`kernel_routing.markets` 构造的同一份 `MarketRouter` 同时喂
  registerBacktestRoutes 与 `NewJobService(..., WithMarketRouter(router))`
  （`cmd/analysis`）——两条路径共用一张表，改配置两路同变。
- **护栏**：`pkg/backtest/job/job_market_routing_test.go`（创建期落定 /
  未登记不落库 / 冲突拒绝 / 存量回归 + nil 表 fail-closed；破坏验证：
  吞掉路由错误 → 反证腿红）。

#### 幂等入口（`Idempotency-Key`，CORE-V2-V40-BACKTEST-IDEMPOTENCY，2026-12-01）

编排的技能宿主重试会重复建 run。回测上代价是多跑一次；这条路径一旦接到真实下单，
代价就是**重复下单**。编排在它自己的 ADR 0005 里把「core 不认 `Idempotency-Key`」
记成了已知代价 —— 本节是 core 侧的收口。

- **形状**：HTTP 头 `Idempotency-Key`（1..100 字节），两条腿（同步 / 异步）都认。
  不用 body 字段：body 的形状由 `classifyBacktestRequest` 按字段判别两条腿，加一个
  body 字段等于给「混用字段」多一种 400 的理由。**不带键 = 今天的语义**（每次都跑）。
- **口径（caliber）**：请求 DTO 的**每个字段** + `locked_params` 块 —— 即「决定这次
  run 是什么」的全部输入；不含服务端时钟、run_id、部署配置（同实例内恒定）。
  规范形式 = `encoding/json` 对 map 键排序后的 JSON，因此键序/空白不同的同一份请求
  落到同一个指纹上。
- **三条不变量**（互不合并）：
  1. 同键 + 同口径 ⇒ **同一个 run**（同 `run_id` / `job_id`），不重复执行、不重复落库、
     不重复提交编排；响应带可识别标记 —— 异步 body `idempotent_replay: true`，
     两条腿都带 `Idempotent-Replay: true` 头（同步 body 是冻结契约，不能加字段）。
  2. 同键 + 不同口径 ⇒ **409 `idempotency_conflict`**，逐项点名差异
     （`request.end_date: "2024-02-02" → "2024-03-02"`）。不当成同一次，也不跑第二次。
  3. 不带键 ⇒ 行为不变。
- **并发**：同键请求在内存表里共享一条「在飞记录」，等待方阻塞到 owner 出结论后重放
  —— 因此「并发同键」与「重试同键」是同一种判定，不会退化成「并发重复建 run」。
  等待方的写截止时间在等待**之前**放宽（同步腿最长 10 分钟预算），否则会被服务级
  60s `WriteTimeout` 截断成 EOF。
- **未产出 run 的失败不占用键**：校验失败 / 编排拒绝 / 引擎报错时键被释放，
  调用方可以拿同一个键改对参数重试；否则一个坏请求会把这个键永久钉死。
- **存储与能力边界（如实）**：
  - **同步腿**（legacy 兼容腿，带 `Deprecation` 头）：只有**进程内内存表**
    （`cmd/analysis/backtest_idempotency.go`，24h TTL，在飞记录不淘汰）。
    适用边界 = 单实例 core + 进程存活期。**重启丢记录、多副本各自一份**，这两种情况下
    同键会再跑一次。它没有跨进程的唯一键可借（不经过编排）。
  - **异步腿**：内存表只负责「同进程内不重复提交 + 逐字段 409」；跨重启/多副本的判重
    由**编排侧**承担 —— core 把键命名空间化成 `core-backtest:<key>` 后透传，编排的
    `run.backtest_jobs.idempotency_key` 唯一索引 + `request_hash` 决定「重放」还是
    「409 `idempotency_conflict`」，core 原样映射回来。
  - **什么时候必须换成库表唯一键**（换的判据，不是「以后有空再说」）：
    ① core 变成多副本（同步腿的判重立刻失效，而同步腿是既有调用方还在用的那条）；
    ② 要求「重启后同键仍返回原 run」（内存表做不到）；
    ③ 幂等键需要审计留痕（谁在什么时候用了哪个键、对应哪个 run）。
    实现形态：`run.idempotency_keys(key PRIMARY KEY, caliber_fingerprint, run_id,
    response, created_at)`，与建 run 在**同一事务**里提交 —— 两段提交的窗口里崩一次
    就会留下「有键无 run」或「有 run 无键」，那是比没有幂等更坏的状态。
  - **残留（不在本单改）**：`locked_params` 不进 `run_spec`，所以「重启后同键 +
    run_spec 相同但 `locked_params` 不同」编排侧看不见，会被当作同一次。关闭它依赖
    `CORE-V2-V40-LOCKED-PARAMS-RECORD`（锁定值随 run 持久化 + 执行期复验）。
- **护栏**：`cmd/analysis/backtest_idempotency_test.go`（同键重放同 run / 改口径 409 /
  无键逐次执行 / 并发只跑一次 / TTL 过期 / 编排侧重放与冲突的映射）。破坏验证：
  绕过内存表 ⇒ 5 条红；把 `locked_params` 从指纹里去掉 ⇒ 口径用例红。

### 模型推理宿主与回退（V3 M4 T4，2026-12-08）✅ *Implemented — CORE-V3-M4-BASELINE-FALLBACK*

纯 Go 推理宿主的**族类无关主干**：`pkg/model`（设计真相 = `tellurion-docs:docs/design/v3-0-m4-implementation-design.md`
§1.2 / §5 / §8.3 / §10 T4 行；裁决 D-5）。**不实现任何具体模型族**（GBDT / DL /
生成式 / 路由 / 蒸馏由闸门评估后 Tier 2 展开），只落「宿主骨架 + 确定性基线 + 回退」。

**形状**（五个契约形状在 `tellurion-contracts:model/`：`ModelArtifactRef` /
`CalibrationRecord` / `ServingConfig` / `ModelEvaluation` / `FallbackPolicy`）：

```
Input    = {as_of: RFC3339 UTC 秒级 Z, symbols: 升序去重非空, features?: symbol→特征→有限数}
Output   = {scores: symbol → 有限数（≤6 位小数）}          ← 打分而非权重（权重归 pkg/portfolio/policy）
Decision = {path: model|fallback, cause, action, artifact_hash, output, reason}
```

**出口三值闭集**（`Host.Decide`）：

| path | cause | action | 语义 |
|---|---|---|---|
| `model` | `""` | `""` | 模型成功且通过超差判定 |
| `fallback` | `model_unavailable` | 策略 `on_unavailable` | 模型族未接（`Predictor == nil`）/ 推理报错 |
| `fallback` | `drift_exceeded` | 策略 `on_drift` | 超差，或**超差判定本身不可用**（判不了即回基线，fail-closed） |
| `fallback` | 同上 | `reject` | 不产出：返回 `ErrRejected`，调用方必须当失败处理 |
| `fallback` | 同上 | `last_known_good:<64hex>` | 只在**显式登记且锚匹配**时交付；否则 `ErrFallbackUndeliverable` |

**D-5 纪律（失败回基线，不静默降级）**：宿主**只持不可变装配**，不持「上一次输出」，
所以「沿用上次 / 用 0 或默认值顶替」在结构上不存在那条路径；回退的唯一分数来源是
`Baseline.Predict`（等权打分，永远可执行）或显式登记的 `LastKnownGood`。
**确定性**：同一 `Input` 两次推理的 `Output.CanonicalBytes()` 与 `Digest()` 逐字相等
（域标签 `tellurion.core.model.inference.output/v1` / `...decision/v1`；结论指纹区分
`model` 与 `fallback`，供编排侧 `run_evidence` 复核）。
**不做 `plugin.Open`**：制品 `format` 含 `plugin` 在 `ModelArtifactRef.Validate` 即被拒，
`NewHost` 再校验制品 / 服务配置 / 回退策略三者互相一致（`artifact_hash`、
`fallback_policy_ref` 与装载策略逐字相等、推理器的 `ArtifactHash()` 等于上线制品）。

**接入点（最小侵入，端口注入）**：

- `pkg/backtest`：`ModelDecider`（唯一方法 `Decide`）+ `WithModelDecider` / `SetModelDecider`
  （同一赋值：前者给构造期，后者给「先建引擎、后接线」的装配）。
  `runBacktestInternal` 在 **run 起点**判一次：回退 ⇒ Warn 后照常跑确定性基线；拒绝 /
  版本锚不可交付 ⇒ **本次 run 失败**（不产出结果，不伪造成功）；请求未显式给
  `stock_pool` ⇒ 记 Warn 后**跳过**模型路径（常规 run 的票池由引擎派生，不伪造全市场推理）。
  未注入 = no-op。
- `cmd/paperday`：`RunnerDeps.Model`，在**本日推进之前**（`markToMarket` 之前）判一次：
  回退 ⇒ Warn 后按基线推进；拒绝 ⇒ `503 paper_model_unavailable` 且**一行状态都不写**；
  无持仓时跳过（不伪造一次空推理）。同日幂等读回不触发推理。

**生产装配（V3 M4 T4，2026-12-08）**：`pkg/bootstrap.LoadModelHost` 把 `model.*` 配置
（`model.enabled` 缺省 false = 未启用 ⇒ 返回 nil；`cmd/paperday` 走 `BindModelEnv` 的
`MODEL_*`）读成 contracts 五形状并**现算** `artifact_hash` / `content_hash` /
`serving_id` / `fallback_policy_ref`（派生字段不进配置）。启用后：`BuildBacktestEngine`、
analysis 的 strategy-runtime 模块与 walk-forward 窗口工厂、`cmd/paperday` 四处都注入
同一个 `*model.Host`；半配置 / 字段非法 / `format` 含 `plugin` 一律装配期拒绝。
`Predictor` 恒为 nil ⇒ 每次推理如实记 `model_unavailable` 并回基线（启动日志 WARN 说明）。
模型分数**尚未进入选股 / 下单热路径**（Tier 2 族内落地后接）。

### ResultSpec 冻结（K9，2026-10-12）：BacktestResponse canonical schema

回测结果的 **canonical schema**，四契约（ADR-031）里 ResultSpec 的落地形态，实现于
`tellurion-contracts:engine.BacktestResponse`。**字段集、指标口径、status 三值语义三者都是契约**：
任何变更必须先破坏护栏测试 `e2e/guard/resultspec_test.go` 再走契约变更评审。
护栏含文档互锁 —— 改字段不改本节会直接红（本节前身列着根本不存在的 Profit factor /
Turnover，就是文档与实现静默漂移的标本）。

#### status 三值语义

`status` 字段本身是调用方的**唯一判据** —— 禁止用 `id` 是否存在、HTTP 200 之类间接信号推断成功。

| 值 | 含义 | 不变量 |
|---|---|---|
| `completed` | 跑完且有效（`contracts.CheckValidity` 无 reasons） | `invalid_reasons` 空、`error` 空 |
| `invalid` | 跑完但结果无效（OBS-01） | `invalid_reasons` **必填**、`error` 必空 |
| `failed` | 没跑完 | `error` **必填**、`invalid_reasons` 空 |

- `invalid_reasons` 的取值是稳定 Code：`empty_universe` / `zero_trades` /
  `zero_start_date` / `garbage_metric`（`contracts.CheckValidity`），
  以及 exec-algo 挂载类 `exec_algo_unknown_style`（信号指定的算法名不受支持，
  校验期拦下）/ `exec_algo_attach_failed`（挂载期失败：父单号重复 / Σ子单量不等 /
  计划非法）。无效是**结果属性**不是错误，所以不进 `error` —— `error` 只装真实
  错误（取不到日历、参数非法等）。
- **QT-10 错误分级映射**（不引入第四值）：`ErrDataGap` 是唯一可跳天类 ⇒
  跳过当天并挂 `data_gap_skipped`（`contracts.CodeDataGapSkipped`），终态
  `invalid`；`ErrStrategyFault`（trap / 非法信号 / 预算超限 / artifact 校验失败）
  与 `ErrContractBreach`（前视 / 未知参数 / abi 不符，含**无法归类**的兜底）
  ⇒ 立刻终止 run、终态 `failed`，`error` 必填且点名失败日期/类/原因。
  `Failures` 仅是诊断明细，不是状态来源。
- `invalid` 的指标字段照常给出（如实呈现），但调用方**不得**把它当成功观测。
- 读路径同源：state → response 的唯一透传点是 `Engine.ResponseFromState`
  （`cmd/analysis.buildResponseFromState` 是其薄包装）。API 读路径与多策略对比
  （compare）都从它取 status / reasons，不允许第三处硬编码。

#### 字段集（29 项，冻结）

| JSON key | 类型 | 语义 |
|---|---|---|
| `id` | string | 回测 ID（UUID），恒在 |
| `status` | string | 三值之一（见上），恒在 |
| `strategy` | string | 策略名 |
| `strategy_git_hash` | string | 产出该结果的策略插件 git hash，可空 |
| `start_date` / `end_date` | string | 请求区间，`YYYY-MM-DD` |
| `total_return` | float | 区间总收益 = (V_end − V_start) / V_start |
| `annual_return` | float | 年化收益，见指标口径 |
| `sharpe_ratio` | float | 见指标口径 |
| `sortino_ratio` | float | 见指标口径 |
| `max_drawdown` | float | 峰谷最大回撤，**负值** |
| `max_drawdown_date` | string | 回撤最深日，`YYYY-MM-DD`；**全期无回撤时为空串**（不是首日、不是 `0001-01-01`） |
| `win_rate` | float | 盈利平仓交易占比，0–1 |
| `total_trades` | int | 平仓交易总数 |
| `win_trades` / `lose_trades` | int | 盈利 / 亏损平仓数 |
| `avg_holding_days` | float | 平均持有天数 |
| `calmar_ratio` | float | = annual_return / \|max_drawdown\| |
| `started_at` / `completed_at` | string | RFC3339 |
| `error` | string | 仅 `failed` 有；真实错误 |
| `portfolio_values` | []PortfolioValue | 逐日净值序列 |
| `trades` | []Trade | 成交明细 |
| `stock_pool` | []string | 本轮票池 |
| `initial_capital` | float | 初始资金 |
| `fill_timing` | string? | 产出本结果**实际生效**的成交时点口径：`next_open` / `same_close`；**缺席 = 未知**（QT-02 之前落盘的历史结果）。见下「成交时点与已知偏差」 |
| `invalid_reasons` | []string | 仅 `invalid` 有；稳定 Code 列表 |
| `universe_max_size` | int? | 票池规模峰值；`null` = 未评估（≠ 0） |
| `known_bias` | []string? | 本结果自带的已知偏差 Code 列表（当前唯一取值 `same_close_fill`）；空 = 无已登记偏差 |

##### 成交时点与已知偏差（QT-02，2026-10-21 加入；冻结文本 `tellurion:docs/design/qt-decoupling/p0-round2-review.md` §8.1）

- **口径是可比性判据，不是装饰**：同一批信号「T 日收盘成交」与「T+1 开盘成交」是
  两种基准。K15 双跑与历史基准对照**先比 `fill_timing` 再比数字**；两侧不一致报
  `ErrFillTimingMismatch`（口径不符 ≠ 结果不一致，后者才需要归因）。
- **必填发生在引擎入口，不在引擎里猜**：请求未声明 → `EffectiveFillTiming()` 回落
  `DefaultFillTiming`（唯一默认点）；`domain.BacktestParams.fill_timing` 到日循环入口
  仍是空值或野值 → `ErrFillTimingMissing` / `ErrFillTimingUnknown`，run 当场拒绝。
- **`DefaultFillTiming` = `next_open`（2026-10-21 按 QT-02 ④ 切换）**：纪律是
  「先出报告再切默认」，依据是 `docs/test-cases/QT02_FILL_TIMING_REPORT.md`。
  切换的实际后果，逐条写明而不是含糊：
  - 历史基准里未声明口径的 run，重跑会得到 next_open 的数（差随换仓频率放大：报告
    这次抽样里确定性策略的最小 0.43 个百分点，高频的 `td_sequential` 到 27.8；
    后者的绝对值本身是一次抽样，重复信号见 QT-04）；这不是回归，是口径归位。
  - **`kernel=nautilus` 且不写口径 ⇒ 400 `INVALID_INPUT`**（NT 腿只实现收盘成交）。
    报 400 而不是 500：调用方自己可修 —— 显式写 `fill_timing=same_close` 或换 go 内核；
    报文点名两种修法。`cmd/dualrun` 不受影响，它的 Go 腿显式钉 `same_close`。
  - 不写口径 = 与显式 `next_open` **逐位相同**，这条是生成器当场断言的
    （`TestQT02FillTimingDifferenceReport` 的默认值对照腿），不是文档里的一句话。
- **`fill_timing` 缺席 = 未知，不等于 `same_close`**：引擎当年确实按收盘成交，但把
  「没记」写成「记了 same_close」就是伪造留痕 —— 读方会把未标注的结果当成已标注的比。
- **`same_close` 必须自标 `known_bias: same_close_fill`**（§8.1 兼容行）：收盘成交含
  「用 T 日信息参与 T 日成交」的前视偏差。`next_open` 不带任何偏差标识 —— 它是终态
  口径，且偏差名与口径名是两件事（同一口径在不同实现下偏差集合可以不同）。
- **生产者只有一处**：`FillTiming.KnownBiases()`（`tellurion-contracts:engine/filltiming.go`）。写路径
  `buildBacktestResponse`、读路径 `ResponseFromState` 都从 `state.Params` 取实际生效值，
  不许各自再推断一次。
- **成交基准价 = 引擎选定的价，一处来源**（QT-02 顺带修掉的缺陷）：
  `executeViaExecutionService` 原先在有 DayBar 时执行 `quote.Close = DayBar.Close`，
  把引擎按口径算出的成交价**静默替换成当日收盘价** —— 市单分支以 `quote.Close`
  为基准，于是 next_open 的开盘价根本到不了撮合（实现了口径、线上一个字没变）。
  现在 DayBar 只贡献 High/Low/Volume（滑点与冲击模型的输入），基准价恒为引擎选定值。
  `same_close` 下两者本来同源，唯一可能移位的角落是「涨跌停日引擎改用整分位的
  限价、而该日实际收盘与之不同」；干净数据里限价与收盘相等，且该方向在此被拦。
- **本单只管信号驱动的建仓成交时点**：止损/止盈平仓、退市强平、区间末强平仍按当日
  收盘可成交价；exec-algo 子单按 bar 到点撮合。这条边界写在这里，是为了让「切了口径
  还有多少成交没切」可以当场查得到。
- **限价单（`OrderType=limit`）只切「落在哪一天」，不切成交价**：成交价仍由策略在信号上
  给的 `LimitPrice` 决定（`pkg/backtest/execution` 的限价分支再按当日 high/low 截断）。
  `next_open` 下这类单同样顺延到次日成交，但它对不上次日开盘价 —— 这是设定而不是缺陷，
  口径管的是**市单的基准价**。存量内置策略里 `bollinger_mr` 走这条路（按布林带上下沿发限价单）。
  实测占比与判据见 `docs/test-cases/QT02_FILL_TIMING_REPORT.md`「成交层证据」的 `限价单` 列。

#### 指标口径（封闭系统日收益，冻结；实现 `pkg/backtest/metrics`）

- **日收益** r_t = (V_t − V_{t−1}) / V_{t−1}，V 为 `portfolio_values` 当日 TotalValue。
  **不做外部资金流修正** —— 回测是封闭系统，现金变动 100% 来自买卖。历史教训：
  申赎式 TWR 修正在每个交易日注入 ±成交额/总资产 的脉冲并污染 Sharpe 全链路（废止，
  见 `metrics.CalculateReturns` 注释）。
- **sharpe_ratio** = (mean(r) − rf/252) / std_sample(r) × √252。**离散度不可测时**
  （样本数 < 2，或 std 低于 1e-6/日 —— 零波动权益曲线经 float64 计价与费用尾差
  后仍有 1e-7 量级噪声）返回 `0`，语义是「Sharpe 无定义」，**不是**「Sharpe=0」这个观测。
- **sortino_ratio** = (mean(r) − rf/252) / downside_std × √252，下行只取 r < 0 的样本；
  下行离散度低于同一可测下限（或没有任何下行样本）时同样返回 `0`。
- **max_drawdown** = 峰谷法最大回撤，负值；`max_drawdown_date` 为最深日。
  **全期无回撤**（max_drawdown = 0）时 `max_drawdown_date` 为**空串**（无回撤日），
  不回落到首日、不输出 `0001-01-01`。峰值 ≤ 0 时不做除法（避免 NaN/Inf 被判 `garbage_metric`）。
- **VaR / CVaR（95%）** 不在 API 顶层字段但在风险指标里给出：取日收益分布的 5% 分位
  （及其尾部均值）。零波动样本上两者为 `0` 是**真实答案**（最差日收益就是 0），
  不是除零兜底。
- **annual_return** = (1 + total_return)^(1/years) − 1，years 按净值序列**实际**首尾
  日历时间（365.25 天/年）。与 Sharpe 的 252 交易日年化并存且有意不同：前者按日历
  时间复利，后者按交易日波动。
- **calmar_ratio** = annual_return / |max_drawdown|（分母 0 → 0）。
- **win_rate / total_trades / win_trades / lose_trades / avg_holding_days**：按 symbol
  分组的平仓配对统计（加仓按均价合并，反手算一平一开）。

---

## Configuration

**本仓运行期只读一份 YAML：`config/analysis-service.yaml`**（`cmd/analysis` 与
`cmd/worker` 共用）。`config/data-service.yaml` 已随数据面退役删除
（SVC-CORE-DATA-RETIRE，2026-11-08）；`config/ai-service.yaml` 已随 AI 拆仓删除
（2026-11-11）—— ai-service 的 YAML 只有一份，在 `tellurion-agent:config/ai-service.yaml`，
本仓不再保留副本：它在本仓没有运行期读者，留着只会与那份静默漂移。
没有 `config/global.yaml`，也没有把多份合成一份的加载器。

| 文件 | 谁读 | 定位方式 | 默认端口 |
|---|---|---|---|
| `config/analysis-service.yaml` | `cmd/analysis`、`cmd/worker` | `CONFIG_PATH` env（默认 `config/analysis-service.yaml`） | 8085 |

⚠️ `CONFIG_PATH` 只对 `cmd/analysis` 与 `cmd/worker` 生效（worker 的 `-config`
会转写成该 env）。不要把它当成全仓通用开关。

`tools/check_deploy_consistency.py` 对上表这一份做 DB 身份对拍（`database.user` /
`database.database` 必须与 compose 的 analysis-service env 一致）。ai-service 的
那份它跨仓对拍：本仓 `config/ai-service.yaml` 一旦重新出现即报错（该文件已删除）；同工作区存在
agent 仓时，还会比它的 `database.*` 与 compose 的 `ai-service` env。

### 键名 → env 名

`cmd/analysis` 与 `cmd/worker` 都接了 `viper.AutomaticEnv()` + `SetEnvKeyReplacer(".", "_")`，所以
**配置键里的 `.` 换成 `_` 就是 env 名**：`database.host` → `DATABASE_HOST`、
`server.gin_mode` → `SERVER_GIN_MODE`、`logging.level` → `LOGGING_LEVEL`、
`risk_service.resolve_url` → `RISK_SERVICE_RESOLVE_URL`。这是本仓**唯一**的重命名规则，
不要再发明第二种 —— AUD-35 的两个死键（`LOG_LEVEL` / `LOG_FORMAT`）就是照抄了并不存在的规则。

`tools/check_deploy_consistency.py` 的检查 6 会把「部署里注入的 env」与
「Go 源码里真的被读到的键」对账：注入一个没人读的 env 会报错。

### 主要配置段

| 段 | 键 | 读到哪 |
|---|---|---|
| `server` | `host` / `port` / `gin_mode` / `cors.allowed_origins` | `internal/httpserver` |
| `auth` | `jwt_secret`（env `JWT_SECRET` 或 `AUTH_JWT_SECRET`）/ `allow_insecure`（env `AUTH_INSECURE`）/ `insecure_exposure`（env `AUTH_INSECURE_EXPOSURE`，只认 `loopback-published`）/ `issuer` / `access_token_ttl` / `refresh_token_ttl` | `pkg/bootstrap.InitAuth` → `DecideAuthStartup`（P0-4 三态启动裁决）+ `pkg/auth`（Middleware / RequireRole 执行 401 / 403 / `503 auth_unavailable`）+ `pkg/authz`（写面策略表） |
| `rate_limit` | `per_minute`（env `RATE_LIMIT_PER_MINUTE`） | 网关限流中间件 |
| `database` | `url`（整串 DSN 覆盖点）/ `host` / `port` / `user` / `password` / `database` / `sslmode` | `pkg/storage.BuildDSN` |
| ~~`redis`~~ | ~~`url`~~ | **已于 2026-11-12 移除**（`CORE-REDIS-EXIT`）：三处死代码、`go-redis` 依赖、`redis.url` 配置段、k8s 清单与 `wait-for-deps.sh` 等待段同批删除，本仓无缓存层 |
| `data_service` | `url` / `token` | 服务间 HTTP 调用（`pkg/bootstrap` 启动期要求绝对 URL） |
| ~~`risk_service.url`~~ | ~~`url`~~ | **已于 2026-11-12 移除**（`CORE-RISK-REMOTE-FALLBACK-DEAD`）：曾只被 `pkg/backtest/engine.go` 在 `riskManager == nil` 时读取（拼 `/detect_regime`、`/calculate_position`、`/check_stoploss`），两个入口都无条件注入进程内 RiskManager，生产路径不可达，且缺省基址无服务。现无 RiskManager 时显式 fail-closed，不再发 HTTP。**它不是 risk 服务的地址**，risk 在 `risk_service.resolve_url` |
| `risk_service.resolve_*` | `enabled` / `url` / `token` / `timeout` | `cmd/analysis/wiring.LoadRiskPolicy`（SVC-CORE-RISK-RETIRE）：14 个风控限额的**真相源**是 tellurion-risk 的规则快照，启动期 `POST /api/risk/resolve` → `risk.PolicyFromSnapshot`；`enabled=false` = 未接入，用 `risk.BuiltinPolicy()` 代码常量兜底（日志 `risk_policy_source=builtin_default`）。**`config/*.yaml` 不再有 `risk_manager:` 段** |
| `alert` | `enabled` / `interval_sec` / `history_limit` / `recorder_capacity` / `webhook_url` / `webhook_timeout_sec` | `pkg/alert`。**5 个探测器阈值不在配置里**：它们是 `cmd/analysis/setup.go` 的代码常量（U7：检测器留进程内；与快照限额不是同一个量，见 SVC-CORE-RISK-RETIRE 的代裁记录） |
| `backtest` | `initial_capital` / `commission_rate` / `slippage_rate` / `risk_free_rate` | 回测引擎 |
| `copilot` | `working_dir` | AI 沙箱（空 = 拒绝构建生成的策略，fail closed） |
| `trading` | `stamp_tax_rate` / `stamp_tax_rate_before` / `min_commission` / `transfer_fee_rate` / `price_limit.{normal,st,st_before,new}` / `new_stock_days` / `emergency_token` | 回测引擎（`UnmarshalKey("trading")`）+ `cmd/analysis` 实盘费率 |
| `logging` | `level` / `format` | zerolog 初始化 |
| `tushare`（仅 data） | `token`（空 = 未配置）/ `base_url` / `max_retries` | `tellurion-data`（该仓读取点在 `internal/**`；本仓已无 `pkg/data`） |

**上表是导航，不是 schema —— 以文件和 Go 侧的读取点为准。** 加键前先 grep
有没有人读它；`pkg/backtest` 的 `TestTradingBlockInServiceConfigHasNoDeadKeys`
会把 `trading.*` 里没人读的键报出来。

### ⚠️ YAML 里不要写 `${...}`

本仓**没有** env 展开器（全仓无 `os.ExpandEnv` / `envsubst`）。写
`password: "${DATABASE_PASSWORD}"` 时，那串字符**就是密码本身**，会被交给驱动；
失败点在 TCP 连上之后，日志里只有 `password authentication failed` ——
读起来像「密码错了」，实际是「没填密码」（AUD-39）。

凭据类字段一律留**空**，由启动期校验要求 env 必填：

- `database.password` 空 → `pkg/storage.BuildDSN` 返回 `ErrEmptyDBPassword`，
  调用方 `Fatal` 并指向 `DATABASE_PASSWORD`（`cmd/analysis` / `cmd/data` 都是）。
- `tushare.token` 空 → **不 Fatal**，这是有意的：只读端点不依赖 token，只有
  sync 端点会在调用时失败并打明确 warn。
- `database.url` 非空且不含 `${` → 原样使用（嵌入方直接给整串 DSN 的逃生口）。

`tools/check_deploy_consistency.py` 的检查 7 钉住「`config/*.yaml` 里不得出现
`${`」；原「检查 5 钉 compose ↔ k8s 变量不漂移」**已随 k8s 清单退役（`CORE-K8S-EXIT`，
2026-11-12）整段跳过**，该脚本现在只有 compose 单一编排可比。

### 策略 YAML

**`value_momentum` 不是一个 YAML 文件** —— 它是 Go 实现
`pkg/strategy/examples/value_momentum.go`。运行时真正加载的策略 YAML 由
`pkg/ai/yaml.Generator` 产出、由 `pkg/ai/yaml.LoadStrategy(yamlStr)` 加载，
schema 是 `pkg/ai/yaml.Config`：

```yaml
strategy:                 # → StrategyConfig
  name: "value_momentum"          # 必填，且不得是保留名 expression_template
  type: "momentum"                # 自由字符串，见下面的加载条件
  description: "…"
  indicators: ["pe", "pb"]        # 可选
  parameters: {}                  # map，自由键值

backtest:                 # → BacktestConfig
  start_date: "2020-01-01"
  end_date: "2024-01-01"
  initial_capital: 1000000
  commission_rate: 0.0003
  slippage_rate: 0.001       # 省略即 0.1%（全系统单一默认，contracts v0.14.0+）
  rebalance_frequency: "daily"

data:                     # → DataConfig
  universe: "hs300"
  timeframe: "1d"
  providers: ["postgres", "tushare"]   # 可选
  adjust_price: true

risk:                     # → RiskConfig（引擎级，可省）
  max_positions: 10
  max_drawdown: 0.15
  stop_loss: 0.08
  take_profit: 0.20
  position_sizing: "volatility_target"

execution:                # → ExecutionConfig（可省）
  order_type: "market"
  price_tolerance: 0.01

optimization:             # → OptimizationConfig（可省）
  enabled: false
  method: "grid_search"
  max_iterations: 100
  parameters: ["lookback"]

# ── 执行载体（ADR-024）──────────────────────────────────────────
# expression 段映射到 expression.ExpressionStrategyConfig。有它，
# LoadStrategy 才产出 ExpressionStrategy —— 这是「YAML → 确定性底座」
# 那条路的入口；LLM 生成的 Go 代码原生不加载，它是 wasm 台阶的源语言
# （TinyGo 编译后进沙箱），与 expression 是同一「策略载体」的两个台阶。
expression:
  signal:
    expression: "cs_rank(close) > 0.8"   # 有非空值即触发 ExpressionStrategy
    action: "buy"
    direction: "long"                   # 只认 long / short / close / hold
    min_strength: 0.5
    lookback: 20
  sizing:
    method: "equal_weight"
    fixed_weight: 0.05
    max_per_stock: 0.05
    max_total: 0.95
  risk:
    max_position_pct: 0.05
    max_drawdown: 0.15
    max_open_positions: 20
    min_cash_buffer: 0.05
```

**`LoadStrategy` 的加载条件**（三者之一，否则报错）：

1. `expression.signal.expression` 非空 → 用该段的值构建 `ExpressionStrategy`
   （省略的子字段由下游补默认值）；
2. 否则 `strategy.type == "expression"` → 用包级默认（`cs_rank(close) > 0.8`、
   equal sizing、单票 10%、20 个持仓、5% 现金缓冲）构建；
3. 否则 **返回错误** —— `LoadStrategy` 只支持 expression 型策略。

⚠️ **`expression.risk` 与顶层 `risk` 不是一回事。** 顶层 `risk` 是**引擎级**
止损止盈（`RiskConfig`，由回测引擎消费）；`expression.risk` 是
`ExpressionStrategy` 的**信号后权重**风控（`RiskYAML`）。两者同名不同层，
改一个不影响另一个。

`LoadStrategy` 只做「YAML → 对象」，**不注册**；要进全局 registry 用
`LoadAndRegister`。

---

## Error Handling

### Error Types
```go
type ErrorCode int
const (
    ErrCodeValidation ErrorCode = 1000 + iota
    ErrCodeNotFound
    ErrCodeDataNotAvailable
    ErrCodeStrategyError
    ErrCodeRiskLimitExceeded
    ErrCodeExecutionFailed
    ErrCodeInternal
)

type APIError struct {
    Code    ErrorCode
    Message string
    Details map[string]interface{}
}
```

### Logging
- Structured logging with zerolog
- Request ID propagation
- Log levels: debug, info, warn, error, fatal
- Sensitive data redaction

---

## Testing Strategy

1. **Unit Tests**: Core logic (factor calculation, signal generation, risk calculations)
2. **Integration Tests**: Service communication, database operations
3. **Backtesting Tests**: Strategy performance on historical data
4. **Mock Data**: Comprehensive mock datasets for reproducible testing

---

## Deployment

### Docker Compose (Development)
All services containerized with docker-compose for local development.

### Kubernetes (Production)
Each service as separate deployment with:
- Horizontal Pod Autoscaler
- PodDisruptionBudget
- Resource limits
- Health probes

---

## Future Enhancements
- [ ] Real broker integration (interactive brokers,证券)
- [ ] Options data and derivatives strategies
- [ ] Machine learning factor models
- [ ] Real-time data streaming (WebSocket)
- [ ] Multi-asset support (futures, options)
- [ ] Portfolio optimization (mean-variance, risk parity)
