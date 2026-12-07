# 四件外部挂起 + 一条重验：现状、卡点、谁要做什么

- 生成日期：2026-11-30
- 依据：12 仓 `docs/TASKS.md`（活跃层与归档）、`tellurion-broker/docs/x6c-xtp-readiness.md`、各仓代码实测
- 口径：只读核对，不改代码；未实测处标「未验证」，不写成通过

---

## 0. 一页速览

| # | 事项 | 到底卡在哪（外部是谁 / 什么状态） | 我们这边要做什么 | **你本人要做什么** | 最早可动条件 | 解冻后解锁的台账项 |
|---|---|---|---|---|---|---|
| 1 | 真钱 SDK（XTP） | 中泰 XTP：SDK 未下载、测试账号未申请、柜台网络未开、本机无 C 工具链、无盯盘时间窗；实盘还有投资者适当性门槛 | `X6c` 全量适配器 + `X6c-B` + cgo 构建矩阵 + 真钱形态 ADR | 开中泰账户 → 个人中心递测试账户申请 → 下 SDK → 装 64 位 C 工具链 → 报柜台白名单 → 留盯盘时间窗；并裁决「要不要真钱」 | P1 SDK + P2 测试账号**同日**到手 + 当天有 P5 时间窗（ADR-0003 原文） | `X6c`、`X6c-B`、core `CORE-BROKER-RUNTIME-RECHECK`（还需多环境共用这一半）、broker `order_acks` 保留期口径（等 P2 给「柜台可查窗口」这个事实） |
| 2 | 第二数据源 | 不是「没有第二门」，是**没有需求锚点**去验收；TDX/Mootdx 还缺可用数据源与授权 | `DATA-MOOTDX`（协议实现 + 契约测试 + 真取数）、`DATA-TRANSPORT-MULTI`（多门路由/优先级/去重 + 每门验收） | 给一句需求锚点（容灾 / 字段互补 / 额度），并选定源（公开 TDX 还是授权源）；走国外线则另注册 Databento | 需求锚点今天就能给；实际接入看所选源的授权 | `DATA-MOOTDX`、`DATA-TRANSPORT-MULTI` |
| 3 | NT v2.0 正式版 | 上游最新仍是 `v2.0.0rc9`（2026-11-10 发布），无 final；**另外我们实际 pin 的是 rc6，不是 rc9** | `DOC-14`（文档升级，在 docs 仓）；升级施工（pin/镜像/catalog/K15）**当前没有任何台账条目** | 无申请动作。只有两个决策：是否先把 pin 提到 rc9 做一次「预演升级」；是否接受继续 rc6 等 final | rc8/rc9 差异评估**今天就能动**；正式升级等上游 final | **只解锁 `DOC-14`**，不阻塞任何 ⏸ 施工任务 |
| 4 | QT-63 读面 15 键冻结 | 不是外部依赖：是**冻结契约 + 你的裁决**，外加 orchestration 没有机器可读需求 | 加列（migration）+ 写入口径 + core DTO 16 键 + contracts `run.ProvenanceView` + orchestration 同批 + 两侧 parity 测试 | 一句话裁决：解冻 QT-63 列清单，还是维持「只打日志」（推荐后者） | 你裁决即可 | 仅 `CORE-V2-P1A-DATA-VERSION-READSTATUS` |
| 5 | `JWT_SECRET` 下的「无人干预」重验 | 不卡外部，卡我们自己的两个代码缺口（下文 §5.3）+ 一套隔离栈 + LLM 配额 | agent 仓补 data-service token、core 仓裁决 walk-forward 档位、全闸重跑取证 | 生成 secret、裁决 walk-forward 是否进 Service 档、授权第二套隔离栈与 LLM 消耗、建首个管理员 | **今天就能动**；「100 次」还要 LLM 配额与授权 | 让 S1 出口证据在**生产姿态**下成立 → 级联 `AGENT-S2-HYPOTHESIS-SOURCE` → `CORE-V2-P1D-FREEZE-V1` → strategy 两单 → `CORE-V2-P2A-MONITOR-WIRING` |

**建议顺位**：5 → 4 → 2 → 3 → 1。理由：5 完全自控且解锁最长级联；4 和 2 各只需你一句话；3 只剩内部评估，正式升级等上游；1 是唯一「完全不可自控」且**不解锁任何 v2 门禁**（broker 在 v2 目标里明确无增量）。

