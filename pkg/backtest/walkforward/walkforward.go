package walkforward

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-kit/statistics"
	"tellurion/pkg/backtest/workers"
)

// WalkForwardEngine runs walk-forward validation for a strategy.
type WalkForwardEngine struct {
	// runnerFactory 为每个窗口提供一个执行引擎。
	//
	// 历史：这里曾存一个共享 runner，所有窗口复用同一个 Engine，于是引擎级
	// 缓存（OHLCV / 因子 / 基本面 / 上市日历）跨窗口污染 —— 因子缓存尤其危险，
	// 它是「整体替换」语义（f.cache = combined），窗口 B 的 Warm 会覆盖窗口 A
	// 正在读取的缓存，A 于是读到别的窗口日期区间的因子。
	//
	// QT-12 把那件事修在了引擎里：可变运行态住在一个 run 一个的 runContext，
	// Engine 只持装配期种子。所以本工厂**不再是防污染的必要条件**，
	// 复用同一实例也不会重现那个 bug（防回归的钉子见 run_context_seed_test.go
	// 「A 带财报 / B 不带」那条，它跑的就是共享 Engine）。
	// 工厂保留下来是为了另一件事：每窗口一份干净的 state store 与桥接组件。
	runnerFactory func() (contracts.EngineRunner, error)
	// tradingDays 是本引擎的交易日历来源（SVC-CORE-DATA-RETIRE，2026-11-08）：
	// trading_calendar 表随数据面退役，core 不再直查；装配层注入 Provider 的
	// GetTradingDays（HTTP 数据服务面）即可。未注入时 RunWalkForward fail-loud，
	// 而不是静默生成不出窗口。
	tradingDays func(ctx context.Context, start, end time.Time) ([]time.Time, error)
	logger      zerolog.Logger
}

// SetTradingDaysSource 注入交易日历来源（必须在 RunWalkForward 之前调用）。
func (wf *WalkForwardEngine) SetTradingDaysSource(fn func(ctx context.Context, start, end time.Time) ([]time.Time, error)) {
	wf.tradingDays = fn
}

// NewWalkForwardEngine creates a new WalkForwardEngine.
//
// runnerFactory 为每个窗口返回一个 runner；返回错误时该窗口被跳过，不影响其他
// 窗口。工厂可以返回共享实例 —— QT-12 之后那不会造成跨窗口污染（历史上的
// 污染根因已在引擎内修掉，理由见 WalkForwardEngine.runnerFactory）。
//
// SVC-CORE-RUN-RETIRE（2026-11-09）：`walk_forward_reports` 的持久化腿已退役，
// 本引擎只做计算并把报告返回给调用方，不再持有任何存储句柄。
func NewWalkForwardEngine(runnerFactory func() (contracts.EngineRunner, error), logger zerolog.Logger) *WalkForwardEngine {
	return &WalkForwardEngine{
		runnerFactory: runnerFactory,
		logger:        logger.With().Str("component", "walkforward").Logger(),
	}
}

// WindowParams 是**解析后**的切窗参数：三态已被消解，四个字段一律是生效值。
//
// contracts v0.17.0（AD-5）把 `domain.WalkForwardParams` 的四个字段改成 `*int`：
// nil = 未提供（按默认口径），显式 0 / 负数 = 非法。本包在这里一次性把三态
// 折成值类型，切窗、锁定、比对三处共用同一份解析结果 —— 各算各的必然出现
// 「锁定用默认值、校验用原始值」这类把同一份口径判成改参的分叉。
//
// 默认口径（nil ⇒ 250/60/60；min_train_days 缺省 ⇒ train_days/2）。
type WindowParams struct {
	TrainDays    int `json:"train_days"`
	TestDays     int `json:"test_days"`
	StepDays     int `json:"step_days"`
	MinTrainDays int `json:"min_train_days"`
}

