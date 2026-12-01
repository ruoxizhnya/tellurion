# 真鉴权隔离栈：无人干预通路验收（2026-12-01）

> 状态：**已按主任要求停机**（停在上面的进度点，等通知再继续）。
> 栈：compose project `tellurion-realauth`，覆盖层 [deploy/compose/real-auth.override.yml](../../deploy/compose/real-auth.override.yml)。
> 与 `tellurion-next` 完全独立：独立 project / 端口 / 卷 / 库；全程未重启其容器、未改其 `.env`、未写其数据库（只做过一次 `pg_dump --schema=market` 只读导出）。

## 1. 停机时的现场

| 项 | 状态 |
| --- | --- |
| 容器 | 6 个全部 `Exited (0)`：`pg` / `data-service` / `broker` / `analysis-service` / `ai-service` / `strategy` |
| 卷 | `tellurion-realauth_realauth-pgdata`、`tellurion-realauth_strategy-artifacts`（保留，未删） |
| 镜像 | `tellurion-core:realauth`（167MB）、`tellurion-ai-service:realauth`（76.8MB） |
| 端口（均未占用，容器已停） | 9081 data / 9085 analysis / 9086 ai / 9090 strategy / 9091 broker / 55432 pg |
| 库内数据 | `market` schema 已从 `tellurion-next` 只读恢复：ohlcv 6,355,816 行、成分 3,679、日历 1,827、股票 5,925 |
| 库内业务表 | `ai.experiments` 6 行、`ai.ai_costs` 8 calls、`public.users` 1 行（首个 admin） |
| 凭证 | `JWT_SECRET` 与 8 个 `service:<repo>` token 只在启动进程内存中生成、以 env 注入容器；进程结束后**不可取回**（按策略不落盘）。因此当前库里那个 admin 的**口令不可再登录**，需重跑时重建账号 |

## 2. 已完成的验收（真鉴权 / 第 1 态）

### 2.1 鉴权确实在岗（A/B 差分，裸 HTTP）

| 探针 | 结果 |
| --- | --- |
| 无 token `POST /api/backtest` | **401** `missing Authorization header` |
| `service:agent` `POST /api/walkforward` | **400**（过策略层，倒在参数校验：`WalkForwardRequest.Strategy required`） |
| 无 token `POST /api/walkforward` | **401** |
| `service:agent` `POST /api/backtest` | **400**（过策略层，倒在参数校验） |
| `service:agent` `POST /api/execution/orders` | **403** `insufficient role have=service need=[trader,admin]` |

结论：`POST /api/walkforward` 归 Service 档的裁决在真栈上成立；同一条裸路由换主体即换结论，Trader 档没有被顺手放宽。原始输出见 `wf-probe3.log`。

### 2.2 启动期两处「真鉴权才会犯」的断点已消除

- `listing_seed windows=5925 delisted=344`（`service:core` 的 `DATA_SERVICE_TOKEN` 生效）。修复前该步 401，日志只报 degraded、回测票池退化成 `pool_source=current`（生存偏差），不阻塞启动。
- `auth: JWT enabled (P1-2)`；`/healthz` 在真鉴权下 200（此前漏在白名单外 ⇒ 探针 401 ⇒ healthcheck 判 unhealthy ⇒ `depends_on: service_healthy` 卡死整栈）。

### 2.3 三轮无人干预 explore

固定参数：`stock_pool=["csi300"]`、`2026-10-01..2026-11-13`、`max_tries=2`、`proposer=tpe`，seed 1001/1002/1003。逐条 attempt 终态取自 `ai.experiments`（durable）。

| 轮 | run_id | attempt 终态 | run 级 |
| --- | --- | --- | --- |
| 1 | `13d8131c-9695-4946-a84f-f99d563d1df0` | seq0 completed 165.9s / seq1 completed 166.4s | exhausted（2/2 ok） |
| 2 | `a70435fc-a9a9-4f9d-bf22-d6f9f34b66e1` | seq0 completed 167.3s / seq1 completed 170.2s | exhausted（2/2 ok） |
| 3 | `bacb7306-e906-4ea9-851f-e0b9fd38b9d5` | seq0 **invalid** 68.8s / seq1 **invalid** 165.5s | exhausted（0/2 ok） |

失败分类（按 `CORE-S1-EXIT-EVIDENCE` ③ 的三类口径）：

