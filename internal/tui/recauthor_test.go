package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/registry"
)

// typeText feeds a string into the currently-focused field, one rune per key.
func typeText(m *RecAuthor, s string) {
	for _, r := range s {
		m.handleKey(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

var kCtrlSA = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}

// TestRecAuthorSubmitBuildsRec drives the authoring form end-to-end: type a
// name, multiplier, and description, then ctrl+s, and assert the saved rec is
// slugged, authored, and carries the point multiplier.
func TestRecAuthorSubmitBuildsRec(t *testing.T) {
	var saved registry.Recommendation
	savedCalls := 0
	save := func(rec registry.Recommendation) (string, error) {
		saved = rec
		savedCalls++
		return "/tmp/authored-recs.json", nil
	}

	m := NewRecAuthor(save)
	mp := &m

	mp.focus = 0 // name
	typeText(mp, "Team Turbo")
	mp.focus = 2 // multiplier point value
	typeText(mp, "1.4")
	mp.focus = 6 // description
	typeText(mp, "Speeds up team routing")

	if done := mp.handleKey(kCtrlSA); !done {
		t.Fatalf("ctrl+s should complete a valid form; validationErr=%v saveErr=%v", mp.validationErr, mp.saveErr)
	}
	if savedCalls != 1 {
		t.Fatalf("save called %d times, want 1", savedCalls)
	}
	if saved.ID != "team-turbo" {
		t.Errorf("ID = %q, want team-turbo", saved.ID)
	}
	if saved.Title != "Team Turbo" {
		t.Errorf("Title = %q, want Team Turbo", saved.Title)
	}
	if saved.Source != "authored" {
		t.Errorf("Source = %q, want authored", saved.Source)
	}
	if saved.EffectiveMultiplier != 1.4 {
		t.Errorf("EffectiveMultiplier = %v, want 1.4", saved.EffectiveMultiplier)
	}
	if mp.SavedPath() != "/tmp/authored-recs.json" {
		t.Errorf("SavedPath = %q", mp.SavedPath())
	}
}

// TestRecAuthorValidationKeepsFormOpen proves an invalid draft (no description)
// does NOT save and keeps the form open with an inline error.
func TestRecAuthorValidationKeepsFormOpen(t *testing.T) {
	calls := 0
	save := func(registry.Recommendation) (string, error) { calls++; return "x", nil }

	m := NewRecAuthor(save)
	mp := &m
	mp.focus = 0
	typeText(mp, "Nameless")
	mp.focus = 2
	typeText(mp, "2")
	// no description

	if done := mp.handleKey(kCtrlSA); done {
		t.Fatal("ctrl+s must not complete an invalid form")
	}
	if calls != 0 {
		t.Fatalf("save must not be called for an invalid draft, got %d", calls)
	}
	if mp.validationErr == nil {
		t.Fatal("expected an inline validation error")
	}
}

// TestRecAuthorRangeAndSetup proves a multiplier band + a per-harness setup block
// (skills CSV) are assembled into the recommendation, and that the band is
// carried only when range = yes while the point value drives EffectiveMultiplier.
func TestRecAuthorRangeAndSetup(t *testing.T) {
	var saved registry.Recommendation
	save := func(rec registry.Recommendation) (string, error) { saved = rec; return "p", nil }

	m := NewRecAuthor(save)
	mp := &m
	mp.focus = 0
	typeText(mp, "Range Tool")
	mp.focus = 2
	typeText(mp, "1.5")
	// range select is field index 3; move cursor to "yes".
	mp.focus = 3
	mp.handleKey(tea.KeyPressMsg{Code: tea.KeyDown})
	mp.focus = 4 // min
	typeText(mp, "1.1")
	mp.focus = 5 // max
	typeText(mp, "1.9")
	mp.focus = 6 // description
	typeText(mp, "a ranged tool")
	// claude skills field: name(0) url(1) mult(2) range(3) min(4) max(5) desc(6)
	// usecase(7) category(8) confidence(9) then claude: install(10) prep(11)
	// activate(12) skills(13).
	mp.focus = 13
	typeText(mp, "alpha, beta")

	if done := mp.handleKey(kCtrlSA); !done {
		t.Fatalf("valid ranged form should save; validationErr=%v", mp.validationErr)
	}
	if saved.EffectiveMultiplier != 1.5 {
		t.Errorf("EffectiveMultiplier = %v, want 1.5 (point value)", saved.EffectiveMultiplier)
	}
	if saved.MultiplierMin != 1.1 || saved.MultiplierMax != 1.9 {
		t.Errorf("band = [%v,%v], want [1.1,1.9]", saved.MultiplierMin, saved.MultiplierMax)
	}
	hs, ok := saved.Setup["claude"]
	if !ok {
		t.Fatalf("expected a claude setup block; setup=%v", saved.Setup)
	}
	if len(hs.Skills) != 2 || hs.Skills[0] != "alpha" || hs.Skills[1] != "beta" {
		t.Errorf("claude skills = %v, want [alpha beta]", hs.Skills)
	}
	// codex block was left empty → not present.
	if _, ok := saved.Setup["codex"]; ok {
		t.Error("empty codex block should be omitted from setup")
	}
}