// ResolveWindowParams 把合约的三态窗口参数解析成生效值。
//
// 只有 nil 走默认；显式 0 / 负数由合约的 Validate 点名拒绝（`walk_forward_params.
// train_days 必须是正整数`）。这里**不再**有 `<= 0 ⇒ 填默认` 的兜底 —— 那会把
// 调用方显式写的 0 静默吞成 250，与本版迁移要消灭的正是这件事。
func ResolveWindowParams(p domain.WalkForwardParams) (WindowParams, error) {
	if err := p.Validate(); err != nil {
		return WindowParams{}, err
	}
	out := WindowParams{TrainDays: 250, TestDays: 60, StepDays: 60}
	if p.TrainDays != nil {
		out.TrainDays = *p.TrainDays
	}
	if p.TestDays != nil {
		out.TestDays = *p.TestDays
	}
	if p.StepDays != nil {
		out.StepDays = *p.StepDays
	}
	if p.MinTrainDays != nil {
		out.MinTrainDays = *p.MinTrainDays
	} else {
		out.MinTrainDays = out.TrainDays / 2
	}
	return out, nil
}

// WalkForwardRequest holds parameters for a walk-forward validation run.
type WalkForwardRequest struct {
	Strategy  string   `json:"strategy" binding:"required"`
	StockPool []string `json:"stock_pool" binding:"required"`
	StartDate string   `json:"start_date" binding:"required"`
	EndDate   string   `json:"end_date" binding:"required"`
	// InitialCapital 是初始资金，**必填**（contracts v0.17.0 AD-3）：未填（0）与
	// 显式 0 都拒，不再有「0 ⇒ 1e6」的兜底。
	InitialCapital float64 `json:"initial_capital"`
	// RiskFreeRate 三态（AD-4）：nil = 未提供（引擎按默认口径），显式 0 = 0%
	// 且必须原样传到每个窗口的回测请求 —— 逐窗口填 0 / 填默认值会把「无风险
	// 利率为 0」这个合法配置改写成 3%。
	RiskFreeRate *float64 `json:"risk_free_rate,omitempty"`

	// StrategyParams 是本次 walk-forward 的 run 级参数覆写（QT-68；与
	// contracts.BacktestRequest.StrategyParams 同形）。每个窗口的 train/test
	// 两段回测都**原样带上**它 —— 生效值仍由引擎在 RunBacktest 入口按
	// 「清单默认 ⊕ run 覆写」解析（QT-20），本层不复制合并逻辑。
	StrategyParams map[string]any `json:"strategy_params,omitempty"`

	WalkForwardParams domain.WalkForwardParams `json:"walk_forward_params"`

	// PurgeEmbargo 是训练/测试之间的泄漏隔离带（V-27.P2）。nil = 未配置
	// （零值，历史窗口切分不变）；传了就按 PurgeEmbargoSpec.Validate 严格判，
	// 且算出的折不满足隔离带时整份报告拒绝产出（泄漏 ⇒ 结果作废）。
	PurgeEmbargo *PurgeEmbargoSpec `json:"purge_embargo,omitempty"`

	// TestWindowLock 是锁定后的测试窗计划（V-27.P3）。nil = 未锁定；
	// 传了就按「同一份交易日历重算窗口」校验，参数或折边界任何一处被改都
	// 拒绝本次运行——锁定之后改参再挑一份好看的结果，正是它要挡住的事。
	TestWindowLock *OOSLock `json:"test_window_lock,omitempty"`
}

