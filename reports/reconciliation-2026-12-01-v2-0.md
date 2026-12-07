---
status: draft
type: review
scope: v2.0 设计目标 / vision 与 as-built 的两轮对账
baseline: tellurion-docs:docs/design/v2-0-as-built-architecture.md（2026-11-30，12 仓 main 快照）
targets:
  - A tellurion-docs:docs/design/v2-0-target-architecture.md（设计口径，2026-12-01 版）
  - B tellurion-docs:docs/archive/v2-0-target-design-whitepaper.md（vision 口径，archived）
date: 2026-12-01
note: 未提交、未落任何仓的跟踪记录；代码证据均为只读取证
---

# V2.0 目标 / Vision 对账报告（两轮）

## 0. 方法与边界

**基准**：`v2-0-as-built-architecture.md`（2026-11-30，按 12 仓 main 快照反推）。
**做法**：把 A、B 拆成可判定的承诺，逐条给结论 + 代码/台账/实跑证据；as-built 说的事实逐条用代码复核，冲突以代码为准。
**判定词**：已实现 / 部分实现（差在哪）/ 未实现 / 已偏离（和当初设想不一样）/ 无法判定（缺什么证据）。

**取证口径的三档**：
- **E1 代码**：文件:行号（本轮实测）。
- **E2 台账/裁决**：`docs/TASKS.md` 条目与 commit、ADR、测试报告。
- **E3 文档断言**：只在代码不可达处使用，并显式标注「未见代码」。

**本轮未做的事（如实声明）**：
- 未连接真实部署库核对表存在性（沿用 as-built 的同一限制）——凡「表不存在」均指运行时迁移不创建。
- 未做跨仓联跑；跨仓结论以各仓台账的施工记录与真栈验收记录为据。
- 未逐一审计 25 张表的上游 connector 字段级接线，只核到 connector 声明与目录粒度。

---

## 1. 第一轮：A（v2.0 目标架构）对账

### 1.1 §1 目标与 non-goals（7 条）

| # | 承诺 | 判定 | 证据 |
|---|---|---|---|
| A1-1 | 不做真钱实盘 | 已实现 | broker 只构造 mock 网关，`channel` 硬编码 `"mock"`（`tellurion-broker:cmd/brokergateway/main.go:102`）；无柜台/ADS 接入代码；§8 双层门禁由 ODR-077 + broker ADR-0005 约束 |
| A1-2 | 不做 SaaS / 多租户 | 已实现 | 鉴权只有单租户 JWT 角色 `viewer/trader/admin/service`（`tellurion:cmd/analysis/route_policy.go:21-150`），无 tenant 维度 |
| A1-3 | 不做盘中实时交易循环 | 已实现 | 交易链只有回测（日频）与 paper（回放时钟）；`realtime_quote`/`ohlcv_minute` 是数据面表，无盘中决策循环 |
| A1-4 | 不做多 Agent 投票 / arbitrator；AI 不直接下单 | 已实现 | agent 对 core 只有同步回测与工具读面（`tellurion-agent:cmd/ai/http_runner.go:74-102`），无 broker 端点；下单面在 core `POST /api/execution/orders`（`route_policy.go:117`），AI 无此权限 |
| A1-5 | 不用 Python 重写 core、不拆热路径、不恢复 `factor_cache` 写者 | 已实现 | 无 Python 服务；`factor_cache` 持久化退役并有反向护栏（`tellurion:internal/repoguard/factor_cache_retired_test.go`；`walkforward_persistence_retired_test.go:13-16` 同口径） |
| A1-6 | 不把 core 指标权威迁到 analytics | 已实现 | analytics 只补算 `volatility/VaR95/CVaR95`（`tellurion-analytics:internal/analysis/metrics.go:66-104`），不重算上游指标；core 不调用 analytics |
| A1-7 | 不为 v2.0 新增仓 | 已实现 | 仍 12 仓（as-built 表头 12 行，与 `docs/REPO-MAP.md` 一致） |

### 1.2 §2 稳定内核（6 条边界）

| # | 承诺 | 判定 | 证据 |
|---|---|---|---|
| A2-1 | `contracts` 只承载跨仓纯形状，零实现/零 DB/零配置 | 已实现 | 契约仓自带形状守卫 `tellurion-contracts:tools/check_contract_shape/main.go:67-71`（禁 `database/sql`、`pgx`、`lib/pq`）且有红绿用例 |
| A2-2 | 原生 PG + schema 单一写者；因子在消费点求值，不恢复 `factor_cache` | 已实现 | 25 张 market 表单一写者 data；core 只保留 `market.index_daily`（例外已裁 `CORE-MARKET-INDEX-DAILY-EXCEPTION`）；因子由 `pkg/backtest/factor_derive.go` 现场求值 |
| A2-3 | core 自持 `quant`/`audit`；`run` 归编排、`ai` 归研究域 | 已实现 | schema 归属见 as-built §1.2 表；`public.*`（因子治理、基本面）由 core 持有，属现行文档允许的既有例外，非目标冲突 |
| A2-4 | core 是运行时指标权威；analytics 只读参考 | 已实现 | 同 A1-6；`tellurion-docs:docs/SYSTEM-DESIGN.md:81` 同一口径 |
| A2-5 | 最终订单仍由 core 进程内 `risk.RiskEngine.CheckOrder` 裁决 | **部分实现** | 接线存在：`pkg/trading/interfaces.go:130-141` 在报送前调 `CheckOrder`，拒绝即不调 broker；但有三个缺口：① `CheckOrder` 规则只有数量/停牌/买单权重（`pkg/risk/checkorder.go:144-213`），涨跌停、T+1 等制度规则明写「留 K1+」；② risk 服务只有 4 类规则（`position_sizing`/`stop_loss`/`take_profit`/`regime`）；③ `quant.risk_events` 目标表未建，裁决记录不落库 |
| A2-6 | Hermes 唯一编排、5+1 验证器被调用、不自主循环 | **部分实现** | 5+1 已实装并接进探索循环：`tellurion-agent:pkg/ai/validation/aggregate.go:11-18,92-235`（五维 + 因果维经 `AttachCausal` 补入）；试验计数含失败（`pkg/ai/loop/loop.go:342-358`）。但「唯一编排」只有配置层证据（`docs/hermes/config/hermes.yaml:96-99`、`docs/hermes/tools-quant-backtest.yaml`），未见「不自主循环」的机器断言；P0a（100 次无人干预）仍是 ⏸ |

