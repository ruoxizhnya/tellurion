package trading

// CORE-V2-V17-ARRIVAL-LEDGER-WRITE：实盘订单 → 权威账本的写点。
//
// 为什么必须有这一段：`pkg/ledger` 在此之前只有 paper 一个生产写入者
// （`paper_ledger.go`），实盘链路 `LiveTrader → brokerhttp.Trader →
// BrokerHTTPPort` 只把结果回给调用方、不落账。于是「这笔滑点是怎么来的、
// 是哪个决策下的、决策时点的价格是多少」在真实路径上事后无法重建，
// TCA（V-37）与成本归因只能看回测。本文件补的就是这一段落账。
//
// 五条纪律写进代码而不是文档：
//
//  1. **决策引用是硬前置**：`decision_id` 为空时在**报送前**拒绝
//     （`ErrOrderWithoutDecision`），通道一次都不会被调用 —— 订单已经发出去
//     才发现无法回溯，等于把「为什么下」永久丢掉。
//  2. **到达价三态原样落账**：决策时点未捕获就写 `uncovered` + 原因；
//     绝不填 0，也绝不拿成交价/委托价顶替（ADR-048 D5）。通道回带的观测
//     能覆盖本端捕获，但「回带缺键」不能（通道没回带 ≠ 本端没捕获）。
//  3. **成交以回执为准**：一笔成交只有在通道回执（`FillReceipt`）到达后才
//     落账；回执自带 `fill_id` 与费用，不用委托价/本地撮合推断成交。
//  4. **重复回执不得写两笔**：`fill_id` 是幂等键。同 `fill_id` 且内容一致
//     ⇒ 计为 `replayed`、不写第二笔；同 `fill_id` 而数量/价格/费用任一不符
//     ⇒ **报错**（`ErrFillReceiptMismatch`）。把撞号的两次不同成交静默合并
//     成一笔，比重复落账更糟：账看起来是平的，事实已经错了。
//  5. **费用未回带不得记 0**：`FillReceipt.Fee == nil` 直接报错。0 会把
//     「成本未知」洗成「成本为零」，守恒式照样成立，结论全错。
//
// 确认链（I-V36.P5）照旧：成交必须被确认覆盖。因此本写入器在成交前按累计
// 回执量补一条确认环；通道状态 `unknown`（未决）**不写确认** —— 未决不是
// 受理，写 confirmed 就是替通道下结论。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
	"tellurion/pkg/execution"
	"tellurion/pkg/ledger"
)

// 实盘账本写入的哨兵错误：调用方用 errors.Is 取证，不解析错误字符串。
var (
	// ErrFillReceiptMismatch 表示同一 fill_id 的回执内容不一致。
	ErrFillReceiptMismatch = errors.New("trading: 同一 fill_id 的成交回执内容不一致（重复回执不是可改写回执）")
	// ErrFillReceiptFeeUnknown 表示回执没带费用：不得以 0 入账。
	ErrFillReceiptFeeUnknown = errors.New("trading: 成交回执未回带费用（不得以 0 入账）")
	// ErrFillReceiptInvalid 表示回执形状不合法（缺 fill_id / 订单号 / 数量价格时间）。
	ErrFillReceiptInvalid = errors.New("trading: 成交回执不合法")
)

// liveLedgerEpsilon 是数量/金额比较的容差（与 pkg/ledger 的 fillEpsilon 同量级）。
const liveLedgerEpsilon = 1e-9

// liveAckProducerPrefix 是写点补确认时的产生方前缀（后接通道名）。
const liveAckProducerPrefix = "channel:"

// LiveOrderRequest 是一次实盘下单的落账输入。
//
// `DecisionID` 必填：它把订单接回「假设 → 意图 → 决策 → 订单」的链。
// `Arrival` 零值表示调用方没有在决策时点捕获，写入器会用 `ArrivalSource`
// 在报送前补捕；源也未装配时落 uncovered + 原因。
type LiveOrderRequest struct {
	DecisionID  string
	Symbol      string
	Direction   cdom.Direction
	OrderType   domain.OrderType
	Quantity    float64
	Price       float64
	Arrival     ledger.PriceObservation
	SubmittedAt time.Time
}

