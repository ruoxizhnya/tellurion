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

## 附录 · V-27 隔离带零值的裁决（2026-12-01）

**结论：锁层（`LockTestWindows` / `OOSLock.Verify`）必须拒「purge+embargo 全零」；运行路径不禁。**

### 问题的形态

`oos_lock.go` 此前对「两项皆 0」直接跳过校验（`if gap.PurgeDays != 0 || gap.EmbargoDays != 0`），
于是 `LockTestWindows(days, params, PurgeEmbargoSpec{})` 能锁出一份 `gap:0/0` 的计划，`Verify`
也照收。真实入口之所以没出事，全靠两条 HTTP 入口在外面强制 `purge_embargo` 显式给出并 `Validate`
（`cmd/analysis/handlers_walkforward.go` 的 H1 分支）—— 这是「调用方自觉」，不是结构性事实。

### 为什么判「库层必须拒」

1. **零在这两层不是同一个语义。** 运行路径上的零 = 「没配隔离带，历史相邻切分，照样能跑研究批」
   （`PurgeEmbargoSpec` 零值文档、`resolvePurgeEmbargo(nil)` 都这么写）；锁上的零 = 「把一份没有
   隔离带的计划钉成样本外证据」。设计 §2.2 V-27.P2 的失败条件恰好是「没有隔离带的 WFA 报告不能
   当样本外证据」—— 两者不能共用一个判据。
2. **锁的函数签名分不清「未配置」与「显式 0」。** `LockTestWindows` 收的是值类型
   `PurgeEmbargoSpec`，到了这一层两者只剩一个含义：训练末尾紧贴测试开头。放行它等于把 `gap=0`
   写进锁档与 Digest，给「已锁定 OOS」盖章。
3. **Digest 不能当凭证。** `OOSLock.Digest` 是无密钥自算指纹，改完 gap 重算一遍照样自洽
   （入口层 H3 已因此拒绝客户端递交的锁）。所以「旧锁 / 被改写成 gap=0 的锁」也必须在 `Verify`
   里拒，否则这把锁在服务端记录之外仍有约束力假象。
4. **纪律必须落在库里。** 绕过 HTTP 的调用（库内直调、批量侧、其它进程装配）不该因为「入口挡过」
   就跑得出 gap=0 的锁定报告 —— 这与 vision「把不可能越界变成结构性事实而非纪律」同口径。

### 零的正当语义怎么保住

未配置隔离带的报告照旧可以产出（历史口径不变，`buildWindows` 与 `resolvePurgeEmbargo(nil)` 不动），
但它**拿不到锁**；入口层的 `leakage_control` 对这类报告写 `oos_valid=false / oos_status=unlocked`
并附「不得作为样本外证据」告警 —— 让它显式看起来跟「隔了」的不一样，而不是长得一样。

### 判据（`go test ./pkg/backtest/walkforward -run TestLockedOOS -count=1 -v`）

`TestLockedOOS_GapRequired` 五条子用例：零值不许锁、显式两项皆 0 同拒、负数拒绝、
`gap=0` 的锁即使 Digest 自洽也不得当 OOS 凭证、**运行路径仍允许未配置隔离带（能跑 ≠ 能锁）**。
改坏就红的记录见 `mutation.log` 的同名小节。