### 1.3 §3 一条目标链路（6 环）

| # | 承诺 | 判定 | 证据 |
|---|---|---|---|
| A3-1 | PIT 快照 + provenance | 已实现 | `visible_at` A 集 12 表 + `as_of` 过滤（`tellurion-data:internal/schema/visible_at.go:5-56`）；`quant.run_provenance` 14 列（`tellurion:pkg/storage/run_provenance.go:42-62`） |
| A3-2 | 确定性特征 | **部分实现** | 重放逐位一致已过（`CORE-V2-P1A-REPLAY-BITWISE` ✅，2026-11-30 订正根因为 `pkg/strategy/expression/risk.go` top-N map 序）；但默认路径的确定性只在 3 只票池 + 指定用例覆盖，大池/多因子组合的确定性无证据（结论已按台账「收窄」） |
| A3-3 | core 事件精验与权威指标 | 已实现 | 引擎主循环 `pkg/backtest/engine.go:1260-1515`；涨跌停/停牌读成交日 bar（`:1410`）；W7 对齐门与 NT 逐指标对拍（见 §3 证据） |
| A3-4 | 5+1 验证：缺输入 = 未评估 | 已实现 | `aggregate.go:92-235` 把未评估维度写入 `Unassessed`；`finalizeVerdict` 单列 blocking 数 |
| A3-5 | 冻结一个静态确定性 V1 champion | **未实现** | 只有机制半边：`tellurion:internal/champion/champion.go:1-40` 明写 `status: unfrozen`、等 b 段；core 与 strategy 两侧冻结单均 ⏸（`STRATEGY-V2-P1D-FROZEN-V1-IDENTITY` ⏸） |
| A3-6 | Phase 2 旁路 challenger / 影子对照 | 未实现（合规） | 目标本身写「Phase 2 才开启」「未触发不建」；无 shadow/paper 对照代码，orchestration 只有 `walk_forward_reports` 与 `batch_runs` |

### 1.4 §4 仓级目标增量（9 行）

| 仓 | 目标增量 | 判定 | 证据 |
|---|---|---|---|
| core | 补可复现缺口；保留精验/指标/`CheckOrder` | 已实现 | P1a 四腿 ✅（`CORE-V2-P1A-*` 五单，2026-11-30）；`CORE-V2-P1A-REPLAY-BITWISE` 有破坏验证与真栈复跑 |
| core | 启动 V2 时加选包执行/保持防抖/fail-safe 回 V1 | 未实现（合规） | 未触发（须主任启动 V2）；目标原文「仅在启动 V2 时」 |
| contracts | 仅当两仓确需共享时版本化形状 | 已实现（无新增） | 本轮 v2 改动未新增跨仓形状；形状守卫仍绿 |
| data | 只读研究快照导出，复用 PIT 与快照身份 | **部分实现** | `/datasets/{hash}` 与 `/datasets/{hash}/export` 存在（as-built §2.2；ADR-042 D1 身份复用）。缺口：导出物是服务端流式 JSON/CSV，**不是**列式文件；「研究区按引用 run 落盘」的保留策略（ADR-042 D6-B）未验到实现 |
| data | 按 S3 增加低成本日频宽度 | 未实现（未触发） | S3 在 ROADMAP 仍 ⬜ 待开始 |
| strategy | 登记通过精验的定义/版本、冻结 V1 | **部分实现** | 定义/版本/制品/promote/health 已实装（as-built §2.6）；「promote 前必须有通过凭证」= `STRATEGY-V2-P1D-EVIDENCE-REGISTRATION` ⏸；冻结 V1 ⏸ |
| risk | V2 触发时扩展选包保持/防抖/切换预算 | 未实现（合规） | 未触发；现有 4 类规则已核 |
| orchestration | 按门禁调度重放/样本外/影子/前瞻 paper | **部分实现** | 重放 ✅：`internal/replay`、`POST /api/runs/replays`、`run.run_evidence kind=replay`（`ddl.go:182-189`）；WFA ✅：`run.walk_forward_reports` + `parent_jobs(kind=walkforward)`；影子/前瞻 paper 对照 ❌ |
| analytics | 只读对照；启动动态路由时加带 seed 的 Block Bootstrap | **部分实现** | 只读对照 ✅；MonteCarlo 有显式 `seed` 且无墙钟/无全局随机（`internal/analysis/montecarlo.go:18-88`），但实现是 `bootstrap/shuffle` 重抽样，**未见按时间分块的 Block Bootstrap**；P1c 滚动相关性已实现（`internal/analysis/rolling.go:10-25,122-168`，窗口 60/步长 20/阈值 0.5） |
| agent | 维持 Hermes 单一编排；复用 5+1 并完整计数 | 已实现 | 见 A2-6；失败与重试计入（`loop.go:342-358` 传 `FailedTrials`） |
| agent | 按痛点接入可选 Python 粗筛；按门禁评估旁路 challenger | 未实现（合规） | 无 Polars/DuckDB/embedding 代码；ADR-042 已给边界但能力未建 |
| ui | 展示证据、未评估项、环境失败及 V1/challenger 对照与回退状态 | **部分实现** | 证据 ✅ `ProvenancePanel.vue`；未评估/环境失败分列 ✅ `VerdictBars.vue`；V1/challenger 对照与回退态 ❌（V1 未冻结，无数据源可展示） |

