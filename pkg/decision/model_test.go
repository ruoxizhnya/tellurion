package decision

// I-V01.P1（E-V01-1）判据：决策记录的身份最小集。
//
// 一条决策记录要能回答五个问题：谁、何时、基于什么输入、依据什么证据、
// 结论是什么。缺任何一项都会让「这条订单为什么下」无法回查 ——
// 因此**缺项即拒绝构造**，尤其 `info_set_hash`（信息集身份）缺失时：
// 没有它就无法复现「当时能看到什么」，回测结论不可证。

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

const (
	testInfoSetHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testDataHash    = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

func testEvidence() cdom.EvidenceRef {
	return cdom.EvidenceRef{
		Source:      "data-service",
		Dataset:     "market.ohlcv_daily_qfq",
		Key:         "600000.SH@2026-03-02",
		AsOf:        "2026-03-02T08:00:00Z",
		ContentHash: testDataHash,
	}
}

// validRecord 是一条可构造的决策记录。
func validRecord() DecisionRecord {
	asOf := time.Date(2026, 3, 2, 1, 30, 0, 0, time.UTC)
	return DecisionRecord{
		ID:        "dec-0001",
		CreatedAt: asOf.Add(time.Minute),
		AsOf:      asOf,
		Actor:     "agent:research",
		Input: InputSummary{
			DatasetSnapshotHash: testDataHash,
			FactorSetHash:       testInfoSetHash,
			InfoSetHash:         testInfoSetHash,
		},
		Hypothesis: "低估值因子在横盘期仍有超额",
		Rationale:  "往年同期同因子 IC 稳定",
		ParamPackage: cdom.ParamPackageRef{
			ID:          "pkg-lowpe",
			VersionHash: "v3-abc",
		},
		EffectiveParams: map[string]any{"lookback": 20, "threshold": 0.5, "enabled": true},
		EvidenceRefs:    []cdom.EvidenceRef{testEvidence()},
		State:           DecisionStateProposed,
	}
}

func TestDecisionRecord(t *testing.T) {
	t.Parallel()

	t.Run("完整记录可构造", func(t *testing.T) {
		t.Parallel()
		rec, err := NewDecisionRecord(validRecord())
		require.NoError(t, err)
		assert.Equal(t, "dec-0001", rec.ID)
		assert.Equal(t, DecisionStateProposed, rec.State)
	})

	t.Run("决策 id 是 32 位小写 hex 且不重复", func(t *testing.T) {
		t.Parallel()
		seen := make(map[string]bool, 64)
		for i := 0; i < 64; i++ {
			id, err := NewDecisionID()
			require.NoError(t, err)
			require.Len(t, id, 32)
			assert.Equal(t, strings.ToLower(id), id, "id 必须是小写 hex")
			for _, r := range id {
				require.True(t, strings.ContainsRune("0123456789abcdef", r), "id 含非 hex 字符 %q", r)
			}
			require.False(t, seen[id], "生成了重复的决策 id %q", id)
			seen[id] = true
		}
	})

	t.Run("缺项即拒绝构造", func(t *testing.T) {
		t.Parallel()
		cases := map[string]func(r *DecisionRecord){
			"缺 id":                func(r *DecisionRecord) { r.ID = "" },
			"缺 created_at":        func(r *DecisionRecord) { r.CreatedAt = time.Time{} },
			"缺 as_of":             func(r *DecisionRecord) { r.AsOf = time.Time{} },
			"缺 actor":             func(r *DecisionRecord) { r.Actor = "" },
			"缺假设":                 func(r *DecisionRecord) { r.Hypothesis = "" },
			"缺参数包 id":             func(r *DecisionRecord) { r.ParamPackage.ID = "" },
			"缺参数包版本":              func(r *DecisionRecord) { r.ParamPackage.VersionHash = "" },
			"缺证据":                 func(r *DecisionRecord) { r.EvidenceRefs = nil },
			"证据 hash 形状非法":        func(r *DecisionRecord) { r.EvidenceRefs[0].ContentHash = "not-a-hash" },
			"状态不在词表内":             func(r *DecisionRecord) { r.State = "done" },
			"created_at 早于 as_of": func(r *DecisionRecord) { r.CreatedAt = r.AsOf.Add(-time.Second) },
			"生效参数含嵌套结构":           func(r *DecisionRecord) { r.EffectiveParams = map[string]any{"nested": map[string]any{"x": 1}} },
			"生效参数含空键":             func(r *DecisionRecord) { r.EffectiveParams = map[string]any{"": 1} },
		}
		for name, breakIt := range cases {
			breakIt := breakIt
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				rec := validRecord()
				breakIt(&rec)
				_, err := NewDecisionRecord(rec)
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrDecisionInvalid), "应归到 ErrDecisionInvalid，得到 %v", err)
			})
		}
	})

	t.Run("info_set_hash 缺失/形状非法时拒绝构造", func(t *testing.T) {
		t.Parallel()
		missing := validRecord()
		missing.Input.InfoSetHash = ""
		_, err := NewDecisionRecord(missing)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "info_set_hash",
			"错误信息必须点名 info_set_hash —— 它是「当时能看到什么」的身份")
		assert.True(t, errors.Is(err, ErrDecisionInvalid))

		short := validRecord()
		short.Input.InfoSetHash = "abc123"
		_, err = NewDecisionRecord(short)
		assert.True(t, errors.Is(err, ErrDecisionInvalid))

		missingData := validRecord()
		missingData.Input.DatasetSnapshotHash = ""
		_, err = NewDecisionRecord(missingData)
		assert.True(t, errors.Is(err, ErrDecisionInvalid), "输入摘要缺数据集身份必须拒绝")
	})

	t.Run("JSON 往返保持身份", func(t *testing.T) {
		t.Parallel()
		rec, err := NewDecisionRecord(validRecord())
		require.NoError(t, err)

		raw, err := json.Marshal(rec)
		require.NoError(t, err)

		var back DecisionRecord
		require.NoError(t, json.Unmarshal(raw, &back))

		assert.Equal(t, rec.ID, back.ID)
		assert.True(t, rec.AsOf.Equal(back.AsOf), "as_of 往返漂移")
		assert.True(t, rec.CreatedAt.Equal(back.CreatedAt), "created_at 往返漂移")
		assert.Equal(t, rec.Input, back.Input, "输入摘要往返漂移")
		assert.Equal(t, rec.EvidenceRefs, back.EvidenceRefs, "证据引用往返漂移")
		assert.NoError(t, back.Validate(), "往返后的记录必须仍然合法")
	})

	t.Run("记录被克隆后互不影响", func(t *testing.T) {
		t.Parallel()
		rec, err := NewDecisionRecord(validRecord())
		require.NoError(t, err)

		clone := rec.Clone()
		clone.EffectiveParams["lookback"] = 999
		clone.EvidenceRefs[0].Key = "tampered"

		assert.Equal(t, 20, rec.EffectiveParams["lookback"], "克隆共享了生效参数 map")
		assert.NotEqual(t, "tampered", rec.EvidenceRefs[0].Key, "克隆共享了证据切片")
	})

	t.Run("假设 → 意图 → 决策记录", func(t *testing.T) {
		t.Parallel()
		env := cdom.IntentEnvelope{
			Hypothesis: "低估值因子在横盘期仍有超额",
			Rationale:  "历史 IC 稳定",
			ParamPackage: cdom.ParamPackageRef{
				ID:          "pkg-lowpe",
				VersionHash: "v3-abc",
			},
			TargetPortfolio: []cdom.TargetHolding{{Symbol: "600000.SH", Weight: 0.3}},
			EvidenceRefs:    []cdom.EvidenceRef{testEvidence()},
		}
		intent, err := NewIntent(env)
		require.NoError(t, err)

		rec, err := RecordFromIntent(intent, validRecord())
		require.NoError(t, err)
		assert.Equal(t, env.Hypothesis, rec.Hypothesis, "决策记录的假设必须来自意图")
		assert.Equal(t, env.ParamPackage, rec.ParamPackage, "参数包引用必须来自意图")
		assert.Equal(t, env.EvidenceRefs, rec.EvidenceRefs, "证据引用必须来自意图")
	})
}
