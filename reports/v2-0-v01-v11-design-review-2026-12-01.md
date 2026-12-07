# V2.0 设计链审查报告：V-01 ~ V-11 段（双向）

- 审查对象：`tellurion-docs/docs/design/` 下 `v2-0-vision-register.md`、`v2-0-high-level-design.md`、`v2-0-implementation-design.md`
- 审查范围：V-01 ~ V-11（11 条 vision、11 节高层设计、66 个 `I-Vxx.Pn` 实现条目）
- 审查日期：2026-12-01
- 审查性质：只读审查，未修改任何设计文件
- 结论口径：每条给「上→下」与「下→上」两个方向的分级，再给整段结论

---

## 0. 方法与机器可复核的验证结果

### 0.1 做的事

1. 通读三份文档全文（vision 694 行 / HL 1041 行 / impl 770 行）。
2. 用脚本复核编号追溯：HL 去重 `V-xx.Pn` 与 impl 去重 `I-Vxx.Pn` 各 **259** 条，交集缺失 **0**、多余 **0**；HL 与 impl 各 **44** 个 `### V-xx` 节；vision 44 条主承诺五段齐全。文档 §3 自检声明属实（`v2-0-implementation-design.md:749-757`）。
3. 逐条核对 impl 引用的仓/包/文件/命令是否真实存在（12 仓目录、`go.mod`、包内文件名、`package.json`、`tools/`）。
4. 读取 as-built 关键文件，核对 impl §0.3「现状」列的事实性（`pkg/kernel`、`pkg/expression/registry.go`、`pkg/settlement`、`pkg/marketimpact`、`pkg/execution`、`pkg/mining`、`internal/champion`、`contracts/domain`、`tellurion-data/internal/*`、`tellurion-risk/internal/rule`、`tellurion-ui/web/package.json`）。
5. 跑基线构建：`cd tellurion && go build ./...` → **exit 0**（当前 core 可编译，验收命令的起点成立）。

### 0.2 事实核对表（与 impl §0.3「现状」列对账）

| impl 声称 | 实测 | 判定 |
|---|---|---|
| data「仅 25 张 PG 表」 | `internal/**` 中 `CREATE TABLE` 去重 **26** 张（`market.*` 22 + `ingest.*` 4） | 偏差 1 张，低 |
| data「无 arrow/parquet/timescale 依赖」 | `go.mod` 仅 `pgx` 命中，无 arrow/parquet/timescale | 属实 |
| broker「唯一表 broker.order_acks」 | 仅 `internal/ackstore/ddl.go` 建表 | 属实 |
| risk「仅 4 类规则」 | `internal/rule/model.go` 只有 PositionSizing/StopLoss/Regime/TakeProfit | 属实 |
| `internal/champion` 明写 `status: unfrozen` | `champion.go:38 StatusUnfrozen` | 属实 |
| agent「5+1 验证器与 drift 已实装」 | `pkg/ai/validation`、`pkg/ai/validator`、`pkg/ai/drift` 均在 | 属实 |
| analytics「只有 MC/敏感性/归因，无 TSFM」 | 有 montecarlo/sensitivity/attribution/benchmark/report/stats，无 tsfm | 属实 |
| 「12 仓无产品化 SKILL.md」 | 深度 3 内未搜到 `SKILL.md` | 属实（未做全深度） |
| V-22「旧目标只实现涨跌停/停牌/固定滑点，本文补齐 tick/T+1/税费/非线性冲击」 | `pkg/settlement/settlement.go` 已有 T+1 共享原语；`pkg/marketimpact` 已是平方根冲击模型；`pkg/execution/cost.go` 已是回测/paper 共用成本核 | **不属实**，见 H-04 |
| V-03「无共享内核」 | `pkg/kernel` 已存在（Module/Kernel 装配 + `Clock()/Bus()/Store()` 注入点） | **不完整**，见 H-05 |
| V-01.P2「`pkg/storage` DDL `quant.decision_ledger`」 | `pkg/storage` 内 `quant.` 引用 155 处、schema 存在；但无 `decision_ledger` | 可新建，前提成立 |
| ADR 编号 `adr-044-contract-data-model.md` | docs 仓 ADR 现有最大为 `adr-043` | 编号可用 |

---

## 1. 总体结论

**这套设计链在"形式纪律"上是本项目目前最好的一版，在"可施工性"上仍然不成立。**

