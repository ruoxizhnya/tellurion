# V2.0 · I-V42.P3 融合腿（E-V42-4）· core 仓登记

- 会话/任务：`V2-W5-V42-BLEND`；设计点 `I-V42.P3`（融合：先验 + 似然 + 收缩），验收 `E-V42-4`
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §V-42 `I-V42.P3`
  （落点 core:`pkg/router/blend.go`；判据 `go test ./pkg/router -run TestBlend -v`）
- 本会话文件域：`pkg/router/**`（新建）、本编号证据目录、`internal/repoguard/package_wiring_test.go`
  的 `unwiredPackages` 一行（新包零生产导入者，护栏要求登记理由与接线条件）

## [R]/[Q] 登记项

- `E-V42-4` — 混合权重的 OOS 增益。产物 `blend-oos.md`：训练段 `[0,120)` 定权重、评估段
  `[120,200)` 评估、两段不重叠（重叠即 `ErrSegmentsOverlap`）；合成夹具上评估段平均收益
  +0.000400/期（等权基线 +0.000500，融合 +0.000900），λ=0.5 时权重 alpha/ beta /gamma =
  0.566667 / 0.266667 / 0.166667。反偷看证据：把评估段整体放大一千倍后权重摘要
  `712549e0…` 逐位不变（`TestBlendOOSWeightsIgnoreEvalRows`）。**范围仅 P3 融合腿**：
  `I-V42.P4` 的后处理顺序腿不在本单，`I-V42.P6` 的启用门禁仍按设计「不可判」，本条不得
  被读成「路由已可启用」。破坏验证三刀（去排序、权重读评估段、允许分段重叠）各自红、
  逐字节还原复绿，见本编号 `mutation.log`。

## 口径与边界

- **可复算**：权重只在按策略名字典序排好的切片上累加（包内没有按 map 顺序累加的写法）；
  `Blend.Digest` 是输入与权重的规范化 SHA256，`Blend.Verify` 可随时复算。
- **不偷看未来**：`BlendOOS` 只把训练段切片交给拟合；评估段在拟合完成后读一次，
  只进报告。
- **未覆盖**：真实行情的 OOS 增益、交易成本与容量；`pkg/risk/manager.go` 的后处理链
  （P4 的权重段已在 `pkg/router` 落地：归一→上限→取整→再归一，顺序由
  `PostProcessSteps()` 单一来源驱动并在用例里钉死）；设计 P6 的第四条「V2 参数包存在」
  （`Gate` 只判可执行的三条，不看、也不假装通过）。
- **P6 启用门禁**：`Gate` 判 OOS 增益 / 分段不重叠 / 摘要可复算三条，任一不成立即
  `ErrNotEnabled`；`BlendOOS` 的产物只是候选，执行面只接受 `Active`（只能由
  `Activate` 用门禁凭证换出，凭证按权重摘要 + 评估段指纹与报告绑定）。
- 生产消费者待 `I-V42.P4` 与 `I-V42.P6` 接线；接线后 `unwiredPackages` 里的
  `tellurion/pkg/router` 条目会由护栏自己报成陈旧并删除。
