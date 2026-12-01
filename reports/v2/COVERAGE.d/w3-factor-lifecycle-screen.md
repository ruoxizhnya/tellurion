# w3-factor-lifecycle-screen — V2.0 W3 因子生命周期与海选（core 仓，会话登记）

登记人：W3 因子生命周期/海选会话（`I-V13.*` / `I-V11.*` / `I-V19.P3,P5`）。
一个会话一个文件：本文件只登记本会话产出的 E-ID，不与他人文件交叉。

## [R]/[Q] 登记项

- `E-V11-1` — 千级候选批次（I-V11.P1/P2/P5）。产物 `reports/v2/E-V11-1/thousand-batch.md`
  （实跑千条批耗时/分配）+ `mutation.log`（独立 worktree 破坏验证）。
  判据命令：`go test ./pkg/mining -run "TestThousandBatchCost|TestScreenPipeline|TestPreRegisteredRules" -v`。

## [T] 存量证据目录

- `E-V11-3` — 淘汰审计（I-V11.P6）。`go test ./pkg/mining -run TestEliminationAudit -v`。
- `E-V11-4` — 幸存者只进精验、海选无转正接口（I-V11.P3）。`go test ./cmd/analysis -run TestScreenNoPromotion -v`。
- `E-V13-1` — 状态迁移审计 / 证据包 / 角色分离（I-V13.P1/P2/P6）。
  `go test ./pkg/mining -run "TestFactorLifecycle|TestApprovalRoles|TestPromotionEvidence" -v`。
- `E-V19-1` — 特征生命周期只读解析（I-V19.P3 core 腿）。
  `go test ./pkg/feature -run TestFeatureLifecycle -v`。

## 边界与非本会话范围（不是登记条目，不计入门禁）

以下腿落在别的仓或别的会话正在写的目录，本会话只交付 core 侧并明确不认领：

- `E-V13-2` / `E-V13-4`（无发版生效 / 草稿因子拒绝）：判据落在 `e2e/v2`
  （`TestFactorRegistration`），该目录由 e2e 会话独占。core 侧的可测语义已落在
  `TestRegistrationDrivenCompute`（`pkg/mining`）：approved 后按名解析→编译、草稿 fail-closed、
  回滚后不再参与计算。
- `E-V13-3`（回填/回滚演练）：判据命令是 data 仓 `go test ./internal/sync -run TestBackfill`。
  core 侧回滚语义（新引用失效、钉住仍命中、校验失败冻结）已落在 `TestLedgerRollback`。
- `E-V11-2`（零代码/零 DDL 候选）：需要 `contracts:CandidateSpec` + `e2e/v2 TestZeroDDLCandidate`，
  两侧都不在本会话可改范围。
- `E-V13.P4`（数据回填与调度）与 `I-V19.P4`（引擎不枚举因子）：分别属 data 仓与 `pkg/backtest` 会话。
- `I-V19.P5` 的 agent 腿（`pkg/ai/tools` 发现工具）：属 agent 仓；core 侧的目录查询与
  「未登记不可发现」语义已落在 `pkg/feature` 与 `pkg/mining.FactorStates`。
