package wiring

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"tellurion/pkg/router"
)

func validModelJSON(t *testing.T) []byte {
	t.Helper()

	raw, err := router.BlendWeights([]router.Evidence{{Strategy: "alpha", Prior: 1}}, router.BlendConfig{})
	require.NoError(t, err)
	processed, err := router.PostProcess(raw, router.PostProcessConfig{})
	require.NoError(t, err)

	report := router.OOSReport{
		Split:      router.OOSSplit{Train: router.Segment{Start: 0, End: 6}, Eval: router.Segment{Start: 6, End: 10}},
		Samples:    10,
		Weights:    processed.Blend,
		EvalDigest: "eval-digest",
		Gain:       0.02,
		Passed:     true,
	}
	artifact := router.ModelArtifact{
		Spec: router.ModelSpec{
			Name:            "wiring-fixture",
			Carrier:         "table",
			Runtime:         "go",
			Version:         "v1.0.0",
			WeightsSource:   "test:wiring",
			WeightsDigest:   "weights-digest",
			Hardware:        "cpu",
			LatencyBudgetMS: 1000,
		},
		Options: []string{"alpha"},
		States: map[string]router.StateModel{
			"bull|low": {
				Probabilities: map[string]float64{"alpha": 1},
				Validation: router.ModelValidation{
					OOS: &report,
					Calibration: &router.CalibrationReport{
						Method: "temperature", Samples: 10, ECE: 0.01, Brier: 0.1,
						Passed: true, Source: "test:calibration",
					},
					ParameterPack: &router.PackIdentity{
						ID: "params-bull-low", Version: "v1", Source: "test:pack-catalog",
					},
				},
			},
		},
		MinGain:     0.01,
		GateMinGain: 0.005,
	}
	data, err := json.MarshalIndent(artifact, "", "  ")
	require.NoError(t, err)
	return data
}

func TestBuildRouterRuntimeNotConfigured(t *testing.T) {
	pipeline, err := BuildRouterRuntime(viper.New(), zerolog.Nop(), nil)
	require.NoError(t, err)
	require.Nil(t, pipeline)
}

func TestBuildRouterRuntimeLoadsModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "router-model.json")
	require.NoError(t, os.WriteFile(path, validModelJSON(t), 0o600))

	v := viper.New()
	v.Set(RouterModelConfigKey, path)
	pipeline, err := BuildRouterRuntime(v, zerolog.Nop(), nil)
	require.NoError(t, err)
	require.NotNil(t, pipeline)
}

func TestBuildRouterRuntimeRejectsBadModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad-router-model.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"spec":{}}`), 0o600))

	v := viper.New()
	v.Set(RouterModelConfigKey, path)
	pipeline, err := BuildRouterRuntime(v, zerolog.Nop(), nil)
	require.Error(t, err)
	require.Nil(t, pipeline)
}
