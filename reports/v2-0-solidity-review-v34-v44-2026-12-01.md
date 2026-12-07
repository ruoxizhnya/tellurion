# V2.0 设计链扎实度审查：V-34 ~ V-44（vision → 高层 → 实现）

- 审查对象：`tellurion-docs:docs/design/v2-0-vision-register.md`、`v2-0-high-level-design.md`、`v2-0-implementation-design.md`
- 审查范围：V-34 ~ V-44 共 11 条 vision，对应 66 个高层设计点（11×6）与 66 个实现点（11×6）
- 审查方式：上→下逐条判"高层是否真回答 vision、实现是否真落到仓/包/接口/失败降级/可执行验收"；下→上先判实现条目可行性与依赖链，再判组合能否支撑高层、高层组合能否兑现 vision
- 审查日期：2026-12-01；本轮只审查，未改任何设计文件
- 证据口径：文档行号 + 代码仓实测（`Get-ChildItem` / `Select-String` 实测结果，命令见附录 A）

## 0. 总体结论

**一句话：vision 段可用，高层段结构完整但关键决策缺位，实现段路径大体诚实但依赖链成环、部分验收不可执行，因此本段目前不能直接开工。**

分档结论：

| 层 | 结论 | 主要理由 |
|---|---|---|
| Vision（V-34~44） | **扎实** | 每条固定五段、判据可观测、写清"不要求"；可作为下推基准 |
| 高层设计（66 点） | **基本扎实，但空洞集中在 §7** | 失败模式与不变量逐条有；但 `关键契约` 只到类型名、无字段与归属仓；净值来源、模型来源、裁决主体、参数包归属、沙箱能力边界五类关键决策缺失（详见 C-1~C-5） |
| 实现设计（66 点） | **不扎实，不可直接施工** | 依赖图至少 5 处成环、2 处波次倒挂；12 条 ADR 依赖全部无文件且其中 1 条已被判"不起草"；把跨仓集成与市场结果写成单测命令；3 处 `[改造]` 指向不存在的文件 |
| 组合支撑度 | **部分成立** | W4 只能支撑"订单级风控闸门链"，撑不起"账户级动态防守"；W5 只能支撑"契约与注册表"，撑不起"安全可复现的 Agent 基础设施 / System One 路由 / 三阶段演进" |

统计事实（本轮已核）：高层文档 `V-xx.Pn` 出现 259 次，实现文档 `I-Vxx.Pn` 表格行 259 条，逐 ID 计数完全一致，本段 11 条均为 6 点。**编号一致性成立，但这只证明"存在"，不证明"内容被承接"**（见 M-5）。

## 1. 上→下：逐条审查

> 每条格式：结论 → vision 判据覆盖 → 高层设计评价 → 实现设计评价 → 问题（分级）。
> 问题编号与 §3 的横向清单一一对应，便于合并修复。

### V-34 · 流动性容量

**结论：基本扎实，有 2 个中等缺口（约束对象未定义、ADT 无单一计算源）。**

- Vision 判据覆盖：4/4 在高层有对应位（ADT 口径版本化、事前/回测一致、超限审计+容量报告、参与率进 run spec）。`v2-0-vision-register.md:541-552`
- 高层（`v2-0-high-level-design.md:729-746`）：口径、参与率、双重生效、超限、容量报告、参数治理六点齐；失败模式写了"ADT 缺失不得默认无限容量""超限不得静默成交"，是本段少有的真决策。
- 实现（`v2-0-implementation-design.md:568-581`）：落点集中 `core:pkg/backtest`、`core:pkg/risk`、`core:pkg/trading`、`core:pkg/execalgo`、`analytics:internal/analysis/capacity.go`、`risk:internal/rule`，这些包实测都存在（`pkg/execalgo` 有 twap/vwap，`risk/internal/rule` 有 params.go）。
- 问题：
  - **[High] 约束对象未定义：是"目标持仓金额"还是"订单/成交流量"。** vision 写"单标的目标持仓金额不得超过 ADT 的 1%~2%"（`vision-register:544`），高层 P3 写成"事前执行闸门 + 回测撮合约束"（`high-level:737`），实现拆成 `risk`（容量约束）与 `execalgo`（拆分），三处口径各说各话。持仓级上限和单笔参与率是两个不同约束，当前文档没有回答，直接决定 V-34.P3"同一口径"验收测什么。
  - **[High] ADT 计算无单一源，且现有冲击模型的行为正好违反本条不变量。** 实现把 ADT 同时放进 `data:internal/serving`、`core:pkg/backtest`、`core:pkg/risk`（`implementation:574-576`），却没有任何一处分派主从；而 `pkg/marketimpact/market_impact.go:34-35` 明确写着"adv<=0 时返回 0（未知流动性）"，即未知 ADV 被当成零冲击——正是高层不变量"ADT 缺失不得默认无限容量"（`high-level:743`）禁止的行为，实现设计未把这条行为变更列入。
  - **[Medium] HLD 判据在实现层丢失。** 高层 P2 要求"参与率进入 run spec"、P6 要求"调整前后容量与回测影响可对照"，实现 I-V34.P2/P6 只剩约束与审批测试（`implementation:575,579`），run spec/provenance 登记与影响对照没有落点。

