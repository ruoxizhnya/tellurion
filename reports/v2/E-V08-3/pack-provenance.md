# E-V08-3（core 腿）· 状态→参数包路由的**来源面**（ADR-046 §12.1）

任务单 `CORE-V2-V08-P4-PACK-PROVENANCE`（`docs/TASKS.md`）；设计 `I-V08.P4`；验收 `E-V08-3`。

## 0. 起点（避免把已落地的东西记成新做的）

- 纯映射腿 **已落地**：`afdd847` 新增 `pkg/risk/regime_routing.go`（`Route` / `RegimeRoutingTable` /
  `RouteDecision`，`TestRegimeRouting` 8 个子用例）；
  `16f7cbf` 把「路由失败默认防守包」改成**显式声明的 `on_unknown`**（不内置默认包）。
- 本单补的是 ADR-046 §12.1 的**来源面**：`pack_version` / `pack_source` / `fallback_reason`
  三项此前只是 `RouteDecision` 上的三个分散字段，**没有任何判据要求它们与参数同进同出** ——
  把 `Pack.Params` 单独抄走、改两个数、回测变好，报告里只剩「params」。

## 1. 交付

`pkg/risk/regime_pack_provenance.go`：

| 类型/函数 | 作用 |
|---|---|
| `PackProvenance` | 三项 + `params_digest`（参数与来源同一条记录的机械凭据） |
| `PackProvenance.Validate` | 版本必填；`pack_source` 只接受 `routing:regime` / `fallback:on_unknown`；兜底必写 `fallback_reason`、判定必须为空；缺摘要即拒 |
| `RoutedParameters` | 响应载体：`Params` 与 `Provenance` 绑成一条记录 |
| `RoutedParameters.Validate` | 先校来源（**只换权重不写来源在这里红**），再校参数非空，最后比对摘要（**权重改过而来源未动在这里红**） |
| `RouteDecision.Provenance()` / `.Routed()` | 把路由结论摊成来源凭据 / 返回校验过的响应；不完整即错误，不返回半条记录 |

`PackSource` 沿用路由腿已有的两个字面量（`routing:regime` / `fallback:on_unknown`），
没有新造第三个来源值；兜底仍按**版本**寻址，不按状态寻址。

## 2. 判据

```
$ go test ./pkg/risk -run "TestRegimeRouting|TestRegimePackProvenance" -count=1 -v
--- PASS: TestRegimeRouting (0.00s)                                # 既有 8 条
--- PASS: TestRegimePackProvenance (0.00s)
    --- PASS: 判定路径_⇒_三项齐全且来源是_routing:regime
    --- PASS: 兜底路径_⇒_来源是_fallback:on_unknown_且写明原因
    --- PASS: 只换权重不写来源_⇒_拒绝                              # 本单核心
    --- PASS: 权重改过但来源仍挂旧包_⇒_拒绝
    --- PASS: 来源与原因错配_⇒_拒绝（5 个子例）
    --- PASS: 空参数不是「用默认值」
    --- PASS: 零值_RouteDecision_不得伪装成有来源
    --- PASS: 响应是快照：改拿到的参数不得改到路由表
```

四条破坏验证见 `mutation.log`（独立 worktree `%TEMP%\tellurion-regime-wt` @ `d835d11`）。

## 3. 未接线（如实登记，不造入口）

- 今日 `pkg/risk` **没有** `Route` 的生产调用方：`policy.go` / `manager.go` / `order_chain.go`
  都还没接路由（设计表 I-V08.P4 的「接线留后续单」）。因此**没有**在 `order_chain` 里加一道
  永远 `not_evaluated` 的 regime 门 —— 那只会让「门存在」看起来像「门在把关」。
- **重开条件**：当有人把 `RegimeRoutingTable` 装配进策略选择（`Policy`/`manager`）并把
  `RoutedParameters` 写进 run provenance 时，本单的 `Routed()` 就是它的入口；届时 `E-V08-3`
  从「能力可用、未接线」转为「端到端可验」。
- 回测窗口 / as-of / 状态陈旧**不在本层判**：那是 `RegimeProvenance`（检测侧）的事实。
  检测侧判不出来时传 `nil` 或词表外值，路由走不可判路径（默认拒 / 显式兜底并标注）。
