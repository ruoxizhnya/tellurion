package mining

import (
	"context"
	"fmt"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// thousandBatch 造 1000 条互不相同的候选（公式在 20 个窗口上变、生效日逐日
// 错开，故版本哈希两两不同），用于千条批量本。
func thousandBatch(n int) []Candidate {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	out := make([]Candidate, n)
	for i := 0; i < n; i++ {
		window := 5 + i%20
		out[i] = Candidate{
			Name:          cdom.FactorMomentum,
			Formula:       fmt.Sprintf("close / ts_delay(close, %d) - 1", window),
			Validity:      fmt.Sprintf("close > 0 and ts_delay(close, %d) > 0", window),
			Lookahead:     "trade_date",
			Lookback:      40,
			EffectiveFrom: base.AddDate(0, 0, i).Format("2006-01-02"),
			Provenance: Provenance{
				SourceKind:   cdom.FactorSourceAI,
				Generator:    "cost-harness",
				Generation:   1,
				NumTrials:    n,
				FailedTrials: n / 5,
			},
		}
	}
	return out
}

// TestThousandBatchCost 是 I-V11.P5 的量本判据：千条批必须在预算内跑完，
// 且量测口径自洽（三分类合计 = 候选数、折算值非零）。
//
// 预算取 5s：这是日频盘后窗口的数量级上限（一轮几千条要在分钟级内出现结论），
// 不是性能竞赛。真跑出来的数字写在 reports/v2/E-V11-1/thousand-batch.md。
func TestThousandBatchCost(t *testing.T) {
	const n = 1000
	snap := testSnapshot()
	book := NewRegistrationBook()
	p := NewPipeline(staticProposer{cands: thousandBatch(n)}, stubEvaluator{m: strongMetrics()}, snap, book, "unit-test-registrar")
	p.now = func() time.Time { return time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC) }

	records, report, err := MeasureScreen(context.Background(), p)
	if err != nil {
		t.Fatalf("MeasureScreen: %v", err)
	}
	if len(records) != n {
		t.Fatalf("want %d records, got %d", n, len(records))
	}
	if report.Candidates != n {
		t.Fatalf("cost report must count candidates, got %d", report.Candidates)
	}
	if report.Advanced+report.Eliminated+report.Unevaluable != n {
		t.Fatalf("三分类合计必须等于候选数，got advanced=%d eliminated=%d unevaluable=%d",
			report.Advanced, report.Eliminated, report.Unevaluable)
	}
	if report.PerThousandElapsed <= 0 || report.PerThousandAllocBytes == 0 {
		t.Fatalf("千条折算必须非零，got elapsed=%v alloc=%d",
			report.PerThousandElapsed, report.PerThousandAllocBytes)
	}
	if report.PerThousandElapsed > 5*time.Second {
		t.Fatalf("千条批耗时 %v 超出预算 5s（量本口径：日频盘后窗口）", report.PerThousandElapsed)
	}
	t.Logf("千条批量本：candidates=%d elapsed=%v per_thousand=%v alloc=%dB per_thousand_alloc=%dB advanced=%d eliminated=%d unevaluable=%d",
		report.Candidates, report.Elapsed, report.PerThousandElapsed,
		report.AllocBytes, report.PerThousandAllocBytes,
		report.Advanced, report.Eliminated, report.Unevaluable)
}

// 空批不折算（除零会给出无穷大「每千条成本」，那是噪声）。
func TestMeasureScreen_EmptyBatch(t *testing.T) {
	p := NewPipeline(staticProposer{}, stubEvaluator{m: strongMetrics()}, testSnapshot(), NewRegistrationBook(), "reg")
	_, report, err := MeasureScreen(context.Background(), p)
	if err != nil {
		t.Fatalf("MeasureScreen: %v", err)
	}
	if report.Candidates != 0 || report.PerThousandElapsed != 0 || report.PerThousandAllocBytes != 0 {
		t.Fatalf("空批不得折算，got %+v", report)
	}

	if _, _, err := MeasureScreen(context.Background(), nil); err == nil {
		t.Fatal("nil 流水线必须报错")
	}
}
