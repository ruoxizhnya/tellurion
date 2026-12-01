package main

// 边界判据：`POST /api/risk/calculate_position` 缺 regime 必须 400，
// 而不是 200（按 sideways 默认给权重）或 500（batch 路径的 nil 崩溃）。

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
)

func TestRiskHandler_CalculatePosition_RequiresRegime(t *testing.T) {
	rh := newTestRiskHandler(t)
	eh := newTestExecutionHandler(t)
	router := setupRouter(rh, eh)

	body := map[string]interface{}{
		"signal": domain.Signal{
			Symbol:    "000001.SZ",
			Direction: cdom.DirectionLong,
			Strength:  1.0,
		},
		"portfolio": domain.Portfolio{
			Cash:       1_000_000,
			TotalValue: 1_000_000,
			Positions:  map[string]domain.Position{},
		},
		// 故意不给 regime
		"current_price": 10.0,
	}
	raw, err := json.Marshal(body)
	assert.NoError(t, err)

	w := httptest.NewRecorder()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "/api/risk/calculate_position", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code,
		"缺 regime 属请求缺字段，必须 400；body: %s", w.Body.String())
	assert.Contains(t, w.Body.String(), "Regime", "错误信息要指出缺的是 Regime")
}
