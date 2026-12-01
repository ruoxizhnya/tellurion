# E-V44-2 · OOS 报告（真栈 walk-forward，2026-12-01）

- 栈：`tellurion-next`（analysis @ 127.0.0.1:8085；隔离库 pg @ 15432）
- 镜像：`tellurion-core:ev442`（由干净 worktree `%TEMP%\wt-ev442` 构建，只重建 analysis 一个容器）
- 请求：`POST /api/walkforward`，**200**，耗时 **529.15 s**，响应 **383,249 bytes**
- 请求体：见 §8（50 只票的完整 JSON，直接可跑；`reports/**/*.json` 被 `.gitignore:98` 挡住，故内联在本文，不另存文件）
- 票池逐票覆盖：`reports/v2/E-V44-2/pool.csv`
- 机器可读摘要：`reports/v2/E-V44-2/metrics.md`（本文数字均取自该响应，未经手工改写）
- 判据：`oos_status=locked` + `oos_valid=true` + 服务端签发锁（`issuer=core.walkforward`）+ **样本外成交非 0**

## 1. 结论先说（不粉饰）

**这是一份真的样本外报告：票池含退市票、样本外 221 笔成交、锁与服务端一致。结论是「策略未通过样本外」。**

- `pass_rate = 0`（0/3 折通过）、`overall_pass = false`；
- `avg_test_sharpe = -1.3683`、`avg_test_return = -4.10%`、`avg_test_max_drawdown = -4.49%`、`std_test_sharpe = 1.4923`；
- 三折样本外成交 **78 / 76 / 67 = 221 笔**（训练段合计 223 笔），**不是空样本**；
- 三折样本外收益 +0.10% / -4.20% / -0.63%，Sharpe -0.264 / -3.066 / -0.775；
- `overfit_score=1`、`prob_no_overfit=0`、`stability_score=1` —— 这套样本**不支持「稳健」结论**，如实记录。

**本报告能算 E-V44-2 的「OOS 报告」产物，但不能算「策略通过验收」。** 两件事必须分开：
前者要求「真跑、真锁、真成交、含退市」，本报告四条齐；后者是策略质量结论，今天的事实是**未通过**。

## 2. 这次跑的到底是什么

| 项 | 值 |
|---|---|
| 策略 | `momentum`（`top_n=5`，`lookback_days=10`）|
| 票池 | **50 只** = **20 只退市票** + 30 只存续票（明细见 `pool.csv`）|
| 区间 | 2025-01-02 .. 2026-11-13（**451** 个交易日，区间内数据覆盖完整）|
| 折数 | **3**（train 90 / test 90 / step 90）|
| 隔离带 | `purge_days=2` + `embargo_days=2` ⇒ `gap_days=4`（`source=request`，显式给出）|
| 锁 | `locked=true`，`digest=49c7eaf11654acc285bb40b09b6450daf925bb05e5949bad66cc85b9c40a87d0`，`folds=3`，`issuer=core.walkforward`，`issued_at=2026-12-01T13:08:31Z` |
| OOS 状态 | `oos_status=locked`、`oos_valid=true` |
| 成交口径 | `fill_timing=next_open`；`commission=0.0003`（0.03%）、`slippage=0.001`（0.1%）|

逐折（样本外 = 测试窗；训练窗指标只作对照）：

| # | 训练窗 | 测试窗 | 训练成交 | 训练收益 | 训练 Sharpe | 样本外成交 | 样本外收益 | 样本外 Sharpe | 样本外最大回撤 | 胜率 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | 2025-01-02..2025-05-19 | 2025-05-26..2025-09-29 | 77 | -6.54% | -1.523 | **78** | +0.10% | -0.264 | -4.49% | 37.2% |
| 2 | 2025-05-22..2025-09-23 | 2025-09-30..2026-02-12 | 72 | +0.75% | -0.051 | **76** | -4.20% | -3.066 | -5.28% | 32.9% |
| 3 | 2025-09-26..2026-02-06 | 2026-02-13..2026-07-03 | 74 | -4.49% | -3.243 | **67** | -0.63% | -0.775 | -3.66% | 35.8% |

`undefined_metrics` 只有一条：`avg_degradation` —— 第 2 折训练 Sharpe ≈ 0 ⇒ 比值无定义。
报告**没有**用 0 或上次值顶替这个数（契约的 `MarshalJSON` 写 `null` + `undefined_metrics` 说明原因）。

