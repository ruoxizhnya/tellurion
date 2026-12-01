# E-V25-1 · 口径锁定（core 腿：I-V25.P2 同口径锁）

- 归属：core `pkg/backtest/walkforward`（设计 §2.2 W3 ⑥`I-V25.*`）
- 本次只交 core 腿：设计把 I-V25.P2 的目标写成「锁时间窗/标的池/成本/撮合/换手」，
  核心能力即「两次 run 的评估口径一旦锁档，任一维度漂移即任务失败」。
- 判据命令：`go test ./pkg/backtest/walkforward -run TestShadowSpec -count=1 -v`
- 失败条件（设计 §3）：「口径被改」。

## 1. 锁定的五项口径

| 维度 | 取值来源（`contracts.RunSpecInput`） | 判等口径 |
|---|---|---|
| 时间窗 | `Start` / `End` | UTC 日期（`2006-01-02`） |
| 标的池 | `StockPool` ∪ `Universe` + `IndexCode` | **排序去重后的集合**（顺序不同不算漂移） |
| 成本 | `Fees`（按费率名排序）+ `Slippage` + `CostModel` | 费率名排序后逐项比（map 迭代顺序不算漂移） |
| 撮合 | `FillTiming` + `PriceLimitRule` + `TPlus` + `LotSize` | 逐字段 |
| 换手 | `ShadowCaliber.TurnoverCap`（`*float64`，三态） | 逐值比 |

### 1.1 换手上限的三态口径（AD-10 同族，2026-12-01 对齐）

本锁的换手上限与 `contracts` v0.17.0 的 `risk.ParameterBounds.DailyTurnoverCap`
（AD-10）**同族同口径**，不是「换个地方写一遍」的两套语义：

| 取值 | 语义 | 本锁行为 |
|---|---|---|
| `nil` | 未配置 | **拒绝锁定 / 拒跑**（口径未定义 ≠ 口径一致；未配置 ≠ 不限） |
| `> 0` | 生效上限 | 锁定并逐值比对 |
| `0` / 负数 / NaN / Inf | 非法 | **拒绝锁定**（`0` 不是「不限」的另一种写法） |

- 锁档 `ShadowSpec.TurnoverCap` 同样是 `*float64` 且**存值副本**：锁档后调用方改自己那份
  指针不会带动锁档（口径「发出后改不动」由本包保证，不靠调用方自觉）。
- 生效值的指纹渲染与三态化前 `turnover:%g` 逐字节一致 —— 三态化只改校验，不改已锁口径的 Hash。
- 判据命令：`go test ./pkg/backtest/walkforward -run 'TestShadowSpec' -count=1 -v`
  （`TestShadowSpec_TurnoverCapThreeState` 钉三态与副本语义）。

刻意**不**把 `run_spec_hash` 当判据：它含策略制品与策略参数，而影子对照的候选与基线
本就是不同策略——拿 hash 判「同口径」会把合法的影子对照全部判红。

## 2. 三条边界（都有用例钉住）

- 口径未定义（无时间窗 / 无票池 / 换手上限未配置）⇒ **拒绝锁定**，不允许把「没配」当「一致」；
- 口径锁被就地改写（Hash 自洽校验失败）⇒ 拒绝，不依赖调用方自觉；
- 同口径但书写顺序不同（票池顺序、费率 map 顺序）⇒ 放行，不制造假红。

## 3. 未覆盖 / 重开条件

- 设计把 E-V25-1 的执行命令写成 strategy 仓的 `go test ./internal/asset -run TestBaselineIdentity -v`
  （I-V25.P1 基线身份在 strategy）。本会话范围只有 core 两个子包，**该腿未覆盖**；
  重开条件：strategy 仓 I-V25.P1 落地后，由该仓会话按其 E-V25-1 口径验收。
- 设计把 I-V25.P2 的落点写成 `core:pkg/backtest/run_context.go`。该文件属 `pkg/backtest` 根目录，
  本轮被其他并行会话占用（硬约束：只改 `walkforward` / `metrics` 两个子包），故本锁落在
  `pkg/backtest/walkforward/shadow_spec.go`，判据与命令随之上移一个包层级；
  重开条件：根目录释放后如需把它挪进 run_context，只搬文件不改判据。
- `mutation.log` 记录破坏验证（改坏应红、逐字节还原后复绿）。