---

## 1. 真钱 SDK（XTP / `X6c`）

### 1.1 卡点：不是代码，是九项不可猜的外部事实

`tellurion-broker/docs/x6c-xtp-readiness.md` §4 把开工条件写成 P1~P5，2026-11-30 逐项复核**无一满足**：

| 前置 | 现状（可机械复查） |
|---|---|
| P1 XTP SDK 本体（头文件 + win64/linux 库 + Demo） | 仓内 `*.h` / `*.so` / `*.dll` / `*.lib` / `*.a` 数量 **0**；注释承诺的 `internal/cgo/xtp/` 不存在 |
| P2 测试账号与柜台连接信息 | 无任何账号 / 柜台端点落点 |
| P3 出网与防火墙（柜台白名单 / VPN） | 无可达柜台端点 |
| P4 64 位 C 工具链 | 本机 `CGO_ENABLED=0`、PATH 无 gcc；全仓 Go 代码零 `import "C"`；CI 无工具链步骤 |
| P5 可盯盘的时间窗 | 无 |

真正挡住的是 §2 的九项「只能照真实头文件写」的事实：柜台错误码→12 哨兵映射、`client_id`/`flow_id` 幂等能力、异步回调 vs 同步 port、`OnUnknownOrder`、限流两个面（QPS + 当日报单总量）、心跳/重连语义、`QuerySettlement` 字段口径、申报数量入参、64 位平台矩阵。照猜写适配器的后果是**制造「看起来已验证」的假证据**，比没有适配器更糟（该文件 §5 明确不推荐）。

### 1.2 我们这边要做什么（等外部条件到手后）

- `X6c`（broker 仓）：下单 / 撤单 / 查单 / 回报 / 心跳 / 重连 / 限流翻译层 + 柜台错误码映射 + 真实 `QuerySettlement` + cgo 绑定与构建矩阵。量级：本仓最大的一单，新增 `internal/cgo/xtp`、适配器替换现在恒 `channel_down` 的 `XTPTrader` 骨架。
- `X6c-B`（同批强制）：`/version.channel` 从实际装配派生，未知通道不得回落 `mock`。
- core 侧：`CORE-BROKER-RUNTIME-RECHECK`（启动期核对之后要有运行期复校验）。
- 流程（ADR-0003 写死）：P1~P5 逐项取证 → 立施工单 → 立真钱形态 ADR → ADR-0003 标 `Superseded`。

### 1.3 **你要做的事**

1. **先做一个裁决（D3）**：这间实验室**要不要**真钱通道。文档第 101 行把这件事定性为「独立一问，要主任拍」——门槛是外部硬条件，不是代码能解决的。如果答案是「不要」，`X6c` 应从挂起改写成「不做的决定」并立 ADR，否则它是一笔永远在计息的隐性待办。
2. 若答「要」：
   - 在**中泰证券**开立账户（XTP 是它的柜台）；
   - 官网注册后到个人中心**提交测试账户申请单**（公开材料称约一个工作日，股票类与算法类各一组，两融另申请——**这是第三方说法，以官网当场为准**）；
   - 从官方下载中心取 **API SDK 2.2.50.8**（含头文件、win64/linux 库、Demo）；
   - 准备 **64 位 C 工具链**（本机 + CI 两处），并给本机与部署机报柜台地址白名单 / VPN；
   - 留出一段**愿意盯真实挂单的时间窗**（首批只下限额内的单）；
   - 确认实盘权限门槛：公开材料称需第三类专业投资者认证（个人金融资产 ≥300 万或近 3 年年均收入 ≥30 万 + 1 年以上投资经历）。**这条来自第三方专文，不是官方页**，真要开户时以官网为准。

### 1.4 最早可动条件

`P1 与 P2 同时到手，且当天有 P5 的时间窗`（readiness §6 原文）。三条任一不满足，就不动 XTP 适配器代码——fail-closed 骨架与装配闸保持现状，它们本来就是为这一天准备的。

---

## 2. 第二数据源

### 2.1 事实校正：今天并不是「只有一门」

`tellurion-data/cmd/dataservice/main.go:325-334` 的装配是：东财**恒装配**、`TUSHARE_TOKEN` 有值才装 Tushare、`ALPHA_VANTAGE_KEY` 有值才启用；Juchao / Xueqiu / Yahoo 由 connector 默认端点恒启用但**从未做真取数验收**；Mootdx 只有骨架、**从不装配**（`Transports.Mootdx` 恒 nil）。

