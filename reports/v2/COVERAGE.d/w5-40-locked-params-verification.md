# V2.0 · I-V40.P2 锁定参数的校验结论（core 腿）· core 仓登记

- 会话/任务：`CORE-V2-V40-LOCKED-PARAMS-RECORD`（2026-12-01 主任裁决按 (b) 收口）；设计点 `I-V40.P2`，验收 `E-V40-1`
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2 V-40 `I-V40.P2`（core 回测入口强制 `locked_params`）+ §3 验收矩阵 `E-V40-1`
- 本会话文件域：`cmd/analysis/{backtest_locked_params.go,locked_params_verification_test.go,handlers_backtest.go,orchestration_jobs.go}`、`pkg/storage/backtest_results.go`、`pkg/backtest/job/job.go`、`internal/orchestrationworker/executor.go`、`pkg/persistence/types.go` 与本编号的证据目录

## [T] 单测证据

- `E-V40-1` — 锁定参数的**校验结论**必须可读且两路各说各的：同步/技能车道 `verified`（锁定值与实际参数在同一请求内逐键比过），异步回测车道 `unverifiable`（执行在 worker 进程，锁定块到不了那里，内部状态名 `locked_params_unverifiable`），本列引入前的存量行 `unrecorded`（不得回落成 `verified`）。判据：`go test ./cmd/analysis -run TestLockedParams -v`（15 条，其中 `TestLockedParamsVerification_{SyncLaneIsVerified,AsyncAcceptIsUnverifiable,TaskFaceIsUnverifiable,LegacyRowIsUnrecorded}`）+ `go test ./internal/orchestrationworker -count=1`（worker 成功行与失败行都必须是 `unverifiable`）+ `go test ./pkg/storage -run "TestBacktestResultLockVerificationDDL|TestSaveBacktestResultRequiresLockVerification" -v`（Migration 076 三值 CHECK、`DEFAULT 'unrecorded'`、写入期强制表态）。破坏验证：摘掉异步回执标注 / 两路都报 `verified` / 存量行回落 `verified` 三种改坏各自必红，还原后逐字节一致并回绿 —— 见本编号证据目录的 `mutation.log`。

## 备注（不计入登记）

- **为什么不是「锁定值落库」**：`quant.run_provenance` 的 14 列与 `ProvenanceView` 的 15 键仍是 QT-63 / ADR-043 D1 的冻结面；本条只记**校验结论**（core 自己的结果面 `run.backtest_results`），锁定值原字节由 `tellurion-orchestration` 的 `run.skill_jobs` / `run.run_evidence` 承载。
- **重开口径**：「锁定块进 run 身份面」已作为 (a) 登记在 ADR-043 §7 的重开条件之下 —— 冻结面出现合法重开窗口时一次性落（core/contracts/orchestration 三仓同批），在此之前不动那 14 列、不在别的仓的表上补键。
- **异步车道的诚实边界**：`unverifiable` 不是「没有校验」，而是「只在创建期校验过」。这正是本条要消灭的「缺了却长得像有」——它现在长得像缺。