## 3. 票池：数据覆盖不是瓶颈，同步请求长度才是

先回答「票池够不够」这个问题，四问四答（均为 `market` schema 实测）：

| 问题 | 实测 | 结论 |
|---|---|---|
| 全库有多少票有日线 | `market.ohlcv_daily_qfq` 共 **5774** 只（2021-11-15..2026-12-01，6,355,817 行）| 数据在 |
| 区间内够长的票有多少 | 2025-01-02..2026-11-13（451 个交易日）内 ≥300 个交易日有数据的：存续 **5356** 只 + 退市 **20** 只 | 数据在 |
| **退市票有没有数据** | `market.stocks` 有 `delist_date`/`status`：delisted **344** 只，其中 **195** 只有日线，**55** 只落在本区间 | **有**（上一版报告说「不含退市」是选票规则造成的，不是没数据）|
| 为什么只取 50 只 | 同步端点的时长 ≈ 票池 × 窗口 × 折数。实测：6 只 39.9 s、50 只 2 折 352.7 s、**50 只 3 折 529.2 s**；100 只 × (240+60) 跑 15 分钟未结束（客户端自设上限切断）| **卡在同步请求长度**，不是数据 |

本次选票**改成按上市/退市日取交集**（不再按「窗口内数据行数 ≥300」筛，那会把退市票天然排除），
规则可复核：

1. 退市腿：`market.stocks.delist_date IS NOT NULL` 且在区间内 ≥300 个交易日有日线 ⇒ 命中的全部 20 只入池
   （退市日 2026-04-27..2026-11-13，覆盖深主板 / 创业板 / 沪主板 / 科创板 / 北交所）；
2. 存续腿：`delist_date IS NULL` 且在区间内 ≥300 个交易日有日线，按板块前缀各取头部若干
   （`000`3 + `002`6 + `300`6 + `600`5 + `601`2 + `603`4 + `688`4 = 30 只）；
3. 逐票的 `delist_date` / `days_in_window` / `first_bar` / `last_bar` 落盘在 `pool.csv`，**可逐行复核**。

**仍未覆盖的**（写在 §7，不当脚注）：50 / 5774 = **0.87%**，不是全市场。要做全市场样本外，
必须有**异步 WFA 出口**（提交 + 轮询）或分批跑并合并，同步端点做不到 —— 这一条是能力缺口，不是数据缺口。

## 4. 上次 73.9 s「服务端 200、客户端空回复」的根因（已核清并修复）

- **根因**：`pkg/bootstrap/server.go:219` 的 `WriteTimeout: 60 * time.Second` 是**绝对**写截止。
  WFA 在 60 s 时已算完一部分但响应还没写完，服务端在 60 s 处关连接 ⇒ 客户端 `curl` 得到
  empty reply（exit 52），而中间件仍记 `status=200 latency=73943ms`（响应码在写头时已定）。
  **不是客户端超时，也不是网关超时。**
- **修复**：`cmd/analysis/handlers_walkforward.go:194` 只对**本端点**放宽写截止
  （`extendWriteDeadline(c.Writer, walkForwardWriteBudget)`，`http.ResponseController`），
  预算 = `syncBacktestRunBudget(10m) + syncBacktestWriteSlack(2m) = 12m`；**不动全局 `WriteTimeout`，
  也不靠调用方调大超时**。
- **实证（本次同一条链）**：6 只 39.9 s / 50 只 2 折 352.7 s / **50 只 3 折 529.2 s 均完整返回**
  （100,652 / 262,721 / 383,249 bytes）。529.2 s 是旧 60 s 截止的 **8.8 倍**，且客户端拿到完整 JSON。
- **这条修复的边界**：预算写死在端点里，所以 **票池 × 折数的乘积有上限**（约 12 分钟）。
  想把票池做大，要的是异步出口，不是把超时继续调大 —— 调大只会把「送不出去」掩盖成「偶发失败」。

## 5. 扣费与制度约束（本次实际生效的口径，均取自同一次运行）

