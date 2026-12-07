// Package v3m1 是 V3.0 M1 的端到端用例：把 T3（PortfolioPolicy）→ T4（三跳链）→ T5
// （风控裁决携带决策身份）串成一条**可重放**的进程内链路，并把三条边界钉成事实。
//
// 本包**不证明**「Batch 指标与 Event 指标一致」——core 未注册 `event_kernel`
// （`registered kernels: [go]`），`pkg/event` 只有事件序骨架，根本不产绩效指标。
// 任何在此断言「两侧指标一致」的用例都是造假；`TestV3M1EventKernelAbsentIsDeclared`
// 的作用正是让这句事实变红就会失败，防止后续把 M1 写成「已一致」。
//
// 跨仓的「归因」不在本仓验证：core 不能 import tellurion-analytics /
// tellurion-orchestration（module 是单段名 `tellurion`），只能靠共享 JSON 夹具
// （`testdata/batch_event_handshake.json`）+ 各仓自测来接。本仓只保证「夹具形状与
// 身份真实」，不复制 analytics 的归因判据。
package v3m1

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	cengine "github.com/ruoxizhnya/tellurion-contracts/engine"
	cport "github.com/ruoxizhnya/tellurion-contracts/portfolio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/event"
	"tellurion/pkg/portfolio/policy"
	"tellurion/pkg/portfolio/rebalance"
	"tellurion/pkg/risk"
)

// update 让夹具由测试显式重写（`go test ./e2e/v3m1 -run TestV3M1BatchEventHandshake -update`）。
//
// 夹具不手抄常量：身份字段一律由本用例的链重新算一遍再比对，「手改夹具让它变绿」
// 会被 `definition_hash` / `policy_hash` 的逐字比对直接挡住。
var update = flag.Bool("update", false, "重写 testdata/batch_event_handshake.json")

// ── 链的固定输入（全部是字面量：同输入两次 ⇒ 同身份）─────────────────

const (
	// runID 是本次决策归属的 run（进 decision_id 的内容派生）。
	runID = "run-v3m1-e2e-chain"
	// definitionHash 是策略聚合身份：这里当作**外部给的事实**（真值由
	// tellurion-strategy 的 `definition_hash` 产出，core 只原样搬运，不重算）。
	definitionHash = "3a71c04e9b28d5f64c0e1a2b3d4f5e60718293a4b5c6d7e8f90a1b2c3d4e5f60"
	// datasetSnapshotHash / infoSetHash 是**输入身份**：两条各自独立，
	// 不得由组合 hash 顶替（设计 §2.3 条件耦合 + T4 的落账口径）。
	datasetSnapshotHash = "9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d9c8b"
	infoSetHash         = "0f1e2d3c4b5a69788796a5b4c3d2e1f00112233445566778899aabbccddeeff0"
	// navValue 是总资产（订单意图按 |Δw| × Nav / price 折整手）。
	navValue = 1_000_000.0
	// pricePerShare 是所有标的的参考价（不引入行情依赖：本链只验身份与形状）。
	pricePerShare = 10.0
	// handshakeFixture 是跨仓 handshake 夹具路径（相对本包目录）。
	handshakeFixture = "testdata/batch_event_handshake.json"
)

// asOf 是决策时点：UTC、秒级（`rebalance.Build` 拒非 UTC / 带纳秒）。
var asOf = time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)

// ── 固定输入构造 ──────────────────────────────────────────────────

// basePolicy 是链上唯一的 PortfolioPolicy（字段集见设计 §2.2，全部字面量）。
func basePolicy() cport.PortfolioPolicy {
	return cport.PortfolioPolicy{
		PolicyID:        "v3m1-e2e-portfolio",
		Version:         "v1",
		WeightRule:      cport.WeightRuleScoreProportional,
		ScoreTransform:  cport.ScoreTransformNone,
		MaxPositions:    0,
		MinCashRatio:    0.1,
		MaxSingleWeight: 0.4,
		TopN:            0,
		MaxTopNWeight:   0,
		SectorCap:       nil,
		VolTarget:       nil,
		BufferBand:      0,
		MaxTurnover:     1.0,
		CostAware:       false,
		Fallback:        cport.FallbackHoldCash,
	}
}

