-- W1-02 · TimescaleDB 验证容器的**能力冒烟**（可复跑）。
--
-- 证明 `E-V04-3` / `E-V44-1` 的 `[Q]` 证据在本实例上**真能跑**：
--   建 hypertable → 写入跨多天数据 → 按时间窗口 `EXPLAIN (ANALYZE, BUFFERS)`
--   的计划里出现 chunk exclusion。
--
-- 这**不是** D-02 的生产 DDL（`market.*` 表语句归 data 仓 `internal/timescale/ddl.go`），
-- 只在独立 schema `verify` 里证明载体能力，避免把验证脚手架当成生产设计。
-- 由 tools/verify-timescale.sh 调用；也可手工
--   docker exec -i tellurion-timescale-verify \
--     psql -U postgres -d postgres -v ON_ERROR_STOP=1 < deploy/timescale-verify/smoke.sql

\set ON_ERROR_STOP on

drop schema if exists verify cascade;
create schema verify;

create table verify.smoke_ticks (
    ts  timestamptz      not null,
    sym text             not null,
    px  double precision not null
);

-- 用 2.x 全版本都有的调用形式（`by_range` 要 2.13+，这里不押注具体次版本）。
select create_hypertable('verify.smoke_ticks', 'ts', chunk_time_interval => interval '1 day');

-- 10 天 × 每分钟 = 14400 行，落到 10 个日 chunk。少于 2 个 chunk 就证不了"排除"。
insert into verify.smoke_ticks (ts, sym, px)
select t, 'SMOKE', 100 + (extract(epoch from t) - extract(epoch from timestamptz '2026-01-01 00:00:00+00')) / 6000
from generate_series(
    timestamptz '2026-01-01 00:00:00+00',
    timestamptz '2026-01-10 23:59:00+00',
    interval '1 minute'
) as t;

analyze verify.smoke_ticks;

-- 证据 1：扩展已装（版本由脚本与 pin.txt 比对，这里只取真值）
select extname, extversion from pg_extension where extname = 'timescaledb';

-- 证据 2：目标表确实是 hypertable
select hypertable_schema, hypertable_name, num_dimensions
from timescaledb_information.hypertables
where hypertable_schema = 'verify';

-- 证据 3：chunk 已拉开（>1 才谈得上排除）
select count(*) as chunk_count from timescaledb_information.chunks
where hypertable_schema = 'verify';

-- 证据 4：按时间窗口查询，**计划期**就剪到只剩目标 chunk（计划里只出现一个 _hyper_*_chunk）
explain (analyze, buffers, costs off, timing off)
select count(*), avg(px) from verify.smoke_ticks
where ts >= timestamptz '2026-01-03 00:00:00+00'
  and ts <  timestamptz '2026-01-03 01:00:00+00';

-- 证据 4b：**运行期**排除。上面的常量条件在计划期就定值了，看不到 `Chunks excluded` 行；
-- 用预备语句 + force_generic_plan 逼出通用计划，计划里才出现
-- `Chunks excluded during startup: N`（N 必须 = chunk 总数 - 1）。
set plan_cache_mode = force_generic_plan;
prepare smoke_window(timestamptz, timestamptz) as
    select count(*), avg(px) from verify.smoke_ticks where ts >= $1 and ts < $2;
explain (analyze, buffers, costs off, timing off)
    execute smoke_window(timestamptz '2026-01-03 00:00:00+00', timestamptz '2026-01-03 01:00:00+00');
deallocate smoke_window;
reset plan_cache_mode;

-- 证据 5：行数抽样（窄窗口只吃到一个 chunk 的行）
select count(*) as rows_total, min(ts) as ts_min, max(ts) as ts_max from verify.smoke_ticks;
