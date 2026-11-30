# W2 表达式 DSL 与因子链路 · core 登记

- 会话/任务：`CORE-V2-W2-EXPRESSION-DSL`（W2 第二批：I-V09.P1~P6 → I-V04.P3 → E-V09-4）
- 登记日：2026-12-02
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W2 施工单 ⑭ / ㉓、§3 验收矩阵
- 2026-12-02 订正：批量生成那条原按「单测证据」登记，是因为门禁 R-C 当时按**全仓**判 none ——
  别的会话文件声明了 none，就把本条的真产物顶进了 `[T]`。R-C 已收敛为**按文件**判，本条恢复
  `[R]/[Q]` 定级，产物 `batch-stability.md` 与 `mutation.log` 本就齐全。

## [R]/[Q] 登记项

- `E-V09-4` — 批量生成可重放/可中断/无泄漏与成本：报告产物 `batch-stability.md`（可重放 hash、
  中断后重跑一致、内存不随批增大、单 bar 成本），破坏验证留痕见同目录 `mutation.log`

## [T] 单测证据

- `E-V09-1` — 非法语法拒绝与执行边界（`pkg/expression` 的 `TestRejectNonTuring` / `TestOperatorSpec`；`pkg/strategy` 的 `TestDSLBoundary` + `internal/repoguard` 的 `TestDSLExecutionBoundary`；破坏验证留痕见 `reports/v2/E-V09-1/mutation.log`）
- `E-V09-2` — 双引擎差分与哈希指纹（`pkg/expression` 的 `TestDualEngineEquivalence`：批量 vs 逐 bar 前缀 + `indicator.Step` 三路对拍；`TestOperatorVersion`：版本/注册表指纹/ExpressionHash 稳定性与敏感性；破坏验证留痕见 `reports/v2/E-V09-2/mutation.log`）
- `E-V09-3` — 资源配额超限拒绝（`pkg/expression` 的 `TestLimits`：节点/深度/窗口/回看/规模/内存/时间；破坏验证留痕见 `reports/v2/E-V09-3/mutation.log`）
- `E-V04-2` — 定义驱动零 DDL（`pkg/expression` 的 `TestDefinitionDriven` / `TestDefinitionDrivenFailsClosed`：种子定义与新增定义编译求值、字段双向核对与 fail-closed；破坏验证留痕见 `reports/v2/E-V04-2/mutation.log`）