### 1.5 §5 关键契约（5 条）

| # | 承诺 | 判定 | 证据 |
|---|---|---|---|
| A5-1 | 复用既有三 hash / `visible_at` / `seed`，不建 Manifest、不造通用 PIT 框架 | 已实现 | ADR-042 D1；`quant.run_provenance` 无 Manifest 表；`data_version` 进 `DatasetSnapshotInput`（`CORE-V2-P1A-DATA-VERSION-WIRING` ✅ `4000ca9`）；`ADR-043` 进一步裁决「状态不落冻结读面」 |
| A5-2 | 只有实证缺口才修（重放/未来数据反例/性能测量先证） | 已实现 | 每单都有实测反例：二次 resolve 500（`CORE-V2-P1A-SNAPSHOT-ASOF-NOT-IDENTITY` 施工记录含两次 HTTP 与两条 provenance 行）、401 静默落 `unregistered`（`RESOLVE-AUTH`）等 |
| A5-3 | 向量粗筛只有淘汰权；侧车只读无生产写权 | 未实现（边界已裁） | ADR-042 `Accepted`（2026-11-30，授权代裁非亲签），但无粗筛代码；属「未触发」而非缺陷 |
| A5-4 | V1 是一个静态 champion；试验数含失败；5+1 已存在不重建 | **部分实现** | 试验计数 ✅、5+1 ✅（未另建框架）；V1 冻结 ⏸ |
| A5-5 | 动态路由默认离散 + 保持/防抖/冷静期，不默认连续融合；外部 `StatePayload` 默认禁止 | 未实现（合规且已判不起草） | 目标 §9 已判「ADR 不起草」（触发未到）；代码无路由层 |
| A5-6 | MCP / Skill 不是安全边界，硬约束在宿主与服务端 | **部分实现** | core 三态鉴权 ✅（`route_policy.go` + `config/analysis-service.yaml:34-61`）；agent 仍两态且 compose 写死 `AUTH_INSECURE=true`（as-built §1.5）；broker 读面无 token（端口隔离） |

### 1.6 §6 九段门禁与 §7.1 状态口径

| 门禁 | 目标判据 | 实际状态 | 证据 |
|---|---|---|---|
| P0a 最小 S1 | 无人干预连续 100 次实验 + 逐轮终态 | **⏸ 未覆盖** | `CORE-S1-EXIT-EVIDENCE` ⏸（前置：隔离全栈 + LLM 配额）；ROADMAP「S1 进行中」 |
| P1a① provenance 可读 | 读面可用 | **✅ 通过** | 三 hash + seed + `GET /api/backtest/{id}/provenance` |
| P1a② 重放逐位一致 | 同一冻结输入逐位一致 | **✅ 通过（口径已收窄）** | `CORE-V2-P1A-REPLAY-BITWISE` ✅；同日订正根因并补默认路径 3 连跑 |
| P1a③ 未来数据反例 | 构造 `visible_at` 反例且不可见 | **✅ 通过** | `CORE-V2-P1A-VISIBLE-AT-CROSS-REPO` ✅ `b5bad16`+`7cbca28`（常态 CI） |
| P1a④ 拒绝零报送 | Mock 报送前被拒 ⇒ broker 调用 0 次 | **✅ 通过** | `CORE-V2-P1A-CHECKORDER-ZERO-BROKER` ✅ `862e657` |
| P1b 原 S2 出口 | 1 个产业链因子完整验证 + `hypothesis_source` | **⏸ 未覆盖** | `hypothesis_source` 12 仓零命中（`tellurion-agent:docs/TASKS.md:44-52`） |
| P1c 宽度 | 新增策略滚动相关 < 0.5 且 universe 含退市 | **部分** | 退市腿 ✅ `b20bade`；相关性能力 ✅（analytics rolling）；但「新增策略」未发生 ⇒ 判据无对象 |
| P1d 冻结 V1 | 冻结 1 个静态 champion + 对照口径 | **⏸（机制 ✅）** | `CORE-V2-P1D-A-CHAMPION-IDENTITY` ✅；`champion` 包 `status: unfrozen`；strategy 两单 ⏸ |
| P2a regime+drift | 接入主流程 + 周报 | **⏸（骨架 ✅）** | `CORE-V2-P2A-A-MONITOR-SKELETON` ✅（`pkg/risk/regime.go` MA+vol 规则、`tellurion-agent:pkg/ai/drift/detector.go`）；父单 ⏸ 等 P1d |
| P2b challenger | 影子 → 前瞻 paper | 未触发 | 需 P2a 通过 + 动态选包 ADR Accepted |
| P3 V3 蒸馏 | — | 未触发 | — |

**流程层的偏离（必须点名）**：目标 §6 写「主顺序 `P0a → P1a → …`」「不用后续阶段的成果倒灌补证」。实际是 P0a 仍 ⏸，而 P1a 四腿已在 2026-11-30 全部 ✅。这不是造假（四条证据各自独立、可复核），但它**违反了声明的顺序**，且台账没有为「顺序偏离」留下裁决记录。

### 1.7 §8 / §9 / §11

