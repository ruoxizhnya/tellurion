// Package ledger — V2.0 权威执行账本（I-V17.P1，ADR-048 D4/D5）。
//
// 为什么这本账必须存在：回测/paper 的成交流一直在内存里转一圈就丢
// （`pkg/trading/paper_session.go` 产出 `PaperFill`、broker 的持久表
// `broker.order_acks` 语义是「下单回执幂等映射」而不是成交），于是
// 「这笔滑点是怎么来的、决策时点的价格是多少」事后**无法重建**。
// TCA（V-37）与冲击校准（V-22.P4）都消费同一本账，所以账本是它们的前置。
//
// 三条纪律写进类型里，而不是写在文档里：
//
//  1. **主键即身份**：订单 `order_id`、成交 `fill_id` 各自主键，事务上只追加
//     （`Append*` 遇重复键返回 `ErrLedgerDuplicate`，不覆盖）。
//  2. **决策引用是外键**：订单与成交都带 `decision_id`（I-V01.P2 的决策账本）。
//     没有决策引用的成交是「无法回答为什么交易」的成交，构造即拒绝。
//  3. **缺失不得伪装成零**（ADR-048 D5）：`arrival_price` 用 `PriceObservation`
//     表达 —— `captured` 必须 > 0，`uncovered` 必须记原因且值恒为 0。
//     下游（滑点分解）遇到 `uncovered` 只能标「不可判定」，不能拿 0 当成本。
//
// 本包刻意只依赖标准库：账本是纯形状与守恒校验，不 import 回测/执行/存储，
// 免得「记一笔账」把整条执行链拖进依赖图。
package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// 账本哨兵错误：调用方用 errors.Is 取证，不解析错误字符串。
var (
	// ErrEntryInvalid 是记录不合法（缺项 / 越界 / 形状不符）。
	ErrEntryInvalid = errors.New("ledger: 记录不合法")
	// ErrLedgerDuplicate 表示主键已存在（账本只追加，不覆盖）。
	ErrLedgerDuplicate = errors.New("ledger: 账本只追加，主键已存在")
	// ErrFillWithoutOrder 表示成交引用的订单不在账本内。
	ErrFillWithoutOrder = errors.New("ledger: 成交引用的订单不在账本内")
	// ErrOverfill 表示同一订单的成交总量超过委托量。
	ErrOverfill = errors.New("ledger: 成交总量超过订单委托量")
	// ErrCashChainBroken 表示现金余额链断裂（前一笔余额 ≠ 本笔期初）。
	ErrCashChainBroken = errors.New("ledger: 现金余额链断裂")
	// ErrArrivalUncovered 表示 arrival_price 未覆盖：滑点分解不可判定。
	ErrArrivalUncovered = errors.New("ledger: arrival_price 未覆盖，滑点分解不可判定")
)

// Side 是账本里的买卖方向（与券商侧 Side 分开：账本是核心语义，不跟随通道枚举）。
type Side string

const (
	// SideBuy 买入。
	SideBuy Side = "buy"
	// SideSell 卖出。
	SideSell Side = "sell"
)

// Valid 报告方向是否在词表内。
func (s Side) Valid() bool { return s == SideBuy || s == SideSell }

// sign 返回该方向对「价格上行」的损益符号（买入在涨价时是成本，卖出在跌价时是成本）。
func (s Side) sign() float64 {
	if s == SideSell {
		return -1
	}
	return 1
}

// PriceState 是价格观测的显式状态。
type PriceState string

const (
	// PriceCaptured 表示该价格在决策/成交时点被真实捕获。
	PriceCaptured PriceState = "captured"
	// PriceUncovered 表示该价格缺失（未覆盖）。
	PriceUncovered PriceState = "uncovered"
)

// PriceObservation 是「一个价格有没有被观测到」的显式表达。
//
// 存在的理由是一条被反复踩到的陷阱：用 0 表示缺失。0 会被下游读成
// 「价格为零 / 冲击为零 / 滑点为零」，于是 TCA 凭空得到一条漂亮曲线。
// 这里让缺失只能是 `PriceUncovered`，且**值恒为 0 且不参与计算**；
// 真实捕获的价格必须 > 0 且有限。
type PriceObservation struct {
	// State 是观测状态（captured / uncovered）。
	State PriceState `json:"state"`
	// Value 是捕获到的价格（uncovered 时恒为 0）。
	Value float64 `json:"value,omitempty"`
	// Reason 是未覆盖的原因（uncovered 时必填，如 "bar 缺失" / "盘前无报价"）。
	Reason string `json:"reason,omitempty"`
	// Source 是这次观测的行情来源（哪一路：feed / 适配器名）。
	//
	// I-V17.P7：到达价必须能回答「哪一路行情」，否则事后无法判断两个价格
	// 是否可比。由 `CapturePriceAt` 强制写入；wire 回带的只有值，没有来源，
	// 所以读侧解码出的 captured 可以没有来源（那不是捕获点）。
	Source string `json:"source,omitempty"`
	// ObservedAt 是**行情自身的时戳**（哪个时刻的价格），不是落账时刻。
	ObservedAt time.Time `json:"observed_at,omitempty"`
}

