// revalidation_e2e_test.go —— V3.0 M3b / M3c 的**负结论**端到端腿（CORE-V3-M3-EXIT-E2E）。
//
// 设计依据：`tellurion-docs:docs/design/v3-0-m3-implementation-design.md` §4.2 / §4.3 / §6 /
// §8.4 / §9.2 T8 / §9.3 T13 / §9.3 T15、裁决 D-4 / D-5；Runbook §7 E5。
//
// ─── 本文件钉住什么 ────────────────────────────────────────────────
//
// 「**策略 / 定义侧失败，但平台仍可用**」这一形态下，两条计算链必须如实给出
// `unavailable`，**不得折成** present / not_fired / 0 / ok，且不 panic、不报错、
// 不产生任何状态写：
//
//  1. 八类再验证源全缺 ⇒ 恰好 8 条 `unavailable`（顺序冻结、reason 非空、无坐标）；
//  2. 部分源可观测 + 定义侧失败 ⇒ 可比的照常 fired / not_fired，读不到的如实
//     `unavailable`，整体仍是一条合法响应；
//  3. M3b 五维：实际侧缺成交 / 预期侧缺基线 ⇒ 该维 `unavailable` + reason、
//     顶层 coverage 不得 complete，其余有两侧数据的维度照常 evaluate；
//  4. 只读：两条链路都没有 store / sink / 时钟注入点，同输入两次逐字节相等。
//
// ─── 选择：纯函数链路，不是 HTTP 面（偏差说明）───────────────────────
//
// `cmd/paperday` 是 `package main`，测试无法 import 它，因此本文件走**进程内纯函数
// 链路**（`pkg/revalidation.Build` + `pkg/backtest.BuildActualVsExpected`）：零 DB、
// 零网络、零新依赖。HTTP 面的只读断言已由 `cmd/paperday` 的单测覆盖
// （`TestRevalidationSourcesDoNotChangeState` / `TestPaperdayActualVsExpectedMissingActualIsNotZero`
// 等），本单不重复造轮子，也不得不把 e2e 改成「起 PG」—— 那超出了本单边界。
//
// ─── 不重复的边界 ─────────────────────────────────────────────────
//
// `event_kernel`「已注册但未获权威」已由同包 M3a 的
// `TestV3M3EventKernelRegisteredButNotAuthoritative`（与 `e2e/v3m1` 同名判据等价）钉住，
// 本文件不再复制。
package v3m3

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdualrun "github.com/ruoxizhnya/tellurion-contracts/dualrun"
	cmonitor "github.com/ruoxizhnya/tellurion-contracts/monitor"

	"tellurion/pkg/backtest"
	"tellurion/pkg/revalidation"
)

// ── 夹具 ────────────────────────────────────────────────────────────

const (
	// v3m3DefinitionHash 是 64 位小写 hex 的定义身份（契约 `definition_hash` 口径）。
	v3m3DefinitionHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	// 两侧坐标与指纹（present 维必须两侧都可寻址 + 64 位小写 hex）。
	v3m3ActualRef    = "core://paper/paper-1/equity@2026-06-02"
	v3m3ActualHash   = "1111111111111111111111111111111111111111111111111111111111111111"
	v3m3ExpectedRef  = "core://runs/run-baseline/result@2026-06-02T00:00:00Z"
	v3m3ExpectedHash = "2222222222222222222222222222222222222222222222222222222222222222"
)

// v3m3ObservedAt 是注入的观测时刻（秒级 UTC）；同值即同输出。
var v3m3ObservedAt = time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)

