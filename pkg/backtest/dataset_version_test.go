package backtest

// CORE-V2-P1A-DATA-VERSION-WIRING 的验收腿：数据版本真的进了 dataset 身份。
//
// 要证三件事：
//  1. **取到的版本进 hash**：resolver 给出 `1d:...` 时，core 的
//     dataset_snapshot_hash 必须等于「同一份 DatasetSnapshotInput（含版本）」
//     算出的 hash —— 也就是 data 侧 /datasets/resolve 回显的版本能对上号。
//  2. **空不编造**：resolver 返回空时 DataVersion 保持空串，hash 与
//     「未登记版本」逐位相同，状态是 unregistered（如实登记缺口，不假装有版本）。
//  3. **未接线不失败**：resolver 为 nil 时状态是 not_configured，run 照常留痕。
//  4. **失败要响**（CORE-V2-P1A-RESOLVE-AUTH）：resolver 报错（401/403/网络）
//     时 run 失败，错误码 dataset_version_unavailable —— 不再压成 unregistered。
//
// 测的是 recordRunProvenance + 解析助手这条真实写入链（不是自己拼 hash）：
// 「请求长什么样」「版本有没有被穿进去」都在这条链上，单测 builder 证明不了。

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion/pkg/domain"
)

// datasetVersionStub 是 DatasetVersionResolver 的测试替身：记录请求、回放结果。
type datasetVersionStub struct {
	identity DatasetIdentity
	err      error
	reqs     []DatasetVersionRequest
}

func (s *datasetVersionStub) ResolveDatasetIdentity(_ context.Context, req DatasetVersionRequest) (DatasetIdentity, error) {
	s.reqs = append(s.reqs, req)
	if s.err != nil {
		return DatasetIdentity{}, s.err
	}
	return s.identity, nil
}

// datasetIdentityFixture 造一份合成 state + 交易日轴（不起真实回测）：
// dataset 身份只依赖参数、票池、日历与复权口径，跑整轮回测并不能多证明什么。
func datasetIdentityFixture(t *testing.T, opts ...EngineOption) (*Engine, *BacktestState, []time.Time, []string) {
	t.Helper()

	start := time.Date(2024, 3, 4, 0, 0, 0, 0, time.UTC)
	const dayCount = 12
	pool := []string{"600000.SH", "600001.SH"}
	days := make([]time.Time, 0, dayCount)
	for i := 0; i < dayCount; i++ {
		days = append(days, start.AddDate(0, 0, i))
	}

	state := &BacktestState{
		ID: "core-v2-p1a-data-version",
		Params: domain.BacktestParams{
			StrategyName:   "dataset-version-probe",
			StockPool:      pool,
			StartDate:      start,
			EndDate:        start.AddDate(0, 0, dayCount-1),
			InitialCapital: 1_000_000,
			RiskFreeRate:   0.03,
			Kernel:         "go",
			// 生效的成交时点口径由请求解析点写入；builder 拒绝空值。
			FillTiming: contracts.FillTimingNextOpen.String(),
		},
	}

	eng := newTestEngine(t)
	applyOptions(eng, opts)
	return eng, state, days, pool
}

// wantDatasetHash 按 data 侧同一份 DatasetSnapshotInput 复算 hash。
// 分量必须与 buildRunProvenance 逐项同源：RunUniverse、生效区间、引擎固定
// 频率、日历轴、unpinned 复权口径（夹具没有锚点存储）。
func wantDatasetHash(pool []string, start, end time.Time, days []time.Time, dataVersion string) string {
	return contracts.DatasetSnapshotInput{
		Universe:        pool,
		Window:          contracts.DateRange{Start: start, End: end},
		Frequency:       provenanceFrequency,
		DataVersion:     dataVersion,
		Calendar:        days,
		AdjustmentBasis: adjustmentBasisUnpinned,
	}.Hash()
}

