//go:build integration

package storage

// V3A-02 / R3-1（K3 切片 D）：quant.reference_runs 的真库腿。
//
// 判据：`go test -tags=integration ./pkg/storage -run TestIntegration_ReferenceRuns -count=1`。
//
// 钉住四件事：
//  1. Migration 085 之后表真实存在，写入后读回字段逐一对得上；
//  2. 同 run_id + 同输入身份重复写入是幂等的（重试 / 断点续写）；
//  3. 同 run_id 换 definition_hash → ErrReferenceRunConflict（不静默覆盖）；
//  4. 形状非法（空 run_id / 非 hex64 / 非法 JSON）在进库前拒绝。

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func referenceRunFixture(runID, definitionHash, signalsHash string) *ReferenceRunRecord {
	return &ReferenceRunRecord{
		RunID:          runID,
		Engine:         "event_kernel",
		AuthorityPhase: "k3_before",
		DefinitionHash: definitionHash,
		SignalsHash:    signalsHash,
		MetricsJSON:    []byte(`{"status":"completed","total_return":0.05}`),
	}
}

func TestIntegration_ReferenceRuns_RoundTripAndConflict(t *testing.T) {
	store, ctx := setUp(t)
	const runID = "k3-ref-int-1"
	defHash := strings.Repeat("a", 64)
	sigHash := strings.Repeat("b", 64)

	t.Cleanup(func() {
		_, _ = store.pool.Exec(ctx, `DELETE FROM quant.reference_runs WHERE run_id = $1`, runID)
	})

	var table string
	require.NoError(t, store.pool.QueryRow(ctx, `SELECT to_regclass('quant.reference_runs')::text`).Scan(&table))
	assert.Equal(t, "quant.reference_runs", table, "Migration 085 之后表必须存在")

	rec := referenceRunFixture(runID, defHash, sigHash)
	require.NoError(t, store.SaveReferenceRun(ctx, rec))

	got, err := store.GetReferenceRun(ctx, runID)
	require.NoError(t, err)
	require.NotNil(t, got, "写入后必须读得回来")
	assert.Equal(t, rec.Engine, got.Engine)
	assert.Equal(t, rec.AuthorityPhase, got.AuthorityPhase)
	assert.Equal(t, rec.DefinitionHash, got.DefinitionHash)
	assert.Equal(t, rec.SignalsHash, got.SignalsHash)
	assert.JSONEq(t, string(rec.MetricsJSON), string(got.MetricsJSON))
	assert.False(t, got.CreatedAt.IsZero())

	// 幂等：同身份重复写入允许（重试 / 断点续写）。
	require.NoError(t, store.SaveReferenceRun(ctx, rec), "同输入身份重复写入必须幂等")

	// 换定义身份 → 冲突，不静默覆盖。
	conflict := referenceRunFixture(runID, strings.Repeat("c", 64), sigHash)
	err = store.SaveReferenceRun(ctx, conflict)
	require.ErrorIs(t, err, ErrReferenceRunConflict, "同 run_id 换 definition_hash 必须报冲突")
}

func TestIntegration_ReferenceRuns_RejectsMalformed(t *testing.T) {
	store, ctx := setUp(t)

	cases := []struct {
		name string
		rec  *ReferenceRunRecord
		want string
	}{
		{"nil", nil, "nil"},
		{"空 run_id", referenceRunFixture("", strings.Repeat("a", 64), ""), "run_id"},
		{"run_id 过长", referenceRunFixture(strings.Repeat("x", 65), strings.Repeat("a", 64), ""), "64"},
		{"空 engine", func() *ReferenceRunRecord {
			r := referenceRunFixture("k3-ref-bad-engine", strings.Repeat("a", 64), "")
			r.Engine = ""
			return r
		}(), "engine"},
		{"空阶段", func() *ReferenceRunRecord {
			r := referenceRunFixture("k3-ref-bad-phase", strings.Repeat("a", 64), "")
			r.AuthorityPhase = ""
			return r
		}(), "authority_phase"},
		{"definition_hash 非 hex64", referenceRunFixture("k3-ref-bad-def", "abc", ""), "definition_hash"},
		{"signals_hash 非 hex64", referenceRunFixture("k3-ref-bad-sig", strings.Repeat("a", 64), "zz"), "signals_hash"},
		{"metrics 非 JSON", func() *ReferenceRunRecord {
			r := referenceRunFixture("k3-ref-bad-json", strings.Repeat("a", 64), "")
			r.MetricsJSON = []byte("{not-json")
			return r
		}(), "JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := store.SaveReferenceRun(ctx, tc.rec)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}