// v3m3MissingObservations 是本仓**这一次什么都没读到**的观测集合：
// 七类各带一条具体 reason（`definition_changed` 不在这里 —— 纯计算包固定 unavailable）。
func v3m3MissingObservations() revalidation.Observations {
	return revalidation.Observations{
		DatasetSnapshot:    revalidation.Unavailable("quant.run_provenance 无登记行（看不到数据集快照身份）"),
		LabelVersion:       revalidation.Unavailable("本构建没有内置因子定义目录（标签版本无可观测值）"),
		ExecutionSemantics: revalidation.Unavailable("core 不持久化 run 的 shadow_spec_hash"),
		CostCapacity:       revalidation.Unavailable("成本口径随 spec 下发，core 无 registry"),
		Drift:              revalidation.Unavailable("本仓无按定义的滚动指标序列"),
		Dependencies: revalidation.DependencyObservation{
			Reason: "构建信息里没有 tellurion-contracts 的版本",
		},
		LastActivity: revalidation.ActivityObservation{
			Reason: "quant.paper_equity 没有任何推进记录",
		},
	}
}

// v3m3PresentSide 造一个「读到了」的侧坐标。
func v3m3PresentSide(ref, hash string) backtest.ObservedSide {
	return backtest.ObservedSide{Ref: ref, Hash: hash}
}

// v3m3Value 返回一个指针（nil 才是「这一侧没有产出」，0 是事实）。
func v3m3Value(value float64) *float64 { return &value }

// v3m3DimensionInput 造一条两侧齐全、指标齐全的维度输入。
func v3m3DimensionInput(name cdualrun.Dimension, metric string, actual, expected float64) backtest.ObservedDimension {
	return backtest.ObservedDimension{
		Name:     name,
		Actual:   v3m3PresentSide(v3m3ActualRef, v3m3ActualHash),
		Expected: v3m3PresentSide(v3m3ExpectedRef, v3m3ExpectedHash),
		Metrics: []backtest.ObservedMetric{{
			Name:     metric,
			Actual:   v3m3Value(actual),
			Expected: v3m3Value(expected),
		}},
	}
}

// v3m3ActualVsExpectedInput 是五维俱全的正例输入（指标名与 `fixedTolerance`
// 声明的容差条目逐项对齐；数值刻意让部分维 within、部分维 exceeded）。
func v3m3ActualVsExpectedInput(t *testing.T) backtest.ActualVsExpectedInput {
	t.Helper()
	return backtest.ActualVsExpectedInput{
		DefinitionHash: v3m3DefinitionHash,
		PeriodStart:    "2026-06-01",
		PeriodEnd:      "2026-06-02",
		Tolerance:      fixedTolerance(t), // 复用 M3a 同包夹具：五维各一条容差
		Dimensions: []backtest.ObservedDimension{
			v3m3DimensionInput(cdualrun.DimensionReturns, "equity", 1.02, 1.00),
			v3m3DimensionInput(cdualrun.DimensionExposure, "position_count", 2, 2),
			v3m3DimensionInput(cdualrun.DimensionFills, "fill_count", 0, 2),
			v3m3DimensionInput(cdualrun.DimensionRisk, "max_drawdown", 0.12, 0.10),
			v3m3DimensionInput(cdualrun.DimensionStability, "data_gap_days", 0, 0),
		},
	}
}

// v3m3SnapshotDimension 按维名取一条维度（找不到即失败，不返回零值）。
func v3m3SnapshotDimension(t *testing.T, snapshot cmonitor.ActualVsExpected, name cdualrun.Dimension) cmonitor.Dimension {
	t.Helper()
	for _, dimension := range snapshot.Dimensions {
		if dimension.Name == string(name) {
			return dimension
		}
	}
	t.Fatalf("快照里没有维度 %s", name)
	return cmonitor.Dimension{}
}

// v3m3MustJSON 把对象渲染成可逐字比较的字节。
func v3m3MustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return string(raw)
}

// ── 用例 1：八类源全缺 ⇒ 八条 unavailable ────────────────────────────

