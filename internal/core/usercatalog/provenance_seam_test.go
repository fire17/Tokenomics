package usercatalog_test

import (
	"os"
	"strings"
	"testing"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// VAL-CORE-006: imported-rec provenance preservation is a DEFERRED seam — today
// Add/Upsert hard-set Source="authored", discarding an imported Source. This test
// pins that current behavior so the gap is documented (not silently "fixed" nor
// silently forgotten).
func TestUserCatalogSourceToday(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var s usercatalog.Store

	imported := registry.Recommendation{
		Title:               "Imported Tool",
		Description:         "a rec carrying an imported provenance",
		EffectiveMultiplier: 1.3,
		Source:              "imported",
	}
	if err := s.Add(imported); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got := s.Recommendations[0].Source; got != "authored" {
		t.Fatalf("Add: Source = %q, want %q — imported provenance is discarded today (VAL-CORE-006 deferred seam)", got, "authored")
	}

	imported2 := registry.Recommendation{
		Title:               "Imported Two",
		Description:         "another imported rec",
		EffectiveMultiplier: 1.4,
		Source:              "imported",
	}
	if err := s.Upsert(imported2); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	var found bool
	for _, r := range s.Recommendations {
		if r.ID == "imported-two" {
			found = true
			if r.Source != "authored" {
				t.Fatalf("Upsert: Source = %q, want %q (deferred seam)", r.Source, "authored")
			}
		}
	}
	if !found {
		t.Fatal("Upsert did not store the imported rec")
	}
}

// VAL-CORE-006: the deferred preservation seam must be NAMED in the source (not
// silently half-built) — grep-auditable tokens confirm it.
func TestUserCatalogDeferredSeamNamed(t *testing.T) {
	src, err := os.ReadFile("usercatalog.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"AddImported", "imports.json", "VAL-CORE-006", "DEFERRED SEAM"} {
		if !strings.Contains(string(src), token) {
			t.Errorf("usercatalog.go must name the deferred seam token %q (grep-auditable)", token)
		}
	}
}