### V-35 · 冷静期与换手预算

**结论：不扎实。核心量纲（"参数漂移产生的换手"如何归因）未定义，导致预算不可计量；实现还引入依赖环。**

- Vision 判据覆盖：4/4 有对应位（状态机可复现、预算实时计量+延后+审计、参数进 run spec/provenance、回测同规则）。
- 高层（`high-level:748-765`）：六点齐，冻结范围与紧急通道写清了。
- 实现（`implementation:583-596`）：`risk:internal/rule/cooldown.go`、`turnover_budget.go` 新建，`core:pkg/risk/manager.go` 实测存在，`core:pkg/execalgo` 存在可承接延后队列。
- 问题：
  - **[High] "因参数漂移产生的额外换手"没有归因方法。** vision 要求"为参数权重变化引发的被动调仓"设预算（`vision-register:557`），高层照抄成"因参数漂移产生的额外换手 ≤15%"（`high-level:756`）。但一笔调仓同时包含信号变化与参数变化，文档没有定义如何拆分归因。没有归因规则，`TestTurnoverBudget` 只能测一个人为设定的计数字段，预算在真实链路上不可执行。
  - **[High] 依赖成环。** I-V35 依赖"V-42（路由启用时）"（`implementation:596`），而 I-V42.P4 的后处理又依赖 V-35 的冷静期/换手（`implementation:697`、`high-level:890`）。见 C-6。
  - **[Medium] run spec/provenance 判据丢失。** vision 判据 3 要求预算与冷静期参数进 run spec/provenance，实现 I-V35.P6 只做审计（`implementation:594`），参数版本化无落点。

### V-36 · 净值硬熔断

**结论：不扎实。熔断的输入（组合净值与回撤）在全链上没有计算落点，"确定性接管"只落了规则与动作，没落触发器。**

- Vision 判据覆盖：4/4 有对应位（注入测试、ACK、恢复条件、误触发回放归因）。
- 高层（`high-level:767-784`）：触发条件、接管、动作分级、ACK、恢复、演练六点齐，且明确"未 ACK 不得视为完成"，是本段质量较高的设计。
- 实现（`implementation:598-611`）：`risk:internal/breaker/breaker.go` 实测存在（改造合理）、`core:pkg/risk/manager.go` 存在、`broker:internal/ackstore` 存在（现只存 `broker.order_acks`）。
- 问题：
  - **[Critical] "组合动态回撤"没有计算归属。** 高层 P1 用"单日亏损 -2.5% / 组合回撤 -8%"触发（`high-level:773`），实现六点里没有一条负责计算账户级净值曲线与回撤：`pkg/portfolio` 实测只有持仓/费用（无 drawdown/equity 计算，`Select-String Drawdown` 仅命中 `pkg/trading` 测试）。没有净值来源，熔断阈值不可判定，V-36 的全部验收都悬空。
  - **[High] 生产侧"接管"未接到执行面。** I-V36.P2 改 `core:pkg/risk/manager.go`，I-V36.P3 改 `core:pkg/trading`（`implementation:605-606`）——但 core 的 risk manager 是进程内策略风控（`pkg/risk/manager.go:1-45` 为仓位/波动/regime），并不是 V-02 定义的执行面风控网关；文档没有说明熔断裁决由 core 内进程执掌，还是由 `tellurion-risk` 服务执掌（两者现都存在，见 C-2）。
  - **[Medium] ACK 语义与既有 `order_acks` 混用。** I-V36.P4 写"改造 `broker:internal/ackstore` · `ExecutionAck`"（`implementation:607`），但该包现表是订单回执（`broker/internal/ackstore/ddl.go` 中 `order_acks`），熔断动作回执是另一类主体，标 `[改造]` 掩盖了新增语义。
  - **[Medium] "动作分级"与"误触发回放归因"丢失。** 高层 P3 的动作分级、P6 的误触发回放（`high-level:775,778`）在实现里只剩 `TestBreakerActions` 与注入演练（`implementation:606,609`）。

### V-37 · 事后 TCA

**结论：基本扎实但不完整。归因口径写到了"到达/冲击/时点/费用"，但支撑它的到达价与订单快照字段没有设计；且与 V-17 双主。**

- Vision 判据覆盖：4/4 有对应位。
- 高层（`high-level:786-803`）：流水线、聚合维度、归因、回灌、改进闭环、报告六点齐；不变量"不得只报均值"是本段最好的防造假条款之一。
- 实现（`implementation:613-626`）：`analytics:internal/analysis` 实测无 `tca.go`，所以 I-V37.P1/P2/P3/P5 标 `[改造]` 是错误的，应为 `[新建]`；`core:pkg/marketimpact` 存在平方根冲击模型（`market_impact.go:23-35`），P4 回灌可行。
- 问题：
  - **[High] 到达价（arrival price）与决策时点快照没有设计。** implementation shortfall 分解的前提是"决策时刻参考价 + 订单生命周期盘口"。I-V17.P1 只给了 `OrderLedgerEntry/FillLedgerEntry/PositionLot` 三个类型名（`implementation:319`），没有字段；V-37 也没有任何一条负责落到达价。没有到达价，"滑点分解到到达/冲击/时点"无法计算（`high-level:794`）。
  - **[High] 双主：同一文件被两条任务同时"新建"。** I-V17.P3 与 I-V37.P1 都指向 `analytics:internal/analysis/tca.go` 且都标 `[新建]`（`implementation:321` 与 `619`），职责重叠（滑点分解 vs TCA 流水线）。按"一个 I- 只归一个 V-"的编号纪律，这是越界。
  - **[Medium] 改进对照（P5）没有实验设计。** "算法改进前后有对照"（`vision-register:588`）被落成 `tca_improvement_test.go`（`implementation:623`），但对照的样本切分、口径冻结、样本量都没有定义，测试只能自证。

