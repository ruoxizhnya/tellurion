# E-V27-1 · 泄漏测试（I-V27.P2 purge/embargo + I-V27.P3 锁定运行）

- 归属：core `pkg/backtest/walkforward`（设计 §2.2 W3 ④`I-V27.*`；验收矩阵 E-V27-1 为 `[T]`）
- 判据命令：`go test ./pkg/backtest/walkforward -run "TestPurgeEmbargo|TestLockedOOS" -count=1 -v`
- 失败条件（设计 §3）：「泄漏」——训练/测试重叠、间隔不足隔离带、或锁定后被改参而仍放行

## 1. 覆盖的两条腿

| 腿 | 入口 | 钉住的事实 |
|---|---|---|
| I-V27.P2 purge/embargo | `TestPurgeEmbargo` / `TestPurgeEmbargo_LeakageVoidsRun` / `TestPurgeEmbargo_Validation` / `TestPurgeEmbargo_RunWalkForwardRejectsIllegalSpec` | purge 从训练尾部扣除、embargo 让测试后移、间隔 == purge+embargo；不满足即整次运行作废；配置非法（负数 / 配了却为 0 / purge 吃掉训练窗）响亮失败 |
| I-V27.P3 锁定运行 | `TestLockedOOS` / `TestLockedOOS_RunWalkForwardEntry` | 锁定后用同一份交易日历重算并逐项比对；改 train/test/step/min_train、改隔离带、换日历、篡改锁定对象全部拒绝并点名；同口径放行；JSON 往返后仍可校验 |

## 2. 证据目录里的其它文件

- `mutation.log` —— 两次破坏验证的真实记录（改坏应红、逐字节还原后复绿）
- `README.md` —— 本文件

## 3. 未覆盖 / 边界说明

- HTTP 面的接线（`cmd/analysis` 把 `purge_embargo` / `test_window_lock` 从请求透传）不在本会话文件域内：
  本会话只改 `pkg/backtest/walkforward` 与 `pkg/backtest/metrics` 两个子包，`cmd/analysis` 的 handler
  属另一会话的在飞范围。字段已在 `WalkForwardRequest` 上就绪（JSON tag 齐备），接线是纯装配改动。
- `WalkForwardParams` 的契约形状（contracts 仓 `domain.WalkForwardParams`）刻意未动：隔离带与锁定
  都作为 core 侧的可选字段承载，避免为一次内部能力升级 contracts 的语义版本。
