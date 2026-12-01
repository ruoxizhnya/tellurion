# ADR-046 补篇 · 闸门链单点化与顺序版本化（V-42.P4）

- **状态**：Accepted（2026-12-01 裁决并落地）
- **范围**：core `pkg/risk`（闸门链、防火墙、换手预算、裁剪器）、`pkg/backtest`（provenance）、`cmd/analysis`（手工单入口）
- **关联**：V-33（硬边界）、V-34（流动性）、V-35（冷静期/换手）、V-36（熔断）、V-42.P4（后处理顺序）、ADR-044 D3（无墙钟）、ADR-046 D3/D4/D5/D6、ADR-048 D1
- **设计坐标**：`tellurion-docs/docs/design/v2-0-implementation-design.md:857`（I-V42.P4）、`v2-0-high-level-design.md:1002`（V-42.P4）、`v2-0-vision-register.md:649`（V-42 要什么）

## 1. 裁决

闸门不是一条编号链，而是**两类**，各自固定顺序：

| 类别 | 语义 | 顺序（固定） |
|---|---|---|
| 否决类 `veto` | 命中即拒，**不产出权重** | 输入新鲜度 → 熔断 → 冷静期 |
| 裁剪类 `clip` | 只能收紧、单调只减 | 换手预算 → 硬边界 → 流动性 |

理由：否决与裁剪是两种语义。混在一条链里，调用方与报告分不清「没通过」（根本没有可执行权重）与「被削了」（有可执行权重，但比请求小）。否决必须前置：状态机不该在注定被拒的请求上空转，裁剪也不该给一个终将被熔断拒掉的单算出可执行量。

## 2. 三份文本互相矛盾（原文）

| 出处 | 原文 |
|---|---|
| `v2-0-vision-register.md:649` | 「……随后经**冷静期、换手预算与硬边界裁剪**；设定延迟预算；……」（三样并列，未给全集顺序） |
| `v2-0-high-level-design.md:1002` | 「冷静期/换手（V-35）→ 硬边界（V-33）→ 流动性（V-34）→ 熔断（V-36）；顺序版本化，路由不得绕过任一环」 |
| `v2-0-implementation-design.md:857` | 现状列写「`pkg/risk/manager.go` 单点」；落点写「固定顺序：**陈旧的预测**→V-35 冷静期→V-33 边界→V-34 流动性→V-36 熔断」 |
| `v2-0-design-defect-register.md:79` | 明写「`manager.go` 单点」是**目标态、非现状断言**，会误导读者以为链已在 |

三处不一致：① 高层把「冷静期/换手」并成一项，实现设计把换手并进 V-35；② 熔断在高层排最后、在实现设计也排最后，但 vision 的三样并列里根本没有熔断；③ 「陈旧的预测」只在实现设计里出现。

**裁决按 vision 优先**：vision 明写「冷静期、换手预算与硬边界」三样并列，故**换手独立成道**，不并入 V-35；实现设计里的「陈旧的预测」是**否决类的输入新鲜度**，不是裁剪，归入否决类首位；熔断归入否决类（终局接管态），排在新鲜度之后、冷静期之前 —— 先判「输入可用不可用」，再判「账户还能不能开仓」，最后判「这只票是不是刚出过事」。

## 3. 顺序版本化

- 唯一顺序源：`pkg/risk.GateOrderSteps()`（返回副本，调用方不得改顺序）；别处不许再排一遍。
- `GateOrderVersion = "gate-order-v1"`。
- 渲染规则（写死）：每行 `<class>/<gate>@<position>`，`\n` 连接，无空格、无尾随换行（`RenderGateOrder()`）。
- 内容摘要：`GateOrderHash() = sha256(version + "\n" + render)`，hex。
- 两者进 provenance：`pkg/backtest.ClipProvenance.GateOrderVersion/GateOrderHash`，构造器从 `risk` 派生（唯一入口），`Fingerprint()` 含 `|gate:<version>@<hash>`。

**旧版本处置：拒绝、不兼容。** `risk.RequireGateOrder(version, hash)` 与 `ClipProvenance.RequireComparable()` 在版本或摘要不一致时返回 `risk.ErrGateOrderIncomparable`（文案含「不可比」），禁止按新顺序重算出数。两份顺序不同的数字不可直接比较，静默重跑会把不可比洗成可比。

**落库现状（2026-12-01 `CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE` 收口后订正）**：

- 门序身份已落 core 的**结果面** `run.backtest_results`（Migration 077）：`gate_order_version` + `gate_order_hash` 两列，写入期强制表态（空即拒），存量行两列为空。
- **不落 `quant.run_provenance`**：`persistence.RunProvenanceRecord` 是 14 列冻结形状，本单不动它。结果面是 core 单一写者、有 `locked_params_verification` 的同类先例（写入门径表态 + 存量行回落 `unrecorded`），所以门序照这条路走。
- **身份原语为什么在 `pkg/persistence`**（不是 `pkg/backtest`）：重算守卫在结果面写入期（`pkg/storage.SaveBacktestResult`），而 `pkg/storage` 不能 import `pkg/backtest` —— 后者的测试是内部测试包（`package backtest`）且 import `pkg/storage`，反向导入即测试期成环。于是可比性规则只留一份实现 `persistence.GateOrderIdentity.RequireComparable()`，`ClipProvenance.RequireComparable()` 委托给它。这不是「纯度洁癖」：规则复制两份就等于两份真相，而这份规则恰好卡在一个反向导入会成环的位置上。
- **重算入口 = 同 `run_id` 覆盖写**（worker 重试 / 重跑）：`SaveBacktestResult` 在 INSERT 前读旧行的门序身份并调 `RequireComparable()`；旧版本、摘要不符、或存量行未登记 ⇒ 拒绝覆盖，错误为 `risk.ErrGateOrderIncomparable` 的包装，文案含「门序版本不可比」，旧行逐字不变。**有意的取舍**：同一条 run 换口径重跑必须开新 `run_id`；覆盖同一条会把新旧两份数字挤在一个 id 上，「哪一版顺序算的」永久丢失。需要「同 id 换口径」的场景被这条拒绝时，那不是 bug。
- 读面：`run.backtest_results` 读回两列并派生 `gate_order_status`（`registered` / `unrecorded`）；存量行必须是 `unrecorded`，**不得**回落成当前实现版本。HTTP 响应 `risk_chain.gate_order_version/hash` 与启动/裁决日志仍然保留，但它们不是 run 级持久化证据，结果面才是。
- 台账：`docs/TASKS.md` 的 `CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE`（✅ 2026-12-01，含四条破坏验证与真库口径）。
- 守卫：`pkg/backtest/TestClipProvenanceRequireComparableIsWiredToRecomputeEntry`（原 `…HasNoProductionWriter` 翻转）—— 生产代码必须出现 `RequireComparable` 的真实调用点，且 `pkg/storage/backtest_results.go` 必须在其中；扫描自证保留，防止「零文件扫描」的假绿。

