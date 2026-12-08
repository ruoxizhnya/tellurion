package revalidation

// revalidation_test.go —— 八类可观测源的纯计算腿（零 I/O / 零时钟）。
//
// 覆盖工单 `CORE-V3-M3C-REVALIDATION-SOURCES` 的判据：
//   - 八类**各一条正例 + 一条反例**（fired / not_fired 的机械比较，逐类点名）；
//   - 读不到 / 缺 baseline ⇒ `unavailable` + reason，**绝不**折成 `not_fired`；
//   - 同输入两次 `Build` 逐字相等（`source_ref` 不抖）；
//   - 严格解码：未知字段 / 尾部多余内容 / 非法 definition_hash ⇒ error。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testDefinitionHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// fixedObservedAt 是所有用例共用的注入时刻（秒级 UTC，便于逐字比较）。
var fixedObservedAt = time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)

// fullObservations 是「七类都能读到」的观测集合（definition_changed 归 strategy，不在此）。
func fullObservations() Observations {
	return Observations{
		DatasetSnapshot:    NewObservation("a1", "marketdata://dataset_snapshot/a1"),
		LabelVersion:       NewObservation("b2", "label://factor_definitions/b2"),
		ExecutionSemantics: Unavailable("execution semantics 未持久化"),
		CostCapacity:       Unavailable("成本口径随 spec 下发"),
		Drift:              NewObservation("d4", "monitor://drift/d4"),
		Dependencies: DependencyObservation{
			EngineVersion:    "engine-1",
			ContractsVersion: "v0.30.0",
			Ref:              "engine://version/engine-1?contracts=v0.30.0",
		},
		LastActivity: ActivityObservation{
			PaperID: "paper-1",
			At:      time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
			Ref:     "core://paper/paper-1/activity@2026-11-01T00:00:00Z",
		},
	}
}

// fullBaseline 是与 fullObservations 逐项相同的 baseline（全 not_fired 的一侧）。
func fullBaseline() Baseline {
	return Baseline{
		DatasetSnapshotHash:    "a1",
		LabelVersion:           "b2",
		ExecutionSemanticsHash: "c3",
		CostModelRef:           "fees://ashare/default-v1",
		EngineVersion:          "engine-1",
		ContractsVersion:       "v0.30.0",
		LastActivityAt:         "2026-12-07T00:00:00Z",
		DormantAfterDays:       30,
	}
}

func buildResponse(t *testing.T, baseline Baseline, obs Observations) Response {
	t.Helper()
	req := Request{DefinitionHash: testDefinitionHash, Baseline: baseline}
	require.NoError(t, req.Validate())
	return Build(req, fixedObservedAt, obs)
}

// sourceOf 按 kind 取一条源（顺序断言另有用例）。
func sourceOf(t *testing.T, resp Response, kind Kind) Source {
	t.Helper()
	for _, source := range resp.Sources {
		if source.Kind == kind {
			return source
		}
	}
	t.Fatalf("响应里没有 %s 这类源", kind)
	return Source{}
}

// TestBuildEmitsEightSourcesInFrozenOrder 钉住「恰好 8 条、顺序固定」。
func TestBuildEmitsEightSourcesInFrozenOrder(t *testing.T) {
	resp := buildResponse(t, fullBaseline(), fullObservations())
	require.Len(t, resp.Sources, 8)
	for i, kind := range Kinds {
		assert.Equal(t, kind, resp.Sources[i].Kind, "第 %d 条必须是 %s", i+1, kind)
	}
	assert.Equal(t, testDefinitionHash, resp.DefinitionHash)
	assert.Equal(t, "2026-12-08T09:30:00Z", resp.ObservedAt)
}