// CapturePrice 构造一个已捕获的价格观测；非正数或非有限值拒绝。
//
// 不带来源/时戳：只用于「值可信、来源不可知」的场合（通道回带的到达价、
// paper 回放的当根 bar）。决策时点捕获必须用 `CapturePriceAt`。
func CapturePrice(value float64) (PriceObservation, error) {
	obs := PriceObservation{State: PriceCaptured, Value: value}
	if err := obs.Validate(); err != nil {
		return PriceObservation{}, err
	}
	return obs, nil
}

// CapturePriceAt 构造一条**带来源与时戳**的决策时点价格观测（I-V17.P7）。
//
// 来源为空或时戳为零即拒绝：这种观测无法回答「哪一路行情、哪个时刻」，
// 把它标成 captured 等于给 TCA 一个无法复核的数。调用方（捕获点）应把
// 这类失败转成 uncovered + 原因，而不是伪造来源或时戳。
func CapturePriceAt(value float64, source string, observedAt time.Time) (PriceObservation, error) {
	obs := PriceObservation{
		State:      PriceCaptured,
		Value:      value,
		Source:     strings.TrimSpace(source),
		ObservedAt: observedAt,
	}
	if obs.Source == "" {
		return PriceObservation{}, fmt.Errorf("%w: captured 价格必须带行情来源（否则无法归因到哪一路行情）", ErrEntryInvalid)
	}
	if obs.ObservedAt.IsZero() {
		return PriceObservation{}, fmt.Errorf("%w: captured 价格必须带行情时戳（否则无法确定是哪个时刻的价）", ErrEntryInvalid)
	}
	if err := obs.Validate(); err != nil {
		return PriceObservation{}, err
	}
	return obs, nil
}

// UncoveredPrice 构造一个「未覆盖」的价格观测；原因必填。
func UncoveredPrice(reason string) PriceObservation {
	return PriceObservation{State: PriceUncovered, Reason: strings.TrimSpace(reason)}
}

// Known 报告该价格是否可用于计算。
func (p PriceObservation) Known() bool { return p.State == PriceCaptured }

// Validate 校验状态与值的组合，防止「captured 但值为 0」或「uncovered 却带值」。
func (p PriceObservation) Validate() error {
	switch p.State {
	case PriceCaptured:
		if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) {
			return fmt.Errorf("%w: 价格不是有限数（%v）", ErrEntryInvalid, p.Value)
		}
		if p.Value <= 0 {
			return fmt.Errorf("%w: captured 价格必须 > 0（当前 %v）—— 缺失请用 uncovered，不要拿 0 冒充", ErrEntryInvalid, p.Value)
		}
		if p.Reason != "" {
			return fmt.Errorf("%w: captured 价格不得携带未覆盖原因（%q）", ErrEntryInvalid, p.Reason)
		}
	case PriceUncovered:
		if p.Value != 0 {
			return fmt.Errorf("%w: uncovered 价格必须为 0（当前 %v）—— 未覆盖的值不得进入计算", ErrEntryInvalid, p.Value)
		}
		if strings.TrimSpace(p.Reason) == "" {
			return fmt.Errorf("%w: uncovered 价格必须写原因（否则无法追到数据缺口）", ErrEntryInvalid)
		}
	default:
		return fmt.Errorf("%w: 价格状态 %q 不在词表内", ErrEntryInvalid, p.State)
	}
	return nil
}

// OrderLedgerEntry 是一条订单账本记录（主键 `order_id`，外键 `decision_id`）。
type OrderLedgerEntry struct {
	// OrderID 是订单身份（通道 client_order_id；paper 侧由回放确定性派生）。
	OrderID string `json:"order_id"`
	// DecisionID 是生成该订单的决策身份（必填外键）。
	DecisionID string `json:"decision_id"`
	// Symbol 是标的。
	Symbol string `json:"symbol"`
	// Side 是方向。
	Side Side `json:"side"`
	// OrderType 是委托类型（market / limit 等，保留原样）。
	OrderType string `json:"order_type"`
	// Quantity 是委托数量（股）。
	Quantity float64 `json:"quantity"`
	// Algorithm 是执行算法名（无算法单为空串）。
	Algorithm string `json:"algorithm,omitempty"`
	// ArrivalPrice 是**决策时点捕获**的价格（ADR-048 D5 的必填项）。
	ArrivalPrice PriceObservation `json:"arrival_price"`
	// SubmittedAt 是报单时间（回放/回测用虚拟时钟）。
	SubmittedAt time.Time `json:"submitted_at"`
}

