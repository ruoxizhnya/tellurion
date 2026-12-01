package champion

// I-V44.P6 / E-V44-3 判据：V1 冻结语义真的生效。
//
// 每条用例钉一个失败面：
//  1. **冻结后写入被拒**：覆盖身份、标记阶段等价物、放进可晋级范围三条路径
//     分别被拒；对 V2 对象的写入不受影响；
//  2. **解冻需审计**：人 / 原因 / 依据坐标缺一即拒且仍冻结；审计齐全才解冻；
//  3. **读面可查原因**：State/Explain 直接回答「谁冻的、何时、为什么」；
//  4. **重启不自然解冻**：同一份持久日志重建仍然是冻结；篡改日志（无审计
//     解冻、解冻先于冻结、读日志失败）一律报错，绝不降级成「未冻结」。

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// memoryFreezeStore 是测试用的持久日志替身（生产必须注入真正的持久实现）。
type memoryFreezeStore struct {
	mu     sync.Mutex
	events []FreezeEvent
	fail   bool
}

func (s *memoryFreezeStore) Events(context.Context) ([]FreezeEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return nil, errors.New("存储不可用")
	}
	return append([]FreezeEvent(nil), s.events...), nil
}

func (s *memoryFreezeStore) Append(_ context.Context, event FreezeEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
	return nil
}

// freezeTime 是冻结动作的固定时刻（不用墙钟）。
var freezeTime = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func newFrozenGate(t *testing.T) (*V1Freeze, *memoryFreezeStore, Identity) {
	t.Helper()
	store := &memoryFreezeStore{}
	gate, err := NewV1Freeze(store)
	require.NoError(t, err)
	identity := candidateIdentity()
	require.NoError(t, gate.Freeze(context.Background(), FreezeRecord{
		StrategyID:   identity.StrategyRef,
		IdentityHash: "sha256:" + strings.Repeat("a", 64),
		Actor:        "risk-owner@ops",
		Reason:       "V1 五要素验收完成，冻结为唯一权威",
		Reference:    "evidence:E-V44-3/freeze-001",
		At:           freezeTime,
	}))
	return gate, store, identity
}