// FillReceipt 是通道回带的一笔成交（`fill_id` 是幂等键）。
//
// 费用用指针表达三态：nil = 通道没回带（不得以 0 入账），非 nil = 通道口径
// 的费用合计（佣金 + 印花税 + 过户费）。这与 `ledger.DecodeArrivalPrice`
// 用 `*float64` 表达「没给」是同一条纪律。
type FillReceipt struct {
	FillID   string
	OrderID  string
	Quantity float64
	Price    float64
	Fee      *float64
	FilledAt time.Time
}

// FillReceiptSource 是通道的成交回执读取面（broker 的
// `GET /api/broker/accounts/{id}/fills?since=`）。
//
// `since` **含边界**：同一笔回执会被反复读到，写入器靠 `fill_id` 去重，
// 不能靠「读到了就一定是新的」。
type FillReceiptSource interface {
	FillReceipts(ctx context.Context, since time.Time) ([]FillReceipt, error)
}

// LiveLedgerConfig 是实盘账本写入器的装配参数。
type LiveLedgerConfig struct {
	// Book 是权威账本（必填）。
	Book *ledger.Book
	// Trader 是实盘通道（必填）：只被用来报送订单，本写入器不改变其语义。
	Trader LiveTrader
	// Receipts 是成交回执源（可选）。nil 时订单与确认照常落账，成交改由
	// `RecordFill` 显式写入（回执推送 / 批量对账路径）。
	Receipts FillReceiptSource
	// ArrivalSource 是决策时点行情源（可选）。nil 时未捕获的到达价记
	// uncovered + 原因，绝不填 0。
	ArrivalSource ArrivalSource
	// Account / Currency 是现金流水所属账户与币种（必填：现金链按这两个键分组）。
	Account  string
	Currency string
	// OpeningCash 是账户期初现金（第一笔现金流的期初余额）。
	OpeningCash float64
	// Venue 是账本里的成交场所标记；空串取 Trader.Name()。
	Venue string
	// Now 可选；nil 用 time.Now（只用于缺失时间戳时的兜底，不参与派生）。
	Now func() time.Time
}

// LiveLedgerWriter 把经实盘通道的订单与成交写进权威账本。
//
// 并发安全：账本的 Append 自身是并发的，但「确认环序号」「现金余额链」
// 是读-改-写，必须由本写入器串行化，故所有写入路径共用一把锁。
type LiveLedgerWriter struct {
	book     *ledger.Book
	trader   LiveTrader
	receipts FillReceiptSource
	arrival  ArrivalSource
	account  string
	currency string
	venue    string
	now      func() time.Time

	mu      sync.Mutex
	balance float64
	fills   map[string]ledger.FillLedgerEntry
	since   time.Time
}

// NewLiveLedgerWriter 构造实盘账本写入器；参数非法即拒绝（不做半装配）。
func NewLiveLedgerWriter(cfg LiveLedgerConfig) (*LiveLedgerWriter, error) {
	if cfg.Book == nil {
		return nil, fmt.Errorf("live ledger: Book 必填（没有账本的写入器等于把实盘成交继续丢在内存里）")
	}
	if cfg.Trader == nil {
		return nil, fmt.Errorf("live ledger: Trader 必填")
	}
	account := strings.TrimSpace(cfg.Account)
	if account == "" {
		return nil, fmt.Errorf("live ledger: Account 必填（现金流水按账户分链）")
	}
	currency := strings.TrimSpace(cfg.Currency)
	if currency == "" {
		return nil, fmt.Errorf("live ledger: Currency 必填（现金流水按币种分链）")
	}
	if math.IsNaN(cfg.OpeningCash) || math.IsInf(cfg.OpeningCash, 0) {
		return nil, fmt.Errorf("live ledger: OpeningCash 不是有限数（%v）", cfg.OpeningCash)
	}
	venue := strings.TrimSpace(cfg.Venue)
	if venue == "" {
		venue = cfg.Trader.Name()
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}

	w := &LiveLedgerWriter{
		book:     cfg.Book,
		trader:   cfg.Trader,
		receipts: cfg.Receipts,
		arrival:  cfg.ArrivalSource,
		account:  account,
		currency: currency,
		venue:    venue,
		now:      now,
		balance:  cfg.OpeningCash,
		fills:    map[string]ledger.FillLedgerEntry{},
	}
	// 蓝图重启后接着同一本账写：已落账的成交与现金余额要从账本里恢复，
	// 否则第一笔新现金流的期初余额会回到 OpeningCash，链条当场断裂。
	for _, entry := range cfg.Book.Fills() {
		w.fills[entry.FillID] = entry
	}
	for _, entry := range cfg.Book.Cash() {
		if entry.Account == account && entry.Currency == currency {
			w.balance = entry.BalanceAfter
		}
	}
	return w, nil
}