// Validate 校验订单记录的全部必填项与取值域。
func (e OrderLedgerEntry) Validate() error {
	if strings.TrimSpace(e.OrderID) == "" {
		return fmt.Errorf("%w: 缺少 order_id", ErrEntryInvalid)
	}
	if strings.TrimSpace(e.DecisionID) == "" {
		return fmt.Errorf("%w: order %q 缺少 decision_id（无决策引用的订单不可入账）", ErrEntryInvalid, e.OrderID)
	}
	if strings.TrimSpace(e.Symbol) == "" {
		return fmt.Errorf("%w: order %q 缺少 symbol", ErrEntryInvalid, e.OrderID)
	}
	if !e.Side.Valid() {
		return fmt.Errorf("%w: order %q 的方向 %q 不在词表内", ErrEntryInvalid, e.OrderID, e.Side)
	}
	if math.IsNaN(e.Quantity) || math.IsInf(e.Quantity, 0) || e.Quantity <= 0 {
		return fmt.Errorf("%w: order %q 的数量必须 > 0（当前 %v）", ErrEntryInvalid, e.OrderID, e.Quantity)
	}
	if err := e.ArrivalPrice.Validate(); err != nil {
		return fmt.Errorf("%w: order %q 的 arrival_price: %v", ErrEntryInvalid, e.OrderID, err)
	}
	if e.SubmittedAt.IsZero() {
		return fmt.Errorf("%w: order %q 缺少 submitted_at", ErrEntryInvalid, e.OrderID)
	}
	return nil
}

// Hash 返回该记录的内容 hash（canonical JSON 的 sha256，小写 hex）。
// 审计链与「记录未被事后改写」的取证都用它。
func (e OrderLedgerEntry) Hash() (string, error) {
	return contentHash(e)
}

// FillLedgerEntry 是一条成交账本记录（主键 `fill_id`，外键 `order_id` + `decision_id`）。
type FillLedgerEntry struct {
	// FillID 是成交身份。
	FillID string `json:"fill_id"`
	// OrderID 是所属订单。
	OrderID string `json:"order_id"`
	// DecisionID 是订单的决策身份（冗余落账：成交单独拿出来也能回溯决策）。
	DecisionID string `json:"decision_id"`
	// Symbol 是标的（必须与订单一致）。
	Symbol string `json:"symbol"`
	// Side 是方向（必须与订单一致）。
	Side Side `json:"side"`
	// Quantity 是成交数量（股）。
	Quantity float64 `json:"quantity"`
	// Price 是成交价。
	Price float64 `json:"price"`
	// Fee 是这笔成交的费用（佣金 + 过户费 + 印花税，口径见 pkg/execution）。
	Fee float64 `json:"fee"`
	// FeeCaliberID 是费用口径版本（ADR-048 D3：不同口径不可直接比较）。
	FeeCaliberID string `json:"fee_caliber_id"`
	// FilledAt 是成交时间。
	FilledAt time.Time `json:"filled_at"`
	// Venue 是成交场所（paper / broker 名）。
	Venue string `json:"venue,omitempty"`
}

// Validate 校验成交记录的全部必填项与取值域。
func (e FillLedgerEntry) Validate() error {
	if strings.TrimSpace(e.FillID) == "" {
		return fmt.Errorf("%w: 缺少 fill_id", ErrEntryInvalid)
	}
	if strings.TrimSpace(e.OrderID) == "" {
		return fmt.Errorf("%w: fill %q 缺少 order_id", ErrEntryInvalid, e.FillID)
	}
	if strings.TrimSpace(e.DecisionID) == "" {
		return fmt.Errorf("%w: fill %q 缺少 decision_id（无决策引用的成交不可入账）", ErrEntryInvalid, e.FillID)
	}
	if strings.TrimSpace(e.Symbol) == "" {
		return fmt.Errorf("%w: fill %q 缺少 symbol", ErrEntryInvalid, e.FillID)
	}
	if !e.Side.Valid() {
		return fmt.Errorf("%w: fill %q 的方向 %q 不在词表内", ErrEntryInvalid, e.FillID, e.Side)
	}
	if math.IsNaN(e.Quantity) || math.IsInf(e.Quantity, 0) || e.Quantity <= 0 {
		return fmt.Errorf("%w: fill %q 的数量必须 > 0（当前 %v）", ErrEntryInvalid, e.FillID, e.Quantity)
	}
	if math.IsNaN(e.Price) || math.IsInf(e.Price, 0) || e.Price <= 0 {
		return fmt.Errorf("%w: fill %q 的成交价必须 > 0（当前 %v）", ErrEntryInvalid, e.FillID, e.Price)
	}
	if math.IsNaN(e.Fee) || math.IsInf(e.Fee, 0) || e.Fee < 0 {
		return fmt.Errorf("%w: fill %q 的费用必须 ≥ 0（当前 %v）", ErrEntryInvalid, e.FillID, e.Fee)
	}
	if strings.TrimSpace(e.FeeCaliberID) == "" {
		return fmt.Errorf("%w: fill %q 缺少 fee_caliber_id（无口径版本的费用不可比）", ErrEntryInvalid, e.FillID)
	}
	if e.FilledAt.IsZero() {
		return fmt.Errorf("%w: fill %q 缺少 filled_at", ErrEntryInvalid, e.FillID)
	}
	return nil
}

