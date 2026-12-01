package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
	"tellurion/pkg/risk"
	"tellurion/pkg/router"
)

type stubRouterEngine struct {
	got      router.DecideRequest
	decision router.Decision
	err      error
}

func (s *stubRouterEngine) Decide(req router.DecideRequest) (router.Decision, error) {
	s.got = req
	return s.decision, s.err
}

type stubOHLCVStore struct {
	rows []domain.OHLCV
	err  error
}

func (s stubOHLCVStore) GetOHLCV(_ context.Context, _ string, _, _ time.Time) ([]domain.OHLCV, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.rows, nil
}

func trendBars(n int) []domain.OHLCV {
	rows := make([]domain.OHLCV, 0, n)
	start := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
	price := 100.0
	for i := 0; i < n; i++ {
		price *= 1.001
		rows = append(rows, domain.OHLCV{
			Symbol: "600000.SH",
			Date:   start.AddDate(0, 0, i),
			Open:   price * 0.999,
			High:   price * 1.002,
			Low:    price * 0.998,
			Close:  price,
			Volume: 1_000_000,
		})
	}
	return rows
}

func routerDecisionHandler(t *testing.T, engine routerDecisionEngine, store riskOHLCVStore) (*RiskHandler, *risk.RiskManager) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	manager, err := risk.NewRiskManager(risk.DefaultRiskManagerConfig(), zerolog.Nop())
	require.NoError(t, err)
	handler := NewRiskHandler(manager, zerolog.Nop())
	if store != nil {
		handler.WithOHLCVStore(store)
	}
	if engine != nil {
		handler.WithRouterEngine(engine)
	}
	return handler, manager
}

func postRouterDecision(t *testing.T, handler *RiskHandler, body string) *httptest.ResponseRecorder {
	t.Helper()
	engine := gin.New()
	handler.RegisterRoutes(engine)
	req := httptest.NewRequest(http.MethodPost, "/api/risk/router_decision", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	return recorder
}

func TestRouterDecisionUsesServerSideState(t *testing.T) {
	rows := trendBars(200)
	engineStub := &stubRouterEngine{}
	handler, manager := routerDecisionHandler(t, engineStub, stubOHLCVStore{rows: rows})

	regime, err := manager.DetectRegime(context.Background(), rows)
	require.NoError(t, err)
	wantState := regime.Trend + "|" + regime.Volatility
	engineStub.decision = router.Decision{
		State:    wantState,
		Enabled:  false,
		Blockers: []string{"parameter_pack: 未装配参数包目录"},
	}

	body := `{"symbol":"600000.SH","start_date":"2025-01-01","end_date":"2025-12-31","budget":1000,"tick":1}`
	recorder := postRouterDecision(t, handler, body)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	if engineStub.got.State != wantState {
		t.Fatalf("决策引擎收到的状态应为服务端判定结果 %q，得到 %q", wantState, engineStub.got.State)
	}
	if engineStub.got.Budget != 1000 || engineStub.got.Tick != 1 {
		t.Fatalf("预算/步长未透传: %+v", engineStub.got)
	}

	var payload struct {
		Symbol string          `json:"symbol"`
		Regime map[string]any  `json:"regime"`
		Router router.Decision `json:"router"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payload))
	if payload.Symbol != "600000.SH" {
		t.Fatalf("symbol 透传失败: %q", payload.Symbol)
	}
	if payload.Router.Enabled {
		t.Fatal("stub 返回 enabled=false，响应不得把它改成启用")
	}
	if len(payload.Router.Allocations) != 0 {
		t.Fatalf("未启用时不得返回分配: %v", payload.Router.Allocations)
	}
}

func TestRouterDecisionFailClosedShapes(t *testing.T) {
	validBody := `{"symbol":"600000.SH","start_date":"2025-01-01","end_date":"2025-12-31","budget":1000,"tick":1}`
	rows := trendBars(200)

	cases := []struct {
		name   string
		engine routerDecisionEngine
		store  riskOHLCVStore
		body   string
		want   int
	}{
		{
			name:  "model not configured",
			store: stubOHLCVStore{rows: rows},
			body:  validBody,
			want:  http.StatusServiceUnavailable,
		},
		{
			name:   "ohlcv not wired",
			engine: &stubRouterEngine{},
			body:   validBody,
			want:   http.StatusServiceUnavailable,
		},
		{
			name:   "no rows",
			engine: &stubRouterEngine{},
			store:  stubOHLCVStore{},
			body:   validBody,
			want:   http.StatusNotFound,
		},
		{
			name:   "state not covered",
			engine: &stubRouterEngine{err: router.ErrUnknownState},
			store:  stubOHLCVStore{rows: rows},
			body:   validBody,
			want:   http.StatusUnprocessableEntity,
		},
		{
			name:   "invalid budget",
			engine: &stubRouterEngine{err: router.ErrInvalidBudget},
			store:  stubOHLCVStore{rows: rows},
			body:   validBody,
			want:   http.StatusBadRequest,
		},
		{
			name:   "model became unavailable",
			engine: &stubRouterEngine{err: router.ErrModelNotConfigured},
			store:  stubOHLCVStore{rows: rows},
			body:   validBody,
			want:   http.StatusServiceUnavailable,
		},
		{
			name:   "bad date",
			engine: &stubRouterEngine{},
			store:  stubOHLCVStore{rows: rows},
			body:   `{"symbol":"600000.SH","start_date":"2025/01/01","end_date":"2025-12-31","budget":1000,"tick":1}`,
			want:   http.StatusBadRequest,
		},
		{
			name:   "start after end",
			engine: &stubRouterEngine{},
			store:  stubOHLCVStore{rows: rows},
			body:   `{"symbol":"600000.SH","start_date":"2025-12-31","end_date":"2025-01-01","budget":1000,"tick":1}`,
			want:   http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var engine routerDecisionEngine
			if tc.engine != nil {
				engine = tc.engine
			}
			handler, _ := routerDecisionHandler(t, engine, tc.store)
			recorder := postRouterDecision(t, handler, tc.body)
			if recorder.Code != tc.want {
				t.Fatalf("want %d, got %d: %s", tc.want, recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestRouterDecisionPropagatesEngineError(t *testing.T) {
	engine := &stubRouterEngine{err: errors.New("boom")}
	handler, _ := routerDecisionHandler(t, engine, stubOHLCVStore{rows: trendBars(200)})
	recorder := postRouterDecision(t,
		handler,
		`{"symbol":"600000.SH","start_date":"2025-01-01","end_date":"2025-12-31","budget":1000,"tick":1}`)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("unknown engine error should be 500, got %d: %s", recorder.Code, recorder.Body.String())
	}
}
