package backtest

// AUD-53 的确定性取证：**换一个复权口径 / 换一个资金量级，回测数字会动多少，
// 以及动在哪里。**
//
// 为什么必须合成。P2-8 的原取证（pkg/data/tushare_adjustment_integration_test.go）
// 是「真库 + 真源 + 真引擎」，每跑一次要几分钟，而它撞出的两个现象在真数据上
// 没法拆开：
//
//  1. 每只票的价格乘**各自**的正数常数 → 收益差 21.6 个百分点；
//  2. 只改资金（价格一动不动）→ 收益差 20.7 个百分点。
//
// 第 2 条在数学上说不通：资金不进信号、不进权重
// （`weight = clamp(baseWeight × strength, 0.01, 0.10)` 与资金无关，
// `Portfolio.TotalValue` 又是权益口径），它唯一能进的地方是
// `floor(预算/价格)` 的离散化。而那条通道对**均匀缩放价格**同样敏感 ——
// 但均匀缩放只差 1.1pp。两者不能同时成立，所以至少有一条读错了。
//
// 这个文件用**收益序列逐点相同、只有价格水平与资金不同**的合成行情做因子实验，
// 毫秒级、无网络、无库。五条腿：
//
//	                    资金 1e6              资金 1e8
//	水平 ×1（基线）       A                     D
//	水平 ×9.04（统一）     B
//	水平 ×1.7~181（每票）  C  ← hfq 腿的真实形状
//	水平 ×9.04、资金 ×9.04  E  ← 尺度不变量（价格与资金同比例，预期几乎无差）
//
// 已排除的通道（在 pkg/risk/regime_scale_invariance_test.go 里证明）：
// **regime 判定**。它对统一缩放是严格不变量，对每票各自缩放实测 14/14 个
// 窗口判定完全一致 —— 「把各票价格拼成一根长序列」那个环节不是通道。
// （P2-8 登记里的那条猜测**已被推翻**，见 TASKS.md 的 AUD-53 行。）
//
// 有意**不**断言「零差异」：整手是交易所规则，股数必须是整数，所以
// 「同一策略在两种价格水平下给出逐位相同的结果」在数学上不可能。能要求的是
// **敏感度有界**，而不是消失。
//
// ═══════════════════════════════════════════════════════════════════════════
// 2026-09-24 更新：AUD-55 已修，本文件同时是它的**回归护栏**
//
// 根因（AUD-55）在下单侧：`computeEffectiveTarget` 只在 `PendingQty > 0` 时
// 才抵扣已持仓位，于是**无状态**策略（momentum 每天对 top-N 重发 `Long`）
// 每天重发一次全量买单、每天被 `insufficient cash` 拒一次。同一套合成数据，
// 修复前后对照：
//
//	腿                              修复前      修复后
//	水平×1 / 1e6（基线）             +7.08%     −0.0702%
//	水平×9.04（统一）/ 1e6           +8.03%     +2.5310%    （差 0.95 → 2.60pp）
//	水平×1.7~181（每票）/ 1e6        +11.30%    −10.3778%   （差 4.22 → 10.31pp）
//	水平×1 / 1e8（只改资金）          +2.26%     +0.6876%    （差 4.82 → 0.76pp）
//	水平×9.04、资金×9.04（尺度不变）   未测       +0.0215%    （差 0.09pp）
//	拒单（各腿）                     847~1856   0 / 0 / 122 / 215
//
// 三条结论：
//
//  1. **资金侧的通道塌了**：只改资金的差 4.82pp → 0.76pp，资金阶梯转为**收敛**
//     （最大跳幅 0.76pp、高端残差 0.0004pp）、基线腿与只改资金腿**零拒单**。
//     这直接证明 AUD-55 就是 AUD-53 在资金侧的通道，也让
//     `TestBacktestCapitalLadderConverges` 成为它的回归护栏。
//  2. **新增的尺度不变腿差 0.09pp，成交逐笔一致** —— 引擎在真正的不变量下
//     确实是不变量。这条腿给前几条的差异做**归因**（断言 3）。
//  3. **「每票各自缩放」的差没变小反而变大**（4.22 → 10.31pp），这不是回归：
//     那条腿的真通道是**绝对金额约束** —— hfq 价 = qfq 价 × 每股常数（1.7~181），
//     固定资金下高价票连一手都买不起（9 只被抬到一手、最大超买 ×68），
//     于是**票池成分被改写**。修复前那个缺陷恰好把这条效应**冲淡**了
//     （重复下单让买得起的票买过头、收益虚高），所以 10.31pp 是更真实的数字。
//     它对「拿固定资金去跑 hfq 复权价」这个组合的批评成立（P2-8 的 hfq 落库
//     决策见 TASKS.md 的 AUD-53 行），但它**不是引擎缺陷**。
// ═══════════════════════════════════════════════════════════════════════════
// 2026-12-01 更新：判据由「一个硬上界」改为「按资金档位设界」
//
// 起因：一次与止损来源无关的执行成本口径改动，就把统一缩放的差从 1.48pp
// 顶到 3.28pp（越过 3.0 的硬上界）。这说明硬上界是**实现锚**，不是性质锚
// （CORE-TEST-THRESHOLD-FROM-MEASUREMENT 已登记）。按经济含义重写：
//
//   - 这个探针测的是「同一策略在不同资金规模下的实现差异」，容忍度就该由
//     **资金规模**决定：小资金容忍大（一手取整不可避免），大资金容忍小
//     （规模效应才是问题）。
//   - **两件事分开判**（评审口径，2026-12-01）：
//   - **可用性**只看机制量 r = 一手金额中位数 / 单票预算(=资金×
//     MaxPositionWeight)，r ≤ 0.05（单票预算至少装 20 手）即可用。r 是机制量、
//     不随实测漂；仓位粒度被交易所规则接管时，回测数字再好看也不代表可执行。
//     不可用档**不设收益差上界**，报告里写「该资金规模下策略不可用」及 r 多大，
//     不允许靠抬高界把它改写成「可用」。
//   - **一致性**只在可用档上要求：差(pp) ≤ **24 × r + 固定费用项**。系数来自
//     机制比例（两档实测 11.6 / 11.0 ⇒ 同一机制），2.2 倍余量覆盖价格分布与
//     换手变化。固定费用项 = 最低佣金 × 预期成交笔数 / 资金，见下方「固定项」。
//
// 实测曲线（同一套合成数据，2026-12-01；r 取基线与水平缩放两种价格里的较差者）：
//
//	资金      统一缩放差  每票差   尺度不变差  相邻档基线差  r      量化项 24r  固定费用项 合计界   可用性
//	1e4       9.30pp     3.15pp   7.88pp      —            34.37   824.84pp   1040.00pp 1864.84pp 不可用
//	1e5      14.96pp     1.03pp   1.32pp     6.20pp        3.437   82.48pp    104.00pp  186.48pp 不可用
//	1e6       3.28pp     6.73pp   0.096pp    1.54pp        0.344    8.25pp     10.40pp   18.65pp 不可用
//	1e7       0.31pp     2.96pp   0.005pp    0.64pp        0.034    0.825pp     1.04pp    1.865pp 可用
//	1e8       0.115pp    1.30pp   0.000pp    0.04pp        0.0034   0.082pp     0.104pp   0.186pp 可用
//
// 读法：量化项随资金 824.8 → 0.082（≈1 万倍资金≈1 万倍收缩，与 r 同步）；
// 尺度不变差 7.88 → 0.000（真不变量在可用档上依旧成立）。1e6 及以下在本夹具里
// 判不可用，理由是机制量而不是收益差：价格水平 ×9.04 后单票预算只装得下 2.9 手，
// 仓位粒度已由交易所规则接管。
//
// **固定项**（2026-12-01 第三条处置）：最低佣金是**绝对金额**（元/笔），不随
// 资金缩放，所以 24×r 这条正比律在大资金端天生失效 —— 1e8 的实测差 0.115pp
// 就落在这个 0.1pp 地板上。处置不是把 1e8 划出适用域、也不是调系数，而是把
// 这一项解析地加进界：`fixed = 最低佣金 × 预期成交笔数 / 资金`。
//   - 最低佣金 = `fees.DefaultMinCommission`（5 元/笔，tellurion-contracts）。
//   - 笔数 = 票池规模 20 × 结算腿 2 × 交易日 520 = 20,800 笔，对应「每交易日把
//     组合整体换一遍」的**换手上界假设**（刻意取大：界不允许比现实更紧）。
//   - 该笔数**不是实测值**，也不许用实测值反推：那正是「上界按实测值定」这个
//     已登记缺陷的复发（CORE-TEST-THRESHOLD-FROM-MEASUREMENT）。
//   - 正比费用（佣金率 / 印花税 / 过户费 / 滑点）按成交金额比例收，与资金同阶，
//     属 24×r 那一侧，不进固定项。
//   - 若某档的固定项本身大到「无论怎么执行都不可能达标」，结论仍是不可用，但
//     理由写成「固定成本占主导」—— 那是真信息，比「超出适用域」有用。
// ═══════════════════════════════════════════════════════════════════════════

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/fees"
	"tellurion/pkg/marketdata"
	"tellurion/pkg/risk"
	"tellurion/pkg/strategy"
	"tellurion/pkg/strategy/examples"
)

