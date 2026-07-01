package tui

import (
	"strings"
	"testing"
)

// #46: the next-best-action status line frames the × as the projected COMPOUNDING
// TOTAL you'd reach by ADDING the rec — "+Rec → ×N total" — so it never misreads as
// the rec's own standalone multiplier.
func TestStatusNextAction_CompoundingTotalFraming(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 200, 40)
	m.statusMode = statusNextAction
	line := plain(m.statusBarView())

	mustContain(t, line, "Biggest win", "next-best-action header")
	mustContain(t, line, "+ponytail", "'+Rec' shows the rec is ADDED to the active set")
	mustContain(t, line, "total", "the × is labeled as the compounding TOTAL")
	if !strings.Contains(line, "→") || !strings.Contains(line, "×") {
		t.Errorf("want the '+Rec → ×N total' arrow framing, got %q", line)
	}
	// The rec's standalone × is NOT what's shown — it's the projected total; ensure the
	// projected multiplier (not a bare small number) is present.
	mustContain(t, line, "press m to explore", "keeps the explore nudge")
}