## 4. 单点归属

| 入口 | 改造 |
|---|---|
| `OrderChain.Evaluate` | 整链唯一执行入口：逐道走 `GateOrderSteps()`，返回 `Allowed/Gate/Reason/Clip` + `GateOrderVersion/Hash` + 逐门 `Gates` |
| `OrderChain.EvaluateClip` | 只走裁剪类（同一顺序源），供换手单点与已过否决类的调用方 |
| `Firewall.Admit` | 委派 `OrderChain.Evaluate`（`SourceStrategyRun`）；`FirewallConfig` 增 `Freshness`/`TurnoverDailyFraction`，缺任一项装配失败 |
| `ClipToBudget` | 委派 `OrderChain.EvaluateClip`；不再自己拼「先 Clip 再降级」 |
| `Clip` | 降级为「边界 + 流动性」两步组合，与链共用同一份 `clipState` 数学；注释写明它不是顺序源 |
| `RiskManager.AdmitIntent` | **降级为非订单路径闸门**：只判账户冻结（不属于六道闸门，按定义在一切之前）与熔断（单道，无排序可言）。它拿不到权重/ADT/价格/输入时戳，跑不了整链；把链接在这里只会得到一个「缺输入就拒」的假入口。调用者：`CalculatePosition`（manager.go:117）与 `pkg/risk` 熔断用例 |
| `RiskManager.CalculatePosition` | `domain.RiskManager` 冻结签名，保持不动；注释写明它**不是**订单路径上的闸门链（只回答仓位多大，没有 ADT/预算/时戳） |

## 5. 适用闸门集与第三态（按订单来源显式声明）

「走到」不等于「每道门对每一类订单都适用」。链按订单来源声明适用集（`risk.GatePreset`），声明写在调用点：

- `SourceStrategyRun`：六道门全适用（`StrategyRunPreset()`）。
- `SourceManualOrder`（HTTP `/api/execution/orders`）：**硬边界（V-33）适用**（2026-12-01 接线）；**熔断（V-36）适用但只裁决接管态**（2026-12-01 接线，读面在时用 `ManualOrderPresetWithBreakerTakeover()`，不在时退回 `ManualOrderPreset()`）；其余四道落第三态 `not_evaluated` 并逐条写原因。

三条语义：

1. 未评估是**第三种状态**（`GateStatusNotEvaluated`），不是 `pass`；响应/日志逐门给出状态与原因（`GateAssessment`）。
2. 未评估的闸门**不得**因为缺输入就把整单 fail-closed 拒掉 —— 那是用一个假入口换一个假拒绝。
3. 「声明适用却没配置」是**装配错误**（`Evaluate` 返回 error），不是跳过；因此把某道门改成适用而不接触发源，会让调用点直接 503。

**总体结论必须与逐门明细并列**（`OrderChainDecision.Verdict()` / `Summary()`，HTTP 响应字段 `risk_chain.verdict` / `risk_chain.summary`）：

| verdict | 含义 |
|---|---|
| `adjudicated` | 至少一道门真的评估过且全部通过 |
| `rejected` | 被某道门拒绝 |
| `not_adjudicated` | 适用集里**没有任何一道门真的判过**：本次订单未经任何风控闸门裁决 |

理由：一个 201 加六个 `not_evaluated`，读起来仍然像「过了」。空必须被显式说成空，不能让调用方从六个字段自己推。

**当前事实（2026-12-01 接线后）**：`POST /api/execution/orders` 是唯一的生产订单入口，`verdict` 为 `adjudicated`、`evaluated=1`（硬边界）、`not_evaluated=4`；熔断门已适用但**只核查了接管态**（阈值触发无权益观测生产者 ⇒ 不可判），故仍记 `not_evaluated` 并在 reason 里两半都写明 —— 查过一半不得冒充判过。判定依据与逐门缺口见 §10 / §12。P0 前置单 `CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` 收窄为「剩余四道的触发源/取数口」，重开条件以实盘/仿真通道开启前的硬门禁为首。

## 6. `CheckOrder` 不是这条链的一环（能拦什么、拦不住什么）

`ExecutionHandler.createOrder` 在链之前调用 `risk.RiskEngine.CheckOrder`。它**是订单级硬规则**，与闸门链并列而不同层（ADR-046 §5.4），不得被当作「已经过了一道闸门」。

| `CheckOrder` 拦得住 | `CheckOrder` 拦不住 |
|---|---|
| 非整手/零/负数量（`rule=quantity`） | 输入新鲜度：过期的预测/行情照样能下单 |
| 停牌/不可交易标的（`rule=halted`） | 熔断接管态：账户已接管仍能手工开仓 |
| 单票权重上限（按持仓市值口径） | 冷静期：「这只票刚出过事」没有短期约束 |
| 价格非正/缺失等入参硬错 | 换手预算：当天已成交多少不影响下一笔 |
| — | 流动性：单笔占当日成交量比例不设限（无 ADT） |
| — | 组合级杠杆与「参数包是否该存在」 |

因此：`verdict=not_adjudicated` 的订单即使通过了 `CheckOrder`，也**没有**经过新鲜度/熔断/冷静期/换手/边界/流动性任何一道裁决。响应里的 `risk_chain` 与 `CheckOrder` 的 `rule` 是两套字段，不得互相代替。

## 7. 行为会变的调用点（逐条给判据）

1. **`Firewall.Admit`**（`e2e/v2/firewall_test.go`）：失败顺序变为 新鲜度 → 熔断 → 冷静期 → 换手 → 边界 → 流动性。判据：同一请求同时触发熔断与越界时 `Gate == breaker`；`TestPostprocessOrder` 逐条覆盖。
2. **`ClipToBudget`**（`pkg/risk/turnover_budget_test.go`）：换手现在先于边界/流动性。判据：预算不足且权重越界时，`Clip.Reasons[0]` 以 `turnover_budget→` 开头。
3. **`ClipProvenance`**（`pkg/backtest/clip_provenance_test.go`）：类型层多出两项身份，`Fingerprint` 变长。判据：构造器派生正确 + 旧版本/旧 hash 触发 `ErrGateOrderIncomparable`。**注意：本类型尚无生产写入点**（见 §3「落库现状」），行为变化只体现在类型与其自身用例上。
4. **`handlers_execution`**：`CheckOrder` 仍在链之前（订单级硬规则先拒），链结论随 201 响应以 `risk_chain` 返回。判据：`TestExecution_OrderChainReachedFromHTTP`（逐门第三态）、`TestExecution_CheckOrderStillPrecedesChain`（被 `CheckOrder` 拒的单不跑链、broker 0 次）。
5. **`handlers_risk` / `pkg/backtest` 的 `CalculatePosition`**：行为不变（冻结 → 熔断）。判据：`breaker_takeover_test.go`、`cooldown_test.go` 保持绿。

行为变了就是变了：没有为了保旧行为把顺序改回去。

