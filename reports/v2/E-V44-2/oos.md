# E-V44-2 · OOS 报告（真栈 walk-forward，2026-12-01）

- 栈：`tellurion-next`（analysis @ 127.0.0.1:8085；隔离库 pg @ 15432）
- 镜像：`tellurion-core:ev442`，由干净 worktree（HEAD `fb45991` + 本单的写截止修复）构建，
  只重建 analysis 一个容器；`/readyz` → database / schema ok
- 请求：`POST /api/walkforward`（`mode` 同步），200，耗时 **210.89 s**，响应 **237,237 bytes**
- 判据：`oos_status=locked` + `oos_valid=true` + 服务端签发锁（`issuer=core.walkforward`）

## 1. 结论先说（不粉饰）

**这是一份真的 OOS 报告，结论是「策略未通过样本外」。**

- `pass_rate = 0.5`，`overall_pass = false`，`avg_test_sharpe = -1.32`，`avg_test_return = -0.92%`；
- 两折合计样本外成交 145 笔（72 / 73），不是空样本；
- 第二折样本外明显劣化（Sharpe -3.19、胜率 30.1%、`oos_vs_train = -123.99`），第一折为正（Sharpe 0.56）。

按验收口径，本报告**不构成 E-V44-2 通过**：设计要求 OOS 样本「扣费 / 含退市 / 含制度约束」，
本次满足扣费与制度约束（见 §5），但**样本不含退市票**（选票规则要求窗口内 ≥300 个交易日有数据，
退市票会被这条规则排除）、且票池只有 30 只（非全市场）。这两点写在 §6，不作为通过理由。

## 2. 这次跑的到底是什么

| 项 | 值 |
|---|---|
| 策略 | `momentum`（`top_n=5`，`lookback_days=10`）|
| 票池 | **30 只**，规则：`market.ohlcv_daily_qfq` 在 2025-01-02..2026-06-29 内 ≥300 个交易日有数据，按代码升序取前 30（`000001.SZ`…`000042.SZ`，全部深市主板）|
| 区间 | 2025-01-02 .. 2026-06-29 |
| 折数 | **2**（train 90 / test 90 / step 90）|
| 隔离带 | `purge_days=2` + `embargo_days=2` ⇒ `gap_days=4`（`source=request`，显式给出）|
| 锁 | `locked=true`，`digest=321665820d25982f8f866a2d538bc04ed4be21da4d4c6b6f8f918323f5adeb6f`，`folds=2`，`issuer=core.walkforward`，`issued_at=2026-12-01T12:37:10Z` |
| OOS 状态 | `oos_status=locked`、`oos_valid=true` |

逐折（`window_index` / 训练窗 / 测试窗 / 样本外指标）：

| # | 训练窗 | 测试窗 | 样本外成交 | 收益 | Sharpe | 最大回撤 | 胜率 | 训练 Sharpe |
|---|---|---|---|---|---|---|---|---|
| 1 | 2025-01-02..2025-05-19 | 2025-05-26..2025-09-29 | 72 | +2.14% | 0.556 | -2.57% | 52.8% | -1.626 |
| 2 | 2025-05-22..2025-09-23 | 2025-09-30..2026-02-12 | 73 | -3.10% | -3.191 | -3.47% | 30.1% | +0.026 |

**digest 的绑定范围（别把它当票池指纹）**：`test_window_lock.digest` 是锁定的**测试窗（日期）**指纹；
服务端的**锁身份**是「策略 ⊕ 股票池（排序）⊕ 起止日期」（`walkForwardIdentity`，
`cmd/analysis/walkforward_leakage.go:156`），但**身份不进 digest**。实测：同策略同区间只把票池改成 3 只
（`000001/000002/000004.SZ`）复跑，digest 仍是本表的 `32166582…5adeb6f`。所以复现时**票池以 §2 表为准**，
digest 只能证明「同一组测试窗、服务端签发」，不能证明「同一票池」。

## 3. 票池：数据够，但同步请求的长度是硬约束

- 全库可用票：`market.ohlcv_daily_qfq` 共 **5774** 只，2025-01-01 起 ≥400 个交易日的有 **5351** 只；
  2025-01-02..2026-11-13 覆盖 **451** 个交易日。**数据覆盖不是瓶颈。**
- 本次只取 30 只，原因是**同步请求时长**：WFA 时长 ≈ 票池 × (train+test) × 折数，随票池线性增长，
  且 `/api/walkforward` 没有异步出口。实测：100 票 × (240+60) 跑 15 分钟仍未结束（客户端 `--max-time 900`
  主动切断）；30 票 × (90+90) × 2 折 = **211 秒**完成。
- 因此本报告是**机制级样本**，不是全市场样本外结论。

## 4. 73.9 秒那次「服务端 200、客户端空回复」的根因与修复

