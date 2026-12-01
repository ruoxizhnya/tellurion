package risk

// V-42.P4 的否决类第一道：**输入新鲜度**（实现设计 I-V42.P4 里那句「陈旧的预测」）。
//
// 它是**否决**不是裁剪：过期的预测/行情不能靠「把权重调小」变得可用——那只会让一个
// 已经失效的判断以更小的规模继续影响账户。命中即拒，不产出权重。
//
// 三条纪律：
//   - **缺时戳 ≠ 新鲜**：`MarketDataAsOf` 零值直接拒绝。没有时戳的输入无法证明自己
//     没过期，把它当新鲜等于把「不知道」洗成「没问题」。
//   - **未来时戳即拒**：时戳晚于决策时刻说明口径错位（用了未来的 bar，属前视泄漏），
//     不是「更新鲜」。
//   - **无预测输入是「无这条腿」，不是「预测过期」**：非路由单（手工单、纯规则策略）
//     本来就没有预测。`PredictionAsOf` 零值时只判行情腿，并由 `PredictionAbsent`
//     如实报告——绝不把「没有预测」记成「预测新鲜」。
//
// 时钟纪律：本闸只接受调用方给的**显式时刻**，不读 `time.Now`（ADR-044 D3：同一份
// 输入两次跑必须逐位一致）。

import (
	"fmt"
	"time"
)

// FreshnessConfig 是新鲜度阈值。`MaxAge` 必须为正：0 或负数会让所有输入都判过期
// （0 恰好会「拒掉一切」，看起来像严格，实际是配置没配）。
type FreshnessConfig struct {
	// MaxAge 是输入时戳到决策时刻允许的最大间隔。
	MaxAge time.Duration
}

// Validate 校验阈值可用。
func (c FreshnessConfig) Validate() error {
	if c.MaxAge <= 0 {
		return fmt.Errorf("risk: 新鲜度阈值 MaxAge 必须为正，得到 %v", c.MaxAge)
	}
	return nil
}

// FreshnessObservation 是一次新鲜度判定的输入事实。
type FreshnessObservation struct {
	// PredictionAsOf 是本次决策所消费预测的生成时刻；零值 = 本单没有预测输入。
	PredictionAsOf time.Time
	// MarketDataAsOf 是本次决策所消费行情的最新时刻；零值 = 缺时戳（拒绝）。
	MarketDataAsOf time.Time
	// DecisionTime 是决策时刻（显式给出，不读墙钟）。
	DecisionTime time.Time
}

// Check 判定输入是否新鲜；命中任一不新鲜条件返回错误（含具体是哪条腿、差多少）。
func (c FreshnessConfig) Check(o FreshnessObservation) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if o.DecisionTime.IsZero() {
		return fmt.Errorf("risk: 新鲜度判定缺少决策时刻 —— 零值会被读成 0001-01-01，任何输入看起来都「未来」")
	}
	if o.MarketDataAsOf.IsZero() {
		return fmt.Errorf("risk: 行情时戳缺失 —— 缺时戳不等于新鲜，拒绝执行（V-42.P4 输入新鲜度）")
	}
	if err := c.checkLeg("行情", o.MarketDataAsOf, o.DecisionTime); err != nil {
		return err
	}
	if o.PredictionAsOf.IsZero() {
		// 无预测输入：只判行情腿（`PredictionAbsent` 会如实报告，不记成「新鲜」）。
		return nil
	}
	return c.checkLeg("预测", o.PredictionAsOf, o.DecisionTime)
}

// PredictionAbsent 报告本次判定是否有预测腿参与。
//
// 它的用途是让报告/响应能区分「预测评估过且新鲜」与「本单没有预测」——两者都返回
// nil 错误，但**不是同一件事**。
func (c FreshnessConfig) PredictionAbsent(o FreshnessObservation) bool {
	return o.PredictionAsOf.IsZero()
}

// checkLeg 判定一条腿是否落在 [0, MaxAge] 内。
func (c FreshnessConfig) checkLeg(name string, asOf, decision time.Time) error {
	if asOf.After(decision) {
		return fmt.Errorf("risk: %s时戳 %s 晚于决策时刻 %s —— 未来时戳是口径错位（前视泄漏），不是「更新鲜」",
			name, asOf.Format(time.RFC3339), decision.Format(time.RFC3339))
	}
	if age := decision.Sub(asOf); age > c.MaxAge {
		return fmt.Errorf("risk: %s过期（时戳 %s，决策 %s，已过 %s > 上限 %s）—— 拒绝执行（V-42.P4 输入新鲜度）",
			name, asOf.Format(time.RFC3339), decision.Format(time.RFC3339), age, c.MaxAge)
	}
	return nil
}