## 8. 判据（改坏必须真的红）

| 判据 | 用例 | 破坏方式与实测 |
|---|---|---|
| 顺序 golden（version + 渲染 + hash） | `pkg/risk/TestGateOrderGolden` | 调换前两道门 ⇒ 渲染与 hash 双红（`expected ab3784… actual 2990621…`），逐字节还原后绿 |
| 只改版本不改 hash | 同上 + `TestRequireGateOrderRejectsMismatch` | `gate-order-v1 → v2` ⇒ golden 红；`RequireGateOrder` 报「不可比」 |
| 调换任意两道 | `TestGateOrderSwapIsDetected` | 七组两两交换的摘要都与 golden 不等 |
| 执行顺序来自单源 | `TestEvaluateFollowsSingleSourceOrder` | 逐门比对 `Evaluate` 的 `Gates` 与 `GateOrderSteps()` |
| 否决先于裁剪 / 否决不产出权重 | `TestPostprocessOrder` | 熔断+越界 ⇒ `Gate=breaker` 且 `Clip` 零值 |
| 换手先于边界 | `TestPostprocessOrder` | 超预算超权重 ⇒ 首条理由 `turnover_budget→` |
| 适用集删除即红 | `TestGatePresetGolden` | 逐门钉死适用集与不适用原因；删门/改数组即红 |
| 未评估不得冒充通过 | `TestOrderChainManualPreset`、`TestExecution_OrderChainReachedFromHTTP` | 任一门渲染成 `pass` 即红 |
| 总体结论不得缺失、空不得渲染成正常 | `TestOrderChainVerdict`、`TestExecution_OrderChainReachedFromHTTP` | 把「全空」改成 `adjudicated` ⇒ 两处同红（`expected not_adjudicated, actual adjudicated`）；响应里去掉 `verdict` ⇒ 解出空串即红 |
| 旧版本重算拒绝 | `TestClipProvenance/闸门顺序版本与当前不一致` | `ErrGateOrderIncomparable` |
| 「已进 provenance」不得冒充接线 | `pkg/backtest/TestClipProvenanceHasNoProductionWriter` | 把 `NewClipProvenance`/`RequireComparable` 接进生产代码 ⇒ 红，并逼同批落库 + 改台账 |
| 未评估不得被算成已评估 | `cmd/analysis/TestCountGateAssessments` | 空 status/词表外状态 ⇒ 报错且两计数都为 0（`evaluated=6` 与 `verdict=not_adjudicated` 并存的自相矛盾响应不可能出现） |
| 换手未开账 ≠ 无约束 | `pkg/risk/TestTurnoverBudgetMustBeOpened` | 不预开账直接 `Firewall.Admit` ⇒ 必须以 `GateTurnover` 拒绝；把「未开账 ⇒ 拒绝」改成跳过 ⇒ 红 |
| 换手日账面重启不归零 | `pkg/storage/TestTurnoverLedgerRestartRestoresUsed` | 关池重连后已用额度必须仍是已用值；把 `LoadDay` 的已用折成 0 ⇒ 红（归零等于额度凭空恢复） |
| 跨日按交易日重置 | `pkg/storage/TestTurnoverLedgerCrossDayResetsByTradingCalendar` | 新交易日是一行新账（`used=0`），旧账保留；把读面改成跨日累计 ⇒ 红；日历不含当日仍能开账 ⇒ 红 |
| 读不到账不得当 0 | `pkg/storage/TestTurnoverLedgerUnopenedDayIsRefused` | 未开账必须 `ErrDayNotOpened`；把 `ErrNoRows` 回落成零值 + `nil` ⇒ 红 |
| **「几道门在判、判到什么程度」的自醒判据** | `e2e/v2/TestManualOrderChain_RealStack`（真实栈：201 + `verdict=adjudicated` + `evaluated=1` + `not_evaluated=4` + 熔断行成对写明「接管态/阈值触发」）；`TestManualOrderChainAdjudicated_AssertionIsLive`（无栈也能验判据本身） | 熔断门退回「不适用」、clear 记 pass、reason 只写一半、明细缺 breaker 行 ⇒ 各自红；栈上哪天又接上一道真判的门 ⇒ `evaluated` 变、红并点名要改 P0 单与 golden |

无栈时的姿态照 `e2e/tests`：打印「未验证」并 skip；`E2E_REQUIRE_STACK=1` 时改为失败（包括「201 但没有 `risk_chain`」＝部署镜像早于接线）。这条用例存在的意义不是证明现在对，而是等「又接上一道门 / 熔断从只查一半变成真判」时逼人同步台账。

破坏验证在隔离副本上做，逐字节还原（文件 SHA256 前后一致）。

## 9. 明确不做

- 不给 `Firewall` 的门配默认值（「缺一道门 ≠ 这道门放行」）。
- 不把 `CheckOrder` 与闸门链合并：前者裁订单（数量/停牌/单票权重），后者裁参数包意图的整链（ADR-046 §5.4）；见 §6 的「拦得住/拦不住」对照。
- 不为凑「HTTP 端到端」给手工单造 ADT/时戳/熔断触发源；缺的触发源按 P0 前置单登记。
- 不把 `not_adjudicated` 包装成「通过但未评估」：总体结论只有三种取值，空集永远显式写成空。

## 10. 手工单接入硬边界（2026-12-01 裁决与判定）

**逐门判定（先查后写）**：

| 门 | 今天能否判 | 缺什么 | 代价 |
|---|---|---|---|
| 硬边界 V-33 | **能**（本次接入） | 权重上限与版本来自 `CheckOrder` 同一份 `Policy`；目标权重由 `quantity × 参考价 / 权益` 折出 | 小：一次接线 |
| 流动性 V-34 | 不能 | 无 ADT 取数口；`ComputeADT` 在 `pkg/backtest`，core 不直查 ohlcv | 大：新建取数端口 |
| 新鲜度 | 取数口与判据已落（`E-V42-7`），门仍不能判 | 参考价端口已补 as-of（`risk.ReferenceQuote`）+ **两条上界**的新鲜度判据（`SessionFreshnessConfig`：交易龄 `MaxTradingAge` 拦「盘中的旧价」，墙钟龄 `MaxWallAge` 拦「跨休市的节前价」），但**生产源仍无可判时戳**：持仓行无时间字段、`GetLatestPrice` 只给 float、分析栈没有 `GetLatestQuote`、`VisibleAt` 依赖取数路径声明 | 中→小：端口与判据已就位，只差行情面提供带时戳的快照；接进闸门链见 `CORE-V2-W5-V42-FRESHNESS-WIRING` |
| 熔断 | **部分能**（2026-12-01 接上接管态，只裁决接管态） | 接管态读面（`quant.risk_breaker_state` + `ReadTakeover`）已在；仍缺**权益观测生产者**，故阈值触发不可判 ⇒ clear 记 `not_evaluated`，active/不可读才 reject | 小：一次接线（观测生产者另立） |
| 冷静期 | 不能 | 没有任何地方 `Trigger` | 中：定义触发事件并接线 |
| 换手 V-35 | 记账面已落，门仍不能判 | 缺**记账点与接线**：`pkg/turnover`（源 + 读面）+ Migration 079 已落，但生产链没有开账/成交后记账的调用点，换手门仍拿不到当日已用额度 | 小：一单接线（已单列，避免与 `pkg/risk` 并行改动撞车） |