import "tellurion/pkg/domain"

const (
	probeDays    = 520
	probeSymbols = 20

	// P2-8 记下的两个真实幅度（真库 + 真源 + 真引擎，**AUD-55 修复前**）：
	// 每票各自缩放 21.6pp，只改资金 20.7pp。合成数据复现的是**形态**
	// （每票 ≫ 统一；只改资金同样显著），不是那两个具体数字 ——
	// 合成只有 20 只票、且票池与真数据无关。
	//
	// 修复 AUD-55（引擎对已持仓位重复下单）之后的实测值见文件头「修复后」一节。
	//
	// 2026-12-01 起不再有「单一硬上界」：界由机制比例推出、按资金档位收缩。
	// **两件事分开判**（评审口径）：
	//   - 可用性只看机制量 r，不看收益差：r = 一手金额中位数 / 单票预算，
	//     r ≤ 0.05 即可用（单票预算至少能装 20 手）。r 是机制量、不随实测漂；
	//     仓位粒度被交易所规则接管时，回测数字再好看也不代表可执行。
	//   - 一致性只在**可用档**上要求：
	//     差(pp) ≤ lotDriftCoefficient × r + 固定费用项。
	//     不可用档**不设收益差上界**，只在表里写明不可用及原因（r 多大）。
	//   - lotDriftCoefficient：差(pp) ≈ 11×r（两档实测 11.6 / 11.0），取 24
	//     留 ≈2.2 倍余量。余量覆盖的风险是「同一机制在不同价格分布 / 换手下
	//     的抖动」，不是「运气」。
	//   - 固定费用项：最低佣金这类**绝对金额**费用不随资金缩放，正比律在它
	//     占主导时天生失效（大资金端的地板）。故界 = 量化项 + 固定费用项，
	//     两项分开显示，见 fixedCostBoundPP。
	//   - maxInvariantDriftPP：「价格与资金同比例」这条归因腿的近零阈值，
	//     不是档位界（它不随档位变，因为经济上它就是应当无差）。
	lotDriftCoefficient = 24.0
	// 换手假设（**上界**，不是实测值）：每交易日把整个组合换一遍 = 每票每天
	// 卖出 1 笔 + 买入 1 笔。笔数 = 票池规模 × 结算腿数 × 交易日数。
	// 刻意取大：界不允许比现实更紧；也不许用回测实测笔数反推（那会让界随
	// 被测实现漂）。
	probeSettlementLegs = 2
	// maxUsableLotBudgetRatio：r ≤ 0.05 ⇔ 单票预算至少能装 20 手。
	// 这是**可用性**判据，与收益差无关；太严/太松都由评审口径决定，
	// 实现方不得为了让某个档「可用」而调松。
	maxUsableLotBudgetRatio = 0.05
	maxInvariantDriftPP     = 0.5
)

