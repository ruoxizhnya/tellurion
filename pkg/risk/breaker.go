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
	"context"
	"fmt"
	"strings"
	"time"
)

// BreakerConfig 是熔断阈值，按**指针三态**声明（与 contracts
// `ParameterBounds.max_drawdown_limit` / `daily_loss_limit` 同一口径）：
//
//   - 指针为 nil = 该维**未登记** ⇒ 不可判（既不是「未超限」，也不是「关闭」）；
//   - 指针非 nil = 该维生效，取值必须落在 (0,1]；**显式 0 非法** —— 0 既不是
//     「未登记」也不是「关闭」，用 0 当开关会让读的人分不清三件事；
//   - 真要故意关闭某维，用独立开关 `DisableMaxLoss` / `DisableDailyLoss`。
//
// 2026-12-01 订正：此前 `0 = 该维不启用` 与上游契约冲突，已删除。熔断门的
// 三种结局必须分得开：判过没超限 / 判过超限 / 不可判。
type BreakerConfig struct {
	// MaxDrawdown 是最大回撤熔断阈值（0.1 = 10%）；nil = 未登记。
	MaxDrawdown *float64
	// DailyLossLimit 是单日亏损熔断阈值（0.05 = 5%）；nil = 未登记。
	DailyLossLimit *float64
	// DisableMaxLoss 是「故意关闭回撤熔断」的显式开关（与 MaxDrawdown 互斥）。
	DisableMaxLoss bool
	// DisableDailyLoss 是「故意关闭日亏熔断」的显式开关（与 DailyLossLimit 互斥）。
	DisableDailyLoss bool
	// TakeoverOnly 声明本链的熔断门**只裁决接管态**，不判阈值是否超限。
	//
	// 用途（2026-12-01 手工单接线）：接管态已是持久化真相（`quant.risk_breaker_state`），
	// 而阈值触发要上游权益观测生产者（今天没有）。此时本门能回答的是「账户现在是否
	// 处于接管态」——active ⇒ 拒、读不到 ⇒ 拒、clear ⇒ 通过，且**通过只代表「未接管」，
	// 不代表「今天亏得不多」**。把这句话写进配置、启动日志与逐门 reason，避免 pass 被
	// 读成「熔断判过了」。
	TakeoverOnly bool
}

// HasAnyDimension 报告本配置是否声明了至少一个维度（登记值或显式关闭）。
//
// 全零值 = 本链没有熔断门；这不等于「熔断通过」，装配层据此决定是否装配这道门。
func (c BreakerConfig) HasAnyDimension() bool {
	return c.TakeoverOnly || c.MaxDrawdown != nil || c.DailyLossLimit != nil || c.DisableMaxLoss || c.DisableDailyLoss
}

// MissingThresholds 返回**未登记且未显式关闭**的维度（冻结顺序）。
//
// 非空即表示本熔断器**不可判**：判过的维度可以给出「没超限 / 超限」，但整道门
// 不得报通过（不可判 ≠ 未超限）。
func (c BreakerConfig) MissingThresholds() []string {
	var missing []string
	if c.MaxDrawdown == nil && !c.DisableMaxLoss {
		missing = append(missing, "max_drawdown")
	}
	if c.DailyLossLimit == nil && !c.DisableDailyLoss {
		missing = append(missing, "daily_loss")
	}
	return missing
}

// Validate 校验阈值可用。
func (c BreakerConfig) Validate() error {
	if !c.HasAnyDimension() {
		return fmt.Errorf("risk: 熔断阈值全未登记且没有显式关闭开关 —— 一个什么都不判的熔断器不允许装配（未登记 ≠ 关闭）")
	}
	if err := validateBreakerThreshold("max_drawdown", c.MaxDrawdown); err != nil {
		return err
	}
	if err := validateBreakerThreshold("daily_loss", c.DailyLossLimit); err != nil {
		return err
	}
	if c.MaxDrawdown != nil && c.DisableMaxLoss {
		return fmt.Errorf("risk: max_drawdown 同时登记了阈值 %v 又声明关闭 —— 三态只能取其一", *c.MaxDrawdown)
	}
	if c.DailyLossLimit != nil && c.DisableDailyLoss {
		return fmt.Errorf("risk: daily_loss 同时登记了阈值 %v 又声明关闭 —— 三态只能取其一", *c.DailyLossLimit)
	}
	return nil
}

