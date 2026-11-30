# E-V20-2 · 引擎内 z-score 迁移清单与同值证明（I-V20.P1/P5）

- 任务：V2.0 W2 · `I-V20.P1`（三处引擎内 z-score 迁到 `pkg/feature/normalize.go`）
  + `I-V20.P5`（迁移完成后再上静态守卫）
- 取证方式：`go test ./pkg/backtest -run TestRawLedger -v -count=1` 的真实日志，
  下表数值全部来自 `t.Logf`，不是手写期望值。
- 对拍基准：`pkg/backtest/raw_ledger_test.go` 里保存了迁移前两份实现的**逐字副本**
  （`legacyZScoreCrossSection` / `legacyCSZScore`），只在测试中存在。

## 1. 迁移清单（旧站 → 新站）

| # | 旧落点 | 旧形态 | 新落点 | 处置 |
|---|---|---|---|---|
| 1 | `pkg/backtest/factor_derive.go:316` `zScoreCrossSection` | 内联求和 → 均值 → 平方和 → `math.Sqrt` → 逐点相减 | `pkg/feature/normalize.go` `CrossSectionZScore` | **删除**内联实现，调用点改为 `feature.CrossSectionZScore(day.values)` |
| 2 | `pkg/expression/operators.go:277` `csZScore` | 内联同样的整体标准差 | `pkg/feature/normalize.go` `CrossSectionZScoreSlice` | **删除**本地函数，`registry.go` 的 `cs_zscore` 算子直接绑定特征层函数 |
| 3 | `pkg/backtest/engine.go:2393-2415`（`LoadFactorCache` / `GetFactorZScore`）+ `run_context.go:451`（`factorZScore`） | 只读缓存：**不含任何归一化算式** | 不变（仍是访问器） | 「迁移」= 缓存只承载特征层产物；由 `TestRawLedger/缓存读路径只承载特征层产物` + 守卫共同钉住 |

第 3 处需要说明：设计 §1 把它列为「引擎内 z-score」是因为**数值流向**经过引擎
（外部预计算的 z-score 经 `LoadFactorCache` 进入 run）。它本身没有可删的算法，
所以这里的证据不是「删了代码」，而是：
- 缓存读路径逐位透传特征层产物（改坏即红，见 `mutation.log` 破坏 2 的对照）；
- 守卫扫 `pkg/backtest` 生产代码，禁止任何新的内联标准化（见 §4）。

## 2. 同值证明 A：引擎派生路径（同一份输入、同一组数值）

输入：4 只票 × 2 个交易日的收盘价，公式 `close`，走
`deriveFactorCrossSections`（引擎真实派生路径）。

| 交易日 | 标的 | 迁移前（旧算式，固定升序） | 迁移后（`feature`） | 逐位一致 |
|---|---|---|---|---|
| 2026-08-03 | 000001.SZ | -0.6624629875472585 (`0xbfe532e5944a6e06`) | -0.6624629875472585 (`0xbfe532e5944a6e06`) | ✅ |
| 2026-08-03 | 300750.SZ | -0.39294306372685855 (`0xbfd925faa9f966d5`) | -0.39294306372685855 (`0xbfd925faa9f966d5`) | ✅ |
| 2026-08-03 | 600000.SH | -0.66598821841768 (`0xbfe54fc6863401f8`) | -0.66598821841768 (`0xbfe54fc6863401f8`) | ✅ |
| 2026-08-03 | 600519.SH | 1.7213942696917972 (`0x3ffb8ad4b7bd91b5`) | 1.7213942696917972 (`0x3ffb8ad4b7bd91b5`) | ✅ |
| 2026-08-04 | 000001.SZ | -0.6642927474748885 (`0xbfe541e2dd2bfcfe`) | -0.6642927474748885 (`0xbfe541e2dd2bfcfe`) | ✅ |
| 2026-08-04 | 300750.SZ | -0.3896939421189858 (`0xbfd8f0bedc366c50`) | -0.3896939421189858 (`0xbfd8f0bedc366c50`) | ✅ |
| 2026-08-04 | 600000.SH | -0.6670355087504762 (`0xbfe5585ad9eb541c`) | -0.6670355087504762 (`0xbfe5585ad9eb541c`) | ✅ |
| 2026-08-04 | 600519.SH | 1.7210221983443508 (`0x3ffb894e929943a2`) | 1.7210221983443508 (`0x3ffb894e929943a2`) | ✅ |

基线：`ord` 的收盘价 `10.10 / 12.30 / 180.5 / 1500.0` 之类十进制价格**也能逐位
一致** —— 说明迁移没有引入任何算术变化（同样的 mean、同样的总体标准差、
同样的逐点相减顺序）。

