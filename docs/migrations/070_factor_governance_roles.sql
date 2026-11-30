-- Migration 070: 因子治理角色与有限期例外（V2.0 W3 / I-V13.P6，ADR-045 D6）
--
-- 三角色：提出（proposed_by）/ 验证（validated_by）/ 批准（approved_by）。
-- 三个人必须是三个不同的人；同人兼任只有在登记了**有限期**例外时放行
-- （exception_expires_at + exception_reason），到期即失效。
--
-- 落点选择：角色是「这一版登记」的属性，随行存（不另开角色表）——否则每个
-- 读取点都要 join，且容易出现「登记行在、角色行丢」的半截记录。
--
-- 存量回填：旧行没有提出人，用 registrar 回填（登记人即提出人，唯一有据可依
-- 的映射）；验证/批准人留空——旧系统没有这两步，不伪造。
--
-- 权威 DDL 在 pkg/storage/factor_lifecycle.go 的 FactorGovernanceRolesSchemaDDL
-- （本仓唯一执行路径）；本文件是变更记录，两者必须一致。

DO $$
BEGIN
    ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS proposed_by TEXT NOT NULL DEFAULT '';
    ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS validated_by TEXT NOT NULL DEFAULT '';
    ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS approved_by TEXT NOT NULL DEFAULT '';
    ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS exception_expires_at TIMESTAMPTZ;
    ALTER TABLE factor_registrations ADD COLUMN IF NOT EXISTS exception_reason TEXT NOT NULL DEFAULT '';
    UPDATE factor_registrations SET proposed_by = registrar WHERE btrim(proposed_by) = '';

    ALTER TABLE factor_registrations DROP CONSTRAINT IF EXISTS factor_registrations_roles_separated;
    ALTER TABLE factor_registrations ADD CONSTRAINT factor_registrations_roles_separated CHECK (
        btrim(proposed_by) <> ''
        AND (validated_by = '' OR validated_by <> proposed_by OR exception_expires_at IS NOT NULL)
        AND (approved_by = '' OR approved_by <> proposed_by OR exception_expires_at IS NOT NULL)
        AND (approved_by = '' OR validated_by = '' OR approved_by <> validated_by OR exception_expires_at IS NOT NULL)
        AND (exception_expires_at IS NULL OR btrim(exception_reason) <> '')
    );
END $$;
