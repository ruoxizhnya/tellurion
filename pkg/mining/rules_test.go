package mining

import (
	"context"
	"errors"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"
)

// TestPreRegisteredRules 钉住 I-V11.P2 的判据（E-V11-3）：判定规则先于结果
// 登记、本轮锁定；跑完再改规则一律拒绝；规则不是摆设——它真的决定收不收。
func TestPreRegisteredRules(t *testing.T) {
	t.Run("默认规则与出厂阈值一致且指纹确定", func(t *testing.T) {
		rules := DefaultGovernanceRules()
		if rules.Alpha != DefaultAlpha || rules.MinRetention != DefaultMinRetention {
			t.Fatalf("default rules must mirror the shipped thresholds, got %+v", rules)
		}
		if rules.Hash() != DefaultGovernanceRules().Hash() {
			t.Fatal("同内容必须同指纹（否则锁定无从核对）")
		}
		tightened := rules
		tightened.MinRetention = 0.9
		if tightened.Hash() == rules.Hash() {
			t.Fatal("改任一位必须换指纹")
		}
	})

	t.Run("运行前可登记，运行后拒绝改", func(t *testing.T) {
		book := NewRegistrationBook()
		p := NewPipeline(staticProposer{cands: []Candidate{goodCandidate()}}, stubEvaluator{m: strongMetrics()}, testSnapshot(), book, "unit-test-registrar")
		p.now = func() time.Time { return time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC) }

		rules := GovernanceRules{Alpha: 0.01, MinRetention: 0.6}
		if err := p.PreRegisterRules(rules); err != nil {
			t.Fatalf("运行前登记必须被接受，got %v", err)
		}
		got, hash := p.Rules()
		if got != rules || hash != rules.Hash() {
			t.Fatalf("Rules() 必须返回已登记规则与指纹，got %+v %s", got, hash)
		}
		if _, err := p.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}

		// 跑完再改：拒绝（拿结果反推门槛在这条路径上不可能）。
		loosened := GovernanceRules{Alpha: 0.2, MinRetention: 0.1}
		if err := p.PreRegisterRules(loosened); !errors.Is(err, ErrRulesLocked) {
			t.Fatalf("运行后改规则必须被拒，got %v", err)
		}
		if got, _ := p.Rules(); got != rules {
			t.Fatalf("拒绝后规则不得被改写，got %+v", got)
		}
	})

	t.Run("非法规则被拒", func(t *testing.T) {
		p := NewPipeline(staticProposer{}, stubEvaluator{}, testSnapshot(), NewRegistrationBook(), "reg")
		for name, rules := range map[string]GovernanceRules{
			"alpha=0":     {Alpha: 0, MinRetention: 0.5},
			"alpha>=1":    {Alpha: 1, MinRetention: 0.5},
			"retention=0": {Alpha: 0.05, MinRetention: 0},
			"retention>1": {Alpha: 0.05, MinRetention: 1.2},
		} {
			if err := p.PreRegisterRules(rules); err == nil {
				t.Fatalf("%s：越界规则必须被拒", name)
			}
		}
	})

	t.Run("规则真的决定收不收", func(t *testing.T) {
		book := NewRegistrationBook()
		p := NewPipeline(staticProposer{cands: []Candidate{goodCandidate()}}, stubEvaluator{m: strongMetrics()}, testSnapshot(), book, "unit-test-registrar")
		p.now = func() time.Time { return time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC) }
		// 保留比阈值提到 0.95：样本外 0.20 / 样本内 0.30 ≈ 0.67 < 0.95 → 淘汰。
		if err := p.PreRegisterRules(GovernanceRules{Alpha: DefaultAlpha, MinRetention: 0.95}); err != nil {
			t.Fatalf("pre-register: %v", err)
		}
		records, err := p.Run(context.Background())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if records[0].Verdict() != VerdictEliminated {
			t.Fatalf("收紧后的规则必须真的挡住候选，got verdict=%s", records[0].Verdict())
		}
		if _, ok := book.Status(cdom.FactorMomentum, records[0].VersionHash); ok {
			t.Fatal("被淘汰的候选不得进账本")
		}
	})
}
