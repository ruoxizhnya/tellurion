package champion

// I-V43.P1 core 腿判据：晋级/回退阶段闸门。
//
// 每条用例钉一个失败面：
//  1. 逐级晋级放行（draft→shadow→production），方向判定正确；
//  2. **跳级被拒**：证据齐全也不许 draft→production（必须先 shadow）；
//  3. **回退走中间态**：production→shadow 放行，production→draft 被拒并点名 shadow；
//  4. **证据缺失被拒**：缺影子对照 / OOS / 回退记录 / 身份，逐项点名；
//  5. 版本不符：影子候选版本或 OOS 候选版本与登记身份不一致 ⇒ 拒绝；
//  6. 对照未做完 / 样本内口径 / 指标未达标 ⇒ 拒绝；
//  7. 同阶段与词表外阶段 ⇒ 拒绝。
//
// 本文件不验证任何指标计算：闸门只消费「已判定」的结论，重算等于第二份真相。

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// shadowEvidence 是形状合法的影子对照样本（候选版本对齐给定身份）。
func shadowEvidence(identity Identity) *ShadowComparison {
	return &ShadowComparison{
		ReportRef:            "evidence:E-V43-1/shadow-001",
		Completed:            true,
		Basis:                ShadowBasisOutOfSample,
		BaselineVersionHash:  "sha256:" + strings.Repeat("b", 64),
		CandidateVersionHash: identity.VersionHash,
		MetricsTotal:         5,
		MetricsFailed:        0,
	}
}

// oosEvidence 是形状合法的 OOS 结论样本。
func oosEvidence(identity Identity) *OOSConclusion {
	return &OOSConclusion{
		ReportRef:            "evidence:E-V43-1/oos-001",
		Completed:            true,
		Passed:               true,
		Basis:                ShadowBasisOutOfSample,
		CandidateVersionHash: identity.VersionHash,
	}
}

// demotionEvidence 是形状合法的回退记录。
func demotionEvidence() *DemotionRecord {
	return &DemotionRecord{
		Actor:     "risk-owner@ops",
		Reason:    "OOS 衰减超阈值",
		Reference: "evidence:E-V43-2/incident-2026-12-01",
	}
}

// hasRejection 报告决策里是否含指定 code。
func hasRejection(decision StageDecision, code string) bool {
	for _, rejection := range decision.Rejections {
		if rejection.Code == code {
			return true
		}
	}
	return false
}

// rejectionDetail 返回指定 code 的第一条 detail（没有则空串）。
func rejectionDetail(decision StageDecision, code string) string {
	for _, rejection := range decision.Rejections {
		if rejection.Code == code {
			return rejection.Detail
		}
	}
	return ""
}

// hasMissing 报告缺失清单里是否含指定名字。
func hasMissing(decision StageDecision, name string) bool {
	for _, missing := range decision.Missing {
		if missing == name {
			return true
		}
	}
	return false
}