// Hash 返回该记录的内容 hash。
func (e FillLedgerEntry) Hash() (string, error) {
	return contentHash(e)
}

// PositionLot 是一条持仓批次记录（T+1 的「哪一天买的、哪天可卖」）。
type PositionLot struct {
	// LotID 是批次身份。
	LotID string `json:"lot_id"`
	// DecisionID 是建立该批次持仓的决策身份。
	DecisionID string `json:"decision_id"`
	// Symbol 是标的。
	Symbol string `json:"symbol"`
	// Quantity 是批次数量（股）。
	Quantity float64 `json:"quantity"`
	// CostPrice 是批次单位成本（含费用摊薄后的成交价）。
	CostPrice float64 `json:"cost_price"`
	// AcquiredAt 是买入成交时间。
	AcquiredAt time.Time `json:"acquired_at"`
	// SellableFrom 是最早可卖日（T+1：严格晚于 AcquiredAt 的交易日）。
	SellableFrom time.Time `json:"sellable_from"`
}

// Validate 校验持仓批次。
func (l PositionLot) Validate() error {
	if strings.TrimSpace(l.LotID) == "" {
		return fmt.Errorf("%w: 缺少 lot_id", ErrEntryInvalid)
	}
	if strings.TrimSpace(l.DecisionID) == "" {
		return fmt.Errorf("%w: lot %q 缺少 decision_id", ErrEntryInvalid, l.LotID)
	}
	if strings.TrimSpace(l.Symbol) == "" {
		return fmt.Errorf("%w: lot %q 缺少 symbol", ErrEntryInvalid, l.LotID)
	}
	if math.IsNaN(l.Quantity) || math.IsInf(l.Quantity, 0) || l.Quantity <= 0 {
		return fmt.Errorf("%w: lot %q 的数量必须 > 0（当前 %v）", ErrEntryInvalid, l.LotID, l.Quantity)
	}
	if math.IsNaN(l.CostPrice) || math.IsInf(l.CostPrice, 0) || l.CostPrice <= 0 {
		return fmt.Errorf("%w: lot %q 的成本价必须 > 0（当前 %v）", ErrEntryInvalid, l.LotID, l.CostPrice)
	}
	if l.AcquiredAt.IsZero() {
		return fmt.Errorf("%w: lot %q 缺少 acquired_at", ErrEntryInvalid, l.LotID)
	}
	if l.SellableFrom.IsZero() {
		return fmt.Errorf("%w: lot %q 缺少 sellable_from（T+1 不可卖日必须显式）", ErrEntryInvalid, l.LotID)
	}
	if !l.SellableFrom.After(l.AcquiredAt) {
		return fmt.Errorf("%w: lot %q 的 sellable_from(%s) 不晚于 acquired_at(%s)：当日买入可卖违反 T+1",
			ErrEntryInvalid, l.LotID,
			l.SellableFrom.UTC().Format(time.RFC3339),
			l.AcquiredAt.UTC().Format(time.RFC3339))
	}
	return nil
}

// Hash 返回该记录的内容 hash。
func (l PositionLot) Hash() (string, error) {
	return contentHash(l)
}

// CashKind 是现金流水的种类词表。
type CashKind string

const (
	// CashBuy 是买入扣款（含费用）。
	CashBuy CashKind = "buy"
	// CashSell 是卖出收款（已扣费用）。
	CashSell CashKind = "sell"
	// CashFee 是单独列支的费用（如结息前的杂费）。
	CashFee CashKind = "fee"
	// CashDeposit 是入金。
	CashDeposit CashKind = "deposit"
	// CashWithdraw 是出金。
	CashWithdraw CashKind = "withdraw"
)

