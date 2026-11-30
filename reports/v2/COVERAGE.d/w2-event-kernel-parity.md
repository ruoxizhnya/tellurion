# V2.0 W2 事件内核与撮合/T+1 parity 腿 · core 仓登记

- 会话/任务：`V2-W2-EVENT-KERNEL-PARITY`
- 登记日：2026-12-01
- 范围：§2.2 W2 串行组 ④`I-V22.P1/P2/P3`、⑤`I-V12.P1~P5`、⑥`I-V12.P6` 中
  「事件内核 / 撮合 / T+1 parity」相关条目。

## [R]/[Q] 登记项

none

理由：本批全部为 `[T]` 单测证据（规则集、T+1 不变量、费用口径、事件序确定性、
制度对拍、账本守恒、权威字段唯一性）；统计/报告类 `[R]` 项（E-V12-4 差异归因、
E-V22-3 冲击校准、E-V22-5 差异归因表）依赖 W3 的账本（`I-V17.P1`），本批不含，
留待 W3 登记。

## [T] 存量证据目录

- `E-V22-1` — 交易规则集唯一实现 + tick 取整显式化（`pkg/tradingrule` +
  `pkg/backtest` 委托；入口 `TestRuleSet`，破坏验证留痕）
- `E-V22-2` — T+1 交收不变量（`pkg/settlement` 入口 `TestT1` + `pkg/backtest/tracker`
  事件序 `TestT1`，复用不重建，破坏验证留痕）
- `E-V22-4` — 费用口径对账 + 版本化（`pkg/execution` 入口 `TestFees` +
  `FeeCaliberID` 口径版本，破坏验证留痕）
- `E-V12-1` — 逻辑时钟严格单调 + 事件序确定性 + 两次 run 逐位一致
  （`pkg/event` 入口 `TestDeterministicOrder`，破坏验证留痕；§3 归类为 X，但判据
  入口在 `pkg/event` 单包，按 `[T]` 登记）
- `E-V12-2` — 制度对拍（涨跌停 / 整手 / 参与率 / 停牌 / 费用）
  （`e2e/v2` 入口 `TestK2RulesParity` + `pkg/event` 包内 `TestFillUsesRuleSet`，
  破坏验证留痕）
- `E-V12-3` — 账本守恒（现金+持仓市值=权益、平仓无残值、估值线性）
  （`pkg/backtest/tracker` 入口 `TestLedgerConservation`，破坏验证留痕）
- `E-V12-5` — 出数权威归属 + 口径戳（同一时间单一权威、非权威须显式双跑、
  `metric_caliber_id` 随指标打标）（`pkg/backtest` 入口 `TestMetricAuthority`，
  破坏验证留痕；契约仓 `TestEventVocabulary` 在 W0 已落地）
- `E-V20-1` — 特征层归一化唯一实现 + 变换不变性（`pkg/feature` 入口
  `TestNormalization`、`pkg/backtest` 入口 `TestTransformInvariance`；
  断言语义：总体标准差 / NaN 跳过 / std==0 不产出 / 正仿射不变，
  外加「取对数必须变」的分辨力反证；破坏验证留痕）
- `E-V20-2` — 引擎内 z-score 迁移前后**同值** + 引擎内归一化静态守卫
  （`pkg/backtest` 入口 `TestRawLedger`，对拍基准是迁移前实现的逐字副本；
  迁移清单与同值表见同目录 `migration.md`；守卫
  `internal/repoguard` 入口 `TestNoNormalizationInEngine` 已写成并通过（含检测器
  自检腿），按门禁归口约定 `internal/repoguard/**` 只由门禁维护者改，
  故该文件交由门禁维护者入库，本批不提交；破坏验证留痕已含其红/绿两态）
- `E-V20-3` — 归一化口径 provenance（方法/版本/拟合窗，缺版本即失败）
  （`pkg/backtest` 入口 `TestNormalizationProvenance`，破坏验证留痕）
