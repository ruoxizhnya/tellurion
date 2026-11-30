package mining

import (
	"context"
	"fmt"
	"runtime"
	"time"
)

// 海选的量本口径（I-V11.P5 / ADR-045 D7）：千条批的耗时与分配量。
//
// 为什么按「每千条」折算：挖掘的一轮规模是几千条候选，绝对耗时随批大小线性
// 变化，只有折成同一口径（每 1000 条）才能跨轮次、跨机器比较。量本不是
// benchmark 玩具——它回答的是「这条流水线能不能在日频窗口里跑完一轮」。
//
// 这里只量**单轮吞吐**（CPU/分配量），不量外部存储延迟：快照是预加载的，
// 流水线不碰网络（防偷看），所以单机数字对得上真实部署。

// CostReport 是一轮海选的成本画像（已折成千条批口径）。
type CostReport struct {
	// Candidates 是本轮候选数。
	Candidates int `json:"candidates"`
	// Advanced / Eliminated / Unevaluable 是三分类计数（合计 = Candidates）。
	Advanced    int `json:"advanced"`
	Eliminated  int `json:"eliminated"`
	Unevaluable int `json:"unevaluable"`
	// Elapsed 是本轮墙钟耗时。
	Elapsed time.Duration `json:"elapsed"`
	// PerThousandElapsed 是折算到 1000 条的耗时。
	PerThousandElapsed time.Duration `json:"per_thousand_elapsed"`
	// AllocBytes 是本轮累计分配字节（runtime TotalAlloc 增量）。
	AllocBytes uint64 `json:"alloc_bytes"`
	// PerThousandAllocBytes 是折算到 1000 条的分配量。
	PerThousandAllocBytes uint64 `json:"per_thousand_alloc_bytes"`
}

// MeasureScreen 跑一轮海选并给出千条批口径的成本画像。
//
// 单轮候选数为 0 时不折算（PerThousand* 留 0）——除零会给出无穷大的「每千条
// 成本」，那是噪声不是结论。
func MeasureScreen(ctx context.Context, p *Pipeline) ([]Record, CostReport, error) {
	if p == nil {
		return nil, CostReport{}, fmt.Errorf("mining: pipeline is required for cost measurement")
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	started := time.Now()
	records, err := p.Screen(ctx)
	elapsed := time.Since(started)
	runtime.ReadMemStats(&after)
	if err != nil {
		return nil, CostReport{}, err
	}

	report := CostReport{
		Candidates: len(records),
		Elapsed:    elapsed,
		AllocBytes: after.TotalAlloc - before.TotalAlloc,
	}
	for _, rec := range records {
		switch rec.Verdict() {
		case VerdictAdvanced:
			report.Advanced++
		case VerdictUnevaluable:
			report.Unevaluable++
		default:
			report.Eliminated++
		}
	}
	if report.Candidates > 0 {
		scale := float64(1000) / float64(report.Candidates)
		report.PerThousandElapsed = time.Duration(float64(elapsed) * scale)
		report.PerThousandAllocBytes = uint64(float64(report.AllocBytes) * scale)
	}
	return records, report, nil
}
