package mining

import (
	"context"
	"math"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

import "tellurion/pkg/domain"

// funcEvaluator 按候选给出不同的研究验证结果（海选三分类需要可控输入）。
type funcEvaluator func(Candidate) Metrics

func (f funcEvaluator) Evaluate(_ context.Context, c Candidate, _ *Snapshot) (Metrics, error) {
	return f(c), nil
}

// TestScreenPipeline 钉住 I-V11.P1 的判据：海选在只读列式快照上批求值，
// 结局三分类硬分开——进精验 / 淘汰 / 不可评估（数据缺口不记淘汰）。
func TestScreenPipeline(t *testing.T) {
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	snap := testSnapshot()

	// 缺列候选：roe 是规范层合法字段，但这份快照没装 → 不可评估。
	missingField := goodCandidate()
	missingField.Formula = "close / roe"
	missingField.Validity = "close > 0 and roe > 0"

	// 淘汰候选：公式与治理都「能跑」，但样本外明显退化 → 治理拒收。
	weak := goodCandidate()
	weak.Formula = "close / ts_delay(close, 5) - 1"
	weak.Validity = "close > 0 and ts_delay(close, 5) > 0"
	weak.Lookback = 20

	proposer := staticProposer{cands: []Candidate{goodCandidate(), missingField, weak}}
	evaluator := funcEvaluator(func(c Candidate) Metrics {
		switch c.Formula {
		case weak.Formula:
			return Metrics{InSampleIC: 0.30, OutSampleIC: -0.05, NumPeriods: 252}
		default:
			return strongMetrics()
		}
	})

	book := NewRegistrationBook()
	p := NewPipeline(proposer, evaluator, snap, book, "unit-test-registrar")
	p.now = func() time.Time { return at }

	records, err := p.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("want 3 records, got %d", len(records))
	}
	byFormula := make(map[string]Record, len(records))
	for _, rec := range records {
		byFormula[rec.Candidate.Formula] = rec
	}

	t.Run("通过者进精验且只到 screened", func(t *testing.T) {
		rec := byFormula[goodCandidate().Formula]
		if rec.Verdict() != VerdictAdvanced || !rec.Admitted {
			t.Fatalf("want advanced, got verdict=%s admitted=%v reason=%q", rec.Verdict(), rec.Admitted, rec.RejectReason)
		}
		st, ok := book.Status(cdom.FactorMomentum, rec.VersionHash)
		if !ok || st != domain.RegistrationScreened {
			t.Fatalf("海选只能把版本推到 screened（无转正权），got %q ok=%v", st, ok)
		}
	})

	t.Run("数据缺口记不可评估而非淘汰", func(t *testing.T) {
		rec := byFormula[missingField.Formula]
		if rec.Verdict() != VerdictUnevaluable || !rec.Unevaluable {
			t.Fatalf("缺列必须记 unevaluable，got verdict=%s reason=%q", rec.Verdict(), rec.RejectReason)
		}
		if len(rec.MissingFields) != 1 || rec.MissingFields[0] != "roe" {
			t.Fatalf("必须点名缺哪一列（补齐后原样重跑），got %v", rec.MissingFields)
		}
		if rec.Admitted || rec.Attestation != nil {
			t.Fatal("不可评估的候选不得进库，也不得拿到沙箱凭证")
		}
		if _, ok := book.Status(cdom.FactorMomentum, rec.VersionHash); ok {
			t.Fatal("不可评估的候选不得写进账本")
		}
	})

	t.Run("治理不过记淘汰", func(t *testing.T) {
		rec := byFormula[weak.Formula]
		if rec.Verdict() != VerdictEliminated || rec.Unevaluable {
			t.Fatalf("治理不过必须记淘汰，got verdict=%s unevaluable=%v", rec.Verdict(), rec.Unevaluable)
		}
		if rec.RejectReason == "" {
			t.Fatal("淘汰必须带理由")
		}
		if _, ok := book.Status(cdom.FactorMomentum, rec.VersionHash); ok {
			t.Fatal("淘汰候选不得进账本")
		}
	})

	t.Run("快照列式求值在同一份数据上逐点稳定", func(t *testing.T) {
		def, err := goodCandidate().Definition()
		if err != nil {
			t.Fatalf("definition: %v", err)
		}
		first, err := EvaluateOnSnapshot(def, snap)
		if err != nil {
			t.Fatalf("evaluate: %v", err)
		}
		second, err := EvaluateOnSnapshot(def, snap)
		if err != nil {
			t.Fatalf("evaluate again: %v", err)
		}
		finite := 0
		for sym, series := range first {
			if len(series) != len(second[sym]) {
				t.Fatalf("same snapshot must give same shape, got %d vs %d", len(series), len(second[sym]))
			}
			for i := range series {
				if series[i] != second[sym][i] && !(math.IsNaN(series[i]) && math.IsNaN(second[sym][i])) {
					t.Fatalf("同快照两次求值必须逐点相等：%s[%d] %v vs %v", sym, i, series[i], second[sym][i])
				}
				if !math.IsNaN(series[i]) {
					finite++
				}
			}
		}
		if finite == 0 {
			t.Fatal("合规公式在样例快照上必须产出有限值（否则海选判据无意义）")
		}
	})

	t.Run("快照缺列判定", func(t *testing.T) {
		if got := snap.MissingFields([]string{"close", "roe"}); len(got) != 1 || got[0] != "roe" {
			t.Fatalf("MissingFields 必须点名缺列，got %v", got)
		}
		if got := (*Snapshot)(nil).MissingFields([]string{"close"}); len(got) != 1 {
			t.Fatalf("nil 快照下所有列都算缺失，got %v", got)
		}
	})
}
