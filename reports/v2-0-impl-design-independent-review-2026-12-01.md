# V2.0 实现设计 · 独立复核报告（commit 801c5e3）

- **日期**：2026-12-01
- **被审对象**：`tellurion-docs/docs/design/v2-0-implementation-design.md`（140KB / 1114 行，commit `801c5e3`）
- **交叉对象**：`v2-0-high-level-design.md`、ADR-044~049、12 仓当前工作树
- **本轮性质**：独立复核，**不采信文档自带自检结论**；只审查、不改设计文件、未改任何代码
- **执行约束**：按未受信工作区要求，本轮**未执行 `go build/vet/test`**（这些会编译并运行仓库代码）。所有"包/文件/行号/脚本/产物"均以静态取证核对（`git grep -n`、`Test-Path`、目录枚举、`package.json` 解析）。需要环境的验收项按"卡在哪"如实标注，不谎报跑通。

---

## 0. 结论（一句话）

**不能据此全量派单开工。** W0/W1 的现状取证与落点已可信、可分派，但 W2 起存在 **1 条反向依赖 + 15 个条目无波次 + 5 处波次冲突**，且 **9 条统计类验收只有报告无门禁**（与文档 §4.2 自检"均落报告+门禁"直接矛盾）——这四类不修，W2 之后的派单会排不出序或"绿但不可信"。

### 按严重度排序的缺口（还差哪几条）

| 级别 | 编号 | 缺口 | 证据 |
|---|---|---|---|
| **高** | H1 | **15 个 `I-` 条目无任何波次**（§0.3 mermaid 与 §2.2 施工单都不含）：`V-31.P3–P6`(4)、`V-32.P3–P6`(4)、`V-29.P2/P3/P5/P6`(4)、`V-03.P3–P5`(3)。V-31/V-32 的整条风险执行面后半段因此无法排序派单。 | §0.3 中 W2 label 只到 `V-31.P1/P2`、`V-32.P1/P2`；§2.2 W2 串行组未列 V-31/V-32 的 P3~P6；但各节却写"W2 做 P3~P6" |
| **高** | H2 | **反向跨波次依赖**：`I-V17.P1(W3) → I-V36.P5(W2)`（V-36.P5 的 ACK 落 `pkg/ledger/ack.go`，依赖 W3 才建的账本，却被排在 W2）。 | V-36 节"依赖（DAG）：`I-V17.P1 → I-V36.P5`"，而 §0.3 把 V-36 整体放 W2、V-17 整体放 W3 |
| **高** | H3 | **9 条统计类验收只有报告产物、无门禁命令**：`E-V05-2`、`E-V05-3`、`E-V14-2`、`E-V24-1`、`E-V24-4`、`E-V26-3`、`E-V37-2`、`E-V37-3`、`E-V44-1`（均被 §4.2 列入"统计类判据"，声称"报告+门禁"，实测命令里无 `+门禁`/无 `go test` 守卫）。 | 见 §4.3 表；与 §4.2 第 3 条自检冲突（详见 §6） |
| **中** | M1 | **5 处波次冲突**（同一条目被两个波次同时覆盖）：`V-05.P3`（图 W1 整体 + 图 W4 显式 + 文本"排 W3"）、`V-30.P3–P6`（图 W0 整体 + 图 W2 显式）、`V-23.P3–P6`（图 W0 整体 + 施工表 W2）、`V-09.P1–P6`（图 W3 + 施工表 W2 + 文本"W2/W3"）、`V-33.P2`（图 W2 整体 + 施工表 W0"只升读者"）。 | §0.3 label 用"整体 V-xx"覆盖了实际跨波次的点 |
| **中** | M2 | **§2.2 施工单漏项**：W0 未列 `V-30.P1/P2`；W2 未列 `V-31.P3–P6`、`V-32.P3–P6`，与各节自述不符。 | §2.2 表 |
| **中** | M3 | **现状表述失真（不影响主结论，但违反"可取证"自检）**：①`pkg/conformance` 写"已存在但为空"，实测含真实 `conformance_test.go`；②`pkg/eventstore` 写"只有 interfaces.go/schema.go"，实测另有 3 个测试文件；③`market_impact.go` 冲击公式实际在第 47 行（第 39 行是函数声明）。 | 见 §3 |
| **低** | L1 | 表 0-3 第 4 行箭头方向与 §2.1 边表相反：表写 `I-V12.P4 → I-V22.P1`，边表是 `I-V22.P1 → I-V12.P4`（"撮合调用唯一规则集"）。 | 表 0-3 vs §2.1 |
| **低** | L2 | §0.2 规则 1"一个 `I-` 行只表达一个处置"被违例：19 行用复合状态（`改造+新建`/`新建+改造`/`复用+改造` 等），另 6 行用 `新建（P1 文件上追加）`/`新建（V-33.P1 文件上追加）`。 | 状态分布统计 |
| **低** | L3 | §1 与 §3 的验收测试名不一致：如 `E-V01-1` 用 `TestDecisionCoverage`，而 `I-V01.P1/P2` 写 `TestDecisionRecord`/`TestLedgerAppendOnly`；`E-V19-3` 用 `TestMissingSemantics`，`I-V19.P2` 写 `TestFeatureMap`。派单时"该建哪个测试名"有歧义。 | §1 vs §3 |
| **低** | L4 | 11 条 `[X]`（e2e）仅 `E-V02-2` 逐行标"建成前未覆盖"，其余 10 条靠 §0.3/§4.3 全局说明。 | §3 |
| **低** | L5 | `check_design_trace.py` 只验结构（计数/行格式），**不验路径存在、测试名、产物落点**；其 PASS 不能替代本复核。 | 读工具源码 |

