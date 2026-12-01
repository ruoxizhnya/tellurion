# V2.0 W3 OOS 证据（E-V44-2）· core 仓登记

- 会话/任务：`CORE-V2-EV44-2-OOS-REPORT`
- 登记日：2026-12-01
- 范围：`I-V44.P5`（OOS 报告与门禁）在 core 仓的产出一腿。报告正文
  `reports/v2/E-V44-2/oos.md`；破坏验证留痕 `reports/v2/E-V44-2/mutation.log`。

## [R]/[Q] 登记项

- `E-V44-2` — OOS 报告（真栈 WFA：**50 只票 = 20 只退市 + 30 只存续**、3 折、
  `oos_status=locked` / `oos_valid=true`、样本外成交 **221 笔**、锁 digest
  `49c7eaf1…a87d0`；参数与逐折指标见 `reports/v2/E-V44-2/oos.md` §2，
  逐票覆盖 `pool.csv`，机器可读摘要 `metrics.md`；判据入口
  `go test ./cmd/analysis -run "TestADV_BandCanNeverBeSkippedSilently|TestADV_LockOmission_CannotBypass|TestADV_LockForgery_ClientLockRejected"`
  + `reports/v2/E-V44-2/mutation.log` 两刀）。**本登记只证「报告真跑、含退市、有成交、锁有效」**：
  `version_hash` / `artifact_hash` 结构性为空（内置策略无插件字节码，见 `oos.md` §6.1），
  `E-V44-3`（身份冻结）**仍被挡着**，本文件不认领 E-V44-3。
