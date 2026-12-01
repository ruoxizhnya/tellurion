-- Migration 073: 审计动作列宽修正（V2.0 W3 / I-V13.P6）
--
-- 缺陷现场：Migration 069 把 factor_registration_audit.action 的 CHECK 扩到
-- register / rollback / transition / transition_rejected，但该列从 Migration
-- 053 起就是 VARCHAR(16)。`transition_rejected` 有 19 个字符——CHECK 放行、
-- 物理上存不下，任何一次「被拒留痕」都撞 SQLSTATE 22001。
--
-- 为什么直到 I-V13.P6 才暴露：此前库侧没有 validated/approved 的签核写入口，
-- 也就没有「合法地被拒」的路径能触发这条留痕。补上写入口后在真库上实测暴露
-- （pkg/storage/factor_lifecycle_test.go 的拒绝腿）。
--
-- 变更：只放宽列类型，不动取值语义，CHECK 保持不变。
--
-- 权威 DDL 在 pkg/storage/factor_lifecycle.go 的 FactorAuditActionWidthDDL
-- （本仓唯一执行路径）；本文件是变更记录。

ALTER TABLE factor_registration_audit ALTER COLUMN action TYPE TEXT;
