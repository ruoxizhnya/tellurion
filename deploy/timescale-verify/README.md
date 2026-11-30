# TimescaleDB 钉版本验证容器（W1-02）

给 `E-V04-3`（宽表 boot）/ `E-V44-1`（V1 宽表腿）的 `[Q]` 证据提供一台**真** TimescaleDB：
`pg_extension` / `hypertables` / `EXPLAIN`（含 chunk exclusion）只能在装了扩展的实例上取证，
宿主原生 PG16 没有扩展，在它上面跑出来的 `EXPLAIN` 不能当证据（ADR-047 D1/D7）。

## 三条边界（逐字，勿淡化）

1. **本地验证用、不是生产拓扑** —— 单节点、明文口令、无备份、无 TLS、无高可用；
   任何"生产怎么接 TimescaleDB"的问题都不以本目录为准。
2. **只供 V2 证据采集** —— 不接受业务流量，不允许被 data / core / risk 的运行时配置默认指向；
   DSN 只以环境变量 `TIMESCALE_VERIFY_DSN` 的形式**临时**注入验证命令。
3. **宿主原生 PG16 不改** —— `127.0.0.1:5432`（Windows 服务 `postgresql-x64-16`）保持原样：
   不装扩展、不改数据目录、不改 `postgresql.conf`。本目录与它没有任何共享资源。

## 隔离口径（与 `tellurion-next` 完全不共用）

| 资源 | 本实例 | 隔壁（**不许碰**） |
|---|---|---|
| compose project | `tellurion-timescale` | `tellurion-next`、`tellurion-realauth` |
| 容器 | `tellurion-timescale-verify` | `tellurion-next-pg-1`、`tellurion-realauth-pg-1` |
| 宿主端口 | 只 `127.0.0.1:15433` | `15432`（next）、`55432`（realauth）、`5432`（宿主 PG16） |
| 卷 | `tellurion-timescale_verify-pgdata` | `tellurion-next_next-pgdata` 等 |
| 网络 | `tellurion-timescale_default` | `tellurion-next_default` |

镜像 tag 与 `RepoDigest` 钉在 [pin.txt](pin.txt)：**第 2 行就是** `docker inspect --format '{{index .RepoDigests 0}}'`
的原样输出，用于逐字节自证"跑的就是钉子上的那个镜像"。

## 用法

```sh
tools/verify-timescale.sh          # 起栈 + 等 healthy + 逐条断言 + 跑 smoke.sql + 打印 DSN
tools/verify-timescale.sh --check  # 栈已在跑时只复跑断言与冒烟
tools/verify-timescale.sh --down   # 停栈（不删卷）
```

脚本成功后会打印：

```sh
export TIMESCALE_VERIFY_DSN=postgres://postgres:postgres@127.0.0.1:15433/postgres?sslmode=disable
```

## 它能证明什么（`smoke.sql`）

[smoke.sql](smoke.sql) 在独立 schema `verify` 里做一次完整链路，**可复跑**：

1. `create_hypertable` 建成 hypertable；
2. 写入 10 天 × 每分钟的数据（14400 行 / 10 个日 chunk）；
3. `EXPLAIN (ANALYZE, BUFFERS)` 一个 1 小时窗口，计划里出现 `Chunks excluded`；
4. 打印 `pg_extension` / `hypertables` / chunk 数 / 行数抽样。

它**不是** D-02 的生产 DDL：`market.*` 的表语句归 data 仓 `internal/timescale/ddl.go`，
本文件只证明"载体能力可用"，不预占生产设计。

## 它不负责什么

- 不建 `market.*` 生产表、不写 `migrations/0002_*` —— 那是 D-02；
- 不产出 `reports/v2/E-V04-3/`、`reports/v2/E-V44-1/` 的证据文件 —— 那是 D-02 / D-21 / D-22，
  本目录只提供能取证的那台实例；
- 不接进 `tellurion-next_default`，也不被任何 compose profile 自动拉起（`deploy/compose/*.override.yml`
  与根 `docker-compose.yml` 均未引用本目录）。

## 升级镜像

换 tag = 改 `docker-compose.yml` 的 `image` + 重记 `pin.txt`（第 1 行 tag、第 2 行 digest、
`timescaledb-version` 行），三者不一致时 `tools/verify-timescale.sh` 会直接失败。
不允许出现 `latest` 或浮动 tag：证据可复现性依赖钉死 digest。

## 排障

- **`bind: address already in use` 且在 15433** —— 有别的东西占了 15433，先 `docker ps` 查清再动，
  禁止改成 15432（那是 `tellurion-next` 的）。
- **容器起不来 / 一直 `unhealthy`** —— `docker compose -f deploy/timescale-verify/docker-compose.yml logs timescale`；
  常见原因：镜像未拉完、卷被占。**不要**用 `down -v` 清卷来"修"，那会丢掉别处正在用的证据数据；
  真要重置本目录的卷，用 `docker volume rm tellurion-timescale_verify-pgdata`（只删本实例的）。
- **停栈后验宿主 PG16** —— `psql -h 127.0.0.1 -p 5432 -U postgres -c "select 1"` 应照常成功；
  本实例只监听 15433，不接管 5432。
