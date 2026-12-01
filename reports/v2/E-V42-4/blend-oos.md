# E-V42-4 · 混合权重的 OOS 增益（core / I-V42.P3 融合腿）

- 判据：设计 §3 `E-V42-4`（「OOS 增益」，失败态「**无增益仍启用**」）
- 设计点：§V-42 `I-V42.P3`（`pkg/router/blend.go`：先验 + 似然 + 收缩；`go test ./pkg/router -run TestBlend -v`）
- 落点：`pkg/router/{doc.go,blend.go,oos.go,route.go}` + 本目录
- 日期：2026-12-01
- 本轮范围：**只做 P3 融合腿**。`I-V42.P4`（`pkg/risk/manager.go` 后处理顺序）不在本单；`I-V42.P6`
  启用门禁仍按设计保持**不可判**（四条件里的 V2 参数包不存在）。进来之前先看 §4 的边界，
  本条不得被读成「路由已可启用」。

## 1. 结论

在**确定性合成夹具**上，融合权重在评估段相对等权基线的平均收益增益为 **+0.000400 / 期（4bp）**，
判据 `TestBlendOOSGain` 通过；同一夹具把评估段整体放大一千倍后，**权重摘要逐位不变**，
`TestBlendOOSWeightsIgnoreEvalRows` 通过（这是「没偷看未来」的机器证据）。分段重叠、
评估段反转（负增益）、增益低于门槛三种失败态都被 `TestBlendOOSNoGainRejected` /
`TestBlendOOSRejectsOverlap` 判红。

**这不是「混合权重在真实行情上赚钱」的证据**：夹具是合成序列（规则见 §2），它证明的是
**门禁与反偷看结构成立**。真实行情的 OOS 增益要等 P4 接线后用真实数据跑，届时另开产物，
不得拿本报告的 4bp 顶替。

## 2. 数据与分段（报告必须证明的第一件事）

夹具由 `TestBlendOOSGain` 的 `oosFixture()` 生成，**不用随机数**（数字要能被人手算复核）：

```
returns[t] = base + wiggle      # 奇数期取反：t%2==1 ⇒ wiggle 取负
base       = trainBase (t < 120) / evalBase (t ≥ 120)
```

| 策略 | trainBase | evalBase | wiggle |
|---|---|---|---|
| alpha | +0.0020 | +0.0015 | 0.001 |
| beta | +0.0005 | +0.0005 | 0.001 |
| gamma | -0.0010 | -0.0005 | 0.001 |

- 样本数：**200 期**；λ = **0.50**；先验等权（1/3）。
- **训练段（定权重的唯一数据）**：`[0, 120)`，共 **120 期**。
- **评估段（只在拟合之后读一次）**：`[120, 200)`，共 **80 期**。
- **两段不重叠**：`120 > 120` 不成立 ⇒ `OOSSplit.Validate` 放行；代码里是
  `Train.End > Eval.Start ⇒ ErrSegmentsOverlap`（重叠、完全重合两例都判红，见 §3 反证 M3），
  用例里另有 `assert.LessOrEqual(report.Split.Train.End, report.Split.Eval.Start)` 钉住顺序。
- 输入指纹（实跑值）：
  - `train_digest = a2fd1237474f1f4b91b416b25e6128e037d83f234ace08e3ea5443d7a49289db`
  - `eval_digest  = d8220936082cd9a8691446425c49a558d7ff9e73e73fe1405ec536ed25ac74d0`

## 3. 权重与评估（数字来自实跑，不是手写估计）

权重只由**训练段**决定：`w_i = (1-λ)·p̂_i + λ·l̂_i`，`l_i = max(训练段平均收益, 0)`（负均值策略不获得
似然质量，但保留先验那一半）。

| 策略 | 训练段均值 | 似然（正部） | 权重 | 评估段均值 | 对组合评估段均值的贡献 |
|---|---|---|---|---|---|
| alpha | +0.002000 | 0.002000 | **0.566667** | +0.001500 | +0.00085000 |
| beta | +0.000500 | 0.000500 | **0.266667** | +0.000500 | +0.00013333 |
| gamma | -0.001000 | 0.000000 | **0.166667** | -0.000500 | -0.00008333 |

| 指标 | 融合 | 等权基线 | 差（增益） |
|---|---|---|---|
| 评估段平均收益 | **0.00090000** | 0.00050000 | **+0.00040000** |
| 逐期胜率（收益 > 0 的期数占比） | 0.5000 | 0.5000 | 0 |

- `weights_digest = 712549e0a05c36a7e3ca815a63028f086a22b8a6bc26b38d1c35a8bf5b521112`
- 权重合计 `Σweight = 1.0000000000000002`（浮点归一，误差 2 ulp；用例按 1e-12 容差断言）。
- 复算：同一输入连算 50 次摘要一致；**五条策略 200 次乱序输入**摘要仍一致
  （`TestBlendWeightsDeterministic`）。乱序用例的夹具刻意选 `1/3、1/7、1/9、1/11`（再乘 2^-12，
  二进制精确缩放）——它们的和**对加法顺序敏感**，所以「按输入顺序累加」会真的露馅（见 M1）。

### 反证（每刀都在独立 worktree：改坏 → 红 → 逐字节还原 → 绿）

| 刀 | 改坏 | 红在哪 | 结果 |
|---|---|---|---|
| M1 | 去掉 `BlendWeights` 内的字典序排序（权重按输入顺序累加） | `TestBlendWeightsDeterministic/输入顺序不影响权重`、`/输出恒按策略名升序` | exit 1，还原后 exit 0 |
| M2 | 训练段均值改成整段 `mean(s.Returns)`（权重读评估段） | `TestBlendOOSWeightsIgnoreEvalRows`（权重摘要与逐位权重都变） | exit 1，还原后 exit 0 |
| M3 | 去掉 `Train.End > Eval.Start` 的重叠检查 | `TestBlendOOSRejectsOverlap/训练段压进评估段`、`/完全重合` | exit 1，还原后 exit 0 |

逐刀命令、SHA256 前后对照与「逐字节一致」声明见本目录 `mutation.log`。

## 4. 边界与未覆盖（如实登记，不合并声称）

- **P4 后处理顺序腿未做**：`pkg/risk/manager.go` 的「陈旧的预测 → V-35 冷静期 → V-33 边界 →
  V-34 流动性 → V-36 熔断」不在本单（`pkg/risk` 正被 contracts v0.17.0 迁移占用）。E-V42-4 的
  P4 腿必须另开产物，不得用本报告顶替。
- **启用仍不可判**：`I-V42.P6` 的四条件（质量 / 可解释 / 校准 / V2 参数包）里，参数包不存在，
  按设计保持「不可判」。本报告不构成「可以启用路由」的结论。
- **无生产消费者**：`pkg/router` 当前只有用例与报告调用；生产接线（P4/P6）落地后
  `internal/repoguard` 的 `unwiredPackages` 条目会由护栏自己报成陈旧并删除。
- **夹具不是行情**：§2 的序列是合成数据，从未接触真实价格/成交。真实数据的 OOS 增益、
  交易成本、容量与滑点都不在本报告结论范围内。

## 5. 复现

```bash
go test ./pkg/router -run TestBlend -v -count=1        # 融合 + OOS + 反偷看 + 失败态
go test ./pkg/router -run TestRoute -v -count=1        # 权重 → 预算的确定性路由
go test ./internal/repoguard -run TestV2Evidence -v    # 本登记与 mutation.log 的门禁
```
