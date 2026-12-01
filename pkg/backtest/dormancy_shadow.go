package backtest

// I-V38.P5（E-V38-3 的 core 腿）：休眠态的影子交易记录。
//
// 休眠的含义是「策略停手，但不停止观察」：真实订单一条都不落，同时把**本来会下的单**
// 记成影子交易，供事后评估「这次停下来是对还是错」。没有影子记录，休眠就只剩
// 「少了一段收益」，无法归因。
//
// 关键约束（判据见 `TestDormancyShadow`）：影子记录**只能在决策路径之外**。
// 结构上做到这一点的方法是：本文件提供 `Execute` 作为唯一的执行入口 ——
// 休眠时它只追加影子记录并返回 `ErrDormant`，`exec` 回调**不会被调用**；
// 非休眠时才调用 `exec`。所以「影子单没进真账」不是靠注释声明的，而是由
// 「唯一入口 + 休眠分支不触达 exec」保证的，测试逐单比对真账为空、影子满额。

import (
	"errors"
	"sync"
)

// ErrDormant 是休眠态拒绝真实执行的哨兵错误。
var ErrDormant = errors.New("backtest: 策略处于休眠态 —— 只记影子交易，不落真单（V-38.P5）")

// ErrNotDormant 是「未休眠却要求唤醒」的拒绝（唤醒必须对应一次真实的休眠）。
var ErrNotDormant = errors.New("backtest: 策略未处于休眠态，唤醒无效")

// ErrDormancyReasonRequired 是无原因进入/退出休眠的拒绝（无原因的休眠在审计上等于没有）。
var ErrDormancyReasonRequired = errors.New("backtest: 进入/退出休眠必须给出原因")

// ShadowTrade 是一条影子交易（休眠期本会下的单）。
type ShadowTrade struct {
	// Period 是逻辑期号（交易日序号），由调用方按自己的时钟给，本文件不读时间。
	Period int `json:"period"`
	Symbol string
	// Side 是方向（buy / sell）；本文件不校验词表，只记录。
	Side     string
	Quantity float64
	Price    float64
	// Reason 是触发这笔影子单的原因（信号名 / 再平衡 / 止损等）。
	Reason string
}

// DormancyShadow 是休眠开关 + 影子账（并发安全）。
type DormancyShadow struct {
	mu      sync.Mutex
	dormant bool
	reason  string
	records []ShadowTrade
}

// NewDormancyShadow 构造未休眠的影子账。
func NewDormancyShadow() *DormancyShadow { return &DormancyShadow{} }

// Enter 进入休眠；reason 必填。重复进入保留**首个**原因（审计要的是最先触发的那次）。
func (d *DormancyShadow) Enter(reason string) error {
	if reason == "" {
		return ErrDormancyReasonRequired
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dormant {
		return nil
	}
	d.dormant = true
	d.reason = reason
	return nil
}

// Wake 退出休眠；reason 必填，且必须确实处于休眠（否则返回 ErrNotDormant）。
func (d *DormancyShadow) Wake(reason string) error {
	if reason == "" {
		return ErrDormancyReasonRequired
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.dormant {
		return ErrNotDormant
	}
	d.dormant = false
	d.reason = ""
	return nil
}

// Dormant 返回休眠状态与（首个）休眠原因。
func (d *DormancyShadow) Dormant() (bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dormant, d.reason
}

// Execute 是策略下单的**唯一执行入口**。
//
// 休眠：追加影子记录并返回 ErrDormant，`exec` 不会被调用（真单不落）。
// 非休眠：调用 `exec` 执行真实下单，不产生影子记录。
func (d *DormancyShadow) Execute(trade ShadowTrade, exec func(ShadowTrade)) error {
	d.mu.Lock()
	if d.dormant {
		d.records = append(d.records, trade)
		d.mu.Unlock()
		return ErrDormant
	}
	d.mu.Unlock()
	if exec != nil {
		exec(trade)
	}
	return nil
}

// Records 返回影子记录副本（只用于复核，不改内部账）。
func (d *DormancyShadow) Records() []ShadowTrade {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]ShadowTrade, len(d.records))
	copy(out, d.records)
	return out
}
