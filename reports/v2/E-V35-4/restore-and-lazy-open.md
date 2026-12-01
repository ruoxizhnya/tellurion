# E-V35-4（补记）· 预算侧回填 + 惰性开账 · core 腿

任务单 `CORE-V2-W5-V42-TURNOVER-RESTORE`（`docs/TASKS.md`）；设计 `I-V35.P3` / 验收 `E-V35-4`。
上一张单（`CORE-V2-W5-V42-TURNOVER-LEDGER`）交付的是**账**（`pkg/turnover` 源 + `pkg/storage` 日账 + 读面）；
本单交付接线要用的**两个入口**，且**不碰** `pkg/risk/order_chain.go`（适用集与接线归
`CORE-V2-W5-V42-TURNOVER-WIRING`）。

## 1. 缺陷现场（施工前实测）

- `risk.TurnoverBudget` 只有 `Reset`（把 `used` 清 0）与 `Consume`：**没有任何入口能把库里当日的
  `SUM(notional)` 读回预算**。于是每次重启 `used` 都从 0 起算 —— 额度凭空恢复，当日已打出去的换手
  被当成没发生过。
- `turnover.Source` 只有 `Open`：它假定调用方已经知道「今天还没开账」。手工单没有那个调用方，
  当日账因此永远不开，换手门只能一直以「未初始化」拒单。

## 2. 交付的语义（四条口径，逐条对齐上级要求）

| 口径 | 落点 | 判据 |
|---|---|---|
| 未开账 / 读不到 ⇒ 拒（无预算 ≠ 无约束） | `TurnoverBudget.Reconcile` 未初始化即拒；`Source.EnsureOpen` 读账失败直接拒 | `TestTurnoverBudgetReconcile/未初始化`、`TestEnsureOpenFailsClosedOnLoadError` |
| 同日重开只在权益与日比例**完全一致**时幂等，否则拒 | `Restore` 的 `ErrTurnoverBudgetMismatch`；`EnsureOpen` 的 `ErrDayAlreadyOpened` | `TestTurnoverBudgetRestoreRejectsNewEquityAfterRestart`（真库）、`TestEnsureOpenRejectsReopenWithNewTerms` |
| 内存已用与库内 `SUM(notional)` 不一致要红（真库） | `Reconcile` 的 `ErrTurnoverBudgetDrift`（容差 1e-6，一分钱也算不一致） | `TestTurnoverBudgetRestoreMatchesStoredSum`、`TestTurnoverBudgetReconcileCatchesUnaccountedFill`（真库） |
| 日历取不到的语义与账本一致（**取数失败 ≠ 休市**，两者都不得凭空开额度） | `EnsureOpen` 复用 `requireTradingDay` | `TestEnsureOpenFailsClosedOnCalendarError`、`TestEnsureOpenRejectsHoliday` |

补充两条实现取向（写进类型注释，不靠调用方自觉）：

- `pkg/risk` **不** import `pkg/turnover`：`risk.LedgerDay` 与 `turnover.DayState` 同口径，由装配层搬字段。
  两侧的错误哨兵因此不被打通 —— 「账本没开账」与「预算未初始化」是两句话。
- `Reconcile` **只报告不改写**：内存与账本对不上时，改哪一侧都需要人裁决（库是成交事实，
  内存是闸门正在用的额度）；自动取大或取小都会掩盖一侧的漏记。
- 超限回填**照收**（与账本「超限照记」同口径）：超限是既成事实，由 `Consume` 在下单前拒绝下一笔，
  不在回填时把事实改小。

## 3. 判据（可机械执行）

```
$ go test ./pkg/risk -run "TestTurnoverBudget(Restore|Reconcile)" -count=1 -v
$ go test ./pkg/turnover -run TestEnsureOpen -count=1 -v

$ TEST_DATABASE_DSN='postgres://postgres:postgres@127.0.0.1:5432/tellurion_turnover_test?sslmode=disable' \
    go test ./pkg/storage -run TestTurnover -count=1 -v
--- PASS: TestTurnoverBudgetRestoreMatchesStoredSum (0.09s)
--- PASS: TestTurnoverBudgetReconcileCatchesUnaccountedFill (0.08s)
--- PASS: TestTurnoverBudgetRestoreRejectsNewEquityAfterRestart (0.07s)
（同批还有 E-V35-4 原四条真库判据，均 PASS）
```

破坏验证：五条改坏全部在独立 worktree（`git worktree add %TEMP%\tellurion-turnover-restore-wt HEAD`
+ 拷入本单文件）里做，改坏必红、还原逐字节一致后复绿，见 `reports/v2/E-V35-4/mutation-restore.log`。

## 4. 环境事实（如实登记，不粉饰）

- 真库 = 专用库 `tellurion_turnover_test`（宿主 PG `127.0.0.1:5432`），**没有**连 `tellurion-next`
  活栈（`:15432`）或 `:55432`。
- **`go test ./pkg/storage -count=1`（整包，带 DSN）在本机连不上库**：`SQLSTATE 53300
  （sorry, too many clients already）`。整包 77 个 DB 用例并行各自开池，宿主 PG
  `max_connections = 100`（实测空闲时 `pg_stat_activity` 仅 6 条），瞬时并发超过上限。
  该红**与本单无关**：同一命令在 HEAD 的干净 worktree（不含本单任何文件）上复现同一批
  `TestCooldownPersistenceSemantics` / `TestFactorSignOff_*` 失败。本单只跑定向腿
  （`-run TestTurnover`），它不超限、且覆盖本单全部真库判据。
- 无 DSN 时 `pkg/storage` 会显式 FAIL（「本套件未验证任何数据库语义」横幅），这是既有纪律，
  不是本单引入；无库环境用 `SKIP_DB_TESTS=1`。
