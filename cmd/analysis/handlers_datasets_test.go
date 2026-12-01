package main

// handlers_datasets_test.go —— CORE-V2-DATASET-SNAPSHOT-READ 的读面契约。
//
// 本组用例锁的是「两种状态不得互相冒充」：
//   - `fallback: false`（显式）⇒ `fallback_state: none`；
//   - `fallback: true` + `fallback_from` ⇒ `previous`；
//   - `fallback: true` 但没有 `fallback_from` ⇒ `source_uncovered`
//     （「回退来源未覆盖」不是「没有回退」，也不许补一个空串/默认 hash）；
//   - 上游 200 却完全没给 `fallback` ⇒ 502 机器码，不得折成 false。
//
// 另外锁住反代的基本口径：路径段转义、入站凭证透传、上游错误状态码原样透传
// （404 `snapshot_not_found` / 500 `snapshot_frozen` 不得被网关改写）。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// decodeDatasetResponse 把 core 的响应解成字段表，便于断言「键是否存在」。
func decodeDatasetResponse(t *testing.T, body []byte) map[string]json.RawMessage {
	t.Helper()
	var got map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &got), "body: %s", string(body))
	return got
}

// TestDatasetSnapshotProxy_NoFallbackIsExplicit 钉住「没有回退」只由上游显式
// `fallback: false` 表达，且 core 不补 `fallback_from`。
func TestDatasetSnapshotProxy_NoFallbackIsExplicit(t *testing.T) {
	var gotPath string
	router, _ := newProxyTestRouter(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		jsonUpstream(http.StatusOK,
			`{"hash":"abc","metadata":{"data_version":"1d:2026-12-01+n=2"},"bars":{"600519.SH":[{"close":10.5}]},"digest":"feed","fallback":false}`)(w, r)
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/datasets/abc", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "/datasets/abc", gotPath, "core 侧入口是 /api/datasets/:hash，上游是 data 的 /datasets/{hash}")

	got := decodeDatasetResponse(t, w.Body.Bytes())
	assert.JSONEq(t, `false`, string(got["fallback"]), "上游原值必须原样保留")
	assert.JSONEq(t, `"none"`, string(got["fallback_state"]))
	_, hasFrom := got["fallback_from"]
	assert.False(t, hasFrom, "没有回退时不得补 fallback_from（空串同样是伪造）")
	assert.Contains(t, w.Body.String(), `"close":10.5`, "bars 载荷必须原样透传")
}

// TestDatasetSnapshotProxy_FallbackNamesSource 钉住正常回退：来源 hash 可见。
func TestDatasetSnapshotProxy_FallbackNamesSource(t *testing.T) {
	router, _ := newProxyTestRouter(t, func(w http.ResponseWriter, r *http.Request) {
		jsonUpstream(http.StatusOK,
			`{"hash":"previous","metadata":{},"bars":{},"digest":"f00d","fallback":true,"fallback_from":"requested"}`)(w, r)
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/datasets/requested", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got := decodeDatasetResponse(t, w.Body.Bytes())
	assert.JSONEq(t, `true`, string(got["fallback"]))
	assert.JSONEq(t, `"requested"`, string(got["fallback_from"]))
	assert.JSONEq(t, `"previous"`, string(got["fallback_state"]))
	assert.JSONEq(t, `"previous"`, string(got["hash"]), "回退时返回的是上一份快照的 hash")
}

// TestDatasetSnapshotProxy_FallbackSourceUncoveredIsNotNone 是本组的核心腿：
// 上游说回退了但没给来源 ⇒ `source_uncovered`，既不是 `none`，也不补 hash。
func TestDatasetSnapshotProxy_FallbackSourceUncoveredIsNotNone(t *testing.T) {
	router, _ := newProxyTestRouter(t, func(w http.ResponseWriter, r *http.Request) {
		jsonUpstream(http.StatusOK,
			`{"hash":"previous","metadata":{},"bars":{},"digest":"f00d","fallback":true}`)(w, r)
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/datasets/requested", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got := decodeDatasetResponse(t, w.Body.Bytes())
	assert.JSONEq(t, `true`, string(got["fallback"]))
	assert.JSONEq(t, `"source_uncovered"`, string(got["fallback_state"]))
	assert.NotEqual(t, `"none"`, string(got["fallback_state"]),
		"「回退来源未覆盖」不得被渲染成「没有回退」")
	_, hasFrom := got["fallback_from"]
	assert.False(t, hasFrom, "来源未覆盖时不得编一个 fallback_from")
}

// TestDatasetSnapshotProxy_FallbackFromEmptyStringIsUncovered：空串与缺失同义
// （来源未覆盖），不得当成「来源就是空」。
func TestDatasetSnapshotProxy_FallbackFromEmptyStringIsUncovered(t *testing.T) {
	router, _ := newProxyTestRouter(t, func(w http.ResponseWriter, r *http.Request) {
		jsonUpstream(http.StatusOK,
			`{"hash":"previous","metadata":{},"bars":{},"digest":"f00d","fallback":true,"fallback_from":"  "}`)(w, r)
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/datasets/requested", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got := decodeDatasetResponse(t, w.Body.Bytes())
	assert.JSONEq(t, `"source_uncovered"`, string(got["fallback_state"]))
}

// TestDatasetSnapshotProxy_MissingFallbackIsLoud 钉住「上游没覆盖状态」：
// 200 但无 `fallback` ⇒ 502 机器码，绝不用 false 冒充。
func TestDatasetSnapshotProxy_MissingFallbackIsLoud(t *testing.T) {
	router, _ := newProxyTestRouter(t, func(w http.ResponseWriter, r *http.Request) {
		jsonUpstream(http.StatusOK, `{"hash":"abc","metadata":{},"bars":{},"digest":"f00d"}`)(w, r)
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/datasets/abc", nil))

	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"code":"`+datasetSnapshotContractInvalidCode+`"`)
	assert.NotContains(t, w.Body.String(), `"fallback_state":"none"`,
		"上游没给状态时不得伪造成「没有回退」")
}

// TestDatasetSnapshotProxy_MalformedFallbackIsLoud：null / 非布尔 / 自相矛盾
// 都按契约不成立处理，不猜。
func TestDatasetSnapshotProxy_MalformedFallbackIsLoud(t *testing.T) {
	cases := map[string]string{
		"null":              `{"hash":"abc","fallback":null}`,
		"string":            `{"hash":"abc","fallback":"false"}`,
		"false_with_source": `{"hash":"abc","fallback":false,"fallback_from":"requested"}`,
		"non_string_from":   `{"hash":"abc","fallback":true,"fallback_from":7}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			router, _ := newProxyTestRouter(t, jsonUpstream(http.StatusOK, body))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/datasets/abc", nil))

			require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), `"code":"`+datasetSnapshotContractInvalidCode+`"`)
		})
	}
}

// TestDatasetSnapshotProxy_PassesThroughUpstreamFailure 钉住状态码透传：
// 没这个快照（404）与冻结（500）都不能被网关改写成别的状态。
func TestDatasetSnapshotProxy_PassesThroughUpstreamFailure(t *testing.T) {
	cases := []struct {
		status int
		code   string
	}{
		{http.StatusNotFound, "snapshot_not_found"},
		{http.StatusInternalServerError, "snapshot_frozen"},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			router, _ := newProxyTestRouter(t, jsonUpstream(tc.status,
				`{"error":{"code":"`+tc.code+`","message":"upstream says so"}}`))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/datasets/abc", nil))

			assert.Equal(t, tc.status, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), `"code":"`+tc.code+`"`)
		})
	}
}

// TestDatasetSnapshotProxy_ForwardsAuthorization：数据服务开鉴权后，反代必须
// 把入站凭证原样带给上游（与其它数据反代同一口径）。
func TestDatasetSnapshotProxy_ForwardsAuthorization(t *testing.T) {
	var gotPath, gotAuth string
	router, received := newProxyTestRouter(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		jsonUpstream(http.StatusOK, `{"hash":"abc","metadata":{},"bars":{},"digest":"f00d","fallback":false}`)(w, r)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/datasets/abc", nil)
	req.Header.Set("Authorization", "Bearer service-token")
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Len(t, *received, 1)
	assert.Equal(t, "/datasets/abc", gotPath)
	assert.Equal(t, "Bearer service-token", gotAuth)
}
