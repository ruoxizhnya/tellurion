package main

// revalidation_test.go —— 再验证八类可观测源只读端点的单测（V3 M3c T13 core 腿）。
//
// 覆盖工单验收腿（全部零 DB / 零 DSN，替身逐字实现窄接口）：
//   - 八类**各被点到名**，顺序固定、恰好 8 条；
//   - baseline 缺失 / 源读不到 ⇒ `unavailable` 且 reason 非空（不得折成 not_fired）；
//   - `TestRevalidationSourcesDoNotChangeState`：调用前后本仓零状态写入；
//   - 同输入两次调用逐字相等（注入固定 `observed_at`）；
//   - 严格解码：未知字段 / 非法 definition_hash ⇒ 400。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/revalidation"
	"tellurion/pkg/storage"
)

// ─── 替身 ────────────────────────────────────────────────────────────

// fakeProvenance 是「最近一次 run 的数据集身份」替身。
type fakeProvenance struct {
	rec *storage.RunProvenanceRecord
	err error
}

func (f *fakeProvenance) GetLatestRunProvenance(context.Context) (*storage.RunProvenanceRecord, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.rec, nil
}

// fakeActivity 是 paper 活动水位替身。
type fakeActivity struct {
	paperID string
	at      time.Time
	err     error
}

func (f *fakeActivity) LatestPaperActivity(context.Context) (string, time.Time, error) {
	if f.err != nil {
		return "", time.Time{}, f.err
	}
	return f.paperID, f.at, nil
}

// countingEquity 就是 fakeEquity：它已经按 SavePaperEquity 调用次数计数（只读断言用）。

// ─── 夹具 ────────────────────────────────────────────────────────────

const revalidationDefinitionHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// revalidationDeps 装配端点依赖：数据集快照与活动水位都可读到，权益面用来抓写入。
func revalidationDeps(t *testing.T) (*RunnerDeps, *fakeEquity) {
	t.Helper()
	equity := newFakeEquity()
	equity.states["paper-1"] = advancedPaperState()
	return &RunnerDeps{
		Baseline: &fakeBaseline{rec: makeBaselineResult(t)},
		Equity:   equity,
		Provenance: &fakeProvenance{rec: &storage.RunProvenanceRecord{
			RunID:               "run-1",
			DatasetSnapshotHash: strings.Repeat("a", 64),
			CreatedAt:           time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		}},
		Activity: &fakeActivity{
			paperID: "paper-1",
			at:      time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		},
		Logger: zerolog.Nop(),
	}, equity
}

// revalidationBody 造一份合法 body（baseline 与替身观测逐项对齐 ⇒ 全 not_fired 的一侧）。
func revalidationBody(t *testing.T) map[string]any {
	t.Helper()
	return map[string]any{
		"definition_hash": revalidationDefinitionHash,
		"observed_at":     "2026-12-08T09:30:00Z",
		"baseline": map[string]any{
			"dataset_snapshot_hash":    strings.Repeat("a", 64),
			"label_version":            currentLabelVersion(t),
			"engine_version":           currentEngineVersion(),
			"contracts_version":        currentContractsVersion(),
			"last_activity_at":         "2026-12-07T00:00:00Z", // 距 observed_at 1.4 天 < 30 天 ⇒ 未休眠
			"dormant_after_days":       30,
			"execution_semantics_hash": strings.Repeat("c", 64),
			"cost_model_ref":           "fees://ashare/default-v1",
		},
	}
}

// currentLabelVersion 从**生产观测口**取标签目录指纹（与端点同一实现，避免测试自造口径）。
func currentLabelVersion(t *testing.T) string {
	t.Helper()
	obs := observeLabelCatalog()
	require.Empty(t, obs.Reason)
	return obs.Value
}

// currentEngineVersion 取本构建的引擎版本标签。
func currentEngineVersion() string {
	return observeDependencies().EngineVersion
}

// currentContractsVersion 取本构建的 contracts 版本。
func currentContractsVersion() string {
	return observeDependencies().ContractsVersion
}