// candidates 是 5 个固定候选（分数递减 ⇒ 目标权重可预期；sigma>0 但本规则不用它）。
func candidates() []policy.Candidate {
	return []policy.Candidate{
		{Symbol: "600000.SH", Score: 5, Sector: "bank", Sigma: 0.20},
		{Symbol: "600001.SH", Score: 4, Sector: "bank", Sigma: 0.22},
		{Symbol: "000001.SZ", Score: 3, Sector: "tech", Sigma: 0.25},
		{Symbol: "000002.SZ", Score: 2, Sector: "tech", Sigma: 0.28},
		{Symbol: "300001.SZ", Score: 1, Sector: "tech", Sigma: 0.30},
	}
}

// currentHoldings 是当前持仓（AAA 已在目标位置 ⇒ hold_in_band；DDD 需减仓）。
func currentHoldings() []cdom.TargetHolding {
	return []cdom.TargetHolding{
		{Symbol: "600000.SH", Weight: 0.30},
		{Symbol: "000002.SZ", Weight: 0.15},
	}
}

// prices 是全部标的的参考价（缺价会让决策 fail-closed 到 no_price）。
func prices() map[string]float64 {
	return map[string]float64{
		"600000.SH": pricePerShare,
		"600001.SH": pricePerShare,
		"000001.SZ": pricePerShare,
		"000002.SZ": pricePerShare,
		"300001.SZ": pricePerShare,
	}
}

// ── 链的装配 helper ──────────────────────────────────────────────

// buildTarget 把 policy 落成目标组合，并返回 policy_hash（身份与目标同源一次算）。
func buildTarget(t *testing.T, p cport.PortfolioPolicy) (policy.Target, string) {
	t.Helper()
	policyHash, err := policy.HashPolicy(p)
	require.NoError(t, err)
	require.Len(t, policyHash, 64)

	target, err := policy.Build(policy.Input{
		PolicyHash: policyHash,
		Policy:     p,
		Candidates: candidates(),
		Current:    currentHoldings(),
		CashRatio:  0.55,
		Cost:       policy.CostRates{},
	})
	require.NoError(t, err)
	return target, policyHash
}

// buildDecision 跑第二跳：目标组合 → RebalanceDecision + []risk.OrderIntent。
//
// maxTurnover 显式传入（不从 policy 里读第二遍）：`PortfolioPolicy.max_turnover`
// 是**构建期估计**的上限，执行期口径由调用方给——两条不是同一件事（设计 §1.3）。
func buildDecision(
	t *testing.T,
	p cport.PortfolioPolicy,
	target policy.Target,
	policyHash, defHash string,
	maxTurnover float64,
) (cport.RebalanceDecision, []risk.OrderIntent) {
	t.Helper()
	decision, intents, err := rebalance.Build(rebalance.Input{
		RunID:               runID,
		AsOf:                asOf,
		DefinitionHash:      defHash,
		PolicyHash:          policyHash,
		DatasetSnapshotHash: datasetSnapshotHash,
		InfoSetHash:         infoSetHash,
		Current:             currentHoldings(),
		CurrentCashRatio:    0.55,
		Target:              target.Holdings,
		TargetCashRatio:     target.CashRatio,
		PolicyReasons:       target.Reasons,
		Prices:              prices(),
		Nav:                 navValue,
		Cost:                policy.CostRates{},
		MaxTurnover:         maxTurnover,
	})
	require.NoError(t, err)
	return decision, intents
}

// blockedSymbol 是被治理黑名单拒绝的那一只（必须出现在**买入**腿上：
// 黑名单只拦买入/加仓，卖出/减仓放行，避免名单让持仓无法退出）。
const blockedSymbol = "600001.SH"

