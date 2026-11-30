# E-V02-1 · 越权审计：三条路径的拦截点与证据

依据：`tellurion-docs:docs/design/v2-0-implementation-design.md` §1 V-02.P5 与 §3 的
E-V02-1 行要求「三路径用例 `go test ./pkg/decision -run TestCrossPlaneAudit -v`」
并产出 `reports/v2/E-V02-1/three-paths.md`。本文件是该设计要求的产物；
按 AGENTS §10 Rule 3 的常规口径不新建 `*_REPORT.md`，此处按设计原文执行。

实现落点：`pkg/decision/audit.go`（判定纯函数 + 审计落点端口）
判据：`pkg/decision/audit_test.go` 的 `TestCrossPlaneAudit`

## 总览

| 路径 | 形态 | 拦截点（core） | 判据子测试 | HTTP 口径 |
|---|---|---|---|---|
| ① | 控制面令牌直调下单接口 | `classify`：`TokenPlane==control && Capability==order` → `ErrControlPlaneCannotOrder` | `TestCrossPlaneAudit/路径①：控制面令牌直调下单接口被拒（403）` | 403 |
| ② | 直连 DB 写订单表 | `classify`：`DirectWrite` → `ErrDirectTableWrite`；订单落库侧另有 `pkg/trading` 的 `decision_id` 强制 | `TestCrossPlaneAudit/路径②：绕过 OrderStore 直连 DB 写订单表被拒（403）` | 403 |
| ③ | 内网绕过网关直连执行面 | `classify`：`TokenPlane==execution && !IngressVerified` → `ErrGatewayBypass` | `TestCrossPlaneAudit/路径③：内网绕过网关直连执行面被拒（401）` | 401 |

共同纪律（同一判据内断言）：

- **允许也要留痕**：`PathAllowed` 事件同样落审计（`TestCrossPlaneAudit/合法跨面之外的正常路径放行且留痕`）；
- **审计写失败即阻断**：`ErrAuditWriteFailed`（`TestCrossPlaneAudit/审计写失败即阻断（fail-closed）`）；
- **无法描述的事件不落审计**：缺主体/时点/目标的尝试返回 `ErrAuditAttemptInvalid`，
  且不产生半条记录（`TestCrossPlaneAudit/非法尝试被拒绝且不落审计`）。

## 路径①：控制面令牌直调下单接口

- 拦截点：`pkg/decision/audit.go` 的 `classify`（纯函数）。控制面只有
  `CapabilityResearch`，`CapabilityOrder` 只属于执行面；两者组合即越权。
- 状态码：`DenialStatus(ErrControlPlaneCannotOrder) == 403`。
- 无 DSN 等价验证：整条路径在内存判定，`recordingSink` 断言审计事件
  `Path=control_plane_direct_order, Allowed=false`，不变量与数据库无关。
- 尚需接线（W1）：`cmd/analysis/route_policy.go` 的下单路由中间件调
  `Auditor.Authorize` 并把返回错误映射 403（I-V02.P1 的范围）。

## 路径②：直连 DB 写订单表

- 拦截点一（here）：`DirectWrite=true` 的尝试一律 `ErrDirectTableWrite`（403）——
  「谁想绕过 OrderStore」这件事必须可见。
- 拦截点二（`pkg/trading/order_store.go`）：所有写入必须带 `decision_id`
  （`ErrOrderWithoutDecision`），`GuardedOrderStore` 把校验做成装饰器，
  `Update` 也不允许把 `decision_id` 清空（`TestOrderRequiresDecision`）。
- 无 DSN 等价验证：路径②的判定本身是内存判定；「写不进去」的等价证明是
  `GuardedOrderStore.Save` 在**调用内层 store 之前**返回错误
  （`countingOrderStore` 断言 saves==0），无需数据库即可证明拦截发生在写入之前。
- 尚需接线（W2）：订单表写权限收口（DB 角色）与 `internal/repoguard` 的 SQL 扫描。

## 路径③：内网绕过网关直连执行面

- 拦截点：`classify` 要求执行面令牌必须伴随网关/服务网格的入口证明
  （`IngressVerified`）；缺证明返回 `ErrGatewayBypass`（401，而不是 403：
  这一侧根本无法确认调用者是谁）。
- 无 DSN 等价验证：内存判定 + 审计事件断言（`Path=gateway_bypass, Allowed=false`）。
- 尚需接线（W2）：`deploy/` 的网络策略与启动期校验（当前的 `IngressVerified`
  由装配层写入，取值来源在 W2 的网关 attestation 里落地）。

## 复跑命令与退出码（2026-12-01 实跑）

```
$ go test ./pkg/decision -run TestCrossPlaneAudit -count=1     → exit 0
$ go test ./pkg/decision -run TestIntentBoundary  -count=1     → exit 0
$ go test ./pkg/trading  -run TestOrderRequiresDecision -count=1 → exit 0
```

破坏验证见同目录 `mutation.log`（审计写失败不再阻断 → 判据红 → 逐字节还原复绿）。

## 无 DSN 下的等价验证声明（如实）

本文件三条路径的「拦截发生」全部在**内存判定 + 审计端口**这一层被断言，
不依赖 PostgreSQL，因此无 DSN 也能跑出结论。**未覆盖**的是：

- `quant.decision_ledger` / 订单表的真实写入拒绝（需要真库腿）；
- `cmd/analysis` 的下单路由中间件、`deploy/` 网络策略（W1/W2 接线）。

这两处不声称已验证。
