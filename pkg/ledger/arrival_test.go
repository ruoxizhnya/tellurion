package ledger

// I-V17.P1 到达价接入判据（BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH 的 core 腿）：
// wire 的可选值 → 账本三态（未捕获 / 有值 / 显式 0）。
//
// 这一环是「通道回带到达价」与「账本滑点分解」之间唯一的口子：三态在这里
// 压错一次，下游要么把数据缺口洗成「没有成本」，要么拿 0 当分母。用例逐条
// 钉住三态，并证明有值时它**真的**走完「入账 → 滑点分解 → 查询」这条链，
// 而不是只多了一个没人用的转换函数。

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func arrivalPtr(v float64) *float64 { return &v }

func TestDecodeArrivalPrice(t *testing.T) {
	t.Run("未捕获（nil）：uncovered 且带原因，值恒 0", func(t *testing.T) {
		obs, err := DecodeArrivalPrice(nil, "  通道未回带 arrival_price  ")
		require.NoError(t, err)
		assert.Equal(t, PriceUncovered, obs.State)
		assert.False(t, obs.Known())
		assert.Zero(t, obs.Value, "未覆盖的值必须为 0 且不参与计算")
		assert.Equal(t, "通道未回带 arrival_price", obs.Reason, "原因必须落下来（可追数据缺口）")
	})

	t.Run("未捕获但没写原因：拒绝（缺口不可追）", func(t *testing.T) {
		_, err := DecodeArrivalPrice(nil, "   ")
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrEntryInvalid), "缺原因不是到达价非法，而是记录不合法：%v", err)
	})

	t.Run("有值：captured，并按捕获价参与滑点分解", func(t *testing.T) {
		obs, err := DecodeArrivalPrice(arrivalPtr(10.25), "不该用到这个原因")
		require.NoError(t, err)
		assert.Equal(t, PriceCaptured, obs.State)
		assert.True(t, obs.Known())
		assert.Equal(t, 10.25, obs.Value)
		assert.Empty(t, obs.Reason, "captured 不得携带未覆盖原因")

		dec, err := DecomposeSlippage(SlippageRequest{
			Side:             SideBuy,
			Quantity:         1000,
			Arrival:          obs,
			FillPrice:        10.30,
			Benchmark:        mustPrice(t, 10.25),
			ModeledImpactBps: mustPrice(t, 10),
			Fee:              31.15,
		})
		require.NoError(t, err)
		assert.InDelta(t, 10.25, dec.ArrivalPrice, 1e-12, "分解基准价必须是被解码的捕获值")
		assert.InDelta(t, 48.7804878049, dec.TotalBps, 1e-6)
		assert.True(t, dec.TimingKnown && dec.ImpactKnown && dec.ResidualKnown)
	})

	t.Run("有值：入账后查询能算出滑点（不是只解码不入账）", func(t *testing.T) {
		arrival, err := DecodeArrivalPrice(arrivalPtr(10.00), "")
		require.NoError(t, err)

		at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
		book := NewBook()
		require.NoError(t, book.AppendOrder(OrderLedgerEntry{
			OrderID: "ORD-ARR", DecisionID: "dec-arr", Symbol: "600000.SH", Side: SideBuy,
			OrderType: "market", Quantity: 1000, ArrivalPrice: arrival, SubmittedAt: at,
		}))
		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-ARR-A1", OrderID: "ORD-ARR", Seq: 1, Status: AckFilled,
			Producer: "counter:mock", FilledQuantity: 1000, ConfirmedAt: at.Add(time.Minute),
		}))
		require.NoError(t, book.AppendFill(FillLedgerEntry{
			FillID: "ORD-ARR-F1", OrderID: "ORD-ARR", DecisionID: "dec-arr", Symbol: "600000.SH",
			Side: SideBuy, Quantity: 1000, Price: 10.05, Fee: 31.15,
			FeeCaliberID: "ashare-commission-v1", FilledAt: at.Add(time.Minute),
		}))

		report, err := book.Query(context.Background(), QueryOptions{})
		require.NoError(t, err)
		assert.True(t, report.Total.Slippage.Known)
		assert.Equal(t, 1, report.Total.Slippage.Count)
		assert.Zero(t, report.Total.Slippage.Undetermined)
		assert.InDelta(t, 50, report.Total.Slippage.AvgBps, 1e-9)
	})

	t.Run("未捕获：入账后滑点不可判定，分解报 ErrArrivalUncovered", func(t *testing.T) {
		arrival, err := DecodeArrivalPrice(nil, "通道未回带 arrival_price")
		require.NoError(t, err)
		require.NoError(t, arrival.Validate())

		at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
		book := NewBook()
		require.NoError(t, book.AppendOrder(OrderLedgerEntry{
			OrderID: "ORD-UNC", DecisionID: "dec-unc", Symbol: "600000.SH", Side: SideBuy,
			OrderType: "market", Quantity: 1000, ArrivalPrice: arrival, SubmittedAt: at,
		}))
		require.NoError(t, book.AppendAck(AckEntry{
			AckID: "ORD-UNC-A1", OrderID: "ORD-UNC", Seq: 1, Status: AckFilled,
			Producer: "counter:mock", FilledQuantity: 1000, ConfirmedAt: at.Add(time.Minute),
		}))
		require.NoError(t, book.AppendFill(FillLedgerEntry{
			FillID: "ORD-UNC-F1", OrderID: "ORD-UNC", DecisionID: "dec-unc", Symbol: "600000.SH",
			Side: SideBuy, Quantity: 1000, Price: 10.05, Fee: 31.15,
			FeeCaliberID: "ashare-commission-v1", FilledAt: at.Add(time.Minute),
		}))

		report, err := book.Query(context.Background(), QueryOptions{})
		require.NoError(t, err)
		assert.False(t, report.Total.Slippage.Known, "未覆盖不得宣称滑点可算")
		assert.Equal(t, 1, report.Total.Slippage.Undetermined)

		_, err = DecomposeSlippage(SlippageRequest{
			Side: SideBuy, Quantity: 1000, Arrival: arrival, FillPrice: 10.05,
			Benchmark: mustPrice(t, 10.02), Fee: 31.15,
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrArrivalUncovered), "到达价未覆盖必须照旧报 ErrArrivalUncovered：%v", err)
	})

	t.Run("显式 0：不是合法到达价，也不是未覆盖", func(t *testing.T) {
		_, err := DecodeArrivalPrice(arrivalPtr(0), "不该被当成未覆盖")
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrArrivalPriceInvalid), "显式 0 必须报 ErrArrivalPriceInvalid：%v", err)
		assert.False(t, errors.Is(err, ErrArrivalUncovered), "显式 0 不得洗白成未覆盖")
	})

	t.Run("负数 / NaN / ±Inf：同样非法", func(t *testing.T) {
		cases := []struct {
			name string
			raw  *float64
		}{
			{"负数", arrivalPtr(-0.01)},
			{"NaN", arrivalPtr(math.NaN())},
			{"+Inf", arrivalPtr(math.Inf(1))},
			{"-Inf", arrivalPtr(math.Inf(-1))},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := DecodeArrivalPrice(tc.raw, "原因")
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrArrivalPriceInvalid), "%s 必须报 ErrArrivalPriceInvalid：%v", tc.name, err)
			})
		}
	})
}

