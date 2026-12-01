# E-V44-1 · 五要素真栈证据（core 栈实测，2026-12-01）

- 会话/任务：`CORE-V2-EV44-REALSTACK`
- 栈：`tellurion-next`（compose 项目，隔离库 `pg` @ 127.0.0.1:15432，analysis @ 127.0.0.1:8085）
- 同代方式：干净 worktree `wt-ev44`（`git worktree add`，HEAD **63c4b8b**，无他人工作区改动）构建
  `tellurion-core:ev44`（image id `sha256:2727919840bb…`），**只重建 analysis-service 一个容器**
  （`--no-deps --force-recreate`），其余七个服务未重启。容器起于 `2026-12-01T11:21:54Z`，
  健康：`GET /readyz` → `{"checks":{"database":"ok","schema":"ok"},"status":"ready"}`。

本文件替代此前的「读报告得出」：每一条都给出**查了什么 + 看到的原始值**。

## 1. 结论总表（真栈实测）

| 要素 | 真栈结论 | 一句话依据 |
|---|---|---|
| `file_lake` | **不可达（absent）** | data-service 容器内无 parquet 文件与 lake 目录；core 数据集读面 502 `dataset_snapshot_contract_invalid` |
| `wide_table` | **不可达（absent）** | 栈库扩展只有 `plpgsql`；data-service 显式 `DATA_TIMESCALE_VERIFY=off`；钉版本库 15433 不在本栈链路 |
| `event_engine` | **不可达（absent，本单下调）** | `kernel:"event_kernel"` → 400 `kernel not registered`（仅 `[go]`）；真栈没有可执行事件内核 |
| `risk_firewall` | **present（带保留）** | 订单确实被闸门链拒绝（422 `risk_rejected`）、熔断读面 200；但四道门本身未被评估 |
| `oos_and_identity` | **机制可跑、内容为空（absent）** | walk-forward 200 + `oos_valid:true` + 锁生效；3 票池 10 折全 0 成交；provenance 缺 `version_hash` |

**不得据此声称 E-V44-1 通过。** 五项里没有一项同时满足「真栈可跑 + 有产出物」；`risk_firewall`
的正面证据只到「链路装配并拒绝」这一层，四道门的判定在真栈上没有发生过。

## 2. `file_lake`：查了容器、库、端点，都没有

- 容器内：`docker exec tellurion-next-data-service-1 sh -c "find / -maxdepth 5 -name '*.parquet'"` → 空；
  `/data` 不存在；`/app` 只有一个二进制（`data-service`）。即本栈 data-service **不落盘、不读 lake**。
- 库内：`market` schema 下无 `%lake%` / `%parquet%` / `%wide%` / `%tick%` 表（information_schema 查空）。
- 端点：`GET /api/datasets/0beea293…9fcf`（run 的 `dataset_snapshot_hash`）→ **502**
  `{"code":"dataset_snapshot_contract_invalid","error":"data service response does not carry an explicit `fallback` state: missing `fallback`"}`
  —— 本栈 data-service（镜像 `35ff24c0eaf0`，16 小时前构建）与 core 的数据集契约**不同代**。

**为什么算没有**：湖的判据是「Parquet 往返 + 身份」（I-V44.P1，落点 tellurion-data）。本栈既无
parquet 文件可往返，数据集读面又因契约缺 `fallback` 而 502 —— 不是「没查到」，是**这条链在本栈
不存在**。data 仓有 `internal/lake`（writer/reader/manifest，E-V04-1 有报告），但那是**另一个仓、
另一条部署**，不能当作 core 栈的证据。

## 3. `wide_table`：栈库没有 TimescaleDB，且 data-service 的宽表门被显式关掉

- 栈库：`select extname||':'||extversion from pg_extension` → 仅 `plpgsql:1.0`；
  `timescaledb_information.hypertables` 视图不存在。
- data-service：隔离覆盖层显式 `DATA_TIMESCALE_VERIFY: "off"`（`deploy/compose/isolated-test.override.yml`），
  注释原文「本栈是 v2 之前的栈：pg 是 postgres:16-alpine，**没有** TimescaleDB……不要把本栈当宽表证据」。
- 钉版本库（另一个容器 `tellurion-timescale-verify`，127.0.0.1:**15433**）：
  `select extversion … timescaledb` → `2.17.2`；`timescaledb_information.hypertables` → `verify.smoke_ticks`。