var knownCashKinds = []CashKind{CashBuy, CashSell, CashFee, CashDeposit, CashWithdraw}

// Valid 报告现金流水种类是否在词表内。
func (k CashKind) Valid() bool {
	for _, known := range knownCashKinds {
		if k == known {
			return true
		}
	}
	return false
}

// CashLedgerEntry 是一条现金流水（余额链的原子）。
type CashLedgerEntry struct {
	// EntryID 是流水身份。
	EntryID string `json:"entry_id"`
	// Account 是账户。
	Account string `json:"account"`
	// Currency 是币种。
	Currency string `json:"currency"`
	// Kind 是流水种类。
	Kind CashKind `json:"kind"`
	// Amount 是金额变动（买入/费用为负，卖出/入金为正）。
	Amount float64 `json:"amount"`
	// BalanceAfter 是这笔之后的余额（余额链校验的唯一依据）。
	BalanceAfter float64 `json:"balance_after"`
	// RefID 是关联的订单/成交身份（无关联为空串）。
	RefID string `json:"ref_id,omitempty"`
	// At 是记账时间。
	At time.Time `json:"at"`
}

// Validate 校验现金流水。
func (c CashLedgerEntry) Validate() error {
	if strings.TrimSpace(c.EntryID) == "" {
		return fmt.Errorf("%w: 缺少 cash entry_id", ErrEntryInvalid)
	}
	if strings.TrimSpace(c.Account) == "" {
		return fmt.Errorf("%w: cash %q 缺少 account", ErrEntryInvalid, c.EntryID)
	}
	if !c.Kind.Valid() {
		return fmt.Errorf("%w: cash %q 的种类 %q 不在词表内", ErrEntryInvalid, c.EntryID, c.Kind)
	}
	if math.IsNaN(c.Amount) || math.IsInf(c.Amount, 0) {
		return fmt.Errorf("%w: cash %q 的金额不是有限数（%v）", ErrEntryInvalid, c.EntryID, c.Amount)
	}
	if math.IsNaN(c.BalanceAfter) || math.IsInf(c.BalanceAfter, 0) {
		return fmt.Errorf("%w: cash %q 的余额不是有限数（%v）", ErrEntryInvalid, c.EntryID, c.BalanceAfter)
	}
	if c.At.IsZero() {
		return fmt.Errorf("%w: cash %q 缺少 at", ErrEntryInvalid, c.EntryID)
	}
	return nil
}

// Hash 返回该记录的内容 hash。
func (c CashLedgerEntry) Hash() (string, error) {
	return contentHash(c)
}

// Book 是进程内权威账本（只追加）。
//
// 刻意不提供 Update/Delete：账本一旦可改，「事后复盘」就退化成「看谁改得晚」。
// 生产落库由 storage 层按同一主键语义实现；这里的内存版让无 DB 用例与
// paper 回放也能拿到同一套守恒校验。
//
// 账本里还挂着一本确认链（`acks`，I-V36.P5）：成交与持仓只能落「已被确认覆盖」
// 的那一部分，见 `AppendFill` / `AppendLot`。
type Book struct {
	mu       sync.RWMutex
	orders   map[string]OrderLedgerEntry
	orderSeq []string
	fills    map[string]FillLedgerEntry
	fillSeq  []string
	lots     []PositionLot
	cash     []CashLedgerEntry
	acks     *AckChain
}

// NewBook 返回空账本。
func NewBook() *Book {
	return &Book{
		orders: make(map[string]OrderLedgerEntry),
		fills:  make(map[string]FillLedgerEntry),
		acks:   NewAckChain(),
	}
}

// AppendOrder 追加一条订单记录；主键重复返回 ErrLedgerDuplicate。
func (b *Book) AppendOrder(e OrderLedgerEntry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.orders[e.OrderID]; exists {
		return fmt.Errorf("%w: order_id=%q", ErrLedgerDuplicate, e.OrderID)
	}
	b.orders[e.OrderID] = e
	b.orderSeq = append(b.orderSeq, e.OrderID)
	return nil
}

// AppendAck 追加一条落账确认（I-V36.P5）。
//
// 链结构（重复 / 乱序 / prev）由 `AckChain` 把关；这里补的是**订单事实**：
// 确认必须挂在本账本已有的订单上、成交量不得超过委托量、状态与成交量互相
// 自洽。「确认落到别的订单上」在这两层里都会红，不会静默入账。
func (b *Book) AppendAck(e AckEntry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	order, ok := b.orders[e.OrderID]
	if !ok {
		return fmt.Errorf("%w: ack %q 指向账本内不存在的订单 %q —— 确认不得挂到别处",
			ErrAckMisattributed, e.AckID, e.OrderID)
	}
	if err := ackMatchesOrder(e, order); err != nil {
		return err
	}
	return b.acks.Append(e)
}

