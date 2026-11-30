# reports/v2 · 证据登记（COVERAGE）

> 本文件由门禁 `go test ./internal/repoguard -run TestV2Evidence -v` 读取，不是给人看的说明文。
> 规则（R-A..R-D）实现在 `internal/repoguard/v2_evidence_test.go`，格式约定如下：
>
> - `## [R]/[Q] 登记项`：W1 期只登记**报告/查询类**。每个 E-ID 必须有 `reports/v2/<E-ID>/`，
>   目录内至少一个 `*.md` / `*.csv` / `metrics.json`（文件内出现该 E-ID 字样）与非空 `mutation.log`；
>   尚未产出时用 `UNCOVERED.md` 替代产物，该文件必须含「原因」与「重开条件」两段。
> - `## [T] 存量证据目录`：纯单测类，产物由 `go test -run` 自身守护，只校验目录存在且 `mutation.log` 非空。
> - 声明 `none` 时必须在同一小节紧跟一行 `理由：…`，且本仓不得存在任何入库的 `E-*` 目录。
> - 「存在」以 git 索引为准（`git ls-files`），工作区未入库草稿不计入，避免凭别人在途草稿真假绿。

## [R]/[Q] 登记项

none

理由：W1 期 core 没有产物类（`[R]`/`[Q]`）验收 —— 派单表 §7/§8 的产物腿全部落在 data
（D-07/D-09/D-11/D-13/D-19/D-20/D-21/D-22 的 `reports/v2/*`）与 risk（R-01 的
`reports/v2/E-V32-1`）；core 在 W1 的验收一律是 `go test -run` 单测（`pkg/decision`、
`pkg/state`、`pkg/feature` 等），由用例自身守护，不入本清单，W2 起改登记。

另：`reports/v2/` 下的 `E-V01-1`、`E-V01-2`、`E-V02-1`、`E-V10-1`、`E-V19-3`、`E-V23-3`
是 core W0 施工会话留在工作区的**未入库草稿**（`mutation.log` 还被本仓 `.gitignore` 的
`*.log` 排除，本来就无法入库）。它们不是本仓入库证据，本门禁按 git 索引判定，故不计入；
W0 会话若要把它们转正，须同时把产物与 `mutation.log` 入库并在本节上方补登记。

## [T] 存量证据目录

（无）
