package main

// V-42.P4 的 HTTP 端到端判据：闸门链必须从 HTTP 入口被**真的走到**，
// 且手工单没有输入腿的闸门必须报第三态（not_evaluated），不得渲染成通过。
//
// 判据（2026-12-01 裁决）：
//   - 把任一道未评估闸门显示成 `pass` ⇒ 本文件必红；
//   - 把某道闸门从适用集里悄悄删掉 ⇒ `pkg/risk` 的 `TestGatePresetGolden` 必红
//     （删门要在 ADR 里留台账，不能靠改数组）。

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/risk"
)

// zeroAsOfQuoteReader 模拟生产今天的取数口：持仓行给得出价格，给不出时戳。
type zeroAsOfQuoteReader struct{}

func (zeroAsOfQuoteReader) ReferenceQuote(context.Context, string, time.Time) (risk.ReferenceQuote, error) {
	return risk.ReferenceQuote{Price: 10, Source: risk.SourceBrokerPosition}, nil
}

// todayCalendar 是交易日历替身：只回答「今天交易」（用例只验「不可判」腿，
// 该腿在查日历之前就返回，替身只为满足装配校验）。
type todayCalendar struct{}

func (todayCalendar) GetTradingDays(context.Context, time.Time, time.Time) ([]time.Time, error) {
	now := time.Now().In(risk.MarketLocation())
	return []time.Time{now}, nil
}