// validateBreakerThreshold 校验单个已登记维度：(0,1] 且有限；0 不是「关闭」。
func validateBreakerThreshold(name string, v *float64) error {
	if v == nil {
		return nil
	}
	if !finite(*v) || *v <= 0 || *v > 1 {
		return fmt.Errorf(
			"risk: %s 阈值必须落在 (0,1] 内的有限值，得到 %v —— 显式 0 不是「关闭」（关闭请用显式开关），nil 才是「未登记」",
			name, *v)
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
	trippedAt time.Time

	// ── 持久化接管态（V-36.P3 重启语义）──────────────────────────────
	// 进程内状态重启即归零，实盘不可接受。接上 `TakeoverStore` 后：
	//   - trip 落库失败会返回 error（内存仍保持接管，宁可重复拦也不静默解封）；
	//   - `LoadTakeover` 在读失败时把状态置为 unknown，`CheckOpen` 必须拒绝；
	//   - 解除只能 `ReleaseBy`（落库成功才改内存），旧的 `Release` 在挂 store 时拒绝。
	takeoverStore TakeoverStore
	takeoverScope string
	status        TakeoverStatus
	releasedAt    time.Time
	releasedBy    string
	releaseReason string
}

// NewBreakerState 构造熔断状态机；配置不可用即失败。
func NewBreakerState(cfg BreakerConfig) (*BreakerState, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &BreakerState{cfg: cfg, status: TakeoverClear}, nil
}

// Config 返回生效配置。
func (s *BreakerState) Config() BreakerConfig { return s.cfg }

// Observe 记一个观测点并做触发判定。
//
// 三条入参校验（都是「事实坏了就别判」的情形）：
//   - 日期必须严格递增：同一天两个观测点会让「单日亏损」无定义；
//   - 回撤/日亏必须是 [0,1] 内的有限数：NaN 会把比较静默变成 false（等于永不熔断）；
//   - 权益必须有限（只做记录，不参与判定）。
//
// 触发时若已挂持久化存储，会同步落库；落库失败返回 error，但**内存保持接管**
// （宁可重启后重复拦，也不在落库失败时假装没触发）。
func (s *BreakerState) Observe(in BreakerInput) error {
	return s.ObserveContext(context.Background(), in)
}

// ObserveContext 是 Observe 的带 ctx 版本（落库走调用方预算）。
func (s *BreakerState) ObserveContext(ctx context.Context, in BreakerInput) error {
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
	reason := s.tripReason(in)
	if reason == "" {
		return nil
	}

	s.tripped = true
	s.trippedBy = reason
	s.trippedAt = in.Date
	s.status = TakeoverActive

	if s.takeoverStore != nil {
		if err := s.takeoverStore.RecordBreakerTrip(ctx, TakeoverTrip{
			Scope:      s.takeoverScope,
			ObservedAt: in.Date,
			TrippedBy:  reason,
			Input:      in,
		}); err != nil {
			return fmt.Errorf("risk: 熔断已触发（%s），但接管标志未落库：%w —— 重启后会丢失接管态", reason, err)
		}
	}
	return nil
}

// tripReason 按已登记维度判定触发原因；未登记且未关闭的维度不参与比较（不可判
// 由 `CheckOpen` 统一报出，不在观测路径上冒充「没超限」）。
func (s *BreakerState) tripReason(in BreakerInput) string {
	if s.cfg.MaxDrawdown != nil && in.Drawdown >= *s.cfg.MaxDrawdown {
		return fmt.Sprintf("max_drawdown %.6f >= %.6f", in.Drawdown, *s.cfg.MaxDrawdown)
	}
	if s.cfg.DailyLossLimit != nil && in.DailyLoss >= *s.cfg.DailyLossLimit {
		return fmt.Sprintf("daily_loss %.6f >= %.6f", in.DailyLoss, *s.cfg.DailyLossLimit)
	}
	return ""
}

// Tripped 报告当前是否**已知**处于熔断接管态（unknown 时返回 false，判定请走
// `CheckOpen` 或 `Takeover().Status`）。
func (s *BreakerState) Tripped() bool { return s != nil && s.tripped }

// TrippedBy 返回首次触发的原因（未触发时为空）。
func (s *BreakerState) TrippedBy() string { return s.trippedBy }

// Drawdown 返回最近一个观测点的回撤（正数跌幅）。
func (s *BreakerState) Drawdown() float64 { return s.lastDrawdown }

// CheckOpen 判定熔断接管态下是否允许新开仓/加仓。
//
// 三种结局必须分得开：
//   - 判过、没超限 ⇒ nil；
//   - 判过、超限（接管中）⇒ 拒绝并点明触发原因；
//   - 不可判（阈值未登记 / 接管状态不可读）⇒ **拒绝**并点明缺什么。
//
// 不可判不是「没超限」：缺一个维度就整道门不能报通过。
//
// `TakeoverOnly` 时只裁决接管态（active / unknown / clear），不再要求阈值登记：
// 阈值触发归上游 `Observe`，本链不冒充判过。
func (s *BreakerState) CheckOpen() error {
	if s == nil {
		return fmt.Errorf("risk: 熔断状态机未装配 —— 缺闸门不等于放行")
	}
	if s.statusOrClear() == TakeoverUnknown {
		return fmt.Errorf("risk: 熔断接管状态不可读 —— 未知不等于未接管，拒绝新开仓/加仓")
	}
	if s.tripped {
		return fmt.Errorf("risk: 熔断接管中（%s）—— 只允许减仓/平仓，禁止新开仓/加仓", s.trippedBy)
	}
	if s.cfg.TakeoverOnly {
		return nil
	}
	if missing := s.cfg.MissingThresholds(); len(missing) > 0 {
		return fmt.Errorf("risk: 熔断不可判（阈值未登记：%s）—— 不可判不等于未超限，拒绝新开仓/加仓",
			strings.Join(missing, ", "))
	}
	return nil
}

// TakeoverUnadjudicatedReason 是 `TakeoverOnly` 模式下「查过但没判完」的原因。
//
// 为什么 `clear` 只能算 `not_evaluated`：本门要判的是「该不该熔断」，而阈值触发
// 必须有权益观测生产者。接管态只是其中一个**必要**条件 —— 查过一半就报 `pass`，
// 等于把「有没有被接管」冒充成「熔断门判过了」。状态上必须分得开。
func (s *BreakerState) TakeoverUnadjudicatedReason() string {
	return "接管态已核查为 clear（持久化真相 quant.risk_breaker_state）；" +
		"阈值触发因无权益观测生产者为不可判 —— 查过的部分不等于整道门判过"
}

// Release 显式解除接管，必须给出理由（审计留痕）。
//
// 刻意**不**提供「回撤收敛即自动解除」：自动解除等于没有接管，而恢复是否成立
// 需要人工/演练证据（I-V36.P6）。
//
// 2026-12-01 起：一旦挂了持久化存储，本方法**拒绝执行** —— 解除必须经
// `ReleaseBy(actor, reason)` 落库留痕，否则会出现「内存解封、库里仍在接管」
// 或「重启后自动解封」两种无痕路径。
func (s *BreakerState) Release(reason string) error {
	if s == nil {
		return fmt.Errorf("risk: 熔断状态机未装配")
	}
	if s.takeoverStore != nil {
		return fmt.Errorf("risk: 接管状态已持久化 —— 解除必须走 ReleaseBy(actor, reason) 留痕（谁/何时/为什么），不接受无痕解除")
	}
	if !s.tripped {
		return fmt.Errorf("risk: 当前未处于熔断接管态，无需解除")
	}
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("risk: 解除熔断必须给出理由（无恢复证据不得解除）")
	}
	s.tripped = false
	s.trippedBy = ""
	s.status = TakeoverClear
	return nil
}

// ratioInUnit 报告 v 落在 [0,1] 且有限。
func ratioInUnit(v float64) bool {
	return finite(v) && v >= 0 && v <= 1
}
