-- tools/ci/reset_e2e_anchors.sql
--
-- 只对**隔离栈**的库执行（make e2e 用 E2E_DATABASE_DSN 指向它），绝不指向
-- 部署库 / 开发库 —— 执行前 make e2e 会在 E2E_DATABASE_DSN 为空时拒绝运行。
--
-- 背景（TP-G0-02 的 B 条红）：`backtest_adjustment_anchors` 是 qfq 复权基准
-- 快照（pkg/storage/postgres.go 的 Migration 018，首写者胜）。一个 symbol 在
-- 某回测区间起点首次被取到时冻结基准；之后若行情被修正 / 补行，重跑时当前
-- 序列的 digest 与冻结基准不符，`ErrAdjustmentDrift` 的 fail-closed 守卫
-- （pkg/backtest/adjustment_snapshot.go）就会拒绝 —— 这是**数据变更的可见性**，
-- 不该被关掉。本脚本只做运维的标准重置动作：清掉 e2e 窗口用到的那个 symbol
-- 的冻结基准，下一次 run 会以区间首根 bar 重新冻结，从而对齐当前数据。
--
-- 不动 market.* 行情行、不改守卫行为：数据被修订这件事本身要保留可见性。
-- 若清锚点后 e2e 仍红 ⇒ 判产品 / 数据缺陷，保留红并转人审，不降级。

DELETE FROM public.backtest_adjustment_anchors WHERE symbol = '600000.SH';
