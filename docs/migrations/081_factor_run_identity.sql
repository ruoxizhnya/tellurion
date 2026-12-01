-- Migration 081: 登记面的 run 身份（V2.0 W5 / I-V43.P1 B5）
--
-- `strategy_identity` 这一类的真来源。晋级闸门要求身份七项，而登记面此前只有
-- 「定义名 + 版本哈希 + 状态」，于是闸门永远只能说「缺 strategy_identity」。
-- 本迁移把「这一版是在哪一次 run 上被证明的」落成可回读的登记项：
--
--   run_spec_hash            run 的决定性输入指纹（由 run 自己的 spec 派生）
--   dataset_snapshot_hash    数据集合身份（六分量，随 run 记录）
--   data_version             数据版本（1d:<水位>+n=<行数>#c=<指纹>）
--   seed                     显式随机源；NULL = 没给（≠ 0）
--   comparison_segment       比较窗口段别（train / test）
--   comparison_start_date    窗口起（YYYY-MM-DD）
--   comparison_end_date      窗口止（YYYY-MM-DD）
--   comparison_commission_rate / comparison_slippage_rate  成本口径（随 spec 派生）
--
-- 语义是**全有全无**：存量行整块为空/NULL（没绑定 run，读面如实报缺席），
-- 新行必须处处填满。DB 兜底约束 factor_registrations_run_identity_all_or_none
-- 让「登记了但字段空」这种半截身份连绕过写入路径的 INSERT 都进不来。
--
-- 权威 DDL 在 pkg/storage/factor_run_identity.go 的 FactorRunIdentitySchemaDDL
-- （本仓唯一执行路径）；本文件是变更记录。

DO $$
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
END $$;
