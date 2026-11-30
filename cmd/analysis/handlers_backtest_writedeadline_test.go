package main

// CORE-BACKTEST-ASYNC-WRITETIMEOUT（2026-11-30）兼容腿：同步回测仍按
// 200 + 完整 body 服务存量客户端，而服务级 `WriteTimeout=60s`
// （pkg/bootstrap/server.go）会把 300 只 × 20 个交易日的响应截断成 EOF。
// 同步分支在开跑前用 ResponseController 把**单请求**写截止时间推到运行预算
// 之外，本用例把这条机制钉成判据。
//
// 破坏验证：删掉 handler 里的 extendWriteDeadline 调用 ⇒ 客户端读到 EOF/截断，
// 本用例红；还原 ⇒ 绿。

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestExtendWriteDeadlineOutlivesServerWriteTimeout(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := extendWriteDeadline(w, 2*time.Second); err != nil {
			// 回调在 server goroutine 里，不能用 require（FailNow 非法）。
			t.Errorf("extendWriteDeadline: %v", err)
			return
		}
		// 300ms 远超服务级 100ms WriteTimeout：不延长必然被截断。
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("completed"))
	})

	ts := httptest.NewUnstartedServer(handler)
	ts.Config.WriteTimeout = 100 * time.Millisecond
	ts.Start()
	defer ts.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(ts.URL)
	require.NoError(t, err, "写截止时间已延长，客户端不应收到 EOF/截断")
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err, "响应体应能被完整读回")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "completed", string(body))
}