// doRevalidation 发一次端点请求（body 可以是 map、raw 字符串或字节）。
func doRevalidation(t *testing.T, deps *RunnerDeps, body any) *httptest.ResponseRecorder {
	t.Helper()
	var payload []byte
	switch typed := body.(type) {
	case []byte:
		payload = typed
	case string:
		payload = []byte(typed)
	default:
		encoded, err := json.Marshal(typed)
		require.NoError(t, err)
		payload = encoded
	}
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/paper/revalidation-sources", bytes.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	handleRevalidationSources(c, deps)
	return w
}

// parseRevalidation 解响应体（端点响应就是自己的 wire 结构，无契约包可复用）。
func parseRevalidation(t *testing.T, w *httptest.ResponseRecorder) revalidation.Response {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, "响应体：%s", w.Body.String())
	var resp revalidation.Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "响应体：%s", w.Body.String())
	return resp
}

// revalidationSource 按 kind 取一条源。
func revalidationSource(t *testing.T, resp revalidation.Response, kind revalidation.Kind) revalidation.Source {
	t.Helper()
	for _, source := range resp.Sources {
		if source.Kind == kind {
			return source
		}
	}
	t.Fatalf("响应里没有 %s", kind)
	return revalidation.Source{}
}

// ─── 用例 ────────────────────────────────────────────────────────────

// TestRevalidationSourcesEmitsEightKinds 八类各被点到名，顺序固定、恰好 8 条。
func TestRevalidationSourcesEmitsEightKinds(t *testing.T) {
	deps, _ := revalidationDeps(t)
	resp := parseRevalidation(t, doRevalidation(t, deps, revalidationBody(t)))

	require.Len(t, resp.Sources, 8)
	for i, kind := range revalidation.Kinds {
		assert.Equal(t, kind, resp.Sources[i].Kind, "第 %d 条必须是 %s", i+1, kind)
	}
	assert.Equal(t, revalidationDefinitionHash, resp.DefinitionHash)
	assert.Equal(t, "2026-12-08T09:30:00Z", resp.ObservedAt)

	// 本仓真有源的四类：baseline 与观测对齐 ⇒ not_fired，且都带可复核 source_ref。
	for _, kind := range []revalidation.Kind{
		revalidation.KindSnapshotChanged,
		revalidation.KindLabelChanged,
		revalidation.KindDependencyUpgraded,
		revalidation.KindDormantRestart,
	} {
		source := revalidationSource(t, resp, kind)
		assert.Equal(t, revalidation.StateNotFired, source.State, "kind=%s", kind)
		assert.True(t, strings.Contains(source.SourceRef, "://"), "kind=%s 的 ref 必须可寻址：%q", kind, source.SourceRef)
	}
	// 本仓没有源的四类：一律 unavailable + reason（不冒充 not_fired）。
	for _, kind := range []revalidation.Kind{
		revalidation.KindDefinitionChanged,
		revalidation.KindExecutionSemanticsChanged,
		revalidation.KindDriftDetected,
		revalidation.KindCostCapacityInvalid,
	} {
		source := revalidationSource(t, resp, kind)
		assert.Equal(t, revalidation.StateUnavailable, source.State, "kind=%s", kind)
		assert.NotEmpty(t, source.Reason, "kind=%s 必须写明缺口", kind)
		assert.Empty(t, source.SourceRef, "kind=%s 读不到就没有坐标", kind)
	}
}

// TestRevalidationSourcesFiresWhenObservedDiffers 本仓真有源的四类各一条正例。
func TestRevalidationSourcesFiresWhenObservedDiffers(t *testing.T) {
	deps, _ := revalidationDeps(t)
	body := revalidationBody(t)
	body["observed_at"] = "2027-03-01T00:00:00Z" // 距 last_activity_at 超过 30 天
	baseline := body["baseline"].(map[string]any)
	baseline["dataset_snapshot_hash"] = strings.Repeat("b", 64)
	baseline["label_version"] = "stale-label"
	baseline["engine_version"] = "engine-old"
	baseline["contracts_version"] = "v0.0.1"

	resp := parseRevalidation(t, doRevalidation(t, deps, body))
	for _, kind := range []revalidation.Kind{
		revalidation.KindSnapshotChanged,
		revalidation.KindLabelChanged,
		revalidation.KindDependencyUpgraded,
		revalidation.KindDormantRestart,
	} {
		assert.Equal(t, revalidation.StateFired, revalidationSource(t, resp, kind).State, "kind=%s", kind)
	}
}