## 3. 同值证明 B：算法未变、累加序被钉住

`TestRawLedger/截面 z-score：迁移前后同值` 对 9 组向量做三向对拍
（迁移后 / 旧算式+随机序 / 旧算式+固定升序）：

| 向量 | 与「旧算式 + 固定升序」 | 与「迁移前原版（随机遍历序）」 |
|---|---|---|
| 整数四只票 `{1,2,3,4}` | 逐位一致 | 逐位一致 |
| 含负值与零 | 逐位一致 | 逐位一致 |
| 缺失混入（NaN） | 逐位一致 | 逐位一致 |
| 大幅值 `{1e9, 1e9+1, 1e9+2}` | 逐位一致 | 逐位一致 |
| 单样本 / 全等截面 / 空截面 | 都不产出（`ok=false` 一致） | 同左 |
| 十进制价格 `{10.1, 10.35, 9.87, 11.02}` | 逐位一致 | ΔULP 随运行在 **0 ~ 594** 之间波动（见下） |
| 极小值 `{1e-9 … 4e-9}` | 逐位一致 | ΔULP 1 ~ 7 |

**为什么原版的差值会「跳」**：迁移前的实现直接 `for _, v := range raw` 求和，
Go 的 map 遍历顺序每次运行随机 ⇒ 求和顺序变 ⇒ 末位漂。实测（同一进程内重复调用）：

```
迁移前实现第 0 次调用时 a 已漂移：-0.25489449824764443 → -0.2548944982476444
迁移前实现 200 次重复调用是否出现漂移：true
```

迁移后（`feature.CrossSectionZScore`）按标的**升序**累加，200 次重复调用逐位一致
（`TestRawLedger/截面 z-score：迁移后逐位可复现（旧版做不到）`）。

结论（写在这里免得后人误读）：**算法语义没有变**（同样的 mean/总体 std 定义，
与「旧算式+固定升序」逐位一致）；变的只是「累加序固定」，这是 ADR-044 D3
「浮点累加序固定」的直接落地。原版在十进制价格上本来就是逐位不可复现的，
所以「与迁移前逐位相等」只能相对「迁移前 + 固定序」定义 —— 对原版做逐位断言
等于断言一次随机的遍历顺序，那种用例会偶发红。

## 4. 静态守卫（I-V20.P5）

`internal/repoguard/no_normalization_in_engine_test.go` · `TestNoNormalizationInEngine`：

- 扫描 `pkg/backtest` 递归下所有**生产** `.go`（`_test.go` 除外，测试里的旧实现
  副本是对拍基准）；
- N1：`math.Sqrt(<商>)` ⇒ 违规（典型标准差）；
- N2：`/ <由 math.Sqrt 赋值的标识符>` ⇒ 违规（先算 std 再当除数）；
- 不钉：`math.Sqrt(252)`（指标年化）、`mean*math.Sqrt(annualization)/stdDev`
  （`monitor_report.go`，stdDev 来自统计量）、名字带 normalize 的输入规范化函数；
- 自检腿：把迁移前的实现当输入喂给检测器，必须报出 ≥2 条违规（证明「绿」不是
  因为检测器坏了）。

守卫上线当天为绿（迁移已完成）；破坏证据见 `mutation.log` 破坏 1。

## 5. 未覆盖 / 边界

- `pkg/expression` 的 `ts_std`、`cs_rank`、`cs_percentile` 仍是表达式算子的**自有**
  实现：它们是 DSL 语义的一部分（窗口/并列规则由算子定义），不属于「引擎内
  归一化」。本轮只迁 `cs_zscore`（与 `factor_derive` 同口径的那一处）。
- `internal/analysisartifact/builder.go:110-134` 是 z-score 的**消费方**（产物
  组装），不计算归一化，不在 I-V20.P1 的删除范围。
- 派生因子的时间维度前视风险不在本轮：截面归一化只用当日截面，`derivedDay`
  按日历日归组；时序窗口前视由 `feature.TimeSeriesStandardize` 的 `ErrFutureLeak`
  承担（`TestNormalization` 覆盖）。

## 6. 门禁

```
$ go test ./pkg/backtest -run TestRawLedger -v -count=1            → exit 0
$ go test ./pkg/feature -run TestNormalization -v -count=1          → exit 0
$ go test ./internal/repoguard -run TestNoNormalizationInEngine -v  → exit 0
$ go test ./pkg/backtest ./pkg/expression ./pkg/feature -count=1     → exit 0
```
