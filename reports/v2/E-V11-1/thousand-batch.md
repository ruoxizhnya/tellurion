# E-V11-1 · 千条批量本（海选单轮吞吐）

- 任务：I-V11.P5「量本：千条批耗时 / 内存」（core `pkg/mining/cost.go`）
- 判据（设计 §3）：千条批在预算内跑完；量测口径自洽（三分类合计 = 候选数、折算非零）
- 复跑命令：

```
go test ./pkg/mining -run "TestThousandBatchCost" -count=1 -v
```

## 真实输出（2026-12-01，本机）

```
=== RUN   TestThousandBatchCost
    cost_test.go:71: 千条批量本：candidates=1000 elapsed=54.3366ms per_thousand=54.3366ms
        alloc=24917264B per_thousand_alloc=24917264B advanced=1000 eliminated=0 unevaluable=0
--- PASS: TestThousandBatchCost (0.06s)
PASS
ok  	tellurion/pkg/mining	0.109s
```

## 口径与边界

| 项 | 值 |
| --- | --- |
| 候选数 | 1000（公式在 20 个回看窗口上变、生效日逐日错开，版本哈希两两不同） |
| 本轮墙钟耗时 | 54.3 ms |
| 折千条耗时 | 54.3 ms（本轮恰为 1000 条，折算比 1:1） |
| 本轮累计分配 | 24.92 MB |
| 折千条分配 | 24.92 MB |
| 三分类 | advanced 1000 / eliminated 0 / unevaluable 0 |
| 预算 | 5 s / 千条（日频盘后窗口数量级上限） |

机器：AMD Ryzen 7 7840HS / 27.7 GB / go1.26.11 windows/amd64。

**这张表量的是什么**：只量单轮吞吐（CPU + 分配），不量外部存储延迟——快照是
预加载的、流水线不碰网络（防偷看，ADR-045 D7），所以单机数字对得上真实部署。

**这张表不量什么**：不量精验（V-12）与回填（V-13.P4，data 仓）的成本；本条只
回答「海选一轮能不能在盘后窗口里跑完」。allocation 是累计量（TotalAlloc 增量），
不代表常驻内存。

## 变红条件

- `TestThousandBatchCost` 的预算断言为 5 s/千条；超过即红（并说明是本机还是 CI）。
- 三分类合计 ≠ 候选数、或折千条值为零（除零/未统计）同样变红。
- 破坏验证见同目录 `mutation.log`（在独立 worktree 做，不在共享工作树）。
