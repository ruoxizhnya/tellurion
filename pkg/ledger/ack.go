package ledger

// I-V36.P5（E-V36-2）：订单/持仓落账的确认链（ACK）。
//
// 这里说的 ACK 不是「通道回了个 200」，而是**落账确认**：柜台/撮合方明确回答
// 「这笔订单在它那边是什么状态、成交了多少」，而且这个回答有身份、有序号、
// 有产生方 —— 事后能追到「哪一笔、第几环、谁说的」。这两件事在形状上就能分开：
//
//	通道 200                 → 没有确认号、没有序号、没有确认成交量、没有结论
//	落账确认（`AckEntry`）   → ack_id + order_id + seq + producer + status + filled_quantity
//
// 所以「把 HTTP 200 当成成交」在 `Validate()` 就被拒掉，不依赖谁记得别这么做。
//
// 三条纪律写在 Append 的拒绝路径里，而不是写在文档里：
//
//  1. **归属**：确认挂在哪笔订单上就是哪笔。订单不在账本内、确认成交量超过
//     委托量、确认号已经属于别的订单、或声称接在别的订单的确认之后 —— 一律
//     `ErrAckMisattributed`（张冠李戴）。
//  2. **顺序**：每笔订单的确认序号从 1 起严格 +1，`prev_ack_hash` 必须指向本
//     订单的上一环。同一个确认/同一环再来 → `ErrAckDuplicate`；跳号、进度倒退、
//     终态之后再来 → `ErrAckOutOfOrder`。
//  3. **不完整就报**：`VerifyAckChain` 对整条链做结构校验，缺环 / prev 断裂 /
//     确认号跨订单重复都报 `ErrAckChainBroken` —— 只报，不从缺口前「接着算」。
//
// 账本消费这条契约的方式是**拒绝入账**：`Book.AppendFill` / `Book.AppendLot`
// 只接受被确认覆盖的那一部分（`ErrUnacknowledged`）。于是「没有 ACK 不得视为
// 成交、不得落账」是账本侧的硬门禁，而不是一句口头纪律。
//
// 与 broker 的分工：broker 侧只钉通道边界（柜台没回话 → `unknown_state` +
// `ack=nil`，未确认与已知失败两个 code），那边不落账、这边不问通道；本包
// **不复用** `broker.order_acks`（那张表是下单回执的幂等映射，语义是「发过
// 没有」而不是「成没成」）。

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// 确认链的哨兵错误：调用方用 errors.Is 取证，不解析错误字符串。
var (
	// ErrAckDuplicate 表示重复确认（同一 ack_id，或同一订单的同一序号）。
	ErrAckDuplicate = errors.New("ledger: 确认重复（同一条确认或同一环已存在）")
	// ErrAckOutOfOrder 表示确认乱序（跳号 = 缺环、进度倒退，或终态后补确认）。
	ErrAckOutOfOrder = errors.New("ledger: 确认乱序（序号不是下一环，或确认进度倒退）")
	// ErrAckMisattributed 表示张冠李戴（确认指向别的订单/别的链，或与订单事实不符）。
	ErrAckMisattributed = errors.New("ledger: 确认张冠李戴（指向别的订单或与订单事实不符）")
	// ErrAckChainBroken 表示确认链结构不完整（缺环 / prev 断裂 / 确认号跨订单重复）。
	ErrAckChainBroken = errors.New("ledger: 确认链不完整（缺环 / prev 断裂 / 确认号跨订单）")
	// ErrUnacknowledged 表示成交/持仓没有被确认覆盖，不得落账。
	ErrUnacknowledged = errors.New("ledger: 未经确认的成交/持仓不得落账")
)

// AckStatus 是一条确认给出的结论词表。
type AckStatus string

const (
	// AckAccepted 表示柜台已受理，但**没有**成交（不能据此落账）。
	AckAccepted AckStatus = "accepted"
	// AckPartialFilled 表示部分成交（累计成交量以 FilledQuantity 为准）。
	AckPartialFilled AckStatus = "partial_filled"
	// AckFilled 表示已全部成交。
	AckFilled AckStatus = "filled"
	// AckRejected 表示柜台明确拒绝（已知失败，必须写原因）。
	AckRejected AckStatus = "rejected"
	// AckCancelled 表示订单已撤销（必须写原因）。
	AckCancelled AckStatus = "cancelled"
)

