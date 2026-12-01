package main

// I-V43.P1 接线判据：因子登记账本 → 闸门阶段；B3：四类证据的合并三态。
//
//  1. 已登记：账本状态按唯一映射表投影出真实阶段（production/approved/...）；
//  2. 未登记：ErrChampionStageNotRegistered（⇒ 404），不是 draft；
//  3. 已退役：ErrChampionStageUnmapped（⇒ 503 + 专用 code），不是 draft；
//  4. 账本不可读：普通错误（⇒ 503 stage_source_unavailable），不是 draft；
//  5. 证据：能诚实映射的填真值，映射不了的报 absent / unavailable 并写清原因，
//     **不补零值结构**；端点的 503 传导成 unavailable，不折成 absent。

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/evidence"

	"tellurion/internal/champion"
	"tellurion/pkg/domain"
)

// fakeChampionEvidencePackReader 是证据包读面的替身（可注入包与错误）。
type fakeChampionEvidencePackReader struct {
	pack evidence.Pack
	err  error
}

func (f *fakeChampionEvidencePackReader) Pack(context.Context, string) (evidence.Pack, error) {
	return f.pack, f.err
}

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
			source := newFactorStageSource(newFactorLedger(loaderFor(registration)), nil)
			require.NotNil(t, source)
			snapshot, err := source.Snapshot(ctx, string(cdom.FactorMomentum), "")
			require.NoError(t, err, "状态 %s 应可投影", tc.status)
			require.Equal(t, tc.want, snapshot.Stage, "状态 %s 应投影为 %s", tc.status, tc.want)
		}
	})

	t.Run("未登记：可判为未登记，不是 draft", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(loaderFor(testFactorRegistration(cdom.FactorMomentum, domain.RegistrationProduction))), nil)
		_, err := source.Snapshot(ctx, string(cdom.FactorValue), "")
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrChampionStageNotRegistered), "实际 %v", err)
	})

	t.Run("已退役：可判为不可投影，不是 draft", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(loaderFor(testFactorRegistration(cdom.FactorMomentum, domain.RegistrationRetired))), nil)
		_, err := source.Snapshot(ctx, string(cdom.FactorMomentum), "")
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrChampionStageUnmapped), "实际 %v", err)
	})

	t.Run("账本不可读：普通错误，不可判成未登记或 draft", func(t *testing.T) {
		loader := &fakeFactorRegistrationLoader{err: errors.New("db down")}
		source := newFactorStageSource(newFactorLedger(loader), nil)
		_, err := source.Snapshot(ctx, string(cdom.FactorMomentum), "")
		require.Error(t, err)
		require.False(t, errors.Is(err, ErrChampionStageNotRegistered))
		require.False(t, errors.Is(err, ErrChampionStageUnmapped))
	})

	t.Run("账本未接线：构造为空，由 handler 503 兜底", func(t *testing.T) {
		require.Nil(t, newFactorStageSource(nil, nil))
	})
}

