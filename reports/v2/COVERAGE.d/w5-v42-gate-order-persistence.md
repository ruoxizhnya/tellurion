# V2.0 · I-V42.P7 门序身份接线自证（core 腿）· core 仓登记

- 会话/任务：`CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE`（2026-12-01）
- 设计点 `I-V42.P7`（自证）+ `I-V42.P4`（core 落点），验收 `E-V42-6`
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2 `I-V42.P4` / `I-V42.P7`、§3 `E-V42-6`
- 本会话文件域：`pkg/storage/{backtest_results.go,postgres.go,backtest_gate_order_test.go}`、`pkg/persistence/types.go`、`pkg/backtest/{provenance.go,clip_provenance_wiring_test.go}`、`pkg/backtest/job/{job.go,job_test.go}`、`internal/orchestrationworker/{executor.go,worker_test.go}`、`cmd/analysis/{orchestration_jobs.go,gate_order_persistence_test.go,handlers_backtest_kernel_test.go}`、`cmd/worker/{main.go,result_face_test.go}`、`docs/{TASKS.md,openapi.yaml}`、`docs/design/adr-046-amendment-gate-order.md`、`reports/v2/E-V42-6/`

## [T] 单测证据

- `E-V42-6` — 「门序身份接线自证」：守卫由「零生产写入点」翻成「必须已接线」——
  生产代码里必须出现 `RequireComparable` 的真实调用点，且必须包含重算入口
  `pkg/storage/backtest_results.go`；扫描排除定义处（`pkg/backtest/provenance.go`、
  `pkg/persistence/types.go`）、只认调用形态 `.RequireComparable()`，并用
  `scan.RequireScanned` 自证生产 `.go` 文件数 ≥ 100（本次实测 419）—— 反向要求下
  「扫到 0 个文件」同样会假绿，自证不能省。判据：
  `go test ./pkg/backtest -run TestClipProvenanceRequireComparableIsWiredToRecomputeEntry -v`。
  配套腿（同批改动，`I-V42.P4` 的 core 落点）：`run.backtest_results` 的
  `gate_order_version/gate_order_hash`（Migration 077，两列同空或成对完整）、写入门径
  签名强制表态、存量行读成 `unrecorded`（不回落当前版本）、同 `run_id` 覆盖写
  （重算）前调 `RequireComparable` 且旧版本/摘要不符/未登记一律拒并报「门序版本不可比」。
  判据：`go test ./pkg/storage -run "TestBacktestResultGateOrderDDL|TestSaveBacktestResultRequiresGateOrder" -v`、
  `TEST_DATABASE_DSN=… go test ./pkg/storage -run "TestSaveBacktestResultRejectsIncomparableRecompute|TestBacktestResultLegacyRowIsUnrecorded" -v`
  （专用库 `tellurion_gate_order_test`）、`go test ./cmd/analysis -run TestGateOrderPersistence -v`。
  破坏验证：写入口不强制表态 / 摘掉重算入口校验 / 存量行回落成当前版本（storage 读面与
  `mapToJobRecord` 各一次），三种改坏各自必红，还原后逐字节一致并回绿 —— 见
  `reports/v2/E-V42-6/mutation.log`。

## 备注（不计入登记）

- **为什么身份原语在 `pkg/persistence`**：重算守卫在结果面写入期，而 `pkg/storage`
  不能 import `pkg/backtest`（后者测试是内部测试包且 import `pkg/storage`，反向即测试期
  成环）。规则只留一份实现，`ClipProvenance.RequireComparable` 委托给它。
- **同 `run_id` 覆盖写 = 重算入口**是有意的取舍：换口径重跑必须开新 `run_id`，不能覆盖；
  被这条拒绝时不是 bug。
- **`quant.run_provenance` 14 列一字未动**；`pkg/risk/*` 与 `cmd/analysis/handlers_execution*.go`
  本单不碰（另一会话在改手工单闸门）。