---

## 1. 审查方法与取证基线

| 手段 | 用途 |
|---|---|
| `python tools/check_design_trace.py` | 复跑文档自带追溯工具（结构计数） |
| 自写脚本（临时目录） | 抽 §2.1 边表 + 各节依赖行建图做拓扑/环检测；抽 §0.3/§2.2 波次归属；统计 §3 每条命令的目标包 |
| `git -C <repo> grep -n` / `Test-Path` / 目录枚举 | 逐条对 12 仓工作树核对"现状列"的路径、行号、包存在/不存在 |
| `Get-Content web/package.json` | 核对前端真实脚本名 |

- 文档结构实测：`I-` 行 **259**（与高层 `V-xx.Pn` 259 一一对应）；`E-` 行 **154**；类型分布 `T=90 / R=43 / X=11 / Q=1 / A=3 / —=6`（合计 154）。
- 状态分布：`改造 129 / 新建 85 / 挂起 12 / 复用 8 / 复合状态 19 / "P1文件上追加" 6`。

---

## 2. 验证 1 · 现状列抽样回代码（53 条，覆盖 W0–W5 与全部反例）

> 判定口径：`[复用]/[改造]` 必须"路径真实存在且行号/符号对得上"；`[新建]` 必须"包/文件真的不存在"。抽样 53 条，**结论：现状列可信，逐条属实**（仅 3 处措辞/行号失真，见 M3）。