// ackMatchesOrder 校验确认与订单事实是否自洽。
func ackMatchesOrder(e AckEntry, order OrderLedgerEntry) error {
	if e.FilledQuantity > order.Quantity+fillEpsilon {
		return fmt.Errorf("%w: ack %q 确认成交 %.4f 超过订单 %q 的委托量 %.4f —— 确认挂错了订单",
			ErrAckMisattributed, e.AckID, e.FilledQuantity, order.OrderID, order.Quantity)
	}
	switch e.Status {
	case AckAccepted, AckRejected:
		if e.FilledQuantity != 0 {
			return fmt.Errorf("%w: ack %q 是 %s，却带着 %.4f 的确认成交量",
				ErrEntryInvalid, e.AckID, e.Status, e.FilledQuantity)
		}
	case AckPartialFilled:
		if e.FilledQuantity <= 0 || e.FilledQuantity >= order.Quantity-fillEpsilon {
			return fmt.Errorf("%w: ack %q 是部分成交，确认成交量 %.4f 应落在 (0, %.4f) 之间",
				ErrEntryInvalid, e.AckID, e.FilledQuantity, order.Quantity)
		}
	case AckFilled:
		if math.Abs(e.FilledQuantity-order.Quantity) > fillEpsilon {
			return fmt.Errorf("%w: ack %q 是全部成交，确认成交量 %.4f 应等于委托量 %.4f",
				ErrEntryInvalid, e.AckID, e.FilledQuantity, order.Quantity)
		}
	case AckCancelled:
		if e.FilledQuantity >= order.Quantity-fillEpsilon {
			return fmt.Errorf("%w: ack %q 是撤销，但确认成交量 %.4f 已达委托量 %.4f",
				ErrEntryInvalid, e.AckID, e.FilledQuantity, order.Quantity)
		}
	}
	return nil
}

// Acks 返回某订单的确认链副本（按追加顺序）。
func (b *Book) Acks(orderID string) []AckEntry {
	return b.acks.Entries(orderID)
}

// AppendFill 追加一条成交记录。
//
// 除了记录自身合法，还要求：订单必须在账本内、决策/标的/方向与订单一致、
// 同一订单的成交总量不超委托量（逐笔守恒）、**且被确认覆盖**（I-V36.P5：
// 累计成交不得超过该订单累计已确认的成交量）。
func (b *Book) AppendFill(e FillLedgerEntry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.fills[e.FillID]; exists {
		return fmt.Errorf("%w: fill_id=%q", ErrLedgerDuplicate, e.FillID)
	}
	order, ok := b.orders[e.OrderID]
	if !ok {
		return fmt.Errorf("%w: fill_id=%q order_id=%q", ErrFillWithoutOrder, e.FillID, e.OrderID)
	}
	if order.DecisionID != e.DecisionID {
		return fmt.Errorf("%w: fill %q 的 decision_id(%q) 与订单(%q) 不一致",
			ErrEntryInvalid, e.FillID, e.DecisionID, order.DecisionID)
	}
	if order.Symbol != e.Symbol || order.Side != e.Side {
		return fmt.Errorf("%w: fill %q 的 (symbol,side)=(%s,%s) 与订单 (%s,%s) 不一致",
			ErrEntryInvalid, e.FillID, e.Symbol, e.Side, order.Symbol, order.Side)
	}
	filled := b.filledQuantityLocked(e.OrderID) + e.Quantity
	if filled > order.Quantity+fillEpsilon {
		return fmt.Errorf("%w: order_id=%q 委托 %.4f，累计成交 %.4f",
			ErrOverfill, e.OrderID, order.Quantity, filled)
	}
	// 超出已确认量的成交不是成交：那是「账本比柜台先知道」，只能来自本地推测。
	ack, confirmed := b.acks.tailLocked(e.OrderID)
	if !confirmed || !ack.Status.fillBearing() {
		return fmt.Errorf("%w: fill %q 所属订单 %q 最新确认=%q，不足以支撑成交",
			ErrUnacknowledged, e.FillID, e.OrderID, ack.Status)
	}
	if filled > ack.FilledQuantity+fillEpsilon {
		return fmt.Errorf("%w: fill %q 使订单 %q 累计成交 %.4f，超过已确认量 %.4f",
			ErrUnacknowledged, e.FillID, e.OrderID, filled, ack.FilledQuantity)
	}
	b.fills[e.FillID] = e
	b.fillSeq = append(b.fillSeq, e.FillID)
	return nil
}