// TestRevalidationSourcesUnavailableWhenSourcesUnreadable 源读不到 ⇒ unavailable + reason。
func TestRevalidationSourcesUnavailableWhenSourcesUnreadable(t *testing.T) {
	deps, _ := revalidationDeps(t)
	deps.Provenance = &fakeProvenance{err: errors.New("pg: connection refused")}
	deps.Activity = &fakeActivity{err: storage.ErrPaperActivityNotFound}

	resp := parseRevalidation(t, doRevalidation(t, deps, revalidationBody(t)))
	for _, kind := range []revalidation.Kind{
		revalidation.KindSnapshotChanged,
		revalidation.KindDormantRestart,
	} {
		source := revalidationSource(t, resp, kind)
		assert.Equal(t, revalidation.StateUnavailable, source.State, "kind=%s", kind)
		assert.NotEmpty(t, source.Reason, "kind=%s", kind)
	}
}

// TestRevalidationSourcesUnavailableWhenNotWired 未接线（nil 取数口）也必须是 unavailable。
func TestRevalidationSourcesUnavailableWhenNotWired(t *testing.T) {
	deps, _ := revalidationDeps(t)
	deps.Provenance = nil
	deps.Activity = nil

	resp := parseRevalidation(t, doRevalidation(t, deps, revalidationBody(t)))
	for _, kind := range []revalidation.Kind{
		revalidation.KindSnapshotChanged,
		revalidation.KindDormantRestart,
	} {
		source := revalidationSource(t, resp, kind)
		assert.Equal(t, revalidation.StateUnavailable, source.State, "kind=%s", kind)
		assert.NotEmpty(t, source.Reason, "kind=%s", kind)
	}
}

// TestRevalidationSourcesDoNotChangeState 调用前后零状态写入（只读面）。
func TestRevalidationSourcesDoNotChangeState(t *testing.T) {
	deps, equity := revalidationDeps(t)
	savesBefore := equity.saves

	body := revalidationBody(t)
	baseline := body["baseline"].(map[string]any)
	baseline["dataset_snapshot_hash"] = strings.Repeat("b", 64) // 让结论是 fired，覆盖面更广

	_ = parseRevalidation(t, doRevalidation(t, deps, body))

	assert.Equal(t, savesBefore, equity.saves, "只读端点不得调用 SavePaperEquity")
	assert.Equal(t, 0, equity.saves, "本次调用一次状态写入都不许有")
}

// TestRevalidationSourcesDeterministic 同输入两次逐字相等（注入固定 observed_at）。
func TestRevalidationSourcesDeterministic(t *testing.T) {
	deps, _ := revalidationDeps(t)
	body := revalidationBody(t)

	first := doRevalidation(t, deps, body)
	second := doRevalidation(t, deps, body)
	parseRevalidation(t, first)
	assert.Equal(t, first.Body.String(), second.Body.String())
}

// TestRevalidationSourcesRejectsMalformedBody 严格解码 + 指纹校验 ⇒ 400。
func TestRevalidationSourcesRejectsMalformedBody(t *testing.T) {
	deps, _ := revalidationDeps(t)
	cases := map[string]string{
		"未知字段":               `{"definition_hash":"` + revalidationDefinitionHash + `","extra":true}`,
		"非法 definition_hash": `{"definition_hash":"not-hex"}`,
		"非法 observed_at": `{"definition_hash":"` + revalidationDefinitionHash +
			`","observed_at":"2026-12-08"}`,
		"尾部多余对象": `{"definition_hash":"` + revalidationDefinitionHash + `"}{"x":1}`,
		"空 body": "",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			w := doRevalidation(t, deps, body)
			require.Equal(t, http.StatusBadRequest, w.Code, "响应体：%s", w.Body.String())
			var payload map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
			assert.Equal(t, codeInvalidParams, payload["error_code"])
		})
	}
}

// TestModuleVersionReadsBuildInfo 依赖版本必须来自构建实况（不是写死的常量）。
func TestModuleVersionReadsBuildInfo(t *testing.T) {
	// 本仓 go.mod 依赖 contracts；构建信息在测试二进制里也带着它。
	version := moduleVersion(contractsModulePath)
	assert.NotEmpty(t, version)
	assert.Equal(t, unknownModuleVersion, moduleVersion("github.com/ruoxizhnya/definitely-not-a-dep"))
}