// EncodeArrivalPrice 是 DecodeArrivalPrice 的反向（I-V17.P7 的写侧）：
// captured → 指针（逐字透传），uncovered → nil（wire 缺键），非法观测在
// 发请求前就被拒绝 —— 发出去再被通道拒单只会留下一张无到达价的真订单。
func TestEncodeArrivalPrice(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 31, 0, 0, time.UTC)

	t.Run("captured：逐字编码成指针", func(t *testing.T) {
		obs, err := CapturePriceAt(10.25, "realtime_l1", at)
		require.NoError(t, err)

		raw, err := EncodeArrivalPrice(obs)
		require.NoError(t, err)
		require.NotNil(t, raw)
		assert.Equal(t, 10.25, *raw)
	})

	t.Run("uncovered：缺键（nil），不填 0", func(t *testing.T) {
		raw, err := EncodeArrivalPrice(UncoveredPrice("决策时点无行情"))
		require.NoError(t, err)
		assert.Nil(t, raw, "未覆盖必须用缺键表达，不得编码成 0")
	})

	t.Run("非法观测：ErrArrivalPriceInvalid", func(t *testing.T) {
		cases := []struct {
			name string
			obs  PriceObservation
		}{
			{"零值状态", PriceObservation{}},
			{"captured 值为 0", PriceObservation{State: PriceCaptured, Value: 0}},
			{"captured 负值", PriceObservation{State: PriceCaptured, Value: -1}},
			{"captured 带未覆盖原因", PriceObservation{State: PriceCaptured, Value: 10, Reason: "矛盾"}},
			{"uncovered 带值", PriceObservation{State: PriceUncovered, Value: 10, Reason: "矛盾"}},
			{"uncovered 缺原因", PriceObservation{State: PriceUncovered}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				raw, err := EncodeArrivalPrice(tc.obs)
				require.Error(t, err)
				assert.Nil(t, raw)
				assert.True(t, errors.Is(err, ErrArrivalPriceInvalid), "必须报 ErrArrivalPriceInvalid：%v", err)
			})
		}
	})
}

// CapturePriceAt 强制「来源 + 时戳」：缺任一项不得标 captured。
func TestCapturePriceAtRequiresProvenance(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 31, 0, 0, time.UTC)

	obs, err := CapturePriceAt(10.25, " realtime_l1 ", at)
	require.NoError(t, err)
	assert.Equal(t, "realtime_l1", obs.Source, "来源要去掉首尾空白后落库")
	assert.Equal(t, at, obs.ObservedAt)

	for _, tc := range []struct {
		name   string
		source string
		at     time.Time
	}{
		{"缺来源", "  ", at},
		{"缺时戳", "realtime_l1", time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CapturePriceAt(10.25, tc.source, tc.at)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrEntryInvalid))
		})
	}
}
