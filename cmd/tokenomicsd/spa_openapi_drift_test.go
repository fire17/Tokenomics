package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"tokenomics/internal/server"
	"tokenomics/internal/store"
)

// openapiSnapshotPath is the committed OpenAPI document the SPA type-generator
// (cmd/tokenomicsd/spagen) reads. It MUST stay byte-identical to the document the
// live spine emits at GET /v1/openapi.json.
const openapiSnapshotPath = "openapi.snapshot.json"

// liveOpenAPIDoc builds the live OpenAPI document by exercising the REAL spine
// handler in-process (httptest over server.New) and returns it re-marshalled with
// the stable 2-space indent the committed snapshot uses. json.MarshalIndent sorts
// object keys, so the same server always yields the same bytes.
func liveOpenAPIDoc(t *testing.T) []byte {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i*11 + 3)
	}
	mdb, err := store.OpenMessageDB(":memory:", key)
	if err != nil {
		t.Fatalf("open message db: %v", err)
	}
	t.Cleanup(func() { _ = mdb.Close() })

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{
		Store: fx.Store, Auth: server.HeaderAuth, AgentID: server.HeaderAgentID,
		Messages: mdb, Logger: quiet,
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	req, err := http.NewRequest("GET", ts.URL+"/v1/openapi.json", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	// The openapi handler requires an authenticated admin (CapReadFleet); the
	// HeaderAuth seam supplies one.
	req.Header.Set("X-Dev-Role", "Admin")
	req.Header.Set("X-Dev-Sub", "admin-1")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("GET /v1/openapi.json: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET /v1/openapi.json = %d, want 200\n%s", resp.StatusCode, body)
	}

	var doc map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatalf("decode openapi: %v", err)
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("marshal openapi: %v", err)
	}
	return append(out, '\n')
}

// TestOpenAPISnapshot_MatchesLiveDoc is the VAL-SPA-007 drift gate: it builds the
// live OpenAPI document from the real spine handler and byte-diffs it against the
// committed openapi.snapshot.json. Any divergence — a new/changed route, an
// altered Policy field — turns this test RED, forcing the snapshot (and, via the
// generator, api.gen.ts) to be reconciled.
//
// Regenerate the snapshot after a DELIBERATE schema change:
//
//	UPDATE_GOLDEN=1 go test ./cmd/tokenomicsd/ -run TestOpenAPISnapshot
func TestOpenAPISnapshot_MatchesLiveDoc(t *testing.T) {
	live := liveOpenAPIDoc(t)

	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(openapiSnapshotPath, live, 0o644); err != nil {
			t.Fatalf("write snapshot: %v", err)
		}
		t.Logf("reconciled %s (%d bytes) to the live doc", openapiSnapshotPath, len(live))
		return
	}

	committed, err := os.ReadFile(openapiSnapshotPath)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if !bytes.Equal(committed, live) {
		t.Errorf("openapi.snapshot.json is STALE vs the live /v1/openapi.json doc "+
			"(committed %d bytes, live %d bytes).\n"+
			"Reconcile: UPDATE_GOLDEN=1 go test ./cmd/tokenomicsd/ -run TestOpenAPISnapshot\n"+
			"then regenerate the SPA client: go generate ./cmd/tokenomicsd/",
			len(committed), len(live))
	}
}
