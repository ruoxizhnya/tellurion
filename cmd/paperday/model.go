package main

// model.go —— 日循环里的模型路径判定（V3 M4 T4 在 `cmd/paperday` 侧的接入点）。
//
// # 接入位置与理由
//
// 判定发生在**本日推进之前**（`markToMarket` / `SavePaperEquity` 之前），于是「模型路径
// 不可交付」这一天的结论是「503 + 一行都没写」，而不是「权益推进了再回滚」。放在
// 同日幂等 / 乱序检查之后：幂等读回不该触发推理（它没有推进任何东西）。
//
// # 三条出口（与 `pkg/model.Host.Decide` 一一对应，设计 §8.3 / 裁决 D-5）
//
//   - 模型给出分数 ⇒ 记 Info 后照常推进；
//   - 模型不可用 / 推理失败 / 超差 ⇒ 记 Warn 后**按确定性基线推进**（v1 的日循环本来就
//     是基线：buy-and-hold 不调仓），回退不是降级、是回到唯一可信的那条路；
//   - 回退策略要求拒绝 / 版本锚不可交付 ⇒ `503 paper_model_unavailable`，
//     这一天**不推进**、不留任何状态写 —— 让一份「模型没跑成」的日子顶着 `state=running`
//     出库，等于伪造成功。
//
// # 为什么不把结论写进响应
//
// `POST /api/paper/run-day` 的 200 响应体是对端冻结的 wire（`tellurion-orchestration:
// docs/api-schema.md` §13 = contracts RunRecord 字段 + metrics）。M4 的模型证据归属在
// orchestration 的 `run_evidence(kind=model_evaluation)`（设计 §7），core 侧把
// **结论指纹**打在日志里，让那条证据能复核回这一次推进。

import (
	"context"
	"net/http"
	"sort"
	"time"

	coremodel "tellurion/pkg/model"
	"tellurion/pkg/storage"
)

// applyModelDecision 在本日推进前判一次模型路径。
//
// 返回非 nil 时调用方必须直接以该失败响应结束（不推进、不写状态）。
func applyModelDecision(
	ctx context.Context,
	deps *RunnerDeps,
	paperID string,
	state *storage.PaperEquityState,
	tradingDay time.Time,
) *dayFailure {
	if deps.Model == nil {
		return nil
	}

	symbols := make([]string, 0, len(state.Positions))
	for symbol := range state.Positions {
		symbols = append(symbols, symbol)
	}
	sort.Strings(symbols) // 确定性：分数表的顺序不随 map 迭代漂移
	if len(symbols) == 0 {
		// 无持仓 = 没有可打分的东西。记一条而不是「跑一次空推理再回退」：
		// 后者会让日志看起来像「模型跑过且不可用」，那是对事实的加工。
		deps.Logger.Warn().Str("paper_id", paperID).
			Msg("paper-day: 模型已接线但当前无持仓 —— 跳过推理（不伪造一次空推理）")
		return nil
	}

	in := coremodel.Input{
		AsOf:    tradingDay.UTC().Truncate(time.Second).Format(time.RFC3339),
		Symbols: symbols,
	}

	decision, err := deps.Model.Decide(ctx, in)
	if err != nil {
		deps.Logger.Error().Err(err).Str("paper_id", paperID).
			Msg("paper-day: 模型路径不可交付 —— 本日不推进")
		return &dayFailure{http.StatusServiceUnavailable, codeModelUnavailable,
			"模型路径不可交付（回退策略要求拒绝 / 版本锚缺失）：" + err.Error()}
	}

	digest, digestErr := decision.Digest()
	if digestErr != nil {
		// 结论取不出指纹 = 无法留痕 ⇒ 不猜它到底走了哪条路。
		deps.Logger.Error().Err(digestErr).Str("paper_id", paperID).
			Msg("paper-day: 模型结论无法取指纹 —— 本日不推进")
		return &dayFailure{http.StatusServiceUnavailable, codeModelUnavailable,
			"模型结论无法取指纹（无法留痕）：" + digestErr.Error()}
	}

	logger := deps.Logger.With().
		Str("paper_id", paperID).
		Str("trading_day", tradingDay.Format(dateLayout)).
		Str("model_path", string(decision.Path)).
		Str("model_cause", string(decision.Cause)).
		Str("model_action", decision.Action).
		Str("model_decision_digest", digest).
		Logger()

	if decision.Fallback() {
		logger.Warn().Msg("模型不可用 / 推理失败 / 超差 ⇒ 回确定性基线（不沿用上次输出）")
		return nil
	}
	logger.Info().Msg("模型推理路径生效")
	return nil
}
