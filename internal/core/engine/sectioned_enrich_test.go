package engine

import (
	"testing"

	"tokenomics/internal/core/econ"
	"tokenomics/internal/core/snapshot"
)

// TestProjectSectioned_BuiltinVsAuthored guards the map-time enrichment seam: a
// built-in rec gets its sectioned econ decomposition attached, while an
// authored/unknown rec (no decomposition) is left with the fields empty so
// omitempty keeps its snapshot JSON clean.
func TestProjectSectioned_BuiltinVsAuthored(t *testing.T) {
	var builtin snapshot.CatalogEntry
	projectSectioned(&builtin, "semble")
	if builtin.Plane == "" || builtin.Provenance == "" || len(builtin.Sections) == 0 {
		t.Fatalf("built-in 'semble' must be enriched, got %+v", builtin)
	}
	// The attached r-band must equal the authoritative econ model exactly.
	want := econ.MethodByID("semble").BySection["grepfind"]
	got := builtin.Sections["grepfind"]
	if got != (snapshot.Band(want)) {
		t.Errorf("semble grepfind band drifted from econ: got %+v want %+v", got, want)
	}

	var authored snapshot.CatalogEntry
	projectSectioned(&authored, "my-custom-rec")
	if authored.Plane != "" || authored.Provenance != "" || authored.Sections != nil || authored.Quality != nil {
		t.Errorf("authored/unknown rec must stay unenriched, got %+v", authored)
	}
}
