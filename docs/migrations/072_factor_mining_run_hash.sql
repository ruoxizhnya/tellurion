-- Migration 072: 挖掘留痕的运行指纹（V2.0 W3 / I-V11.P6）
--
-- 淘汰必须带理由，且理由要挂在一个**具体轮次**上：同一条「样本外不达标」，
-- 在不同规则版本、不同数据快照、不同候选集合下含义不同。run_hash =
-- sha256(规则指纹 | 快照内容指纹 | 升序候选版本哈希)，由流水线每轮算出并回填
-- 到该轮每条留痕（进精验与淘汰同源）。
--
-- 历史行允许为空串（升级前的留痕没有这一列），新行始终写入；一旦写上必须是
-- 完整 sha-256（半截串会让「哪一轮淘汰的」无法核对）。
--
-- 权威 DDL 在 pkg/storage/factor_lifecycle.go 的 FactorRunHashSchemaDDL
-- （本仓唯一执行路径）；本文件是变更记录。

DO $$
BEGIN
    ALTER TABLE factor_mining_records ADD COLUMN IF NOT EXISTS run_hash CHAR(64) NOT NULL DEFAULT '';
    ALTER TABLE factor_mining_records DROP CONSTRAINT IF EXISTS factor_mining_records_run_hash_full;
    ALTER TABLE factor_mining_records ADD CONSTRAINT factor_mining_records_run_hash_full
        CHECK (run_hash = '' OR run_hash ~ '^[0-9a-f]{64}$');
END $$;