// Submit 报送一笔实盘订单并落账。
//
// 顺序是刻意的：先校验决策引用与到达价（失败则通道零调用），再报送，
// 最后落「订单 + 确认」。订单已报送之后的账本失败会以「已报送」开头返回，
// 调用方据此**不得重发**（重发就是第二笔真订单）。
func (w *LiveLedgerWriter) Submit(ctx context.Context, req LiveOrderRequest) (*OrderResult, error) {
	if strings.TrimSpace(req.DecisionID) == "" {
		return nil, fmt.Errorf("%w: symbol=%q —— 实盘订单落账前必须先有决策引用", ErrOrderWithoutDecision, req.Symbol)
	}
	if strings.TrimSpace(req.Symbol) == "" {
		return nil, fmt.Errorf("live ledger: symbol 必填")
	}
	if math.IsNaN(req.Quantity) || req.Quantity <= 0 {
		return nil, fmt.Errorf("live ledger: %s 的委托量必须 > 0（当前 %v）", req.Symbol, req.Quantity)
	}

	arrival := req.Arrival
	if arrival.State == "" {
		// 决策时点未捕获：就地补捕。源未装配 → uncovered + 原因（不是 0）。
		arrival = CaptureArrival(ctx, w.arrival, req.Symbol, req.Direction)
	} else if err := arrival.Validate(); err != nil {
		// 非法观测（captured 0 / 负数 / uncovered 却带值）在报送前就拒绝：
		// 发出去再被通道拒单只会制造一张没有到达价的真订单。
		return nil, fmt.Errorf("live ledger: %s 的到达价非法，拒绝下单: %w", req.Symbol, err)
	}

	result, err := w.trader.SubmitOrder(ctx, req.Symbol, req.Direction, req.OrderType, req.Quantity, req.Price)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, fmt.Errorf("live ledger: 通道对 %s 返回空结果（无法落账）", req.Symbol)
	}
	if strings.TrimSpace(result.OrderID) == "" {
		return result, fmt.Errorf("live ledger: 通道对 %s 返回空订单号 —— 无法落账", req.Symbol)
	}

	observed, err := mergeArrival(arrival, result.ArrivalPrice)
	if err != nil {
		return result, fmt.Errorf("live ledger: 订单 %s 已报送，但%s（账本未写入）", result.OrderID, err)
	}
	if err := w.bookOrder(result, req, observed); err != nil {
		return result, fmt.Errorf("live ledger: 订单 %s 已报送，但账本写入失败: %w", result.OrderID, err)
	}
	if w.receipts != nil {
		if err := w.ingestOrder(ctx, result.OrderID); err != nil {
			return result, fmt.Errorf("live ledger: 订单 %s 已报送，但成交回执入账失败: %w", result.OrderID, err)
		}
	}
	return result, nil
}

// RecordFill 把一条通道成交回执落账。
//
// 返回值 written：true = 本次新写入；false = 同 `fill_id` 同内容的重复回执
// （已忽略，不算新写入）。同 `fill_id` 内容不一致返回 `ErrFillReceiptMismatch`。
func (w *LiveLedgerWriter) RecordFill(_ context.Context, receipt FillReceipt) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.recordFillLocked(receipt)
}