// TestFactorStageSource_EvidenceClasses 钉住 B3 的合并口径：四类逐类给状态，
//
//   - identity 来自因子登记面（七项不齐 ⇒ absent + 原因点名缺哪几项）；
//   - shadow / oos 来自证据包（absent / unavailable 各自保留原因，present
//     在 core 这一层也只能是 unavailable —— 包不携带结论字段）；
//   - v1 来自 E-V44 验收（报告缺三项 ⇒ absent + 原因）；
//   - 缺 run 坐标 / 未接线 / 读取失败 ⇒ unavailable，**不是** absent。
func TestFactorStageSource_EvidenceClasses(t *testing.T) {
	ctx := context.Background()
	name := string(cdom.FactorMomentum)
	registration := testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved)

	statusOf := func(classes []championEvidenceClass, class evidence.Class) championEvidenceClass {
		t.Helper()
		for _, item := range classes {
			if item.Class == class {
				return item
			}
		}
		t.Fatalf("合并结果里没有 %s：%+v", class, classes)
		return championEvidenceClass{}
	}

	t.Run("未接线且无 run 坐标：账本拥有的两类读不到，不冒充没有", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
			regs: []domain.FactorRegistration{registration},
		}), nil)
		snapshot, err := source.Snapshot(ctx, name, "")
		require.NoError(t, err)
		require.Len(t, snapshot.EvidenceClasses, 4, "四类必须逐类给结论")

		identity := statusOf(snapshot.EvidenceClasses, evidence.ClassStrategyIdentity)
		require.Equal(t, evidence.StatusAbsent, identity.Status)
		require.Contains(t, identity.Reason, "run_spec_hash", "absent 必须点名登记面缺哪几项")

		for _, class := range []evidence.Class{evidence.ClassShadowComparison, evidence.ClassOOSConclusion} {
			item := statusOf(snapshot.EvidenceClasses, class)
			require.Equal(t, evidence.StatusUnavailable, item.Status,
				"%s 应报读不到（未接线/无坐标），实际 %s", class, item.Status)
			require.NotEmpty(t, item.Reason)
		}

		v1 := statusOf(snapshot.EvidenceClasses, evidence.ClassV1Elements)
		require.Equal(t, evidence.StatusAbsent, v1.Status)
		require.Contains(t, v1.Reason, "E-V44")

		// 读不到/缺席都不许补结构：闸门要看到的是「没有」，不是「有但没填完」。
		require.Equal(t, champion.StageRequest{}, snapshot.Evidence,
			"缺席类别不得被补成零值结构，也不得凭阶段猜证据")
	})

	t.Run("账本说没有：absent，且不补零值结构", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
			regs: []domain.FactorRegistration{registration},
		}), &fakeChampionEvidencePackReader{pack: evidence.Pack{
			RunID: "run-1",
			Items: []evidence.PackItem{
				{Class: evidence.ClassShadowComparison, Status: evidence.StatusAbsent, Reason: "账本中该 run 没有影子对照"},
				{Class: evidence.ClassOOSConclusion, Status: evidence.StatusAbsent, Reason: "账本中该 run 没有样本外结论"},
			},
		}})
		snapshot, err := source.Snapshot(ctx, name, "run-1")
		require.NoError(t, err)

		shadow := statusOf(snapshot.EvidenceClasses, evidence.ClassShadowComparison)
		require.Equal(t, evidence.StatusAbsent, shadow.Status)
		require.Equal(t, "账本中该 run 没有影子对照", shadow.Reason)
		require.Nil(t, snapshot.Evidence.Shadow, "absent 不得补成 &ShadowComparison{}")
		require.Nil(t, snapshot.Evidence.OOS, "absent 不得补成 &OOSConclusion{}")
	})

	t.Run("端点 503：unavailable，不是 absent", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
			regs: []domain.FactorRegistration{registration},
		}), &fakeChampionEvidencePackReader{
			pack: evidence.Pack{RunID: "run-1", Items: []evidence.PackItem{
				{Class: evidence.ClassShadowComparison, Status: evidence.StatusUnavailable, Reason: "账本读取失败：connection refused"},
				{Class: evidence.ClassOOSConclusion, Status: evidence.StatusUnavailable, Reason: "账本读取失败：connection refused"},
			}},
			err: fmt.Errorf("%w: 账本读取失败：connection refused", ErrChampionEvidenceUnavailable),
		})
		snapshot, err := source.Snapshot(ctx, name, "run-1")
		require.NoError(t, err, "读不到证据不是阶段错误：由读面决定 503")

		for _, class := range []evidence.Class{evidence.ClassShadowComparison, evidence.ClassOOSConclusion} {
			item := statusOf(snapshot.EvidenceClasses, class)
			require.Equal(t, evidence.StatusUnavailable, item.Status,
				"%s 读不到必须报 unavailable，实际 %s", class, item.Status)
			require.Contains(t, item.Reason, "账本读取失败")
		}
	})

	t.Run("读取超时（无条目）：unavailable 且原因保留", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
			regs: []domain.FactorRegistration{registration},
		}), &fakeChampionEvidencePackReader{
			err: fmt.Errorf("%w: 读取 http://orch/api/runs/run-1/evidence-pack 失败（超时或连接失败）", ErrChampionEvidenceUnavailable),
		})
		snapshot, err := source.Snapshot(ctx, name, "run-1")
		require.NoError(t, err)
		item := statusOf(snapshot.EvidenceClasses, evidence.ClassShadowComparison)
		require.Equal(t, evidence.StatusUnavailable, item.Status)
		require.Contains(t, item.Reason, "超时或连接失败")
	})

	t.Run("账本 unknown run：unavailable，不替账本断言「没有」", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
			regs: []domain.FactorRegistration{registration},
		}), &fakeChampionEvidencePackReader{
			err: fmt.Errorf("%w: run-1", ErrChampionEvidenceRunUnknown),
		})
		snapshot, err := source.Snapshot(ctx, name, "run-1")
		require.NoError(t, err)
		item := statusOf(snapshot.EvidenceClasses, evidence.ClassOOSConclusion)
		require.Equal(t, evidence.StatusUnavailable, item.Status)
		require.Contains(t, item.Reason, "没有这个 run")
	})

	t.Run("包报 present：core 仍报 unavailable 并说明包里没有结论字段", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
			regs: []domain.FactorRegistration{registration},
		}), &fakeChampionEvidencePackReader{pack: evidence.Pack{
			RunID: "run-1",
			Items: []evidence.PackItem{
				{Class: evidence.ClassShadowComparison, Status: evidence.StatusPresent,
					Ref: "analytics://shadow-reports/reg-1", Hash: "sha256:" + "a1b2"},
				{Class: evidence.ClassOOSConclusion, Status: evidence.StatusAbsent, Reason: "账本中该 run 没有样本外结论"},
			},
		}})
		snapshot, err := source.Snapshot(ctx, name, "run-1")
		require.NoError(t, err)

		shadow := statusOf(snapshot.EvidenceClasses, evidence.ClassShadowComparison)
		require.Equal(t, evidence.StatusUnavailable, shadow.Status,
			"只拿到坐标不算拿到结论：包不携带 complete/basis/metrics")
		require.Contains(t, shadow.Reason, "只携带 ref/hash")
		require.Nil(t, snapshot.Evidence.Shadow,
			"不得拿 ref 拼一个半结构让闸门说「尚未做完」")
	})
}

