package tui

import (
	"strings"
	"testing"
)

// #47: the top-bar tokenomics × previews the PROJECTED total (×cur → ×proj) when a
// projection is active, and stays the plain current × otherwise. (A projected letter
// GRADE is intentionally not shown — it isn't a function of the multiplier.)
func TestKPI_ProjectedPreview(t *testing.T) {
	s := fixtureSnapshot() // Rating.TokenomicsMultiplier = 1.30

	// No projection → plain current ×, no arrow.
	base := plain(kpiStripPreview(s, 0, 0))
	if strings.Contains(base, "→") {
		t.Errorf("no projection should render no arrow, got: %q", base)
	}
	mustContain(t, base, "×1.3", "current tokenomics ×")

	// Projected > current → the arrow preview with a dim "(if applied)" caveat (#47 A).
	prev := plain(kpiStripPreview(s, 0, 26.4))
	mustContain(t, prev, "×1.3 → ×26.4", "KPI previews the projected tokenomics × as an arrow")
	mustContain(t, prev, "(if applied)", "projected arrow carries the (if applied) caveat")
	if strings.Contains(base, "(if applied)") {
		t.Error("no projection should not render the (if applied) caveat")
	}
	// Rating letter is NOT turned into a projected grade.
	mustContain(t, prev, "rating", "rating segment still present")

	// Projected not greater than current → no arrow (nothing to preview).
	if strings.Contains(plain(kpiStripPreview(s, 0, 1.0)), "→") {
		t.Error("projected <= current should not render an arrow")
	}
}
