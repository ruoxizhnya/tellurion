package v2

// V-42.P4 的**会自己叫醒人的判据**：手工单在真实栈上是否仍是「零风控」。
//
// 这条用例今天的作用**不是**证明系统正确，而是钉住一个事实：唯一的生产订单入口
// 目前没有任何一道风控闸门真的在判（`verdict=not_adjudicated`、`evaluated=0`）。
//
// 等哪天有人接上一道真判的门，`verdict` 会变成 `adjudicated`（或 `rejected`），
// 这条用例立刻红 —— 逼着人把 P0 单 `CORE-V2-W5-V42-MANUAL-ORDER-SOURCES` 与台账
// 一起改掉。否则「零风控」会被悄悄修好、而台账还写着它。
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
type orderChainProbe struct {
	RiskChain *struct {
		Preset       string `json:"preset"`
		Verdict      string `json:"verdict"`
		Summary      string `json:"summary"`
		Evaluated    int    `json:"evaluated"`
		NotEvaluated int    `json:"not_evaluated"`
	} `json:"risk_chain"`
}

// checkManualOrderChainStillUnadjudicated 是判据本体（纯函数，便于无栈也能验它自己）。
//
// 返回 error 的三种情形都意味着「事实变了」：没接线、已有门在判、逐门计数被改。
func checkManualOrderChainStillUnadjudicated(resp orderChainProbe) error {
	if resp.RiskChain == nil {
		return errors.New("响应里没有 risk_chain：服务端没有接线闸门链（或镜像是接线前的），无法判断订单是否经风控裁决")
	}
	if resp.RiskChain.Verdict != "not_adjudicated" {
		return fmt.Errorf(
			"订单链路的风控事实已经变了：verdict=%q（evaluated=%d、not_evaluated=%d）。\n"+
				"这通常意味着有人接上了一道真判的闸门 —— 请同步改掉 P0 单 "+
				"CORE-V2-W5-V42-MANUAL-ORDER-SOURCES（docs/TASKS.md）与 ADR-046 补篇，再改本条判据；\n"+
				"不要为了让这条用例变绿就把断言放宽（那样「零风控」会被悄悄修好、台账还写着它）。",
			resp.RiskChain.Verdict, resp.RiskChain.Evaluated, resp.RiskChain.NotEvaluated)
	}
	if resp.RiskChain.Evaluated != 0 {
		return fmt.Errorf("verdict 说没有裁决，但 evaluated=%d —— 计数与结论矛盾，说明状态渲染坏了",
			resp.RiskChain.Evaluated)
	}
	return nil
}

// TestManualOrderChainStillUnadjudicated_AssertionIsLive 证明判据本身会红（不需要栈）。
//
// 判据对判据：把 `checkManualOrderChainStillUnadjudicated` 里的 verdict 断言删掉、
// 或改成认 `adjudicated`，下面的「已裁决」用例就不再报错 ⇒ 本用例红。
func TestManualOrderChainStillUnadjudicated_AssertionIsLive(t *testing.T) {
	t.Parallel()

	notAdjudicated := orderChainProbe{}
	notAdjudicated.RiskChain = &struct {
		Preset       string `json:"preset"`
		Verdict      string `json:"verdict"`
		Summary      string `json:"summary"`
		Evaluated    int    `json:"evaluated"`
		NotEvaluated int    `json:"not_evaluated"`
	}{Preset: "manual_order", Verdict: "not_adjudicated", Evaluated: 0, NotEvaluated: 6}
	require.NoError(t, checkManualOrderChainStillUnadjudicated(notAdjudicated),
		"今天的真实形态（未接线）必须被认作「未裁决」而不是失败")

	t.Run("已经有一道门在判 ⇒ 必须红（逼着改 P0 与台账）", func(t *testing.T) {
		adjudicated := orderChainProbe{}
		adjudicated.RiskChain = notAdjudicated.RiskChain
		adjudicated.RiskChain.Verdict = "adjudicated"
		adjudicated.RiskChain.Evaluated = 1
		err := checkManualOrderChainStillUnadjudicated(adjudicated)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CORE-V2-W5-V42-MANUAL-ORDER-SOURCES")
	})

	t.Run("被拒的订单也不符合「零风控」事实 ⇒ 红", func(t *testing.T) {
		rejected := orderChainProbe{}
		rejected.RiskChain = notAdjudicated.RiskChain
		rejected.RiskChain.Verdict = "rejected"
		assert.Error(t, checkManualOrderChainStillUnadjudicated(rejected))
	})

	t.Run("verdict 说未裁决但计数不为 0 ⇒ 红（结论与计数不得矛盾）", func(t *testing.T) {
		inconsistent := orderChainProbe{}
		inconsistent.RiskChain = notAdjudicated.RiskChain
		inconsistent.RiskChain.Evaluated = 2
		assert.Error(t, checkManualOrderChainStillUnadjudicated(inconsistent))
	})

	t.Run("响应里没有 risk_chain ⇒ 红（不许把「没接线」读成「没问题」）", func(t *testing.T) {
		assert.Error(t, checkManualOrderChainStillUnadjudicated(orderChainProbe{}))
	})
}

// TestManualOrderChain_RealStack 在真实栈上下一张手工单，断言它仍未被任何闸门裁决。
//
// 环境规矩（与 `e2e/tests` 一致）：
//   - analysis 不可达 ⇒ 打印「未验证」并 skip；`E2E_REQUIRE_STACK=1` 则失败；
//   - 需要鉴权（401/403）⇒ 未验证（本套件不带 token）；
//   - broker/依赖不可用（503）⇒ 未验证（这条用例本次没有证明订单链结论）。
func TestManualOrderChain_RealStack(t *testing.T) {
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

	body := []byte(`{"symbol":"600000.SH","side":"long","type":"limit","quantity":100,"price":10.0}`)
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
	assert.NoError(t, checkManualOrderChainStillUnadjudicated(probe))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.TrimSpace(s[:n]) + "…"
}
