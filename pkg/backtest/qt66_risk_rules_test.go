package backtest

// QT-66 的验收腿：`risk_rules_hash` 真的从 provider 进 provenance。
//
// 三条要证的事（裁-10 / 裁-11）：
//  1. 接入了 provider ⇒ 记录里的 `risk_rules_hash` 等于 provider 给的值，
//     且换一个 hash（换规则快照）⇒ 新 run 的 `run_spec_hash` 跟着变；
//  2. 未接入 ⇒ run = failed + `risk_rules_unavailable`（空串不再是合法结果）；
//  3. 接了但取不到（报错 / 返回空串）⇒ run = failed +
//     `risk_rules_unavailable`，且**不写** provenance（不留半份身份）。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/fees"
)

// fakeRiskRulesProvider 是确定性替身：按给定 hash / error 回答，并记录调用。
type fakeRiskRulesProvider struct {
	hash   string
	err    error
	calls  int
	pinned []string
}

const qt66DefaultRulesHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// qt66DefaultProvider 是夹具默认的规则身份来源：固定 64 位 hex、无计数。
//
// 引擎现在要求每次写 provenance 的 run 都带规则身份（空串不再合法）；
// 不关心规则细节的用例复用本替身，规则细节由 QT-66 用例自己注入。
type qt66StableProvider struct{}

func (qt66StableProvider) ResolveRiskRulesHash(context.Context, string) (string, error) {
	return qt66DefaultRulesHash, nil
}

func qt66DefaultProvider() RiskRulesProvider { return qt66StableProvider{} }

func (f *fakeRiskRulesProvider) ResolveRiskRulesHash(_ context.Context, pinnedHash string) (string, error) {
	f.calls++
	f.pinned = append(f.pinned, pinnedHash)
	if f.err != nil {
		return "", f.err
	}
	return f.hash, nil
}

// qt66Attempt 跑一次真实 RunBacktest，不假定成功（与 provenanceScenario.run
// 的差别只在失败腿也要能看现场）。
func qt66Attempt(t *testing.T, sc provenanceScenario, provider RiskRulesProvider) (*BacktestResponse, error, *provenanceCapture) {
	t.Helper()
	registerQT63Probe(t)

	days := sc.days
	if days == 0 {
		days = 20
	}
	seed := sc.seed
	if seed == 0 {
		seed = 42
	}
	commission := sc.commission
	if commission == 0 {
		commission = fees.DefaultCommissionRate
	}
	slippage := sc.slippage
	if slippage == 0 {
		slippage = fees.DefaultSlippageRate
	}
	stampTax := sc.stampTax
	if stampTax == 0 {
		stampTax = fees.DefaultStampTaxRate
	}

	capture := &provenanceCapture{}
	opts := provenanceBaseOptions(t)
	opts = append(opts, WithRunProvenanceWriter(capture))
	// 显式覆盖（含 nil）：未接 provider 的失败腿不能被夹具默认值掩盖。
	opts = append(opts, WithRiskRulesProvider(provider))

	eng, err := NewEngine(provenanceViper(seed, commission, slippage, stampTax), provenanceProvider(t, sc.pool, days), zerolog.Nop())
	require.NoError(t, err)
	applyOptions(eng, opts)

	resp, err := eng.RunBacktest(context.Background(), BacktestRequest{
		Strategy:       qt63ProbeName,
		StockPool:      sc.pool,
		StartDate:      provenanceTestStart.Format("2006-01-02"),
		EndDate:        provenanceTestStart.AddDate(0, 0, days-1).Format("2006-01-02"),
		InitialCapital: 1_000_000,
		RiskFreeRate:   ptrF64(0.03),
		RunID:          "qt66-attempt",
	})
	return resp, err, capture
}

func TestQT66_RiskRulesHashIsRecordedAndMovesRunSpec(t *testing.T) {
	hashA := strings.Repeat("a", 64)
	hashB := strings.Repeat("b", 64)

	sc := provenanceBaseline()
	pA := &fakeRiskRulesProvider{hash: hashA}
	sc.writer = &provenanceCapture{}
	sc.engineOpts = []EngineOption{WithRiskRulesProvider(pA)}
	recA, _ := sc.run(t, "qt66-risk-a")

	assert.Equal(t, hashA, recA.RiskRulesHash, "接入了 provider，记录必须是它给的 hash")
	assert.Equal(t, 1, pA.calls, "每次 run 取一次（裁-10：不缓存到重启）")
	assert.Equal(t, []string{""}, pA.pinned, "当前 RunSpec 没有 pin 字段 ⇒ 恒走 latest")

	// 换规则快照 ⇒ 新 run 的 risk_rules_hash 与 run_spec_hash 都必须变。
	pB := &fakeRiskRulesProvider{hash: hashB}
	sc.writer = &provenanceCapture{}
	sc.engineOpts = []EngineOption{WithRiskRulesProvider(pB)}
	recB, _ := sc.run(t, "qt66-risk-b")

	assert.Equal(t, hashB, recB.RiskRulesHash)
	assert.NotEqual(t, recA.RunSpecHash, recB.RunSpecHash,
		"规则快照是 run_spec_hash 的分量：换快照必须换身份")
}

func TestQT66_MissingProviderFailsRunWithoutProvenance(t *testing.T) {
	// 结构腿：未接 provider 时不再有 not_configured 旁路，直接拒绝。
	eng, err := NewEngine(
		provenanceViper(42, fees.DefaultCommissionRate, fees.DefaultSlippageRate, fees.DefaultStampTaxRate),
		provenanceProvider(t, []string{"600000.SH"}, 20),
		zerolog.Nop(),
	)
	require.NoError(t, err)

	_, err = eng.resolveRiskRulesForRun(context.Background())
	require.Error(t, err, "未接 provider 必须报错，不许返回空 hash")
	assert.True(t, errors.Is(err, ErrRiskRulesUnavailable))

	// 行为腿：整轮 run 失败，且不写 provenance（不留空值/半份身份）。
	sc := provenanceBaseline()
	sc.writer = &provenanceCapture{}
	resp, err, capture := qt66Attempt(t, sc, nil)
	require.Error(t, err, "未接 provider 的 run 必须失败（E-V44-3）")
	assert.True(t, errors.Is(err, ErrRiskRulesUnavailable))
	require.NotNil(t, resp)
	assert.Equal(t, StatusFailed, resp.Status)
	assert.Contains(t, resp.Error, "risk_rules_unavailable")
	assert.Zero(t, capture.calls, "取不到规则身份不得写 provenance")
}

func TestQT66_ProviderFailureFailsRunWithoutProvenance(t *testing.T) {
	cases := []struct {
		name     string
		provider *fakeRiskRulesProvider
	}{
		{"provider error", &fakeRiskRulesProvider{err: errors.New("no_approved_rules")}},
		{"empty hash", &fakeRiskRulesProvider{hash: "   "}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc := provenanceBaseline()
			resp, err, capture := qt66Attempt(t, sc, tc.provider)

			require.Error(t, err, "取不到规则 hash 必须让 run 失败（裁-11）")
			assert.True(t, errors.Is(err, ErrRiskRulesUnavailable),
				"错误必须可按 risk_rules_unavailable 分诊，实际：%v", err)
			require.NotNil(t, resp)
			assert.Equal(t, StatusFailed, resp.Status)
			assert.Contains(t, resp.Error, "risk_rules_unavailable")
			assert.Equal(t, 1, tc.provider.calls)
			assert.Zero(t, capture.calls, "取 hash 失败不得写半份 provenance")
		})
	}
}
