-- Migration 069: 因子生命周期六态（V2.0 W3 / I-V13.P1，ADR-045 D2）
--
-- 旧模型只有两个状态：active（登记即生效）/ rolled_back。ADR-045 D2 把因子
-- 版本的生命周期钉成六态 draft → screened → validated → approved →
-- production → retired，rolled_back 是账本上的回滚标记（不是第七个阶段）。
--
-- 变更：
--   1. factor_registrations.status 的 CHECK 扩为七值（六态 + rolled_back）；
--   2. 存量 `active` 映射为 `production`：旧语义「登记即生效、被回测/生产
--      读取」在六态里就是已上线；映射到 approved 等于凭空声称走过证据审批，
--      映射到 draft 会让存量因子突然从计算里消失；
--   3. factor_registration_audit.action 的 CHECK 扩为 register / rollback /
--      transition / transition_rejected —— 生命周期迁移与「被拒绝的迁移」
--      都走同一条审计流（谁/何时/为什么/依据哪份证据）。
--
-- 权威 DDL 在 pkg/storage/factor_lifecycle.go 的 FactorLifecycleSchemaDDL
-- （本仓唯一执行路径）；本文件是变更记录，两者必须一致。

DO $$
BEGIN
    ALTER TABLE factor_registrations DROP CONSTRAINT IF EXISTS factor_registrations_status_known;
    UPDATE factor_registrations SET status = 'production' WHERE status = 'active';
    ALTER TABLE factor_registrations ADD CONSTRAINT factor_registrations_status_known
        CHECK (status IN ('draft', 'screened', 'validated', 'approved', 'production', 'retired', 'rolled_back'));

    ALTER TABLE factor_registration_audit DROP CONSTRAINT IF EXISTS factor_registration_audit_action_known;
    ALTER TABLE factor_registration_audit ADD CONSTRAINT factor_registration_audit_action_known
        CHECK (action IN ('register', 'rollback', 'transition', 'transition_rejected'));
END $$;
