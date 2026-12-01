package router

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestParseModelArtifactRejectsUnknownField(t *testing.T) {
	t.Parallel()

	artifact := fixtureArtifact(t)
	artifact.Spec.Version = ""
	if _, err := NewRuntime(artifact); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("缺 version 的工件应被拒绝，得到 %v", err)
	}

	raw := []byte(`{"spec":{"name":"x"},"options":["a"],"states":{},"typo":1}`)
	if _, err := ParseModelArtifact(raw); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("未知字段应被拒绝，得到 %v", err)
	}
}

func TestModelArtifactValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		mutate  func(*ModelArtifact)
		wantErr error
	}{
		{
			name:    "unsupported carrier",
			mutate:  func(a *ModelArtifact) { a.Spec.Carrier = "onnx" },
			wantErr: ErrUnsupportedCarrier,
		},
		{
			name:    "zero latency budget",
			mutate:  func(a *ModelArtifact) { a.Spec.LatencyBudgetMS = 0 },
			wantErr: ErrInvalidModel,
		},
		{
			name:    "empty options",
			mutate:  func(a *ModelArtifact) { a.Options = nil; a.States = map[string]StateModel{} },
			wantErr: ErrInvalidModel,
		},
		{
			name:    "duplicate option",
			mutate:  func(a *ModelArtifact) { a.Options = []string{"alpha", "alpha"} },
			wantErr: ErrInvalidModel,
		},
		{
			name: "probability missing option",
			mutate: func(a *ModelArtifact) {
				entry := a.States["bull|low"]
				delete(entry.Probabilities, "beta")
				a.States["bull|low"] = entry
			},
			wantErr: ErrInvalidModel,
		},
		{
			name: "probabilities do not sum to 1",
			mutate: func(a *ModelArtifact) {
				entry := a.States["bull|low"]
				entry.Probabilities["alpha"] = 0.9
				a.States["bull|low"] = entry
			},
			wantErr: ErrInvalidModel,
		},
		{
			name: "negative probability",
			mutate: func(a *ModelArtifact) {
				entry := a.States["bull|low"]
				entry.Probabilities["alpha"] = -0.1
				entry.Probabilities["beta"] = 1.1
				a.States["bull|low"] = entry
			},
			wantErr: ErrInvalidModel,
		},
		{
			name: "nan probability",
			mutate: func(a *ModelArtifact) {
				entry := a.States["bull|low"]
				entry.Probabilities["alpha"] = math.NaN()
				a.States["bull|low"] = entry
			},
			wantErr: ErrInvalidModel,
		},
		{
			name:    "non-zero shrinkage",
			mutate:  func(a *ModelArtifact) { a.Shrinkage = 0.5 },
			wantErr: ErrInvalidModel,
		},
		{
			name: "overlapping oos split",
			mutate: func(a *ModelArtifact) {
				entry := a.States["bull|low"]
				entry.Validation.OOS.Split = OOSSplit{Train: Segment{Start: 0, End: 7}, Eval: Segment{Start: 6, End: 10}}
				a.States["bull|low"] = entry
			},
			wantErr: ErrInvalidModel,
		},
		{
			name: "passed disagrees with gain",
			mutate: func(a *ModelArtifact) {
				entry := a.States["bull|low"]
				entry.Validation.OOS.Gain = -0.01
				a.States["bull|low"] = entry
			},
			wantErr: ErrInvalidModel,
		},
		{
			name: "calibration without samples",
			mutate: func(a *ModelArtifact) {
				entry := a.States["bull|low"]
				entry.Validation.Calibration.Samples = 0
				a.States["bull|low"] = entry
			},
			wantErr: ErrInvalidModel,
		},
		{
			name: "pack identity without source",
			mutate: func(a *ModelArtifact) {
				entry := a.States["bull|low"]
				entry.Validation.ParameterPack.Source = ""
				a.States["bull|low"] = entry
			},
			wantErr: ErrInvalidModel,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			artifact := fixtureArtifact(t)
			tc.mutate(&artifact)
			_, err := NewRuntime(artifact)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("want %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestParseModelArtifactRoundTrip(t *testing.T) {
	t.Parallel()

	artifact := fixtureArtifact(t)
	data, err := jsonMarshalIndent(artifact)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	parsed, err := ParseModelArtifact(data)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	if parsed.Spec.Version != artifact.Spec.Version {
		t.Fatalf("version round-trip mismatch: %q != %q", parsed.Spec.Version, artifact.Spec.Version)
	}
	if got := parsed.States["bull|low"].Probabilities["alpha"]; got != 0.62 {
		t.Fatalf("alpha probability round-trip mismatch: %v", got)
	}
}

func TestParseModelArtifactRejectsTrailingContent(t *testing.T) {
	t.Parallel()

	artifact := fixtureArtifact(t)
	data, err := jsonMarshalIndent(artifact)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	if _, err := ParseModelArtifact(append(data, []byte("{}")...)); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("末尾多余内容应被拒绝，得到 %v", err)
	}
}

func TestLoadModelArtifactEmptyPathIsNotConfigured(t *testing.T) {
	t.Parallel()

	if _, err := LoadModelArtifact("  "); !errors.Is(err, ErrModelNotConfigured) {
		t.Fatalf("空路径应报未装配，得到 %v", err)
	}
}

func TestModelSpecRequiredFields(t *testing.T) {
	t.Parallel()

	for _, field := range []string{"Name", "Runtime", "Version", "WeightsSource", "WeightsDigest", "Hardware"} {
		field := field
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			artifact := fixtureArtifact(t)
			switch field {
			case "Name":
				artifact.Spec.Name = ""
			case "Runtime":
				artifact.Spec.Runtime = ""
			case "Version":
				artifact.Spec.Version = ""
			case "WeightsSource":
				artifact.Spec.WeightsSource = ""
			case "WeightsDigest":
				artifact.Spec.WeightsDigest = ""
			case "Hardware":
				artifact.Spec.Hardware = ""
			}
			_, err := NewRuntime(artifact)
			if !errors.Is(err, ErrInvalidModel) || !strings.Contains(err.Error(), "必填") {
				t.Fatalf("缺 %s 应报必填，得到 %v", field, err)
			}
		})
	}
}
