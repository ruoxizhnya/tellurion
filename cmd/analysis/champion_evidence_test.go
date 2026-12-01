package main

// B3 判据：证据包读面的状态码 → 三态语义映射。
//
// 每条用例钉一个**不可互换**的失败面：
//  1. 200 ⇒ 逐类结论（absent 也是结论），不自作主张；
//  2. 503 evidence_unavailable ⇒ ErrChampionEvidenceUnavailable，且保留下游 reason；
//  3. 404 ⇒ ErrChampionEvidenceRunUnknown（账本不认识这个 run，仍不是 absent）；
//  4. 传输失败 / 超时 ⇒ ErrChampionEvidenceUnavailable（读不到 ≠ 没有）；
//  5. 200 但包不自洽（空 items）⇒ unavailable，不能当成「没有证据」。

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/evidence"
)

func TestOrchestrationEvidencePackReader(t *testing.T) {
	t.Run("200：逐类结论原样返回", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/runs/run-1/evidence-pack" {
				t.Errorf("路径应为 /api/runs/run-1/evidence-pack，实际 %s", r.URL.Path)
			}
			if r.Header.Get("Authorization") != "Bearer secret" {
				t.Errorf("未带鉴权头：%v", r.Header)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"run_id":"run-1","items":[
				{"class":"shadow_comparison","status":"present","ref":"analytics://shadow-reports/reg-1","hash":"` + strings.Repeat("a", 64) + `",
				 "shadow":{"candidate_run_id":"run-1","baseline_run_id":"run-0","baseline_run_spec_hash":"sha256:base",
				 "shadow_spec_hash":"sha256:spec","candidate_version_hash":"sha256:v1","baseline_version_hash":"sha256:v0",
				 "report_ref":"analytics://shadow-reports/reg-1","report_hash":"` + strings.Repeat("a", 64) + `",
				 "basis":"out_of_sample","complete":true,"metrics_total":5,"metrics_failed":0}},
				{"class":"oos_conclusion","status":"absent","reason":"账本中该 run 没有样本外结论"}]}`))
		}))
		defer server.Close()

		reader := newOrchestrationEvidencePackReader(server.URL, "secret", server.Client())
		pack, err := reader.Pack(context.Background(), "run-1")
		if err != nil {
			t.Fatalf("200 不应报错：%v", err)
		}
		if len(pack.Items) != 2 || pack.Items[1].Status != evidence.StatusAbsent {
			t.Fatalf("逐类结论应原样返回：%+v", pack.Items)
		}
	})

	t.Run("503：读不到（保留 reason），不是 absent", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"run_id":"run-1","code":"evidence_unavailable","error":"证据读不到：shadow_comparison","items":[
				{"class":"shadow_comparison","status":"unavailable","reason":"账本读取失败：connection refused"},
				{"class":"oos_conclusion","status":"absent","reason":"账本中该 run 没有样本外结论"}]}`))
		}))
		defer server.Close()

		reader := newOrchestrationEvidencePackReader(server.URL, "", server.Client())
		pack, err := reader.Pack(context.Background(), "run-1")
		if !errors.Is(err, ErrChampionEvidenceUnavailable) {
			t.Fatalf("503 必须报读不到，实际 %v", err)
		}
		if errors.Is(err, ErrChampionEvidenceRunUnknown) {
			t.Fatalf("503 不是「账本没有这个 run」：%v", err)
		}
		if len(pack.Items) != 2 || pack.Items[0].Reason != "账本读取失败：connection refused" {
			t.Fatalf("503 也要保留逐类 reason：%+v", pack.Items)
		}
	})

	t.Run("404：账本不认识这个 run，仍不是 absent", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"job not found","code":"job_not_found"}`))
		}))
		defer server.Close()

		reader := newOrchestrationEvidencePackReader(server.URL, "", server.Client())
		_, err := reader.Pack(context.Background(), "missing-run")
		if !errors.Is(err, ErrChampionEvidenceRunUnknown) {
			t.Fatalf("404 必须报 run 未知，实际 %v", err)
		}
		if !errors.Is(err, ErrChampionEvidenceUnavailable) {
			t.Fatalf("run 未知同样属于「读不到」：%v", err)
		}
	})

	t.Run("传输失败/超时：读不到，不是没有", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		endpoint := server.URL
		server.Close() // 端口已关：连接失败

		reader := newOrchestrationEvidencePackReader(endpoint, "", http.DefaultClient)
		_, err := reader.Pack(context.Background(), "run-1")
		if !errors.Is(err, ErrChampionEvidenceUnavailable) {
			t.Fatalf("连接失败必须报读不到，实际 %v", err)
		}

		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer server2.Close()
		reader2 := newOrchestrationEvidencePackReader(server2.URL, "", server2.Client())
		_, err = reader2.Pack(canceled, "run-1")
		if !errors.Is(err, ErrChampionEvidenceUnavailable) {
			t.Fatalf("超时/取消必须报读不到，实际 %v", err)
		}
	})

	t.Run("200 但包不自洽：unavailable，不当成没有证据", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"run_id":"run-1","items":[]}`))
		}))
		defer server.Close()

		reader := newOrchestrationEvidencePackReader(server.URL, "", server.Client())
		_, err := reader.Pack(context.Background(), "run-1")
		if !errors.Is(err, ErrChampionEvidenceUnavailable) {
			t.Fatalf("空 items 必须报读不到（空数组无法区分「没有」与「读不到」），实际 %v", err)
		}
	})

	t.Run("其他状态码：读不到", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()

		reader := newOrchestrationEvidencePackReader(server.URL, "", server.Client())
		_, err := reader.Pack(context.Background(), "run-1")
		if !errors.Is(err, ErrChampionEvidenceUnavailable) {
			t.Fatalf("5xx 必须报读不到，实际 %v", err)
		}
	})

	t.Run("未接线：读不到并说明", func(t *testing.T) {
		var reader *orchestrationEvidencePackReader
		_, err := reader.Pack(context.Background(), "run-1")
		if !errors.Is(err, ErrChampionEvidenceUnavailable) {
			t.Fatalf("未接线必须报读不到，实际 %v", err)
		}
		reader = newOrchestrationEvidencePackReader("", "", nil)
		_, err = reader.Pack(context.Background(), "run-1")
		if !errors.Is(err, ErrChampionEvidenceUnavailable) {
			t.Fatalf("空基址必须报读不到，实际 %v", err)
		}
	})

	t.Run("缺 run 坐标：读不到", func(t *testing.T) {
		reader := newOrchestrationEvidencePackReader("http://orch", "", nil)
		_, err := reader.Pack(context.Background(), "  ")
		if !errors.Is(err, ErrChampionEvidenceUnavailable) {
			t.Fatalf("缺坐标必须报读不到，实际 %v", err)
		}
	})
}

