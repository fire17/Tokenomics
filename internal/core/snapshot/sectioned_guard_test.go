package snapshot

import (
	"strings"
	"testing"
)

// These guard the additive snapshot-v2 promise: the sectioned fields (plane,
// provenance, sections, quality) are OPTIONAL + forward-tolerant, so SchemaVersion
// stays "1" and a v1 reader is never broken (ADR-M2).

// TestForwardTolerant_OldEntryWithoutSectioned proves an OLD catalog entry that
// predates the sectioned fields still parses cleanly, with the new fields at their
// zero values (a v1 producer that never emits them keeps working).
func TestForwardTolerant_OldEntryWithoutSectioned(t *testing.T) {
	old := `{"schema_version":"1","catalog":[{"id":"legacy","title":"Legacy","category":"method","present":false,"effective_multiplier":2,"token_multiplier":1,"cost_multiplier":0.5,"action_options":["View details"],"savings_percent":50}]}`
	s, err := Parse([]byte(old))
	if err != nil {
		t.Fatalf("old v1 entry must parse without error, got %v", err)
	}
	if len(s.Catalog) != 1 {
		t.Fatalf("want 1 catalog entry, got %d", len(s.Catalog))
	}
	e := s.Catalog[0]
	if e.Plane != "" || e.Provenance != "" || e.Sections != nil || e.Quality != nil {
		t.Errorf("sectioned fields must be zero for a legacy entry, got plane=%q provenance=%q sections=%v quality=%v",
			e.Plane, e.Provenance, e.Sections, e.Quality)
	}
}

// TestSectionedFieldsOmittedWhenEmpty proves an entry with no sectioned data emits
// none of the four keys (omitempty), so authored/user recs never bloat the JSON
// and the byte output for a legacy entry is unchanged.
func TestSectionedFieldsOmittedWhenEmpty(t *testing.T) {
	s := Snapshot{SchemaVersion: SchemaVersion, Catalog: []CatalogEntry{{ID: "x", ActionOptions: []string{}}}}
	b, err := s.JSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"plane"`, `"provenance"`, `"sections"`, `"quality"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("empty entry must omit %s (omitempty)", k)
		}
	}
}

// TestSectionedBandRoundTrips proves a populated sectioned entry survives a
// JSON round-trip byte-for-byte in its band values.
func TestSectionedBandRoundTrips(t *testing.T) {
	in := Snapshot{SchemaVersion: SchemaVersion, Catalog: []CatalogEntry{{
		ID: "semble", ActionOptions: []string{}, Plane: "consumption", Provenance: "vendor-claimed",
		Sections: map[string]Band{"grepfind": {Optimistic: 0.1, Realistic: 0.2, Proven: 0.4}},
		Quality:  &Band{Optimistic: 2, Realistic: 1.4, Proven: 1.15},
	}}}
	b, err := in.JSON()
	if err != nil {
		t.Fatal(err)
	}
	out, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	got := out.Catalog[0]
	if got.Plane != "consumption" || got.Provenance != "vendor-claimed" {
		t.Errorf("plane/provenance lost: %q %q", got.Plane, got.Provenance)
	}
	if got.Sections["grepfind"].Realistic != 0.2 {
		t.Errorf("section band lost: %+v", got.Sections["grepfind"])
	}
	if got.Quality == nil || got.Quality.Proven != 1.15 {
		t.Errorf("quality band lost: %+v", got.Quality)
	}
}