**三条实现纪律：**

1. **按门拆校验**（`Bounds.ValidateWeightLeverage` / `ValidateParticipation`）：参与率只被流动性门消费，流动性门不适用时「未配置」不是缺配置。`NewOrderChain` 在装配期按门校验；`Clip`/`EvaluateClip` 这类双门调用方仍用整体 `Validate()`。
2. **杠杆 1 是结构性事实，不是默认值**：本通道提单接口 `SubmitOrder(symbol, direction, orderType, quantity, price)` 没有融资字段，订单结构上只能是现金单 ⇒ `risk.ManualOrderLeverage = 1`。守卫 `TestManualOrderRequestHasNoLeverageField`：谁给请求加 `leverage`/`margin` 字段而不同步接线，用例就红。
3. **权益与参考价的单一来源**：`risk.OrderTargetWeight` 从 `CheckOrder` 的同一个 `PortfolioReader`（`AccountFacts`）取，折出 `TargetWeight`/`ReferencePrice`/`Equity` 一次性交给链；取不到 ⇒ 503，绝不拿 `TargetWeight=0` 当「合法小单」放行。装配层（`main.go`）用 `risk.ManualOrderBounds(policy)` 从同一份限额派生边界，并打印 `bounds_version`/`bounds_hash`。

**判据**：`pkg/risk` 的 `TestBoundsValidationSplitByGate`、`TestManualOrderBoundsFromPolicy`、`TestOrderTargetWeightFailClosed`、`TestManualOrderLeverageIsStructuralFact`；`cmd/analysis` 的 `TestManualOrderRequestHasNoLeverageField`；`e2e/v2` 的 `TestManualOrderChainAdjudicated_AssertionIsLive`（门数一变即红）。**预期红已同步**：真栈用例由 `not_adjudicated` 改为 `adjudicated` + `evaluated==1`。

## 11. 换手预算的日度记账面（2026-12-01 落地，E-V35-4）

**缺陷现场**：`risk.TurnoverBudget` 在生产链路里从未 `Reset` 也从未 `Consume`，所以换手门对真实下单一律「未初始化」而拒。缺的不是接线，是**账**：没有任何地方回答「这个账户、这个交易日已经成交了多少」。本单只交付**源 + 存储 + 读面 + 判据**，不往订单链接线（`pkg/risk/order_chain.go` 不动，四路并行改动仍在 `pkg/risk`）。

**四个必答项（裁决与理由）**：

1. **交易日历从哪来：已有，不新建。** core 的 `public.trading_calendar` 已随 SVC-CORE-DATA-RETIRE 退役（owner = 数据服务），core 侧既有取数口是 `marketdata.Provider.GetTradingDays(ctx,start,end)`（装配点 `cmd/analysis/setup.go` 的 `dataAdapter.GetTradingDays`）。`pkg/turnover` 只声明窄接口 `TradingCalendar`，由装配层注入现有取数口 —— 不建第二份日历，也不拿「工作日」冒充交易日。
   **日历不含当日 ⇒ 拒开账**（`ErrTradeDateNotOnCalendar`）。取数口只返回窗口内**存在**的交易日，因此「当日休市」与「日历还没同步到当日」在它上面长得一样；两种都必须拒 —— 后者若放行，会用一个本不该存在的交易日开出一份新额度。日历**取数失败**同样拒绝，不把故障当休市。
2. **记账粒度：成交（fill）级、账户作用域、只增。** 不是订单意图：订单会撤、会部分成交，而换手是**已成交名义额**。幂等键 `(账户, 交易日, fill_ref)`，回执/重试重复上报同一笔成交只计一次；成交明细表有触发器拒 UPDATE/DELETE，外键保证「没开账的日期记不进去」。
3. **重启恢复：从库读，不由内存重建。** 日账行 `(account_id, trade_date)` 冻结当日 `equity` 与 `daily_fraction`；已用额度 = `SUM(fills.notional)` **现算**，不维护可被覆盖的 used 列（累计列在并发/重试下会丢更新）。重启后读回同一 `used`、同一 `equity`、同一口径；**同日重开只在三者完全一致时幂等**，否则 `ErrDayAlreadyOpened` —— 允许改写等于允许「重启时拿一份新权益把当日额度变大」。
4. **读不到账：拒绝（fail-closed），且区分两种失败。** 未开账 ⇒ `ErrDayNotOpened`；查询失败 ⇒ 包装错误上抛。理由两条：① 与 `TurnoverBudget` 自身「未初始化 ⇒ 拒绝、无预算 ≠ 无约束」同一条纪律；② 与「读不到 ≠ 没有」一致 —— 未开账是**没记**，不是**用了 0**；放行等于「数据库抖一下就静默摘掉当天唯一的换手约束」。

**边界（如实写清，不粉饰）**：

- **记账源不替闸门裁决**：成交发生后才记账，拒绝入账只会让一笔真实换手在重启后消失（少记比多记更危险）。所以超限的成交**照记**，由读面如实给出（`Used > Limit`、`Remaining() == 0`、`Exhausted()`），由闸门在**下单前**拒绝下一笔。
- **在途委托不预留额度**：恢复口径是**已成交**；重启时未成交的委托不会占额度。要预留就得引入委托生命周期，另立单。
- **本单不接线**：`pkg/risk` 的换手门仍未被 `Reset`/`Consume`，手工单该门仍不适用；接线另立一单（已登记 `CORE-V2-W5-V42-TURNOVER-WIRING`）。

**落点**：`pkg/turnover/ledger.go`（源 + 类型 + 端口 + 读面 + 失败语义）、`pkg/storage/turnover_ledger.go`（Migration 079 + PG 实现）。判据：`go test ./pkg/storage -run TestTurnover -count=1`（真库，DSN 见 `pkg/testenv`）与 `go test ./pkg/turnover -count=1`；破坏验证见 `reports/v2/E-V35-4/mutation.log`。

**补记（同日，`CORE-V2-W5-V42-TURNOVER-RESTORE`）**：账有了读面，接线还缺两个入口（本条只补入口，`pkg/risk/order_chain.go` 不动）：