// Valid 报告状态是否在词表内。
func (s AckStatus) Valid() bool {
	switch s {
	case AckAccepted, AckPartialFilled, AckFilled, AckRejected, AckCancelled:
		return true
	default:
		return false
	}
}

// fillBearing 报告这个状态是否携带成交事实（只有它才可能支撑落账）。
func (s AckStatus) fillBearing() bool { return s == AckPartialFilled || s == AckFilled }

// terminal 报告这个状态是否是终态（之后不得再有确认）。
//
// 终态只表示「不再变」，不表示「成交量为 0」：部分成交后撤销的订单，终态那一环
// 仍带着已确认的成交量。成交量与状态是否自洽由订单事实校验（`ackMatchesOrder`）
// 负责，这里只负责「停了就不再收」。
func (s AckStatus) terminal() bool {
	return s == AckFilled || s == AckRejected || s == AckCancelled
}

// AckEntry 是一条落账确认（一笔订单确认链上的一环）。
type AckEntry struct {
	// AckID 是确认身份（幂等键）。同一个确认重放必须是同一个 AckID。
	AckID string `json:"ack_id"`
	// OrderID 是归属：这条确认说的是哪笔订单。
	OrderID string `json:"order_id"`
	// Seq 是该订单确认链上的序号（从 1 起，严格 +1）。
	Seq uint64 `json:"seq"`
	// Status 是确认给出的结论。
	Status AckStatus `json:"status"`
	// Producer 是这条确认的产生方（柜台 / 通道适配器 / paper 撮合器）。
	// 「不知道谁说的」不是确认。
	Producer string `json:"producer"`
	// FilledQuantity 是**累计**已确认成交量（股），不是本环增量。
	// 用累计口径是为了让「止步到哪」自证：后一环不得小于前一环。
	FilledQuantity float64 `json:"filled_quantity"`
	// Reason 是 rejected / cancelled 的原因（其余状态不得携带）。
	Reason string `json:"reason,omitempty"`
	// ConfirmedAt 是确认时间（回放/回测用虚拟时钟）。
	ConfirmedAt time.Time `json:"confirmed_at"`
	// PrevAckHash 是同一订单上一环的内容 hash（首环为 genesis）。
	// 由确认链在 Append 时写入；外部带进来的值必须与链上一致，否则视为拼接。
	PrevAckHash string `json:"prev_ack_hash"`
}

// Validate 校验确认的形状：缺身份 / 缺归属 / 缺产生方 / 状态不在词表 / 时间缺失
// 一律拒绝。这就是「通道 200 不是确认」的落点 —— 那种回执过不了这里。
func (e AckEntry) Validate() error {
	if strings.TrimSpace(e.AckID) == "" {
		return fmt.Errorf("%w: 确认缺少 ack_id（没有身份的「回执」不是确认）", ErrEntryInvalid)
	}
	if strings.TrimSpace(e.OrderID) == "" {
		return fmt.Errorf("%w: ack %q 缺少 order_id（确认必须说明是哪笔订单）", ErrEntryInvalid, e.AckID)
	}
	if e.Seq == 0 {
		return fmt.Errorf("%w: ack %q 缺少 seq（序号从 1 起，缺号即无法证明顺序）", ErrEntryInvalid, e.AckID)
	}
	if !e.Status.Valid() {
		return fmt.Errorf("%w: ack %q 的状态 %q 不在词表内", ErrEntryInvalid, e.AckID, e.Status)
	}
	if strings.TrimSpace(e.Producer) == "" {
		return fmt.Errorf("%w: ack %q 缺少 producer（不知道谁说的确认不算确认）", ErrEntryInvalid, e.AckID)
	}
	if math.IsNaN(e.FilledQuantity) || math.IsInf(e.FilledQuantity, 0) || e.FilledQuantity < 0 {
		return fmt.Errorf("%w: ack %q 的确认成交量必须 ≥ 0（当前 %v）", ErrEntryInvalid, e.AckID, e.FilledQuantity)
	}
	if e.ConfirmedAt.IsZero() {
		return fmt.Errorf("%w: ack %q 缺少 confirmed_at", ErrEntryInvalid, e.AckID)
	}
	switch e.Status {
	case AckRejected, AckCancelled:
		if strings.TrimSpace(e.Reason) == "" {
			return fmt.Errorf("%w: ack %q 的 %s 必须写原因（否则事后无法解释为什么没成交）", ErrEntryInvalid, e.AckID, e.Status)
		}
	default:
		if strings.TrimSpace(e.Reason) != "" {
			return fmt.Errorf("%w: ack %q 的 %s 不该携带原因（%q）", ErrEntryInvalid, e.AckID, e.Status, e.Reason)
		}
	}
	return nil
}