### V-38 · 失效环境识别

**结论：不扎实。特征与规则写清了，但"自动休眠"在生产侧没有执行落点，且前置 V-08 自身处在另一个依赖环里。**

- Vision 判据覆盖：4/4 有对应位。
- 高层（`high-level:805-822`）：特征、规则、验证、滞后、影子、审计六点齐，并写了"与 regime/drift 共用特征"。
- 实现（`implementation:628-641`）：`core:pkg/risk/regime.go` 实测存在，但现实现是快/慢均线 + 波动比较的 regime 检测器（`pkg/risk/regime.go:16-27`），与 vision 要的"全市场成交额分位、指数长期均线、贴水、流动性、相关性"不是一回事；改造是成立的，但文档把"共用特征"当既有能力写。
- 问题：
  - **[High] 生产侧休眠动作缺失。** vision 要求"自动切换为休眠观察模式""不得静默继续"（`vision-register:596`）。实现 P5 只做"回测休眠期影子记录"（`implementation:638`），没有任何一条把 `DormancyState` 接到 `pkg/trading` 的开仓闸门。结果：能判定、能记录影子，但不能真的让生产停手。
  - **[Medium] "共用特征，避免双重口径"在实现层丢失。** 高层 P6 明确要求（`high-level:816`），I-V38.P6 只剩审计/复盘（`implementation:639`）。
  - **[Medium] 前置链可疑。** I-V38 依赖 V-08、V-26（`implementation:641`）。V-08 依赖 V-06（`implementation:192`）而 V-06 又依赖 V-08（`implementation:163`），见 C-7。

### V-39 · MCP 工具边界

**结论：不扎实。这是本段"清单式设计"最典型的一条：五条要求逐条复述 vision，但没有一个协议/进程/能力模型决策；且砂箱的网络隔离能力与文档承诺相反。**

- Vision 判据覆盖：5/5 有对应位。
- 高层（`high-level:824-841`）：Server 划分、Schema、权限、沙箱、审计限额、威胁模型，逐条对应 vision 原话。
- 实现（`implementation:643-656`）：`agent:pkg/ai` 实测无 `mcp` 目录、`agent/go.mod` 无任何 MCP SDK 依赖；`kit/sandbox` 存在但只有 `runner`（rlimit）与 `staticcheck`；`kit/authz` 只有 `policy.go`（角色策略），没有 capability/token 模型。
- 问题：
  - **[Critical] 沙箱网络隔离不成立。** 高层 P4 要求"CPU/内存/时长/网络限制"（`high-level:833`），而 `kit/sandbox/runner/runner.go:61` 明确标注"❌ Network egress isolation（需要 netns/cgroups）"。I-V39.P4 仍写"沙箱逃逸→测试红"（`implementation:652`）——现有能力下这条验收不可能通过，文档既没有降级口径也没有新增机制（容器化）。
  - **[High] MCP 协议栈与进程拓扑未选型。** 新建 `agent:pkg/ai/mcp/server.go`（`implementation:649`）意味着要自实现 JSON-RPC/stdio 或 HTTP transport、工具发现、初始化握手。文档没有写用哪个库、暴露哪些工具、每个工具的后端服务是谁。四个 Server（行情/特征/数据集/回测提交，`high-level:830`）在实现里塌缩成一个 `server.go`，绑定关系丢失。
  - **[High] 权限模型与现有 authz 不匹配。** I-V39.P3 写"改造 `kit/authz` + `ToolCapability`"（`implementation:651`），但 `kit/authz/policy.go` 是角色→路径策略，不含能力令牌/最小权限授予/默认拒绝的执行点。标 `[改造]` 会让人低估工作量。
  - **[Medium] 与 V-40 互为前置。** I-V39 依赖 V-40（`implementation:656`），I-V40 依赖 V-39（`implementation:671`），见 C-6。

### V-40 · 原子 Skill

**结论：基本扎实但隐藏硬前置：锁定参数与现有回测 API 契约正面冲突，文档没有 API 演进设计。**

