package storage

// 登记面的 run 身份列（Migration 081 / B5）。
//
// 为什么落在 factor_registrations 行上：身份是**这一版登记**的属性
// （这一版是在哪一次 run 上被证明的），随版本一起回读才有意义；另开一张表
// 就要在每个读取点 join，并且会生出「行在、身份行丢了」的半截记录。
//
// 为什么是 9 列而不是一列 JSONB：`seed` 必须可判 NULL（缺 = 没给，≠ 0），
// 窗口段别/起止要能被库层 CHECK 约束；塞进 JSONB 就只能靠 Go 侧自觉。
//
// 存量行：全部列有默认值（seed 为 NULL），因此历史登记仍可读 —— 它们如实
// 就是「没绑定 run」，读面报 `strategy_identity` 缺席，而不是补一份假身份。
//
// DB 兜底是**全有全无**：要么整块为空（未绑定 run），要么处处填满且形状合法。
// 「登记了但字段空」这种半截身份连绕过写入路径的 INSERT 都进不来。
var FactorRunIdentitySchemaDDL = []string{
	`DO $$
	BEGIN
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS run_spec_hash CHAR(64) NOT NULL DEFAULT '';
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS dataset_snapshot_hash CHAR(64) NOT NULL DEFAULT '';
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS data_version TEXT NOT NULL DEFAULT '';
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS seed BIGINT;
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS comparison_segment VARCHAR(8) NOT NULL DEFAULT '';
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS comparison_start_date CHAR(10) NOT NULL DEFAULT '';
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS comparison_end_date CHAR(10) NOT NULL DEFAULT '';
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS comparison_commission_rate DOUBLE PRECISION NOT NULL DEFAULT 0;
		ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS comparison_slippage_rate DOUBLE PRECISION NOT NULL DEFAULT 0;
		ALTER TABLE factor_registrations DROP CONSTRAINT IF EXISTS factor_registrations_run_identity_all_or_none;
		ALTER TABLE factor_registrations ADD CONSTRAINT factor_registrations_run_identity_all_or_none CHECK (
			(
				run_spec_hash = '' AND dataset_snapshot_hash = '' AND data_version = ''
				AND seed IS NULL AND comparison_segment = ''
				AND comparison_start_date = '' AND comparison_end_date = ''
			) OR (
				run_spec_hash ~ '^[0-9a-f]{64}$'
				AND dataset_snapshot_hash ~ '^[0-9a-f]{64}$'
				AND btrim(data_version) <> ''
				AND seed IS NOT NULL AND seed >= 0
				AND comparison_segment IN ('train', 'test')
				AND comparison_start_date <> '' AND comparison_end_date <> ''
			)
		);
	END $$`,
}