// AppendLot 追加一条持仓批次。
//
// 持仓由买入成交派生，因此同样受确认门禁约束：某标的的持仓批次合计不得超过
// 该标的**已确认**的买入量。没有确认的成交不会出现在 `Fills()`，也就不可能
// 变成持仓 —— 这里再钉一次，防止有人绕过 AppendFill 直接造批次。
func (b *Book) AppendLot(l PositionLot) error {
	if err := l.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	booked := l.Quantity
	for _, existing := range b.lots {
		if existing.LotID == l.LotID {
			return fmt.Errorf("%w: lot_id=%q", ErrLedgerDuplicate, l.LotID)
		}
		if existing.Symbol == l.Symbol {
			booked += existing.Quantity
		}
	}
	if confirmed := b.confirmedBuyQuantityLocked(l.Symbol); booked > confirmed+fillEpsilon {
		return fmt.Errorf("%w: %s 的持仓批次合计 %.4f 超过已确认买入量 %.4f",
			ErrUnacknowledged, l.Symbol, booked, confirmed)
	}
	b.lots = append(b.lots, l)
	return nil
}

// AppendCash 追加一条现金流水。
func (b *Book) AppendCash(c CashLedgerEntry) error {
	if err := c.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, existing := range b.cash {
		if existing.EntryID == c.EntryID {
			return fmt.Errorf("%w: cash entry_id=%q", ErrLedgerDuplicate, c.EntryID)
		}
	}
	b.cash = append(b.cash, c)
	return nil
}

// Orders 按追加顺序返回订单副本。
func (b *Book) Orders() []OrderLedgerEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]OrderLedgerEntry, 0, len(b.orderSeq))
	for _, id := range b.orderSeq {
		out = append(out, b.orders[id])
	}
	return out
}

// Fills 按追加顺序返回成交副本。
func (b *Book) Fills() []FillLedgerEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]FillLedgerEntry, 0, len(b.fillSeq))
	for _, id := range b.fillSeq {
		out = append(out, b.fills[id])
	}
	return out
}

// Lots 按追加顺序返回持仓批次副本。
func (b *Book) Lots() []PositionLot {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]PositionLot, len(b.lots))
	copy(out, b.lots)
	return out
}

// Cash 按追加顺序返回现金流水副本。
func (b *Book) Cash() []CashLedgerEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]CashLedgerEntry, len(b.cash))
	copy(out, b.cash)
	return out
}

// Order 按键读回订单。
func (b *Book) Order(orderID string) (OrderLedgerEntry, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	e, ok := b.orders[orderID]
	return e, ok
}

