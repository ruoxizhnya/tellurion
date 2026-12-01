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

// TestProductionStageSource_DoesNotFabricateEvidence 钉住一条**已知边界**，而不是
// 让它在用例里看起来像通路：
//
// 生产读面 `factorStageSource.Snapshot` 只把账本六态投影成阶段，证据包恒为零值
// （它不猜影子对照 / OOS 结论 / V1 五要素的坐标）。于是真实 HTTP 路径
// （`/transitions/{to}`）上，任何晋级都会被阶段闸门以 `missing_evidence` 拒绝，
// 并逐项点名缺的是哪类证据 —— 这可预期、可观测，但不是「通过」。
//
// 之所以要单列：handler 用例走的是会造证据的假 source，绿起来的是判定带出，
// 不是生产通路。这条断言的另一半作用是防回退 —— 如果哪天有人让 Snapshot 凭空
// 造出证据（或把「账本里有 approved」当成「影子做完了」），这里会红。
//
// 证据源（都还没有读面）：strategy 登记面的 run_spec/seed/窗口、analytics 的影子
// 对照报告、orchestration 的 OOS 结论正文、E-V44 的 V1 五要素验收报告。
func TestProductionStageSource_DoesNotFabricateEvidence(t *testing.T) {
	ctx := context.Background()
	source := newFactorStageSource(newFactorLedger(
		&fakeFactorRegistrationLoader{regs: []domain.FactorRegistration{
			testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved),
		}}))

	snapshot, err := source.Snapshot(ctx, string(cdom.FactorMomentum))
	require.NoError(t, err)
	require.Equal(t, champion.StageShadow, snapshot.Stage)

	// 证据包必须是零值：读面只回答阶段，不回答证据。
	require.Equal(t, champion.StageRequest{}, snapshot.Evidence,
		"读面不得凭空造证据：账本只知道阶段，不知道影子/OOS/V1 的坐标")

	decision := champion.NewStageGate().Evaluate(champion.StageRequest{
		StrategyID: string(cdom.FactorMomentum),
		From:       snapshot.Stage,
		To:         champion.StageProduction,
		Identity:   snapshot.Evidence.Identity,
		Shadow:     snapshot.Evidence.Shadow,
		OOS:        snapshot.Evidence.OOS,
		V1:         snapshot.Evidence.V1,
	})

	require.False(t, decision.Allowed, "真实读面当前不可能放行：这是已知边界，不是缺陷的掩饰")
	missing := decision.MissingEvidenceNames()
	for _, kind := range []string{"strategy_identity", "shadow_comparison", "oos_conclusion"} {
		require.Contains(t, missing, kind,
			"缺证据必须逐项点名 %s，实际 %v", kind, missing)
	}
	require.True(t, containsMissingPrefix(missing, "v1_elements."),
		"V1 五要素也必须逐项点名，实际 %v", missing)
}

// containsMissingPrefix 判断 missing 里是否有以 prefix 开头的一项。
func containsMissingPrefix(missing []string, prefix string) bool {
	for _, name := range missing {
		if len(name) >= len(prefix) && name[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}