// RunWalkForward runs a rolling-origin segmented backtest for a strategy
// across consecutive time windows.
//
// intent 是调用方的**口径表态**（CORE-V2-OOS-GAP-ZERO-DIRECT-CALL）：
// `ResearchRun()` = 研究批（允许 gap=0，报告不得当样本外证据）；
// `OOSevidenceRun()` = 证据批（必须带隔离带，gap=0 直接拒）。
// 零值 RunIntent 在入口即报错 —— 不表态的直调正是本单要堵的那条路：
// 报告的样本外标记不在 `domain.WalkForwardReport` 上，只在入口层的自证块里，
// 所以引擎必须自己要求调用方说清「这次要不要签发样本外结论」。
//
// REV-20（名实相符）：这里**没有**参数优化/校准步骤——train 与 test 两段用
// **同一策略、同一参数**各跑一段独立回测（见 runSingleWindow：trainReq 与
// testReq 只差日期区间）。因此本报告是「分时段稳健性概览」（rolling-origin
// evaluation），不是 walk-forward optimization，下面的 degradation /
// overfit score 也只是两段独立回测的比值启发式，**不是**过拟合的统计度量。
// 真正的「train 上优化参数 → test 上验证」流水线是另一个量级的工程
// （参数优化引擎），已另立设计单；在那之前，字段名与文档按事实表述。
//
// Algorithm:
//  1. Get all trading days in [fullStart, fullEnd]
//  2. Build rolling windows: segment A=[a_start, a_end], segment B=[b_start, b_end]
//  3. For each window: run the SAME strategy with the SAME params on segment A,
//     then independently on segment B
//  4. Compute oosVsTrain = segmentB_Sharpe / segmentA_Sharpe for each window
//  5. Aggregate: avg segment-B Sharpe, avg ratio, pass rate, heuristic scores
func (wf *WalkForwardEngine) RunWalkForward(ctx context.Context, intent RunIntent, req WalkForwardRequest) (*domain.WalkForwardReport, error) {
	// 口径表态先于一切取数与切窗：不表态 / 证据批 gap=0 都必须在不产生任何
	// 副作用之前响亮失败，且理由点名到字段（见 run_intent.go）。
	if err := intent.validate(req.PurgeEmbargo); err != nil {
		return nil, err
	}

	// QT-68：strategy_params 的形状校验与同步回测同一道闸门（contracts 的
	// ValidateRunSpec：只接受浅层标量）。放在任何取数之前，直接调用方也能
	// 在启动窗口之前拿到点名错误；HTTP 侧另有 handler 的语义校验（未知键 /
	// 类型 / 范围），二者合起来就是 QT-20 的两层口径。
	if err := (contracts.BacktestRequest{
		Strategy:       req.Strategy,
		StrategyParams: req.StrategyParams,
	}).ValidateRunSpec(); err != nil {
		return nil, fmt.Errorf("walk-forward: %w", err)
	}

	// 三态窗口参数在这里一次性解析（nil ⇒ 默认 250/60/60；显式 0/负数由合约
	// Validate 点名拒绝）。切窗、锁定、比对共用这一份结果。
	params, err := ResolveWindowParams(req.WalkForwardParams)
	if err != nil {
		return nil, fmt.Errorf("walk-forward: %w", err)
	}

	// InitialCapital 必填（AD-3）：这里不再回落到 1e6 —— 兜底会把「未填」变成
	// 一次看起来完全正常、但本金不是调用方意图的 run。
	if req.InitialCapital <= 0 {
		return nil, fmt.Errorf("walk-forward: initial_capital 必填且必须为正有限值（未填与 0 都拒，不再默认 1e6），得到 %v",
			req.InitialCapital)
	}

	startDate, err := time.Parse("2006-01-02", req.StartDate)
	if err != nil {
		return nil, fmt.Errorf("invalid start_date format: %w", err)
	}
	endDate, err := time.Parse("2006-01-02", req.EndDate)
	if err != nil {
		return nil, fmt.Errorf("invalid end_date format: %w", err)
	}

	if wf.tradingDays == nil {
		return nil, fmt.Errorf("walk-forward: trading-days source not configured (inject via SetTradingDaysSource)")
	}
	tradingDays, err := wf.tradingDays(ctx, startDate, endDate)
	if err != nil {
		return nil, fmt.Errorf("failed to get trading days: %w", err)
	}

	if len(tradingDays) < params.TrainDays+params.TestDays {
		return nil, fmt.Errorf("insufficient trading days: need at least %d, got %d",
			params.TrainDays+params.TestDays, len(tradingDays))
	}

	// V-27.P2：隔离带解析放在取数之后、切窗之前 —— 配置非法时不该先白跑一次取数；
	// 而「取的交易日不够放隔离带」在切窗处会以窗口为空/不足响亮失败。
	gap, err := resolvePurgeEmbargo(req.PurgeEmbargo)
	if err != nil {
		return nil, err
	}

	windows, err := wf.buildWindowsWithGap(tradingDays, params, gap)
	if err != nil {
		return nil, err
	}
	if len(windows) == 0 {
		return nil, fmt.Errorf("no walk-forward windows could be generated")
	}
	if err := checkFoldLeakageByDate(windows); err != nil {
		return nil, err
	}

	// V-27.P3：锁定的测试窗必须与本次重算的窗口一致；不一致即拒绝运行。
	if req.TestWindowLock != nil {
		if err := req.TestWindowLock.Verify(tradingDays, req.WalkForwardParams, gap); err != nil {
			return nil, err
		}
	}

	wf.logger.Info().
		Int("windows", len(windows)).
		Int("symbols", len(req.StockPool)).
		Str("range", req.StartDate+" ~ "+req.EndDate).
		Msg("Starting walk-forward validation")

	report := &domain.WalkForwardReport{
		StrategyID: req.Strategy,
		Universe:   fmt.Sprintf("%d symbols", len(req.StockPool)),
		Windows:    make([]*domain.WalkForwardResult, 0, len(windows)),
	}

	results := wf.runWindowsParallel(ctx, req, windows)

	for _, r := range results {
		if r != nil {
			report.Windows = append(report.Windows, r)
		}
	}

	if len(report.Windows) == 0 {
		return nil, fmt.Errorf("all walk-forward windows failed")
	}

	wf.computeAggregateMetrics(report)
	wf.detectOverfitting(report)

	return report, nil
}

