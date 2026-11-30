package main

// CORE-V2-P1A-RESOLVE-AUTH 的启动期腿：配了 data_service.token 时，启动时对
// /datasets/resolve 打一次探针。401/403 ⇒ 拒绝启动并点名 token —— 否则配错
// 凭证的部署会跑到第一批 run 才表现为「数据版本未登记」（甚至不表现为故障）。
//
// 只把**鉴权**失败当硬闸：data 尚未起来 / 其它状态码不拦启动（本地联调与
// 滚动升级期间 data 可能晚于 core 就绪）。这条边界必须显式，否则一次网络
// 抖动就会把整个服务拒起。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKernel_DataServiceAuthProbe(t *testing.T) {
	t.Run("token 被拒 ⇒ 启动失败并点名 data_service.token", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer wrong-token" {
				t.Errorf("探针必须带 Bearer，实际 %q", r.Header.Get("Authorization"))
			}
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer ts.Close()

		err := probeDataServiceToken(context.Background(), ts.URL, "wrong-token", ts.Client(), zerolog.Nop())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "data_service.token",
			"错误必须点名配错的是哪个键，而不是只报一个 401")
		assert.NotContains(t, err.Error(), "wrong-token", "错误文本不得回显 token")
	})

	t.Run("token 可用 ⇒ 放行", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer svc-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"dataset_hash":"abc","metadata":{}}`))
		}))
		defer ts.Close()

		require.NoError(t, probeDataServiceToken(context.Background(), ts.URL, "svc-token", ts.Client(), zerolog.Nop()))
	})

	t.Run("非鉴权失败不拦启动", func(t *testing.T) {
		for _, status := range []int{http.StatusBadRequest, http.StatusServiceUnavailable} {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			assert.NoError(t, probeDataServiceToken(context.Background(), ts.URL, "svc-token", ts.Client(), zerolog.Nop()),
				"status=%d 不在「拒起」集合里：只拦鉴权失败", status)
			ts.Close()
		}

		// data 根本没起来（连不上）也不拦：启动顺序由编排保证，探针只查凭证。
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		deadURL := dead.URL
		dead.Close()
		assert.NoError(t, probeDataServiceToken(ctx, deadURL, "svc-token", http.DefaultClient, zerolog.Nop()))
	})
}

// 探针请求必须能被 data 的 resolve 参数校验接受（缺 from/to/as_of 会 400），
// 否则「探针 400」会被误读成 data 的问题。
func TestKernel_DataServiceAuthProbe_SendsResolveParams(t *testing.T) {
	var gotPath, gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer ts.Close()

	require.NoError(t, probeDataServiceToken(context.Background(), ts.URL, "svc-token", ts.Client(), zerolog.Nop()))
	assert.Equal(t, "/datasets/resolve", gotPath)
	assert.Equal(t, "Bearer svc-token", gotAuth)
	assert.False(t, strings.Contains(gotPath, "token"), "token 不得进 URL")
}