// TestRevalidationAllSourcesMissingAreEightUnavailable 钉住：定义 / 数据侧什么都没读到
// 时，八类触发**一条不许少、顺序冻结、逐条 unavailable 且带 reason**；出现
// `not_fired`（把「没读到」读成「没触发」）即红。同 `observed_at` 两次 Build 逐字节相等。
func TestRevalidationAllSourcesMissingAreEightUnavailable(t *testing.T) {
	require.Len(t, revalidation.Kinds, 8, "八类触发必须恰好 8 条（跨仓冻结闭集）")

	req := revalidation.Request{DefinitionHash: v3m3DefinitionHash} // 空 baseline：没有任何可比口径
	require.NoError(t, req.Validate())

	observations := v3m3MissingObservations()
	first := revalidation.Build(req, v3m3ObservedAt, observations)
	second := revalidation.Build(req, v3m3ObservedAt, observations)

	require.Len(t, first.Sources, len(revalidation.Kinds))
	kinds := make([]revalidation.Kind, 0, len(first.Sources))
	for i, source := range first.Sources {
		assert.Equal(t, revalidation.Kinds[i], source.Kind, "第 %d 条源的顺序必须与 Kinds 冻结序逐位一致", i)
		assert.Equal(t, revalidation.StateUnavailable, source.State, "%s 读不到 ⇒ unavailable", source.Kind)
		assert.NotEmpty(t, strings.TrimSpace(source.Reason), "%s 必须写明为什么读不到（reason 不得为空）", source.Kind)
		assert.Empty(t, source.SourceRef, "%s 没有观测就没有坐标（不得编一个）", source.Kind)
		assert.NotEqual(t, revalidation.StateNotFired, source.State,
			"%s 把「读不到」折成了「没触发」—— 负结论不得冒充正结论", source.Kind)
		kinds = append(kinds, source.Kind)
	}
	assert.Equal(t, revalidation.Kinds, kinds, "响应源的顺序必须与 Kinds 全等")
	assert.Equal(t, "2026-12-08T09:30:00Z", first.ObservedAt)

	assert.Equal(t, v3m3MustJSON(t, first), v3m3MustJSON(t, second),
		"同一 observed_at 的两次 Build 必须逐字节相等（不得读时钟、读 map 序）")
}

// ── 用例 2：部分源可观测 + 定义侧失败 ⇒ 平台仍可用 ────────────────────