// IngestResult 是一次回执拉取的计数。
//
// `Written` 与 `Replayed` 分开计数：`since` 含边界，同一笔会被反复读到，
// 把「读到了但没写」算成新写入会让「今天落了几笔」永远偏高。
type IngestResult struct {
	// Pulled 是本次从通道读到的回执条数。
	Pulled int
	// Written 是本次新写入账本的成交笔数。
	Written int
	// Replayed 是 `fill_id` 已存在且内容一致、被跳过的笔数。
	Replayed int
}

// Ingest 从回执源拉取成交并逐笔落账（幂等）。
func (w *LiveLedgerWriter) Ingest(ctx context.Context) (IngestResult, error) {
	if w.receipts == nil {
		return IngestResult{}, fmt.Errorf("live ledger: 未装配成交回执源（Receipts），无法拉取成交")
	}
	w.mu.Lock()
	since := w.since
	w.mu.Unlock()

	receipts, err := w.receipts.FillReceipts(ctx, since)
	if err != nil {
		return IngestResult{}, fmt.Errorf("live ledger: 拉取成交回执失败: %w", err)
	}
	return w.ingest(ctx, receipts)
}

// ingestOrder 只落账指定订单的回执（Submit 之后的即时落账）。
//
// 其他订单的回执留到显式 `Ingest`：Submit 不该因为账户里别的手工成交
// 而失败，也不该替它们下结论。
func (w *LiveLedgerWriter) ingestOrder(ctx context.Context, orderID string) error {
	w.mu.Lock()
	since := w.since
	w.mu.Unlock()

	receipts, err := w.receipts.FillReceipts(ctx, since)
	if err != nil {
		return fmt.Errorf("拉取成交回执失败: %w", err)
	}
	mine := make([]FillReceipt, 0, len(receipts))
	for _, receipt := range receipts {
		if receipt.OrderID == orderID {
			mine = append(mine, receipt)
		}
	}
	_, err = w.ingest(ctx, mine)
	return err
}

// ingest 逐笔落账并推进回执水位。
func (w *LiveLedgerWriter) ingest(ctx context.Context, receipts []FillReceipt) (IngestResult, error) {
	result := IngestResult{Pulled: len(receipts)}
	var newest time.Time
	for _, receipt := range receipts {
		written, err := w.RecordFill(ctx, receipt)
		if err != nil {
			return result, err
		}
		if written {
			result.Written++
		} else {
			result.Replayed++
		}
		if receipt.FilledAt.After(newest) {
			newest = receipt.FilledAt
		}
	}
	if !newest.IsZero() {
		w.mu.Lock()
		if newest.After(w.since) {
			w.since = newest
		}
		w.mu.Unlock()
	}
	return result, nil
}