// runWindowsParallel executes all walk-forward windows concurrently.
// Each window runs its train + test backtests sequentially (they share the same engine),
// but different windows run in parallel goroutines.
func (wf *WalkForwardEngine) runWindowsParallel(
	ctx context.Context,
	req WalkForwardRequest,
	windows []wfWindow,
) []*domain.WalkForwardResult {
	var mu sync.Mutex
	results := make([]*domain.WalkForwardResult, len(windows))

	// P1-6：固定 worker pool。此前是「每窗口一个 goroutine + 信号量限并发」，
	// goroutine 数 = 窗口数（长回测可以轻松上千）。
	//
	// 窗口之间靠 runContext 隔离（QT-12）：每次 RunBacktest 建一份自己的
	// 缓存，runner 是共享实例也不会互相覆盖 —— 历史上这里靠「每窗口一个
	// 引擎实例」防污染，那个根因已经在引擎里修掉了。
	// train + test 的先后在 runSingleWindow 内部保证，二者共用同一窗口的
	// runner 是刻意的 —— 它们属于同一次拟合/验证，而 L1 OHLCV 缓存按日期
	// 区间合并（不替换），train 段已预热的 bar 对 test 段是净收益。
	const wfConcurrency = 4
	workers.RunWorkers(ctx, wfConcurrency, windows,
		func(ctx context.Context, idx int, w wfWindow) {
			runner, err := wf.runnerFactory()
			if err != nil {
				wf.logger.Warn().Err(err).Int("window", idx+1).
					Msg("Failed to construct runner for window — skipping")
				return
			}
			r := wf.runSingleWindow(ctx, req, idx, len(windows), w, runner)
			mu.Lock()
			results[idx] = r
			mu.Unlock()
		})

	valid := make([]*domain.WalkForwardResult, 0, len(results))
	for _, r := range results {
		if r != nil {
			valid = append(valid, r)
		}
	}
	return valid
}

