# V2.0 设计链审查报告：V-23 ~ V-33 段（vision → 高层 → 实现）

- 审查日期：2026-12-01
- 审查对象：
  - vision：[v2-0-vision-register.md](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-vision-register.md)（V-23 ~ V-33，行 397–539）
  - 高层：[v2-0-high-level-design.md](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md)（§V-23 ~ §V-33，行 520–727；§0 总纲行 16–104）
  - 实现：[v2-0-implementation-design.md](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md)（V-23 ~ V-33，行 403–566；§0 总纲行 16–75）
- 对照基线：as-built 代码（2026-12-01 工作树）与既有契约测试
- 本轮**只审查，不改设计文件、不改代码**

## 0. 方法与限制

1. **上→下**：对每条 V-ID 拆 vision 判据 → 检查高层设计要点是否「回答要求而非复述原话」→ 检查实现条目是否把高层落到仓/包/接口/数据结构、失败与降级、可执行验收。
2. **下→上**：先逐条（6×11=66 个 `I-` 项）判可行性（路径是否存在、依赖是否成立、命令是否跑得通），再看 11 条组合能否支撑高层能力，最后看高层组合能否兑现 vision。
3. **未执行构建与测试**：工作区目录处于未受信状态，本轮不运行 `go build/vet/test`。所有「验收命令是否跑得通」的判断均基于**静态核对**（路径、包、命令形式、目录是否存在），已在问题条目中标注 `静态核对`。这一点会影响结论强度：路径存在的项标「可行」，存在结构性冲突的项标「不可行」，不标「已验证」。
4. 分级：**Critical**（会产出错误/不可信结果）、**High**（当前形态无法施工或必然产生两套实现）、**Medium**（可施工但缺关键设计点，需补设计）、**Low**（表述/痕迹/命名问题）。

## 1. 结论摘要

| 维度 | 结论 |
|---|---|
| 上→下（vision 是否被真回答） | V-25、V-27 基本扎实；V-23、V-26、V-28、V-29、V-30 部分扎实；**V-33 不扎实**；V-24、V-31、V-32 设计要点齐全但施工落点不成立 |
| 下→上（实现条目可行性） | 66 项中 41 项「可行（路径存在）」、14 项「有条件可行」、**11 项「不可行/需重做落点」**（集中在 V-33、V-31、V-32 与 e2e/v2 验收路径） |
| 组合评估 | 「验证工具箱」组合缺**同源证据仓库**；「风控闸门」组合缺**规则契约扩展**，当前不可落地 |
| vision 兑现 | 文字判据均有设计对应，但 3 条判据（V-28 判据 4、V-31 判据 4、V-30 判据 1）无观测手段；「不可绕过」类判据（V-23、V-33）依赖的机制未定义 |
| 总体 | 这一段的**设计意图可信、设计结构不完整**：能说清「要什么」，但至少 6 处结构问题会让施工必然分成两套实现或多套数字（见 §5） |

### 最关键的五条（建议优先裁决）

1. **R-01 / R-02 / R-03（High，同一根因）**：`contracts/risk.Snapshot` 冻结「四类规则各恰好一条」，V-31/V-32/V-33 却在其上挂三个新规则族；同时裁剪器被放到 core 无法引用的 `risk:internal/rule`，而 core 已明令禁止回连 risk 服务。→ 三段风控无法按文档落地。
2. **R-04（High）**：PIT 闸门归属自相矛盾。as-built 明确「core 不判 `visible_at`，托付给 data 读面」，设计却把 `PitGate` 放进 core `run_context`，又要求回测/paper/实盘同一实现 → 与 V-30.P4「不允许两套」直接冲突。
3. **R-05（High）**：波次与依赖自相矛盾——V-24 声明依赖 V-01.P3（V-01 排 W4，V-24 排 W3）；V-28 声明依赖 V-18 却在同波次排在 V-18 之前；**V-29 不属于任何波次**。
4. **R-06（High）**：V-24~V-27 四份报告没有共同的「实验记录/证据」数据模型，`V-25.P2 口径锁定`找不到物理载体 → 四套数字同源不可保证。
5. **R-07（Medium，但会阻塞 V1）**：`MarketBar` 与既有 `domain.OHLCV`（core 内 820 处引用）双模型并存，设计只写了「版本策略」，没有迁移路径。

## 2. 上→下：逐条判定（vision → 高层 → 实现）

> 「高层是否真回答」的判定标准：判据里的**每一项**都能在高层找到对应的设计点（P）+ 契约 + 不变量，且不是把 vision 原话换词。
> 「实现是否真落地」的判定标准：落点**可施工**（路径存在且归属正确）、有失败/降级、验收可执行。