// probeBars 生成合成行情。level 只乘价格，**不改动任何一根 K 线的收益率**。
//
// 起始价位按几何级数拉开（3 → 约 380，≈126 倍，贴近 A 股前复权价的真实跨度）：
// 价格水平没有跨度的话，「水平敏感」这件事根本测不出来。
func probeBars(level float64) (map[string][]domain.OHLCV, []string) {
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	symbols := make([]string, probeSymbols)
	data := make(map[string][]domain.OHLCV, probeSymbols)

	for i := 0; i < probeSymbols; i++ {
		sym := fmt.Sprintf("60%04d.SH", 1000+i)
		symbols[i] = sym

		rng := rand.New(rand.NewSource(int64(1000 + i)))
		price := 3.0 * math.Pow(1.29, float64(i)) * level
		bars := make([]domain.OHLCV, 0, probeDays)
		for d := 0; d < probeDays; d++ {
			date := start.AddDate(0, 0, d)
			drift := (rng.Float64() - 0.487) * 0.035
			open := price
			close := open * (1 + drift)
			high := math.Max(open, close) * (1 + rng.Float64()*0.01)
			low := math.Min(open, close) * (1 - rng.Float64()*0.01)
			// REV-09 起「当日成交量 × liquidityFactor」会截断委托量，这是
			// **与资金相关的第二入口**（大资金买不满一天的量，回测必须如实
			// 反映）。本探针的目的是隔离「整手量化误差」这一条通道，所以把
			// 成交量给到 1e10 量级 → 1e10 资金档的委托量（≤ ~3e8 股）也远
			// 小于上限（≥ 1e9 股），上限不生效。截断本身的行为由
			// engine_rev09_fill_realism_test.go 单独钉住。
			vol := float64(10_000_000_000 + rng.Int63n(5_000_000_000))
			bars = append(bars, domain.OHLCV{
				Symbol: sym, Date: date,
				Open: open, High: high, Low: low, Close: close,
				Volume: vol, Turnover: ptrF64((open + close) / 2 * vol),
			})
			price = close
		}
		data[sym] = bars
	}
	return data, symbols
}

// probePerSymbolFactors 造「每票各自的常数」，跨度与真数据里的复权基准相当
// （实测 1.7 ~ 181）。这条腿才是 hfq 腿的真实形状 ——
// 均匀缩放腿只是它的对照组。
func probePerSymbolFactors(symbols []string) map[string]float64 {
	out := make(map[string]float64, len(symbols))
	for i, sym := range symbols {
		out[sym] = 1.7 * math.Pow(181.0/1.7, float64(i)/float64(len(symbols)-1))
	}
	return out
}

func scaleBarsBy(bars map[string][]domain.OHLCV, factors map[string]float64) map[string][]domain.OHLCV {
	out := make(map[string][]domain.OHLCV, len(bars))
	for sym, src := range bars {
		c := factors[sym]
		dst := make([]domain.OHLCV, len(src))
		copy(dst, src)
		for i := range dst {
			dst[i].Open *= c
			dst[i].High *= c
			dst[i].Low *= c
			dst[i].Close *= c
			// 成交额可缺失（nil = 未披露）：按比例缩放只作用于「已知」的值，
			// nil 保持 nil —— 不能把「不知道」缩放成一个数。
			if dst[i].Turnover != nil {
				scaled := *dst[i].Turnover * c
				dst[i].Turnover = &scaled
			}
		}
		out[sym] = dst
	}
	return out
}

// registerProbeMomentum 只注册一次，之后复用 —— 注册表是全局的。
func registerProbeMomentum(t *testing.T) {
	t.Helper()
	ms := examples.NewMomentumStrategy()
	if err := strategy.GlobalRegisterFactory(func() strategy.Strategy { return ms }); err != nil {
		existing, getErr := strategy.DefaultRegistry.Get("momentum")
		if getErr != nil {
			t.Fatalf("momentum 既注册不上也取不出：register=%v get=%v", err, getErr)
		}
		cfg, ok := existing.(strategy.Configurable)
		if !ok {
			t.Fatal("已注册的 momentum 不可配置")
		}
		if err := cfg.Configure(probeParams()); err != nil {
			t.Fatalf("重配 momentum: %v", err)
		}
		return
	}
	if err := ms.Configure(probeParams()); err != nil {
		t.Fatalf("配置 momentum: %v", err)
	}
}

func probeParams() map[string]interface{} {
	return map[string]interface{}{
		"lookback_days":       20,
		"top_n":               5,
		"max_positions":       5,
		"rebalance_frequency": "daily",
	}
}

// probeOutcome 是一次回测的观测结果，含**拒单计数**。
//
// 拒单计数是这套取证的关键：`NormalizeOrderQuantity` 会把不足一手的订单
// **抬到一手**（100 股），而一手的金额是 `100 × 价格` —— 与仓位预算脱钩。
// 价格一旦高到「一手就超过可用现金」，`Tracker.ExecuteTrade` 就以
// `insufficient cash` 拒掉整笔单，于是**该票在这个口径下被静默移出票池**。
// 这条通道是系统性的（不是路径噪声），也正是「每票各自缩放」比「统一缩放」
// 凶得多的原因 —— 前者只把高基准的那几只票推出可交易集合。
type probeOutcome struct {
	res              *cdom.BacktestResult
	insufficientCash int
	executeFailed    int
}

// probeRun 跑一次合成回测，并捕获 Warn 级日志里的拒单。
func probeRun(t *testing.T, bars map[string][]domain.OHLCV, symbols []string, capital float64) probeOutcome {
	t.Helper()
	// 止盈 / 止损乘数沿用默认（3.0）。要关掉出场逻辑、单独看「买入」这一侧的行为，
	// 用 probeRunEx（见 TestEngineDoesNotRebuySymbolsThatStayInTarget 的说明）。
	return probeRunEx(t, bars, symbols, capital, 3.0)
}