// runSingleWindow executes train + test backtests for one walk-forward window.
func (wf *WalkForwardEngine) runSingleWindow(
	ctx context.Context,
	req WalkForwardRequest,
	windowIdx int,
	totalWindows int,
	win wfWindow,
	runner contracts.EngineRunner,
) *domain.WalkForwardResult {
	wf.logger.Info().
		Int("window", windowIdx+1).
		Int("total", totalWindows). // REV-20：此前误打 windowIdx，total 恒为 0..n-1 里的下标
		Str("train", win.trainStart.Format("2006-01-02")+"~"+win.trainEnd.Format("2006-01-02")).
		Str("test", win.testStart.Format("2006-01-02")+"~"+win.testEnd.Format("2006-01-02")).
		Msg("Running rolling-origin window (same strategy/params on both segments)")

	// capital 已由 RunWalkForward 校验为必填正数；此处不填默认值。
	capital := req.InitialCapital
	// 三态原样下传：nil 保持 nil（引擎按默认口径），显式 0 保持 0（0%）。
	riskFree := req.RiskFreeRate

	trainReq := contracts.BacktestRequest{
		Strategy:       req.Strategy,
		StockPool:      req.StockPool,
		StartDate:      win.trainStart.Format("2006-01-02"),
		EndDate:        win.trainEnd.Format("2006-01-02"),
		InitialCapital: capital,
		RiskFreeRate:   riskFree,
		StrategyParams: req.StrategyParams,
	}

	testReq := contracts.BacktestRequest{
		Strategy:       req.Strategy,
		StockPool:      req.StockPool,
		StartDate:      win.testStart.Format("2006-01-02"),
		EndDate:        win.testEnd.Format("2006-01-02"),
		InitialCapital: capital,
		RiskFreeRate:   riskFree,
		StrategyParams: req.StrategyParams,
	}

	if runner == nil {
		wf.logger.Warn().Int("window", windowIdx+1).
			Msg("Runner factory returned a nil runner — skipping window")
		return nil
	}

	trainResp, err := runner.RunBacktest(ctx, trainReq)
	if err != nil {
		wf.logger.Warn().Err(err).Int("window", windowIdx+1).Msg("Train backtest failed")
		return nil
	}

	testResp, err := runner.RunBacktest(ctx, testReq)
	if err != nil {
		wf.logger.Warn().Err(err).Int("window", windowIdx+1).Msg("Test backtest failed")
		return nil
	}

	trainBR, err := wf.toBacktestResult(trainResp)
	if err != nil {
		// 回执格式非法（例如 max_drawdown_date 不是日期）不是「无回撤」：
		// 明确报错并丢掉这一折，不让坏回执伪装成合法结果。
		wf.logger.Error().Err(err).Int("window", windowIdx+1).
			Msg("Malformed train backtest response — dropping window")
		return nil
	}
	testBR, err := wf.toBacktestResult(testResp)
	if err != nil {
		wf.logger.Error().Err(err).Int("window", windowIdx+1).
			Msg("Malformed test backtest response — dropping window")
		return nil
	}

	trainSharpe := trainBR.SharpeRatio
	testSharpe := testBR.SharpeRatio
	// REV-20 语义澄清：两段是**同参数独立回测**，这个比值只回答「B 段行情里
	// 策略表现是 A 段的几倍」，不回答「有没有过拟合」——没有优化步骤就
	// 谈不上 in-sample 拟合。字段名 OOSvsTrain 是历史遗留（json tag 不动，
	// 避免破坏 API 兼容），含义以此注释为准。
	oosVsTrain := math.NaN()
	if trainSharpe > 1e-9 {
		oosVsTrain = testSharpe / trainSharpe
	}

	return &domain.WalkForwardResult{
		WindowIndex:     windowIdx + 1,
		TrainStart:      win.trainStart.Format("2006-01-02"),
		TrainEnd:        win.trainEnd.Format("2006-01-02"),
		TestStart:       win.testStart.Format("2006-01-02"),
		TestEnd:         win.testEnd.Format("2006-01-02"),
		TrainResult:     trainBR,
		TestResult:      testBR,
		TrainSharpe:     trainSharpe,
		TestSharpe:      testSharpe,
		TestReturn:      testBR.AnnualReturn,
		TestMaxDrawdown: testBR.MaxDrawdown,
		OOSvsTrain:      oosVsTrain,
	}
}