1. **读回来的已用往哪儿放**：`risk.TurnoverBudget.Restore`（回填）/ `Reconcile`（核对）。入参 `risk.LedgerDay` 与 `turnover.DayState` 同口径，但 `pkg/risk` **不 import** `pkg/turnover`（装配层搬字段），两侧错误哨兵因此不被打通。同日回填只在权益与日比例**逐位一致**时幂等，否则 `ErrTurnoverBudgetMismatch`；更早的交易日同样拒（额度不得倒回已经用掉的那天）。内存与库内已用差超过 1e-6 即 `ErrTurnoverBudgetDrift`，且核对**只报告不改写**（改哪侧要人裁决）。
2. **当日账由谁开**：`turnover.Source.EnsureOpen`（惰性开账）—— 先过日历（与 `Open` 同一条路，取数失败与「日历不含当日」都拒且不落库），已开账只读回、**不重开**（重开等于把已用清零），`ErrDayNotOpened` 才落一次开账，读账的**其他**失败直接拒（不得当成「没开账」去开一份新额度）。

判据见 `reports/v2/E-V35-4/restore-and-lazy-open.md`，五条破坏验证见 `reports/v2/E-V35-4/mutation-restore.log`。

## 12. 手工单接入熔断接管态（2026-12-01 裁决与判定）

**问题**：熔断门要判的是「该不该熔断」。它的两个条件是**接管态**（账户此刻是否已被接管，持久化真相 `quant.risk_breaker_state`）与**阈值触发**（回撤/日亏是否越限，需要权益观测生产者）。后者生产里没有 —— 所以这道门最多只能判一半。

**裁决（2026-12-01 上级）**：半个判断不能算通过。

| 事实 | 门的结论 | reason 写什么 |
|---|---|---|
| 接管态 `active` | `reject`（硬否决） | 接管中 + 触发原因，只允许减仓/平仓 |
| 接管态**读不到** | `reject` | 未知 ≠ 未接管（不折成 clear） |
| 接管态 `clear` | **`not_evaluated`** | 「接管态已核查为 clear；阈值触发因无权益观测生产者为不可判」 |

因此 `evaluated` **仍然只有硬边界那一项**，`not_evaluated` 也**仍是 5**（四道不适用 + 熔断「适用但只判完一半」）—— 计数看不出这次接线，能看出的是 breaker 那一行的 reason（必须同时写「接管态」与「阈值触发」）。这是诚实的代价，不为数字好看把它算成 pass，也不靠调计数假装前进。

**装配口径**：

- `OrderChainConfig.Breaker = BreakerConfig{TakeoverOnly: true}`；`CheckOpen` 在该模式下只裁决接管态，不再要求阈值登记（阈值触发归上游 `Observe`，本链不冒充判过）。
- 读面在装配期挂上并按启动时加载（`AttachTakeoverStore` + `LoadTakeover`）；**声明 `TakeoverOnly` 却没挂读面 ⇒ `Evaluate` 返回装配错误（503）**，不是「查过且 clear」。
- 适用集整套切换：读面在 ⇒ `ManualOrderPresetWithBreakerTakeover()`（熔断 + 边界）；读面不在（无 PG 的最小装配）⇒ `ManualOrderPreset()`（只有边界，熔断仍 `not_evaluated` 并点名 P0 单）。适用集由装配层显式声明（`OrderChainConfig.Presets`），不由运行期猜。
- **顺序没变**：不新增门、不调换位置，`gate-order-v1` 与 hash 保持不变（golden 未动）。变的是「这道门判到什么程度」，不是「链长什么样」。

**判据（改坏必须红）**：

| 判据 | 用例 | 破坏方式 |
|---|---|---|
| clear 不得记 pass | `pkg/risk/TestManualOrderBreakerTakeoverGate/接管态 clear` | 把 `not_evaluated` 改成 `pass` ⇒ 红 |
| 读失败不得折成 clear | 同上 `/接管态读不到` | 把 `unknown` 折成 clear ⇒ 红 |
| 没挂读面不得报查过 | 同上 `/声明只裁决接管态却没挂读面` | 去掉装配错误 ⇒ 红 |
| 适用集只多熔断一道 | `pkg/risk/TestManualOrderPresetWithBreakerTakeover` | 删门/改顺序/留重复原因 ⇒ 红 |
| 事实自醒 | `e2e/v2/TestManualOrderChainAdjudicated_AssertionIsLive`（无栈可验）+ `_RealStack` | 熔断门退回不适用、clear 记 pass、reason 只写一半、明细缺 breaker 行 ⇒ 各自红 |

### 12.1 后续把 regime 路由接成参数包来源时的硬约束（2026-12-01 裁决）

`I-V08.P4` 的路由结果**不进闸门链**（不新增第七道门、不动 `gate-order-v1`）。它若被用作参数包来源（例如给 `bounds` 提供 `MaxPositionWeight`），必须满足：

1. **响应与 provenance 里必须写清三件事**：用了哪套包（`pack_version`）、是不是兜底（`pack_source` = `routing:regime` / `fallback:on_unknown`）、兜底原因（`fallback_reason`）；
2. 只把 `MaxPositionWeight` 的数字换掉而不写这三项 = **把「不知道」藏进数字里**，判据必须红；
3. 兜底不是判定：`fallback:on_unknown` 与 `routing:regime` 必须在台账里可区分，运维据此知道「这一单走的是兜底」。

### 12.2 手工单接入输入新鲜度（2026-12-01 接线，E-V42-7）

**这道门要判什么**：这份参考价是**多少个交易小时之前**的（交易时钟），不是「墙钟差多少」。判据在 `pkg/risk/freshness_session.go`（`SessionFreshnessConfig`），两条上界同时满足才算新鲜：`MaxTradingAge` 拦「盘中拿了上午的价」，`MaxWallAge` 拦「跨休市拿了节前的价」。

**三种结局（互不伪装）**：

| 事实 | 门的结论 | reason 写什么 |
|---|---|---|
| 两条上界都满足 | `pass` | 空（真判过） |
| 交易龄或墙钟龄超限 | `reject` | 哪条腿超限 + 实际时长 vs 上界 |
| as-of 晚于决策时刻 | `reject` | 未来时戳 = 口径错位（前视泄漏），不是「更新鲜」 |
| 持仓价无时戳（`broker_position`） | **`not_evaluated`** | 「持仓无时戳（PositionInfo 没有时间字段）」+「不可判不等于新鲜」 |
| 取数口没给出带 as-of 的报价 | **`not_evaluated`** | 「取数口没有给出带 as-of 的报价」 |
| 日历读不到 / 不认识当天 / 与行情源矛盾 | **`not_evaluated`** | 「新鲜度不可判（交易日历）」+ 具体哨兵 |

**阈值来源与「不给默认值」**：配置键 `risk.freshness.max_trading_age` / `risk.freshness.max_wall_age`（`config/analysis-service.yaml` 只留注释与推荐值，不写代码默认值）。两个都读不到 ⇒ **不把该门声明成适用**，并在不适用原因里点名「阈值未配置」；只配一半 ⇒ **拒绝启动**（配一半比不配更危险：会让人以为这道门在判）。

**装配口径**：

