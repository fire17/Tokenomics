package main

import (
	"bytes"
	"os"
	"testing"

	"tokenomics/cmd/tokenomicsd/spagen"
)

// apiGenPath is the checked-in SPA type surface, generated from the OpenAPI
// snapshot by `go generate ./cmd/tokenomicsd` (which runs apigen.go → spagen).
const apiGenPath = "../../web/src/api.gen.ts"

// TestAPIGen_MatchesGenerator is the VAL-SPA-006 golden gate: it proves the
// committed web/src/api.gen.ts is byte-for-byte GenerateAPITypes(parse(
// openapi.snapshot.json)) — i.e. the client surface is genuinely DERIVED from the
// OpenAPI document, not a hand-authored literal. It goes RED if either the
// snapshot or the generator changes without regenerating.
//
// Regenerate after a DELIBERATE change (equivalently: go generate ./cmd/tokenomicsd/):
//
//	UPDATE_GOLDEN=1 go test ./cmd/tokenomicsd/ -run TestAPIGen_MatchesGenerator
func TestAPIGen_MatchesGenerator(t *testing.T) {
	data, err := os.ReadFile(openapiSnapshotPath)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	doc, err := spagen.ParseSnapshot(data)
	if err != nil {
		t.Fatalf("parse snapshot: %v", err)
	}
	generated, err := spagen.GenerateAPITypes(doc)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}

	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(apiGenPath, []byte(generated), 0o644); err != nil {
			t.Fatalf("write api.gen.ts: %v", err)
		}
		t.Logf("regenerated %s (%d bytes) from the snapshot", apiGenPath, len(generated))
		return
	}

	committed, err := os.ReadFile(apiGenPath)
	if err != nil {
		t.Fatalf("read api.gen.ts: %v", err)
	}
	if !bytes.Equal(committed, []byte(generated)) {
		t.Errorf("web/src/api.gen.ts is STALE vs spagen.GenerateAPITypes(openapi.snapshot.json) "+
			"(committed %d bytes, generated %d bytes).\n"+
			"Regenerate: go generate ./cmd/tokenomicsd/  (or UPDATE_GOLDEN=1 go test ./cmd/tokenomicsd/ -run TestAPIGen_MatchesGenerator)",
			len(committed), len(generated))
	}
}