// computeAggregateMetrics calculates summary statistics from all windows.
func (wf *WalkForwardEngine) computeAggregateMetrics(report *domain.WalkForwardReport) {
	n := len(report.Windows)
	if n == 0 {
		return
	}

	var sumTestSharpe, sumTestReturn, sumTestMaxDD, sumDegradation float64
	var sharpes []float64
	degradations := make([]float64, 0, n)
	positiveCount := 0

	for _, w := range report.Windows {
		sumTestSharpe += w.TestSharpe
		sumTestReturn += w.TestReturn
		sumTestMaxDD += w.TestMaxDrawdown
		sumDegradation += w.OOSvsTrain
		sharpes = append(sharpes, w.TestSharpe)
		if !math.IsNaN(w.OOSvsTrain) {
			degradations = append(degradations, w.OOSvsTrain)
		}
		if w.TestSharpe > 0 {
			positiveCount++
		}
	}

	fn := float64(n)
	report.AvgTestSharpe = sumTestSharpe / fn
	report.AvgTestReturn = sumTestReturn / fn
	report.AvgTestMaxDD = sumTestMaxDD / fn
	report.AvgDegradation = sumDegradation / fn
	report.PassRate = float64(positiveCount) / fn

	report.StdTestSharpe = statistics.SampleStdDev(sharpes)
	if len(degradations) > 0 {
		report.StdDegradation = statistics.SampleStdDev(degradations)
	}

	report.OverallPass = report.AvgTestSharpe > 0.5 && report.AvgDegradation < 0.7
}

// detectOverfitting 把分段比值压成 0~1 的启发式分数。
//
// REV-20 语义澄清：本函数**不是**过拟合的统计检验——输入的两段 Sharpe 来自
// 同参数独立回测，不存在 in-sample 拟合，「过拟合」无从谈起。分数度量的是
// 「B 段相对 A 段的衰减程度」这一稳健性启发式；等真正的参数优化引擎落地
// （train 上拟合、test 上验证），这里才有资格叫 overfit detection。名称
// detectOverfitting 与 OverfitScore/ProbNoOverfit 字段是历史遗留（json tag
// 不动），改名的 API 破坏面由 (b) 设计单一并评估。
func (wf *WalkForwardEngine) detectOverfitting(report *domain.WalkForwardReport) {
	n := len(report.Windows)
	if n < 2 {
		report.OverfitScore = 0.5
		report.ProbNoOverfit = 0.5
		report.StabilityScore = 0.5
		return
	}

	avgDegrade := report.AvgDegradation
	stdDegrade := report.StdDegradation
	avgOOS := report.AvgTestSharpe
	stdOOS := report.StdTestSharpe

	overfitScore := 0.0

	if avgDegrade >= 1.0 {
		overfitScore = 0.0
	} else if avgDegrade >= 0.7 {
		overfitScore = 0.2
	} else if avgDegrade >= 0.5 {
		overfitScore = 0.5
	} else if avgDegrade >= 0.3 {
		overfitScore = 0.75
	} else {
		overfitScore = 1.0
	}

	if stdDegrade > 0.3 && n > 2 {
		punishment := math.Min(stdDegrade*1.5, 0.25)
		overfitScore += punishment
	}
	overfitScore = math.Min(overfitScore, 1.0)

	negativeWindows := 0
	for _, w := range report.Windows {
		if w.TestSharpe < 0 {
			negativeWindows++
		}
	}
	negativeRatio := float64(negativeWindows) / float64(n)
	if negativeRatio > 0.5 {
		overfitScore = math.Max(overfitScore, 0.8)
	}

	report.OverfitScore = overfitScore

	probNoOverfit := 1.0 - overfitScore
	if avgOOS > 1.0 && stdOOS < avgOOS*0.5 {
		probNoOverfit = math.Min(probNoOverfit+0.15, 1.0)
	}
	if report.PassRate > 0.8 {
		probNoOverfit = math.Min(probNoOverfit+0.10, 1.0)
	}
	report.ProbNoOverfit = probNoOverfit

	cv := 0.0
	if avgOOS > 1e-9 {
		cv = stdOOS / avgOOS
	}
	stability := 1.0 / (1.0 + cv*3.0)
	if n >= 5 {
		halfN := float64(n / 2)
		firstHalf := report.Windows[:n/2]
		secondHalf := report.Windows[n/2:]

		var firstSum, secondSum float64
		for _, w := range firstHalf {
			firstSum += w.TestSharpe
		}
		for _, w := range secondHalf {
			secondSum += w.TestSharpe
		}
		firstAvg := firstSum / halfN
		secondAvg := secondSum / halfN

		drift := math.Abs(firstAvg - secondAvg)
		if avgOOS > 1e-9 {
			driftNorm := drift / avgOOS
			stability *= (1.0 - math.Min(driftNorm*0.5, 0.3))
		}
	}
	report.StabilityScore = math.Max(0.0, math.Min(stability, 1.0))
}

