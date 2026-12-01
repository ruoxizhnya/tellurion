# E-V43-1 · 未覆盖声明（UNCOVERED）

- 日期：2026-12-01
- 状态：**不可判定**。本目录只有调查件（`evidence-surface-survey.md`），没有 E-V43-1 的验收证据。

## 原因

1. `E-V43-1` 是跨仓证据（P1 core 五要素门禁 / P2 strategy V2 门禁 / P3 V3 蒸馏挂起 / P5 证据账本），
   本单只做「证据面调查」，未实现任何证据读面（只查不改是上游明确要求）。
2. 调查结论：四类证据里只有 `strategy_identity` 具备「产出 + 存储 + 读面」；`shadow_comparison`
   无结论落库/读面，`oos_conclusion` 不落库，`v1_elements` 只有 `E-V44-1` 的两腿报告。
   因此晋级通路端到端不可能跑通，`E-V43-1` 不具备通过前提。
3. 按验收矩阵通则：不可判定期间不得记为通过，也不得写成「暂缓」；缺什么点名什么。

## 重开条件

- ① 裁决方案 A（core 新建证据读取面）或方案 B（orchestration/analytics 提供证据包端点，
  core 只消费成品），并把裁决写进 `docs/TASKS.md` 的 `CORE-V2-V43-P1-STAGE-GATE` 与
  strategy `STRATEGY-V2-W5-V43-STAGE-GATE` 两张卡；
- ② `shadow_comparison` 与 `oos_conclusion` 有落库 + 可寻址读面（含 `present|absent|unavailable`
  三态，读故障不得降级成「没证据」）；
- ③ `v1_elements` 五项都有机器可读证据（`E-V44-1` 补齐文件湖/宽表，`E-V44-2`/`E-V44-3` 产出）；
- ④ `I-V43.P2` 判定口径随 `I-V42.P1~P3` 落地（当前只能判不可判）。

四条同时成立才可重开本条目；任一未成立时，本目录只允许追加调查/裁决记录，不得改名或删除
`UNCOVERED.md` 来「看起来通过」。
