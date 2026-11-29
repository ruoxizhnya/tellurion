# archive — 已完成任务与历史档案

> **归档 ≠ 现状。** 本目录全部是历史快照：其中的行号、表数、条数与路径都可能已经失效。引用前必须回活跃层（[`../README.md`](../README.md) / [`../ARCHITECTURE.md`](../ARCHITECTURE.md) / [`../SPEC.md`](../SPEC.md) / [`../TASKS.md`](../TASKS.md)）复核。

## 规则

1. **完成即归档**：任务在 `docs/TASKS.md` 标 ✅（附日期）后整条移入本目录，`TASKS.md` 只留未完成项与一行索引。
2. **整篇归档按日期命名**：换代时整篇搬走，文件名 `TASKS-YYYY-MM-DD-archived.md`；**2026-11 起改用按月合并**的 `tasks-archive-YYYY-MM.md`（文件头带检索索引），旧文件不重命名、不重写。
3. 其他历史文档按 `<主题>-YYYY-MM-DD.md` 命名（如 `system-pg-domain-recovery-2026-11-10.md`）。
4. **历史层链接不修**（DOC-05 裁决）：归档里的相对链接可能指向已删除的源码或文档，属快照的一部分；`check_doc_links.py` 对历史层只统计、不判红。要订正只在文件头加说明，不改原文。

## 索引

- 任务归档检索索引：`tasks-archive-2026-11.md` 文件头（按任务号 / 日期检索）。
- 更早整代：`TASKS-2026-10-14-archived.md` / `TASKS-2026-10-16-archived.md` / `TASKS-2026-10-16-gen2-archived.md` / `TASKS-2026-10-20-archived.md`。
- 设计与调研：`plans-2026-Q3/`、`research-2026-Q2/`。
- 专题历史：`benchmark-results.md`、`migration-phase3-to-phase4.md`、`system-pg-domain-recovery-2026-11-10.md`。