| 波次 | I-条目 | 声称状态 | 落点（仓:路径） | 实测 | 判定 |
|---|---|---|---|---|---|
| W0 | I-V01.P1 | 新建 | core:pkg/decision/model.go | `pkg/decision` 不存在 | 属实 |
| W0 | I-V01.P2 | 新建 | core:pkg/decision/ledger.go；OrderRecord 增 DecisionID | `order_store.go:22 type OrderRecord` 无任何 `Decision*` 字段 | 属实 |
| W0 | I-V02.P1 | 改造 | kit:auth/service_token.go；core:cmd/analysis/route_policy.go | 二者均存在 | 属实 |
| W0 | I-V02.P2 | 新建 | contracts:domain/intent.go | 不存在 | 属实 |
| W0 | I-V03.P1 | 改造 | core:pkg/strategy（不建 pkg/strategy/kernel） | `pkg/strategy` 存在；`pkg/strategy/kernel` 不存在 | 属实 |
| W0 | I-V03.P3 | 复用 | strategy:internal/asset/hash.go | `VersionHash:41`、`ArtifactHash:68`（精确命中） | 属实 |
| W0 | I-V10.P1 | 新建 | core:pkg/state/model.go | `pkg/state` 不存在 | 属实 |
| W0 | I-V18.P1 | 改造+新建 | contracts:domain/market/event.go + domain/feature.go | 目录在、两文件均不存在 | 属实 |
| W0 | I-V19.P1 | 新建 | contracts:domain/feature.go | 不存在 | 属实 |
| W0 | I-V23.P1 | 改造 | data:internal/schema/visible_at.go | `GateClass` 在 `:104`（类型定义） | 属实 |
| W0 | I-V28.P1 | 改造 | contracts:domain/market/marketbar.go（包内新增） | 目录在、`marketbar.go` 不存在 | 属实 |
| W0 | I-V29.P1 | 改造 | contracts:run/run.go | 存在 | 属实 |
| W0 | I-V33.P2 | 改造 | contracts:risk/snapshot.go | 存在；`RuleType` 恰 4 类且注释"冻结"（约 :54–63） | 属实 |
| W1 | I-V04.P1 | 新建 | data:internal/lake | 不存在 | 属实 |
| W1 | I-V04.P2 | 新建 | data:internal/timescale | 不存在 | 属实 |
| W1 | I-V04.P3 | 改造 | core:pkg/expression 从定义编译 | `parser/ast/evaluator/registry/operators/derive.go` 全在 | 属实 |
| W1 | I-V05.P1 | 新建 | data:internal/catalog | 不存在 | 属实 |
| W1 | I-V16.P1 | 新建 | data:internal/schema/contract.go | 不存在 | 属实 |
| W1 | I-V21.P2 | 改造 | data:internal/serving/export.go | 存在；仅 `exportFormatJSON`（无 CSV 口径） | 属实 |
| W1 | I-V31.P1 | 改造+新建 | data:internal/ingest/declarations_governance.go | 不存在 | 属实 |
| W1 | I-V31.P2 | 新建 | risk:internal/rule/blacklist.go；contracts 增 governance_blacklist | `internal/rule` 在、`blacklist.go` 不存在 | 属实 |
| W1 | I-V44.P1 | 新建 | data:internal/lake | 不存在 | 属实 |
| W2 | I-V09.P1 | 改造 | core:pkg/expression/{parser,ast}.go | 存在 | 属实 |
| W2 | I-V12.P1 | 新建 | contracts:engine/event.go + core:pkg/event | `engine/event.go` 不存在（`engine/runspec.go` 在）；`pkg/event` 不存在；core 内 4 类事件名 **0 命中** | 属实 |
| W2 | I-V12.P2 | 新建 | core:pkg/event/{clock,queue}.go | `pkg/event` 不存在 | 属实 |
| W2 | I-V12.P3 | 复用+改造 | core:pkg/backtest/tracker | `pkg/backtest/tracker` 存在（T+1 test 在） | 属实 |
| W2 | I-V20.P1 | 改造 | 迁移 engine/factor_derive/run_context 的 z-score | zscore 共 22 处命中，含 `engine.go(factor zscore)`、`factor_derive.go`、`run_context.go`、`analysisartifact/builder.go:110/134/300`、`cache/factor_cache.go:11` | 属实 |
| W2 | I-V22.P2 | 复用 | core:pkg/settlement + tracker | `settlement.go` `IsFlat:23`/`RollOver:36`/`SellableQty:48`（精确） | 属实 |
| W2 | I-V22.P3 | 复用+改造 | core:pkg/execution/cost.go | `SlippagePrice:86`、`Commission:139`（精确） | 属实 |
| W2 | I-V22.P4 | 复用+改造 | core:pkg/marketimpact | `return m.Sigma*math.Sqrt(orderQty/adv)*lf` 在 :47；`adv<=0 return 0` 在 :40–41（确为不变量缺口） | 属实（行号 47≠39，M3） |
| W2 | I-V23.P3 | 改造 | data:internal/store/{bars,availability}.go | 两文件均存在 | 属实 |
| W2 | I-V30.P3 | 改造 | data:internal/evidence/pit_audit.go | 不存在 | 属实 |
| W2 | I-V33.P1 | 新建 | core:pkg/risk/clipper.go | `pkg/risk` 在、`clipper.go` 不存在 | 属实 |
| W2 | I-V36.P5 | 新建 | core:pkg/ledger/ack.go | `pkg/ledger` 不存在 | 属实 |
| W3 | I-V11.P1 | 改造 | core:pkg/mining/pipeline.go | 存在 | 属实 |
| W3 | I-V13.P1 | 改造 | core:pkg/mining/lifecycle.go | `pkg/mining` 在、`lifecycle.go` 不存在 | 属实 |
| W3 | I-V17.P1 | 新建 | core:pkg/ledger/model.go | `pkg/ledger` 不存在 | 属实 |
| W3 | I-V19.P3 | 改造 | core:pkg/mining 记账本；pkg/feature/catalog.go 只读 | 主仓 `pkg/mining` 在（状态取主仓，成立） | 属实 |
| W3 | I-V24.P1 | 新建 | analytics:internal/analysis/plateau.go | 不存在 | 属实 |
| W3 | I-V27.P1 | 复用 | core:pkg/backtest/walkforward | 存在 | 属实 |
| W3 | I-V37.P1 | 新建 | analytics:internal/analysis/tca.go | 不存在 | 属实 |
| W3 | I-V43.P1 | 新建+改造 | core:internal/champion/stage_gate.go | `champion.go` 在、`stage_gate.go` 不存在 | 属实 |
| W4 | I-V06.P1 | 新建 | kit:statistics/process | 不存在 | 属实 |
| W4 | I-V06.P3 | 改造 | core:pkg/risk/regime.go | 存在（MA+波动） | 属实 |
| W4 | I-V08.P2 | 新建 | kit:statistics/process/hmm.go | 不存在 | 属实 |
| W4 | I-V08.P3 | 改造 | core:pkg/risk/regime_filter.go（新增文件，包已存在） | `pkg/risk` 在、`regime_filter.go` 不存在 | 属实 |
| W4 | I-V14.P1 | 新建 | analytics:internal/analysis/stress/bootstrap.go | `stress/` 不存在 | 属实 |
| W4 | I-V38.P1 | 改造 | core:pkg/risk/regime.go | 存在 | 属实 |
| W5 | I-V39.P1 | 新建 | agent:pkg/ai/mcp | 不存在 | 属实 |
| W5 | I-V40.P1 | 新建 | agent:pkg/ai/skill | 不存在 | 属实 |
| W5 | I-V41.P1 | 新建 | agent:pkg/ai/debate | 不存在 | 属实 |
| W5 | I-V42.P1 | 新建 | core:pkg/router | 不存在 | 属实 |
| W5 | I-V43.P2 | 新建 | strategy:internal/asset/v2_gate.go | `internal/asset` 在、`v2_gate.go` 不存在 | 属实 |