// blacklistList 返回一份固定的名单：只拦 blockedSymbol。
//
// 时间窗口围绕 asOf 展开：公告在 48h 前、生效从 24h 前、24h 后过期。
func blacklistList() risk.BlacklistList {
	return risk.BlacklistList{
		ListID: "list-v3m1-e2e",
		Entries: []risk.BlacklistEntry{{
			Symbol:        blockedSymbol,
			Reason:        "e2e governance block",
			Source:        "e2e",
			AnnounceTime:  asOf.Add(-48 * time.Hour),
			EffectiveFrom: asOf.Add(-24 * time.Hour),
			ExpiresAt:     asOf.Add(24 * time.Hour),
			Status:        risk.BlacklistStatusActive,
		}},
	}
}

// stubPortfolio 是 PortfolioReader 的最小桩：账户权益 = Nav、无存量持仓、参考价固定。
type stubPortfolio struct{}

// AccountView 返回账户权益（单票权重的分母）。
func (stubPortfolio) AccountView(context.Context) (risk.AccountView, error) {
	return risk.AccountView{Equity: navValue, PositionValue: map[string]float64{}}, nil
}

// ReferencePrice 返回固定参考价（市价单 Qty × 参考价 折名义额）。
func (stubPortfolio) ReferencePrice(context.Context, string) (float64, error) {
	return pricePerShare, nil
}

// stubTradability 是 TradabilityReader 的最小桩：全部可交易。
type stubTradability struct{}

// IsTradable 恒为可交易（本链的拒绝来自黑名单，不是停牌）。
func (stubTradability) IsTradable(context.Context, string, time.Time) (bool, string, error) {
	return true, "", nil
}

// stubBlacklist 按 list_version_hash 返回固定名单（内容寻址的最小实现）。
type stubBlacklist struct{ list risk.BlacklistList }

// ResolveBlacklist 原样返回名单；`CheckOrder` 自己会比对 ListID 与内容 hash。
func (s stubBlacklist) ResolveBlacklist(context.Context, string) (risk.BlacklistList, error) {
	return s.list, nil
}

// newRiskEngine 构造真实的风控引擎（`risk.NewStandardRiskEngine` 的签名见 checkorder.go:198）。
//
// 配置取 `BuiltinPolicy()` 后**只调一项** `MaxPositionWeight`（出厂 0.10 会把本链
// 每条腿都判成超限，从而掩盖「黑名单拒绝的那一只」这条判据）；黑名单族按
// `governance_blacklist` 的快照口径装配（ListID + 内容 hash + as_of + fail_closed）。
func newRiskEngine(t *testing.T) *risk.StandardRiskEngine {
	t.Helper()
	p := risk.BuiltinPolicy()
	p.Config.MaxPositionWeight = 0.5

	list := blacklistList()
	listHash, err := list.Hash()
	require.NoError(t, err)
	p.Blacklist = &risk.BlacklistPolicy{
		ListID:          list.ListID,
		ListVersionHash: listHash,
		AsOf:            asOf.Add(-48 * time.Hour),
		SourcePolicy:    risk.BlacklistSourcePolicyFailClosed,
	}

	engine, err := risk.NewStandardRiskEngine(
		p,
		stubPortfolio{},
		stubTradability{},
		risk.WithBlacklistReader(stubBlacklist{list: list}),
	)
	require.NoError(t, err)
	return engine
}

// legIndexBySymbol 返回 `orders` 里 symbol 的下标（风控回写按 leg_index 定位）。
func legIndexBySymbol(t *testing.T, d cport.RebalanceDecision, symbol string) int {
	t.Helper()
	for i, leg := range d.Orders {
		if leg.Symbol == symbol {
			return i
		}
	}
	t.Fatalf("orders 里没有 symbol=%q 的腿（orders=%v）", symbol, d.Orders)
	return -1
}

