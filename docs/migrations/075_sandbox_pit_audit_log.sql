-- Migration 075: 沙箱 PIT 越权审计（V2.0 W3 / I-V30.P6）
--
-- 为什么需要它：`pkg/sandbox` 的越权拒绝（自带时间戳、超长窗口、context 探数据源、
-- 能力面断言）只在内存里留 `AuditSink` 接口，重启即丢 —— 按本轮口径「拒了但没留痕」
-- 等于没拒。本迁移把审计落到一张**只追加**的库表。
--
-- 三条约束写进库而不是写在文档里：
--   1. 四要素非空由 CHECK 兜底：即使绕过 Go 直接 INSERT，空 caller/context_id/
--      source/path 也写不进来（Go 侧另有一次校验，且不补默认值）；
--   2. 只追加：UPDATE / DELETE / TRUNCATE 由触发器拒绝，纠正只能再追加一条；
--   3. 按 (context_id, rejected_at) 建索引：复盘按一次回放的上下文取全部越权尝试。
--
-- 变更：新增 sandbox schema + sandbox.pit_audit_log + 追加专用触发器。
-- 可重放：CREATE ... IF NOT EXISTS / ADD COLUMN IF NOT EXISTS / DO 块重建约束与触发器。
--
-- 权威 DDL 在 pkg/sandbox/audit_pg.go 的 PITAuditLogDDL
-- （本仓唯一执行路径，测试经 EnsurePITAuditLogSchema 应用）；本文件是变更记录。

CREATE SCHEMA IF NOT EXISTS sandbox;

CREATE TABLE IF NOT EXISTS sandbox.pit_audit_log (
	id          BIGSERIAL PRIMARY KEY,
	caller      TEXT NOT NULL,
	context_id  TEXT NOT NULL,
	source      TEXT NOT NULL,
	as_of       TIMESTAMPTZ NOT NULL,
	path        TEXT NOT NULL,
	detail      TEXT NOT NULL DEFAULT '',
	rejected_at TIMESTAMPTZ NOT NULL,
	recorded_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

DO $$
BEGIN
	ALTER TABLE sandbox.pit_audit_log ADD COLUMN IF NOT EXISTS caller TEXT;
	ALTER TABLE sandbox.pit_audit_log ADD COLUMN IF NOT EXISTS context_id TEXT;
	ALTER TABLE sandbox.pit_audit_log ADD COLUMN IF NOT EXISTS source TEXT;
	ALTER TABLE sandbox.pit_audit_log ADD COLUMN IF NOT EXISTS as_of TIMESTAMPTZ;
	ALTER TABLE sandbox.pit_audit_log ADD COLUMN IF NOT EXISTS path TEXT;
	ALTER TABLE sandbox.pit_audit_log ADD COLUMN IF NOT EXISTS detail TEXT NOT NULL DEFAULT '';
	ALTER TABLE sandbox.pit_audit_log ADD COLUMN IF NOT EXISTS rejected_at TIMESTAMPTZ;
	ALTER TABLE sandbox.pit_audit_log ADD COLUMN IF NOT EXISTS recorded_at TIMESTAMPTZ NOT NULL DEFAULT now();

	ALTER TABLE sandbox.pit_audit_log DROP CONSTRAINT IF EXISTS pit_audit_caller_present;
	ALTER TABLE sandbox.pit_audit_log ADD CONSTRAINT pit_audit_caller_present
		CHECK (btrim(caller) <> '');
	ALTER TABLE sandbox.pit_audit_log DROP CONSTRAINT IF EXISTS pit_audit_context_present;
	ALTER TABLE sandbox.pit_audit_log ADD CONSTRAINT pit_audit_context_present
		CHECK (btrim(context_id) <> '');
	ALTER TABLE sandbox.pit_audit_log DROP CONSTRAINT IF EXISTS pit_audit_source_present;
	ALTER TABLE sandbox.pit_audit_log ADD CONSTRAINT pit_audit_source_present
		CHECK (btrim(source) <> '');
	ALTER TABLE sandbox.pit_audit_log DROP CONSTRAINT IF EXISTS pit_audit_path_present;
	ALTER TABLE sandbox.pit_audit_log ADD CONSTRAINT pit_audit_path_present
		CHECK (btrim(path) <> '');
END $$;

CREATE INDEX IF NOT EXISTS pit_audit_context_idx ON sandbox.pit_audit_log (context_id, rejected_at);

CREATE OR REPLACE FUNCTION sandbox.pit_audit_log_append_only() RETURNS trigger AS $$
BEGIN
	RAISE EXCEPTION 'sandbox.pit_audit_log is append-only: % is not allowed', TG_OP;
END;
$$ LANGUAGE plpgsql;

DO $$
BEGIN
	DROP TRIGGER IF EXISTS pit_audit_no_update_delete ON sandbox.pit_audit_log;
	CREATE TRIGGER pit_audit_no_update_delete
		BEFORE UPDATE OR DELETE ON sandbox.pit_audit_log
		FOR EACH ROW EXECUTE FUNCTION sandbox.pit_audit_log_append_only();
	DROP TRIGGER IF EXISTS pit_audit_no_truncate ON sandbox.pit_audit_log;
	CREATE TRIGGER pit_audit_no_truncate
		BEFORE TRUNCATE ON sandbox.pit_audit_log
		FOR EACH STATEMENT EXECUTE FUNCTION sandbox.pit_audit_log_append_only();
END $$;