**为什么算没有**：宽表的判据是「hypertable 扩展 + EXPLAIN」（I-V44.P2）。钉版本库证明**能力可用**，
但它不在 analysis 栈的链路上（data-service 连的是 15432 的 PG）。要让宽表在本栈可达，必须把
data-service 指到 15433 且 `DATA_TIMESCALE_VERIFY=required` —— 那是**再起一个 data-service**，
超出「只动 analysis 一个容器」的本单约束，故本单只登记事实，不改造。

## 4. `event_engine`：真栈没有可执行的事件内核（本单下调）

- `POST /api/backtest`（`kernel:"event_kernel"`，其余字段与基线一致）→ **400**
  `{"code":"bad_request","error":"kernel not registered: kernel \"event_kernel\" is not registered (registered kernels: [go]); run refused — no silent fallback to the default \"go\" kernel"}`
- 同时刻的「同输入两次 run」（`kernel` 缺省 ⇒ `go`）：
  - 11 项指标逐一相等（`total_return`/`sharpe_ratio`/`max_drawdown`/`win_rate`/`total_trades`/… 全 `equal=True`）；
  - `portfolio_values` 整段 JSON 逐字节相等（`identical=True`）；
  - 两个 run_id 不同（`3201b23e…` / `ddaa9e27…`）。

**为什么下调**：E-V44-1 §2 的事件引擎门（K1 双跑一致性、ADR-044 权威标签）此前只有进程内
`e2e/v2::TestK3Authority` 的证据；真栈上事件内核**无法被调用**（未注册），唯一可跑的是日频 `go`
内核。真栈能证明的是「同一输入的两次运行逐位一致」（确定性），**不能**证明「事件内核是权威」。
按用户口径：不可达就报不可达，不改判据换绿。

## 5. `risk_firewall`：链路在，四道门没被判过

- `POST /api/execution/orders`（`{"symbol":"000001.SZ","side":"buy","type":"market","quantity":1000}`）→ **422**
  `{"code":"risk_rejected","error":"reference price for 000001.SZ unavailable: risk gate: latest price for 000001.SZ: [NOT_FOUND] OHLCV not found: 000001.SZ (op=)","rule":"portfolio","status":"rejected"}`
- `POST /api/execution/orders`（`side:"buy"`、`type:"limit"`、`price:10`）→ **400**
  `{"error":"broker_http: direction \"buy\" cannot be expressed on a long-only A-share channel","status":"rejected"}`
  —— 方向口径在 broker 通道上有校验（`buy` 不是本通道的方向词表）。
- `GET /api/risk/breaker` → **200** `{"scope":"account:default","status":"clear","active":false,"persisted":true}`
- `GET /api/risk/metrics` → **200** `{"portfolio_volatility":0.15,"target_volatility":0.15,…}`

**观察到的边界**：订单在**取价**这一步就被拒（风险闸门的参考价取不到，因为今天 2026-12-01 不是
交易日、库里最新行情 2026-11-13），所以边界/流动性/冷静期/熔断**四道门没有被评估**；真栈上
拿不到「门本身判过」的观测。另外 run provenance 的 `risk_rules_hash` 为空串（`RISK_SERVICE_RESOLVE_ENABLED=false`
走内置限额），即**规则集身份未随 run 记录**。这两点是保留，不是通过。

## 6. `oos_and_identity`：机制可跑，当前产出为空

walk-forward（真栈实测，两次）：

| 请求 | 结果 |
|---|---|
| train 60 / test 10 / step 30，2025-01-02..2026-06-30，purge 2 + embargo 2 | **200**，10 折，39.6s，`oos_status:"locked"`、`oos_valid:true`，锁 digest `cc6ad8fd…91b`；10 折全 `total_trades=0`/`total_return=0` |
| 同窗改 `strategy_params{top_n:2}` | **200**，锁 digest **相同**（`cc6ad8fd…91b`）⇒ 锁身份不含 `strategy_params`（与契约一致）；仍 0 成交 |
| 同窗改 `train_days:60→90`、`test_days:10→30` | **400**，逐字段点名「`train_days 60 → 90；test_days 10 → 30；min_train_days 30 → 45；折数 10 → 8；第 1 折 train_end 2025-04-01 → 2025-05-19……`」⇒ 测试窗锁（V-27.P3）在真栈生效 |
| train 90 / test 30 / step 30（同窗） | 服务端日志 `status:200 latency:73943ms`，但**客户端空回复**（curl exit 52）⇒ 同步长响应 >60s 被连接层截断 |

