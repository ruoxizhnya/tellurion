package wiring

// CORE-V2-P1A：数据版本取数口的单测。
//
// 只回答「请求长什么样、响应怎么解、失败怎么报」——整条 provenance 链的
// 验收腿在 pkg/backtest（TestDatasetIdentity_DataVersion）。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/backtest"
)

func datasetVersionRequest() backtest.DatasetVersionRequest {
	start := time.Date(2024, 3, 4, 0, 0, 0, 0, time.UTC)
	return backtest.DatasetVersionRequest{
		Symbols:    []string{"600000.SH", "600001.SH"},
		Start:      start,
		End:        start.AddDate(0, 0, 11),
		Frequency:  "1d",
		Adjustment: "qfq",
		AsOf:       time.Now().UTC(),
	}
}

func TestDatasetVersionResolver_ParsesDataVersion(t *testing.T) {
	const (
		version   = "1d:2025-12-31+n=9780#c=3f9a1c0d7b2e4a68"
		basis     = "qfq"
		calHashed = "0f2a6c1e9b7d"
	)
	var gotQuery string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"dataset_hash":"abc","metadata":{"data_version":"` + version +
			`","adjustment_basis":"` + basis + `","calendar_hash":"` + calHashed + `"}}`))
	}))
	defer ts.Close()

	resolver := NewDatasetVersionResolver(ts.URL, "", zerolog.Nop())
	got, err := resolver.ResolveDatasetIdentity(context.Background(), datasetVersionRequest())
	require.NoError(t, err)
	assert.Equal(t, version, got.DataVersion)
	// 两个分量必须原样取回显值：core 不另起命名、不重算
	// （CORE-V2-P1A-DATASET-HASH-PARITY）。
	assert.Equal(t, basis, got.AdjustmentBasis)
	assert.Equal(t, calHashed, got.CalendarHash)

	q, err := url.ParseQuery(gotQuery)
	require.NoError(t, err)
	assert.Equal(t, "600000.SH,600001.SH", q.Get("symbols"))
	assert.Equal(t, "2024-03-04T00:00:00Z", q.Get("from"))
	assert.Equal(t, "2024-03-15T00:00:00Z", q.Get("to"))
	assert.Equal(t, "1d", q.Get("freq"))
	assert.Equal(t, "qfq", q.Get("adjustment"))
	assert.NotEmpty(t, q.Get("as_of"), "as_of 必填：data 的 resolve 缺它直接 400")
}

func TestDatasetVersionResolver_BlankVersionIsNotAnError(t *testing.T) {
	for _, body := range []string{
		`{"dataset_hash":"abc","metadata":{"data_version":""}}`,
		`{"dataset_hash":"abc","metadata":{}}`,
		`{"dataset_hash":"abc"}`,
	} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))

		got, err := NewDatasetVersionResolver(ts.URL, "", zerolog.Nop()).
			ResolveDatasetIdentity(context.Background(), datasetVersionRequest())
		require.NoError(t, err, "缺版本不是取数错误：引擎侧记 unregistered")
		assert.Empty(t, got.DataVersion, "不编造版本号（body=%s）", body)
		ts.Close()
	}
}

func TestDatasetVersionResolver_Errors(t *testing.T) {
	t.Run("非 200", func(t *testing.T) {
		// 两种形状都要报错：4xx 由 httpclient 直接折成错误（不重试），
		// 2xx-非-200 由本适配器判（只有 200 是成功，别的都不是「取到了版本」）。
		for _, status := range []int{http.StatusBadRequest, http.StatusCreated} {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			_, err := NewDatasetVersionResolver(ts.URL, "", zerolog.Nop()).
				ResolveDatasetIdentity(context.Background(), datasetVersionRequest())
			require.Error(t, err, "status=%d 必须报错", status)
			ts.Close()
		}
	})

	t.Run("响应不是 JSON", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`not-json`))
		}))
		defer ts.Close()

		_, err := NewDatasetVersionResolver(ts.URL, "", zerolog.Nop()).
			ResolveDatasetIdentity(context.Background(), datasetVersionRequest())
		require.Error(t, err, "解不出响应 = 取不到版本，不能当空版本悄悄放过")
	})
}

// CORE-V2-P1A-RESOLVE-AUTH：data 开启 secret 后，取数口必须带上 token，
// 且鉴权失败要「响」——不能压成 nil-error 空版本（那会被引擎记成 unregistered）。
func TestDatasetVersionResolver_SendsToken(t *testing.T) {
	var gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"dataset_hash":"abc","metadata":{"data_version":"1d:x+n=1#c=aa"}}`))
	}))
	defer ts.Close()

	got, err := NewDatasetVersionResolver(ts.URL, "svc-token", zerolog.Nop()).
		ResolveDatasetIdentity(context.Background(), datasetVersionRequest())
	require.NoError(t, err)
	assert.Equal(t, "1d:x+n=1#c=aa", got.DataVersion)
	assert.Equal(t, "Bearer svc-token", gotAuth, "resolve 必须与其它 data 调用同源带 Bearer")

	// 空 token 不得发 Authorization（与行情取数同一口径：空串 = 本部署没配）。
	gotAuth = ""
	_, err = NewDatasetVersionResolver(ts.URL, "", zerolog.Nop()).
		ResolveDatasetIdentity(context.Background(), datasetVersionRequest())
	require.NoError(t, err)
	assert.Empty(t, gotAuth, "空 token 不得发送 Authorization 头")
}

func TestDatasetVersionResolver_UnauthorizedIsLoud(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))

		got, err := NewDatasetVersionResolver(ts.URL, "svc-token", zerolog.Nop()).
			ResolveDatasetIdentity(context.Background(), datasetVersionRequest())
		require.Error(t, err, "status=%d 必须返回可识别错误，而不是空版本", status)
		assert.ErrorIs(t, err, backtest.ErrDatasetVersionUnavailable,
			"status=%d 的错误必须可被引擎判定为「取数口不可用」", status)
		assert.Empty(t, got.DataVersion)
		ts.Close()
	}
}
