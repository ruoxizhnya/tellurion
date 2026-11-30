package risk

// V-36.P1 / V-36.P3 的最小可验收切片：**熔断状态与接管判定**。
//
// 与 ADR-048 的边界（不遵守就会变成第二套净值口径）：
//   - 净值/权益的唯一来源是组合状态机（`pkg/backtest/tracker`）；**回撤的唯一公式**
//     是 core `pkg/backtest/metrics.CalculateMaxDrawdown`（D1/D2）。
//   - 因此本文件**不**持有权益曲线、**不**自己算回撤：`Observe` 收的是已经由
//     metrics 侧算好的观测量（`BreakerInput`）。在 risk 内重算净值正是 ADR-048 D6
//     判定的违规形态；把观测值当事实收进来，规则层就只剩阈值判定。
//
// 接管语义（V-36.P3）：熔断后**确定性执掌** —— 禁止新开仓/加仓，减仓与平仓不受限
// （风控锁住止损就是把风险做成了风险）。解除只能显式 `Release` 并留下理由，
// 不做「回撤恢复就自动解除」（无恢复证据不得解除，I-V36.P6）。

import (
	"fmt"
	"time"
)

// BreakerConfig 是熔断阈值。两个阈值任一为 0 = 该维度不启用；两者都 0 视为配置
// 无效（一个什么都不拦的熔断器不该被装配进来充数）。
type BreakerConfig struct {
	// MaxDrawdown 是最大回撤阈值（0.1 = 10%）。
	MaxDrawdown float64
	// DailyLossLimit 是单日亏损阈值（0.05 = 5%）。
	DailyLossLimit float64
}

// Validate 校验阈值可用。
func (c BreakerConfig) Validate() error {
	if c.MaxDrawdown == 0 && c.DailyLossLimit == 0 {
		return fmt.Errorf("risk: 熔断阈值全为 0 —— 一个什么都拦不住的熔断器不允许装配")
	}
	if c.MaxDrawdown < 0 || c.MaxDrawdown > 1 {
		return fmt.Errorf("risk: MaxDrawdown 必须落在 (0,1]，得到 %v", c.MaxDrawdown)
	}
	if c.DailyLossLimit < 0 || c.DailyLossLimit > 1 {
		return fmt.Errorf("risk: DailyLossLimit 必须落在 (0,1]，得到 %v", c.DailyLossLimit)
	}
	return nil
}

// BreakerInput 是一个观测点，两个比例都以**正数跌幅**计（0.3 = 跌 30%）。
//
// 两者都由上游算好：`Drawdown` 的口径是 `pkg/backtest/metrics.CalculateMaxDrawdown`
// （该函数按负数返回，调用方取反后传入），`DailyLoss` 是组合状态机按相邻两日权益
// 算出的当日亏损比例。risk 层不重算，只判阈值。
type BreakerInput struct {
	Date      time.Time
	Equity    float64
	Drawdown  float64
	DailyLoss float64
}

// BreakerState 是熔断状态机。
type BreakerState struct {
	cfg BreakerConfig

	lastDate     time.Time
	lastEquity   float64
	lastDrawdown float64

	tripped bool
	// trippedBy 记录首次触发的原因（审计与回报用），不参与判定。
	trippedBy string
}

// NewBreakerState 构造熔断状态机；配置不可用即失败。
func NewBreakerState(cfg BreakerConfig) (*BreakerState, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &BreakerState{cfg: cfg}, nil
}

// Config 返回生效配置。
func (s *BreakerState) Config() BreakerConfig { return s.cfg }

// Observe 记一个观测点并做触发判定。
//
// 三条入参校验（都是「事实坏了就别判」的情形）：
//   - 日期必须严格递增：同一天两个观测点会让「单日亏损」无定义；
//   - 回撤/日亏必须是 [0,1] 内的有限数：NaN 会把比较静默变成 false（等于永不熔断）；
//   - 权益必须有限（只做记录，不参与判定）。
func (s *BreakerState) Observe(in BreakerInput) error {
	if s == nil {
		return fmt.Errorf("risk: 熔断状态机未装配")
	}
	if !s.lastDate.IsZero() && !in.Date.After(s.lastDate) {
		return fmt.Errorf("risk: 熔断观测点日期必须严格递增（上一点 %s，当前 %s）",
			s.lastDate.Format("2006-01-02"), in.Date.Format("2006-01-02"))
	}
	if !ratioInUnit(in.Drawdown) {
		return fmt.Errorf("risk: 回撤观测值 %v 非法（必须落在 [0,1] 且有限）—— 非法观测不得被当成「未触发」", in.Drawdown)
	}
	if !ratioInUnit(in.DailyLoss) {
		return fmt.Errorf("risk: 日亏观测值 %v 非法（必须落在 [0,1] 且有限）", in.DailyLoss)
	}
	if !finite(in.Equity) {
		return fmt.Errorf("risk: 权益观测值 %v 非法（必须有限）", in.Equity)
	}

	s.lastDate = in.Date
	s.lastEquity = in.Equity
	s.lastDrawdown = in.Drawdown

	if s.tripped {
		return nil // 已接管：保持接管态，不因后续观测变化自动解除
	}
	if s.cfg.MaxDrawdown > 0 && in.Drawdown >= s.cfg.MaxDrawdown {
		s.tripped = true
		s.trippedBy = fmt.Sprintf("max_drawdown %.6f >= %.6f", in.Drawdown, s.cfg.MaxDrawdown)
		return nil
	}
	if s.cfg.DailyLossLimit > 0 && in.DailyLoss >= s.cfg.DailyLossLimit {
		s.tripped = true
		s.trippedBy = fmt.Sprintf("daily_loss %.6f >= %.6f", in.DailyLoss, s.cfg.DailyLossLimit)
	}
	return nil
}

// Tripped 报告当前是否处于熔断接管态。
func (s *BreakerState) Tripped() bool { return s != nil && s.tripped }

// TrippedBy 返回首次触发的原因（未触发时为空）。
func (s *BreakerState) TrippedBy() string { return s.trippedBy }

// Drawdown 返回最近一个观测点的回撤（正数跌幅）。
func (s *BreakerState) Drawdown() float64 { return s.lastDrawdown }

// CheckOpen 判定熔断接管态下是否允许新开仓/加仓。
func (s *BreakerState) CheckOpen() error {
	if s == nil {
		return fmt.Errorf("risk: 熔断状态机未装配 —— 缺闸门不等于放行")
	}
	if !s.tripped {
		return nil
	}
	return fmt.Errorf("risk: 熔断接管中（%s）—— 只允许减仓/平仓，禁止新开仓/加仓", s.trippedBy)
}

// Release 显式解除接管，必须给出理由（审计留痕）。
//
// 刻意**不**提供「回撤收敛即自动解除」：自动解除等于没有接管，而恢复是否成立
// 需要人工/演练证据（I-V36.P6）。
func (s *BreakerState) Release(reason string) error {
	if s == nil {
		return fmt.Errorf("risk: 熔断状态机未装配")
	}
	if !s.tripped {
		return fmt.Errorf("risk: 当前未处于熔断接管态，无需解除")
	}
	if reason == "" {
		return fmt.Errorf("risk: 解除熔断必须给出理由（无恢复证据不得解除）")
	}
	s.tripped = false
	s.trippedBy = ""
	return nil
}

// ratioInUnit 报告 v 落在 [0,1] 且有限。
func ratioInUnit(v float64) bool {
	return finite(v) && v >= 0 && v <= 1
}
