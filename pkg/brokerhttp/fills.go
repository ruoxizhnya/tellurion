package brokerhttp

// CORE-V2-V17-ARRIVAL-LEDGER-WRITE 的消费端：读通道成交回执。
//
// 实盘订单 → 权威账本的写点需要「通道回带的成交事实」，而 `SubmitOrder`
// 的受理回执只说明「发出去没有」：它不带 `fill_id`、不带费用拆项，无法作为
// 账本成交记录的身份与成本依据。broker 的 G1 面已经提供
// `GET /api/broker/accounts/{accountID}/fills?since=RFC3339`
// （`FillID` 稳定、跨调用不重复，`since` 含边界），本文件把它的报文映射成
// 运行域回执。
//
// 两条边界：
//   - **不改 broker**：契约与对端一字不动，这里只是 core 客户端补读面；
//   - **费用按通道口径原样回带**：`Commission + StampTax + TransferFee`
//     之和，不在这里「估算」。三项都没回带时是 0 —— 那是通道说「没有费用」，
//     不是本端把缺失填成 0（缺键的情形由 `trading.FillReceipt.Fee == nil`
//     在写入器里拒绝）。

import (
	"context"
	"fmt"
	"net/url"
	"time"

	broker "github.com/ruoxizhnya/tellurion-contracts/broker"

	"tellurion/pkg/trading"
)

// fillsPath 是成交回执读取路径（G1 只读面，无需 service token）。
const fillsPath = "/api/broker/accounts/%s/fills"

// FillReceipts 拉取 `since` 之后的成交回执；`since` 为零值表示全量。
//
// `since` 含边界：同一笔成交会被反复读到，去重靠 `fill_id` 而不是靠时间窗，
// 所以这里**不**做本地过滤 —— 过滤只会把「通道说它有、本端没记」变成看不见。
func (t *Trader) FillReceipts(ctx context.Context, since time.Time) ([]trading.FillReceipt, error) {
	path := fmt.Sprintf(fillsPath, url.PathEscape(t.port.accountID))
	if !since.IsZero() {
		path += "?since=" + url.QueryEscape(since.UTC().Format(time.RFC3339Nano))
	}
	var fills []broker.Fill
	if err := t.getJSON(ctx, path, &fills); err != nil {
		return nil, err
	}
	out := make([]trading.FillReceipt, 0, len(fills))
	for _, fill := range fills {
		fee := fill.Commission + fill.StampTax + fill.TransferFee
		reported := fee
		out = append(out, trading.FillReceipt{
			FillID:   fill.FillID,
			OrderID:  fill.ClientOrderID,
			Quantity: float64(fill.Quantity),
			Price:    fill.Price,
			Fee:      &reported,
			FilledAt: fill.FilledAt,
		})
	}
	return out, nil
}

// 编译期断言：Trader 满足账本写入器要求的回执读取面。
var _ trading.FillReceiptSource = (*Trader)(nil)
