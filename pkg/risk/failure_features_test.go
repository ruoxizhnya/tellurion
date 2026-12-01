package risk

// I-V38.P1（E-V38-1 的 core 腿）的行为判据：五种特征齐备、缺失标不可用。

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"tellurion/pkg/domain"
)

// failureFeatureFixture 造 symbols × bars 的合成日线：价格由正弦项驱动（可算但不恒定），
// 成交额为正。合成夹具，不是市场数据。
func failureFeatureFixture(symbols, bars int) []domain.OHLCV {
	out := make([]domain.OHLCV, 0, symbols*bars)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for s := 0; s < symbols; s++ {
		price := 10.0 + float64(s)
		for i := 0; i < bars; i++ {
			price *= 1 + 0.002*math.Sin(float64(i)/7+float64(s))
			volume := 1e6 * (1 + 0.2*math.Cos(float64(i)+float64(s)))
			turnover := price * volume
			out = append(out, domain.OHLCV{
				Symbol:   "00000" + strconv.Itoa(s),
				Date:     start.AddDate(0, 0, i),
				Open:     price,
				High:     price * 1.01,
				Low:      price * 0.99,
				Close:    price,
				Volume:   volume,
				Turnover: &turnover,
			})
		}
	}
	return out
}

func TestFailureFeatures(t *testing.T) {
	costBps := 15.0
	full := ExtractFailureFeatures(FailureFeatureInput{
		OHLCV:   failureFeatureFixture(3, 120),
		CostBps: &costBps,
	})
	if !full.Available() {
		t.Fatalf("齐全输入应五个特征全部可用：%+v", full.Features)
	}
	if full.Symbols != 3 || full.Bars != 120 {
		t.Fatalf("标的/bar 数 = %d/%d, want 3/120", full.Symbols, full.Bars)
	}
	wantOrder := []string{
		FailureFeatureVolatility, FailureFeatureCorrelation, FailureFeatureLiquidity,
		FailureFeatureTrend, FailureFeatureCost,
	}
	for i, name := range wantOrder {
		if full.Features[i].Name != name {
			t.Fatalf("第 %d 个特征 = %q, want %q（顺序冻结）", i, full.Features[i].Name, name)
		}
		if full.Features[i].Status != FailureFeatureStatusOK {
			t.Fatalf("特征 %s 应可用：%+v", name, full.Features[i])
		}
	}
	if volatility, _ := full.Get(FailureFeatureVolatility); !(volatility.Value > 0) {
		t.Fatalf("年化波动应为正：%+v", volatility)
	}
	correlation, _ := full.Get(FailureFeatureCorrelation)
	if correlation.Value < -1 || correlation.Value > 1 {
		t.Fatalf("相关系数越界：%v", correlation.Value)
	}
	if liquidity, _ := full.Get(FailureFeatureLiquidity); !(liquidity.Value > 0) {
		t.Fatalf("成交额应为正：%+v", liquidity)
	}
	if cost, _ := full.Get(FailureFeatureCost); math.Abs(cost.Value-0.0015) > 1e-12 {
		t.Fatalf("成本换算错：%v, want 0.0015", cost.Value)
	}

	// 单标的：相关性无定义，必须标不可用并点名原因（不许给 0 = 「无相关性」）。
	single := ExtractFailureFeatures(FailureFeatureInput{
		OHLCV: failureFeatureFixture(1, 120), CostBps: &costBps,
	})
	correlation, _ = single.Get(FailureFeatureCorrelation)
	if correlation.Status != FailureFeatureStatusUnavailable ||
		!strings.Contains(correlation.Reason, "2 只") {
		t.Fatalf("单标的相关性应标不可用：%+v", correlation)
	}
	if single.Available() {
		t.Fatal("有不可用特征时 Available 必须为 false")
	}

	// 样本不足：波动必须标不可用（不拿 10 根 bar 硬算年化）。
	short := ExtractFailureFeatures(FailureFeatureInput{
		OHLCV: failureFeatureFixture(2, 10), CostBps: &costBps,
	})
	volatility, _ := short.Get(FailureFeatureVolatility)
	if volatility.Status != FailureFeatureStatusUnavailable ||
		!strings.Contains(volatility.Reason, "样本不足") {
		t.Fatalf("短样本波动应标不可用：%+v", volatility)
	}

	// 成本缺失：不补 0（0 成本会被读成免费交易）。
	missingCost := ExtractFailureFeatures(FailureFeatureInput{OHLCV: failureFeatureFixture(3, 120)})
	cost, _ := missingCost.Get(FailureFeatureCost)
	if cost.Status != FailureFeatureStatusUnavailable || !strings.Contains(cost.Reason, "不补 0") {
		t.Fatalf("缺成本应标不可用：%+v", cost)
	}
	if cost.Value != 0 {
		t.Fatalf("不可用时 Value 必须保持零值：%v", cost.Value)
	}

	// 成交额全 0：流动性标不可用（0 是「确为 0」，不是「不知道」，但均值 0 同样不可用）。
	bars := failureFeatureFixture(3, 120)
	zero := 0.0
	for i := range bars {
		bars[i].Volume = 0
		bars[i].Turnover = &zero
	}
	noTurnover := ExtractFailureFeatures(FailureFeatureInput{OHLCV: bars, CostBps: &costBps})
	liquidity, _ := noTurnover.Get(FailureFeatureLiquidity)
	if liquidity.Status != FailureFeatureStatusUnavailable ||
		!strings.Contains(liquidity.Reason, "成交额") {
		t.Fatalf("零成交额应标不可用：%+v", liquidity)
	}

	// 成交额**未披露**（nil）：流动性必须判为不可判，不许折 0、也不许用 close×volume 顶。
	// 反证：liquidityFeature 把 nil 当 0 或退回 close×volume ⇒ 这里会拿到 OK 状态。
	unknown := failureFeatureFixture(3, 120)
	for i := range unknown {
		unknown[i].Turnover = nil
	}
	undetermined := ExtractFailureFeatures(FailureFeatureInput{OHLCV: unknown, CostBps: &costBps})
	und, _ := undetermined.Get(FailureFeatureLiquidity)
	if und.Status != FailureFeatureStatusUnavailable {
		t.Fatalf("缺成交额必须判不可用（不许折 0 / 不许 close×volume 顶上）：%+v", und)
	}
	// 理由必须是「未披露 = 不可判」，不能与「均值为 0」混成同一句话 ——
	// 混了以后现场分不清是数据缺失还是真的零成交额。
	if !strings.Contains(und.Reason, "未披露") || !strings.Contains(und.Reason, "不可判") {
		t.Fatalf("不可用的理由必须点名「成交额未披露（不可判）」：%+v", und)
	}
}