| 承诺 | 判定 | 证据 |
|---|---|---|
| §8 真钱重开受 ADR-0003 + ODR-077 + ADR-0005 双层条件约束，不提前复活 | 已实现 | 目标 §8 文字与 broker mock 现状一致；broker 无真钱通道代码 |
| §9① 只读快照与粗筛边界 ADR | 已实现 | ADR-042 `Accepted`（授权代裁，ADR 自述非主任亲签） |
| §9② 动态选包 ADR「不起草」 | 已实现 | 目标 §9 状态列明写判定与触发链，代码无路由层 |
| §9③ V3 蒸馏 ADR 不触发不立 | 已实现 | 无蒸馏代码 |
| §11 白皮书归档为历史研究输入 | 已实现 | 白皮书 frontmatter `status: archived`，正文首屏有归档提示 |

---

## 2. 第二轮：B（白皮书 vision）对账

> 前提：白皮书已 `archived`，A 明确其厂商/时延/加速倍数不作依据。因此本轮判「vision 是否兑现」，并区分**目标已显式放弃的**（判「已偏离（有意）」）与**目标仍然要但没做的**。

### 2.1 摘要四大哲学

| # | 承诺 | 判定 | 证据与差额 |
|---|---|---|---|
| B1-1 | Decision-Centric Alpha：风险调整后稳健复利，而非单点预测 | **部分实现** | 指标层（Sharpe/Sortino/Calmar/回撤）与止损止盈/仓位规则都在（`pkg/backtest` + `pkg/risk/stoploss.go`/`take_profit.go`）；但「稳健复利」的证据链（P0a→P1b→P1c→P1d）全部未闭合，「风险调整后是否稳健」目前**没有可审阅的结论** |
| B1-2 | 控制面与执行面彻底隔离 | **部分实现** | 隔离结构成立（AI 只读 + 同步回测；final `CheckOrder` 在报送前）；但 agent 鉴权两态 + compose 写死 `AUTH_INSECURE=true`，控制面的边界靠部署自觉多于靠机制 |
| B1-3 | 代码同构（回测/实盘同一份策略代码） | **已偏离（有意）** | paper 与回测共享同一 `strategy` 包与 `marketdata.Provider`、注入虚拟时钟、有信号对账 e2e（`tellurion:pkg/trading/paper_session.go:1-60`；`tellurion:e2e/backtest_live/signal_reconcile_test.go`）⇒ **同构在信号层**；但撮合层被结构护栏硬隔离：`pkg/backtest` 禁止 import `pkg/trading`（`internal/repoguard/backtest_live_isolation_test.go:1-30`）⇒ **不同构在撮合层**。原因可辩（防「改实盘悄悄改回测口径」），但白皮书的「100% 代码同构」不成立 |
| B1-4 | 存储隔离（研发态 Parquet/Arrow 文件湖 + 生产态 TimescaleDB 超表） | **未实现** | data 只有原生 PostgreSQL（`TableNames()` 25 表，`internal/schema/schema.go:35-65`）；无 Parquet/DuckDB/TimescaleDB 依赖；研发态用临时 PG 库 + `tools/ci/seed_alignment_fixture.sql` 合成夹具（见 W7 报告）。A 的 non-goal 只否掉了「另造框架」，**没有**否掉列式存储 ⇒ 这条是真实差额而非有意的偏离 |
| B1-5 | 二八工程法则（20% 低成本数据换 80% 收益） | **部分实现** | 数据面只接 Tushare 一家（`tellurion-data:internal/transport/tushare/*`），覆盖日频核心盘；24 项数据清单覆盖约一半（详见 §2.3） |

### 2.2 第一章数学底座

| # | 承诺 | 判定 | 证据与差额 |
|---|---|---|---|
| B2-1 | GBM / OU / Hawkes / HMM 四类随机过程建模 | **已偏离（部分放弃）** | 实际因子名册 12 个：`momentum`/`value`/`quality`/`size`/`volatility`/`growth` + 5 个纵向基本面 + `market_activity`（`tellurion-contracts:domain/factor.go:33-56`）；regime 用 MA 快慢线 + 波动率比较的**规则基线**（`tellurion:pkg/risk/regime.go:17-143`），无 HMM、无 Hawkes。A 已明确「规则 / HMM 确定性基线优先」⇒ 只做了规则基线，HMM 为可选项未做 |
| B2-2 | 双层语言：非图灵完备 DSL（因子）+ 图灵完备执行层 | **部分实现** | 有表达式执行目标（ADR-024）与 `POST /api/expression/validate`（`route_policy.go:75`）；但 DSL 是表达式而非 AST/向量化算子库，无 `Rank`/`Delta`/`TsMean` 的向量化编译，也无「数万次并发搜索」能力 |
| B2-3 | 受控随机状态机形式化 | 无法判定 | 属理论形式化，无可执行判据；不列入实现缺口 |

### 2.3 第二章：三步闭环 + 数据宽度 + 压力测试

**B2-4 三步闭环**

| 步 | 承诺 | 判定 | 差额 |
|---|---|---|---|
| ① 因子海选粗筛 | 向量化引擎 + 文件湖，剔除高相关/低信噪 | **未实现** | 无 Polars/DuckDB/Parquet；core 的 `POST /api/screen` 是**基本面筛选**（PE/PB 等，`cmd/analysis/handlers_screen.go:1-25`），不是因子粗筛；ADR-042 只给了粗筛边界，未建能力 |
| ② 微观事件精验 | 事件驱动 + 滑点/制度/资金约束 | **已实现** | 事件日循环 + 涨跌停/停牌拦截 + 固定滑点 + 流动性截断 + 费用桥（`pkg/backtest/engine.go:1260-1515,1410`；`pkg/execution/cost.go`） |
| ③ 生产转正（DDL/回填/调度） | 通过验证才转正并挂调度 | **部分实现** | 数据侧调度与回填在（`ingest.sync_schedules`、`/scheduler/stats`、`/api/sync/jobs`）；因子侧「登记即参与计算」**不成立**——`public.factor_definitions` 是治理投影，`builtinFactorDef` 不读库（as-built §3.8.A，代码 `pkg/backtest/factor_derive.go:93-104`）⇒ 转正不改变回测 |