- Vision 判据覆盖：4/4 有对应位。
- 高层（`high-level:843-860`）：契约、锁定、宿主执行、产物、版本、审计六点齐，"Skill 不承载计算"的边界写得清楚。
- 实现（`implementation:658-671`）：`agent:pkg/ai/skill` 新建；`orch:internal/queue` 实测存在（有 evidence/artifact/hash），可承接宿主执行；回测入口实测是 `core:cmd/analysis/handlers_backtest.go`。
- 问题：
  - **[High] 锁定口径与现网 API 冲突且未写版本演进。** `cmd/analysis/handlers_backtest.go:79-80` 直接接受客户端传 `commission_rate` / `slippage_rate`。V-40 的核心是"调用方不能改滑点/费率"（`vision-register:627`），实现 I-V40.P2 只说"改造 core 回测接口暴露锁定参数"（`implementation:665`），没有回答：是新增锁定端点，还是原地拒绝旧字段（破坏 ui/agent 已有调用）？没有这一步，"覆盖锁定即失败"的验收会打在旧接口上直接破坏了现有契约。
  - **[Medium] Skill 的物理形态与调用通道未定。** 契约是 `spec.go` 里的 Go 结构体，还是 `SKILL.md`？由谁分发？MCP 工具调用还是 orch 队列？文档三处暗示不同（`high-level:851`、`implementation:666`）。同一份契约三个载体，后续必然分叉。
  - **[Medium] 与 V-39 成环、与 V-25 强耦合未展开。** 见 C-6。

### V-41 · 多 Agent 制衡

**结论：不扎实。裁决主体与检索后端两个核心机制缺失，导致"无逻辑假设被拒"这条验收只能用 mock 自证。**

- Vision 判据覆盖：4/4 有对应位。
- 高层（`high-level:862-879`）：角色、协议、门槛、经验库、跨轮次、边界六点齐；"只在研发面、无下单权"与 vision 一致。
- 实现（`implementation:673-686`）：`agent:pkg/ai` 实测无 `debate`/`memory` 目录（新建合理），`pkg/ai/loop`、`pkg/ai/tools/sideeffect.go` 存在可改造。
- 问题：
  - **[High] 谁裁决"通过质询"未定义。** 高层写"通过质询才生成 AST"（`high-level:870`），但角色只有逻辑提取/对抗/Critic，没有裁决者。vision 特意写了"不要求投票/arbitrator 决定交易"（`vision-register:643`）——那是针对交易，不解除研究面裁决主体的缺失。没有裁决规则，"拒绝理由可查"（vision 判据 2）无法验收。
  - **[High] RAG 经验库只有写入没有检索。** I-V41.P4 只建 `memory/store.go` 的 `ExperienceEntry`，P5 在 proposer 里"经验检索"（`implementation:682-683`）。仓库实测无 embedding / pgvector / 向量索引依赖。检索靠什么（关键词、向量、LLM 重排）、索引怎么建、失效标记怎么过滤，全空白。
  - **[High] 验收可被 mock 伪造。** `TestDebateGate` / `TestRoles` 都可在无真实 LLM 下用固定桩通过，"无逻辑假设被拒"是语义判断，不是结构判断。ID §4 说"不得用 mock 冒充通过"（`implementation:768`），但本条没有给出可证伪的替代验证方式（如人工盲评集 + 一致率）。

### V-42 · System One 路由

**结论：不扎实，且被上游裁决直接卡死。"概率从哪来"这一最核心问题没有实现落点；依赖的 ADR 已被判不起草。**

- Vision 判据覆盖：5/5 在高层有对应位。
- 高层（`high-level:881-898`）：六点齐，写了"未校准概率不得用于融合""超时不得用过期概率""路由不得绕过风控"三条硬不变量，质量较高。
- 实现（`implementation:688-701`）：六点全在 `core:pkg/router`（编码/分布/融合/后处理/回退）+ `analytics` 校准。
- 问题：
  - **[Critical] 没有 System One 模型本身。** 实现只写了 `StatePayload` 编码、`RoutingDistribution`（概率和=1 校验）、`ParameterBlend`、fallback，但没有任何一条回答：模型是谁、在哪训练、如何推理、如何版本化、超时预算怎么实测。`RoutingDistribution` 是入参，不是产出；"概率可校准"（vision 判据 1）因此无从谈起。同理 P5"延迟按部署环境实测"（`high-level:891`）没有测量对象。
  - **[Critical] 依赖的 ADR 已被既有裁决"不起草"。** 高层写"路由、校准、隐私与决策权 ADR（启用前必须 Accepted）"（`high-level:898`），但 `tellurion-strategy:docs/TASKS.md:55` 明确记录："已审参数包及其版本（仅 V2 触发时做，需「动态选包、隐私、校准与回退」ADR Accepted，2026-11-30 口径 = **该 ADR 判定不起草**、立项条件见目标 §9）"。设计文档没有说明如何复议这条裁决，V-42 在流程上无法启动。
  - **[Medium] "参数可组合性有证据"不可判定。** 高层 P3 要求（`high-level:889`），但"可组合"的判据（同量纲？无耦合约束？线性可加？）没有定义，融合在数学上可能产生越界参数组合。
  - **[Medium] "外部 StatePayload 默认禁止"丢失。** vision 写了这条（`vision-register:649`），高层 P6 也写了（`high-level:892`），实现 I-V42.P6 只剩校准（`implementation:699`）。

### V-43 · 三阶段准入

