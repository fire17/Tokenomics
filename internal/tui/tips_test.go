package tui

import (
	"strings"
	"testing"

	"tokenomics/internal/core/tips"
)

// #35: the 'T' key advances the rotating tips line to the next tip and persists the
// new cursor via the injected saver, so rotation continues deterministically across
// launches. It is a no-op (no persist) once tips are hidden.
func TestTips_NextAdvancesAndPersists(t *testing.T) {
	if len(tips.Tips) == 0 {
		t.Skip("no tips in catalog")
	}
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 40
	m.tipIdx = 3
	var saved []int
	m.saveTipIndex = func(idx int) error { saved = append(saved, idx); return nil }

	next, cmd := m.Update(key('T'))
	cur := next.(Model)
	if cur.tipIdx != 4 {
		t.Fatalf("after 'T', tipIdx = %d, want 4", cur.tipIdx)
	}
	runCmd(cmd)
	if len(saved) != 1 || saved[0] != 4 {
		t.Fatalf("persisted tip index = %v, want [4]", saved)
	}

	// Hidden → 'T' is a no-op and persists nothing (no profile churn).
	cur.tipsDisabled = true
	saved = nil
	after, cmd := cur.Update(key('T'))
	if after.(Model).tipIdx != 4 {
		t.Fatalf("hidden 'T' changed tipIdx to %d, want 4", after.(Model).tipIdx)
	}
	runCmd(cmd)
	if len(saved) != 0 {
		t.Fatalf("hidden 'T' persisted %v, want none", saved)
	}
}

// #35: the 'H' key toggles the tips line hidden/shown and persists the flag; a hidden
// tips line renders empty while a shown one includes the discoverable T/H affordance.
func TestTips_HideToggleAndView(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 40
	var saved []bool
	m.saveTipsDisabled = func(d bool) error { saved = append(saved, d); return nil }

	// Shown by default: the tip line renders with the affordance.
	shown := plain(m.tipView())
	if shown == "" {
		t.Fatalf("default tipView is empty, want a tip line")
	}
	for _, want := range []string{"tip", "T next", "H hide"} {
		if !strings.Contains(shown, want) {
			t.Errorf("tipView missing %q in: %q", want, shown)
		}
	}

	// 'H' hides + persists true.
	next, cmd := m.Update(key('H'))
	cur := next.(Model)
	if !cur.tipsDisabled {
		t.Fatalf("after 'H', tipsDisabled = false, want true")
	}
	runCmd(cmd)
	if plain(cur.tipView()) != "" {
		t.Errorf("hidden tipView = %q, want empty", plain(cur.tipView()))
	}

	// 'H' again shows + persists false.
	next2, _ := cur.Update(key('H'))
	if next2.(Model).tipsDisabled {
		t.Fatalf("after 2× 'H', tipsDisabled = true, want false")
	}

	if len(saved) < 1 || saved[0] != true {
		t.Fatalf("persisted hidden flags = %v, want first true", saved)
	}
}
