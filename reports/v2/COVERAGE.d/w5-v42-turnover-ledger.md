# V2.0 · I-V35.P3 换手预算日度记账面（E-V35-4）· core 仓登记

- 会话/任务：`CORE-V2-W5-V42-TURNOVER-LEDGER`（2026-12-01）
- 设计点 `I-V35.P3`（换手预算）的**记账源腿**，验收 `E-V35-4`
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2 `I-V35.P3`、§3 `E-V35-4`
- 本会话文件域：`pkg/turnover/{ledger.go,ledger_test.go}`、`pkg/storage/{turnover_ledger.go,turnover_ledger_test.go,postgres.go}`、`docs/design/adr-046-amendment-gate-order.md`、`docs/TASKS.md`、`reports/v2/E-V35-4/`
- **不碰**：`pkg/risk/*`（四路并行改动）、`pkg/risk/order_chain.go`（接线另立单 `CORE-V2-W5-V42-TURNOVER-WIRING`）

## [T] 单测证据

- `E-V35-4` — 「换手日账面」：按交易日开账、成交后记账、跨日重置、重启从存储恢复。
  四条失败语义各有一条判据（**三种改坏必须红**）：
  - 重启后已用额度必须仍是已用值（关池 → 重连 → 新 `Source`）：
    `TEST_DATABASE_DSN=… go test ./pkg/storage -run TestTurnoverLedgerRestartRestoresUsed -v`；
  - 跨交易日重置按**交易日历**而非自然日，且非交易日连开账都开不了：
    `go test ./pkg/storage -run TestTurnoverLedgerCrossDayResetsByTradingCalendar -v`；
  - 未开账的读面必须 `ErrDayNotOpened`（读不到 ≠ 用了 0）：
    `go test ./pkg/storage -run TestTurnoverLedgerUnopenedDayIsRefused -v`；
  - 配套腿：同一 `fill_ref` 只计一次、超限照记、同日重开不得改额度、库层兜底（外键 + 只增触发器）：
    `go test ./pkg/storage -run "TestTurnoverLedger(DuplicateFillCountedOnce|OverLimitFillIsStillRecorded|ReopenCannotChangeDayBudget|DatabaseGuards)" -v`。
  - 源侧无库腿（缺账本/缺日历装配失败、日历不含当日拒开账、日历故障 fail-closed、日期归一）：
    `go test ./pkg/turnover -count=1 -v`。
  - DDL 形状（Migration 079 进迁移序列、建表只一条）：
    `go test ./pkg/storage -run TestTurnoverBudgetLedgerDDL -v`。
  真库口径：专用库 `tellurion_turnover_test`（宿主 PG 16.15 `127.0.0.1:5432`，一次性建库 + 全量迁移）。
  **没有**连 `tellurion-next` 活栈（`127.0.0.1:15432`）或 `:55432`。
  破坏验证：重启归零 / 跨日累计 / 读不到当 0 / 摘掉日历裁决（第四条为加固），见
  `reports/v2/E-V35-4/mutation.log`。

## 备注（不计入登记）

- **交易日历不新建**：core 的 `public.trading_calendar` 已随 SVC-CORE-DATA-RETIRE 退役
  （owner = 数据服务）；`pkg/turnover.TradingCalendar` 是结构化窄接口，由装配层注入
  `marketdata.Provider.GetTradingDays`（`cmd/analysis/setup.go` 的 `dataAdapter.GetTradingDays`）。
  「日历不含当日」无法区分「休市」与「日历未同步」，两者都拒开账 —— 后者若放行会开出一份额度。
- **记账粒度 = 成交**：订单会撤、会部分成交，换手是已成交名义额；`fill_ref` 幂等，
  回执重试不重复计。**在途委托不预留额度**（恢复口径是已成交），要预留需引入委托生命周期，另立单。
- **读不到账 = 拒绝**：未开账 `ErrDayNotOpened`、查询失败单独包装；理由与
  `TurnoverBudget`「未初始化 ⇒ 拒绝、无预算 ≠ 无约束」同源，也与「读不到 ≠ 没有」一致。
- **记账源不裁决**：超限成交照记（成交已发生），读面如实给出 `Used > Limit` / `Remaining()==0`，
  由闸门在下单前拒绝下一笔 —— 拒绝入账会让真实换手在重启后消失。

## [T] 补记：预算侧回填 + 惰性开账（`CORE-V2-W5-V42-TURNOVER-RESTORE`，2026-12-01）

- 同属 `I-V35.P3` 的补记腿：上一段给的是**账**（源 + 存储 + 读面），这一段补的是
  接线要用的**两个入口** —— 账读回来了往哪儿放（`risk.TurnoverBudget.Restore`/`Reconcile`）、
  当日账由谁开（`turnover.Source.EnsureOpen`）。
- 本会话文件域：`pkg/risk/{turnover_budget.go,turnover_budget_restore_test.go}`、
  `pkg/turnover/{ledger.go,ensure_open_test.go}`、`pkg/storage/turnover_budget_restore_test.go`、
  `docs/TASKS.md`、`docs/design/adr-046-amendment-gate-order.md`、`reports/v2/E-V35-4/`
- **不碰**：`pkg/risk/order_chain.go`（适用集与接线归 `CORE-V2-W5-V42-TURNOVER-WIRING`）。

### [T] 单测证据

- 补记腿 —— 「回填与惰性开账」三条口径各一条判据（**五种改坏必须红**）：
  - 回填前拒单、回填后已用 = 库内 `SUM(notional)`（重启不归零）：
    `TEST_DATABASE_DSN=… go test ./pkg/storage -run TestTurnoverBudgetRestoreMatchesStoredSum -v`；
  - 内存与库内不一致要红（内存多记 / 库内多记两个方向）：
    `TEST_DATABASE_DSN=… go test ./pkg/storage -run TestTurnoverBudget(ReconcileCatchesUnaccountedFill|RestoreMatchesStoredSum) -v`；
  - 重启拿新权益回填 ⇒ 拒（额度不得被放大）：
    `TEST_DATABASE_DSN=… go test ./pkg/storage -run TestTurnoverBudgetRestoreRejectsNewEquityAfterRestart -v`；
  - 无库腿（回填/核对的校验与幂等、惰性开账的五条失败语义）：
    `go test ./pkg/risk -run "TestTurnoverBudget(Restore|Reconcile)" -v`、`go test ./pkg/turnover -run TestEnsureOpen -v`。
  - 破坏验证：回填归零 / 同日不核权益 / 读账失败即开账 / 摘掉日历裁决 / drift 不报，
    见 `reports/v2/E-V35-4/mutation-restore.log` 与 `reports/v2/E-V35-4/restore-and-lazy-open.md`。