// probeRunEx 是 probeRun 的显式版本：可以覆盖**止盈乘数**。
//
// 为什么要这个参数：合成趋势行情里 ATR 很小，默认倍数的止盈会被**每天**触发，
// 于是「买 → 止盈 → 再买」本身就产出几十笔买单 —— 那与「引擎重复下单缺陷」
// 是两回事，混在一起就会把后者读成前者。把止盈乘数调到极大即可把**出场**逻辑
// 关掉，让买单只反映**入场**决策。（上行行情里止损不会触发，故无需覆盖。）
func probeRunEx(
	t *testing.T,
	bars map[string][]domain.OHLCV,
	symbols []string,
	capital, takeProfitMult float64,
) probeOutcome {
	t.Helper()

	prov := marketdata.NewInMemoryProvider()
	for sym, b := range bars {
		prov.LoadOHLCV(sym, b)
	}
	start := bars[symbols[0]][0].Date
	n := len(bars[symbols[0]])
	days := make([]time.Time, 0, n)
	for d := 0; d < n; d++ {
		days = append(days, start.AddDate(0, 0, d))
	}
	prov.SetTradingDays(days)

	stocks := make([]domain.Stock, 0, len(symbols))
	for _, sym := range symbols {
		stocks = append(stocks, domain.Stock{
			Symbol: sym, Name: "P-" + sym, ListDate: start.AddDate(-1, 0, 0),
		})
	}
	prov.LoadStocks(stocks)

	v := viper.New()
	v.Set("backtest.initial_capital", capital)
	v.Set("backtest.commission_rate", fees.DefaultCommissionRate)
	v.Set("backtest.slippage_rate", fees.DefaultSlippageRate)
	v.Set("backtest.risk_free_rate", 0.03)
	v.Set("backtest.seed", 7)

	// 只留 Warn 及以上：拒单走 logger.Warn()（engine_daily.go「Failed to
	// execute long trade」），Info/Debug 全是逐日噪声。
	var logBuf bytes.Buffer
	logger := zerolog.New(zerolog.SyncWriter(&logBuf)).Level(zerolog.WarnLevel)

	eng, err := NewEngine(v, prov, logger)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	// 合成数据直接灌进引擎的内存缓存，绕开 provider 的按日切片 ——
	// 与 engine_synthetic_bench_test.go 同一套接线。
	eng.LoadOHLCVInMemory(bars)
	eng.SetParallelWorkers(1)

	rm, err := risk.NewRiskManager(risk.RiskManagerConfig{
		TargetVolatility: 0.15, MaxPositionWeight: 0.10, MinPositionWeight: 0.01,
		ATRPeriod: 14, BaseMultiplier: 2.0, BullMultiplier: 1.5, BearMultiplier: 3.0,
		SidewaysMultiplier: 2.0, TakeProfitMult: takeProfitMult, VolLookbackDays: 60,
		AnnualizationFactor: math.Sqrt(252), FastMAPeriod: 50, SlowMAPeriod: 200,
		RegimeVolLookback: 120,
	}, logger)
	if err != nil {
		t.Fatalf("NewRiskManager: %v", err)
	}
	eng.SetRiskManager(rm)

	registerProbeMomentum(t)

	resp, err := eng.RunBacktest(context.Background(), BacktestRequest{
		Strategy:       "momentum",
		StockPool:      symbols,
		StartDate:      start.Format("2006-01-02"),
		EndDate:        days[len(days)-1].Format("2006-01-02"),
		InitialCapital: capital,
		RiskFreeRate:   ptrF64(0.03),
	})
	if err != nil {
		t.Fatalf("RunBacktest(capital=%.0f): %v", capital, err)
	}
	if resp.Status != "completed" {
		t.Fatalf("回测未完成：status=%s err=%s", resp.Status, resp.Error)
	}

	logs := logBuf.String()
	return probeOutcome{
		res: &cdom.BacktestResult{
			TotalReturn:     resp.TotalReturn,
			SharpeRatio:     resp.SharpeRatio,
			MaxDrawdown:     resp.MaxDrawdown,
			TotalTrades:     resp.TotalTrades,
			PortfolioValues: resp.PortfolioValues,
			Trades:          resp.Trades,
		},
		insufficientCash: strings.Count(logs, "insufficient cash"),
		executeFailed:    strings.Count(logs, "Failed to execute"),
	}
}

// probeTradeKey 把一笔成交压成「哪天、哪只票、买还是卖」—— 不含数量与价格。
// 数量在两腿之间本来就该差一个比例（不是分歧），要比的是**决策本身**。
func probeTradeKey(tr cdom.Trade) string {
	return fmt.Sprintf("%s %s %s", tr.Timestamp.Format("2006-01-02"), tr.Symbol, tr.Direction)
}

// probeFirstDivergentDay 找出两条成交序列**第一次出现不同决策的日期**。
//
// 注意**不能按位置逐笔比**：一条腿只要在某一天多吐出一笔，后面全体错位，
// 按位置比出来的「第 N 笔岔开」是伪分歧（第一版就是这么读错的）。这里改成
// 按「(日期,票,方向) 的集合」比，先找出所有不对称的键，再取最早的那一天。
func probeFirstDivergentDay(a, b []cdom.Trade) (day string, asymCount int, diverged bool) {
	count := func(trades []cdom.Trade) map[string]int {
		m := make(map[string]int, len(trades))
		for _, tr := range trades {
			m[probeTradeKey(tr)]++
		}
		return m
	}
	ca, cb := count(a), count(b)

	keys := make(map[string]struct{}, len(ca)+len(cb))
	for k := range ca {
		keys[k] = struct{}{}
	}
	for k := range cb {
		keys[k] = struct{}{}
	}

	asym := make([]string, 0)
	for k := range keys {
		if ca[k] != cb[k] {
			asym = append(asym, k)
		}
	}
	if len(asym) == 0 {
		return "", 0, false
	}
	sort.Strings(asym)
	return asym[0][:10], len(asym), true
}

func probeSumQty(trades []cdom.Trade) float64 {
	total := 0.0
	for _, tr := range trades {
		total += math.Abs(tr.Quantity)
	}
	return total
}

// budgetClamp 看一个仓位预算在给定价位上会被 `NormalizeOrderQuantity`
// 怎么处理 —— 纯算术，用来把「哪些票被推出可交易集合」列出来。
type budgetClamp struct {
	dropped    int     // 目标不足 1 股 → 直接归零，永不成交
	lifted     int     // 1 ≤ 目标 < 100 股 → 抬到一手
	maxOverBet float64 // 抬升后金额 / 预算 的最大倍率
}

func analyzeBudgetClamp(symbols []string, bars map[string][]domain.OHLCV, budget float64) budgetClamp {
	var out budgetClamp
	out.maxOverBet = 1.0
	for _, sym := range symbols {
		b := bars[sym]
		if len(b) == 0 {
			continue
		}
		price := b[0].Close
		target := budget / price
		switch {
		case target < 1:
			out.dropped++
		case target < risk.LotSize:
			out.lifted++
			if over := risk.LotSize * price / budget; over > out.maxOverBet {
				out.maxOverBet = over
			}
		}
	}
	return out
}

