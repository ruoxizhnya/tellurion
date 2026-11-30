# W2 表达式 DSL 与因子链路 · core 登记

- 会话/任务：`CORE-V2-W2-EXPRESSION-DSL`（W2 第二批：I-V09.P1~P6 → I-V04.P3 → E-V09-4）
- 登记日：2026-12-02
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W2 施工单 ⑭ / ㉓、§3 验收矩阵

## [T] 单测证据

- `E-V09-1` — 非法语法拒绝与执行边界（`pkg/expression` 的 `TestRejectNonTuring` / `TestOperatorSpec`；`pkg/strategy` 的 `TestDSLBoundary` + `internal/repoguard` 的 `TestDSLExecutionBoundary`；破坏验证留痕见 `reports/v2/E-V09-1/mutation.log`）
- `E-V09-2` — 双引擎差分与哈希指纹（`pkg/expression` 的 `TestDualEngineEquivalence`：批量 vs 逐 bar 前缀 + `indicator.Step` 三路对拍；`TestOperatorVersion`：版本/注册表指纹/ExpressionHash 稳定性与敏感性；破坏验证留痕见 `reports/v2/E-V09-2/mutation.log`）
- `E-V09-3` — 资源配额超限拒绝（`pkg/expression` 的 `TestLimits`：节点/深度/窗口/回看/规模/内存/时间；破坏验证留痕见 `reports/v2/E-V09-3/mutation.log`）
- `E-V04-2` — 定义驱动零 DDL（`pkg/expression` 的 `TestDefinitionDriven` / `TestDefinitionDrivenFailsClosed`：种子定义与新增定义编译求值、字段双向核对与 fail-closed；破坏验证留痕见 `reports/v2/E-V04-2/mutation.log`）
- `E-V09-4` — 批量生成可重放/可中断/无泄漏与成本（判据测试 `pkg/expression` 的 `TestBatchGeneration`；报告同时落 `reports/v2/E-V09-4/batch-stability.md`；破坏验证留痕见同目录 `mutation.log`）

说明：报告产物已落在同编号目录；因仓内其他会话的登记文件声明了 none（与产物类登记互斥，且本会话不改他人登记文件），本条按「单测证据」登记，产物文件仍可独立审计。
