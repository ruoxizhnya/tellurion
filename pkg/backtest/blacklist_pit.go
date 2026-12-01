package backtest

// blacklist_pit.go —— v2 治理黑名单的**回测 PIT 视图**（V-31.P5 / ADR-046 D4）。
//
// 与实盘订单闸门（`tellurion/pkg/risk` 的 `CheckOrder`）用同一份
// `risk.BlacklistList` 与同一个 `BlockingAt` 谓词（状态 + 公告时间 + 生效窗口），
// 不另造一套名单判定。
//
// PIT 的两条硬边界（「按公告时间生效、不得用事后名单回测」）：
//   - 决策时点早于名单 `as_of` ⇒ 拒绝（那份名单是后来才成立的，回灌即前视）；
//   - 条目公告时间晚于决策时点 ⇒ 该条目不可见（与实盘同一谓词）。
//
// 读不到 / 名单畸形 / 时点不可判 ⇒ 返回错误，调用方必须让回测失败，
// 不得把「判不了」翻译成「没名单」。

import (
	"errors"
	"fmt"
	"time"

	"tellurion/pkg/risk"
)

// BlacklistPIT 是一份名单在回测时间轴上的时点视图。
//
// `asOf` 是名单内容对应快照时点（快照 `governance_blacklist.as_of`）；
// `list` 是按 `list_version_hash` 解析出的名单内容。
type BlacklistPIT struct {
	asOf time.Time
	list risk.BlacklistList
}

// NewBlacklistPIT 构造回测名单视图。
//
// 构造期先跑一遍内容校验（`Hash()`）：畸形名单不能被当成「没有名单」进入回测。
func NewBlacklistPIT(asOf time.Time, list risk.BlacklistList) (*BlacklistPIT, error) {
	if asOf.IsZero() {
		return nil, errors.New("backtest blacklist PIT: as_of is required（没有快照时点无法判定名单可见性）")
	}
	if _, err := list.Hash(); err != nil {
		return nil, fmt.Errorf("backtest blacklist PIT: list %q content is invalid: %w", list.ListID, err)
	}
	return &BlacklistPIT{asOf: asOf, list: list}, nil
}

// AsOf 返回名单快照时点（审计/报告用）。
func (b *BlacklistPIT) AsOf() time.Time {
	if b == nil {
		return time.Time{}
	}
	return b.asOf
}

// Blocked 报告 symbol 在决策时点 `at` 是否被名单拦截。
//
// 返回错误（而非「未拦截」）的三种情形：
//   - 视图为 nil / `at` 为零值：时点不可判；
//   - `at` 早于名单 `as_of`：拿后来的名单回测过去（事后名单回灌）；
//   - 名单内容在构造后被改坏（这里再做一次防御性校验）。
func (b *BlacklistPIT) Blocked(symbol string, at time.Time) (reason string, blocked bool, err error) {
	if b == nil {
		return "", false, errors.New("backtest blacklist PIT: nil view（名单不可用不得当作无名单）")
	}
	if at.IsZero() {
		return "", false, errors.New("backtest blacklist PIT: decision time is zero")
	}
	if at.Before(b.asOf) {
		return "", false, fmt.Errorf(
			"backtest blacklist PIT: decision time %s precedes list %q as_of %s — 事后名单不得回灌",
			at.Format(time.RFC3339), b.list.ListID, b.asOf.Format(time.RFC3339))
	}
	if _, err := b.list.Hash(); err != nil {
		return "", false, fmt.Errorf("backtest blacklist PIT: list %q content is invalid: %w", b.list.ListID, err)
	}
	entry, ok := b.list.BlockingEntry(symbol, at)
	if !ok {
		return "", false, nil
	}
	return entry.Reason, true, nil
}