所以台账里的两条挂起，卡的都不是「门不够多」：

- `DATA-TRANSPORT-MULTI`：卡在**没有需求锚点**。它的重开条件是「Tushare 之外出现明确的第二数据源需求（容灾 / 字段互补 / 额度）」，2026-11-30 复核结论是 11 个仓台账里**没有任何这类诉求**。问题不是有没有第二门，而是没有需求去验收它。
- `DATA-MOOTDX`：卡在**可用的 TDX 数据源与授权**。adapter 侧骨架在（`internal/ingest/mootdx_adapter.go` 接口、`declarations_mootdx.go` 声明、`connectors.go:43` 字段），但没有协议实现、也不装配。⇒ 缺的不是接线，是源。

### 2.2 我们这边要做什么

- `DATA-MOOTDX`：TDX TCP 协议适配 + 声明 + 至少一条契约测试 + 与 Tushare 同形状的 fail-closed + 真连一次取数成功 + 断连失败语义。
- `DATA-TRANSPORT-MULTI`：每门一条契约测试 + 一次真取数 + 写清**多门路由 / 优先级 / 去重口径**（今天完全没有）。量级：data 仓 2 单，其中路由口径要先有你的裁决。
- 顺带一个现成事实：国外线已有选型报告（`tellurion-docs/docs/design/d9-foreign-market-data-source-selection.md`），主选 Databento、零成本样例走 crypto；但它**只是研究，不是台账任务**，别当成已承诺。

### 2.3 **你要做的事**

1. 给一句**需求锚点**，三选一或组合，写清触发它的具体痛点：
   - **额度**：Tushare 限流/积分已经影响到什么（如果只是偶发，不必上第二源）；
   - **容灾**：Tushare 挂了哪些作业必须继续跑；
   - **字段互补**：具体缺哪个字段（例如分钟线、逐笔、资金流）。
   没有这句，`DATA-TRANSPORT-MULTI` 的重开条件永远不成立——这是它自己写的判据。
2. **选源并拿授权**：A 股补源优先 TDX（Mootdx），但「可用」包含授权与合规口径；若你其实想要**国外市场**，那是另一条线（Databento 注册送 $125 credits，Standard $199/月；或先用免费 crypto 样例跑通）。
3. 明确「新源的写入口径」：是补历史、还是做实时校验源（决定要不要去重与 PIT 标记）。

### 2.4 最早可动条件

需求锚点**今天就能给**。给了之后 `DATA-TRANSPORT-MULTI` 可以立刻立项做路由与验收；`DATA-MOOTDX` 还要等所选 TDX 源的授权与可达性。

---

## 3. NT v2.0 正式版（`DOC-14`）

### 3.1 卡点：上游没有 final，而且我们落后 3 个 RC

- 上游：`v2.0.0rc9` 发布于 2026-11-10（rc8 10-28、rc7 10-15），PyPI 最后稳定版仍是 1.231.0，**无 `v2.0.0` 正式版**（`tellurion-docs/docs/TASKS.md:19` 当日复核）。
- 我们：实际 pin 是 **rc6** —— `tellurion/nt-sidecar/requirements.txt:8`（`nautilus_trader==2.0.0rc6`）、`nt-sidecar/Dockerfile:8`、`docker-compose.yml:586`（镜像 tag `2.0.0rc6`）。
- 本地 `nautilus_trader` 检出停在 rc6（2026-10-08 的快照），**不是上游现状**，下轮取证前要先 fetch。

**所以「我们仍在 rc9」这句要修正为：上游在 rc9，我们在 rc6。** 这带来一个台账没写的事实：rc6→rc9 跨了 3 个 RC，其中 rc7 的破坏性变更做过一次逐条对照（结论：只落在我们不用的 Rust 侧类型与 IB/Kraken 等适配器，bar 回放不受影响），**rc8/rc9 的破坏性变更从未评估**。这是一块未登记的风险。

### 3.2 我们这边要做什么

