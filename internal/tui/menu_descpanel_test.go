package tui

import (
	"strings"
	"testing"
)

// R3: at a wide width the menu splits — the DETAILS SECTION shows the focused rec's
// description — and the rows no longer carry the "active"/"not present" WORD (the dot
// conveys status).
func TestMenu_DescPanel_WideShowsSplitAndNoStatusWord(t *testing.T) {
	// Focus plan-arbitrage explicitly (order-robust: a pinned rank-0 entry may sit
	// above it) — its rationale is "Heavy non-sensitive work…".
	m := sizeModel(menuAt(NewModel(menuFixtureSnapshot(), true), "plan-arbitrage"), 170, 44)
	if !m.detailsShown() {
		t.Fatal("details section should be shown at a wide width")
	}
	body := plain(m.menuBodyView())
	mustContain(t, body, "Heavy non-sensitive work", "panel shows the focused rec's description")

	row := plain(lineContaining(m.menuView(), "cship statusline"))
	if strings.Contains(row, "active") || strings.Contains(row, "not present") {
		t.Errorf("menu row should no longer carry a status word: %q", row)
	}
}

// R3: on a narrow terminal the details section HIDES ENTIRELY and the body is the
// bare list — with NOTHING shown at the bottom (no bottom-notes fallback).
func TestMenu_DescPanel_NarrowAutoHides(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 80, 44)
	if m.detailsShown() {
		t.Error("details section should hide on a narrow terminal")
	}
	if plain(m.menuBodyView()) != plain(m.menuListScrolled()) {
		t.Error("narrow menu body should be the bare list (no panel)")
	}
	// The narrow→bottom-notes fallback is gone: the focused rec description must not
	// appear anywhere in the composed frame.
	frame := plain(m.composeScreen(m.menuBodyView()))
	if strings.Contains(frame, "Heavy non-sensitive work") {
		t.Error("narrow + not toggled: no rec description should render anywhere (no bottom notes)")
	}
}

// R2: the details section is titled with the FOCUSED rec's name (its Title IS the
// short form) + " · Details", and it retitles live as the selection moves.
func TestMenu_DetailsTitle_FollowsFocus(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 200, 60)
	e0, _ := m.focusedEntry()
	want0 := e0.Title + " · Details"
	if got := m.detailsTitle(); got != want0 {
		t.Errorf("details title at focus 0 = %q, want %q", got, want0)
	}
	mustContain(t, plain(m.menuBodyView()), want0, "panel renders the focused rec's Details title")

	m = press(m, "j") // focus → next rec
	e1, _ := m.focusedEntry()
	want1 := e1.Title + " · Details"
	if want1 == want0 {
		t.Fatal("focus did not change on j")
	}
	if got := m.detailsTitle(); got != want1 {
		t.Errorf("details title after j = %q, want %q", got, want1)
	}
	mustContain(t, plain(m.menuBodyView()), want1, "panel retitles to the new focus")
}

// R3: 'd' toggles the details section. Wide + auto (shown) → d hides → d shows again.
func TestMenu_DetailsToggle_Wide(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 170, 44)
	if !m.detailsShown() {
		t.Fatal("details should be shown before toggling (wide + auto)")
	}
	m = press(m, "d")
	if m.detailsShown() {
		t.Error("'d' should hide the details section")
	}
	m = press(m, "d")
	if !m.detailsShown() {
		t.Error("'d' again should show the details section")
	}
}

// R3: on a NARROW terminal 'd' force-opens the details section as a FULL-WIDTH panel
// stacked below the list (there is no room for a side-split); 'd'/esc close it.
func TestMenu_DetailsToggle_NarrowForceOpen(t *testing.T) {
	// Height 64 (not 44) so the full-width stacked panel has room for the description
	// below the now-longer catalog list (narrow WIDTH 80 still forces the stacked path).
	m := sizeModel(menuAt(NewModel(menuFixtureSnapshot(), true), "plan-arbitrage"), 80, 64)
	if m.detailsShown() {
		t.Fatal("details should be hidden on a narrow terminal by default")
	}
	m = press(m, "d")
	if !m.detailsShown() {
		t.Fatal("'d' should force-open the details section even when narrow")
	}
	if m.wideEnoughForSplit() {
		t.Fatal("test precondition: 80 cols should NOT be wide enough for a side-split")
	}
	body := m.menuBodyView()
	e, _ := m.focusedEntry()
	// Full-width: the body is stacked (list above, panel below) and the description shows.
	mustContain(t, plain(body), "Heavy non-sensitive work", "narrow force-open shows the description in a full-width panel")
	mustContain(t, plain(body), e.Title+" · Details", "narrow force-open panel carries the Details title")
	// 'd' again closes it.
	m = press(m, "d")
	if m.detailsShown() {
		t.Error("'d' again should close the force-opened details section")
	}
}

// R3: esc CLOSES the details section first (staying in the menu), and only backs out
// to the dashboard once the section is already closed.
func TestMenu_Esc_ClosesDetailsFirst(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 170, 44)
	if !m.detailsShown() {
		t.Fatal("details should be shown (wide + auto)")
	}
	m = press(m, "esc")
	if m.view != viewMenu {
		t.Errorf("first esc should stay in the menu, got view %v", m.view)
	}
	if m.detailsShown() {
		t.Error("first esc should close the details section")
	}
	m = press(m, "esc")
	if m.view != viewDashboard {
		t.Errorf("second esc should back out to the dashboard, got view %v", m.view)
	}
}

// R3: 'b' / 'h' / '←' back out to the dashboard directly, never touching the details
// section (esc is the specified close-first key).
func TestMenu_Back_KeysGoStraightToDashboard(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 170, 44)
	if !m.detailsShown() {
		t.Fatal("details should be shown (wide + auto)")
	}
	m = press(m, "b")
	if m.view != viewDashboard {
		t.Errorf("'b' should go straight back to the dashboard, got view %v", m.view)
	}
}

// R2/R3: the details panel BODY describes the FOCUSED rec (SPACE is now a live active-
// toggle, so there is no separate selected-to-add set); the TITLE names it too and
// both retitle/rebody as the cursor moves.
func TestMenu_DescPanel_FocusedRec(t *testing.T) {
	m := menuAt(NewModel(menuFixtureSnapshot(), true), "auto-compaction")
	m = sizeModel(m, 170, 44)
	e, _ := m.focusedEntry()
	panel := plain(m.descPanelView(52, 22))
	mustContain(t, panel, e.Title+" · Details", "panel title names the focused rec")
	mustContain(t, panel, "Auto-compaction", "panel body describes the focused rec")
}

// R3: the menu view NEVER shows the bottom notes — the focused description appears
// once (in the details section) when shown, and nowhere when hidden.
func TestMenu_DescPanel_NoBottomNotesEver(t *testing.T) {
	wide := sizeModel(menuAt(NewModel(menuFixtureSnapshot(), true), "plan-arbitrage"), 170, 44)
	if !wide.detailsShown() {
		t.Fatal("details should be shown when wide")
	}
	frame := plain(wide.composeScreen(wide.menuBodyView()))
	if n := strings.Count(frame, "Heavy non-sensitive work"); n != 1 {
		t.Errorf("focused description should appear once (details section only), got %d", n)
	}
}