// wfWindow represents a single walk-forward window.
type wfWindow struct {
	trainStart, trainEnd time.Time
	testStart, testEnd   time.Time
}

// buildWindows 是「未配置隔离带」的入口（V-27.P2 之前的历史切分），
// 等价于 gap 零值；带 purge/embargo 的切分走 buildWindowsWithGap。
func (wf *WalkForwardEngine) buildWindows(days []time.Time, params WindowParams) []wfWindow {
	windows, _ := wf.buildWindowsWithGap(days, params, PurgeEmbargoSpec{})
	return windows
}

// buildWindowsWithGap 按隔离带切窗；折违反隔离带时返回错误（泄漏 ⇒ 结果作废）。
//
// 入参是**已解析**的 WindowParams：三态消解与显式 0 的拒绝都在
// ResolveWindowParams 完成，这里只做切分。
//
// gap 为零值时与历史切分逐位一致：trainEnd = startIdx+TrainDays-1、
// testStart = trainEnd+1、testEnd = trainEnd+TestDays。
//
// 配置隔离带后：
//   - purge 从训练段**尾部**扣除（训练标签的重叠保护区），
//   - embargo 让测试段再往后空出（训练执行残留的保护带）。
//
// 尾部不足一整段测试时与历史行为同口径：允许至少 TestDays/2 的残段，
// 但残段同样必须满足隔离带 —— 不允许用「最后一折太短」当理由泄漏。
//
// contracts v0.17.0（AD-5）之后**不再有 expanding（步长为 0）分支**：显式
// step_days=0 是非法参数（400），省略则取默认 60。此前 `StepDays == 0 ⇒
// 锚定起点扩窗` 是「0 值即语义」的一处，与「显式 0 必须被拒」直接冲突。
func (wf *WalkForwardEngine) buildWindowsWithGap(
	days []time.Time,
	params WindowParams,
	gap PurgeEmbargoSpec,
) ([]wfWindow, error) {
	if params.TrainDays <= 0 || params.TestDays <= 0 || params.StepDays <= 0 {
		// 理论上不可达（ResolveWindowParams 已拒）；保留作防御，不填默认值。
		return nil, fmt.Errorf("walk-forward: 窗口参数必须为正（train=%d test=%d step=%d）",
			params.TrainDays, params.TestDays, params.StepDays)
	}
	if gap.PurgeDays >= params.TrainDays {
		return nil, fmt.Errorf(
			"walk-forward: purge_days=%d 吃掉全部训练窗（train_days=%d）—— 没有训练样本可拟合，拒绝切窗",
			gap.PurgeDays, params.TrainDays)
	}

	var windows []wfWindow
	totalNeed := params.TrainDays + params.TestDays + gap.Gap()

	step := params.StepDays

	for startIdx := 0; startIdx+totalNeed <= len(days); startIdx += step {
		trainEndIdx := startIdx + params.TrainDays - 1

		span := foldSpan{
			trainFrom: startIdx,
			trainTo:   trainEndIdx - gap.PurgeDays,
			testFrom:  trainEndIdx + 1 + gap.EmbargoDays,
		}
		span.testTo = span.testFrom + params.TestDays - 1

		if span.testTo >= len(days) {
			span.testTo = len(days) - 1
			if span.testLen() < params.TestDays/2 {
				continue
			}
		}

		if err := checkFoldLeakage(span, gap); err != nil {
			return nil, fmt.Errorf("第 %d 个起始下标：%w", startIdx, err)
		}
		if span.trainLen() < params.MinTrainDays {
			continue
		}

		windows = append(windows, wfWindow{
			trainStart: days[span.trainFrom],
			trainEnd:   days[span.trainTo],
			testStart:  days[span.testFrom],
			testEnd:    days[span.testTo],
		})
	}

	return windows, nil
}