- `DOC-14`（docs 仓）：正式版发布后复核 `guides/nt-sidecar-operations.md` 的版本、启动、配置、数据契约；把 `FillTiming` 对齐纳入升级验收门；确认 NT 侧支持 core 需要的 `next_open` 语义；不一致时 K15 报错路径要有用例或明确说明。
- 升级施工（**目前无台账条目**，建议补一条登记单，不改代码）：
  1. `requirements.txt` / `Dockerfile` / compose 镜像 tag 同步；
  2. 重导 catalog（`nt-sidecar/tools/export_bars.py`）；
  3. 重跑侧车测试（`test_k13r1` / `test_k14_replay` / `test_k15r1_fees` / `test_d7_native_mode` / `test_smoke`）；
  4. 重跑 `dualrun -gate` 双腿（bh / quarterly），确认 K15 六项阈内、mismatch=0；
  5. 核对 Python 版本约束（rc6 是 3.12–3.14，rc7 起移除 3.12，侧车实测 3.13.14）；
  6. rc8/rc9 破坏性变更逐条评估（`RELEASES.md` 与 tag diff）。
- 量级：docs 仓 1 单 + core 仓 nt-sidecar 一次升级（1~2 提交），无跨仓契约改动。

### 3.3 **你要做的事**

- **没有申请动作**。只有两个决策：
  1. 是否**现在**就把 pin 从 rc6 提到 rc9 做一次「预演升级」。好处是提前暴露跨 3 个 RC 的破坏性变更，坏处是正式版可能还要再改一遍口径；
  2. 或者接受继续 rc6 等 final。代价是：等 final 那天，升级面是 rc6→final 的一整段，风险集中释放。
- 无论选哪个，建议先授权做一件**纯评估**的事：拉全 rc7/rc8/rc9 的破坏性变更清单，落到一条登记单上（只登记，不改 pin）。

### 3.4 最早可动条件

- rc8/rc9 差异评估：**今天就能动**（需要 fetch 上游，不需要你申请任何东西）。
- 正式升级 / `DOC-14` 收口：**等上游 v2.0.0 final 发布**——这是 `DOC-14` 自己写的重开条件，不成立就不该改文档正文。

### 3.5 诚实结论

**NT 正式版不阻塞任何 ⏸ 施工任务。** 台账里没有一条挂起项的判据依赖它；K15 对齐门在 rc6 上已经通过（2026-11-30 双腿 exit 0）。它是一条**技术债/升级卫生**线，不是功能阻塞线——别把它和「推不动的事」混在一起排优先级。

---

## 4. QT-63 的读面 15 键冻结

### 4.1 冻结的是什么（三处联动）

1. **列清单**：`quant.run_provenance` 由 QT-63 ③-⑦ 固定为 14 列（`run_id / run_spec_hash / dataset_snapshot_hash / artifact_hash / version_hash / strategy_ref_input / params_json / params_hash / seed / kernel / engine_version / fill_timing / risk_rules_hash / created_at`），表内**没有 status**。`tellurion/pkg/persistence/types.go:15` 明写「新增列要先过那张单」。
2. **读面 DTO**：`tellurion/cmd/analysis/handlers_backtest_provenance.go:50-66` 是**15 键**（14 列去掉 `params_json`、加上 `strategy_ref` / `artifact_uri` / `result_status` / `created_at` 折算），与 orchestration 的 `provenanceView` 逐字对齐。
3. **契约**：orchestration 的形状归 `tellurion-contracts` 的 `run.ProvenanceView`（`tellurion-orchestration/internal/httpapi/provenance.go:29-55` 注释明写），可空字段显式出 `null` 的语义由契约包钉住；core 与 orchestration 各有 parity 测试。

### 4.2 卡点：这是冻结契约，不是外部依赖

`CORE-V2-P1A-DATA-VERSION-READSTATUS`（P2）要往读面加一个 `data_version_status ∈ resolved|not_configured|unregistered`。它的重开条件写着两条，2026-11-30 复核**两条都不成立**：

- **QT-63 列清单放行加列**：QT-63 已于 2026-10-22 收口归档，加列必须先过那张单 ⇒ 现实含义是**需要你一条裁决**把它解冻；
- **orchestration 需要机器可读的数据版本状态**：今天 `provenanceView` 没有任何 `data_version` 字段，也没有报表/agent 要按版本过滤 run 的需求。UI 已有「数据版本未登记」文案 ⇒ 再加字段属**重复表达**。

### 4.3 我们这边要做什么（若解冻）

