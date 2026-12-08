package backtest

// model_decider.go 是 V3 M4 T4 在回测引擎上的**唯一接入点**（设计 §10 T4 行；
// 裁决 D-5「失败回确定性基线，不静默降级」）。
//
// # 为什么只接一次、接在 run 起点
//
// M4 只落「推理宿主骨架 + 确定性基线 + 回退」的族类无关主干，**不实现任何具体模型族**
// （族内推理由闸门选族后另单落地）。所以引擎这一侧只需要回答一个问题：
// 「这一次 run，模型路径到底可用不可用？」——在 run 起点问一次，答案决定
// 「跑模型」还是「跑基线」，而不是散到日循环里逐 bar 问。
//
// # 失败不伪造成功
//
// 三种结局，都在 run 结果之前定论：
//   - 回退到基线（`Decision.Fallback()`）⇒ 记一条 Warn（含原因与结论指纹）后照常跑 ——
//     基线就是引擎本来在跑的东西，回退不是降级、是**回到唯一可信的那条路**；
//   - 策略要求拒绝 / 版本锚不可交付（`Decide` 返回 error）⇒ run **失败**，
//     不产出任何结果。让一份「模型没跑成」的 run 顶着 `completed` 出库，等于伪造；
//   - 请求没有显式票池（`modelDecisionInput` 返回 ok=false）⇒ **跳过**模型路径并记
//     Warn：常规 run 的票池由引擎从 provider 派生，请求里常常为空，这不构成失败，
//     也不许伪造一次「模型看过全市场」的推理。
//
// # 为什么不落库、不进 BacktestResponse
//
// 结果 DTO 与 `run_provenance` 列清单都是冻结面（QT-63）。M4 的证据归属在
// orchestration 的 `run_evidence(kind=model_evaluation)`（设计 §7），core 侧只负责
// 把**结论指纹**打在日志里，让那一条证据可以被复核到这一次 run。这不是「没留痕」，
// 而是「留痕的归属不在本仓」。

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	apperrors "github.com/ruoxizhnya/tellurion-kit/errors"

	"tellurion/pkg/domain"
	coremodel "tellurion/pkg/model"
)

// ModelDecider 是可选模型推理端口（生产实现 = `*model.Host`）。
//
// 只收窄到一个方法：引擎不需要知道宿主怎么装配、策略怎么校验、基线怎么算 ——
// 它只要一句「这一次结论是什么」。窄端口也让测试能用一个三行的替身驱动
// 「回退」与「拒绝」两条腿，而不必造一份合法的契约装配。
type ModelDecider interface {
	Decide(ctx context.Context, in coremodel.Input) (coremodel.Decision, error)
}

// SetModelDecider 注入可选模型推理端口（V3 M4 T4），等价于 `WithModelDecider`。
//
// 两个入口指向同一处赋值：`WithModelDecider` 给 `NewEngineWithOptions` 的调用方，
// 本方法给「引擎先构造、后接线」的生产装配（strategy-runtime 模块 Init、
// walk-forward 窗口工厂、`bootstrap.BuildBacktestEngine`）。传 nil = 未接。
func (e *Engine) SetModelDecider(d ModelDecider) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.modelDecider = d
}

// modelDecisionInput 从 run 参数派生一次推理输入。
//
// 口径：`as_of` = 回放区间起点（run 的信息截止时刻），票池 = 请求的 `stock_pool`
// （排序去重后）。**不掺任何特征**：特征属于策略 / 因子层，模型族未接时基线的分数
// 与特征无关，硬塞一份「引擎视角的特征」只会让「模型看到了什么」出现第二个真相。
//
// 第二个返回值 ok=false 表示**这次 run 没有可推理的票池**（请求未显式指定
// `stock_pool`）。它不是错误：常规 run 的票池由引擎从 provider 派生，请求里
// 常常是空的。此时模型路径不适用 —— 调用方记 Warn 后照常跑确定性基线，
// 既不伪造一次「模型看过全市场」的推理，也不因为接了宿主就打断 run。
func modelDecisionInput(params domain.BacktestParams) (coremodel.Input, bool, error) {
	if params.StartDate.IsZero() {
		return coremodel.Input{}, false, fmt.Errorf("%w: run 参数缺 start_date", coremodel.ErrInvalidInput)
	}
	symbols := normalizeModelSymbols(params.StockPool)
	if len(symbols) == 0 {
		return coremodel.Input{}, false, nil
	}
	return coremodel.Input{
		AsOf:    params.StartDate.UTC().Truncate(time.Second).Format(time.RFC3339),
		Symbols: symbols,
	}, true, nil
}

// normalizeModelSymbols 排序 + 去重 + 去空白（推理输入要求升序，见 `model.Input.Validate`）。
func normalizeModelSymbols(pool []string) []string {
	seen := make(map[string]struct{}, len(pool))
	out := make([]string, 0, len(pool))
	for _, symbol := range pool {
		trimmed := strings.TrimSpace(symbol)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return out
}

// decideModelAtRunStart 在 run 起点做一次推理，并把「跑了哪条路」留在日志里。
//
// `e.modelDecider == nil`（未接线）= 行为与接线前逐字节一致：M4 T4 只落骨架，
// 生产装配在没有模型族时不该因为「接了宿主」而多一次推理开销。
func (rc *runContext) decideModelAtRunStart(ctx context.Context, runID string, params domain.BacktestParams) error {
	decider := rc.e.modelDecider
	if decider == nil {
		return nil
	}

	in, ok, err := modelDecisionInput(params)
	if err != nil {
		return apperrors.Wrap(err, apperrors.ErrCodeInvalidInput,
			"model inference input cannot be formed from run params", "RunBacktest")
	}
	if !ok {
		runLogger := rc.e.logger.With().Str("backtest_id", runID).Logger()
		runLogger.Warn().Msg("run 未显式指定 stock_pool ⇒ 模型路径跳过，跑确定性基线" +
			"（模型输入要求非空票池，不伪造全市场推理）")
		return nil
	}

	decision, decideErr := decider.Decide(ctx, in)
	digest, digestErr := decision.Digest()
	if digestErr != nil {
		// 结论无法取指纹 = 无法留痕；此时把这一次 run 当作「模型路径不成立」，
		// 不猜它到底是哪条路。
		return apperrors.Wrap(digestErr, apperrors.ErrCodeInternal,
			"model decision cannot be fingerprinted", "RunBacktest")
	}

	logger := rc.e.logger.With().
		Str("backtest_id", runID).
		Str("model_path", string(decision.Path)).
		Str("model_cause", string(decision.Cause)).
		Str("model_action", decision.Action).
		Str("model_decision_digest", digest).
		Logger()

	if decideErr != nil {
		logger.Error().Err(decideErr).Msg("模型路径不可交付 —— run 失败（不产出结果）")
		return apperrors.Wrap(decideErr, apperrors.ErrCodeInternal,
			"model inference path is not deliverable (fallback policy refused or version anchor missing)", "RunBacktest")
	}
	if decision.Fallback() {
		logger.Warn().Msg("模型不可用 / 推理失败 / 超差 ⇒ 回确定性基线（已留痕，不沿用上次输出）")
		return nil
	}
	logger.Info().Msg("模型推理路径生效")
	return nil
}