- 上→下：11 条中 **2 条扎实**（V-03、V-09）、**4 条基本扎实但有结构性含糊**（V-04、V-05、V-08、V-11）、**5 条不扎实**（V-01、V-02、V-06、V-07、V-10）。主要病因不是"把原话换个说法"——每条都给出了 `Pn` 级要点、契约名、不变量、失败模式，这层是真诚的；病因是**判据的可观测形态与实现层给出的验收形态不匹配**（见 H-01），以及**若干条 vision 判据在实现层根本没有执行点**（H-02）。
- 下→上：66 个条目里，**落在既有包上做改造的条目现实性高**（`pkg/expression`、`pkg/mining`、`pkg/settlement`、`pkg/marketimpact`、`pkg/execution`、`strategy/internal/asset`、`orch/internal/queue`、`contracts/domain`），**全部"新建"条目里有一半依赖一个尚不存在的基础设施层**（`pkg/state`、`pkg/feature`、`FeatureMap`、`e2e/v2` 测试床），而该层没有独立切片与出口判据（H-03）。
- 组合 → 高层 → vision：11 条**能组合出"V1 可运行基线 + 研究闭环前 1/3"的能力骨架**，但**没有一条产出 vision 要求的样本外证据**；V1（V-44）作为"地基"被排在 W5 尾部，与"V1 是唯一默认基线"自相矛盾（H-06）。

计分卡：

| V | 高层是否真回答 vision | 实现是否真落高层 | 段落判级 |
|---|---|---|---|
| V-01 决策中心化 | 基本（完整率口径含糊） | **否**（不变量无执行点） | 不扎实 |
| V-02 控制面隔离 | 基本（缺机制层） | **否**（三路径只覆盖 1） | 不扎实 |
| V-03 代码同构 | **是** | 基本（命名/注入点冲突） | 扎实 |
| V-04 存储隔离 | 基本（mmap 未落） | 基本（ADR 门禁缺） | 基本扎实 |
| V-05 二八数据 | 基本 | 基本（矩阵产物缺） | 基本扎实 |
| V-06 四过程 | 基本 | **否**（报告判据缺、消费点错位） | 不扎实 |
| V-07 Hawkes | **是** | 基本（数据源前置未标挂起） | 不扎实（前置） |
| V-08 HMM | 基本 | 基本（审批链缺） | 基本扎实 |
| V-09 DSL | **是** | **是**（与既有代码高度吻合） | 扎实 |
| V-10 状态机 | 基本 | **否**（波次顺序倒置） | 不扎实 |
| V-11 海选 | **是** | **否**（与既有 Admit 冲突） | 不扎实 |

---

## 2. 上→下：逐条判定

> 每条给三问：① 高层是否真回答了 vision 的要求（而非换说法）② 实现是否把高层落到仓/包/接口/数据结构、失败降级、可执行验收 ③ 结论与问题分级。

### V-01 · 决策中心化 —— 不扎实（高）

**vision 要什么**（`v2-0-vision-register.md:105-112`）：最小可审计单位是决策；每笔订单可还原 `信息集→假设→参数/状态→动作→结果`，字段完整率 100%；同冻结输入重放逐位一致；样本外扣费风险调整证据。

**上→下（高层）**：`v2-0-high-level-design.md:113-121` 给了 `DecisionRecord` 全字段、追加写账本、生命周期六态、目标函数口径（复合收益/Calmar/DSR/PBO）、按决策类型归因、亏损复盘接 V-37/V-38。这不是换说法，是把 vision 抽象落成结构。**含糊处**：判据 1 的"字段完整率 100%"没有定义度量口径（分母是订单数还是决策数、由谁统计、缺字段时是拒绝还是记未评估），而这条正是 E-V01-1 的全部内容。→ 基本扎实。

**下→上（实现）**：`v2-0-implementation-design.md:84-88` 落在 `core:pkg/decision/*` + `pkg/storage` 的 `quant.decision_ledger` + analytics `pbo.go`。**断点**：
1. 高层不变量「无 `decision_id` 的订单必须被拒」（`v2-0-high-level-design.md:120`）在 66 个条目中**没有执行点**——`I-V01.P2` 只写"写失败→拒绝订单"，那是账本不可用，不是"订单缺外键"。E-V01-1「决策覆盖率 100%」因此没有可失败的闸门。
2. `I-V01.P3` 写 `[新建] pbo.go`，`I-V24.P4` 写 `[改造] pbo.go`，而 V-24 在 W3、V-01 在 W4（`v2-0-implementation-design.md:86`、`427`、`738-739`）——**改造早于新建**，按波次施工第一条就卡住。

→ 实现不扎实。

### V-02 · 控制面/执行面隔离 —— 不扎实（高）

**vision**（`v2-0-vision-register.md:120-125`）：控制面三种越权路径（服务令牌、内网直连、数据库直写）100% 被拒；控制面全下线时执行面仍能拒单/降仓/熔断；越权有不可篡改审计；依赖方向静态检查；控制面产物只有声明式 intent。

