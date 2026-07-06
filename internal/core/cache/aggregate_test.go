package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A round-trip: save under a fingerprint, load it back with the SAME fingerprint.
func TestAggregate_SaveLoadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agg.json")
	val := json.RawMessage(`[{"harness":"claude","total_tokens":7}]`)
	if err := SaveAggregate(p, "fp-abc", val); err != nil {
		t.Fatalf("SaveAggregate: %v", err)
	}
	got, hit := LoadAggregate(p, "fp-abc")
	if !hit {
		t.Fatal("LoadAggregate must hit for the matching fingerprint")
	}
	if string(got) != string(val) {
		t.Fatalf("value = %s, want %s", got, val)
	}
}

// A different fingerprint (the world changed) misses, forcing a recompute.
func TestAggregate_FingerprintDriftMisses(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agg.json")
	if err := SaveAggregate(p, "fp-old", json.RawMessage(`"v"`)); err != nil {
		t.Fatal(err)
	}
	if _, hit := LoadAggregate(p, "fp-new"); hit {
		t.Fatal("a drifted fingerprint must miss")
	}
	if _, hit := LoadAggregate(p, ""); hit {
		t.Fatal("an empty want must never hit")
	}
}

// A missing file is a clean miss, not an error.
func TestAggregate_MissingFileMisses(t *testing.T) {
	if _, hit := LoadAggregate(filepath.Join(t.TempDir(), "nope.json"), "fp"); hit {
		t.Fatal("a missing aggregate file must miss")
	}
}

// A corrupt file is ignored → miss → full recompute.
func TestAggregate_CorruptFileMisses(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agg.json")
	if err := os.WriteFile(p, []byte("}{ not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, hit := LoadAggregate(p, "fp"); hit {
		t.Fatal("a corrupt aggregate file must miss")
	}
}

// A file written by an incompatible schema version is ignored wholesale even
// when the fingerprint would otherwise match.
func TestAggregate_VersionMismatchMisses(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agg.json")
	b, _ := json.Marshal(aggregateDoc{Version: schemaVersion + 999, Fingerprint: "fp", Value: json.RawMessage(`"x"`)})
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, hit := LoadAggregate(p, "fp"); hit {
		t.Fatal("a version-mismatched aggregate must miss")
	}
}

// An empty fingerprint is refused on write (it would collide across worlds), and
// SaveAggregate reports no error for it.
func TestAggregate_EmptyFingerprintNotPersisted(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agg.json")
	if err := SaveAggregate(p, "", json.RawMessage(`"v"`)); err != nil {
		t.Fatalf("SaveAggregate empty fp: %v", err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("an empty-fingerprint save must not write a file")
	}
}

// A value larger than the byte cap is skipped (not persisted), never a failure —
// the caller simply recomputes next run.
func TestAggregate_OversizedValueSkipped(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agg.json")
	huge := json.RawMessage(`"` + strings.Repeat("a", int(defaultMaxBytes)+1) + `"`)
	if err := SaveAggregate(p, "fp", huge); err != nil {
		t.Fatalf("oversized SaveAggregate must not error: %v", err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("an oversized value must not be persisted")
	}
}

// The write is atomic: no leftover temp files remain in the cache dir.
func TestAggregate_AtomicNoTempLeftovers(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "agg.json")
	if err := SaveAggregate(p, "fp", json.RawMessage(`"v"`)); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("leftover temp file after atomic write: %s", e.Name())
		}
	}
}
