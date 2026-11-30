# reports/v2 · 证据登记（COVERAGE）

> 本文件由门禁 `go test ./internal/repoguard -run TestV2Evidence -v` 读取，不是给人看的说明文。
> 规则（R-A..R-E）实现在 `internal/repoguard/v2_evidence_test.go`，格式约定如下：
>
> - `## [R]/[Q] 登记项`：W1 期只登记**报告/查询类**。每个 E-ID 必须有 `reports/v2/<E-ID>/`，
>   目录内至少一个 `*.md` / `*.csv` / `metrics.json`（文件内出现该 E-ID 字样）与非空 `mutation.log`；
>   尚未产出时用 `UNCOVERED.md` 替代产物，该文件必须含「原因」与「重开条件」两段。
> - `## [T] 存量证据目录`：纯单测类，产物由 `go test -run` 自身守护，同样要求 `mutation.log` 含 R-E 四要素。
> - `mutation.log` 必须同时含 R-E 四要素：改坏后的失败证据（非零 exit + FAIL）、还原前后的两处
>   SHA256、逐字节一致的声明、复绿的退出码。缺任一即红 —— 只写一句「声称通过」等于没有验证。
>   确实未开工的条目另走一条出口：log 写「未执行」且同目录 `UNCOVERED.md` 含「原因」与「重开条件」。
> - 声明 `none` 只约束 `[R]/[Q]` 登记项（W1 期 core 没有产物类验收）；`[T]` 存量必须逐条列出，
>   否则 R-D 会把入库的 `E-*` 目录判成「有目录没登记」。
> - 「存在」以 git 索引为准（`git ls-files`），工作区未入库草稿不计入，避免凭别人在途草稿真假绿。

## [R]/[Q] 登记项

none

理由：W1 期 core 没有产物类（`[R]`/`[Q]`）验收 —— 派单表 §7/§8 的产物腿全部落在 data
（D-07/D-09/D-11/D-13/D-19/D-20/D-21/D-22 的 `reports/v2/*`）与 risk（R-01 的
`reports/v2/E-V32-1`）；core 在 W1 的验收一律是 `go test -run` 单测（`pkg/decision`、
`pkg/state`、`pkg/feature` 等），由用例自身守护，不入本清单，W2 起改登记。

core 已有的 W0 证据目录按 `[T]` 类登记在下一节：它们随 W0 施工会话产出，`mutation.log`
已于本次随 `.gitignore` 取反规则一并入库（此前被全局 `*.log` 吞掉、根本无法入库）。

## [T] 存量证据目录

- `E-V01-1` — 决策记录身份最小集（`pkg/decision`，破坏验证留痕）
- `E-V01-2` — 决策账本只追加 + 订单必须引用 `decision_id`（破坏验证留痕）
- `E-V02-1` — 越权审计三条路径（另有报告产物 `three-paths.md`，破坏验证留痕）
- `E-V02-3` — 控制面/执行面边界（破坏验证留痕）
- `E-V03-1` — 策略内核边界（破坏验证留痕）
- `E-V10-1` — 受控随机状态机（破坏验证留痕）
- `E-V19-3` — FeatureMap 强类型键与显式缺失（破坏验证留痕）
- `E-V23-3` — 双时点落 schema（破坏验证留痕）
- `E-V28-1` — 契约快照兼容（破坏验证留痕）
- `E-V29-3` — 契约字段冻结（破坏验证留痕）
