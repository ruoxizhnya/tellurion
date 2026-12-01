package trading

// I-V17.P6（E-V17-1）：paper 成交写权威账本。
//
// 为什么 paper 也要写账：paper 回放的成交流当前只活在返回值里，回放一结束
// 「这笔滑点、这笔费用、这笔是哪个决策下的」就没了来源。TCA（V-37）与冲击
// 校准（V-22.P4）都消费同一本账，paper 不落账就等于把 paper 结果排除在
// 成本分析之外 —— 那不是「省事」，是「选择性失明」。
//
// 三条边界：
//  1. **决策引用是硬前置**：账本接入后，每笔成交必须能解析到 `decision_id`；
//     解析不到就让 Run 失败（fail-closed），不静默丢账、也不伪造一个 id。
//  2. **arrival_price 在报送前捕获**：paper 用当根 bar 收盘价作为决策时点参考价；
//     当日无 bar 就记「未覆盖」（带原因），不填 0（ADR-048 D5）。
//  3. **未接账本 ≠ 错**：`Ledger == nil` 时行为与既有完全一致，只是
//     `Promotable()` 明确回答「不可晋级」—— 让缺账这件事可见，而不是默认通过。
//  4. **确认先于成交**（I-V36.P5）：账本只落「已被确认覆盖」的成交，所以 paper
//     在写成交前先写一条自己产出的落账确认（成交已撮合完成）。这不是把 paper
//     当成柜台，而是让 paper 与真实通道走同一道门禁：谁也不能凭空造成交。
//
// 持仓批次（`ledger.PositionLot`）不在本切片写：它的 `sellable_from` 需要
// 交易日历（节假日），owner 仍是 tracker/settlement；paper 只写订单与成交。

import (
	"fmt"
	"strings"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion/pkg/domain"
	"tellurion/pkg/execution"
	"tellurion/pkg/ledger"
)

// paperVenue 是账本里 paper 成交的场所标记。
const paperVenue = "paper"

// paperAckProducer 是 paper 会话写落账确认时的产生方标记。
//
// 与 broker 侧的确认分开：那边的产生方是柜台/通道适配器，这边是回放撮合器
// 自己。两者都只是「谁说的」的一部分，不互相顶替。
const paperAckProducer = "paper:replay"

// parentLedgerRef 是算法父单入账所需的两件事：决策身份与**决策时点**参考价。
// 子单可能在数日后才到点，不能拿子单报送日的价格冒充 arrival。
type parentLedgerRef struct {
	decisionID string
	arrival    ledger.PriceObservation
}

// ledgerSide 把交易方向映射成账本方向。
//
// `hold` 不是可成交方向：真收到它说明上游把「不动」当成了订单，直接报错
// 比按买处理安全。
func ledgerSide(dir cdom.Direction) (ledger.Side, error) {
	switch dir {
	case cdom.DirectionLong:
		return ledger.SideBuy, nil
	case cdom.DirectionShort, cdom.DirectionClose:
		return ledger.SideSell, nil
	default:
		return "", fmt.Errorf("paper ledger: 方向 %q 不是可成交方向", dir)
	}
}

// arrivalFor 捕获决策时点的参考价（当根 bar 收盘）；缺 bar 记未覆盖。
func (s *PaperSession) arrivalFor(symbol string) ledger.PriceObservation {
	quote, ok := s.currentBars[symbol]
	if !ok || quote.Close <= 0 {
		return ledger.UncoveredPrice("回放日无 bar：决策时点没有参考价")
	}
	obs, err := ledger.CapturePrice(quote.Close)
	if err != nil {
		return ledger.UncoveredPrice("参考价非法: " + err.Error())
	}
	return obs
}

// resolveDecision 把信号解析成已落账的决策身份（未接账本时返回空串）。
//
// 接账本后解析失败是**错误**而不是告警：宁可整段回放失败，也不要产出一份
// 「有成交、无决策」的成交流 —— 那种结果既不能进 TCA，也不能作为晋级证据。
func (s *PaperSession) resolveDecision(d time.Time, sig domain.Signal) (string, error) {
	if s.ledgerBook == nil {
		return "", nil
	}
	if s.decisionFor == nil {
		return "", fmt.Errorf("paper ledger: 账本已接入但未注入 DecisionFor（构造时应已拒绝）")
	}
	id, ok := s.decisionFor(d, sig)
	if !ok || strings.TrimSpace(id) == "" {
		return "", fmt.Errorf("paper ledger: %s %s 未解析到 decision_id —— 成交必须可回溯决策，拒绝入账",
			d.Format("2006-01-02"), sig.Symbol)
	}
	return id, nil
}