func TestV1Freeze(t *testing.T) {
	ctx := context.Background()

	t.Run("冻结后写入被拒", func(t *testing.T) {
		gate, _, identity := newFrozenGate(t)
		target := identity.StrategyRef

		identityWrite := gate.Guard(ctx, V1Write{TargetID: target, Kind: V1WriteIdentity, Author: "v2-param-pack"})
		require.Error(t, identityWrite)
		require.True(t, errors.Is(identityWrite, ErrV1Frozen), "覆盖已冻结 V1 的身份必须被拒，实际 %v", identityWrite)

		stageWrite := gate.Guard(ctx, V1Write{TargetID: target, Kind: V1WriteStage, Stage: StageProduction, Author: "v2-param-pack"})
		require.Error(t, stageWrite)
		require.True(t, errors.Is(stageWrite, ErrV1Frozen), "把 V1 标成阶段等价物必须被拒，实际 %v", stageWrite)
		require.Contains(t, stageWrite.Error(), string(StageProduction), "拒绝原因要点名被写入的阶段")

		promotionWrite := gate.Guard(ctx, V1Write{TargetID: target, Kind: V1WritePromotion, Author: "registry"})
		require.Error(t, promotionWrite)
		require.True(t, errors.Is(promotionWrite, ErrV1Frozen), "把 V1 放进可晋级范围必须被拒，实际 %v", promotionWrite)

		// 冻结只约束 V1 自己：V2 对象的写入不受影响。
		require.NoError(t, gate.Guard(ctx, V1Write{TargetID: "v2:param-pack@v2", Kind: V1WriteIdentity, Author: "v2-param-pack"}))

		// 读面：可晋级范围里不得出现 V1。
		promotable, err := gate.FilterPromotable(ctx, []string{target, "v2:param-pack@v2"})
		require.NoError(t, err)
		require.Equal(t, []string{"v2:param-pack@v2"}, promotable, "冻结的 V1 不得出现在可晋级范围")
	})

	t.Run("解冻需审计", func(t *testing.T) {
		gate, store, _ := newFrozenGate(t)

		unaudited := gate.Unfreeze(ctx, UnfreezeRequest{
			Actor: "ops@oncall",
			At:    freezeTime.Add(time.Hour),
		})
		require.Error(t, unaudited)
		require.True(t, errors.Is(unaudited, ErrUnfreezeAuditMissing), "缺原因与依据必须报审计缺失，实际 %v", unaudited)
		frozen, err := gate.Frozen(ctx)
		require.NoError(t, err)
		require.True(t, frozen, "审计不全的解冻不得改变状态")

		// 无人、无原因、无坐标、无时刻 —— 逐一都要拒绝。
		for name, request := range map[string]UnfreezeRequest{
			"缺 actor":     {Reason: "复审通过", Reference: "ref", At: freezeTime.Add(time.Hour)},
			"缺 reason":    {Actor: "ops@oncall", Reference: "ref", At: freezeTime.Add(time.Hour)},
			"缺 reference": {Actor: "ops@oncall", Reason: "复审通过", At: freezeTime.Add(time.Hour)},
			"缺 at":        {Actor: "ops@oncall", Reason: "复审通过", Reference: "ref"},
		} {
			err := gate.Unfreeze(ctx, request)
			require.Error(t, err, "%s 的解冻必须被拒", name)
			require.True(t, errors.Is(err, ErrUnfreezeAuditMissing), "%s 应报审计缺失，实际 %v", name, err)
		}

		audited := gate.Unfreeze(ctx, UnfreezeRequest{
			Actor:     "risk-owner@ops",
			Reason:    "复审通过，V1 重新开放",
			Reference: "evidence:E-V44-3/unfreeze-001",
			At:        freezeTime.Add(2 * time.Hour),
		})
		require.NoError(t, audited, "审计齐全的解冻应放行")

		frozen, err = gate.Frozen(ctx)
		require.NoError(t, err)
		require.False(t, frozen)

		events, err := store.Events(ctx)
		require.NoError(t, err)
		require.Len(t, events, 2)
		require.Equal(t, FreezeEventUnfreeze, events[1].Kind)
		require.Equal(t, "risk-owner@ops", events[1].Actor)
		require.Equal(t, "evidence:E-V44-3/unfreeze-001", events[1].Reference)

		// 未冻结时再解冻是错误，不是无操作。
		err = gate.Unfreeze(ctx, UnfreezeRequest{Actor: "a", Reason: "b", Reference: "c", At: freezeTime.Add(3 * time.Hour)})
		require.True(t, errors.Is(err, ErrNotFrozen), "未冻结的解冻必须报 ErrNotFrozen，实际 %v", err)
	})

	t.Run("读面可查原因", func(t *testing.T) {
		gate, _, identity := newFrozenGate(t)
		state, err := gate.State(ctx)
		require.NoError(t, err)
		require.True(t, state.Frozen)
		require.Equal(t, identity.StrategyRef, state.StrategyID)
		require.Equal(t, freezeTime, state.Since)
		require.Equal(t, "risk-owner@ops", state.Actor, "读面必须回答谁冻的")
		require.Equal(t, "V1 五要素验收完成，冻结为唯一权威", state.Reason, "读面必须回答为什么冻结")

		explain := state.Explain()
		require.Contains(t, explain, "冻结")
		require.Contains(t, explain, state.Reason, "Explain 必须带原因")
		require.Contains(t, explain, state.Actor, "Explain 必须带执行人")
		require.Contains(t, explain, state.IdentityHash, "Explain 必须带身份 hash（冻的是哪个版本）")

		require.NoError(t, gate.Unfreeze(ctx, UnfreezeRequest{
			Actor: "risk-owner@ops", Reason: "复审通过", Reference: "evidence:E-V44-3/unfreeze-002",
			At: freezeTime.Add(time.Hour),
		}))
		state, err = gate.State(ctx)
		require.NoError(t, err)
		require.False(t, state.Frozen)
		require.Equal(t, freezeTime.Add(time.Hour), state.UnfrozenAt, "读面必须回答何时解冻")
		require.Contains(t, state.Explain(), "解冻")
	})

	t.Run("重启不自然解冻，篡改日志不放行", func(t *testing.T) {
		_, store, _ := newFrozenGate(t)

		// 同一份持久日志重建 = 仍是冻结（重启不是解冻动作）。
		rebuilt, err := NewV1Freeze(store)
		require.NoError(t, err)
		frozen, err := rebuilt.Frozen(ctx)
		require.NoError(t, err)
		require.True(t, frozen, "重启后重放同一日志必须仍是冻结")

		// 无审计的解冻事件写进日志（模拟绕过 API 直接改存储）：整份状态不可信。
		tampered := &memoryFreezeStore{events: []FreezeEvent{
			{Kind: FreezeEventFreeze, StrategyID: "x", IdentityHash: "sha256:" + strings.Repeat("a", 64),
				Actor: "ops", Reason: "冻结", At: freezeTime},
			{Kind: FreezeEventUnfreeze, StrategyID: "x", Actor: "ops", At: freezeTime.Add(time.Hour)},
		}}
		tamperedGate, err := NewV1Freeze(tampered)
		require.NoError(t, err)
		_, err = tamperedGate.Frozen(ctx)
		require.Error(t, err, "无审计的解冻事件必须让状态不可判定，不能悄悄解冻")
		require.True(t, errors.Is(err, ErrFreezeInvalid), "实际 %v", err)

		// 解冻先于冻结：日志自相矛盾，拒绝。
		outOfOrder := &memoryFreezeStore{events: []FreezeEvent{
			{Kind: FreezeEventUnfreeze, StrategyID: "x", Actor: "ops", Reason: "r", Reference: "ref", At: freezeTime},
		}}
		outOfOrderGate, err := NewV1Freeze(outOfOrder)
		require.NoError(t, err)
		_, err = outOfOrderGate.State(ctx)
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrFreezeInvalid), "实际 %v", err)

		// 日志读失败 ≠ 未冻结。
		broken := &memoryFreezeStore{fail: true}
		brokenGate, err := NewV1Freeze(broken)
		require.NoError(t, err)
		_, err = brokenGate.Frozen(ctx)
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrFreezeStoreMissing), "读日志失败必须报不可判定，实际 %v", err)

		// 没有日志的构造必须拒绝。
		_, err = NewV1Freeze(nil)
		require.True(t, errors.Is(err, ErrFreezeStoreMissing), "实际 %v", err)
	})
}
