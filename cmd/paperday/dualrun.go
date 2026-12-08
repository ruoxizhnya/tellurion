package main

// dualrun.go —— 双跑执行器在本服务里的装配（V3 M3a T3，CORE-V3-M3A-DUAL-RUN-EXEC）。
//
// 分工（设计 `tellurion-docs:docs/design/v3-0-m3-implementation-design.md` D-1 / D-2）：
//
//   - **控制面归 orchestration**：spec、日账、停止 / 回退状态都在编排仓。本文件只做
//     「跑两链 + 逐日对比 + 上报证据」的接线，不新增 HTTP 端点（跨仓 wire 的冻结不能
//     由 core 单方面拍板；触发面由编排仓 T2 控制面经契约对齐后再接）。
//   - **单一权威**：候选链只产对照证据，本文件没有任何「切换」出口。
//   - **复用同一 runner**：两条链的一天都落到 `runDay` —— 与 `POST /api/paper/run-day`
//     逐字同一条代码路径，不复制执行算法。
//
// v1 的五维指标映射（诚实、有界，见 docs/SPEC.md「Forward Paper Day Runner」）：
// returns/equity、exposure/position_count、fills/fill_count、risk/max_drawdown、
// stability/data_gap_days。这五项都是日循环真的有数的量；容差表若点名别的指标，
// 该日会被判 `unavailable`（缺测就是缺测，不补 0）。

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
	"github.com/ruoxizhnya/tellurion-contracts/forwardpaper"

	"tellurion/pkg/backtest/dualrun"
)

// DualRunChain 是一条链在双跑里的输入：链身份 + 预注册的 ForwardPaper spec +
// 实际生效的口径锁。
//
// `ShadowSpecHash` 不在 `forwardpaper.Spec` 里：口径锁是运行期按实际生效值算出来的
// （`pkg/backtest/shadow_caliber.go`），由编排侧随双跑 spec 下发；本服务只搬到对比器。
type DualRunChain struct {
	Chain dualrun.Chain
	Spec  forwardpaper.Spec
	// ShadowSpecHash 是这条链实际生效的口径锁（64 位小写 hex）。
	ShadowSpecHash string
}

// NewDualRunExecutor 装配双跑执行器，并返回两条链的 `dualrun.ChainInput`
// （身份 + 实际口径，由 ForwardPaper spec 映射）。
//
// 返回的 `ChainInput` 必须原样放进 `dualrun.Input`：口径比对读的就是它 ——
// 装配层另写一份「看起来一样」的口径是双跑最隐蔽的失真来源。
func NewDualRunExecutor(
	deps *RunnerDeps,
	chains []DualRunChain,
	sink dualrun.EvidenceSink,
) (*dualrun.Executor, map[dualrun.Chain]dualrun.ChainInput, error) {
	if deps == nil {
		return nil, nil, errors.New("paperday: 双跑装配缺 RunnerDeps")
	}
	if sink == nil {
		return nil, nil, errors.New("paperday: 双跑必须接证据 sink（无 sink 时差异结论无处收回，禁止静默开跑）")
	}

	specs := make(map[dualrun.Chain]forwardpaper.Spec, len(chains))
	inputs := make(map[dualrun.Chain]dualrun.ChainInput, len(chains))
	for _, chain := range chains {
		switch chain.Chain {
		case dualrun.ChainCandidate, dualrun.ChainAuthority:
		default:
			return nil, nil, fmt.Errorf("paperday: 未知链身份 %q（闭集只有 candidate / authority）", chain.Chain)
		}
		if _, exists := specs[chain.Chain]; exists {
			return nil, nil, fmt.Errorf("paperday: %s 链被登记了两次（两条链各只有一份 spec）", chain.Chain)
		}
		if err := chain.Spec.Validate(); err != nil {
			return nil, nil, fmt.Errorf("paperday: %s 链的 ForwardPaper spec 未通过契约校验：%w", chain.Chain, err)
		}
		if strings.TrimSpace(chain.ShadowSpecHash) == "" {
			return nil, nil, fmt.Errorf("paperday: %s 链缺 shadow_spec_hash（没有口径锁就无从判断两链是否同口径）", chain.Chain)
		}
		specs[chain.Chain] = chain.Spec
		inputs[chain.Chain] = dualrun.ChainInput{
			Chain:          chain.Chain,
			PaperID:        chain.Spec.PaperID,
			DefinitionHash: chain.Spec.DefinitionHash,
			Caliber: dualrun.Caliber{
				CalendarRef:    chain.Spec.CalendarRef,
				UniverseRef:    chain.Spec.UniverseRef,
				CostModelRef:   chain.Spec.CostModelRef,
				RiskPolicyRef:  chain.Spec.RiskPolicyRef,
				BaselineRef:    chain.Spec.BaselineRef,
				ShadowSpecHash: chain.ShadowSpecHash,
			},
		}
	}
	for _, chain := range []dualrun.Chain{dualrun.ChainCandidate, dualrun.ChainAuthority} {
		if _, ok := specs[chain]; !ok {
			return nil, nil, fmt.Errorf("paperday: 双跑缺 %s 链的 spec", chain)
		}
	}
	if specs[dualrun.ChainCandidate].PaperID == specs[dualrun.ChainAuthority].PaperID {
		return nil, nil, fmt.Errorf("paperday: 两条链共用 paper_id=%q —— 候选链必须有独立账户/独立状态（D-2）",
			specs[dualrun.ChainCandidate].PaperID)
	}

	return &dualrun.Executor{
		Runner: &paperChainRunner{deps: deps, specs: specs},
		Sink:   sink,
		// Attributor 留空：四类归因归 analytics（T4），core 不猜。超差日因此落
		// `inconclusive`（未归因不得宣称一致），而不是被默认归成「成本」。
	}, inputs, nil
}

