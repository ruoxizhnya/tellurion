# E-V22-5 · 交易规则对拍与差异归因表（I-V22.P6 core 腿）

- 生成方式：`go test ./pkg/conformance -run "TestTradingRuleConformance|TestTradingRuleDiffAttribution" -v -count=1`
  的真实输出（下表逐行来自测试日志）。
- 归属：ADR-048 D4 —— 规则/撮合/执行三层的职责边界写进归因表；分析型聚合归 analytics。
- 设计 §3 绑定的 E：**E-V22-5（[R]，差异归因表）**。E-V22-1 的判据是
  `go test ./pkg/backtest -run TestRuleSet -v`（`pkg/backtest` 本会话禁改，已存在且当前绿，
  由该包 owner 落登记），不在本报告登记范围。

## 1. 三层职责（归因表的前提）

| 层 | 包 | 负责 | **不**负责 |
|---|---|---|---|
| 规则层 | `pkg/tradingrule` | 涨跌停档位、0.01 元 tick、申报量归一 | 撮合与成交价 |
| 撮合层 | `pkg/event` | 可得性（涨停买不进/跌停卖不出/停牌）、归一、参与率截断、tick 取整、佣金 | 结算级费用（印花税/过户费） |
| 执行层 | `pkg/backtest/execution` | 滑点定价、佣金 | 交易状态、申报量合法性、参与率、tick 取整 |

## 2. 规则对拍（写死期望值，不由任一引擎反算）

| 判据 | 期望 | 结果 |
|---|---|---|
| 主板涨跌停价 | `tick(10×1.1)=11.00` / `tick(10×0.9)=9.00` | 通过 |
| tick 取整 | `10.005 → 10.01`（0.01 元 half-away-from-zero） | 通过 |
| 申报量归一 | 主板 150 股 → 100；150 股校验报错 | 通过 |
| 涨停买入 | 不成交 | 通过 |
| 跌停卖出 | 不成交 | 通过 |
| 停牌 | 不成交 | 通过 |
| 归一后成交 | 100 股，成交价对齐 0.01 tick，费用 ≥ 最低佣金 5 元 | 通过 |
| 参与率截断 | 5000 股 × 日成交 20000 × 10% = 2000 股 | 通过 |

## 3. 差异归因表（实测打印）

```
归因表 | 涨停买入          | availability | 撮合=不成交        | 执行=成交（无状态输入） | 差异=true | 原因=可得性判定归撮合层（pkg/event 持交易状态与涨跌停档位）；执行服务只按 quote 成交，不持交易状态
归因表 | 150 股买入         | quantity     | 撮合=qty=100       | 执行=qty=150           | 差异=true | 原因=申报量归一归规则层/撮合层（pkg/tradingrule.NormalizeQuantity）；执行服务不校验整手，按委托量成交
归因表 | 150 股买入         | price        | 撮合=price=10      | 执行=price=10.005      | 差异=true | 原因=tick 取整只在撮合层（pkg/tradingrule.RoundToTick）；执行服务保留滑点后的原始价（10.005）
归因表 | 卖出 1 万股        | fee          | 撮合=price=30      | 执行=price=29.985      | 差异=true | 原因=费用基数不同：撮合层佣金按 tick 取整后的成交价计（10.00×1e4×0.03% = 30.000），执行服务按未取整的滑点价计（9.995×1e4×0.03% = 29.985）；两侧都只算佣金，印花税/过户费在 pkg/fees 的结算口径另计
归因表 | 5000 股 x 20000 量 | quantity     | 撮合=qty=2000      | 执行=qty=5000          | 差异=true | 原因=参与率截断归撮合层（需要 bar volume 与 LiquidityFactor）；执行服务无参与率参数
```

判据：
- 出现**未登记**的差异 ⇒ 红（「未归因不得宣称保真」）；
- 已登记差异**实际一致**（表陈旧）⇒ 也红（陈旧归因表同样在撒谎）。

## 4. 因在飞而跳过（如实登记）

| 设计要求的落点 | 跳过原因 | 依赖关系 / 重开条件 |
|---|---|---|
| `e2e/v2/diff_attribution_test.go` | `e2e/v2/suite_test.go` 正被另一路会话改动（本会话禁改该包） | 需 e2e 编排（事件内核 + paper/回测同跑）稳定后补；包级归因已在本文件复现，不阻塞 E-V22-5 的 core 腿 |
| `E-V22-1` 的登记 | 判据 `go test ./pkg/backtest -run TestRuleSet -v` 在 `pkg/backtest`（禁改） | 该包 owner 落 `[T]` 登记；当前该测试已存在且绿 |

## 5. 门禁

```
$ go test ./pkg/conformance -run "TestTradingRuleConformance|TestTradingRuleDiffAttribution" -count=1   → exit 0
$ go test ./pkg/conformance -count=1                                                                   → exit 0
$ go test ./internal/repoguard -run TestV2Evidence -count=1                                            → exit 0
```
