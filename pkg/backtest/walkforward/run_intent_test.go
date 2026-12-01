package walkforward

// CORE-V2-OOS-GAP-ZERO-DIRECT-CALL 的判据。
//
// 两条腿，分别钉住「零的两种语义」：
//   - 证据路径：gap=0（未配置或显式 0）声明为样本外证据 ⇒ 必须报错，且理由
//     要点名 purge_days/embargo_days 并说明不代填默认 gap；
//   - 运行路径：研究批不签发样本外结论时，未配置隔离带仍能跑出报告。
//
// 另外钉住「不表态的直调」：RunIntent 零值必须在取数前就失败 —— 正是它让
// 「绕过两条 HTTP 入口自建请求」不再能悄悄拿到一份没有隔离带的报告。

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func intentTestEngine() *WalkForwardEngine {
	days := purgeTestDays(400)
	wf := NewWalkForwardEngine(func() (contracts.EngineRunner, error) {
		return &lockFakeRunner{}, nil
	}, zerolog.Nop())
	wf.SetTradingDaysSource(func(_ context.Context, _, _ time.Time) ([]time.Time, error) {
		return days, nil
	})
	return wf
}

func intentTestRequest() WalkForwardRequest {
	return WalkForwardRequest{
		Strategy:          "momentum",
		StockPool:         []string{"600000.SH"},
		StartDate:         "2020-01-01",
		EndDate:           "2022-12-31",
		InitialCapital:    1_000_000,
		WalkForwardParams: purgeTestParams(),
	}
}

// TestRunWalkForwardRequiresExplicitIntent 钉住「不表态 = 拒」：
// 这正是直调路径绕过 HTTP 两道闸后仍能跑出 gap=0 报告的入口。
func TestRunWalkForwardRequiresExplicitIntent(t *testing.T) {
	t.Parallel()

	_, err := intentTestEngine().RunWalkForward(context.Background(), RunIntent{}, intentTestRequest())
	require.Error(t, err, "不表态的运行口径必须被拒，不得默认成研究批或证据批")
	assert.Contains(t, err.Error(), "必须显式声明", "错误必须说清缺的是口径表态，实际：%v", err)
	assert.Contains(t, err.Error(), "ResearchRun()", "错误必须给出两条合法路径之一，实际：%v", err)
	assert.Contains(t, err.Error(), "OOSevidenceRun()", "错误必须给出两条合法路径之一，实际：%v", err)
}

// TestOOSevidenceRunRejectsZeroGap 钉住「证据路径的 gap=0 必然报错」。
func TestOOSevidenceRunRejectsZeroGap(t *testing.T) {
	t.Parallel()

	t.Run("未配置隔离带", func(t *testing.T) {
		t.Parallel()
		req := intentTestRequest()
		_, err := intentTestEngine().RunWalkForward(context.Background(), OOSevidenceRun(), req)
		require.Error(t, err, "证据批未配置隔离带必须拒")
		assert.Contains(t, err.Error(), "purge_days", "必须点名 purge_days，实际：%v", err)
		assert.Contains(t, err.Error(), "embargo_days", "必须点名 embargo_days，实际：%v", err)
		assert.Contains(t, err.Error(), "不代填默认", "必须说清不代填默认 gap，实际：%v", err)
	})

	t.Run("显式两项皆 0", func(t *testing.T) {
		t.Parallel()
		req := intentTestRequest()
		req.PurgeEmbargo = &PurgeEmbargoSpec{PurgeDays: 0, EmbargoDays: 0}
		_, err := intentTestEngine().RunWalkForward(context.Background(), OOSevidenceRun(), req)
		require.Error(t, err, "证据批 gap=0 必须拒")
		assert.Contains(t, err.Error(), "gap=0", "必须点名 gap=0，实际：%v", err)
		assert.Contains(t, err.Error(), "purge_days=0", "必须点名生效值，实际：%v", err)
	})
}

// TestResearchRunStillRunsWithoutGap 钉住另一侧：研究批（不签发样本外结论）
// 在未配置隔离带时仍能跑 —— 历史相邻切分是正当用法，不能被这条闸误伤。
func TestResearchRunStillRunsWithoutGap(t *testing.T) {
	t.Parallel()

	report, err := intentTestEngine().RunWalkForward(context.Background(), ResearchRun(), intentTestRequest())
	require.NoError(t, err, "研究批未配置隔离带必须仍能运行")
	require.NotNil(t, report)
	assert.NotEmpty(t, report.Windows, "研究批必须真的跑出折，而不是空报告")
}

// TestResearchRunStillRejectsExplicitZeroGap 钉住「不代填默认」的另一面：
// 研究批允许「未配置」，但不接受「配了却是 0」——那等于把「我要隔离」写成
// 「我不要隔离」，静默接受会让报告声称有隔离带而实际没有。
func TestResearchRunStillRejectsExplicitZeroGap(t *testing.T) {
	t.Parallel()

	req := intentTestRequest()
	req.PurgeEmbargo = &PurgeEmbargoSpec{}
	_, err := intentTestEngine().RunWalkForward(context.Background(), ResearchRun(), req)
	require.Error(t, err, "显式全零隔离带在研究批里同样是配置错误")
	assert.Contains(t, err.Error(), "隔离带配置非法", "理由仍是配置非法，而不是口径错误，实际：%v", err)
}

// TestRunIntentIsNotConstructibleByZeroValue 钉住类型层的「不可表达」：
// 零值不是一个合法口径，也不存在默认成某一边的编码空间。
func TestRunIntentIsNotConstructibleByZeroValue(t *testing.T) {
	t.Parallel()

	if got := (RunIntent{}).String(); got != "unstated" {
		t.Errorf("零值必须显式呈现为 unstated，得到 %q（若打印成 research/oos_evidence 就是静默默认）", got)
	}
	if (RunIntent{}).Evidence() {
		t.Error("零值不得被读成证据批")
	}
	if err := (RunIntent{}).validate(nil); err == nil {
		t.Error("零值 validate 必须报错")
	}
	if !OOSevidenceRun().Evidence() || ResearchRun().Evidence() {
		t.Error("两个构造函数必须给出相反的证据口径")
	}
	if got := OOSevidenceRun().String(); got != "oos_evidence" {
		t.Errorf("OOSevidenceRun().String() = %q", got)
	}
	if got := ResearchRun().String(); got != "research" {
		t.Errorf("ResearchRun().String() = %q", got)
	}
}