**关键锚点交叉核对（全部精确命中）**：`engine.go:1271 for i,date:=range tradingDays`；`settlement.go 23/36/48`；`cost.go 86/139`；`performance.go 119/163/237 CalculateMaxDrawdown/Sharpe/Calmar`；`checkorder.go:149 CheckOrder`；`policy.go:106 PolicyFromSnapshot`；`champion.go:34/38 StatusUnfrozen`；`registration_book.go:31 type RegistrationBook`；`governance.go 50/114 DetectOverfit/ValidateOutOfSample`；`ackstore/ddl.go:24 broker.order_acks`；`strategy/asset/hash.go 41/68`；`agent/tools/sideeffect.go:13 type SideEffect`；`kit/sandbox/runner/runner.go:61 ❌ Network egress isolation`；`data/serving/version.go:37 DataVersion`、`dataset.go:112 snapshotInput`、`visible_at.go:104 GateClass`、`evidence.go:88 CanonicalHash`；`analytics attribution/metrics/stats/sensitivity/montecarlo/benchmark/report` 各锚点均在。

---

## 3. 验证 2 · 波次无环与边表一致性

### 3.1 无环性（脚本实测）

- §0.3 mermaid 波次图边：`W0→W1, W0→W2, W1→W2, W2→W3, W1→W3, W3→W4, W3→W5, W4→W5` —— 全部沿波次号正向，**波次图层无环**。
- §2.1 边表展开为 **46 条有向边**，DFS 环检测：**0 个环**；拓扑排序可达 **259/259** 节点（=无环）。
- 叠加各节"依赖（DAG）"行（119 条附加边）后：**仍 0 环**。

### 3.2 七个破环项（表 0-3）逐条核验

