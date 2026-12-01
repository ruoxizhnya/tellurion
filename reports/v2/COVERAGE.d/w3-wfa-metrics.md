# V2.0 W3 · 滚动前向测试（V-27）与指标口径（V-25 / V-01）· core 仓登记

- 会话/任务：`CORE-V2-W3-WFA-METRICS`（设计 §2.2 W3 ④`I-V27.*`、⑥`I-V25.*`、⑧`I-V01.P3`）
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W3 清单、§3 验收矩阵
- 本会话文件域：只改 `pkg/backtest/walkforward`、`pkg/backtest/metrics` 两个子包；
  `pkg/backtest` 根目录（`engine.go` / `run_context.go` / `tracker` / `factor_derive.go` / `pricelimit.go` 等）
  被并行会话占用，本轮未触碰。

## [T] 单测证据

- `E-V27-1` — 泄漏测试：walkforward 的 purge/embargo（`TestPurgeEmbargo`）与锁定测试窗（`TestLockedOOS`），覆盖「间隔不足 ⇒ 整次运行作废」与「锁定后改 train/test/step/min_train、改隔离带、换日历、篡改锁 ⇒ 拒绝」；判据 `go test ./pkg/backtest/walkforward -run "TestPurgeEmbargo|TestLockedOOS" -v`，边界见同目录 README.md，破坏验证见同目录 mutation.log
- `E-V25-1` — 口径锁定（core 腿）：walkforward 的同口径锁（`TestShadowSpec`），锁时间窗/标的池/成本/撮合/换手五项，任一漂移即任务失败并点名；判据 `go test ./pkg/backtest/walkforward -run TestShadowSpec -v`。该编号的 strategy 腿（`TestBaselineIdentity`）不在本会话范围，未覆盖项与重开条件见同目录 README.md

## [R]/[Q] 登记项

- `E-V01-3` — 目标函数 core 腿（DSR）：`pkg/backtest/metrics` 新增 Deflated Sharpe，实测 n=252 / N=50 时 `SR=0.127841 SR0=0.006688 z=1.913707 DSR=0.972171`（取自 `-v` 真实输出），六种「未评估」前提逐条有原因且序列化为 `null`；产物为本目录 decision-quality.md 与 mutation.log；门禁 `go test ./pkg/backtest/metrics -run TestDeflatedSharpe -v` + `TestV2Evidence`。未覆盖：analytics 的 PBO（`TestPBO`）与 `pkg/decision` 的季度归因（I-V01.P4），原因与重开条件写在报告 §5