// TestBuildMechanicalComparisonPerKind 是八类的正例 / 反例表。
//
// 「正例」= 该类真的会 `fired`（或按设计只能 `unavailable`）；「反例」= 比过且相同 ⇒
// `not_fired`。四类本仓没有源的类型用「填了 baseline 也仍 unavailable」当反例：
// 它证明的是 fail-closed 而不是比较结果 —— 那正是这类源的唯一诚实结论。
func TestBuildMechanicalComparisonPerKind(t *testing.T) {
	cases := []struct {
		name     string
		kind     Kind
		baseline func(*Baseline)
		observ   func(*Observations)
		want     State
		wantRef  string
	}{
		{"snapshot_changed 变了 ⇒ fired", KindSnapshotChanged,
			func(b *Baseline) { b.DatasetSnapshotHash = "zz" }, nil, StateFired,
			"marketdata://dataset_snapshot/a1"},
		{"snapshot_changed 相同 ⇒ not_fired", KindSnapshotChanged, nil, nil, StateNotFired,
			"marketdata://dataset_snapshot/a1"},
		{"label_changed 变了 ⇒ fired", KindLabelChanged,
			func(b *Baseline) { b.LabelVersion = "old" }, nil, StateFired,
			"label://factor_definitions/b2"},
		{"label_changed 相同 ⇒ not_fired", KindLabelChanged, nil, nil, StateNotFired,
			"label://factor_definitions/b2"},
		{"definition_changed 无本仓源 ⇒ unavailable（填了 baseline 也一样）", KindDefinitionChanged,
			func(b *Baseline) { b.DatasetSnapshotHash = "" }, nil, StateUnavailable, ""},
		{"execution_semantics_changed 无本仓源 ⇒ unavailable（填了 baseline 也一样）", KindExecutionSemanticsChanged,
			func(b *Baseline) { b.ExecutionSemanticsHash = "exec-now" }, nil, StateUnavailable, ""},
		{"drift_detected 读不到 ⇒ unavailable", KindDriftDetected, nil,
			func(o *Observations) { o.Drift = Unavailable("没有序列") }, StateUnavailable, ""},
		{"drift_detected 有观测值也仍 unavailable（v1 无 drift baseline，阈值不在本仓）", KindDriftDetected,
			nil, nil, StateUnavailable, ""},
		{"cost_capacity_invalid 无本仓源 ⇒ unavailable（填了 baseline 也一样）", KindCostCapacityInvalid,
			func(b *Baseline) { b.CostModelRef = "fees://ashare/default-v1" }, nil, StateUnavailable, ""},
		{"dependency_upgraded 版本变了 ⇒ fired", KindDependencyUpgraded,
			func(b *Baseline) { b.ContractsVersion = "v0.29.0" }, nil, StateFired,
			"engine://version/engine-1?contracts=v0.30.0"},
		{"dependency_upgraded 版本相同 ⇒ not_fired", KindDependencyUpgraded, nil, nil, StateNotFired,
			"engine://version/engine-1?contracts=v0.30.0"},
		{"dormant_restart 间隔超阈值 ⇒ fired", KindDormantRestart,
			func(b *Baseline) { b.LastActivityAt = "2026-10-01T00:00:00Z" }, nil, StateFired,
			"core://paper/paper-1/activity@2026-11-01T00:00:00Z"},
		{"dormant_restart 间隔未超阈值 ⇒ not_fired", KindDormantRestart, nil, nil, StateNotFired,
			"core://paper/paper-1/activity@2026-11-01T00:00:00Z"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			baseline := fullBaseline()
			if tc.baseline != nil {
				tc.baseline(&baseline)
			}
			observations := fullObservations()
			if tc.observ != nil {
				tc.observ(&observations)
			}
			source := sourceOf(t, buildResponse(t, baseline, observations), tc.kind)
			assert.Equal(t, tc.want, source.State, "kind=%s", tc.kind)
			assert.Equal(t, tc.wantRef, source.SourceRef, "kind=%s 的 source_ref 必须可复核", tc.kind)
			if tc.want == StateUnavailable {
				assert.NotEmpty(t, source.Reason, "unavailable 必须带 reason（kind=%s）", tc.kind)
			}
			if tc.want == StateUnavailable && tc.kind != KindDefinitionChanged &&
				tc.kind != KindExecutionSemanticsChanged && tc.kind != KindCostCapacityInvalid &&
				tc.kind != KindDriftDetected {
				t.Fatalf("只有本仓无源的四类允许 unavailable（kind=%s）", tc.kind)
			}
		})
	}
}

// TestBuildNeverFoldsUnavailableIntoNotFired 逐类检查「缺 baseline / 读不到」。
func TestBuildNeverFoldsUnavailableIntoNotFired(t *testing.T) {
	cases := []struct {
		name     string
		baseline Baseline
		observ   Observations
	}{
		{
			name:     "baseline 全缺 + 观测全读不到",
			baseline: Baseline{},
			observ: Observations{
				DatasetSnapshot: Unavailable("读不到 provenance"),
				LabelVersion:    Unavailable("读不到标签目录"),
				Dependencies:    DependencyObservation{Reason: "版本未知"},
				LastActivity:    ActivityObservation{Reason: "没有活动记录"},
			},
		},
		{
			name:     "baseline 全缺 + 观测都读得到（仍不可比）",
			baseline: Baseline{},
			observ:   fullObservations(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := buildResponse(t, tc.baseline, tc.observ)
			require.Len(t, resp.Sources, 8)
			for _, source := range resp.Sources {
				assert.NotEqual(t, StateNotFired, source.State,
					"kind=%s 缺 baseline / 读不到时不得给出 not_fired", source.Kind)
				assert.Equal(t, StateUnavailable, source.State, "kind=%s", source.Kind)
				assert.NotEmpty(t, source.Reason, "kind=%s 的 unavailable 必须带 reason", source.Kind)
			}
		})
	}
}

