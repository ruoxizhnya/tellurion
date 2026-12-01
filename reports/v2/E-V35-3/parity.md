# E-V35-3 · 回测与实盘同一冷静期口径（I-V35.P5/P6）· core 仓证据

- 会话/任务：`V2-W2-COOLDOWN-PARITY`；设计点 `I-V35.P5`（回测同规则）+ `I-V35.P6`（审计观察点），验收 `E-V35-3`
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2 V-35（`I-V35.P5` 落点
  `core:pkg/backtest/engine.go`；验收命令 `go test ./e2e/v2 -run TestCooldownParity -v`）
- 本会话文件域：`pkg/risk/cooldown.go`、`pkg/backtest/{engine.go,engine_daily.go,run_context.go}`、
  `pkg/bootstrap/engine.go`、`pkg/trading/engine.go`、`e2e/v2/cooldown_parity_test.go` 与本编号证据目录

## 1. 为什么这条对拍值得做（历史事实）

**本次接线之前，冷静期在 core 的生产代码里不存在**（缺陷 `RISK-V35-COOLDOWN-UNWIRED`，
登记在 `tellurion-risk:docs/TASKS.md` 一 §）。这不是「未测试」，是「零构造点」：

```
$ git grep -n "NewCooldownState(\|NewFirewall(" HEAD -- "*.go" | grep -v _test.go
HEAD:pkg/risk/cooldown.go:56:func NewCooldownState(cfg CooldownConfig) (*CooldownState, error) {
HEAD:pkg/risk/firewall.go:53:func NewFirewall(cfg FirewallConfig) (*Firewall, error) {
HEAD:pkg/risk/firewall.go:57:	cooldown, err := NewCooldownState(cfg.Cooldown)

$ git grep -n "NewLiveEngine(" HEAD -- "*.go" | grep -v _test.go
HEAD:pkg/trading/engine.go:67:func NewLiveEngine(
```

三行全部是**定义**与定义内部的自调用；实盘引擎也只有定义、没有生产构造点。
于是「回测与实盘一致」在此之前一直为真 —— 真得毫无内容：两侧都不挡。
所以本单不是「给已有能力补测试」，而是**先接线、再对拍**；对拍的价值在于
任一侧漏接、或任何一侧自己抄一份逻辑，都会红。

## 2. 接线落点（两侧都调 `pkg/risk` 的同一处入口）

| 侧 | 落点 | 动作 |
|---|---|---|
| 回测 | `pkg/backtest/engine.go:1314` | 日循环开头 `rc.advanceCooldown()`（每天一格） |
| 回测 | `pkg/backtest/engine.go:1488` | `processStopLosses` 返回的止损标的逐个 `rc.triggerCooldown` |
| 回测 | `pkg/backtest/engine_daily.go:375/502/584` | 开仓前唯一闸门 `cooldownAdmitOpen` → `CooldownState.CheckOpen` |
| 回测装配 | `pkg/bootstrap/engine.go` | `BuildBacktestEngine` 默认注入（symbol 范围 / 3 交易日），失败即装配失败 |
| 实盘 | `pkg/trading/engine.go:366` | 保护性止损/跟踪止损**成交**后 `cs.Trigger(key)` |
| 实盘 | `pkg/trading/engine.go:239` | `SubmitOrder`（开仓方向）先 `cs.CheckOpen(key)`，冷却中不报送 broker |
| 实盘 | `pkg/trading/engine.go` | `AdvanceCooldown(ticks)`：实盘没有日循环，时钟由调用方按交易日推进 |
| 观察点 | `pkg/risk/cooldown.go` | `CooldownObserver` / `SetObserver`：事件长在状态机内部（审计与对拍共用） |

接线后构造点（生产代码，非测试）：

```
$ git grep -n "risk.NewCooldownState(" -- "*.go" ":!*_test.go"
pkg/backtest/engine.go:2542:	if _, err := risk.NewCooldownState(cfg); err != nil {
pkg/backtest/run_context.go:234:		if cd, err := risk.NewCooldownState(*seedCooldown); err == nil {
```

**剩余缺口（如实记录，不在本单冒充收口）**：`trading.LiveEngine` 今天仍**没有生产构造点**
（`NewLiveEngine(` 只出现在测试里），所以「实盘路径已接线」≠「生产已生效」。
`RISK-V35-COOLDOWN-UNWIRED` 因此保持开放，缺口从「两条路都没接」缩小为「实盘装配点缺失 +
冷静期参数未版本化进 run spec / provenance」。

## 3. 判据与实测输出