**上→下**：`v2-0-high-level-design.md:131-139` 给了双身份双令牌、`IntentEnvelope`、执行面本地规则缓存、repoguard 依赖守卫、越权审计、模型输出隔离。**缺一层**：判据 1 的"内网直连"与"数据库直写"两种路径，HL 只在不变量的结果侧写"必须被权限拒绝"（`:139`），没有给出控制机制（DB role/grant 分离、网络策略、连接来源白名单）。这是"结果要求"而非"设计"，属于把判据复述了一遍。→ 基本扎实偏弱。

**下→上**：`v2-0-implementation-design.md:98-103` 六条里，`I-V02.P1` 只改 `cmd/analysis/route_policy.go` + `kit/auth` + `kit/authz`（能力令牌），`I-V02.P4` 只有 repoguard import 测试。**"数据库直写订单表"与"内网直连"没有任何实现条目**——既无迁移（grant/role）、也无 e2e 反例。E-V02-1「三种越权路径全部拒绝」实际只能验 1 种。另有 `I-V02.P3` 依赖 `e2e/v2`（不存在，见 H-03）。

→ 实现不扎实。

### V-03 · 代码同构 —— 扎实（唯一一处"总是正面"的条目）

**vision**（`v2-0-vision-register.md:134-138`）：同一策略代码三环境运行，差异只在适配器；制品 hash 一致；事件序列逐事件一致；静态依赖证明；变异测试双红。

**上→下**：`v2-0-high-level-design.md:150-157` 五要点与 vision 五判据一一对应，且**主动纠正了旧目标"硬隔离撮合"的错误方向**（`§0.6` 第 1 行，`:82`）——这是全套文档中最有判断力的一段：它没有迁就 `internal/repoguard/backtest_live_isolation_test.go` 的现状，而是判定"共享内核比禁止 import 更能防口径漂移"。→ 扎实。

**下→上**：`v2-0-implementation-design.md:113-117` 落在 `pkg/strategy/kernel`（新建）+ `pkg/backtest`/`pkg/trading`（改造）+ `e2e/v2` parity。**两个隐藏前置未裁决**：
1. **重名**：`pkg/kernel` 已存在且已在 `interfaces.go:75-80` 提供 `Clock()` 注入点（注释明写"替换点①：回测 VirtualClock / 实盘 LiveClock"）。新建 `pkg/strategy/kernel` 再带一个 `Clock` 接口，会出现两套时钟注入契约。§0.3 第 1 行只写"无共享内核"，没提这个已存在的 kernel 与它的时钟注入点该合并还是并存。
2. `e2e/v2` parity harness（录制/重放事件流）本身是独立工作量，被当作已存在目录使用。

→ 高层扎实、实现基本扎实，降级原因仅为命名与注入点未消歧（中）。

### V-04 · 存储隔离与零 DDL —— 基本扎实（中）

**vision**（`v2-0-vision-register.md:150-154`）：列式不可变快照、**mmap 级扫描**、hypertable 宽表、零 DDL、两态身份 hash 一致。

**上→下**：`v2-0-high-level-design.md:168-173` 六要点覆盖分区/manifest/身份/转正/生命周期。`V-04.P1` 明写"Arrow 零拷贝读取"（`:168`），对应 vision 的 mmap 语义。→ 扎实。

**下→上**：`v2-0-implementation-design.md:127-132`。**弱化**：`I-V04.P1` 只列 `ParquetWriter/Reader` 与 `TestParquetRoundTrip`，把"mmap 级扫描"降成"能读写 parquet"；判据 1 的"重复导出内容 hash 稳定"与判据 4 的两态身份一致则分别落在 P4/P5。另：HL 明确"依赖决策：存储拓扑与 TimescaleDB 运维 ADR"（`:179`），但 impl §0.3 第 2 行的"处置"列**没有 ADR 门禁项**（对比 `I-V16.P6` 明确建 `adr-044`），14 项恢复项里只有 V-16 有 ADR 落点，标准不一致。→ 基本扎实。

### V-05 · 二八数据法则 —— 基本扎实（中）

**vision**（`v2-0-vision-register.md:163-167`）：24 项覆盖矩阵可查（已/部分/未接入、缺口原因、批次）；每类数据边际贡献（OOS IC/Sharpe/回撤/换手 + 置信区间）；单位成本与质量评分；季度复审可降级留痕。

**上→下**：`v2-0-high-level-design.md:187-195` 六要点把"数据扩张"变成"可计价目录 + 边际贡献 + 成本账本 + 双源 + 质量门"。这是对 vision"二八法则"最贴切的落法（把哲学变成预算约束）。→ 扎实。