- 适用 = 阈值 + 交易日历取数口 + 带 as-of 的参考价取数口三者齐备；缺任一段 ⇒ 不适用（原因改写为实际缺的那一段，禁止沿用「没有行情时戳取数口」——取数口已经接了，那句话现在是假话）。
- 请求里传的是**取数口原样返回的 `ReferenceQuote`**（价/时刻/来源同源），不是「`Price` + 另取时戳」——后者会拼出一个从未存在过的事实（`SameSourceRule`）。
- handler 在请求期取一次决策时刻（`time.Now()`，链内不读钟），取数失败只记日志、把零值交给门判「不可判」；链的执行入口是 `EvaluateContext(ctx, req)`（日历取数需要 ctx/超时）。
- **顺序与计数都没变**：不新增门、`gate-order-v1` 与 hash 不变；真实栈仍是 `evaluated=1`（硬边界）、`not_evaluated=5`（新鲜度未配阈值 + 熔断只查到一半 + 冷静期/换手/流动性不适用）。接线证据是 freshness 那一行的 reason。

**判据（改坏必须红）**：

| 判据 | 用例 | 破坏方式 |
|---|---|---|
| 缺 as-of 不得记 pass | `pkg/risk/TestManualOrderFreshnessGate/持仓价无时戳`、`/取数口没给出` | 把 not_evaluated 改成 pass ⇒ 红（含 HTTP 层 `cmd/analysis/TestExecution_FreshnessGateUndecidableIsNotPass`） |
| 陈旧不得记 pass | 同上 `/交易龄超限`、`/墙钟超限` | 忽略 `Check` 错误 ⇒ 红 |
| 未来时戳不得记 pass | 同上 `/未来时戳` | 把「未来」折成新鲜 ⇒ 红 |
| 日历读不到不得记「过期/新鲜」 | 同上 `/日历读不到` | 把日历错误当拒绝或通过 ⇒ 红 |
| 声明适用却没配阈值 | `TestManualOrderFreshnessApplicableWithoutThresholdsIsAssemblyError` | 去掉装配校验 ⇒ 红 |
| 两套语义不得并存 | `TestSessionFreshnessConfigIsExclusive` | 允许墙钟与交易时钟同时配置 ⇒ 红 |
| 事实自醒（真栈） | `e2e/v2/TestManualOrderChainAdjudicated_AssertionIsLive` + `_RealStack` | freshness 行退回「取数口没接」、记成 pass、明细缺行 ⇒ 各自红 |

### 12.3 手工单接入冷静期（2026-12-01 接线，V-35.P1）

**这道门要判什么**：某个冷却键（按标的）此刻是否仍在冷静期。状态**完全由持久化行 + 放行记录决定**（`quant.risk_cooldown_state` + `quant.risk_cooldown_events`），不依赖权益曲线 —— 所以「查清了没在冷却」是一次**真裁决**，与熔断门（只能判完一半）不同。

**三种结局（互不伪装）**：

| 事实 | 门的结论 | reason 写什么 |
|---|---|---|
| 冷却键存在、active 且未到解冻日 | `reject` | 解冻日 + 剩余天数 + 触发理由（凭什么冷的） |
| 状态读不到 / `unknown`（含 active 行缺解冻日） | `reject` | 「状态读不到/未知」+ **未知不是未冷却** |
| 明确 clear（无记录 / 已解除 / 窗口已到期） | **`pass`** | 读自哪个 scope + 结论（无记录 / 最近一次解除谁放的 / 已到期） |

**装配口径**：

- `OrderChainConfig.PersistentCooldown`（`*risk.PersistentCooldown`）是冷静期的**只读真相面**；与内存 `Cooldown` 互斥（同时配 = 装配错误：同一道门两个真相源）。
- 启动时 `Restore(ctx, today)`：把库里 active 的冷却按剩余交易日放回内存，并给已到期的行补 `expired` 留痕（到期不等于放行，两者 kind 不同）。读失败不阻止启动，但门在库可读之前一律拒绝。
- 请求期按**决策时刻**判「今天」（链内不读钟，ADR-044 D3）：没有决策时刻 ⇒ 拒绝（算不出是否已过解冻日，按未知处理）。
- **声明适用却没挂读面 ⇒ `Evaluate` 返回装配错误（503）**，照熔断 `TakeoverOnly` 那条：冷启动的内存状态机是空表，拿它判「没在冷却」等于每次重启把库里的冷却清空。策略 run 例外（它的冷却由同一 run 的 tick 推进，内存就是真相）。
- **顺序没变**：不新增门、不调换位置，`gate-order-v1` 与 hash 保持不变（golden 未动）。变的是「这道门真的开始判了」。

**计数变化（必须同批改断言）**：真实栈从 `evaluated=1 / not_evaluated=5` 变为 **`evaluated=2`（硬边界 + 冷静期）/ `not_evaluated=4`**（三道不适用 + 熔断「适用但只查到一半」）。接线证据是 cooldown 行的 reason：必须点名「读自持久化」——只写「没在冷却」等于把「不知道」洗成「没问题」。

**已知缺口（如实）**：触发侧落库（成交 → `PersistentCooldown.TriggerIfWarranted`）今天没有生产调用点，所以真实栈的库是空的、这道门会稳定 `pass`。这是「库里确实没有冷却记录」的真话，**不等于冷却机制在生效**；触发侧接线另立台账（见 `docs/TASKS.md` 的 `CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` ④ 与 `CORE-V2-W5-V35-COOLDOWN-PRODUCER`）。

**判据（改坏必须红）**：

| 判据 | 用例 | 破坏方式 |
|---|---|---|
| active 不得放行 | `pkg/risk/TestManualOrderCooldownGate/冷却键 active` | 把 reject 改成 pass ⇒ 红 |
| 读失败不得折成 clear | 同上 `/状态读不到`、`/active 记录缺解冻日` | 把 unknown 折成 clear/pass ⇒ 红 |
| clear 是真裁决 | 同上 `/明确 clear（无记录）`、`/已解除的键` | 把 pass 改成 not_evaluated 或 reject ⇒ 红 |
| 已到期不是仍在冷却 | 同上 `/已到期的 active 行` | 把到期读成 active ⇒ 红 |
| 内存空表不得冒充查过 | 同上 `/声明适用却只挂了内存状态机` | 去掉装配错误 ⇒ 红（含 `TestManualOrderChainAdjudicated_AssertionIsLive/冷静期门退回「不适用」`） |
| 事实自醒（真栈） | `e2e/v2/TestManualOrderChainAdjudicated_AssertionIsLive` + `_RealStack` | 冷静期行退回不适用、reason 仍是「没有冷却触发源」、说不出读的是哪份真相、计数退回 1/5 ⇒ 各自红 |

### 12.4 手工单接入换手（2026-12-01 接线，V-35.P3）

**这道门要判什么**：这一张手工单能不能落在**今日剩余换手额度**里。当日已用的真相是库里的
`SUM(turnover_budget_fills.notional)`（`quant.turnover_day` 冻结当日权益与日度比例），
不是进程内存的计数器 —— 内存从 0 起算等于每次重启把当日额度凭空恢复。

