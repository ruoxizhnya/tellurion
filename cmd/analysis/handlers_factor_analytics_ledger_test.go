package main

// handlers_factor_analytics_ledger_test.go —— 登记驱动计算的判据（I-V13.P3）：
//
//   - 发现面只广告「已登记且已批准」的因子（未登记不可发现、未批准不对外）；
//   - 按名读面把未批准的因子当不存在（404，不泄露 draft 的存在性）；
//   - 计算入口按名解析账本：未登记/未批准一律**整单硬失败**（400），
//     不跳过该因子继续算其它因子，也不回退到内置种子定义；
//   - 默认因子集合 = 账本可发现 ∩ 本计算器口径，交集为空即 422；
//   - 账本未接线/不可读时 503（fail-closed），不拿空账本冒充治理结论。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/internal/factoranalytics"
	"tellurion/pkg/domain"
	"tellurion/pkg/storage"
)

func ledgerWith(regs ...domain.FactorRegistration) *factorLedger {
	return newFactorLedger(&fakeFactorRegistrationLoader{regs: regs})
}

func TestFactorAnalyticsListHidesUnapproved(t *testing.T) {
	store := &fakeFactorAnalyticsStore{summaries: []storage.FactorAnalyticsSummary{
		{FactorName: cdom.FactorMomentum, Observations: 12, StartDate: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), EndDate: time.Date(2026, 2, 5, 0, 0, 0, 0, time.UTC)},
		{FactorName: cdom.FactorValue, Observations: 9, StartDate: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), EndDate: time.Date(2026, 2, 5, 0, 0, 0, 0, time.UTC)},
		{FactorName: cdom.FactorQuality, Observations: 9, StartDate: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), EndDate: time.Date(2026, 2, 5, 0, 0, 0, 0, time.UTC)},
	}}
	r := newFactorAnalyticsRouterWithLedger(store, nil, ledgerWith(
		testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved),
		testFactorRegistration(cdom.FactorValue, domain.RegistrationDraft),
	))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/factor-analytics/factors", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var body struct {
		Factors []factorAnalyticsSummaryResponse `json:"factors"`
		Support []string                         `json:"supported"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))

	require.Len(t, body.Factors, 1, "draft（value）与未登记（quality）的覆盖都不得对外")
	assert.Equal(t, cdom.FactorMomentum, body.Factors[0].FactorName)
	assert.Equal(t, []string{"momentum"}, body.Support,
		"supported 只能是「本计算器口径 ∩ 账本已批准」")
}

func TestFactorAnalyticsNamedReadHidesUnapproved(t *testing.T) {
	store := &fakeFactorAnalyticsStore{}
	r := newFactorAnalyticsRouterWithLedger(store, nil, ledgerWith(
		testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved),
		testFactorRegistration(cdom.FactorValue, domain.RegistrationDraft),
	))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
		"/api/factor-analytics/factors/value/ic?start=2026-01-01&end=2026-02-01", nil))
	assert.Equal(t, http.StatusNotFound, w.Code,
		"未批准的因子对外按不存在处理（不泄露 draft 的存在性）")

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
		"/api/factor-analytics/factors/momentum/ic?start=2026-01-01&end=2026-02-01", nil))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

func TestFactorAnalyticsComputeRejectsDraftHard(t *testing.T) {
	store := &fakeFactorAnalyticsStore{}
	computer := factoranalytics.NewComputer(fakeAnalyticsBars{}, nil, nil)
	r := newFactorAnalyticsRouterWithLedger(store, computer, ledgerWith(
		testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved),
		testFactorRegistration(cdom.FactorValue, domain.RegistrationDraft),
	))

	body := `{"start":"2026-01-26","end":"2026-03-05","factors":["momentum","value"],"min_cross_section":20}`
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/factor-analytics/compute", strings.NewReader(body)))

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "value")
	assert.Contains(t, w.Body.String(), string(domain.RegistrationDraft),
		"拒绝理由必须点名 draft 状态，而不是含糊的 400")
	assert.NotContains(t, w.Body.String(), "factor_returns",
		"草稿因子必须让整单失败 —— 不许跳过它继续算 momentum")
}

func TestFactorAnalyticsComputeRejectsUnregistered(t *testing.T) {
	computer := factoranalytics.NewComputer(fakeAnalyticsBars{}, nil, nil)
	r := newFactorAnalyticsRouterWithLedger(&fakeFactorAnalyticsStore{}, computer, ledgerWith())

	body := `{"start":"2026-01-26","end":"2026-03-05","factors":["momentum"],"min_cross_section":20}`
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/factor-analytics/compute", strings.NewReader(body)))

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "not registered",
		"未登记的名字不得拿内置种子顶上（未登记不可发现）")
}

func TestFactorAnalyticsComputeDefaultUsesApprovedOnly(t *testing.T) {
	computer := factoranalytics.NewComputer(fakeAnalyticsBars{}, nil, nil)
	r := newFactorAnalyticsRouterWithLedger(&fakeFactorAnalyticsStore{}, computer, ledgerWith(
		testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved),
	))

	body := `{"start":"2026-01-26","end":"2026-03-05","min_cross_section":20}`
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/factor-analytics/compute", strings.NewReader(body)))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		FactorCount    int `json:"factor_count"`
		RebalanceDates int `json:"rebalance_dates"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, 1, resp.FactorCount,
		"不带 factors 时默认集合只能是账本可发现的 momentum，不能回落到硬编码三条")
	assert.Greater(t, resp.RebalanceDates, 0)
}

func TestFactorAnalyticsComputeDefaultRejectsEmptyLedger(t *testing.T) {
	computer := factoranalytics.NewComputer(fakeAnalyticsBars{}, nil, nil)

	cases := []struct {
		name string
		regs []domain.FactorRegistration
		want string
	}{
		{
			name: "全新空库（一条登记都没有）",
			want: "尚未登记任何因子",
		},
		{
			name: "登记存在但都未签核",
			regs: []domain.FactorRegistration{testFactorRegistration(cdom.FactorMomentum, domain.RegistrationDraft)},
			want: "没有任何已批准",
		},
		{
			name: "已批准的名字不在本计算器口径内",
			regs: []domain.FactorRegistration{testFactorRegistration(cdom.FactorSize, domain.RegistrationApproved)},
			want: "不在本计算器口径",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newFactorAnalyticsRouterWithLedger(&fakeFactorAnalyticsStore{}, computer, ledgerWith(tc.regs...))
			body := `{"start":"2026-01-26","end":"2026-03-05","min_cross_section":20}`
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/factor-analytics/compute", strings.NewReader(body)))

			require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
			var resp struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Equal(t, "factor_not_ready", resp.Code,
				"422 必须是稳定错误码，前端不能把它当通用错误")
			assert.Contains(t, resp.Error, tc.want)
		})
	}
}

func TestFactorAnalyticsRequiresLedgerWiring(t *testing.T) {
	computer := factoranalytics.NewComputer(fakeAnalyticsBars{}, nil, nil)
	r := newFactorAnalyticsRouterWithLedger(&fakeFactorAnalyticsStore{}, computer, nil)

	cases := []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/factor-analytics/factors", ""},
		{http.MethodGet, "/api/factor-analytics/factors/momentum/ic?start=2026-01-01&end=2026-02-01", ""},
		{http.MethodPost, "/api/factor-analytics/compute", `{"start":"2026-01-26","end":"2026-03-05"}`},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		assert.Equal(t, http.StatusServiceUnavailable, w.Code,
			"%s %s：未接账本必须 503（fail-closed）", tc.method, tc.path)
	}
}
