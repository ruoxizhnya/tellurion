# E-V22-3 · 冲击模型缺失语义与可校准性自检（I-V22.P4 core 腿）

- 生成方式：`go test ./pkg/marketimpact -run TestImpactCalibration -v -count=1` 的真实输出
  （下方数值取自测试日志 `t.Logf`，不是手写期望值）。
- 归属：ADR-048 D4/D5 —— core 负责模型与逐笔口径；**用账本成交做分标的分时段回归
  校准**归 analytics 仓（V-37 TCA 链）。本报告覆盖 core 腿，并显式登记未覆盖部分。

## 1. 改造点（设计 §1 V-22.P4）

| 项 | 旧行为 | 新行为 |
|---|---|---|
| `adv <= 0`（流动性未知） | 返回 `0` 冲击 —— 被下游读成「大单免费」 | 返回 `ErrLiquidityUnknown`；`pkg/execution` 退到 fixed haircut（保守），绝不零冲击 |
| `adv` 非有限（NaN/Inf） | 未检查，可能算出 NaN | 同上，拒绝 |
| `Sigma < 0` / 非有限 | 未检查 | `ErrParameterMissing` |
| `Sigma == 0` | 零冲击（「未选冲击模型」） | **`ErrParameterMissing`**（2026-12-01 收紧，见 §5：0 = 未校准，不是零冲击）；`pkg/execution` 退到 fixed haircut |
| `orderQty == 0` | 零冲击 | 保持（真零：没有委托就没有冲击） |
| `orderQty < 0` / 非有限 | 未检查 | `ErrInvalidOrderQty` |
| API 形状 | `CalculateImpact(...) float64`（缺失只能返回 0） | `EstimateImpact(...) (float64, error)`；`Calculate*` 已删除，**不存在返回 0 表示缺失的路径** |

## 2. sqrt 律与实测冲击（真实输出）

模型：`impact = Sigma × sqrt(qty / ADV) × LiquidityFactor`，取 `Sigma = 0.02`、`lf = 1`、`ADV = 1,000,000`：

| 参与率 | 实测冲击 |
|---|---|
| 1.0% | 20.00 bps（0.002000） |
| 5.0% | 44.72 bps（0.004472） |
| 10.0% | 63.25 bps（0.006325） |
| 50.0% | 141.42 bps（0.014142） |

校验：每个点的 `impact / sqrt(参与率)` 恒为 `0.02`（误差 < 1e-12）——sqrt 律成立，
是可校准的前提。

## 3. 校准回环（真实输出）

用已知真值 `Sigma = 0.018`、`ADV = 2,000,000`、5 个参与率观测点
（2 万股 / 6 万 / 12 万 / 40 万 / 80 万），测试内最小二乘逆解：

```
校准回环：真值 Sigma=0.0180 → 恢复 0.018000（5 个观测点，ADV=2000000）
```

含义：给定「参与率 → 实现冲击」的观测（analytics 从账本逐笔分解得到），
参数可被唯一恢复，校准链路在数学上闭合。

## 4. 未覆盖部分（如实登记，含重开条件）

- **真实市场数据的分标的分时段校准**：需要账本成交 + 行情 ADV 的联合样本，
  归 analytics 仓 `V-37` TCA 链产出（core 不持行情落库职责）。
  重开条件：analytics 侧 TCA 报告产出 `reports/v2/E-V37-*/` 后，用其参与率与
  实现冲击样本回填本报告的校准表。
- **与 broker 真实成交的对照**：`I-V17.P4`（broker 对账）落点在 broker 仓。

## 5. 为什么 `Sigma == 0` 不是安全默认（2026-12-01 收紧）

旧口径把 `Sigma == 0` 当「未选冲击模型 ⇒ 零冲击」，理由是它已在
`pkg/backtest/execution` 的契约用例 `TestImpact_SigmaZeroNoImpact` 里被文档化。
那条理由站不住：

1. **语义上 0 不是「没有冲击」**：`Sigma` 是可校准的日波动率，真实标的的波动率
   恒为正。0 只能来自「没校准 / 配置漏填 / 上游字段缺失」，把这些情形读成
   「冲击为 0」，等于让**配置缺失**变成**成本豁免**。
2. **方向上是系统性低估**：平方根冲击与 `Sigma` 成正比，低估 `Sigma` 直接低估
   大单成本；而大单恰恰是最需要成本约束的地方。回测里少收的成本会在实盘以
   滑点形式还回来，且没有任何报警点。
3. **与 V-34 的不变量同源**：「未知流动性不得返回零冲击」已经修掉了 `adv <= 0`
   的零返回；`Sigma == 0` 是同一个洞的另一半 —— 输入未知却给出「无成本」这个
   看似确定的答案。留着它等于承认「有些未知可以伪装成零」。
4. **下游无法区分**：返回 `(0, nil)` 与「真的算出来是 0」在类型上不可区分。
   要让下游能分辨，只能是错误（或显式未校准标记）；错误是现成的通道。

新语义：`Sigma <= 0` / 非有限 ⇒ `ErrParameterMissing`。`pkg/execution/cost.go`
的 impact 分支已经在模型报错时退到 fixed haircut（与 `adv <= 0` 同一条保守路径），
所以「未校准」现在的可见表现是**仍然收成本**，而不是零成本。

配套用例改写（旧口径的守护用例按新语义重写，不是删掉）：

| 用例 | 旧断言 | 新断言 |
|---|---|---|
| `pkg/marketimpact` 边界 | `TestMarketImpact_SigmaZeroDisablesModel`：Sigma=0 返回 `(0, nil)` | `TestMarketImpact_SigmaZeroIsUncalibrated`：Sigma=0 必须 `ErrParameterMissing`，且不返回可用冲击 |
| `pkg/backtest/execution` 契约 | `TestImpact_SigmaZeroNoImpact`：成交价 == 参考价（零冲击） | `TestImpact_SigmaZeroFallsBackToFixed`：成交价 == `close × (1 + FixedSlippageRate)`，且**不等于**参考价 |

两个用例互为反证：谁把「未校准」放回零冲击，`TestImpact_SigmaZeroIsUncalibrated`
红；谁把回退分支删掉（让未校准单子按参考价成交），`TestImpact_SigmaZeroFallsBackToFixed`
红。

## 6. 门禁

```
$ go test ./pkg/marketimpact -run TestImpactCalibration -count=1   → exit 0
$ go test ./pkg/marketimpact -count=1                              → exit 0
$ go test ./pkg/execution ./pkg/trading -count=1                   → exit 0
$ go test ./pkg/backtest/execution -count=1                        → exit 0（Sigma=0 边界按新语义改写）
$ go test ./internal/repoguard -run TestV2Evidence -count=1        → exit 0
```
