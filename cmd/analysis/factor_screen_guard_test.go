package main

// I-V11.P3：海选只有淘汰权——「海选直接转正」不是被约定禁止，而是这条路径上
// 根本没有那个接口可调。本测试同时钉三处：
//
//  1. pkg/mining 对外暴露的海选面（ScreenSurface）只有 Screen 一个方法；
//  2. 跑完一轮海选，账本里最远只到 screened（approved/production 不出现）；
//  3. analysis 的路由表里没有任何转正端点（/approve、/promote 之类）。
//
// 这三处任意一处被改出「转正捷径」，本测试变红。

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdom "github.com/ruoxizhnya/tellurion-contracts/domain"

	"tellurion/pkg/domain"
	"tellurion/pkg/mining"
)

type screenTestProposer struct{ cands []mining.Candidate }

func (p screenTestProposer) Propose(context.Context) ([]mining.Candidate, error) {
	return p.cands, nil
}

type screenTestEvaluator struct{}

func (screenTestEvaluator) Evaluate(context.Context, mining.Candidate, *mining.Snapshot) (mining.Metrics, error) {
	return mining.Metrics{InSampleIC: 0.30, OutSampleIC: 0.20, NumPeriods: 252}, nil
}

func TestScreenNoPromotion(t *testing.T) {
	t.Run("海选面只有 Screen", func(t *testing.T) {
		face := reflect.TypeOf((*mining.ScreenSurface)(nil)).Elem()
		require.Equal(t, 1, face.NumMethod(), "海选面对上层只该有一个方法（Screen）")
		require.Equal(t, "Screen", face.Method(0).Name)

		// 就算调用方拿到具体类型，也没有任何转正方法可调。
		pipeline := reflect.TypeOf(&mining.Pipeline{})
		forbidden := []string{"Approve", "Promote", "Activate", "MarkValidated", "Rollback", "Register"}
		for i := 0; i < pipeline.NumMethod(); i++ {
			name := pipeline.Method(i).Name
			for _, f := range forbidden {
				assert.NotEqual(t, f, name, "海选流水线不得暴露转正/登记方法 %q", f)
			}
		}
	})

	t.Run("跑完一轮海选账本最远只到 screened", func(t *testing.T) {
		snap := mining.NewSnapshot(map[string]map[string][]float64{
			"close": {"AAA": {10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21}},
		})
		cand := mining.Candidate{
			Name:          cdom.FactorMomentum,
			Formula:       "close / ts_delay(close, 5) - 1",
			Validity:      "close > 0 and ts_delay(close, 5) > 0",
			Lookahead:     "trade_date",
			Lookback:      10,
			EffectiveFrom: "2026-11-20",
			Provenance: mining.Provenance{
				SourceKind:   cdom.FactorSourceAI,
				Generator:    "unit-test-generator",
				Generation:   1,
				NumTrials:    10,
				FailedTrials: 2,
			},
		}
		book := mining.NewRegistrationBook()
		var surface mining.ScreenSurface = mining.NewPipeline(
			screenTestProposer{cands: []mining.Candidate{cand}},
			screenTestEvaluator{}, snap, book, "unit-test-registrar",
		)

		records, err := surface.Screen(context.Background())
		require.NoError(t, err)
		require.Len(t, records, 1)
		require.Equal(t, mining.VerdictAdvanced, records[0].Verdict())

		st, ok := book.Status(cdom.FactorMomentum, records[0].VersionHash)
		require.True(t, ok, "海选通过者必须进同一账本")
		assert.Equal(t, domain.RegistrationScreened, st,
			"海选的结果只能是 screened——它没有转正权（ADR-045 D8）")

		// 转正仍要证据包：海选面拿不到这条路。
		_, err = book.Approve(cdom.FactorMomentum, records[0].VersionHash, "carol", "海选后直接转正", nil, nil, time.Now().UTC())
		require.Error(t, err, "无证据包的转正必须被拒")
		assert.Equal(t, domain.RegistrationScreened, st)
	})

	t.Run("路由表里没有转正端点", func(t *testing.T) {
		router := gin.New()
		require.NotPanics(t, func() { registerRoutes(router, newMinimalDeps()) })
		for _, r := range router.Routes() {
			lower := strings.ToLower(r.Path)
			for _, verb := range []string{"approve", "promote", "activate", "lifecycle"} {
				assert.NotContains(t, lower, verb,
					"analysis 不得暴露转正/审批端点（%s %s）", r.Method, r.Path)
			}
		}
	})
}