- 根因：服务级 `WriteTimeout` = **60 s**（`pkg/bootstrap/server.go`），是**绝对**写截止。
  WFA 在 60 s 时早已算完一部分但响应还没写，服务端在 60 s 处把连接关掉 → 客户端 `curl` 得到
  empty reply（exit 52），而中间件日志仍记 `status=200 latency=73943ms`。**不是客户端超时，
  也不是网关超时。**
- 修复（`cmd/analysis/handlers_walkforward.go`）：与同步回测同一处置——只用
  `extendWriteDeadline(w, walkForwardWriteBudget)` 放宽**本端点**的写截止，不动全局 `WriteTimeout`，
  不靠调用方调大超时。预算 = `syncBacktestRunBudget + syncBacktestWriteSlack`。
- 修复后的实证：同一端点 **281 s / 211 s** 两次完整返回，客户端拿到 222,633 / 237,237 bytes；
  另有一次 100 票请求持续 **15 分钟**连接未断（客户端自设上限退出，服务端仍在跑）。
  这条不能用「调大超时」替代：预算写在端点里，且判据（`mutation.log` M1/M2）证明隔离带与锁不可绕过。

## 5. 扣费与制度约束（本次实际生效的口径）

- 成本：`commission = 0.03%`（`fees.DefaultCommissionRate`）、`slippage = 0.1%`
  （`backtest.DefaultSlippageRate` = `fees.FixedSlippageRate`，V-40 收口后不再用 0.01%）、
  成交时点 `next_open`。
- 制度约束在真栈日志里可见（同一次运行的容器日志）：
  `Trade blocked: stock hit limit-up (涨停), cannot buy`（涨停拒买）、
  `stop_loss_checker … take profit triggered`（止盈触发）、
  `Adjusted target: netting actual owned qty` / `Target position reconciled with tracker holdings`（T+1 可卖量约束）。
- 退市：**未覆盖**（见 §6）。

## 6. 局限（决定本报告不能算验收通过）

1. **不含退市票**：选票规则要求窗口内 ≥300 个交易日有数据，退市/长期停牌票被这条规则天然排除
   ⇒ 存在幸存者偏差。要满足 E-V44-2「含退市」，需要一份**含退市票的票池**（按上市日/退市日取交集，
   而不是按数据行数筛）。
2. **非全市场**：30 只 / 5351 只可用票（0.56%），且集中在深市主板；全市场样本受 §3 的同步时长约束，
   需要异步 WFA 出口或分批折数。
3. **测试窗 warm-up 侵蚀**：同参数下把测试窗压到 20 个交易日时，样本外 **0 成交**（策略需要
   10 个交易日回看才能出信号，窗口太短则整段空仓）。本次因此把测试窗放到 90 个交易日；
   更短的窗会产出「锁签齐全但 OOS 全 0」的报告，**那种报告不得当证据**。
4. **折数只有 2**：样本外 272 个交易日、145 笔成交，统计功效有限；`overfit_score=1`、
   `prob_no_overfit=0`、`stability_score=1` 也说明这套样本不足以支撑「稳健」结论。

## 7. 复现

```powershell
# 1) 修复版 image（干净 worktree，只重建 analysis）
docker build -f %TEMP%\wt-ev442\Dockerfile.service -t tellurion-core:ev442 %TEMP%\wt-ev442
docker compose -p tellurion-next -f docker-compose.yml `
  -f deploy/compose/isolated-test.override.yml `
  -f %TEMP%\tellurion-next.override.yml -f %TEMP%\ev442.override.yml `
  up -d --no-deps --force-recreate analysis-service

# 2) 请求体（与本报告 §2 一致）
curl.exe -s --max-time 1800 -X POST http://127.0.0.1:8085/api/walkforward `
  -H "Content-Type: application/json" --data-binary "@%TEMP%\wfa30b.json"

# 3) 验收这三项
#    status=200 / leakage_control.oos_status=locked / leakage_control.oos_valid=true
#    digest 应为 321665820d25982f8f866a2d538bc04ed4be21da4d4c6b6f8f918323f5adeb6f
#    （只证明同一组测试窗；票池不进 digest，见 §2 的「digest 绑定范围」）
```

判据（隔离带 + 锁不可绕过）与两刀破坏验证见同目录 `mutation.log`。

**定稿后同代复核（2026-12-01）**：本单提交 `2139cbf` 后，从该 SHA 的**干净 worktree** 重建
`tellurion-core:ev442`、只 `up -d --no-deps --force-recreate analysis-service`，`/readyz` →
`database/schema/sandbox_pit_audit` 全 ok；同参数 3 票冒烟 `POST /api/walkforward` → 200 / 18.48 s /
70,854 bytes、`oos_status=locked` + `oos_valid=true`、digest 与上式同值（说明重建后端点与锁仍在原位）。
冒烟仅用于「重建没弄坏端点」，不作为样本外证据。