// TestRevalidationPartialObservationsKeepPlatformUsable 钉住「策略 / 定义侧失败，但平台
// 仍可用」：可观测的四类照常给出 fired / not_fired（并带坐标），定义 / 执行语义 / 漂移 /
// 成本容量四类如实 unavailable；整条链路不 panic、不报错（Build 无 error 出口，这里
// 另证请求形状经 wire 严格解码后仍然合法）。
func TestRevalidationPartialObservationsKeepPlatformUsable(t *testing.T) {
	req := revalidation.Request{
		DefinitionHash: v3m3DefinitionHash,
		Baseline: revalidation.Baseline{
			DatasetSnapshotHash:    "snapshot-old",
			LabelVersion:           "label-v1",
			ExecutionSemanticsHash: "execution-semantics-old",
			CostModelRef:           "fees://ashare/default-v1",
			EngineVersion:          "engine-1",
			ContractsVersion:       "v0.30.0",
			LastActivityAt:         "2026-11-01T00:00:00Z",
			DormantAfterDays:       30,
		},
	}
	raw, err := json.Marshal(req)
	require.NoError(t, err)
	parsed, err := revalidation.ParseRequest(raw)
	require.NoError(t, err, "「定义侧失败」不等于请求形状不合法：wire 解码仍必须通过")

	observations := revalidation.Observations{
		// 数据集快照变了（fired，带坐标）。
		DatasetSnapshot: revalidation.NewObservation("snapshot-new", "marketdata://dataset_snapshot/snapshot-new"),
		// 标签版本与上轮相同（not_fired —— 真的比过才允许出现）。
		LabelVersion: revalidation.NewObservation("label-v1", "label://factor_definitions/label-v1"),
		// 以下四类读不到：如实 unavailable。
		ExecutionSemantics: revalidation.Unavailable("core 不持久化 run 的 shadow_spec_hash"),
		CostCapacity:       revalidation.Unavailable("成本口径随 spec 下发，core 无 registry"),
		Drift:              revalidation.Unavailable("本仓无按定义的滚动指标序列"),
		Dependencies: revalidation.DependencyObservation{
			EngineVersion:    "engine-1",
			ContractsVersion: "v0.30.0",
			Ref:              "engine://version/engine-1?contracts=v0.30.0",
		},
		LastActivity: revalidation.ActivityObservation{
			PaperID: "paper-1",
			At:      time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
			Ref:     "core://paper/paper-1/activity@2026-11-01T00:00:00Z",
		},
	}

	response := revalidation.Build(parsed, v3m3ObservedAt, observations)
	require.Len(t, response.Sources, len(revalidation.Kinds))
	assert.Equal(t, parsed.DefinitionHash, response.DefinitionHash)

	byKind := make(map[revalidation.Kind]revalidation.Source, len(response.Sources))
	for _, source := range response.Sources {
		byKind[source.Kind] = source
	}

	// 可观测的四类：比较结论 + 可复核坐标。
	fired := []revalidation.Kind{revalidation.KindSnapshotChanged, revalidation.KindDormantRestart}
	for _, kind := range fired {
		source := byKind[kind]
		assert.Equal(t, revalidation.StateFired, source.State, "%s 观测值与 baseline 不同 ⇒ fired", kind)
		assert.NotEmpty(t, source.SourceRef, "%s 有观测就必须带可复核坐标", kind)
		assert.Empty(t, source.Reason, "%s 判得了结论时不得再挂「读不到」的 reason", kind)
	}
	assert.Equal(t, revalidation.StateNotFired, byKind[revalidation.KindLabelChanged].State,
		"标签版本与 baseline 相同 ⇒ not_fired（真的比过）")
	assert.NotEmpty(t, byKind[revalidation.KindLabelChanged].SourceRef)
	assert.Equal(t, revalidation.StateNotFired, byKind[revalidation.KindDependencyUpgraded].State,
		"引擎 / 契约版本与 baseline 相同 ⇒ not_fired")

	// 定义侧失败的八类里：四类如实 unavailable，一条都不许折成 not_fired。
	unavailable := []revalidation.Kind{
		revalidation.KindDefinitionChanged,
		revalidation.KindExecutionSemanticsChanged,
		revalidation.KindDriftDetected,
		revalidation.KindCostCapacityInvalid,
	}
	for _, kind := range unavailable {
		source := byKind[kind]
		assert.Equal(t, revalidation.StateUnavailable, source.State, "%s 读不到 ⇒ unavailable", kind)
		assert.NotEmpty(t, strings.TrimSpace(source.Reason), "%s 必须写明为什么读不到", kind)
		assert.Empty(t, source.SourceRef, "%s 读不到就没有坐标", kind)
	}

	// 同一输入两次逐字相等（`observed_at` 注入，不读服务端时钟）。
	again := revalidation.Build(parsed, v3m3ObservedAt, observations)
	assert.Equal(t, v3m3MustJSON(t, response), v3m3MustJSON(t, again))
}

// ── 用例 3：M3b 五维负结论不折 0 ────────────────────────────────────