- **扣费**：`commission = 0.0003`（`fees.DefaultCommissionRate`，`tellurion-contracts` `ashare.go:68`）、
  `slippage = 0.001`（`fees.FixedSlippageRate`，`ashare.go:140`；V-40 收口后默认值单一口径）、
  成交时点 `next_open`。三者都在 `quant.run_provenance` 的 `run_spec_hash` 里（`fill_timing` 列可见 `next_open`）。
- **制度约束**（同一次运行的容器日志计数，`docker logs tellurion-next-analysis-service-1`）：

  | 约束 | 命中 |
  |---|---|
  | 涨停拒买 `Trade blocked: stock hit limit-up (涨停), cannot buy` | **106** |
  | T+1 可卖量削减 `T+1 partial fill: reducing sell quantity to sellable shares` | **20** |
  | 持仓对账 `Adjusted target: netting actual owned qty` | **670** |
  | 停牌/陈旧价顺延止损止盈 `deferred: symbol suspended` | **24** |
  | 止损 / 止盈触发 | 397 / 278 |

  退市票的最后一个交易日之后不再有 bar，引擎按「无价不成交」处理（不是补价、不是沿用旧价）。

## 6. 身份：能复现的三维有值，`version_hash` 结构性为空（这是缺口，不是通过项）

本次 6 次窗口回测在 `quant.run_provenance` 落 6 行（3 折 × train/test），逐行可查：

| 维度 | 值 | 状态 |
|---|---|---|
| `run_spec_hash` | `ae9dd66f…` / `3572605d…` / `bc3ad3ad…` / `3320288d…` / `6e87b84f…` / `6f230f09…`（逐窗不同）| 有值 |
| `dataset_snapshot_hash` | `5e533158…` / `ba3e2fc4…` / `6d96c432…` / `fb44a1a2…` / `a3d9e261…` / `939cb9ad…` | 有值 |
| `params_hash` | `adae2f45a94f8718dfd3d043ddb6640855f966b6960cd414b012d8c82bce082b`（6 行全同）| 有值 |
| `version_hash` / `artifact_hash` | **空** | **结构性缺口** |
| `engine_version` | `devel` | 弱身份 |
| `risk_rules_hash` | **空** | 本栈未接 risk 服务 |

### 6.1 为什么 `version_hash` 是空的（核到代码，不是「没跑出来」）

- `lookupStrategyGitHash`（`pkg/backtest/engine.go:1184`）只在 `strategy.GlobalPluginLoader` 里
  查得到该策略的 `GitHash` 时才返回值；`momentum` 是**编译进二进制的内置 Go 策略**，
  不走插件 loader（loader 只加载 `.so`），所以恒为 `""`。
- `provenance.go:431-432` 把这条写成显式设计：「内置策略的载体是编译进二进制的 Go 代码：
  没有 wasm / 插件字节码，也就没有 artifact_hash（N7：执行真相为空 = 无独立字节码可锁定）」。
- **全库佐证**：`select count(*) from quant.run_provenance` = **749** 行，
  `count(nullif(version_hash,''))` = **0**，`count(nullif(artifact_hash,''))` = **0**。
  即这个部署里**从来没有过**非空的 `version_hash`，与票池、折数、区间无关。
- **结论**：换成任何票池、任何折数都填不上 `version_hash`。要填只有两条真路径（都不是本单该做的）：
  ① 策略走**资产路径**（strategy 服务 `resolve` 返回 `identity.VersionHash`，`provenance.go:435-437` 已支持）；
  ② 把内置策略注册成插件并带源码 git 指纹（容器内无 `.git`，需构建期注入）。
- **它影响什么**：`E-V44-3`（身份冻结与复现）**仍然被挡着** —— 冻结只能覆盖 `run_spec` + 数据集两维。
  本报告**不**把这条写成「已完成」，`v1_elements` 的 OOS+身份一档继续按实际报 `absent`。

### 6.2 `engine_version=devel` 是第二个弱身份

`engineVersionWithSource`（`provenance.go:873`）的优先级是：构建期注入 → Go 构建信息 `vcs.revision`
→ 模块版本 → `"devel"`。本镜像在 `docker build` 下没有注入也没有 build info，落到 `devel`。
这是**已登记的已知边界**（`CORE-V2-P1A-ENGINE-VERSION-STAMP`），修法是构建时加版本 ldflags，
不是本单能顺手改的。本报告如实标 `devel`，不当成「等于某个 commit」。

