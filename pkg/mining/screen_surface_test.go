package mining

import (
	"context"
	"reflect"
	"testing"
	"time"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
)

// TestScreenSurfaceEliminationOnly 钉住 I-V11.P3 的核内面：海选对上层只暴露
// Screen 一个方法，流水线上没有任何转正入口；跑完一轮账本最远到 screened。
//
// 与 cmd/analysis 的 `TestScreenNoPromotion` 互补：那边查「本进程没有转正端点」，
// 这边查「海选面本身没有转正方法」。
func TestScreenSurfaceEliminationOnly(t *testing.T) {
	t.Run("面只有 Screen", func(t *testing.T) {
		face := reflect.TypeOf((*ScreenSurface)(nil)).Elem()
		if face.NumMethod() != 1 || face.Method(0).Name != "Screen" {
			t.Fatalf("海选面对上层只该有 Screen 一个方法，got %d 个", face.NumMethod())
		}
		pipeline := reflect.TypeOf(&Pipeline{})
		forbidden := []string{"Approve", "Promote", "Activate", "MarkValidated", "Rollback", "Register"}
		for i := 0; i < pipeline.NumMethod(); i++ {
			name := pipeline.Method(i).Name
			for _, f := range forbidden {
				if name == f {
					t.Fatalf("海选流水线不得暴露转正/登记方法 %q", f)
				}
			}
		}
	})

	t.Run("跑完一轮账本最远只到 screened", func(t *testing.T) {
		snap := NewSnapshot(map[string]map[string][]float64{
			"close": {"AAA": {10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21}},
		})
		cand := Candidate{
			Name:          cdom.FactorMomentum,
			Formula:       "close / ts_delay(close, 5) - 1",
			Validity:      "close > 0 and ts_delay(close, 5) > 0",
			Lookahead:     "trade_date",
			Lookback:      10,
			EffectiveFrom: "2026-11-20",
			Provenance: Provenance{
				SourceKind:   cdom.FactorSourceAI,
				Generator:    "unit-test-generator",
				Generation:   1,
				NumTrials:    10,
				FailedTrials: 2,
			},
		}
		book := NewRegistrationBook()
		var surface ScreenSurface = NewPipeline(staticProposer{cands: []Candidate{cand}}, stubEvaluator{m: strongMetrics()}, snap, book, "unit-test-registrar")

		records, err := surface.Screen(context.Background())
		if err != nil {
			t.Fatalf("Screen: %v", err)
		}
		if len(records) != 1 || records[0].Verdict() != VerdictAdvanced {
			t.Fatalf("候选应过海选，got %+v", records)
		}
		st, ok := book.Status(cdom.FactorMomentum, records[0].VersionHash)
		if !ok || st != domain.RegistrationScreened {
			t.Fatalf("海选的结果只能是 screened（无转正权，ADR-045 D8），got %q ok=%v", st, ok)
		}
		// 转正仍要证据包：海选面拿不到这条路。
		if _, err := book.Approve(cdom.FactorMomentum, records[0].VersionHash, "carol", "海选后直接转正", nil, nil, time.Now().UTC()); err == nil {
			t.Fatal("无证据包的转正必须被拒")
		}
	})
}