// CheckConservation 做账本守恒校验（ADR-044 D3 的「账本守恒」在账本侧的落点）。
//
// 校验六件事，全部违规用 errors.Join 一次性报出（只报第一条会让修一轮跑一轮）：
//
//  1. 每条成交都能找到订单，且 decision/symbol/side 与订单一致；
//  2. 同一订单的累计成交量不超过委托量；
//  3. 现金流水按 (account, currency) 的余额链闭合：上一笔余额 + 本笔变动 = 本笔余额；
//  4. 每个标的上持仓批次的合计不超过该标的的累计买入成交量
//     （账本不负责期初持仓，所以只查「不超过」，不查相等）；
//  5. 确认链结构完整（I-V36.P5：每单从第 1 环起连续、prev 闭合、确认号不跨订单）；
//  6. 每条成交都被确认覆盖（没有确认的成交不得留在账本里）。
func (b *Book) CheckConservation() error {
	b.mu.RLock()
	defer b.mu.RUnlock()

	var problems []error
	buyQtyBySymbol := map[string]float64{}
	filledByOrder := map[string]float64{}
	for _, id := range b.fillSeq {
		fill := b.fills[id]
		order, ok := b.orders[fill.OrderID]
		if !ok {
			problems = append(problems, fmt.Errorf("%w: fill_id=%q order_id=%q", ErrFillWithoutOrder, fill.FillID, fill.OrderID))
			continue
		}
		if order.DecisionID != fill.DecisionID {
			problems = append(problems, fmt.Errorf("%w: fill %q 的 decision_id 与订单不一致", ErrEntryInvalid, fill.FillID))
		}
		if order.Symbol != fill.Symbol || order.Side != fill.Side {
			problems = append(problems, fmt.Errorf("%w: fill %q 的 (symbol,side) 与订单不一致", ErrEntryInvalid, fill.FillID))
		}
		filledByOrder[fill.OrderID] += fill.Quantity
		if fill.Side == SideBuy {
			buyQtyBySymbol[fill.Symbol] += fill.Quantity
		}
	}
	for _, orderID := range b.orderSeq {
		order := b.orders[orderID]
		filled := filledByOrder[orderID]
		if filled > order.Quantity+fillEpsilon {
			problems = append(problems, fmt.Errorf("%w: order_id=%q 委托 %.4f，累计成交 %.4f",
				ErrOverfill, orderID, order.Quantity, filled))
		}
		if filled > 0 {
			confirmed := b.ackCoverageLocked(orderID)
			if filled > confirmed+fillEpsilon {
				problems = append(problems, fmt.Errorf("%w: order_id=%q 累计成交 %.4f 超过已确认量 %.4f",
					ErrUnacknowledged, orderID, filled, confirmed))
			}
		}
	}
	problems = append(problems, b.checkAckChainLocked()...)
	problems = append(problems, b.checkCashChainLocked()...)

	lotQtyBySymbol := map[string]float64{}
	for _, lot := range b.lots {
		lotQtyBySymbol[lot.Symbol] += lot.Quantity
	}
	for symbol, lotQty := range lotQtyBySymbol {
		if lotQty > buyQtyBySymbol[symbol]+fillEpsilon {
			problems = append(problems, fmt.Errorf(
				"%w: %s 的持仓批次合计 %.4f 超过累计买入成交 %.4f",
				ErrEntryInvalid, symbol, lotQty, buyQtyBySymbol[symbol]))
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

// checkCashChainLocked 按账户+币种分别校验余额链。
func (b *Book) checkCashChainLocked() []error {
	type balanceKey struct {
		account  string
		currency string
	}
	last := map[balanceKey]float64{}
	var problems []error
	for _, entry := range b.cash {
		key := balanceKey{account: entry.Account, currency: entry.Currency}
		begin, seen := last[key]
		expected := begin + entry.Amount
		if seen && math.Abs(expected-entry.BalanceAfter) > cashEpsilon {
			problems = append(problems, fmt.Errorf(
				"%w: %s/%s entry=%q 期初 %.4f + 变动 %.4f ≠ 余额 %.4f",
				ErrCashChainBroken, entry.Account, entry.Currency, entry.EntryID, begin, entry.Amount, entry.BalanceAfter))
		}
		last[key] = entry.BalanceAfter
	}
	return problems
}

// filledQuantityLocked 返回某订单已入账的成交总量（调用方持锁）。
func (b *Book) filledQuantityLocked(orderID string) float64 {
	var total float64
	for _, id := range b.fillSeq {
		if b.fills[id].OrderID == orderID {
			total += b.fills[id].Quantity
		}
	}
	return total
}

// ackCoverageLocked 返回某订单当前被确认覆盖的成交量（调用方持锁）。
//
// 取链上累计成交口径的最大值：受理（accepted）/拒绝（rejected）的形状校验
// 已保证成交量为 0，而「部分成交后撤销」的订单，其已确认成交量记在 cancelled
// 那一环上 —— 撤销不是「没成交过」。
func (b *Book) ackCoverageLocked(orderID string) float64 {
	var covered float64
	for _, ack := range b.acks.Entries(orderID) {
		if ack.FilledQuantity > covered {
			covered = ack.FilledQuantity
		}
	}
	return covered
}

// confirmedBuyQuantityLocked 返回某标的已确认的买入量（调用方持锁）。
func (b *Book) confirmedBuyQuantityLocked(symbol string) float64 {
	var total float64
	for _, orderID := range b.orderSeq {
		order := b.orders[orderID]
		if order.Side != SideBuy || order.Symbol != symbol {
			continue
		}
		total += math.Min(b.ackCoverageLocked(orderID), order.Quantity)
	}
	return total
}

// checkAckChainLocked 校验整条确认链的结构（调用方持锁）。
//
// 确认只能经 `AppendAck` 进来（结构由 `AckChain` 当场把关），所以这里再验一遍
// 只用于兜住「内部不变式被后来的改动破坏」；从存储/审计流批量读回的确认应直接
// 用 `VerifyAckChain`，那条路径才可能带着缺口。
func (b *Book) checkAckChainLocked() []error {
	if entries := b.acks.All(); len(entries) > 0 {
		if err := VerifyAckChain(entries); err != nil {
			return []error{err}
		}
	}
	return nil
}

// contentHash 把记录编码成 canonical JSON 后取 sha256。
//
// encoding/json 对结构体字段按声明序输出，同一记录的字节流稳定，
// 因此 hash 可直接用于「事后有没有被改写」的取证。
func contentHash(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("ledger: 计算记录 hash 失败: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// fillEpsilon 是撮合取整后的浮点容差（A 股最小单位 100 股的 1e-6）。
const fillEpsilon = 1e-6

// cashEpsilon 是现金余额比的浮点容差（元，1e-6）。
const cashEpsilon = 1e-6