身份（同一请求两次 run 的 provenance，`GET /api/backtest/{id}/provenance`）：

```
run_spec_hash         78a909cd75f7066f12343a674837f9fa8b2aad56910d78ba4c472aeefe20e963  （两次相同）
dataset_snapshot_hash 0beea293e823a58418b76a29ff2ed2b65f9aabfdf72c2ccae573e7494a599fcf  （两次相同）
params_hash           c734a5077fb7d80a451518d2dcfd7afd54890e2c720089d122087e4961e51da6  （两次相同）
seed 0 | kernel go | engine_version devel | fill_timing next_open | version_hash ""（空）| risk_rules_hash ""（空）
```

**E-V44-2（OOS 报告）能不能产**：能，但当前内容为空。可产路径 = `POST /api/walkforward`
（`purge_embargo` 必填且 `purge+embargo>=1`）取 200 报告，**只认 `leakage_control.oos_status=locked`
且 `oos_valid:true` 的报告**。两个前提：① 票池要足够大且窗口足够长（3 票 × 10 日全 0 成交，
报告里的 `avg_test_sharpe` 等全是 0，不构成样本外绩效）；② 响应必须在 ~60s 内返回，否则同步
连接被截断（实测 73.9s 即丢 body）—— 要么缩小折数，要么走异步。

**E-V44-3（身份冻结与复现）能不能产**：能产一部分。同一请求两次 run 的 `run_spec_hash` /
`dataset_snapshot_hash` / `params_hash` 完全一致，且指标与权益曲线逐位一致 ⇒「同身份 ⇒ 同结果」
可真栈复核。但 **`version_hash` 为空**（sync 车道不记策略版本）⇒ 冻结报告只能覆盖 run_spec 与
数据集身份，**不能**覆盖「策略版本」这一维；champion 七项身份因此仍不齐（这也是 `strategy_identity`
仍报缺席的直接原因之一）。

## 7. 复现命令

```powershell
# 0) 干净同代镜像（不把他人工作区编进镜像）
git worktree add %TEMP%\wt-ev44 63c4b8b
docker build -f %TEMP%\wt-ev44\Dockerfile.service -t tellurion-core:ev44 %TEMP%\wt-ev44

# 1) 只重建 analysis 一个容器（覆盖层链：根 compose → 隔离测试层 → 他人 next 层 → 本单 ev44 层）
docker compose -p tellurion-next -f docker-compose.yml `
  -f deploy/compose/isolated-test.override.yml `
  -f %TEMP%\tellurion-next.override.yml -f %TEMP%\ev44.override.yml `
  up -d --no-deps --force-recreate analysis-service

# 2) 五要素观测
curl http://127.0.0.1:8085/readyz
docker exec tellurion-next-data-service-1 sh -c "find / -maxdepth 5 -name '*.parquet'"
docker exec tellurion-next-pg-1 psql -U postgres -d tellurion -Atc "select extname||':'||extversion from pg_extension"
curl http://127.0.0.1:8085/api/datasets/0beea293e823a58418b76a29ff2ed2b65f9aabfdf72c2ccae573e7494a599fcf
curl -X POST http://127.0.0.1:8085/api/backtest -H 'Content-Type: application/json' --data-binary '@bt_kernel.json'
curl -X POST http://127.0.0.1:8085/api/execution/orders -H 'Content-Type: application/json' --data-binary '@order1.json'
curl http://127.0.0.1:8085/api/risk/breaker
curl -X POST http://127.0.0.1:8085/api/walkforward -H 'Content-Type: application/json' --data-binary '@wf2.json'
```

## 8. 与登记面的关系

`cmd/analysis/champion_evidence.go` 的 `v1Elements()` 按本文件结论更新：五要素逐项带本文件章节坐标；
`event_engine` 由 `present` 下调为 `absent`（真栈不可达）；`risk_firewall` 保留 `present` 但坐标改指
本文件 §5，并把「四道门未被评估」写进结论。`v1_elements` 聚合仍为 `absent`（缺 4 项）。