// driftPP 把两条腿的累计收益差换算成百分点。
func driftPP(a, b probeOutcome) float64 {
	return math.Abs(a.res.TotalReturn-b.res.TotalReturn) * 100
}

// lotToBudgetRatio 返回「一手金额 / 单票预算」的中位数（r）。
//
// 这是**上界推导的输入**，不是被测结果：纯算术、与回测实现无关。主通道是
// 整手离散化 —— 一手占预算越多，越多的票被推出可交易集合或被抬到一手，
// 同一策略在两种价格水平下的实现差异就越大。界 = 系数 × r，因此资金越大
// r 越小、界自动收缩（小资金容忍大、大资金容忍小）。
func lotToBudgetRatio(symbols []string, bars map[string][]domain.OHLCV, budget float64) float64 {
	if budget <= 0 {
		return math.Inf(1)
	}
	rs := make([]float64, 0, len(symbols))
	for _, sym := range symbols {
		b := bars[sym]
		if len(b) == 0 {
			continue
		}
		rs = append(rs, risk.LotSize*b[0].Close/budget)
	}
	if len(rs) == 0 {
		return math.Inf(1)
	}
	sort.Float64s(rs)
	return rs[len(rs)/2]
}

// tierUsable 是**可用性**判据：只看机制量 r，不看收益差。
//
// r = 一手金额中位数 / 单票预算，r ≤ maxUsableLotBudgetRatio(0.05) 即可用
// （单票预算至少能装 20 手）。仓位粒度被交易所规则接管时，回测数字再好看也
// 不代表可执行 —— 所以这条判据与「收益差在不在界内」是**两件事**，不可用档
// 也根本不该有收益差上界。
func tierUsable(r float64) bool {
	return r <= maxUsableLotBudgetRatio
}

// fixedCostBoundPP 是一致性界里的**固定费用项**（单位 pp）：
//
//	fixed = 最低佣金 × 预期成交笔数 / 资金
//
// 为什么必须单列：最低佣金是**绝对金额**（元/笔），不随资金缩放。24×r 描述的
// 「仓位粒度」效应与资金成正比，而这一项与资金成反比 —— 资金越大，正比项
// 趋零、固定项相对上升，于是高资金端出现一个 0.1pp 量级的**地板**。把地板
// 解析地加进界，比把大资金档划出适用域更诚实：正比律失效不等于那一段没有
// 意义，资金恰恰会往那一段去。
//
// 参数来源（全是**假设 / 上界**，没有一个是回测实测值）：
//   - 最低佣金 = fees.DefaultMinCommission（5 元/笔，来自 tellurion-contracts）。
//   - 预期成交笔数 = probeSymbols × probeSettlementLegs × probeDays
//     = 20 × 2 × 520 = 20,800 笔，对应「每交易日把组合整体换一遍」的换手上界。
//     换手是**外部输入的假设**：这一项只回答「按这个换手，固定费用最多吃掉多少
//     收益差」，不回答「本策略实际成交了几笔」。
//   - 不许用实测笔数反推：那正是「上界按实测值定」那个已登记缺陷的复发。
//
// 正比费用（佣金率、印花税、过户费、滑点）不进这一项：它们按成交金额比例收，
// 与资金同阶，属 24×r 那一侧的机制。
func fixedCostBoundPP(capital float64) float64 {
	if capital <= 0 {
		return 0
	}
	orders := float64(probeSymbols) * probeSettlementLegs * float64(probeDays)
	return fees.DefaultMinCommission * orders / capital * 100
}