// isHex64 报告 s 是否恰好 64 位 [0-9a-f]（夹具身份字段的形状判据）。
func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if (s[i] < '0' || s[i] > '9') && (s[i] < 'a' || s[i] > 'f') {
			return false
		}
	}
	return true
}

// goKernelStub 是 `contracts.EngineRunner` 的最小实现，只为让注册表能接受
// 「go 内核」这一条登记（本用例从不真正跑回测）。
type goKernelStub struct{}

// RunBacktest 永不被调用：本用例只验注册集合，不执行引擎。
func (goKernelStub) RunBacktest(context.Context, cengine.BacktestRequest) (*cengine.BacktestResponse, error) {
	return nil, errors.New("v3m1 e2e: goKernelStub 不执行回测（只验注册集合）")
}

// ── 主链 ─────────────────────────────────────────────────────────

// TestV3M1ChainReplayable 是 M1 的端到端主链：policy → Target → RebalanceDecision →
// OrderIntent → 风控裁决（一只被黑名单拒）→ 审计回写，并证明**同输入两次逐字同身份**。
func TestV3M1ChainReplayable(t *testing.T) {
	p := basePolicy()
	target, policyHash := buildTarget(t, p)

	// 1) policy 身份真实存在且可重算（同 policy ⇒ 同 policy_hash）。
	targetAgain, policyHashAgain := buildTarget(t, p)
	require.Equal(t, policyHash, policyHashAgain, "同一 policy 两次构建的 policy_hash 必须逐字相等")
	require.Equal(t, target.Holdings, targetAgain.Holdings, "同一输入两次构建的目标组合必须逐字相等")
	require.True(t, isHex64(policyHash), "policy_hash 必须是 64 位小写 hex，得到 %q", policyHash)

	// 2) 目标组合：Σ权重 = 1 − min_cash_ratio，单标的 ≤ max_single_weight。
	sum := 0.0
	for _, h := range target.Holdings {
		sum += h.Weight
		require.LessOrEqual(t, h.Weight, p.MaxSingleWeight+1e-9, "symbol=%s 突破 max_single_weight", h.Symbol)
	}
	assert.InDelta(t, 0.9, sum, 1e-9, "目标权重和应等于 1 − min_cash_ratio")
	assert.InDelta(t, 0.1, target.CashRatio, 1e-9, "目标现金占比应等于 min_cash_ratio（约束可行时）")

	// 3) 决策 + 订单意图。
	decision, intents := buildDecision(t, p, target, policyHash, definitionHash, p.MaxTurnover)
	require.Equal(t, cport.FailureReasonNone, decision.FailureReason, "主链的决策必须成立（failure_reason 为空）")
	require.True(t, isHex64(decision.ContentHash), "content_hash 必须是 64 位小写 hex")
	require.NotEmpty(t, decision.Orders, "主链应产出可执行腿")
	require.NotEmpty(t, intents, "整手折算后应有订单意图")
	assert.LessOrEqual(t, decision.EstTurnover, p.MaxTurnover+1e-9, "换手估计不得超过 policy 上限")
	assert.InDelta(t, 0.255, decision.EstTurnover, 1e-9, "换手应按单边口径 = Σ|Δ|/2")

	// 4) 风控逐条裁决：一只被黑名单拒，其余放行——两边的 Verdict 都回填决策身份。
	engine := newRiskEngine(t)
	var rejected []cport.RiskRejection
	rejectedSymbols := make([]string, 0, 1)
	for _, intent := range intents {
		require.Equal(t, decision.DecisionID, intent.DecisionID,
			"订单意图必须原样携带决策身份（生成点唯一，不得再生成一次）")
		verdict, err := engine.CheckOrder(context.Background(), intent)
		require.NoError(t, err, "业务拒绝不是装配错误：CheckOrder 不得返回 error")
		assert.Equal(t, decision.DecisionID, verdict.DecisionID,
			"symbol=%s 的裁决必须回填 decision_id（放行与拒绝都带）", intent.Symbol)
		if intent.Symbol == blockedSymbol {
			assert.False(t, verdict.Allowed, "被黑名单列中的标的必须拒绝")
			assert.Equal(t, string(risk.GateOrderBlacklist), verdict.Gate, "拒绝的门应是黑名单")
			require.NotEmpty(t, verdict.Reason, "拒绝必须给出原因（审计要能读）")
			rejected = append(rejected, cport.RiskRejection{
				LegIndex: legIndexBySymbol(t, decision, intent.Symbol),
				Gate:     verdict.Gate,
				Reason:   verdict.Reason,
			})
			rejectedSymbols = append(rejectedSymbols, intent.Symbol)
			continue
		}
		assert.True(t, verdict.Allowed, "symbol=%s 不应被拒（verdict=%+v）", intent.Symbol, verdict)
	}
	require.Equal(t, []string{blockedSymbol}, rejectedSymbols, "恰好且只有一只被拒")
	require.Len(t, rejected, 1)

	// 5) 审计闭环：风控回写进决策（rejected 非空、按 leg_index 升序、每条含 gate/reason）。
	audited, err := rebalance.WithRejections(decision, rejected)
	require.NoError(t, err)
	require.NotEmpty(t, audited.Rejected, "WithRejections 之后 rejected 不得为空（否则审计断链）")
	for i, r := range audited.Rejected {
		if i > 0 {
			assert.Less(t, audited.Rejected[i-1].LegIndex, r.LegIndex, "rejected 必须按 leg_index 严格升序")
		}
		assert.NotEmpty(t, r.Gate, "rejected[%d] 必须带 gate", i)
		assert.NotEmpty(t, r.Reason, "rejected[%d] 必须带 reason", i)
		assert.Less(t, r.LegIndex, len(audited.Orders), "rejected[%d] 的 leg_index 必须指向真实存在的一条腿", i)
	}
	assert.NotEqual(t, decision.ContentHash, audited.ContentHash,
		"回写 rejected 后 content_hash 必须重算——否则账本里的 hash 描述的不是这条决策")

	// 6) 可重放：同输入两次构建 ⇒ content_hash 与 decision_id 逐字相等。
	decision2, intents2 := buildDecision(t, p, target, policyHash, definitionHash, p.MaxTurnover)
	assert.Equal(t, decision.ContentHash, decision2.ContentHash, "同输入两次构建的 content_hash 必须逐字相等")
	assert.Equal(t, decision.DecisionID, decision2.DecisionID, "同输入两次构建的 decision_id 必须逐字相等")
	assert.Equal(t, decision.Orders, decision2.Orders, "同输入两次构建的订单腿必须逐字相等")
	require.Equal(t, len(intents), len(intents2), "两次构建的订单意图数量必须一致")
	for i := range intents {
		assert.Equal(t, intents[i].OrderID, intents2[i].OrderID, "OrderID 是内容派生的幂等键，两次必须相同")
	}
	assert.NotEmpty(t, decision.DecisionID)
	assert.NotEqual(t, decision.DecisionID, decision.Orders[0].Symbol, "decision_id 不是标的名的替身")
}