// TestBuildDormantRestartNeedsDeclaredThreshold 钉住「0 = 不判休眠」不让它变 not_fired。
func TestBuildDormantRestartNeedsDeclaredThreshold(t *testing.T) {
	baseline := fullBaseline()
	baseline.DormantAfterDays = 0
	source := sourceOf(t, buildResponse(t, baseline, fullObservations()), KindDormantRestart)
	assert.Equal(t, StateUnavailable, source.State)
	assert.Contains(t, source.Reason, "dormant_after_days")
}

// TestBuildDependencyNeedsBothBaselineComponents 缺一个分量就下不了结论。
func TestBuildDependencyNeedsBothBaselineComponents(t *testing.T) {
	baseline := fullBaseline()
	baseline.ContractsVersion = ""
	source := sourceOf(t, buildResponse(t, baseline, fullObservations()), KindDependencyUpgraded)
	assert.Equal(t, StateUnavailable, source.State)
	assert.Contains(t, source.Reason, "baseline.contracts_version")
}

// TestBuildIsDeterministic 同输入两次逐字相等（map / 时钟都不得混进来）。
func TestBuildIsDeterministic(t *testing.T) {
	first := buildResponse(t, fullBaseline(), fullObservations())
	second := buildResponse(t, fullBaseline(), fullObservations())
	assert.Equal(t, first, second)

	firstJSON, err := json.Marshal(first)
	require.NoError(t, err)
	secondJSON, err := json.Marshal(second)
	require.NoError(t, err)
	assert.Equal(t, string(firstJSON), string(secondJSON))
}

// TestLabelCatalogHashOrderIndependent 目录指纹不随上游列表顺序漂移。
func TestLabelCatalogHashOrderIndependent(t *testing.T) {
	forward, err := LabelCatalogHash([][2]string{{"momentum", "h1"}, {"value", "h2"}})
	require.NoError(t, err)
	reversed, err := LabelCatalogHash([][2]string{{"value", "h2"}, {"momentum", "h1"}})
	require.NoError(t, err)
	assert.Equal(t, forward, reversed)
	assert.True(t, IsLowerHex(forward, 64))

	changed, err := LabelCatalogHash([][2]string{{"momentum", "h1"}, {"value", "h3"}})
	require.NoError(t, err)
	assert.NotEqual(t, forward, changed)
}

// TestParseRequestStrictDecode 是严格解码的四条腿（未知字段 / 尾部 / 指纹 / 时间）。
func TestParseRequestStrictDecode(t *testing.T) {
	valid := `{"definition_hash":"` + testDefinitionHash + `","baseline":{"dormant_after_days":5}}`

	t.Run("合法 body 通过", func(t *testing.T) {
		req, err := ParseRequest([]byte(valid))
		require.NoError(t, err)
		assert.Equal(t, testDefinitionHash, req.DefinitionHash)
		assert.Equal(t, 5, req.Baseline.DormantAfterDays)
	})

	cases := map[string]string{
		"未知字段": `{"definition_hash":"` + testDefinitionHash + `","unknown":1}`,
		"未知 baseline 字段": `{"definition_hash":"` + testDefinitionHash +
			`","baseline":{"whatever":"x"}}`,
		"尾部多余对象":             valid + `{"extra":1}`,
		"definition_hash 大写": `{"definition_hash":"` + strings.ToUpper(testDefinitionHash) + `"}`,
		"definition_hash 太短": `{"definition_hash":"abc"}`,
		"observed_at 非 UTC 秒级": `{"definition_hash":"` + testDefinitionHash +
			`","observed_at":"2026-12-08T09:30:00+08:00"}`,
		"last_activity_at 非法": `{"definition_hash":"` + testDefinitionHash +
			`","baseline":{"last_activity_at":"昨天"}}`,
		"dormant_after_days 为负": `{"definition_hash":"` + testDefinitionHash +
			`","baseline":{"dormant_after_days":-1}}`,
		"空 body": "",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseRequest([]byte(body))
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidRequest)
		})
	}
}

// TestObservedAtDefaultsToInjectedNow 缺省 observed_at 用注入的 now（秒级、UTC、Z）。
func TestObservedAtDefaultsToInjectedNow(t *testing.T) {
	req := Request{DefinitionHash: testDefinitionHash}
	require.NoError(t, req.Validate())
	now := time.Date(2026, 12, 8, 9, 30, 0, 999_000_000, time.FixedZone("CST", 8*3600))
	at, err := req.ObservedAtOrDefault(now)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-08T01:30:00Z", FormatWireTime(at))

	injected := Request{DefinitionHash: testDefinitionHash, ObservedAt: "2026-01-02T03:04:05Z"}
	at, err = injected.ObservedAtOrDefault(now)
	require.NoError(t, err)
	assert.Equal(t, "2026-01-02T03:04:05Z", FormatWireTime(at))
}