## 7. 局限（决定本报告该怎么用）

1. **非全市场**：50 / 5774 = 0.87%，且存续腿是按板块前缀取的头部票（不是随机抽样，也不是市值加权）。
   统计结论只对「这 50 只」成立，**不得外推成全市场**。
2. **退市覆盖偏「近期退市」**：20 只退市票的退市日集中在 2026-04-27..2026-11-13；
   区间内更早退市的票因「窗口内 ≥300 个交易日」的入选门槛被排除（55 只里有 35 只不足 300 天）。
   要覆盖更早退市，需要按「上市日..退市日与测试窗取交集」逐票建窗，而不是共用一条全局窗口。
3. **只 3 折**：样本外 270 个交易日、221 笔成交。`overfit_score=1` / `prob_no_overfit=0` /
   `stability_score=1` 说明这套样本撑不起「稳健」判断；`avg_degradation` 因分母≈0 而无定义。
4. **测试窗不能压太短**：同参数把测试窗压到 20 个交易日时样本外 **0 成交**（策略要 10 个交易日
   回看才出信号）。**「锁签齐全但 OOS 全 0 成交」的报告不得当证据** —— 这条已写进判据。
5. **同步出口的硬上限**：12 分钟写预算 ⇒ 50 只 × 3 折已是本端点的实用上限（529 s，占预算 74%）。
   再往上必须做异步出口。

## 8. 复现

```powershell
# 1) 栈（既有 tellurion-next + 隔离 pg 15432；本单只重建 analysis 一个容器）
#    image: tellurion-core:ev442（含 handlers_walkforward.go 的写截止修复）
docker compose -p tellurion-next -f docker-compose.yml `
  -f deploy/compose/isolated-test.override.yml -f %TEMP%\tellurion-next.override.yml `
  -f %TEMP%\ev442.override.yml up -d --no-deps --force-recreate analysis-service

# 2) 请求体（下面这段原样存成 %TEMP%\wfa50full.json，注意 UTF-8 无 BOM）
#    {
#      "strategy": "momentum", "initial_capital": 1000000,
#      "stock_pool": ["000004.SZ","000016.SZ","000638.SZ","002731.SZ","002808.SZ","002898.SZ",
#                     "300029.SZ","301139.SZ","600193.SH","600355.SH","600421.SH","600599.SH",
#                     "600608.SH","600636.SH","600696.SH","601059.SH","601198.SH","605081.SH",
#                     "688287.SH","920305.BJ",
#                     "000001.SZ","000002.SZ","000006.SZ",
#                     "002001.SZ","002003.SZ","002004.SZ","002005.SZ","002006.SZ","002007.SZ",
#                     "300001.SZ","300002.SZ","300003.SZ","300004.SZ","300005.SZ","300006.SZ",
#                     "600000.SH","600004.SH","600006.SH","600007.SH","600008.SH",
#                     "601000.SH","601001.SH",
#                     "603000.SH","603001.SH","603002.SH","603004.SH",
#                     "688001.SH","688002.SH","688003.SH","688004.SH"],
#      "strategy_params": {"lookback_days": 10, "top_n": 5},
#      "start_date": "2025-01-02", "end_date": "2026-11-13",
#      "walk_forward_params": {"step_days": 90, "test_days": 90, "train_days": 90},
#      "purge_embargo": {"purge_days": 2, "embargo_days": 2}
#    }
curl.exe -s --max-time 1500 -X POST http://127.0.0.1:8085/api/walkforward `
  -H "Content-Type: application/json" `
  --data-binary "@%TEMP%\wfa50full.json" -o %TEMP%\wfa50full.out.json

# 3) 验四条判据（缺一条即本报告不成立）
#    status=200
#    leakage_control.oos_status = "locked"
#    leakage_control.oos_valid  = true
#    三折 test_result.total_trades 之和 > 0 且逐折均 > 0（本次 78/76/67）

# 4) 身份与口径（逐窗一行，共 6 行）
docker exec tellurion-next-pg-1 psql -U postgres -d tellurion -c `
  "select run_spec_hash, dataset_snapshot_hash, params_hash, engine_version, fill_timing
     from quant.run_provenance order by created_at desc limit 6;"
```

判据（隔离带 + 锁不可绕过）与两刀破坏验证见同目录 `mutation.log`。
