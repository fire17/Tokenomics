package tui

import "testing"

// TestMenu_SentinelWrapNavigation verifies the hidden "nothing selected" sentinel
// slot and wrap-around cycling (VAL-MENU-NAV): a single sentinel sits between the
// bottom and the top — up from the top lands on it, up again wraps to the bottom;
// down from the bottom lands on it, down again wraps to the top. While on the
// sentinel no rec is focused and the details section is hidden.
func TestMenu_SentinelWrapNavigation(t *testing.T) {
	// Wide terminal so the details side-split shows for a selected rec.
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 170, 44)
	n := len(m.snap.Catalog)
	if n < 3 {
		t.Fatalf("fixture needs >=3 recs, got %d", n)
	}
	if m.menuIdx != 0 {
		t.Fatalf("menu should open on the top rec, got menuIdx=%d", m.menuIdx)
	}
	if !m.detailsShown() {
		t.Fatal("details should show for a selected rec on a wide terminal")
	}

	// up from the top → the sentinel (nothing selected), details hidden.
	m = press(m, "up")
	if m.menuIdx != -1 {
		t.Fatalf("up from the top should land on the sentinel (-1), got %d", m.menuIdx)
	}
	if _, ok := m.focusedEntry(); ok {
		t.Error("no rec should be focused on the sentinel slot")
	}
	if m.detailsShown() {
		t.Error("details section must be hidden when nothing is selected")
	}

	// up from the sentinel → wraps to the bottom rec.
	m = press(m, "up")
	if m.menuIdx != n-1 {
		t.Fatalf("up from the sentinel should wrap to the bottom (%d), got %d", n-1, m.menuIdx)
	}
	if !m.detailsShown() {
		t.Error("details should show again once a rec is selected")
	}

	// down from the bottom → the sentinel again.
	m = press(m, "down")
	if m.menuIdx != -1 {
		t.Fatalf("down from the bottom should land on the sentinel, got %d", m.menuIdx)
	}

	// down from the sentinel → wraps to the top rec.
	m = press(m, "down")
	if m.menuIdx != 0 {
		t.Fatalf("down from the sentinel should wrap to the top (0), got %d", m.menuIdx)
	}

	// enter on the sentinel is a no-op (no rec to open): navigate to it, then verify
	// enter does not leave the menu view.
	m = press(m, "up") // 0 → sentinel
	if m.menuIdx != -1 {
		t.Fatalf("expected sentinel, got %d", m.menuIdx)
	}
	m = press(m, "enter")
	if m.view != viewMenu {
		t.Error("enter on the sentinel must not open a detail view")
	}
}
