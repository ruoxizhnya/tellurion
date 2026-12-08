# V3.0 M4 收口 · E-V44-3 身份证据登记 · core 仓

- 会话/任务：`CORE-V2-EV44-3-IDENTITY-REGISTER`（V3.0 M4 收口轮补登记）
- 登记日：2026-12-08
- 范围：`I-V44.P6`（策略代码身份可核）在 core 仓的产出一腿。报告正文
  `reports/v2/E-V44-3/real-stack.md`（结论 + 基线 `reports/v2/E-V44-3/baseline.md`）；
  破坏验证留痕 `reports/v2/E-V44-3/mutation.log`。

## [R]/[Q] 登记项

- `E-V44-3` — **策略代码身份可核**（`pkg/backtest/strategy_source_identity.go`）：内置策略的
  `quant.run_provenance.version_hash` 不再恒空，来源按可核强度取 `git:<commit>` 或
  `exe-sha256:<sha256>`，**退化标签（空 / `devel` / `unknown` / `<commit>-dirty`）不进身份**，
  两者皆无 ⇒ `ErrStrategyCodeIdentityUnavailable` 让 run 失败而不是写空值。证据两腿：
  ① `real-stack.md` §3 六条用例 PASS（含 `TestStrategyCodeIdentity_EncodesDeclaredSource`
  与 `TestRunProvenance_FailsWhenStrategyCodeIdentityUnavailable`），§4 库层探针在真实 PG
  `quant.run_provenance` 捕获 6 行非空 `version_hash` 且与 `contracts.StrategyVersionInput.Hash()`
  独立复算**逐字相等**；② `mutation.log` 一刀（去掉 `ValidateEngineVersionStamp` 守卫 ⇒
  三个子用例红 ⇒ 逐字节还原复绿）。**本登记只证「身份来源可核、可复算、不可用即失败」**：
  `real-stack.md` §6 明确其 **HTTP 真栈探针为 `environment_failed`**，线上栈产出的
  `version_hash` 非空**未取得**，真栈 749 行历史空值**不回填**；`risk_rules_hash` 仍为空，
  不在本单范围。
