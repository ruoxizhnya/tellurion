package backtest

// CORE-V2-P1A-DATASET-HASH-PARITY 的验收腿：同一请求下，core 算出的
// dataset_snapshot_hash 必须与 data 侧 /datasets/resolve 回显的 dataset_hash
// **逐字节相等**，且不靠任何一侧单方面改写口径达成。
//
// 口径来源（2026-11-30 与 data 侧同批确认）：
//   - `metadata.adjustment_basis`：裸口径（qfq/hfq/none，无 `+` 后缀）；
//   - `metadata.calendar_hash`：与真正进 data 侧 hash 的日历同源，即
//     contracts.CalendarHash(days) 的输出。
//
// core 的做法是「取回显值 + 核对日历」而不是自己另算一份：
//   - adjustment_basis 原样填进 DatasetSnapshotInput（同一来源）；
//   - calendar_hash 在契约里由 Calendar 派生（DatasetSnapshotInput 没有独立
//     的 calendar_hash 字段），所以 core 用 data 回显值核对本仓交易日轴：
//     不一致 ⇒ 响（ErrDatasetCalendarMismatch），不静默产出「看起来对」的
//     hash —— 两侧日历不同时，任何相等都只是巧合。

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
)

// dataSideDatasetHash 按 data 侧同一份 DatasetSnapshotInput 复算 dataset_hash。
//
// 这里刻意用**契约本身的 Hash()**，而不是手搓字符串：两侧对拍的意义在于
// 「同一份输入 ⇒ 同一份身份」，把算法复制一遍只会证明复制没错。
func dataSideDatasetHash(pool []string, start, end time.Time, days []time.Time, dataVersion, adjustmentBasis string) string {
	return contracts.DatasetSnapshotInput{
		Universe:        pool,
		Window:          contracts.DateRange{Start: start, End: end},
		Frequency:       provenanceFrequency,
		DataVersion:     dataVersion,
		Calendar:        days,
		AdjustmentBasis: adjustmentBasis,
	}.Hash()
}

func TestDatasetHashParity_CrossRepo(t *testing.T) {
	// data 侧 /datasets/resolve 的两个回显分量（与 data 仓用例同一形状）。
	const (
		version = "1d:2025-12-31+n=9780#c=3f9a1c0d7b2e4a68"
		basis   = "qfq"
	)

	capture := &provenanceCapture{}
	eng, state, days, pool := datasetIdentityFixture(t, WithRunProvenanceWriter(capture))
	eng.SetDatasetVersionResolver(&datasetVersionStub{identity: DatasetIdentity{
		DataVersion:     version,
		AdjustmentBasis: basis,
		CalendarHash:    contracts.CalendarHash(days),
	}})

	require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop()))
	rec := capture.last(t)

	want := dataSideDatasetHash(pool, state.Params.StartDate, state.Params.EndDate, days, version, basis)
	if want != rec.DatasetSnapshotHash {
		t.Logf("分量 diff：core=%s data=%s（universe=%v window=%s..%s frequency=%s data_version=%s adjustment_basis=%s）",
			rec.DatasetSnapshotHash, want, pool,
			state.Params.StartDate.Format(time.RFC3339), state.Params.EndDate.Format(time.RFC3339),
			provenanceFrequency, version, basis)
	}
	assert.Equal(t, want, rec.DatasetSnapshotHash,
		"同一请求下 core 与 data 的 dataset 身份必须逐字节相等")

	// 与旧口径（core 自己带锚点摘要的 qfq+unpinned）必须不同：否则这条用例
	// 无法证明「填的是 data 回显值」，只证明了两边都用了同一个默认值。
	legacy := dataSideDatasetHash(pool, state.Params.StartDate, state.Params.EndDate, days, version, adjustmentBasisUnpinned)
	assert.NotEqual(t, legacy, rec.DatasetSnapshotHash,
		"core 必须使用 data 回显的裸口径，而不是继续用自己的 qfq+unpinned")
}

func TestDatasetHashParity_CalendarMismatchIsLoud(t *testing.T) {
	// 两侧日历不同（少一天）⇒ 不能装作对上了：直接失败并点名分量。
	capture := &provenanceCapture{}
	eng, state, days, pool := datasetIdentityFixture(t, WithRunProvenanceWriter(capture))
	eng.SetDatasetVersionResolver(&datasetVersionStub{identity: DatasetIdentity{
		DataVersion:     "1d:x+n=1#c=aa",
		AdjustmentBasis: "qfq",
		CalendarHash:    contracts.CalendarHash(days[:len(days)-1]),
	}})

	err := eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop())
	require.ErrorIs(t, err, ErrDatasetCalendarMismatch,
		"日历不一致必须响，而不是靠某一侧改写口径蒙一个相等")
	assert.Zero(t, capture.calls, "核对失败的 run 不得写留痕")
}

func TestDatasetHashParity_LegacyRunUntouched(t *testing.T) {
	// 旧口径写下的身份在新口径启用后不得被重算 / 回填：
	// 已落库的行按原值读出，新口径只影响**新** run。
	capture := &provenanceCapture{}
	eng, state, days, pool := datasetIdentityFixture(t, WithRunProvenanceWriter(capture))

	// ① 旧口径（未接线取数口）：qfq+unpinned，与历史 run 同形。
	require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop()))
	require.Len(t, capture.recs, 1)
	legacyHash := capture.recs[0].DatasetSnapshotHash

	// ② 新口径（data 回显裸口径 + 同期日历）。
	eng.SetDatasetVersionResolver(&datasetVersionStub{identity: DatasetIdentity{
		DataVersion:     "1d:x+n=1#c=aa",
		AdjustmentBasis: "qfq",
		CalendarHash:    contracts.CalendarHash(days),
	}})
	require.NoError(t, eng.recordRunProvenance(context.Background(), state, days, pool, nil, nil, zerolog.Nop()))
	require.Len(t, capture.recs, 2)

	assert.Equal(t, legacyHash, capture.recs[0].DatasetSnapshotHash,
		"旧 run 的 dataset_snapshot_hash 必须逐字节不变（不重算、不回填）")
	assert.NotEqual(t, legacyHash, capture.recs[1].DatasetSnapshotHash,
		"新口径只作用于新 run")
}
