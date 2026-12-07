package risk

// V3 M1 T5：风控裁决携带「订单 → 决策」的身份，并把「空 decision_id ⇒ 拒绝」
// 变成 fail-closed 不变量。
//
// I-V01.P2（订单必须引用决策）/ 目标架构 §4.2 不变量 1（每个 OrderIntent 必须能
// 回溯到 decision_id → definition_hash → protocol_ref）在 core 的落点就是这四条：
//
//   - TestOrderIntentRequiresDecisionID      —— 空/空白 DecisionID ⇒ 拒绝，且**一条规则都不跑**；
//   - TestVerdictCarriesDecisionIDGateReason —— 放行与每条拒绝路径都带回 DecisionID，
//     拒绝的 Gate 非空且是登记常量；
//   - TestGateMustBeRegisteredConstant       —— Gate 取值集合 = 链上六道 + 订单级常量，
//     登记表之外的字符串不合法；
//   - TestGateOrderIdentityUnchanged         —— `GateOrderSteps()` 的顺序与身份（version /
//     hash）逐字未变：本任务只加「裁决携带的身份」，不许顺手改「谁先谁后」。

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testDecisionID 是本文件用的决策身份（32 位小写 hex，形状与 pkg/decision.NewDecisionID 一致）。
const testDecisionID = "0a1b2c3d4e5f60718293a4b5c6d7e8f9"

// TestOrderIntentRequiresDecisionID：`DecisionID` 为空（或只有空白）时
// CheckOrder 一律拒绝，原因逐字为 `decision_id_missing`，且**不执行任何后续规则**。
//
// 「不执行后续规则」是这条用例的重点：用一个「只要被跑到就一定拒绝、而且会留下
// 调用痕迹」的配置（150 股非整手 + 停牌源 + 账户快照报错），若规则真的跑了，
// Reason 与取数痕迹都会变。
func TestOrderIntentRequiresDecisionID(t *testing.T) {
	t.Parallel()

	for name, decisionID := range map[string]string{
		"空串":   "",
		"只有空白": " \t\n ",
	} {
		decisionID := decisionID
		t.Run(name, func(t *testing.T) {
			pf := &fakePortfolio{viewErr: errors.New("account view must not be consulted")}
			trad := &fakeTradability{tradable: false, reason: "suspended 2026-03-02"}
			engine := newGate(t, pf, trad)

			intent := buyIntent("000001.SZ", 150, 10) // 150 股本身也不是整手
			intent.DecisionID = decisionID

			verdict, err := engine.CheckOrder(context.Background(), intent)
			require.NoError(t, err, "身份缺失是业务拒绝，不是装配错误（不得返回 error）")

			assert.False(t, verdict.Allowed, "空 decision_id 的订单必须拒绝（fail-closed 不变量）")
			assert.Equal(t, ErrReasonDecisionIDMissing, verdict.Reason, "拒绝原因必须逐字可判")
			assert.Empty(t, verdict.Gate, "断链不属于任何闸门，硬填一个门名是撒谎")
			assert.Empty(t, verdict.DecisionID, "没有值可回链")
			assert.Equal(t, 0, pf.priceCall, "后续规则的取数口一次都不许被调用")
			assert.True(t, trad.seenAt.IsZero(), "停牌规则不得被跑到（否则「不执行后续规则」就是假的）")
		})
	}

	// 反证腿：同一个意图补上 decision_id 后，规则真的会跑 —— 上面的拒绝只能是
	// 身份缺失造成的，不是「反正什么都拒」。
	t.Run("补上 decision_id 后规则照常执行", func(t *testing.T) {
		pf := &fakePortfolio{viewErr: errors.New("broker down")}
		engine := newGate(t, pf, &fakeTradability{tradable: false})

		intent := buyIntent("000001.SZ", 150, 10)
		verdict, err := engine.CheckOrder(context.Background(), intent)
		require.NoError(t, err)
		assert.NotEqual(t, ErrReasonDecisionIDMissing, verdict.Reason, "身份齐了就必须继续判规则")
		assert.Equal(t, string(GateOrderQuantity), verdict.Gate, "150 股先被数量规则拒绝")
		assert.Equal(t, intent.DecisionID, verdict.DecisionID, "拒绝也要带回决策身份")
	})
}

