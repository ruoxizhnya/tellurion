package ledger

// I-V17.P1 的到达价接入面（BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH 的 core 腿）：
// 通道回带的 wire 形状是「可选值」（`*float64`，nil = 没捕获），账本的形状是
// 显式状态（`captured` / `uncovered`）。两者之间必须有且只有一次转换，否则
// 三态会在这一环被压回两态：
//
//	wire 缺键 / null            → uncovered（带原因，值恒 0 且不参与计算）
//	wire 有值（有限正数）        → captured（参与滑点分解）
//	wire 显式 0 / 负数 / NaN/±Inf → 非法，报 ErrArrivalPriceInvalid
//
// 第三条是这一层存在的理由：`arrival_price: 0` 不是「到达价为零」，是调用方的
// 脏数据。当成 uncovered 会把数据缺口洗白；当成 0 参与计算则让滑点被系统性
// 低估（`total = (fill - arrival) / arrival` 在分母为 0 时根本算不出来）。
// 所以它只能是错误 —— 与 broker 侧「显式 0 报 invalid_order」同一口径。

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// ErrArrivalPriceInvalid 表示 wire 上带了到达价键，但值不是合法到达价
// （显式 0 / 负数 / NaN / ±Inf）。
//
// 与 ErrArrivalUncovered 是两件事：前者是「给了但错了」，后者是「没给」。
// 混用会让「通道回带了脏值」看起来像「通道没有该观测」。
var ErrArrivalPriceInvalid = errors.New("ledger: 到达价非法（显式 0 / 负数 / 非有限数都不是合法到达价）")

// DecodeArrivalPrice 把 wire 上的可选到达价解码成账本的显式价格观测。
//
// raw 为 nil（JSON 缺键或 `null`）时返回 uncovered，原因取 uncoveredReason；
// 未覆盖原因必填 —— 账本不接受「没有原因的缺口」，因为事后无法区分
// 「通道没回带」与「调用方忘了传」。
func DecodeArrivalPrice(raw *float64, uncoveredReason string) (PriceObservation, error) {
	if raw == nil {
		reason := strings.TrimSpace(uncoveredReason)
		if reason == "" {
			return PriceObservation{}, fmt.Errorf("%w: 到达价未捕获时必须写原因（否则无法追到数据缺口）", ErrEntryInvalid)
		}
		return UncoveredPrice(reason), nil
	}
	value := *raw
	if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return PriceObservation{}, fmt.Errorf(
			"%w: %v —— 未捕获请用缺键/null，不要拿 0 冒充（0 会系统性低估成本）", ErrArrivalPriceInvalid, value)
	}
	return CapturePrice(value)
}

// EncodeArrivalPrice 把账本的显式价格观测编码成 wire 上的可选到达价。
//
// 这是 `DecodeArrivalPrice` 的反向：captured → 指针（逐字透传捕获值）；
// uncovered → nil（wire 缺键，表示这笔订单没有到达价观测）。非法观测
// （未知状态 / captured 非正数等）一律返回 `ErrArrivalPriceInvalid`，
// 调用方必须**在发请求前**拒绝 —— 发出去再被通道拒单只会制造一张
// 无到达价的真订单。
func EncodeArrivalPrice(obs PriceObservation) (*float64, error) {
	if err := obs.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrArrivalPriceInvalid, err)
	}
	if obs.State == PriceUncovered {
		return nil, nil
	}
	value := obs.Value
	return &value, nil
}