// TestActualVsExpectedNegativeConclusionDoesNotFoldToZero 钉住 M3b 的负结论：
// 实际侧缺成交 / 预期侧缺基线 ⇒ 该维 `unavailable` + reason 且不带任何数值，
// 顶层 coverage 不得是 complete / ok；其余有两侧数据的维度照常 evaluate
// （「某一维读不到」不等于「整个平台不可用」）。
func TestActualVsExpectedNegativeConclusionDoesNotFoldToZero(t *testing.T) {
	cases := []struct {
		name      string
		dimension cdualrun.Dimension
		mutate    func(*backtest.ObservedDimension)
		want      string
	}{
		{
			name:      "实际侧缺成交",
			dimension: cdualrun.DimensionFills,
			mutate: func(dimension *backtest.ObservedDimension) {
				dimension.Actual = backtest.ObservedSide{Reason: "quant.paper_equity 里没有这张 paper 的权益状态"}
				dimension.Metrics[0].Actual = nil // 缺输入不得折 0 顶替
			},
			want: "实际侧读不到",
		},
		{
			name:      "预期侧缺基线",
			dimension: cdualrun.DimensionReturns,
			mutate: func(dimension *backtest.ObservedDimension) {
				dimension.Expected = backtest.ObservedSide{Reason: "基线 run 的 result_status=failed（要求 completed）"}
				dimension.Metrics[0].Expected = nil
			},
			want: "预期侧读不到",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := v3m3ActualVsExpectedInput(t)
			for i := range in.Dimensions {
				if in.Dimensions[i].Name == tc.dimension {
					tc.mutate(&in.Dimensions[i])
				}
			}

			snapshot, err := backtest.BuildActualVsExpected(in)
			require.NoError(t, err, "某一维读不到是结论，不是构造错误")
			require.NoError(t, snapshot.Validate(), "负结论的快照仍必须是合法契约对象")

			assert.Equal(t, cmonitor.CoverageUnavailable, snapshot.Coverage,
				"任一维 unavailable ⇒ 顶层 coverage 必须是 unavailable")
			assert.NotEqual(t, cmonitor.CoverageComplete, snapshot.Coverage,
				"缺输入不得写成 complete")
			assert.NotEqual(t, "ok", string(snapshot.Coverage), "顶层状态不得出现 ok")

			broken := v3m3SnapshotDimension(t, snapshot, tc.dimension)
			assert.Equal(t, cmonitor.DimensionUnavailable, broken.Status)
			assert.Contains(t, broken.Reason, tc.want)
			assert.Empty(t, broken.Metrics, "unavailable 不得带任何数值（不得折 0 / 不得拿基线值顶替）")
			assert.Empty(t, broken.ActualRef)
			assert.Empty(t, broken.ActualHash)
			assert.Empty(t, broken.ExpectedRef)
			assert.Empty(t, broken.ExpectedHash)

			// 缺的那一维必须登记进 unresolved：否则 coverage 会被读成完整。
			found := false
			for _, entry := range snapshot.Unresolved {
				if strings.HasPrefix(entry, string(tc.dimension)+".") {
					found = true
				}
			}
			assert.True(t, found, "%s 的指标必须进 unresolved，得到 %v", tc.dimension, snapshot.Unresolved)

			// 其余四维照常 evaluate：present + 至少一对指标 + within / exceeded。
			evaluated := 0
			for _, dimension := range snapshot.Dimensions {
				if dimension.Name == string(tc.dimension) {
					continue
				}
				assert.Equal(t, cmonitor.DimensionPresent, dimension.Status,
					"%s 两侧都有数据就必须 evaluate（证明平台其余部分可用）", dimension.Name)
				require.NotEmpty(t, dimension.Metrics, "%s 是 present，必须至少一对指标", dimension.Name)
				for _, pair := range dimension.Metrics {
					require.NotNil(t, pair.Delta, "%s/%s 两侧都有值就必须给出 delta", dimension.Name, pair.Name)
					assert.Contains(t,
						[]cmonitor.ToleranceStatus{cmonitor.ToleranceWithin, cmonitor.ToleranceExceeded},
						pair.ToleranceStatus, "%s/%s 两侧都有值就必须判 within / exceeded", dimension.Name, pair.Name)
				}
				evaluated++
			}
			assert.Equal(t, len(snapshot.Dimensions)-1, evaluated)
		})
	}
}

// ── 用例 4：只读边界（无写注入点 + 同输入逐字相等）────────────────────