// TestExecution_FreshnessGateUndecidableIsNotPass：接上取数口但取不到 as-of 时，
// HTTP 响应里的新鲜度门必须是 not_evaluated，且 evaluated 计数不含它 ——
// 「不可判」不得被渲染成 pass，也不得被算成「判过」。
func TestExecution_FreshnessGateUndecidableIsNotPass(t *testing.T) {
	t.Parallel()

	bounds, err := risk.ManualOrderBounds(risk.BuiltinPolicy())
	require.NoError(t, err)
	freshness := &risk.SessionFreshnessConfig{
		MaxTradingAge: 30 * time.Minute,
		MaxWallAge:    8 * time.Hour,
		Calendar:      todayCalendar{},
		Sessions:      risk.DefaultSessions(),
		Location:      risk.MarketLocation(),
	}
	preset, err := risk.ManualOrderPresetWith(risk.GateFreshness)
	require.NoError(t, err)
	chain, err := risk.NewOrderChain(risk.OrderChainConfig{
		Bounds:           bounds,
		SessionFreshness: freshness,
		Presets:          []risk.GatePreset{preset},
	})
	require.NoError(t, err)

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "",
		WithExecutionRiskGate(newTestRiskGate(t)),
		WithExecutionReferenceQuote(zeroAsOfQuoteReader{}),
		WithExecutionOrderChain(chain))

	w := postOrderBody(t, h, `{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	var resp struct {
		RiskChain struct {
			Evaluated    int `json:"evaluated"`
			NotEvaluated int `json:"not_evaluated"`
			Gates        []struct {
				Gate   string `json:"gate"`
				Status string `json:"status"`
				Reason string `json:"reason"`
			} `json:"gates"`
		} `json:"risk_chain"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

	var freshnessGate *struct {
		Gate   string `json:"gate"`
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	for i := range resp.RiskChain.Gates {
		if resp.RiskChain.Gates[i].Gate == string(risk.GateFreshness) {
			freshnessGate = &resp.RiskChain.Gates[i]
		}
	}
	require.NotNil(t, freshnessGate, "新鲜度门必须出现在逐门明细里（接上了就不许消失）")
	assert.Equal(t, string(risk.GateStatusNotEvaluated), freshnessGate.Status,
		"取不到 as-of 记 pass = 把「不知道」洗成「没问题」")
	assert.Contains(t, freshnessGate.Reason, "持仓无时戳")
	assert.Equal(t, 1, resp.RiskChain.Evaluated, "不可判的新鲜度不得被算进 evaluated")
}

// TestCountGateAssessments 钉死「未评估不得被算成已评估」。
//
// 判据（独立复核 Q5）：空 status 若落进 else 分支会产出
// `evaluated=6` 与 `verdict=not_adjudicated` 同时存在的自相矛盾响应。
func TestCountGateAssessments(t *testing.T) {
	t.Parallel()

	t.Run("空 status ⇒ 报错，绝不计入已评估", func(t *testing.T) {
		evaluated, notEvaluated, err := countGateAssessments([]risk.GateAssessment{
			{Gate: risk.GateFreshness, Status: risk.GateStatusNotEvaluated},
			{Gate: risk.GateBreaker, Status: ""},
		})
		require.Error(t, err)
		assert.Zero(t, evaluated, "未知状态不得被算成「已评估」")
		assert.Zero(t, notEvaluated, "未知状态也不得被算成「未评估」—— 它是第三态里的错误态")
	})

	t.Run("词表外状态 ⇒ 报错", func(t *testing.T) {
		_, _, err := countGateAssessments([]risk.GateAssessment{
			{Gate: risk.GateBounds, Status: risk.GateStatus("skipped")},
		})
		assert.Error(t, err)
	})

	t.Run("三态正常计数", func(t *testing.T) {
		evaluated, notEvaluated, err := countGateAssessments([]risk.GateAssessment{
			{Gate: risk.GateFreshness, Status: risk.GateStatusPass},
			{Gate: risk.GateBreaker, Status: risk.GateStatusNotEvaluated},
			{Gate: risk.GateBounds, Status: risk.GateStatusReject},
		})
		require.NoError(t, err)
		assert.Equal(t, 2, evaluated)
		assert.Equal(t, 1, notEvaluated)
	})
}

// stubOrderChain 返回固定裁决，用来把「入口 → 503」这条映射路径验到。
type stubOrderChain struct {
	decision risk.OrderChainDecision
	err      error
}

func (s stubOrderChain) EvaluateContext(context.Context, risk.OrderChainRequest) (risk.OrderChainDecision, error) {
	return s.decision, s.err
}

// TestExecution_UnknownGateStatusIs503：词表外状态经 createOrder 必须映射成 503，
// 且 broker 一次都不许被调 —— 响应不产出，因为「未知状态」既不是已评估也不是未评估。
func TestExecution_UnknownGateStatusIs503(t *testing.T) {
	t.Parallel()

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "",
		WithExecutionRiskGate(newTestRiskGate(t)),
		WithExecutionOrderChain(stubOrderChain{decision: risk.OrderChainDecision{
			Allowed:          true,
			Preset:           risk.SourceManualOrder,
			GateOrderVersion: risk.GateOrderVersion,
			GateOrderHash:    risk.GateOrderHash(),
			Gates: []risk.GateAssessment{
				{Gate: risk.GateFreshness, Class: risk.GateClassVeto, Position: 0, Status: ""},
			},
		}}))

	w := postOrderBody(t, h, `{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`)
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Equal(t, 0, trader.calls(), "状态词表坏了就不许报送，也不许回一个可能被读成「已裁决」的响应")
	assert.NotContains(t, w.Body.String(), `"verdict"`, "503 不得携带链结论")
}

