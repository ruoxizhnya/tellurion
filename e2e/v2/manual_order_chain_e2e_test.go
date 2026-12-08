package v2

// V-42.P4 的**会自己叫醒人的判据**：手工单在真实栈上被哪几道门判过。
//
// 2026-12-01 起的事实：硬边界门（V-33）真判（`verdict=adjudicated`、`evaluated=2`）；
// 冷静期门（V-35.P1）接上持久化读面 —— 库里没有 active 冷却记录 ⇒ `pass`（它不依赖
// 权益曲线，clear 是真裁决）；读不到 ⇒ reject，不是 pass。熔断门（V-36）已适用但
// **只裁决接管态** —— 接管态 clear 仍记 `not_evaluated`（阈值触发因无权益观测生产者
// 为不可判），active/不可读才 reject。新鲜度门（V-42.P4 / E-V42-7）的取数口已接线，
// 但阈值是制度参数（不写代码默认值）：没配 ⇒ 不适用并在 reason 点名「阈值未配置」；
// 配了而持仓价无时戳 ⇒ `not_evaluated` 并点名「不可判」。换手门（V-35.P3）的账本读面
// 与惰性开账已接，账户与日度比例同样是部署事实：默认配置未配 ⇒ 不适用并点名「未配置」。
// 流动性门仍缺 ADT 取数口，逐门 `not_evaluated`。
//
// 这条用例的作用**不是**证明系统正确，而是钉住「今天到底几道门在判、判到什么程度」：
//   - 有人再接通一道门（或摘掉熔断接线、或把接管态 clear 记成 pass）⇒ 本条立刻红，
//     逼着人把 P0 单 `CORE-V2-W5-V42-MANUAL-ORDER-SOURCES`、ADR 与 golden 一起改；
//   - 否则「风控悄悄变了、台账还写着旧事实」不会有人发现。
//
// 无栈时的规矩照 `e2e/tests`：明说「未验证」，不假装通过
// （`E2E_REQUIRE_STACK=1` 时则失败，不允许静默跳过）。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// orderChainProbe 是 `/api/execution/orders` 响应里与本判据相关的部分。
//
// 只解需要的字段：链路结论缺了（老镜像）会被判成「未接线」，而不是「通过」。
// gateProbe 是逐门明细里的一行（只解本判据要用的字段）。
type gateProbe struct {
	Gate   string `json:"gate"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// riskChainProbe 是 `risk_chain` 里本判据要用的部分。
type riskChainProbe struct {
	Preset       string      `json:"preset"`
	Verdict      string      `json:"verdict"`
	Summary      string      `json:"summary"`
	Evaluated    int         `json:"evaluated"`
	NotEvaluated int         `json:"not_evaluated"`
	Gates        []gateProbe `json:"gates"`
}

type orderChainProbe struct {
	RiskChain *riskChainProbe `json:"risk_chain"`
}

// checkManualOrderChainAdjudicatedByBounds 是判据本体（纯函数，便于无栈也能验它自己）。
//
// 返回 error 的情形都意味着「事实变了」：没接线、门的数量变了、verdict 与计数矛盾。
func checkManualOrderChainAdjudicatedByBounds(resp orderChainProbe) error {
	if resp.RiskChain == nil {
		return errors.New("响应里没有 risk_chain：服务端没有接线闸门链（或镜像是接线前的），无法判断订单是否经风控裁决")
	}
	if resp.RiskChain.Verdict != "adjudicated" {
		return fmt.Errorf(
			"订单链路的风控事实变了：verdict=%q（evaluated=%d、not_evaluated=%d）。\n"+
				"2026-12-01 起手工单的硬边界门真判，verdict 应为 adjudicated；\n"+
				"若这是「某道门被摘掉」，请同步 P0 单 CORE-V2-W5-V42-MANUAL-ORDER-SOURCES（docs/TASKS.md）与 ADR-046 补篇；\n"+
				"不要为了让这条用例变绿就把断言放宽。",
			resp.RiskChain.Verdict, resp.RiskChain.Evaluated, resp.RiskChain.NotEvaluated)
	}
	if resp.RiskChain.Evaluated != 2 {
		return fmt.Errorf(
			"真判的门数变了：evaluated=%d（今天应为 2 —— 硬边界 + 冷静期）。\n"+
				"熔断门的接管态核查**不算** evaluated：查过一半不得冒充判过（2026-12-01 裁决）。\n"+
				"有人接上了新的闸门（或被摘掉一道）：请同步 P0 单 "+
				"CORE-V2-W5-V42-MANUAL-ORDER-SOURCES、ADR 与 golden，再改本条判据。",
			resp.RiskChain.Evaluated)
	}
	if resp.RiskChain.NotEvaluated != 4 {
		return fmt.Errorf(
			"未评估的门数变了：not_evaluated=%d（今天应为 4 —— 三道不适用 + 熔断「适用但只查到一半」）。\n"+
				"熔断的接管态核查**不改变计数**（仍记 not_evaluated），所以计数不是接线证据；"+
				"冷静期的接线证据是下面那行 reason（读自持久化、结论是 clear）。",
			resp.RiskChain.NotEvaluated)
	}
	breaker := findGate(resp.RiskChain.Gates, "breaker")
	if breaker == nil {
		return errors.New("逐门明细里没有 breaker 行 —— 熔断门被整道摘掉了（摘门不得静默）")
	}
	if breaker.Status != "not_evaluated" {
		return fmt.Errorf(
			"熔断门的状态变了：%q。接管态 clear 只能记 not_evaluated（阈值触发因无权益观测生产者不可判）；"+
				"记成 pass 等于把「查过」冒充成「判过」。reason=%s", breaker.Status, breaker.Reason)
	}
	if !strings.Contains(breaker.Reason, "接管态") || !strings.Contains(breaker.Reason, "阈值触发") {
		return fmt.Errorf(
			"熔断门的 reason 没有同时写清「查过的部分（接管态）」与「没查的部分（阈值触发）」：%q\n"+
				"两句都缺一不可 —— 只写一半会让读者以为整道门都判过了。", breaker.Reason)
	}
	// 新鲜度门（V-42.P4 / E-V42-7）：取数口已接线，但阈值是制度参数（不写代码默认值）。
	// 没配 ⇒ 不声明适用，reason 必须点明「阈值未配置」；配了但持仓价无时戳 ⇒ 记
	// not_evaluated 并点名「不可判」。两种都不许落回「没有行情时戳取数口」那句老话
	// （取数口已经接了，那句话现在是假话）。
	freshness := findGate(resp.RiskChain.Gates, "freshness")
	if freshness == nil {
		return errors.New("逐门明细里没有 freshness 行 —— 新鲜度门被整道摘掉了（摘门不得静默）")
	}
	if freshness.Status != "not_evaluated" {
		return fmt.Errorf(
			"新鲜度门的状态变了：%q。生产今天的两种真实形态都是 not_evaluated（阈值未配置 / 持仓价无时戳）；"+
				"若真判了 pass/reject，evaluated/verdict 会先变红 —— 请同步 P0 单与 ADR，不要放宽断言。reason=%s",
			freshness.Status, freshness.Reason)
	}
	if !strings.Contains(freshness.Reason, "阈值未配置") && !strings.Contains(freshness.Reason, "不可判") {
		return fmt.Errorf(
			"新鲜度门的不适用原因没有点名真实原因：%q\n"+
				"取数口已接线，「没有行情时戳取数口」已经不再成立；必须写清是「阈值未配置」还是「不可判（缺 as-of/日历）」。",
			freshness.Reason)
	}
	// 冷静期门（V-35.P1）：持久化读面已接线。库里没有 active 冷却记录 ⇒ pass（这是
	// 真裁决：状态完全由状态行 + 放行记录决定，不依赖权益曲线）；读不到 ⇒ reject。
	// 退回 not_evaluated 说明读面被摘掉，或者又在拿「没有冷却触发源」冒充不适用。
	cooldown := findGate(resp.RiskChain.Gates, "cooldown")
	if cooldown == nil {
		return errors.New("逐门明细里没有 cooldown 行 —— 冷静期门被整道摘掉了（摘门不得静默）")
	}
	if cooldown.Status != "pass" {
		return fmt.Errorf(
			"冷静期门的状态变了：%q。持久化读面已接线，库中没有 active 冷却记录时必须记 pass"+
				"（冷静期不依赖权益曲线，clear 是真裁决）；记成 not_evaluated 说明读面被摘掉或退回「不适用」。reason=%s",
			cooldown.Status, cooldown.Reason)
	}
	if !strings.Contains(cooldown.Reason, "持久化") && !strings.Contains(cooldown.Reason, "到期") {
		return fmt.Errorf(
			"冷静期门的 reason 没有说清「读的是哪份真相」：%q\n"+
				"必须点名读自持久化状态（或窗口已到期）；只写「没在冷却」等于把「不知道」洗成「没问题」。",
			cooldown.Reason)
	}
	if strings.Contains(cooldown.Reason, "触发源") {
		return fmt.Errorf(
			"冷静期门又退回「没有冷却触发源」那句老话：%q\n"+
				"读面已经接了，那句话现在是假话；要么如实记「库里没有记录」，要么说清读不到。",
			cooldown.Reason)
	}
	// 换手门（V-35.P3）：账本读面（`quant.turnover_day` + `SUM(notional)`）与惰性开账
	// 已接线，但账户与日度比例是**部署事实**（不写代码默认值）。默认配置下没配 ⇒ 门
	// 不声明适用，reason 必须点明「未配置」；退回「没有日度换手记账面」那句老话即红
	// —— 账本已经接了，那句现在是假话。
	turnover := findGate(resp.RiskChain.Gates, "turnover")
	if turnover == nil {
		return errors.New("逐门明细里没有 turnover 行 —— 换手门被整道摘掉了（摘门不得静默）")
	}
	if turnover.Status != "not_evaluated" {
		return fmt.Errorf(
			"换手门的状态变了：%q。默认配置没有 risk.turnover.account_id / daily_fraction，只能是 not_evaluated；"+
				"若真的接上了账本并判了 pass/reject，evaluated/verdict 会先变红 —— 请同步 P0 单与 ADR，不要放宽断言。reason=%s",
			turnover.Status, turnover.Reason)
	}
	if !strings.Contains(turnover.Reason, "未配置") {
		return fmt.Errorf(
			"换手门的不适用原因没有点名真实原因：%q\n"+
				"账本读面与日历已接线，「没有日度换手记账面」已经不再成立；"+
				"必须写清缺的是账户/日度比例（部署事实，不写代码默认值）。", turnover.Reason)
	}
	return nil
}

// findGate 返回逐门明细里的某道门（找不到返回 nil）。
func findGate(gates []gateProbe, name string) *gateProbe {
	for i := range gates {
		if gates[i].Gate == name {
			return &gates[i]
		}
	}
	return nil
}

// TestManualOrderChainAdjudicated_AssertionIsLive 证明判据本身会红（不需要栈）。
func TestManualOrderChainAdjudicated_AssertionIsLive(t *testing.T) {
	t.Parallel()

	today := orderChainProbe{RiskChain: &riskChainProbe{
		Preset: "manual_order", Verdict: "adjudicated", Evaluated: 2, NotEvaluated: 4,
		Gates: []gateProbe{
			{Gate: "breaker", Status: "not_evaluated",
				Reason: "接管态已核查为 clear（持久化真相 quant.risk_breaker_state）；阈值触发因无权益观测生产者为不可判"},
			{Gate: "freshness", Status: "not_evaluated",
				Reason: "新鲜度阈值未配置（risk.freshness.max_trading_age / risk.freshness.max_wall_age）—— 未配置不等于新鲜，本门未评估"},
			{Gate: "cooldown", Status: "pass",
				Reason: "冷静期状态读自持久化（scope=account:default）：库中没有 600000.SH 的冷却记录 —— 未在冷却"},
			{Gate: "bounds", Status: "pass"},
			{Gate: "turnover", Status: "not_evaluated",
				Reason: "换手账未配置（risk.turnover.account_id / risk.turnover.daily_fraction）—— 未配置不等于没有额度限制，本门未评估"},
		},
	}}
	require.NoError(t, checkManualOrderChainAdjudicatedByBounds(today),
		"今天的真实形态（硬边界 + 冷静期真判、熔断只核查接管态）必须是绿的")

	// 下面每个子用例都从「今天的真实形态」拷一份出来改坏一处。
	mutate := func(edit func(*riskChainProbe)) orderChainProbe {
		chain := *today.RiskChain
		chain.Gates = append([]gateProbe(nil), today.RiskChain.Gates...)
		edit(&chain)
		return orderChainProbe{RiskChain: &chain}
	}

	t.Run("又接上一道真判的门 ⇒ 必须红（逼着改台账与 golden）", func(t *testing.T) {
		more := mutate(func(c *riskChainProbe) { c.Evaluated = 3; c.NotEvaluated = 3 })
		err := checkManualOrderChainAdjudicatedByBounds(more)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CORE-V2-W5-V42-MANUAL-ORDER-SOURCES")
	})

	t.Run("熔断门退回「不适用」⇒ 必须红（接线被摘了没人发现）", func(t *testing.T) {
		// 计数不变（退回不适用也仍是 not_evaluated），只有 reason 能区分 —— 这正是
		// 本条判据要钉的地方。
		back := mutate(func(c *riskChainProbe) {
			c.Gates[0] = gateProbe{Gate: "breaker", Status: "not_evaluated",
				Reason: "手工单路径没有权益曲线观测生产者（P0 单）"}
		})
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(back),
			"接管态读面接线后熔断门必须「适用但只查到一半」，退回不适用即红")
	})

	t.Run("熔断门把 clear 记成 pass ⇒ 必须红（查过一半冒充判过）", func(t *testing.T) {
		// 只改熔断门的状态，计数保持今天的值 —— 这样红的原因只能是「记成 pass」。
		lie := mutate(func(c *riskChainProbe) {
			c.Gates[0] = gateProbe{Gate: "breaker", Status: "pass", Reason: "接管态 clear"}
		})
		err := checkManualOrderChainAdjudicatedByBounds(lie)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "pass", "必须点名「记成 pass」这件事")
	})

	t.Run("熔断门 reason 只写一半 ⇒ 必须红", func(t *testing.T) {
		half := mutate(func(c *riskChainProbe) {
			c.Gates[0] = gateProbe{Gate: "breaker", Status: "not_evaluated", Reason: "接管态已核查为 clear"}
		})
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(half))
	})

	t.Run("新鲜度门退回「取数口没接」⇒ 必须红（取数口已接，那句老话现在是假话）", func(t *testing.T) {
		back := mutate(func(c *riskChainProbe) {
			c.Gates[1] = gateProbe{Gate: "freshness", Status: "not_evaluated",
				Reason: "手工单没有预测输入，也没有行情时戳取数口（P0 单）"}
		})
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(back))
	})

	t.Run("新鲜度门记成 pass ⇒ 必须红（不可判冒充判过）", func(t *testing.T) {
		lie := mutate(func(c *riskChainProbe) {
			c.Gates[1] = gateProbe{Gate: "freshness", Status: "pass", Reason: ""}
		})
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(lie))
	})

	t.Run("冷静期门退回「不适用」⇒ 必须红（读面被摘或又在假装不适用）", func(t *testing.T) {
		back := mutate(func(c *riskChainProbe) {
			c.Gates[2] = gateProbe{Gate: "cooldown", Status: "not_evaluated",
				Reason: "手工单没有标的/策略冷却触发源（P0 单）"}
		})
		err := checkManualOrderChainAdjudicatedByBounds(back)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "冷静期")
	})

	t.Run("冷静期门 reason 还是「没有触发源」⇒ 必须红（读面已接，那句老话是假话）", func(t *testing.T) {
		lie := mutate(func(c *riskChainProbe) {
			c.Gates[2] = gateProbe{Gate: "cooldown", Status: "pass",
				Reason: "手工单没有标的/策略冷却触发源"}
		})
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(lie))
	})

	t.Run("冷静期门 pass 但说不出读的是哪份真相 ⇒ 必须红（把不知道洗成没问题）", func(t *testing.T) {
		vague := mutate(func(c *riskChainProbe) {
			c.Gates[2] = gateProbe{Gate: "cooldown", Status: "pass", Reason: "没在冷却"}
		})
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(vague))
	})

	t.Run("换手门退回「没有日度换手记账面」⇒ 必须红（账本已接，那句老话是假话）", func(t *testing.T) {
		back := mutate(func(c *riskChainProbe) {
			c.Gates[4] = gateProbe{Gate: "turnover", Status: "not_evaluated",
				Reason: "手工单路径没有日度换手记账面（P0 单）"}
		})
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(back))
	})

	t.Run("换手门记成 pass ⇒ 必须红（账本没判过，不许冒充判过）", func(t *testing.T) {
		lie := mutate(func(c *riskChainProbe) {
			c.Gates[4] = gateProbe{Gate: "turnover", Status: "pass", Reason: "未超限"}
		})
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(lie))
	})

	t.Run("逐门明细里没有 breaker 行 ⇒ 必须红（摘门不得静默）", func(t *testing.T) {
		gone := mutate(func(c *riskChainProbe) {
			c.Gates = []gateProbe{{Gate: "bounds", Status: "pass"}}
		})
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(gone))
	})

	t.Run("退回零风控（not_adjudicated）⇒ 红（边界门被摘掉）", func(t *testing.T) {
		back := orderChainProbe{}
		back.RiskChain = today.RiskChain
		back.RiskChain.Verdict = "not_adjudicated"
		back.RiskChain.Evaluated = 0
		back.RiskChain.NotEvaluated = 6
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(back))
	})

	t.Run("被拒的订单 ⇒ 红（交易栈上不应出现被拒的单）", func(t *testing.T) {
		rejected := orderChainProbe{}
		rejected.RiskChain = today.RiskChain
		rejected.RiskChain.Verdict = "rejected"
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(rejected))
	})

	t.Run("响应里没有 risk_chain ⇒ 红（不许把「没接线」读成「没问题」）", func(t *testing.T) {
		assert.Error(t, checkManualOrderChainAdjudicatedByBounds(orderChainProbe{}))
	})
}

// TestManualOrderChain_RealStack 在真实栈上下一张手工单，断言今天到底几道门真判：
// 硬边界与冷静期（库里无冷却记录 ⇒ pass），熔断只核查接管态。
//
// 环境规矩（与 `e2e/tests` 一致）：
//   - analysis 不可达 ⇒ 打印「未验证」并 skip；`E2E_REQUIRE_STACK=1` 则失败；
//   - 需要鉴权（401/403）⇒ 未验证（本套件不带 token）；
//   - broker/依赖不可用（503）⇒ 未验证（这条用例本次没有证明订单链结论）。
func TestManualOrderChain_RealStack(t *testing.T) {
	// TP-G0-02（2026-12-09）：活栈用例改为显式 opt-in —— 默认不跑，避免
	// 「结果取决于机器上恰好有个（可能是旧镜像的）栈在听」。要真验，设
	// E2E_REQUIRE_STACK=1 且栈由当前提交构建。
	if os.Getenv("E2E_REQUIRE_STACK") != "1" {
		fmt.Println("e2e/v2: 本用例未验证任何东西 —— 需要 E2E_REQUIRE_STACK=1 且栈由当前提交构建（0 条用例执行）。")
		t.Skip("未验证：需要 E2E_REQUIRE_STACK=1")
	}

	base := os.Getenv("E2E_ANALYSIS_BASE_URL")
	if base == "" {
		base = "http://localhost:8085"
	}
	client := &http.Client{Timeout: 10 * time.Second}

	health, err := client.Get(base + "/healthz")
	if err != nil {
		if os.Getenv("E2E_REQUIRE_STACK") == "1" {
			t.Fatalf("e2e/v2: FAIL — E2E_REQUIRE_STACK=1，但 analysis 不可达（%s）：%v", base, err)
		}
		fmt.Println("e2e/v2: 本用例未验证任何东西 —— analysis 服务不可达（" + base + "），0 条用例执行。")
		t.Skip("未验证：真实栈不可达")
	}
	_ = health.Body.Close()

	body := []byte(`{"decision_id":"0a1b2c3d4e5f60718293a4b5c6d7e8f9","symbol":"600000.SH","side":"long","type":"limit","quantity":100,"price":10.0}`)
	resp, err := client.Post(base+"/api/execution/orders", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	switch resp.StatusCode {
	case http.StatusCreated:
		// 继续断言（下面统一做）。
	case http.StatusUnauthorized, http.StatusForbidden:
		fmt.Println("e2e/v2: 本用例未验证任何东西 —— analysis 要求鉴权，而本套件不带 token（0 条用例执行）。")
		t.Skip("未验证：栈要求鉴权")
	case http.StatusServiceUnavailable:
		fmt.Printf("e2e/v2: 本用例未验证任何东西 —— 依赖不可用（503）：%s\n", truncate(string(raw), 200))
		t.Skip("未验证：broker/风控依赖不可用")
	default:
		t.Fatalf("下单未得到 201（%d）：%s", resp.StatusCode, truncate(string(raw), 400))
	}

	var probe orderChainProbe
	require.NoError(t, json.Unmarshal(raw, &probe), "响应不是 JSON：%s", truncate(string(raw), 400))
	if probe.RiskChain == nil {
		// 栈在跑、单也下了，但响应里没有链结论 ⇒ 部署的是接线前的镜像。
		// 这既不是「通过」也不是「判据失败」：按未验证处理，但必须喊出来；
		// `E2E_REQUIRE_STACK=1`（要求「镜像必须与代码同代」）时直接失败。
		msg := "e2e/v2: 本用例未验证任何东西 —— analysis 返回 201 但没有 risk_chain，" +
			"说明部署镜像早于闸门链接线（0 条判据执行）。请重建并重启 analysis-service 后重跑。"
		if os.Getenv("E2E_REQUIRE_STACK") == "1" {
			t.Fatalf("e2e/v2: FAIL — E2E_REQUIRE_STACK=1，但服务端没有 risk_chain（镜像过期）：%s", msg)
		}
		fmt.Println(msg)
		t.Skip("未验证：部署镜像早于闸门链接线（响应无 risk_chain）")
	}
	assert.NotEmpty(t, probe.RiskChain.Summary, "总体结论必须是一句话，不能只有枚举值")
	assert.Equal(t, "manual_order", probe.RiskChain.Preset)

	// 判据本体：一旦有人接上真判的门，这里会红并点名该改哪张单。
	// 判据本体：一旦门数或结论变了，这里会红并点名该改哪张单。
	assert.NoError(t, checkManualOrderChainAdjudicatedByBounds(probe))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.TrimSpace(s[:n]) + "…"
}
