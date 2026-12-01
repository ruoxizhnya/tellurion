# RISK-V35-COOLDOWN-UNWIRED · 能力面收口记录（2026-12-01）

> 结论先行：**能力已建，生产未生效**。本条不标 ✅。
> 真实实盘链（`trading.LiveTrader` + `cmd/analysis.ExecutionHandler`）没有成交回报流，
> 已单独立账 `docs/TASKS.md` 的 `CORE-V2-W5-LIVE-FILL-FEED`（该条明写：不得以
> 「`LiveEngine` 已接冷却」为由关闭）。

## 一、交付物

| 位置 | 内容 |
|---|---|
| `pkg/trading/live_cooldown.go` | `NewWiredLiveEngine`：`LiveEngine` 的**唯一生产构造入口**。缺 `Store` / `Policy` / `Equity` / `Scope` / `asOf` 任一即构造失败，不返回半接线引擎 |
| 同上 | 内部固定 `risk.NewPersistentCooldownController`（落库）+ `pc.Restore(ctx, asOf)`（重启不解冻，读不到库就不许开市） |
| 同上 | `EquityFromBroker`：权益适配器，取不到 / 非有限 / 非正一律返回 error（**不用 0 / 上次值 / 初始资金顶替**） |
| `pkg/trading/engine.go` | `cooldownEquity` 改 `func() (float64, error)`；取数失败 ⇒ `onError`「判据未执行，冷却未生效」且**不观测**；`Broker.GetAccountBalance` 的契约写死为「账户总权益（现金 + 持仓市值）点值」 |
| `internal/repoguard/live_engine_ctor_test.go` | 守卫：生产代码直接调 `NewLiveEngine(` 即红（唯一豁免 = 那个入口自己） |

## 二、权益口径（写进代码注释与台账）

- 分母 = **账户总权益**（现金 + 持仓市值）的**点值**，取「处理这笔止损成交的那一刻」；
- 不是曲线（不重估、不累计、不看历史）、不是可用资金（少持仓市值，同一个 3% 会放大）、
  不是初始资金 / 上次值；
- 与回测侧同源：`pkg/backtest` 的权益 = 现金 + 持仓按收盘价重估。两侧可比的前提是分母同义。

## 三、判据（本地可执行）

```
$ go test ./pkg/trading  -run 'TestNewWiredLiveEngine|TestHandleStopLossCooldown|TestEquityFromBroker' -count=1
ok  	tellurion/pkg/trading
$ go test ./internal/repoguard -run TestLiveEngineOnlyBuiltThroughWiredConstructor -count=1
ok  	tellurion/internal/repoguard
$ TEST_DATABASE_DSN=… go test ./... -count=1     # 带真库全量
exit 0
```

用例钉的三件事：

1. 走入口时止损触发**真的落库**（`fakeCooldownStore.triggerCount == 1`），且「未经判据」
   告警**不出现**；小亏（0.5%）不冷却，与旧口径「任何一笔都冷却」区分开；
2. 缺依赖（store / policy / 权益口径 / scope / 时钟）**构造失败**且错误点名缺什么；
3. 重启后仍冻结（库里的 active 行不得被当成「没在冷却」）；读库失败**构造失败**（读失败 ≠ 没冷却）。

## 四、破坏验证（独立 worktree `%TEMP%\wt-unwired`，逐字节还原）

### 刀 1：持久化控制器换成内存控制器

改坏：`risk.NewPersistentCooldownController(pc)` → `risk.NewCooldownController(state, cooldown.Policy)`
（冷却照跑，但不写库）。
前后 SHA256：`284E4EDB…77AC4` → `724E6B44…BF329`。

```
--- FAIL: TestNewWiredLiveEngine_WiresPersistentCooldown (0.00s)
    live_cooldown_test.go:96: 触发必须落库一次，得到 0 条（内存冷却但库里没有 = 重启就丢）
exit 1
```

还原后 `284E4EDB…77AC4`（逐字节一致），复绿 exit 0。

### 刀 2：摘掉 `pc.Restore`

改坏：删掉构造里的 `pc.Restore(ctx, asOf)` 段（重启即忘）。
改坏后 SHA256：`8513F353…91B83`。

```
--- FAIL: TestNewWiredLiveEngine_RestoresAndStaysFrozenAfterRestart (0.00s)
    live_cooldown_test.go:195: 重启后必须仍处于冷却（库里的 active 行不得被当成「没在冷却」）
--- FAIL: TestNewWiredLiveEngine_RestoreFailureRefusesToStart (0.00s)
    live_cooldown_test.go:213: 读不到冷却状态必须构造失败（读失败 ≠ 没在冷却）
exit 1
```

还原后 `284E4EDB…77AC4`（逐字节一致），复绿 exit 0。

## 五、边界（如实）

- 本仓**没有任何进程构造 `LiveEngine`**：这些用例证明的是「能力就绪 + 宿主接线只有一条路」，
  **不是**「冷却在真实下单里生效」。真实链缺成交回报流，见 `CORE-V2-W5-LIVE-FILL-FEED`。
- 持久化 `Scope` 无默认值（必填）：今天没有生产读面用它，给默认值只会让装配面与读面各猜一个。
- 非目标：本单不做 `Firewall` / `TurnoverBudget` 的生产构造点 —— 它们属于同一张台账的下一格，
  且同样卡在成交回报流上。
