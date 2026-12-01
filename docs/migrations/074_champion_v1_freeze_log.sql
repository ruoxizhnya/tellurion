-- Migration 074: V1 冻结事件日志（V2.0 W3 / I-V44.P6 · E-V44-3）
--
-- 为什么需要它：`internal/champion` 的冻结语义（`V1Freeze`）此前只有事件日志
-- 接口。内存替身一旦被误接线，重启即自然解冻——而那种缺陷只在生产重启时暴露。
-- 本迁移把冻结/解冻动作落成一张**只追加**的库表，冻结状态由同一份日志重建。
--
-- 三条约束写进库而不是写在文档里：
--   1. 只追加：UPDATE / DELETE / TRUNCATE 由触发器拒绝（冻结与解冻都是新行）；
--   2. 可检出篡改：每行带 seq + prev_hash + row_hash（哈希链），读时逐行重算，
--      链断/缺口一律报「状态不可判定」，不回退成「未冻结」、不按最后一行算；
--   3. 无审计解冻进不了状态：解冻行必须带 actor/reason/reference，否则重放拒绝
--      （审计校验在写路径与读路径各做一次，库约束只挡形状）。
--
-- 变更：新增 champion schema + champion.v1_freeze_log + 追加专用触发器。
-- 可重放：CREATE ... IF NOT EXISTS / ADD COLUMN IF NOT EXISTS / DO 块重建约束与触发器。
--
-- 权威 DDL 在 internal/champion/freeze_pg.go 的 FreezeLogSchemaDDL
-- （本仓唯一执行路径，测试经 EnsureFreezeLogSchema 应用）；本文件是变更记录。

CREATE SCHEMA IF NOT EXISTS champion;

CREATE TABLE IF NOT EXISTS champion.v1_freeze_log (
	seq           BIGINT PRIMARY KEY,
	kind          TEXT NOT NULL,
	strategy_id   TEXT NOT NULL,
	identity_hash TEXT NOT NULL,
	actor         TEXT NOT NULL,
	reason        TEXT NOT NULL,
	reference     TEXT NOT NULL DEFAULT '',
	at            TIMESTAMPTZ NOT NULL,
	prev_hash     TEXT NOT NULL,
	row_hash      TEXT NOT NULL,
	recorded_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

DO $$
BEGIN
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS seq BIGINT;
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS kind TEXT;
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS strategy_id TEXT;
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS identity_hash TEXT;
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS actor TEXT;
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS reason TEXT;
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS reference TEXT NOT NULL DEFAULT '';
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS at TIMESTAMPTZ;
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS prev_hash TEXT;
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS row_hash TEXT;
	ALTER TABLE champion.v1_freeze_log ADD COLUMN IF NOT EXISTS recorded_at TIMESTAMPTZ NOT NULL DEFAULT now();
	ALTER TABLE champion.v1_freeze_log DROP CONSTRAINT IF EXISTS v1_freeze_log_kind;
	ALTER TABLE champion.v1_freeze_log ADD CONSTRAINT v1_freeze_log_kind
		CHECK (kind IN ('freeze','unfreeze'));
	ALTER TABLE champion.v1_freeze_log DROP CONSTRAINT IF EXISTS v1_freeze_log_seq_positive;
	ALTER TABLE champion.v1_freeze_log ADD CONSTRAINT v1_freeze_log_seq_positive CHECK (seq > 0);
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS v1_freeze_log_seq_key ON champion.v1_freeze_log (seq);

CREATE OR REPLACE FUNCTION champion.v1_freeze_log_append_only() RETURNS trigger AS $$
BEGIN
	RAISE EXCEPTION 'champion.v1_freeze_log is append-only: % is not allowed', TG_OP;
END;
$$ LANGUAGE plpgsql;

DO $$
BEGIN
	DROP TRIGGER IF EXISTS v1_freeze_log_no_update_delete ON champion.v1_freeze_log;
	CREATE TRIGGER v1_freeze_log_no_update_delete
		BEFORE UPDATE OR DELETE ON champion.v1_freeze_log
		FOR EACH ROW EXECUTE FUNCTION champion.v1_freeze_log_append_only();
	DROP TRIGGER IF EXISTS v1_freeze_log_no_truncate ON champion.v1_freeze_log;
	CREATE TRIGGER v1_freeze_log_no_truncate
		BEFORE TRUNCATE ON champion.v1_freeze_log
		FOR EACH STATEMENT EXECUTE FUNCTION champion.v1_freeze_log_append_only();
END $$;