**B2-5 数据宽度（白皮书表 2-1~2-5，24 项）**
data 25 张物理表（4 `ingest` + 21 `market`，`internal/schema/schema.go:40-64`）+ core 自有 `public/quant` 表对照：

| 白皮书类目 | 状态 | 落地载体 |
|---|---|---|
| 基础价量与复权 | 已实现 | `market.ohlcv_daily_qfq` / `ohlcv_minute` / `adjust_baseline_changes` |
| 交易状态（涨跌停/停牌/ST/上市天数） | 部分 | `limit_up_pool`、`trading_calendar`、`daily_basic`；ST/上市天数未见独立列（上市日历读面 `GET /api/listing-windows/status` 明示未接线时退化 `pool_source=current`） |
| 筹码与资金博弈 | 部分 | `capital_flow`、`top_list`（龙虎榜）、`market_activity`；**两融余额缺失** |
| 股权与事件日历 | 部分 | `dividends`、`splits`、`announcements`；**解禁/增减持/质押缺失** |
| 财务与基本面质量（PIT） | 已实现 | core `public.stock_fundamentals`（迁移 002）+ `pkg/storage/fundamentals_pit_test.go`（`COALESCE(ann_date, trade_date)`） |
| 相对估值与市值 | 部分 | `daily_basic`（PE/PB/换手/市值族，需字段级核实） |
| 公司治理异动黑名单（CFO 离职等） | 未实现 | core 的 `pkg/compliance` 是**投资者适当性**（`handlers_compliance.go:12-27`），不是治理黑名单 |
| 国内宏观（利率/M2/PMI/CPI/PPI） | 部分 | core `quant.macro_series` + `GET /api/macro/series`（`handlers_macro.go`）；connector 有 `tushare/macro.go`；覆盖指标集合未逐一核实 |
| 全市场情绪温度 | 部分 | `market_activity` |
| 上游大宗商品期货 | 未实现 | 无对应表/connector |
| 行业归属与 ETF 份额 | 部分 | `sectors` / `stock_sector_map` / `index_constituents`；core `quant.sw_industry_tree` / `etf_constituent`；**行业 ETF 每日份额未见** |
| 美债/美元/CNH | 未实现 | 无表 |
| 美股/VIX | 未实现 | `market.global_ohlcv` 是宽口径表，是否含美指/VIX 未核到 |
| 亚太/A50 | 未实现 | 无表 |
| 美国核心宏观日历 | 未实现 | 无表 |
| 期权 IV/PCR/股指基差 | 未实现 | 无表 |
| AH 与跨境 ETF 溢价 | 未实现 | 无表 |
| 可转债 | 未实现 | 无表 |
| 机构调研/指数调样公告 | 未实现 | `announcements` 可承载公告原文，但无结构化调样/调研 |
| 招投标/招聘/上险量 | 未实现 | 无表 |
| 真实滑点与成交审计 | 未实现 | broker 订单/成交/持仓在 Mock 内存，无 DDL（`tellurion-broker:docs/db-schema.md:81-83`） |
| 策略净值与失效环境 | 部分 | 净值从结果面派生；失效环境有 drift 检测骨架，未接主流程 |

**B2-6 合成数据与压力测试**：部分——MonteCarlo 有显式 `seed`、无墙钟（`montecarlo.go:18-88`）；无 TSFMs（A 已列为 non-goal）。

### 2.4 第三章：双维归一化

| # | 承诺 | 判定 | 差额 |
|---|---|---|---|
| B3-1 | 结构归一化（Schema Contract + 多态 Adapter，引擎对因子无知） | **已偏离（能力等价但形态不同）** | 引擎确实对因子无知（因子经 `pkg/backtest/factor_derive.go` 派生）；但契约是固定 `BacktestResponse`/`domain` 结构体，不是 `FeatureMap` 动态容器；适配靠 `marketdata.Provider` 接口而非 Parquet/Live 双 Adapter |
| B3-2 | 数值归一化严格隔离在引擎外 | 已实现 | 引擎只处理真实价格/费用；因子 z-score 在因子与缓存层（`pkg/backtest/cache/factor_cache.go`，进程内 L1，已退役持久化） |
| B3-3 | 研发态/生产态存储物理隔离 | 未实现 | 同 B1-4 |

### 2.5 第四章：回测引擎与防过拟合

| # | 承诺 | 判定 | 差额 |
|---|---|---|---|
| B4-1 | 微观撮合保真（一字板/停牌/tick size/非线性冲击滑点/T+1/印花税过户费） | **部分实现** | 涨跌停与停牌拦截 ✅（`engine.go:1410`，读成交日 bar）；滑点是**固定费率**（`SlippageModel: "fixed"`，`engine.go:379,458`）+ 单笔量上限 `LiquidityFactor`（`:42-45`），无盘口非线性冲击；费用含佣金/过户费/印花税（`pkg/trading/paper_cost.go`）但回测侧以 `CommissionRate` 汇总；T+1 只有 `next_open` 成交时点语义（`engine.go:1262`），**未见「当日买入不可卖」的交收约束**；tick size 未见实现 |
| B4-2 | 杜绝未来函数 | 已实现 | `visible_at` 写入盖章 + `as_of` 读取过滤（`visible_at.go:12-27`）；财务 PIT（`fundamentals_pit_test.go`）；P1a③ 有构造反例 |
| B4-3 | 组合状态机 + 依赖注入的代码同构 | **部分实现** | 组合状态机在引擎内（持仓/现金/净值）；同构见 B1-3 |
| B4-4 | 参数高原扫描（邻域扰动） | 未实现 | 无 plateau 代码；`Sensitivity` 是参数敏感性单点扫描（analytics），不是邻域均值/方差筛选 |
| B4-5 | 影子对照（同窗同池同成本 vs 基线） | **部分实现** | core 有 `GET /api/backtest/compare`（结果对比读面）与 `cmd/dualrun`（与 NT 对齐门），但没有自动「新参数 vs 线上基线」的影子对照流程 |
| B4-6 | 分行情切片归因 | **部分实现** | analytics `attribution` + regime 骨架；未形成「按波动率分位/趋势状态切片净值」的标准报告 |
| B4-7 | 滚动前向 WFA | 已实现 | `POST /api/walkforward`（纯计算，不落库，`handlers_walkforward.go:1-30`）+ orchestration `run.walk_forward_reports` / `parent_jobs(kind=walkforward)` |

