package backtest

// V3A-01 / R1-1 的判据：组合链开关的三态与「shadow 只算不改」。
//
// 这些用例不跑引擎日循环，只钉住端口层：模式解析、装配校验、以及
// `evaluatePortfolioShadow` 在三种模式下的返回值语义。日循环接线与
// 「shadow 不改变成交」的对拍归 R1-2。

import (
	"context"
	"errors"
	"testing"

	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"

	"tellurion/pkg/portfolio/policy"
	"tellurion/pkg/portfolio/rebalance"
	"tellurion/pkg/risk"
)

type stubPortfolioChain struct {
	targetCalls int
	lastInput   policy.Input
	target      policy.Target
	targetErr   error
}

func (s *stubPortfolioChain) BuildTarget(_ context.Context, in policy.Input) (policy.Target, error) {
	s.targetCalls++
	s.lastInput = in
	return s.target, s.targetErr
}

func (s *stubPortfolioChain) BuildRebalance(context.Context, rebalance.Input) (cport.RebalanceDecision, []risk.OrderIntent, error) {
	return cport.RebalanceDecision{}, nil, nil
}

func TestParsePortfolioChainMode(t *testing.T) {
	cases := []struct {
		raw     string
		want    PortfolioChainMode
		wantErr bool
	}{
		{"", PortfolioChainOff, false},
		{"off", PortfolioChainOff, false},
		{" SHADOW ", PortfolioChainShadow, false},
		{"authoritative", PortfolioChainAuthoritative, false},
		{"on", "", true},
		{"enable", "", true},
	}
	for _, tc := range cases {
		got, err := ParsePortfolioChainMode(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParsePortfolioChainMode(%q) 应拒绝，实际返回 %q", tc.raw, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParsePortfolioChainMode(%q) 意外失败：%v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("ParsePortfolioChainMode(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestSetPortfolioChainRequiresImplementation(t *testing.T) {
	e := &Engine{}
	if err := e.SetPortfolioChain(PortfolioChainShadow, nil); err == nil {
		t.Fatal("shadow 模式缺实现应装配失败，不允许安静地不跑")
	}
	if err := e.SetPortfolioChain(PortfolioChainAuthoritative, nil); err == nil {
		t.Fatal("authoritative 模式缺实现应装配失败")
	}
	if err := e.SetPortfolioChain(PortfolioChainOff, nil); err != nil {
		t.Fatalf("off 模式允许 nil 实现，实际失败：%v", err)
	}
	if err := e.SetPortfolioChain("bogus", NewDeterministicPortfolioChain()); err == nil {
		t.Fatal("非法模式应装配失败")
	}
}

func TestPortfolioChainOffIsNoOp(t *testing.T) {
	e := &Engine{}
	target, evaluated, err := e.evaluatePortfolioShadow(context.Background(), policy.Input{})
	if err != nil {
		t.Fatalf("off 模式不应报错：%v", err)
	}
	if evaluated {
		t.Fatal("off 模式不应报告已计算")
	}
	if len(target.Holdings) != 0 {
		t.Fatal("off 模式不应产出持仓")
	}
}

func TestPortfolioChainShadowComputesWithoutFills(t *testing.T) {
	stub := &stubPortfolioChain{target: policy.Target{CashRatio: 1}}
	e := &Engine{}
	if err := e.SetPortfolioChain(PortfolioChainShadow, stub); err != nil {
		t.Fatalf("装配 shadow 失败：%v", err)
	}
	_, evaluated, err := e.evaluatePortfolioShadow(context.Background(), policy.Input{})
	if err != nil {
		t.Fatalf("shadow 计算失败：%v", err)
	}
	if !evaluated {
		t.Fatal("shadow 模式应报告已计算")
	}
	if stub.targetCalls != 1 {
		t.Fatalf("BuildTarget 调用次数 = %d, want 1", stub.targetCalls)
	}
}

func TestPortfolioChainShadowPropagatesError(t *testing.T) {
	sentinel := errors.New("policy infeasible")
	stub := &stubPortfolioChain{targetErr: sentinel}
	e := &Engine{}
	if err := e.SetPortfolioChain(PortfolioChainShadow, stub); err != nil {
		t.Fatalf("装配 shadow 失败：%v", err)
	}
	_, _, err := e.evaluatePortfolioShadow(context.Background(), policy.Input{})
	if !errors.Is(err, sentinel) {
		t.Fatalf("shadow 应原样返回组合构建错误，实际 %v", err)
	}
}

func TestPortfolioChainAuthoritativeIsFailClosed(t *testing.T) {
	e := &Engine{}
	if err := e.SetPortfolioChain(PortfolioChainAuthoritative, &stubPortfolioChain{}); err != nil {
		t.Fatalf("装配 authoritative 失败：%v", err)
	}
	_, _, err := e.evaluatePortfolioShadow(context.Background(), policy.Input{})
	if !errors.Is(err, ErrPortfolioChainNotEnabled) {
		t.Fatalf("authoritative 在 R1-3 之前应返回 ErrPortfolioChainNotEnabled，实际 %v", err)
	}
}

func TestPortfolioChainShadowWithoutImplementationFailsLoud(t *testing.T) {
	e := &Engine{portfolioChainMode: PortfolioChainShadow}
	if _, _, err := e.evaluatePortfolioShadow(context.Background(), policy.Input{}); err == nil {
		t.Fatal("shadow 但实现为 nil 应报错，不得静默跳过")
	}
}