**下→上**：`v2-0-implementation-design.md:142-147` 的 `catalog`/`tier`/`contribution`/`cost` 落点合理。**缺交付物**：判据 1 的"24 项覆盖矩阵"是一个**产物**（表格），而条目只产出 catalog 代码与单测；24 项与现网 26 张表、P0~P4 分层的映射关系没有条目负责写出来。判据 2 的边际贡献报告同样只有 `TestContribution`，没有报告文件的落点（对比 `I-V07.P4` 明确写了 `reports/hawkes-study.md`）。→ 基本扎实偏弱。

### V-06 · 四类随机过程 —— 不扎实（高）

**vision**（`v2-0-vision-register.md:176-180`）：参数恢复落在置信区间；**真实数据滚动校准报告（稳定性/异常值/窗口敏感性）**；每个过程至少一个消费点；估计器版本入 provenance。

**上→下**：`v2-0-high-level-design.md:206-210` 五要点 + `ProcessEstimate{model,params,ci,window,diagnostics}` + "估计失败输出不可用，不得默认 0"（`:210`）。这一层是合格的：它明确拒绝了"论文式装饰"。→ 扎实。

**下→上**：`v2-0-implementation-design.md:157-161`。**两处硬伤**：
1. **判据 2 无实现项**。E-V06-2 是"真实数据校准报告"（`v2-0-high-level-design.md:214`），impl 只有 `diagnostics_test.go`（P2）与 `regime_failure_test.go`（P5），**没有任何条目产出真实数据校准报告**。这与 V-07/V-14 都明确写了 `reports/*.md` 形成内部不一致。
2. **消费点映射错位**。`I-V06.P3` 把 OU/Hawkes 的消费点落到 `pkg/backtest/factor_derive.go`，但该文件的实际职责是"run 期现场算横截面 z-score"（`pkg/backtest/factor_derive.go:1-26`），是因子派生，不是随机过程消费。OU 半衰期过滤配对、GBM 基准参照在这条链上没有落点。

→ 实现不扎实。

### V-07 · Hawkes 微观订单流 —— 不扎实（高，前置项未挂起）

**vision**（`v2-0-vision-register.md:189-193`）：逐笔/快照数据管道；MLE + 分支比 + 窗口/CI/稳定性；控制波动率后对 1~5 日流动性冲击有**增量解释力**；进入 regime/风控并有回测证据。

**上→下**：`v2-0-high-level-design.md:224-231` 五要点，含"事件时间不得用本地墙钟"、单/多变量、离线先行近实时可选。判据 2、3 的口径（控制波动率、增量解释）都被原样保留并给出验证方式（事件研究 + OOS）。→ 扎实。

**下→上**：`v2-0-implementation-design.md:171-175`。**前置未标挂起**：判据 1 要"逐笔成交/盘口快照数据管道"，impl 只做 `declarations_tick.go` + schema 声明（P1）与估计器（P2），**没有采集连接器**（`tellurion-data/internal/sources` 仅 `sources.go`/`mockfeed.go`），也没有 HL 要求的"逐笔数据源与存储 ADR"（`v2-0-high-level-design.md:234`）。impl §4 只说"需外部条件的项按挂起+重开条件处理"（`:768`），但**条目表里没有把这条标成挂起**，于是它看起来像可开工项。这正是任务问的"隐藏前置"。

→ 实现层判"不扎实"（不是不能做，是没把外部依赖显式挡住）。

### V-08 · HMM 市场状态 —— 基本扎实（中）

**vision**（`v2-0-vision-register.md:203-207`）：在线滤波只用 t 及以前；K 由 BIC/稳定性；跨窗稳定（ARI）；相对规则基线 OOS 增益否则保留基线；转移矩阵/停留时间/条件分布报告。

**上→下**：`v2-0-high-level-design.md:242-250` 六要点与 vision 四判据对得上，且 `P6` 主动加了"禁止用全样本平滑状态回测"这一条 vision 没写但必需的防护。→ 扎实。

**下→上**：`v2-0-implementation-design.md:185-190`，落点 `kit:statistics/process/hmm.go` + `core:pkg/risk/regime.go`（已存在 `regime.go`，改造可行）。**缺口**：HL 不变量「模型重估需版本与审批」（`:250`）在 `I-V08.P6` 只落成"参数漂移超阈值→标记不可用"，审批链未接 strategy/risk 的审批面。→ 基本扎实。

### V-09 · 双层语言与因子 DSL —— 扎实（与现状吻合度最高）