### 2.6 第五章：强类型特征契约

| # | 承诺 | 判定 | 差额 |
|---|---|---|---|
| B5-1 | `MarketBar` 静态核心 + `FeatureKey<T>`/`FeatureMap` 动态扩展 | **已偏离（有意）** | Go 侧无泛型特征容器；替代方案是「因子名册（`FactorType`）+ 编译期种子定义 + 消费点派生 + 未知因子 fail-closed」（`pkg/backtest/factor_derive.go:106-116`）。能力上锁死了类型与名册，但新增因子**不是零改动** |
| B5-2 | 配置驱动策略 + 启动期缺特征 fail-fast | **部分实现** | `ValidateRunSpec` 拒未知 `engine_params`（`handlers_backtest.go:210-213`）、内核名未注册 400；但不是「策略声明 required_features → 启动即校验」的机制 |

### 2.7 第六章：风控三道防火墙

| # | 承诺 | 判定 | 差额 |
|---|---|---|---|
| B6-1 | 事前 PIT 校验 | 已实现 | 同 B4-2 |
| B6-2 | 治理/事件黑名单（CFO 离职、解禁 >5% 等） | 未实现 | 无名单表、无扫描作业；`compliance` 是适当性 |
| B6-3 | 跨市场隔夜风险开关（USD/CNH、US10Y、A50） | 未实现 | 相关数据都没有，更无开关 |
| B6-4 | 硬参数边界裁剪（单票 ≤10%、杠杆 ≤1.5、止损区间） | **部分实现** | 单票上限有：`MaxPositionWeight=0.10` 出厂值（`pkg/risk/policy.go:56-77`）且经 `CheckOrder` 权重闸生效；**杠杆上限、止损/止盈区间裁剪、动态参数裁剪器均无** |
| B6-5 | 流动性容量硬约束（ADT 1~2%） | **部分实现** | 回测有「单笔 ≤ 当日成交量 × `LiquidityFactor`」（`engine.go:42-45`），不是 ADT 口径，也不在实时执行链 |
| B6-6 | 冷静期 + 换手率预算 | 未实现（合规） | 目标把它划进 V2 触发范围，未触发 |
| B6-7 | 账户净值硬熔断 | **部分实现** | risk 有 `POST /breakers` + `risk.circuit_orders`，但 `status` 只写 `applied`，**无执行方、无 ACK**（`tellurion-risk:docs/runbook.md:171`）；core 有止损/止盈规则但无组合级回撤熔断接管 |
| B6-8 | 逐笔滑点审计（JSONL） | 未实现 | 无持久化成交，broker Mock 内存 |
| B6-9 | 失效环境识别（Meta-Strategy 开关） | **部分实现** | `pkg/ai/drift/detector.go` 均值漂移 + `GetMarketRegimeTool` 调 core `detect_regime`；未接主流程、无「必亏环境→休眠」动作 |

### 2.8 第七章：AI 协同与 System One

| # | 承诺 | 判定 | 差额 |
|---|---|---|---|
| B7-1 | MCP 标准化工具（只读/隔离） | **部分实现** | agent 有 Hermes MCP 工具注册（`docs/hermes/tools-quant-backtest.yaml`、`hermes.yaml:96-99`）与闸门工具（`pkg/ai/tools/builtin/gate.go:4-24`）；但「沙箱隔离 + 预声明 Schema + 彻底隔离文件系统与生产库权限」未见强制实现 |
| B7-2 | `SKILL.md` 原子 Skill（run-backtest / diagnose-backtest） | 未实现 | 12 仓无产品化 `SKILL.md`（当前看到的 skill 是开发侧工具，不是 Tellurion 运行时能力） |
| B7-3 | 多 Agent 辩论（rationale/debate/critic）+ RAG 经验库 | **已偏离（有意）** | A 明确 non-goal「不做多 Agent 投票或 arbitrator」；未实现，合规 |
| B7-4 | System One 路由 + 校准概率加权融合 | **已偏离（有意）** | A §5.4 改为「离散选包 + 保持/防抖，不默认 `θ = ΣPθ`」，且 ADR 已判不起草；未实现，合规 |
| B7-5 | V1→V2→V3 三阶段，V3 必须样本外跑赢 V2 | **部分实现** | V1 未冻结（P1d ⏸）⇒ 三段路线的第一段就没有出口证据 |

---

## 3. as-built 复核：六处二次核对结果

