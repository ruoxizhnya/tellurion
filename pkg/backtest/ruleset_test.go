package backtest

// E-V22-1（I-V22.P1）：交易规则集「制度对拍表」通过。
//
// 本用例是 V-22.P1 的验收入口（`go test ./pkg/backtest -run TestRuleSet -v`）。
// 判据口径：制度对拍表逐条通过——任一规则不一致即红。表覆盖 tick 取整、
// 板别档位、ST 分档、整手归一四族；规则实现只有一份，在 pkg/tradingrule，
// 本包与事件内核都经它取值，故这里对拍的是「唯一实现」本身。
//
// 为什么放在 pkg/backtest 而不是 pkg/tradingrule：设计 §3 把 E-V22-1 的
// 入口测试钉在 `./pkg/backtest -run TestRuleSet`；若只写在叶子包，该 -run
// 将零匹配而 exit 0，形成假绿。故入口在此，叶子包另有自己的单测。

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion/pkg/tradingrule"
)

func TestRuleSet(t *testing.T) {
	t.Parallel()

	cfg := defaultLimitCfg()
	mature := matureTradeDays
	after := afterSTChange
	before := beforeSTChange

	// ── tick 取整（0.01 元，half away from zero） ────────────────────
	tick := []struct {
		in   float64
		want float64
	}{
		{11.055, 11.06},
		{9.045, 9.05},
		{0.005, 0.01},
		{9.999, 10.00},
		{10.000, 10.00},
	}
	for _, tc := range tick {
		assert.InDelta(t, tc.want, roundToCent(tc.in), 1e-9, "tick 取整 %.4f", tc.in)
	}

	// ── 涨跌停价（按分取整） ─────────────────────────────────────────
	{
		up, down := LimitPrices(10.05, 0.10)
		assert.InDelta(t, 11.06, up, 1e-9, "10.05@10%% 涨停价")
		assert.InDelta(t, 9.05, down, 1e-9, "10.05@10%% 跌停价")
	}

	// ── 板别档位 + ST 分档（唯一实现表格） ──────────────────────────
	limits := []struct {
		desc   string
		symbol string
		name   string
		asOf   string // "after"/"before"
		want   float64
	}{
		{"主板普通", "600000.SH", "浦发银行", "after", 0.10},
		{"创业板普通", "300750.SZ", "宁德时代", "after", 0.20},
		{"科创板普通", "688981.SH", "中芯国际", "after", 0.20},
		{"北交所普通", "830799.BJ", "艾融软件", "after", 0.30},
		{"主板ST变更后", "600000.SH", "*ST某某", "after", 0.10},
		{"主板ST变更前", "600000.SH", "*ST某某", "before", 0.05},
		{"创业板ST保持板别", "300750.SZ", "ST某某", "after", 0.20},
		{"北交所ST保持板别", "830799.BJ", "ST某某", "after", 0.30},
		{"不可分类回退Normal", "not-a-code", "某某", "after", 0.10},
	}
	for _, tc := range limits {
		asOf := after
		if tc.asOf == "before" {
			asOf = before
		}
		got := resolvePriceLimit(PriceLimitInput{
			Symbol:    tc.symbol,
			Name:      tc.name,
			TradeDays: mature,
			AsOf:      asOf,
		}, cfg)
		assert.InDelta(t, tc.want, got, 1e-9, "%s（%s）", tc.desc, tc.symbol)
	}

	// ── 整手归一整手（委托给 pkg/risk 的唯一实现） ──────────────────
	lots := []struct {
		shares float64
		symbol string
		want   float64
	}{
		{150, "600000.SH", 100}, // 主板向下取整到整手
		{99, "600000.SH", 100},  // 不足一手抬到一手
		{150, "688981.SH", 200}, // 科创板整股、最低 200
		{250, "688981.SH", 250}, // 科创板整股，不低于 200 即整股
		{50, "830799.BJ", 100},  // 北交所最低 100
		{0.4, "600000.SH", 0},   // 不足一股 = 错误，不抬到一手
		{0, "600000.SH", 0},     // 非正 = 0
		{-5, "600000.SH", 0},    // 非正 = 0
	}
	for _, tc := range lots {
		assert.InDelta(t, tc.want, tradingrule.NormalizeQuantity(tc.shares, tc.symbol), 1e-9,
			"整手归一 %.1f @ %s", tc.shares, tc.symbol)
	}

	// 校验侧与归一侧共用同一张板别表：归一产物必须能通过校验。
	require.NoError(t, tradingrule.ValidateQuantity(100, "600000.SH", false), "主板 100 股买入应合法")
}
