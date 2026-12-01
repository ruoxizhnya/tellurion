package main

// I-V43.P1 / I-V44.P6 读面判据。
//
// 每条用例钉一个失败面：
//  1. 正常读 200：冻结状态与冻结审计可查；阶段与闸门判定（missing/rejections）原样带出；
//  2. 链条断 ⇒ 503 + `freeze_chain_broken`，且响应里**没有** `frozen` 字段；
//  3. 日志不可读 ⇒ 503 + `freeze_store_unavailable`；
//  4. 日志不自洽（无审计解冻）⇒ 503 + `freeze_state_undecidable`；
//  5. 「未冻结」（200 + frozen:false）与「读不到状态」（503 + code）不同形；
//  6. 未接线（nil freeze / nil stages）⇒ 503，不返回空对象；
//  7. 目标阶段不在阶段表内 ⇒ 400 `invalid_stage`。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/evidence"

	"tellurion/internal/champion"
)

// errStageLedgerDown 模拟阶段账本读库失败（非哨兵错误 ⇒ 503 stage_source_unavailable）。
var errStageLedgerDown = errors.New("stage ledger unavailable")

// championFakeStore 是只读判据用的冻结日志替身（可注入任意读错误）。
type championFakeStore struct {
	events []champion.FreezeEvent
	err    error
}

func (s *championFakeStore) Events(context.Context) ([]champion.FreezeEvent, error) {
	if s.err != nil {
		return nil, s.err
	}
	return append([]champion.FreezeEvent(nil), s.events...), nil
}

func (s *championFakeStore) Append(_ context.Context, event champion.FreezeEvent) error {
	s.events = append(s.events, event)
	return nil
}

// championFabricatingStageSource 是一个**会凭空造证据**的假 source。
//
// 生产读面 `factorStageSource` 只给四类证据的**状态**（多数是 absent /
// unavailable），不组装结论字段，所以真实 HTTP 路径上的晋级**恒被拒**为
// missing_evidence —— 这一点由 `TestProductionStageSource_DoesNotFabricateEvidence`
// 单独钉住。
//
// 本类型只用于验证 handler 的「投影与判定原样带出」，**不代表生产读面能放行**；
// 下面那条 `allowed=true` 的用例走的就是它 —— 绿的是判定带出，不是通路。
type championFabricatingStageSource struct {
	snapshot ChampionStageSnapshot
	err      error
}

func (s *championFabricatingStageSource) Snapshot(context.Context, string, string) (ChampionStageSnapshot, error) {
	if s.err != nil {
		return ChampionStageSnapshot{}, s.err
	}
	return s.snapshot, nil
}

func championTestIdentity() champion.Identity {
	return champion.Identity{
		StrategyRef:         "builtin:momentum@v1",
		VersionHash:         "sha256:" + strings.Repeat("a", 64),
		RunSpecHash:         "sha256:" + strings.Repeat("b", 64),
		DatasetSnapshotHash: "sha256:" + strings.Repeat("c", 64),
		DataVersion:         "2026-12-01",
		Comparison:          champion.Comparison{StartDate: "2025-01-01", EndDate: "2026-06-30"},
	}
}

func championTestEvidence(identity champion.Identity) (champion.StageRequest, *champion.OOSConclusion) {
	shadow := &champion.ShadowComparison{
		ReportRef:            "evidence:E-V43-1/shadow-001",
		Completed:            true,
		Basis:                champion.ShadowBasisOutOfSample,
		BaselineVersionHash:  "sha256:" + strings.Repeat("d", 64),
		CandidateVersionHash: identity.VersionHash,
		ShadowSpecHash:       "sha256:" + strings.Repeat("e", 64),
		MetricsTotal:         5,
	}
	oos := &champion.OOSConclusion{
		ReportRef:            "evidence:E-V43-1/oos-001",
		Completed:            true,
		Passed:               true,
		Basis:                champion.ShadowBasisOutOfSample,
		CandidateVersionHash: identity.VersionHash,
	}
	return champion.StageRequest{
		Identity: identity,
		Shadow:   shadow,
		OOS:      oos,
		// V1 五要素（I-V43.P1：「五要素逐项 + OOS + 可复现」）：进入 production 的
		// 准入证据，读面只原样投影，不在这里判定其内容。
		V1: champion.V1Elements{
			FileLake:       "reports/v2/E-V44-1/lake.md#parquet-roundtrip",
			WideTable:      "reports/v2/E-V44-1/timescale.md#explain-chunk-exclusion",
			EventEngine:    "reports/v2/E-V44-1/event-engine.md#k1-bitwise",
			RiskFirewall:   "reports/v2/E-V44-1/firewall.md#four-gates",
			OOSAndIdentity: "reports/v2/E-V44-2/oos.md",
		},
	}, oos
}