- core：migration 加 `dataset_version` 列（走 `pkg/storage/postgres.go` 的 `migrationStatements()`，唯一真相）、写入口径（旧 run 保持 NULL、**不回填不重算**）、读面派生状态字段、DTO 变 16 键；
- contracts：`run.ProvenanceView` 加字段 —— 这是**冻结契约的形状变更**，要走版本纪律；
- orchestration：`provenanceOf` 同步、parity 测试同批；
- 量级：**3 仓同批**（core + contracts + orchestration），各自 1 提交，任一侧漏改 parity 测试就红。

### 4.4 **你要做的事**

- 一个二选一的裁决：
  - **A 解冻**：明确「读面允许加第 16 键」，并在 ODR 里记一条（QT-63 列清单 v2）；此后按 §4.3 派工；
  - **B 维持（推荐）**：维持「只打日志的三态」（`resolved / not_configured / unregistered` 已经在 run 级结构化日志里），把该单继续挂起。
- 判据是**有没有真实消费者**：如果有报表或 agent 要按数据版本过滤 run，选 A；如果只是「想让机器也能看见」，选 B——UI 文案已经表达了同一件事。

### 4.5 最早可动条件

你裁决当天。**这是五项里唯一「零外部依赖、纯决策」的一项。**

---

## 5. `JWT_SECRET` 配了之后，「无人干预」需要重验

### 5.1 今天到底验证过什么

- **开放姿态（`JWT_SECRET` 空 + `AUTH_INSECURE_EXPOSURE=loopback-published`）**：2026-11-30 全栈 W7 验收 7 项通过（8 容器 healthy、回测三策略 completed、执行写面 201、UI 四页渲染），但**明确登记「带 `JWT_SECRET` 的全闸形态未在本轮重跑」**（`tellurion/docs/TASKS.md:154`）。
- **带 secret 的证据只有一条腿**：`CORE-RISK-CREDENTIAL-PATH` 在隔离实例上取过「service 200 / viewer 403 / 无 token 401」，是**单端点**证据，不是整链。
- 所以你说的「无人干预只在 open 姿态验证过」是对的，而且比台账写得更严重：开放态下 agent 可以被显式带上任意 Bearer 串就放行（agent 归档里就有 `Bearer verify-open-stack` 这种请求级 harness），**下游根本不验签**。

### 5.2 已经具备的部分（不需要新写）

| 能力 | 落点 |
|---|---|
| 共享密钥 + 三态启动闸 | `pkg/bootstrap/auth.go`、`pkg/auth/middleware.go` |
| 服务 token 签发（唯一入口，sub 必须是 `service:<repo>`） | `tools/issue_service_token.go` |
| agent → core 服务身份 | `CORE_SERVICE_TOKEN`（`tellurion-agent/cmd/ai/main.go:98-109`） |
| core → risk / broker / orchestration | `RISK_SERVICE_RESOLVE_TOKEN`、`BROKER_SERVICE_TOKEN`、`ORCHESTRATION_SERVICE_TOKEN` |
| worker → orchestration | `ORCHESTRATION_SERVICE_TOKEN` |
| analytics → core / data / orchestration | `ANALYTICS_CORE_TOKEN`、`DATA_SERVICE_TOKEN`、`ANALYTICS_ORCHESTRATION_TOKEN` |
| agent → strategy 资产登记 | `STRATEGY_ASSET_TOKEN` |
| core → data（行情、上市窗口、dataset 版本） | `data_service.token` + 启动期探针（401/403 直接拒起） |
| UI 登录 / 首个管理员引导 | `web/src/pages/Login.vue`、`web/src/router/authGuard.ts`、`/api/auth/bootstrap` |

### 5.3 实测出的两个代码缺口（这才是「重验」的真正工作量）

1. **agent → data-service 完全没有 token 通路。**
   `tellurion-agent/pkg/ai/tools/builtin/datafetch.go:24-50` 的 `DataSourceClient` 只有 `baseURL + http.Client`，`doGet` 不设 `Authorization`；config 里也只有 `data_service.url`，没有 token 键。而 data-service 在配了 secret 后业务路由要求认证（`/datasets/resolve` 的 401 已有稳定码用例钉住）。
   影响：explore 的**指数别名 → 时点成分股**解析、**lookback bar 上界**（按交易日历派生）、以及数据抓取工具，在 JWT 姿态下预期全部 401。这恰好是 `AGENT-UNIVERSE-POOL-RESOLVE` 与 `AGENT-EXPLORE-LOOKBACK-BAR-BOUND` 两单刚接上的链路。