// validShadowItem 是一份「结论齐全、坐标自洽」的包条目（B4 形状）。
func validShadowItem(class evidence.Class) evidence.PackItem {
	if class == evidence.ClassOOSConclusion {
		oos := &evidence.OOSPayload{
			CandidateRunID:       "run-1",
			CandidateVersionHash: "sha256:candidate-version",
			Basis:                evidence.BasisOutOfSample,
			ReportRef:            "core://walkforward/report-1",
			ReportHash:           strings.Repeat("b", 64),
			Completed:            true,
			Passed:               true,
			Windows:              8,
			IsolationGapDays:     8,
			TrainDays:            250,
			TestDays:             60,
			StepDays:             60,
		}
		return evidence.PackItem{
			Class:  class,
			Status: evidence.StatusPresent,
			Ref:    oos.ReportRef,
			Hash:   oos.ReportHash,
			OOS:    oos,
		}
	}
	shadow := &evidence.ShadowComparisonPayload{
		CandidateRunID:       "run-1",
		BaselineRunID:        "run-0",
		BaselineRunSpecHash:  "sha256:base",
		ShadowSpecHash:       "sha256:spec",
		CandidateVersionHash: "sha256:candidate-version",
		BaselineVersionHash:  "sha256:baseline-version",
		ReportRef:            "analytics://shadow-reports/reg-1",
		ReportHash:           strings.Repeat("a", 64),
		Basis:                evidence.BasisOutOfSample,
		Complete:             true,
		MetricsTotal:         5,
		MetricsFailed:        0,
	}
	return evidence.PackItem{
		Class:  class,
		Status: evidence.StatusPresent,
		Ref:    shadow.ReportRef,
		Hash:   shadow.ReportHash,
		Shadow: shadow,
	}
}

