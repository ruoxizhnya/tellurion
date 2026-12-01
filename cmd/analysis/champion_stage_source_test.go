package main

// I-V43.P1 接线判据：因子登记账本 → 闸门阶段的投影。
//
//  1. 已登记：账本状态按唯一映射表投影出真实阶段（production/approved/...）；
//  2. 未登记：ErrChampionStageNotRegistered（⇒ 404），不是 draft；
//  3. 已退役：ErrChampionStageUnmapped（⇒ 503 + 专用 code），不是 draft；
//  4. 账本不可读：普通错误（⇒ 503 stage_source_unavailable），不是 draft。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/internal/champion"
	"tellurion/pkg/domain"
)

func TestFactorStageSource(t *testing.T) {
	ctx := context.Background()

	loaderFor := func(regs ...domain.FactorRegistration) *fakeFactorRegistrationLoader {
		return &fakeFactorRegistrationLoader{regs: regs}
	}

	t.Run("已登记：账本状态投影出真实阶段", func(t *testing.T) {
		cases := []struct {
			status domain.RegistrationStatus
			want   champion.Stage
		}{
			{domain.RegistrationDraft, champion.StageDraft},
			{domain.RegistrationScreened, champion.StageDraft},
			{domain.RegistrationValidated, champion.StageDraft},
			{domain.RegistrationRolledBack, champion.StageDraft},
			{domain.RegistrationApproved, champion.StageShadow},
			{domain.RegistrationProduction, champion.StageProduction},
		}
		for _, tc := range cases {
			registration := testFactorRegistration(cdom.FactorMomentum, tc.status)
			if tc.status == domain.RegistrationRolledBack {
				// 回滚行必须带审计留痕（谁/何时），否则账本加载就会拒绝。
				at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
				registration.RolledBackAt = &at
				registration.RolledBackBy = "carol"
			}
			source := newFactorStageSource(newFactorLedger(loaderFor(registration)))
			require.NotNil(t, source)
			snapshot, err := source.Snapshot(ctx, string(cdom.FactorMomentum))
			require.NoError(t, err, "状态 %s 应可投影", tc.status)
			require.Equal(t, tc.want, snapshot.Stage, "状态 %s 应投影为 %s", tc.status, tc.want)
		}
	})

	t.Run("未登记：可判为未登记，不是 draft", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(loaderFor(testFactorRegistration(cdom.FactorMomentum, domain.RegistrationProduction))))
		_, err := source.Snapshot(ctx, string(cdom.FactorValue))
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrChampionStageNotRegistered), "实际 %v", err)
	})

	t.Run("已退役：可判为不可投影，不是 draft", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(loaderFor(testFactorRegistration(cdom.FactorMomentum, domain.RegistrationRetired))))
		_, err := source.Snapshot(ctx, string(cdom.FactorMomentum))
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrChampionStageUnmapped), "实际 %v", err)
	})

	t.Run("账本不可读：普通错误，不可判成未登记或 draft", func(t *testing.T) {
		loader := &fakeFactorRegistrationLoader{err: errors.New("db down")}
		source := newFactorStageSource(newFactorLedger(loader))
		_, err := source.Snapshot(ctx, string(cdom.FactorMomentum))
		require.Error(t, err)
		require.False(t, errors.Is(err, ErrChampionStageNotRegistered))
		require.False(t, errors.Is(err, ErrChampionStageUnmapped))
	})

	t.Run("账本未接线：构造为空，由 handler 503 兜底", func(t *testing.T) {
		require.Nil(t, newFactorStageSource(nil))
	})
}
