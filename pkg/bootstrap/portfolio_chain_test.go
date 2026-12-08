package bootstrap

// V3A-01 / R1-2 的判据：`portfolio_chain.mode` 的解析、拒绝与装配。
//
// 这些用例不构造完整引擎（那需要行情 provider）：`backtest.Engine` 的零值
// 就是「未接线」，而 `SetPortfolioChain` 只写两个未导出字段，所以从本包
// 用 `&backtest.Engine{}` 断言模式即可。

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"

	"tellurion/pkg/backtest"
)

func TestPortfolioChainWiring(t *testing.T) {
	cases := []struct {
		raw     string
		want    backtest.PortfolioChainMode
		wantErr bool
	}{
		{"", backtest.PortfolioChainOff, false},
		{"off", backtest.PortfolioChainOff, false},
		{"shadow", backtest.PortfolioChainShadow, false},
		{" SHADOW ", backtest.PortfolioChainShadow, false},
		{"authoritative", "", true},
		{"yes", "", true},
	}
	for _, tc := range cases {
		v := viper.New()
		v.Set(portfolioChainModeKey, tc.raw)
		got, err := portfolioChainWiring(v)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("portfolio_chain.mode=%q 应拒绝，实际返回 %q", tc.raw, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("portfolio_chain.mode=%q 意外失败：%v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("portfolio_chain.mode=%q = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestWirePortfolioChainOffLeavesEngineUntouched(t *testing.T) {
	engine := &backtest.Engine{}
	if err := wirePortfolioChain(engine, backtest.PortfolioChainOff, zerolog.Nop()); err != nil {
		t.Fatalf("off 装配不应报错：%v", err)
	}
	if got := engine.PortfolioChainMode(); got != "" {
		t.Fatalf("off 时不应写引擎状态，实际模式 %q", got)
	}
}

func TestWirePortfolioChainShadowInjectsDeterministicChain(t *testing.T) {
	engine := &backtest.Engine{}
	if err := wirePortfolioChain(engine, backtest.PortfolioChainShadow, zerolog.Nop()); err != nil {
		t.Fatalf("shadow 装配失败：%v", err)
	}
	if got := engine.PortfolioChainMode(); got != backtest.PortfolioChainShadow {
		t.Fatalf("模式 = %q, want shadow", got)
	}
}
