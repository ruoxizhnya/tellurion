package router

import (
	"encoding/json"
	"testing"
)

// fixtureArtifact 构造一份**结构合法**的工件。
//
// 工件里的 OOS 报告、校准与参数包都是结构夹具：本包用例证明的是「这些字段被读到、
// 被核对、缺失会拒绝」，不声称夹具数字来自真实市场。生产工件的证据由离线评估
// 管线写入并由部署方负责。
func fixtureArtifact(t *testing.T) ModelArtifact {
	t.Helper()

	options := []string{"alpha", "beta"}
	raw, err := BlendWeights([]Evidence{
		{Strategy: "alpha", Prior: 0.62},
		{Strategy: "beta", Prior: 0.38},
	}, BlendConfig{Shrinkage: 0})
	if err != nil {
		t.Fatalf("fixture raw blend: %v", err)
	}
	processed, err := PostProcess(raw, PostProcessConfig{MaxWeight: 0.5, Grid: 0.2})
	if err != nil {
		t.Fatalf("fixture postprocess: %v", err)
	}

	report := OOSReport{
		Split:            OOSSplit{Train: Segment{Start: 0, End: 6}, Eval: Segment{Start: 6, End: 10}},
		Samples:          10,
		Weights:          processed.Blend,
		TrainDigest:      "train-digest",
		EvalDigest:       "eval-digest",
		BlendEvalMean:    0.02,
		BaselineEvalMean: 0.0,
		Gain:             0.02,
		Passed:           true,
	}

	return ModelArtifact{
		Spec: ModelSpec{
			Name:            "fixture-table-model",
			Carrier:         "table",
			Runtime:         "go",
			Version:         "v1.0.0",
			WeightsSource:   "test:fixture",
			WeightsDigest:   "weights-digest",
			Hardware:        "cpu",
			LatencyBudgetMS: 1000,
		},
		Options: options,
		States: map[string]StateModel{
			"bull|low": {
				Probabilities: map[string]float64{"alpha": 0.62, "beta": 0.38},
				Validation: ModelValidation{
					OOS: &report,
					Calibration: &CalibrationReport{
						Method:  "temperature",
						Samples: 100,
						ECE:     0.01,
						Brier:   0.10,
						Passed:  true,
						Source:  "test:calibration",
					},
					ParameterPack: &PackIdentity{
						ID:      "params-bull-low",
						Version: "v1",
						Source:  "test:pack-catalog",
					},
				},
			},
		},
		Shrinkage:   0,
		MinGain:     0.01,
		GateMinGain: 0.005,
		PostProcess: PostProcessConfig{MaxWeight: 0.5, Grid: 0.2},
	}
}

func jsonMarshalIndent(v any) ([]byte, error) {
	return json.MarshalIndent(v, "", "  ")
}

// stubPackResolver 是装配层参数包目录的测试替身。
type stubPackResolver struct {
	info PackInfo
	ok   bool
}

func (s stubPackResolver) ResolveParameterPack(id, version string) (PackInfo, bool) {
	if !s.ok {
		return PackInfo{}, false
	}
	return s.info, true
}
