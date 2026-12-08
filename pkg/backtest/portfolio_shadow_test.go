package backtest

// V3A-01 / R1-3 前置的判据：日循环 shadow 调用「只算、不留痕到成交」。
//
// 这些用例钉住三件事：① 参考 policy 合法且身份稳定；② 候选/当前组合的
// 构造口径（close 信号被排除、权重与现金占比来自快照）；③ runPortfolioShadow
// 在 off 下零调用、在 shadow 下只调 BuildTarget 且不改 tracker 状态。

import (
	"context"
	"errors"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"github.com/rs/zerolog"

	"tellurion/pkg/domain"
	"tellurion/pkg/portfolio/policy"
)

func TestShadowReferencePolicyIsValidAndStable(t *testing.T) {
	p := shadowReferencePolicy()
	if err := p.Validate(); err != nil {
		t.Fatalf("参考 policy 必须合法，实际 Validate 失败：%v", err)
	}
	h1, err := policy.HashPolicy(p)
	if err != nil {
		t.Fatalf("参考 policy 哈希失败：%v", err)
	}
	h2, err := policy.HashPolicy(shadowReferencePolicy())
	if err != nil {
		t.Fatalf("参考 policy 二次哈希失败：%v", err)
	}
	if len(h1) != 64 {
		t.Fatalf("policy_hash 必须是 64 位 hex，得到 %q", h1)
	}
	if h1 != h2 {
		t.Fatalf("参考 policy 身份必须跨调用稳定：%q != %q", h1, h2)
	}
}

func TestBuildShadowInputExcludesCloseAndProjectsCurrent(t *testing.T) {
	signals := []domain.Signal{
		{Symbol: "600000.SH", Direction: cdom.DirectionLong, CompositeScore: 0.8},
		{Symbol: "000002.SZ", Direction: cdom.DirectionClose},
	}
	portfolio := &domain.Portfolio{
		Cash:       100,
		TotalValue: 1000,
		Positions: map[string]domain.Position{
			"600000.SH": {Symbol: "600000.SH", Quantity: 100, MarketValue: 500},
			"000001.SZ": {Symbol: "000001.SZ", Quantity: 0, MarketValue: 0},
		},
	}

	in, err := buildShadowInput(signals, portfolio)
	if err != nil {
		t.Fatalf("buildShadowInput 失败：%v", err)
	}

	if len(in.Candidates) != 1 || in.Candidates[0].Symbol != "600000.SH" {
		t.Fatalf("候选应只含非平仓信号 600000.SH，实际 %+v", in.Candidates)
	}
	if len(in.Current) != 1 || in.Current[0].Symbol != "600000.SH" {
		t.Fatalf("当前持仓应只含多头 600000.SH，实际 %+v", in.Current)
	}
	if in.Current[0].Weight != 0.5 {
		t.Fatalf("当前权重应 = 500/1000 = 0.5，实际 %v", in.Current[0].Weight)
	}
	if in.CashRatio != 0.1 {
		t.Fatalf("现金占比应 = 100/1000 = 0.1，实际 %v", in.CashRatio)
	}
	if len(in.PolicyHash) != 64 {
		t.Fatalf("policy_hash 必须是 64 位，实际 %q", in.PolicyHash)
	}
}

func TestBuildShadowInputEmptyPortfolioIsAllCash(t *testing.T) {
	in, err := buildShadowInput(nil, &domain.Portfolio{})
	if err != nil {
		t.Fatalf("空组合不应报错：%v", err)
	}
	if len(in.Current) != 0 || in.CashRatio != 0 {
		t.Fatalf("零总资产应投影为空持仓 + 0 现金占比，实际 current=%+v cash=%v", in.Current, in.CashRatio)
	}
	if len(in.Candidates) != 0 {
		t.Fatalf("无信号时候选应为空，实际 %+v", in.Candidates)
	}
}

func TestRunPortfolioShadowOffDoesNothing(t *testing.T) {
	stub := &stubPortfolioChain{}
	e := &Engine{}
	e.runPortfolioShadow(context.Background(),
		[]domain.Signal{{Symbol: "600000.SH", Direction: cdom.DirectionLong}},
		&domain.Portfolio{}, time.Now(), zerolog.Nop())
	if stub.targetCalls != 0 {
		t.Fatalf("off 模式不得调用组合链，实际调用 %d 次", stub.targetCalls)
	}
}

func TestRunPortfolioShadowShadowCallsChainWithoutFills(t *testing.T) {
	stub := &stubPortfolioChain{target: policy.Target{CashRatio: 1}}
	e := &Engine{}
	if err := e.SetPortfolioChain(PortfolioChainShadow, stub); err != nil {
		t.Fatalf("装配 shadow 失败：%v", err)
	}
	portfolio := &domain.Portfolio{Cash: 1000, TotalValue: 1000}

	e.runPortfolioShadow(context.Background(),
		[]domain.Signal{{Symbol: "600000.SH", Direction: cdom.DirectionLong, CompositeScore: 1}},
		portfolio, time.Now(), zerolog.Nop())

	if stub.targetCalls != 1 {
		t.Fatalf("shadow 模式应调用 BuildTarget 恰好 1 次，实际 %d 次", stub.targetCalls)
	}
	// tracker 快照不得被改写（现金/总资产原样）。
	if portfolio.Cash != 1000 || portfolio.TotalValue != 1000 {
		t.Fatalf("shadow 不得改动组合快照，实际 cash=%v total=%v", portfolio.Cash, portfolio.TotalValue)
	}
	if len(stub.lastInput.Candidates) != 1 || stub.lastInput.Candidates[0].Symbol != "600000.SH" {
		t.Fatalf("shadow 输入候选应为 600000.SH，实际 %+v", stub.lastInput.Candidates)
	}
}

func TestRunPortfolioShadowErrorIsNonFatal(t *testing.T) {
	stub := &stubPortfolioChain{targetErr: errors.New("infeasible")}
	e := &Engine{}
	if err := e.SetPortfolioChain(PortfolioChainShadow, stub); err != nil {
		t.Fatalf("装配 shadow 失败：%v", err)
	}
	// 不应 panic、不应向上抛（shadow 失败不影响回测主链）。
	e.runPortfolioShadow(context.Background(),
		[]domain.Signal{{Symbol: "600000.SH", Direction: cdom.DirectionLong}},
		&domain.Portfolio{Cash: 1000, TotalValue: 1000}, time.Now(), zerolog.Nop())
	if stub.targetCalls != 1 {
		t.Fatalf("即便出错也应调用过一次，实际 %d 次", stub.targetCalls)
	}
}
