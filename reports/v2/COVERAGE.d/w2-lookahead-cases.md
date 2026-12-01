# V2.0 · I-V23.P5 前视反例套件（E-V23-1）· core 仓登记

- 会话/任务：`V2-W2-LOOKAHEAD-CASES`；设计点 `I-V23.P5`，验收 `E-V23-1`
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2 V-23 `I-V23.P5`
  （落点 core:`e2e/v2/lookahead_cases_test.go`，判据 `go test ./e2e/v2 -run TestLookaheadCases -v`）
- 本会话文件域：`e2e/v2/lookahead_cases_test.go` 与本编号的证据目录

## [T] 单测证据

- `E-V23-1` — 前视反例套件 `TestLookaheadCases`（8 条反例，**动态**反证：把决策时点之后才
  存在的数据摆在计算路径手边，判结果里有没有它）：提前财报（可用日前必须 NaN）／宏观（core
  无消费者，改为钉边界：不得出现在决策路径字段目录、目录外字段必须报错而非给 0）／财报修订
  （重述公告前用原值）／复权历史价回写（同一 start 重跑 digest 不一致即拒）／票池名单（未上市
  当日不得成交）／下一根 bar（成交价与日终市值都取决策日）／隔离带样本（窗口放不下
  purge+embargo 时整份报告拒绝，且任何窗口不得先跑）／事后公告名单（`BlacklistPIT` 回灌即报错）。
  判据 `go test ./e2e/v2 -run TestLookaheadCases -v`；
  §3 归类为 X，判据落在 `e2e/v2` 单包，按 `[T]` 登记。破坏验证（7 组改坏 → 各自红 → 还原 →
  整条套件复绿，前后 SHA256 逐字节一致）见本编号证据目录的 `mutation.log`；静态前视守卫
  `TestNoFutureAccess` 属于另一条验收编号，归 `internal/repoguard`，本编号不重复认领。
