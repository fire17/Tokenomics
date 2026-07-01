package tui

import (
	"testing"

	"tokenomics/internal/core/snapshot"
)

// #19 / VAL-PROJECTION-OVERLAP: the projection compounds recs through the engine's
// overlap-aware MultiplierSet (which suppresses the weaker of an IncompatibleWith
// pair), NOT a naive product of per-rec effective multipliers. This guards against
// the projection over-counting a shared lever (e.g. #19's claude-codex-deferral,
// flagged Overlap with codex-utilization / model-auto-select).
func TestProjection_HonorsOverlap(t *testing.T) {
	// Reuse the fixture's valid usage/windows, but swap in a controlled pair: two
	// ×2 methods flagged mutually incompatible. Honored overlap → the pair projects
	// ~×2 (the stronger lever), NOT ×4 (the naive product).
	s := menuFixtureSnapshot()
	s.Catalog = []snapshot.CatalogEntry{
		{ID: "ov-a", Title: "Overlap A", EffectiveMultiplier: 2.0},
		{ID: "ov-b", Title: "Overlap B", EffectiveMultiplier: 2.0, IncompatibleWith: []string{"ov-a"}},
	}

	got := columnMultiplier(s, map[string]bool{"ov-a": true, "ov-b": true})
	if got >= 4.0-1e-9 {
		t.Errorf("overlap NOT honored: two ×2 mutually-incompatible methods projected ×%.3f, but the naive product is ×4 — the projection is over-counting a shared lever", got)
	}
	if got < 1.0 {
		t.Errorf("projected × should be at least the stronger lever, got ×%.3f", got)
	}
}
