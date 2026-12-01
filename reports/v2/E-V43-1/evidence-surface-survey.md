# E-V43-1 · 晋级通路的证据面调查（只查不改）

- 会话/任务：`W5-EVIDENCE-SURFACE-SURVEY`（独立复核后续；上游 `STRATEGY-V2-W5-V43-STAGE-GATE`）
- 日期：2026-12-01
- 范围：12 个仓的只读代码调查。**未改任何生产代码**；本目录只放调查件与「未覆盖」说明。
- 起因：`cmd/analysis/champion_stage_source.go` 的 `Snapshot` 只投影阶段、不组装证据，
  真实 HTTP 路径上任何晋级恒被拒为 `missing_evidence`。要判的是「该由谁供证据、现在有什么」。

## 0. 一句话结论

四类证据里，**只有 `strategy_identity` 具备「真实产出 + 持久化 + 读面」三件齐**；
`shadow_comparison` 只有计算函数、没有读面、也没有把结论存进任何库；`oos_conclusion`
有计算但**不落库**；`v1_elements` 只有文件级报告且只覆盖两项。所以晋级通路在 core 端
端到端跑不通是**证据面的结构性缺口**，不是 handler 少写一段映射。

## 1. 逐项调查

### 1.1 `strategy_identity`（core `champion.Identity` 七项）

| 问题 | 答案 | 证据 |
|---|---|---|
| 谁产出 | 每个回测 run 收尾时由引擎写 `quant.run_provenance`：`run_spec_hash` / `dataset_snapshot_hash` / `artifact_hash` / `version_hash` / `strategy_ref_input` / `params_json` / `params_hash` / `seed` / kernel 等 | `pkg/backtest/provenance.go:431-445`、`pkg/storage/run_provenance.go:44-62` |
| 什么条件 | 一次 run 正常收尾（有结果行）；`run_id` 主键 + 四 hash 防漂移 | 同文件 74-120 |
| 读面 | **HTTP**：`GET /api/backtest/{id}/provenance`，返回 run_id / run_spec_hash / dataset_snapshot_hash / strategy_ref / version_hash / seed / params_hash / kernel / result_status | `cmd/analysis/handlers_backtest_provenance.go:51-65`、`cmd/analysis/api_index.go:55` |
| 坐标 | `run://{run_id}`（HTTP 资源）+ 列名；`strategy_ref` 直接可回查 | 同上 |
| 库里有没有 | **有**（PG `quant.run_provenance`） | `pkg/storage/run_provenance.go:44` |
| 缺口 | ① `data_version` 不在表里，运行时由 data 服务 `GET /datasets/resolve` 的 `metadata.data_version` 现取（`cmd/analysis/wiring/dataset_version.go:35,81,131`）；② `comparison` 起止区间不在列里，只能从 `params_json`（RunSpec 快照）解；③ 列清单**冻结在 QT-63**，加列要三仓同批（`cmd/analysis/backtest_locked_params.go:42`） | 同左 |

**判定：可接。** 七项里 5 项现成、2 项可派生（现取 + 解 JSON），不需要新增存储。

### 1.2 `shadow_comparison`（`ReportRef/Completed/Basis/Baseline/Candidate/MetricsTotal/MetricsFailed`）

| 问题 | 答案 | 证据 |
|---|---|---|
| 谁产出 | analytics `analysis.EvaluateShadow` 出 `ShadowDeltaReport`（含 `Samples` / `Constraints` / `ConstraintsOK` / `Complete` / `Verdict`）；前置：预注册指标表已封存 + 指纹一致 | `tellurion-analytics/internal/analysis/shadow.go:67-99` |
| 什么条件 | 有 baseline / candidate 两条 `ShadowSeries`，且注册表 sealed、指纹匹配 | 同文件 83-100 |
| 调用点 | **只有它自己的测试**（`shadow_test.go:37,92,107,111,119,133`）；analytics 路由表里**没有 shadow 端点** | `tellurion-analytics/internal/httpapi/api.go:63-72` |
| 存储 | analytics 有报告存储（`Service.GetReport`，PG），但 shadow 从不入报告；orchestration 有 `kind=shadow` 证据，但载荷只有 `candidate_run_id` / `baseline_run_id` / `baseline_run_spec_hash` / `shadow_spec_hash`，**没有 Complete、没有指标条数** | `tellurion-orchestration/internal/queue/shadow.go:181-193`、`.../queue/evidence.go:34-52` |
| 读面 | 无结论读面。能取到的只有 orchestration `GET /api/runs/{id}/evidence`（按 run 列 kind 记录，`/api/runs/{id}/evidence-attempts` 列失败尝试） | `.../httpapi/api.go:96,232`、`.../httpapi/evidence.go:3,62` |
| 消费者 | strategy `ShadowComparison`（`promotions.go:250-270`）要求 `report_ref` + `basis` + 双身份 + 逐条指标 `Met`，**结构校验有了，但没有任何生产路径产出这份凭证** | `tellurion-strategy/internal/asset/promotions.go:250-292` |
| 坐标 | 约定字符串 `orch://evidence/...`（测试里这么写），但 evidence kind 白名单只有 replay / correlation / reuse / reuse_conflict / shadow / skill，**没有可寻址的 shadow 报告正文端点** | 见上 |