// Hash 返回该确认的内容 hash（canonical JSON 的 sha256），用作下一环的 prev。
func (e AckEntry) Hash() (string, error) {
	return contentHash(e)
}

// AckChain 是按订单分链的确认链（只追加，不修改）。
//
// 分链的理由：一笔订单的确认天然有序（受理 → 部分 → 全部），跨订单之间没有
// 顺序关系。把两笔订单的确认塞进同一条全局链，只会让「并发下单」看起来像
// 「乱序」。
type AckChain struct {
	mu     sync.RWMutex
	chains map[string][]AckEntry
	owner  map[string]string // ack_id → order_id（确认号全局唯一）
}

// NewAckChain 返回空确认链。
func NewAckChain() *AckChain {
	return &AckChain{
		chains: make(map[string][]AckEntry),
		owner:  make(map[string]string),
	}
}

// Append 追加一环确认。
//
// 拒绝路径就是三条纪律：重复（`ErrAckDuplicate`）、乱序/倒退/终态
// （`ErrAckOutOfOrder`）、归属不符（`ErrAckMisattributed`）。
func (c *AckChain) Append(e AckEntry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.appendLocked(e)
}

// appendLocked 在持锁状态下追加（调用方已校验形状）。
func (c *AckChain) appendLocked(e AckEntry) error {
	if owner, taken := c.owner[e.AckID]; taken {
		if owner == e.OrderID {
			return fmt.Errorf("%w: ack_id=%q order_id=%q", ErrAckDuplicate, e.AckID, e.OrderID)
		}
		return fmt.Errorf("%w: ack_id=%q 已属于订单 %q，不能挂到 %q", ErrAckMisattributed, e.AckID, owner, e.OrderID)
	}

	chain := c.chains[e.OrderID]
	wantSeq := uint64(len(chain)) + 1
	switch {
	case e.Seq < wantSeq:
		return fmt.Errorf("%w: 订单 %q 的第 %d 环已确认过（下一环应为 %d）", ErrAckDuplicate, e.OrderID, e.Seq, wantSeq)
	case e.Seq > wantSeq:
		return fmt.Errorf("%w: 订单 %q 缺第 %d 环（收到 seq=%d，跨过了 %d 环）",
			ErrAckOutOfOrder, e.OrderID, wantSeq, e.Seq, e.Seq-wantSeq)
	}

	wantPrev := auditGenesis
	if n := len(chain); n > 0 {
		tail := chain[n-1]
		if tail.Status.terminal() {
			return fmt.Errorf("%w: 订单 %q 的确认已停在终态 %q，之后不得再有确认",
				ErrAckOutOfOrder, e.OrderID, tail.Status)
		}
		if e.FilledQuantity+fillEpsilon < tail.FilledQuantity {
			return fmt.Errorf("%w: 订单 %q 的确认成交量从 %.4f 倒退到 %.4f",
				ErrAckOutOfOrder, e.OrderID, tail.FilledQuantity, e.FilledQuantity)
		}
		hash, err := tail.Hash()
		if err != nil {
			return err
		}
		wantPrev = hash
	}

	if e.PrevAckHash != "" && e.PrevAckHash != wantPrev {
		return fmt.Errorf("%w: ack_id=%q 声称接在 %q 之后，但订单 %q 的上一环是 %q",
			ErrAckMisattributed, e.AckID, e.PrevAckHash, e.OrderID, wantPrev)
	}
	e.PrevAckHash = wantPrev

	c.chains[e.OrderID] = append(chain, e)
	c.owner[e.AckID] = e.OrderID
	return nil
}

