package sandbox

// I-V30.P5 的宿主接入面：`Series` 与「未注入审计落地」的兜底 sink。
//
// `Series` 存在的原因很实际：宿主需要知道「这个标的在 as-of 以内有几根 bar」
// 才能回答 get_series_len，但宿主**不允许**拿到 as-of 之后的数据。所以它返回
// 的是截断后的历史前缀副本 —— 宿主拿到的长度天然受 as-of 约束，而不是靠宿主
// 自己算出 `T+1` 再保证不越界。
//
// `UnavailableAuditSink` 是「调用方忘了注入审计落地」时的默认值：Append 恒失败。
// 这不是静默降级 —— 越权拒绝仍然发生，但 `Frame.Close` 会带着审计失败把它报出来；
// 正常取数（不越权）根本不写审计，因此不会因未接线而误伤。

import (
	"context"
	"fmt"
)

// Series 返回该标的在 as-of 以内的全部观测（副本，按时间升序）。
func (v *PITView) Series(symbol string) ([]Bar, error) {
	series, ok := v.frame.bars[symbol]
	if !ok || len(series) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnknownSymbol, symbol)
	}
	out := make([]Bar, len(series))
	copy(out, series)
	return out, nil
}

// UnavailableAuditSink 是未注入审计落地时的默认实现：写入恒失败。
type UnavailableAuditSink struct{}

// Append 恒返回审计失败：拒绝仍然发生，但帧不能以干净收场。
func (UnavailableAuditSink) Append(context.Context, AuditRecord) error {
	return fmt.Errorf("%w: 未注入审计落地（越权拒绝无法留痕）", ErrAuditFailed)
}