**四种结局（互不伪装）**：

| 事实 | 门的结论 | reason 写什么 |
|---|---|---|
| 当日账未开（开账失败） | `reject` | 账本原文（**未开账 ≠ 已用为 0**） |
| 账读不到 / 日历不含当日 | `reject` | 账本原文（**读不到 ≠ 没有额度限制**） |
| 内存已用与库内 `SUM(notional)` 不一致（drift）/ 权益·口径·交易日不一致 | `reject` | 两侧数值 + 「不是同一份事实」 |
| 明确开账且本单名义额 ≤ 剩余额度 | **`pass`** | 哪一天、开账权益、已用/上限/剩余、本单名义额 |
| 超限 | `reject` | 已用 / 上限 / 剩余 / 本单名义额 |

**判定用的是 strict，不是裁剪**：内存预算那条路对策略 run 是「把权重裁到剩余额度内」；
手工单是一张**具体的单**，裁小了就是一个用户没要求的数量，静默改单比拒绝更难审计。
所以账本分支不碰 `clipState`、不 `Consume`、不产出裁剪后的权重：只判「放行 / 拒绝」。

**装配口径**：

- `OrderChainConfig.TurnoverLedger`（`risk.TurnoverLedger`，由 `cmd/analysis/wiring` 适配
  `turnover.Source.EnsureOpen` 惰性开账）+ `TurnoverAccountID` + `TurnoverDailyFraction`；
  后两者缺一即装配错误（换手是账户级口径，日度比例是开账时要冻结的制度参数）。
- 账户与日度比例是**部署事实**（`risk.turnover.account_id` / `risk.turnover.daily_fraction`），
  **不写代码默认值**：未配置 ⇒ 门不声明适用，原因点名「未配置」；配了就必须两者齐全，
  且要有 PG（账本）与交易日历取数口，缺任一项 ⇒ 服务拒绝启动（声明适用却没读面/日历 =
  装配错误，不许降级成「不适用」）。
- 请求期按**决策时刻**定交易日（链内不读钟，ADR-044 D3）；同日必须用**开账时冻结的权益**
  去读账（换一份权益会被账本判成改写当日额度，`ErrDayAlreadyOpened`）；新交易日或本进程
  还没开过账才用请求权益。
- **声明适用却没挂账本读面 ⇒ `Evaluate` 返回装配错误（503）**：只有内存预算时，「今天已经
  成交了多少」是不知道的。策略 run 例外（同一 run 内自己记账）。
- **顺序没变**：不新增门、不调换位置，`gate-order-v1` 与 hash 保持不变（golden 未动）。

**计数变化**：默认部署配置**没有** `risk.turnover.*`，所以真实栈计数**不变**（仍是
`evaluated=2 / not_evaluated=4`），只有 turnover 行的 reason 从「没有日度换手记账面」
变成「换手账未配置」。真正配上账户与比例、并重建服务后，计数会变 `3/3` —— 那时
`e2e/v2` 的计数断言与 `docs/TASKS.md` 必须同批改，不许只改断言。

**已知缺口（如实）**：

1. **成交侧记账：研究侧已接、实盘侧仍空**（2026-12-01 更新）。`RecordFill` 在**回测/研究
   路径**已有生产调用点：`pkg/backtest/tracker` 的 `ExecuteTrade` / `ApplyTrade` 落账后经
   `FillObserver` 记进 `backtest:<runID>` 的当日账（`pkg/backtest/turnover_recorder.go` +
   `cmd/analysis/wiring.AttachTurnoverRecorder`，装配键 `risk.turnover.daily_fraction`，
   未配置不接线）。**但实盘手工单链没有成交回报流**，实盘账户的 `Used` 仍恒为 0：只要当日账
   能开出来，这道门在真实下单上仍会稳定 `pass`。这是「库里确实没有实盘成交记录」的真话，
   **不等于换手机制在实盘生效**；实盘记账仍归 `CORE-V2-W5-LIVE-FILL-FEED`（不得以研究侧
   已接线为由关闭）。研究成交写的是 run 作用域账户，**不会**让实盘闸门按回测算账。
2. **重启当天**：本进程没有冻结权益，只能用请求权益去开/读当日账；若与库里已冻结的权益
   不同，账本返回 `ErrDayAlreadyOpened`，门如实 `reject`（当天剩余时间都下不了单）。这是
   数据面「当日额度不得因重启变大」的直接后果，**闸门侧不私自调和**；处置（例如统一按
   开账权益重算、或人工放行）属部署/运维决策项，登记在 `docs/TASKS.md`。

**判据（改坏必须红）**：

| 判据 | 用例 | 破坏方式 |
|---|---|---|
| 未开账/读不到不得折成「没超限」 | `pkg/risk/TestManualOrderTurnoverGate/账读不到`、`/当日账未开`、`/日历不含当日` | 把账本错误折成 pass 或写成「超限」⇒ 红（另有 `TestTurnoverGateReasonDistinguishesFailures` 钉住三种理由必须不同） |
| clear 且未超限必须 pass | 同上 `/已开账且未超限` | 把 pass 改成 reject/not_evaluated ⇒ 红 |
| 超限必须拒且点名四项数值 | 同上 `/超限` | 去掉判据或只写「超限」不点名 ⇒ 红 |
| 内存与库不一致必须拒 | 同上 `/内存已用与库内 SUM(notional) 不一致` | 把 drift 记 pass 或自行挑一侧 ⇒ 红 |
| 同日不得用另一份权益读账 | 同上 `/同日读账用开账时冻结的权益` | 改成用请求权益 ⇒ 红 |
| 没读面不得冒充查过 | 同上 `/声明适用却没有账本读面` | 去掉装配错误 ⇒ 红（含 `e2e/v2` 的 turnover 行两条反向子用例） |
| 事实自醒（真栈） | `e2e/v2/TestManualOrderChainAdjudicated_AssertionIsLive` + `_RealStack` | turnover 行退回「没有日度换手记账面」、记成 pass、或整行被摘 ⇒ 各自红 |

### 12.5 流动性门的上限来源：`participation_cap`（2026-12-01，契约 `v0.22.0`）

**问题**：`Bounds.ParticipationCap` 在手工单上没有合法来源 —— 契约 `parameter_bounds` 里
没有参与率字段。`daily_turnover_cap` **不能顶替**：一个占自己的净值、一个占市场成交量，
量纲不同，拿前者当后者就是凭空造上限。

**裁决**（contracts `v0.22.0` 已发）：`ParameterBounds` 增可选 `ParticipationCap *float64`
（json `participation_cap,omitempty`），三态：

| 状态 | 取值 | 消费方行为 |
|---|---|---|
| 未登记 | 缺键 / `null` | 流动性门**不在适用集**；不是 503，也不是「参与率无限」 |
| 生效 | `(0,1]` | 进 `Bounds.ParticipationCap`，门按 ADT×cap 裁剪/拒绝 |
| 非法 | 显式 `0` / 负 / NaN / Inf / `>1` | 装配期拒（`ErrInvalidParams`），不进门 |

