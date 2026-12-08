package backtest

// V3A-08 / R4-4：模型分数不得进选股 / 手数路径。
//
// 背景：M4 只落了「模型宿主骨架 + 确定性基线回退」，`Predictor` 在生产恒为 nil，
// 模型分数**从未**接进回测热路径。这条护栏把「未通电」钉成会红的事实，防止将来
// 有人把模型分数悄悄接进 sizing（那就是「以为在跑确定性引擎，其实在跑模型」）。
//
// 判据：目标权重信号的 sizing 只取决于 `target_weight` 元数据，与任何
// `model_score` 元数据无关——改动 model_score 不得改变手数。
// 破坏验证：让 `applyTargetWeightSizing`（或 `targetWeightOf`）读 `model_score`
// ⇒ 本用例红。

import (
	"testing"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
)

func TestModelScoreCannotReachSelection(t *testing.T) {
	eng := &Engine{}
	portfolio := &domain.Portfolio{TotalValue: 1_000_000, Cash: 1_000_000}
	const price = 10.0

	base := domain.Signal{
		Symbol:    "600000.SH",
		Direction: cdom.DirectionLong,
		Metadata:  map[string]any{signalMetaTargetWeight: 0.2},
	}
	withLowModel := base
	withLowModel.Metadata = map[string]any{
		signalMetaTargetWeight: 0.2,
		"model_score":          0.0,
	}
	withHighModel := base
	withHighModel.Metadata = map[string]any{
		signalMetaTargetWeight: 0.2,
		"model_score":          1_000_000.0,
	}

	psBase := eng.applyTargetWeightSizing(domain.PositionSize{Size: 1e9}, base, portfolio, price, newFillRunDiag())
	psLow := eng.applyTargetWeightSizing(domain.PositionSize{Size: 1e9}, withLowModel, portfolio, price, newFillRunDiag())
	psHigh := eng.applyTargetWeightSizing(domain.PositionSize{Size: 1e9}, withHighModel, portfolio, price, newFillRunDiag())

	if psBase.Size <= 0 {
		t.Fatalf("基线 sizing 应产出正手数，实际 %v（夹具错误）", psBase.Size)
	}
	if psLow.Size != psBase.Size || psHigh.Size != psBase.Size {
		t.Fatalf("model_score 不得影响手数：base=%v low=%v high=%v",
			psBase.Size, psLow.Size, psHigh.Size)
	}
}
