# E-V36-1 · 熔断接管态持久化与读面（V-36.P3）

- 日期：2026-12-01
- 代码提交：`b537b71`（`feat(risk): 熔断接管态持久化与读面（V-36.P3）`）
- 范围：core `pkg/risk` + `pkg/storage` + `cmd/analysis`（读面）
- 台账：`CORE-V2-W5-V36-BREAKER-TAKEOVER`

## 1. 先查：熔断今天到底判什么、谁在喂、门能不能读到

| 问题 | 施工前事实 | 结论 |
|---|---|---|
| 判什么 | `BreakerConfig.MaxDrawdown` / `DailyLossLimit`；回撤口径本应来自 `metrics.CalculateMaxDrawdown`（ADR-048 D1/D2） | 两个维度都在，但阈值语义是「0 = 不启用」——与 contracts `ParameterBounds` 的指针三态冲突（已在本单订正） |
| 输入 / 谁 Observe | `BreakerInput{Date, Equity, Drawdown, DailyLoss}`，日期严格递增；`SetBreaker` 全仓**无生产调用点**，`Observe` 只在测试里被调用 | 回测侧应由运行期权益曲线逐日喂；实盘侧**没有生产者** |
| 接管标志存哪 | 只有进程内 `tripped bool`；`Release(reason)` 只清内存；库中无任何接管状态表 | 重启即归零 ⇒ 实盘不可接受 |
| 手工单能不能读到 | `ManualOrderPreset()` 把 breaker 标 `not_evaluated`；`main.go` 只给手工单链装 `Bounds`；`cmd/analysis/handlers_execution*.go` 没有读取接管状态的字段 | **读不到**；本单不改 preset / 不动执行 handler（另一会话在真栈验证那条链） |

## 2. 落点与理由

- `quant.risk_breaker_state`：每 scope 一行，`active` + `tripped_at/by` + 最近一次
  `last_released_at/by/reason` = **当前真相**。
- `quant.risk_breaker_events`：`trip` / `release` 各一行，**只增**；触发器拒绝
  `UPDATE` / `DELETE`。
- 为什么选 core 自有 `quant` schema：
  - `run.backtest_results` 是回测产物（一次 run 一行），接管理解为账户级实盘状态，放进去会把两种事实混在一起；
  - config 已被 `CORE-RISK-RETIRE` 护栏禁止承载限额（`max_drawdown` / `daily_loss_limit` 键由 repoguard 反向守卫）；
  - 进程内状态重启即丢，正是本单要治的缺陷。
- 迁移：`pkg/storage/postgres.go` 追加 Migration 078（`BreakerTakeoverSchemaDDL`），只追加，不动既有迁移指纹。

## 3. 语义（三条失败形态分别被什么挡住）

| 失败形态 | 挡点 | 判据用例 |
|---|---|---|
| 重启后自动解封 | 启动 `LoadTakeover` 从状态行恢复 `active`；事件表留 trip 记录 | `TestBreakerTakeoverSurvivesRestart` |
| 读不到当未接管 | `LoadTakeover` 读失败 ⇒ `TakeoverUnknown` + error；`CheckOpen` 拒绝；HTTP 503 `status=unknown` 且**无 `active` 键** | `TestBreakerTakeoverUnreadableIsNotClear` / `TestBreakerTakeoverReadFace` |
| 解除无痕 | ① `ReleaseBy` 要求 actor + reason；② 先落库成功再改内存；③ 挂存储后旧 `Release(reason)` 拒绝；④ 存储层只接受 active 行；⑤ 库层 CHECK 要求 inactive 行必须带完整 provenance | `TestBreakerTakeoverReleaseRequiresProvenanceAndDurability` / `TestBreakerTakeoverPersistenceSemantics` |

阈值三态（2026-12-01 用户订正）：

- `nil` = 未登记 ⇒ 该维**不可判**，`CheckOpen` 报「熔断不可判（阈值未登记：…）」并拒绝；
- 显式 `0` ⇒ `Validate` 拒绝（0 不是「关闭」）；
- 故意关闭 ⇒ `DisableMaxLoss` / `DisableDailyLoss` 独立开关（与登记值互斥）。

