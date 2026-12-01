# V2.0 W2 事件内核与撮合/T+1 parity 腿 · core 仓登记

- 会话/任务：`V2-W2-EVENT-KERNEL-PARITY`
- 登记日：2026-12-01
- 范围：§2.2 W2 串行组 ④`I-V22.P1/P2/P3`、⑤`I-V12.P1~P5`、⑥`I-V12.P6`、
  ⑯`I-V03.P4/P5`、㉑`I-V44.P3/P4` 中「事件内核 / 撮合 / T+1 parity / 出数权威
  与风控防火墙门」相关条目。

## [R]/[Q] 登记项

- `E-V20-2` — 引擎内 z-score 迁移前后**同值** + 引擎内归一化静态守卫
- `E-V44-1` — 事件引擎门与风控防火墙门（core 仓两个腿）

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
- `E-V20-3` — 归一化口径 provenance（方法/版本/拟合窗，缺版本即失败）
  （`pkg/backtest` 入口 `TestNormalizationProvenance`，破坏验证留痕）
- `E-V03-2` — 同构测试台：同一策略在 Go 内核与进程外内核上意图序列逐项一致
  （`e2e/v2` 入口 `TestStrategyParity`，破坏验证留痕；§3 归类为 X，判据在
  `e2e/v2` 单包，按 `[T]` 登记）
- `E-V03-3` — 变异对拍：单侧变异必判分叉、双侧同变异不得判分叉
  （`e2e/v2` 入口 `TestMutationParity`，破坏验证留痕；同上按 `[T]` 登记）
- `E-V34-1` — ADT 口径：20 日中位（股）/ as-of 过滤 / 停牌剔除（不补 0）/
  新股不足即不可用，失败即零值+错误（无「0 = 无流动性」路径）
  （`pkg/backtest` 入口 `TestADT`，破坏验证留痕）
- `E-V33-1` — 裁剪器唯一入口：合法参数包得到正权重/正股数，裁剪无解即拒绝
  （不返回权重 0 的「成功」），拒绝可归因到闸门
  （`pkg/risk` 入口 `TestClipperExists`，破坏验证留痕）
- `E-V33-2` — 裁剪器五条性质：暴露不增 / 现金不变负 / 换手不超 / 边界不突破 / 幂等
  （`pkg/risk` 入口 `TestClipperProperties`，破坏验证留痕）
- `E-V34-2` — 参与率与成交量上限：`floor(ADT×cap)` 切分、限内不裁、未知 ADT 拒绝
  （`pkg/risk` 入口 `TestParticipationCap`，破坏验证留痕；静态唯一入口腿归
  `internal/repoguard` 的 I-V33.P3，本批不重复实现）
- `E-V33-3` — 裁剪版本审计：结果自带 `bounds_version` + 内容摘要（sha256），
  数值被原地改而版本没换时 hash 必变；缺版本拒绝；provenance 侧
  `pkg/backtest.ClipProvenance` 校验身份形状，并自 2026-12-01 起记录快照里
  `parameter_bounds` 规则的 `rules_version_hash`（缺版本即拒，`Fingerprint` 纳入该版本号，
  `VerifyAgainst` 用边界重派生摘要比对 ⇒ 数值被改哪怕版本没换也拒）
  （`pkg/risk` 入口 `TestClipAudit` + `pkg/backtest` 入口 `TestClipProvenance`，
  破坏验证留痕；写入腿 `TestResolveLatest_ParameterBoundsCarriesVersionHash` 归 risk 仓
  `0464284`，core 消费腿归 `7aa9d06`）
- `E-V35-1` — 冷静期状态机（逻辑 tick、半开窗口、标的/策略/全局范围）与冻结范围
  （只挡新开仓/加仓，保护性减仓放行；重复冻结保留首个原因）
  （`pkg/risk` 入口 `TestCooldown` / `TestFreezeScope`，破坏验证留痕）
- `E-V35-2` — 日度换手预算：按日记账、超预算拒绝且不记账、与裁剪器同一入口
  可见降级、不足 1 股拒绝（`pkg/risk` 入口 `TestTurnoverBudget`，破坏验证留痕）
- `E-V36-1` — 熔断接管动作分级：open/add 拒绝、reduce/flatten 放行、未知类别报错、
  回撤收敛不自动解除、解除必须带理由（`pkg/risk` 入口 `TestBreakerTakeover`，
  破坏验证留痕；~~§3 矩阵的 contracts/risk 仓阈值腿依赖 I-V33.P2 `parameter_bounds`，
  依赖未成立，另行挂起~~ → **2026-12-01 已解除**：`parameter_bounds` 两侧已通，
  contracts 腿按设计 §3 原命令实测 `go test ./risk -run TestCircuitParams` →
  `ok github.com/ruoxizhnya/tellurion-contracts/risk 0.055s`，复开实测详见
  `reports/v2/E-V36-1/mutation.log` 的「复开实测」节）
- `E-V36-3` — 熔断恢复演练：触发→接管→确认→恢复→可重复接管
  （`e2e/v2` 入口 `TestCircuitBreakerRecovery`，破坏验证留痕；§3 归类 X，
  动作级 `pkg/trading` 腿不在本批边界内）

## 归类订正与说明

本节不含登记条目，只记口径与依赖，避免把说明行里的编号当成登记。

- 上面 `[R]/[Q]` 里的 E-V20-2 原先写在 `[T]`：它有真实报告产物
  （`reports/v2/E-V20-2/migration.md`，含迁移清单与同值表、逐位 hex、「原版 map
  随机序 200 次内漂移」实测）与四要素 `mutation.log`，按门禁维护者订正后的 R-C
  口径应走 `[R]/[Q]`（与 `E-V09-4` 同一个病）。`[T]` 只用于「产物就是
  `go test -run` 自身」的条目。
- 上面 `[R]/[Q]` 里的 E-V44-1 只登记 **core 仓的两个腿**（事件引擎门 + 风控防火墙门）；
  它的另外两个腿（文件湖 / 宽表）落点在 tellurion-data，由 W1 的 data 侧登记，
  两边不重复认领。
- 尚未在本批登记的统计/报告类 `[R]` 项（V-12 差异归因、V-22 冲击校准与差异
  归因表）依赖 W3 的成交/持仓账本，本批不含，留待 W3 登记。