**结论：不扎实。门禁本身可写，但被门禁的对象（V2 参数包、V3 蒸馏模型）在 12 仓里没有归属与施工链路。**

- Vision 判据覆盖：4/4 有对应位。
- 高层（`high-level:900-917`）：三级门禁、晋级回退、证据账本、身份冻结六点齐，铁律表述与 vision 一致。
- 实现（`implementation:703-716`）：`core:internal/champion`（实测只有 `champion.go`）、`strategy:internal/asset`（`promotions.go`/`hash.go` 实测存在）、`orch:internal/queue/evidence.go`（实测存在），落点大体真实。
- 问题：
  - **[High] V2 门禁的"3~5 套互补参数包"没有归属仓与任务。** 高层 P2 以它为晋级条件（`high-level:907`），实现里没有任何 I- 项负责参数包的定义、版本、存储、互补性判定。叠加 `strategy/TASKS.md:55` 的"参数包不立项"裁决，V-43.P2 实际无法产生证据。
  - **[High] V3 蒸馏没有训练链路。** 高层 P3 要求"蒸馏模型 OOS 跑赢 V2"（`high-level:908`），实现 I-V43.P3 只写 `strategy:internal/asset` + `agent` 改造成门禁（`implementation:711`）。训练数据构造、训练进程、模型产物存放、评测管线在 12 仓映射（`implementation:18-33`）里没有位置。门禁在没有被门禁对象时没有意义。
  - **[High] 依赖成环。** I-V42 依赖 V-43（V2 门禁），I-V43.P2 的 V2 门禁又要求路由与参数包（`implementation:701`、`high-level:907`），见 C-6。
  - **[Medium] ui 无实现项。** §0.4 W6 写"ui 展示对照/回退态"（`implementation:72`、`741`），但 V-43/V-44 没有任何 `ui:` 落点。回退演练的"可用性"因此只有后端证据，没有前端可达证据（M-6）。

### V-44 · V1 阶段定义

**结论：不扎实。五要素里有一条与既有 ADR 和环境正面冲突；"样本外正期望"被写成单测，不可机械执行；冻结动作有未登记的前置。**

- Vision 判据覆盖：4/4 有对应位。
- 高层（`high-level:919-936`）：五要素逐项、基线身份、回退路径，表述清楚；§0.6 明确"恢复双轨存储为 V1 硬要求"（`high-level:83`）。
- 实现（`implementation:718-731`）：`data:internal/lake`、`internal/timescale` 均不存在（`[改造]` 但目录未建，应为新建或先建骨架）；`pkg/backtest`、`pkg/risk`、`analytics` 存在。
- 问题：
  - **[Critical] TimescaleDB 与 ADR-002 及现环境正面冲突。** `docs/adr/adr-002-timescaledb.md:4` 状态为 **Superseded**，裁决记录写明"生产库从未安装 TimescaleDB（pg_extension 只有 plpgsql）"；`tellurion/docker-compose.yml:35` 亦注明"无 TimescaleDB"。而 V-44.P2 要求 hypertable 为硬门禁、I-V44.P2 写"hypertable/回填缺失→不通过"（`implementation:725`）。设计没有说明：装扩展、改 ADR-002 回 Accepted、或把 V1 口径改为"原生 PG 分区 + 可选 hypertable"。三者不选，V1 在设计上就不可通过。
  - **[Critical] "样本外正期望"被写成单测。** I-V44.P5 验收写 `go test ./internal/analysis -run TestV1OOS -v`（`implementation:728`）。OOS 正期望是市场结果 + 扣费 + 退市 + 制度约束的综合报告，不是可断言的单测；写成单测必然诱导"用夹具凑一个正期望"的假实现。应改为"报告 + 门禁判定"，并登记数据窗口与样本量。
  - **[High] 冻结动作有未登记前置。** `core/internal/champion/champion.go:7-9` 明写 b 段未开工，等 `STRATEGY-V2-P1D-EVIDENCE-REGISTRATION` / `FROZEN-V1-IDENTITY`；`strategy/TASKS.md:36-42` 记录"⑦ 写入面未裁决 ⇒ 维持 ⏸"。I-V44.P6 只写"改造 `core:internal/champion`"（`implementation:729`），未把这两个前置与"写入面裁决"列为重开条件。
  - **[Medium] 文件湖与宽表被标 `[改造]` 但目录不存在。** `data/internal` 实测无 `lake`、`timescale`（应为新建）；同类的还有 `analytics` 的 `tca.go`（L-1）。

## 2. 下→上：可行性 → 组合 → 兑现

### 2.1 逐条可行性判定

