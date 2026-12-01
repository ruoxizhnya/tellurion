# E-V01-3 · 季度决策质量报告（core 腿：I-V01.P3 目标函数 → DSR）

- 归属：core `pkg/backtest/metrics`（设计 §1 V-01.P3、§2.2 W3 ⑧`I-V01.P3/P4/P5`、§3 E-V01-3）
- 判据命令（core 腿）：`go test ./pkg/backtest/metrics -run TestDeflatedSharpe -count=1 -v`
- 本文件引用的所有数字都取自上述命令的**真实输出**（`t.Logf`），不是手写期望值
- 失败条件（设计 §3）：「缺报告或指标不全」

## 1. 目标函数口径（ADR-048 约束）

设计把 I-V01.P3 的目标函数写成「OOS / 扣费 / DSR / PBO / WFA」。ADR-048 D1 规定
净值 / 回撤 / Sharpe 的唯一定义落点是 `pkg/backtest/metrics`，任何新增指标先落本包、
再由 analytics 决定是否做只读参考实现。据此本会话交给 core 的是 **DSR**（选择偏差校正），
其余三者与本仓已有落点如下：

| 分量 | 落点 | 本次状态 |
|---|---|---|
| DSR | `pkg/backtest/metrics/deflated_sharpe.go` | **本次新建**（见 §2/§3） |
| 扣费 | `CalculateTradeMetrics` / `netTradePnl`（REV-22 已按实收费用扣 commission+transfer_fee+stamp_tax） | 既有，未改 |
| OOS / WFA | `pkg/backtest/walkforward`（purge/embargo、锁定测试窗见 E-V27-1） | 同批落地，证据在 `reports/v2/E-V27-1/` |
| PBO | analytics `internal/analysis/pbo.go` | **未覆盖**（见 §5） |

DSR 公式（Bailey & López de Prado）：

```
SR0 = sqrt(Var(SR_trials)) * ((1-γ)·Φ⁻¹(1-1/N) + γ·Φ⁻¹(1-1/(N·e)))        γ = 0.5772156649…
DSR = Φ( (SR - SR0)·sqrt(n-1) / sqrt(1 - γ3·SR + (γ4-1)/4·SR²) )
```

其中 SR 为日频（未年化）Sharpe，γ3/γ4 为日收益的总体偏度与非超额峰度，n 为日收益条数，
N 为同批试验数、`Var(SR_trials)` 为试验间 Sharpe 的样本方差。

## 2. 实测数字（真实命令输出）

```
DSR 实测：n=252 N=50 SR=0.127841 SR0=0.006688 z=1.913707 DSR=0.972171
```

- 输入：252 条确定性日收益（漂移 0.0004 + 两组正弦 + 一组阶梯，可重复），
  50 个确定性试验 Sharpe（围绕 0.03）。
- 解读：日频 Sharpe 0.128（年化约 2.0），零假设下 50 次试验的期望最大 Sharpe 仅 0.0067，
  非正态校正后分位点 1.914 ⇒ DSR 0.972 —— 即「做了 50 次试验还能拿到这个 Sharpe」不像运气。
- 交叉校验：测试里另写一遍公式（用 `math.Erfc` 与手写矩、二分法求 Φ⁻¹，与实现的
  Acklam 逼近和 `statistics` 辅助完全独立），逐项断言 `1e-9` 内一致。

方向性事实（同一次 `-v` 输出）：

```
选择偏差：N=5 → SR0=0.002480 DSR=0.976158；N=200 → SR0=0.008146 DSR=0.970666
真实优势：漂移 0.0002 → SR=0.086835 DSR=0.897571；漂移 0.0012 → SR=0.291867 DSR=0.999996
```

- 同一份收益、试验数 5 → 200：SR0 从 0.0025 抬到 0.0081，DSR 从 0.9762 降到 0.9707
  ——「搜索得越多，同样的成绩越不显著」。
- 同样 50 次试验，真实漂移变大：DSR 从 0.8976 升到 0.9999 ——「真实优势要能抬高 DSR」。

## 3. 「未评估」的六种前提（都有用例，且序列化为 `null`）

| 前提 | 原因文案（节选） | 行为 |
|---|---|---|
| 日收益 < 60 条 | `样本不足：日收益 45 条 < 60 条 ⇒ DSR 未评估` | `Defined=false`，Value 恒 0，JSON → `null` |
| 试验数 < 2 | `试验数不足：1 次 < 2 次 ⇒ 选择偏差不可估 ⇒ DSR 未评估` | 同上 |
| 日收益含非有限值 | `日收益含非有限值（第 253 条）⇒ DSR 未评估` | 同上 |
| 试验 Sharpe 含非有限值 | `试验 Sharpe 含非有限值（第 11 次试验）⇒ DSR 未评估` | 同上 |
| 日收益离散度低于可测下限 | `日收益离散度 0 低于可测下限 1e-06 ⇒ Sharpe 无定义 ⇒ DSR 未评估` | 同上 |
| 试验间 Sharpe 方差为 0 | `试验间 Sharpe 方差为 0 ⇒ 选择偏差不可估 ⇒ DSR 未评估` | 同上 |

口径约束（任务硬约束）：非有限/未定义一律走 `null` + `undefined_metrics`，**不退回 NaN、不填 0**；
`DeflatedSharpe.UndefinedMetric()` 直接给出 `(true, reason)` 供调用方拼 `undefined_metrics` 清单。

## 4. 60 条样本下限的出处

`MinDeflatedSharpeObservations = 60`：一年约 244 个 A 股交易日，取四分之一年。少于这个量时
偏度/峰度的估计误差会主导 DSR 本身，给一个数字会被读成结论——这与 V-26 的小样本纪律
（「不可判定」而非「给确定结论」）同一取向。该常量在本包内公开，analytics 的参考实现应引用同一数值。

## 5. 未覆盖项与重开条件

1. **PBO（analytics `internal/analysis/pbo.go`）**：不在本会话文件域（本会话只改 core 两个子包）。
   设计给 E-V01-3 的命令 `go test ./internal/analysis -run TestPBO -v` 因此**未执行**。
   重开条件：analytics 仓按 §2.2 I-V01.P3 / I-V24.P4 落地 PBO 后，由该仓会话按其口径验收。
2. **季度决策质量归因（I-V01.P4，`pkg/decision/report.go` 的 `DecisionQualityReport`）**：
   依赖决策账本 `I-V01.P1/P2`（`pkg/decision` + `pkg/storage`），不在本次范围。
   E-V01-3 的「按决策类型出季度表」因此**未覆盖**。
   重开条件：`pkg/decision` 决策记录/账本落地后，按其 ADR 与本报告 §1 的目标函数口径组装季度表。
3. **接线**：DSR 目前是纯函数 + 可序列化结果，尚未接进 walk-forward 报告或 run 汇总的
   `undefined_metrics` 清单。接线点在 `cmd/analysis`（本会话文件域之外）。
   重开条件：`cmd/analysis` 释放后把 `CalculateDeflatedSharpeRatio` 结果并入报告头，
   并按其 `Defined` 决定写数值还是写 `null` + `undefined_metrics` 条目。

## 6. 破坏验证

见 `mutation.log`：把 `z` 的 `sqrt(n-1)` 改成 `sqrt(n)` ⇒ 数值断言与公式复算同时变红（exit 1），
逐字节还原后复绿（exit 0）。