| # | as-built 断言 | 代码复核 | 结论 |
|---|---|---|---|
| R1 | 异步 run 不注入 `RiskRulesProvider`，`risk_rules_hash` 落空值分支 | `tellurion:cmd/worker/main.go:74-78` 注释明写「risk rules 取数口属 analysis 装配细节，worker 今天不搬」；`:86-90` 只 `SetRiskManager` | **成立**，且是「同参复现」在异步路径的真实缺口 |
| R2 | AI explore 走同步回测、不轮询作业 | `tellurion-agent:cmd/ai/http_runner.go:92-101`：非 completed 或 `Result==nil` 直接报「没有可用结果」 | **成立** |
| R3 | UI 有溯源面板与环境失败列 | `tellurion-ui:web/src/components/backtest/ProvenancePanel.vue`、`web/src/components/review/VerdictBars.vue` 存在 | **成立** |
| R4 | 编排只派活、不解释结果 | orchestration 只有 jobs/parents/replays/walk_forward/artifacts/evidence 与 worker 面，无指标计算 | **成立** |
| R5 | 结果面明细不是独立表 | `run.backtest_results.result` JSONB；`GET /{id}/trades`/`/equity` 切数组 | **成立** |
| R6 | 默认栈异步 503（`ORCHESTRATION_URL` 缺省为空） | `handlers_backtest.go` 异步分支 `tasks == nil` 即 503；as-built D5 已订正 compose 注释 | **成立** |

**as-built 的两处不完备（不是错误，补齐以免读者误判）**：
1. §1.2 表把编排仓的表列为 `backtest_jobs / run_artifacts / batch_runs / walk_forward_reports`，代码还有 `parent_jobs` / `run_evidence` / `evidence_attempts` / `worker_registry`（`internal/pgstore/pgstore_test.go:63`）。这四张表承载了「重放」与「相关性证据」，是 v2 的关键面，漏列会低估编排能力。
2. §1.7「编排任务面 + 租约 + 证据 已落地」未点名重放，而重放（P1a②）恰恰是已通过的门禁腿，值得单列。

---

## 4. 结论

**一句话**：**主链路的「可复现」这一半是真做到了，愿景的「可信 → 冻结 → 监控」这一半还没有出口证据。**

**已经达成的部分（可以对外说成立）**
1. **可复现性四腿全部有证**：provenance 可读、同输入重放逐位一致、`visible_at` 未来数据反例不可见、拒绝时零报送。这不是文案，是带破坏验证与真栈复跑的证据链。
2. **真相边界干净**：core / orchestration / data / agent 各持其表，契约仓有形状护栏，因子不被缓存写者污染，analytics 明确不在主链。这是 12 仓拆分最成功的一点。
3. **引擎可信度有第三方对拍**：W7 对齐门 bh + quarterly 双腿 exit 0，六个指标与 NautilusTrader 的相对差 ≤0.2%（Sharpe 绝对差 ≤0.05），两次运行数字逐位相同。
4. **5+1 验证器是真的**：六维（统计/经济/稳健/偏差/冗余/因果）落地并接入探索循环，未评估维度进 `Unassessed`，失败与重试计入试验数——这恰好对应 A §5.3 的要求。

**没有达成的部分（缺口按性质分三类，见 §5）**

**判定总表（A 拆出 53 条可判定承诺）**：已实现 28 · 部分实现 11 · 未实现 8（其中 6 条属「目标自己写明未触发」）· 门禁未覆盖/未触发 6 · 无「已偏离」——A 里没有一条代码走了别的路，偏离全部出现在 B（白皮书）侧。

---

## 5. 差距分级与建议

### 5.1 阻断 vision（不修则 vision 无法成立）

| # | 差距 | 为什么阻断 | 建议 |
|---|---|---|---|
| G1 | **V1 从未冻结**（P1d ⏸，champion `status: unfrozen`） | vision 的主线是「冻结一个 V1 → 监控失效 → 可选 challenger」。没有 V1，S4/P2a/P2b 全部无对照对象，「decision-centric alpha」没有任何基线可谈 | 按 P1b → strategy 两单 → P1d 的顺序推进；不要在 V1 未冻结时启动任何 challenger 工作 |
| G2 | **`hypothesis_source` 零实现**（P1b ⏸） | 它同时卡住 S2 出口与 P1b，是单点最长阻塞链；且它本身是「因子必须有因果来源」这一 vision 核心主张的唯一机器判据 | 优先落 `AGENT-S2-HYPOTHESIS-SOURCE`（已立单），用一条 `factor → source` 的强校验 + 拒绝无来源因子进入验证链 |
| G3 | **P0a 未覆盖**（无 100 次无人干预证据） | 它是「回路真的能自己跑」的唯一证据；没有它，上面所有单点能力都只是被人工串起来的 | 先解决隔离全栈 + LLM 配额；这是纯执行问题，不是设计问题 |
| G4 | **数据宽度约为愿景的一半，且无粗筛** | S3「策略宽度」与 P1c「相关性 <0.5」都需要新策略，新策略需要新数据/新因子；当前只有 12 个因子名册、单一上游（Tushare），宽度无从产生 | 按 P1c 的**真实需要**逐项补（先两融/解禁/估值分位这类高性价比项），不要照白皮书 24 项一次铺开 |

### 5.2 削弱能力（能跑，但结论强度不够）

