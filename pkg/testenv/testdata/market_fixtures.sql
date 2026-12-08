-- 测试库的「外仓表」形状镜像：**一律建在 `market` schema**。
--
-- 为什么带 schema（2026-12-08 真栈实测后改）：本仓不设 `search_path`，裸表名
-- 会落到 `public`；部署库里 `public.ohlcv_daily_qfq` 是 D4 搬迁留下的空壳
-- （实测 0 行），真数据在 `market.*`。夹具若继续建在 `public`，测试就会在
-- 「应用读 market、夹具写 public」的错位里假绿——`pkg/marketdata` 与
-- `cmd/paperday` 的真栈行为恰好相反（读空表 ⇒ 每天记 data_gap）。
-- 建在 `market` 后，测试与生产走同一条 SQL。
--
-- owner 仍是 `tellurion-data`（`internal/schema/market.go` 单方定义形状），
-- 本文件只是镜像；改那边要同步改这里（两处都写了来源，便于 diff）。
CREATE SCHEMA IF NOT EXISTS market;

CREATE TABLE IF NOT EXISTS market.ohlcv_minute (
    symbol      VARCHAR(20) NOT NULL,
    ts          TIMESTAMPTZ NOT NULL,
    open        DOUBLE PRECISION NOT NULL,
    high        DOUBLE PRECISION NOT NULL,
    low         DOUBLE PRECISION NOT NULL,
    close       DOUBLE PRECISION NOT NULL,
    volume      BIGINT,
    amount      DOUBLE PRECISION,
    source      VARCHAR(32) DEFAULT 'mootdx',
    ingest_time TIMESTAMPTZ DEFAULT NOW(),
    PRIMARY KEY (symbol, ts)
);

CREATE INDEX IF NOT EXISTS idx_ohlcv_minute_symbol_ts ON market.ohlcv_minute (symbol, ts DESC);

CREATE TABLE IF NOT EXISTS market.stock_sector_map (
    symbol      VARCHAR(20) NOT NULL,
    sector_code VARCHAR(32) NOT NULL,
    sector_name VARCHAR(64) NOT NULL,
    source      VARCHAR(32) DEFAULT 'eastmoney',
    ingest_time TIMESTAMPTZ DEFAULT NOW(),
    PRIMARY KEY (symbol, sector_code)
);

CREATE INDEX IF NOT EXISTS idx_ssm_sector ON market.stock_sector_map (sector_code);

CREATE TABLE IF NOT EXISTS market.market_activity (
    id              BIGSERIAL PRIMARY KEY,
    symbol          VARCHAR(20) NOT NULL,
    trade_date      DATE NOT NULL,
    turnover_rate   DOUBLE PRECISION,
    turnover_rate_f DOUBLE PRECISION,
    volume_ratio    DOUBLE PRECISION,
    source          VARCHAR(64) NOT NULL,
    as_of           TIMESTAMPTZ NOT NULL,
    CONSTRAINT market_activity_identity_present CHECK (
        btrim(symbol) <> '' AND btrim(source) <> ''
    ),
    UNIQUE (symbol, trade_date, source)
);

CREATE INDEX IF NOT EXISTS idx_market_activity_trade_date ON market.market_activity (trade_date);

-- 日线：`pkg/marketdata` 的 1d 路由与 `pkg/expression` 的
-- `open/high/low/close/volume/turnover` 可用性探测都读这张表。
-- 形状镜像 tellurion-data:internal/schema/market.go 的 `market.ohlcv_daily_qfq`。
CREATE TABLE IF NOT EXISTS market.ohlcv_daily_qfq (
    symbol      VARCHAR(20) NOT NULL,
    trade_date  DATE NOT NULL,
    open        DOUBLE PRECISION NOT NULL,
    high        DOUBLE PRECISION NOT NULL,
    low         DOUBLE PRECISION NOT NULL,
    close       DOUBLE PRECISION NOT NULL,
    volume      DOUBLE PRECISION NOT NULL,
    turnover    DOUBLE PRECISION DEFAULT 0,
    trade_days  INT DEFAULT 0,
    created_at  TIMESTAMPTZ DEFAULT NOW(),
    PRIMARY KEY (symbol, trade_date)
);

-- 形状镜像 tellurion-data:internal/schema/market.go 的 `market.stocks`
-- （`pkg/storage.ScreenFundamentals` 显式 JOIN 它）。
CREATE TABLE IF NOT EXISTS market.stocks (
    symbol      VARCHAR(20) PRIMARY KEY,
    name        VARCHAR(200) NOT NULL,
    exchange    VARCHAR(20) NOT NULL,
    industry    VARCHAR(100),
    market_cap  DOUBLE PRECISION,
    list_date   DATE,
    delist_date DATE,
    status      VARCHAR(20) DEFAULT 'active',
    created_at  TIMESTAMPTZ DEFAULT NOW(),
    updated_at  TIMESTAMPTZ DEFAULT NOW()
);