**vision**（`v2-0-vision-register.md:215-220`）：拒绝 loop/递归/IO/未知算子/非法窗口；资源上限生效；双引擎差分测试常态；表达式 hash 入 provenance；支持批量生成数千条、可中断、可重放。

**上→下**：`v2-0-high-level-design.md:261-269` 六要点，且 `P6` 明确"不得把执行逻辑塞进 DSL"——这是 vision §1.3 那条边界的关键，很多设计会漏。→ 扎实。

**下→上**：`v2-0-implementation-design.md:200-205` 全部标 `[改造]`，与实测高度吻合：`pkg/expression/registry.go` 已有 `OperatorDef`（含 `Arity`、`Category`、`selfLookback/selfWarmup`）、`parser.go`、`evaluator.go`、`derive.go`（向量化 + 增量两条路径）。**唯一弱项**：vision 判据 5「批量生成数千条、无崩溃、可中断、可重放」在 impl 没有对应条目（`I-V09.P4` 只是配额上限，不是批量生成压测；E-V09-4 在 HL 有、在 impl 无落点）。另 `OperatorSpec{arity,types,window,causal}` 的 `types` 具体形态（数值/布尔/Series）未给数据结构。→ 扎实（弱项为中）。

### V-10 · 受控随机状态机 —— 不扎实（高，波次顺序倒置）

**vision**（`v2-0-vision-register.md:229-233`）：状态/动作 schema 版本化并带信息时点；性质测试覆盖信息集单调/账本守恒/仓位上下限/转移确定性；文档公式与代码类型逐项对照；新字段未声明时点即测试失败。

**上→下**：`v2-0-high-level-design.md:280-285` 五要点 + `SystemState/Action/Transition/InfoSet` 契约、"转入 I/O 即违规"。这是 vision"公式与代码一一对应"的正确落法。→ 扎实。

**下→上**：`v2-0-implementation-design.md:215-219`。**顺序倒置**：`I-V10.P3`（不变量测试）与 `I-V10.P5`（复用转移函数于 backtest/trading）的**被测算对象**是 `I-V03.P1` 的策略内核与 `V-12` 的组合状态机，而施工顺序把 V-10 排在 **W0 第一步**、V-03 排在 **W4**（`:735`、`:739`）。即"先写不变量测试，后建被测算的东西"——按这条波次，`TestInvariants` 在 W0 无处可测，只能自造对象，于是它验的是测试自己，而非系统。这是 11 条里最典型的"依赖链不成立"。

→ 实现不扎实。

### V-11 · 因子海选与零 DDL 经济学 —— 不扎实（高，与既有能力冲突）

**vision**（`v2-0-vision-register.md:244-248`）：单批 ≥1000 候选可完成并产出排序/淘汰理由/hash 与成本；幸存者必须进精验，**系统中不存在"粗筛直接上线"路径**；新增候选中位交付 0 行跨仓代码 0 次 DDL；淘汰可审计可推翻。

**上→下**：`v2-0-high-level-design.md:298-303` 六要点，`P3` 明写"只有淘汰权"并给出"系统不存在海选直接转正路径"。→ 扎实。

**下→上**：`v2-0-implementation-design.md:229-234` 全部标 `[改造] pkg/mining`。**现状冲突**：`pkg/mining` 已有 `Pipeline.Admit` + `RegistrationBook`（`pkg/mining/pipeline.go:17-20`、`registration_book.go:25-45`），带"沙箱凭证"作为登记前置。也就是说系统**现在就有**一条"候选→登记"的路径（只是被沙箱凭证挡住），而 `I-V11.P3` 写的是"海选直接转正→接口不存在"。这两句话不能同时成立，且 §0.3 没有这一行的裁决。要么把 `Admit` 归入精验（需论证沙箱≠精验），要么废止它——文档没有选。

**另一处**：判据 1「≥1000 候选批次、耗时与资源成本可报告」只有 `I-V11.P5 cost_test`，没有批次规模条目与压测口径。

→ 实现不扎实。

---

## 3. 下→上：条目可行性 → 高层能力 → vision

### 3.1 条目级可行性（只列问题项，其余判定为"可施工"）