// TestVerdictCarriesDecisionIDGateReason：放行与每一条拒绝路径都带回 DecisionID；
// 拒绝分支的 Gate 非空、且是登记常量；放行分支 Gate 为空。
func TestVerdictCarriesDecisionIDGateReason(t *testing.T) {
	t.Parallel()

	type testCase struct {
		name     string
		engine   func(t *testing.T) *StandardRiskEngine
		intent   func() OrderIntent
		allowed  bool
		wantGate Gate
	}

	cases := []testCase{
		{
			name: "放行",
			engine: func(t *testing.T) *StandardRiskEngine {
				return newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}},
					&fakeTradability{tradable: true})
			},
			intent:  func() OrderIntent { return buyIntent("000001.SZ", 100, 10) },
			allowed: true,
		},
		{
			name: "数量",
			engine: func(t *testing.T) *StandardRiskEngine {
				return newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil)
			},
			intent:   func() OrderIntent { return buyIntent("000001.SZ", 150, 10) },
			wantGate: GateOrderQuantity,
		},
		{
			name: "空标的",
			engine: func(t *testing.T) *StandardRiskEngine {
				return newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil)
			},
			intent: func() OrderIntent {
				intent := buyIntent("", 100, 10)
				return intent
			},
			wantGate: GateOrderQuantity,
		},
		{
			name: "停牌",
			engine: func(t *testing.T) *StandardRiskEngine {
				return newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}},
					&fakeTradability{tradable: false, reason: "suspended"})
			},
			intent:   func() OrderIntent { return buyIntent("000001.SZ", 100, 10) },
			wantGate: GateOrderNotTradable,
		},
		{
			name: "账户事实取不到",
			engine: func(t *testing.T) *StandardRiskEngine {
				return newGate(t, &fakePortfolio{viewErr: errors.New("broker down")}, nil)
			},
			intent:   func() OrderIntent { return buyIntent("000001.SZ", 100, 10) },
			wantGate: GateOrderPortfolio,
		},
		{
			name: "单票权重超限",
			engine: func(t *testing.T) *StandardRiskEngine {
				return newGate(t, &fakePortfolio{view: AccountView{Equity: 1_000_000}}, nil)
			},
			intent:   func() OrderIntent { return buyIntent("000001.SZ", 10_000, 100) },
			wantGate: GateOrderPositionWeight,
		},
		{
			name: "引擎不可用",
			engine: func(t *testing.T) *StandardRiskEngine {
				var nilEngine *StandardRiskEngine
				return nilEngine
			},
			intent:   func() OrderIntent { return buyIntent("000001.SZ", 100, 10) },
			wantGate: GateOrderPolicy,
		},
		{
			name: "治理黑名单",
			engine: func(t *testing.T) *StandardRiskEngine {
				day := func(d int) time.Time { return time.Date(2026, 3, d, 10, 0, 0, 0, time.UTC) }
				list := BlacklistList{ListID: "gov-2026w10", Entries: []BlacklistEntry{
					entry("000001.SZ", day(1), day(1), day(31), BlacklistStatusActive),
				}}
				list, hash := mustBlacklist(t, list)
				return blacklistGate(t, governanceParamsJSON(t, list, hash), &fakeBlacklistReader{list: list})
			},
			intent:   func() OrderIntent { return buyIntent("000001.SZ", 100, 10) },
			wantGate: GateOrderBlacklist,
		},
	}

	registered := registeredGateSet()

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			intent := tc.intent()
			verdict, err := tc.engine(t).CheckOrder(context.Background(), intent)
			require.NoError(t, err)

			assert.Equal(t, intent.DecisionID, verdict.DecisionID,
				"裁决必须回链 OrderIntent.DecisionID（放行也要带，审计要知道这次放行属于哪条决策）")
			assert.Equal(t, tc.allowed, verdict.Allowed)

			if tc.allowed {
				assert.Empty(t, verdict.Gate, "放行且无命中时 Gate 必须为空")
				assert.Empty(t, verdict.Reason, "放行时 Reason 必须为空")
				return
			}

			require.NotEmpty(t, verdict.Reason, "拒绝必须有原因")
			require.NotEmpty(t, verdict.Gate, "拒绝必须点名是哪一道闸门（Gate 不许丢）")
			assert.True(t, registered[verdict.Gate],
				"Gate=%q 不在登记表里（登记常量：%v）", verdict.Gate, RegisteredGates())
			assert.Equal(t, string(tc.wantGate), verdict.Gate)
		})
	}

	// 链上拒绝 → 订单级 Verdict 的转换点：Gate 原样带出，不丢。
	t.Run("闸门链拒绝经 ToOrderVerdict 保留 Gate", func(t *testing.T) {
		decision := OrderChainDecision{
			Allowed: false,
			Gate:    GateBounds,
			Reason:  "risk: 请求杠杆超过硬边界",
		}
		verdict := decision.ToOrderVerdict(testDecisionID)
		assert.False(t, verdict.Allowed)
		assert.Equal(t, string(GateBounds), verdict.Gate, "链上本来就知道是哪道门，转换时不许丢掉")
		assert.Equal(t, decision.Reason, verdict.Reason)
		assert.Equal(t, testDecisionID, verdict.DecisionID)

		pass := OrderChainDecision{Allowed: true}
		allowedVerdict := pass.ToOrderVerdict(testDecisionID)
		assert.True(t, allowedVerdict.Allowed)
		assert.Empty(t, allowedVerdict.Gate, "链上放行且无命中时 Gate 必须为空")
		assert.Equal(t, testDecisionID, allowedVerdict.DecisionID)
	})
}