**判定：三件都不齐** —— 计算函数有、接线没有、结论没有落库、没有读面。

### 1.3 `oos_conclusion`

| 问题 | 答案 | 证据 |
|---|---|---|
| 谁产出 | core `POST /api/walkforward` 计算 `domain.WalkForwardReport`（`OverallPass` / `PassRate` / `AvgTestSharpe` / `StabilityScore`），batch 侧另有内存报告表 | `pkg/backtest/walkforward/walkforward.go`（报告聚合）、`pkg/backtest/batch/batch.go`（`reports map`，进程内） |
| 什么条件 | 有行情数据 + 窗口参数 + 隔离带；HTTP 入口强制显式 gap（本会话前序） | `cmd/analysis/handlers_walkforward.go` |
| 持久化 | **没有**。handler 直接序列化响应；`quant.run_analysis_artifacts` 只注册了两种 kind：`portfolio-snapshot` / `factor-exposures` | `cmd/analysis/handlers_walkforward.go:192`、`internal/analysisartifact/contract.go:13-16` |
| 读面 | 无。登记账本里的 `oos_report_ref` 只是字符串坐标（`pkg/domain/factor_registration.go:253-254`），测试里写成 `orch://evidence/oos/<id>`，但 orchestration evidence kind **没有 oos**，这个坐标目前不可解析 | `pkg/domain/factor_registration_test.go:23`、`.../queue/evidence.go:34-52` |
| 库里有没有 | **没有**（既无表、也无 evidence kind） | 同上 |

**判定：不可接。** 必须先落库（或入 evidence 账本）再谈读面。

### 1.4 `v1_elements`（文件湖 / 宽表 / 事件引擎 / 风控防火墙 / OOS+身份）

| 问题 | 答案 | 证据 |
|---|---|---|
| 谁产出 | 目前只有 core 侧一份 `E-V44-1` 报告，且自述只覆盖「事件引擎门 + 风控防火墙门」两个腿；文件湖/宽表归 data（W1），OOS+身份归 `E-V44-2`、冻结归 `E-V44-3` | `reports/v2/E-V44-1/k3-authority-firewall.md:1-8` |
| 现有产物 | `reports/v2/E-V44-1/` 只有 `k3-authority-firewall.md` + `mutation.log`；`E-V44-2` / `E-V44-3` 目录**不存在** | 目录清单 |
| 读面 | 无（纯文件）；没有 metrics.json / CSV 之类的机器可读形状 | 同上 |
| 坐标 | 文件路径（`reports/v2/E-V44-1/...`） | 同上 |
| 库里有没有 | 没有 | — |

**判定：只能文件级人工核对，不能自动取。** 五要素里还有三项没有报告。

## 2. 12 仓扫描（关键词命中规模，仅陈述事实）

`shadow|OOS|evidence|champion|Identity` 正则命中文件数（Go 源码）：

| 仓 | Go 文件 | 命中文件 | 与四类证据的关系 |
|---|---|---|---|
| tellurion（core） | 1018 | 167 | identity 产出+存储+读面；OOS 计算（不落库）；V1 门禁 |
| tellurion-orchestration | 113 | 71 | **证据账本 + 读面**（`/api/runs/{id}/evidence`），kind 无 oos/v1 |
| tellurion-data | 204 | 48 | `GET /datasets/resolve`、`/datasets/{hash}/identity`（data_version 来源） |
| tellurion-analytics | 117 | 44 | `EvaluateShadow` 计算函数（internal，无 HTTP 路由） |
| tellurion-agent | 326 | 43 | 关键词命中集中在编排/客户端；未发现四类证据的产出或存储 |
| tellurion-strategy | 62 | 15 | `ShadowComparison` 消费形状 + `PromotionEvent` 留痕；无产出者 |
| tellurion-kit | 96 | 16 | HTTP 客户端等基础设施；无证据产出 |
| tellurion-contracts | 103 | 9 | `domain.WalkForwardReport` 等 DTO；无证据包契约 |
| tellurion-risk | 72 | 7 | 风控规则；与五要素的「防火墙」判据相关，非证据读面 |
| tellurion-broker | 29 | 0 | 无 |
| tellurion-ui | 1 | 0 | 无 |
| tellurion-docs | 0 | — | 设计原文与 ADR（判据来源） |

## 3. 两个候选方案

### 方案 A：core 新建证据读取面（`pkg/evidence` + 各仓客户端）