// ── 边界 1：缺 definition_hash ⇒ 整笔不成立，且不产任何 OrderIntent ──────────

// TestV3M1ChainMissingDefinitionFailsClosed 钉住「身份缺失不是回退到最新定义」。
func TestV3M1ChainMissingDefinitionFailsClosed(t *testing.T) {
	p := basePolicy()
	target, policyHash := buildTarget(t, p)

	decision, intents := buildDecision(t, p, target, policyHash, "", p.MaxTurnover)

	assert.Equal(t, cport.FailureReasonMissingDefinition, decision.FailureReason,
		"definition_hash 为空必须是 missing_definition")
	assert.Empty(t, decision.Orders, "失败决策不得带任何可执行腿")
	assert.Empty(t, decision.Reasons, "失败原因由 failure_reason 唯一承载，reasons 不得复述")
	assert.Empty(t, intents, "缺 definition_hash 时不得产出任何 OrderIntent")
	assert.Empty(t, decision.DefinitionHash, "missing_definition 时 definition_hash 允许为空")
	assert.NotEmpty(t, decision.DecisionID, "失败决策同样有身份（账本要能回溯『哪笔被拒』）")
}

// ── 边界 2：换手超限 ⇒ 整笔不执行，不做部分腿 ────────────────────────────

// TestV3M1ChainTurnoverExceededNoPartial 钉住「只允许整笔成立或整笔不成立」。
func TestV3M1ChainTurnoverExceededNoPartial(t *testing.T) {
	p := basePolicy()
	p.MaxTurnover = 0.05 // 0.255 的估计换手被判超限
	target, policyHash := buildTarget(t, p)

	decision, intents := buildDecision(t, p, target, policyHash, definitionHash, p.MaxTurnover)

	assert.Equal(t, cport.FailureReasonTurnoverExceeded, decision.FailureReason)
	assert.Empty(t, decision.Orders, "换手超限不得留部分腿（不许降规模执行）")
	assert.Empty(t, decision.Reasons, "换手在 reasons 枚举里没有对应项，只能用 failure_reason 承载")
	assert.Empty(t, intents, "换手超限不得产出任何 OrderIntent")
	assert.Greater(t, decision.EstTurnover, p.MaxTurnover,
		"决策上保留的 est_turnover 必须能解释这次拒绝（估计值本身是事实）")
}