// ParseDrawdownDate 解析回执里的最深回撤日（`YYYY-MM-DD`）。
//
//	""   ⇒ (nil, nil)：全期无回撤（AD-8 的 nil 语义）
//	合法 ⇒ (&t, nil)
//	其它 ⇒ (nil, error)
//
// 第三条是重点：解析失败**不能**静默吞成 nil —— 那会让「回执格式坏了」与
// 「全期没有回撤」在报告里同形，一份格式错误的回执被当成合法结果入账。
// walk-forward 与批量两条回执解析共用这一份，不各写一遍。
func ParseDrawdownDate(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return nil, fmt.Errorf("回执的 max_drawdown_date=%q 不是 YYYY-MM-DD：%w", raw, err)
	}
	return &parsed, nil
}

// toBacktestResult converts a BacktestResponse to a BacktestResult.
//
// 返回 error 的唯一入口是 MaxDrawdownDate 格式非法：调用方据此把这一折判为
// 失败，而不是当成「无回撤」继续算。
func (wf *WalkForwardEngine) toBacktestResult(r *contracts.BacktestResponse) (*domain.BacktestResult, error) {
	if r == nil {
		return nil, nil
	}
	maxDDDate, err := ParseDrawdownDate(r.MaxDrawdownDate)
	if err != nil {
		return nil, fmt.Errorf("walk-forward: %w", err)
	}
	var completedAt time.Time
	if r.CompletedAt != "" {
		completedAt, _ = time.Parse(time.RFC3339, r.CompletedAt)
	}
	var startedAt time.Time
	if r.StartedAt != "" {
		startedAt, _ = time.Parse(time.RFC3339, r.StartedAt)
	}

	return &domain.BacktestResult{
		StartDate:       startedAt,
		EndDate:         completedAt,
		TotalReturn:     r.TotalReturn,
		AnnualReturn:    r.AnnualReturn,
		SharpeRatio:     r.SharpeRatio,
		SortinoRatio:    r.SortinoRatio,
		MaxDrawdown:     r.MaxDrawdown,
		MaxDrawdownDate: maxDDDate,
		WinRate:         r.WinRate,
		TotalTrades:     r.TotalTrades,
		WinTrades:       r.WinTrades,
		LoseTrades:      r.LoseTrades,
		AvgHoldingDays:  r.AvgHoldingDays,
		CalmarRatio:     r.CalmarRatio,
		PortfolioValues: r.PortfolioValues,
		Trades:          r.Trades,
	}, nil
}

// stdDev was migrated to statistics.SampleStdDev in ODR-013 P1-21.
// Callers now use the shared helper directly.