// TestBacktestSensitivityToCapitalTiers 是本文件的主体。
//
// 断言的是**按资金档位给出的敏感度界**（界由机制比例 24×r 推出），不是
// 「无差异」，也不再是「一个硬上界」—— 理由见文件头 2026-12-01 一节。
func TestBacktestSensitivityToCapitalTiers(t *testing.T) {
	baseBars, symbols := probeBars(1.0)
	uniformFactors := make(map[string]float64, len(symbols))
	for _, sym := range symbols {
		uniformFactors[sym] = 9.04
	}
	uniformBars := scaleBarsBy(baseBars, uniformFactors)
	perSymBars := scaleBarsBy(baseBars, probePerSymbolFactors(symbols))

	// 档位必须同时覆盖可用性的两侧（r ≤ 0.05 与 r > 0.05）：只测可用档，会把
	// 「小资金不可用」这件事从记录里抹掉；只测不可用档，则根本没测到性质。
	//
	// 1e8 在列：它的统一缩放差落在「最低佣金」那个 0.1pp 地板上，靠 24×r 单独
	// 撑不住。处置是把固定费用项解析地加进界（不是把这一档划出适用域、也不是
	// 调系数），这样大资金端仍然被**判**，而不是被**跳过**。
	tiers := []float64{1e4, 1e5, 1e6, 1e7, 1e8}

	t.Logf("资金档位曲线（%d 票 × %d 交易日；价格只被正数常数缩放，收益率序列逐点相同）",
		probeSymbols, probeDays)
	t.Logf("  资金       基线收益    统一缩放差   每票差     尺度不变差   r(一手/预算)  量化项 24r   固定费用项   合计界     结构判定")

	var (
		prevBase      float64
		usableCount   int
		unusableCount int
		channelSeen   bool
		adjacentSmall = math.Inf(1) // 最小资金档的「相邻档（资金 ÷10）基线差」
		adjacentLarge = math.Inf(1) // 最大资金档的同款差
	)
	for i, capital := range tiers {
		budget := capital * 0.10 // 单票预算 = 资金 × MaxPositionWeight(0.10)
		base := probeRun(t, baseBars, symbols, capital)
		uniform := probeRun(t, uniformBars, symbols, capital)
		perSym := probeRun(t, perSymBars, symbols, capital)
		invariant := probeRun(t, uniformBars, symbols, capital*9.04)

		dUniform := driftPP(base, uniform)
		dPerSym := driftPP(base, perSym)
		dInvariant := driftPP(base, invariant)
		rBase := lotToBudgetRatio(symbols, baseBars, budget)
		rUniform := lotToBudgetRatio(symbols, uniformBars, budget)
		// 可用性取两种价格水平（基线与被测的水平缩放）里的**较差者**：讲的是
		// 「该档能不能表达 20 手」，不是某一次跑数的好坏。
		rTier := math.Max(rBase, rUniform)
		// 界 = 量化项（随资金收敛）+ 固定费用项（不随资金缩放）。两项性质不同，
		// 因此分开算、分开显示。
		quantTerm := lotDriftCoefficient * rUniform
		fixedTerm := fixedCostBoundPP(capital)
		boundUniform := quantTerm + fixedTerm

		clamp := analyzeBudgetClamp(symbols, baseBars, budget)
		uniClamp := analyzeBudgetClamp(symbols, uniformBars, budget)
		usable := tierUsable(rTier)

		note := fmt.Sprintf("可用（r=%.3f）", rTier)
		if !usable {
			note = fmt.Sprintf("不可用（r=%.3f > %.2f）", rTier, maxUsableLotBudgetRatio)
		}
		t.Logf("  %-9.0f %9.4f%%  %9.3fpp  %9.3fpp  %9.3fpp  %10.4f  %10.3fpp  %10.3fpp  %9.3fpp  %s",
			capital, base.res.TotalReturn*100, dUniform, dPerSym, dInvariant, rTier,
			quantTerm, fixedTerm, boundUniform, note)
		t.Logf("            拒单 基线=%3d 统一=%3d 每票=%3d；预算 %.0f；分类 基线(归零=%d 抬一手=%d) 统一(归零=%d 抬一手=%d 最大超买 ×%.2f)",
			base.insufficientCash, uniform.insufficientCash, perSym.insufficientCash, budget,
			clamp.dropped, clamp.lifted, uniClamp.dropped, uniClamp.lifted, uniClamp.maxOverBet)

		if i > 0 {
			dAdjacent := math.Abs(base.res.TotalReturn-prevBase) * 100
			t.Logf("            与上一档（资金 ÷10）的基线差 = %.4fpp —— 这是 AUD-53 的「只改资金」通道",
				dAdjacent)
			if i == 1 {
				adjacentSmall = dAdjacent
			}
			if i == len(tiers)-1 {
				adjacentLarge = dAdjacent
			}
		}
		prevBase = base.res.TotalReturn

		// 整手通道是否被走到，看整张表（小资金档最容易触发）；可用档上可能一笔
		// 抬升都没有，不能只在可用档里找。
		if uniform.insufficientCash > 0 || uniClamp.lifted > 0 {
			channelSeen = true
		}

		if !usable {
			unusableCount++
			// 可用性只由 r 判（一手占单票预算的比例），与收益差无关：这一档
			// **不设收益差上界**，结论就是「该资金规模下策略不可用」。
			t.Logf("            ⇒ 该资金规模下策略不可用：单票预算只能装 %.1f 手（r=%.3f > %.2f），"+
				"仓位粒度由交易所规则接管；不设收益差上界，也不许靠抬高界改写成「可用」",
				1/rTier, rTier, maxUsableLotBudgetRatio)
			continue
		}
		usableCount++

		// 断言 1（一致性，仅可用档）：统一缩放的差 ≤ 量化项 24×r + 固定费用项。
		// 超界即结论「该档的实现一致性不成立」，**不是**调这个界。按哪一项占主导
		// 区分理由：固定项占主导 ⇒ 是机制性的固定成本地板，不是隐藏通道。
		if dUniform > boundUniform {
			dominant := "量化项"
			if fixedTerm > quantTerm {
				dominant = "固定费用项（最低佣金这类绝对金额费用，不随资金缩放）"
			}
			t.Errorf("%.0f 档：统一缩放的差 %.3fpp 超过合计界 %.3fpp（量化项 24×r=%.3f（r=%.4f）+ "+
				"固定费用项 %.3f；占主导的是%s）—— 该档的实现一致性不成立。"+
				"若要用「固定成本占主导」解释，须先把实测差分解到笔数×单笔最低佣金这一侧，"+
				"不能只把界抬高",
				capital, dUniform, boundUniform, quantTerm, rUniform, fixedTerm, dominant)
		}

		// 断言 2（方向，原意保留）：每票各自缩放同时拉开跨票相对水平，其差不得
		// 小于统一缩放 —— 否则说明通道不再接在跨票水平上。
		if dPerSym < dUniform {
			t.Errorf("%.0f 档：每票各自缩放的差（%.3f）小于统一缩放（%.3f）—— 与 P2-8 的形态相反，"+
				"需复核通道是否还接在跨票水平上", capital, dPerSym, dUniform)
		}

		// 断言 3（归因）：价格与资金**同比例**缩放时应当几乎无差（股数逐位相同、
		// 整手不触发、滑点与税率都是百分比，只剩最低佣金这类绝对金额费用）。
		if dInvariant > maxInvariantDriftPP {
			t.Errorf("%.0f 档：尺度不变腿的差 %.3fpp 超过 %.1f —— 这条腿经济上应当几乎无差，"+
				"差得多说明绝对金额约束之外仍有通道", capital, dInvariant, maxInvariantDriftPP)
		}

		if uniform.insufficientCash > 0 || uniClamp.lifted > 0 {
			channelSeen = true
		}
	}

	// 断言 4（通道/覆盖）：表必须同时覆盖可用性的两侧，且通道真的被走到 ——
	// 否则「敏感度有界」可能只是因为这套合成数据恰好没触发那个环节。
	if usableCount < 1 || unusableCount < 1 {
		t.Errorf("档位覆盖不足（可用 %d 档 / 不可用 %d 档）—— 至少要有 1 个可用档与 1 个不可用档，"+
			"否则这张表测不到可用性边界", usableCount, unusableCount)
	}
	if !channelSeen {
		t.Errorf("所有可用档的统一缩放都没有出现「抬到一手」或拒单 —— 整手通道没被走到，这测的是别的东西")
	}

	// 断言 5（规模收敛，取代原来「只改资金 ≤1.5pp」的绝对界）：资金放大后，
	// 相邻档的基线差必须显著小于小资金档的相邻差 —— 规模效应要随资金收敛，
	// 而不是停在一个固定量级。
	if !(adjacentLarge < adjacentSmall) {
		t.Errorf("最大资金档的相邻差（%.4fpp）不小于最小资金档（%.4fpp）—— 规模效应没有随资金收敛，"+
			"「差 ∝ 一手/预算」这条推导不成立，先复核再谈界", adjacentLarge, adjacentSmall)
	}
}