**三种门结论必须分清**（不得混成一个）：

- `not_configured`：上限未登记 ⇒ `ManualOrderPreset()` 把流动性门留在「不适用」，
  reason 点名「参与率上限未登记」。**不许做成 503** —— 那会把「治理面没登记一个值」
  变成「每张手工单都停机」。
- `not_evaluated`：上限已登记 ⇒ 装配层声明门适用；本链还没有 ADT 取数口，门记
  `not_evaluated` 并点名缺读数（仍放行，不当作「额度无限」）。
- `reject`：超限（或裁剪后不足 1 股）。

**503 的唯一用法**：`preset` 声明某门适用、而链上没有该门的配置
（`OrderChain.EvaluateContext` 的装配错误检查）—— 与「上限未登记」不是同一件事。

**`pass` 的身份要求**：流动性门记 `pass` 必须说得出「哪个参与率、哪个 ADT、哪一天」，
reason 形如 `participation=0.1@adt=1e+06@asof=2026-12-01`（新输入 `ADTAsOf`）；缺基准日
⇒ 记 `not_evaluated`（裁剪仍按已知 ADT 执行，报告不得冒充「知道哪一天」）。

**判据**：`pkg/risk.TestManualOrderParticipationCapThreeState`（六条子用例覆盖
未登记不 503 / 503 只用于声明适用却没配置 / 已登记无 ADT ⇒ not_evaluated / 超限 ⇒ reject /
pass 点名三要素 / 显式非法值装配失败）；契约腿 `risk/parameter_bounds_test.go` 的
`TestParticipationCap_ThreeState_AD10` 与 `TestParameterBoundsFrozenParamKeys`。

**发布顺序**（不得反向）：contracts 打 tag `v0.22.0` 并 push → 再升 core pin
（`DisallowUnknownFields` 下读侧未升 pin 会把带新键的报文整条拒）→ 再升 risk pin
（零代码改动：薄转发 contracts 的严格解码；risk `80ab909` 已升 `v0.22.0`，真库四态判据全绿）。
读侧清单（谁读 `parameter_bounds`、各自 pin 现状）登记在 contracts `docs/API.md`
「`parameter_bounds` 的读侧清单」，加字段前先看那张表。

## 13. 修订记录

- 2026-12-01 初版：两类闸门、单点、顺序版本化、适用集第三态、P0 前置单。
- 2026-12-01 补：总体结论（`adjudicated/rejected/not_adjudicated`）必须与逐门明细并列 —— 六道空着不等于通过；P0 单措辞改为「唯一生产订单入口目前零风控」，重开条件以实盘/仿真通道开启前的硬门禁为首；新增 §6「`CheckOrder` 拦得住/拦不住」。
- 2026-12-01 订正（独立复核 Q2/Q3-1/Q5）：① 撤掉「门序已进 run provenance」的断言 —— 14 列冻结 + 零生产写入点，改为类型/守卫层 + 台账 `CORE-V2-W5-V42-GATE-ORDER-PERSISTENCE`；② 换手「未开账 ⇒ 拒绝」补 `TestTurnoverBudgetMustBeOpened`（不预开账直接走 `Admit`），e2e helper 不再遮住该依赖；③ 逐门计数改为穷举三态，空/未知状态报错而不是计入已评估。
- 2026-12-01 接线：手工单硬边界门（V-33）由「不适用」转为真判 —— `verdict` 从 `not_adjudicated` 变为 `adjudicated`、`evaluated=1`。依据：输入腿已在场（权重上限/版本来自 `CheckOrder` 同一份 Policy，目标权重由同一 `PortfolioReader` 折出）。同时把 `Bounds.Validate` 按门拆成 `ValidateWeightLeverage`/`ValidateParticipation`（参与率只在流动性门适用时要求），杠杆 1 定为结构性事实并配守卫，P0 单收窄为「剩余五道」。详见 §10。
- 2026-12-01 记账面：换手预算的日度记账面落 `pkg/turnover` + Migration 079（日账 + 只增成交明细），回答交易日历来源、记账粒度、重启恢复与读不到账的处置（见 §11）。**只交源/存储/读面/判据，不接线**：换手门仍未被 `Reset`/`Consume`，接线另立 `CORE-V2-W5-V42-TURNOVER-WIRING`。
- 2026-12-01 新鲜度接线：手工单接入输入新鲜度（`SessionFreshnessConfig` + `ReferenceQuoteReader`），三态为 pass / reject / not_evaluated，阈值来自配置且无默认值；未配阈值 ⇒ 不声明适用，原因点名「阈值未配置」（见 §12.2）。计数不变：`evaluated=1`、`not_evaluated=5`。
- 2026-12-01 冷静期接线：手工单接入冷静期（`OrderChainConfig.PersistentCooldown` + 启动 `Restore`），三态为 active ⇒ reject / unknown ⇒ reject / clear ⇒ pass（冷静期不依赖权益曲线，clear 是真裁决）；声明适用却没挂读面 ⇒ 装配错误。计数变为 `evaluated=2`、`not_evaluated=4`；顺序与 `gate-order-v1` 未变（见 §12.3）。已知缺口：触发侧落库无生产调用点，库为空时这道门稳定 pass。
- 2026-12-01 换手接线：手工单接入换手（`OrderChainConfig.TurnoverLedger` + `TurnoverAccountID` + `TurnoverDailyFraction`），账本是当日已用的真相；未开账/读不到/drift ⇒ reject，明确开账且未超限 ⇒ pass，超限 ⇒ reject 并点名已用/上限；strict 不裁剪、不 `Consume`；声明适用却没挂读面 ⇒ 装配错误；账户与日度比例是部署事实、无代码默认值。默认配置未配 ⇒ 真实栈计数不变（`2/4`），只有 turnover 行 reason 从「没有记账面」改为「未配置」。顺序与 `gate-order-v1` 未变（见 §12.4）。已知缺口：成交侧 `RecordFill` 无生产调用点（`Used` 恒 0）；重启当天权益基不同会被账本拒（当日剩余时间不可下单），属运维决策项。
- 2026-12-01 流动性上限来源（契约 `v0.22.0`）：`parameter_bounds` 增可选 `participation_cap`（`(0,1]`，nil = 未登记），core 读侧把它填进 `Bounds.ParticipationCap`。三种状态分清：未登记 ⇒ 门不在适用集（**不 503**、不阻塞）／已登记但无 ADT 读数 ⇒ `not_evaluated`（点名缺读数）／超限 ⇒ `reject`；503 只用于「preset 声明适用却没配置」。`pass` 必须点名 `participation/adt/asof`（新输入 `ADTAsOf`，缺它记 not_evaluated，裁剪仍执行）。顺序与 `gate-order-v1` 未变（见 §12.5）。