| 原环 | 要求的正向边 | 反向边是否出现 | 结论 |
|---|---|---|---|
| V-01↔V-17 | `V01.P1/P2→V17.P1`（边表）+`V17.P1→V01.P3/4/5`（节依赖） | 无 | 已破 |
| V-17↔V-22 | `V22.P1/P2/P3/P5→V17.P1`、`V17.P1→V37.P1→V22.P4/P6` | 无 | 已破 |
| V-06↔V-08 | `V06.P1/P2→V08.P2`、`V08.P3/P4→V06.P3` | 无 | 已破 |
| V-12→V-22→V-17→V-22 | `V22.P1→V12.P4`（边表）`V22.*→V17.P1` | 无（表 0-3 行 4 箭头方向写反，L1） | 已破 |
| V-35↔V-42 | `V35.*→V42.P4` | 无 `V42→V35` | 已破 |
| V-39↔V-40 | `V40.P1/P2→V39.P1` | 无 `V39→V40` | 已破 |
| V-42↔V-43 | `V42.P1~P3→V43.P2→V42.P6` | 无 `V43.P2→V42.P1~P3` | 已破 |

**"禁止出现的边"六项反查：全部未出现**（V17↔V01、V22↔V17、V06↔V08 双向均空；V42→V35、V39→V40、V43.P2→V42.P1~P3 均空）。

### 3.3 边表 vs mermaid 一致性（问题所在）

- §2.1 的 46 条边按波次号逐条比对：**44 条正向**，**2 条被判"非正向"**：
  1. `I-V28.P2(W0) → I-V29.P1`：`V-29` 在任何 mermaid label 里都不存在（波次缺失，H1）。
  2. `I-V05.P1(W1) → I-V19.P3`：因 W0 label 把 `V-19` 写成"整体"，被误判"V-19.P3∈W0"，实为 W3（label 精度问题，M1 同类）。
- 各节依赖行另引出 **1 条真反向边**：`I-V17.P1(W3) → I-V36.P5(W2)`（H2）。

### 3.4 波次覆盖（派单可用性的硬指标）

- **无波次条目（mermaid 与 §2.2 均不含）共 15 条**：`V-31.P3–P6`、`V-32.P3–P6`、`V-29.P2/P3/P5/P6`、`V-03.P3–P5`。V-29.P1/P4 只在 §2.2 W0、不在 §0.3。
- **波次冲突（同一 I 落两波）5 处**：`V-05.P3`(W1+W4,+文本 W3)、`V-30.P3–P6`(W0+W2)、`V-23.P3–P6`(图 W0+表 W2)、`V-09`(图 W3+表 W2,+文本"W2/W3")、`V-33.P2`(图 W2+表 W0)。
- §2.2 施工单另有漏列：W0 缺 `V-30.P1/P2`；W2 缺 `V-31.P3–P6`、`V-32.P3–P6`。

---

## 4. 验证 3 · 验收可执行性（154 条矩阵）

> **未真跑**：受未受信工作区约束，本轮不执行 `go test`（会编译运行仓库代码）。改为核对"目标包是否真实存在 / 是否新建 / 脚本名 / 产物落点 / 门禁"，并据此区分"现在能跑"与"建成后才跑"。

### 4.1 命令目标分类（43 个唯一包）

| 类别 | 数量 | 明细 |
|---|---|---|
| 目标包**现在存在**（runnable 目标在，被测函数随任务新增） | 32 | `cmd/analysis`、`conformance`、`domain`、`internal/{analysis,asset,champion,evidence,httpapi,queue,reconcile,repoguard,rule,schema,serving,store}`、`pkg/{ai,ai/loop,aistore,backtest,backtest/tracker,conformance,execution,expression,marketdata,mining,risk,settlement,strategy,trading}`、`risk`(contracts)、`sandbox/runner`(kit) |
| 目标包**不存在（pre-build，`[新建]` 目标）** | 11 | `e2e/v2`、`internal/lake`、`pkg/ai/{mcp,skill,debate,memory}`、`pkg/decision`、`pkg/feature`、`pkg/ledger`、`pkg/state`、`statistics/process` |

- 结论：**11 个缺失包全部对应 `[新建]` 行，无"标既有却不存在"的命令**（无 prior 的伪路径类错误）。
- 但按文档 §0.2 规则 3"未建成的包不得提前给命令"，这 11 个包的命令未标"建成后"，属轻微自相矛盾（它们本质是 TDD 目标命令，可接受）。