// paperChainRunner 是 `dualrun.Runner` 的生产实现：一条链的一天 = 一次 `runDay`。
type paperChainRunner struct {
	deps  *RunnerDeps
	specs map[dualrun.Chain]forwardpaper.Spec
}

// RunDay 推进一条链的一天并回报五维指标。
//
// 失败口径：日循环的 503（存储 / 行情表不可用）记 `unavailable`；其余失败
// （参数、baseline 未完成、乱序）记 `failed` —— 前者是「读不到」，后者是「这一天的
// 输入本身不成立」，两者在日账里的语义不同（设计 §6 三态不得互借）。
func (r *paperChainRunner) RunDay(ctx context.Context, req dualrun.ChainRequest) (dualrun.DayOutcome, error) {
	spec, ok := r.specs[req.Chain]
	if !ok {
		return dualrun.DayOutcome{}, fmt.Errorf("paperday: 未登记 %s 链的 ForwardPaper spec", req.Chain)
	}
	if spec.PaperID != req.PaperID {
		return dualrun.DayOutcome{}, fmt.Errorf("paperday: %s 链的 paper_id=%q 与请求 %q 不一致（两链不得共用权益状态）",
			req.Chain, spec.PaperID, req.PaperID)
	}

	resp, failure := runDay(ctx, r.deps, spec, req.TradingDay)
	if failure != nil {
		status := cdualrun.ChainStatusFailed
		if failure.Status == http.StatusServiceUnavailable {
			status = cdualrun.ChainStatusUnavailable
		}
		return dualrun.DayOutcome{Status: status, Reason: failure.Code + ": " + failure.Message}, nil
	}

	state, err := r.deps.Equity.LoadPaperEquity(ctx, spec.PaperID)
	if err != nil {
		return dualrun.DayOutcome{}, fmt.Errorf("paperday: 读回 %s 链 %s 的权益状态失败：%w", req.Chain, req.TradingDay, err)
	}
	if state.LastDay != req.TradingDay {
		return dualrun.DayOutcome{}, fmt.Errorf("paperday: %s 链权益停在 %q（请求 %q）—— 并发推进时不得把别的日子的净值当日账",
			req.Chain, state.LastDay, req.TradingDay)
	}

	equity := state.Equity
	return dualrun.DayOutcome{
		RunID:       paperDayRunID(spec.PaperID, req.TradingDay),
		DecisionIDs: nonEmptyDecisionIDs(resp.DecisionID),
		Equity:      &equity,
		FillCount:   resp.Filled,
		Status:      cdualrun.ChainStatusOK,
		Metrics: []dualrun.MetricSample{
			{Dimension: cdualrun.DimensionReturns, Metric: "equity", Value: state.Equity, Samples: 1},
			{Dimension: cdualrun.DimensionExposure, Metric: "position_count", Value: float64(len(state.Positions)), Samples: 1},
			{Dimension: cdualrun.DimensionFills, Metric: "fill_count", Value: float64(resp.Filled), Samples: 1},
			{Dimension: cdualrun.DimensionRisk, Metric: "max_drawdown", Value: resp.Metrics.MaxDrawdown, Samples: 1},
			{Dimension: cdualrun.DimensionStability, Metric: "data_gap_days", Value: float64(resp.Metrics.DataGapDays), Samples: 1},
		},
	}, nil
}

// paperDayRunID 是 v1 的「当日运行标识」。
//
// v1 的日循环不落 `run.backtest_results`（无调仓、无成交 ⇒ 没有回测 run），
// `RunRecord.run_id` 一直是空。双跑日账要求 `status=ok` 的日子必须点名一次真实运行，
// 所以这里给一个**内容派生**的当日坐标（paper_id + 交易日），它可重放、不会撞，
// 也明确不是回测 run_id；T9 真栈接线后若日循环产出真实 run_id，这里随之改用真值。
func paperDayRunID(paperID, tradingDay string) string {
	return "paperday:" + paperID + ":" + tradingDay
}

// nonEmptyDecisionIDs 把单个 decision_id 收敛成日账的集合字段（v1 恒空）。
func nonEmptyDecisionIDs(decisionID string) []string {
	if strings.TrimSpace(decisionID) == "" {
		return nil
	}
	return []string{decisionID}
}
