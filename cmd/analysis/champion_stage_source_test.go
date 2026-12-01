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
	"strings"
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
		require.Contains(t, v1.Reason, "file_lake=absent",
			"五要素逐项报（B5）：缺席项必须在 reason 里逐项可见，不折叠成一句「V1 未完成」")
		require.Len(t, v1.Elements, 5, "五要素逐项结论必须随类带出")

		// 读不到/缺席都不许补结构：闸门要看到的是「没有」，不是「有但没填完」。
		require.Nil(t, snapshot.Evidence.Shadow, "absent 不得补成 &ShadowComparison{}")
		require.Nil(t, snapshot.Evidence.OOS, "absent 不得补成 &OOSConclusion{}")
		require.Equal(t, champion.Identity{}, snapshot.Evidence.Identity, "身份缺席不得补半份")
		// V1 是唯一允许有值的：风控防火墙真栈有实际拒绝与读面（报告坐标），
		// 事件引擎真栈不可达（kernel 未注册）⇒ 不得喂进闸门。
		require.NotEmpty(t, snapshot.Evidence.V1.RiskFirewall, "有证据的要素必须喂进闸门")
		require.Empty(t, snapshot.Evidence.V1.EventEngine, "真栈不可达的要素不得被填上（kernel 未注册）")
		require.Empty(t, snapshot.Evidence.V1.FileLake, "没有证据的要素不得被填上")
		require.Empty(t, snapshot.Evidence.V1.WideTable)
		require.Empty(t, snapshot.Evidence.V1.OOSAndIdentity)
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

	t.Run("包报 present 且结论齐全：闸门吃到真值", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
			regs: []domain.FactorRegistration{registration},
		}), &fakeChampionEvidencePackReader{pack: evidence.Pack{
			RunID: "run-1",
			Items: []evidence.PackItem{
				validShadowItem(evidence.ClassShadowComparison),
				validShadowItem(evidence.ClassOOSConclusion),
			},
		}})
		snapshot, err := source.Snapshot(ctx, name, "run-1")
		require.NoError(t, err)

		for _, class := range []evidence.Class{evidence.ClassShadowComparison, evidence.ClassOOSConclusion} {
			require.Equal(t, evidence.StatusPresent, statusOf(snapshot.EvidenceClasses, class).Status,
				"%s 结论齐全时应 present", class)
		}
		require.NotNil(t, snapshot.Evidence.Shadow, "present 必须填进闸门输入")
		require.True(t, snapshot.Evidence.Shadow.Completed)
		require.Equal(t, evidence.BasisOutOfSample, snapshot.Evidence.Shadow.Basis)
		require.Equal(t, 5, snapshot.Evidence.Shadow.MetricsTotal)
		require.Zero(t, snapshot.Evidence.Shadow.MetricsFailed)
		require.Equal(t, "sha256:candidate-version", snapshot.Evidence.Shadow.CandidateVersionHash)
		require.Equal(t, "sha256:baseline-version", snapshot.Evidence.Shadow.BaselineVersionHash)

		require.NotNil(t, snapshot.Evidence.OOS)
		require.True(t, snapshot.Evidence.OOS.Completed)
		require.True(t, snapshot.Evidence.OOS.Passed)
		require.Equal(t, evidence.BasisOutOfSample, snapshot.Evidence.OOS.Basis)
	})

	t.Run("包报 present 但结论残缺：unavailable 并点名，不补默认值", func(t *testing.T) {
		source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
			regs: []domain.FactorRegistration{registration},
		}), &fakeChampionEvidencePackReader{pack: evidence.Pack{
			RunID: "run-1",
			Items: []evidence.PackItem{
				// 只有坐标、没有结论（B3 之前的包形状）。
				{Class: evidence.ClassShadowComparison, Status: evidence.StatusPresent,
					Ref: "analytics://shadow-reports/reg-1", Hash: strings.Repeat("a", 64)},
				validShadowItem(evidence.ClassOOSConclusion),
			},
		}})
		snapshot, err := source.Snapshot(ctx, name, "run-1")
		require.NoError(t, err)

		shadow := statusOf(snapshot.EvidenceClasses, evidence.ClassShadowComparison)
		require.Equal(t, evidence.StatusUnavailable, shadow.Status,
			"结论残缺不得报 present（更不得补默认值）")
		require.Contains(t, shadow.Reason, "结论不完整")
		require.Nil(t, snapshot.Evidence.Shadow,
			"缺结论时不得拿 ref 拼半结构：补 Completed/basis 等于替账本断言")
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

	// 身份 / 影子 / OOS 必须零值：读面只回答「四类各自是什么状态」，不替来源臆造内容。
	// V1 是唯一例外：事件引擎 / 风控两腿的证据（E-V44-1 报告）确实存在，喂的是
	// 真实坐标；湖 / 宽表 / OOS+身份三项没有证据，保持空串由闸门点名。
	require.Equal(t, champion.Identity{}, snapshot.Evidence.Identity)
	require.Nil(t, snapshot.Evidence.Shadow)
	require.Nil(t, snapshot.Evidence.OOS)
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
	// V1 缺湖 / 宽表 / 事件内核 / OOS+身份四项（真栈实测；风控有实际拒绝与读面，已喂进闸门）。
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
		"v1_elements.oos_and_identity",
	}, decision.MissingEvidenceNames(), "缺证据必须逐类逐条点名")
}