// TestProductionStageSource_DoesNotFabricateEvidence 钉住**生产读面**今天的真实形态：
// 阶段可读，四类证据逐类给结论，但没有任何一类被凭空填成结构。
//
// 与 handler 里那条「四类齐全 ⇒ allowed=true」的用例配对看：那条走的是会造证据的
// 假 source，绿的是判定带出，**不是**生产通路。生产读面今天到不了「放行」——
// identity 七项不齐、v1 只覆盖两腿、影子/OOS 的结论字段不在证据包里。
//
// 这条同时是防回退：谁让 Snapshot 凭空造出证据（或把「账本里有 approved」当成
// 「影子做完了」），这里会红。
func TestProductionStageSource_DoesNotFabricateEvidence(t *testing.T) {
	ctx := context.Background()
	source := newFactorStageSource(newFactorLedger(
		&fakeFactorRegistrationLoader{regs: []domain.FactorRegistration{
			testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved),
		}}), nil)

	snapshot, err := source.Snapshot(ctx, string(cdom.FactorMomentum), "")
	require.NoError(t, err)
	require.Equal(t, champion.StageShadow, snapshot.Stage)

	// 证据包必须是零值：读面只回答「四类各自是什么状态」，不替来源臆造内容。
	require.Equal(t, champion.StageRequest{}, snapshot.Evidence,
		"读面不得凭空造证据：阶段归账本，证据归各自的来源")
	require.Len(t, snapshot.EvidenceClasses, 4)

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

	// 缺失清单必须逐类逐条：任何「合并成一句证据不足」都会让下面这条断言红。
	require.Equal(t, []string{
		"strategy_identity",
		"shadow_comparison",
		"oos_conclusion",
		"reproducibility.run_spec_hash",
		"reproducibility.dataset_snapshot_hash",
		"reproducibility.data_version",
		"v1_elements.file_lake",
		"v1_elements.wide_table",
		"v1_elements.event_engine",
		"v1_elements.risk_firewall",
		"v1_elements.oos_and_identity",
	}, decision.MissingEvidenceNames(), "缺证据必须逐类逐条点名")
}