| # | 差距 | 影响 | 建议 |
|---|---|---|---|
| G5 | 异步路径 `risk_rules_hash` 为空（worker 不注 `RiskRulesProvider`） | 同步/异步两条路的溯源不对称；异步 run 无法参与「同参复现」判定 | 装配期把 `RiskRulesProvider` 搬进 worker（与 analysis 同一份 `LoadRiskPolicy`）；这是一处装配改动，成本最低、收益最直接 |
| G6 | 风控只有 4 类规则、`CheckOrder` 无制度规则、无组合级熔断执行方 | 「执行防火墙」只兑现到仓位/止损/止盈；vision 的「一票否决」在制度与账户层面不成立 | 真要往真钱走之前补；按 §8 现在**不该**提前做，但应在台账写成「真钱前置」而不是「已具备」 |
| G7 | broker 订单/成交/持仓不持久化 | 事后审计（滑点、Meta-Strategy、对账）全链路为零 | 同上，归真钱工程；当前文档已如实标注「目标表未建」，保持即可 |
| G8 | 无 Parquet/TimescaleDB 双轨 | 研发态与生产态共用 PG，「零 DDL 摩擦」和「生产态超表性能」都未兑现 | 若 S3 的因子海选确实需要，再评估；不要为对齐白皮书而引入第二套存储 |
| G9 | 回测撮合是固定滑点，无 tick size、无 T+1 交收约束、无非线性冲击 | 结论对「高频/大资金」不成立（对日频中小资金影响可控） | 在 SPEC 中把这三项写成显式的「未建模」清单，避免读者把回测数字当实盘可复制 |
| G10 | agent 鉴权两态 + compose 写死 `AUTH_INSECURE=true` | 「MCP 不是安全边界」的自述与实际强度不符 | 让 agent 与 core 对齐三态；把 `AUTH_INSECURE` 从 compose 默认值改为显式 profile |
| G11 | 重放确定性只在 3 只票池 + 指定用例成立 | 「同参复现」不宜外推到大池/多因子 | 把大池（如 300 只 × 20 日）纳入重放用例；台账已收窄结论，代码侧补用例即可 |

### 5.3 只是表述差异（不是缺陷，但会误导读文件的人）

| # | 差异 | 处置建议 |
|---|---|---|
| D1 | 「因子登记即参与计算」——库里账本不驱动计算 | as-built 已写清；建议在 `docs/SPEC.md` 与 UI 因子页各加一句，避免读者把 `factor_registrations` 当执行真相 |
| D2 | analytics 零接线（目标 §4 明说「不接管」） | 保持；在 `SERVICE-INDEX` 标注 `impact:none` 已足够 |
| D3 | broker 读面无 token（端口隔离） | 保持，但应在 broker `SERVICE.md` 明写「读面无鉴权 = 已知取舍」，不要留成沉默事实 |
| D4 | 无 HMM/Hawkes/TSFM、无多 Agent 投票、无连续概率融合 | 目标已显式改判；建议在白皮书归档页顶部把「已放弃项清单」列出来，一次说清，减少重复解释 |
| D5 | 白皮书「100x」「毫秒级」等数字 | 目标 §1 已禁引；保持 |
| D6 | **门禁顺序偏离**：P1a 在 P0a 之前全部 ✅ | 这不是表述问题而是流程事实。建议在 `core/docs/TASKS.md` 门禁表加一行「2026-11-30 顺序偏离记录：P1a 四腿独立取证先于 P0a 完成，未使用后续阶段成果倒灌；P0a 仍为 ⏸」，把偏离变成可审计的裁决，而不是留给读者发现 |
| D7 | ROADMAP「S1 进行中」vs 台账「P1a 全绿」 | 两者不矛盾（S1 出口是 100 次无人干预），但读者容易混淆；建议 ROADMAP 的 S1 行加一句「v2 门禁 P1a 四腿已单独取证，不改变 S1 未达成」 |

---

## 6. 证据索引

| 主题 | 位置 |
|---|---|
| 目标架构 | `tellurion-docs:docs/design/v2-0-target-architecture.md` |
| 白皮书（归档） | `tellurion-docs:docs/archive/v2-0-target-design-whitepaper.md` |
| as-built | `tellurion-docs:docs/design/v2-0-as-built-architecture.md` |
| 门禁状态与施工记录 | `tellurion:docs/TASKS.md:278-538`（含 P1a 五单、P1c、P1d-A、P2a-A） |
| S1 出口与阶段状态 | `tellurion-docs:docs/ROADMAP.md:14-49` |
| ADR-042（快照/粗筛边界） | `tellurion-docs:docs/adr/adr-042-readonly-snapshot-and-coarse-screening-boundary.md` |
| ADR-043（读面不承载版本状态） | `tellurion-docs:docs/adr/adr-043*.md` |
| 5+1 验证器 | `tellurion-agent:pkg/ai/validation/aggregate.go:11-339`；`pkg/ai/loop/loop.go:342-358` |
| 漂移检测 | `tellurion-agent:pkg/ai/drift/detector.go:12-123` |
| 风控规则与策略 | `tellurion:pkg/risk/policy.go:36-130`；`pkg/risk/checkorder.go:144-213`；`pkg/risk/regime.go:17-143` |
| 报送前风控挂点 | `tellurion:pkg/trading/interfaces.go:90-141` |
| 引擎撮合与制度 | `tellurion:pkg/backtest/engine.go:34-56,1260-1515` |
| 回测/实盘隔离护栏 | `tellurion:internal/repoguard/backtest_live_isolation_test.go` |
| 重放 | `tellurion-orchestration:internal/replay/service.go`；`internal/queue/ddl.go:182-189` |
| WFA | `tellurion:cmd/analysis/handlers_walkforward.go`；`tellurion-orchestration:internal/queue/ddl.go:102-120` |
| 分析能力 | `tellurion-analytics:internal/analysis/{metrics,rolling,montecarlo}.go` |
| 数据表与 PIT | `tellurion-data:internal/schema/{schema,visible_at}.go`；`internal/serving/version.go` |
| 因子名册 | `tellurion-contracts:domain/factor.go:31-87` |
| 契约形状护栏 | `tellurion-contracts:tools/check_contract_shape/main.go:67-71` |
| 真栈对拍 | `tellurion:reports/test-2026-11-30/summary.md`（W7.1 bh/quarterly，指标相对差 ≤0.2%） |
| broker 边界 | `tellurion-broker:cmd/brokergateway/main.go:98-111`；`docs/db-schema.md:81-83` |
