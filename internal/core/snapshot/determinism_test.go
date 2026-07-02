package snapshot

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// roundTripFixtures is a small, diverse Snapshot set used by the byte-stability
// and round-trip proofs: the fully-populated sample, the zero value (every field
// at its honest empty state), and a "rich" fixture that exercises the map-typed
// Setup field, DailySeries, NextBestAction, and authored-rec fields — so the
// determinism guarantee is proven on the shapes most likely to expose
// iteration-order nondeterminism.
func roundTripFixtures() []Snapshot {
	return []Snapshot{sample(), {}, richSample()}
}

// richSample stresses the JSON encoder: a Setup map with several harness keys
// (map-key iteration order would leak into the bytes if not sorted), a daily
// series, a next-best-action, and authored-recommendation fields.
func richSample() Snapshot {
	s := sample()
	s.DailySeries = []DailyPoint{
		{Date: "2026-06-29", Tokens: 100, CostUSD: 1.0},
		{Date: "2026-06-30", Tokens: 0, CostUSD: 0},
		{Date: "2026-07-01", Tokens: 250, CostUSD: 2.5},
	}
	s.NextBestAction = NextBestAction{
		RecKey: "codex-utilization", RecName: "Codex utilization",
		ProjectedMultiplier: 3.25, ProjectedMonthlyUSDGain: 42.5,
	}
	s.WastedPct = 12.5
	s.Catalog = append(s.Catalog, CatalogEntry{
		ID: "authored-x", Title: "Authored", Category: "tool", Present: true,
		EffectiveMultiplier: 1.8, TokenMultiplier: 1.8, CostMultiplier: 0.6,
		ActionOptions: []string{"View details", "Enable"},
		Source:        "authored", URL: "https://example.test/x", UseCase: "example",
		MultiplierMin: 1.2, MultiplierMax: 2.4,
		// Multiple map keys: a non-sorted encoder would produce unstable bytes.
		Setup: map[string]HarnessSetup{
			"claude": {Install: "i-c", Prep: "p-c", Activate: "a-c", Skills: []string{"s1", "s2"}},
			"codex":  {Install: "i-x", Activate: "a-x"},
			"cursor": {Prep: "p-u"},
		},
	})
	return s
}

// VAL-SNAPSHOT-001: Snapshot.JSON() is byte-deterministic — the same Snapshot
// fixture marshals to byte-identical output across repeated calls (stable key
// order, no map iteration-order leakage), with HTML escaping OFF (RES-9).
func TestSnapshotJSONDeterministic(t *testing.T) {
	for fi, s := range roundTripFixtures() {
		first, err := s.JSON()
		if err != nil {
			t.Fatalf("fixture %d JSON(): %v", fi, err)
		}
		// Many repeats: Go randomizes map iteration order per run, so a map field
		// encoded without sorted keys would diverge here with high probability.
		for i := 0; i < 64; i++ {
			b, err := s.JSON()
			if err != nil {
				t.Fatalf("fixture %d iter %d JSON(): %v", fi, i, err)
			}
			if !bytes.Equal(first, b) {
				t.Fatalf("fixture %d: non-deterministic JSON on iteration %d", fi, i)
			}
		}
		// SetEscapeHTML(false): &, <, > survive verbatim, never as & etc.
		for _, esc := range [][]byte{[]byte(`&`), []byte(`<`), []byte(`>`)} {
			if bytes.Contains(first, esc) {
				t.Errorf("fixture %d: HTML-escaped sequence %s present (SetEscapeHTML(false) expected)", fi, esc)
			}
		}
	}
}

// FuzzSnapshotRoundTrip is the stdlib fuzz proof for RES-9: for any input that
// Parses to a Snapshot, the Parse∘JSON round-trip is idempotent and never panics
// or diverges — Parse(JSON(s)) re-marshals to the same bytes as JSON(s). Seeded
// with the real fixtures' JSON so the corpus starts from valid contract shapes.
func FuzzSnapshotRoundTrip(f *testing.F) {
	for _, s := range roundTripFixtures() {
		if b, err := s.JSON(); err == nil {
			f.Add(b)
		}
	}
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"schema_version":"1","generated_at":"2026-07-01T00:00:00Z"}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := Parse(data)
		if err != nil {
			return // only parseable inputs exercise the round-trip invariant
		}
		j1, err := s.JSON()
		if err != nil {
			t.Fatalf("JSON() of a parsed snapshot failed: %v", err)
		}
		s2, err := Parse(j1)
		if err != nil {
			t.Fatalf("Parse of own JSON output failed: %v\ninput=%s", err, j1)
		}
		j2, err := s2.JSON()
		if err != nil {
			t.Fatalf("re-JSON() failed: %v", err)
		}
		if !bytes.Equal(j1, j2) {
			t.Fatalf("round-trip diverged:\n j1=%s\n j2=%s", j1, j2)
		}
	})
}

// VAL-SNAPSHOT-001/002: the checked-in golden snapshot (produced from
// engine.Assemble, see engine.TestAssembleGoldenSnapshot) is itself byte-stable
// under Parse→JSON — proving the persisted contract artifact honors RES-9 and can
// back ETags/downstream goldens. Lives here (leaf package, no engine import) so
// the invariant is guarded from the contract-owning side too.
func TestSnapshotGoldenByteStable(t *testing.T) {
	path := filepath.Join("testdata", "golden", "snapshot_v1.golden")
	golden, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("golden not generated yet (%v) — engine.TestAssembleGoldenSnapshot writes it", err)
	}
	s, err := Parse(golden)
	if err != nil {
		t.Fatalf("Parse(golden): %v", err)
	}
	got, err := s.JSON()
	if err != nil {
		t.Fatalf("JSON(): %v", err)
	}
	if !bytes.Equal(golden, got) {
		t.Errorf("golden snapshot is not byte-stable under Parse→JSON (RES-9 violated)")
	}
	// Sanity: it is a v1 snapshot with a real timestamp.
	if s.SchemaVersion != SchemaVersion {
		t.Errorf("golden schema_version=%q, want %q", s.SchemaVersion, SchemaVersion)
	}
	if s.GeneratedAt.IsZero() || s.GeneratedAt.Location() != time.UTC {
		t.Errorf("golden generated_at should be a non-zero UTC instant, got %v", s.GeneratedAt)
	}
}
