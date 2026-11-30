# E-V44-1 · 事件引擎门与风控防火墙门（core 仓两个腿）

- 会话/任务：`V2-W2-EVENT-KERNEL-PARITY`
- 日期：2026-12-01
- 范围：设计 §I-V44.P3（事件引擎门）与 §I-V44.P4（风控防火墙门）在 **core 仓**
  的两个腿。E-V44-1 的另外两个腿（文件湖 / 宽表）属 `I-V44.P1/P2`，落点在
  tellurion-data，由 W1 的 data 侧登记，本报告不含。

## 1. 入口与实测结果

```
$ go test ./e2e/v2 -run TestK3Authority -v      → ok（5 个子用例全绿）
$ go test ./e2e/v2 -run TestFirewallChain -v    → ok（12 个子用例全绿）
$ go test ./e2e/v2 -count=1                     → ok
```

## 2. 事件引擎门（I-V44.P3）

判据：`e2e/v2/k3_authority_test.go::TestK3Authority`。

| 子用例 | 钉住的东西 | 依据 |
|---|---|---|
| K3 前 | 日频引擎是唯一权威；事件内核不声明双跑 ⇒ 拒绝；声明双跑 ⇒ 出数但产物 `reference` | ADR-044 D1/D6 |
| K3 后 | 事件内核是唯一权威；旧引擎即使双跑也只能出 `reference`；每阶段恰一个权威 | ADR-044 D1/D4 |
| 同一 run | 混用两引擎指标 ⇒ 拒绝（返回第一个引擎即两套权威并行） | ADR-044 D4/D6 |
| 可重放 | 同一冻结输入、仅到达序不同 ⇒ 同一事件序摘要；权威标签 `engine=event_kernel` + `metric_caliber_id` | ADR-044 D3/D5 |

实现落点：`pkg/backtest/metric_authority.go` 新增
`ArtifactClass`（`authoritative` / `reference`）、`MetricAuthority.Class(phase)`
（产物地位**由阶段推导**，不由调用方自报）、`ValidateRunMetrics(phase, items)`
（同一 run 单引擎）。

为什么地位要由阶段推导：允许自报就会出现「事件内核在 K3 前声称自己权威」的产物，
而那正是 ADR-044 D1 要挡的。`Class` 对非权威引擎一律返回 `reference`，双跑只决定
「能否出数」，不提升地位。

## 3. 风控防火墙门（I-V44.P4）

判据：`e2e/v2/firewall_test.go::TestFirewallChain`。

| 闸门 | 可失败用例（实测红-绿两态见 `mutation.log`） | 落点 |
|---|---|---|
| 边界 | 杠杆 3 > 硬边界 1 ⇒ 拒绝；权重 0.5 > 0.2 ⇒ **裁剪**到 0.2 且标记 `Clipped`；缺 `bounds_version` ⇒ 装配失败 | `pkg/risk/clipper.go` |
| 流动性 | ADT 未知 ⇒ 拒绝（未知流动性 ≠ 无约束）；ADT 1000 × 参与率 0.1 ⇒ 裁到 100 股 | `pkg/risk/clipper.go` |
| 冷静期 | 触发后拒绝开仓、窗口（半开区间）过后自动解除、时钟不得倒退 | `pkg/risk/cooldown.go` |
| 熔断 | 回撤 30% 越过 10% ⇒ 接管、禁止开仓；**减仓仍允许**；无理由不得解除；NaN 回撤 ⇒ 报错而不是静默不触发 | `pkg/risk/breaker.go` |
| 串联 | `NewFirewall` 缺任一闸门配置 ⇒ 装配失败；`nil` 防火墙 ⇒ 拒绝（缺闸门 ≠ 放行） | `pkg/risk/firewall.go` |

### 3.1 裁剪器宿主 = core 进程内（ADR-046 D3）

设计里 `Clip` 入口标的是目标态（`pkg/risk` 现无该入口）。本批按 ADR-046 D3
**在 core `pkg/risk` 落裁剪器**，不碰 risk 仓：

- 只依赖纯数值（不 import risk internal、不发起远程调用、不读时钟）；
- 版本纪律：`BoundsVersion` 缺失即拒绝 —— 改边界必须换版本，否则审计分不清
  「同一份参数被哪一版边界裁过」；
- 与 `CheckOrder` 分工不变：裁剪器裁**参数包**，`CheckOrder` 裁**订单**
  （数量/停牌/单票权重），两者不互相替代（ADR-046 §5.4）。

### 3.2 本批**不是** V-33/V-34/V-35/V-36 的完整实现

如实划界，避免与那几条线重复建设：

- 本批落的是「四闸门要有物理落点、且每道门能被拒」的**最小可失败实现**；
- 未做：完整 `parameter_bounds` 参数词典（行业/风格/止损区间）、ADT 口径本身
  （`pkg/backtest/adt.go`，V-34.P1）、换手预算（V-35.P3）、熔断动作分级与
  ACK 链（V-36.P4/P5）、`pkg/trading`/`pkg/execalgo` 接线、单入口静态护栏
  （`internal/repoguard` 归口门禁维护者）。
- 后续批在这四个文件上**扩展**，不另立第二份实现（`Clip` / `CooldownState` /
  `BreakerState` 各只有一处）。

### 3.3 两处容易做反的语义（已钉住）

1. **冷静期与熔断不得阻断减仓**：`Firewall.AdmitReduce()` 只检查防火墙是否装配。
   把止损锁在风控里，等于风控自己在制造风险（V-35.P2）。
2. **熔断回撤不自动解除**：只能 `Release(reason)` 且理由非空（无恢复证据不得解除，
   I-V36.P6）。回撤/日亏由 `metrics` 侧算好后以观测值喂入（`BreakerInput`），risk
   层**不持有权益曲线、不重算净值** —— ADR-048 D2/D6 明写「在 risk 内重算净值视为
   破坏单源」，而 core 护栏 `TestAnalyticsImplementationStaysFrozenInCore` 也钉住了
   `pkg/risk` 不得新增对 `pkg/backtest/metrics` 的引用。于是口径只有一处（`metrics`
   的 `CalculateMaxDrawdown`），事实流向是「组合状态机 → metrics → risk 阈值判定」。

## 4. 破坏验证

见同目录 `mutation.log`：两处改坏（`ValidateRunMetrics` 跳过混用检查、`Clip`
把未知 ADT 当无约束），各留四要素（非零退出 + FAIL、改坏前后 SHA256、逐字节一致、
复绿退出码）。破坏验证在 `git worktree` 临时副本内完成，共享工作树只留终态。
