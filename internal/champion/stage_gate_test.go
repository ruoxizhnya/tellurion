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
		// 口径指纹（walkforward.ShadowSpec.Hash）：与版本 hash 是两件事——
		// 版本说明「比的是谁」，口径说明「用什么尺子量的」。
		ShadowSpecHash: "sha256:" + strings.Repeat("c", 64),
		MetricsTotal:   5,
		MetricsFailed:  0,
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

// v1Evidence 是 V1 五要素齐备的证据样本（坐标只要求在场，闸门不判其内容）。
func v1Evidence() V1Elements {
	return V1Elements{
		FileLake:       "reports/v2/E-V44-1/lake.md#parquet-roundtrip",
		WideTable:      "reports/v2/E-V44-1/timescale.md#explain-chunk-exclusion",
		EventEngine:    "reports/v2/E-V44-1/event-engine.md#k1-bitwise",
		RiskFirewall:   "reports/v2/E-V44-1/firewall.md#four-gates",
		OOSAndIdentity: "reports/v2/E-V44-2/oos.md",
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
			V1:         v1Evidence(),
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

	// V-25.P2：影子对照的 Δ 只有在两侧口径一致时才归因于策略。口径指纹缺席时
	// 「同口径」无从证明，闸门必须拒绝并点名到字段——而不是把「没记」读成「一致」。
	t.Run("影子对照缺口径指纹被拒", func(t *testing.T) {
		noCaliber := shadowEvidence(identity)
		noCaliber.ShadowSpecHash = ""
		decision := gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageDraft,
			To:         StageShadow,
			Identity:   identity,
			Shadow:     noCaliber,
		})
		require.False(t, decision.Allowed, "缺口径指纹的影子对照不得放行，实际 %+v", decision)
		require.True(t, hasMissing(decision, "shadow_comparison.shadow_spec_hash"),
			"缺口径指纹必须点名 shadow_comparison.shadow_spec_hash，实际 %v", decision.Missing)

		// 只判在场：空白串与空串同义（TrimSpace 后为空即缺席）。
		blank := shadowEvidence(identity)
		blank.ShadowSpecHash = "   "
		require.True(t, hasMissing(gate.Evaluate(StageRequest{
			StrategyID: strategyID,
			From:       StageDraft,
			To:         StageShadow,
			Identity:   identity,
			Shadow:     blank,
		}), "shadow_comparison.shadow_spec_hash"), "空白串不得当「已登记」")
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

// TestV1Gate 是设计 §1 `I-V43.P1` 点名的入口
// （`go test ./internal/champion -run TestV1Gate -v`）：五要素逐项 + OOS + 可复现。
//
// 它钉三件事：
//  1. 五要素齐备才放行进入 production；缺一项就拒，并点名**是哪一项**（不折叠成
//     「V1 未完成」）；
//  2. 证据缺席走「拒绝」分支，而不是「默认通过」—— OOS 缺席必须点名
//     `oos_conclusion` 并以 `missing_evidence` 拒绝；
//  3. 「不可判定」不得长得像「通过」：拒绝时 `Missing` 与 `Rejections` 同时给出，
//     `Allowed` 恒为 false（不存在「缺证据但放行」的形状）。
func TestV1Gate(t *testing.T) {
	gate := NewStageGate()
	identity := candidateIdentity()

	// base 是「其它证据齐全、只让被测的那一项缺」的晋升请求：否则先失败的检查会
	// 盖住真正要测的那一条。
	base := func() StageRequest {
		return StageRequest{
			StrategyID: identity.StrategyRef,
			From:       StageShadow,
			To:         StageProduction,
			Identity:   identity,
			Shadow:     shadowEvidence(identity),
			OOS:        oosEvidence(identity),
			V1:         v1Evidence(),
		}
	}

	t.Run("五要素齐备才放行", func(t *testing.T) {
		decision := gate.Evaluate(base())
		require.True(t, decision.Allowed, "五要素 + OOS + 可复现齐备应放行，拒绝：%+v", decision.Rejections)
		require.Equal(t, DirectionPromote, decision.Direction)
		require.Empty(t, decision.Missing)
	})

	t.Run("五要素逐项缺失都被点名", func(t *testing.T) {
		elements := []struct {
			name  string
			label string
			clear func(*V1Elements)
		}{
			{"v1_elements.file_lake", "文件湖", func(v *V1Elements) { v.FileLake = "" }},
			{"v1_elements.wide_table", "宽表", func(v *V1Elements) { v.WideTable = "" }},
			{"v1_elements.event_engine", "事件引擎", func(v *V1Elements) { v.EventEngine = "" }},
			{"v1_elements.risk_firewall", "风控防火墙", func(v *V1Elements) { v.RiskFirewall = "" }},
			{"v1_elements.oos_and_identity", "OOS + 身份", func(v *V1Elements) { v.OOSAndIdentity = "" }},
		}
		for _, element := range elements {
			req := base()
			element.clear(&req.V1)
			decision := gate.Evaluate(req)
			require.False(t, decision.Allowed, "%s 缺证据不得放行", element.label)
			require.True(t, hasMissing(decision, element.name),
				"缺 %s 必须点名 %s，实际 %v", element.label, element.name, decision.Missing)
			require.True(t, hasRejection(decision, RejectMissingEvidence),
				"%s 缺证据必须以 missing_evidence 拒绝，实际 %+v", element.label, decision.Rejections)
		}
	})

	t.Run("五要素全缺：五项各自点名，不折叠成一条", func(t *testing.T) {
		req := base()
		req.V1 = V1Elements{}
		decision := gate.Evaluate(req)
		require.False(t, decision.Allowed)
		// 其它证据都齐，所以 Missing 必须正好是五条 V1 要素。
		require.Len(t, decision.MissingEvidenceNames(), 5,
			"五要素应逐项点名五条，实际 %v", decision.Missing)
		for _, name := range []string{
			"v1_elements.file_lake",
			"v1_elements.wide_table",
			"v1_elements.event_engine",
			"v1_elements.risk_firewall",
			"v1_elements.oos_and_identity",
		} {
			require.True(t, hasMissing(decision, name), "应点名 %s，实际 %v", name, decision.Missing)
		}
	})

	t.Run("OOS 缺席是拒绝，不是默认通过", func(t *testing.T) {
		req := base()
		req.OOS = nil
		decision := gate.Evaluate(req)
		require.False(t, decision.Allowed,
			"OOS 缺席不得被当成「没事」—— 不可判定不能长得像通过")
		require.Equal(t, DirectionPromote, decision.Direction)
		require.True(t, hasMissing(decision, "oos_conclusion"),
			"必须点名 oos_conclusion，实际 %v", decision.Missing)
		require.True(t, hasRejection(decision, RejectMissingEvidence),
			"必须以 missing_evidence 拒绝，实际 %+v", decision.Rejections)
		require.NotEmpty(t, decision.Missing, "拒绝时必须同时给出缺什么，否则调用方无从补救")
	})

	t.Run("V1 门禁只在进入 production 时生效", func(t *testing.T) {
		// draft→shadow 是研究阶段：不要求 V1 验收，否则影子阶段根本进不去。
		decision := gate.Evaluate(StageRequest{
			StrategyID: identity.StrategyRef,
			From:       StageDraft,
			To:         StageShadow,
			Identity:   identity,
			Shadow:     shadowEvidence(identity),
		})
		require.True(t, decision.Allowed, "draft→shadow 不应被 V1 五要素挡住，拒绝：%+v", decision.Rejections)
		require.Empty(t, decision.Missing)
	})
}