| 条目 | 现实性 | 隐藏前置 / 缺口 | 判定 |
|---|---|---|---|
| V-34 | 中 | 约束对象未定义；ADT 无单一源；现有 impact 模型 `adv<=0→0` 需改 | **有条件可行** |
| V-35 | 低 | "参数漂移换手"无归因方法；依赖环 | **不可直接开工** |
| V-36 | 低 | 净值/回撤无计算落点；熔断执掌方未定；ACK 语义混用 | **不可直接开工** |
| V-37 | 中 | 到达价无字段设计；与 V-17 双主；tca.go 标错 | **有条件可行** |
| V-38 | 低 | 生产休眠无执行闸门；共用特征丢失；前置 V-08 在环里 | **不可直接开工** |
| V-39 | 低 | 沙箱无网络隔离（能力相反）；MCP 栈未选；authz 无 capability | **不可直接开工** |
| V-40 | 中 | 与现有回测 API 契约冲突未给演进方案；载体未定；与 V-39 环 | **有条件可行** |
| V-41 | 低 | 裁决主体缺失；无检索后端；验收可被 mock 伪造 | **不可直接开工** |
| V-42 | 低 | 无模型来源/推理/版本；ADR 已被判不起草 | **被流程卡死** |
| V-43 | 低 | 参数包无归属；蒸馏无训练链路；与 V-42 环 | **不可直接开工** |
| V-44 | 低 | TimescaleDB 与 ADR/环境冲突；OOS 写成单测；冻结前置未登记 | **被硬门禁卡死** |

结论：11 条中 **4 条有条件可行（V-34/37/40，V-44 的 P1/P3/P4 子项）**，**7 条存在结构性阻塞**。所谓"阻塞"不是写不出代码，而是**按文档当前写法，验收无法通过或无法证明通过**。

### 2.2 组合能否支撑高层能力

**W4 事中风控四件套（V-33/34/35/36）**：
- 能组合出的能力：订单级闸门链（硬边界 → 流量/参与率 → 冷却 → 熔断规则），每一环都有确定性判定和审计，单向串行，符合 L4 定位。
- 组合不出的能力：账户级动态防守。缺三块输入——净值曲线（V-36）、参数漂移归因（V-35）、ADT 单一源（V-34）。所以组合后只能回答"这笔单能不能下"，回答不了"今天这套系统该不该继续交易"。
- 判断：**支撑"订单级风控"，不支撑 vision §6.2 的账户级语义。**

**W4 事后闭环（V-37/38）**：
- 能组合出的能力：账本 → TCA 报告 → 成本模型回灌；环境规则 → 影子记录。
- 组合不出的能力：闭环的最后一步"反哺与休眠"。V-37 的改进对照没有实验设计，V-38 的休眠没有生产闸门，所以"识别到必亏环境后真的停下来""成本假设真的变准"都无法验收。
- 判断：**支撑"诊断"，不支撑"闭环"。**

**W5 智能体与演进（V-39/40/41/42/43/44）**：
- 能组合出的能力：契约结构体 + 注册表 + 门禁规则 + 冻结身份；这些是"纸面治理"。
- 组合不出的能力：三条 vision 主句——"Agent 能安全操作基础设施"（V-39 无协议栈、无网络隔离）、"System One 在延迟预算内给出校准概率"（V-42 无模型）、"V3 蒸馏跑赢 V2"（V-43 无训练链路）。
- 判断：**支撑"文档级治理"，不支撑 §7 的运行时承诺。**

### 2.3 高层组合能否兑现 vision

| 白皮书段 | vision 条目 | 当前组合的兑现度 | 说明 |
|---|---|---|---|
| §6.2 事中风控 | V-33~36 | **部分**（约 50%） | V-33 可兑现；V-34 部分；V-35/V-36 的核心量纲与输入缺失 |
| §6.3 事后风控 | V-37/38 | **部分**（约 50%） | 报告可出；闭环动作缺失 |
| §7.1 MCP 与 Skill | V-39/40 | **不成立** | 安全边界与锁定契约都缺关键决策 |
| §7.2 多 Agent | V-41 | **不成立** | 裁决与检索缺失 |
| §7.3 System One | V-42 | **不成立** | 模型与 ADR 双缺失 |
| §7.4 三阶段 | V-43/44 | **不成立** | V1 卡 TimescaleDB/OOS；V2/V3 无被门禁对象 |

**整体：本段 11 条 vision 中，2 条可兑现（V-33 不在范围，实为 V-34 部分、V-37 部分），5 条部分，4 条不成立。** 问题不是"想法不对"，而是**高层把 vision 的"要什么"翻译成了同义词组，实现把同义词组翻译成了包名清单**，中间缺了"由谁算、算什么、怎么证伪"这三层。

## 3. 横向问题清单（按严重度）

### Critical