| # | 条目 | 判定 | 依据 |
|---|---|---|---|
| 1 | `I-V03.P1/P2` | 有隐藏前置 | 新建 `pkg/strategy/kernel` 与既有 `pkg/kernel`（已含 `Clock()` 注入点）职责重叠，未裁决归属 |
| 2 | `I-V10.P3` | 依赖链倒置 | 不变量测试的对象在 W4（V-03/V-12），本条在 W0 |
| 3 | `I-V10.P5` | 依赖链倒置 | 同上，且 `e2e/v2/state_parity_test.go` 目录不存在 |
| 4 | `I-V06.P3` | 消费点错位 | 把过程消费挂到 `pkg/backtest/factor_derive.go`（实为 run 期 z-score 派生） |
| 5 | `I-V06.P2` | 判据无落点 | E-V06-2「真实数据滚动校准报告」无条目、无报告文件 |
| 6 | `I-V07.P1` | 外部前置未挂起 | 无 tick 采集连接器、无数据源 ADR；条目未标"挂起+重开条件" |
| 7 | `I-V11.P3` | 与现状冲突 | `pkg/mining.Pipeline.Admit` + `RegistrationBook` 已存在 |
| 8 | `I-V24.P4` vs `I-V01.P3` | 处置矛盾 | 同一 `analytics/internal/analysis/pbo.go`：一写 `[改造]`（W3）、一写 `[新建]`（W4） |
| 9 | `I-V28.P2` vs `I-V19.P1` | 处置矛盾 | 同一 `contracts/domain/feature.go`：`改造`（W0 第 2 步）早于 `新建`（W0 第 3 步） |
| 10 | `I-V18.P1`、`I-V28.P1`、`I-V28.P5` | 路径不存在 | `contracts:domain/market` 无此包；`contracts/domain` 是单包，含 `types.go`/`backtest.go`/`market_activity.go` |
| 11 | 12 个 `e2e/v2/*` 条目 | 目录不存在 | `tellurion/e2e/` 下只有 `backtest_live/`、`guard/`、`tests/` |
| 12 | §0.2 前端命令 | 命令不成立 | `npm run test:unit` 在 `tellurion-ui/web/package.json` 不存在（有 `test`/`test:watch`/`test:coverage`） |
| 13 | §0.2/§3 文档命令 | 命令不成立 | `tools/check_design_trace.py` 全仓不存在；`check_doc_counts.py` 在 `tellurion-docs/tools`，不在 core `tools/`，文档未给 cwd |
| 14 | `I-V02.P1` | 覆盖不足 | 只覆盖服务令牌路径；DB 直写/内网直连无条目 |
| 15 | `I-V01.P2` | 执行点缺失 | 「订单必须引用 decision_id」无强制点，E-V01-1 无闸门 |

**"验收命令是否真跑得通"的结论**：命令**语法上都能跑**（`go build ./...` 当前 exit 0），但存在两类"跑通了也不证明判据"的情况：
1. **目录/脚本不存在**（第 10-13 行），首次执行必然 `no such directory` / `missing script`。
2. **`go test` 静默跳过**：既有 e2e 基座是 HTTP 探活 + 缺服务则 `Skip`（`e2e/tests/integration_test.go:33-45`）。设计要求"缺环境记未覆盖、不得写通过"（`v2-0-implementation-design.md:38`），但 Go 的 skip 在 CI 里就是绿色。若 `e2e/v2` 沿用同一基座，**"未覆盖"会被计成"通过"**，直接违背设计自己定的纪律。

### 3.2 条目组合能否支撑高层能力

| 高层能力 | 组合 | 判定 |
|---|---|---|
| 零 DDL 因子闭环（V-19+V-18+V-28+V-09+V-11） | 契约层 FeatureMap + data catalog + expression 求值 + mining 流水线 | **链成立但被两处矛盾卡死**：V-28/V-19 共写 `feature.go` 的顺序矛盾；V-11 与既有 `Admit` 未裁决 |
| 事件精验可信（V-12+V-22+V-23+V-30+V-10） | 事件队列 + 制度规则 + PIT 闸门 + 状态机 | **成立**，且实际工作量小于文档描述（T+1、平方根冲击、共享成本核已存在） |
| 可审计执行闭环（V-01+V-02+V-17+V-36） | 决策账本 + 跨面隔离 + 成交账本 + 熔断 ACK | **三缺一**：决策外键无强制点、跨面隔离缺 DB/网络层；ACK 侧 `broker/internal/ackstore` 已存在可用 |
| 可复现研究（V-06+V-07+V-08+V-27） | 过程模型 + 微观指标 + regime + WFA | **组合成立，但产出物缺位**：三处校准/研究结论都要求报告，只有 V-07 落到了 `reports/*.md` |
| 存储双轨（V-04+V-21） | lake + timescale + 身份 | **成立**，但仍缺 ADR 门禁与 mmap 语义 |

### 3.3 高层组合能否兑现 vision

**结论：能"支撑"，不能"兑现"。**