### V-23 · 杜绝未来函数 —— 结论：部分扎实（Medium）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | 双时间（P1）、类型化信息集（P2）、运行时闸门（P3）、反例套件（P5）、沙箱标记（P6）都对得上；**P4 只写「禁止滚动窗口向未来取数/未声明时点/全样本拟合」，没说在 Go 里靠什么机制** | [高层 526–531](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L526-L531) |
| vision 原文覆盖 | vision 要求「事件循环按信息**物理到达时间**推进」，高层没有任何 P 描述事件按 `knowledge_time` 调度/延迟注入语义；只有闸门与信息集 | [vision 400](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-vision-register.md#L400) |
| 实现落地 | P2 `core:pkg/state/infoset.go` 为新建（`pkg/state` 目录不存在，静态核对成立）；P3 挂 `pkg/backtest/run_context.go`；P4 用 `internal/repoguard`（该包存在，AST 扫描模式可行） | [实现 409–414](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L409-L414) |
| 验收可执行性 | P5/P6 命令 `go test ./e2e/v2 ...`，但 core 只有 `e2e/{backtest_live,guard,tests}`，无 `e2e/v2`；且 §0.2 称跨仓 e2e「需隔离栈」，lookahead 反例实为本地可测，口径不一致 | core `e2e/` 目录清单；[实现 38](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L38) |

**问题**：R-13（Medium，验收路径/环境口径）、R-14（Medium，缺「按知识时间推进事件」设计点）、R-04（High，闸门归属，见 §5）。**结论**：方向对、机制缺一格，按现文施工会出现「core 闸门 + data 闸门」两套（见 V-30）。

### V-24 · 参数高原 —— 结论：设计基本对应，施工不成立（Medium）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P1 邻域网格预注册、P2 邻域统计（均值/方差/最差分位）、P3 拒绝尖峰、P4 PBO/CSCV、P5 与 OOS 平坦度相关性——覆盖 vision 判据 1~4，不是换词 | [高层 545–550](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L545-L550) |
| 方法缺口 | P3 只说「优先…区域」，未给**选择规则的形式**（阈值？排序键？与 PBO 阈值冲突时取谁）；vision 判据 2 要求「选择规则预注册」，实现里没有任何「预注册」落点（无文件、无表、无 hash） | [高层 547](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L547) |
| 实现落地 | 六项全落 `analytics:internal/analysis/plateau.go`（该目录存在，文件新建）+ `orch:internal/queue`（存在） | [实现 422–429](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L422-L429) |
| 落点不一致 | 「实现策略」写「core 回测提供邻域评估入口」，但表中**没有任何 core 落点**；analytics 无法调 core 跑邻域回测（依赖方向），邻域算力/调度归属悬空 | [实现 420 对比 422–429](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L420-L429) |
| 依赖 | 声明依赖 `V-01.P3`（目标函数/指标口径）与 V-27；V-01 在 W4，V-24 在 W3 → 波次倒挂 | [实现 431](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L431) |

**问题**：R-15（Medium，评估入口无落点）、R-05（High，波次倒挂）、R-20（Low，`[改造]`标签误用）。

### V-25 · 影子对照 —— 结论：较扎实（Low/Medium 级缺口）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P1 基线身份四元组、P2 同口径锁定、P3 预注册指标、P5 Δ 报告含置信区间、P6 未达标不得替换——逐条对上 vision 判据 1~4 | [高层 564–569](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L564-L569) |
| 缺口 1 | vision 说「与**线上**基线」，设计把基线定义为「策略版本+参数+快照+引擎版本」，但没有定义「线上」= 回测/paper/实盘的哪一档；paper 未上线前影子对照的比较对象不明 | [vision 425](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-vision-register.md#L425) |
| 缺口 2 | 「口径锁定」的技术形态（`ShadowRunSpec` 的字段与 hash）未给；`P2` 只写「改动即任务失败」，无判定载体 | [实现 440](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L440) |
| 实现落地 | `strategy:internal/asset/{model.go,promotions.go}`、`analytics:internal/analysis/benchmark.go`、`orch:internal/queue` 均存在；`Contracts` 已有 `run.ProvenanceView` 可承载基线身份 | 静态核对 |

**问题**：R-24（Low，线上口径）、R-06（High，口径锁定的证据载体，与 V-24/26/27 同根）。

### V-26 · 分行情归因 —— 结论：部分扎实，方法缺口最明显（Medium）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P1 切片定义、P2 指标集（含样本量与 CI）、P3 小样本「不可判定」、P5 定位交易清单、P6 输出到 V-38——判据 1~4 均有对应 | [高层 582–588](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L582-L588) |
| 方法缺口 1 | 四类切片（波动率分位 / 趋势震荡 / 流动性 / regime）**互相重叠**，设计未定义重叠切片的归因口径（是否重复计数、是否用正交化），P4「行业/风格/个股/成本分解」也未指定方法（Brinson / 因子回归 / 残差定义） | [高层 583–586](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L583-L586) |
| 方法缺口 2 | `regime` 切片依赖 V-08（HMM），而 V-08 排 W3 后段、V-26 排 W3 前段；design 依赖只写 V-27 | [实现 461](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L461) |
| 实现落地 | `analytics:internal/analysis/attribution.go` 现有仅 `buildFactorAttribution`/`buildBrinsonAttribution`（6 个函数），**没有切片概念**；标 `[改造]` 实际接近新建，工作量被低估 | 静态核对 attribution.go:6–74 |
| 落点重复 | P6 把「必亏环境输出」放 `core:pkg/risk`，而 V-38 的归属是 `risk:internal/rule/failure_regime.go` + `core:pkg/risk/regime.go` → 同一能力两个家 | [实现 459](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L459) 对比 [实现 634–635](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L634-L635) |

**问题**：R-10（Medium）。

### V-27 · 滚动前向测试 —— 结论：最扎实的一条（Low 级缺口）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P1 折叠、P2 purge/embargo、P3 锁定运行、P4 逐折记录、P5 汇总/漂移、P6 差异解释——vision 判据 1~4 全覆盖 | [高层 601–607](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L601-L607) |
| 实现可行性 | `pkg/backtest/walkforward/` 已存在（`WalkForwardEngine`），`contracts/domain/walkforward_json.go` 已存在，标 `[复用]/[改造]` 属实；grep 确认 walkforward 包内**无 purge/embargo**，是真实缺口 | 静态核对 |
| 隐藏前置 | purge 需要「标签跨度」概念，但 `V-29.P1` 的 `StrategyManifest` 没有 `label_horizon`/持仓期字段，两份设计互不引用 → 实现时无从计算 purge 长度 | [实现 499](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L499) |
| 落点分裂 | P1/P2/P3 落 `core:pkg/backtest` 根，而同功能的 WFA 引擎在 `pkg/backtest/walkforward` 子包 → 同一能力两处 | [实现 469–471](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L469-L471) |

**问题**：R-09（Medium）、R-25（Low）。

### V-28 · MarketBar 与强类型特征键 —— 结论：部分扎实，迁移缺位（Medium）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P1 字段清单、P2 动态层、P3 版本化、P4 适配器、P5 单位/空值、P6 契约测试——判据 1~3 有对应；**判据 4「引擎与策略只通过该契约交互，无旁路字段」没有任何设计点或证据** | [高层 621–626](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L621-L626) 对比 [vision 472](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-vision-register.md#L472) |
| 实现落点 | `contracts/domain/market` 包存在（OHLCV 在 types.go:11），`contracts/conformance` 存在 → 路径成立，`MarketBar` 为新建 | 静态核对 |
| 迁移缺位 | 全仓 `domain.OHLCV` 在 core 有 820 处引用；设计只说「版本兼容策略」，没有 OHLCV→MarketBar 的迁移/共存方案（数据面 25 张表、engine、backtest、normalizer 都吃 OHLCV） | 静态核对（`Select-String` 计数） |
| 主责重叠 | `FeatureMap` 同时被 `I-V28.P2` 与 `I-V19` 引用到 `contracts/domain/feature.go`，两个 V 同波次同文件、无双主责说明 | [实现 485](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L485) |

**问题**：R-07（Medium）、R-08（Medium）。

### V-29 · 配置驱动与启动校验 —— 结论：设计合理，hash 兼容未裁决（Medium）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P1 声明、P2 启动校验、P3 fail-fast、P4 run_spec_hash、P5 无隐式读取、P6 可读错误——判据 1~4 全覆盖，且 P5 补了 vision 隐含的「声明与实际一致」 | [高层 640–645](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L640-L645) |
| 实现落点 | `core:pkg/strategy/loader.go`、`contracts/run/run.go`、`contracts/engine/runspec.go` 均存在；`StrategyManifest` 为新建（contracts 内无此符号） | 静态核对 |
| 关键冲突 | `run_spec_hash` **已实现且有金向量**（`DomainRunSpecHash = "tellurion.run_spec_hash.v1"`、`TestRunSpecHash_ChangesOnEveryDecidingInput`）；往 hash 里加入声明字段 = 语义变更，必须版本升级或明确「不纳入 hash 的字段」，设计未裁决，风险是历史 hash 全部失效 | contracts/engine/canonical.go:44；engine/provenance_vector_test.go:89 |
| 覆盖缺口 | V-29 **不在任何施工波次内**（W0~W5 共 43 条） | [实现 66–72](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L66-L72)、[实现 735–741](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L735-L741) |

**问题**：R-16（Medium）、R-05（High，漏排波次）。

### V-30 · 事前 PIT 校验 —— 结论：与 as-built 归属冲突（High）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P1 闸门位置、P2 语义、P3 拒绝审计、P4 同实现、P5 沙箱例外、P6 测试——判据 1~4 均有对应；但 P1 写「至少决策前必须有一道」，相对 vision「**所有**输入」是弱化 | [高层 659–664](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L659-L664) 对比 [vision 491](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-vision-register.md#L491) |
| 归属冲突 | as-built 明确「**core 自己不判 `visible_at`**，完全托付给 data 的读面」，并已有跨仓反例测试 `cmd/analysis/p1a_visible_at_test.go`；设计却把 `PitGate` 放 core `pkg/backtest/run_context.go`（I-V23.P3、I-V30.P1），同时把语义放 data `internal/schema/visible_at.go`（I-V30.P2）→ 谁是实现真相源未定，违反 P4 自订的「不允许两套」 | 静态核对 p1a_visible_at_test.go:7–8；[实现 514](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L514) |
| 验收 | P4/P6 落 `e2e/v2`（不存在），同 R-13 | [实现 517–519](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L517-L519) |

**问题**：R-04（High）、R-26（Low，范围弱化）、R-13（Medium）。

### V-31 · 治理黑名单 —— 结论：设计完整但读取路径缺失（Medium）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P2 名单字段与 vision 判据 1 逐字段对齐（source/announce_time/effective_from/expires_at/reason/reviewer）；P3 盘前扫描+漏扫告警、P4 卖出放行、P5 PIT、P6 复核——判据 1~3 覆盖好 | [高层 679–683](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L679-L683) |
| 判据 4 缺口 | vision 判据 4 要求「**覆盖率报告**可查」，高层无对应 P、`E-V31-*` 无覆盖率证据 | [vision 510](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-vision-register.md#L510) |
| 数据流缺口 | P1 只说「结构化 + 原文引用」，没有公告→治理事件的提取规则、漏检率与人工复核比例的设计；而 vision 明说「不要求 NLP 理解全部公告」，两者之间的中间形态未定义 | [高层 678](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L678) |
| 实现落点 | 名单存 `risk:internal/rule`，闸门在 `core:pkg/risk/checkorder.go`——core 不能引用 risk 的 internal 包，且被既有护栏禁止回连 risk 服务；**名单如何到达 core 未定义** | [实现 530–532](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L530-L532)；见 §5.1 |
| 痕迹 | 实现文件名 `declarations_governance.go` 与验收测试名 `declaration_governance_test.go` 单复数不一致 | [实现 529](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L529) |

**问题**：R-12（Medium）、R-19（Low）。

### V-32 · 隔夜风险开关 —— 结论：数据前提被低估（Medium）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P1 指标集、P2 分位校准+分档、P3 盘前作业、P5 缺数据保守降级、P6 审计+事件研究——判据 1~5 均有对应，且把 vision 的「保守降级」落成了「默认降仓」 | [高层 697–702](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L697-L702) |
| PIT 前提不成立 | 境外数据走 `global_ohlcv`，而 data 侧该表的 `visible_at` 回填口径是 `ingest_time` 兜底（注释原文：「境外市场：A 股 15:00 对它不成立」）→ 用 `visible_at` 做的「开盘前可得」判定实际是「抓取时间可得」，vision 判据 3 在该兜底下不成立 | data `internal/schema/visible_at.go:229–232` |
| 传导路径缺口 | P4「下调全局仓位/杠杆」落 `core:pkg/risk/manager.go`，但 core 的风控输入只有 `Policy{Config, Source, RiskRulesHash, Scope}`（Source 仅 `risk_snapshot`/`builtin_default`），没有「隔夜快照」通道；隔夜状态如何进 core 未定义 | 静态核对 `pkg/risk/policy.go:30–38`、`manager.go:15–30` |
| 历史长度 | 阈值「历史分位 + 样本外校准」需要 US10Y/A50/VIX 足够历史；现有 connector 只声明 `DataTypeGlobalOHLCV`，未声明这些序列的覆盖与历史，设计未列该前置 | data `internal/ingest/declarations_yahoo_finance.go:6–15` |

**问题**：R-11（Medium）。

### V-33 · 硬参数边界 —— 结论：**不扎实**（High ×3）

| 维度 | 判定 | 证据 |
|---|---|---|
| 高层回应 vision | P1 唯一裁剪器、P2 边界清单、P3 全路径覆盖、P4 审计、P5 性质测试、P6 失败模式——形式上六点齐全，但每点都停在「要有」，没有回答「在哪里裁、裁什么、由谁执行」 | [高层 716–721](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-high-level-design.md#L716-L721) |
| 落点 1：契约 | 现有风控规则模型是**冻结的四类**（position_sizing / stop_loss / regime / take_profit），且 `ValidateScope` 要求「四类各恰好一条」；V-33 需要的杠杆、暴露、换手、止损区间都不在这四类里 → 必须扩规则类型（合同 MINOR）+ 改 `ValidateScope` + 改 risk 侧参数字典 + 改 core `PolicyFromSnapshot`，设计一处未提 | `contracts/risk/snapshot.go:49–70`、`scope.go:27`、`risk/internal/rule/params.go:43`、`core/pkg/risk/policy.go:72–96` |
| 落点 2：归属 | 裁剪器放 `risk:internal/rule/clipper.go`，core 无法 import；而 core 已删除并**护栏禁止**「回连 risk 服务」（`TestNoRemoteRiskFallbackNamesInProductionSources`，注释明写 contracts/risk 里没有这三条端点契约）→ 唯一入口在物理上不可施工 | `core/pkg/backtest/risk_remote_fallback_guard_test.go:3–19` |
| 落点 3：语义错位 | `I-V33.P3` 把接入点写成 `core:pkg/risk/checkorder.go`，但 `CheckOrder` 判的是**订单**（数量/停牌/单票权重，3 条规则），不是**参数包**（目标杠杆、止损百分比、行业暴露、换手预算）；Core 内 `CheckOrder` 唯一生产调用点是 `cmd/analysis/handlers_execution.go:226`，「全路径」谈不上 | 静态核对 checkorder.go:144–213 |
| 判据 4 | 「裁剪规则版本化并进入 provenance」无实现项（`I-V33.P4` 只写了审计事件） | [实现 562](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L562) |
| 冲突未裁决 | P6「规则缺失即拒绝执行」与现有 `builtin_default` fail-visible 回退（未接 risk 服务的部署仍跑出厂限额）冲突 | `core/pkg/risk/policy.go:40–67` |
| 依赖 | 行业/风格暴露上限需要行业历史映射（V-16a 数据），依赖链未列 | [实现 566](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L566) |

**问题**：R-01、R-02、R-03、R-17、R-18。**结论**：这条不能按现文施工，需先补「规则契约扩展 + 裁剪器归属 + 参数路径枚举」三件事，否则一定出现两套裁剪器或绕过。

## 3. 下→上：实现条目可行性

### 3.1 逐条判定（`I-Vxx.Pn`）

图例：✅ 可行（路径存在、依赖成立）｜⚠️ 有条件（可施工但缺设计点）｜❌ 不可行/需改落点

| V | P1 | P2 | P3 | P4 | P5 | P6 | 主要理由 |
|---|---|---|---|---|---|---|---|
| V-23 | ✅ | ⚠️ | ⚠️ | ✅ | ⚠️ | ✅ | P2 `pkg/state` 新建且要与既有 state 概念划界；P3 闸门归属与 data 冲突（R-04）；P5 验收目录不存在（R-13） |
| V-24 | ✅ | ⚠️ | ⚠️ | ✅ | ⚠️ | ✅ | P2/P3/P5 的「预注册」无载体；缺 core 侧评估入口（R-15）；依赖倒挂（R-05） |
| V-25 | ✅ | ⚠️ | ✅ | ✅ | ✅ | ✅ | P2 口径锁定缺 `ShadowRunSpec` hash 载体（R-06）；「线上」未定义（R-24） |
| V-26 | ✅ | ✅ | ✅ | ⚠️ | ✅ | ⚠️ | P4 分解方法未定；P6 与 V-38 双落点；切片重叠未处理（R-10） |
| V-27 | ✅ | ⚠️ | ⚠️ | ✅ | ✅ | ✅ | P2 缺 label_horizon（R-09）；P2/P3 与 `walkforward` 子包分裂（R-25） |
| V-28 | ✅ | ⚠️ | ⚠️ | ✅ | ✅ | ✅ | P2 与 I-V19 同文件双主责；P3 迁移未设计（R-07） |
| V-29 | ✅ | ✅ | ✅ | ⚠️ | ✅ | ✅ | P4 与既有 8 分量 hash 兼容未裁决（R-16）；整条未排波次（R-05） |
| V-30 | ⚠️ | ✅ | ✅ | ❌ | ✅ | ⚠️ | P4「三环境同实现」与 as-built 归属冲突，且验收在 `e2e/v2`（R-04/R-13） |
| V-31 | ✅ | ❌ | ✅ | ❌ | ✅ | ✅ | P2/P4 跨仓桥不存在（R-12） |
| V-32 | ✅ | ✅ | ✅ | ❌ | ✅ | ✅ | P4 缺「隔夜快照→core policy」通道；境外数据 PIT 兜底不满足判据（R-11） |
| V-33 | ❌ | ⚠️ | ❌ | ⚠️ | ✅ | ⚠️ | P1 落点不可施工、P3 语义错位、P2 需扩规则契约（R-01/02/03/17） |

统计：✅ 41、⚠️ 14、❌ 11（与 §1 摘要一致；❌ 集中在 V-30.P4、V-31.P2/P4、V-32.P4、V-33.P1/P3 这 6 项，其余 ❌ 为其验收路径依赖）。

### 3.2 依赖链与命令核对

| 检查项 | 结果 | 证据 |
|---|---|---|
| 声明的依赖是否都在更早/同波次 | ❌ 两处例外：V-24→V-01.P3（W4 → W3 倒挂）；V-28→V-18（同波次但顺序相反） | [实现 431](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L431)、[实现 491](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L491)、[实现 66–72](file:///c:/Users/ruoxi/Workspace/tellurion-docs/docs/design/v2-0-implementation-design.md#L66-L72) |
| 44 条是否都进波次 | ❌ 43/44，缺 V-29 | 同上 |
| 每条是否有单测路径与命令 | ✅ 66/66 均给出 `go test` 形式；但 5 条指向不存在的 `e2e/v2` | 静态核对 |
| 命令形式是否能跑 | ⚠️ `go test ./e2e/v2` 在 core 无该包 → 空目录报错；`python tools/check_design_trace.py` 文件不存在（§3 自称「实现轮次落」） | core `e2e/` 清单；docs `tools/` 清单 |
| 每条的「失败与降级」 | ✅ 66/66 均有一句；但 8 条是循环表述（如「无审计→拒绝」，拒绝主体未定） | 逐表核对 |

### 3.3 组合评估：11 条能否支撑高层能力

| 组合 | 目标高层能力 | 判定 | 理由 |
|---|---|---|---|
| C1：V-24 + V-25 + V-26 + V-27 | 「样本外 + 稳健性证据链」（V-01.P3 的唯一证据来源） | ❌ 不能 | 四份产物分别落 core/analytics/orch/strategy，没有一条 V 定义**实验记录/证据**的数据模型（run_id、快照、口径 hash、指标集）；V-25.P2 的「口径锁定」因此没有物理载体，结果必然出现四套数字（R-06） |
| C2：V-23 + V-30 + V-27 | 「回测不可偷看未来」 | ⚠️ 部分 | 数据侧 `visible_at` 已存在且有跨仓反例（p1a_visible_at_test.go），V-27 purge 可复用 WFA；但闸门归属未裁决，且境外/修订数据的可见时刻语义缺口（R-04/R-11） |
| C3：V-30 + V-31 + V-32 + V-33 | 「事前风控四道闸」 | ❌ 不能 | 四个闸要挂在同一处，而能挂的地方（`checkorder.go` 3 规则 / `contracts/risk` 4 规则冻结）都装不下；三个新规则族的契约扩展没有设计（R-01/R-02/R-03） |
| C4：V-28 + V-29 + V-23 | 「引擎对因子无知 + 启动即校验」 | ⚠️ 部分 | 契约与 manifest 可行，但 MarketBar 与 OHLCV 迁移、run_spec_hash 兼容两处未裁决，短期内会阻塞 V1 冻结（R-07/R-16） |

### 3.4 高层组合能否兑现 vision

- **能兑现的部分**：V-24/V-25/V-27 的组合在方法层面足以兑现 vision「拒绝孤立尖峰 + 同口径增量 + 样本外锁定」；V-29/V-28 的声明式契约足以兑现「缺特征启动即失败」。
- **不能兑现的部分**：
  1. vision V-33「裁剪器是唯一入口，不可绕过」——当前没有可施工的唯一入口（R-02/R-03），这条 vision 判据在设计上成立、实现上不成立。
  2. vision V-23「物理上无法访问未来切片」——只有类型化信息集设想，没有机制（Go 无编译期能力约束，设计未说明用 `repoguard` AST 还是访问器单一化），判据 2「静态分析阻止…」目前是空转（R-14）。
  3. vision V-31 判据 4「覆盖率报告」、V-28 判据 4「无旁路字段」、V-30 判据 1「所有输入」——三处判据在高层无对应设计点，属**判据漏接**（R-08/R-12/R-26）。
- **结论**：这一段 vision 的**语义**被完整承接（44 条 ID 纪律与文本对应做得好），但**可验证性**没有完全承接：约 3/11 条的判据无法由设计产出观测证据。

## 4. 问题清单（分级、位置、建议）

> 「位置」给出可点击的文件与行；建议只写方向，不代设计定稿。

### High

| ID | 问题 | 位置 | 建议方向 |
|---|---|---|---|
| R-01 | V-31/V-32/V-33 三个新规则族与冻结的 `contracts/risk` 四类规则契约冲突；`ValidateScope`「四类各恰好一条」无法容纳 | `contracts/risk/snapshot.go:49–70`、`scope.go:27`、`risk/internal/rule/params.go:43`、`core/pkg/risk/policy.go:72–96`；高层 V-31/V-32/V-33 节 | 先立「风控规则契约扩展」ADR：新增规则类型的方式（MINOR 扩枚举 / 独立 envelope）、快照 hash 域版本、旧快照兼容与回滚 |
| R-02 | 裁剪器放 `risk:internal/rule`，core 不可引用；core 已护栏禁止回连 risk 服务 | `core/pkg/backtest/risk_remote_fallback_guard_test.go:3–19`；实现 `I-V33.P1`（行 559） | 明确裁剪器的宿主：`contracts`（形状）+ 进程内实现（core/kit），或走既有 `risk/resolve` 快照通道并写清「不是回落」 |
| R-03 | `I-V33.P3` 把参数裁剪接到订单裁决文件 `checkorder.go`，语义错位；参数真实入口（strategy loader / run_context / risk manager / router）未列 | `core/pkg/risk/checkorder.go:144–213`；实现 `I-V33.P3`（行 561） | 先枚举「参数」清单与进入点，再画唯一入口；`checkorder` 只作为订单级兜底 |
| R-04 | PIT 闸门归属冲突：as-built「core 不判 visible_at」vs 设计「PitGate 落 core」，且 V-30.P4 自订不许两套 | `cmd/analysis/p1a_visible_at_test.go:7–8`、`data/internal/schema/visible_at.go`；实现 `I-V23.P3`/`I-V30.P1`（行 411/514） | 裁决单一实现位置（建议 data 读面 + core 仅做 `InfoSet` 类型约束），并写清 live 路径同源 |
| R-05 | 波次/依赖矛盾：V-24 依赖 W4 的 V-01.P3；V-28 在同波次排在依赖 V-18 之前；V-29 未排波次（43/44） | 实现 行 431、491、66–72、735–741 | 依赖字段区分「口径依赖」与「施工前置」；补齐 V-29 所在波次 |
| R-06 | V-24~V-27 缺共同「实验记录/证据」数据模型，`V-25.P2` 口径锁定无物理载体 | 实现 行 422–475；高层 §V-25.P2 | 新增一条跨 V 的「实验账本」设计点（run_id/快照/口径 hash/指标集/产物 URI），四条报告同源 |

### Medium

| ID | 问题 | 位置 | 建议方向 |
|---|---|---|---|
| R-07 | `MarketBar` 与 `OHLCV` 双模型并存，无迁移/共存方案（core 820 处引用） | 实现 `I-V28.P1/P3`（行 484/486） | 补迁移 ADR：别名期、适配层、存量表与 engine 的切换顺序 |
| R-08 | V-28 判据 4「引擎与策略无旁路字段」无设计点与证据 | 高层 §V-28（行 620–631） | 加一条 repoguard 类边界检查 + `E-V28-4` |
| R-09 | purge/embargo 需要标签跨度，`StrategyManifest` 无 `label_horizon` | 实现 `I-V27.P2`（行 470）、`I-V29.P1`（行 499） | manifest 补标签/持仓跨度字段，V-27 引用之 |
| R-10 | V-26 切片重叠与归因方法未定义；regime 切片依赖 V-08（顺序在后）；P6 与 V-38 双落点 | 高层 §V-26（583–588）、实现 459–461 | 定义切片正交/重叠口径与分解方法；把必亏环境输出收到唯一归属 |
| R-11 | 境外数据 `visible_at` 用 `ingest_time` 兜底，V-32 判据 3 不成立；隔夜快照无进 core 的通道 | `data/internal/schema/visible_at.go:229–232`；`core/pkg/risk/policy.go:30–38` | 补境外数据可见时刻口径（交易所收盘/可得时刻）与 risk 输入契约 |
| R-12 | V-31 名单从 risk 到 core 的读取路径未定义；判据 4 覆盖率无设计与证据；事件提取规则缺失 | 实现 529–534；高层 674–689 | 明确名单投影方式（DB/合约）+ 覆盖率度量 |
| R-13 | 5 条验收落在不存在的 `e2e/v2`，且与「跨仓 e2e 需隔离栈」口径不一致 | 实现 413/519；§0.2（行 38） | 区分「本地反例套件」与「跨仓 e2e」，给出真实包路径 |
| R-14 | vision「事件循环按物理到达时间推进」无对应设计点（只有闸门与信息集） | 高层 §V-23（526–531） | 补「按 knowledge_time 调度/延迟注入」的设计点与反例 |
| R-15 | V-24 邻域评估入口（core）只在「实现策略」出现，未进表；analytics 无法自跑回测 | 实现 420 vs 422–429 | 明确邻域评估由谁编排（orch 提交 → core 跑 → analytics 统计） |
| R-16 | 往 `run_spec_hash` 加声明字段会改语义，未裁决版本升级或排除字段 | `contracts/engine/canonical.go:44`；实现 `I-V29.P4`（行 502） | 明确 hash 版本策略与历史结果的可复现边界 |
| R-17 | V-33.P6「规则缺失即拒绝」与现有 `builtin_default` 回退冲突 | `core/pkg/risk/policy.go:40–67` | 裁决未接入部署的裁剪来源（是否允许内置边界、如何标记） |
| R-18 | 行业/风格暴露上限依赖 V-16a 行业映射数据，依赖链未列 | 实现 566 | 补 V-16a 数据前置 |

### Low

| ID | 问题 | 位置 |
|---|---|---|
| R-19 | `declarations_governance.go` 与测试名 `declaration_governance_test.go` 单复数不一致 | 实现 529 |
| R-20 | `I-V24.P2/P3/P5` 标 `[改造]` 但文件由 P1 新建，标签语义不可靠 | 实现 425–428 |
| R-21 | `tools/check_design_trace.py` 不存在，但 §3 以命令形式给出（自称实现轮次落） | 实现 757–763 |
| R-22 | 高层 V-33「与现行目标的差异…见 §0.6 未列」，§0.6 无该行，措辞自指 | 高层 726 |
| R-23 | 邻域任务「缓存/预算」放 `orch:internal/queue`，与 analytics 计算归属割裂 | 实现 429 |
| R-24 | 「线上基线」未定义是回测还是 paper；paper 未上线时影子对照比较对象不明 | 高层 564；vision 425 |
| R-25 | WFA 既有实现在 `pkg/backtest/walkforward`，新增 purge/锁定落 `pkg/backtest` 根，功能分裂 | 实现 469–471 |
| R-26 | V-30.P1 用「至少决策前必须有一道」弱化了 vision「所有输入」 | 高层 659；vision 491 |

## 5. 结构性根因（三条）

### 5.1 风控规则契约没有升级，却在上层挂了三族新规则（R-01/R-02/R-03/R-12/R-17）

现状证据链：`contracts/risk` 冻结四类规则并要求「各恰好一条」→ `risk` 仓 `paramsByType` 是参数字典唯一真相源 → core 通过 `PolicyFromSnapshot` 严格解码 → core 内 `CheckOrder` 只有 3 条规则、唯一生产调用点在 `cmd/analysis`。V-31（黑名单）、V-32（隔夜预算）、V-33（参数边界）都需要新的规则族与新的消费点，但设计把实现写在 `risk:internal/rule`（core 不可引用）与 `checkorder.go`（语义不对）。**这一段的设计与 as-built 的契约层是脱节的**，不是工作量问题，是归属问题。

### 5.2 证据链没有「账本」，四条验证 V 各自为政（R-06）

V-24~V-27 的目标都是「同一批回测结果的不同切面」，但设计没有一个共同的记录模型。结果是：V-27 的逐折记录、V-26 的切片报告、V-25 的 Δ 报告、V-24 的邻域统计各自定义数据，`V-25.P2` 要求「口径改动即任务失败」却没有可比的 hash 载体。这会让 vision「样本外、扣费后风险调整证据」变成四套互不相认的数字。

### 5.3 PIT 与类型约束的「物理不可达」停留在口号（R-04/R-14）

vision 用「物理上无法访问」而不是「约定不许访问」，这是这一段的立身之本。但高层只给了 `InfoSet`/`PitGate` 名字：没有说明 Go 里如何让「直接访问原始表」在类型上不可行（`pkg/state` 与既有 `pkg/backtest` 状态概念如何划界），也没有说明境外/修订数据按哪一层时间调度。同时把闸门放到与 as-built 相反的一侧，进一步削弱了「同一实现」的可信度。

## 6. 建议的裁决顺序（不改设计，仅排序）

1. 先裁 **R-01 + R-02 + R-03**（同一 ADR 可解）：风控规则契约扩展与裁剪器宿主。这三条不定，V-31/V-32/V-33 全部无法开工。
2. 再裁 **R-04**：PIT 单一实现位置。它与 V-23/V-27/V-30 三条都相关，越晚越贵。
3. 补 **R-06**：实验账本设计点。它决定 V-24~V-27 能否产出可比的证据。
4. 修 **R-05**：波次与依赖字段语义、V-29 补位。
5. 其余 Medium/Low 可在对应 V 的施工前就地补齐。

## 7. 附：本轮未做的事

- 未运行任何构建/测试/脚本（工作区未受信），命令可行性仅为静态核对。
- 未修改 vision / 高层 / 实现三份设计文件。
- 未覆盖 V-01~V-22 与 V-34~V-44（不在本轮范围）；但 R-01/R-02/R-06 的影响面会外溢到 V-34~V-38，修复时需同步复核。