func TestStageGate(t *testing.T) {
	gate := NewStageGate()
	identity := candidateIdentity()
	strategyID := identity.StrategyRef

	t.Run("逐级晋级放行", func(t *testing.T) {
		toShadow := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageDraft,
			To:         StageShadow,
			Identity:   identity,
			Shadow:     shadowEvidence(identity),
		})
		require.True(t, toShadow.Allowed, "draft→shadow 证据齐全应放行，拒绝：%+v", toShadow.Rejections)
		require.Equal(t, DirectionPromote, toShadow.Direction)
		require.Empty(t, toShadow.Missing)

		toProduction := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageShadow,
			To:         StageProduction,
			Identity:   identity,
			Shadow:     shadowEvidence(identity),
			OOS:        oosEvidence(identity),
		})
		require.True(t, toProduction.Allowed, "shadow→production 证据齐全应放行，拒绝：%+v", toProduction.Rejections)
		require.Equal(t, DirectionPromote, toProduction.Direction)
	})

	t.Run("跳级被拒", func(t *testing.T) {
		// 关键：**证据齐全**也不许跳级 —— 跳级检查必须独立于证据检查。
		decision := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageDraft,
			To:         StageProduction,
			Identity:   identity,
			Shadow:     shadowEvidence(identity),
			OOS:        oosEvidence(identity),
		})
		require.False(t, decision.Allowed, "draft→production 必须被拒（跳级）")
		require.True(t, hasRejection(decision, RejectSkipLevel), "拒绝码应为 skip_level，实际 %+v", decision.Rejections)
		require.Contains(t, rejectionDetail(decision, RejectSkipLevel), "shadow",
			"跳级拒绝必须点名被跳过的中间阶段 shadow")
	})

	t.Run("回退走中间态", func(t *testing.T) {
		back := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageProduction,
			To:         StageShadow,
			Identity:   identity,
			Demotion:   demotionEvidence(),
		})
		require.True(t, back.Allowed, "production→shadow 应放行，拒绝：%+v", back.Rejections)
		require.Equal(t, DirectionDemote, back.Direction)

		// 直接从 production 退回 draft 必须不可能：要么只退一级，要么被拒。
		skip := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageProduction,
			To:         StageDraft,
			Identity:   identity,
			Demotion:   demotionEvidence(),
		})
		require.False(t, skip.Allowed, "production→draft 必须被拒（回退不得跳过中间态）")
		require.True(t, hasRejection(skip, RejectSkipLevel), "回退跳级拒绝码应为 skip_level，实际 %+v", skip.Rejections)
		require.Contains(t, rejectionDetail(skip, RejectSkipLevel), "shadow",
			"回退被拒必须点名先退到 shadow")

		toDraft := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageShadow,
			To:         StageDraft,
			Identity:   identity,
			Demotion:   demotionEvidence(),
		})
		require.True(t, toDraft.Allowed, "shadow→draft 应放行，拒绝：%+v", toDraft.Rejections)
	})

	t.Run("证据缺失被拒", func(t *testing.T) {
		noShadow := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageDraft,
			To:         StageShadow,
			Identity:   identity,
		})
		require.False(t, noShadow.Allowed)
		require.True(t, hasMissing(noShadow, "shadow_comparison"), "缺影子对照必须被点名，实际 %v", noShadow.Missing)

		noOOS := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageShadow,
			To:         StageProduction,
			Identity:   identity,
			Shadow:     shadowEvidence(identity),
		})
		require.False(t, noOOS.Allowed)
		require.True(t, hasMissing(noOOS, "oos_conclusion"), "缺 OOS 结论必须被点名，实际 %v", noOOS.Missing)

		noIdentity := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageDraft,
			To:         StageShadow,
			Shadow:     shadowEvidence(identity),
		})
		require.False(t, noIdentity.Allowed)
		require.True(t, hasMissing(noIdentity, "strategy_identity"), "缺身份必须被点名，实际 %v", noIdentity.Missing)

		noRecord := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageProduction,
			To:         StageShadow,
			Identity:   identity,
		})
		require.False(t, noRecord.Allowed)
		require.True(t, hasMissing(noRecord, "demotion_record"), "缺回退记录必须被点名，实际 %v", noRecord.Missing)

		noRunSpec := identity
		noRunSpec.RunSpecHash = ""
		notReproducible := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageShadow,
			To:         StageProduction,
			Identity:   noRunSpec,
			Shadow:     shadowEvidence(identity),
			OOS:        oosEvidence(identity),
		})
		require.False(t, notReproducible.Allowed)
		require.True(t, hasMissing(notReproducible, "reproducibility.run_spec_hash"),
			"缺 run_spec_hash 必须点名到字段，实际 %v", notReproducible.Missing)
	})

	t.Run("版本不符被拒", func(t *testing.T) {
		otherVersion := "sha256:" + strings.Repeat("d", 64)
		wrongShadow := shadowEvidence(identity)
		wrongShadow.CandidateVersionHash = otherVersion
		decision := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageDraft,
			To:         StageShadow,
			Identity:   identity,
			Shadow:     wrongShadow,
		})
		require.False(t, decision.Allowed)
		require.True(t, hasRejection(decision, RejectVersionMismatch),
			"影子候选版本与身份不符必须报 version_mismatch，实际 %+v", decision.Rejections)

		wrongOOS := oosEvidence(identity)
		wrongOOS.CandidateVersionHash = otherVersion
		decision = gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageShadow,
			To:         StageProduction,
			Identity:   identity,
			Shadow:     shadowEvidence(identity),
			OOS:        wrongOOS,
		})
		require.False(t, decision.Allowed)
		require.True(t, hasRejection(decision, RejectVersionMismatch),
			"OOS 候选版本与身份不符必须报 version_mismatch，实际 %+v", decision.Rejections)

		otherStrategy := gate.Evaluate(StageRequest{
			StrategyID: "builtin:value@v1",
			From:       StageDraft,
			To:         StageShadow,
			Identity:   identity,
			Shadow:     shadowEvidence(identity),
		})
		require.False(t, otherStrategy.Allowed, "身份与迁移对象不一致不得放行")
		require.True(t, hasRejection(otherStrategy, RejectVersionMismatch), "实际 %+v", otherStrategy.Rejections)
	})

	t.Run("对照未做完、样本内与指标未达标被拒", func(t *testing.T) {
		undone := shadowEvidence(identity)
		undone.Completed = false
		decision := gate.Evaluate(StageRequest{
			StrategyID: strategyID, From: StageDraft, To: StageShadow,
			Identity: identity, Shadow: undone,
		})
		require.False(t, decision.Allowed)
		require.True(t, hasRejection(decision, RejectComparisonUndone), "实际 %+v", decision.Rejections)

		inSample := shadowEvidence(identity)
		inSample.Basis = ShadowBasisInSample
		decision = gate.Evaluate(StageRequest{
			StrategyID: strategyID, From: StageDraft, To: StageShadow,
			Identity: identity, Shadow: inSample,
		})
		require.False(t, decision.Allowed)
		require.True(t, hasRejection(decision, RejectInSampleBasis), "实际 %+v", decision.Rejections)

		notMet := shadowEvidence(identity)
		notMet.MetricsFailed = 1
		decision = gate.Evaluate(StageRequest{
			StrategyID: strategyID, From: StageDraft, To: StageShadow,
			Identity: identity, Shadow: notMet,
		})
		require.False(t, decision.Allowed)
		require.True(t, hasRejection(decision, RejectMetricsNotMet), "实际 %+v", decision.Rejections)

		oosFailed := oosEvidence(identity)
		oosFailed.Passed = false
		decision = gate.Evaluate(StageRequest{
			StrategyID: strategyID, From: StageShadow, To: StageProduction,
			Identity: identity, Shadow: shadowEvidence(identity), OOS: oosFailed,
		})
		require.False(t, decision.Allowed)
		require.True(t, hasRejection(decision, RejectOOSNotPassed), "实际 %+v", decision.Rejections)
	})

	t.Run("同阶段与词表外阶段被拒", func(t *testing.T) {
		same := gate.Evaluate(StageRequest{
			StrategyID: strategyID, From: StageShadow, To: StageShadow,
			Identity: identity, Shadow: shadowEvidence(identity),
		})
		require.False(t, same.Allowed)
		require.True(t, hasRejection(same, RejectSameStage), "实际 %+v", same.Rejections)
		require.Equal(t, DirectionNone, same.Direction)

		unknown := gate.Evaluate(StageRequest{
			StrategyID: strategyID, From: "beta", To: StageShadow,
			Identity: identity, Shadow: shadowEvidence(identity),
		})
		require.False(t, unknown.Allowed)
		require.True(t, hasRejection(unknown, RejectInvalidStage), "实际 %+v", unknown.Rejections)
	})
}