// TestV3M3ChainsWriteNoState 把「这两条链路不产生任何状态写」钉成机械判据：
//   - 入参类型里没有 interface / func / chan / unsafe 指针 —— 那是有能力在调用链里
//     写状态的注入点（Store / sink / 时钟）；`pkg/revalidation` 的 doc 也明示零 I/O；
//   - 同输入两次，八类响应与五维快照逐字节相等（含派生指纹）。
//
// 生产端的「调用前后零写入」另由 `cmd/paperday` 的
// `TestRevalidationSourcesDoNotChangeState` 覆盖（本包不能 import `package main`）。
func TestV3M3ChainsWriteNoState(t *testing.T) {
	buildType := reflect.TypeOf(revalidation.Build)
	for i := 0; i < buildType.NumIn(); i++ {
		v3m3AssertNoWriteInjection(t, fmt.Sprintf("revalidation.Build 入参 #%d", i), buildType.In(i))
	}
	calculateType := reflect.TypeOf(backtest.BuildActualVsExpected)
	for i := 0; i < calculateType.NumIn(); i++ {
		v3m3AssertNoWriteInjection(t, fmt.Sprintf("backtest.BuildActualVsExpected 入参 #%d", i), calculateType.In(i))
	}

	// 八类：同输入两次逐字节相等。
	req := revalidation.Request{DefinitionHash: v3m3DefinitionHash}
	firstResp := revalidation.Build(req, v3m3ObservedAt, v3m3MissingObservations())
	secondResp := revalidation.Build(req, v3m3ObservedAt, v3m3MissingObservations())
	assert.Equal(t, v3m3MustJSON(t, firstResp), v3m3MustJSON(t, secondResp),
		"八类链路同输入两次必须逐字相等")

	// 五维：正例与负结论两种输入都逐字相等（派生指纹一并比）。
	for _, mutateFills := range []bool{false, true} {
		in := v3m3ActualVsExpectedInput(t)
		if mutateFills {
			for i := range in.Dimensions {
				if in.Dimensions[i].Name == cdualrun.DimensionFills {
					in.Dimensions[i].Actual = backtest.ObservedSide{Reason: "quant.paper_equity 里没有这张 paper 的权益状态"}
					in.Dimensions[i].Metrics[0].Actual = nil
				}
			}
		}
		first, err := backtest.BuildActualVsExpected(in)
		require.NoError(t, err)
		second, err := backtest.BuildActualVsExpected(in)
		require.NoError(t, err)
		assert.Equal(t, first.SnapshotID, second.SnapshotID)
		assert.Equal(t, first.ContentHash, second.ContentHash)
		assert.Equal(t, v3m3MustJSON(t, first), v3m3MustJSON(t, second))
	}
}

// v3m3AssertNoWriteInjection 递归检查类型里没有写状态的注入点。
//
// interface / func / chan / unsafe 指针都能把外部副作用带进「纯」计算链
// （Store、Sink、clock func、通道）；出现即说明这条链路不是只读的。
// 未导出字段跳过（它们不构成调用方可注入的面）。
func v3m3AssertNoWriteInjection(t *testing.T, label string, typ reflect.Type) {
	t.Helper()
	seen := make(map[reflect.Type]bool)
	var walk func(current reflect.Type, path string)
	walk = func(current reflect.Type, path string) {
		if current == nil || seen[current] {
			return
		}
		seen[current] = true
		switch current.Kind() {
		case reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer:
			t.Errorf("%s%s 是 %s —— 只读链路不得有 state 写注入点（Store / Sink / clock）",
				label, path, current.Kind())
		case reflect.Pointer:
			walk(current.Elem(), path+"*")
		case reflect.Slice, reflect.Array:
			walk(current.Elem(), path+"[]")
		case reflect.Map:
			walk(current.Key(), path+"[key]")
			walk(current.Elem(), path+"[value]")
		case reflect.Struct:
			for i := 0; i < current.NumField(); i++ {
				field := current.Field(i)
				if field.PkgPath != "" { // 未导出字段：调用方注入不进来
					continue
				}
				walk(field.Type, path+"."+field.Name)
			}
		}
	}
	walk(typ, "")
}