// Entries 返回某订单的确认链副本（按追加顺序）。
func (c *AckChain) Entries(orderID string) []AckEntry {
	c.mu.RLock()
	defer c.mu.RUnlock()
	chain := c.chains[orderID]
	out := make([]AckEntry, len(chain))
	copy(out, chain)
	return out
}

// tailLocked 返回最后一环（调用方持锁）。
func (c *AckChain) tailLocked(orderID string) (AckEntry, bool) {
	chain := c.chains[orderID]
	if len(chain) == 0 {
		return AckEntry{}, false
	}
	return chain[len(chain)-1], true
}

// All 按（订单, 序号）升序返回全部确认副本（只读校验用）。
func (c *AckChain) All() []AckEntry {
	c.mu.RLock()
	defer c.mu.RUnlock()
	orderIDs := make([]string, 0, len(c.chains))
	for orderID := range c.chains {
		orderIDs = append(orderIDs, orderID)
	}
	sort.Strings(orderIDs)
	var out []AckEntry
	for _, orderID := range orderIDs {
		out = append(out, c.chains[orderID]...)
	}
	return out
}

// VerifyAckChain 对一批确认做结构校验（缺环 / prev 断裂 / 确认号跨订单重复）。
//
// 入参可以是按任意顺序读回的记录（存储/审计流/网络），这里按订单分组、按序号
// 排序后再验 —— 顺序由数据自身声明，而不是由调用方的遍历顺序决定。
// 缺口**必须报出来**：从缺口前「接着算」等于把丢失的确认当成没发生。
func VerifyAckChain(entries []AckEntry) error {
	seen := make(map[string]string, len(entries)) // ack_id → order_id
	byOrder := map[string][]AckEntry{}
	var problems []error

	for _, e := range entries {
		if err := e.Validate(); err != nil {
			problems = append(problems, fmt.Errorf("%w: %v", ErrAckChainBroken, err))
			continue
		}
		if owner, dup := seen[e.AckID]; dup {
			if owner == e.OrderID {
				problems = append(problems, fmt.Errorf("%w: ack_id=%q 在订单 %q 上重复出现",
					ErrAckDuplicate, e.AckID, e.OrderID))
			} else {
				problems = append(problems, fmt.Errorf("%w: ack_id=%q 同时挂在订单 %q 与 %q",
					ErrAckChainBroken, e.AckID, owner, e.OrderID))
			}
			continue
		}
		seen[e.AckID] = e.OrderID
		byOrder[e.OrderID] = append(byOrder[e.OrderID], e)
	}

	orderIDs := make([]string, 0, len(byOrder))
	for orderID := range byOrder {
		orderIDs = append(orderIDs, orderID)
	}
	sort.Strings(orderIDs)

	for _, orderID := range orderIDs {
		chain := byOrder[orderID]
		sort.Slice(chain, func(i, j int) bool { return chain[i].Seq < chain[j].Seq })

		// 先验序号连续：缺口会让后面的 prev 必然对不上，两头都报只会掩盖真因。
		gapped := false
		for i, ack := range chain {
			if want := uint64(i + 1); ack.Seq != want {
				problems = append(problems, fmt.Errorf("%w: 订单 %q 缺第 %d 环（收到 seq=%d）",
					ErrAckChainBroken, orderID, want, ack.Seq))
				gapped = true
				break
			}
		}
		if gapped {
			continue
		}

		prev := auditGenesis
		for _, ack := range chain {
			if ack.PrevAckHash != prev {
				problems = append(problems, fmt.Errorf(
					"%w: 订单 %q seq=%d 的 prev_ack_hash 不是上一环（拼接/改序/改写都会这样）",
					ErrAckChainBroken, orderID, ack.Seq))
				break
			}
			hash, err := ack.Hash()
			if err != nil {
				problems = append(problems, err)
				break
			}
			prev = hash
		}
	}

	switch len(problems) {
	case 0:
		return nil
	case 1:
		return problems[0]
	default:
		return errors.Join(problems...)
	}
}