**动哪几个仓**：core（新增 `pkg/evidence`、`cmd/analysis` 装配、`champion_stage_source` 接线）、
analytics（新增 shadow 报告读面）、orchestration（若要 OOS，先加 oos kind 或落库）、data（已有）。

**冻结面**：
- contracts（若新增证据包 DTO / 坐标规范，要走契约变更评审）；
- `quant.run_provenance` 列清单（QT-63，加列三仓同批）；
- `docs/v1-champion.md` 七项身份；
- ADR-045 D8（证据账本归 orchestration）—— A 建的是「读取面」而非账本，但要在 ADR 记一笔
  免得后来人把它当第二本账。

**失败语义**（两种方案都必须一样）：
- 读面返回三态：`present` / `absent` / `unavailable`；
- `absent` ⇒ 进 `missing` 清单（gate 判 `missing_evidence`）；
- `unavailable`（超时/5xx/鉴权失败）⇒ 整个请求 503，**不得降级成「没证据」**，
  否则把平台故障说成「对方没做」；更不得默认放行。

**E-V43-1 何时可能真通过**：core P1 腿（已落）+ shadow 结论可读 + OOS 结论可读 +
V1 五要素机器可读且 E-V44-1/2/3 齐 + `I-V43.P2` 判定口径落地。缺一项都只能写「不可判定」。

**代价**：4 个仓、2~3 个新读面、可能触发 contracts 评审；坐标在 core 侧被「重新解释」，
与 orchestration 账本存在两套真相的风险。

### 方案 B：由 orchestration（或 analytics）提供「证据包」端点，core 只消费成品

**动哪几个仓**：orchestration（证据包端点 + 扩展 evidence kind：shadow 报告正文、oos、v1）、
analytics（把 `ShadowDeltaReport` 产出后**入账**到 orch，而不是只留在函数返回值里）、
core（只改 `champion_stage_source`：调一个端点、把 `status` 映射进 `StageRequest.Evidence`）。
strategy / data / contracts 原则上不动。

**冻结面**：
- orchestration 的 evidence kind 白名单与各 kind 的载荷校验（`queue/evidence.go:236-249`）
  —— 这是 `I-V43.P5` 自己的面，改它要在其台账登记；
- 既有 wire 形状（`GET /api/runs/{id}/evidence` 的响应字段只增不改）；
- ADR-045 D8 完全成立（账本仍在 orch，core 不建第二本）。

**失败语义**：证据包端点对每类证据返回 `{status: present|absent|unavailable, ref, payload_hash}`；
core 只把 `present` 填进闸门；`absent` 留空并进 `missing`；`unavailable` ⇒ 端点整体 503、
core 透传 503。**不允许「缺」和「读不到」共用一个 200 空数组。**

**E-V43-1 何时可能真通过**：与 A 相同的四条件，但跨仓依赖集中在 orch 一处；
`I-V43.P2` 判定口径仍要 `I-V42.P1~P3` 先落地。

**代价**：2 个仓（orch + core），但前提是先解决「shadow 报告入账」这条**生产者缺失**；
否则端点只能返回 `absent`，等于把空数组包装得更正式。

### 倾向（供裁决，不在本单执行）

**B 更贴合既定设计**：证据账本归口 orchestration（`I-V43.P5`、ADR-045 D8），core 只该做
「消费 + 判定」；A 会让 core 同时持有「判定」和「取证据」两套逻辑，日后容易出现两套坐标。
但 B 必须先补一条工单：**shadow 报告入账**（analytics 产出 → orch 存 `kind=shadow` 扩展载荷 →
可读），这是当前最实的缺口；OOS 同理（先入账，再谈证据包）。因此建议的工单切分是
`B1 shadow/OOS 报告入账` → `B2 证据包端点（三态）` → `B3 core 消费与 503 语义`。

## 4. 对本条验收的影响

- E-V43-1 **当前不可判定**，且理由已收敛为：shadow 无结论落库/读面、OOS 无落库/读面、
  V1 五要素只覆盖两项、P2 判定口径未落地。
- 无论 A/B，只有四条件同时成立才可改判为通过；在此之前 COVERAGE 里只能登记本调查件，
  不得写成「通过」或「暂缓」。

## 5. 复核入口（只读，可直接重跑）

```
grep -rn "EvaluateShadow(" c:\Users\ruoxi\Workspace\tellurion-analytics   # 只有 shadow_test.go
grep -n  "pattern:" tellurion-analytics/internal/httpapi/api.go            # 无 shadow 路由
grep -n  "EvidenceKind" tellurion-orchestration/internal/queue/evidence.go # 无 oos / v1
grep -n  "run_provenance" tellurion/pkg/storage/run_provenance.go          # 列清单（QT-63 冻结）
grep -n  "UNCOVERED" tellurion/internal/repoguard/v2_evidence_test.go      # 本目录的登记规则
```
