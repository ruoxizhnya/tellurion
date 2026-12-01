package storage

// V2.0 W3 的两张治理/安全审计表（SPEC-R-01：建表 DDL 的唯一落点）。
//
// 模块侧（`internal/champion`、`pkg/sandbox`）只持有这两个数组的**别名**，
// 不再自带 DDL 文本；建表语句随 `migrationStatements()` 一起执行，与
// audit.message_log / quant.strategy_state 的纳管方式一致。
//
// 两张表都只追加：UPDATE / DELETE / TRUNCATE 由触发器拒绝。冻结日志另带哈希链
// （seq + prev_hash + row_hash），审计表带四要素非空 CHECK（Go 侧另有一次校验）。

// ChampionFreezeLogSchemaDDL 是 Migration 074 的 V1 冻结事件日志
// （I-V44.P6 / E-V44-3）。
//
//	seq/prev_hash/row_hash —— 哈希链，读时逐行重算，链断即「状态不可判定」；
//	kind                   —— freeze / unfreeze，解冻行必须带审计三件套。
var ChampionFreezeLogSchemaDDL = []string{
	`CREATE SCHEMA IF NOT EXISTS champion`,
	`CREATE TABLE IF NOT EXISTS champion.v1_freeze_log (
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
	)`,
	// 可重放：老库若有过半成品表，缺列补齐（不改已有列的类型/默认值）。
	`DO $$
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
	END $$`,
	`CREATE UNIQUE INDEX IF NOT EXISTS v1_freeze_log_seq_key ON champion.v1_freeze_log (seq)`,
	`CREATE OR REPLACE FUNCTION champion.v1_freeze_log_append_only() RETURNS trigger AS $$
	BEGIN
		RAISE EXCEPTION 'champion.v1_freeze_log is append-only: % is not allowed', TG_OP;
	END;
	$$ LANGUAGE plpgsql`,
	`DO $$
	BEGIN
		DROP TRIGGER IF EXISTS v1_freeze_log_no_update_delete ON champion.v1_freeze_log;
		CREATE TRIGGER v1_freeze_log_no_update_delete
			BEFORE UPDATE OR DELETE ON champion.v1_freeze_log
			FOR EACH ROW EXECUTE FUNCTION champion.v1_freeze_log_append_only();
		DROP TRIGGER IF EXISTS v1_freeze_log_no_truncate ON champion.v1_freeze_log;
		CREATE TRIGGER v1_freeze_log_no_truncate
			BEFORE TRUNCATE ON champion.v1_freeze_log
			FOR EACH STATEMENT EXECUTE FUNCTION champion.v1_freeze_log_append_only();
	END $$`,
}

// SandboxPITAuditLogSchemaDDL 是 Migration 075 的沙箱 PIT 越权审计表
// （I-V30.P6）。
//
// 四要素非空由库级 CHECK 兜底：即使绕过 Go 直接 INSERT，空 caller /
// context_id / source / path 也写不进来。
var SandboxPITAuditLogSchemaDDL = []string{
	`CREATE SCHEMA IF NOT EXISTS sandbox`,
	`CREATE TABLE IF NOT EXISTS sandbox.pit_audit_log (
		id          BIGSERIAL PRIMARY KEY,
		caller      TEXT NOT NULL,
		context_id  TEXT NOT NULL,
		source      TEXT NOT NULL,
		as_of       TIMESTAMPTZ NOT NULL,
		path        TEXT NOT NULL,
		detail      TEXT NOT NULL DEFAULT '',
		rejected_at TIMESTAMPTZ NOT NULL,
		recorded_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
	`DO $$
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
	END $$`,
	`CREATE INDEX IF NOT EXISTS pit_audit_context_idx ON sandbox.pit_audit_log (context_id, rejected_at)`,
	`CREATE OR REPLACE FUNCTION sandbox.pit_audit_log_append_only() RETURNS trigger AS $$
	BEGIN
		RAISE EXCEPTION 'sandbox.pit_audit_log is append-only: % is not allowed', TG_OP;
	END;
	$$ LANGUAGE plpgsql`,
	`DO $$
	BEGIN
		DROP TRIGGER IF EXISTS pit_audit_no_update_delete ON sandbox.pit_audit_log;
		CREATE TRIGGER pit_audit_no_update_delete
			BEFORE UPDATE OR DELETE ON sandbox.pit_audit_log
			FOR EACH ROW EXECUTE FUNCTION sandbox.pit_audit_log_append_only();
		DROP TRIGGER IF EXISTS pit_audit_no_truncate ON sandbox.pit_audit_log;
		CREATE TRIGGER pit_audit_no_truncate
			BEFORE TRUNCATE ON sandbox.pit_audit_log
			FOR EACH STATEMENT EXECUTE FUNCTION sandbox.pit_audit_log_append_only();
	END $$`,
}