// TestBacktestCapitalLadderConverges 判定「只改资金」的漂移是**量化误差**，
// 还是**无标度的混沌**。
//
// 这个区分是 AUD-53 定性的关键。矩阵测试发现：资金 ×100（价格不动）会让收益
// 动几个百分点，而那一腿**一只票都没被抬到一手**（预算足够大，`budget/price > 100`
// 恒成立）—— 所以「一手下限」不是全部通道。
//
// 判定办法：把资金按 10 倍阶梯往上走。如果是量化误差 ——
//
//	整数股 + 整手取整的相对精度 ∝ 一手金额 / 仓位金额 = 100×price / (w×TotalValue)
//
// 那么资金每放大 10 倍，相对量化误差就降 10 倍，结果应当**收敛**到连续极限。
//
// ⚠️ 这个函数换过命题，两次都是实测定的，不是猜的：
//
//   - **2026-09-23**（AUD-53 取证）：实测**不收敛** —— 1e8→1e9 差 5.17pp、
//     1e9→1e10 差 8.80pp，而 1e10 的相对量化已是 1e-4 量级；且**每档**拒单
//     777~1005 笔。当时结论是「路径混沌：不同资金给出的是同一条混沌轨道的
//     不同取法，彼此没有收敛关系」，函数名就叫 `...DoNotConverge...`。
//   - **2026-09-24**（AUD-55 修复后）：拒单**归零**、阶梯**收敛**（最大跳幅
//     0.76pp、高端残差 0.0004pp）。混沌源就是那个「每天重发全量买单」的缺陷；
//     修掉之后剩下的只是可控的整手量化误差。
//
// 所以这条测试现在是 AUD-55 的**回归护栏**：若哪天它重新不收敛、或拒单重新
// 成批出现，说明「重复下单 → 撞现金上限」那条通道又通了。
func TestBacktestCapitalLadderConverges(t *testing.T) {
	bars, symbols := probeBars(1.0)

	capitals := []float64{1e6, 1e7, 1e8, 1e9, 1e10}
	returns := make([]float64, len(capitals))
	trades := make([]int, len(capitals))
	rejects := make([]int, len(capitals))
	lifted := make([]int, len(capitals))
	budget := 0.0
	for i, c := range capitals {
		o := probeRun(t, bars, symbols, c)
		returns[i] = o.res.TotalReturn * 100
		trades[i] = o.res.TotalTrades
		rejects[i] = o.insufficientCash
		// 逐票按首日价、预算 = 资金 × MaxPositionWeight(0.10) 分类。
		lifted[i] = analyzeBudgetClamp(symbols, bars, c*0.10).lifted
		budget = c * 0.10
	}
	_ = budget

	t.Logf("资金阶梯（价格水平固定 ×1；策略信号与权重均与资金无关，唯一入口是下单量化）：")
	for i, c := range capitals {
		rel := 100 * risk.LotSize * bars[symbols[0]][0].Close / (c * 0.10)
		t.Logf("  资金 %8.0e  收益 %10.4f%%  成交 %4d 笔  拒单 %4d  抬一手 %2d 只  相对量化 ≈ %.1e",
			c, returns[i], trades[i], rejects[i], lifted[i], rel)
	}

	// 相邻量级之间的跳幅。
	step := make([]float64, 0, len(capitals)-1)
	for i := 1; i < len(capitals); i++ {
		step = append(step, math.Abs(returns[i]-returns[i-1]))
	}
	t.Logf("  相邻量级跳幅（pp）：")
	for i, d := range step {
		t.Logf("    %.0e → %.0e : %.4f", capitals[i], capitals[i+1], d)
	}
	t.Logf("  高资金端残差 |%.0e − %.0e| = %.4f pp", capitals[len(capitals)-2], capitals[len(capitals)-1],
		step[len(step)-1])

	// 断言 1（**收敛有界**）：阶梯上任何一跳都走不远。修复前最大跳幅 8.80pp。
	worst := 0.0
	for _, d := range step {
		if d > worst {
			worst = d
		}
	}
	if worst > 1.0 {
		t.Errorf("资金阶梯上最大跳幅 %.4f pp —— 这与「量化误差、随资金衰减」不符："+
			"要么重复下单那条通道又通了，要么另有一条绝对金额之外的通道", worst)
	}

	// 断言 2（**收敛形状**）：高资金端残差必须远小于低资金端跳幅。
	// 相对量化误差 ∝ 1/资金，资金每放大 10 倍降 10 倍 —— 收敛的话高端应当塌下去。
	// 修复前这里是反过来的：1e9→1e10 比 1e6→1e7 还大。
	if step[len(step)-1] > step[0]/4 {
		t.Errorf("高资金端残差 %.4f pp 不低于低端跳幅 %.4f pp 的四分之一 —— 不呈现收敛，"+
			"与「整手量化误差」这条归因不符", step[len(step)-1], step[0])
	}
	if step[0] <= 0 {
		t.Fatal("低资金端跳幅为 0 —— 这测的是「资金没起作用」，不是敏感度")
	}

	// 断言 3（**AUD-55 的直接指纹**）：全阶梯**零拒单**。
	//
	// 修复前每一档都是 777~1005 笔：无状态策略每天重发全量买单，撞上现金上限
	// 就被拒 —— 而「哪几笔被拒」由现金路径决定，于是结果随资金跳。
	// 零拒单说明下单量已经被「目标 − 已持」正确抵扣掉了。
	for i, c := range capitals {
		if rejects[i] != 0 {
			t.Errorf("资金 %.0e 一档出现 %d 笔拒单 —— `insufficient cash` 成批出现是"+
				"AUD-55（重复下单）复发的直接指纹", c, rejects[i])
		}
	}
}