| 类别 | 条数 | 说明 |
| --- | --- | --- |
| completed | 4 | 动量族策略，票池 300 只、窗口 ~30 个交易日 |
| invalid（研究结论不成立，非环境故障） | 2 | ① `yaml: ResolveExpression: only expression-type strategies are supported … (got type="custom")`；② `backtest produced an invalid run: zero_trades` |
| 环境失败（401/403/超时/连不上） | **0** | 三轮全程没有一次因鉴权或依赖不可达而失败 |

`ai.ai_costs` 增量：3 轮共 **8 次 LLM 调用、prompt 3,126 tok、completion 13,684 tok、$0.016303**（基线为 0）。

> 口径说明：run 3 的 run 级 JSON 没取到——我这边驱动用的 admin access token（TTL 900s）在第 3 轮轮询期间过期，随后补轮询又被 core 读面限流成 429。**这是我驱动脚本的问题，不是栈的问题**：同一时刻 `ai.experiments` 里 run 3 的两条 attempt 已落库并有终态。run 1/2 的 run 级 JSON 见 `run1.json` / `run2.json`。

## 3. 仓库改动（未提交，按要求保留）

core（`c:\Users\ruoxi\Workspace\tellurion`）：
- `cmd/analysis/route_policy.go`：`POST /api/walkforward` Trader → Service（带裁决注释）
- `cmd/analysis/route_policy_rev17_test.go`：`TestRoutePolicy_WalkForwardIsServiceTier` + Service 档钉住两条
- `cmd/analysis/healthz_test.go`：`TestHealthzIsReachableUnderRealAuth`
- `pkg/auth/middleware.go`：`publicPaths` 补 `/healthz`
- `docker-compose.yml`：analysis-service 注入 `DATA_SERVICE_TOKEN: ${CORE_DATA_SERVICE_TOKEN:-}`；ai-service 注入 `DATA_SERVICE_TOKEN: ${DATA_SERVICE_TOKEN:-}`
- `deploy/compose/real-auth.override.yml`（新增，覆盖层）
- `docs/TASKS.md`：新增 `CORE-S1-UNATTENDED-AUTH-PATH` 六字段条目

agent（`c:\Users\ruoxi\Workspace\tellurion-agent`）：
- `pkg/ai/tools/builtin/datafetch.go`：`WithServiceToken` + 空值不发头
- `pkg/ai/tools/builtin/datafetch_test.go`：带头 / 空值两条用例
- `cmd/ai/main.go`、`cmd/ai/builders.go`、`cmd/ai/lifecycle.go`、`config/ai-service.yaml`：注入与绑定 `DATA_SERVICE_TOKEN`

破坏验证（均做过并还原）：
- walk-forward 挪回 Trader 档 ⇒ `TestRoutePolicy_WalkForwardIsServiceTier` 红（实测 403 `have:service need:[trader,admin]`）；还原后绿。
- `/healthz` 移出白名单 ⇒ `TestHealthzIsReachableUnderRealAuth` 红（401 `missing Authorization header`）；还原后绿。
- 注释掉 `Authorization` 头设置 ⇒ `TestDataSourceClient_SendsServiceToken` 红（`expected "Bearer svc-agent" actual ""`）；还原后绿。

## 4. 收尾状态（2026-12-01 续片）

1. ✅ 已提交：core `313a532`（档位 + 探针白名单 + compose 注入 + 覆盖层）、agent（见其 `git log --grep AGENT-DATA-SERVICE-TOKEN`）。
2. ✅ core `docs/runbook.md` §5.1「真鉴权隔离栈（第 1 态）」：起法、端口/卷隔离、凭证注入口径、探针期望表、两个坑。
3. ✅ agent `docs/TASKS.md`（`completed-2026-12-01` 一行 + 指针）与 `docs/archive/tasks-archive-2026-12.md`（六字段 + 施工记录）、`docs/runbook.md` §4.1（`DATA_SERVICE_TOKEN`）。
4. ✅ walk-forward 完整链路：**已补测并收口**——`POST /api/walkforward` 在真实窗口下曾返回 `200 + Content-Length: 0`（详见 §6）；按主任裁决落地「非有限值 ⇒ `null` + `undefined_metrics`、500 只留给畸形报告」，contracts `2fb395f` + core + agent 三仓改完后重建镜像复验，三形状全部 `200` 且 body 非空。台账 `CORE-WALKFORWARD-REPORT-NONFINITE` 已按裁决口径写全。

## 6. walk-forward 真实链路补测与 NaN 契约收口（2026-12-01 续片）

### 6.1 修复前：真实窗口下 200 + 空 body

栈用 `compose start` 复用（未 recreate、未 dump），`service:agent` 直接从 ai-service 容器内已有的 `CORE_SERVICE_TOKEN` 发起，全程不落盘：

