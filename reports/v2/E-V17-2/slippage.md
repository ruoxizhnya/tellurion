# E-V17-2 · 逐笔滑点分解与账本查询（I-V17.P3 / P5）

- 生成方式：`go test ./pkg/ledger -run "TestSlippageDecomposition|TestQuery" -count=1 -v` 的真实输出
  （下方数字取自测试日志 `t.Logf`，不是手写期望值）。
- 归属：ADR-048 D4 —— 逐笔分解归 core 权威账本；按标的/时段/算法/规模的**图表聚合**
  归 analytics 仓的 TCA（V-37），本仓不做第二份聚合实现。
- 失败语义（设计 §1 V-17）：「数据不足标「不可判定」」，禁止用 0 冒充缺失。

## 1. 分解口径

| 项 | 公式 | 缺失时 |
|---|---|---|
| total | `sign(side) × (fill − arrival) / arrival × 1e4` | `arrival` 未覆盖 ⇒ **整条不可判定**（`ErrArrivalUncovered`） |
| timing | `sign(side) × (benchmark − arrival) / arrival × 1e4` | benchmark 未覆盖 ⇒ timing 与残差不可判定 |
| impact | 模型预测冲击（bps，来自 `pkg/marketimpact` 校准参数） | 模型未校准 ⇒ impact 与残差不可判定 |
| residual | `total − timing − impact` | 上式任一缺失 ⇒ 不可判定 |
| fee | `fee / (fill × qty) × 1e4` | 费用必填（≥ 0） |

方向取号：买单涨了是成本（正），卖单跌了才是成本（正）。

## 2. 实测样例（真实输出）

```
买入样例：arrival=10.00 fill=10.05 benchmark=10.02 | total=50.00bps timing=20.00bps
          impact=15.00bps residual=15.00bps fee=31.00bps
```

- 输入：买 1000 股，arrival 10.00，benchmark 10.02，成交 10.05，模型冲击 15bps，费用 31.15 元。
- 校验：`timing 20 + impact 15 + residual 15 = total 50` bps；fee 独立成项（≈31.00bps，
  即 31.15 / 10050 × 1e4）。
- 卖侧验算（同一组 bps 结构）：`arrival 10.00 / benchmark 9.99 / fill 9.97` ⇒
  `total 30bps, timing 10bps, impact 15bps, residual 5bps`；卖到 10.02（高于 arrival）
  ⇒ `total −20bps`（负成本）。

## 3. 不可判定分支（实测）

| 场景 | 结果 |
|---|---|
| `arrival` 未覆盖（决策时点无 bar） | 返回 `ErrArrivalUncovered`，不产出任何 bps |
| benchmark 未覆盖（无当日 VWAP） | `total` 与 `fee` 仍给出；`Undetermined = [timing, residual]` |
| 模型冲击未覆盖（参数未校准） | `Undetermined = [impact, residual]`；不把 impact 当 0 算 |

## 4. 账本查询（I-V17.P5 实测）

`TestQuery` 在 3 笔成交（2 标的、3 种算法分组、跨 2 个交易日）上的真实输出：

```
全量：fills=3 qty=33000 notional=633050.00 fee=251.15 slip_avg=50.00bps
      slip_count=2 undetermined=1
```

| 切片 | 实测 |
|---|---|
| 按标的 | `000001.SZ` 1 笔；`600000.SH` 2 笔（其中 1 笔 arrival 未覆盖） |
| 按算法 | `""`（无算法单）1 笔、`twap` 1 笔、`vwap` 1 笔 |
| 按规模（成交额分档） | small 2 笔、mid 0 笔、large 1 笔 |
| 平均滑点 | 50.00bps（**仅** 2 笔可算；第 3 笔计入 `undetermined=1`，不参与均值） |
| 超预算降级 | `Degraded=true`，给出 2 个交易日的日聚合；**不宣称**滑点（`Known=false`，全部计入 undetermined） |
| 保留策略 | `KeepDays=1` 时 12-01 的 2 笔进 Archive、12-02 的 1 笔留 Hot；账本记录数不变（只分类不删除）；`KeepDays<=0` 与零时刻 `now` 均拒绝 |

## 5. 本轮未覆盖的范围（如实登记）

- **analytics 侧 TCA 聚合与报告**（`I-V37.*`）：不在本会话仓范围（core-only），
  由 `tellurion-analytics` 消费本仓 `pkg/ledger` 的分解结果后产出。
- **Parquet 日聚合腿**（`I-V17.P2` 的外部消费方）：按设计是 data 仓
  `internal/lake` 以文件协议消费 JSONL/日聚合，core 侧只承担
  「日聚合 + 差异比对」（`AggregateDaily` / `DiffAggregates`，见 `TestDualAudit`）。
- **`I-V17.P4`（broker 对账）**：落点在 broker 仓，本会话不动。

## 6. 门禁

```
$ go test ./pkg/ledger -run "TestSlippageDecomposition|TestQuery" -count=1   → exit 0
$ go test ./internal/repoguard -run TestV2Evidence -count=1                  → exit 0
```
