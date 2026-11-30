package backtest

// CORE-V2-P1A-DATA-VERSION-WIRING 的验收腿：数据版本真的进了 dataset 身份。
//
// 要证三件事：
//  1. **取到的版本进 hash**：resolver 给出 `1d:...` 时，core 的
//     dataset_snapshot_hash 必须等于「同一份 DatasetSnapshotInput（含版本）」
//     算出的 hash —— 也就是 data 侧 /datasets/resolve 回显的版本能对上号。
//  2. **空不编造**：resolver 返回空 / 报错时 DataVersion 保持空串，hash 与
//     「未登记版本」逐位相同，状态是 unregistered（如实登记缺口，不假装有版本）。
//  3. **未接线不失败**：resolver 为 nil 时状态是 not_configured，run 照常留痕。
//
// 测的是 recordRunProvenance + 解析助手这条真实写入链（不是自己拼 hash）：
// 「请求长什么样」「版本有没有被穿进去」都在这条链上，单测 builder 证明不了。

import (
	"context"
	"errors"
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
	version string
	err     error
	reqs    []DatasetVersionRequest
}

func (s *datasetVersionStub) ResolveDataVersion(_ context.Context, req DatasetVersionRequest) (string, error) {
	s.reqs = append(s.reqs, req)
	if s.err != nil {
		return "", s.err
	}
	return s.version, nil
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
		stub := &datasetVersionStub{version: version}
		capture := &provenanceCapture{}
		eng, state, days, pool := datasetIdentityFixture(t,
			WithRunProvenanceWriter(capture),
			WithDatasetVersionResolver(stub),
		)
		require.True(t, eng.HasDatasetVersionResolver(), "注入后取数口必须可见（装配自证）")

		require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, zerolog.Nop()))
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
		stub := &datasetVersionStub{version: "   "}
		capture := &provenanceCapture{}
		eng, state, days, pool := datasetIdentityFixture(t,
			WithRunProvenanceWriter(capture),
			WithDatasetVersionResolver(stub),
		)

		got, status := eng.resolveDataVersionForRun(context.Background(), DatasetVersionRequest{})
		assert.Empty(t, got)
		assert.Equal(t, datasetVersionStatusUnregistered, status)

		require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, zerolog.Nop()),
			"缺数据版本是留痕缺口，不是 run 的失败闸门")
		assert.Equal(t, wantDatasetHash(pool, state.Params.StartDate, state.Params.EndDate, days, ""),
			capture.last(t).DatasetSnapshotHash, "空版本必须原样进 hash（DataVersion 保持空串）")
	})

	t.Run("取数失败不阻断 run", func(t *testing.T) {
		stub := &datasetVersionStub{err: errors.New("data service 503")}
		capture := &provenanceCapture{}
		eng, state, days, pool := datasetIdentityFixture(t,
			WithRunProvenanceWriter(capture),
			WithDatasetVersionResolver(stub),
		)

		got, status := eng.resolveDataVersionForRun(context.Background(), DatasetVersionRequest{})
		assert.Empty(t, got)
		assert.Equal(t, datasetVersionStatusUnregistered, status)

		require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, zerolog.Nop()),
			"与 risk 规则不同：取不到数据版本只记缺口，不让 run 失败")
		assert.Equal(t, wantDatasetHash(pool, state.Params.StartDate, state.Params.EndDate, days, ""),
			capture.last(t).DatasetSnapshotHash)
	})

	t.Run("未接线记 not_configured", func(t *testing.T) {
		capture := &provenanceCapture{}
		eng, state, days, pool := datasetIdentityFixture(t, WithRunProvenanceWriter(capture))
		require.False(t, eng.HasDatasetVersionResolver())

		got, status := eng.resolveDataVersionForRun(context.Background(), DatasetVersionRequest{})
		assert.Empty(t, got)
		assert.Equal(t, datasetVersionStatusNotConfigured, status)

		require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, zerolog.Nop()))
		assert.Equal(t, wantDatasetHash(pool, state.Params.StartDate, state.Params.EndDate, days, ""),
			capture.last(t).DatasetSnapshotHash)
	})
}