// TestProductionStageSource_RealEvidenceStopsAtIdentityV1 是 E-V43-1 的**真**判据（B4）：
// 生产 source + 证据包的真实形状（present 且结论通过），证明闸门确实吃到了结论 ——
// `shadow_comparison` / `oos_conclusion` 不再出现在缺失清单里，剩下的只有
// identity / reproducibility / v1_elements。
//
// 这条**不允许**为了变绿去放松别的类：identity 七项在登记面仍取不齐（缺
// run_spec_hash / data_version / seed / comparison 起止），v1 的 E-V44-2/3 报告仍不存在。
// 所以 Allowed 仍是 false —— 放行仍被别的类挡住，这是事实，不是待修的断言。
// 哪天 identity / v1 有了真来源，这条会自然变绿；在那之前它钉住的是「影子 / OOS 已经能喂闸门」。
func TestProductionStageSource_RealEvidenceStopsAtIdentityV1(t *testing.T) {
	ctx := context.Background()
	name := string(cdom.FactorMomentum)
	source := newFactorStageSource(newFactorLedger(&fakeFactorRegistrationLoader{
		regs: []domain.FactorRegistration{
			testFactorRegistration(cdom.FactorMomentum, domain.RegistrationApproved),
		},
	}), &fakeChampionEvidencePackReader{pack: evidence.Pack{
		RunID: "run-1",
		Items: []evidence.PackItem{
			validShadowItem(evidence.ClassShadowComparison),
			validShadowItem(evidence.ClassOOSConclusion),
		},
	}})

	snapshot, err := source.Snapshot(ctx, name, "run-1")
	require.NoError(t, err)
	require.Equal(t, champion.StageShadow, snapshot.Stage)
	require.NotNil(t, snapshot.Evidence.Shadow, "账本 present 必须带出影子对照结论")
	require.NotNil(t, snapshot.Evidence.OOS, "账本 present 必须带出 OOS 结论")

	decision := champion.NewStageGate().Evaluate(champion.StageRequest{
		StrategyID: name,
		From:       snapshot.Stage,
		To:         champion.StageProduction,
		Identity:   snapshot.Evidence.Identity,
		Shadow:     snapshot.Evidence.Shadow,
		OOS:        snapshot.Evidence.OOS,
		V1:         snapshot.Evidence.V1,
	})

	require.False(t, decision.Allowed, "放行仍被 identity / v1 挡住：不许为了这条放松它们")
	require.Equal(t, []string{
		"strategy_identity",
		"reproducibility.run_spec_hash",
		"reproducibility.dataset_snapshot_hash",
		"reproducibility.data_version",
		"v1_elements.file_lake",
		"v1_elements.wide_table",
		"v1_elements.event_engine",
		"v1_elements.oos_and_identity",
	}, decision.MissingEvidenceNames(), "影子 / OOS 已能喂闸门；V1 缺湖/宽表/事件内核/OOS 四项（真栈实测口径）")

	for _, rejection := range decision.Rejections {
		switch rejection.Code {
		case champion.RejectComparisonUndone, champion.RejectInSampleBasis,
			champion.RejectMetricsNotMet, champion.RejectOOSNotPassed:
			t.Fatalf("结论已通过且是样本外，不该出现 %s：%s", rejection.Code, rejection.Detail)
		}
	}
}
