package snapshot

import (
	"reflect"
	"testing"
)

// Parse surfaces the decode error on malformed input and returns the zero
// Snapshot (never a partially-filled value the caller might trust).
func TestParseError(t *testing.T) {
	for _, bad := range [][]byte{
		[]byte("{not json"),
		[]byte(`{"schema_version": 12`), // truncated
		[]byte(`{"generated_at": "not-a-time"}`),
		[]byte(``),
	} {
		got, err := Parse(bad)
		if err == nil {
			t.Errorf("Parse(%q): expected error, got nil", bad)
		}
		if !reflect.DeepEqual(got, Snapshot{}) {
			t.Errorf("Parse(%q): expected zero Snapshot on error, got %+v", bad, got)
		}
	}
}

// A snapshot carrying the map-typed Setup field survives JSON→Parse structurally
// and re-encodes byte-stably (sorted map keys keep VAL-SNAPSHOT-001 holding).
func TestSetupRoundTrip(t *testing.T) {
	in := Snapshot{
		SchemaVersion: SchemaVersion,
		Catalog: []CatalogEntry{
			{
				ID:                  "authored-rec",
				Title:               "Authored recommendation",
				Category:            "authored",
				Present:             true,
				EffectiveMultiplier: 2.5,
				Formula:             "x*2.5",
				Rationale:           "why",
				TokenMultiplier:     1.0,
				CostMultiplier:      0.4,
				ActionOptions:       []string{"View", "Activate"},
				Blurb:               "one line",
				Placeholder:         "long body",
				IncompatibleWith:    []string{"other-rec"},
				URL:                 "https://example.com",
				UseCase:             "general",
				MultiplierMin:       2.0,
				MultiplierMax:       3.0,
				Source:              "authored",
				Setup: map[string]HarnessSetup{
					"claude": {Install: "brew install x", Prep: "prep", Activate: "on", Skills: []string{"a", "b"}},
					"codex":  {Install: "npm i x"},
				},
			},
		},
	}
	data, err := in.JSON()
	if err != nil {
		t.Fatalf("JSON(): %v", err)
	}
	out, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse(): %v", err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("Setup round trip not equal:\n in=%+v\nout=%+v", in, out)
	}
	// Re-encode is byte-stable despite the map field (sorted keys).
	data2, err := out.JSON()
	if err != nil {
		t.Fatalf("re-JSON(): %v", err)
	}
	if string(data) != string(data2) {
		t.Errorf("re-encode not byte-stable:\n%s\n---\n%s", data, data2)
	}
}
