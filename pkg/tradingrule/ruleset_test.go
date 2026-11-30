package tradingrule

// pkg/tradingrule 自身的单测：唯一规则实现的直接证据。
//
// E-V22-1 的入口在 `pkg/backtest -run TestRuleSet`（设计 §3 钉定），但叶子包
// 必须有自己的覆盖，否则「唯一实现」在包内是黑盒——破坏验证改坏这里时，
// 应该同时让本包测试与 pkg/backtest 的对拍表一起变红。

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestRoundToTick(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want float64 }{
		{11.055, 11.06}, // half away from zero
		{9.045, 9.05},
		{0.005, 0.01},
		{9.999, 10.00},
		{10.0, 10.0},
	}
	for _, c := range cases {
		assert.InDelta(t, c.want, RoundToTick(c.in), 1e-9, "RoundToTick(%v)", c.in)
	}
}

func TestLimitPrices(t *testing.T) {
	t.Parallel()
	up, down := LimitPrices(10.05, 0.10)
	assert.InDelta(t, 11.06, up, 1e-9)
	assert.InDelta(t, 9.05, down, 1e-9)
}

func TestResolvePriceLimit_Boards(t *testing.T) {
	t.Parallel()
	cfg := DefaultPriceLimitConfig()
	after := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		desc, symbol, name string
		want               float64
	}{
		{"main", "600000.SH", "浦发银行", 0.10},
		{"chinext", "300750.SZ", "宁德时代", 0.20},
		{"star", "688981.SH", "中芯国际", 0.20},
		{"bse", "830799.BJ", "艾融软件", 0.30},
		{"main ST", "600000.SH", "*ST某某", 0.10},
		{"chinext ST keeps board", "300750.SZ", "ST某某", 0.20},
		{"unknown -> normal", "not-a-code", "某某", 0.10},
	}
	for _, c := range cases {
		got := ResolvePriceLimit(PriceLimitInput{
			Symbol: c.symbol, Name: c.name, TradeDays: 500, AsOf: after,
		}, cfg)
		assert.InDelta(t, c.want, got, 1e-9, "%s", c.desc)
	}
}

func TestResolvePriceLimit_STDateSegmented(t *testing.T) {
	t.Parallel()
	cfg := DefaultPriceLimitConfig()
	mk := func(asOf time.Time) float64 {
		return ResolvePriceLimit(PriceLimitInput{
			Symbol: "600000.SH", Name: "*ST某某", TradeDays: 500, AsOf: asOf,
		}, cfg)
	}
	assert.InDelta(t, 0.05, mk(STLimitChangeDate.AddDate(0, -1, 0)), 1e-9, "变更前 5%")
	assert.InDelta(t, 0.10, mk(STLimitChangeDate), 1e-9, "生效日当日起 10%")
	assert.InDelta(t, 0.10, mk(time.Time{}), 1e-9, "零值按当前规则")
}

func TestDefaultPriceLimitConfig(t *testing.T) {
	t.Parallel()
	cfg := DefaultPriceLimitConfig()
	assert.InDelta(t, 0.10, cfg.Normal, 1e-9)
	assert.InDelta(t, 0.10, cfg.ST, 1e-9)
	assert.InDelta(t, 0.05, cfg.STBefore, 1e-9)
	assert.InDelta(t, 0.20, cfg.New, 1e-9)
	// 新股窗口不在契约的 PriceLimitConfig 上（契约那边属 TradingConfig），
	// 但仍要有立法默认值，且必须与契约常量同源。
	assert.Equal(t, 60, DefaultNewStockDays, "新股窗口默认值必须来自 contracts.DefaultNewStockDays")
}

// TestResolvePriceLimit_NewStockWindow 钉住新股档位：窗口在输入侧，<=0 关闭。
func TestResolvePriceLimit_NewStockWindow(t *testing.T) {
	t.Parallel()
	cfg := DefaultPriceLimitConfig()

	// 上市 5 个交易日 ⇒ 新股档位（优先于 ST/板别）。
	assert.InDelta(t, cfg.New, ResolvePriceLimit(PriceLimitInput{
		Symbol: "600000.SH", Name: "*ST某某", TradeDays: 5,
		NewStockDays: DefaultNewStockDays,
	}, cfg), 1e-9, "新股优先于 ST")

	// 刚好满窗口 ⇒ 不再算新股，回到板别档位。
	assert.InDelta(t, 0.10, ResolvePriceLimit(PriceLimitInput{
		Symbol: "600000.SH", Name: "浦发银行", TradeDays: DefaultNewStockDays,
		NewStockDays: DefaultNewStockDays,
	}, cfg), 1e-9, "满窗口即成熟股")

	// 窗口 <=0 ⇒ 关闭新股档位（历史语义）。
	assert.InDelta(t, 0.10, ResolvePriceLimit(PriceLimitInput{
		Symbol: "600000.SH", Name: "浦发银行", TradeDays: 1,
		NewStockDays: 0,
	}, cfg), 1e-9, "窗口为 0 时不得套用新股档位")
}

func TestNormalizeAndValidateQuantity(t *testing.T) {
	t.Parallel()
	assert.InDelta(t, 100, NormalizeQuantity(150, "600000.SH"), 1e-9)
	assert.InDelta(t, 200, NormalizeQuantity(150, "688981.SH"), 1e-9)
	assert.InDelta(t, 0, NormalizeQuantity(0.4, "600000.SH"), 1e-9)
	assert.NoError(t, ValidateQuantity(200, "688981.SH", false))
}

func TestIsRiskWarningName(t *testing.T) {
	t.Parallel()
	assert.True(t, IsRiskWarningName("*ST某某"))
	assert.False(t, IsRiskWarningName("平安银行"))
}