2. **agent → core 的 walk-forward 在 Service 档之外。**
   `tellurion/cmd/analysis/route_policy.go:103-114`：Service 档**只有 `POST /api/backtest` 一条**（守卫测试明文钉住「恰好一条」），`POST /api/walkforward` 在 **Trader 档**。agent 的服务 token 是 `role=service` ⇒ 调 walk-forward 会 **403**。
   影响：explore / validate 一旦用到 walk-forward 工具，无人干预链路就断在这里。（回测主链路 `POST /api/backtest` 已被 `AGENT-CORE-BACKTEST-SERVICE-TOKEN` 修通，这是剩下的那一半。）

另外两条不是代码缺口，但会挡验收：
3. **e2e / playwright 套件是按 open-access 写的**（compose 注释明说），全闸下要么改套件注入 token，要么接受该套件不在全闸形态跑；
4. **`public.users` 空表拿不到用户 JWT**（agent 归档已记录），所以「无人干预」必须走 service token，不能靠真人 token。

### 5.4 我们这边要做什么

- agent 仓：`DataSourceClient` 支持 token（复用 `data_service.token` 口径，不新增配置键）+ compose/部署注入 `DATA_SERVICE_TOKEN` + 一条「带 Bearer」的用例。量级：1 提交。
- core 仓：**等你裁决后**，把 `POST /api/walkforward` 从 Trader 档挪进 Service 档（或明确「无人干预不许用 walk-forward」）。注意这不是随手改：`authz` 的规则是「服务 token 永远进不了 Trader/Admin 档」，要改的是**端点归类**，必须留裁决记录 + 同步守卫测试。
- 验收：第二套隔离栈（或授权使用共享栈）、注入 secret 与 8 个 token env、跑一轮 explore（10 次预跑级别）、逐条记录状态码与终态；断掉 secret / token 做破坏验证，确认是**明确失败**而不是静默降级。

### 5.5 **你要做的事**

1. 生成并保管 `JWT_SECRET`（`openssl rand -hex 32`），**同一把**给 analysis / data / risk / strategy / analytics / orchestration / ai-service；
2. 用 `tools/issue_service_token.go` 按 `service:<repo>` 签发，注入上表 8 个 env（30 天轮换一次；`JWT_SECRET` 90 天，轮换必须同窗口整体滚动，只滚一半会集体 401）；
3. 裁决 `walk-forward` 的档位：允许服务身份调（改策略表）还是不允许（接受无人干预链路少一个工具）；
4. 授权起第二套隔离栈 + 给 LLM 配额（`AI_API_KEY` 目前只注入共享的 `tellurion-next` 容器，那是另一路会话在用，不能拿来当验收环境）；
5. 全闸形态下 UI 需要一个**首个管理员**（`POST /api/auth/bootstrap` 窗口由 `users` 表是否为空决定）——要么你手动建，要么在验收脚本里建完即删。

### 5.6 最早可动条件

- 代码缺口（§5.3 的 1、2）：**今天就能动**（1 是我们自己的事；2 需要你一句话裁决）。
- 「无人干预连续 100 次」：还要 **隔离全栈 + LLM 配额 + 授权消耗** 三项齐备（`CORE-S1-EXIT-EVIDENCE` 原文的三项前置），缺一不可。

### 5.7 解除后解锁什么（这是五项里最大的一笔）

`CORE-S1-EXIT-EVIDENCE` 一旦有合法证据，级联解锁：

- `AGENT-S2-HYPOTHESIS-SOURCE`（S2 因果来源，等 S1 出口）
- `CORE-V2-P1D-FREEZE-V1`（P1d 冻结 V1，等 P1b/P1c）
- `STRATEGY-V2-P1D-EVIDENCE-REGISTRATION` / `STRATEGY-V2-P1D-FROZEN-V1-IDENTITY`
- `CORE-V2-P2A-MONITOR-WIRING`（P2a，等 P1d）

也就是说：**v2 门禁 P1d / P2a 这一整条链，唯一的真前置就是 S1 出口；而 S1 出口的证据如果只在开放姿态下取得，它本身就不成立。**

---

## 6. 建议顺位（含「最早可动条件」汇总）

