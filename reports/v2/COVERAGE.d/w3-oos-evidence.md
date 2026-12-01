# V2.0 W3 OOS 证据（E-V44-2）· core 仓登记

- 会话/任务：`CORE-V2-EV44-2-OOS-REPORT`
- 登记日：2026-12-01
- 范围：`I-V44.P5`（OOS 报告与门禁）在 core 仓的产出一腿。报告正文
  `reports/v2/E-V44-2/oos.md`；破坏验证留痕 `reports/v2/E-V44-2/mutation.log`。

## [R]/[Q] 登记项

- `E-V44-2` — OOS 报告（真栈 WFA：票池 / 折数 / `oos_status=locked` / `oos_valid=true` / 锁
  digest 见 `reports/v2/E-V44-2/oos.md` §2；判据入口
  `go test ./cmd/analysis -run "TestADV_BandCanNeverBeSkippedSilently|TestADV_LockOmission_CannotBypass|TestADV_LockForgery_ClientLockRejected"`
  + `reports/v2/E-V44-2/mutation.log` 两刀）
