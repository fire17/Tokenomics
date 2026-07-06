package snapshot

import (
	"bytes"
	"regexp"
	"testing"
)

// TestSnapshotJSONByteStableGolden is the VAL-GOLDEN-004 (RES-9) byte-stability
// proof: repeated marshals of the SAME Snapshot are byte-identical, HTML is not
// escaped (&,<,> survive verbatim), and the output carries no secret-shaped
// string. The repeat-marshal loop is what makes byte-stability load-bearing: the
// one map field in the type graph (CatalogEntry.Setup, a map[string]HarnessSetup)
// stays deterministic only because encoding/json sorts string map keys, and this
// loop would catch any regression of that. It shares the "Golden" name so
// `make golden` runs it; a change to the marshal determinism turns it red and
// requires a schema-version bump.
func TestSnapshotJSONByteStableGolden(t *testing.T) {
	secretShaped := regexp.MustCompile(`sk-ant-|sk-proj-|eyJhbGci|-----BEGIN|oauth-access-`)
	for fi, s := range roundTripFixtures() {
		first, err := s.JSON()
		if err != nil {
			t.Fatalf("fixture %d JSON(): %v", fi, err)
		}
		// Many repeats: Go randomizes map iteration order per run, so a map field
		// encoded without sorted keys would diverge here with high probability.
		for i := 0; i < 32; i++ {
			b, err := s.JSON()
			if err != nil {
				t.Fatalf("fixture %d iter %d JSON(): %v", fi, i, err)
			}
			if !bytes.Equal(first, b) {
				t.Fatalf("fixture %d: Snapshot.JSON() not byte-stable on iteration %d", fi, i)
			}
		}
		for _, esc := range []string{"&", "<", ">"} {
			if bytes.Contains(first, []byte(esc)) {
				t.Errorf("fixture %d: HTML-escaped %q present — SetEscapeHTML(false) expected", fi, esc)
			}
		}
		if loc := secretShaped.Find(first); loc != nil {
			t.Errorf("fixture %d: snapshot JSON carries a secret-shaped string %q", fi, loc)
		}
	}
}