- 这 11 条 vision 合起来是**能力建设**（决策账本、隔离、同构、双态存储、数据目录、四个统计过程、DSL、状态机、海选）。11 条高层设计确实把每一条能力拆成了可指认的实体与闸门，这一层是兑现的。
- 但 vision 的**达成判据**几乎全部是"样本外证据 / 报告 / 审计结果"，而这 11 条实现条目里**只有 V-07 一条产出报告**（`reports/hawkes-study.md`）。V-01 的季度决策质量报告、V-05 的覆盖矩阵与边际贡献、V-06 的校准报告、V-08 的增益报告、V-10 的规格映射表——要么只有单测，要么只写在验收证据 ID 里而没有产物落点。
- 因此：**这 11 条可以证明"系统具备该能力"，无法证明"系统达成了该承诺"**。vision 判据里"是否有增益/是否可解释/是否稳定"这类句子，在当前设计里没有对应的产出物流水线。

这是整段最重要的一条上→下结论，对应问题 H-01。

---

## 4. 横向问题清单（按严重度）

### 阻断级

**C-01 · V1 门禁排在最后，与"V1 是地基"自相矛盾**
`V-44` 依赖 `V-04、V-21、V-22、V-30~V-36`（`v2-0-implementation-design.md:731`），而 `V-39~V-44` 整组在 **W5**（`:71`、`:740`）。V1 的五个要素里包含全套重型基建（文件湖、TimescaleDB、风控防火墙）。结果是：**在拿到第一个可运行基线之前，必须先完成约 200 个条目**。而 vision `V-44` 说"V1 是后续唯一默认基线"、`V-43` 说"V1 未冻结不得启动 challenger"。这条路线把"地基"放到了楼顶。
建议裁决：把 V-44 拆成"V1 最小可用基线（可在 W1 出口验收）"与"V1 五要素完整验收（W5）"两级，否则后续所有"样本外证据"都无处挂载。

**C-02 · 验收证据形态与判据形态不匹配**
见 §3.3。22 个判据项（V-01.P3、V-05.P2、V-06.P2、V-08.P5、V-14.P1-5、V-15.P5、V-24.P5、V-25.P5、V-26.P2-3、V-42.P6 等）要求的是**统计结论**，实现层给出的验收几乎全是 `go test -run TestXxx`。单测能证明"代码按写的方式算"，不能证明"增量解释力显著""ECE 达标""生存率可报告"。设计自己在 §0.2 写了"不得用代码看起来对替代实跑"（`:14`），但没有把"报告类产物"作为一等验收物。

### 高

**H-01 · 判据在实现层无执行点**（V-01 决策外键、V-02 三路径中的两条、V-06 校准报告、V-09 批量生成、V-04 mmap、V-05 覆盖矩阵）。定位见 §2 各条。

**H-02 · as-built 现状被低估，导致重复建设**
三处明确错判（`v2-0-implementation-design.md:517`、`:394`、`:397`）：
- T+1：`pkg/settlement/settlement.go` 已是共享原语（注释明写 tracker/mock_trader 曾各自重复，已抽取）。
- 非线性冲击：`pkg/marketimpact` 已是平方根模型，且 K5 已上提为顶层共享包。
- 成本核：`pkg/execution/cost.go` 已是回测/paper 共用，与 `pkg/fees` 单一费率源。
后果：V-22 被描述成"补齐 tick/T+1/税费/冲击"四大件，实际缺的只是"参与率绑定 + 冲击参数校准 + 对拍表"。工作量会被高估，且易新建一份并行实现（这正是 ADR-039「指标双实现」警戒的问题）。

**H-03 · 基础切片未单独立项**
`pkg/state`、`pkg/feature`、`FeatureMap`、`contracts/domain/feature.go`、`e2e/v2` 测试床被 12+ 条目当作既有能力使用，但没有一条独立的"基础切片"条目、没有出口判据、没有工时。§0.4 只给波次名（W0 地基），没给"W0 出口是什么、谁验收、怎么证明"。

**H-04 · 与既有 ADR 的取代关系未登记**
`§0.6` 的 14 项裁决里，至少 4 项直接推翻现行 ADR：ADR-042（只读快照与粗筛边界）→ V-11 改判；ADR-037/038（因子值/派生表归属）→ V-13 改判；ADR-027 相关 kernel 装配 → V-03 新建内核。docs 仓现有 38 份 ADR（最大编号 043），设计**没有给出"需 Superseded 的 ADR 清单与替代 ADR 编号"**。按本项目既有纪律（改分层须 `ARCHITECTURE.md` + 一条 ADR），这是缺项而非风格问题。

### 中

**M-01 · 文件处置标注自相矛盾**（`feature.go`、`pbo.go`）：同一文件两处一"新建"一"改造"，且"改造"排在波次更前。工具化检查（`check_design_trace.py` 目前只比对 ID 存在性，不比对处置与波次）检不出来。

