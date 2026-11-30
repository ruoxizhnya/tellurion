package mining

import (
	"context"
	"testing"
	"time"
)

// TestEliminationAudit 钉住 I-V11.P6 的判据（E-V11-3）：每条淘汰都带理由
// 与「哪一轮」的运行指纹；无理由的淘汰留痕被拒；换规则/换数据即换轮次。
func TestEliminationAudit(t *testing.T) {
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	weak := goodCandidate()
	weak.Formula = "close / ts_delay(close, 5) - 1"
	weak.Validity = "close > 0 and ts_delay(close, 5) > 0"

	evaluator := funcEvaluator(func(c Candidate) Metrics {
		if c.Formula == weak.Formula {
			return Metrics{InSampleIC: 0.30, OutSampleIC: -0.05, NumPeriods: 252}
		}
		return strongMetrics()
	})
	newRun := func(snap *Snapshot, book *RegistrationBook) *Pipeline {
		p := NewPipeline(staticProposer{cands: []Candidate{goodCandidate(), weak}}, evaluator, snap, book, "unit-test-registrar")
		p.now = func() time.Time { return at }
		return p
	}

	book := NewRegistrationBook()
	records, err := newRun(testSnapshot(), book).Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("want 2 records, got %d", len(records))
	}

	eliminated := records[1]
	if eliminated.Verdict() != VerdictEliminated {
		t.Fatalf("第二条必须被淘汰，got %s", eliminated.Verdict())
	}

	t.Run("同一轮共享运行指纹", func(t *testing.T) {
		if len(records[0].RunHash) != 64 || len(eliminated.RunHash) != 64 {
			t.Fatalf("每条留痕都必须带 64 位运行指纹，got %q / %q", records[0].RunHash, eliminated.RunHash)
		}
		if records[0].RunHash != eliminated.RunHash {
			t.Fatalf("同一轮必须同指纹（进精验与淘汰同源），got %s vs %s",
				records[0].RunHash, eliminated.RunHash)
		}
	})

	t.Run("淘汰留痕带理由且过领域校验", func(t *testing.T) {
		ev, ok := eliminated.Evidence()
		if !ok {
			t.Fatal("带版本哈希的淘汰候选必须能投影成留痕")
		}
		if ev.Admitted || ev.RejectReason == "" {
			t.Fatalf("淘汰留痕必须带理由，got %+v", ev)
		}
		if ev.RunHash != eliminated.RunHash {
			t.Fatalf("留痕的运行指纹必须与记录一致，got %s", ev.RunHash)
		}
		if err := ev.Validate(); err != nil {
			t.Fatalf("淘汰留痕必须过领域校验，got %v", err)
		}
	})

	t.Run("淘汰无理由被拒", func(t *testing.T) {
		ev, ok := eliminated.Evidence()
		if !ok {
			t.Fatal("projection")
		}
		ev.RejectReason = ""
		if err := ev.Validate(); err == nil {
			t.Fatal("无理由的淘汰留痕必须被拒（存储层 Save 同一道校验）")
		}
	})

	t.Run("换数据换轮次，同输入可复现", func(t *testing.T) {
		same, err := newRun(testSnapshot(), NewRegistrationBook()).Run(context.Background())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if same[0].RunHash != records[0].RunHash {
			t.Fatalf("同规则同快照同候选必须同指纹，got %s vs %s", same[0].RunHash, records[0].RunHash)
		}

		other := testSnapshot()
		other.Fields["close"]["AAA"][3] += 0.5 // 改一个点位即换数据身份
		changed, err := newRun(other, NewRegistrationBook()).Run(context.Background())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if changed[0].RunHash == records[0].RunHash {
			t.Fatal("换快照必须换运行指纹")
		}
	})

	t.Run("换规则换轮次", func(t *testing.T) {
		p := newRun(testSnapshot(), NewRegistrationBook())
		if err := p.PreRegisterRules(GovernanceRules{Alpha: 0.01, MinRetention: 0.5}); err != nil {
			t.Fatalf("pre-register: %v", err)
		}
		changed, err := p.Run(context.Background())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if changed[0].RunHash == records[0].RunHash {
			t.Fatal("换规则必须换运行指纹")
		}
	})
}
