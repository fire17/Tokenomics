package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// #21: the dashboard is responsive to terminal width — on a wide terminal the four
// panels lay out in a 2-column grid (more per line, less vertical scrolling); on a
// narrow terminal they stack in a single column. width==0 (static/piped output)
// always stacks, and the 2-column grid never overflows the terminal width.
func TestResponsive_PanelsTwoColumnWhenWide(t *testing.T) {
	s := fixtureSnapshot()

	// Each pair (system|usage and rating|recs) goes side by side independently when
	// it alone fits the width. Derive both pair widths + the min/max thresholds.
	pair1w := lipgloss.Width(systemPanel(s)) + 2 + lipgloss.Width(usagePanel(s, Spotlight{}))
	pair2w := lipgloss.Width(ratingPanel(s)) + 2 + lipgloss.Width(recommendationsPanel(s))
	allCols := max(pair1w, pair2w) // both pairs side by side
	minPair := min(pair1w, pair2w) // neither pair fits below this

	narrow := panelsView(s, minPair-1, Spotlight{}) // below both → single column
	wide := panelsView(s, allCols+8, Spotlight{})   // both pairs side by side
	stacked := panelsView(s, 0, Spotlight{})        // static/piped → single column

	nLines := func(v string) int { return strings.Count(v, "\n") }

	if nLines(wide) >= nLines(narrow) {
		t.Errorf("wide layout should be shorter (2 columns): wide=%d narrow=%d lines", nLines(wide), nLines(narrow))
	}
	if nLines(stacked) != nLines(narrow) {
		t.Errorf("width==0 should stack like narrow: stacked=%d narrow=%d", nLines(stacked), nLines(narrow))
	}
	if w := lipgloss.Width(wide); w > allCols+8 {
		t.Errorf("2-column layout width %d must not exceed terminal %d", w, allCols+8)
	}
	// A width that fits only the narrower pair yields a PARTIAL grid: shorter than
	// the fully-stacked column but taller than the full 2-column layout.
	if minPair != allCols { // (only meaningful when the pairs differ in width)
		partial := nLines(panelsView(s, minPair, Spotlight{}))
		if !(partial < nLines(narrow) && partial > nLines(wide)) {
			t.Errorf("partial grid should sit between stacked and full: partial=%d narrow=%d wide=%d", partial, nLines(narrow), nLines(wide))
		}
	}
	// Content parity: every panel survives both layouts.
	for _, title := range []string{"System / info", "Usage", "Rating & savings", "Recommendations"} {
		if !strings.Contains(wide, title) {
			t.Errorf("wide layout missing panel %q", title)
		}
		if !strings.Contains(narrow, title) {
			t.Errorf("narrow layout missing panel %q", title)
		}
	}
}