### 4.2 脚本名 / 产物落点

- `npm run test:unit`：**作为命令已完全消失**；文中 3 次 `test:unit` 均出现在"不得写"的禁止语里（§0.5、§4.2）。UI 真实脚本为 `dev/build/preview/lint/typecheck/test/test:watch/test:coverage`（无 test:unit），与 §0.1 一致。
- `python tools/check_design_trace.py`：文中出现于 `E-V10-2`，工具**存在且跑出 PASS**。`check_doc_links.py`、`check_doc_counts.py` 也存在（虽未进矩阵）。
- 产物落点：43 条 `R` 全部指向 `reports/v2/<E-ID>/...`（输出目标，尚未生成属正常）。
- `psql`（`E-V04-3`）：需真实 hypertable 环境，属"需环境"，文档已指明证据文件。

### 4.3 统计类判据 → 报告+门禁（H3 所在）

`R` 类型共 43 条，全部有 `reports/v2/` 报告路径；但**门禁缺失 14 条**，其中 **9 条属于 §4.2 明确声称"统计类判据均落报告+门禁"的清单**：

| 只有报告、无门禁命令 | 是否在 §4.2 统计清单 |
|---|---|
| `E-V05-2`（`+CI` 非门禁）、`E-V05-3` | 是 |
| `E-V14-2` | 是 |
| `E-V24-1`、`E-V24-4` | 是 |
| `E-V26-3` | 是 |
| `E-V37-2`、`E-V37-3` | 是 |
| `E-V44-1` | 是 |
| `E-V32-4`、`E-V33-5`、`E-V42-3`、`E-V43-1`、`E-V44-4` | 否（本就不在统计清单，可接受） |

→ **§4.2 第 3 条自检"统计类…均落报告+门禁"不成立**，这 9 条仍是"报告单点"，无法自动拦截"绿但不可信"。

---

## 5. 验证 4 · 上一轮反例清单逐条回归

| 反例 | 本轮实测 | 是否真的改了 |
|---|---|---|
| `e2e/v2` | 不存在；全文按 W0 首个新建切片处理；`[X]` 类以全局"未覆盖"约束 | **已改** |
| `data/internal/{lake,timescale,catalog}` | 三者均不存在；I-V04.P1/P2、I-V05.P1 全部 `[新建]` 并给首切片/出口判据；无残留 `[改造]` | **已改** |
| `analytics/tca.go` | 不存在；I-V37.P1 `[新建]` analytics `internal/analysis/tca.go`；逐笔分解改归 core 账本（I-V17.P3 `pkg/ledger/slippage.go`）→ **与 V-17 双主已解** | **已改** |
| `pkg/feature`、`pkg/state` | 均不存在；I-V10 `[新建] pkg/state`、I-V19.P2 `[新建] pkg/feature`；明写"不得拿 `pkg/backtest/state` 冒充市场状态机" | **已改** |
| `contracts:domain/market` | 实为包目录（types/visibility/provider/frequency 均在）；文档改口"包内新增 event.go/marketbar.go"，不写伪单文件；`domain/intent.go`、`feature.go` 确不存在 | **已改** |
| T+1 / 冲击 / 成本 误判 | T+1 标 `[复用]`（settlement+tracker，行号精确）；冲击标 `[复用]`（market_impact，且指出 `adv<=0` 语义缺口）；成本标 `[复用]`（cost.go:139） | **已改** |
| z-score | 标"已存在三处，先迁移后上守卫"；实测 zscore 22 处命中（engine/factor_derive/run_context/builder/factor_cache） | **已改** |
| `npm run test:unit` | 作为命令不存在，仅在禁止语中出现 | **已改** |
| `check_design_trace.py` | 已新建、可跑、PASS（结构追溯闭合） | **已实现** |

### ADR-044~049 与高层七节重裁