// ── 边界 3：event_kernel 缺席是声明的事实，不是省略 ───────────────────────

// TestV3M1EventKernelAbsentIsDeclared 把「core 没有 event_kernel」钉成事实。
//
// 判据来自**真实注册表**（`contracts.EngineRegistry.Names()`，装配处
// `cmd/analysis/setup.go:249` 用的同一个类型），不是「在文件里搜字符串」。
func TestV3M1EventKernelAbsentIsDeclared(t *testing.T) {
	// 镜像生产装配：只注册默认 go 内核（nautilus 受 $NT_SIDECAR_ENABLED 控制，
	// 默认不注册）。真栈证据里 400 报的正是 `registered kernels: [go]`。
	registry := cengine.NewEngineRegistry()
	registry.Register(cengine.DefaultKernel, goKernelStub{})

	names := registry.Names()
	require.Equal(t, []string{cengine.DefaultKernel}, names,
		"注册集合变了：core 只注册 go 内核；新增内核必须同步这条用例与真栈证据")
	assert.NotContains(t, names, "event_kernel", "core 不得注册 event_kernel（M1 明确不实现）")

	_, err := registry.Resolve("event_kernel")
	require.Error(t, err, "Resolve(event_kernel) 必须 fail-closed")
	assert.True(t, errors.Is(err, cengine.ErrKernelNotRegistered), "错误必须是 ErrKernelNotRegistered")
	assert.Contains(t, err.Error(), "registered kernels: [go]", "错误必须点名已注册集合")

	// pkg/event 的产出只有「事件数 + 摘要」：没有撮合、没有组合状态机、没有指标。
	result, err := event.Run(nil)
	require.NoError(t, err)
	assert.Equal(t, 0, result.Events)
	assert.True(t, isHex64(result.Digest), "摘要必须是 64 位小写 hex，得到 %q", result.Digest)

	typ := reflect.TypeOf(event.RunResult{})
	require.Equal(t, 2, typ.NumField(),
		"pkg/event 的产出形状变了：M1 只允许 {事件数, 摘要}；出现第三个字段就要先证明它不是绩效指标")
	assert.Equal(t, "Events", typ.Field(0).Name)
	assert.Equal(t, reflect.Int, typ.Field(0).Type.Kind())
	assert.Equal(t, "Digest", typ.Field(1).Name)
	assert.Equal(t, reflect.String, typ.Field(1).Type.Kind())
}

