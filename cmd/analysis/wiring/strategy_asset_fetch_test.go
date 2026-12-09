package wiring

// CORE-AI-GEN-WASM-CARRIER C4：过闸后取回 wasm 制品。
//
// 这里把「取件」当成一个独立的安全边界来测：字节必须属于**过闸时审批的
// 那一份**（hash 响应头）、必须是可执行的记录（abi / scope 可解析）、
// 必须有上限（64 MiB），且非 wasm 载体一次网络都不发。

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion/pkg/backtest"
)

// fakeArtifactService 是 resolve + promotions + artifact 三个读面的替身。
type fakeArtifactService struct {
	carrier     string
	abiVersion  string
	scope       string
	toolchain   string
	status      string
	bytes       []byte
	contentType string
	hashHeader  string
	contentLen  int64

	artifactHits int
}

func (f *fakeArtifactService) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/strategies/st_ai/resolve", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"strategy_id":   "st_ai",
			"version_hash":  gateTestVersion,
			"artifact_hash": gateTestArtifact,
			"carrier":       f.carrier,
			"abi_version":   f.abiVersion,
			"scope":         f.scope,
			"toolchain":     f.toolchain,
			"size_bytes":    len(f.bytes),
			"status":        f.status,
		})
	})
	mux.HandleFunc("/api/strategies/st_ai/promotions", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"strategy_id":"st_ai","version_hash":"` + gateTestVersion +
			`","artifact_hash":"` + gateTestArtifact +
			`","actor":"alice","outcome":"promoted","decided_at":"2026-11-10T09:00:00Z"}]`))
	})
	mux.HandleFunc("/api/strategies/st_ai/versions/", func(w http.ResponseWriter, r *http.Request) {
		f.artifactHits++
		contentType := f.contentType
		if contentType == "" {
			contentType = "application/wasm"
		}
		w.Header().Set("Content-Type", contentType)
		hash := f.hashHeader
		if hash == "" {
			hash = gateTestArtifact
		}
		w.Header().Set("X-Artifact-Hash", hash)
		if f.contentLen > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(f.contentLen, 10))
		}
		_, _ = w.Write(f.bytes)
	})
	return mux
}

func newArtifactGate(t *testing.T, f *fakeArtifactService) *StrategyAssetGate {
	t.Helper()
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	gate, err := NewStrategyAssetGate(srv.URL, "", 2*time.Second)
	if err != nil {
		t.Fatalf("NewStrategyAssetGate: %v", err)
	}
	return gate
}

func healthyArtifactService() *fakeArtifactService {
	return &fakeArtifactService{
		carrier:    "wasm",
		abiVersion: "on_bar/2",
		scope:      "market",
		toolchain:  "tinygo-0.34",
		status:     "promoted",
		bytes:      []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00},
	}
}

func resolveThenFetch(t *testing.T, f *fakeArtifactService) (
	*backtest.StrategyAssetIdentity, StrategyAssetResolution, *backtest.WASMArtifact, error,
) {
	t.Helper()
	gate := newArtifactGate(t, f)
	ctx := context.Background()
	identity, resolved, err := CheckStrategyRefResolved(ctx, gate, "st_ai@"+gateTestVersion)
	if err != nil {
		return nil, resolved, nil, err
	}
	artifact, err := gate.FetchWASMArtifact(ctx, *identity, resolved)
	return identity, resolved, artifact, err
}

func TestFetchWASMArtifact_PromotedWasm(t *testing.T) {
	f := healthyArtifactService()
	identity, resolved, artifact, err := resolveThenFetch(t, f)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if artifact == nil {
		t.Fatal("wasm carrier returned a nil artifact")
	}
	if !bytes.Equal(artifact.Bytes, f.bytes) {
		t.Fatalf("artifact bytes = %v, want %v", artifact.Bytes, f.bytes)
	}
	if artifact.ABI != contracts.HostAbiV2 {
		t.Fatalf("artifact ABI = %v, want HostAbiV2", artifact.ABI)
	}
	if artifact.Scope != contracts.ScopeMarket {
		t.Fatalf("artifact scope = %q, want market", artifact.Scope)
	}
	if artifact.Name != "" {
		t.Fatalf("fetch must not name the artifact (caller owns the name), got %q", artifact.Name)
	}
	if resolved.ABIVersion != "on_bar/2" || resolved.Toolchain != "tinygo-0.34" {
		t.Fatalf("resolution = %+v, want abi/toolchain from resolve", resolved)
	}
	if identity.ArtifactHash != gateTestArtifact {
		t.Fatalf("identity artifact hash = %q", identity.ArtifactHash)
	}
	if f.artifactHits != 1 {
		t.Fatalf("artifact endpoint hits = %d, want 1", f.artifactHits)
	}
}

