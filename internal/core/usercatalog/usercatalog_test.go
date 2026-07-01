package usercatalog_test

import (
	"testing"

	"tokenomics/internal/core/providers" // wires usercatalog.Reserved via init (seeded-ID guard)
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// authored builds a minimal valid authored recommendation for tests.
func authored(title string, mult float64) registry.Recommendation {
	return registry.Recommendation{
		Title:               title,
		Description:         "a test recommendation",
		EffectiveMultiplier: mult,
	}
}

// TestStoreRoundTrip proves an authored rec survives Add → Save → Load with its
// slug ID, authored provenance, and multiplier intact, under a hermetic config
// dir (XDG override).
func TestStoreRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Missing file → empty store, no error (first-run tolerance).
	s, err := usercatalog.Load()
	if err != nil {
		t.Fatalf("Load (missing) error: %v", err)
	}
	if len(s.Recommendations) != 0 {
		t.Fatalf("expected empty store, got %d", len(s.Recommendations))
	}

	if err := s.Add(authored("Team Turbo", 1.4)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	path, err := usercatalog.Save(s)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if path == "" {
		t.Fatal("Save returned empty path")
	}

	got, err := usercatalog.Load()
	if err != nil {
		t.Fatalf("Load (after save): %v", err)
	}
	if len(got.Recommendations) != 1 {
		t.Fatalf("expected 1 rec, got %d", len(got.Recommendations))
	}
	rec := got.Recommendations[0]
	if rec.ID != "team-turbo" {
		t.Errorf("ID = %q, want team-turbo", rec.ID)
	}
	if rec.Source != "authored" {
		t.Errorf("Source = %q, want authored", rec.Source)
	}
	if rec.EffectiveMult() != 1.4 {
		t.Errorf("EffectiveMult = %v, want 1.4", rec.EffectiveMult())
	}
	if rec.Category != "authored" {
		t.Errorf("Category = %q, want authored (default)", rec.Category)
	}
	if rec.Confidence != "low" {
		t.Errorf("Confidence = %q, want low (default)", rec.Confidence)
	}
}

// TestAddRejectsInvalid proves the cheap validation gate runs before any write.
func TestAddRejectsInvalid(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var s usercatalog.Store
	// Missing description.
	if err := s.Add(registry.Recommendation{Title: "No Desc", EffectiveMultiplier: 2}); err == nil {
		t.Error("expected error for missing description")
	}
	// Non-positive multiplier.
	if err := s.Add(registry.Recommendation{Title: "No Mult", Description: "d"}); err == nil {
		t.Error("expected error for missing multiplier")
	}
	// Range that excludes the point.
	bad := authored("Bad Range", 5)
	bad.MultiplierMin, bad.MultiplierMax = 1, 2
	if err := s.Add(bad); err == nil {
		t.Error("expected error for point outside band")
	}
	if len(s.Recommendations) != 0 {
		t.Fatalf("invalid recs must not be stored, got %d", len(s.Recommendations))
	}
}

// TestAddRejectsSeededCollision proves an authored rec cannot silently shadow a
// shipped default (the Reserved guard, wired by the providers import).
func TestAddRejectsSeededCollision(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var s usercatalog.Store
	// "Plan arbitrage" slugs to "plan-arbitrage", a shipped default ID.
	if err := s.Add(authored("Plan arbitrage", 2)); err == nil {
		t.Error("expected collision error against a seeded default ID")
	}
}

// TestUpsertReplaces proves Upsert edits your own authored rec by ID.
func TestUpsertReplaces(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var s usercatalog.Store
	if err := s.Add(authored("My Tool", 1.2)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Upsert(authored("My Tool", 1.9)); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if len(s.Recommendations) != 1 {
		t.Fatalf("Upsert should replace, got %d recs", len(s.Recommendations))
	}
	if s.Recommendations[0].EffectiveMult() != 1.9 {
		t.Errorf("EffectiveMult = %v, want 1.9", s.Recommendations[0].EffectiveMult())
	}
	s.Remove("my-tool")
	if len(s.Recommendations) != 0 {
		t.Errorf("Remove left %d recs", len(s.Recommendations))
	}
}

// TestLoadCatalogMergesAuthored proves an authored rec flows through the SAME
// open-closed catalog seam catalog.json uses: it appears in the live catalog
// (with its authored provenance and IncompatibleWith carried for compounding),
// while the seeded defaults remain — zero engine change (VAL-MENU-REG-001).
func TestLoadCatalogMergesAuthored(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	s := usercatalog.Store{}
	rec := authored("Team Turbo", 1.4)
	rec.IncompatibleWith = []string{"codex-utilization"}
	if err := s.Add(rec); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := usercatalog.Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Empty path → no catalog.json override; only defaults + authored merge.
	cat, err := providers.LoadCatalog("")
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}

	got, ok := cat.Get("team-turbo")
	if !ok {
		t.Fatal("authored rec did not merge into the live catalog")
	}
	if got.Source != "authored" {
		t.Errorf("merged Source = %q, want authored", got.Source)
	}
	if got.EffectiveMult() != 1.4 {
		t.Errorf("merged EffectiveMult = %v, want 1.4", got.EffectiveMult())
	}
	if len(got.IncompatibleWith) != 1 || got.IncompatibleWith[0] != "codex-utilization" {
		t.Errorf("merged IncompatibleWith = %v, want [codex-utilization]", got.IncompatibleWith)
	}
	// The seeded defaults are still present (merge ADDS, never replaces the block).
	if _, ok := cat.Get("plan-arbitrage"); !ok {
		t.Error("seeded default plan-arbitrage missing after merge")
	}
}