// ── 边界 4：同版本身份只由「同一字段被两处读」表达 ────────────────────────

// eventEntryDefinitionHash 是「进程内 Event 入口」的结构化桩。
//
// 真 Event 入口在 tellurion-orchestration 的 `DefinitionBinding`（core 不能
// import 它——module 单段名），core 侧保留的只有结构事实：Batch 入口与 Event
// 入口读的是 **同一个字段**（`RebalanceDecision.DefinitionHash`），不各算一遍。
// 因此这个桩**只允许**读字段，不允许重算 hash。
func eventEntryDefinitionHash(d cport.RebalanceDecision) string {
	return d.DefinitionHash
}

// TestV3M1SameVersionAcrossEntries 钉住「装配层绑定 + 进程内同版本」在 core 侧的形状。
func TestV3M1SameVersionAcrossEntries(t *testing.T) {
	p := basePolicy()
	target, policyHash := buildTarget(t, p)
	decision, _ := buildDecision(t, p, target, policyHash, definitionHash, p.MaxTurnover)
	require.Equal(t, cport.FailureReasonNone, decision.FailureReason)

	// Batch 侧：`rebalance.Build` 的产出。
	batchRead := decision.DefinitionHash
	// Event 侧：进程内事件入口桩，读同一字段。
	eventRead := eventEntryDefinitionHash(decision)

	assert.Equal(t, batchRead, eventRead, "两个入口读到的 definition_hash 必须逐字相等")
	assert.Equal(t, definitionHash, batchRead, "decision 携带的 definition_hash 必须是装配时绑定的那个值")
	assert.True(t, isHex64(batchRead))

	// 这条断言**不**证明真 Event 入口同版本——真入口在 orchestration 的
	// `DefinitionBinding`（`TestDualEntrySameVersionInProcess`）；core 侧只有
	// 「同一字段被两处读」这个结构事实，口径要说成「装配层绑定 + 进程内同版本」。
	_, _ = policyHash, target
}

// ── 跨仓 handshake 夹具 ─────────────────────────────────────────

// handshake 是 `testdata/batch_event_handshake.json` 的形状（字段序即写入序）。
//
// 它只承载 **Batch 侧指标 + 同版本身份**；`metrics_event` 必须为 null——
// M1 的 Event 侧没有指标可填（`event_kernel` absent），填任何数字都是造假。
type handshake struct {
	DefinitionHash string          `json:"definition_hash"`
	PolicyHash     string          `json:"policy_hash"`
	BatchRunID     string          `json:"batch_run_id"`
	EventRunID     string          `json:"event_run_id"`
	MetricsBatch   handshakeBatch  `json:"metrics_batch"`
	MetricsEvent   json.RawMessage `json:"metrics_event"`
	Tolerance      float64         `json:"tolerance"`
	Note           string          `json:"note"`
}

// handshakeBatch 是 Batch 侧的四项指标形状（analytics 只读消费）。
type handshakeBatch struct {
	TotalReturn float64 `json:"total_return"`
	Sharpe      float64 `json:"sharpe"`
	MaxDrawdown float64 `json:"max_drawdown"`
	TradeCount  float64 `json:"trade_count"`
}

// handshakeNote 是夹具的说明。前半句逐字固定（M1 的出口措辞），后半句**明说**
// 三项零值是占位：M1 不跑 Batch run，因此本夹具不得被读成效结论。
const handshakeNote = "M1：Event 侧无指标（event_kernel absent）。本夹具只承载 Batch 侧指标与同版本身份，" +
	"供 analytics 的 BuildBatchEventDiff 在『同引擎两口径』场景消费。" +
	"metrics_batch 的 total_return / sharpe / max_drawdown 为 0 占位（M1 未执行 Batch run，" +
	"本仓只验夹具形状与身份）；trade_count 是本次决策被风控放行的腿数。"