- ADR-044~049 六个文件**均存在且 Status=Accepted（2026-12-01）**，标题与文档 §0.4 表 0-4 一一对应。
- 关键落点与 ADR 不打架：事件内核唯一权威→`pkg/event`、不建 `pkg/strategy/kernel`（已核 `pkg/strategy/kernel` 不存在）；因子生命周期归 `pkg/mining` 而非 strategy（I-V13）；风险规则扩三族、旧四类冻结（RuleType 恰 4 类已核）；裁剪器宿主 core `pkg/risk`（I-V33）；PIT 执行点在 data（I-V23.P3/I-V30）；TCA 逐笔归 core 账本、聚合归 analytics（I-V17/I-V37）。
- 高层 `v2-0-high-level-design.md` 存在，七节（V-12/22/33/36/39/42/44）均已重裁；`check_design_trace.py` 实测高层 E=154、实现矩阵 E=154，闭合。

---

## 6. 与文档自带自检结论的偏差（明确哪些自检不成立）

| 文档自检（§4.2） | 本轮实测 | 是否成立 |
|---|---|---|
| 1. 现状列可取证、9 类反例全部改口 | 9 类反例全部实质修复；但 `pkg/conformance`"为空"、`pkg/eventstore`"只有两文件"、`market_impact` 行号 39 三处措辞/行号失真 | **基本成立（3 处失真）** |
| 2. 波次成图、7 环破除、V1 五要素 W1~W3 | 波次图与边表无环、7 环确破；但 **15 条无波次、1 条反向边、5 处波次冲突** | **部分成立（上述缺口）** |
| 3. 统计类判据均落报告+门禁 | **9 条只有报告无门禁** | **不成立** |
| 3. 前端未出现 `test:unit` | 已无该命令 | 成立 |
| 4. ADR 不打架 | ADR 均 Accepted、落点一致 | 成立 |
| 5. 点名缺失补齐 | decision_id、三路径、mmap、24 项、批量、校准均有条目 | 成立 |
| §4.1 计数 259/259/154/154 | 工具复跑一致 | 成立 |

补充：`check_design_trace.py` 只校验"行数/格式/计数/仓前缀/E 编号"，**不校验路径真实存在、测试名、产物落点**，所以它的 `PASS` 只能证明"结构闭合"，不能替代本复核对事实层的核对。

---

## 7. 结论复述（给主任）

**这一版不能据此全量派单开工。** 需要先修：
- **高**：① 15 条无波次（尤其 V-31/V-32 的 P3–P6 整段风险执行面）；② 反向依赖 `V17.P1→V36.P5`；③ 9 条统计验收补门禁。
- **中**：④ 5 处波次冲突；⑤ §2.2 施工单漏列 V-30.P1/P2、V-31/V-32.P3–6；⑥ 3 处现状措辞/行号失真。
- **低**：⑦ 表 0-3 第 4 行箭头方向；⑧ 复合状态违反"一行一处置"；⑨ §1/§3 测试名不一致；⑩ X 类逐行未标注；⑪ 自检工具只验结构。

修完上述高/中项后，本设计的**现状取证层（最难的一层）已可信任**，具备派单基础；现状不再是主要风险，风险转移到"波次排序"与"统计验收是否带门禁"这两处。

---

## 附 A · 复跑方式（命令可重放）

```powershell
# 结构追溯（文档自带，仅结构）
python tellurion-docs/tools/check_design_trace.py

# 本报告用的独立核对（示意；临时脚本已用于本轮，未入库）
# 1) 259/154 计数、状态分布、46 边拓扑/环检测
# 2) §2.1 边表 vs §0.3 mermaid 波次正向性
# 3) §3 每条 go test 目标包的存在性
# 4) 反例路径/行号 git grep -n 核对
```

## 附 B · 实测命令输出摘要

```
高层 V 点：259；实现 I 点：259；E 判据：154；矩阵行：154 ; I 行：259 ; PASS
[2.1 ONLY] cycles: 0 ; topo reached 259/259
[2.1 + section-deps] cycles: 0
4 类事件名 core 命中: 0 ; OrderRecord 含 Decision*: 0
pkg/{router,decision,ledger,event,state,feature} : 全不存在
contracts RuleType: position_sizing/stop_loss/regime/take_profit (4, 冻结)
kit/sandbox/runner/runner.go:61: ❌ Network egress isolation ...
go test 唯一包 43 个：现存在 32，pre-build 11
R 类型 43：报告中缺门禁 14，其中属 §4.2 统计清单 9 条
```
