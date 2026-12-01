# V2.0 · I-V35.P5 回测与实盘同一冷静期（E-V35-3）· core 仓登记

- 会话/任务：`V2-W2-COOLDOWN-PARITY`；设计点 `I-V35.P5`（回测同规则，`I-V35.P6` 审计观察点随批），
  验收 `E-V35-3`
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2 V-35 `I-V35.P5`
  （落点 core:`pkg/backtest` + `pkg/trading`；判据 `go test ./e2e/v2 -run TestCooldownParity -v`）
- 本会话文件域：`pkg/risk/cooldown.go`、`pkg/backtest/{engine.go,engine_daily.go,run_context.go}`、
  `pkg/bootstrap/engine.go`、`pkg/trading/engine.go`、`e2e/v2/cooldown_parity_test.go` 与本编号证据目录

## [T] 单测证据

- `E-V35-3` — 回测与实盘同一冷静期口径对拍 `TestCooldownParity`。**先接线再对拍**：接线前
  `risk.CooldownState` / `risk.Firewall` 在 core 生产代码里**零构造点**（缺陷
  `tellurion-risk:docs/TASKS.md` 的 `RISK-V35-COOLDOWN-UNWIRED`，grep 原文见本编号
  `parity.md` §1），两侧都不挡，「一致」是空真的 —— 这是本单值得做的理由，不是补测。
  回测侧走真实 `RunBacktest`（`RiskManager.CheckStopLoss` 触发止损），实盘侧走真实
  `trading.LiveEngine`（保护性止损成交触发），两侧都落 `pkg/risk.CooldownState` 的同一处
  `Trigger` / `CheckOpen`；同一脚本（连续止损、冷却起始、到期边界）逐次比对放行判定，
  不一致点名触发序号与哪一侧。两条防假对拍口径：① 观察点（`risk.CooldownObserver`）长在
  状态机内部，一侧自抄逻辑就没有事件 ⇒ 红；② 期望序列为写死字面量，改 `pkg/risk` 边界
  一处两条路径必须同时移位 ⇒ 同时撞红。破坏验证五刀（回测不触发／回测不判定／实盘不触发／
  实盘不判定／`pkg/risk` 单点边界）各自红、还原后复绿、前后 SHA256 逐字节一致，见本编号
  `mutation.log`。剩余缺口（不在本编号冒充收口）：`trading.LiveEngine` 仍无生产构造点，
  冷静期参数尚未版本化进 run spec / provenance。
