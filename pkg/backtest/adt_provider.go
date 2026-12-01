package backtest

// I-V34.P5 的取数口适配层：把「日线 → ADT 读数」接成 `pkg/risk.ADTSource`。
//
// 为什么适配层住在这里而不是 `pkg/risk`：ADT 的算法（20 日中位 / 停牌剔除 /
// as-of 过滤）唯一真相是 `adt.go`；日线读取也在本包。`pkg/risk` 只声明端口
// （`ADTSource`）与判定（`ResolveADT`），不直查 ohlcv、不另算一遍——否则
// 流动性门与回测就会各持一套容量口径，正是 V-34 要治的病。
//
// ─── 取哪段窗口 ──────────────────────────────────────────────────
//
//   - **口径窗口** = 截至 asOf 的最近 `ADTWindow`(20) 个有 bar 的交易日（`adt.go` 实现）；
//   - **取数窗口** = `asOf` 往前 `ADTLookbackCalendarDays`(60) 个自然日。比口径窗口宽
//     三倍是为了让节假日、停牌、缺行都不至于把「交易日数」挤到 20 以下；宽出来的
//     部分由 `ComputeADT` 自己裁掉——取数窗口放宽不改变口径，只是别让取数成为瓶颈。
//
// ─── 缺数据怎么办 ────────────────────────────────────────────────
//
// 本文件不返回「零值读数 + nil error」：读取器失败、序列不足、停牌过多都由
// `ComputeADT` 的错误原样上抛。`ResolveADT` 收到错误后给出 `Known == false`，
// 消费方只能按「不可判」处理——0 不得被读成「没有流动性约束」。

import (
	"fmt"
	"time"

	"tellurion/pkg/domain"
	"tellurion/pkg/risk"
)

const (
	// ADTCaliberVersion 是 ADT 口径的版本标识。改窗口 / 改停牌剔除规则 / 改中位定义
	// 必须换版本：容量结论要能归因到「哪一版口径算出来的」。
	ADTCaliberVersion = "adt-20d-median-v1"
	// ADTMaxStaleDays 是最后一根 bar 距 asOf 的最大自然日数（超过 = 数据未更新）。
	// 取 10 天：跨一个长假（国庆/春节）仍可用，再旧就与「停牌中」无法区分。
	ADTMaxStaleDays = 10
	// ADTLookbackCalendarDays 是取数窗口（自然日），见文件头。
	ADTLookbackCalendarDays = 3 * ADTWindow
)

// DailyBarReader 是取数口依赖的日线读取面（由 marketdata / 数据集实现）。
//
// 只按标的与时间区间取，不带「最新」语义：as-of 由调用方给定，读取器不得自己
// 决定截止哪天（那就是第二套前视口径）。
type DailyBarReader interface {
	DailyBars(symbol string, from, to time.Time) ([]domain.OHLCV, error)
}

// ADTCaliber 返回本仓 ADT 的口径身份（供流动性门校验读数是否为同一套口径）。
func ADTCaliber() risk.ADTCaliber {
	return risk.ADTCaliber{
		Version:         ADTCaliberVersion,
		Basis:           risk.ADTBasisVolumeShares,
		Window:          ADTWindow,
		MinObservations: ADTMinObservations,
		MaxStaleDays:    ADTMaxStaleDays,
	}
}

// ADTProvider 把日线读取器接成 `risk.ADTSource`。
type ADTProvider struct {
	Bars DailyBarReader
}

// 编译期钉住端口实现：签名漂移会在这里红，而不是等到接线那一单。
var _ risk.ADTSource = ADTProvider{}

// ADT 取一次读数；失败时返回零值读数 + 错误（绝不返回「0 且成功」）。
func (p ADTProvider) ADT(symbol string, asOf time.Time) (risk.ADTReading, error) {
	if p.Bars == nil {
		return risk.ADTReading{}, fmt.Errorf("backtest: ADT 取数口未接日线读取器（symbol=%s）", symbol)
	}
	from := asOf.AddDate(0, 0, -ADTLookbackCalendarDays)
	series, err := p.Bars.DailyBars(symbol, from, asOf)
	if err != nil {
		return risk.ADTReading{}, fmt.Errorf("backtest: 取 %s 截至 %s 的日线失败: %w",
			symbol, asOf.Format("2006-01-02"), err)
	}
	adt, err := ComputeADT(series, asOf)
	if err != nil {
		return risk.ADTReading{}, err
	}
	return risk.ADTReading{
		Symbol:         adt.Symbol,
		AsOf:           adt.AsOf,
		LastDate:       adt.LastDate,
		Window:         adt.Window,
		Observations:   adt.Observations,
		Volume:         adt.Volume,
		Basis:          risk.ADTBasisVolumeShares,
		CaliberVersion: ADTCaliberVersion,
	}, nil
}
