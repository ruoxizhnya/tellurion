package main

// B5 判据（三）：登记写入门——run_spec_hash 由 run 自己的 spec 派生，
// 缺项（seed / 窗口段别 / 起止）在登记时就 400，不落成「已登记但字段空」。

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/domain"
)

// runIdentityBody 是一份合法的 run_identity 请求块（seed 显式 0）。
func runIdentityBody() map[string]any {
	return map[string]any{
		"run_spec":              testRunSpec(),
		"seed":                  int64(0),
		"dataset_snapshot_hash": strings.Repeat("e", 64),
		"data_version":          "1d:2025-12-30+n=9779#c=ab",
		"comparison": map[string]any{
			"segment":    "test",
			"start_date": "2025-07-01",
			"end_date":   "2025-12-30",
		},
	}
}

func TestFactorRegistration_RunIdentityDerivedFromSpec(t *testing.T) {
	t.Parallel()
	store := &fakeRegStore{}
	r := regRouter(t, store, nil)

	def := validDefinition(t)
	w := postRegistration(t, r, map[string]any{
		"definition":   def,
		"registrar":    "local-dev",
		"run_identity": runIdentityBody(),
	}, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Len(t, store.saved, 1)

	saved := store.saved[0].RunIdentity
	require.NotNil(t, saved, "给了 run_identity 就必须落成登记项")
	wantHash, err := testRunSpec().Hash()
	require.NoError(t, err)
	assert.Equal(t, wantHash, saved.RunSpecHash, "run_spec_hash 必须由 spec 派生")
	require.NotNil(t, saved.Seed, "seed=0 必须落成非 nil 的 0（缺省与 0 是两件事）")
	assert.Equal(t, int64(0), *saved.Seed)
	assert.Equal(t, domain.SegmentTest, saved.Comparison.Segment)
	assert.Equal(t, 0.0003, saved.Comparison.CommissionRate, "成本口径随 spec 派生，不由客户端手填")

	var resp registerFactorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotNil(t, resp.RunIdentity)
	assert.Equal(t, wantHash, resp.RunIdentity.RunSpecHash)
}

func TestFactorRegistration_WithoutRunIdentityStaysAbsent(t *testing.T) {
	t.Parallel()
	store := &fakeRegStore{}
	r := regRouter(t, store, nil)

	w := postRegistration(t, r, map[string]any{
		"definition": validDefinition(t),
		"registrar":  "local-dev",
	}, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Len(t, store.saved, 1)
	assert.Nil(t, store.saved[0].RunIdentity, "没给 run 身份就是没绑定 run，不是空身份")
}

func TestFactorRegistration_RunIdentityRejectsExternalHash(t *testing.T) {
	t.Parallel()
	store := &fakeRegStore{}
	r := regRouter(t, store, nil)

	body := runIdentityBody()
	body["run_spec_hash"] = strings.Repeat("f", 64)
	w := postRegistration(t, r, map[string]any{
		"definition":   validDefinition(t),
		"registrar":    "local-dev",
		"run_identity": body,
	}, "")
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "不接受外部传入")
	assert.Empty(t, store.saved, "客户端自带的 hash 一律不落库")
}

func TestFactorRegistration_RunIdentityMissingPieces(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		mutate  func(map[string]any)
		wantErr string
	}{
		{"seed 没给", func(b map[string]any) { delete(b, "seed") }, "seed missing"},
		{"缺 window 段别", func(b map[string]any) {
			b["comparison"].(map[string]any)["segment"] = ""
		}, "comparison.segment"},
		{"缺 window 起", func(b map[string]any) {
			b["comparison"].(map[string]any)["start_date"] = ""
		}, "comparison.start_date"},
		{"缺 dataset_snapshot_hash", func(b map[string]any) { b["dataset_snapshot_hash"] = "" }, "dataset_snapshot_hash"},
		{"缺 data_version", func(b map[string]any) { b["data_version"] = "" }, "data_version"},
		{"缺 run_spec", func(b map[string]any) { delete(b, "run_spec") }, "run_spec missing"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &fakeRegStore{}
			r := regRouter(t, store, nil)
			body := runIdentityBody()
			tc.mutate(body)

			w := postRegistration(t, r, map[string]any{
				"definition":   validDefinition(t),
				"registrar":    "local-dev",
				"run_identity": body,
			}, "")
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), tc.wantErr)
			assert.Empty(t, store.saved, "缺项不得登记成「已登记但字段空」")
		})
	}
}