// TestExecution_OrderChainReachedFromHTTP：合规订单经 HTTP 打到链上，响应逐门给出状态。
func TestExecution_OrderChainReachedFromHTTP(t *testing.T) {
	t.Parallel()

	bounds, err := risk.ManualOrderBounds(risk.BuiltinPolicy())
	require.NoError(t, err)
	chain, err := risk.NewOrderChain(risk.OrderChainConfig{Bounds: bounds})
	require.NoError(t, err, "手工单只需要硬边界门的配置（其余五道不适用）")

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "",
		WithExecutionRiskGate(newTestRiskGate(t)),
		WithExecutionOrderChain(chain))

	w := postOrderBody(t, h, `{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, 1, trader.calls(), "硬边界门通过后不得拦单")

	var resp struct {
		RiskChain *struct {
			Preset           string `json:"preset"`
			Verdict          string `json:"verdict"`
			Summary          string `json:"summary"`
			GateOrderVersion string `json:"gate_order_version"`
			GateOrderHash    string `json:"gate_order_hash"`
			Evaluated        int    `json:"evaluated"`
			NotEvaluated     int    `json:"not_evaluated"`
			Gates            []struct {
				Gate   string `json:"gate"`
				Class  string `json:"class"`
				Status string `json:"status"`
				Reason string `json:"reason"`
			} `json:"gates"`
		} `json:"risk_chain"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotNil(t, resp.RiskChain, "接线后响应必须带链结论（没有它就只能靠猜）")

	// 总体结论：硬边界真判过 ⇒ adjudicated；其余五道仍必须逐门写清「没评估」。
	assert.Equal(t, string(risk.ChainVerdictAdjudicated), resp.RiskChain.Verdict,
		"有一道门真判过且通过，总体结论必须是 adjudicated")
	assert.NotContains(t, resp.RiskChain.Summary, "未经任何风控闸门裁决")

	assert.Equal(t, string(risk.SourceManualOrder), resp.RiskChain.Preset)
	assert.Equal(t, risk.GateOrderVersion, resp.RiskChain.GateOrderVersion,
		"顺序身份必须可回查（与 provenance 同源）")
	assert.Equal(t, risk.GateOrderHash(), resp.RiskChain.GateOrderHash)
	assert.Equal(t, 1, resp.RiskChain.Evaluated, "今天恰好一道门真判（硬边界）")
	assert.Equal(t, len(risk.GateOrderSteps())-1, resp.RiskChain.NotEvaluated)
	require.Len(t, resp.RiskChain.Gates, len(risk.GateOrderSteps()))

	for i, step := range risk.GateOrderSteps() {
		got := resp.RiskChain.Gates[i]
		assert.Equal(t, string(step.Gate), got.Gate, "第 %d 道门与唯一顺序源不一致", i)
		assert.Equal(t, string(step.Class), got.Class)
		if step.Gate == risk.GateBounds {
			assert.Equal(t, string(risk.GateStatusPass), got.Status,
				"硬边界门在手工单下必须真判（权重上限 + 结构性杠杆 1）")
			continue
		}
		assert.Equal(t, string(risk.GateStatusNotEvaluated), got.Status,
			"%s 在手工单下没有输入腿，不得显示成 pass", got.Gate)
		assert.NotEqual(t, "pass", got.Status)
		assert.NotEmpty(t, got.Reason, "%s 必须写清为什么没评估", got.Gate)
	}
}

// TestExecution_NoChainKeepsLegacyShape：未接线时响应形状不变（不破坏老客户端）。
func TestExecution_NoChainKeepsLegacyShape(t *testing.T) {
	t.Parallel()

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "",
		WithExecutionRiskGate(newTestRiskGate(t)))

	w := postOrderBody(t, h, `{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":100,"price":10}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "risk_chain", "未接线时不得凭空多出链结论（那会是假绿）")
	assert.Equal(t, 1, trader.calls())
}

// TestExecution_ChainRejectionNeverReachesBroker：链上将来接上适用闸门后，
// 拒绝必须先于 broker（这里用 CheckOrder 的拒绝证明「闸门在报送之前」这条顺序没变）。
func TestExecution_CheckOrderStillPrecedesChain(t *testing.T) {
	t.Parallel()

	chain, err := risk.NewOrderChain(risk.OrderChainConfig{})
	require.NoError(t, err)

	trader := &countingTrader{}
	h := NewExecutionHandler(trader, zerolog.Nop(), "",
		WithExecutionRiskGate(newTestRiskGate(t)),
		WithExecutionOrderChain(chain))

	// 150 股非整手 ⇒ CheckOrder 在链之前拒；链结论不必出现。
	w := postOrderBody(t, h, `{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"000001.SZ","side":"long","type":"limit","quantity":150,"price":10}`)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"rule":"quantity"`)
	assert.NotContains(t, w.Body.String(), "gate_order_version",
		"订单级硬规则先拒，整链不必空跑")
	assert.Equal(t, 0, trader.calls())
}