// TestV3M1BatchEventHandshake 断言夹具形状与身份真实（并且可以被 `-update` 重写）。
func TestV3M1BatchEventHandshake(t *testing.T) {
	p := basePolicy()
	target, policyHash := buildTarget(t, p)
	decision, intents := buildDecision(t, p, target, policyHash, definitionHash, p.MaxTurnover)
	require.Equal(t, cport.FailureReasonNone, decision.FailureReason)

	engine := newRiskEngine(t)
	accepted := 0
	for _, intent := range intents {
		verdict, err := engine.CheckOrder(context.Background(), intent)
		require.NoError(t, err)
		if verdict.Allowed {
			accepted++
		}
	}

	want := handshake{
		DefinitionHash: decision.DefinitionHash,
		PolicyHash:     decision.PolicyHash,
		BatchRunID:     decision.RunID,
		EventRunID:     "N/A: event_kernel absent",
		MetricsBatch: handshakeBatch{
			TotalReturn: 0,
			Sharpe:      0,
			MaxDrawdown: 0,
			TradeCount:  float64(accepted),
		},
		MetricsEvent: nil, // 编成 JSON 即 null
		Tolerance:    0,
		Note:         handshakeNote,
	}
	require.Equal(t, 3, accepted, "夹具的 trade_count 必须来自真实裁决（恰好 3 条放行腿）")

	if *update {
		body, err := json.MarshalIndent(want, "", "  ")
		require.NoError(t, err)
		body = append(body, '\n')
		require.NoError(t, os.MkdirAll(filepath.Dir(handshakeFixture), 0o755))
		require.NoError(t, os.WriteFile(handshakeFixture, body, 0o644))
		t.Logf("已重写夹具：%s", handshakeFixture)
	}

	raw, err := os.ReadFile(handshakeFixture)
	require.NoError(t, err, "夹具缺失：先跑 `go test ./e2e/v3m1 -run TestV3M1BatchEventHandshake -update`")

	var got handshake
	require.NoError(t, json.Unmarshal(raw, &got), "夹具必须是合法 JSON")

	assert.Equal(t, decision.DefinitionHash, got.DefinitionHash,
		"夹具的 definition_hash 必须与本次链的决策逐字相等（夹具不得自带第二份身份）")
	assert.Equal(t, policyHash, got.PolicyHash, "夹具的 policy_hash 必须与本次 policy 逐字相等")
	assert.True(t, isHex64(got.DefinitionHash), "definition_hash 必须是 64 位小写 hex")
	assert.True(t, isHex64(got.PolicyHash), "policy_hash 必须是 64 位小写 hex")
	assert.Equal(t, "N/A: event_kernel absent", got.EventRunID,
		"event_run_id 必须逐字声明 absent——不许填一个看起来跑过的 run_id")
	require.Contains(t, string(raw), `"metrics_event": null`,
		"metrics_event 必须逐字为 null（不许填与 metrics_batch 同值的假数）")
	assert.Equal(t, "null", string(got.MetricsEvent), "metrics_event 解码后必须是 JSON null（不是 0、不是对象）")

	require.Equal(t, float64(accepted), got.MetricsBatch.TradeCount, "trade_count 必须等于放行腿数")
	for name, v := range map[string]float64{
		"total_return": got.MetricsBatch.TotalReturn,
		"sharpe":       got.MetricsBatch.Sharpe,
		"max_drawdown": got.MetricsBatch.MaxDrawdown,
		"trade_count":  got.MetricsBatch.TradeCount,
	} {
		assert.False(t, math.IsNaN(v) || math.IsInf(v, 0), "metrics_batch.%s 必须是有限数，得到 %v", name, v)
	}
	assert.Contains(t, got.Note, "event_kernel absent", "note 必须点名 event_kernel absent")
	assert.Contains(t, got.Note, "0 占位", "note 必须声明零值是占位（夹具不得被读成绩效结论）")
	assert.Equal(t, 0.0, got.Tolerance)
}