// recordPaperFill 把一笔 paper 成交写成「订单 + 成交」两条账本记录。
//
// 订单号由调用方给出（直接路径是确定性派生，算法单是算法自身的子单号）；
// 一条 paper 成交对应一个订单、一次成交（paper 侧没有部分成交）。
func (s *PaperSession) recordPaperFill(
	orderID, decisionID, algorithm, orderType string,
	fill PaperFill,
	arrival ledger.PriceObservation,
) error {
	if s.ledgerBook == nil {
		return nil
	}
	if strings.TrimSpace(orderID) == "" {
		return fmt.Errorf("paper ledger: %s %s 的订单号为空，拒绝入账", fill.Date.Format("2006-01-02"), fill.Symbol)
	}
	side, err := ledgerSide(fill.Side)
	if err != nil {
		return err
	}
	order := ledger.OrderLedgerEntry{
		OrderID:      orderID,
		DecisionID:   decisionID,
		Symbol:       fill.Symbol,
		Side:         side,
		OrderType:    orderType,
		Quantity:     fill.Qty,
		Algorithm:    algorithm,
		ArrivalPrice: arrival,
		SubmittedAt:  fill.Date,
	}
	if err := s.ledgerBook.AppendOrder(order); err != nil {
		return fmt.Errorf("paper ledger: 订单 %s 入账失败: %w", orderID, err)
	}
	// 先确认、后落成交（I-V36.P5）：账本不接受没有确认的成交，这里补的就是
	// 「回放撮合器确认了这笔单成交这么多」。
	ack := ledger.AckEntry{
		AckID:          orderID + "-A1",
		OrderID:        orderID,
		Seq:            1,
		Status:         ledger.AckFilled,
		Producer:       paperAckProducer,
		FilledQuantity: fill.Qty,
		ConfirmedAt:    fill.Date,
	}
	if err := s.ledgerBook.AppendAck(ack); err != nil {
		return fmt.Errorf("paper ledger: 订单 %s 的确认 %s 入账失败: %w", orderID, ack.AckID, err)
	}
	entry := ledger.FillLedgerEntry{
		FillID:       orderID + "-F1",
		OrderID:      orderID,
		DecisionID:   decisionID,
		Symbol:       fill.Symbol,
		Side:         side,
		Quantity:     fill.Qty,
		Price:        fill.Price,
		Fee:          fill.Fee,
		FeeCaliberID: execution.FeeCaliberID,
		FilledAt:     fill.Date,
		Venue:        paperVenue,
	}
	if err := s.ledgerBook.AppendFill(entry); err != nil {
		return fmt.Errorf("paper ledger: 成交 %s 入账失败: %w", entry.FillID, err)
	}
	return nil
}

// nextPaperOrderID 派生直接路径的确定性订单号。
//
// 与 PaperFill 的确定性纪律一致：只用（交易日, 标的, 方向, 当日序号），
// 不引入墙钟或随机数 —— 同一段回放两次必须得到同一组订单号。
func (s *PaperSession) nextPaperOrderID(date time.Time, symbol string, dir cdom.Direction) string {
	s.ledgerSeq++
	return fmt.Sprintf("PAPER-%s-%s-%s-%03d", date.Format("20060102"), symbol, dir, s.ledgerSeq)
}

// Promotable 回答「本次 paper 结果能否晋级（TCA / 转正）」。
//
// 失败语义（设计 §1 V-17）：「账本缺失→paper 结果不可晋级」。这里把
// 「缺账本」「入账失败」都显式化成不可晋级 + 原因，而不是让调用方自己猜。
func (s *PaperSession) Promotable() (bool, string) {
	if s.ledgerBook == nil {
		return false, "paper 会话未接入权威账本（pkg/ledger）：成交不可晋级 TCA / 转正"
	}
	if s.ledgerErr != nil {
		return false, "paper 会话入账失败：" + s.ledgerErr.Error()
	}
	return true, ""
}
