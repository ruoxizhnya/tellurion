# V2.0 W3 权威执行账本（V-17）· core 仓登记

- 会话/任务：`CORE-V2-W3-EXECUTION-LEDGER`（§2.2 W3 串行组 ①`I-V17.*`）
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §1 V-17、§2.2 W3 ①、§3 验收矩阵
- 本会话边界：只动 core；`I-V17.P4`（broker 仓对账）不在本会话范围。

## [T] 单测证据

- `E-V17-1` — 账本模型（主键/外键、`arrival_price` 显式未覆盖、守恒校验）、JSONL 哈希链审计 + 日聚合双写对账、paper 成交写账本（决策引用 fail-closed），入口 `TestLedgerModel` / `TestDualAudit`（`pkg/ledger`）与 `TestPaperLedger`（`pkg/trading`）；破坏验证留痕在 `reports/v2/E-V17-1/` 目录

## [R]/[Q] 登记项

- `E-V17-2` — 逐笔滑点分解与账本查询的实测报告（分解四项 + 残差 + 不可判定分支），产物 `reports/v2/E-V17-2/slippage.md`，门禁 `TestSlippageDecomposition` / `TestQuery`（`pkg/ledger`）+ `TestV2Evidence`

