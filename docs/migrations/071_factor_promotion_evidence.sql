-- Migration 071: 因子转正证据包（V2.0 W3 / I-V13.P2，ADR-045 D5）
--
-- approved 迁移必须携带证据包：精验报告、5+1 验证、样本外指标、数据快照身份、
-- 定义/表达式 hash（审批人记在 070 的 approved_by 上，不重复）。
--
-- 账本只存**引用与哈希**：promotion_evidence 是一列 JSONB，装的是
-- orchestration 证据坐标 + 两个 64 位 sha-256（dataset_snapshot_hash、
-- definition_hash），报告正文不进 core。
--
-- DB 兜底：status='approved' 必须有证据包——「证据缺失也批了」这类行连
-- 直接 INSERT 都进不来。历史 production 行（070 之前映射自旧 active）不在此
-- 列：那是升级前的既成事实，不回填伪造证据。
--
-- 权威 DDL 在 pkg/storage/factor_lifecycle.go 的
-- FactorPromotionEvidenceSchemaDDL（本仓唯一执行路径）；本文件是变更记录。

DO $$
BEGIN
    ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS promotion_evidence JSONB;
    ALTER TABLE factor_registrations DROP CONSTRAINT IF EXISTS factor_registrations_approved_evidence;
    ALTER TABLE factor_registrations ADD CONSTRAINT factor_registrations_approved_evidence
        CHECK (status <> 'approved' OR promotion_evidence IS NOT NULL);
END $$;