| 顺位 | 事项 | 为什么这个顺序 | 最早可动条件 | 需要你出手的形式 |
|---|---|---|---|---|
| 1 | JWT 全闸「无人干预」重验 | 完全自控；解锁最长级联；且它是 S1 证据成立的前提 | 今天 | 生成 secret + 裁决 walk-forward 档位 + 授权隔离栈/配额 |
| 2 | QT-63 15 键裁决 | 零外部依赖，一句话即可收口或永久挂起 | 今天 | 裁决 A 解冻 / B 维持（推荐 B） |
| 3 | 第二数据源需求锚点 | 缺的不是门，是判据；给了判据才能立项 | 今天给锚点；接入看授权 | 写一句需求（容灾/字段互补/额度）+ 选源 |
| 4 | NT rc8/rc9 差异评估 | 台账没登记这块风险；评估不需外部条件，正式升级才要 | 今天可评估；升级等 final | 授权做评估 + 决定是否预演升级 |
| 5 | 真钱 SDK | 唯一完全不可自控，且不解锁 v2 门禁 | P1+P2 同日到手 + P5 时间窗 | 开户 / 递测试账号申请 / 下 SDK / 装工具链 / 报白名单 / 留盯盘窗 + D3 裁决 |

---

## 7. 三处需要更正的口径（避免下一位读台账的人被误导）

1. **「我们仍在 rc9」** → 上游在 rc9，**我们在 rc6**（`nt-sidecar/requirements.txt:8`）。rc6→rc9 跨 3 个 RC，rc8/rc9 的破坏性变更**从未评估**，且本地 clone 也停在 rc6。
2. **「第二数据源」不是「只剩一门」** → 东财恒装配、Alpha Vantage 条件装配、Juchao/Xueqiu/Yahoo 恒启用但无验收；问题是**没有需求锚点**与**没有路由/去重口径**，不是门数。
3. **「15 键冻结」是读面 DTO，不是表列** → 表是 **14 列**（`pkg/persistence/types.go:17-32`），读面是 **15 键**（`handlers_backtest_provenance.go:50-66`）。加状态字段要同时动「表列 + core DTO + contracts `ProvenanceView` + orchestration」四层，任一层漏改 parity 测试就红。

---

## 8. 证据索引

| 主题 | 文件 |
|---|---|
| XTP 开工条件与九项不可猜事实 | `tellurion-broker/docs/x6c-xtp-readiness.md` §2/§4/§5/§6 |
| 真钱暂不实施裁决与重开条件 | `tellurion-broker/docs/adr/0003-真钱通道暂不实施与重开条件.md` |
| 多门传输 / Mootdx 挂起与复核 | `tellurion-data/docs/TASKS.md`（`DATA-TRANSPORT-MULTI`、`DATA-MOOTDX`） |
| 数据装配实况 | `tellurion-data/cmd/dataservice/main.go:325-334`、`internal/ingest/mootdx_adapter.go` |
| NT 正式版复核 | `tellurion-docs/docs/TASKS.md` `DOC-14`；`tellurion-docs/docs/guides/nt-sidecar-operations.md` §6 |
| NT 实际 pin | `tellurion/nt-sidecar/requirements.txt:8`、`nt-sidecar/Dockerfile:8`、`docker-compose.yml:586` |
| 国外数据源选型（研究，非任务） | `tellurion-docs/docs/design/d9-foreign-market-data-source-selection.md` §0 |
| QT-63 列清单与读面 | `tellurion/pkg/persistence/types.go:15-32`、`tellurion/cmd/analysis/handlers_backtest_provenance.go:44-66`、`tellurion-orchestration/internal/httpapi/provenance.go:29-55` |
| READSTATUS 挂起与复核 | `tellurion/docs/TASKS.md` `CORE-V2-P1A-DATA-VERSION-READSTATUS` |
| 鉴权三态与路由策略 | `tellurion/pkg/auth/middleware.go`、`tellurion/pkg/bootstrap/auth.go`、`tellurion/cmd/analysis/route_policy.go:97-114` |
| 服务 token 签发与注入 | `tellurion/tools/issue_service_token.go`、`tellurion/docker-compose.yml`（各服务 env 段）、`tellurion/deploy/README.md` §token |
| agent 出站凭证 | `tellurion-agent/cmd/ai/main.go:88-109`、`pkg/ai/client/backtest_client.go:35-137`、`pkg/ai/tools/builtin/datafetch.go:24-50` |
| 全栈验收「未覆盖带 JWT 形态」 | `tellurion/docs/TASKS.md:134/154`、`tellurion/reports/test-2026-11-30/summary.md` §8 |