## 4. 判据（本次实跑）

```text
go test ./pkg/risk -run 'TestBreakerTakeover|TestBreakerConfigTriState' -count=1   → ok
go test ./pkg/storage -run 'TestBreakerTakeover' -count=1                          → ok（真库腿见下）
go test ./cmd/analysis -run 'TestBreakerTakeoverReadFace|TestRouteContract_CodeToSpec' -count=1 → ok
go test ./pkg/risk ./e2e/v2 ./internal/repoguard -count=1                          → ok
```

真库腿（专用库，不碰活栈）：

```text
库：tellurion_breaker_takeover_test（宿主 PG 16.15 127.0.0.1:5432，一次性建库 + Migration 078 DDL）
TEST_DATABASE_DSN=postgres://…/tellurion_breaker_takeover_test?sslmode=disable
go test ./pkg/storage -run 'TestBreakerTakeover' -count=1 -v
→ PASS（日志：persistence-db.log）
```

真库腿钉住：trip 幂等（重复触发只有一条事件）、无 actor/reason 的解除被拒且状态不变、
裸 SQL `UPDATE … SET active=FALSE` 触发 `risk_breaker_state_provenance` CHECK、
事件表 `UPDATE`/`DELETE` 被触发器拒。

## 5. 破坏验证（独立 worktree @ `b537b71`，真做真还原）

日志：`mutation-persistence.log`；还原后文件 `sha256=9528DADF…C75C9EF3` 与主树一致。

| 编号 | 变异 | 结果 |
|---|---|---|
| M1 | `applyRecord` 忽略 `rec.Active`（重启即解封） | `TestBreakerTakeoverSurvivesRestart` 红；还原绿 |
| M2 | `LoadTakeover` 读失败折成 `TakeoverClear` 且不报错 | `TestBreakerTakeoverUnreadableIsNotClear` 红；还原绿 |
| M3 | `ReleaseBy` 跳过落库（内存单边解封） | `TestBreakerTakeoverReleaseRequiresProvenanceAndDurability` 红；还原绿 |

## 6. 如实登记的缺口

1. **权益曲线观测生产者仍缺**：broker `GetAccount().TotalAssets` 只是点值；core 没有
   活体权益曲线表、写入者或调度（`quant.portfolio_snapshot` 只出现在回测结果保留
   策略里）。要接真实熔断，需先有「实盘账户权益日度快照」的持久化与调度，再按
   `metrics.CalculateMaxDrawdown` 算回撤/日亏后调 `ObserveContext`。本单**没有**造假曲线。
2. **订单路径仍不消费接管态**：`ManualOrderPreset` 不改、`handlers_execution*` 不动；
   接管态目前是「可持久化、可读、可留痕解除」，真正拦单要等触发源落地后同批接线。
3. **解除没有 HTTP 写口**：只能经 `ReleaseBy` 或 SQL；SQL 会被 CHECK 强制写 provenance。
4. `consecutive_loss_limit` 有契约字段，但 `BreakerState` 今天没有该维消费者。

## 7. 变更文件

- `pkg/risk/breaker.go`：阈值三态、`ObserveContext` 落库、`CheckOpen` 不可判/未知、`Release` 无痕拒绝
- `pkg/risk/breaker_persist.go`（新）：`TakeoverStore` 端口、`LoadTakeover`、`ReleaseBy`、只读视图
- `pkg/risk/order_chain.go`：仅把装配条件改为 `Breaker.HasAnyDimension()`（不动闸门顺序）
- `pkg/storage/breaker_takeover.go`（新）+ `postgres.go`（Migration 078）
- `cmd/analysis/wiring/breaker_takeover.go`（新）：storage → risk 端口适配
- `cmd/analysis/handlers_risk.go`：`GET /api/risk/breaker`（503 unwired / 503 unknown，均无 `active` 键）
- `cmd/analysis/main.go`：启动读一次接管态并落日志；存储可见时接读面
- `docs/openapi.yaml`：读面契约（503 语义写死）
- 测试：`pkg/risk/breaker_persist_test.go`、`pkg/storage/breaker_takeover_test.go`、`cmd/analysis/handlers_risk_breaker_test.go`
