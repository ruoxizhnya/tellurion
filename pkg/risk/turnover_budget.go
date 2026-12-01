package risk

// V-35.P3（E-V35-2）：**日度换手预算**（ADR-046 D5）。
//
// 要解决的问题：策略信号是「想持有什么」，它不知道今天已经成交了多少。没有预算时，
// 一天之内反复调仓会把换手推到远超设计上限的水平 —— 成本被摊进净值，事后只能看到
// 「这版策略比那版差」，看不到差在换手。
//
// 三条纪律：
//   - **按日记账，不按墙钟**：`Reset(day, equity)` 显式开启新交易日并给出当日权益，
//     不用 `time.Now`（同一份输入两次跑必须逐位一致，ADR-044 D3）；
//   - **与裁剪器同一入口**：`ClipToBudget` 先走 `Clip`（边界/流动性），再按剩余预算
//     降级；调用方不需要自己把两套约束拼起来，也就不会拼错；
//   - **预算不足不是「悄悄缩小」**：降级必须出现在 `ClipResult.Reasons` 里；连 1 股
//     都放不下时返回错误（`ErrTurnoverBudgetExceeded`），绝不静默丢单。
//
// 预算金额 = 当日权益 × DailyFraction。用权益比例而不是绝对金额：同一套参数在不同
// 规模的账户上都表达同一个换手强度。

import (
	"fmt"
	"math"
	"time"
)

// ErrTurnoverBudgetExceeded 表示剩余预算连 1 股都放不下（拒绝而不是静默丢单）。
var ErrTurnoverBudgetExceeded = fmt.Errorf("risk: 当日换手预算已用尽 —— 该笔参数包不可执行（V-35.P3）")

// TurnoverBudget 是账户级日度换手预算。
type TurnoverBudget struct {
	dailyFraction float64
	day           time.Time
	equity        float64
	used          float64
	initialized   bool
}

// NewTurnoverBudget 构造预算；`dailyFraction` 是日度换手上限（权益比例，(0,1]）。
func NewTurnoverBudget(dailyFraction float64) (*TurnoverBudget, error) {
	if !positive(dailyFraction) || dailyFraction > 1 {
		return nil, fmt.Errorf("risk: 日度换手比例必须落在 (0,1]，得到 %v", dailyFraction)
	}
	return &TurnoverBudget{dailyFraction: dailyFraction}, nil
}

// DailyFraction 返回生效比例。
func (b *TurnoverBudget) DailyFraction() float64 { return b.dailyFraction }

// Reset 开启一个新的交易日：清空已用额度并记录当日权益。
//
// 权益必须为正 —— 预算算不出来时不能退化成「无预算」（与 ADT 未知同理）。
func (b *TurnoverBudget) Reset(day time.Time, equity float64) error {
	if day.IsZero() {
		return fmt.Errorf("risk: 换手预算需要显式的交易日（零值会被读成 0001-01-01）")
	}
	if !positive(equity) || !finite(equity) {
		return fmt.Errorf("risk: 换手预算需要正权益，得到 %v", equity)
	}
	b.day = day
	b.equity = equity
	b.used = 0
	b.initialized = true
	return nil
}

// Limit 返回当日预算上限（金额）；未初始化返回 0。
func (b *TurnoverBudget) Limit() float64 {
	if !b.initialized {
		return 0
	}
	return b.equity * b.dailyFraction
}

// Used 返回当日已用金额。
func (b *TurnoverBudget) Used() float64 { return b.used }

// Remaining 返回当日剩余金额（不小于 0）。
func (b *TurnoverBudget) Remaining() float64 {
	remaining := b.Limit() - b.used
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Consume 记一笔成交金额；超预算返回错误且**不记账**（拒绝不是部分记账）。
func (b *TurnoverBudget) Consume(notional float64) error {
	if !b.initialized {
		return fmt.Errorf("risk: 换手预算未初始化（缺当日权益）—— 无预算不等于无约束")
	}
	if !finite(notional) || notional < 0 {
		return fmt.Errorf("risk: 换手金额非法：%v", notional)
	}
	if notional > b.Remaining() {
		return fmt.Errorf("%w（剩余 %.2f，本次 %.2f）", ErrTurnoverBudgetExceeded, b.Remaining(), notional)
	}
	b.used += notional
	return nil
}

// ClipToBudget 先按参数边界/流动性裁剪，再按剩余换手预算降级，成功即记账。
//
// 降级是**可见的**：被预算削掉的量会在 `Reasons` 里留 `turnover_budget→<剩余金额>`，
// 调用方与报告都能看到「这笔单是因为预算不够才变小」，而不是以为策略自己降了仓。
// 预算连 1 股都放不下 ⇒ `ErrTurnoverBudgetExceeded`（拒绝，不返回 0 股）。
func ClipToBudget(req ClipRequest, bounds Bounds, budget *TurnoverBudget) (ClipResult, error) {
	if budget == nil {
		return ClipResult{}, fmt.Errorf("risk: 缺换手预算 —— 未装配不等于无约束")
	}
	clipped, err := Clip(req, bounds)
	if err != nil {
		return ClipResult{}, err
	}
	if !budget.initialized {
		return ClipResult{}, fmt.Errorf("risk: 换手预算未初始化（缺当日权益）—— 无预算不等于无约束")
	}

	notional := clipped.Quantity * req.Price
	remaining := budget.Remaining()
	if notional > remaining {
		allowed := math.Floor(remaining / req.Price)
		if allowed < 1 {
			return ClipResult{}, fmt.Errorf("%w（剩余 %.2f 元 < 价格 %.2f 元/股）",
				ErrTurnoverBudgetExceeded, remaining, req.Price)
		}
		clipped.Quantity = allowed
		clipped.Weight = allowed * req.Price / req.Equity
		clipped.Clipped = true
		clipped.Reasons = append(clipped.Reasons, fmt.Sprintf("turnover_budget→%.2f", remaining))
		notional = allowed * req.Price
	}
	if err := budget.Consume(notional); err != nil {
		return ClipResult{}, err
	}
	return clipped, nil
}