// TestLedgerClassOf 钉住「包 → core 结论」的映射：三态互不借道，present 必须带结论。
func TestLedgerClassOf(t *testing.T) {
	cause := fmt.Errorf("%w: 账本读取失败", ErrChampionEvidenceUnavailable)

	absent, absentItem := ledgerClassOf(evidence.ClassShadowComparison, []evidence.PackItem{
		{Class: evidence.ClassShadowComparison, Status: evidence.StatusAbsent, Reason: "账本中该 run 没有影子对照"},
	}, nil, "run-1")
	if absent.Status != evidence.StatusAbsent || absent.Reason != "账本中该 run 没有影子对照" || absentItem != nil {
		t.Fatalf("absent 应原样保留且不带结构：%+v %+v", absent, absentItem)
	}

	unreadable, unreadableItem := ledgerClassOf(evidence.ClassShadowComparison, nil, cause, "run-1")
	if unreadable.Status != evidence.StatusUnavailable || unreadableItem != nil {
		t.Fatalf("读取失败应报 unavailable：%+v %+v", unreadable, unreadableItem)
	}

	present, presentItem := ledgerClassOf(evidence.ClassShadowComparison,
		[]evidence.PackItem{validShadowItem(evidence.ClassShadowComparison)}, nil, "run-1")
	if present.Status != evidence.StatusPresent || presentItem == nil || presentItem.Shadow == nil {
		t.Fatalf("结论齐全的 present 应带出结论本体：%+v %+v", present, presentItem)
	}
	if present.Ref != presentItem.Ref || present.Hash != presentItem.Hash {
		t.Fatalf("present 的坐标必须与结论一致：%+v %+v", present, presentItem)
	}

	// 只有坐标（B3 之前的包形状）或结论缺字段 ⇒ unavailable 并点名，不是 present。
	coordinatesOnly, onlyItem := ledgerClassOf(evidence.ClassShadowComparison, []evidence.PackItem{
		{Class: evidence.ClassShadowComparison, Status: evidence.StatusPresent,
			Ref: "analytics://shadow-reports/reg-1", Hash: strings.Repeat("a", 64)},
	}, nil, "run-1")
	if coordinatesOnly.Status != evidence.StatusUnavailable || onlyItem != nil {
		t.Fatalf("只有坐标不得算 present：%+v %+v", coordinatesOnly, onlyItem)
	}
	if !strings.Contains(coordinatesOnly.Reason, "结论不完整") {
		t.Fatalf("降级必须说明结论不完整：%q", coordinatesOnly.Reason)
	}

	missing, missingItem := ledgerClassOf(evidence.ClassOOSConclusion, []evidence.PackItem{
		{Class: evidence.ClassShadowComparison, Status: evidence.StatusAbsent, Reason: "x"},
	}, nil, "run-1")
	if missing.Status != evidence.StatusUnavailable || missingItem != nil {
		t.Fatalf("包里没有这一类应报读不到（形状不一致）：%+v", missing)
	}
}

// TestShadowComparisonOfCarriesSpecHash 钉住「口径指纹不能在本层蒸发」。
//
// 病根（CORE-V2-V25-P2-SHADOW-CALIBER-WIRING 第一段）：contracts 的
// `ShadowComparisonPayload` 一直带着 `shadow_spec_hash`，证据包也把它原样送上
// 来，但 `shadowComparisonOf` 没有映射它 —— 数据在、链断了：下游闸门想判「两侧
// 同一把尺子」也看不见这枚指纹，而且**不报错**。这条用例只钉这一根线：包里有什么，
// 闸门输入里就必须有什么。
func TestShadowComparisonOfCarriesSpecHash(t *testing.T) {
	item := validShadowItem(evidence.ClassShadowComparison)
	if item.Shadow == nil || item.Shadow.ShadowSpecHash == "" {
		t.Fatal("样本包条目自身必须带非空 shadow_spec_hash，否则这条用例证明不了任何事")
	}
	mapped := shadowComparisonOf(item)
	if mapped == nil {
		t.Fatal("present 的影子条目必须映射成闸门输入")
	}
	if mapped.ShadowSpecHash != item.Shadow.ShadowSpecHash {
		t.Fatalf("口径指纹在映射中被丢弃：包里 %q，闸门输入 %q",
			item.Shadow.ShadowSpecHash, mapped.ShadowSpecHash)
	}
}