| ID | 位置 | 问题 | 建议修法 |
|---|---|---|---|
| C-1 | `implementation:718-731`；`adr-002-timescaledb.md:4,22-35`；`docker-compose.yml:35` | V-44.P2 以 hypertable 为硬门禁，但 ADR-002 已 Superseded、环境未装扩展 | 三选一并写进设计：①装扩展并翻回 ADR-002；②V1 口径改为"原生 PG 分区 + 可选 hypertable"；③把 V1 五要素之一替换为"时序宽表（原生 PG 分区）"并同步 vision |
| C-2 | `high-level:767-784`；`implementation:598-611`；`pkg/risk/manager.go:1-45` | 熔断输入（净值/回撤）与执掌方（core 进程内 vs risk 服务）均未定 | 在 V-36 增加"账户净值/回撤计算器"实现点（建议 `pkg/portfolio` 或 core 新包），并明确熔断裁决归属仓，与 ADR-040 单源纪律一致 |
| C-3 | `implementation:688-701`；`high-level:881-898` | V-42 只有概率的"消费端"，没有概率的"生产端"（模型/推理/版本/延迟测量） | 增加模型服务归属（agent 或新组件）、推理协议、版本冻结、延迟测量环境与预算值 |
| C-4 | `high-level:898`；`tellurion-strategy:docs/TASKS.md:55` | V-42 依赖的 ADR 已被既有裁决"不起草" | 设计中写明复议路径与裁决人，或先把该 ADR 立为 Accepted 再保留 V-42 |
| C-5 | `high-level:824-841`；`implementation:643-656`；`kit/sandbox/runner/runner.go:61` | V-39 承诺网络隔离，现能力明确不支持 | 改为"容器化沙箱 + 网络策略"，或把"网络限制"降为"进程内只读 + 白名单出网代理"，并同步 vision 判据 |
| C-6 | `implementation:596,656,671,701,716` | 依赖图成环：V-35↔V-42、V-39↔V-40、V-42↔V-43 | 用"最小可交付切片"打破环：先做 V-35 的无路由版本、V-40 的契约先行版、V-42 的离线校准版；依赖改写成"切片依赖"而非整条 V 依赖 |
| C-7 | `implementation:90,163,192,326,401` | 依赖图另有环：V-01↔V-17、V-06↔V-08、V-17↔V-22 | 同上，按"字段/接口先行"拆切；并重排 §2 波次 |

### High

| ID | 位置 | 问题 | 建议修法 |
|---|---|---|---|
| H-1 | `high-level:729-936` 各条"关键契约" | 66 个点的契约只有类型名，无字段、无归属仓；跨仓形状（ADTProfile/CapacityConstraint/CircuitBreakerRule/ExecutionAck/StatePayload/SkillInvocation）未进 `contracts` | 为每条给 3~8 个关键字段与归属仓；跨仓形状进 `contracts/{risk,broker,run}`，与本仓实现分离（对齐 ADR-040） |
| H-2 | `implementation:583-596`；`high-level:756` | V-35 的"参数漂移换手"无归因口径 | 定义归因算法（如：参数变化引起的目标仓位差 vs 信号变化差），并给出可复现的计算用例 |
| H-3 | `implementation:613-626`；`implementation:319-321` | V-37 缺到达价字段；与 V-17 共用 `tca.go` 双主 | V-17 账本补 `arrival_price/decision_ts`；`tca.go` 所有权归一给 V-37，V-17.P3 改为"提供账本字段" |
| H-4 | `implementation:628-641` | V-38 无生产休眠闸门 | 增加一条实现点：`pkg/trading` 开仓前消费 `DormancyState`，并给"休眠中拒绝新开仓"的验收 |
| H-5 | `implementation:658-671`；`cmd/analysis/handlers_backtest.go:79-80` | V-40 锁定参数与现有 API 入参冲突，无演进方案 | 明确"新增锁定端点 + 旧端点标记 deprecated"或"版本化 run spec"，并列出受影响调用方（ui/agent） |
| H-6 | `implementation:673-686` | V-41 裁决主体与检索后端缺失；验收可被 mock 伪造 | 定义裁决规则与裁决产物；定义检索方式（先关键词 + 元数据过滤即可）；给人工盲评一致率作为验收 |
| H-7 | `implementation:703-716` | V-43 的 V2 参数包、V3 蒸馏无归属 | 在仓映射中增加参数包与训练链路的归属（建议 `strategy` + `orch`），或把 V3 显式标为"挂起 + 重开条件" |
| H-8 | `implementation:728` | V-44.P5 把 OOS 正期望写成单测 | 改为"报告 + 门禁判定"，明确数据窗口、样本量、退市处理、制度约束与扣费口径，并给出"未达标"的可读失败 |
| H-9 | `implementation:744-763` | 用编号计数（259=259）充当语义对齐自检 | 增加语义对拍表：`V-xx.Pn` 的每条判据 → `I-Vxx.Pn` 的落点字段/测试断言；缺一条即红 |

### Medium

| ID | 位置 | 问题 | 建议修法 |
|---|---|---|---|
| M-1 | `implementation:574-579`、`591-594`、`604-609`、`634-639`、`694-699` | vision 判据在实现层丢失：V-34 run spec/影响对照、V-35 run spec/provenance、V-36 回放归因、V-38 共用特征、V-42 延迟实测/外部 payload 禁止 | 逐条回填实现点，或在高层的"不变量"里显式降级并说明理由 |
| M-2 | `high-level:729-746`；`market_impact.go:34-35` | V-34 约束对象未定义；ADT 无单一源；未知 ADV 被当零冲击 | 定义"目标持仓上限"与"单笔参与率"两条独立约束；ADT 计算唯一落在 data 层；impact 模型改 fail-closed |
| M-3 | `implementation:638,239` | V-38 的"共用 regime/drift 特征"只是口号，现有 `pkg/risk/regime.go` 是均线检测 | 明确特征注册点（复用 V-19 FeatureMap 或 regime 特征目录），并把"同一特征两处实现"列为缺陷 |
| M-4 | `implementation:38,563-564,636,699,728` | 跨仓/集成/报告类验收被写成单测命令 | 验收分三层：单测（确定性逻辑）/ 集成（隔离栈）/ 报告（数据窗口 + 门禁），分别给命令与"未覆盖"记录口径 |
| M-5 | `implementation:745-763` | 自检口径只查存在性，不查语义 | 见 H-9 |
| M-6 | `implementation:72,741`；`implementation:703-731` | ui 无任何 I- 项，V-43/V-44 的对照/回退态不可验收 | 为 V-43/V-44 各补 1 条 `ui:` 实现点，或删掉 W6 的相关承诺 |
| M-7 | `high-level:746,765,784,803,822,841,860,879,898,917,936` | 12 条 ADR 依赖全部无文件；§4 只把 V-41/V-42 列为门槛 | 建 ADR 清单表（编号/标题/状态/阻塞的 V-ID），并把"未 Accepted 不得开工"扩展到全部 12 条 |

