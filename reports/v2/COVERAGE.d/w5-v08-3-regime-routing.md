# W5 · V-08 · E-V08-3 core 腿（regime → 参数包路由的来源面）

- 设计 `I-V08.P4`；验收 `E-V08-3`；裁决口径 `ADR-046 §12.1`。
- 本会话文件域：`pkg/risk/{regime_pack_provenance.go,regime_pack_provenance_test.go}`、
  `reports/v2/E-V08-3/{pack-provenance.md,mutation-pack-provenance.log}`、`docs/TASKS.md`。
- **未改**：`pkg/risk/regime_routing.go`（纯映射腿已由 `afdd847` / `16f7cbf` 落地）、
  `pkg/risk/{policy,manager,order_chain}.go`（接线留后续单）。

### [T] 单测证据

- `E-V08-3`（core 腿）— 「参数包来源三项」的必填判据 + 四条破坏验证：
  `go test ./pkg/risk -run "TestRegimeRouting|TestRegimePackProvenance" -count=1 -v`。
  `TestRegimePackProvenance` 八条子用例：
  1. 判定路径 ⇒ `pack_version`/`pack_source=routing:regime`/`fallback_reason` 空/摘要非空；
  2. 兜底路径 ⇒ `pack_source=fallback:on_unknown` 且 `fallback_reason` 非空；
  3. **只换权重不写来源 ⇒ `ErrPackProvenanceIncomplete`**（本单核心，ADR-046 §12.1）；
  4. 权重改过而来源仍挂旧包 ⇒ `ErrPackProvenanceMismatch`（摘要对不上）；
  5. 来源/原因错配五例（兜底无原因、判定带原因、来源自造、缺版本、缺摘要）全拒；
  6. 空参数不是「用默认值」；
  7. 零值 `RouteDecision` 不得伪装成有来源；
  8. 响应是只读快照（改拿到的参数不改路由表）。
- 破坏验证（独立 worktree @ `d835d11`，四刀改坏全红、逐字节还原复绿）：
  `reports/v2/E-V08-3/mutation.log`。

### [T] 未接线（能力可用、无生产入口）

今日 `pkg/risk` 没有 `Route` 的生产调用方，因此**没有**在 `order_chain` 里加一道永远
`not_evaluated` 的 regime 门。重开条件 = 有人把 `RegimeRoutingTable` 装配进策略选择并把
`RoutedParameters` 写进 run provenance；届时以 `RouteDecision.Routed()` 为入口。
回测窗口 / as-of 归检测侧 `RegimeProvenance`，路由层不重复判、也不假装判过。