| 输入 | 结果 | 耗时 |
| --- | --- | --- |
| 10 只票 / 2026-06-01..11-13 / Train30-Test15-Step15 | **200 + Content-Length: 0** | 42.7s（真跑了回测，core 访问日志有 ATR 告警） |
| 2 只票 / 2026-11-02..11-13 / Train5-Test3-Step3 | **200 + Content-Length: 0** | 34.7ms |
| 6 只票 / 2026-09-01..11-13 / Train10-Test5-Step5 | **200 + Content-Length: 0** | 10.2s |

对照组（同一 token、同一 router）：`GET /api/health` ⇒ 200 + body、`POST /api/backtest` ⇒ 200 + 793B、`POST /api/walkforward` 空 body 的 `{}` ⇒ 400 + body、未知路径 ⇒ 404。所以不是路由、不是鉴权、不是响应写坏的通用问题。

**根因**：`pkg/backtest/walkforward` 的 `oosVsTrain := math.NaN()`（trainSharpe ≤ 1e-9 即赋值）进入报告；`encoding/json` 不支持 NaN ⇒ `json.Marshal` 报错 ⇒ gin 的 `Context.Render` 只记 `c.Errors` 再 `Abort`，收尾 `WriteHeaderNow` 补 `200` ⇒ 客户端拿到空 body。**在旧档位下这条路不可达**（服务 token 直接 403），正是把 walk-forward 放进 Service 档才暴露出来。

### 6.2 契约（主任 2026-12-01 裁决，不再二选一）

- 非有限值**取值写 `null`，字段保留不省略**——省略会与「字段不存在」混淆；500 不因一个窗口指标未定义而废掉整份报告。
- 同一明细对象上附 `undefined_metrics`（`{"metric": "...","reason": "..."}`），逐项写明哪个指标未定义、为什么（如 `oos_vs_train` 因 `train_sharpe≈0` 无定义），避免消费端把 `null` 静默当 0。
- **500 只留给真正畸形的报告**（marshal 失败但并非非有限值导致、或结构非法），报错点名原因。
- 消费端（agent）把 `null` 显式映射成「未定义」态，不得落 0：L4 门在指标未定义时不再给数值结论，`reason` 改为 `not enough defined metrics to judge: …`。

### 6.3 落地与复验

- contracts `2fb395f`：`domain/walkforward_json.go` 给 `WalkForwardResult` / `WalkForwardReport` 各实现 `MarshalJSON`（逐字段判有限性，非有限写 `null` 并登记 `UndefinedMetric{Metric,Reason}`），`windows` 恒存在、嵌套窗口各带自己的清单。
- core：`handlers_walkforward.go` 的 `c.JSON` 换成 `writeWalkForwardReport`（显式 marshal；失败 500 且点名「500 只留给畸形报告，不为未定义指标」）；两条用例钉住「畸形必错」与「NaN 可编码」。
- agent：`walkforward_tool.go` 透传 `undefined_metrics`，gate 对未定义指标显式判「无法判定」，不再把 `null` 解成 `0` 当数值用。

**运行时复验**（重建镜像 + recreate 一套新栈，新代 `JWT_SECRET` 与 admin 口令未保留，按 runbook §5.1 重建即可；日志 `wf-verify.log`）：

| 输入 | 结果 |
| --- | --- |
| 单窗（2 只票 / Train5-Test3） | **200 / 2,095 B** |
| 多窗（10 只票 / Train30-Test15） | **200 / 16,284 B** |
| 小票池（6 只票 / Train10-Test5，5 窗） | **200 / 33,458 B** |

解析体：`avg_degradation=null` 且报告级 `undefined_metrics` 带 `{"metric":"avg_degradation","reason":"train_sharpe ≈ 0 ⇒ 分母 ≈ 0 ⇒ 比值无定义"}`；`windows[0].oos_vs_train=null` 且窗口级清单同样有名有姓。同一批形状在修复前全部是 `200 + Content-Length: 0`。

## 5. 复跑方式

```bash
docker compose -p tellurion-realauth \
  -f docker-compose.yml -f deploy/compose/real-auth.override.yml up -d pg
# 从 tellurion-next 只读导出并恢复到本栈（--schema=market）
JWT_SECRET=<新生成> docker compose -p tellurion-realauth \
  -f docker-compose.yml -f deploy/compose/real-auth.override.yml up -d data-service broker analysis-service ai-service
# 首个管理员：POST http://127.0.0.1:9085/api/auth/bootstrap {"username":"admin","password":"<≥8位>"}
```