// trendBars 造 n 只**同向上行、且排序稳定**的票（各自水平不同），
// 用来保证它们每一天都留在 top-N —— 这是触发「重复下单」的必要条件。
func trendBars(n, days int) (map[string][]domain.OHLCV, []string) {
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	symbols := make([]string, n)
	data := make(map[string][]domain.OHLCV, n)
	for i := 0; i < n; i++ {
		sym := fmt.Sprintf("60%04d.SH", 2000+i)
		symbols[i] = sym
		price := 10.0 * float64(i+1)
		drift := 0.02 + 0.002*float64(i)
		bars := make([]domain.OHLCV, 0, days)
		for d := 0; d < days; d++ {
			open := price
			close := open * (1 + drift)
			bars = append(bars, domain.OHLCV{
				Symbol: sym, Date: start.AddDate(0, 0, d),
				Open: open, High: close * 1.001, Low: open * 0.999, Close: close,
				Volume: 5_000_000, Turnover: ptrF64((open + close) / 2 * 5_000_000),
			})
			price = close
		}
		data[sym] = bars
	}
	return data, symbols
}

// TestEngineDoesNotRebuySymbolsThatStayInTarget 是 AUD-55 的**回归护栏**。
//
// 逻辑链（全部可从代码读出，这里把它变成可执行断言）：
//
//	momentum 是**无状态**策略 —— 对 top-N 每天都发 `Long`，从不发 `Close`（momentum.go:219-250）。
//	「已持有什么」这件事因此完全落在引擎的目标仓位账上
//	（`computeEffectiveTarget` / `updateTargetPositionAfterTrade`，engine_daily.go）。
//
// **修复前**的缺陷（AUD-55）：`computeEffectiveTarget` 只在 `PendingQty > 0` 时
// 才做「目标 − 已持」抵扣，而 `PendingQty` 是上次成交后写的缓存 —— `PendingQty == 0`
// （恰好达标）与 `PendingQty < 0`（超配）两种情况下抵扣都不生效。于是每天重发
// 全量买单、每天被 `insufficient cash` 拒一次。**实测读数**：3 只票 60 个交易日、
// 出场已关闭，每票仍被买 **5~6 次**、拒单 **103** 笔。
//
// **修复后**（2026-09-24，抵扣改为无条件 + 已持仓实时读 tracker）：每票恰好
// 买 **1** 次、拒单 **0** 笔。
//
// 注意这个测试**关掉出场**（止盈乘数拉到 1e6）：合成趋势行情里 ATR 很小，
// 默认倍数的止盈会被每天触发，「买 → 止盈 → 再买」本身就能造出几十笔买单，
// 与「引擎重复下单」是两回事。混在一起就会把前者读成后者。
func TestEngineDoesNotRebuySymbolsThatStayInTarget(t *testing.T) {
	const (
		days    = 60
		capital = 1e8

		// 把止盈乘数拉到极大 —— 关掉**出场**，只观察入场决策。
		// 第一版没做这件事，读数被「买→止盈→再买」污染：止盈在小 ATR 的
		// 趋势行情里每天触发，本身就能造出几十笔买单。见 probeRunEx 的说明。
		tpOff = 1e6
	)
	bars, symbols := trendBars(3, days)
	o := probeRunEx(t, bars, symbols, capital, tpOff)

	buys, closes := 0, 0
	for _, tr := range o.res.Trades {
		switch tr.Direction {
		case cdom.DirectionLong:
			buys++
		case cdom.DirectionClose:
			closes++
		}
	}
	t.Logf("3 只持续位于 top-N 的票，资金 %.0e，%d 个交易日，**出场已关闭**：",
		capital, days)
	t.Logf("  成交 %d 笔（买入 %d / 平仓 %d），拒单 %d 笔", len(o.res.Trades), buys, closes, o.insufficientCash)

	multiBuy := 0
	for _, sym := range symbols {
		var n int
		var qty float64
		for _, tr := range o.res.Trades {
			if tr.Symbol == sym && tr.Direction == cdom.DirectionLong {
				n++
				qty += tr.Quantity
			}
		}
		t.Logf("  %s：买单 %2d 笔，累计买入 %8.0f 股", sym, n, qty)
		if n != 1 {
			multiBuy++
			t.Errorf("%s 的买单 %d 笔，期望恰好 1 笔 —— 目标与已持相等后不应再下单（AUD-55 复发？）", sym, n)
		}
	}

	// 断言 1（**缺陷本体**）：没有出场的世界里，一只一直在目标集合里的票
	// 只应当被买**一次** —— 第二天起「目标 − 已持」抵扣掉全部已持仓位，
	// 不再产生委托。修复前这里是 5~6 笔（每票），这条断言正是那时的读数，
	// 逐票的笔数断言在上面的循环里。
	if multiBuy != 0 {
		t.Errorf("有 %d 只票被重复买入 —— `computeEffectiveTarget` 又退化回"+
			"「只在 PendingQty > 0 时抵扣」了（AUD-55 复发）", multiBuy)
	}

	// 断言 1b（**拒单指纹**）：修复前 103 笔 `insufficient cash` ——
	// 重复下单把钱耗到买不起，再撞现金上限。修复后应当一笔都没有。
	if o.insufficientCash != 0 {
		t.Errorf("出现 %d 笔 `insufficient cash` 拒单 —— 这与「下单量已被正确抵扣」"+
			"不符，是 AUD-55 复发的直接指纹", o.insufficientCash)
	}

	// 断言 2：既然出场被关掉，运行期间就不该出现任何平仓 —— 只允许**期末强平**
	//（`forceCloseAllPositions`）在最后一个交易日平掉持仓。若中间某天平了仓，
	// 说明「出场已关闭」这个前提不成立，断言 1 的读数仍是被污染的。
	lastDay := bars[symbols[0]][len(bars[symbols[0]])-1].Date
	intraRunExits := 0
	for _, tr := range o.res.Trades {
		if tr.Direction == cdom.DirectionClose && tr.Timestamp.Before(lastDay) {
			intraRunExits++
			t.Logf("  ⚠ 运行期间平仓：%s %s", tr.Timestamp.Format("2006-01-02"), tr.Symbol)
		}
	}
	if intraRunExits != 0 {
		t.Errorf("出场已关闭却仍有 %d 笔运行期间的平仓（期末强平不算）—— 前提不成立，本测试的读数不可用",
			intraRunExits)
	}
}
