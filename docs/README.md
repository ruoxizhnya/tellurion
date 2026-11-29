---
status: active
last-verified: 2026-11-30
verified-by: 2026-11-30 文档复核（新增 v2 目标指针 / 目标增量节与本次治理修复；仅文档复核，未重验代码现状）；此前：文档拆仓（2026-10-09）+ 2026-10-20 补 qt-decoupling / qt-component-diagram 指针；同日补 D30 仓清单指针
---

# Quant Trading — 文档入口（core 仓）

本仓是 Quant Lab 的**内核（仪器）**仓库。文档拆仓后（2026-10-09），本仓只保留
**内核自身 + 活跃治理 + 契约**三类文档，其余按 DDD 领域迁出：

| 领域 | 仓库 |
|---|---|
| 内核 / 回测 / 策略 / 表达式 / 执行 | 本仓（`tellurion`） |
| AI 实验员 | [`tellurion-agent`](https://github.com/ruoxizhnya/tellurion-agent) |
| 前端 | [`tellurion-ui`](https://github.com/ruoxizhnya/tellurion-ui) |
| 跨领域 / 高层 / 历史档案 | [`tellurion-docs`](https://github.com/ruoxizhnya/tellurion-docs) |

## 本仓文档

- [SPEC.md](SPEC.md) — 技术规格（API / 契约）
- [ARCHITECTURE.md](ARCHITECTURE.md) — 架构总览（服务拓扑 / 数据归属 / DB schema 唯一真相口径 / 缓存）
- [TASKS.md](TASKS.md) — 活跃任务台账（随代码演进）
- [guides/recon.md](guides/recon.md) — 表级 writer 对拍工具 `cmd/recon`（QT-81：G3 停写判据的可执行载体）
- [live-trading.md](live-trading.md) — 实盘 / paper 定位
- [runbook.md](runbook.md) — 起停与「起不来 / `readyz` 503 / 装配期拒起」的唯一固定排查入口
- [result-retention.md](result-retention.md) — 回测结果与 provenance 保留期口径（`CORE-RESULT-RETENTION`）
- [STACK-TEST-PREREQ.md](STACK-TEST-PREREQ.md) — 综合测试前的起栈验收记录与一键重建命令
- `COMPREHENSIVE-TEST-PLAN-2026-11-13.md` — 综合测试计划（按需读；被 `tellurion-docs:docs/guides/03-testing.md` 引用，不重复进入口）
- 系统 v2.0 目标架构与九段门禁（**目标，非现状**；唯一真相在 docs 仓）— `tellurion-docs:docs/design/v2-0-target-architecture.md`

其它不在入口的目录：

- `design/kernel/` — 模块化内核目标架构蓝图（内核领域）
- `design/qt-decoupling/` — 解耦与模块化重构设计集（ADR-D1~D30；**P0 基线见其 `p0-round2-review.md`**；**分仓见其 `repo-topology-and-naming.md`**；**仓名与 module path 的唯一真相源是 `repo-inventory.md`**）
- `design/qt-component-diagram/` — 全系统构件图（mermaid 源 + 可视化）
- `migrations/` — 数据库迁移（内核的数据层）
- `test-cases/` — 回测用例
- `openapi.yaml` — 后端 API 契约（被 Go `//go:embed` 嵌进二进制，**不可迁出**）
- `archive/` — 内核领域的历史档案（其余 archive 已按领域迁到对应仓）

## 跨仓指针（本仓不复制正文）

| 需要什么 | 去哪 |
|---|---|
| 顶层产品定义 / 设计原则 | `tellurion-docs:docs/PRODUCT.md` / `tellurion-docs:docs/VISION.md` |
| ADR / ODR 索引与正文 | `tellurion-docs:docs/ADR.md`、`tellurion-docs:docs/adr/`、`tellurion-docs:docs/archive/odr/` |
| 测试策略 / 覆盖率目标 / T+1 与涨跌停规格 | `tellurion-docs:docs/TEST.md` |
| 路线图 / Phase 进度 | `tellurion-docs:docs/ROADMAP.md` |
| 系统 v2.0 目标架构与门禁（**目标，非现状**） | `tellurion-docs:docs/design/v2-0-target-architecture.md` |
| 前端设计系统 / 页面 / 组件 / 视觉规范 | `tellurion-ui:docs/design/` |
| AI 实验员（Hermes / MCP 工具桥 / 验证器链） | `tellurion-agent` 仓的 `AGENTS.md` 与 `docs/` |

## ⚠️ 跨仓引用

本仓文档仍引用已迁出的文档（如 `adr/`、`ARCHITECTURE.md`、`hermes/`）。这些链接的
目标真实存在于其它仓，`tools/check_doc_links.py` 已内置迁移白名单，不会误报。
再次迁出文档时，记得把迁出的路径追加进该脚本的 `MIGRATED_PREFIXES` / `MIGRATED_FILES`。