func TestDatasetIdentity_DataVersion(t *testing.T) {
	// data 侧 /datasets/resolve 的 metadata.data_version 形状（dataflow §2）。
	const version = "1d:2025-12-31+n=9780#c=3f9a1c0d7b2e4a68"

	t.Run("解析到的版本进 dataset 身份", func(t *testing.T) {
		stub := &datasetVersionStub{identity: DatasetIdentity{DataVersion: version}}
		capture := &provenanceCapture{}
		eng, state, days, pool := datasetIdentityFixture(t,
			WithRunProvenanceWriter(capture),
			WithDatasetVersionResolver(stub),
		)
		require.True(t, eng.HasDatasetVersionResolver(), "注入后取数口必须可见（装配自证）")

		require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop()))
		rec := capture.last(t)

		want := wantDatasetHash(pool, state.Params.StartDate, state.Params.EndDate, days, version)
		assert.Equal(t, want, rec.DatasetSnapshotHash,
			"core 的 dataset_snapshot_hash 必须等于同一份 DatasetSnapshotInput（含 data 版本）算出的 hash")
		assert.NotEqual(t, wantDatasetHash(pool, state.Params.StartDate, state.Params.EndDate, days, ""),
			rec.DatasetSnapshotHash, "填了版本就必须与未登记版本的身份不同")

		require.Len(t, stub.reqs, 1, "每次 run 恰好取一次数据版本")
		req := stub.reqs[0]
		assert.Equal(t, pool, req.Symbols, "票池取 RunUniverse")
		assert.Equal(t, state.Params.StartDate, req.Start)
		assert.Equal(t, state.Params.EndDate, req.End)
		assert.Equal(t, provenanceFrequency, req.Frequency)
		assert.Equal(t, datasetVersionAdjustment, req.Adjustment)
		assert.False(t, req.AsOf.IsZero(), "as_of 必填：data 的 resolve 缺它直接 400")
	})

	t.Run("空白版本不编造", func(t *testing.T) {
		stub := &datasetVersionStub{identity: DatasetIdentity{DataVersion: "   "}}
		capture := &provenanceCapture{}
		eng, state, days, pool := datasetIdentityFixture(t,
			WithRunProvenanceWriter(capture),
			WithDatasetVersionResolver(stub),
		)

		id, status, err := eng.resolveDatasetIdentityForRun(context.Background(), DatasetVersionRequest{})
		require.NoError(t, err, "200 + 空版本是可降级的合法状态")
		assert.Empty(t, id.DataVersion)
		assert.Equal(t, datasetVersionStatusUnregistered, status)

		require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop()),
			"缺数据版本是留痕缺口，不是 run 的失败闸门")
		assert.Equal(t, wantDatasetHash(pool, state.Params.StartDate, state.Params.EndDate, days, ""),
			capture.last(t).DatasetSnapshotHash, "空版本必须原样进 hash（DataVersion 保持空串）")
	})

	t.Run("取数失败让 run 失败（不静默降级）", func(t *testing.T) {
		// CORE-V2-P1A-RESOLVE-AUTH：401/403/网络失败与「data 没登记版本」是
		// 两件事。前者让 run 失败（错误码 dataset_version_unavailable），
		// 否则配错 token 的部署会静默产出「版本未登记」的留痕，无人发现。
		stub := &datasetVersionStub{err: errors.New("data service 401")}
		capture := &provenanceCapture{}
		eng, state, days, pool := datasetIdentityFixture(t,
			WithRunProvenanceWriter(capture),
			WithDatasetVersionResolver(stub),
		)

		id, status, err := eng.resolveDatasetIdentityForRun(context.Background(), DatasetVersionRequest{})
		require.Error(t, err, "鉴权/网络失败必须响，不能压成 unregistered")
		assert.ErrorIs(t, err, ErrDatasetVersionUnavailable)
		assert.Empty(t, id.DataVersion)
		assert.NotEqual(t, datasetVersionStatusUnregistered, status, "失败不是「未登记」这种合法状态")

		err = eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop())
		require.Error(t, err, "取不到版本身份时 run 必须失败")
		assert.ErrorIs(t, err, ErrDatasetVersionUnavailable)
		assert.Zero(t, capture.calls, "失败的 run 不得写出一份「版本未登记」的留痕")
	})

	t.Run("未接线记 not_configured", func(t *testing.T) {
		capture := &provenanceCapture{}
		eng, state, days, pool := datasetIdentityFixture(t, WithRunProvenanceWriter(capture))
		require.False(t, eng.HasDatasetVersionResolver())

		id, status, err := eng.resolveDatasetIdentityForRun(context.Background(), DatasetVersionRequest{})
		require.NoError(t, err)
		assert.Empty(t, id.DataVersion)
		assert.Equal(t, datasetVersionStatusNotConfigured, status)

		require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop()))
		assert.Equal(t, wantDatasetHash(pool, state.Params.StartDate, state.Params.EndDate, days, ""),
			capture.last(t).DatasetSnapshotHash)
	})
}

// TestDatasetIdentity_AuthFailureIsNotUnregistered：鉴权失败不得伪装成「未登记」。
//
// CORE-V2-P1A-RESOLVE-AUTH 的判据：开启 secret 后 core 仍能 resolve；取不到时
// 必须「响」（run 失败），而不是落一条 unregistered 的留痕 —— 后者会让「token
// 配错」和「data 真的没登记版本」在留痕里长得一模一样。
func TestDatasetIdentity_AuthFailureIsNotUnregistered(t *testing.T) {
	authErr := fmt.Errorf("%w: GET /datasets/resolve: status 401", ErrDatasetVersionUnavailable)
	stub := &datasetVersionStub{err: authErr}
	capture := &provenanceCapture{}
	eng, state, days, pool := datasetIdentityFixture(t,
		WithRunProvenanceWriter(capture),
		WithDatasetVersionResolver(stub),
	)

	_, status, err := eng.resolveDatasetIdentityForRun(context.Background(), DatasetVersionRequest{})
	require.ErrorIs(t, err, ErrDatasetVersionUnavailable)
	assert.NotEqual(t, datasetVersionStatusUnregistered, status, "401 不是「data 没登记版本」")
	assert.NotEqual(t, datasetVersionStatusNotConfigured, status, "也不是「本部署没接线」")

	require.ErrorIs(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop()),
		ErrDatasetVersionUnavailable, "鉴权失败必须让 run 失败")
	assert.Zero(t, capture.calls, "失败的 run 不得留痕")
}