注意：`JWT_SECRET` 与各服务 token 必须同一进程内生成并注入（本机策略禁止落盘），换一个 secret 就得重启整套容器。

## 7. 第二批重验：按当前 HEAD 重建镜像后的「无人干预」（2026-12-01）

§2.3 的三轮是在 2026-11-30T19:46 构建的镜像上跑的，而两仓之后都有 runtime 变更
（agent `212ef12` 委员会交付前开会 / `b516f49` diag；core `5ae5858`、`7f04bc0`
walkforward、`107d829` backtest）。所以这批先把镜像重建再跑，并把姿态写全。

### 7.1 姿态（复跑按这张表）

| 维度 | 本批取值 |
| --- | --- |
| compose | `-p tellurion-realauth -f docker-compose.yml -f deploy/compose/real-auth.override.yml` |
| 容器 | `pg`（`127.0.0.1:55432`）/ `data-service` 9081 / `analysis-service` 9085 / `ai-service` 9086 / `strategy` 9090 / `broker` 9091 |
| 库 | 本栈自带 `postgres:16-alpine` 的 `tellurion`（`market` 从 `tellurion-next` **只读** dump 恢复）；**不是** `tellurion-next` 的 `15432` |
| `JWT_SECRET` | 进程内存随机 48 字，签完即弃（不打印、不落盘） |
| 服务令牌 | `tools/issue_service_token.go`：`service:core`=`data:read`，`service:agent`=`run:execute,run:read` |
| 其它 env | `CORE_DATA_SERVICE_TOKEN` / `DATA_SERVICE_TOKEN` / `CORE_SERVICE_TOKEN` / `STRATEGY_ASSET_TOKEN`、`AUTH_INSECURE=false` |
| 镜像 | 2026-12-01T06:17Z 重新 `build analysis-service ai-service data-service`；构建后两仓又前进到 core `44882f4` / agent `80cded9`，其新增提交只碰 risk/execution 与 mcp 文档/用例，未触及 explore→backtest 请求形状 |
| 启动日志 | 两服务均 `auth: JWT enabled`；core 另有 `listing_seed windows=5925 delisted=344`（`service:core` 读 data 生效） |

### 7.2 鉴权面：成立

| 探针 | 结果 |
| --- | --- |
| core `POST /api/backtest` 无 token / 错 token | **401**（`missing Authorization header` / `invalid or expired token`） |
| ai `POST /api/explore/runs` 无 token / 错 token | **401**（同上，body 干净，未落任何 run） |
| core `POST /api/backtest` `service:agent` | **400**（过策略层，倒在参数校验） |
| core `POST /api/execution/orders` `service:agent` | **403**（Trader 档没被顺手放宽） |
| ai `POST /api/explore/runs` `service:agent` + 空 body | **400**（binding 失败 = 已过鉴权，服务身份可触发） |
| 全程鉴权失败计数 | data-service 32,506 次读 **0** 次 401/403；strategy 0；core 侧 401/403 **只有负向探针本身** |

### 7.3 无人干预：两轮都启动成功，但都倒在同一点

参数：`max_tries=1`、`2026-10-01..2026-11-13`、`stock_pool=["csi300"]`、`proposer=tpe`。

| 轮 | 主体 | run_id | attempt | 库内终态 |
| --- | --- | --- | --- | --- |
| 1 | `service:agent`（无人工 JWT） | `81801813-…` | failed | `ai.experiments` status=failed |
| 2 | admin JWT | `f32af4fa-…` | failed | 同上 |

错误原文（两轮同因）：`用户输入错误（client.RunBacktest）：回测请求（HTTP 400，code=bad_request） —— core 以 4xx 拒绝：initial_capital 必填且必须为正有限值（未填与 0 都拒，不再默认 1e6），得到 0`。

委员会读面两轮均为 `admission=rejected`（旧镜像下是 `null`，`212ef12` 之后才在交付前开会），与失败一致。

### 7.4 结论

- **开了鉴权之后，「无人干预」的鉴权段成立**：服务身份能读 data、能起 explore、能打 core 回测（落到参数校验层），负向一律 401 且拒得干净，Trader 档没有被放宽。
- **但「无人干预跑完一次实验」在当前 HEAD 不成立**，卡点与鉴权无关：agent 的 `pkg/ai/client.BacktestRequest` 没有 `initial_capital` 字段，core AD-3 起必填 ⇒ 第一次回测即 400。已单独立台账 `CORE-AGENT-BACKTEST-INITIAL-CAPITAL-DRIFT`（修在 `tellurion-agent`），**没有**用驱动脚本手工补字段把证据糊过去。