```
$ go test ./e2e/v2 -run TestCooldownParity -count=1 -v
=== RUN   TestCooldownParity
    cooldown_parity_test.go:450: 回测侧冷静期事件：[tick=1 op=advance key= allowed=true tick=1 op=check_open key=000001.SZ allowed=true tick=1 op=check_open key=600000.SH allowed=true tick=2 op=advance key= allowed=true tick=2 op=trigger key=600000.SH allowed=true tick=3 op=advance key= allowed=true tick=3 op=trigger key=000001.SZ allowed=true tick=4 op=advance key= allowed=true tick=4 op=check_open key=000001.SZ allowed=false tick=4 op=check_open key=600000.SH allowed=false tick=5 op=advance key= allowed=true tick=5 op=check_open key=000001.SZ allowed=false tick=5 op=check_open key=600000.SH allowed=true tick=6 op=advance key= allowed=true tick=6 op=check_open key=000001.SZ allowed=true tick=7 op=advance key= allowed=true tick=8 op=advance key= allowed=true]
    cooldown_parity_test.go:451: 实盘侧冷静期事件：[tick=1 op=advance key= allowed=true tick=1 op=check_open key=000001.SZ allowed=true tick=1 op=check_open key=600000.SH allowed=true tick=2 op=advance key= allowed=true tick=2 op=trigger key=600000.SH allowed=true tick=3 op=advance key= allowed=true tick=3 op=trigger key=000001.SZ allowed=true tick=4 op=advance key= allowed=true tick=4 op=check_open key=000001.SZ allowed=false tick=4 op=check_open key=600000.SH allowed=false tick=5 op=advance key= allowed=true tick=5 op=check_open key=000001.SZ allowed=false tick=5 op=check_open key=600000.SH allowed=true tick=6 op=advance key= allowed=true tick=6 op=check_open key=000001.SZ allowed=true]
--- PASS: TestCooldownParity (0.04s)
PASS
ok  	tellurion/e2e/v2	0.099s
exit code: 0
```

（回测侧多出 tick=7/tick=8 两格是 run 的交易日数差异：脚本只到 d5，回测区间到 d7。
两侧**可比的每一格**逐字一致；比较项是 `check_open` 全序列与 `trigger` 全序列。）

全包回归（同一批改动）：

```
$ go test ./pkg/backtest ./pkg/trading ./pkg/risk -count=1
ok  	tellurion/pkg/backtest	12.151s
ok  	tellurion/pkg/trading	0.309s
ok  	tellurion/pkg/risk	0.204s
```

## 4. 脚本（两侧喂同一份）

| 日 | 事件 | 期望 |
|---|---|---|
| d0 | 开 B、开 A（标的升序） | 放行 ×2 |
| d1 | A 跌到 9.2 ⇒ 止损成交（tick2，until=5） | — |
| d2 | B 跌到 9.2 ⇒ 止损成交（tick3，until=6） | — |
| d3 | 尝试开 B / 开 A | 均拒 |
| d4 | 尝试开 B / 开 A | B 拒；A **放行**（tick5 == until，到期边界） |
| d5 | 尝试开 B | **放行**（tick6 == until） |

- **回测侧**：真实 `RunBacktest`（`InMemoryProvider` + 探针策略 + `RiskManager.CheckStopLoss`），
  观测 = 当日是否出现该标的开仓成交。
- **实盘侧**：真实 `trading.LiveEngine`（真实 `SubmitOrder` + 报价驱动的保护性止损成交），
  观测 = `SubmitOrder` 是否被接受（被拒即不报送 broker）。
- tick 口径：两侧都在**每个交易日开头**推进一格 —— 回测在日循环开头，实盘由调用方
  `AdvanceCooldown(1)`（实盘没有日循环，时钟源只能是外部会话）。

## 5. 两条防「假对拍」的口径

1. **两侧必须调同一处入口**：每侧的 `risk.CooldownState` 都装同一个
   `cooldownRecorder`（`risk.CooldownObserver`）。事件长在 pkg/risk **内部**，
   所以「这条路径真的调到了」是可数的 —— 一条自己抄了一份逻辑的路径不会产生任何事件，
   对拍当场红。只比较两侧结论数字是不够的：两份实现同时写错也会「一致」。
2. **单点改动两侧同时变**：`cdWantAllowed` 是写死在用例里的字面量期望（不来自任何一侧实现）。
   把 `pkg/risk/cooldown.go` 的到期边界改一处（`now >= until` → `now > until`），
   两条路径一起移位、同时撞红这张表 —— 见 `mutation.log` 的 `M5-risk-boundary-single-point`。
   只跑一遍一致不算证据。

## 6. 破坏验证

五刀（回测不触发 / 回测不判定 / 实盘不触发 / 实盘不判定 / **pkg/risk 单点边界**）各自红、
还原后各自复绿、还原前后 SHA256 逐字节一致 —— 原文见同目录 `mutation.log`。