// TestGateMustBeRegisteredConstant：Verdict.Gate 的合法取值 = 闸门链六道（GateOrderSteps）
// + 订单级常量（checkorder.go）。这里是**精确集合**断言：多登记一个门、少登记一个门
// 都会红 —— 「认不出的门不得跳过得过」同样适用于「认不出的门名不得出现在裁决里」。
func TestGateMustBeRegisteredConstant(t *testing.T) {
	t.Parallel()

	wantOrder := []Gate{
		GateOrderPolicy, GateOrderQuantity, GateOrderBlacklist,
		GateOrderNotTradable, GateOrderPortfolio, GateOrderPositionWeight,
	}

	registered := registeredGateSet()
	if len(registered) != len(GateOrderSteps())+len(wantOrder) {
		t.Errorf("登记闸门数 = %d, want %d（链上 %d + 订单级 %d）：%v",
			len(registered), len(GateOrderSteps())+len(wantOrder),
			len(GateOrderSteps()), len(wantOrder), RegisteredGates())
	}

	// 链上六道：逐个必须在登记表里，且顺序与 GateOrderSteps 一致。
	for i, step := range GateOrderSteps() {
		if got := RegisteredGates()[i]; got != step.Gate {
			t.Errorf("登记表第 %d 项 = %q, want %q（顺序必须取自唯一顺序源）", i, got, step.Gate)
		}
		if !registered[string(step.Gate)] {
			t.Errorf("闸门链的门 %q 不在登记表里", step.Gate)
		}
	}

	// 订单级常量：逐字列举（不遍历生产切片，避免「登记表是自己写的所以永远自洽」）。
	for _, gate := range wantOrder {
		if !registered[string(gate)] {
			t.Errorf("订单级闸门 %q 不在登记表里", gate)
		}
		if strings.TrimSpace(string(gate)) == "" {
			t.Error("订单级闸门常量不得为空（空串是「放行且无命中」的取值）")
		}
	}

	// 反证腿：登记表之外的字符串不合法。
	for _, bogus := range []string{"", "risk", "trailing-stop", "quantity "} {
		if registered[bogus] {
			t.Errorf("%q 不应出现在登记表里", bogus)
		}
	}
}

// TestGateOrderIdentityUnchanged：`GateOrderSteps()` 的顺序与 gate-order 身份
// **逐字**等于 V3 M1 T5 改动前的值。
//
// 为什么必须钉死：T5 只加「裁决携带的身份」，不改「谁先谁后」。顺序一动，所有
// 历史 run 的 `gate_order_hash` 就不再可比（ADR-046 补篇：旧版本拒绝、不兼容）。
// 改顺序时本用例必红 —— 那不是「顺手更新一下字面量」，而是必须同时升
// `GateOrderVersion` 并按不兼容处置。
func TestGateOrderIdentityUnchanged(t *testing.T) {
	t.Parallel()

	// 改动前（V3 M1 T5 之前）的取值，逐字记录。
	const wantVersion = "gate-order-v1"
	const wantHash = "ab3784bab9170f1e56c14838882d22d6289a1eaf9fba889e3442534589bb8328"

	assert.Equal(t, wantVersion, GateOrderVersion, "闸门顺序版本被改了（本任务只加裁决携带的身份）")
	assert.Equal(t, wantHash, GateOrderHash(), "gate_order_hash 变了 ⇒ 顺序或渲染口径被改了")

	// 顺序本身也逐字钉住（category/gate@position），调换任意两道即红。
	wantRender := strings.Join([]string{
		"veto/freshness@0",
		"veto/breaker@1",
		"veto/cooldown@2",
		"clip/turnover@3",
		"clip/bounds@4",
		"clip/liquidity@5",
	}, "\n")
	assert.Equal(t, wantRender, RenderGateOrder(), "GateOrderSteps() 的顺序被改了")
	require.Len(t, GateOrderSteps(), 6, "闸门数量被改了（增删门 = 改顺序语义）")

	// 身份仍是可校验的：记录与当前实现一致 ⇒ 放行；hash 被改一个字 ⇒ 不可比。
	require.NoError(t, RequireGateOrder(wantVersion, wantHash))
	err := RequireGateOrder(wantVersion, strings.Replace(wantHash, "a", "b", 1))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrGateOrderIncomparable))
}

// registeredGateSet 把登记表转成集合（测试内查找用）。
func registeredGateSet() map[string]bool {
	out := make(map[string]bool, len(RegisteredGates()))
	for _, gate := range RegisteredGates() {
		out[string(gate)] = true
	}
	return out
}
