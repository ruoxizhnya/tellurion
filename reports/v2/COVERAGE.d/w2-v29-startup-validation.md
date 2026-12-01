# W2 V29 启动校验与可读错误 · core 登记

- 会话/任务：`CORE-V2-E-V29-2-ERRORS`（E-V29-2 的 core 腿）
- 登记日：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 `I-V29.P3` / `I-V29.P6`（行 661/664）、§3 验收矩阵 `E-V29-2`（行 1057）
- 分工：**`E-V29-2` 的 core 腿由本单交付，agent 腿已由 tellurion-agent 交付**（同一四要素口径；core 侧不 import agent 的包）

## [T] 单测证据

- `E-V29-2` — 启动校验 fail-fast + 可读错误（`pkg/strategy`）：
  - `TestFailFast`：非法表达式 / 缺必填参数 / 未声明 / 类型不符 / 越界在**执行前**（纯函数，零 Provider）拒绝，`errors.Is` 可按场景（`ErrInvalidExpression`、`ErrMissingParameter`、`ErrUnknownParameter`、`ErrParameterType`、`ErrParameterRange`）与归属方（`ErrUserInput`、`ErrStrategyDefinition`、`ErrPlatformConfig`、`ErrUpstreamService`）分类；聚合入口一次报全 4 条问题。
  - `TestReadableError` / `TestReadableError_ParameterFamilies`：错误文本必须含 `[归属方]`、字段名（`strategy_params.<key>` / `signal.expression`）、表达式位置（`offset N`）、`修法：` 与具体改法，逐条断言。
  - `TestReadableError_ConstructorRejectsVagueMessages`：构造期拒绝「参数错误 / 执行失败 / error」等笼统文案，返回 `*ErrorSpecError`（`errors.Is(err, ErrErrorSpecInvalid)`），不包装成结构化错误放行。
  - `TestFailFast_ConstructionPath`（外部测试包）：`expression.NewSignalGenerator` / `NewExpressionStrategy` 在构造期即失败，不返回可运行实例。
  - 破坏验证留痕：`reports/v2/E-V29-2/mutation.log`（解析失败分支改回 `fmt.Errorf("invalid expression")` ⇒ 4 个用例红；逐字节还原后回绿，SHA256 一致）。