// newChampionTestRouter 挂载待测路由（gin 测试模式）。
func newChampionTestRouter(freeze *champion.V1Freeze, stages ChampionStageSource) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewChampionHandler(freeze, stages, zerolog.Nop()).RegisterRoutes(router)
	return router
}

func championDoGet(t *testing.T, router *gin.Engine, path string) (int, map[string]any, string) {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	router.ServeHTTP(w, req)
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body, w.Body.String()
}

func TestChampionHandlers(t *testing.T) {
	identity := championTestIdentity()
	freezeTime := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	frozenStore := &championFakeStore{events: []champion.FreezeEvent{{
		Kind:         champion.FreezeEventFreeze,
		StrategyID:   identity.StrategyRef,
		IdentityHash: "sha256:" + strings.Repeat("a", 64),
		Actor:        "risk-owner@ops",
		Reason:       "V1 五要素验收完成，冻结为唯一权威",
		Reference:    "evidence:E-V44-3/freeze-001",
		At:           freezeTime,
	}}}

	openFreeze := func(t *testing.T) *champion.V1Freeze {
		t.Helper()
		v1Freeze, err := champion.NewV1Freeze(frozenStore)
		if err != nil {
			t.Fatalf("NewV1Freeze: %v", err)
		}
		return v1Freeze
	}

	t.Run("正常读 200：冻结状态与审计可查", func(t *testing.T) {
		router := newChampionTestRouter(openFreeze(t), nil)
		status, body, raw := championDoGet(t, router, "/api/champion/freeze")
		if status != http.StatusOK {
			t.Fatalf("应 200，实际 %d body=%s", status, raw)
		}
		if body["frozen"] != true {
			t.Fatalf("frozen 应为 true，实际 %v", body["frozen"])
		}
		if body["actor"] != "risk-owner@ops" || body["reason"] != "V1 五要素验收完成，冻结为唯一权威" {
			t.Fatalf("读面必须回答谁冻的、为什么：%s", raw)
		}
		if !strings.Contains(body["explain"].(string), "冻结") {
			t.Fatalf("explain 必须自解释：%v", body["explain"])
		}
		events, _ := body["events"].([]any)
		if len(events) != 1 {
			t.Fatalf("events 应带出 1 条冻结审计，实际 %d", len(events))
		}
	})

	t.Run("阶段与闸门判定原样带出（假 source 造证据；生产读面不放行）", func(t *testing.T) {
		evidence, _ := championTestEvidence(identity)
		stages := &championFabricatingStageSource{snapshot: ChampionStageSnapshot{Stage: champion.StageShadow, Evidence: evidence}}
		router := newChampionTestRouter(openFreeze(t), stages)

		status, body, raw := championDoGet(t, router, "/api/champion/strategies/"+identity.StrategyRef+"/stage")
		if status != http.StatusOK || body["stage"] != "shadow" {
			t.Fatalf("阶段读面应 200 + shadow，实际 %d %s", status, raw)
		}

		status, body, raw = championDoGet(t, router,
			"/api/champion/strategies/"+identity.StrategyRef+"/transitions/production")
		if status != http.StatusOK || body["allowed"] != true {
			t.Fatalf("证据齐全的 shadow→production 应放行，实际 %d %s", status, raw)
		}
		// 上面这条 allowed=true 完全来自假 source 造的证据。生产读面（factorStageSource）
		// 不组装证据，真实 HTTP 路径上同类请求会 allowed=false 并点名缺的证据种类 ——
		// 由 TestProductionStageSource_DoesNotFabricateEvidence 钉住。别把本条当通路证据。

		// 缺 OOS：missing 必须原样带出，且仍 200（这是判定，不是错误）。
		evidenceNoOOS := evidence
		evidenceNoOOS.OOS = nil
		router = newChampionTestRouter(openFreeze(t),
			&championFabricatingStageSource{snapshot: ChampionStageSnapshot{Stage: champion.StageShadow, Evidence: evidenceNoOOS}})
		status, body, raw = championDoGet(t, router,
			"/api/champion/strategies/"+identity.StrategyRef+"/transitions/production")
		if status != http.StatusOK || body["allowed"] != false {
			t.Fatalf("缺 OOS 应 200 + allowed=false，实际 %d %s", status, raw)
		}
		missing, _ := body["missing"].([]any)
		if len(missing) != 1 || missing[0] != "oos_conclusion" {
			t.Fatalf("missing 必须原样带出 oos_conclusion，实际 %v", body["missing"])
		}

		// 跳级：rejections 原样带出 skip_level。
		router = newChampionTestRouter(openFreeze(t),
			&championFabricatingStageSource{snapshot: ChampionStageSnapshot{Stage: champion.StageDraft, Evidence: evidence}})
		_, body, raw = championDoGet(t, router,
			"/api/champion/strategies/"+identity.StrategyRef+"/transitions/production")
		rejections, _ := body["rejections"].([]any)
		if len(rejections) == 0 {
			t.Fatalf("跳级必须带出 rejections：%s", raw)
		}
		first, _ := rejections[0].(map[string]any)
		if first["code"] != champion.RejectSkipLevel {
			t.Fatalf("拒绝码应为 skip_level，实际 %v", first["code"])
		}
	})

	t.Run("证据读不到：503 evidence_unavailable，逐类点名且不给判定", func(t *testing.T) {
		classes := []championEvidenceClass{
			{Class: evidence.ClassStrategyIdentity, Status: evidence.StatusAbsent, Reason: "登记面缺 run_spec_hash 等四项"},
			{Class: evidence.ClassShadowComparison, Status: evidence.StatusUnavailable, Reason: "证据包读不到：读取超时"},
			{Class: evidence.ClassOOSConclusion, Status: evidence.StatusAbsent, Reason: "账本中该 run 没有样本外结论"},
			{Class: evidence.ClassV1Elements, Status: evidence.StatusAbsent, Reason: "E-V44 只覆盖两腿"},
		}
		router := newChampionTestRouter(openFreeze(t), &championFabricatingStageSource{
			snapshot: ChampionStageSnapshot{Stage: champion.StageShadow, EvidenceClasses: classes},
		})
		status, body, raw := championDoGet(t, router,
			"/api/champion/strategies/"+identity.StrategyRef+"/transitions/production?run_id=run-1")
		if status != http.StatusServiceUnavailable || body["code"] != championCodeEvidenceUnavailable {
			t.Fatalf("读不到证据必须 503 + %s，实际 %d %s", championCodeEvidenceUnavailable, status, raw)
		}
		if _, ok := body["allowed"]; ok {
			t.Fatalf("503 不得带判定字段（读不到不是判定）：%s", raw)
		}
		detail, _ := body["error"].(string)
		if !strings.Contains(detail, "shadow_comparison") {
			t.Fatalf("503 必须点名读不到的类别：%s", raw)
		}
		if strings.Contains(detail, "oos_conclusion") || strings.Contains(detail, "v1_elements") {
			t.Fatalf("absent 不得被渲染成读不到：%s", raw)
		}
		items, _ := body["evidence"].([]any)
		if len(items) != 4 {
			t.Fatalf("503 也要逐类带出证据状态（4 条），实际 %d：%s", len(items), raw)
		}
	})

	t.Run("四类缺席：缺失清单逐类逐条，不合并成一句", func(t *testing.T) {
		classes := []championEvidenceClass{
			{Class: evidence.ClassStrategyIdentity, Status: evidence.StatusAbsent, Reason: "登记面缺 run_spec_hash 等四项"},
			{Class: evidence.ClassShadowComparison, Status: evidence.StatusAbsent, Reason: "账本中该 run 没有影子对照"},
			{Class: evidence.ClassOOSConclusion, Status: evidence.StatusAbsent, Reason: "账本中该 run 没有样本外结论"},
			{Class: evidence.ClassV1Elements, Status: evidence.StatusAbsent, Reason: "E-V44 只覆盖两腿"},
		}
		router := newChampionTestRouter(openFreeze(t), &championFabricatingStageSource{
			snapshot: ChampionStageSnapshot{Stage: champion.StageShadow, EvidenceClasses: classes},
		})
		status, body, raw := championDoGet(t, router,
			"/api/champion/strategies/"+identity.StrategyRef+"/transitions/production")
		if status != http.StatusOK || body["allowed"] != false {
			t.Fatalf("缺席是判定（200 + allowed=false），实际 %d %s", status, raw)
		}

		want := []string{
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
		}
		missing, _ := body["missing"].([]any)
		if len(missing) != len(want) {
			t.Fatalf("缺失清单必须逐类逐条（%d 条），实际 %d：%s", len(want), len(missing), raw)
		}
		for i, name := range want {
			if missing[i] != name {
				t.Fatalf("missing[%d] 应为 %s，实际 %v（完整 %s）", i, name, missing[i], raw)
			}
		}
		// 缺席类别被补成零值结构时，missing 会退化成 shadow_comparison.report_ref 之类。
		for _, item := range missing {
			name, _ := item.(string)
			if strings.Contains(name, ".") &&
				!strings.HasPrefix(name, "reproducibility.") && !strings.HasPrefix(name, "v1_elements.") {
				t.Fatalf("缺席类别不得补成结构（出现了 %s）：%s", name, raw)
			}
		}

		rejections, _ := body["rejections"].([]any)
		if len(rejections) != len(want) {
			t.Fatalf("拒绝理由必须逐条给（%d 条），实际 %d：%s", len(want), len(rejections), raw)
		}
	})

	t.Run("链条断：503 且 code 可分", func(t *testing.T) {
		broken := &championFakeStore{err: champion.ErrFreezeChainBroken}
		v1Freeze, err := champion.NewV1Freeze(broken)
		if err != nil {
			t.Fatalf("NewV1Freeze: %v", err)
		}
		status, body, raw := championDoGet(t, newChampionTestRouter(v1Freeze, nil), "/api/champion/freeze")
		if status != http.StatusServiceUnavailable {
			t.Fatalf("链断必须 503，实际 %d body=%s", status, raw)
		}
		if body["code"] != championCodeFreezeChainBroken {
			t.Fatalf("code 应为 %s，实际 %v", championCodeFreezeChainBroken, body["code"])
		}
		if _, ok := body["frozen"]; ok {
			t.Fatalf("503 不得返回 frozen 字段（不得折叠成未冻结）：%s", raw)
		}
	})

	t.Run("日志不可读与不自洽：503 且 code 不同", func(t *testing.T) {
		unreadable, err := champion.NewV1Freeze(&championFakeStore{err: champion.ErrFreezeStoreMissing})
		if err != nil {
			t.Fatalf("NewV1Freeze: %v", err)
		}
		status, body, raw := championDoGet(t, newChampionTestRouter(unreadable, nil), "/api/champion/freeze")
		if status != http.StatusServiceUnavailable || body["code"] != championCodeFreezeStoreUnavailable {
			t.Fatalf("日志不可读应 503 + %s，实际 %d %s", championCodeFreezeStoreUnavailable, status, raw)
		}

		undecidable, err := champion.NewV1Freeze(&championFakeStore{err: champion.ErrFreezeInvalid})
		if err != nil {
			t.Fatalf("NewV1Freeze: %v", err)
		}
		status, body, raw = championDoGet(t, newChampionTestRouter(undecidable, nil), "/api/champion/freeze")
		if status != http.StatusServiceUnavailable || body["code"] != championCodeFreezeStateUndecidable {
			t.Fatalf("日志不自洽应 503 + %s，实际 %d %s", championCodeFreezeStateUndecidable, status, raw)
		}
	})

	t.Run("未冻结与读不到状态不同形", func(t *testing.T) {
		empty, err := champion.NewV1Freeze(&championFakeStore{})
		if err != nil {
			t.Fatalf("NewV1Freeze: %v", err)
		}
		status, body, raw := championDoGet(t, newChampionTestRouter(empty, nil), "/api/champion/freeze")
		if status != http.StatusOK || body["frozen"] != false {
			t.Fatalf("空日志应 200 + frozen:false，实际 %d %s", status, raw)
		}
		if _, ok := body["code"]; ok {
			t.Fatalf("200 响应不得带错误 code：%s", raw)
		}
	})

	t.Run("未接线：503 不返回空对象", func(t *testing.T) {
		status, body, raw := championDoGet(t, newChampionTestRouter(nil, nil), "/api/champion/freeze")
		if status != http.StatusServiceUnavailable || body["code"] != championCodeFreezeStoreUnavailable {
			t.Fatalf("未接线冻结日志应 503 + %s，实际 %d %s", championCodeFreezeStoreUnavailable, status, raw)
		}

		status, body, raw = championDoGet(t, newChampionTestRouter(nil, nil),
			"/api/champion/strategies/"+identity.StrategyRef+"/stage")
		if status != http.StatusServiceUnavailable || body["code"] != championCodeStageSourceUnavailable {
			t.Fatalf("未接线阶段来源应 503 + %s，实际 %d %s", championCodeStageSourceUnavailable, status, raw)
		}
		if _, ok := body["stage"]; ok {
			t.Fatalf("503 不得返回空阶段：%s", raw)
		}
	})

	t.Run("未登记 404、不可投影 503、不可读 503 三者不同形", func(t *testing.T) {
		path := "/api/champion/strategies/" + identity.StrategyRef + "/stage"

		status, body, raw404 := championDoGet(t, newChampionTestRouter(openFreeze(t),
			&championFabricatingStageSource{err: ErrChampionStageNotRegistered}), path)
		if status != http.StatusNotFound || body["code"] != championCodeStageNotFound {
			t.Fatalf("未登记应 404 + %s，实际 %d %s", championCodeStageNotFound, status, raw404)
		}
		if _, ok := body["stage"]; ok {
			t.Fatalf("404 不得带阶段字段：%s", raw404)
		}

		status, body, rawUnmapped := championDoGet(t, newChampionTestRouter(openFreeze(t),
			&championFabricatingStageSource{err: ErrChampionStageUnmapped}), path)
		if status != http.StatusServiceUnavailable || body["code"] != championCodeStageUnmapped {
			t.Fatalf("不可投影应 503 + %s，实际 %d %s", championCodeStageUnmapped, status, rawUnmapped)
		}
		if _, ok := body["stage"]; ok {
			t.Fatalf("不可投影不得带阶段字段：%s", rawUnmapped)
		}

		status, body, rawUnreadable := championDoGet(t, newChampionTestRouter(openFreeze(t),
			&championFabricatingStageSource{err: errStageLedgerDown}), path)
		if status != http.StatusServiceUnavailable || body["code"] != championCodeStageSourceUnavailable {
			t.Fatalf("账本不可读应 503 + %s，实际 %d %s", championCodeStageSourceUnavailable, status, rawUnreadable)
		}

		if raw404 == rawUnmapped || rawUnmapped == rawUnreadable || raw404 == rawUnreadable {
			t.Fatalf("三种情形响应体必须互不相似：\n404=%s\nunmapped=%s\nunreadable=%s",
				raw404, rawUnmapped, rawUnreadable)
		}
	})

	t.Run("目标阶段非法：400", func(t *testing.T) {
		evidence, _ := championTestEvidence(identity)
		stages := &championFabricatingStageSource{snapshot: ChampionStageSnapshot{Stage: champion.StageShadow, Evidence: evidence}}
		status, body, raw := championDoGet(t, newChampionTestRouter(openFreeze(t), stages),
			"/api/champion/strategies/"+identity.StrategyRef+"/transitions/beta")
		if status != http.StatusBadRequest || body["code"] != championCodeInvalidStage {
			t.Fatalf("非法目标阶段应 400 + %s，实际 %d %s", championCodeInvalidStage, status, raw)
		}
	})
}