func TestFetchWASMArtifact_NonWasmSkipsDownload(t *testing.T) {
	f := healthyArtifactService()
	gate := newArtifactGate(t, f)
	artifact, err := gate.FetchWASMArtifact(context.Background(), backtest.StrategyAssetIdentity{
		StrategyID:   "st_ai",
		VersionHash:  gateTestVersion,
		ArtifactHash: gateTestArtifact,
	}, StrategyAssetResolution{
		StrategyID:   "st_ai",
		VersionHash:  gateTestVersion,
		ArtifactHash: gateTestArtifact,
		Carrier:      "dsl",
		Status:       "promoted",
	})
	if err != nil || artifact != nil {
		t.Fatalf("dsl carrier = (%v, %v), want (nil, nil)", artifact, err)
	}
	if f.artifactHits != 0 {
		t.Fatalf("dsl carrier touched the artifact endpoint (%d hits) — it has no bytes to fetch", f.artifactHits)
	}
}

func TestFetchWASMArtifact_RejectsHashMismatch(t *testing.T) {
	f := healthyArtifactService()
	f.hashHeader = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	_, _, _, err := resolveThenFetch(t, f)
	status, code := gateErrorCode(t, err)
	if status != http.StatusBadGateway || code != "strategy_artifact_hash_mismatch" {
		t.Fatalf("hash mismatch = %d/%s, want 502/strategy_artifact_hash_mismatch", status, code)
	}
}

func TestFetchWASMArtifact_RejectsOversize(t *testing.T) {
	f := healthyArtifactService()
	f.contentLen = strategyAssetMaxArtifact + 1
	_, _, _, err := resolveThenFetch(t, f)
	status, code := gateErrorCode(t, err)
	if status != http.StatusBadGateway || code != "strategy_artifact_too_large" {
		t.Fatalf("oversize = %d/%s, want 502/strategy_artifact_too_large", status, code)
	}
}

func TestFetchWASMArtifact_RejectsInvalidABI(t *testing.T) {
	f := healthyArtifactService()
	f.abiVersion = "not-an-abi"
	_, _, _, err := resolveThenFetch(t, f)
	status, code := gateErrorCode(t, err)
	if status != http.StatusBadGateway || code != "strategy_artifact_abi_invalid" {
		t.Fatalf("invalid abi = %d/%s, want 502/strategy_artifact_abi_invalid", status, code)
	}
	if f.artifactHits != 0 {
		t.Fatal("an unparseable abi_version must be rejected before downloading bytes")
	}
}

func TestFetchWASMArtifact_RejectsInvalidScope(t *testing.T) {
	f := healthyArtifactService()
	f.scope = "galaxy"
	_, _, _, err := resolveThenFetch(t, f)
	status, code := gateErrorCode(t, err)
	if status != http.StatusBadGateway || code != "strategy_artifact_scope_invalid" {
		t.Fatalf("invalid scope = %d/%s, want 502/strategy_artifact_scope_invalid", status, code)
	}
}

func TestFetchWASMArtifact_RequiresToolchain(t *testing.T) {
	f := healthyArtifactService()
	f.toolchain = ""
	_, _, _, err := resolveThenFetch(t, f)
	status, code := gateErrorCode(t, err)
	if status != http.StatusBadGateway || code != "strategy_artifact_unavailable" {
		t.Fatalf("missing toolchain = %d/%s, want 502/strategy_artifact_unavailable", status, code)
	}
	if f.artifactHits != 0 {
		t.Fatal("missing toolchain must be rejected before the artifact request")
	}
}

func TestFetchWASMArtifact_RejectsWrongContentType(t *testing.T) {
	f := healthyArtifactService()
	f.contentType = "text/html"
	_, _, _, err := resolveThenFetch(t, f)
	status, code := gateErrorCode(t, err)
	if status != http.StatusBadGateway || code != "strategy_artifact_content_type" {
		t.Fatalf("content type = %d/%s, want 502/strategy_artifact_content_type", status, code)
	}
}
