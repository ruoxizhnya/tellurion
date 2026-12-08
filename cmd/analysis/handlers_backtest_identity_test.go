package main

// V3A-03 / R2-2 的 HTTP 判据：definition_hash 在**执行与落库之前**校验，
// 且内核不支持时拒绝而不是静默丢身份。

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 反证腿 1：格式非法 ⇒ 400，且 fake 内核零调用、结果面零产物。
func TestBacktestPost_RejectsMalformedDefinitionHash(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r, `{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake","definition_hash":"abc"}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "非法 definition_hash 必须 400, body=%s", w.Body.String())
	assert.Contains(t, w.Body.String(), "definition_hash", "错误必须点名字段")
	assert.Equal(t, 0, fake.callCount(), "被拒请求不得进入内核")
	assert.Equal(t, 0, store.count(), "被拒请求不得落任何产物")
}

// 反证腿 2：内核不支持带身份执行 ⇒ 400，而不是把 definition_hash 丢掉跑。
func TestBacktestPost_RejectsIdentityOnUnawareKernel(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)
	valid := strings.Repeat("a", 64)

	w := postBacktestKernel(t, r, `{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake","definition_hash":"`+valid+`"}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "不认识身份的内核必须 400, body=%s", w.Body.String())
	assert.Contains(t, w.Body.String(), "definition_hash", "错误必须点名字段")
	assert.Equal(t, 0, fake.callCount(), "被拒请求不得进入内核")
	assert.Equal(t, 0, store.count(), "被拒请求不得落任何产物")
}

// 正证据：默认 go 引擎实现 RunIdentityAware ⇒ 带合法身份不会被前置拒绝，
// 请求真的进到引擎（内存引擎无日历 → 409，与不带身份的回归腿同口径）。
func TestBacktestPost_ValidIdentityReachesCoreEngine(t *testing.T) {
	r, store, _ := newBacktestKernelRouter(t)
	valid := strings.Repeat("a", 64)

	w := postBacktestKernel(t, r, `{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"definition_hash":"`+valid+`",`+lockReadPath+`}`)

	assert.NotEqual(t, http.StatusBadRequest, w.Code,
		"合法身份不应被入口拒绝, body=%s", w.Body.String())
	assert.NotContains(t, w.Body.String(), "不支持 definition_hash",
		"go 引擎必须实现 RunIdentityAware")
	_ = store
}

// V3A-05 / R2-3：protocol_hash 与 definition_hash 同一套入口校验。
// 反证腿：非法 protocol_hash ⇒ 400，内核零调用、结果面零产物。
func TestBacktestPost_RejectsMalformedProtocolHash(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)

	w := postBacktestKernel(t, r, `{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake","protocol_hash":"abc"}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "非法 protocol_hash 必须 400, body=%s", w.Body.String())
	assert.Contains(t, w.Body.String(), "protocol_hash", "错误必须点名字段")
	assert.Equal(t, 0, fake.callCount(), "被拒请求不得进入内核")
	assert.Equal(t, 0, store.count(), "被拒请求不得落任何产物")
}

// 反证腿：只带 protocol_hash（definition 为空）也必须要求内核支持带身份执行，
// 不允许把协议身份静默丢掉。
func TestBacktestPost_RejectsProtocolIdentityOnUnawareKernel(t *testing.T) {
	r, store, fake := newBacktestKernelRouter(t)
	valid := strings.Repeat("b", 64)

	w := postBacktestKernel(t, r, `{"strategy":"momentum","stock_pool":["600000.SH"],"start_date":"2024-01-02","end_date":"2024-02-02","initial_capital":1000000,"kernel":"fake","protocol_hash":"`+valid+`"}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "不认识身份的内核必须 400, body=%s", w.Body.String())
	assert.Contains(t, w.Body.String(), "protocol_hash", "错误必须点名字段")
	assert.Equal(t, 0, fake.callCount(), "被拒请求不得进入内核")
	assert.Equal(t, 0, store.count(), "被拒请求不得落任何产物")
}
