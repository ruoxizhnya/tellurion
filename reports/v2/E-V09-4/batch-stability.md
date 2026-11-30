# E-V09-4 批量生成稳定性与成本证据

- 任务：`CORE-V2-W2-EXPRESSION-DSL`（W2 第二批，I-V09 收口项）
- 日期：2026-12-02
- 环境：Windows / Go（本仓 CI 同款 `go test`），单进程
- 判据命令：`go test ./pkg/expression -run TestBatchGeneration -v`
- 判据（设计 §3 E-V09-4 + vision §V-09）：批量可重放、可中断、无跨候选
  状态泄漏；耗时随候选数近似线性（失败条件 = 泄漏或非线性，不是绝对毫秒）

## 批次构成

固定文法生成 **2232** 条确定性候选（解析 + 闸门 + 默认配额 + ExpressionHash，
不绑数据）：

- 窗口算子 × 字段 × 窗口：8 op × 9 field × 5 window = 360
- 两两差分、`cs_rank`、`x - cs_rank(x)`、`abs`、`neg`：360 × 5 = 1800
- 字段比率 `a / (b + 1)`：72

「数千条」下限在测试里硬断言 2000。

## 实测结果

| 维度 | 结果 | 结论 |
| --- | --- | --- |
| 全批编译 | 2232/2232 成功 | 无假合法候选进入批次 |
| 全批耗时 | 70.8 ms（31.7 µs/条） | 单条成本可控 |
| 重放（同批次再跑） | 2232 条哈希逐条一致 | 可重放 |
| 奇偶交错批 vs 整批 | 2232 条哈希逐条一致 | 无跨候选状态泄漏 |
| 预算中断 | 预算 1s、模拟时钟 600ms/轮 → 在第 1 条后中断（`LimitError{time}`） | 可中断 |
| 中断续跑 | 从 `resumeAt=1` 续跑，拼接后与整批逐条一致 | 可续跑 |
| 前后半批均耗 | 28.4 µs/条 vs 32.6 µs/条（1.15×，门槛 5×） | 未见非线性膨胀 |

## 复现

```
$ go test ./pkg/expression -run TestBatchGeneration -count=1 -v
=== RUN   TestBatchGeneration
    batch_generation_test.go:101: 批次 2232 条，编译耗时 70.7802ms（31.7 µs/条）
    batch_generation_test.go:180: 前半批均耗 28.4 µs/条，后半批均耗 32.6 µs/条
--- PASS: TestBatchGeneration (0.39s)
PASS
ok  	tellurion/pkg/expression
```

## 边界说明

- 本证据只覆盖**编译期**成本（解析/闸门/配额/哈希）；海选的**求值**成本与
  截面规模由 V-11 的批次证据覆盖（W3），不在本项冒充。
- 时间数字是单机样本，用于「是否非线性」的判断，不作为 SLA。
- 破坏验证（哈希非确定 → 重放红）见 `reports/v2/E-V09-4/mutation.log`。