**M-02 · 路径引用不存在的包/目录/脚本**：`contracts:domain/market`、`e2e/v2`、`npm run test:unit`、`tools/check_design_trace.py`、`core:pkg/strategy/kernel`（与 `pkg/kernel` 重名）。

**M-03 · ADR 门禁标准不一致**：14 项恢复项里只有 `I-V16.P6` 有 ADR 门禁条目；V-04/21（存储拓扑）、V-07（逐笔数据源）、V-02（服务身份与网络策略）在 HL 都写了"依赖决策"（`:142`、`:179`、`:234`、`:499`），实现层却无对应门禁项。

**M-04 · 时点/版本类判据被降级**：V-10「新增状态字段未声明时点即测试失败」在 impl 只有 `state-model_test`，无字段级注册表；V-04「mmap 级扫描」降为 parquet 读写；V-09「批量生成数千条」无条目。

**M-05 · e2e 的"跳过即通过"风险**未在设计里处理（见 §3.1 末）。

### 低

**L-01** data 表数 26 vs 文档 25。
**L-02** `contracts/domain/factor.go:6-9` 仍引用已不存在的 `tellurion:pkg/data`（`pkg/data` 实测 0 引用，数据面已退役）——设计沿用旧叙述，未纠正。
**L-03** `§0.2` 文档命令未标 cwd（core 与 docs 各有一套 `tools/`）。

---

## 5. 分级汇总

| 级别 | 数量 | 主要指向 |
|---|---|---|
| 阻断 | 2 | C-01 V1 排期倒置、C-02 验收形态错配 |
| 高 | 4 | H-01 判据无执行点、H-02 现状低估、H-03 基础切片缺项、H-04 ADR 取代未登记 |
| 中 | 5 | M-01~M-05 |
| 低 | 3 | L-01~L-03 |

按 V 条目统计（11 条）：**不扎实 6 条**（V-01、V-02、V-06、V-07、V-10、V-11）、**基本扎实 3 条**（V-04、V-05、V-08）、**扎实 2 条**（V-03、V-09）。合计 11。

---

## 6. 给主任的裁决建议（本轮不改设计文件）

优先级从高到低，均为"改设计"而非"改代码"：

1. **先裁 C-01**：V1 是否拆两级门禁。不拆，则后续所有证据无挂载点。
2. **再裁 C-02 / H-01**：把"报告类产物"提升为一等验收物，与 `go test` 并列；对无报告落点的判据逐条补产物路径，或明确降级 vision 判据（后者需要回填 vision 清单，走 §0.5 第 4 条纪律）。
3. **修 H-02**：按实测重写 §0.3 的"现状"列（T+1/冲击/成本核已存在，`pkg/kernel` 已存在），并把 V-22 的范围收敛到"参与率 + 校准 + 对拍表"。
4. **裁 H-04**：列"需 Superseded 的 ADR 清单 + 新 ADR 编号"，与 `§0.6` 的 14 项一一对应。
5. **修 M-01/M-02**：统一 `feature.go`、`pbo.go` 的处置与波次；修正 `contracts:domain/market`、`e2e/v2`、`npm run test:unit`、`check_design_trace.py`、`pkg/strategy/kernel` 五处引用（建议改名为 `pkg/strategycore` 或与 `pkg/kernel` 合并，并立 ADR）。
6. **补 H-03**：为 `pkg/state` / `pkg/feature` / `e2e/v2` 各立一条独立基础切片条目，写出口判据。
7. **裁 V-11 与 `mining.Admit` 的冲突**：二者只能留一个"登记入口"，需要明确"沙箱凭证是否算精验"。

---

## 附：本次审查执行的可复核命令

```powershell
# 编号追溯（结果：HL 259 / IM 259 / 缺失 0 / 多余 0 / 各 44 节）
$hl = Get-Content "...\v2-0-high-level-design.md" -Raw
($hl | Select-String -Pattern 'V-\d\d\.P\d' -AllMatches).Matches.Value | Sort-Object -Unique   # 259

# 基线构建（结果：exit 0）
cd c:\Users\ruoxi\Workspace\tellurion; go build ./...

# 目录/文件存在性（结果见 §3.1 表）
Test-Path "...\tellurion\e2e\v2"                       # False
Test-Path "...\tellurion-contracts\domain\feature.go"  # False
Test-Path "...\tellurion-tools"                        # False
Get-ChildItem "...\tellurion-ui\web\package.json"      # 无 test:unit
Get-ChildItem "...\tellurion-docs\tools"               # 无 check_design_trace.py
```
