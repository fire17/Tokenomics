package tui

import (
	"strings"
	"testing"
)

// #43: at a wide width the menu splits — the right descriptions panel shows the
// focused rec's description — and the rows no longer carry the "active"/"not
// present" WORD (the dot conveys status).
func TestMenu_DescPanel_WideShowsSplitAndNoStatusWord(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 170, 44)
	if !m.descPanelVisible() {
		t.Fatal("descriptions panel should be visible at a wide width")
	}
	body := plain(m.menuBodyView())
	mustContain(t, body, "Heavy non-sensitive work", "panel shows the focused rec's description")

	row := plain(lineContaining(m.menuView(), "cship statusline"))
	if strings.Contains(row, "active") || strings.Contains(row, "not present") {
		t.Errorf("menu row should no longer carry a status word: %q", row)
	}
}

// #43: on a narrow terminal the panel AUTO-HIDES and the body is the bare list.
func TestMenu_DescPanel_NarrowAutoHides(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 80, 44)
	if m.descPanelVisible() {
		t.Error("descriptions panel should auto-hide on a narrow terminal")
	}
	if plain(m.menuBodyView()) != plain(m.menuView()) {
		t.Error("narrow menu body should be the bare list (no panel)")
	}
}

// #43: 'p' manually toggles the panel even when the terminal is wide.
func TestMenu_DescPanel_ToggleKey(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 170, 44)
	if !m.descPanelVisible() {
		t.Fatal("panel should be visible before toggling")
	}
	m = press(m, "p")
	if m.descPanelVisible() {
		t.Error("'p' should hide the descriptions panel")
	}
	m = press(m, "p")
	if !m.descPanelVisible() {
		t.Error("'p' again should show the descriptions panel")
	}
}

// #43: space-selecting recs switches the panel to the SELECTED set's descriptions.
func TestMenu_DescPanel_SelectedRecs(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 170, 44)
	m.selected = map[string]bool{"auto-compaction": true}
	panel := plain(m.descPanelView(52, 22))
	mustContain(t, panel, "Selected to add", "panel heading switches to the selected set")
	mustContain(t, panel, "Auto-compaction", "panel shows the selected rec's title")
}

// #43: when the panel is visible the bottom NOTES are suppressed (superseded), and
// when it is hidden (narrow) the notes return — no double description.
func TestMenu_DescPanel_SupersedesBottomNotes(t *testing.T) {
	wide := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 170, 44)
	if !wide.descPanelVisible() {
		t.Fatal("panel should be visible when wide")
	}
	// The focused description appears exactly once (in the panel, not also the notes).
	frame := plain(wide.composeScreen(wide.menuBodyView()))
	if n := strings.Count(frame, "Heavy non-sensitive work"); n != 1 {
		t.Errorf("focused description should appear once (panel only), got %d", n)
	}

	narrow := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 80, 44)
	if narrow.descPanelVisible() {
		t.Fatal("panel should be hidden when narrow")
	}
	// Hidden → the bottom notes carry the focused description instead.
	if !strings.Contains(plain(narrow.notesView()), "Heavy non-sensitive work") {
		t.Error("when the panel is hidden the bottom notes should show the focused description")
	}
}