### Low

| ID | 位置 | 问题 | 建议修法 |
|---|---|---|---|
| L-1 | `implementation:619-624`；`implementation:725-726` | `[改造]` 指向不存在文件：`analytics/internal/analysis/tca.go`、`data/internal/lake`、`data/internal/timescale` | 标注订正为 `[新建]`；若目录未建，写"先建骨架" |
| L-2 | `high-level:122,517,726` | "见 §0.6 未列"自指矛盾 | 改为"§0.6 未覆盖，属能力扩展"或补入 §0.6 |
| L-3 | `implementation:14` | "报告落在各仓 reports/"，实测 9 仓中 8 仓无 `reports/` | 施工波次第一步统一建目录，或在设计里写明路径以仓库约定为准 |
| L-4 | `implementation:38` | 把 `e2e/v2` 当既有命令写，实测 core 只有 `e2e/{backtest_live,guard,tests}` | 标注 `[新建]` 并在 W0 建立 |
| L-5 | `implementation:649-653` | `kit/authz` 标 `[改造]` 但仅有角色策略，capability 模型是新增 | 拆成"新建 capability + 改造 policy" |

## 4. 修复优先序（建议，不在本轮执行）

1. **P0 去环 + 定裁决**：C-6/C-7 依赖图重写（改成切片依赖）；C-1 TimescaleDB 决策；C-2 净值/回撤归属；C-4 V-42 ADR 复议裁决。
2. **P0 补关键输入**：H-2 换手归因；H-3 到达价字段；H-4 休眠闸门；C-3 模型链路。
3. **P1 契约落地**：H-1 关键契约字段与归属仓；H-5 API 演进；C-5 沙箱能力边界；H-6 裁决与检索。
4. **P1 验收分层**：H-8 OOS 报告化；M-4 三层验收；H-9 语义对拍。
5. **P2 回填与订正**：M-1 判据丢失、M-2 ADT 单一源、M-3 共用特征、M-6 ui 落点、L-1~L-5 标注订正。

## 附录 A：本轮核验方法与证据

- 结构核验：`Select-String` 统计 `V-xx.Pn`（259）与 `I-Vxx.Pn`（259）；逐 ID 分组计数，本段 11 条均为 6 点。
- 路径存在性：`Get-ChildItem` 逐仓核对。存在的：`pkg/risk`（含 `manager.go`/`checkorder.go`/`regime.go`）、`pkg/execalgo`（twap/vwap）、`pkg/marketimpact`、`pkg/trading`、`pkg/backtest`、`internal/champion`；risk `internal/{rule,breaker,event}`；broker `internal/{ackstore,gateway,reconcile}`；agent `pkg/ai/{loop,tools}`、`pkg/aistore`；analytics `internal/analysis`；data `internal/{serving,schema}`；orch `internal/queue`（含 `evidence.go`）；strategy `internal/asset`（含 `promotions.go`/`hash.go`）；kit `authz`、`sandbox/runner`。
- 不存在/需新建：`agent/pkg/ai/{mcp,skill,debate,memory}`、`analytics tca.go/capacity.go/calibration.go/failure_regime_study.go`、`data/internal/{lake,timescale}`、`broker/internal/ledger`、`core/e2e/v2`、`risk/internal/rule/clipper.go`。
- 契约与裁决核验：`contracts/risk` 仅 `errors/scope/snapshot`；`docs/adr/` 无 12 条新 ADR；`adr-002` 为 Superseded；`strategy/docs/TASKS.md:55` 记录参数包 ADR"判定不起草"；`core/internal/champion/champion.go:7-9` 记录 b 段未开工。
- 能力边界核验：`kit/sandbox/runner/runner.go:61` 明确网络出网隔离不支持；`cmd/analysis/handlers_backtest.go:79-80` 接受 `commission_rate`/`slippage_rate`；`pkg/marketimpact/market_impact.go:34-35` 未知 ADV 返回 0；`pkg/risk/regime.go:16-27` 为均线 regime。
- 未覆盖说明：本轮未运行任何测试，未启动隔离栈；"验收命令能否跑通"按"路径/依赖/对象是否存在 + 语义是否可断言"判定，未做真实执行。这是审查范围的边界，不是结论的弱化。