// bookOrder 写订单与首轮确认（同一把锁内完成，避免半份记录）。
func (w *LiveLedgerWriter) bookOrder(result *OrderResult, req LiveOrderRequest, arrival ledger.PriceObservation) error {
	side, err := liveLedgerSide(req.Direction)
	if err != nil {
		return err
	}
	quantity := req.Quantity
	if result.Quantity > 0 {
		quantity = result.Quantity
	}
	submitted := req.SubmittedAt
	if submitted.IsZero() {
		submitted = result.SubmittedAt
	}
	if submitted.IsZero() {
		submitted = w.now()
	}
	order := ledger.OrderLedgerEntry{
		OrderID:      result.OrderID,
		DecisionID:   req.DecisionID,
		Symbol:       req.Symbol,
		Side:         side,
		OrderType:    string(req.OrderType),
		Quantity:     quantity,
		ArrivalPrice: arrival,
		SubmittedAt:  submitted,
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if existing, ok := w.book.Order(order.OrderID); ok {
		// 通道重放（同 client_order_id）不得写第二张订单；内容不一致则是
		// 撞号事故，必须报出来而不是按重放吞掉。
		if err := sameOrderContent(existing, order); err != nil {
			return err
		}
		return nil
	}
	if err := w.book.AppendOrder(order); err != nil {
		return err
	}
	ack, write, note := ackForResult(result, order)
	if note != "" {
		if result.Message == "" {
			result.Message = note
		} else {
			result.Message += "; " + note
		}
	}
	if !write {
		return nil
	}
	return w.book.AppendAck(ack)
}

// recordFillLocked 在持锁状态下落一笔成交（含确认补环与现金流水）。
func (w *LiveLedgerWriter) recordFillLocked(receipt FillReceipt) (bool, error) {
	if strings.TrimSpace(receipt.FillID) == "" {
		return false, fmt.Errorf("%w: 缺少 fill_id（没有身份的成交不是回执）", ErrFillReceiptInvalid)
	}
	if strings.TrimSpace(receipt.OrderID) == "" {
		return false, fmt.Errorf("%w: fill %q 缺少 order_id", ErrFillReceiptInvalid, receipt.FillID)
	}
	if math.IsNaN(receipt.Quantity) || math.IsInf(receipt.Quantity, 0) || receipt.Quantity <= 0 {
		return false, fmt.Errorf("%w: fill %q 的数量必须 > 0（当前 %v）", ErrFillReceiptInvalid, receipt.FillID, receipt.Quantity)
	}
	if math.IsNaN(receipt.Price) || math.IsInf(receipt.Price, 0) || receipt.Price <= 0 {
		return false, fmt.Errorf("%w: fill %q 的价格必须 > 0（当前 %v）", ErrFillReceiptInvalid, receipt.FillID, receipt.Price)
	}
	if receipt.FilledAt.IsZero() {
		return false, fmt.Errorf("%w: fill %q 缺少 filled_at", ErrFillReceiptInvalid, receipt.FillID)
	}
	if receipt.Fee == nil {
		// 0 会让守恒式「成本项」凭空消失，且没有任何迹象说明它是补的。
		return false, fmt.Errorf("%w: fill_id=%q —— 缺费用键不等于免费", ErrFillReceiptFeeUnknown, receipt.FillID)
	}
	fee := *receipt.Fee
	if math.IsNaN(fee) || math.IsInf(fee, 0) || fee < 0 {
		return false, fmt.Errorf("%w: fill %q 的费用必须 ≥ 0（当前 %v）", ErrFillReceiptInvalid, receipt.FillID, fee)
	}

	order, ok := w.book.Order(receipt.OrderID)
	if !ok {
		return false, fmt.Errorf("%w: fill_id=%q order_id=%q —— 成交必须挂在账本内的订单上",
			ledger.ErrFillWithoutOrder, receipt.FillID, receipt.OrderID)
	}

	if existing, seen := w.fills[receipt.FillID]; seen {
		if err := sameFillContent(existing, receipt); err != nil {
			return false, err
		}
		return false, nil // 同 fill_id 同内容：重放，不写第二笔
	}

	entry := ledger.FillLedgerEntry{
		FillID:       receipt.FillID,
		OrderID:      order.OrderID,
		DecisionID:   order.DecisionID,
		Symbol:       order.Symbol,
		Side:         order.Side,
		Quantity:     receipt.Quantity,
		Price:        receipt.Price,
		Fee:          fee,
		FeeCaliberID: execution.FeeCaliberID,
		FilledAt:     receipt.FilledAt,
		Venue:        w.venue,
	}
	if err := w.coverFillLocked(order, entry); err != nil {
		return false, err
	}
	if err := w.book.AppendFill(entry); err != nil {
		return false, err
	}
	if err := w.appendCashLocked(entry); err != nil {
		return false, err
	}
	w.fills[entry.FillID] = entry
	return true, nil
}

// coverFillLocked 保证成交被确认覆盖（I-V36.P5）：累计确认量不够时补一环。
func (w *LiveLedgerWriter) coverFillLocked(order ledger.OrderLedgerEntry, fill ledger.FillLedgerEntry) error {
	cumulative := w.bookedQuantityLocked(order.OrderID) + fill.Quantity
	if cumulative > order.Quantity+liveLedgerEpsilon {
		return fmt.Errorf("%w: order_id=%q 委托 %.4f，累计成交 %.4f",
			ledger.ErrOverfill, order.OrderID, order.Quantity, cumulative)
	}
	acks := w.book.Acks(order.OrderID)
	if len(acks) > 0 {
		tail := acks[len(acks)-1]
		covered := tail.Status == ledger.AckPartialFilled || tail.Status == ledger.AckFilled
		if covered && tail.FilledQuantity+liveLedgerEpsilon >= cumulative {
			return nil
		}
	}
	status := ledger.AckPartialFilled
	if math.Abs(cumulative-order.Quantity) <= liveLedgerEpsilon {
		status = ledger.AckFilled
	}
	seq := uint64(len(acks) + 1)
	ack := ledger.AckEntry{
		AckID:          fmt.Sprintf("%s-A%d", order.OrderID, seq),
		OrderID:        order.OrderID,
		Seq:            seq,
		Status:         status,
		Producer:       liveAckProducerPrefix + w.venue,
		FilledQuantity: cumulative,
		ConfirmedAt:    fill.FilledAt,
	}
	return w.book.AppendAck(ack)
}

// appendCashLocked 写一笔现金流水并推进余额链。
func (w *LiveLedgerWriter) appendCashLocked(fill ledger.FillLedgerEntry) error {
	notional := fill.Price * fill.Quantity
	kind := ledger.CashBuy
	amount := -(notional + fill.Fee)
	if fill.Side == ledger.SideSell {
		kind = ledger.CashSell
		amount = notional - fill.Fee
	}
	w.balance += amount
	entry := ledger.CashLedgerEntry{
		EntryID:      "CASH-" + fill.FillID,
		Account:      w.account,
		Currency:     w.currency,
		Kind:         kind,
		Amount:       amount,
		BalanceAfter: w.balance,
		RefID:        fill.FillID,
		At:           fill.FilledAt,
	}
	return w.book.AppendCash(entry)
}

// bookedQuantityLocked 返回某订单已入账的成交总量（调用方持锁）。
func (w *LiveLedgerWriter) bookedQuantityLocked(orderID string) float64 {
	var total float64
	for _, entry := range w.fills {
		if entry.OrderID == orderID {
			total += entry.Quantity
		}
	}
	return total
}

// ackForResult 把通道回报状态翻成第一条落账确认。
//
// 返回 write=false 表示**不写确认**：`unknown`（未决）既不是受理也不是成交，
// 替通道写 confirmed 就是替它下结论；未知状态同理，如实留空并由 note 说明。
func ackForResult(result *OrderResult, order ledger.OrderLedgerEntry) (ledger.AckEntry, bool, string) {
	at := result.SubmittedAt
	if at.IsZero() {
		at = order.SubmittedAt
	}
	base := ledger.AckEntry{
		AckID:       order.OrderID + "-A1",
		OrderID:     order.OrderID,
		Seq:         1,
		Producer:    liveAckProducerPrefix + "channel",
		ConfirmedAt: at,
	}
	switch result.Status {
	case "pending":
		base.Status = ledger.AckAccepted
		return base, true, ""
	case "partial":
		if result.FilledQty <= 0 || result.FilledQty >= order.Quantity-liveLedgerEpsilon {
			base.Status = ledger.AckAccepted
			return base, true, "账本：通道回报 partial 但未带有效成交量，按受理记（成交待回执）"
		}
		base.Status = ledger.AckPartialFilled
		base.FilledQuantity = result.FilledQty
		return base, true, ""
	case "filled":
		base.Status = ledger.AckFilled
		base.FilledQuantity = order.Quantity
		return base, true, ""
	case "rejected":
		base.Status = ledger.AckRejected
		base.Reason = nonEmpty(result.Message, "通道拒单")
		return base, true, ""
	case "cancelled":
		base.Status = ledger.AckCancelled
		base.Reason = nonEmpty(result.Message, "通道回报订单已撤销")
		return base, true, ""
	case "expired":
		base.Status = ledger.AckCancelled
		base.Reason = nonEmpty(result.Message, "通道回报订单已过期")
		return base, true, ""
	case "unknown":
		return ledger.AckEntry{}, false, "账本：通道状态 unknown（未决），不写确认 —— 未决不是受理，成交待回执确认"
	default:
		return ledger.AckEntry{}, false, fmt.Sprintf("账本：通道状态 %q 不在词表内，不写确认", result.Status)
	}
}

// mergeArrival 合并本端决策时点捕获与通道回带观测。
//
// 规则与 `BrokerHTTPPort.applyFillDetail` 同一口径：回带 captured 才覆盖本端；
// 回带缺键（零值 State）不覆盖；回带非法值是协议违规，报错。
func mergeArrival(local, fromChannel ledger.PriceObservation) (ledger.PriceObservation, error) {
	switch fromChannel.State {
	case "":
		return local, nil
	case ledger.PriceCaptured:
		return fromChannel, nil
	case ledger.PriceUncovered:
		if local.Known() {
			return local, nil
		}
		return fromChannel, nil
	default:
		return ledger.PriceObservation{}, fmt.Errorf("通道回带的到达价状态 %q 不在词表内", fromChannel.State)
	}
}

// sameOrderContent 判定同一 order_id 的两次回执是否指同一笔订单。
func sameOrderContent(existing, incoming ledger.OrderLedgerEntry) error {
	if existing.DecisionID == incoming.DecisionID &&
		existing.Symbol == incoming.Symbol &&
		existing.Side == incoming.Side &&
		math.Abs(existing.Quantity-incoming.Quantity) <= liveLedgerEpsilon {
		return nil
	}
	return fmt.Errorf("%w: order_id=%q 的重复回执与已落账订单不一致（decision/symbol/side/quantity）",
		ledger.ErrLedgerDuplicate, incoming.OrderID)
}

// sameFillContent 判定同一 fill_id 的两次回执是否指同一笔成交。
//
// 数量 / 价格 / 费用 / 订单任一不符即 `ErrFillReceiptMismatch`：这是「撞号」，
// 不是「重放」。时间只要求同一时刻（同一瞬的不同表示不算内容不符）。
func sameFillContent(existing ledger.FillLedgerEntry, incoming FillReceipt) error {
	fee := 0.0
	if incoming.Fee != nil {
		fee = *incoming.Fee
	}
	same := existing.OrderID == incoming.OrderID &&
		math.Abs(existing.Quantity-incoming.Quantity) <= liveLedgerEpsilon &&
		math.Abs(existing.Price-incoming.Price) <= liveLedgerEpsilon &&
		math.Abs(existing.Fee-fee) <= 1e-6 &&
		existing.FilledAt.Equal(incoming.FilledAt)
	if same {
		return nil
	}
	return fmt.Errorf("%w: fill_id=%q 已按 (qty=%.4f price=%.4f fee=%.6f order=%q) 落账，本次回执为 (qty=%.4f price=%.4f fee=%.6f order=%q)",
		ErrFillReceiptMismatch, existing.FillID,
		existing.Quantity, existing.Price, existing.Fee, existing.OrderID,
		incoming.Quantity, incoming.Price, fee, incoming.OrderID)
}

// liveLedgerSide 把交易方向映射成账本方向（与 paper 同一词表，错误信息不冒充 paper）。
func liveLedgerSide(dir cdom.Direction) (ledger.Side, error) {
	switch dir {
	case cdom.DirectionLong:
		return ledger.SideBuy, nil
	case cdom.DirectionShort, cdom.DirectionClose:
		return ledger.SideSell, nil
	default:
		return "", fmt.Errorf("live ledger: 方向 %q 不是可成交方向", dir)
	}
}

// nonEmpty 返回第一个非空串；都为空时用兜底原因。
func nonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return "通道未给出原因"
}
